package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// StorageDisks tells admins a recording disk changed: added, removed,
// renamed or set, not connected or back, waiting for access, full,
// swapped, moved to another folder, taken over from another server or
// dropping out, or that a plan pass moved streams (section 10.9 of
// docs/product/recording-disks-design.md).
const StorageDisks = "storage.disks"

// DiskChangeData is the storage.disks event's data for c.
func DiskChangeData(c media.DiskChange) map[string]any {
	data := map[string]any{"disk_id": c.DiskID, "label": c.Label, "state": c.State, "reason": c.Reason, "mode": c.Mode, "change": c.Change}
	if c.Change == media.ChangeMoved {
		data["moves"] = c.Moves
	}
	return data
}

// DiskAdmin is what the recording disks endpoints change (section 10.1);
// *media.Disks has it. Disks without it can only be looked at.
type DiskAdmin interface {
	AddDisk(ctx context.Context, a media.DiskAdd) (media.DiskAdded, error)
	UpdateDisk(ctx context.Context, id int64, u media.DiskUpdate) (store.RecordingDisk, media.DiskStatus, error)
	RemoveDisk(ctx context.Context, id int64) (media.DiskRemoved, error)
	UseFound(ctx context.Context, id int64, actor, ip string) error
	DiskVolumes(ctx context.Context) ([]media.DiskVolume, error)
}

// recordsOn is, by camera and role, the disk each recorded stream records
// onto (media.Disks.RecordsOn); nil when the disks can't say.
func (s *Server) recordsOn(cams []store.Camera) map[int64]map[string]int64 {
	if r, ok := s.Disks.(interface {
		RecordsOn([]store.Camera) map[int64]map[string]int64
	}); ok {
		return r.RecordsOn(cams)
	}
	return nil
}

// DiskJSON is a recording disk as the API gives it (section 10.2).
type DiskJSON struct {
	ID     int64  `json:"id"`
	Label  string `json:"label"`
	Path   string `json:"path"`
	Mode   string `json:"mode"`
	State  string `json:"state"`
	Reason string `json:"reason"`
	// StateSince is when State or Reason last changed.
	StateSince *time.Time `json:"state_since"`
	Detail     string     `json:"detail"`
	// TakesRecordings: new streams may go onto it now.
	TakesRecordings bool `json:"takes_recordings"`
	// First: the disk the server recorded into before it had several
	// (the upgrade's, or the one first-run setup chose).
	First   bool   `json:"first"`
	Fixed   bool   `json:"fixed"`
	Network bool   `json:"network"`
	FSType  string `json:"fs_type"`
	// Total and Free are null while the disk can't be read.
	Total *uint64 `json:"total"`
	Free  *uint64 `json:"free"`
	// Reserve is the free space the server keeps on it; ReserveSet, that
	// the disk has its own rather than the server's.
	Reserve         uint64     `json:"reserve"`
	ReserveSet      bool       `json:"reserve_set"`
	RecordingsBytes int64      `json:"recordings_bytes"`
	Streams         int        `json:"streams"`
	Cameras         int        `json:"cameras"`
	Oldest          *time.Time `json:"oldest"`
	Newest          *time.Time `json:"newest"`
	// EmptyBy: a disk that takes no new recordings is empty by then, when
	// retention has deleted its newest; null when a camera with video on
	// it keeps it until the disk needs the space.
	EmptyBy     *time.Time `json:"empty_by"`
	Unstable    bool       `json:"unstable"`
	BarredUntil *time.Time `json:"barred_until"`
	// SharesSpaceWith are the other disks in its space group; null for
	// none.
	SharesSpaceWith []int64    `json:"shares_space_with"`
	CheckedAt       *time.Time `json:"checked_at"`
	AddedAt         *time.Time `json:"added_at"`
	AddedBy         string     `json:"added_by"`
	// InUse: the folder named by -recordings or the recordings-folder
	// file, which a downgrade records into. Retired: a folder recorded
	// into before -recordings changed, which takes no recordings until an
	// admin lets it (mode is then drain).
	InUse   bool `json:"in_use"`
	Retired bool `json:"retired"`
	// OfflineSince is when it stopped being connected or working.
	OfflineSince *time.Time `json:"offline_since"`
	// Away and Stopped count the cameras that prefer it but record on
	// another disk, or nowhere.
	Away    int `json:"away"`
	Stopped int `json:"stopped"`
}

// diskWithGrant is a disk with the advice for a disk the server can't
// write to, as the recording disks endpoints give it.
type diskWithGrant struct {
	DiskJSON
	Grant *media.Grant `json:"grant"`
}

func timeOrNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// diskJSON is d as the API gives it; cams give empty_by.
func (s *Server) diskJSON(d media.DiskStatus, disks []media.DiskStatus, planning bool, cams []store.Camera) DiskJSON {
	j := DiskJSON{ID: d.ID, Label: d.Label, Path: d.Path, Mode: d.Mode, State: d.State, Reason: d.Reason,
		StateSince: timeOrNull(d.Since), Detail: d.Detail, Fixed: d.Fixed, Network: d.Network, FSType: d.FSType,
		Reserve: s.diskReserve(d), ReserveSet: d.Reserve != nil, RecordingsBytes: d.RecordingsBytes(),
		Streams: d.Streams, Cameras: d.Cameras, Unstable: d.Unstable, BarredUntil: timeOrNull(d.BarredUntil),
		CheckedAt: timeOrNull(d.CheckedAt), AddedAt: timeOrNull(d.AddedAt), AddedBy: d.AddedBy,
		InUse: d.InUse, Retired: d.Retired, OfflineSince: timeOrNull(d.OfflineSince), Away: d.Away, Stopped: d.Stopped,
		First: d.Origin == store.DiskFirst || d.Origin == store.DiskSetup}
	if d.ID == 0 {
		j.Label, j.Mode = "Recordings folder", store.DiskRecord
	}
	if d.Retired {
		j.Mode = store.DiskDrain
	}
	j.TakesRecordings = takes(d, planning)
	if d.SpaceKnown && d.Readable() {
		total, free := d.Total, d.Free
		j.Total, j.Free = &total, &free
	}
	var oldest, newest time.Time
	cams4 := map[int64]bool{}
	for _, p := range d.Paths {
		if p.Files == 0 {
			continue
		}
		cams4[pathCamera(p.Path)] = true
		if oldest.IsZero() || p.Oldest.Before(oldest) {
			oldest = p.Oldest
		}
		if p.Newest.After(newest) {
			newest = p.Newest
		}
	}
	j.Oldest, j.Newest = timeOrNull(oldest), timeOrNull(newest)
	if d.Group != 0 {
		for _, o := range disks {
			if o.Group == d.Group && o.ID != d.ID {
				j.SharesSpaceWith = append(j.SharesSpaceWith, o.ID)
			}
		}
	}
	if (j.Mode == store.DiskDrain || !j.TakesRecordings && d.Streams == 0) && !newest.IsZero() {
		// Retention empties it: the newest segment goes once the longest
		// retention of the cameras with video on it is up.
		longest, ok := 0, true
		def := s.defaultRetention()
		byID := map[int64]store.Camera{}
		for _, c := range cams {
			byID[c.ID] = c
		}
		for id := range cams4 {
			days := def
			if c, found := byID[id]; found && c.RetentionDays > 0 {
				days = c.RetentionDays
			}
			if days <= 0 {
				ok = false // kept until the disk needs the space
				break
			}
			longest = max(longest, days)
		}
		if ok && longest > 0 {
			by := newest.Add(10*time.Minute + time.Duration(longest)*24*time.Hour)
			j.EmptyBy = &by
		}
	}
	return j
}

// takes reports whether disk d takes recordings: with the planner, when
// the planner may give it new streams; without, when it is the folder in
// use, which every stream records into.
func takes(d media.DiskStatus, planning bool) bool {
	if planning {
		return d.Takes
	}
	return d.InUse && d.Writable()
}

// defaultRetention is the days recordings are kept for a camera with no
// retention of its own; 0 keeps them until the disk needs the space.
func (s *Server) defaultRetention() int {
	if s.Media != nil {
		return s.Media.Settings().RetentionDays
	}
	return s.RetentionDays
}

// PoolJSON is what the recording disks hold together (section 10.3).
type PoolJSON struct {
	// Total, Free and Reserve add up the disks that take recordings,
	// counting a space group once.
	Total   uint64 `json:"total"`
	Free    uint64 `json:"free"`
	Reserve uint64 `json:"reserve"`
	// RecordingsBytes adds up the recordings on every disk that can be
	// read.
	RecordingsBytes int64 `json:"recordings_bytes"`
	// PerDay estimates what the cameras record in a day, from what is
	// kept.
	PerDay int64 `json:"per_day"`
	// DaysHeldEstimate is how many days the disks that take recordings
	// hold at that rate; null before anything is recorded.
	DaysHeldEstimate    *int `json:"days_held_estimate"`
	RetentionTargetDays int  `json:"retention_target_days"`
	RetentionMet        bool `json:"retention_met"`
	// Taking counts the disks that take recordings, and NotRecording the
	// cameras with a recorded stream that no disk can take or that writes
	// nothing.
	Taking       int  `json:"taking"`
	NotRecording int  `json:"not_recording"`
	Full         bool `json:"full"`
}

// pool is what the disks that take recordings hold together.
type pool struct {
	PoolJSON
	// members are the disks that take recordings and can be read, one of
	// each space group (with none, the disk in use, if it can be read);
	// Capacity is what they can hold: their recordings plus their free
	// space above what the guard keeps.
	members  []media.DiskStatus
	Capacity int64
	// needed is what the cameras' retention needs at today's rate.
	needed int64
	// scanned: every member has been scanned since the start.
	scanned bool
}

// poolOf adds up disks. cams are the cameras, for the rate and the
// retention.
func (s *Server) poolOf(disks []media.DiskStatus, cams []store.Camera, plan media.PlanStatus) pool {
	var p pool
	p.scanned = true
	p.RetentionMet = true
	groups := map[int64]bool{}
	for _, d := range disks {
		if d.Readable() {
			p.RecordingsBytes += d.RecordingsBytes()
		}
		if !takes(d, plan.Planning) {
			continue
		}
		p.Taking++
		if !d.Readable() || !d.SpaceKnown {
			continue
		}
		p.Capacity += d.RecordingsBytes()
		if d.ScannedAt.IsZero() {
			p.scanned = false
		}
		if d.Group != 0 {
			if groups[d.Group] {
				continue
			}
			groups[d.Group] = true
		}
		p.members = append(p.members, d)
		reserve := s.diskReserve(d)
		p.Total += d.Total
		p.Free += d.Free
		p.Reserve += reserve
		p.Capacity += int64(d.Free) - int64(reserve)
	}
	if len(p.members) == 0 {
		// No disk takes recordings: the figures are the disk in use's,
		// which still holds what was recorded last (read-only, say), as
		// with one disk before.
		for _, d := range disks {
			if d.InUse && d.Readable() && d.SpaceKnown {
				reserve := s.diskReserve(d)
				p.members = append(p.members, d)
				p.Total, p.Free, p.Reserve = d.Total, d.Free, reserve
				p.Capacity = d.RecordingsBytes() + int64(d.Free) - int64(reserve)
				p.scanned = !d.ScannedAt.IsZero()
			}
		}
	}
	p.Capacity = max(p.Capacity, 0)
	def := s.defaultRetention()
	retention := func(c store.Camera) int {
		if c.RetentionDays > 0 {
			return c.RetentionDays
		}
		return def
	}
	p.RetentionTargetDays = def
	if len(cams) > 0 {
		p.RetentionTargetDays = 0
		for _, c := range cams {
			p.RetentionTargetDays = max(p.RetentionTargetDays, retention(c))
		}
	}
	usage, _ := diskUsage(disks)
	perCam, _ := cameraStorage(cams, usage)
	byID := map[int64]store.Camera{}
	for _, c := range cams {
		byID[c.ID] = c
	}
	for _, pc := range perCam {
		p.PerDay += pc.PerDay
		p.needed += pc.PerDay * int64(retention(byID[pc.CameraID]))
	}
	if p.PerDay > 0 && len(p.members) > 0 {
		days := int(p.Capacity / p.PerDay)
		p.DaysHeldEstimate = &days
		p.RetentionMet = p.needed <= p.Capacity
	}
	stopped := map[int64]bool{}
	for _, path := range plan.NoHome {
		stopped[pathCamera(path)] = true
	}
	for path := range plan.NotRecording {
		stopped[pathCamera(path)] = true
	}
	p.NotRecording = len(stopped)
	p.Full = plan.PoolFull
	return p
}

// diskList is every recording disk, and the pool.
func (s *Server) diskList(ctx context.Context, grants bool) ([]diskWithGrant, PoolJSON, error) {
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		return nil, PoolJSON{}, err
	}
	disks := s.Disks.DiskStatuses()
	plan := s.planStatus()
	out := make([]diskWithGrant, 0, len(disks))
	for _, d := range disks {
		j := diskWithGrant{DiskJSON: s.diskJSON(d, disks, plan.Planning, cams)}
		if grants {
			j.Grant = media.GrantForDisk(d)
		}
		out = append(out, j)
	}
	return out, s.poolOf(disks, cams, plan).PoolJSON, nil
}

// noDisks answers 503 when the server has no recording disks (tests of
// other parts).
func (s *Server) noDisks(w http.ResponseWriter) bool {
	if s.Disks == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the recording disks are not available"})
		return true
	}
	return false
}

// diskAdmin is the disks' changes; it answers 503 and returns nil when
// they can't be changed.
func (s *Server) diskAdmin(w http.ResponseWriter) DiskAdmin {
	if s.noDisks(w) {
		return nil
	}
	a, ok := s.Disks.(DiskAdmin)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the recording disks can't be changed here"})
		return nil
	}
	return a
}

// listRecordingDisks answers GET /api/v1/recording-disks.
func (s *Server) listRecordingDisks(w http.ResponseWriter, r *http.Request) {
	if s.noDisks(w) {
		return
	}
	disks, p, err := s.diskList(r.Context(), true)
	if err != nil {
		s.internalError(w, "list recording disks", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"disks": disks, "pool": p})
}

// oneDisk is disk id with grant; false (answered 404) when it is not
// listed.
func (s *Server) oneDisk(w http.ResponseWriter, r *http.Request, id int64) (diskWithGrant, media.DiskStatus, bool) {
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "read the cameras", err)
		return diskWithGrant{}, media.DiskStatus{}, false
	}
	disks := s.Disks.DiskStatuses()
	plan := s.planStatus()
	for _, d := range disks {
		if d.ID == id {
			return diskWithGrant{DiskJSON: s.diskJSON(d, disks, plan.Planning, cams), Grant: media.GrantForDisk(d)}, d, true
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such recording disk"})
	return diskWithGrant{}, media.DiskStatus{}, false
}

// getRecordingDisk answers GET /api/v1/recording-disks/{id}: the disk,
// with the bookmarks whose video is on it and the incidents that keep
// video through them.
func (s *Server) getRecordingDisk(w http.ResponseWriter, r *http.Request) {
	if s.noDisks(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	j, d, ok := s.oneDisk(w, r, id)
	if !ok {
		return
	}
	marks, err := s.bookmarksOn(r.Context(), d)
	if err != nil {
		s.internalError(w, "list the bookmarks on a recording disk", err)
		return
	}
	ids := make([]int64, len(marks))
	for i, b := range marks {
		ids[i] = b.ID
	}
	incidents, err := s.Store.IncidentsOfBookmarks(r.Context(), ids)
	if err != nil {
		s.internalError(w, "list the incidents on a recording disk", err)
		return
	}
	if marks == nil {
		marks = []store.Bookmark{}
	}
	if incidents == nil {
		incidents = []store.DiskIncident{}
	}
	writeJSON(w, http.StatusOK, struct {
		diskWithGrant
		Bookmarks []store.Bookmark     `json:"bookmarks"`
		Incidents []store.DiskIncident `json:"incidents"`
	}{j, marks, incidents})
}

// bookmarksOn lists the bookmarks whose time the disk's last scan found
// recordings of their camera in, newest first. Each camera with video on
// the disk is asked for the bookmarks of its time there only, page by
// page, so a disk of old video shows its own bookmarks however many
// newer ones the site has.
func (s *Server) bookmarksOn(ctx context.Context, d media.DiskStatus) ([]store.Bookmark, error) {
	type span struct{ from, to time.Time }
	spans := map[int64][]span{}
	for _, p := range d.Paths {
		if p.Files == 0 {
			continue
		}
		cam := pathCamera(p.Path)
		// The newest segment runs up to 10 minutes past its start.
		spans[cam] = append(spans[cam], span{p.Oldest, p.Newest.Add(10 * time.Minute)})
	}
	cams := slices.Sorted(maps.Keys(spans))
	var out []store.Bookmark
	for _, cam := range cams {
		var from, to time.Time
		for _, sp := range spans[cam] {
			if from.IsZero() || sp.from.Before(from) {
				from = sp.from
			}
			if sp.to.After(to) {
				to = sp.to
			}
		}
		// A bookmark that starts before the video it covers: up to a
		// day.
		f := store.BookmarkFilter{CameraID: cam, After: from.Add(-24 * time.Hour), Before: to.Add(time.Millisecond), Limit: 1000}
		seen := map[int64]bool{}
		for {
			page, err := s.Store.Bookmarks(ctx, f)
			if err != nil {
				return nil, err
			}
			added := false
			for _, b := range page {
				if seen[b.ID] {
					continue
				}
				seen[b.ID], added = true, true
				end := b.Start
				if b.End != nil {
					end = *b.End
				}
				for _, sp := range spans[cam] {
					if !end.Before(sp.from) && !b.Start.After(sp.to) {
						out = append(out, b)
						break
					}
				}
			}
			if len(page) < f.Limit || !added {
				break
			}
			// The next page: those that start no later than the last one
			// (several may start in the same millisecond).
			f.Before = page[len(page)-1].Start.Add(time.Millisecond)
		}
	}
	slices.SortStableFunc(out, func(a, b store.Bookmark) int {
		if c := b.Start.Compare(a.Start); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return out, nil
}

// recordingDiskVolumes answers GET /api/v1/recording-disks/volumes.
func (s *Server) recordingDiskVolumes(w http.ResponseWriter, r *http.Request) {
	a := s.diskAdmin(w)
	if a == nil {
		return
	}
	vols, err := a.DiskVolumes(r.Context())
	if err != nil {
		if errors.Is(err, media.ErrNoAnswer) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the server's disks did not answer in time; try again"})
			return
		}
		s.internalError(w, "list the volumes", err)
		return
	}
	if vols == nil {
		vols = []media.DiskVolume{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"volumes": vols})
}

// gbBytes is a size in gigabytes (GiB, as -min-free-gb counts them) in
// bytes; false when it is not a size.
func gbBytes(gb float64) (int64, bool) {
	if math.IsNaN(gb) || math.IsInf(gb, 0) || gb < 0 || gb > 1<<30 {
		return 0, false
	}
	return int64(gb * (1 << 30)), true
}

// addRecordingDisk answers POST /api/v1/recording-disks: it adds a
// folder as a recording disk, or moves a listed disk that is not
// connected to the folder it is found at. It asks for the admin's
// password again (step-up, confirmIdentity: not within 10 minutes of
// signing in), as it changes where video is written.
func (s *Server) addRecordingDisk(w http.ResponseWriter, r *http.Request) {
	a := s.diskAdmin(w)
	if a == nil {
		return
	}
	var req struct {
		Path      string   `json:"path"`
		Label     string   `json:"label"`
		ReserveGB *float64 `json:"reserve_gb"`
		Adopt     bool     `json:"adopt"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "give the folder's full path", "code": media.FolderBadPath, "why": media.WhyRelative})
		return
	}
	add := media.DiskAdd{Path: req.Path, Label: req.Label, Adopt: req.Adopt, Actor: who(r).Name, IP: clientIP(r)}
	if req.ReserveGB != nil {
		b, ok := gbBytes(*req.ReserveGB)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reserve_gb must be a size in GB, 0 or more"})
			return
		}
		add.Reserve = &b
	}
	if !s.confirmIdentity(w, r, "", "", "add a recording disk") {
		return
	}
	added, err := a.AddDisk(r.Context(), add)
	if err != nil {
		s.diskError(w, "add a recording disk", err)
		return
	}
	j, _, ok := s.oneDisk(w, r, added.Disk.ID)
	if !ok {
		return
	}
	if added.Grant != nil {
		j.Grant = added.Grant
	}
	switch {
	case added.Relocated:
		writeJSON(w, http.StatusOK, j)
	case added.Waiting:
		writeJSON(w, http.StatusAccepted, j)
	default:
		writeJSON(w, http.StatusCreated, j)
	}
}

// patchRecordingDisk answers PATCH /api/v1/recording-disks/{id}: rename a
// disk, stop or resume its new recordings, set the free space to keep on
// it, or use its folder as it is (use_found). Raising the free space to
// keep (which deletes recordings sooner) and use_found need the admin's
// password again.
func (s *Server) patchRecordingDisk(w http.ResponseWriter, r *http.Request) {
	a := s.diskAdmin(w)
	if a == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Label     *string         `json:"label"`
		Mode      *string         `json:"mode"`
		ReserveGB json.RawMessage `json:"reserve_gb"`
		UseFound  bool            `json:"use_found"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.Mode != nil && *req.Mode != store.DiskRecord && *req.Mode != store.DiskDrain {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode must be record or drain"})
		return
	}
	_, cur, ok := s.oneDisk(w, r, id)
	if !ok {
		return
	}
	u := media.DiskUpdate{Label: req.Label, Mode: req.Mode}
	rises := false
	if len(req.ReserveGB) > 0 {
		u.SetReserve = true
		if string(req.ReserveGB) != "null" {
			var gb float64
			if err := json.Unmarshal(req.ReserveGB, &gb); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reserve_gb must be a size in GB, or null for the server's"})
				return
			}
			b, ok := gbBytes(gb)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reserve_gb must be a size in GB, 0 or more"})
				return
			}
			u.Reserve = &b
		}
		next := cur
		next.Reserve = u.Reserve
		rises = s.diskReserve(next) > s.diskReserve(cur)
	}
	if req.UseFound || rises {
		what := "keep more free space on a recording disk, which deletes its oldest recordings sooner"
		if req.UseFound {
			what = "use a recording disk's folder as it is"
		}
		if !s.confirmIdentity(w, r, "", "", what) {
			return
		}
	}
	if req.UseFound {
		if err := a.UseFound(r.Context(), id, who(r).Name, clientIP(r)); err != nil {
			s.diskError(w, "use a recording disk's folder as it is", err)
			return
		}
	}
	if u.Label != nil || u.Mode != nil || u.SetReserve {
		before, after, err := a.UpdateDisk(r.Context(), id, u)
		if err != nil {
			s.diskError(w, "change a recording disk", err)
			return
		}
		var what []string
		if u.Label != nil && after.Label != before.Label {
			what = append(what, fmt.Sprintf("renamed from %s", before.Label))
		}
		if u.Mode != nil && *u.Mode != before.Mode {
			what = append(what, map[string]string{store.DiskDrain: "takes no new recordings", store.DiskRecord: "takes new recordings"}[*u.Mode])
		}
		if u.SetReserve {
			if u.Reserve == nil {
				what = append(what, "keeps the server's free space")
			} else {
				what = append(what, "keeps "+plainBytes(uint64(*u.Reserve))+" free")
			}
		}
		if len(what) == 0 {
			what = append(what, "unchanged")
		}
		s.audit(r, "", "recording_disk.update", fmt.Sprintf("%s at %s: %s", after.Label, after.Path, strings.Join(what, ", ")))
	}
	j, _, ok := s.oneDisk(w, r, id)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, j)
}

// deleteRecordingDisk answers DELETE /api/v1/recording-disks/{id}: the
// disk leaves the list, after its streams moved to other disks; its files
// stay in its folder. A disk that holds recordings needs the admin's
// password again, as its video can no longer be played. It is counted
// again first (its last count may be 5 minutes old), and one a camera
// records onto now, or that has never been counted, is taken to hold
// some.
func (s *Server) deleteRecordingDisk(w http.ResponseWriter, r *http.Request) {
	a := s.diskAdmin(w)
	if a == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	counted := true
	if c, ok := a.(interface {
		CountDisk(ctx context.Context, id int64) error
	}); ok {
		if err := c.CountDisk(r.Context(), id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such recording disk"})
				return
			}
			counted = false // it may hold recordings the last count missed
		}
	}
	_, cur, ok := s.oneDisk(w, r, id)
	if !ok {
		return
	}
	if cur.RecordingsBytes() > 0 || len(cur.Paths) == 0 && cur.ScannedAt.IsZero() || cur.Streams > 0 || !counted {
		// It holds recordings, a camera records onto it, or it has not
		// been counted.
		if !s.confirmIdentity(w, r, "", "", "remove a recording disk; its recordings can't be played afterwards") {
			return
		}
	}
	gone, err := a.RemoveDisk(r.Context(), id)
	if err != nil {
		s.diskError(w, "remove a recording disk", err)
		return
	}
	target := fmt.Sprintf("%s at %s: no recordings left in its folder", gone.Disk.Label, gone.Disk.Path)
	if gone.Bytes > 0 {
		target = fmt.Sprintf("%s at %s: %s of recordings %s left in its folder",
			gone.Disk.Label, gone.Disk.Path, plainBytes(uint64(gone.Bytes)), daySpan(gone.Oldest.UTC(), gone.Newest.UTC(), "2 Jan 2006"))
	}
	s.audit(r, "", "recording_disk.remove", target)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "label": gone.Disk.Label, "path": gone.Disk.Path,
		"recordings_bytes": gone.Bytes, "oldest": timeOrNull(gone.Oldest), "newest": timeOrNull(gone.Newest)})
}

// diskError answers a refusal of the recording disks (section 10.4).
func (s *Server) diskError(w http.ResponseWriter, what string, err error) {
	var fe *media.FolderError
	var bt media.BelongsToError
	switch {
	case errors.As(err, &fe):
		body := map[string]any{"error": upper(fe.Msg) + ".", "code": fe.Code}
		if fe.Why != "" {
			body["why"] = fe.Why
		}
		if fe.DiskID != 0 {
			body["disk_id"] = fe.DiskID
		}
		if fe.Server != "" {
			body["server"] = fe.Server
		}
		status := http.StatusConflict
		switch fe.Code {
		case media.FolderBadPath:
			status = http.StatusBadRequest
		case media.FolderNotConnected:
			status = http.StatusUnprocessableEntity
		}
		writeJSON(w, status, body)
	case errors.As(err, &bt):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "That folder holds another recording disk's marker file.", "code": media.FolderBelongsTo, "disk_id": bt.DiskID})
	case errors.Is(err, media.ErrNotConnected), errors.Is(err, media.ErrNoAnswer):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "The disk's folder can't be found, or did not answer: check that the disk is connected.", "code": media.FolderNotConnected})
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such recording disk"})
	case errors.Is(err, store.ErrDiskTaken):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "That folder, or the disk in it, is listed already.", "code": media.FolderAlreadyAdded})
	case errors.Is(err, store.ErrBadDisk):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": upper(strings.TrimPrefix(err.Error(), store.ErrBadDisk.Error()+": "))})
	default:
		s.internalError(w, what, err)
	}
}

// systemDisks is the disk objects of GET /api/v1/system (without grant),
// with the pool, and each camera's disks.
func (s *Server) systemDisks(cams []store.Camera, disks []media.DiskStatus) ([]DiskJSON, pool, map[int64]map[string]int64) {
	plan := s.planStatus()
	out := make([]DiskJSON, 0, len(disks))
	for _, d := range disks {
		out = append(out, s.diskJSON(d, disks, plan.Planning, cams))
	}
	on := s.recordsOn(cams)
	return out, s.poolOf(disks, cams, plan), on
}
