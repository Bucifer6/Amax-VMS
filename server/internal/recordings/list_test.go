package recordings

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

var t0 = time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.UTC)

func put(t *testing.T, root string, start time.Time, data []byte) string {
	t.Helper()
	p := filepath.Join(root, "cam1_hi", segName(start))
	writeFile(t, p, data)
	return p
}

func TestListMergesRootsInTimeOrder(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()

	// one recorder run spread over two disks, then a second run.
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	put(t, b, t0.Add(4*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamA, 2, 4*time.Second)))
	put(t, a, t0.Add(8*time.Second), videoSegment(t, 4, 'c', mtxiBox(testStreamA, 3, 8*time.Second)))
	put(t, b, t0.Add(100*time.Second), videoSegment(t, 2, 'd', mtxiBox(testStreamB, 1, 0)))

	s := newTestServer(t, roots(a, b), nil)
	got := decodeList(t, do(t, s, "GET", listURL("path", "cam1_hi"), nil))

	if len(got) != 2 {
		t.Fatalf("got %d spans: %+v", len(got), got)
	}
	if !got[0].Start.Equal(t0) || got[0].Duration != 12 {
		t.Errorf("first span %+v", got[0])
	}
	if !got[1].Start.Equal(t0.Add(100*time.Second)) || got[1].Duration != 2 {
		t.Errorf("second span %+v", got[1])
	}

	// the same through List.
	res, err := s.List(context.Background(), "cam1_hi", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Spans) != 2 || res.Spans[0].Duration != 12*time.Second || len(res.Unavailable) != 0 || res.Skipped != 0 {
		t.Errorf("List %+v", res)
	}
}

func TestListLegacySegmentsAcrossRoots(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	put(t, b, t0.Add(4*time.Second), videoSegment(t, 4, 'b', nil))

	s := newTestServer(t, roots(a, b), nil)
	got := decodeList(t, do(t, s, "GET", listURL("path", "cam1_hi"), nil))
	if len(got) != 1 || got[0].Duration != 8 {
		t.Errorf("got %+v", got)
	}
}

func TestListSameNameInTwoRootsCountsOnce(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()

	// the copy on b is larger (the copy on a was cut short).
	put(t, a, t0, videoSegment(t, 2, 'a', nil))
	pb := put(t, b, t0, videoSegment(t, 5, 'b', nil))

	s := newTestServer(t, roots(a, b), nil)
	got := decodeList(t, do(t, s, "GET", listURL("path", "cam1_hi"), nil))
	if len(got) != 1 || got[0].Duration != 5 {
		t.Fatalf("got %+v", got)
	}

	rq := s.newRequest(Lookup{Roots: []Root{{ID: 1, Dir: a}, {ID: 2, Dir: b}}})
	segs, err := s.findSegments(context.Background(), rq, "cam1_hi", nil, nil)
	if err != nil || len(segs) != 1 || segs[0].path != pb {
		t.Fatalf("segments %v %v", segs, err)
	}

	// same size: the earlier root wins.
	c, d := t.TempDir(), t.TempDir()
	pc := put(t, c, t0, videoSegment(t, 3, 'c', nil))
	put(t, d, t0, videoSegment(t, 3, 'd', nil))
	rq = s.newRequest(Lookup{Roots: []Root{{ID: 1, Dir: c}, {ID: 2, Dir: d}}})
	segs, err = s.findSegments(context.Background(), rq, "cam1_hi", nil, nil)
	if err != nil || len(segs) != 1 || segs[0].path != pc {
		t.Fatalf("segments %v %v", segs, err)
	}

	// and the clip has each sample once.
	var buf bytes.Buffer
	rep, err := s.WriteClip(context.Background(), &buf, "cam1_hi", t0, 10*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := tags(clipSamples(t, buf.Bytes())[1]); got != "b0 b1 b2 b3 b4" {
		t.Errorf("clip samples %s", got)
	}
	if rep.Stop != "end" {
		t.Errorf("stop %q", rep.Stop)
	}
}

func TestListTwoSegmentsInTheSameSecondAreBothKept(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()

	// two runs that start in the same second: 0.1 s and 0.6 s, 0.4 s each.
	s1 := time.Date(2008, 11, 7, 11, 22, 0, 100000000, time.UTC)
	s2 := time.Date(2008, 11, 7, 11, 22, 0, 600000000, time.UTC)
	put(t, a, s1, makeVideo(t, 4, 9000, 1, 'a', mtxiBox(testStreamA, 1, 0)))
	put(t, b, s2, makeVideo(t, 4, 9000, 1, 'b', mtxiBox(testStreamB, 1, 0)))

	s := newTestServer(t, roots(a, b), nil)
	got := decodeList(t, do(t, s, "GET", listURL("path", "cam1_hi"), nil))
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if !got[0].Start.Equal(s1) || !got[1].Start.Equal(s2) {
		t.Errorf("starts %v %v", got[0].Start, got[1].Start)
	}
	if got[0].Duration != 0.4 || got[1].Duration != 0.4 {
		t.Errorf("durations %v %v", got[0].Duration, got[1].Duration)
	}
}

func TestListMicrosecondsAndZonesAcrossRoots(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	plus := time.FixedZone("myzone", 5400)
	s1 := time.Date(2008, 11, 7, 11, 22, 0, 1000, plus)          // 09:52:00.000001Z
	s2 := time.Date(2008, 11, 7, 9, 52, 30, 999999000, time.UTC) // 09:52:30.999999Z
	put(t, a, s1, videoSegment(t, 2, 'a', mtxiBox(testStreamA, 1, 0)))
	put(t, b, s2, videoSegment(t, 2, 'b', mtxiBox(testStreamB, 1, 0)))

	s := newTestServer(t, roots(a, b), nil)
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	got := decodeList(t, ans)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if !bytes.Contains(ans.body, []byte(`"start":"2008-11-07T11:22:00.000001+01:30"`)) {
		t.Errorf("first start not in its own zone with microseconds: %s", ans.body)
	}
	if !bytes.Contains(ans.body, []byte(`"start":"2008-11-07T09:52:30.999999Z"`)) {
		t.Errorf("second start: %s", ans.body)
	}
}

func TestListExactStartDuplicatesCountOnce(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()

	// the same instant written with two zones: two names, one start.
	same := t0.In(time.FixedZone("myzone", 3600))
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	put(t, b, same, videoSegment(t, 3, 'b', nil))
	if segName(t0) == segName(same) {
		t.Fatal("names must differ")
	}

	s := newTestServer(t, roots(a, b), nil)
	got := decodeList(t, do(t, s, "GET", listURL("path", "cam1_hi"), nil))
	if len(got) != 1 || got[0].Duration != 3 {
		t.Fatalf("got %+v", got)
	}

	var buf bytes.Buffer
	if _, err := s.WriteClip(context.Background(), &buf, "cam1_hi", t0, 3*time.Second, ClipOptions{}); err != nil {
		t.Fatal(err)
	}
	// MediaMTX's selection starts from the last segment at the start; the
	// copy before it is not written as well.
	if got := tags(clipSamples(t, buf.Bytes())[1]); got != "b0 b1 b2" {
		t.Errorf("clip samples %s", got)
	}

	// the same start with other tracks is not a copy.
	c := t.TempDir()
	put(t, c, same, avSegment(t))
	s2 := newTestServer(t, roots(a, c), nil)
	if got := decodeList(t, do(t, s2, "GET", listURL("path", "cam1_hi"), nil)); len(got) != 2 {
		t.Errorf("got %+v", got)
	}
}

func TestListMissingRootIsUnavailable(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	missing := filepath.Join(t.TempDir(), "not-mounted")

	s := newTestServer(t, roots(a, missing), nil)
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if got := decodeList(t, ans); len(got) != 1 {
		t.Errorf("got %+v", got)
	}
	if h := ans.header.Get("Amax-Unavailable"); h != "2" {
		t.Errorf("Amax-Unavailable %q", h)
	}

	// only the missing root: 404, still reported.
	s = newTestServer(t, roots(missing), nil)
	ans = do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if ans.status != http.StatusNotFound || ans.header.Get("Amax-Unavailable") != "1" {
		t.Errorf("status %d, Amax-Unavailable %q", ans.status, ans.header.Get("Amax-Unavailable"))
	}
	if string(ans.body) != `{"status":"error","error":"no recording segments found"}` {
		t.Errorf("body %s", ans.body)
	}

	res, err := s.List(context.Background(), "cam1_hi", nil, nil)
	if !errors.Is(err, ErrNotFound) || len(res.Unavailable) != 1 || res.Unavailable[0].DiskID != 1 {
		t.Errorf("List %+v %v", res, err)
	}
}

func TestListMissingPathFolderHoldsNothing(t *testing.T) {
	a := t.TempDir() // exists, but has no cam1_hi folder
	s := newTestServer(t, roots(a), nil)
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if ans.status != http.StatusNotFound {
		t.Errorf("status %d", ans.status)
	}
	if ans.header.Get("Amax-Unavailable") != "" {
		t.Errorf("a missing path folder is not a missing disk")
	}
}

func TestListUnreadableRootIsUnavailable(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	put(t, b, t0.Add(time.Minute), videoSegment(t, 3, 'b', nil))

	f := newFakeFS()
	f.refused[b] = fs.ErrPermission

	s := newTestServer(t, roots(a, b), nil)
	s.fs = f

	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	got := decodeList(t, ans)
	if len(got) != 1 || !got[0].Start.Equal(t0) {
		t.Errorf("got %+v", got)
	}
	if h := ans.header.Get("Amax-Unavailable"); h != "2" {
		t.Errorf("Amax-Unavailable %q", h)
	}
}

func TestListLookupUnavailableIsReported(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))

	from := time.Date(2008, 11, 7, 10, 0, 0, 0, time.FixedZone("x", 3600))
	to := time.Date(2008, 11, 7, 12, 0, 0, 500, time.UTC)
	folders := func(_ context.Context, path string, _, _ time.Time) (Lookup, bool) {
		return Lookup{
			Roots:       []Root{{ID: 1, Dir: a}},
			Unavailable: []Unavailable{{DiskID: 7, From: from, To: to}, {DiskID: 9}},
		}, path == "cam1_hi"
	}

	s := newTestServer(t, folders, nil)
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), map[string]string{"Origin": "https://app.example"})
	decodeList(t, ans)
	want := "7;from=2008-11-07T09:00:00Z;to=2008-11-07T12:00:00.0000005Z, 9"
	if h := ans.header.Get("Amax-Unavailable"); h != want {
		t.Errorf("Amax-Unavailable %q, want %q", h, want)
	}
	if h := ans.header.Get("Access-Control-Expose-Headers"); h != "Amax-Unavailable, Amax-Skipped" {
		t.Errorf("Access-Control-Expose-Headers %q", h)
	}
}

func TestListSkipsUnreadableSegments(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	bad := put(t, a, t0.Add(10*time.Second), []byte("this is not a video"))

	var mu sync.Mutex
	var skipped []Skipped
	s := newTestServer(t, roots(a), func(c *Config) {
		c.OnSkipped = func(sk Skipped) {
			mu.Lock()
			defer mu.Unlock()
			skipped = append(skipped, sk)
		}
	})

	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if got := decodeList(t, ans); len(got) != 1 || got[0].Duration != 3 {
		t.Errorf("got %+v", got)
	}
	if h := ans.header.Get("Amax-Skipped"); h != "1" {
		t.Errorf("Amax-Skipped %q", h)
	}

	mu.Lock()
	if len(skipped) != 1 || skipped[0].File != bad || skipped[0].Reason != "header" || skipped[0].RootID != 1 || skipped[0].Err == nil {
		t.Errorf("skipped %+v", skipped)
	}
	mu.Unlock()

	// asked again: still skipped and counted, but reported only once per
	// 10 minutes.
	ans = do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if ans.header.Get("Amax-Skipped") != "1" {
		t.Errorf("second Amax-Skipped %q", ans.header.Get("Amax-Skipped"))
	}
	mu.Lock()
	if len(skipped) != 1 {
		t.Errorf("reported %d times", len(skipped))
	}
	mu.Unlock()

	// 11 minutes later it is reported again.
	s.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	mu.Lock()
	if len(skipped) != 2 {
		t.Errorf("reported %d times after the quiet period", len(skipped))
	}
	mu.Unlock()
}

func TestListAllSegmentsUnreadableIs404(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, []byte("garbage"))
	put(t, a, t0.Add(10*time.Second), nil)

	s := newTestServer(t, roots(a), nil)
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if ans.status != http.StatusNotFound {
		t.Fatalf("status %d: %s", ans.status, ans.body)
	}
	if ans.header.Get("Amax-Skipped") != "2" {
		t.Errorf("Amax-Skipped %q", ans.header.Get("Amax-Skipped"))
	}
}

func TestListSkipsSegmentThatCannotBeOpened(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	p := put(t, a, t0.Add(10*time.Second), videoSegment(t, 3, 'b', nil))

	f := newFakeFS()
	f.failOpen[p] = fs.ErrPermission

	var got []Skipped
	s := newTestServer(t, roots(a), func(c *Config) { c.OnSkipped = func(sk Skipped) { got = append(got, sk) } })
	s.fs = f

	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if l := decodeList(t, ans); len(l) != 1 {
		t.Errorf("got %+v", l)
	}
	if len(got) != 1 || got[0].Reason != "open" || !errors.Is(got[0].Err, fs.ErrPermission) {
		t.Errorf("skipped %+v", got)
	}
	if ans.header.Get("Amax-Unavailable") != "" {
		t.Error("one file is not a disk")
	}
}

func TestListHalfWrittenSegmentIsLeftOut(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))

	// the segment being written: init written, no part yet.
	full := videoSegment(t, 3, 'b', nil)
	moovAt := int(boxSize(full[0:4]))
	initOnly := full[:moovAt+int(boxSize(full[moovAt:moovAt+4]))]
	put(t, a, t0.Add(3*time.Second), initOnly)

	s := newTestServer(t, roots(a), nil)
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if got := decodeList(t, ans); len(got) != 1 || got[0].Duration != 3 {
		t.Errorf("got %+v", got)
	}
}

func TestListMtxiVersionOneIsSkipped(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', mtxiBox(testStreamA, 1, 0)))

	b := videoSegment(t, 3, 'b', mtxiBox(testStreamA, 2, 3*time.Second))
	i := bytes.Index(b, []byte("mtxi"))
	if i < 0 {
		t.Fatal("no mtxi box")
	}
	b[i+4] = 1 // version
	put(t, a, t0.Add(3*time.Second), b)

	var got []Skipped
	s := newTestServer(t, roots(a), func(c *Config) { c.OnSkipped = func(sk Skipped) { got = append(got, sk) } })
	ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil)
	if l := decodeList(t, ans); len(l) != 1 || l[0].Duration != 3 {
		t.Errorf("got %+v", l)
	}
	if ans.header.Get("Amax-Skipped") != "1" {
		t.Errorf("Amax-Skipped %q", ans.header.Get("Amax-Skipped"))
	}
	if len(got) != 1 || got[0].Reason != "version" {
		t.Errorf("skipped %+v", got)
	}
}

func TestListReadsOnlyPlainFilesInThePathFolder(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))

	// a folder named like a segment, a segment in a subfolder, and a
	// symbolic link to a segment: none is read.
	if err := os.MkdirAll(filepath.Join(a, "cam1_hi", segName(t0.Add(time.Hour))), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(a, "cam1_hi"), t0.Add(2*time.Hour), videoSegment(t, 3, 'x', nil))
	other := filepath.Join(t.TempDir(), "elsewhere.mp4")
	writeFile(t, other, videoSegment(t, 3, 'y', nil))
	if err := os.Symlink(other, filepath.Join(a, "cam1_hi", segName(t0.Add(3*time.Hour)))); err != nil {
		t.Skip("no symbolic links here:", err)
	}

	s := newTestServer(t, roots(a), nil)
	if got := decodeList(t, do(t, s, "GET", listURL("path", "cam1_hi"), nil)); len(got) != 1 {
		t.Errorf("got %+v", got)
	}

	// a path folder that is a symbolic link is not read either.
	b := t.TempDir()
	if err := os.Symlink(filepath.Join(a, "cam1_hi"), filepath.Join(b, "cam1_hi")); err != nil {
		t.Fatal(err)
	}
	s = newTestServer(t, roots(b), nil)
	if ans := do(t, s, "GET", listURL("path", "cam1_hi"), nil); ans.status != http.StatusNotFound {
		t.Errorf("status %d", ans.status)
	}
}

func TestListErrors(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	s := newTestServer(t, roots(a), nil)
	ctx := context.Background()

	if _, err := s.List(ctx, "../cam1_hi", nil, nil); !errors.Is(err, ErrBadPath) {
		t.Errorf("bad path: %v", err)
	}
	_, err := s.List(ctx, "cam2_hi", nil, nil)
	if !errors.Is(err, ErrNotConfigured) || err.Error() != "path 'cam2_hi' is not configured" {
		t.Errorf("not configured: %v", err)
	}
	late := t0.Add(time.Hour)
	if _, err := s.List(ctx, "cam1_hi", &late, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("after the end: %v", err)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.List(cctx, "cam1_hi", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestListTrimsToStartAndEnd(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	put(t, b, t0.Add(4*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamA, 2, 4*time.Second)))

	s := newTestServer(t, roots(a, b), nil)
	start, end := t0.Add(2*time.Second), t0.Add(6500*time.Millisecond)
	res, err := s.List(context.Background(), "cam1_hi", &start, &end)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Spans) != 1 || !res.Spans[0].Start.Equal(start) || res.Spans[0].Duration != 4500*time.Millisecond {
		t.Errorf("spans %+v", res.Spans)
	}
}

func TestFixedRoots(t *testing.T) {
	f := FixedRoots(Root{ID: 1, Dir: "/a"}, Root{ID: 2, Dir: "/b"})
	l, ok := f(context.Background(), "cam1_hi", time.Time{}, time.Time{})
	if !ok || len(l.Roots) != 2 || l.Roots[1].Dir != "/b" {
		t.Errorf("cam1_hi: %+v %v", l, ok)
	}
	l.Roots[0].Dir = "/changed"
	if l2, _ := f(context.Background(), "cam1_lo", time.Time{}, time.Time{}); l2.Roots[0].Dir != "/a" {
		t.Error("callers can change FixedRoots' list")
	}
	for _, p := range []string{"cam1_hi/sub", "group/cam1", "cam1", "../cam1_hi"} {
		if _, ok := f(context.Background(), p, time.Time{}, time.Time{}); ok {
			t.Errorf("%q served", p)
		}
	}

	// through HTTP, a nested path is "not configured".
	s := newTestServer(t, FixedRoots(Root{ID: 1, Dir: t.TempDir()}), nil)
	ans := do(t, s, "GET", listURL("path", "cam1_hi/sub"), nil)
	if ans.status != http.StatusBadRequest || string(ans.body) != `{"status":"error","error":"path 'cam1_hi/sub' is not configured"}` {
		t.Errorf("%d %s", ans.status, ans.body)
	}
}

func TestListPathTraversalIsRefused(t *testing.T) {
	root := t.TempDir()
	put(t, root, t0, videoSegment(t, 3, 'a', nil))

	// Folders that would serve anything: the path rules must still hold.
	everything := func(_ context.Context, _ string, _, _ time.Time) (Lookup, bool) {
		return Lookup{Roots: []Root{{ID: 1, Dir: filepath.Join(root, "cam1_hi")}}}, true
	}
	s := newTestServer(t, everything, nil)

	for _, p := range []string{
		"group/../cam1", "../x", "..", "/abs", "cam1_hi/..", "cam1_hi/../..",
		`..\x`, `cam1_hi\..\..`, "./cam1_hi", "a//b", "cam1_hi/", "",
	} {
		for _, target := range []string{
			listURL("path", p),
			getURL("path", p, "start", t0.Format(time.RFC3339Nano), "duration", "3"),
		} {
			ans := do(t, s, "GET", target, nil)
			if p == "a//b" {
				// passes the name rules, and holds nothing.
				if ans.status != http.StatusNotFound {
					t.Errorf("%s: %d %s", target, ans.status, ans.body)
				}
				continue
			}
			if ans.status != http.StatusBadRequest || !bytes.Contains(ans.body, []byte("invalid path name")) {
				t.Errorf("%s: %d %s", target, ans.status, ans.body)
			}
		}
	}

	if _, err := s.List(context.Background(), "..", nil, nil); !errors.Is(err, ErrBadPath) {
		t.Errorf("List: %v", err)
	}
	var buf bytes.Buffer
	if _, err := s.WriteClip(context.Background(), &buf, "../cam1_hi", t0, time.Second, ClipOptions{}); !errors.Is(err, ErrBadPath) {
		t.Errorf("WriteClip: %v", err)
	}
}

func TestReadableDropsCopiesOnly(t *testing.T) {
	v := &fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}}
	av := &fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack(), audioTrack()}}
	later := t0.Add(time.Second)

	got := readable([]*parsedSegment{
		{start: t0, init: v},
		nil, // skipped
		{start: t0, init: av},
		{start: t0, init: v}, // copy of the first, after another one
		{start: later, init: v},
		{start: later.Add(time.Microsecond), init: v}, // not a copy: a microsecond later
	})
	if len(got) != 4 {
		t.Fatalf("got %d", len(got))
	}
	if got[0].init != v || got[1].init != av || !got[2].start.Equal(later) || !got[3].start.Equal(later.Add(time.Microsecond)) {
		t.Errorf("got %+v", got)
	}
}
