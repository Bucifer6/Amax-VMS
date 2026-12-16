package recordings

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testStall = 100 * time.Millisecond

func stallServer(t *testing.T, folders Folders, f *fakeFS) *Server {
	t.Helper()
	s := newTestServer(t, folders, func(c *Config) {
		c.RootStall = testStall
		c.ReadsPerRoot = 2
	})
	s.fs = f
	return s
}

func TestListGivesUpOnHungRoot(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	put(t, b, t0.Add(time.Minute), videoSegment(t, 3, 'b', nil))

	f := newFakeFS()
	release := f.block(b)
	defer release()

	s := stallServer(t, roots(a, b), f)

	began := time.Now()
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	took := time.Since(began)

	if got := decodeList(t, ans); len(got) != 1 || !got[0].Start.Equal(t0) {
		t.Errorf("got %+v", got)
	}
	if h := ans.header.Get("Amax-Unavailable"); h != "2" {
		t.Errorf("Amax-Unavailable %q", h)
	}
	if took > 2*time.Second {
		t.Errorf("took %v with a stall limit of %v", took, testStall)
	}

	// Many more requests: each gives up within about two stall limits,
	// and no more than ReadsPerRoot calls are ever stuck on the folder.
	var wg sync.WaitGroup
	var slow atomic.Int32
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			began := time.Now()
			res, err := s.List(context.Background(), "cam1_hi", nil, nil)
			if err != nil || len(res.Spans) != 1 || len(res.Unavailable) != 1 || res.Unavailable[0].DiskID != 2 {
				t.Errorf("List %+v %v", res, err)
			}
			if time.Since(began) > 2*time.Second {
				slow.Add(1)
			}
		}()
	}
	wg.Wait()

	if n := slow.Load(); n != 0 {
		t.Errorf("%d requests waited for the hung folder", n)
	}
	if n := f.maxStuck.Load(); n > 2 {
		t.Errorf("%d calls stuck at once on one folder, limit 2", n)
	}

	// once the disk answers again, its video comes back.
	release()
	waitFor(t, "stuck calls to return", func() bool { return f.inFlight.Load() == 0 })
	res, err := s.List(context.Background(), "cam1_hi", nil, nil)
	if err != nil || len(res.Spans) != 2 || len(res.Unavailable) != 0 {
		t.Errorf("after release: %+v %v", res, err)
	}
}

func TestHungRootLeavesFewGoroutines(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))

	f := newFakeFS()
	release := f.block(a)
	defer release()

	s := stallServer(t, roots(a), f)
	before := runtime.NumGoroutine()

	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.List(context.Background(), "cam1_hi", nil, nil)
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("got %v", err)
			}
		}()
	}
	wg.Wait()

	// the stuck calls (at most ReadsPerRoot) are all that is left.
	time.Sleep(50 * time.Millisecond)
	if extra := runtime.NumGoroutine() - before; extra > 2+2 {
		t.Errorf("%d goroutines left behind", extra)
	}
	if n := f.inFlight.Load(); n > 2 {
		t.Errorf("%d calls stuck", n)
	}
}

func TestEveryKindOfCallHasADeadline(t *testing.T) {
	for _, op := range []string{"Lstat", "ReadDir", "Open", "ReadAt"} {
		t.Run(op, func(t *testing.T) {
			a, b := t.TempDir(), t.TempDir()
			put(t, a, t0, videoSegment(t, 3, 'a', nil))
			put(t, b, t0.Add(time.Minute), videoSegment(t, 3, 'b', nil))

			f := newFakeFS()
			release := f.blockOnly(op, b)
			defer release()

			s := stallServer(t, roots(a, b), f)
			began := time.Now()
			res, err := s.List(context.Background(), "cam1_hi", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if time.Since(began) > 2*time.Second {
				t.Errorf("took %v", time.Since(began))
			}
			if len(res.Spans) != 1 || len(res.Unavailable) != 1 || res.Unavailable[0].DiskID != 2 {
				t.Errorf("got %+v", res)
			}
			if res.Skipped != 0 {
				t.Errorf("a hung disk counted as %d skipped segments", res.Skipped)
			}
		})
	}

	// the root itself, when its path folder is missing.
	t.Run("Stat", func(t *testing.T) {
		a, b := t.TempDir(), t.TempDir()
		put(t, a, t0, videoSegment(t, 3, 'a', nil))

		f := newFakeFS()
		release := f.blockOnly("Stat", b)
		defer release()

		s := stallServer(t, roots(a, b), f)
		res, err := s.List(context.Background(), "cam1_hi", nil, nil)
		if err != nil || len(res.Spans) != 1 || len(res.Unavailable) != 1 {
			t.Errorf("got %+v %v", res, err)
		}
	})
}

func TestClipStopsOnHungRoot(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	pb := put(t, b, t0.Add(4*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamA, 2, 4*time.Second)))

	f := newFakeFS()
	release := f.block(pb) // the folder answers, the file does not
	defer release()

	var skipped []Skipped
	s := stallServer(t, roots(a, b), f)
	s.onSkipped = func(sk Skipped) { skipped = append(skipped, sk) }

	began := time.Now()
	var buf bytes.Buffer
	rep, err := s.WriteClip(context.Background(), &buf, "cam1_hi", t0, 8*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(began) > 2*time.Second {
		t.Errorf("took %v", time.Since(began))
	}
	if got := tags(clipSamples(t, buf.Bytes())[1]); got != "a0 a1 a2 a3" {
		t.Errorf("samples %s", got)
	}
	if rep.Stop != "unreadable" || !rep.StopAt.Equal(t0.Add(4*time.Second)) {
		t.Errorf("stop %q at %v", rep.Stop, rep.StopAt)
	}
	if len(rep.Unavailable) != 1 || rep.Unavailable[0].DiskID != 2 || rep.Skipped != 0 {
		t.Errorf("report %+v", rep)
	}
	if len(skipped) != 1 || skipped[0].Reason != "stalled" {
		t.Errorf("skipped %+v", skipped)
	}

	// over HTTP, the clip ends cleanly.
	ans := do(t, s, "GET", getURL("path", "cam1_hi", "start", t0.Format(time.RFC3339Nano), "duration", "8"), nil)
	if ans.status != http.StatusOK {
		t.Fatalf("status %d", ans.status)
	}
	if got := tags(clipSamples(t, ans.body)[1]); got != "a0 a1 a2 a3" {
		t.Errorf("samples %s", got)
	}
}

func TestCallLimits(t *testing.T) {
	s := newTestServer(t, roots(t.TempDir()), func(c *Config) {
		c.RootStall = testStall
		c.ReadsPerRoot = 1
	})
	rq := s.newRequest(Lookup{Roots: []Root{{ID: 4, Dir: "/some/disk"}}})
	u := rq.roots[0]
	ctx := context.Background()

	// a call that answers in time.
	v, err := call(ctx, u, func() (int, error) { return 7, nil }, nil)
	if v != 7 || err != nil {
		t.Fatalf("%v %v", v, err)
	}

	// a call that hangs: errStalled after RootStall, the folder is given
	// up, and the late answer goes to cleanup.
	unblock := make(chan struct{})
	cleaned := make(chan int, 1)
	began := time.Now()
	_, err = call(ctx, u, func() (int, error) {
		<-unblock
		return 9, nil
	}, func(v int, _ error) { cleaned <- v })
	if !errors.Is(err, errStalled) {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(began); took < testStall || took > 10*testStall {
		t.Errorf("gave up after %v", took)
	}
	if unavailable, _ := rq.state(); len(unavailable) != 1 || unavailable[0].DiskID != 4 {
		t.Errorf("unavailable %+v", unavailable)
	}

	// the request does not try that folder again.
	if _, err = call(ctx, u, func() (int, error) { return 1, nil }, nil); !errors.Is(err, errGone) {
		t.Errorf("after giving up: %v", err)
	}

	// another request waits for the only slot, then gives up.
	rq2 := s.newRequest(Lookup{Roots: []Root{{ID: 4, Dir: "/some/disk/"}}})
	ran := false
	began = time.Now()
	_, err = call(ctx, rq2.roots[0], func() (int, error) { ran = true; return 0, nil }, nil)
	if !errors.Is(err, errStalled) || ran {
		t.Errorf("slot wait: %v, ran %v", err, ran)
	}
	if took := time.Since(began); took < testStall || took > 10*testStall {
		t.Errorf("gave up after %v", took)
	}

	close(unblock)
	select {
	case v := <-cleaned:
		if v != 9 {
			t.Errorf("cleanup got %v", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup not called")
	}

	// the slot is free again.
	rq3 := s.newRequest(Lookup{Roots: []Root{{ID: 4, Dir: "/some/disk"}}})
	waitFor(t, "free slot", func() bool { return len(rq3.roots[0].gate.slots) == 0 })
	if v, err = call(ctx, rq3.roots[0], func() (int, error) { return 3, nil }, nil); v != 3 || err != nil {
		t.Errorf("%v %v", v, err)
	}

	// a cancelled request stops waiting at once, without giving up the
	// folder.
	cctx, cancel := context.WithCancel(ctx)
	block := make(chan struct{})
	defer close(block)
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()
	rq4 := s.newRequest(Lookup{Roots: []Root{{ID: 5, Dir: "/other/disk"}}})
	_, err = call(cctx, rq4.roots[0], func() (int, error) { <-block; return 0, nil }, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
	if unavailable, _ := rq4.state(); len(unavailable) != 0 {
		t.Errorf("cancel gave up the folder: %+v", unavailable)
	}
}

// A folder that is busy but answers is waited for, however long the queue
// for its slots: only a folder that makes no progress is given up.
func TestBusyFolderIsNotGivenUp(t *testing.T) {
	a := t.TempDir()
	for i := range 5 {
		put(t, a, t0.Add(time.Duration(i)*time.Minute), videoSegment(t, 3, 'a', nil))
	}

	f := newFakeFS()
	f.delay.Store(int64(10 * time.Millisecond)) // every call answers in 10 ms
	const stall = 150 * time.Millisecond
	s := newTestServer(t, roots(a), func(c *Config) {
		c.RootStall = stall
		c.ReadsPerRoot = 2
	})
	s.fs = f

	var wg sync.WaitGroup
	var given atomic.Int32
	var slowest atomic.Int64
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			began := time.Now()
			res, err := s.List(context.Background(), "cam1_hi", nil, nil)
			if err != nil || len(res.Spans) != 5 {
				t.Errorf("List %+v %v", res, err)
			}
			if len(res.Unavailable) != 0 {
				given.Add(1)
			}
			took := int64(time.Since(began))
			for {
				m := slowest.Load()
				if took <= m || slowest.CompareAndSwap(m, took) {
					break
				}
			}
		}()
	}
	wg.Wait()

	if n := given.Load(); n != 0 {
		t.Errorf("a busy folder that answers was given up in %d of 10 requests", n)
	}
	// the test means something only if some requests waited longer than
	// RootStall in all.
	if d := time.Duration(slowest.Load()); d <= stall {
		t.Errorf("slowest request took %v, not more than %v", d, stall)
	}
}

// Closing a file is a file operation too. On a folder that hangs with
// files open, the closes wait for a slot in one closer goroutine instead
// of each blocking in its own.
func TestClosesOnHungFolderUseTheSlots(t *testing.T) {
	a := t.TempDir()
	var paths []string
	for i := range 10 {
		paths = append(paths, put(t, a, t0.Add(time.Duration(i)*time.Minute), videoSegment(t, 3, 'a', nil)))
	}

	f := newFakeFS()
	s := stallServer(t, roots(a), f) // 2 slots
	rq := s.newRequest(Lookup{Roots: []Root{{ID: 1, Dir: a}}})
	u := rq.roots[0]
	ctx := context.Background()

	var files []*guardedFile
	for _, p := range paths {
		g, err := openGuarded(ctx, u, p, headerBlockSize)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, g)
	}
	waitFor(t, "free slots", func() bool { return len(u.gate.slots) == 0 })

	// the disk hangs with every file open.
	release := f.block(a)
	defer release()
	before := runtime.NumGoroutine()

	// two reads hang, then every file is closed.
	var wg sync.WaitGroup
	for _, g := range files[:2] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.ReadAt(make([]byte, 8), 0); !errors.Is(err, errStalled) && !errors.Is(err, errGone) {
				t.Errorf("read: %v", err)
			}
		}()
	}
	for _, g := range files {
		g.Close()
	}
	wg.Wait()

	time.Sleep(50 * time.Millisecond)
	if n := f.maxStuck.Load(); n > 2 {
		t.Errorf("%d calls stuck at once on one folder, limit 2", n)
	}
	// 2 stuck in the file system, and the closer waiting for a slot.
	if extra := runtime.NumGoroutine() - before; extra > 2+1 {
		t.Errorf("%d goroutines left behind", extra)
	}

	// once the disk answers, every file is closed.
	release()
	waitFor(t, "every file closed", func() bool { return f.closed.Load() == int32(len(files)) })
	waitFor(t, "closer done", func() bool {
		u.gate.mu.Lock()
		defer u.gate.mu.Unlock()
		return !u.gate.closerRunning && len(u.gate.toClose) == 0
	})
	waitFor(t, "free slots", func() bool { return len(u.gate.slots) == 0 })
}

// A request cancelled while a file operation hangs stops at once, without
// waiting for RootStall and without reporting the folder.
func TestCancelWhileReading(t *testing.T) {
	for _, op := range []string{"Lstat", "ReadDir", "Open", "ReadAt"} {
		for _, what := range []string{"list", "clip"} {
			t.Run(op+"/"+what, func(t *testing.T) {
				a := t.TempDir()
				put(t, a, t0, videoSegment(t, 3, 'a', nil))

				f := newFakeFS()
				release := f.blockOnly(op, a)
				defer release()

				s := newTestServer(t, roots(a), func(c *Config) { c.RootStall = 5 * time.Second })
				s.fs = f

				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				go func() {
					// cancel once a call hangs (or after 5 s, and fail).
					deadline := time.Now().Add(5 * time.Second)
					for f.inFlight.Load() == 0 && time.Now().Before(deadline) {
						time.Sleep(5 * time.Millisecond)
					}
					cancel()
				}()

				began := time.Now()
				var err error
				var unavailable []Unavailable
				if what == "list" {
					var res ListResult
					res, err = s.List(ctx, "cam1_hi", nil, nil)
					unavailable = res.Unavailable
				} else {
					var rep ClipReport
					rep, err = s.WriteClip(ctx, io.Discard, "cam1_hi", t0, 3*time.Second, ClipOptions{})
					unavailable = rep.Unavailable
				}
				if !errors.Is(err, context.Canceled) {
					t.Errorf("got %v", err)
				}
				if f.maxStuck.Load() == 0 {
					t.Errorf("no call hung on %s", op)
				}
				if took := time.Since(began); took > 2*time.Second {
					t.Errorf("took %v", took)
				}
				if len(unavailable) != 0 {
					t.Errorf("unavailable %+v", unavailable)
				}
			})
		}
	}
}

// From MediaMTX's TestParseSegmentsMaxParallel: /list reads up to
// maxParallelSegmentReads segments at once, and no more.
func TestListReadsSegmentsInParallel(t *testing.T) {
	a := t.TempDir()
	n := 4 * maxParallelSegmentReads
	for i := range n {
		put(t, a, t0.Add(time.Duration(i)*time.Minute), videoSegment(t, 3, 'a', nil))
	}

	f := newFakeFS()
	release := f.blockOnly("Open", a)
	defer release()

	s := newTestServer(t, roots(a), func(c *Config) { c.ReadsPerRoot = 4 * maxParallelSegmentReads })
	s.fs = f

	type answer struct {
		res ListResult
		err error
	}
	done := make(chan answer, 1)
	go func() {
		res, err := s.List(context.Background(), "cam1_hi", nil, nil)
		done <- answer{res, err}
	}()

	waitFor(t, "parallel reads", func() bool { return f.inFlight.Load() == maxParallelSegmentReads })
	time.Sleep(50 * time.Millisecond)
	if m := f.maxStuck.Load(); m != maxParallelSegmentReads {
		t.Errorf("%d reads at once, want %d", m, maxParallelSegmentReads)
	}

	release()
	ans := <-done
	if ans.err != nil || len(ans.res.Spans) != n || len(ans.res.Unavailable) != 0 {
		t.Errorf("got %d spans, %+v, %v", len(ans.res.Spans), ans.res.Unavailable, ans.err)
	}
}
