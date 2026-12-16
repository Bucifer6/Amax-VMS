// Part of the golden generator; see make-golden.sh. Not built with the server.
// Stubs and copies adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See ../../LICENSE.mediamtx.

package playback

// Golden generator. Runs MediaMTX v1.22.1's own playback code (copied
// unchanged, except one Go 1.27 struct literal) on fMP4 segments built with
// mediacommon, and records every answer for the Amax port to compare with.
//
//	GOLDEN_OUT=/path/golden.json go test -run TestGenerateGolden ./internal/playback

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4/seekablebuffer"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/recordstore"
	"github.com/bluenviron/mediamtx/internal/test"
)

var (
	gSPS = []byte{
		0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
		0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
		0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9, 0x20,
	}
	gPPS = []byte{0x08, 0x06, 0x07, 0x08}
)

var streamID = uuid.MustParse("31564107-9e7e-4923-bf2f-631371a35397")

func videoTrack() *fmp4.InitTrack {
	return &fmp4.InitTrack{ID: 1, TimeScale: 90000, Codec: &mcodecs.H264{SPS: gSPS, PPS: gPPS}}
}

func audioTrack() *fmp4.InitTrack {
	return &fmp4.InitTrack{ID: 2, TimeScale: 48000, Codec: &mcodecs.MPEG4Audio{
		Config: mpeg4audio.AudioSpecificConfig{
			Type: mpeg4audio.ObjectTypeAACLC, SampleRate: 48000,
			ChannelCount:  2, //nolint:staticcheck
			ChannelConfig: 2,
		},
	}}
}

func build(t *testing.T, init fmp4.Init, parts fmp4.Parts) []byte {
	var b1, b2 seekablebuffer.Buffer
	if err := init.Marshal(&b1); err != nil {
		t.Fatal(err)
	}
	if err := parts.Marshal(&b2); err != nil {
		t.Fatal(err)
	}
	return append(b1.Bytes(), b2.Bytes()...)
}

func mtxi(num uint64, dts time.Duration) []amp4.IBox {
	return []amp4.IBox{&recordstore.Mtxi{StreamID: streamID, SegmentNumber: num, DTS: int64(dts)}}
}

// seg1: 62 s of video, 61 s of audio (MediaMTX's writeSegment1).
func seg1(t *testing.T, ud []amp4.IBox) []byte {
	return build(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack(), audioTrack()}, UserData: ud}, fmp4.Parts{{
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

// seg2: 4 s (MediaMTX's writeSegment2).
func seg2(t *testing.T, ud []amp4.IBox) []byte {
	return build(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack(), audioTrack()}, UserData: ud}, fmp4.Parts{
		{Tracks: []*fmp4.PartTrack{{ID: 1, Samples: []*fmp4.Sample{{Duration: 90000, Payload: []byte{7, 8}}}}}},
		{Tracks: []*fmp4.PartTrack{{ID: 2, Samples: []*fmp4.Sample{
			{Duration: 48000, Payload: []byte{5, 6}},
			{Duration: 48000, Payload: []byte{7, 8}},
		}}}},
		{SequenceNumber: 5, Tracks: []*fmp4.PartTrack{{ID: 1, BaseTime: 90000, Samples: []*fmp4.Sample{
			{Duration: 90000, Payload: []byte{9, 10}},
			{Duration: 90000, Payload: []byte{11, 12}},
			{Duration: 90000, Payload: []byte{13, 14}},
		}}}},
	})
}

// seg3: video only, 1 s (MediaMTX's writeSegment3).
func seg3(t *testing.T) []byte {
	return build(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}}, fmp4.Parts{{
		Tracks: []*fmp4.PartTrack{{ID: 1, Samples: []*fmp4.Sample{{Duration: 90000, Payload: []byte{13, 14}}}}},
	}})
}

// oneSample: video only, one 1 s sample.
func oneSample(t *testing.T, nonSync bool, payload []byte) []byte {
	return build(t, fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}}, fmp4.Parts{{
		Tracks: []*fmp4.PartTrack{{ID: 1, Samples: []*fmp4.Sample{{Duration: 90000, IsNonSyncSample: nonSync, Payload: payload}}}},
	}})
}

// cached: an init only, with 50 s in mvhd (MediaMTX's TestOnListCachedDuration).
func cached(t *testing.T) []byte {
	f, err := os.Create(filepath.Join(t.TempDir(), "cached.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	init := fmp4.Init{Tracks: []*fmp4.InitTrack{videoTrack()}}
	if err = init.Marshal(f); err != nil {
		t.Fatal(err)
	}
	if err = writeDuration(f, 50*time.Second); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeDuration(f io.ReadWriteSeeker, d time.Duration) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	buf := make([]byte, 8)
	if _, err := io.ReadFull(f, buf); err != nil {
		return err
	}
	ftypSize := uint32(buf[0])<<24 | uint32(buf[1])<<16 | uint32(buf[2])<<8 | uint32(buf[3])
	if _, err := f.Seek(int64(ftypSize), io.SeekStart); err != nil {
		return err
	}
	if _, err := io.ReadFull(f, buf); err != nil {
		return err
	}
	moovSize := uint32(buf[0])<<24 | uint32(buf[1])<<16 | uint32(buf[2])<<8 | uint32(buf[3])
	moovPos, err := f.Seek(8, io.SeekCurrent)
	if err != nil {
		return err
	}
	var mvhd amp4.Mvhd
	if _, err = amp4.Unmarshal(f, uint64(moovSize-8), &mvhd, amp4.Context{}); err != nil {
		return err
	}
	mvhd.DurationV0 = uint32(d / time.Millisecond)
	if _, err = f.Seek(moovPos, io.SeekStart); err != nil {
		return err
	}
	_, err = amp4.Marshal(f, &mvhd, amp4.Context{})
	return err
}

type gRequest struct {
	Method  string            `json:"method"`
	Target  string            `json:"target"`
	Headers map[string]string `json:"headers,omitempty"`
}

type gResponse struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers"`
	Body    string              `json:"body"` // base64
}

type gCase struct {
	Name     string            `json:"name"`
	Auth     string            `json:"auth"` // "accept" or "check" (myuser:mypass only)
	Dirs     []string          `json:"dirs,omitempty"`
	Files    map[string]string `json:"files,omitempty"` // name -> sha256 of the blob
	Request  gRequest          `json:"request"`
	Response gResponse         `json:"response"`
}

type gFile struct {
	name string
	data []byte
}

func q(kv ...string) string {
	var b bytes.Buffer
	for i := 0; i < len(kv); i += 2 {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(kv[i])
		b.WriteByte('=')
		b.WriteString(urlQueryEscape(kv[i+1]))
	}
	return b.String()
}

func TestGenerateGolden(t *testing.T) {
	out := os.Getenv("GOLDEN_OUT")
	if out == "" {
		t.Skip("GOLDEN_OUT not set")
	}

	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("myuser:mypass"))
	wrong := "Basic " + base64.StdEncoding.EncodeToString([]byte("myuser:nope"))

	p := "cam1_hi/"
	three := []gFile{
		{p + "2008-11-07_11-22-00-500000Z.mp4", seg1(t, nil)},
		{p + "2008-11-07_11-23-02-500000Z.mp4", seg2(t, nil)},
		{p + "2009-11-07_11-23-02-500000Z.mp4", seg2(t, nil)},
	}
	mtxiSet := []gFile{
		{p + "2008-11-07_11-22-00-500000Z.mp4", seg1(t, mtxi(4, 11*time.Second))},
		{p + "2008-11-07_11-23-02-500000Z.mp4", seg2(t, mtxi(5, 73*time.Second))},
		{p + "2008-11-07_11-23-04-500000Z.mp4", seg2(t, mtxi(6, 75*time.Second))},
	}
	noMtxiSet := []gFile{
		{p + "2008-11-07_11-22-00-500000Z.mp4", seg1(t, nil)},
		{p + "2008-11-07_11-23-02-500000Z.mp4", seg2(t, nil)},
		{p + "2008-11-07_11-23-04-500000Z.mp4", seg2(t, nil)},
	}
	mtxiBreak := []gFile{
		{p + "2008-11-07_11-22-00-500000Z.mp4", seg1(t, mtxi(4, 11*time.Second))},
		{p + "2008-11-07_11-23-02-500000Z.mp4", seg2(t, mtxi(6, 73*time.Second))},
	}
	zones := []gFile{
		// 09:52:00.000001Z + 62 s = 09:53:02.000001Z; next starts 0.999998 s later.
		{p + "2008-11-07_11-22-00-000001+0130.mp4", seg1(t, nil)},
		{p + "2008-11-07_04-53-02-999999-0500.mp4", seg2(t, nil)},
		{p + "2008-11-07_09-53-10-000000Z.mp4", seg2(t, nil)},
		{p + "notes.txt", []byte("not a segment")},
	}
	gap := []gFile{
		{p + "2008-11-07_11-22-00-500000Z.mp4", seg1(t, nil)},
		{p + "2008-11-07_11-23-10-500000Z.mp4", seg2(t, nil)},
	}
	diffInit := []gFile{
		{p + "2008-11-07_11-22-00-500000Z.mp4", seg1(t, nil)},
		{p + "2008-11-07_11-23-02-500000Z.mp4", seg3(t)},
	}
	betweenBefore := []gFile{
		{p + "2008-11-07_11-22-00-000000Z.mp4", oneSample(t, false, []byte{1, 2})},
		{p + "2008-11-07_11-22-01-000000Z.mp4", oneSample(t, true, []byte{3, 4})},
	}
	betweenAfter := []gFile{
		{p + "2008-11-07_11-22-00-000000Z.mp4", oneSample(t, false, []byte{1, 2})},
		{p + "2008-11-07_11-22-01-000000Z.mp4", oneSample(t, false, []byte{3, 4})},
	}
	lastSample := []gFile{
		{p + "2008-11-07_11-22-00-000000Z.mp4", oneSample(t, false, []byte{1, 2})},
	}
	cachedSet := []gFile{{p + "2008-11-07_11-22-00-500000Z.mp4", cached(t)}}
	single := []gFile{{p + "2008-11-07_11-22-00-500000Z.mp4", seg1(t, nil)}}

	type spec struct {
		name    string
		auth    string
		files   []gFile
		method  string
		target  string
		headers map[string]string
	}
	get := func(args ...string) string { return "/get?" + q(args...) }
	list := func(args ...string) string { return "/list?" + q(args...) }
	a := map[string]string{"Authorization": basic}

	specs := []spec{
		{"list/unfiltered", "accept", three, "GET", list("path", "cam1_hi"), a},
		{"list/filtered", "accept", three, "GET", list("path", "cam1_hi", "start", "2008-11-07T11:22:01.5Z", "end", "2009-11-07T11:23:04.5Z"), a},
		{"list/filtered-offset-zone", "accept", three, "GET", list("path", "cam1_hi", "start", "2008-11-07T12:52:01.5+01:30", "end", "2009-11-07T06:23:04.5-05:00"), a},
		{"list/filtered-and-gap", "accept", []gFile{three[0], {p + "2008-11-07_11-24-02-500000Z.mp4", seg2(t, nil)}}, "GET", list("path", "cam1_hi", "start", "2008-11-07T11:23:20.5Z", "end", "2009-11-07T11:23:04.5Z"), a},
		{"list/different-init", "accept", diffInit, "GET", list("path", "cam1_hi"), a},
		{"list/start-after-duration", "accept", single, "GET", list("path", "cam1_hi", "start", "2010-11-07T11:23:20.5Z"), a},
		{"list/start-before-first", "accept", three, "GET", list("path", "cam1_hi", "start", "2007-11-07T11:23:20.5Z"), a},
		{"list/start-in-gap-after-first", "accept", gap, "GET", list("path", "cam1_hi", "start", "2008-11-07T11:23:05Z"), a},
		{"list/end-inside-first", "accept", three, "GET", list("path", "cam1_hi", "end", "2008-11-07T11:22:30Z"), a},
		{"list/cached-duration", "accept", cachedSet, "GET", list("path", "cam1_hi"), a},
		{"list/zones-and-microseconds", "accept", zones, "GET", list("path", "cam1_hi"), a},
		{"list/mtxi", "accept", mtxiSet, "GET", list("path", "cam1_hi"), a},
		{"list/mtxi-break", "accept", mtxiBreak, "GET", list("path", "cam1_hi"), a},
		{"list/gap", "accept", gap, "GET", list("path", "cam1_hi"), a},
		{"list/invalid-path", "accept", single, "GET", list("path", "group/../cam1"), nil},
		{"list/empty-path", "accept", single, "GET", "/list", nil},
		{"list/bad-characters", "accept", single, "GET", list("path", "cam<1>&x"), nil},
		{"list/leading-slash", "accept", single, "GET", list("path", "/cam1_hi"), nil},
		{"list/not-configured", "accept", single, "GET", list("path", "cam2_hi"), a},
		{"list/invalid-start", "accept", single, "GET", list("path", "cam1_hi", "start", "yesterday"), a},
		{"list/invalid-end", "accept", single, "GET", list("path", "cam1_hi", "end", "2008-11-07"), a},
		{"list/auth-no-credentials", "check", single, "GET", list("path", "cam1_hi"), nil},
		{"list/auth-bearer-user-pass", "check", single, "GET", list("path", "cam1_hi"), map[string]string{"Authorization": "Bearer myuser:mypass"}},
		{"list/auth-wrong-password", "check", single, "GET", list("path", "cam1_hi"), map[string]string{"Authorization": wrong}},
		{"list/auth-checked-before-configured", "check", single, "GET", list("path", "cam2_hi"), nil},
		{"list/origin", "accept", single, "GET", list("path", "cam1_hi"), map[string]string{"Authorization": basic, "Origin": "https://app.example"}},
		// no trusted proxies: the URL scheme follows the connection.
		{"list/x-forwarded-proto", "accept", single, "GET", list("path", "cam1_hi"), map[string]string{"Authorization": basic, "X-Forwarded-Proto": "https"}},
		{"cors/preflight", "accept", nil, "OPTIONS", "/list", map[string]string{"Origin": "https://app.example", "Access-Control-Request-Method": "GET"}},
		{"cors/preflight-unknown-path", "accept", nil, "OPTIONS", "/nothing", map[string]string{"Access-Control-Request-Method": "GET"}},
		{"cors/options-without-request-method", "accept", nil, "OPTIONS", "/list", nil},
		{"route/unknown", "accept", nil, "GET", "/nothing", nil},
		{"route/root", "accept", nil, "GET", "/", nil},
		{"route/post-list", "accept", single, "POST", list("path", "cam1_hi"), a},
		{"route/head-list", "accept", single, "HEAD", list("path", "cam1_hi"), a},
	}
	for _, format := range []string{"fmp4", "mp4"} {
		specs = append(specs,
			spec{"get/" + format + "-no-mtxi", "accept", noMtxiSet, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3", "format", format), a},
			spec{"get/" + format + "-mtxi", "accept", mtxiSet, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3", "format", format), a},
			spec{"get/" + format + "-mtxi-whole", "accept", mtxiSet, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:22:00.5Z", "duration", "100", "format", format), a},
			spec{"get/" + format + "-middle-of-last-sample", "accept", lastSample, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:22:00.5Z", "duration", "3", "format", format), a},
			spec{"get/" + format + "-zones-and-microseconds", "accept", zones, "GET", get("path", "cam1_hi", "start", "2008-11-07T09:53:01Z", "duration", "5", "format", format), a},
			spec{"get/" + format + "-gap-stops", "accept", gap, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "15", "format", format), a},
		)
	}
	specs = append(specs,
		spec{"get/default-format", "accept", noMtxiSet, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3"), a},
		spec{"get/go-duration", "accept", noMtxiSet, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3s"), a},
		spec{"get/different-init", "accept", diffInit, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "2", "format", "fmp4"), a},
		spec{"get/between-segments-idr-before", "accept", betweenBefore, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:22:00.5Z", "duration", "3", "format", "fmp4"), a},
		spec{"get/between-segments-idr-after", "accept", betweenAfter, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:22:00.5Z", "duration", "3", "format", "fmp4"), a},
		spec{"get/start-after-all", "accept", noMtxiSet, "GET", get("path", "cam1_hi", "start", "2010-11-07T11:23:01.5Z", "duration", "3"), a},
		spec{"get/before-first", "accept", noMtxiSet, "GET", get("path", "cam1_hi", "start", "2007-11-07T11:23:01.5Z", "duration", "1"), a},
		spec{"get/negative-duration", "accept", noMtxiSet, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "-1"), a},
		spec{"get/invalid-path", "accept", single, "GET", get("path", "group/../cam1", "start", "2008-11-07T11:23:01.5Z", "duration", "3"), nil},
		spec{"get/missing-start", "accept", single, "GET", get("path", "cam1_hi", "duration", "3"), a},
		spec{"get/invalid-duration", "accept", single, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "soon"), a},
		spec{"get/invalid-format", "accept", single, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3", "format", "mkv"), a},
		spec{"get/not-configured", "accept", single, "GET", get("path", "cam2_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3"), a},
		spec{"get/auth-no-credentials", "check", single, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3"), nil},
		spec{"get/auth-bearer-token", "check", single, "GET", get("path", "cam1_hi", "start", "2008-11-07T11:23:01.5Z", "duration", "3"), map[string]string{"Authorization": "Bearer sometoken"}},
	)

	blobs := map[string]string{}
	var cases []gCase
	for _, sp := range specs {
		dir := t.TempDir()
		c := gCase{Name: sp.name, Auth: sp.auth, Files: map[string]string{}}
		c.Dirs = []string{"cam1_hi"}
		if err := os.MkdirAll(filepath.Join(dir, "cam1_hi"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range sp.files {
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(f.name)), f.data, 0o644); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(f.data)
			key := hex.EncodeToString(sum[:])
			blobs[key] = base64.StdEncoding.EncodeToString(f.data)
			c.Files[f.name] = key
		}

		am := test.NilAuthManager
		if sp.auth == "check" {
			am = &test.AuthManager{AuthenticateImpl: func(req *auth.Request) (*auth.Result, *auth.Error) {
				if req.Credentials.User == "myuser" && req.Credentials.Pass == "mypass" {
					return &auth.Result{User: "myuser"}, nil
				}
				return nil, &auth.Error{
					Wrapped:        errors.New("wrong credentials"),
					AskCredentials: req.EnableAskCredentials && req.Credentials.User == "" && req.Credentials.Pass == "" && req.Credentials.Token == "",
				}
			}}
		}

		s := &Server{
			Address:      "127.0.0.1:0",
			AllowOrigins: []string{"*"},
			ReadTimeout:  conf.Duration(10 * time.Second),
			WriteTimeout: conf.Duration(10 * time.Second),
			PathConfs: map[string]*conf.Path{
				"cam1_hi": {
					Name:         "cam1_hi",
					RecordPath:   filepath.ToSlash(dir) + "/%path/%Y-%m-%d_%H-%M-%S-%f%z",
					RecordFormat: conf.RecordFormatFMP4,
				},
			},
			AuthManager: am,
			Parent:      test.NilLogger,
		}
		if err := s.Initialize(); err != nil {
			t.Fatal(err)
		}

		req, err := http.NewRequest(sp.method, "http://"+s.Addr()+sp.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "localhost:9996"
		for k, v := range sp.headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		s.Close()

		h := map[string][]string{}
		for k, v := range res.Header {
			if k == "Date" {
				continue
			}
			h[k] = v
		}
		c.Request = gRequest{Method: sp.method, Target: sp.target, Headers: sp.headers}
		c.Response = gResponse{Status: res.StatusCode, Headers: h, Body: base64.StdEncoding.EncodeToString(body)}
		cases = append(cases, c)
		t.Logf("%-40s %d %d bytes", sp.name, res.StatusCode, len(body))
	}

	b, err := json.MarshalIndent(map[string]any{
		"about":    "Answers of MediaMTX v1.22.1 internal/playback and internal/recordstore to these requests, for these segments. Made by testdata/mtxgolden/make-golden.sh. Do not edit.",
		"mediamtx": "v1.22.1",
		"blobs":    blobs,
		"cases":    cases,
	}, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
