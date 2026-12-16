package api

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// exportTest is an API with one camera, its recordings read by the
// server's own recorded-video service from folders a test can change, an
// operator and a viewer.
type exportTest struct {
	api       *Server
	ts        *httptest.Server
	op, guard string
	// diskA is recording disk 1; Garage NAS is recording disk 2, at diskB.
	diskA, diskB string
	segment      []byte
	folders      atomic.Pointer[recordings.Folders]
}

// t0 is when the first recording of the export tests starts. The test
// segment lasts 2.9 seconds.
var exportT0 = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

func newExportTest(t *testing.T) *exportTest {
	t.Helper()
	et := &exportTest{api: newCameraAPI(t), diskA: t.TempDir(), diskB: t.TempDir()}
	ctx := context.Background()
	for _, d := range []*store.RecordingDisk{{Path: et.diskA, Origin: store.DiskFirst}, {Path: et.diskB, Origin: store.DiskApp, Label: "Garage NAS"}} {
		if err := et.api.Store.AddRecordingDisk(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if et.segment, err = os.ReadFile(filepath.Join("..", "media", "testdata", "segment.mp4")); err != nil {
		t.Fatal(err)
	}
	et.use(recordings.FixedRoots(recordings.Root{ID: 1, Dir: et.diskA}))
	rs, err := recordings.New(recordings.Config{
		Folders: func(ctx context.Context, path string, from, to time.Time) (recordings.Lookup, bool) {
			return (*et.folders.Load())(ctx, path, from, to)
		},
		Authorize: et.api.AllowVideo,
		Log:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	et.api.Recordings = rs
	et.ts = httptest.NewTLSServer(et.api.Handler())
	t.Cleanup(et.ts.Close)

	if res, body := do(t, et.ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add camera: %d %s", res.StatusCode, body)
	}
	doAs(t, et.ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	doAs(t, et.ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	et.guard = loginAs(t, et.ts, "guard", "viewer password 1")
	et.op = loginAs(t, et.ts, "op", "operator password 1")
	return et
}

// use makes the recorded-video service look for recordings with f.
func (et *exportTest) use(f recordings.Folders) { et.folders.Store(&f) }

// put writes data as camera 1's main-stream recording starting at at.
func (et *exportTest) put(t *testing.T, dir string, at time.Time, data []byte) {
	t.Helper()
	folder := filepath.Join(dir, "cam1_hi")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	at = at.UTC()
	name := fmt.Sprintf("%s-%06dZ.mp4", at.Format("2006-01-02_15-04-05"), at.Nanosecond()/1000)
	if err := os.WriteFile(filepath.Join(folder, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func exportPath(from, to time.Time, extra string) string {
	return "/api/v1/cameras/1/export?start=" + from.Format(time.RFC3339Nano) + "&end=" + to.Format(time.RFC3339Nano) + extra
}

// auditOf returns the newest audit entry with the action.
func auditOf(t *testing.T, s *Server, action string) *store.AuditEntry {
	t.Helper()
	entries, err := s.Store.AuditLog(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Action == action {
			return &e
		}
	}
	return nil
}

// verified returns the export record of a file with this SHA-256.
func (et *exportTest) verified(t *testing.T, sum string) store.Export {
	t.Helper()
	res, body := doAs(t, et.ts, et.op, "GET", "/api/v1/exports/verify?sha256="+sum, nil)
	var out struct {
		Matches []store.Export `json:"matches"`
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || len(out.Matches) != 1 {
		t.Fatalf("verify: %d %s", res.StatusCode, body)
	}
	return out.Matches[0]
}

// An export reads the recordings in the server itself: the recorded-video
// service is not listening on any port here. It joins a short break in
// the recording, and its trailers, audit entry and export record say what
// the file really covers and where its gaps are.
func TestExportClip(t *testing.T) {
	et := newExportTest(t)
	api, ts, op := et.api, et.ts, et.op
	t0 := exportT0
	// The recorder started again 5 seconds after the first recording
	// ended.
	et.put(t, et.diskA, t0, et.segment)
	et.put(t, et.diskA, t0.Add(7900*time.Millisecond), et.segment)

	if res, _ := doAs(t, ts, et.guard, "GET", exportPath(t0, t0.Add(time.Minute), ""), nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer export: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, op, "GET", exportPath(t0, t0.Add(90*time.Second), ""), nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "video/mp4" || len(body) < 2*len(et.segment)-2000 {
		t.Fatalf("export: %d %s, %d bytes", res.StatusCode, res.Header.Get("Content-Type"), len(body))
	}
	if cd := res.Header.Get("Content-Disposition"); !strings.Contains(cd, ".mp4") {
		t.Errorf("Content-Disposition: %q", cd)
	}
	// Go's client takes the Trailer header into res.Trailer's keys.
	for _, name := range []string{"Amax-Sha256", "Amax-Bytes", "Amax-Clip-Start", "Amax-Clip-End", "Amax-Gaps"} {
		if _, ok := res.Trailer[name]; !ok {
			t.Errorf("trailer %s not declared: %v", name, res.Trailer)
		}
	}
	if _, ok := res.Trailer[ExportGapsMoreTrailer]; ok {
		t.Errorf("%s sent for a clip with one gap", ExportGapsMoreTrailer)
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	gap := "2026-12-10T09:00:02.9Z/2026-12-10T09:00:07.9Z"
	for name, want := range map[string]string{
		ExportSHA256Trailer:    hash,
		ExportBytesTrailer:     strconv.Itoa(len(body)),
		ExportClipStartTrailer: "2026-12-10T09:00:00Z",
		ExportClipEndTrailer:   "2026-12-10T09:00:10.8Z",
		ExportGapsTrailer:      gap,
	} {
		if got := res.Trailer.Get(name); got != want {
			t.Errorf("trailer %s: %q, want %q", name, got, want)
		}
	}
	e := auditOf(t, api, "export")
	want := "camera 1 2026-12-10T09:00:00Z to 2026-12-10T09:00:10.8Z (hi), " + strconv.Itoa(len(body)) + " bytes, sha256 " + hash +
		"; asked 2026-12-10T09:00:00Z to 2026-12-10T09:01:30Z; gaps 2026-12-10T09:00:02.9Z to 2026-12-10T09:00:07.9Z"
	if e == nil || e.Actor != "op" || e.Target != want {
		t.Errorf("audit: %+v\nwant target %s", e, want)
	}
	// The export is audited as an export, not as recorded video watched.
	if v := auditOf(t, api, VideoPlayback); v != nil {
		t.Errorf("export audited as watched: %+v", v)
	}

	// The export record keeps what the file covers, what was asked and the
	// gaps; it can be checked by its SHA-256, in any letter case.
	rec := et.verified(t, strings.ToUpper(hash))
	if !rec.Start.Equal(t0) || !rec.End.Equal(t0.Add(10800*time.Millisecond)) || !rec.AskedStart.Equal(t0) || !rec.AskedEnd.Equal(t0.Add(90*time.Second)) ||
		len(rec.Gaps) != 1 || !rec.Gaps[0].From.Equal(t0.Add(2900*time.Millisecond)) || !rec.Gaps[0].To.Equal(t0.Add(7900*time.Millisecond)) ||
		rec.By != "op" || rec.Bytes != int64(len(body)) || rec.Stream != "hi" {
		t.Errorf("export record %+v", rec)
	}

	// A clip that covers just what was asked has no "asked" and no gaps.
	res, body = doAs(t, ts, op, "GET", exportPath(t0, t0.Add(2900*time.Millisecond), ""), nil)
	if res.StatusCode != http.StatusOK || res.Trailer.Get(ExportClipEndTrailer) != "2026-12-10T09:00:02.9Z" || res.Trailer.Get(ExportGapsTrailer) != "" {
		t.Fatalf("one recording: %d, trailers %v", res.StatusCode, res.Trailer)
	}
	sum = sha256.Sum256(body)
	if e := auditOf(t, api, "export"); e == nil || e.Target != "camera 1 2026-12-10T09:00:00Z to 2026-12-10T09:00:02.9Z (hi), "+strconv.Itoa(len(body))+" bytes, sha256 "+hex.EncodeToString(sum[:]) {
		t.Errorf("audit: %+v", e)
	}
	if rec := et.verified(t, hex.EncodeToString(sum[:])); rec.Gaps == nil || len(rec.Gaps) != 0 || !rec.AskedEnd.Equal(rec.End) {
		t.Errorf("export record %+v", rec)
	}

	// Checking exports, as before.
	other := sha256.Sum256([]byte("changed"))
	if res, body := doAs(t, ts, op, "GET", "/api/v1/exports/verify?sha256="+hex.EncodeToString(other[:]), nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"matches":[]`) {
		t.Errorf("verify changed file: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, op, "GET", "/api/v1/exports/verify?sha256=abc", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("verify bad hash: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, et.guard, "GET", "/api/v1/exports/verify?sha256="+hash, nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("viewer verify: %d", res.StatusCode)
	}
	// An operator limited to other cameras doesn't see this camera's export.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "op2", "password": "operator password 2", "role": "operator",
		"camera_access": map[string]any{"groups": []string{"Elsewhere"}}})
	op2 := loginAs(t, ts, "op2", "operator password 2")
	if _, body := doAs(t, ts, op2, "GET", "/api/v1/exports/verify?sha256="+hash, nil); !strings.Contains(string(body), `"matches":[]`) {
		t.Errorf("limited verify: %s", body)
	}
	if res, _ := doAs(t, ts, op2, "GET", exportPath(t0, t0.Add(time.Minute), ""), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("limited export: %d", res.StatusCode)
	}

	for name, path := range map[string]string{
		"too long":    exportPath(t0, t0.Add(3*time.Hour), ""),
		"backwards":   exportPath(t0, t0.Add(-time.Minute), ""),
		"bad time":    "/api/v1/cameras/1/export?start=noon&end=later",
		"bad stream":  exportPath(t0, t0.Add(time.Minute), "&stream=mid"),
		"bad partial": exportPath(t0, t0.Add(time.Minute), "&partial=maybe"),
	} {
		if res, _ := doAs(t, ts, op, "GET", path, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	if res, _ := doAs(t, ts, op, "GET", strings.Replace(exportPath(t0, t0.Add(time.Minute), ""), "/1/", "/9/", 1), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown camera: %d", res.StatusCode)
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, extra := range []string{"", "&stream=lo"} {
		if res, body := doAs(t, ts, op, "GET", exportPath(old, old.Add(time.Minute), extra), nil); res.StatusCode != http.StatusNotFound ||
			string(body) != `{"error":"nothing was recorded in that time"}`+"\n" {
			t.Errorf("nothing recorded%s: %d %s", extra, res.StatusCode, body)
		}
	}
	// A recording that can't be read is not "nothing recorded".
	broken := t0.Add(time.Hour)
	et.put(t, et.diskA, broken, []byte("not a recording"))
	if res, body := doAs(t, ts, op, "GET", exportPath(broken, broken.Add(time.Minute), ""), nil); res.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(body), "The recordings in that time can't be read.") {
		t.Errorf("unreadable recording: %d %s", res.StatusCode, body)
	}

	// Without the recorded-video service there is nothing to read from.
	api.Recordings = nil
	if res, _ := doAs(t, ts, op, "GET", exportPath(t0, t0.Add(time.Minute), ""), nil); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("without recordings: %d", res.StatusCode)
	}
}

// Part of the time on a disk that can't be read stops the export with
// 409, naming the disk, unless the app asks for the rest; then the time
// left out is among the gaps, and the audit says which disk was left out.
func TestExportDiskUnavailable(t *testing.T) {
	et := newExportTest(t)
	ts, op, t0 := et.ts, et.op, exportT0
	et.put(t, et.diskA, t0, et.segment)
	et.put(t, et.diskA, t0.Add(7900*time.Millisecond), et.segment)
	onDisk2 := func(from, to time.Time) {
		et.use(func(context.Context, string, time.Time, time.Time) (recordings.Lookup, bool) {
			return recordings.Lookup{Roots: []recordings.Root{{ID: 1, Dir: et.diskA}}, Unavailable: []recordings.Unavailable{{DiskID: 2, From: from, To: to}}}, true
		})
	}
	// Disk 2 holds the camera's video from 09:00:20 to 09:40.
	onDisk2(t0.Add(20*time.Second), t0.Add(40*time.Minute))
	asked := exportPath(t0, t0.Add(time.Minute), "")

	res, body := doAs(t, ts, op, "GET", asked, nil)
	var refused struct {
		Error string `json:"error"`
		Code  string `json:"code"`
		Disks []struct {
			ID    int64      `json:"id"`
			Label string     `json:"label"`
			From  *time.Time `json:"from"`
			To    *time.Time `json:"to"`
		} `json:"disks"`
	}
	if res.StatusCode != http.StatusConflict || json.Unmarshal(body, &refused) != nil || refused.Code != "disk_unavailable" ||
		refused.Error != "Part of this time is on “Garage NAS”, which is not connected." || len(refused.Disks) != 1 ||
		refused.Disks[0].ID != 2 || refused.Disks[0].Label != "Garage NAS" ||
		refused.Disks[0].From == nil || !refused.Disks[0].From.Equal(t0.Add(20*time.Second)) || refused.Disks[0].To == nil || !refused.Disks[0].To.Equal(t0.Add(time.Minute)) {
		t.Fatalf("refused: %d %s", res.StatusCode, body)
	}
	if e := auditOf(t, et.api, "export"); e != nil {
		t.Errorf("a refused export audited: %+v", e)
	}

	// The app asks for the rest.
	res, body = doAs(t, ts, op, "GET", asked+"&partial=1", nil)
	gaps := "2026-12-10T09:00:02.9Z/2026-12-10T09:00:07.9Z, 2026-12-10T09:00:20Z/2026-12-10T09:01:00Z"
	if res.StatusCode != http.StatusOK || res.Trailer.Get(ExportGapsTrailer) != gaps || res.Trailer.Get(ExportClipEndTrailer) != "2026-12-10T09:00:10.8Z" {
		t.Fatalf("partial: %d, trailers %v", res.StatusCode, res.Trailer)
	}
	sum := sha256.Sum256(body)
	if e := auditOf(t, et.api, "export"); e == nil || !strings.HasSuffix(e.Target,
		"; asked 2026-12-10T09:00:00Z to 2026-12-10T09:01:00Z; gaps 2026-12-10T09:00:02.9Z to 2026-12-10T09:00:07.9Z, 2026-12-10T09:00:20Z to 2026-12-10T09:01:00Z; left out: Garage NAS (not connected)") {
		t.Errorf("audit: %+v", e)
	}
	if rec := et.verified(t, hex.EncodeToString(sum[:])); len(rec.Gaps) != 2 || !rec.Gaps[1].From.Equal(t0.Add(20*time.Second)) || !rec.Gaps[1].To.Equal(t0.Add(time.Minute)) {
		t.Errorf("export record %+v", rec)
	}

	// Where on the disk the video is isn't known: all the asked time
	// outside the clip may be on it.
	onDisk2(time.Time{}, time.Time{})
	res, _ = doAs(t, ts, op, "GET", asked+"&partial=1", nil)
	if want := "2026-12-10T09:00:02.9Z/2026-12-10T09:00:07.9Z, 2026-12-10T09:00:10.8Z/2026-12-10T09:01:00Z"; res.StatusCode != http.StatusOK || res.Trailer.Get(ExportGapsTrailer) != want {
		t.Errorf("unknown span: %d, gaps %q, want %q", res.StatusCode, res.Trailer.Get(ExportGapsTrailer), want)
	}

	// Two disks; one is no longer in the list.
	et.use(func(context.Context, string, time.Time, time.Time) (recordings.Lookup, bool) {
		return recordings.Lookup{Roots: []recordings.Root{{ID: 1, Dir: et.diskA}}, Unavailable: []recordings.Unavailable{{DiskID: 7}, {DiskID: 2}}}, true
	})
	if res, body := doAs(t, ts, op, "GET", asked, nil); res.StatusCode != http.StatusConflict ||
		!strings.Contains(string(body), `"error":"Part of this time is on “Garage NAS” and “Disk 7”, which are not connected."`) ||
		!strings.Contains(string(body), `"disks":[{"id":2,"label":"Garage NAS"},{"id":7,"label":"Disk 7"}]`) {
		t.Errorf("two disks: %d %s", res.StatusCode, body)
	}

	// Nothing that can be read: 404, which says why.
	et.use(func(context.Context, string, time.Time, time.Time) (recordings.Lookup, bool) {
		return recordings.Lookup{Unavailable: []recordings.Unavailable{{DiskID: 2}}}, true
	})
	if res, body := doAs(t, ts, op, "GET", asked+"&partial=1", nil); res.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(body), "Nothing recorded in that time can be read: it may be on “Garage NAS”, which is not connected.") {
		t.Errorf("nothing readable: %d %s", res.StatusCode, body)
	}

	// The one recordings folder of today's servers, not connected: the
	// recorded-video service reports it by its disk number.
	gone := filepath.Join(et.diskB, "not-mounted")
	et.use(recordings.FixedRoots(recordings.Root{ID: 1, Dir: gone}))
	if res, body := doAs(t, ts, op, "GET", asked, nil); res.StatusCode != http.StatusConflict ||
		!strings.Contains(string(body), `"error":"Part of this time is on “Disk 1”, which is not connected."`) ||
		!strings.Contains(string(body), `"disks":[{"id":1,"label":"Disk 1"}]`) {
		t.Errorf("folder not connected: %d %s", res.StatusCode, body)
	}
	if res, body := doAs(t, ts, op, "GET", asked+"&partial=1", nil); res.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(body), "it may be on “Disk 1”") {
		t.Errorf("folder not connected, partial: %d %s", res.StatusCode, body)
	}
	// A folder that is not one of the recording disks.
	et.use(recordings.FixedRoots(recordings.Root{ID: 0, Dir: gone}))
	if res, body := doAs(t, ts, op, "GET", asked, nil); res.StatusCode != http.StatusConflict ||
		!strings.Contains(string(body), `"error":"Part of this time is in the recordings folder, which can't be read now."`) ||
		!strings.Contains(string(body), `"disks":[{"id":0,"label":"Recordings folder"}]`) {
		t.Errorf("folder without a disk number: %d %s", res.StatusCode, body)
	}

	// A disk can stop answering between the list and the clip: the
	// recorded-video service looks for the folders once for each.
	var calls atomic.Int32
	thenUse := func(second recordings.Lookup) {
		calls.Store(0)
		et.use(func(context.Context, string, time.Time, time.Time) (recordings.Lookup, bool) {
			if calls.Add(1) == 1 {
				return recordings.Lookup{Roots: []recordings.Root{{ID: 1, Dir: et.diskA}}}, true
			}
			return second, true
		})
	}
	// The folder that could be read is gone by the clip, and Garage NAS
	// can't be read: nothing was sent, so the answer still says why.
	gone2 := recordings.Lookup{Unavailable: []recordings.Unavailable{{DiskID: 2}}}
	thenUse(gone2)
	if res, body := doAs(t, ts, op, "GET", asked, nil); res.StatusCode != http.StatusConflict || calls.Load() != 2 ||
		!strings.Contains(string(body), `"error":"Part of this time is on “Garage NAS”, which is not connected."`) ||
		!strings.Contains(string(body), `"code":"disk_unavailable"`) {
		t.Errorf("gone after the list: %d %s (%d lookups)", res.StatusCode, body, calls.Load())
	}
	thenUse(gone2)
	if res, body := doAs(t, ts, op, "GET", asked+"&partial=1", nil); res.StatusCode != http.StatusNotFound || calls.Load() != 2 ||
		!strings.Contains(string(body), "Nothing recorded in that time can be read: it may be on “Garage NAS”, which is not connected.") {
		t.Errorf("gone after the list, partial: %d %s (%d lookups)", res.StatusCode, body, calls.Load())
	}
	// The folder still reads, but Garage NAS, which holds the time from
	// 09:00:30, stops answering by the clip: the clip is sent, without
	// partial=1, and its time is among the gaps and left out in the audit.
	thenUse(recordings.Lookup{Roots: []recordings.Root{{ID: 1, Dir: et.diskA}},
		Unavailable: []recordings.Unavailable{{DiskID: 2, From: t0.Add(30 * time.Second), To: t0.Add(40 * time.Minute)}}})
	res, body = doAs(t, ts, op, "GET", asked, nil)
	gaps = "2026-12-10T09:00:02.9Z/2026-12-10T09:00:07.9Z, 2026-12-10T09:00:30Z/2026-12-10T09:01:00Z"
	if res.StatusCode != http.StatusOK || calls.Load() != 2 || res.Trailer.Get(ExportGapsTrailer) != gaps {
		t.Fatalf("stopped answering after the list: %d, trailers %v (%d lookups)", res.StatusCode, res.Trailer, calls.Load())
	}
	sum = sha256.Sum256(body)
	if e := auditOf(t, et.api, "export"); e == nil || !strings.Contains(e.Target, hex.EncodeToString(sum[:])) || !strings.HasSuffix(e.Target,
		"; gaps 2026-12-10T09:00:02.9Z to 2026-12-10T09:00:07.9Z, 2026-12-10T09:00:30Z to 2026-12-10T09:01:00Z; left out: Garage NAS (not connected)") {
		t.Errorf("audit: %+v", e)
	}
	// The same file as the partial export above: the newest record is this one.
	if list, err := et.api.Store.ExportsWithHash(context.Background(), hex.EncodeToString(sum[:])); err != nil || len(list) == 0 ||
		len(list[len(list)-1].Gaps) != 2 || !list[len(list)-1].Gaps[1].From.Equal(t0.Add(30*time.Second)) || !list[len(list)-1].Gaps[1].To.Equal(t0.Add(time.Minute)) {
		t.Errorf("export records %+v %v", list, err)
	}
}

// A recording that can't be read part way through an export ends the
// clip cleanly, as /get does, and the trailers, audit and export record
// say where it ends. Before, the recording server's /get broke off the
// transfer; since step 3a of the recording disks work it ended cleanly,
// but the export was recorded as covering all the time asked for.
func TestExportUnreadableEndsClipCleanly(t *testing.T) {
	et := newExportTest(t)
	t0 := exportT0
	et.put(t, et.diskA, t0, et.segment)
	et.put(t, et.diskA, t0.Add(5*time.Second), []byte("not a recording"))
	et.put(t, et.diskA, t0.Add(9*time.Second), et.segment)

	res, body := doAs(t, et.ts, et.op, "GET", exportPath(t0, t0.Add(30*time.Second), ""), nil)
	sum := sha256.Sum256(body)
	if res.StatusCode != http.StatusOK || res.Trailer.Get(ExportSHA256Trailer) != hex.EncodeToString(sum[:]) ||
		res.Trailer.Get(ExportClipEndTrailer) != "2026-12-10T09:00:02.9Z" || res.Trailer.Get(ExportGapsTrailer) != "" {
		t.Fatalf("export: %d, trailers %v", res.StatusCode, res.Trailer)
	}
	if e := auditOf(t, et.api, "export"); e == nil || !strings.HasSuffix(e.Target, "; asked 2026-12-10T09:00:00Z to 2026-12-10T09:00:30Z") {
		t.Errorf("audit: %+v", e)
	}
	if rec := et.verified(t, hex.EncodeToString(sum[:])); !rec.End.Equal(t0.Add(2900*time.Millisecond)) || !rec.AskedEnd.Equal(t0.Add(30*time.Second)) {
		t.Errorf("export record %+v", rec)
	}
}

// An export whose time starts in a break (the camera was off) starts at
// the first recording after it, as the list shows, instead of answering
// that nothing was recorded. Before, it answered 404, as MediaMTX's /get
// does when no recording covers the start. The clip's start says where it
// begins, so the leading stretch is not among the gaps.
func TestExportStartsInBreak(t *testing.T) {
	et := newExportTest(t)
	t0 := exportT0
	et.put(t, et.diskA, t0, et.segment)
	et.put(t, et.diskA, t0.Add(20*time.Second), et.segment)

	// Asked from 10 s, in the break between 2.9 s and 20 s.
	res, body := doAs(t, et.ts, et.op, "GET", exportPath(t0.Add(10*time.Second), t0.Add(40*time.Second), ""), nil)
	if res.StatusCode != http.StatusOK || len(body) < len(et.segment)-2000 {
		t.Fatalf("export: %d %s", res.StatusCode, body)
	}
	if got := res.Trailer.Get(ExportClipStartTrailer); got != "2026-12-10T09:00:20Z" {
		t.Errorf("clip start %q, want the recording after the break", got)
	}
	if got := res.Trailer.Get(ExportClipEndTrailer); got != "2026-12-10T09:00:22.9Z" {
		t.Errorf("clip end %q", got)
	}
	if got := res.Trailer.Get(ExportGapsTrailer); got != "" {
		t.Errorf("gaps %q, want none", got)
	}
	sum := sha256.Sum256(body)
	if rec := et.verified(t, hex.EncodeToString(sum[:])); !rec.Start.Equal(t0.Add(20*time.Second)) || !rec.AskedStart.Equal(t0.Add(10*time.Second)) {
		t.Errorf("export record %+v", rec)
	}
	if e := auditOf(t, et.api, "export"); e == nil || !strings.HasSuffix(e.Target, "; asked 2026-12-10T09:00:10Z to 2026-12-10T09:00:40Z") {
		t.Errorf("audit: %+v", e)
	}

	// A time with no recording at all is still 404.
	if res, body := doAs(t, et.ts, et.op, "GET", exportPath(t0.Add(5*time.Second), t0.Add(15*time.Second), ""), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("nothing recorded: %d %s", res.StatusCode, body)
	}
}

// brokenConn stands for a client that goes away after the first bytes.
type brokenConn struct {
	header http.Header
	writes int
	got    []byte
}

func (b *brokenConn) Header() http.Header { return b.header }
func (b *brokenConn) WriteHeader(int)     {}
func (b *brokenConn) Write(p []byte) (int, error) {
	b.writes++
	if b.writes > 1 {
		return 0, errors.New("connection reset by peer")
	}
	b.got = append(b.got, p...)
	return len(p), nil
}

// smallSendBuffer gives the connections it accepts a small send buffer,
// so a client that stops reading holds up the server's writes soon.
type smallSendBuffer struct{ net.Listener }

func (l smallSendBuffer) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(4 << 10)
	}
	return c, err
}

// recordingFilesOpen counts the files under dir this process has open,
// where the system says (Linux); -1 where it can't tell.
func recordingFilesOpen(t *testing.T, dir string) int {
	t.Helper()
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1
	}
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	n := 0
	for _, fd := range fds {
		if to, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name())); err == nil && strings.HasPrefix(to, dir+string(filepath.Separator)) {
			n++
		}
	}
	return n
}

// An app that stops reading an export but keeps the connection open (a
// phone app suspended part way, a laptop gone to sleep) doesn't hold the
// export and the recording files it has open for ever: a write that waits
// longer than exportWriteTimeout fails, the files are closed, so they can
// be deleted, and the export is audited as export.incomplete.
func TestExportStalledClientTimesOut(t *testing.T) {
	et := newExportTest(t)
	t0 := exportT0
	for i := range 60 {
		et.put(t, et.diskA, t0.Add(time.Duration(i)*3*time.Second), et.segment)
	}
	was := exportWriteTimeout
	exportWriteTimeout = 300 * time.Millisecond
	t.Cleanup(func() { exportWriteTimeout = was })

	handlerDone := make(chan struct{}, 1)
	h := et.api.Handler()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { handlerDone <- struct{}{} }()
		h.ServeHTTP(w, r)
	}))
	ts.Listener = smallSendBuffer{ts.Listener}
	ts.StartTLS()
	t.Cleanup(ts.Close)

	raw, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.(*net.TCPConn).SetReadBuffer(4 << 10)
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	conn := tls.Client(raw, &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"})
	defer conn.Close()
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: amaxvms\r\nAuthorization: Bearer %s\r\n\r\n", exportPath(t0, t0.Add(3*time.Minute), ""), et.op)
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(status, "HTTP/1.1 200 ") {
		t.Fatalf("status: %q %v", status, err)
	}
	// The app reads no more, and keeps the connection open. The write
	// that times out ends the clip; net/http then closes the connection,
	// and crypto/tls gives its goodbye to the app 5 seconds.
	select {
	case <-handlerDone:
	case <-time.After(15 * time.Second):
		t.Fatalf("a stalled export still runs after 15 s; %d recording file(s) open", recordingFilesOpen(t, et.diskA))
	}
	if n := recordingFilesOpen(t, et.diskA); n > 0 {
		t.Errorf("%d recording file(s) still open after a stalled export ended", n)
	}
	if e := auditOf(t, et.api, "export.incomplete"); e == nil || e.Actor != "op" || !strings.HasPrefix(e.Target, "camera 1 2026-12-10T09:00:00Z to ") {
		t.Errorf("audit: %+v", e)
	}
	if e := auditOf(t, et.api, "export"); e != nil {
		t.Errorf("a stalled export audited as whole: %+v", e)
	}
}

// An export the client stops half-way is still in the audit log, as
// export.incomplete: the footage partly left the system. The answer is
// broken off, and no export is recorded.
func TestExportCutOffIsAudited(t *testing.T) {
	et := newExportTest(t)
	t0 := exportT0
	et.put(t, et.diskA, t0, et.segment)
	et.put(t, et.diskA, t0.Add(7900*time.Millisecond), et.segment)

	req := httptest.NewRequest("GET", exportPath(t0, t0.Add(time.Minute), ""), nil)
	req.Header.Set("Authorization", "Bearer "+et.op)
	conn := &brokenConn{header: http.Header{}}
	func() {
		defer func() {
			if p := recover(); p != http.ErrAbortHandler {
				t.Errorf("the answer was not broken off: %v", p)
			}
		}()
		et.api.Handler().ServeHTTP(conn, req)
	}()
	if len(conn.got) == 0 {
		t.Fatal("nothing was sent")
	}
	e := auditOf(t, et.api, "export.incomplete")
	if e == nil || e.Actor != "op" || !strings.HasPrefix(e.Target, "camera 1 2026-12-10T09:00:00Z to ") ||
		!strings.Contains(e.Target, " "+strconv.Itoa(len(conn.got))+" bytes, ") {
		t.Errorf("audit: %+v (%d bytes sent)", e, len(conn.got))
	}
	if e := auditOf(t, et.api, "export"); e != nil {
		t.Errorf("a cut-off export audited as whole: %+v", e)
	}
	sum := sha256.Sum256(conn.got)
	if list, err := et.api.Store.ExportsWithHash(context.Background(), hex.EncodeToString(sum[:])); err != nil || len(list) != 0 {
		t.Errorf("a cut-off export recorded: %+v %v", list, err)
	}
}

// A clip with very many gaps lists the first 40 in Amax-Gaps, so the
// trailers fit in the 4 KB Go's own HTTP client reads, and says how many
// more; the audit names 10.
func TestClipGapsAndAuditText(t *testing.T) {
	t0 := exportT0
	rep := recordings.ClipReport{From: t0, To: t0.Add(time.Hour)}
	for i := range 150 {
		at := t0.Add(time.Duration(i+1) * 20 * time.Second)
		rep.Joined = append(rep.Joined, recordings.Gap{From: at, To: at.Add(3 * time.Second)})
	}
	// A disk that may hold the time just before the clip's first frame and
	// the last half second: too little to count.
	rep.Unavailable = []recordings.Unavailable{{DiskID: 2, From: t0.Add(-time.Minute), To: t0.Add(time.Hour + 500*time.Millisecond)}}
	gaps := clipGaps(t0.Add(-30*time.Second), t0.Add(time.Hour+500*time.Millisecond), rep)
	if len(gaps) != 151 || !gaps[0].From.Equal(t0.Add(-30*time.Second)) || !gaps[0].To.Equal(t0) || !gaps[150].From.Equal(t0.Add(3000*time.Second)) {
		t.Fatalf("gaps: %d, first %+v, last %+v", len(gaps), gaps[0], gaps[len(gaps)-1])
	}
	// Overlapping gaps are merged.
	rep2 := recordings.ClipReport{From: t0.Add(10 * time.Second), To: t0.Add(20 * time.Second),
		Joined:      []recordings.Gap{{From: t0.Add(12 * time.Second), To: t0.Add(14 * time.Second)}},
		Unavailable: []recordings.Unavailable{{DiskID: 2}, {DiskID: 3, From: t0.Add(-time.Hour), To: t0.Add(5 * time.Second)}}}
	if got := formatGaps(clipGaps(t0, t0.Add(30*time.Second), rep2)); got != "2026-12-10T09:00:00Z/2026-12-10T09:00:10Z, 2026-12-10T09:00:12Z/2026-12-10T09:00:14Z, 2026-12-10T09:00:20Z/2026-12-10T09:00:30Z" {
		t.Errorf("merged: %s", got)
	}

	target := exportTarget(1, "lo", t0, t0.Add(time.Hour), rep, 5, "ab", gaps, []unavailableDisk{{ID: 2, Label: "Disk 2"}, {ID: 3, Label: "Shed"}})
	if !strings.HasPrefix(target, "camera 1 2026-12-10T09:00:00Z to 2026-12-10T10:00:00Z (lo), 5 bytes, sha256 ab; gaps 2026-12-10T08:59:30Z to 2026-12-10T09:00:00Z, ") ||
		!strings.HasSuffix(target, " and 141 more; left out: Disk 2 (not connected), Shed (not connected)") || strings.Contains(target, "asked") ||
		strings.Count(target, " to ") != 11 {
		t.Errorf("audit text: %s", target)
	}

	// Over the network, with times to the microsecond, as recordings are
	// named: Go's client reads all the trailers.
	et := newExportTest(t)
	for i := range 120 {
		et.put(t, et.diskA, t0.Add(time.Duration(i)*5123457*time.Microsecond), et.segment)
	}
	res, body := doAs(t, et.ts, et.op, "GET", exportPath(t0, t0.Add(11*time.Minute), ""), nil)
	sum := sha256.Sum256(body)
	listed := strings.Count(res.Trailer.Get(ExportGapsTrailer), "/")
	if res.StatusCode != http.StatusOK || res.Trailer.Get(ExportSHA256Trailer) != hex.EncodeToString(sum[:]) || listed != maxTrailerGaps ||
		res.Trailer.Get(ExportGapsMoreTrailer) != "79" {
		t.Errorf("many gaps: %d, %d listed, %q more; %v", res.StatusCode, listed, res.Trailer.Get(ExportGapsMoreTrailer), res.Trailer)
	}
	if e := auditOf(t, et.api, "export"); e == nil || !strings.Contains(e.Target, " and 109 more") {
		t.Errorf("audit: %+v", e)
	}
	if rec := et.verified(t, hex.EncodeToString(sum[:])); len(rec.Gaps) != 119 {
		t.Errorf("export record has %d gaps", len(rec.Gaps))
	}
}
