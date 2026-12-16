package recordings

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4/seekablebuffer"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
)

// Test segments are built with mediacommon's fMP4 writer, as MediaMTX's
// own tests build theirs.

var (
	testSPS = []byte{ // 1920x1080 baseline
		0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
		0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
		0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9, 0x20,
	}
	testPPS = []byte{0x08, 0x06, 0x07, 0x08}

	testStreamA = [16]byte{0x31, 0x56, 0x41, 0x07, 0x9e, 0x7e, 0x49, 0x23, 0xbf, 0x2f, 0x63, 0x13, 0x71, 0xa3, 0x53, 0x97}
	testStreamB = [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
)

func videoTrack() *fmp4.InitTrack {
	return &fmp4.InitTrack{ID: 1, TimeScale: 90000, Codec: &mcodecs.H264{SPS: testSPS, PPS: testPPS}}
}

func audioTrack() *fmp4.InitTrack {
	return &fmp4.InitTrack{ID: 2, TimeScale: 48000, Codec: &mcodecs.MPEG4Audio{
		Config: mpeg4audio.AudioSpecificConfig{
			Type:          mpeg4audio.ObjectTypeAACLC,
			SampleRate:    48000,
			ChannelCount:  2, //nolint:staticcheck
			ChannelConfig: 2,
		},
	}}
}

func buildSegment(t *testing.T, init fmp4.Init, parts fmp4.Parts) []byte {
	t.Helper()
	var b1, b2 seekablebuffer.Buffer
	if err := init.Marshal(&b1); err != nil {
		t.Fatal(err)
	}
	if err := parts.Marshal(&b2); err != nil {
		t.Fatal(err)
	}
	return append(b1.Bytes(), b2.Bytes()...)
}

func mtxiBox(stream [16]byte, num uint64, dts time.Duration) []amp4.IBox {
	return []amp4.IBox{&mtxi{StreamID: stream, SegmentNumber: num, DTS: int64(dts)}}
}

// videoSegment is a video-only segment of n one-second samples, the first
// a sync sample, the rest not. Sample i has the payload {tag, i}.
func videoSegment(t *testing.T, n int, tag byte, ud []amp4.IBox) []byte {
	t.Helper()
	return makeVideo(t, n, 90000, n, tag, ud)
}

// makeVideo is a video-only segment of n samples of dur (in 1/90000 s),
// with a sync sample every gop samples.
func makeVideo(t *testing.T, n int, dur uint32, gop int, tag byte, ud []amp4.IBox) []byte {
	t.Helper()
	samples := make([]*fmp4.Sample, n)
	for i := range samples {
		samples[i] = &fmp4.Sample{
			Duration:        dur,
			IsNonSyncSample: i%gop != 0,
			Payload:         []byte{tag, byte(i)},
		}
	}
	return buildSegment(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}, UserData: ud},
		fmp4.Parts{{Tracks: []*fmp4.PartTrack{{ID: 1, Samples: samples}}}})
}

// avSegment is MediaMTX's writeSegment1: 62 s of video and audio.
func avSegment(t *testing.T) []byte {
	t.Helper()
	return buildSegment(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack(), audioTrack()}}, fmp4.Parts{{
		Tracks: []*fmp4.PartTrack{
			{ID: 1, BaseTime: 30 * 90000, Samples: []*fmp4.Sample{
				{Duration: 30 * 90000, Payload: []byte{1, 2}},
				{Duration: 1 * 90000, PTSOffset: 90000, Payload: []byte{3, 4}},
				{Duration: 1 * 90000, PTSOffset: -90000, IsNonSyncSample: true, Payload: []byte{5, 6}},
			}},
			{ID: 2, BaseTime: 31 * 48000, Samples: []*fmp4.Sample{
				{Duration: 29 * 48000, Payload: []byte{1, 2}},
				{Duration: 1 * 48000, Payload: []byte{3, 4}},
			}},
		},
	}})
}

// segName is the file name MediaMTX writes with Amax's recordPath.
func segName(t time.Time) string {
	_, off := t.Zone()
	zone := "Z"
	if off != 0 {
		sign := byte('+')
		if off < 0 {
			sign = '-'
			off = -off
		}
		zone = string(sign) + twoDigits(off/3600) + twoDigits((off/60)%60)
	}
	return t.Format("2006-01-02_15-04-05-") + sixDigits(t.Nanosecond()/1000) + zone + ".mp4"
}

func twoDigits(v int) string { return string([]byte{byte('0' + v/10), byte('0' + v%10)}) }

func sixDigits(v int) string {
	b := make([]byte, 6)
	for i := 5; i >= 0; i-- {
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b)
}

func writeFile(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func allowAll(context.Context, AuthRequest) error { return nil }

// newTestServer makes a Server with the given folders and no auth pause.
func newTestServer(t *testing.T, folders Folders, mod func(*Config)) *Server {
	t.Helper()
	c := Config{Folders: folders, Authorize: allowAll, Log: quietLog()}
	if mod != nil {
		mod(&c)
	}
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	s.authDelay = func() time.Duration { return 0 }
	return s
}

type httpAnswer struct {
	status int
	header http.Header
	body   []byte
}

// do sends one request to s through a real HTTP server.
func do(t *testing.T, s *Server, method, target string, header map[string]string) httpAnswer {
	t.Helper()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	req, err := http.NewRequest(method, ts.URL+target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "localhost:9996"
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return httpAnswer{status: res.StatusCode, header: res.Header, body: body}
}

func listURL(kv ...string) string { return "/list?" + query(kv...) }
func getURL(kv ...string) string  { return "/get?" + query(kv...) }

func query(kv ...string) string {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}

func basicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// parseFMP4 checks that b is an fMP4 init followed by parts.
func parseFMP4(t *testing.T, b []byte) (fmp4.Init, fmp4.Parts) {
	t.Helper()
	var init fmp4.Init
	if err := init.Unmarshal(bytes.NewReader(b)); err != nil {
		t.Fatalf("init: %v", err)
	}
	var parts fmp4.Parts
	if err := parts.Unmarshal(b); err != nil {
		t.Fatalf("parts: %v", err)
	}
	return init, parts
}

// fakeFS wraps the real file system. Folders under a blocked prefix hang
// until release is closed; folders under a refused prefix fail with err.
type fakeFS struct {
	osFS

	mu         sync.Mutex
	blocked    map[string]chan struct{}
	blockOp    map[string]string // prefix: the only operation blocked ("" for all)
	refused    map[string]error
	failOpen   map[string]error
	failRead   map[string]int64 // fail reads at or past this offset
	failSector map[string]int64 // fail reads that cover this offset

	delay    atomic.Int64 // every call takes this long (a busy disk)
	inFlight atomic.Int32 // calls stuck in a blocked folder now
	maxStuck atomic.Int32
	calls    atomic.Int32 // every call
	closed   atomic.Int32 // files closed
}

func newFakeFS() *fakeFS {
	return &fakeFS{
		blocked:    map[string]chan struct{}{},
		blockOp:    map[string]string{},
		refused:    map[string]error{},
		failOpen:   map[string]error{},
		failRead:   map[string]int64{},
		failSector: map[string]int64{},
	}
}

func (f *fakeFS) block(prefix string) (release func()) {
	return f.blockOnly("", prefix)
}

// blockOnly blocks one kind of operation ("Stat", "Lstat", "ReadDir",
// "Open", "ReadAt" or "Close") under prefix.
func (f *fakeFS) blockOnly(op, prefix string) (release func()) {
	ch := make(chan struct{})
	f.mu.Lock()
	f.blocked[prefix] = ch
	f.blockOp[prefix] = op
	f.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

func (f *fakeFS) check(op, name string) error {
	f.calls.Add(1)
	if d := f.delay.Load(); d > 0 {
		time.Sleep(time.Duration(d))
	}

	f.mu.Lock()
	var wait chan struct{}
	for p, ch := range f.blocked {
		if strings.HasPrefix(name, p) && (f.blockOp[p] == "" || f.blockOp[p] == op) {
			wait = ch
		}
	}
	var refuse error
	for p, err := range f.refused {
		if strings.HasPrefix(name, p) {
			refuse = err
		}
	}
	f.mu.Unlock()

	if wait != nil {
		n := f.inFlight.Add(1)
		for {
			m := f.maxStuck.Load()
			if n <= m || f.maxStuck.CompareAndSwap(m, n) {
				break
			}
		}
		<-wait
		f.inFlight.Add(-1)
	}
	return refuse
}

func (f *fakeFS) Stat(name string) (fs.FileInfo, error) {
	if err := f.check("Stat", name); err != nil {
		return nil, err
	}
	return f.osFS.Stat(name)
}

func (f *fakeFS) Lstat(name string) (fs.FileInfo, error) {
	if err := f.check("Lstat", name); err != nil {
		return nil, err
	}
	return f.osFS.Lstat(name)
}

func (f *fakeFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := f.check("ReadDir", name); err != nil {
		return nil, err
	}
	return f.osFS.ReadDir(name)
}

func (f *fakeFS) Open(name string) (file, error) {
	if err := f.check("Open", name); err != nil {
		return nil, err
	}
	f.mu.Lock()
	openErr := f.failOpen[name]
	limit, limited := f.failRead[name]
	sector, bad := f.failSector[name]
	f.mu.Unlock()
	if openErr != nil {
		return nil, openErr
	}
	fl, err := f.osFS.Open(name)
	if err != nil {
		return nil, err
	}
	if limited {
		return &failingFile{file: fl, limit: limit}, nil
	}
	if bad {
		return &badSectorFile{file: fl, sector: sector}, nil
	}
	return &checkedFile{file: fl, fs: f, name: name}, nil
}

// checkedFile makes reads and closes of an open file hang when its folder
// is blocked.
type checkedFile struct {
	file
	fs   *fakeFS
	name string
}

func (c *checkedFile) ReadAt(p []byte, off int64) (int, error) {
	if err := c.fs.check("ReadAt", c.name); err != nil {
		return 0, err
	}
	return c.file.ReadAt(p, off)
}

func (c *checkedFile) Close() error {
	c.fs.check("Close", c.name) //nolint:errcheck
	defer c.fs.closed.Add(1)
	return c.file.Close()
}

// badSectorFile fails every read that covers one byte, like a bad sector.
type badSectorFile struct {
	file
	sector int64
}

func (f *badSectorFile) ReadAt(p []byte, off int64) (int, error) {
	if off <= f.sector && f.sector < off+int64(len(p)) {
		return 0, errBadSector
	}
	return f.file.ReadAt(p, off)
}

// failingFile fails every read that reaches past limit, like a bad sector.
type failingFile struct {
	file
	limit int64
}

var errBadSector = errors.New("input/output error")

func (f *failingFile) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > f.limit {
		return 0, errBadSector
	}
	return f.file.ReadAt(p, off)
}

// oneRoot serves only "cam1_hi" from dir, as disk 1.
func oneRoot(dir string) Folders {
	return func(_ context.Context, path string, _, _ time.Time) (Lookup, bool) {
		if path != "cam1_hi" {
			return Lookup{}, false
		}
		return Lookup{Roots: []Root{{ID: 1, Dir: dir}}}, true
	}
}

// waitFor polls cond for up to 5 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// roots serves only "cam1_hi" from the given folders, as disks 1, 2, ...
func roots(dirs ...string) Folders {
	return func(_ context.Context, path string, _, _ time.Time) (Lookup, bool) {
		if path != "cam1_hi" {
			return Lookup{}, false
		}
		var l Lookup
		for i, d := range dirs {
			l.Roots = append(l.Roots, Root{ID: int64(i + 1), Dir: d})
		}
		return l, true
	}
}

// outSample is a sample of a clip, with its DTS in its track's time scale.
type outSample struct {
	dts     uint64
	sync    bool
	payload []byte
}

// clipSamples reads every sample of an fMP4 clip, by track.
func clipSamples(t *testing.T, b []byte) map[int][]outSample {
	t.Helper()
	_, parts := parseFMP4(t, b)
	out := map[int][]outSample{}
	for _, p := range parts {
		for _, tr := range p.Tracks {
			dts := tr.BaseTime
			for _, s := range tr.Samples {
				out[tr.ID] = append(out[tr.ID], outSample{dts: dts, sync: !s.IsNonSyncSample, payload: s.Payload})
				dts += uint64(s.Duration)
			}
		}
	}
	return out
}

// tags lists the payloads of samples as "a0 a1 b2 ...".
func tags(samples []outSample) string {
	var parts []string
	for _, s := range samples {
		parts = append(parts, string(s.payload[0])+strconv.Itoa(int(s.payload[1])))
	}
	return strings.Join(parts, " ")
}

// listAnswer is one /list entry.
type listAnswer struct {
	Start    time.Time `json:"start"`
	Duration float64   `json:"duration"`
	URL      string    `json:"url"`
}

func decodeList(t *testing.T, a httpAnswer) []listAnswer {
	t.Helper()
	if a.status != http.StatusOK {
		t.Fatalf("status %d: %s", a.status, a.body)
	}
	var out []listAnswer
	if err := json.Unmarshal(a.body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// mp4Samples reads every sample of a plain MP4 clip, by track. It fails
// when a sample's payload is not in the file.
func mp4Samples(t *testing.T, b []byte) map[int][]outSample {
	t.Helper()
	var p pmp4.Presentation
	if err := p.Unmarshal(bytes.NewReader(b)); err != nil {
		t.Fatalf("mp4: %v", err)
	}
	out := map[int][]outSample{}
	for _, tr := range p.Tracks {
		dts := uint64(int64(tr.TimeOffset))
		for _, s := range tr.Samples {
			pl, err := s.GetPayload()
			if err != nil {
				t.Fatalf("mp4 sample payload: %v", err)
			}
			out[tr.ID] = append(out[tr.ID], outSample{dts: dts, sync: !s.IsNonSyncSample, payload: pl})
			dts += uint64(s.Duration)
		}
	}
	return out
}
