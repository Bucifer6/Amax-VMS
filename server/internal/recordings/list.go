// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: internal/playback/on_list.go.
//
// Changes: segments come from several roots; a segment that cannot be read
// is skipped (counted in Amax-Skipped) instead of failing the whole list
// with 500; two segments with the same exact start and identical tracks
// count once; Amax-Unavailable and Amax-Skipped headers; no trusted
// proxies, so the URL scheme follows the connection.

package recordings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

// Span is one entry of /list.
type Span struct {
	Start    time.Time
	Duration time.Duration
}

// ListResult is what List found.
type ListResult struct {
	Spans       []Span
	Unavailable []Unavailable
	Skipped     int
}

type parsedSegment struct {
	start    time.Time
	init     *fmp4.Init
	duration time.Duration
}

// parseSegments reads the header and duration of each segment, at most
// maxParallelSegmentReads at once. A segment that cannot be read is
// skipped and reported; its entry stays nil.
func (s *Server) parseSegments(ctx context.Context, rq *request, segments []*segment) ([]*parsedSegment, error) {
	// process segments in parallel.
	// parallel random access should improve performance in most cases.
	// ref: https://pkolaczk.github.io/disk-parallelism/

	workerCount := min(maxParallelSegmentReads, len(segments))
	parsed := make([]*parsedSegment, len(segments))

	var wg sync.WaitGroup
	for worker := range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := worker; i < len(segments); i += workerCount {
				if ctx.Err() != nil {
					return
				}

				seg := segments[i]
				if seg.ru.gone.Load() {
					continue
				}

				init, duration, err := readHeaderAndDuration(ctx, seg)
				if err != nil {
					if ctx.Err() != nil || errors.Is(err, errGone) {
						continue
					}
					rq.skip(seg, err)
					continue
				}

				parsed[i] = &parsedSegment{start: seg.start, init: init, duration: duration}
			}
		}()
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return parsed, nil
}

// concatenateSegments is MediaMTX's, on Spans.
func concatenateSegments(parsed []*parsedSegment) []Span {
	out := []Span{}
	var prevInit *fmp4.Init

	for _, parsed := range parsed {
		if len(out) != 0 && segmentFMP4CanBeConcatenated(
			prevInit,
			out[len(out)-1].Start.Add(out[len(out)-1].Duration),
			parsed.init,
			parsed.start) {
			prevStart := out[len(out)-1].Start
			curEnd := parsed.start.Add(parsed.duration)
			out[len(out)-1].Duration = curEnd.Sub(prevStart)
		} else {
			out = append(out, Span{
				Start:    parsed.start,
				Duration: parsed.duration,
			})
		}

		prevInit = parsed.init
	}

	return out
}

// readable drops skipped segments, and copies of a segment: the same exact
// start and identical tracks. parsed is sorted by start.
func readable(parsed []*parsedSegment) []*parsedSegment {
	var out []*parsedSegment
	for _, p := range parsed {
		if p == nil || hasCopy(out, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// hasCopy reports whether out ends with a segment that has p's start and
// tracks.
func hasCopy(out []*parsedSegment, p *parsedSegment) bool {
	for i := len(out) - 1; i >= 0 && out[i].start.Equal(p.start); i-- {
		if tracksIdentical(out[i].init.Tracks, p.init.Tracks) {
			return true
		}
	}
	return false
}

// List is /list without HTTP or authorisation. Errors: ErrBadPath,
// ErrNotConfigured, ErrNotFound (Unavailable and Skipped are still set),
// or the context's error.
func (s *Server) List(ctx context.Context, path string, start, end *time.Time) (ListResult, error) {
	if err := checkPathName(path); err != nil {
		return ListResult{}, badPathError(path, err)
	}

	l, ok := s.lookup(ctx, path, start, end)
	if !ok {
		return ListResult{}, &notConfiguredError{path}
	}

	return s.list(ctx, s.newRequest(l), path, start, end)
}

func (s *Server) list(ctx context.Context, rq *request, path string, start, end *time.Time) (ListResult, error) {
	spans, err := s.listSpans(ctx, rq, path, start, end)
	res := ListResult{Spans: spans}
	res.Unavailable, res.Skipped = rq.state()
	return res, err
}

func (s *Server) listSpans(ctx context.Context, rq *request, path string, start, end *time.Time) ([]Span, error) {
	segments, err := s.findSegments(ctx, rq, path, start, end)
	if err != nil {
		return nil, err
	}

	parsed, err := s.parseSegments(ctx, rq, segments)
	if err != nil {
		return nil, err
	}

	parsed = readable(parsed)
	if len(parsed) == 0 {
		return nil, ErrNotFound
	}

	entries := concatenateSegments(parsed)

	if start != nil {
		firstEntry := entries[0]

		// when start is placed in a gap between the first and second segment,
		// or when there's no second segment,
		// the first segment is erroneously included with a negative duration.
		// remove it.
		if firstEntry.Start.Add(firstEntry.Duration).Before(*start) {
			entries = entries[1:]

			if len(entries) == 0 {
				return nil, ErrNotFound
			}
		} else if firstEntry.Start.Before(*start) {
			entries[0].Duration -= start.Sub(firstEntry.Start)
			entries[0].Start = *start
		}
	}

	if end != nil {
		lastEntry := entries[len(entries)-1]
		if lastEntry.Start.Add(lastEntry.Duration).After(*end) {
			entries[len(entries)-1].Duration = end.Sub(lastEntry.Start)
		}
	}

	return entries, nil
}

type listEntryDuration time.Duration

func (d listEntryDuration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).Seconds())
}

type listEntry struct {
	Start    time.Time         `json:"start"`
	Duration listEntryDuration `json:"duration"`
	URL      string            `json:"url"`
}

func urlScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func parseOptionalTime(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Server) onList(w http.ResponseWriter, r *http.Request) {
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

	// Folders needs the range, but MediaMTX reports an unknown path before
	// a bad start or end, so the range errors are kept for later.
	start, startErr := parseOptionalTime(query.Get("start"))
	end, endErr := parseOptionalTime(query.Get("end"))

	l, ok := s.lookup(r.Context(), pathName, start, end)
	if !ok {
		s.writeError(w, http.StatusBadRequest, &notConfiguredError{pathName})
		return
	}

	if startErr != nil {
		s.writeError(w, http.StatusBadRequest, fmt.Errorf("invalid start: %w", startErr))
		return
	}

	if endErr != nil {
		s.writeError(w, http.StatusBadRequest, fmt.Errorf("invalid end: %w", endErr))
		return
	}

	rq := s.newRequest(l)
	res, err := s.list(r.Context(), rq, pathName, start, end)
	setAmaxHeaders(w.Header(), res.Unavailable, res.Skipped)
	if err != nil {
		// user aborted the request
		if errors.Is(err, context.Canceled) {
			return
		}

		if errors.Is(err, ErrNotFound) {
			s.writeError(w, http.StatusNotFound, err)
		} else {
			s.writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	scheme := urlScheme(r)

	entries := make([]listEntry, len(res.Spans))
	for i, sp := range res.Spans {
		v := url.Values{}
		v.Add("path", pathName)
		v.Add("start", sp.Start.Format(time.RFC3339Nano))
		v.Add("duration", strconv.FormatFloat(sp.Duration.Seconds(), 'f', -1, 64))
		u := &url.URL{
			Scheme:   scheme,
			Host:     r.Host,
			Path:     "/get",
			RawQuery: v.Encode(),
		}
		entries[i] = listEntry{
			Start:    sp.Start,
			Duration: listEntryDuration(sp.Duration),
			URL:      u.String(),
		}
	}

	writeJSON(w, http.StatusOK, entries)
}
