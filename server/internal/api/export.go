package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// MaxExport is the longest clip one export may cover.
const MaxExport = 2 * time.Hour

// The HTTP trailers that follow an exported clip: its SHA-256, its length
// in bytes, the time it really covers (RFC 3339, UTC) and its gaps
// ("<from>/<to>" in RFC 3339, comma-separated; empty when none).
const (
	ExportSHA256Trailer    = "Amax-Sha256"
	ExportBytesTrailer     = "Amax-Bytes"
	ExportClipStartTrailer = "Amax-Clip-Start"
	ExportClipEndTrailer   = "Amax-Clip-End"
	ExportGapsTrailer      = "Amax-Gaps"
	// ExportGapsMoreTrailer follows only a clip with more gaps than
	// Amax-Gaps lists (maxTrailerGaps): how many more. It is not declared
	// in the Trailer header. The export record lists them all.
	ExportGapsMoreTrailer = "Amax-Gaps-More"
)

// exportTrailers are the trailers an export declares before the clip.
var exportTrailers = []string{ExportSHA256Trailer, ExportBytesTrailer, ExportClipStartTrailer, ExportClipEndTrailer, ExportGapsTrailer}

const (
	// exportJoinGap is the longest break in a recording that an export
	// joins across, such as a camera's recorder starting again; a longer
	// one ends the clip.
	exportJoinGap = 10 * time.Second
	// maxTrailerGaps is the most gaps Amax-Gaps lists, about 2.5 KB at
	// most, so all the trailers fit in 4 KB: Go's HTTP/1.1 client refuses
	// trailers longer than its read buffer, 4 KB by default.
	maxTrailerGaps = 40
	// maxAuditGaps is the most gaps an export's audit entry names.
	maxAuditGaps = 10
	// exportEdgeSlack: time a disk that can't be read may hold, before the
	// clip's first frame or after its last, is not counted as a gap when
	// it is shorter than this, as a clip's first and last frames rarely
	// fall exactly on the times asked for. Cameras send at least one frame
	// a second.
	exportEdgeSlack = time.Second
)

// exportWriteTimeout is how long one write of an export may wait for the
// app to take the bytes. An app that stops reading but keeps the
// connection open (suspended part way, or a laptop gone to sleep) would
// otherwise hold the export, and every recording file of the clip it has
// opened, for ever: while they are open, retention and freeing up space
// can't delete them on Windows, and their space isn't freed on Linux and
// macOS. The API's server has no whole-request write limit, as exports
// and event streams run for hours, so the export sets its own, before each
// write, as the recorded-video service does. A variable for tests.
var exportWriteTimeout = 30 * time.Second

// exportClip streams a camera's recording between two times as an MP4 file
// (fragmented, so it streams without holding the whole clip in memory). The
// server reads the recordings itself, wherever they were recorded, and
// joins breaks of up to 10 seconds in them; a longer break ends the clip.
// The export, the time the file really covers and its SHA-256 go in the
// audit log and the exports log, so a copy handed on can later be checked
// against it. The SHA-256, the length, the time covered and the gaps also
// follow the file as HTTP trailers, for the app to compare with what it
// saved and to tell the user.
//
// When part of the time may be on a recording disk that can't be read now,
// the export is refused (409 disk_unavailable), unless partial=1 asks for
// what can be read.
//
// The answer starts with the clip's first bytes, so a clip that can't be
// sent to the end (the client went away) can't change its status any more:
// the connection is broken instead of ended, so the app sees a failed
// download, not a short file that looks whole. A recording that can't be
// read part way ends the clip cleanly instead, and the trailers say where
// it ends.
func (s *Server) exportClip(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera id"})
		return
	}
	q := r.URL.Query()
	start, err1 := time.Parse(time.RFC3339Nano, q.Get("start"))
	end, err2 := time.Parse(time.RFC3339Nano, q.Get("end"))
	if err1 != nil || err2 != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "start and end must be RFC 3339 times"})
		return
	}
	length := end.Sub(start)
	if length < time.Second || length > MaxExport {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("a clip must be between 1 second and %s long", MaxExport)})
		return
	}
	role := q.Get("stream")
	if role == "" {
		role = "hi"
	}
	if role != "hi" && role != "lo" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stream must be hi or lo"})
		return
	}
	var partial bool
	switch q.Get("partial") {
	case "", "0", "false":
	case "1", "true":
		partial = true
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "partial must be 1 or 0"})
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	// The server always builds its recorded-video service, with or
	// without MediaMTX (build step 3c); only a test leaves it out.
	if s.Recordings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "recordings can't be read on this server now"})
		return
	}

	// What is there to export, and is any of it on a disk that can't be
	// read now? Export has its own role and camera checks, so the
	// recordings are read without the recorded-video service's own.
	ctx := r.Context()
	path := media.PathName(id, role)
	list, err := s.Recordings.List(ctx, path, &start, &end)
	nothing := errors.Is(err, recordings.ErrNotFound) || errors.Is(err, recordings.ErrNotConfigured)
	if err != nil && !nothing {
		if ctx.Err() == nil {
			s.internalError(w, "export", err)
		}
		return
	}
	if len(list.Unavailable) > 0 && !partial {
		s.exportUnavailable(w, r, start, end, list.Unavailable)
		return
	}
	if nothing {
		s.exportNothing(w, r, start, end, list.Unavailable, list.Skipped)
		return
	}

	// A time asked for that starts in a break (the camera was off, or
	// recording was) starts the clip at the first recording after it, as
	// the list shows. The recordings reader, like MediaMTX's /get, needs a
	// recording that covers the clip's start. The clip's start says where
	// it begins; that stretch is not a gap, as time after a clip's end
	// isn't.
	from := start
	if len(list.Spans) > 0 && list.Spans[0].Start.After(from) {
		from = list.Spans[0].Start
	}

	user := who(r)
	cw := &clipWriter{w: w, rc: http.NewResponseController(w), sum: sha256.New(),
		name: fmt.Sprintf("%s_%s.mp4", fileSafe(cam.Name, id), start.Local().Format("2006-01-02_15-04-05"))}
	opt := recordings.ClipOptions{Format: "fmp4", MaxJoinGap: exportJoinGap}
	if partial {
		// The time a disk that can't be read may hold is a hole the clip
		// joins across, so the readable part after it is exported too
		// (build step 7); the joined break is among the gaps.
		opt.Holes = unavailableHoles(list.Unavailable, start, end)
	}
	rep, err := s.Recordings.WriteClip(ctx, cw, path, from, end.Sub(from), opt)
	if !cw.started {
		// Nothing was sent, so the answer can still say why.
		switch {
		case ctx.Err() != nil:
		case err == nil, errors.Is(err, recordings.ErrNotFound), errors.Is(err, recordings.ErrNotConfigured):
			// The recordings changed since they were listed: deleted, or a
			// disk stopped answering.
			missing := append(slices.Clone(list.Unavailable), rep.Unavailable...)
			if len(missing) > 0 && !partial {
				s.exportUnavailable(w, r, start, end, missing)
				return
			}
			s.exportNothing(w, r, start, end, missing, rep.Skipped)
		default:
			s.internalError(w, "export", err)
		}
		return
	}

	sum := hex.EncodeToString(cw.sum.Sum(nil))
	if rep.From.IsZero() {
		// Not expected: bytes are sent only with a frame.
		rep.From, rep.To = start, start
	}
	gaps := clipGaps(start, end, rep)
	left := s.unavailableDisks(context.WithoutCancel(ctx), rep.Unavailable, start, end)
	target := exportTarget(id, role, start, end, rep, cw.n, sum, gaps, left)
	if err != nil {
		// Cut short after the answer began: the client went away.
		s.audit(r, user.Name, "export.incomplete", target)
		s.Log.Warn("export cut short", "camera", id, "bytes", cw.n, "err", err)
		panic(http.ErrAbortHandler)
	}
	h := w.Header()
	h.Set(ExportSHA256Trailer, sum)
	h.Set(ExportBytesTrailer, strconv.FormatInt(cw.n, 10))
	h.Set(ExportClipStartTrailer, rep.From.UTC().Format(time.RFC3339Nano))
	h.Set(ExportClipEndTrailer, rep.To.UTC().Format(time.RFC3339Nano))
	h.Set(ExportGapsTrailer, formatGaps(gaps[:min(len(gaps), maxTrailerGaps)]))
	if more := len(gaps) - maxTrailerGaps; more > 0 {
		h.Set(http.TrailerPrefix+ExportGapsMoreTrailer, strconv.Itoa(more))
	}
	s.audit(r, user.Name, "export", target)
	rec := store.Export{CameraID: id, CameraName: cam.Name, Start: rep.From, End: rep.To, AskedStart: start, AskedEnd: end,
		Gaps: gaps, Stream: role, Bytes: cw.n, SHA256: sum, By: user.Name, At: time.Now()}
	if err := s.Store.AddExport(context.WithoutCancel(ctx), &rec); err != nil {
		s.Log.Error("cannot record export", "err", err)
	}
	// The end of the clip and the trailers are sent once this returns: they
	// get a write limit of their own too. net/http clears it once the
	// answer is finished, so it doesn't reach the connection's next request.
	cw.deadline()
}

// clipWriter sends an export's 200 headers with the clip's first bytes, so
// an export that finds nothing to send can still answer 404 as JSON. It
// hashes and counts what it sends, and gives each write exportWriteTimeout:
// a write that times out fails, so the clip ends, its recording files are
// closed and the export is audited as export.incomplete.
type clipWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	name    string
	sum     hash.Hash
	n       int64
	started bool
}

// deadline gives the next write exportWriteTimeout. A writer that can't
// take deadlines (a test's) is written to without one.
func (c *clipWriter) deadline() {
	_ = c.rc.SetWriteDeadline(time.Now().Add(exportWriteTimeout))
}

func (c *clipWriter) Write(p []byte) (int, error) {
	c.deadline()
	if !c.started {
		c.started = true
		h := c.w.Header()
		h.Set("Content-Type", "video/mp4")
		h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, c.name))
		h.Set("Cache-Control", "no-store")
		h.Set("Trailer", strings.Join(exportTrailers, ", "))
		c.w.WriteHeader(http.StatusOK)
	}
	n, err := c.w.Write(p)
	c.sum.Write(p[:n])
	c.n += int64(n)
	return n, err
}

// unavailableDisk is a recording disk that may hold part of an export's
// time but can't be read now.
type unavailableDisk struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
	// From and To are the part of the asked time its video is known to
	// cover; left out when not known.
	From *time.Time `json:"from,omitempty"`
	To   *time.Time `json:"to,omitempty"`
}

// unavailableDisks gathers us by disk, in id order, with each disk's name
// and the part of [start, end] it is known to hold.
func (s *Server) unavailableDisks(ctx context.Context, us []recordings.Unavailable, start, end time.Time) []unavailableDisk {
	var out []unavailableDisk
	for _, u := range us {
		i := slices.IndexFunc(out, func(d unavailableDisk) bool { return d.ID == u.DiskID })
		if i < 0 {
			out = append(out, unavailableDisk{ID: u.DiskID, Label: s.diskLabel(ctx, u.DiskID)})
			i = len(out) - 1
		}
		d := &out[i]
		if !u.From.IsZero() {
			f := maxTime(u.From, start).UTC()
			if d.From == nil || f.Before(*d.From) {
				d.From = &f
			}
		}
		if !u.To.IsZero() {
			t := minTime(u.To, end).UTC()
			if d.To == nil || t.After(*d.To) {
				d.To = &t
			}
		}
	}
	for i := range out {
		if d := &out[i]; d.From != nil && d.To != nil && !d.From.Before(*d.To) {
			d.From, d.To = nil, nil // not inside the asked time after all
		}
	}
	slices.SortFunc(out, func(a, b unavailableDisk) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// diskLabel is a recording disk's name, "Disk <id>" when it has none or is
// no longer in the list. Disk 0 is the recordings folder when it is not
// one of the recording disks.
func (s *Server) diskLabel(ctx context.Context, id int64) string {
	if id <= 0 {
		return "Recordings folder"
	}
	if d, err := s.Store.RecordingDisk(ctx, id); err == nil && d.Label != "" {
		return d.Label
	}
	return fmt.Sprintf("Disk %d", id)
}

// disksPhrase names disks in a sentence ("“Disk 2”", "“Disk 2” and
// “Disk 3”") and says whether there is more than one.
func disksPhrase(ds []unavailableDisk) (string, bool) {
	names := make([]string, len(ds))
	for i, d := range ds {
		names[i] = "“" + d.Label + "”"
	}
	if len(names) < 2 {
		return strings.Join(names, ""), false
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1], true
}

// onlyFolder reports whether the disks are just the recordings folder,
// when it is not one of the recording disks.
func onlyFolder(ds []unavailableDisk) bool {
	return len(ds) == 1 && ds[0].ID <= 0
}

// exportUnavailable refuses an export part of whose time may be on a disk
// that can't be read now (409 disk_unavailable); partial=1 asks for the
// rest.
func (s *Server) exportUnavailable(w http.ResponseWriter, r *http.Request, start, end time.Time, us []recordings.Unavailable) {
	ds := s.unavailableDisks(r.Context(), us, start, end)
	msg := "Part of this time is in the recordings folder, which can't be read now."
	if !onlyFolder(ds) {
		names, many := disksPhrase(ds)
		msg = "Part of this time is on " + names + ", which is not connected."
		if many {
			msg = "Part of this time is on " + names + ", which are not connected."
		}
	}
	writeJSON(w, http.StatusConflict, map[string]any{"error": msg, "code": "disk_unavailable", "disks": ds})
}

// exportNothing answers 404 for an export with nothing it can read: says
// whether nothing was recorded, the recordings can't be read, or they may
// be on a disk that can't be read now.
func (s *Server) exportNothing(w http.ResponseWriter, r *http.Request, start, end time.Time, us []recordings.Unavailable, skipped int) {
	msg := "nothing was recorded in that time"
	switch ds := s.unavailableDisks(r.Context(), us, start, end); {
	case onlyFolder(ds):
		msg = "Nothing recorded in that time can be read: the recordings folder can't be read now."
	case len(ds) > 0:
		names, many := disksPhrase(ds)
		msg = "Nothing recorded in that time can be read: it may be on " + names + ", which is not connected."
		if many {
			msg = "Nothing recorded in that time can be read: it may be on " + names + ", which are not connected."
		}
	case skipped > 0:
		msg = "The recordings in that time can't be read."
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": msg})
}

// clipGaps lists the stretches of the asked time [start, end] that a clip
// has no video for, oldest first, with overlaps merged: the breaks it was
// joined across, and the time a disk that couldn't be read may hold,
// before the clip's first frame and after its last. Time after a clip
// that ended at a longer break, at different video settings or at a
// recording that can't be read is not a gap: the clip's end says where it
// stops.
func clipGaps(start, end time.Time, rep recordings.ClipReport) []store.ExportGap {
	var gaps []store.ExportGap
	for _, g := range rep.Joined {
		gaps = append(gaps, store.ExportGap{From: g.From, To: g.To})
	}
	for _, u := range rep.Unavailable {
		from, to := start, end
		if !u.From.IsZero() {
			from = maxTime(from, u.From)
		}
		if !u.To.IsZero() {
			to = minTime(to, u.To)
		}
		if b := minTime(to, rep.From); b.Sub(from) >= exportEdgeSlack {
			gaps = append(gaps, store.ExportGap{From: from, To: b})
		}
		if a := maxTime(from, rep.To); to.Sub(a) >= exportEdgeSlack {
			gaps = append(gaps, store.ExportGap{From: a, To: to})
		}
	}
	slices.SortFunc(gaps, func(a, b store.ExportGap) int { return a.From.Compare(b.From) })
	var out []store.ExportGap
	for _, g := range gaps {
		g.From, g.To = g.From.UTC(), g.To.UTC()
		if n := len(out); n > 0 && !g.From.After(out[n-1].To) {
			out[n-1].To = maxTime(out[n-1].To, g.To)
			continue
		}
		out = append(out, g)
	}
	return out
}

// unavailableHoles is the time each disk in us may hold, within start to
// end: its known span, or all of it when that is not known.
func unavailableHoles(us []recordings.Unavailable, start, end time.Time) []recordings.Gap {
	var out []recordings.Gap
	for _, u := range us {
		from, to := start, end
		if !u.From.IsZero() {
			from = maxTime(from, u.From)
		}
		if !u.To.IsZero() {
			// The newest segment it holds runs up to 10 minutes on.
			to = minTime(to, u.To.Add(10*time.Minute))
		}
		if to.After(from) {
			out = append(out, recordings.Gap{From: from, To: to})
		}
	}
	return out
}

// formatGaps writes gaps as the Amax-Gaps trailer does.
func formatGaps(gaps []store.ExportGap) string {
	parts := make([]string, len(gaps))
	for i, g := range gaps {
		parts[i] = g.From.UTC().Format(time.RFC3339Nano) + "/" + g.To.UTC().Format(time.RFC3339Nano)
	}
	return strings.Join(parts, ", ")
}

// auditTime writes a time for the audit log: RFC 3339 in UTC, to the
// millisecond the exports log keeps, without trailing zeros.
func auditTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.999Z07:00")
}

// exportTarget is an export's audit text: the camera, the time the file
// covers, the stream, its size and SHA-256; then the time asked for when
// it differs, the gaps, and the disks left out because they couldn't be
// read.
func exportTarget(id int64, role string, start, end time.Time, rep recordings.ClipReport, n int64, sum string,
	gaps []store.ExportGap, left []unavailableDisk) string {
	var b strings.Builder
	fmt.Fprintf(&b, "camera %d %s to %s (%s), %d bytes, sha256 %s", id, auditTime(rep.From), auditTime(rep.To), role, n, sum)
	if auditTime(rep.From) != auditTime(start) || auditTime(rep.To) != auditTime(end) {
		fmt.Fprintf(&b, "; asked %s to %s", auditTime(start), auditTime(end))
	}
	for i, g := range gaps[:min(len(gaps), maxAuditGaps)] {
		if i == 0 {
			b.WriteString("; gaps ")
		} else {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s to %s", auditTime(g.From), auditTime(g.To))
	}
	if more := len(gaps) - maxAuditGaps; more > 0 {
		fmt.Fprintf(&b, " and %d more", more)
	}
	for i, d := range left {
		if i == 0 {
			b.WriteString("; left out: ")
		} else {
			b.WriteString(", ")
		}
		b.WriteString(d.Label + " (not connected)")
	}
	return b.String()
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// verifyExport says whether a file with this SHA-256 was exported by this
// server, and which clip it is, so a copy handed on can be checked. Only
// exports of cameras the user may see are listed.
func (s *Server) verifyExport(w http.ResponseWriter, r *http.Request) {
	sha := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sha256")))
	if !store.ValidSHA256(sha) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sha256 must be 64 hexadecimal characters"})
		return
	}
	list, err := s.Store.ExportsWithHash(r.Context(), sha)
	if err != nil {
		s.internalError(w, "verify export", err)
		return
	}
	p := who(r)
	if !p.allowsAll() {
		visible, err := s.visibleSet(r.Context(), p)
		if err != nil {
			s.internalError(w, "verify export", err)
			return
		}
		if visible != nil {
			kept := list[:0]
			for _, e := range list {
				if visible[e.CameraID] {
					kept = append(kept, e)
				}
			}
			list = kept
		}
	}
	s.audit(r, "", "export.verify", fmt.Sprintf("sha256 %s: %d match(es)", sha, len(list)))
	writeJSON(w, http.StatusOK, map[string]any{"sha256": sha, "matches": list})
}

// fileSafe turns a camera name into something safe in a file name.
func fileSafe(name string, id int64) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return fmt.Sprintf("camera-%d", id)
	}
	return b.String()
}
