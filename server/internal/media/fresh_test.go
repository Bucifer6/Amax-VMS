package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// segment writes a segment of stream path on disk that started at start
// and was last written at mod.
func (pt *planTest) segment(d *store.RecordingDisk, path string, start, mod time.Time) string {
	pt.t.Helper()
	p := filepath.Join(d.Path, path, start.UTC().Format("2006-01-02_15-04-05")+"-000000Z.mp4")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		pt.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		pt.t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		pt.t.Fatal(err)
	}
	return p
}

// fresh moves the clock on by after, runs the freshness check and waits
// for it.
func (pt *planTest) fresh(after time.Duration) {
	pt.advance(after)
	pt.d.freshPass(context.Background())
	waitFor(pt.t, func() bool {
		pt.d.mu.Lock()
		defer pt.d.mu.Unlock()
		for _, busy := range pt.d.plan.freshBusy {
			if busy {
				return false
			}
		}
		return true
	})
}

func (pt *planTest) notRecording() map[string]NotRecording { return pt.d.PlanStatus().NotRecording }

// A stream whose newest file stops growing is stale after 60 seconds
// (120 on a network disk), and its disk is probed at once (section 4.4).
func TestFreshness(t *testing.T) {
	for _, network := range []bool{false, true} {
		t.Run(map[bool]string{false: "local", true: "network"}[network], func(t *testing.T) {
			a := &store.RecordingDisk{Origin: store.DiskFirst, Network: network}
			pt := newPlanTest(t, a)
			pt.ready = map[string]bool{"cam1_hi": true}
			pt.d.UseMedia(context.Background(), pt.media)
			pt.homeIs("cam1_hi", a.ID, a.ID, MoveNew)
			limit := freshLimit
			if network {
				limit = freshNetLimit
			}
			t0 := pt.now()
			pt.segment(a, "cam1_hi", t0, t0)
			pt.fresh(0)
			// It grows.
			pt.segment(a, "cam1_hi", t0, t0.Add(50*time.Second))
			pt.fresh(limit + time.Second)
			if nr := pt.notRecording(); len(nr) != 0 {
				t.Fatalf("growing: %v", nr)
			}
			// It stops: stale once the limit has passed since it last grew.
			pt.advance(50*time.Second + limit - 2*time.Second - pt.now().Sub(t0))
			pt.fresh(0)
			if nr := pt.notRecording(); len(nr) != 0 {
				t.Fatalf("just under the limit: %v", nr)
			}
			before := pt.probes(a)
			pt.fresh(2 * time.Second)
			nr := pt.notRecording()["cam1_hi"]
			if nr.DiskID != a.ID || nr.Disk != "Disk 1" || !nr.Since.Equal(t0.Add(50*time.Second)) || nr.Stuck {
				t.Fatalf("stale: %+v", pt.notRecording())
			}
			waitFor(t, func() bool { return pt.probes(a) > before })
			// Recording again.
			pt.segment(a, "cam1_hi", pt.now(), pt.now())
			pt.fresh(time.Second)
			if nr := pt.notRecording(); len(nr) != 0 {
				t.Fatalf("recording again: %v", nr)
			}
		})
	}
}

// A stream whose camera sends no video, or that is not to record now, is
// not checked.
func TestFreshnessSkipsStreamsThatNeedNotRecord(t *testing.T) {
	a := &store.RecordingDisk{Origin: store.DiskFirst}
	pt := newPlanTest(t, a)
	pt.ready = map[string]bool{}
	pt.d.UseMedia(context.Background(), pt.media)
	pt.fresh(0)
	pt.fresh(5 * time.Minute)
	if nr := pt.notRecording(); len(nr) != 0 {
		t.Fatalf("no video from the cameras: %v", nr)
	}
}
