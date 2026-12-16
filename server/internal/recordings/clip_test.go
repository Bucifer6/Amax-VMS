package recordings

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

const sec = 90000 // one second in the video time scale

func dtsList(samples []outSample) []uint64 {
	out := make([]uint64, len(samples))
	for i, s := range samples {
		out[i] = s.dts
	}
	return out
}

func increasing(v []uint64) bool {
	for i := 1; i < len(v); i++ {
		if v[i] <= v[i-1] {
			return false
		}
	}
	return true
}

func getClip(t *testing.T, s *Server, start time.Time, d time.Duration, opt ClipOptions) ([]byte, ClipReport, error) {
	t.Helper()
	var buf bytes.Buffer
	rep, err := s.WriteClip(context.Background(), &buf, "cam1_hi", start, d, opt)
	if rep.Bytes != int64(buf.Len()) {
		t.Errorf("report says %d bytes, %d written", rep.Bytes, buf.Len())
	}
	return buf.Bytes(), rep, err
}

func TestGetAcrossRootsStopsAtRecorderRestart(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	put(t, b, t0.Add(4*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamA, 2, 4*time.Second)))
	put(t, a, t0.Add(9*time.Second), videoSegment(t, 4, 'c', mtxiBox(testStreamB, 1, 0)))

	s := newTestServer(t, roots(a, b), nil)
	ans := do(t, s, "GET", getURL("path", "cam1_hi", "start", t0.Format(time.RFC3339Nano), "duration", "20"), nil)
	if ans.status != http.StatusOK {
		t.Fatalf("status %d: %s", ans.status, ans.body)
	}
	if ans.header.Get("Content-Type") != "video/mp4" || ans.header.Get("Accept-Ranges") != "none" {
		t.Errorf("headers %v", ans.header)
	}
	v := clipSamples(t, ans.body)[1]
	if got := tags(v); got != "a0 a1 a2 a3 b0 b1 b2 b3" {
		t.Errorf("samples %s", got)
	}
	if got := dtsList(v); got[7] != 7*sec || !increasing(got) {
		t.Errorf("DTS %v", got)
	}

	// WriteClip says why it stopped.
	_, rep, err := getClip(t, s, t0, 20*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stop != "gap" || !rep.StopAt.Equal(t0.Add(8*time.Second)) {
		t.Errorf("stop %q at %v", rep.Stop, rep.StopAt)
	}
	if !rep.From.Equal(t0) || !rep.To.Equal(t0.Add(8*time.Second)) || len(rep.Joined) != 0 {
		t.Errorf("report %+v", rep)
	}
}

func TestWriteClipJoinsShortGap(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	// the recorder restarted 5 seconds later, on the other disk.
	put(t, b, t0.Add(9*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamB, 1, 0)))

	s := newTestServer(t, roots(a, b), nil)
	clip, rep, err := getClip(t, s, t0, 13*time.Second, ClipOptions{MaxJoinGap: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	v := clipSamples(t, clip)[1]
	if got := tags(v); got != "a0 a1 a2 a3 b0 b1 b2 b3" {
		t.Errorf("samples %s", got)
	}
	want := []uint64{0, sec, 2 * sec, 3 * sec, 9 * sec, 10 * sec, 11 * sec, 12 * sec}
	if got := dtsList(v); !equalU64(got, want) {
		t.Errorf("DTS %v, want %v", got, want)
	}
	if len(rep.Joined) != 1 || !rep.Joined[0].From.Equal(t0.Add(4*time.Second)) || !rep.Joined[0].To.Equal(t0.Add(9*time.Second)) {
		t.Errorf("joined %+v", rep.Joined)
	}
	if rep.Stop != "" || !rep.StopAt.IsZero() {
		t.Errorf("stop %q at %v", rep.Stop, rep.StopAt)
	}
	if !rep.From.Equal(t0) || !rep.To.Equal(t0.Add(13*time.Second)) {
		t.Errorf("range %v to %v", rep.From, rep.To)
	}

	// without joining, the clip stops at the gap, as MediaMTX's does.
	clip, rep, err = getClip(t, s, t0, 13*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := tags(clipSamples(t, clip)[1]); got != "a0 a1 a2 a3" {
		t.Errorf("samples %s", got)
	}
	if rep.Stop != "gap" || !rep.StopAt.Equal(t0.Add(4*time.Second)) {
		t.Errorf("stop %q at %v", rep.Stop, rep.StopAt)
	}
}

func TestWriteClipJoinsLegacySegments(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	put(t, a, t0.Add(6*time.Second), videoSegment(t, 2, 'b', nil))

	s := newTestServer(t, roots(a), nil)
	clip, rep, err := getClip(t, s, t0, 10*time.Second, ClipOptions{MaxJoinGap: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	v := clipSamples(t, clip)[1]
	if got := tags(v); got != "a0 a1 a2 a3 b0 b1" {
		t.Errorf("samples %s", got)
	}
	want := []uint64{0, sec, 2 * sec, 3 * sec, 6 * sec, 7 * sec}
	if got := dtsList(v); !equalU64(got, want) {
		t.Errorf("DTS %v, want %v", got, want)
	}
	if len(rep.Joined) != 1 || rep.Stop != "end" || !rep.StopAt.Equal(t0.Add(8*time.Second)) {
		t.Errorf("report %+v", rep)
	}
}

// A break whose time a disk that can't be read may hold (a hole) is
// joined when what the hole leaves of it is short (build step 7), so a
// partial export goes on after the missing disk's part; one the hole
// does not cover still stops the clip.
func TestWriteClipJoinsAcrossHoles(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	put(t, b, t0.Add(34*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamB, 1, 0)))
	s := newTestServer(t, roots(a, b), nil)

	hole := Gap{From: t0.Add(6 * time.Second), To: t0.Add(30 * time.Second)}
	clip, rep, err := getClip(t, s, t0, time.Minute, ClipOptions{MaxJoinGap: 10 * time.Second, Holes: []Gap{hole}})
	if err != nil {
		t.Fatal(err)
	}
	if got := tags(clipSamples(t, clip)[1]); got != "a0 a1 a2 a3 b0 b1 b2 b3" {
		t.Errorf("samples %s", got)
	}
	if len(rep.Joined) != 1 || !rep.Joined[0].From.Equal(t0.Add(4*time.Second)) || !rep.Joined[0].To.Equal(t0.Add(34*time.Second)) {
		t.Errorf("joined %+v", rep.Joined)
	}

	// A hole that leaves 20 seconds of the break uncovered.
	short := Gap{From: t0.Add(14 * time.Second), To: t0.Add(30 * time.Second)}
	_, rep, err = getClip(t, s, t0, time.Minute, ClipOptions{MaxJoinGap: 10 * time.Second, Holes: []Gap{short}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stop != "gap" || len(rep.Joined) != 0 {
		t.Errorf("report %+v", rep)
	}
}

func TestUncovered(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	for _, c := range []struct {
		holes []Gap
		want  time.Duration
	}{
		{nil, 30 * time.Second},
		{[]Gap{{at(0), at(30)}}, 0},
		{[]Gap{{at(-10), at(5)}, {at(20), at(40)}}, 15 * time.Second},
		{[]Gap{{at(5), at(15)}, {at(10), at(20)}}, 15 * time.Second},
		{[]Gap{{at(40), at(50)}}, 30 * time.Second},
	} {
		if got := uncovered(at(0), at(30), c.holes); got != c.want {
			t.Errorf("%v: %v, want %v", c.holes, got, c.want)
		}
	}
}

func TestWriteClipLongGapStops(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	put(t, b, t0.Add(34*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamB, 1, 0)))

	s := newTestServer(t, roots(a, b), nil)
	clip, rep, err := getClip(t, s, t0, time.Minute, ClipOptions{MaxJoinGap: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if got := tags(clipSamples(t, clip)[1]); got != "a0 a1 a2 a3" {
		t.Errorf("samples %s", got)
	}
	if rep.Stop != "gap" || !rep.StopAt.Equal(t0.Add(4*time.Second)) || len(rep.Joined) != 0 {
		t.Errorf("report %+v", rep)
	}
}

func TestWriteClipDifferentTracksStop(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	put(t, a, t0.Add(5*time.Second), avSegment(t))

	s := newTestServer(t, roots(a), nil)
	for _, gap := range []time.Duration{0, 10 * time.Second} {
		clip, rep, err := getClip(t, s, t0, time.Minute, ClipOptions{MaxJoinGap: gap})
		if err != nil {
			t.Fatal(err)
		}
		if got := tags(clipSamples(t, clip)[1]); got != "a0 a1 a2 a3" {
			t.Errorf("join %v: samples %s", gap, got)
		}
		if rep.Stop != "tracks" {
			t.Errorf("join %v: stop %q", gap, rep.Stop)
		}
	}
}

func TestWriteClipOverlapDropsUntilSyncSample(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	// a second recorder run that overlaps the first by a second.
	put(t, b, t0.Add(3*time.Second), makeVideo(t, 4, sec, 2, 'b', mtxiBox(testStreamB, 1, 0)))

	s := newTestServer(t, roots(a, b), nil)
	clip, rep, err := getClip(t, s, t0, 7*time.Second, ClipOptions{MaxJoinGap: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	v := clipSamples(t, clip)[1]
	if got := tags(v); got != "a0 a1 a2 a3 b2 b3" {
		t.Errorf("samples %s", got)
	}
	want := []uint64{0, sec, 2 * sec, 3 * sec, 5 * sec, 6 * sec}
	if got := dtsList(v); !equalU64(got, want) {
		t.Errorf("DTS %v, want %v", got, want)
	}
	if !v[4].sync {
		t.Error("first sample after the join is not a sync sample")
	}
	if len(rep.Joined) != 0 || rep.Stop != "" {
		t.Errorf("report %+v", rep)
	}
}

func TestWriteClipSkipsCopyOfSegment(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	put(t, a, t0, videoSegment(t, 3, 'a', nil))
	put(t, a, t0.Add(3*time.Second), videoSegment(t, 3, 'b', nil))
	// a copy of the second segment, under another zone, on the other disk.
	put(t, b, t0.Add(3*time.Second).In(time.FixedZone("myzone", 3600)), videoSegment(t, 3, 'b', nil))
	put(t, a, t0.Add(6*time.Second), videoSegment(t, 3, 'c', nil))

	s := newTestServer(t, roots(a, b), nil)
	clip, rep, err := getClip(t, s, t0, 9*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := tags(clipSamples(t, clip)[1]); got != "a0 a1 a2 b0 b1 b2 c0 c1 c2" {
		t.Errorf("samples %s", got)
	}
	if rep.Stop != "" {
		t.Errorf("stop %q", rep.Stop)
	}
}

func TestWriteClipUnreadableMiddleSegment(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	put(t, a, t0.Add(4*time.Second), []byte("not a video"))
	put(t, a, t0.Add(8*time.Second), videoSegment(t, 4, 'c', nil))

	s := newTestServer(t, roots(a), nil)
	clip, rep, err := getClip(t, s, t0, 12*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := tags(clipSamples(t, clip)[1]); got != "a0 a1 a2 a3" {
		t.Errorf("samples %s", got)
	}
	if rep.Stop != "unreadable" || !rep.StopAt.Equal(t0.Add(4*time.Second)) || rep.Skipped != 1 {
		t.Errorf("report %+v", rep)
	}

	// over HTTP: a 200 with a clip that ends cleanly.
	ans := do(t, s, "GET", getURL("path", "cam1_hi", "start", t0.Format(time.RFC3339Nano), "duration", "12"), nil)
	if ans.status != http.StatusOK {
		t.Fatalf("status %d", ans.status)
	}
	parseFMP4(t, ans.body)
}

// bigVideo is like videoSegment, with samples of size bytes.
func bigVideo(t *testing.T, n, size int, tag byte, ud []amp4.IBox) []byte {
	t.Helper()
	samples := make([]*fmp4.Sample, n)
	for i := range samples {
		pl := make([]byte, size)
		pl[0], pl[1] = tag, byte(i)
		samples[i] = &fmp4.Sample{Duration: sec, IsNonSyncSample: i != 0, Payload: pl}
	}
	return buildSegment(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}, UserData: ud},
		fmp4.Parts{{Tracks: []*fmp4.PartTrack{{ID: 1, Samples: samples}}}})
}

func TestWriteClipSegmentFailsPartWay(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	p := put(t, a, t0.Add(4*time.Second), bigVideo(t, 4, 100_000, 'b', nil))
	put(t, a, t0.Add(8*time.Second), videoSegment(t, 4, 'c', nil))

	f := newFakeFS()
	f.failRead[p] = 250_000 // a bad sector in the middle of the third sample

	var skipped []Skipped
	s := newTestServer(t, roots(a), func(c *Config) { c.OnSkipped = func(sk Skipped) { skipped = append(skipped, sk) } })
	s.fs = f

	clip, rep, err := getClip(t, s, t0, 12*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := tags(clipSamples(t, clip)[1])
	if !strings.HasPrefix(got, "a0 a1 a2 a3 b0") || strings.Contains(got, "b3") || strings.Contains(got, "c") {
		t.Errorf("samples %s", got)
	}
	if rep.Stop != "unreadable" || rep.Skipped != 1 {
		t.Errorf("report %+v", rep)
	}
	if len(skipped) != 1 || skipped[0].File != p || !errors.Is(skipped[0].Err, errBadSector) {
		t.Errorf("skipped %+v", skipped)
	}
}

func TestGetSkipsUnreadableFirstSegment(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, []byte("not a video"))
	put(t, a, t0.Add(4*time.Second), videoSegment(t, 4, 'b', nil))

	s := newTestServer(t, roots(a), nil)
	ans := do(t, s, "GET", getURL("path", "cam1_hi", "start", t0.Add(time.Second).Format(time.RFC3339Nano), "duration", "10"), nil)
	if ans.status != http.StatusOK {
		t.Fatalf("status %d: %s", ans.status, ans.body)
	}
	if ans.header.Get("Amax-Skipped") != "1" {
		t.Errorf("Amax-Skipped %q", ans.header.Get("Amax-Skipped"))
	}
	v := clipSamples(t, ans.body)[1]
	if got := tags(v); got != "b0 b1 b2 b3" {
		t.Errorf("samples %s", got)
	}
	if v[0].dts != 3*sec {
		t.Errorf("first DTS %d, want 3 s after the start", v[0].dts)
	}

	// nothing readable: 404 JSON, still with the header.
	b := t.TempDir()
	put(t, b, t0, []byte("not a video"))
	s = newTestServer(t, roots(b), nil)
	ans = do(t, s, "GET", getURL("path", "cam1_hi", "start", t0.Format(time.RFC3339Nano), "duration", "10"), nil)
	if ans.status != http.StatusNotFound || ans.header.Get("Amax-Skipped") != "1" {
		t.Errorf("status %d, Amax-Skipped %q", ans.status, ans.header.Get("Amax-Skipped"))
	}
	if string(ans.body) != `{"status":"error","error":"no recording segments found"}` {
		t.Errorf("body %s", ans.body)
	}
}

func TestGetReportsMissingRoot(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	s := newTestServer(t, roots(a, a+"-not-mounted"), nil)

	ans := do(t, s, "GET", getURL("path", "cam1_hi", "start", t0.Format(time.RFC3339Nano), "duration", "4"), nil)
	if ans.status != http.StatusOK || ans.header.Get("Amax-Unavailable") != "2" {
		t.Errorf("status %d, Amax-Unavailable %q", ans.status, ans.header.Get("Amax-Unavailable"))
	}
}

func TestWriteClipNothingInRange(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	s := newTestServer(t, roots(a), nil)

	// after the end of the only segment.
	clip, rep, err := getClip(t, s, t0.Add(time.Hour), 10*time.Second, ClipOptions{})
	if !errors.Is(err, ErrNotFound) || len(clip) != 0 || rep.Bytes != 0 {
		t.Errorf("%v, %d bytes", err, len(clip))
	}

	// before the first.
	if _, _, err = getClip(t, s, t0.Add(-time.Hour), 10*time.Second, ClipOptions{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("before: %v", err)
	}

	// an empty folder.
	s = newTestServer(t, roots(t.TempDir()), nil)
	if _, _, err = getClip(t, s, t0, 10*time.Second, ClipOptions{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty: %v", err)
	}
}

func TestWriteClipOptionsAndErrors(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, avSegment(t))
	s := newTestServer(t, roots(a), nil)
	ctx := context.Background()

	var buf bytes.Buffer
	if _, err := s.WriteClip(ctx, &buf, "cam1_hi", t0, time.Minute, ClipOptions{Format: "mkv"}); !errors.Is(err, ErrBadFormat) ||
		err.Error() != "invalid format: mkv" {
		t.Errorf("format: %v", err)
	}
	if _, err := s.WriteClip(ctx, &buf, "cam9_hi", t0, time.Minute, ClipOptions{}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("not configured: %v", err)
	}

	// plain MP4.
	rep, err := s.WriteClip(ctx, &buf, "cam1_hi", t0, time.Minute, ClipOptions{Format: "mp4"})
	if err != nil || rep.Bytes == 0 || !bytes.Contains(buf.Bytes()[:64], []byte("ftyp")) {
		t.Fatalf("mp4: %v, %d bytes", err, rep.Bytes)
	}

	// a cancelled request stops.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	buf.Reset()
	if _, err := s.WriteClip(cctx, &buf, "cam1_hi", t0, time.Minute, ClipOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// A client that goes away gets no 404 or 400 written after the video.
func TestWriteClipWriterError(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', nil))
	s := newTestServer(t, roots(a), nil)

	errGoneAway := errors.New("client went away")
	_, err := s.WriteClip(context.Background(), failingWriter{errGoneAway}, "cam1_hi", t0, 4*time.Second, ClipOptions{})
	if !errors.Is(err, errGoneAway) {
		t.Errorf("got %v", err)
	}
}

type failingWriter struct{ err error }

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }

func equalU64(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// With format=mp4 the payloads are read after the file's header is sent.
// A sample past the end of the file is found while muxing, so the clip
// still ends cleanly and the segment is reported, as with fmp4.
func TestWriteClipSamplePastEndEndsCleanly(t *testing.T) {
	a := t.TempDir()
	full := videoSegment(t, 8, 'a', nil)
	p := put(t, a, t0, full[:len(full)-1]) // the last sample lacks its last byte

	for _, format := range []string{"fmp4", "mp4"} {
		t.Run(format, func(t *testing.T) {
			var skipped []Skipped
			s := newTestServer(t, roots(a), func(c *Config) { c.OnSkipped = func(sk Skipped) { skipped = append(skipped, sk) } })

			clip, rep, err := getClip(t, s, t0, 8*time.Second, ClipOptions{Format: format})
			if err != nil {
				t.Fatal(err)
			}
			if rep.Stop != "unreadable" || rep.Skipped != 1 || !rep.StopAt.Equal(t0.Add(6*time.Second)) {
				t.Errorf("report %+v", rep)
			}
			if len(skipped) != 1 || skipped[0].File != p {
				t.Errorf("skipped %+v", skipped)
			}
			want := "a0 a1 a2 a3 a4 a5 a6"
			if format == "mp4" {
				if got := tags(mp4Samples(t, clip)[1]); got != want {
					t.Errorf("samples %s", got)
				}
			} else if got := tags(clipSamples(t, clip)[1]); got != want {
				t.Errorf("samples %s", got)
			}

			// over HTTP, a clip that ends cleanly. With mp4 the headers go
			// out only after the damaged segment was found, so they report
			// it.
			s = newTestServer(t, roots(a), nil)
			ans := do(t, s, "GET", getURL("path", "cam1_hi", "start", t0.Format(time.RFC3339Nano), "duration", "8", "format", format), nil)
			if ans.status != http.StatusOK {
				t.Fatalf("status %d", ans.status)
			}
			if format == "mp4" {
				if h := ans.header.Get("Amax-Skipped"); h != "1" {
					t.Errorf("Amax-Skipped %q", h)
				}
				if got := tags(mp4Samples(t, ans.body)[1]); got != want {
					t.Errorf("HTTP samples %s", got)
				}
			} else if got := tags(clipSamples(t, ans.body)[1]); got != want {
				t.Errorf("HTTP samples %s", got)
			}
		})
	}
}

// A read that fails while an mp4 file is being sent cuts the file short:
// its header already lists the samples. WriteClip still says why and the
// segment is reported.
func TestWriteClipMP4ReadErrorWhileSending(t *testing.T) {
	a := t.TempDir()
	b := bigVideo(t, 4, 100_000, 'b', nil)
	p := put(t, a, t0, b)

	f := newFakeFS()
	f.failSector[p] = int64(len(b) - 50_000) // in the last sample

	var skipped []Skipped
	s := newTestServer(t, roots(a), func(c *Config) { c.OnSkipped = func(sk Skipped) { skipped = append(skipped, sk) } })
	s.fs = f

	clip, rep, err := getClip(t, s, t0, 4*time.Second, ClipOptions{Format: "mp4"})
	if !errors.Is(err, errBadSector) {
		t.Fatalf("got %v", err)
	}
	if len(clip) == 0 || rep.Stop != "unreadable" || rep.Skipped != 1 {
		t.Errorf("%d bytes, report %+v", len(clip), rep)
	}
	if len(skipped) != 1 || skipped[0].File != p || !errors.Is(skipped[0].Err, errBadSector) {
		t.Errorf("skipped %+v", skipped)
	}
}

type cancelOnWrite struct {
	bytes.Buffer
	cancel func()
}

func (w *cancelOnWrite) Write(p []byte) (int, error) {
	w.cancel()
	return w.Buffer.Write(p)
}

// From MediaMTX's TestOnGetCanceledContextDuringMP4Write: with format=mp4,
// payloads are read while the file is written. A request cancelled then
// is not a damaged segment.
func TestWriteClipMP4CancelledWhileSending(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, avSegment(t))

	var skipped []Skipped
	s := newTestServer(t, roots(a), func(c *Config) { c.OnSkipped = func(sk Skipped) { skipped = append(skipped, sk) } })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &cancelOnWrite{cancel: cancel}

	rep, err := s.WriteClip(ctx, w, "cam1_hi", t0.Add(31*time.Second), 3*time.Second, ClipOptions{Format: "mp4"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if rep.Stop == "unreadable" || rep.Skipped != 0 || len(skipped) != 0 {
		t.Errorf("report %+v, skipped %+v", rep, skipped)
	}
}

// File names follow the server clock and mtxi DTS the camera's. Segments
// of one recorder run are placed by DTS, so the report must use the clip's
// own timeline.
func TestWriteClipReportFollowsClipTimeline(t *testing.T) {
	a := t.TempDir()
	put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
	// named 4 s after the first, but its video starts 4.5 s after it.
	put(t, a, t0.Add(4*time.Second), videoSegment(t, 4, 'b', mtxiBox(testStreamA, 2, 4500*time.Millisecond)))
	s := newTestServer(t, roots(a), nil)

	// the video reaches the asked end: samples at 4.5 and 5.5 s.
	_, rep, err := getClip(t, s, t0, 6200*time.Millisecond, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stop != "" || !rep.To.Equal(t0.Add(6500*time.Millisecond)) {
		t.Errorf("short clip: stop %q, to %v", rep.Stop, rep.To)
	}

	// the video ends before the asked end.
	_, rep, err = getClip(t, s, t0, 12*time.Second, ClipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stop != "end" || !rep.StopAt.Equal(t0.Add(8500*time.Millisecond)) {
		t.Errorf("long clip: stop %q at %v", rep.Stop, rep.StopAt)
	}

	// a second run, joined across the gap: the gap starts where the first
	// run's video ends in the clip.
	put(t, a, t0.Add(10*time.Second), videoSegment(t, 4, 'c', mtxiBox(testStreamB, 1, 0)))
	clip, rep, err := getClip(t, s, t0, 14*time.Second, ClipOptions{MaxJoinGap: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Joined) != 1 || !rep.Joined[0].From.Equal(t0.Add(8500*time.Millisecond)) || !rep.Joined[0].To.Equal(t0.Add(10*time.Second)) {
		t.Errorf("joined %+v", rep.Joined)
	}
	if rep.Stop != "" || !rep.To.Equal(t0.Add(14*time.Second)) {
		t.Errorf("joined clip: stop %q, to %v", rep.Stop, rep.To)
	}
	samples := clipSamples(t, clip)[1]
	if got := tags(samples); got != "a0 a1 a2 a3 b0 b1 b2 b3 c0 c1 c2 c3" {
		t.Errorf("samples %s", got)
	}
	if d := dtsList(samples); d[4] != 4*sec+sec/2 || d[8] != 10*sec {
		t.Errorf("dts %v", d)
	}
}

// A bad sector in the second part's header ends the clip cleanly after the
// first part, with both formats. The first part's payloads are read whole
// even though the read-ahead block around them covers the bad sector.
func TestWriteClipBadSectorInSecondPart(t *testing.T) {
	samples := func(from int) []*fmp4.Sample {
		out := make([]*fmp4.Sample, 2)
		for i := range out {
			pl := make([]byte, 60_000)
			pl[0], pl[1] = 'b', byte(from+i)
			out[i] = &fmp4.Sample{Duration: sec, IsNonSyncSample: from+i != 0, Payload: pl}
		}
		return out
	}
	b := buildSegment(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}}, fmp4.Parts{
		{SequenceNumber: 0, Tracks: []*fmp4.PartTrack{{ID: 1, BaseTime: 0, Samples: samples(0)}}},
		{SequenceNumber: 1, Tracks: []*fmp4.PartTrack{{ID: 1, BaseTime: 2 * sec, Samples: samples(2)}}},
	})
	a := t.TempDir()
	p := put(t, a, t0, b)

	for _, format := range []string{"fmp4", "mp4"} {
		t.Run(format, func(t *testing.T) {
			f := newFakeFS()
			f.failSector[p] = int64(bytes.LastIndex(b, []byte("trun")) + 8) // the second part's sample count
			s := newTestServer(t, roots(a), nil)
			s.fs = f

			clip, rep, err := getClip(t, s, t0, 4*time.Second, ClipOptions{Format: format})
			if err != nil {
				t.Fatal(err)
			}
			if rep.Stop != "unreadable" || rep.Skipped != 1 {
				t.Errorf("report %+v", rep)
			}
			var got string
			if format == "mp4" {
				got = tags(mp4Samples(t, clip)[1])
			} else {
				got = tags(clipSamples(t, clip)[1])
			}
			if got != "b0 b1" {
				t.Errorf("samples %s", got)
			}
		})
	}
}
