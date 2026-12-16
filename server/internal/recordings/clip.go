// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: internal/playback/on_get.go (seekAndMux, onGet, parseDuration).
//
// Changes: segments come from several roots; unreadable segments at the
// start are skipped; a segment that cannot be read later ends the clip
// cleanly (the muxer flushes); WriteClip can join segments across a short
// gap (MaxJoinGap) and reports what it wrote, on the clip's timeline;
// Amax-Unavailable and Amax-Skipped headers.

package recordings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

// ClipOptions changes how WriteClip writes.
type ClipOptions struct {
	Format     string        // "fmp4" (default) or "mp4"
	MaxJoinGap time.Duration // 0: stop at the first segment that can't be concatenated, as MediaMTX
	// Holes are stretches whose recordings can't be read now, such as
	// those of a recording disk that is not connected. With MaxJoinGap, a
	// break is joined when what it leaves of them is at most MaxJoinGap,
	// so the clip goes on with the readable part after the hole; the
	// break is in Joined.
	Holes []Gap
}

// Gap is a stretch of time with no video.
type Gap struct{ From, To time.Time }

// ClipReport says what WriteClip wrote.
type ClipReport struct {
	From, To    time.Time // wall-clock range of the samples written
	Bytes       int64     // bytes written to w
	Joined      []Gap     // gaps crossed (only with MaxJoinGap > 0)
	Stop        string    // why it ended before start+duration: "", "gap", "tracks", "unreadable", "end"
	StopAt      time.Time // when Stop is not ""
	Unavailable []Unavailable
	Skipped     int
}

func parseDuration(raw string) (time.Duration, error) {
	// seconds
	if secs, err := strconv.ParseFloat(raw, 64); err == nil {
		return time.Duration(secs * float64(time.Second)), nil
	}

	// deprecated, golang format
	return time.ParseDuration(raw)
}

func newMuxer(format string, w io.Writer) (muxer, error) {
	switch format {
	case "", "fmp4":
		return &muxerFMP4{w: w}, nil

	case "mp4":
		return &muxerMP4{w: w}, nil

	default:
		return nil, fmt.Errorf("%w: %s", ErrBadFormat, format)
	}
}

// WriteClip is /get without HTTP or authorisation. It writes nothing and
// returns ErrNotFound when nothing playable is in range. Other errors after
// Bytes > 0 mean the clip was cut short.
func (s *Server) WriteClip(
	ctx context.Context,
	w io.Writer,
	path string,
	start time.Time,
	duration time.Duration,
	opt ClipOptions,
) (ClipReport, error) {
	if err := checkPathName(path); err != nil {
		return ClipReport{}, badPathError(path, err)
	}

	if _, err := newMuxer(opt.Format, io.Discard); err != nil {
		return ClipReport{}, err
	}

	end := start.Add(duration)
	l, ok := s.lookup(ctx, path, &start, &end)
	if !ok {
		return ClipReport{}, &notConfiguredError{path}
	}

	return s.clip(ctx, s.newRequest(l), w, path, start, duration, opt)
}

// countingWriter counts what reaches the client and remembers the first
// write error, so a client that went away is told apart from a disk error.
type countingWriter struct {
	w   io.Writer
	n   int64
	err error
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if err != nil && c.err == nil {
		c.err = err
	}
	return n, err
}

func (s *Server) clip(
	ctx context.Context,
	rq *request,
	w io.Writer,
	path string,
	start time.Time,
	duration time.Duration,
	opt ClipOptions,
) (ClipReport, error) {
	var rep ClipReport

	cw := &countingWriter{w: w}
	inner, err := newMuxer(opt.Format, cw)
	if err != nil {
		return rep, err
	}
	tm := &trackingMuxer{inner: inner}

	end := start.Add(duration)
	segments, err := s.findSegments(ctx, rq, path, &start, &end)
	if err == nil {
		err = s.seekAndMux(ctx, rq, segments, start, duration, tm, cw, opt.MaxJoinGap, opt.Holes, &rep)
	}

	rep.Bytes = cw.n
	rep.Unavailable, rep.Skipped = rq.state()
	rep.From, rep.To = tm.writtenRange(start)
	if rep.Stop != "" {
		rep.StopAt = rep.To
	}
	if err != nil {
		if errors.Is(err, ErrNotFound) && rep.Bytes == 0 {
			return rep, ErrNotFound
		}
		return rep, err
	}
	return rep, nil
}

// openSegment opens a segment for muxing and reads its header.
func openSegment(ctx context.Context, seg *segment) (*guardedFile, *fmp4.Init, error) {
	f, err := openGuarded(ctx, seg.ru, seg.path, muxBlockSize)
	if err != nil {
		return nil, nil, err
	}

	init, _, err := segmentReadHeader(f)
	if err != nil {
		f.Close()
		return nil, nil, err
	}

	return f, init, nil
}

// stopReason says why a segment cannot follow the previous one.
func stopReason(prev, cur *fmp4.Init) string {
	if !tracksIdentical(prev.Tracks, cur.Tracks) {
		return "tracks"
	}
	return "gap"
}

func (s *Server) seekAndMux(
	ctx context.Context,
	rq *request,
	segments []*segment,
	start time.Time,
	duration time.Duration,
	m *trackingMuxer,
	cw *countingWriter,
	maxJoinGap time.Duration,
	holes []Gap,
	rep *ClipReport,
) error {
	var files []*guardedFile
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()

	// readFailed decides what a failed open, header or part read means:
	// a cancelled request or a client that went away ends at once;
	// anything else is a segment that cannot be read. A segment is
	// reported once, even when it fails again while the muxer flushes.
	skipped := map[*segment]bool{}
	readFailed := func(seg *segment, err error) error {
		if cw.err != nil {
			return cw.err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !errors.Is(err, errGone) && !skipped[seg] {
			skipped[seg] = true
			rq.skip(seg, err)
		}
		return nil
	}

	// flush writes what the muxer holds. With format=mp4, the payloads
	// are read only now, after the file's header: a read that fails cuts
	// the file short. The segment is still reported, with Stop
	// "unreadable", and the error is returned.
	flush := func() error {
		err := m.flush()
		if err == nil {
			return nil
		}
		if cw.err != nil {
			return cw.err
		}
		var pe *payloadError
		if errors.As(err, &pe) {
			if err2 := readFailed(pe.seg, pe.err); err2 != nil {
				return err2
			}
			rep.Stop = "unreadable"
		}
		return err
	}

	// skip unreadable segments at the start.
	first := -1
	var f *guardedFile
	var firstInit *fmp4.Init
	for i, seg := range segments {
		var err error
		f, firstInit, err = openSegment(ctx, seg)
		if err == nil {
			files = append(files, f)
			first = i
			break
		}
		if err2 := readFailed(seg, err); err2 != nil {
			return err2
		}
	}
	if first < 0 {
		return ErrNotFound
	}

	m.writeInit(&fmp4.Init{
		Tracks: firstInit.Tracks,
	})

	firstMtxi := findMtxi(firstInit.UserData)
	startOffset := segments[first].start.Sub(start) // this is negative
	dts := startOffset
	prevInit := firstInit
	prevStart := segments[first].start

	// After a join, DTS are counted from the joined segment.
	refMtxi := firstMtxi
	refOffset := startOffset

	end := start.Add(duration)

	m.seg = segments[first]
	segmentDuration, err := segmentFMP4MuxParts(ctx, f, dts, duration, firstInit.Tracks, m)
	if err != nil {
		if err2 := readFailed(segments[first], err); err2 != nil {
			return err2
		}
		rep.Stop = "unreadable"
		return flush()
	}

	// segmentEnd is where the segment's video ends by its file name, as
	// MediaMTX's legacy concatenation check needs. clipEnd is where it
	// ends in the clip. They differ after segments joined by their mtxi
	// DTS, because file names follow the server clock and DTS the
	// camera's. The report uses clipEnd.
	segmentEnd := segments[first].start.Add(segmentDuration)
	clipEnd := start.Add(dts + segmentDuration)

	for _, seg := range segments[first+1:] {
		f, init, err := openSegment(ctx, seg)
		if err != nil {
			if err2 := readFailed(seg, err); err2 != nil {
				return err2
			}
			rep.Stop = "unreadable"
			break
		}
		files = append(files, f)

		// a copy of the segment just written.
		if seg.start.Equal(prevStart) && tracksIdentical(prevInit.Tracks, init.Tracks) {
			continue
		}

		if segmentFMP4CanBeConcatenated(prevInit, segmentEnd, init, seg.start) {
			if refMtxi != nil {
				mtxi := findMtxi(init.UserData)
				dts = time.Duration(mtxi.DTS-refMtxi.DTS) + refOffset
			} else { // legacy method
				dts = seg.start.Sub(start) // this is positive
			}
		} else {
			if maxJoinGap <= 0 {
				rep.Stop = stopReason(prevInit, init)
				break
			}
			if !tracksIdentical(firstInit.Tracks, init.Tracks) {
				rep.Stop = "tracks"
				break
			}
			// the joined segment starts in the clip at its file start time.
			gap := seg.start.Sub(clipEnd)
			if gap > maxJoinGap && uncovered(clipEnd, seg.start, holes) > maxJoinGap {
				rep.Stop = "gap"
				break
			}
			if gap > 0 {
				rep.Joined = append(rep.Joined, Gap{From: clipEnd, To: seg.start})
			}

			// a new DTS reference: the segment's file start time.
			dts = seg.start.Sub(start)
			refMtxi = findMtxi(init.UserData)
			refOffset = dts
			m.startJoin()
		}

		m.seg = seg
		segmentDuration, err = segmentFMP4MuxParts(ctx, f, dts, duration, firstInit.Tracks, m)
		if err != nil {
			if err2 := readFailed(seg, err); err2 != nil {
				return err2
			}
			rep.Stop = "unreadable"
			break
		}

		segmentEnd = seg.start.Add(segmentDuration)
		clipEnd = start.Add(dts + segmentDuration)
		prevInit = init
		prevStart = seg.start
	}

	if rep.Stop == "" && clipEnd.Before(end) {
		rep.Stop = "end"
	}

	return flush()
}

// payloadError is a failed read of a sample's payload. With format=mp4 it
// comes from the muxer's flush, so it names the segment.
type payloadError struct {
	seg *segment
	err error
}

func (e *payloadError) Error() string { return e.err.Error() }
func (e *payloadError) Unwrap() error { return e.err }

// trackingMuxer passes samples to the real muxer. It records the range
// written, and after a join drops samples whose DTS would not increase
// until the next sync sample.
type trackingMuxer struct {
	inner  muxer
	tracks map[int]*trackState
	cur    *trackState
	seg    *segment // the segment being muxed, named in payload errors
}

type trackState struct {
	timeScale uint32

	last    int64 // DTS of the last sample passed on
	hasLast bool

	firstVisible int64 // DTS of the first sample at or after the clip start
	end          int64 // end DTS of the last visible sample
	hasVisible   bool

	mode joinMode
}

type joinMode int

const (
	joinNone     joinMode = iota
	joinChecking          // first sample after a join
	joinDropping          // dropping until a sync sample with a larger DTS
)

func (t *trackingMuxer) writeInit(init *fmp4.Init) {
	t.tracks = map[int]*trackState{}
	for _, track := range init.Tracks {
		t.tracks[track.ID] = &trackState{timeScale: track.TimeScale}
	}
	t.inner.writeInit(init)
}

func (t *trackingMuxer) setTrack(trackID int) {
	t.cur = t.tracks[trackID]
	t.inner.setTrack(trackID)
}

func (t *trackingMuxer) startJoin() {
	for _, tr := range t.tracks {
		if tr.hasLast {
			tr.mode = joinChecking
		}
	}
}

func (t *trackingMuxer) writeSample(
	dts int64,
	ptsOffset int32,
	isNonSyncSample bool,
	payloadSize uint32,
	getPayload func() ([]byte, error),
) error {
	tr := t.cur
	if tr != nil {
		switch tr.mode {
		case joinChecking:
			if dts <= tr.last {
				tr.mode = joinDropping
				return nil
			}
			tr.mode = joinNone

		case joinDropping:
			if isNonSyncSample || dts <= tr.last {
				return nil
			}
			tr.mode = joinNone
		}

		tr.last = dts
		tr.hasLast = true
		if dts >= 0 {
			if !tr.hasVisible {
				tr.firstVisible = dts
				tr.end = dts
				tr.hasVisible = true
			}
			tr.end = max(tr.end, dts)
		}
	}

	seg := t.seg
	return t.inner.writeSample(dts, ptsOffset, isNonSyncSample, payloadSize, func() ([]byte, error) {
		b, err := getPayload()
		if err != nil {
			return nil, &payloadError{seg: seg, err: err}
		}
		return b, nil
	})
}

func (t *trackingMuxer) writeFinalDTS(dts int64) {
	if tr := t.cur; tr != nil && tr.hasVisible {
		tr.end = max(tr.end, dts)
	}
	t.inner.writeFinalDTS(dts)
}

func (t *trackingMuxer) flush() error {
	return t.inner.flush()
}

// writtenRange is the wall-clock range of the visible samples.
func (t *trackingMuxer) writtenRange(start time.Time) (time.Time, time.Time) {
	var from, to time.Time
	for _, tr := range t.tracks {
		if !tr.hasVisible {
			continue
		}
		f := start.Add(durationMp4ToGo(tr.firstVisible, tr.timeScale))
		e := start.Add(durationMp4ToGo(tr.end, tr.timeScale))
		if from.IsZero() || f.Before(from) {
			from = f
		}
		if to.IsZero() || e.After(to) {
			to = e
		}
	}
	return from, to
}

// getWriter sends the 200 headers on the first write, as MediaMTX's
// writerWrapper does, plus the Amax headers known at that moment.
type getWriter struct {
	w       http.ResponseWriter
	rq      *request
	written bool
	err     error // first write error: the client went away
}

func (g *getWriter) Write(p []byte) (int, error) {
	if !g.written {
		g.written = true
		g.w.Header().Set("Accept-Ranges", "none")
		g.w.Header().Set("Content-Type", "video/mp4")
		unavailable, skipped := g.rq.state()
		setAmaxHeaders(g.w.Header(), unavailable, skipped)
	}
	n, err := g.w.Write(p)
	if err != nil && g.err == nil {
		g.err = err
	}
	return n, err
}

func (s *Server) onGet(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	pathName := query.Get("path")

	// validate path name before passing it to the authentication manager
	if err := checkPathName(pathName); err != nil {
		s.writeError(w, http.StatusBadRequest, badPathError(pathName, err))
		return
	}

	if !s.doAuth(w, r, pathName) {
		return
	}

	start, err := time.Parse(time.RFC3339, query.Get("start"))
	if err != nil {
		s.writeError(w, http.StatusBadRequest, fmt.Errorf("invalid start: %w", err))
		return
	}

	duration, err := parseDuration(query.Get("duration"))
	if err != nil {
		s.writeError(w, http.StatusBadRequest, fmt.Errorf("invalid duration: %w", err))
		return
	}

	format := query.Get("format")
	if _, err = newMuxer(format, io.Discard); err != nil {
		s.writeError(w, http.StatusBadRequest, err)
		return
	}

	end := start.Add(duration)
	l, ok := s.lookup(r.Context(), pathName, &start, &end)
	if !ok {
		s.writeError(w, http.StatusBadRequest, &notConfiguredError{pathName})
		return
	}

	rq := s.newRequest(l)
	ww := &getWriter{w: w, rq: rq}

	rep, err := s.clip(r.Context(), rq, ww, pathName, start, duration, ClipOptions{Format: format})
	if err != nil {
		// user aborted the download
		if ww.err != nil || errors.Is(err, context.Canceled) {
			return
		}

		// nothing has been written yet; send back JSON
		if !ww.written {
			setAmaxHeaders(w.Header(), rep.Unavailable, rep.Skipped)
			if errors.Is(err, ErrNotFound) {
				s.writeError(w, http.StatusNotFound, err)
			} else {
				s.writeError(w, http.StatusBadRequest, err)
			}
			return
		}

		// something has already been written: abort and write logs only
		s.log.Warn("Recorded video stopped part way", "path", pathName, "error", err)
		return
	}
}

// uncovered is how much of [from, to) none of holes covers.
func uncovered(from, to time.Time, holes []Gap) time.Duration {
	left := to.Sub(from)
	if left <= 0 || len(holes) == 0 {
		return max(left, 0)
	}
	hs := make([]Gap, 0, len(holes))
	for _, h := range holes {
		f, t := h.From, h.To
		if f.Before(from) {
			f = from
		}
		if t.After(to) {
			t = to
		}
		if t.After(f) {
			hs = append(hs, Gap{f, t})
		}
	}
	slices.SortFunc(hs, func(a, b Gap) int { return a.From.Compare(b.From) })
	at := from
	for _, h := range hs {
		if h.From.After(at) {
			at = h.From
		}
		if h.To.After(at) {
			left -= h.To.Sub(at)
			at = h.To
		}
	}
	return left
}
