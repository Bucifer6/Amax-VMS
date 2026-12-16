package recordings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// fsys is the file-system seam. Tests replace it to simulate missing,
// refusing and hung folders.
type fsys interface {
	Stat(name string) (fs.FileInfo, error)
	Lstat(name string) (fs.FileInfo, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	Open(name string) (file, error)
}

// file is what the reader needs from an open segment.
type file interface {
	io.ReaderAt
	io.Closer
	Stat() (fs.FileInfo, error)
}

type osFS struct{}

func (osFS) Stat(name string) (fs.FileInfo, error)      { return os.Stat(name) }
func (osFS) Lstat(name string) (fs.FileInfo, error)     { return os.Lstat(name) }
func (osFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }

func (osFS) Open(name string) (file, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	return f, nil
}

var (
	// errStalled means a root folder did not answer within RootStall.
	errStalled = errors.New("recording folder is not answering")

	// errGone means this request already gave up on the root folder.
	errGone = errors.New("recording folder was given up for this request")
)

// ioError marks an error from the operating system (open, read, stat), as
// opposed to a segment whose contents cannot be parsed.
type ioError struct{ err error }

func (e *ioError) Error() string { return e.err.Error() }
func (e *ioError) Unwrap() error { return e.err }

// rootGate limits the file operations in progress on one root folder,
// across all requests. An operation that hangs keeps its slot until it
// returns, so at most cap(slots) goroutines can be stuck in file
// operations on one folder. Closing a file is an operation too (see
// closeFile).
type rootGate struct {
	slots chan struct{}

	// lastDone is when an operation on the folder last finished, as
	// time since gateEpoch plus 1; 0 means none has.
	lastDone atomic.Int64

	mu            sync.Mutex
	toClose       []file // files waiting for a slot to be closed
	closerRunning bool
}

// gateEpoch makes lastDone use the monotonic clock.
var gateEpoch = time.Now()

// finished records that an operation on the folder finished.
func (g *rootGate) finished() {
	g.lastDone.Store(int64(time.Since(gateEpoch)) + 1)
}

// idle is how long ago an operation on the folder last finished. ok is
// false when none has.
func (g *rootGate) idle() (d time.Duration, ok bool) {
	last := g.lastDone.Load()
	if last == 0 {
		return 0, false
	}
	return time.Since(gateEpoch) - time.Duration(last-1), true
}

// closeFile closes f in the background, holding one of the folder's slots
// like any other operation, because closing a file on a hung network disk
// can block too. When no slot is free, f waits in a queue for a single
// closer goroutine. So a hung folder ties up at most cap(slots) goroutines
// in file operations, plus the closer, which waits for a slot.
func (g *rootGate) closeFile(f file) {
	select {
	case g.slots <- struct{}{}:
		go func() {
			f.Close() //nolint:errcheck
			g.finished()
			<-g.slots
		}()
		return
	default:
	}

	g.mu.Lock()
	g.toClose = append(g.toClose, f)
	start := !g.closerRunning
	g.closerRunning = true
	g.mu.Unlock()

	if start {
		go g.closeQueued()
	}
}

// closeQueued closes the queued files one at a time, each with a slot.
func (g *rootGate) closeQueued() {
	for {
		g.mu.Lock()
		if len(g.toClose) == 0 {
			g.closerRunning = false
			g.mu.Unlock()
			return
		}
		f := g.toClose[0]
		g.toClose[0] = nil
		g.toClose = g.toClose[1:]
		g.mu.Unlock()

		g.slots <- struct{}{}
		f.Close() //nolint:errcheck
		g.finished()
		<-g.slots
	}
}

func (s *Server) gate(dir string) *rootGate {
	s.gatesMu.Lock()
	defer s.gatesMu.Unlock()

	g, ok := s.gates[dir]
	if !ok {
		g = &rootGate{slots: make(chan struct{}, s.readsPerRoot)}
		s.gates[dir] = g
	}
	return g
}

// rootUse is one request's use of one root folder.
type rootUse struct {
	rq    *request
	index int // position in the request's roots; earlier wins exact ties
	root  Root
	dir   string // cleaned root.Dir
	gate  *rootGate

	gone atomic.Bool
	once sync.Once
}

// giveUp stops this request from using the root folder, and reports the
// folder as unavailable.
func (u *rootUse) giveUp(err error) {
	u.gone.Store(true)
	u.once.Do(func() {
		u.rq.addUnavailable(Unavailable{DiskID: u.root.ID})
		u.rq.s.logRateLimited("root:"+u.dir, "Recording folder cannot be read, so it is left out",
			"folder", u.dir, "disk_id", u.root.ID, "error", err)
	})
}

// call runs fn, a file operation on u's root folder, with the folder's
// limits and deadline.
//
// While every slot is taken, call waits for one as long as operations on
// the folder still finish. When none has finished for RootStall, the
// folder is making no progress: the request gives up on it and call
// returns errStalled. A busy folder that answers is waited for, however
// long the queue (until ctx ends).
//
// Once it has a slot, call waits at most RootStall for fn. When that runs
// out, the request gives up on the folder and call returns errStalled; fn
// goes on in the background and holds its slot until it returns and
// cleanup (when not nil) has been given its result, so that a file opened
// too late is closed.
func call[T any](ctx context.Context, u *rootUse, fn func() (T, error), cleanup func(T, error)) (T, error) {
	var zero T

	if u.gone.Load() {
		return zero, errGone
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}

	stall := u.rq.s.rootStall
	timer := time.NewTimer(stall)
	defer timer.Stop()

wait:
	for {
		select {
		case u.gate.slots <- struct{}{}:
			break wait
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-timer.C:
			if idle, ok := u.gate.idle(); ok && idle < stall {
				// the folder is busy but answering: wait on.
				timer.Reset(stall - idle)
				continue
			}
			u.giveUp(fmt.Errorf("%w: no free slot, and no operation finished for %v", errStalled, stall))
			return zero, errStalled
		}
	}

	type result struct {
		v   T
		err error
	}

	var (
		mu        sync.Mutex
		abandoned bool
		ch        = make(chan result, 1)
	)

	go func() {
		v, err := fn()
		u.gate.finished()

		mu.Lock()
		if !abandoned {
			<-u.gate.slots
			ch <- result{v, err}
			mu.Unlock()
			return
		}
		mu.Unlock()

		// a late answer is cleaned up with the slot still held: closing a
		// file on a slow disk can block too.
		if cleanup != nil {
			cleanup(v, err)
		}
		<-u.gate.slots
	}()

	timer.Reset(stall)

	var stopErr error
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		stopErr = ctx.Err()
	case <-timer.C:
		stopErr = errStalled
	}

	mu.Lock()
	select {
	case r := <-ch:
		// fn finished while we were deciding: use its result.
		mu.Unlock()
		return r.v, r.err
	default:
	}
	abandoned = true
	mu.Unlock()

	if errors.Is(stopErr, errStalled) {
		u.giveUp(fmt.Errorf("%w: an operation took longer than %v", errStalled, stall))
	}
	return zero, stopErr
}

// Block sizes of guardedFile. Reading a header touches a few small boxes
// at the start and, for a segment still being written, one small box per
// part. Muxing reads whole parts.
const (
	headerBlockSize = 4 << 10
	muxBlockSize    = 128 << 10
)

// guardedFile reads an open segment through call, so a hung disk cannot
// block the reader. It keeps one block of the file in memory, so the many
// small reads of box parsing cost one operation per block. It implements
// io.Reader, io.Seeker and io.ReaderAt for the MP4 parsers.
type guardedFile struct {
	ctx  context.Context
	u    *rootUse
	f    file
	name string

	size      int64
	pos       int64
	blockSize int

	blk    []byte
	blkOff int64
	blkEnd bool // blk reaches the end of the file

	closed bool
}

func openGuarded(ctx context.Context, u *rootUse, name string, blockSize int) (*guardedFile, error) {
	type opened struct {
		f    file
		size int64
	}

	o, err := call(ctx, u, func() (opened, error) {
		f, err := u.rq.s.fs.Open(name)
		if err != nil {
			return opened{}, &ioError{err}
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			return opened{}, &ioError{err}
		}
		return opened{f, fi.Size()}, nil
	}, func(o opened, err error) {
		if err == nil {
			o.f.Close()
		}
	})
	if err != nil {
		return nil, err
	}

	return &guardedFile{
		ctx:       ctx,
		u:         u,
		f:         o.f,
		name:      name,
		size:      o.size,
		blockSize: blockSize,
		blkOff:    -1,
	}, nil
}

// readAtDirect reads into a fresh buffer in the background goroutine, so a
// late answer never writes into memory the caller still uses.
func (g *guardedFile) readAtDirect(n int, off int64) ([]byte, error) {
	return call(g.ctx, g.u, func() ([]byte, error) {
		b := make([]byte, n)
		k, err := g.f.ReadAt(b, off)
		if err != nil && !errors.Is(err, io.EOF) {
			return b[:k], &ioError{err}
		}
		return b[:k], err
	}, nil)
}

// ReadAt implements io.ReaderAt.
func (g *guardedFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}

	n := 0
	for n < len(p) {
		o := off + int64(n)

		if g.blkOff >= 0 && o >= g.blkOff && o < g.blkOff+int64(len(g.blk)) {
			n += copy(p[n:], g.blk[o-g.blkOff:])
			continue
		}

		if g.blkOff >= 0 && g.blkEnd && o >= g.blkOff+int64(len(g.blk)) {
			return n, io.EOF
		}

		rest := len(p) - n
		if rest >= g.blockSize {
			b, err := g.readAtDirect(rest, o)
			n += copy(p[n:], b)
			if err != nil {
				return n, err
			}
			if len(b) < rest {
				return n, io.EOF
			}
			return n, nil
		}

		b, err := g.readAtDirect(g.blockSize, o)
		if err != nil && !errors.Is(err, io.EOF) {
			// a bad sector after the bytes asked for must not fail the
			// read: read those bytes alone.
			var ioe *ioError
			if !errors.As(err, &ioe) {
				return n, err
			}
			b, err = g.readAtDirect(rest, o)
			n += copy(p[n:], b)
			if err != nil {
				return n, err
			}
			if len(b) < rest {
				return n, io.EOF
			}
			return n, nil
		}
		g.blk = b
		g.blkOff = o
		g.blkEnd = len(b) < g.blockSize
		if len(b) == 0 {
			return n, io.EOF
		}
	}

	return n, nil
}

// Read implements io.Reader.
func (g *guardedFile) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n, err := g.ReadAt(p, g.pos)
	g.pos += int64(n)
	if n > 0 && errors.Is(err, io.EOF) {
		err = nil
	}
	return n, err
}

// Seek implements io.Seeker.
func (g *guardedFile) Seek(offset int64, whence int) (int64, error) {
	var abs int64

	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = g.pos + offset
	case io.SeekEnd:
		size, err := g.fileSize(true)
		if err != nil {
			return g.pos, err
		}
		abs = size + offset
	default:
		return g.pos, errors.New("invalid whence")
	}

	if abs < 0 {
		return g.pos, errors.New("negative position")
	}
	g.pos = abs
	return abs, nil
}

// fileSize returns the size of the file when it was opened or last
// measured; with refresh, it measures it again.
func (g *guardedFile) fileSize(refresh bool) (int64, error) {
	if !refresh {
		return g.size, nil
	}
	size, err := call(g.ctx, g.u, func() (int64, error) {
		fi, err := g.f.Stat()
		if err != nil {
			return 0, &ioError{err}
		}
		return fi.Size(), nil
	}, nil)
	if err != nil {
		return g.size, err
	}
	g.size = size
	return size, nil
}

// Close closes the file in the background, through the folder's gate:
// closing a file on a hung network disk can block too.
func (g *guardedFile) Close() error {
	if g.closed {
		return nil
	}
	g.closed = true
	g.u.gate.closeFile(g.f)
	return nil
}
