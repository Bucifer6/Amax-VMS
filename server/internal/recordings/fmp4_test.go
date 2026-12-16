package recordings

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4/seekablebuffer"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
)

// Ported from MediaMTX v1.22.1 internal/playback/segment_fmp4_test.go.
func TestSegmentFMP4CanBeConcatenated(t *testing.T) {
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	id1 := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	id2 := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 17}

	baseTracks := []*fmp4.InitTrack{videoTrack(), audioTrack()}
	videoOnly := []*fmp4.InitTrack{videoTrack()}

	withMtxi := func(tracks []*fmp4.InitTrack, id [16]byte, n uint64) *fmp4.Init {
		return &fmp4.Init{Tracks: tracks, UserData: []amp4.IBox{&mtxi{StreamID: id, SegmentNumber: n}}}
	}
	legacy := func(tracks []*fmp4.InitTrack) *fmp4.Init {
		return &fmp4.Init{Tracks: tracks, UserData: []amp4.IBox{}}
	}
	h264 := func(id int, ts uint32) *fmp4.InitTrack {
		return &fmp4.InitTrack{ID: id, TimeScale: ts, Codec: &mcodecs.H264{SPS: testSPS, PPS: testPPS}}
	}

	for _, tt := range []struct {
		name     string
		prev     *fmp4.Init
		prevEnd  time.Time
		cur      *fmp4.Init
		curStart time.Time
		want     bool
	}{
		{"mtxi consecutive same stream", withMtxi(baseTracks, id1, 1), base,
			withMtxi(baseTracks, id1, 2), base.Add(5 * time.Second), true},
		{"mtxi non-consecutive same stream", withMtxi(baseTracks, id1, 1), base,
			withMtxi(baseTracks, id1, 3), base.Add(5 * time.Second), false},
		{"mtxi consecutive different streams", withMtxi(baseTracks, id1, 1), base,
			withMtxi(baseTracks, id2, 2), base.Add(5 * time.Second), false},
		{"prev has mtxi, current not", withMtxi(baseTracks, id1, 1), base,
			legacy(baseTracks), base.Add(5 * time.Second), false},
		{"prev has no mtxi, current has", legacy(baseTracks), base,
			withMtxi(baseTracks, id1, 1), base.Add(5 * time.Second), false},
		{"legacy within tolerance", legacy(baseTracks), base.Add(10 * time.Second),
			legacy(baseTracks), base.Add(10 * time.Second), true},
		{"legacy at tolerance before", legacy(baseTracks), base.Add(10 * time.Second),
			legacy(baseTracks), base.Add(9 * time.Second), true},
		{"legacy at tolerance after", legacy(baseTracks), base.Add(10 * time.Second),
			legacy(baseTracks), base.Add(11 * time.Second), true},
		{"legacy too early", legacy(baseTracks), base.Add(10 * time.Second),
			legacy(baseTracks), base.Add(8*time.Second + 999*time.Millisecond), false},
		{"legacy too late", legacy(baseTracks), base.Add(10 * time.Second),
			legacy(baseTracks), base.Add(11*time.Second + time.Millisecond), false},
		{"legacy different number of tracks", legacy(baseTracks), base,
			legacy(videoOnly), base.Add(5 * time.Second), false},
		{"legacy different track IDs", legacy([]*fmp4.InitTrack{h264(1, 90000)}), base,
			legacy([]*fmp4.InitTrack{h264(2, 90000)}), base.Add(5 * time.Second), false},
		{"legacy different time scales", legacy([]*fmp4.InitTrack{h264(1, 90000)}), base,
			legacy([]*fmp4.InitTrack{h264(1, 48000)}), base.Add(5 * time.Second), false},
		{"legacy different codec types", legacy([]*fmp4.InitTrack{h264(1, 90000)}), base,
			legacy([]*fmp4.InitTrack{{ID: 1, TimeScale: 90000, Codec: audioTrack().Codec}}),
			base.Add(5 * time.Second), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := segmentFMP4CanBeConcatenated(tt.prev, tt.prevEnd, tt.cur, tt.curStart); got != tt.want {
				t.Errorf("got %v", got)
			}
		})
	}
}

func TestTracksIdenticalComparesCodecParameters(t *testing.T) {
	a := []*fmp4.InitTrack{videoTrack()}
	b := []*fmp4.InitTrack{videoTrack()}
	if !tracksIdentical(a, b) {
		t.Fatal("same tracks are not identical")
	}

	other := []*fmp4.InitTrack{{ID: 1, TimeScale: 90000, Codec: &mcodecs.H264{SPS: testSPS, PPS: []byte{9, 9}}}}
	if !segmentFMP4TracksAreEqual(a, other) {
		t.Error("MediaMTX's check compares codec types only, as before")
	}
	if tracksIdentical(a, other) {
		t.Error("different PPS counted as identical")
	}
	if tracksIdentical(a, []*fmp4.InitTrack{videoTrack(), audioTrack()}) {
		t.Error("different track count counted as identical")
	}
}

// writeRecordingSegment is MediaMTX's test.WriteRecordingSegment: a
// segment of the given duration, either with the duration in mvhd
// (cached) or in two parts.
func writeRecordingSegment(t *testing.T, fpath string, duration time.Duration, cached bool) {
	t.Helper()

	init := fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}}

	var buf seekablebuffer.Buffer
	if err := init.Marshal(&buf); err != nil {
		t.Fatal(err)
	}

	if cached {
		boxes, err := amp4.ExtractBoxWithPayload(bytes.NewReader(buf.Bytes()), nil,
			amp4.BoxPath{amp4.BoxTypeMoov(), amp4.BoxTypeMvhd()})
		if err != nil || len(boxes) != 1 {
			t.Fatal(err)
		}
		mvhd := boxes[0].Payload.(*amp4.Mvhd)
		mvhd.DurationV0 = uint32(duration * time.Duration(mvhd.Timescale) / time.Second)
		if _, err = buf.Seek(int64(boxes[0].Info.Offset+boxes[0].Info.HeaderSize), io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if _, err = amp4.Marshal(&buf, mvhd, boxes[0].Info.Context); err != nil {
			t.Fatal(err)
		}
	} else {
		half := uint32(duration * 90000 / time.Second / 2)
		parts := fmp4.Parts{
			{Tracks: []*fmp4.PartTrack{{ID: 1, Samples: []*fmp4.Sample{{Duration: half, Payload: []byte{1, 2}}}}}},
			{SequenceNumber: 1, Tracks: []*fmp4.PartTrack{{ID: 1, BaseTime: uint64(half),
				Samples: []*fmp4.Sample{{Duration: half, Payload: []byte{3, 4}}}}}},
		}
		if err := parts.Marshal(&buf); err != nil {
			t.Fatal(err)
		}
	}

	writeFile(t, fpath, buf.Bytes())
}

// testSegment wraps a file in a one-root request of s.
func testSegment(s *Server, fpath string) *segment {
	rq := s.newRequest(Lookup{Roots: []Root{{ID: 1, Dir: filepath.Dir(fpath)}}})
	return &segment{ru: rq.roots[0], name: filepath.Base(fpath), path: fpath}
}

// Ported from MediaMTX v1.22.1 internal/recordstore/segment_fmp4_test.go.
func TestReadHeaderAndDuration(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), nil)
	for _, cached := range []bool{false, true} {
		t.Run(map[bool]string{false: "parts", true: "header"}[cached], func(t *testing.T) {
			fpath := filepath.Join(t.TempDir(), "segment.mp4")
			writeRecordingSegment(t, fpath, 2250*time.Millisecond, cached)

			init, duration, err := readHeaderAndDuration(context.Background(), testSegment(s, fpath))
			if err != nil {
				t.Fatal(err)
			}
			if len(init.Tracks) != 1 || duration != 2250*time.Millisecond {
				t.Errorf("tracks %d, duration %v", len(init.Tracks), duration)
			}
		})
	}
}

func TestReadHeaderAndDurationInvalid(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), nil)
	fpath := filepath.Join(t.TempDir(), "segment.mp4")

	_, _, err := readHeaderAndDuration(context.Background(), testSegment(s, fpath))
	var ioe *ioError
	if !errors.As(err, &ioe) {
		t.Errorf("missing file: %v, want an ioError", err)
	}

	writeFile(t, fpath, nil)
	if _, _, err = readHeaderAndDuration(context.Background(), testSegment(s, fpath)); err == nil {
		t.Error("empty file read")
	}
}

func TestReadHeader(t *testing.T) {
	fpath := filepath.Join(t.TempDir(), "segment.mp4")
	writeRecordingSegment(t, fpath, 1500*time.Millisecond, true)

	buf, err := os.ReadFile(fpath)
	if err != nil {
		t.Fatal(err)
	}
	init, duration, err := segmentReadHeader(bytes.NewReader(buf))
	if err != nil {
		t.Fatal(err)
	}
	if len(init.Tracks) != 1 || duration != 1500*time.Millisecond {
		t.Errorf("tracks %d, duration %v", len(init.Tracks), duration)
	}
}

func TestReadHeaderAndDurationCanceledContext(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), nil)
	fpath := filepath.Join(t.TempDir(), "segment.mp4")
	writeRecordingSegment(t, fpath, 2250*time.Millisecond, false)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := readHeaderAndDuration(ctx, testSegment(s, fpath)); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

// The server's own test segment, as MediaMTX recorded it.
func TestReadHeaderOfRealSegment(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), nil)
	init, duration, err := readHeaderAndDuration(context.Background(),
		testSegment(s, mustAbs(t, filepath.Join("testdata", "segment.mp4"))))
	if err != nil {
		t.Fatal(err)
	}
	if len(init.Tracks) == 0 || duration <= 0 {
		t.Errorf("tracks %d, duration %v", len(init.Tracks), duration)
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// A damaged file must give an error, never a panic or a huge allocation.
func TestReadHeaderDamagedFiles(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), nil)
	good := videoSegment(t, 3, 'a', nil)

	put32 := func(b []byte, off int, v uint32) {
		b[off], b[off+1], b[off+2], b[off+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	moovAt := int(boxSize(good[0:4]))
	moovSize := int(boxSize(good[moovAt : moovAt+4]))
	moofAt := moovAt + moovSize

	cases := map[string]func([]byte) []byte{
		"ftyp size 0":        func(b []byte) []byte { put32(b, 0, 0); return b },
		"ftyp size huge":     func(b []byte) []byte { put32(b, 0, 0xffffffff); return b },
		"moov size 3":        func(b []byte) []byte { put32(b, moovAt, 3); return b },
		"moov size huge":     func(b []byte) []byte { put32(b, moovAt, 0xfffffff0); return b },
		"cut in moov":        func(b []byte) []byte { return b[:moovAt+20] },
		"init only":          func(b []byte) []byte { return b[:moofAt] },
		"moof size 0":        func(b []byte) []byte { put32(b, moofAt, 0); return b },
		"cut after moof hdr": func(b []byte) []byte { return b[:moofAt+8] },
		"not mp4":            func([]byte) []byte { return []byte("hello, this is not a video file at all") },
		"zeros":              func([]byte) []byte { return make([]byte, 4096) },
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			b := damage(append([]byte(nil), good...))
			fpath := filepath.Join(t.TempDir(), "2008-11-07_11-22-00-500000Z.mp4")
			writeFile(t, fpath, b)
			if _, _, err := readHeaderAndDuration(context.Background(), testSegment(s, fpath)); err == nil {
				t.Error("damaged file read without error")
			}
		})
	}
}

// A segment still being written has a complete init and some complete
// parts: its duration is that of the complete parts.
func TestReadDurationOfSegmentBeingWritten(t *testing.T) {
	s := newTestServer(t, oneRoot(t.TempDir()), nil)

	init := fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}}
	var parts fmp4.Parts
	for i := range 3 {
		parts = append(parts, &fmp4.Part{SequenceNumber: uint32(i), Tracks: []*fmp4.PartTrack{{
			ID: 1, BaseTime: uint64(i) * 90000,
			Samples: []*fmp4.Sample{{Duration: 90000, IsNonSyncSample: i != 0, Payload: []byte{byte(i)}}},
		}}})
	}
	full := buildSegment(t, init, parts)

	// cut the last part in half: two complete parts remain.
	twoParts := buildSegment(t, init, parts[:2])
	cut := full[:len(twoParts)+12]

	fpath := filepath.Join(t.TempDir(), "2008-11-07_11-22-00-500000Z.mp4")
	writeFile(t, fpath, cut)

	_, duration, err := readHeaderAndDuration(context.Background(), testSegment(s, fpath))
	if err != nil {
		t.Fatal(err)
	}
	if duration != 2*time.Second {
		t.Errorf("duration %v, want 2s", duration)
	}
}

// patchTrun sets the flags and sample count of the first trun box of b.
func patchTrun(t *testing.T, b []byte, flags uint32, count uint32) []byte {
	t.Helper()
	b = append([]byte(nil), b...)
	i := bytes.Index(b, []byte("trun"))
	if i < 4 {
		t.Fatal("no trun box")
	}
	b[i+5], b[i+6], b[i+7] = byte(flags>>16), byte(flags>>8), byte(flags)
	b[i+8], b[i+9], b[i+10], b[i+11] = byte(count>>24), byte(count>>16), byte(count>>8), byte(count)
	return b
}

func TestCheckTrun(t *testing.T) {
	head := func(flags, count uint32) []byte {
		return []byte{0, byte(flags >> 16), byte(flags >> 8), byte(flags),
			byte(count >> 24), byte(count >> 16), byte(count >> 8), byte(count)}
	}
	for _, tt := range []struct {
		name    string
		flags   uint32
		count   uint32
		payload uint64
		ok      bool
	}{
		{"MediaMTX's flags", 0x000f01, 3, 8 + 4 + 3*16, true},
		{"no samples", 0x000001, 0, 8 + 4, true},
		{"duration and size only", 0x000300, 2, 8 + 2*8, true},
		{"first sample flags", 0x000305, 2, 8 + 8 + 2*8, true},
		{"no field per sample", 0x000001, 10_000_000, 8 + 4 + 3*16, false},
		{"no field per sample, count 1", 0x000000, 1, 8 + 4, false},
		{"count larger than the payload", 0x000f01, 4, 8 + 4 + 3*16, false},
		{"count of 2^32-1", 0x000f01, 0xffffffff, 8 + 4 + 3*16, false},
		{"optional fields past the payload", 0x000005, 0, 8 + 4, false},
		{"payload too short", 0x000f01, 0, 4, false},
		{"payload too large", 0x000f01, 1, maxBoxSize + 1, false},
		{"most samples", 0x000300, maxTrunSamples, 8 + maxTrunSamples*8, true},
		{"too many samples", 0x000300, maxTrunSamples + 1, 8 + (maxTrunSamples+1)*8, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := checkTrun(head(tt.flags, tt.count), tt.payload)
			if (err == nil) != tt.ok {
				t.Errorf("got %v, want ok %v", err, tt.ok)
			}
		})
	}
}

// A damaged trun count must fail at once, not make go-mp4 add one empty
// entry per counted sample (up to 2^32 of them).
func TestDamagedTrunCountFailsFast(t *testing.T) {
	for _, tt := range []struct {
		name         string
		flags, count uint32
	}{
		{"no field per sample", 0x000001, 10_000_000},
		{"count of 2^32-1", 0x000001, 0xffffffff},
		{"count past the entries", 0x000f01, 1000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := t.TempDir()
			put(t, a, t0, videoSegment(t, 4, 'a', mtxiBox(testStreamA, 1, 0)))
			b := patchTrun(t, videoSegment(t, 4, 'b', mtxiBox(testStreamA, 2, 4*time.Second)), tt.flags, tt.count)
			p := put(t, a, t0.Add(4*time.Second), b)
			s := newTestServer(t, roots(a), nil)

			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			began := time.Now()

			// a segment with no duration in its header: it is read from
			// its parts.
			if _, _, err := readHeaderAndDuration(context.Background(), testSegment(s, p)); err == nil {
				t.Error("damaged trun read without error")
			}

			for _, format := range []string{"fmp4", "mp4"} {
				clip, rep, err := getClip(t, s, t0, 8*time.Second, ClipOptions{Format: format})
				if err != nil {
					t.Fatalf("%s: %v", format, err)
				}
				if rep.Stop != "unreadable" || rep.Skipped != 1 {
					t.Errorf("%s: report %+v", format, rep)
				}
				var got string
				if format == "mp4" {
					got = tags(mp4Samples(t, clip)[1])
				} else {
					got = tags(clipSamples(t, clip)[1])
				}
				if got != "a0 a1 a2 a3" {
					t.Errorf("%s: samples %s", format, got)
				}
			}

			res, err := s.List(context.Background(), "cam1_hi", nil, nil)
			if err != nil || res.Skipped != 1 || len(res.Spans) != 1 || res.Spans[0].Duration != 4*time.Second {
				t.Errorf("list %+v %v", res, err)
			}

			runtime.ReadMemStats(&after)
			if took := time.Since(began); took > time.Second {
				t.Errorf("took %v", took)
			}
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 64<<20 {
				t.Errorf("allocated %d MB", alloc>>20)
			}
		})
	}
}
