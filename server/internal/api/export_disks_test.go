package api

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// An install whose -recordings folder changed keeps the folder it
// recorded into before in the disk list. Before the disks are scanned
// (build step 5), that old disk being unplugged or wiped must not make
// every export refused, as the app does not ask for the rest yet: export
// from the disk in use works as it did with one folder. The disk in use
// not being connected still refuses it.
func TestExportWithAnOldDiskThatIsGone(t *testing.T) {
	et := newExportTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := et.api.Store
	// Disk 1 (the old folder) is wiped, Garage NAS (Disk 2) is not
	// connected, and the server records into the -recordings folder.
	if err := os.RemoveAll(et.diskA); err != nil {
		t.Fatal(err)
	}
	inUse := filepath.Join(t.TempDir(), "video")
	if err := media.MarkRecordingsDir(inUse); err != nil {
		t.Fatal(err)
	}
	if err := st.AddRecordingDisk(ctx, &store.RecordingDisk{Path: inUse, Origin: store.DiskFlag}); err != nil {
		t.Fatal(err)
	}
	et.put(t, inUse, exportT0, et.segment)
	cams, err := st.Cameras(ctx)
	if err != nil {
		t.Fatal(err)
	}
	disks := func() *media.Disks {
		t.Helper()
		d, err := media.NewDisks(ctx, media.DisksConfig{Store: st, DataDir: t.TempDir(), InUse: inUse, ServerID: "1111222233334444",
			Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		d.SetCameras(cams)
		d.Start(ctx)
		et.use(d.Lookup)
		return d
	}
	d := disks()
	for _, s := range d.DiskStatuses() {
		if s.InUse != (s.Path == inUse) || s.InUse != s.Writable() {
			t.Fatalf("statuses %+v", d.DiskStatuses())
		}
	}
	asked := exportPath(exportT0, exportT0.Add(time.Minute), "")
	if res, body := doAs(t, et.ts, et.op, "GET", asked, nil); res.StatusCode != http.StatusOK || len(body) == 0 ||
		res.Trailer.Get(ExportClipStartTrailer) != "2026-12-10T09:00:00Z" {
		t.Fatalf("export with an old disk gone: %d %s %v", res.StatusCode, body, res.Trailer)
	}

	// The disk in use loses its marker: it is not connected, so the time
	// may be on it.
	if err := os.Remove(filepath.Join(inUse, media.RecordingsMarker)); err != nil {
		t.Fatal(err)
	}
	disks()
	if res, body := doAs(t, et.ts, et.op, "GET", asked, nil); res.StatusCode != http.StatusConflict {
		t.Errorf("export with the disk in use gone: %d %s", res.StatusCode, body)
	}
}
