package media

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The add-time shared-space test (section 4.5 of
// docs/product/recording-disks-design.md): a folder whose free space is
// within 1 GiB of a listed disk's, and that no volume id ties to it, gets
// a file of 512 MiB written and deleted. If the listed disk's free space
// rises when the file goes, the two share their space.
const spaceTestFile = ".amaxvms-space-test"

// The test's numbers; tests make them small.
var (
	// spaceTestSize is what the test writes.
	spaceTestSize int64 = 512 << 20
	// spaceTestSeen: the new folder's free space has moved by this much
	// once the file is written, or deleted.
	spaceTestSeen int64 = 384 << 20
	// spaceTestShared: the listed disk's free space rose by at least this
	// much when the file went, so they share their space.
	spaceTestShared int64 = 256 << 20
	// spaceTestNeed is the free space the new folder needs for the test,
	// and spaceTestNear how close two disks' free space must be for it.
	spaceTestNeed uint64 = 2 << 30
	spaceTestNear uint64 = 1 << 30
	// spaceTestWait is how long the free space may take to show the
	// change (ZFS and NAS volumes are late), looked at every
	// spaceTestPoll.
	spaceTestWait = 10 * time.Second
	spaceTestPoll = 250 * time.Millisecond
	// pauseWait is how long the test waits for a turn of the listed
	// disk's upkeep that is running.
	pauseWait = 30 * time.Second
	// spaceTestBudget is how long the whole test of one listed disk may
	// take once its upkeep is paused: the write of the file (slow on a
	// USB disk or a NAS), the two waits for the free space, and the
	// delete. A disk that has not answered by then is taken as not
	// connected, and the listed disk's upkeep runs again at once.
	spaceTestBudget = 90 * time.Second
)

// The test's file calls; tests replace them.
var (
	spaceTestWrite = func(name string, size int64) error {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		buf := make([]byte, 1<<20)
		if _, err := rand.Read(buf); err != nil {
			f.Close()
			return err
		}
		for left := size; left > 0 && err == nil; left -= int64(len(buf)) {
			_, err = f.Write(buf[:min(int64(len(buf)), left)])
		}
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
	spaceTestRemove = os.Remove
)

// sharesSpace runs the write-and-delete test of the new folder dir
// against the listed disk other, whose storage guard and retention wait
// meanwhile (so that they free no space during it). It reports whether
// the two share their free space. It writes nothing, and reports false,
// when dir has less than 2 GiB free. The first look at dir waits at most
// probeWait, and the test spaceTestBudget: a disk that does not answer
// in time gives errNoAnswer, and the listed disk's upkeep runs again
// then, even while the test is still stuck in the disk.
func (d *Disks) sharesSpace(ctx context.Context, dir string, other store.RecordingDisk) (bool, error) {
	first, err := adminWait(ctx, func() (volumeSpace, error) { return d.fs.Space(dir) })
	if err != nil {
		return false, err
	}
	if first.Free < spaceTestNeed {
		d.log.Info("the new recording disk has too little free space for the shared-space test; the server checks it while it records", "dir", dir)
		return false, nil
	}
	resume := d.pauseUpkeep(ctx, other.ID)
	defer resume()
	tctx, cancel := context.WithCancel(ctx)
	defer cancel() // a test still stuck in the disk stops waiting
	type result struct {
		shares bool
		err    error
	}
	done := make(chan result, 1)
	go func() {
		shares, err := d.spaceTest(tctx, dir, other)
		done <- result{shares, err}
	}()
	t := time.NewTimer(spaceTestBudget)
	defer t.Stop()
	select {
	case r := <-done:
		return r.shares, r.err
	case <-t.C:
		d.log.Warn("the shared-space test of a new recording disk did not end in time", "dir", dir, "other", other.Path, "within", spaceTestBudget)
		return false, fmt.Errorf("%w within %s", errNoAnswer, spaceTestBudget)
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// spaceTest is the write-and-delete test of sharesSpace, with the listed
// disk's upkeep paused. It deletes its file whatever happens, once the
// disk lets it.
func (d *Disks) spaceTest(ctx context.Context, dir string, other store.RecordingDisk) (bool, error) {
	space := func(p string) (int64, error) {
		s, err := d.fs.Space(p)
		return int64(s.Free), err
	}
	// waitFor waits until the new folder's free space has moved by
	// spaceTestSeen as ok says, at most spaceTestWait.
	waitFor := func(ok func(free int64) bool) {
		deadline := time.Now().Add(spaceTestWait)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			if f, err := space(dir); err == nil && ok(f) {
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(spaceTestPoll):
			}
		}
	}
	newBefore, err := space(dir)
	if err != nil {
		return false, err
	}
	name := filepath.Join(dir, spaceTestFile)
	if err := spaceTestWrite(name, spaceTestSize); err != nil {
		spaceTestRemove(name)
		return false, err
	}
	waitFor(func(f int64) bool { return newBefore-f >= spaceTestSeen })
	newFull, err := space(dir)
	if err != nil {
		spaceTestRemove(name)
		return false, err
	}
	otherFull, err := space(other.Path)
	if err != nil {
		spaceTestRemove(name)
		return false, err
	}
	if err := spaceTestRemove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	// Other writing can only lower free space, never raise it: a rise of
	// the listed disk's when the file goes is the file's.
	waitFor(func(f int64) bool { return f-newFull >= spaceTestSeen })
	otherAfter, err := space(other.Path)
	if err != nil {
		return false, err
	}
	return otherAfter-otherFull >= spaceTestShared, ctx.Err()
}

// pauseUpkeep keeps disk id's storage guard and retention from starting,
// and waits at most pauseWait for a turn that is running to end. The
// function it returns lets them run again.
func (d *Disks) pauseUpkeep(ctx context.Context, id int64) func() {
	d.mu.Lock()
	d.paused[id]++
	d.mu.Unlock()
	deadline := time.Now().Add(pauseWait)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		d.mu.Lock()
		wk := d.work[id]
		busy := wk != nil && wk.busy
		d.mu.Unlock()
		if !busy {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(spaceTestPoll):
		}
	}
	return func() {
		d.mu.Lock()
		if d.paused[id]--; d.paused[id] <= 0 {
			delete(d.paused, id)
		}
		d.mu.Unlock()
	}
}
