package media

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// dog runs a look of the watchdog and waits for its reads.
func (pt *planTest) dog() {
	pt.d.watchdogPass(context.Background())
	waitFor(pt.t, func() bool {
		pt.d.mu.Lock()
		defer pt.d.mu.Unlock()
		return len(pt.d.plan.dogBusy) == 0
	})
}

// A stream that left a failing disk and has written nothing on its new
// one 45 seconds later restarts MediaMTX, once in 10 minutes; streams
// stuck again within that time are reported as not recording instead
// (section 4.6).
func TestWatchdogRestartsOnceInTenMinutes(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt := newPlanTest(t, a, b)
	pt.space(a, 100<<30, 6<<30) // full: every stream goes to Disk 2
	pt.probe(10 * time.Second)
	pt.d.UseMedia(context.Background(), pt.media)
	pt.homeIs("cam1_hi", b.ID, b.ID, MoveNew)
	pt.space(a, 1<<40, 800<<30)

	// Disk 2 fails (state error): its streams move.
	pt.fs.set(b.Path, func(fd *fakeDisk) { fd.probeErr = errors.New("input/output error") })
	pt.probe(10 * time.Second)
	if s := pt.status(b.ID); s.State != DiskError {
		t.Fatalf("Disk 2 %+v", s)
	}
	pt.pass(0)
	pt.homeIs("cam1_hi", a.ID, b.ID, MoveError)
	moved := pt.now()
	// cam1_lo starts on Disk 1; the others write nothing.
	pt.segment(a, "cam1_lo", moved, moved.Add(10*time.Second))

	dog := func(after time.Duration) {
		pt.advance(after)
		pt.dog()
	}
	dog(dogWait - time.Second)
	if n := pt.media.restarted(); n != 0 {
		t.Fatalf("restarted %d times before 45 seconds", n)
	}
	dog(time.Second)
	if n := pt.media.restarted(); n != 1 {
		t.Fatalf("restarted %d times, want once for cam1_hi and cam2_hi", n)
	}
	if nr := pt.notRecording(); len(nr) != 0 {
		t.Errorf("not recording: %v", nr)
	}
	dog(dogEvery)
	if n := pt.media.restarted(); n != 1 {
		t.Fatalf("restarted %d times", n)
	}

	// Another stream stuck after a move within 10 minutes: no restart.
	pt.d.mu.Lock()
	pt.d.plan.dog["cam1_hi"] = dogMove{to: a.ID, at: pt.now()}
	pt.d.mu.Unlock()
	dog(dogWait)
	if n := pt.media.restarted(); n != 1 {
		t.Fatalf("restarted %d times within 10 minutes", n)
	}
	nr := pt.notRecording()["cam1_hi"]
	if !nr.Stuck || nr.DiskID != a.ID {
		t.Fatalf("not recording: %+v", pt.notRecording())
	}

	// Ten minutes after the restart, it may restart again.
	pt.advance(restartEvery)
	pt.d.mu.Lock()
	pt.d.plan.dog["cam2_hi"] = dogMove{to: a.ID, at: pt.now()}
	pt.d.mu.Unlock()
	dog(dogWait)
	if n := pt.media.restarted(); n != 2 {
		t.Fatalf("restarted %d times, want 2", n)
	}
}

// The watchdog reads each disk's folders in a goroutine of its own: a
// disk whose folder does not answer holds up neither the plan passes,
// which a change asks for, nor another disk's streams (section 4.6).
func TestWatchdogDiskThatHangs(t *testing.T) {
	checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	b := &store.RecordingDisk{Origin: store.DiskApp, SpaceChecked: &checked}
	pt := newPlanTest(t, a, b)
	pt.d.UseMedia(context.Background(), pt.media)

	hang := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hang) }) }
	t.Cleanup(release)
	entered := make(chan struct{}, 8)
	read := dogReadDir
	dogReadDir = func(dir string) ([]os.DirEntry, error) {
		if strings.HasPrefix(dir, b.Path) {
			entered <- struct{}{}
			<-hang
		}
		return read(dir)
	}
	t.Cleanup(func() { dogReadDir = read })

	// cam1_hi moved to Disk 2, whose folder hangs; cam1_lo to Disk 1, where
	// it writes nothing either.
	moved := pt.now()
	pt.d.mu.Lock()
	pt.d.homes["cam1_hi"] = store.StreamHome{Path: "cam1_hi", DiskID: b.ID}
	pt.d.homes["cam1_lo"] = store.StreamHome{Path: "cam1_lo", DiskID: a.ID}
	pt.d.plan.dog["cam1_hi"] = dogMove{to: b.ID, at: moved}
	pt.d.plan.dog["cam1_lo"] = dogMove{to: a.ID, at: moved}
	pt.d.mu.Unlock()

	pt.advance(dogWait)
	short := dogEvery
	dogEvery = 10 * time.Millisecond
	t.Cleanup(func() { dogEvery = short })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { pt.d.runPlanner(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	<-entered

	// Disk 1's stream is looked at: MediaMTX restarts for it.
	waitFor(t, func() bool { return pt.media.restarted() == 1 })
	// A change still runs a plan pass.
	n := len(pt.media.homes)
	pt.d.Replan()
	waitFor(t, func() bool {
		pt.media.mu.Lock()
		defer pt.media.mu.Unlock()
		return len(pt.media.homes) > n
	})
	// Another stream moved onto Disk 2 waits while the read hangs: later
	// looks do not read Disk 2 again, nor drop the stream.
	pt.d.mu.Lock()
	pt.d.homes["cam2_hi"] = store.StreamHome{Path: "cam2_hi", DiskID: b.ID}
	pt.d.plan.dog["cam2_hi"] = dogMove{to: b.ID, at: moved}
	pt.d.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	select {
	case <-entered:
		t.Fatal("Disk 2's folder read again while the first read hangs")
	default:
	}
	pt.d.mu.Lock()
	_, waiting := pt.d.plan.dog["cam2_hi"]
	pt.d.mu.Unlock()
	if !waiting {
		t.Fatal("cam2_hi dropped while Disk 2's read hangs")
	}
	release()
	<-entered // cam2_hi's look, once the first read returned
	waitFor(t, func() bool {
		pt.d.mu.Lock()
		defer pt.d.mu.Unlock()
		return len(pt.d.plan.dogBusy) == 0 && len(pt.d.plan.dog) == 0
	})
	if n := pt.media.restarted(); n != 1 {
		t.Errorf("restarted %d times, want once", n)
	}
}
