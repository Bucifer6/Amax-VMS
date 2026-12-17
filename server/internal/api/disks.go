package api

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// DiskControl is the server's recording disks, as the API sees them
// (media.Disks). Everything it gives is read from memory, so a disk that
// hangs can't hold up a request.
type DiskControl interface {
	// DiskStatuses is every recording disk's state from its last probe,
	// with what its last scan found (build step 5).
	DiskStatuses() []media.DiskStatus
	// RetentionPaused and AcceptClock: deleting by age, on every disk,
	// waits while the wall clock has jumped ahead.
	RetentionPaused() media.ClockJump
	AcceptClock() (time.Duration, bool)
	// DeletedEarly is, by camera, what the disks' storage guards deleted
	// before its retention was up, since the server started.
	DeletedEarly() map[int64]media.Early
	// UncheckedRecordings is what the disks' unreadable checks could not
	// read.
	UncheckedRecordings() media.UncheckedRecordings
}

// diskName is how health problems name a disk: by its label, or "the
// recordings disk" for the folder in use when it is not one of the
// recording disks (disk 0).
func diskName(d media.DiskStatus) string {
	if d.ID == 0 || d.Label == "" {
		return "the recordings disk"
	}
	return "“" + d.Label + "”"
}

// diskKey is a disk's health key: "storage.full:2", or the bare key for
// disk 0, as before recording disks.
func diskKey(key string, d media.DiskStatus) string {
	if d.ID == 0 {
		return key
	}
	return store.DiskProblemKey(key, d.ID)
}

// upper starts s with a capital letter.
func upper(s string) string {
	switch {
	case s == "":
		return s
	case s[0] >= 'a' && s[0] <= 'z':
		return string(s[0]-'a'+'A') + s[1:]
	}
	return s
}

// planStatus is what the recording disks' planner last decided (build
// step 6 of docs/product/recording-disks-design.md); zero when the disks
// have no planner.
func (s *Server) planStatus() media.PlanStatus {
	if p, ok := s.Disks.(interface{ PlanStatus() media.PlanStatus }); ok {
		return p.PlanStatus()
	}
	return media.PlanStatus{}
}

// checkDisks raises the problems of every recording disk (section 11.1 of
// docs/product/recording-disks-design.md): one that is not connected,
// can't be read or written, has no room left, or keeps dropping out; and,
// with the planner, the problems of where the cameras record. recording
// says whether cameras record (MediaMTX runs). It returns the disk in use,
// if there is one.
//
// With the planner (build step 6), each stream records onto its own disk:
// a disk's problem stops the cameras that prefer it and that no other
// disk can take, and moves the others. Without it (the folder in use is
// no recording disk), every camera records into the folder in use, and
// other disks only hold older recordings: a problem of the disk in use
// stops recording, and one of another disk only stops its video playing.
// Either way, every listed disk that is not connected raises a problem
// (a warning when no camera stops for it): from build step 7 an admin can
// remove a disk that is gone for good, which clears it.
func (s *Server) checkDisks(disks []media.DiskStatus, recording bool, add func(HealthProblem)) (media.DiskStatus, bool) {
	plan := s.planStatus()
	var inUse media.DiskStatus
	found := false
	for _, d := range disks {
		if d.InUse {
			inUse, found = d, true
		}
		w := diskWork{recording: recording, planning: plan.Planning}
		if plan.Planning {
			w.stops = recording && d.Stopped > 0
			w.writes = recording && d.Streams > 0
		} else {
			w.stops = recording && d.InUse
			w.writes = w.stops
		}
		s.checkDisk(d, w, add)
	}
	if !plan.Planning {
		return inUse, found
	}
	if recording && len(plan.NoHome) > 0 {
		cams := map[int64]bool{}
		for _, p := range plan.NoHome {
			cams[pathCamera(p)] = true
		}
		// The advice fits the problem of the disks the stopped cameras
		// record onto: connecting a disk again does not help one that is
		// read-only or that the server may not write to.
		detail := fmt.Sprintf("Every recording disk is full, stopped or not connected, so %s not recording. "+
			"Connect the disk again, add a disk, or let a stopped disk take recordings again: recording starts again by itself.", cameraCount(len(cams)))
		for _, d := range disks {
			if d.Stopped > 0 && d.State != media.DiskOffline {
				detail = fmt.Sprintf("No recording disk can be written to, so %s not recording. "+
					"Fix the disk problem shown with this one, or add a disk: recording starts again by itself.", cameraCount(len(cams)))
				break
			}
		}
		add(HealthProblem{Key: "storage.no_disk", Severity: SeverityCritical, Area: store.HealthStorage,
			Title: "No disk can take recordings", Detail: detail})
	}
	byID := map[int64]media.DiskStatus{}
	groups := map[int64][]string{}
	for _, d := range disks {
		byID[d.ID] = d
		if d.Group != 0 {
			groups[d.Group] = append(groups[d.Group], diskName(d))
		}
	}
	for _, id := range plan.DrainStuck {
		d := byID[id]
		add(HealthProblem{Key: diskKey("storage.drain_stuck", d), Severity: SeverityWarning, Area: store.HealthStorage,
			Title:  upper(diskName(d)) + " can't stop taking recordings",
			Detail: "No other disk has room for its cameras, so they keep recording on it. Add a disk, or free space on another."})
	}
	for id, names := range groups {
		if len(names) < 2 {
			continue
		}
		add(HealthProblem{Key: diskKey("storage.shared_space", byID[id]), Severity: SeverityWarning, Area: store.HealthStorage,
			Title:  joinAnd(names) + " share their space",
			Detail: "They are folders on one disk, so the server treats them as one. Remove one of them."})
	}
	return inUse, found
}

// cameraCount is "1 camera is" or "12 cameras are".
func cameraCount(n int) string {
	if n == 1 {
		return "1 camera is"
	}
	return plural(n, "camera") + " are"
}

// diskWork is what a disk's problem stops.
type diskWork struct {
	// recording: cameras record (MediaMTX runs). planning: the planner
	// gives each stream its disk.
	recording, planning bool
	// stops: cameras stop recording while the disk has a problem.
	stops bool
	// writes: cameras record onto it, so it filling up stops them.
	writes bool
}

// checkDisk raises one disk's problems.
func (s *Server) checkDisk(d media.DiskStatus, w diskWork, add func(HealthProblem)) {
	name := diskName(d)
	// What its problem does to the cameras, and the video on it.
	stopped := "Its video can't be played until it is back."
	moved := w.planning && w.recording && d.Away > 0
	switch {
	case w.stops && w.planning:
		stopped = fmt.Sprintf("No other disk can take its cameras, so %s not recording.", cameraCount(d.Stopped))
	case w.stops:
		stopped = "No camera is recording."
	case moved && d.Away == 1:
		stopped = "Its camera now records on another disk."
	case moved:
		stopped = fmt.Sprintf("Its %d cameras now record on other disks.", d.Away)
	}
	// kept: no other disk can take its cameras, so they record on it
	// still, though it has a problem (barred for write errors, or slow to
	// answer).
	const keptOn = "No other disk can take its cameras, so they keep recording on it."
	kept := w.planning && w.writes && !w.stops
	switch d.State {
	case media.DiskOffline:
		// Every listed disk that is not connected is a problem: one gone
		// for good (an old folder recorded into before -recordings
		// changed, say) is removed in the app, which ends it.
		title := "Recording disk " + name + " is not connected"
		if d.ID == 0 {
			title = "The recordings disk is not connected"
		}
		where := fmt.Sprintf("The folder %s can't be found, or has lost its %s file, so its disk has dropped out.", d.Path, media.RecordingsMarker)
		if d.Reason == media.ReasonWrongDisk {
			where = fmt.Sprintf("A different disk is connected at %s.", d.Path)
		}
		again := "Connect the disk again: its video plays again by itself."
		switch {
		case w.stops:
			again = "Connect the disk again and recording starts by itself."
		case moved:
			again = recordedSpan(d) + " Connect the disk again: its video plays again by itself, and its cameras move back."
		}
		if d.ID != 0 && !w.stops {
			again += " If it is gone for good, remove it in Server settings › Recording disks; its files are left as they are."
		}
		sev := SeverityWarning
		if w.stops {
			sev = SeverityCritical
		}
		add(HealthProblem{Key: diskKey("storage.offline", d), Severity: sev, Area: store.HealthStorage, began: d.OfflineSince,
			Title: title, Detail: stopped + " " + where + " " + again})
	case media.DiskError:
		if d.Reason == media.ReasonWriteErrors {
			detail := "MediaMTX could not write recordings to it, though the server's own test passes."
			again := fmt.Sprintf(" It takes new recordings again at %s.", d.BarredUntil.Local().Format("15:04"))
			switch {
			case w.stops:
				detail += " " + stopped + again
			case kept:
				// The planner had nowhere else to put them: the bar only
				// keeps new cameras off it while another disk can take
				// them.
				detail += " " + keptOn
			case moved:
				detail += " Its cameras moved to other disks." + again
			default:
				detail += again
			}
			add(HealthProblem{Key: diskKey("storage.write_errors", d), Severity: SeverityWarning, Area: store.HealthStorage,
				Title: "Recording onto " + name + " keeps failing", Detail: detail})
			break
		}
		// A read-only disk still plays its video. When no camera records
		// on it, it only matters if the planner could give it cameras:
		// a warning then, and nothing for a disk that takes none (a
		// retired folder recorded into before -recordings changed, a
		// drained disk, or any disk before the planner runs).
		if d.Reason == media.ReasonReadOnly && !w.stops && !moved && !w.writes {
			retired := d.Retired || d.ID == 0 && !d.InUse
			if w.planning && d.Mode == store.DiskRecord && !retired {
				add(HealthProblem{Key: diskKey("storage.unreadable", d), Severity: SeverityWarning, Area: store.HealthStorage, began: d.OfflineSince,
					Title:  upper(name) + " has become read-only",
					Detail: "Its video still plays, but it can't take recordings. Check that the disk is working; it is used again by itself once it can be written to."})
			}
			break
		}
		var title string
		switch d.Reason {
		case media.ReasonReadOnly:
			title = upper(name) + " has become read-only"
		case media.ReasonNotAnswering:
			title = upper(name) + " isn't answering"
		case media.ReasonLink:
			title = upper(name) + " is a link to another folder"
		default:
			title = upper(name) + " has read or write errors"
		}
		detail := "Check that the disk is connected and working; it is used again by itself once it works."
		if d.Reason == media.ReasonLink {
			detail = fmt.Sprintf("The folder %s is a link, which a recording disk can't be. Choose the folder it links to instead.", d.Path)
		}
		switch {
		case kept:
			detail = keptOn + " " + stopped + " " + detail
		case w.stops || moved:
			detail = stopped + " " + detail
		case d.Reason == media.ReasonNotAnswering:
			detail = stopped + " " + detail
		}
		add(HealthProblem{Key: diskKey("storage.unreadable", d), Severity: SeverityCritical, Area: store.HealthStorage, began: d.OfflineSince,
			Title: title, Detail: detail})
	case media.DiskNoAccess:
		sev := SeverityWarning
		detail := fmt.Sprintf("It waits for access to %s: give the server's account permission to read and write that folder. "+
			"The disk is used as soon as the server can write to it.", d.Path)
		switch {
		case w.stops:
			sev, detail = SeverityCritical, stopped+" "+detail
		case moved:
			detail = stopped + " " + detail
		}
		add(HealthProblem{Key: diskKey("storage.no_access", d), Severity: sev, Area: store.HealthStorage, began: d.OfflineSince,
			Title: "The server can't write to " + name, Detail: detail})
	}
	if d.Unstable {
		add(HealthProblem{Key: diskKey("storage.unstable", d), Severity: SeverityWarning, Area: store.HealthStorage,
			Title: upper(name) + " keeps dropping out",
			Detail: fmt.Sprintf("It has dropped out %s in the last hour. Check its cable, power or network. "+
				"This warning clears an hour after the last time it dropped out.", plural(d.DropOuts, "time"))})
	}
	if !w.writes || !d.Readable() || !d.SpaceKnown {
		return
	}
	// The storage guard deletes the oldest recordings to keep the reserve
	// free, so a disk that is always full hovers around it: that is not
	// a problem. Under half of it, the guard can't keep up (bookmarked
	// recordings or other files fill the disk), or a write was refused for
	// want of space, and recording is about to stop. Only a disk the
	// cameras record onto can stop them.
	reserve := s.diskReserve(d)
	if d.Free < reserve/2 || d.Reason == media.ReasonNoSpace || d.Reason == media.ReasonQuota {
		title := "Recording disk " + name + " is full"
		if d.ID == 0 {
			title = "The recordings disk is full"
		}
		add(HealthProblem{Key: diskKey("storage.full", d), Severity: SeverityCritical, Area: store.HealthStorage,
			Title: title,
			Detail: fmt.Sprintf("Only %s is free, and deleting the oldest recordings can't free more, so recording may stop. "+
				"Bookmarked recordings or other files may fill the disk: free some space or add more.", plainBytes(d.Free))})
	}
}

// recordedSpan says which of a disk's video can't be played while it is
// away, from its last scan: "Their video on it, from 15 Nov to 15 Dec,
// can't be played until it is back."
func recordedSpan(d media.DiskStatus) string {
	var oldest, newest time.Time
	for _, p := range d.Paths {
		if p.Files == 0 {
			continue
		}
		if oldest.IsZero() || p.Oldest.Before(oldest) {
			oldest = p.Oldest
		}
		if p.Newest.After(newest) {
			newest = p.Newest
		}
	}
	if oldest.IsZero() {
		return "Their video on it can't be played until it is back."
	}
	return fmt.Sprintf("Their video on it, %s, can't be played until it is back.", daySpan(oldest.Local(), newest.Local(), "2 Jan"))
}

// daySpan says which days from and to (in their own time zone) cover, in
// layout: "from 15 Nov to 16 Dec", or "from 16 Dec" for one day.
func daySpan(from, to time.Time, layout string) string {
	fy, fm, fd := from.Date()
	ty, tm, td := to.Date()
	if fy == ty && fm == tm && fd == td {
		return "from " + from.Format(layout)
	}
	return "from " + from.Format(layout) + " to " + to.Format(layout)
}

// diskReserve is the free space the server keeps on a disk: its own,
// else the server's (-min-free-gb), else MinFree's share of the disk.
func (s *Server) diskReserve(d media.DiskStatus) uint64 {
	switch {
	case d.Reserve != nil:
		return uint64(max(*d.Reserve, 0))
	case s.MinFree > 0:
		return s.MinFree
	}
	return media.MinFree(media.Disk{Total: d.Total, Free: d.Free})
}

// checkDiskStorage is checkStorage with the recording disks (build step 5
// of docs/product/recording-disks-design.md). Every value comes from what
// the disks' probes, scans and upkeep last found, so a disk that hangs
// can't hold up health. Retention, the storage guard and the unreadable
// check run on the disks whether or not MediaMTX does, so their problems
// are raised either way; the space and retention figures are given only
// while cameras record.
func (s *Server) checkDiskStorage(ov *HealthOverview, cams []store.Camera, add func(HealthProblem)) {
	disks := s.Disks.DiskStatuses()
	recording := s.Media != nil
	inUse, found := s.checkDisks(disks, recording, add)
	st := &ov.Storage
	if jump := s.Disks.RetentionPaused(); jump.Paused {
		if recording {
			st.DeletingPausedSince = timePtr(jump.Since)
		}
		add(clockProblem(jump))
	}
	if u := s.Disks.UncheckedRecordings(); u.Count > 0 {
		add(uncheckedProblem(u))
	}
	var aside []string
	asideCount := 0
	for _, d := range disks {
		if d.SetAside > 0 {
			asideCount += d.SetAside
			aside = append(aside, filepath.Join(d.Path, media.UnplayableFolder))
		}
	}
	if asideCount > 0 {
		add(setAsideProblem(asideCount, strings.Join(aside, " and ")))
	}
	st.Disks = make([]HealthDisk, 0, len(disks))
	for _, d := range disks {
		hd := HealthDisk{ID: d.ID, Label: d.Label, Path: d.Path, State: d.State, Reason: d.Reason, StateSince: timeOrNull(d.Since),
			Reserve: s.diskReserve(d), RecordingsBytes: d.RecordingsBytes()}
		if d.ID == 0 {
			hd.Label = "Recordings folder"
		}
		if d.SpaceKnown && d.Readable() {
			total, free := d.Total, d.Free
			hd.Total, hd.Free = &total, &free
		}
		st.Disks = append(st.Disks, hd)
	}
	if !recording {
		// Nothing records, but recordings already made still play, and
		// are kept by retention, from the disks.
		return
	}
	plan := s.planStatus()
	p := s.poolOf(disks, cams, plan)
	st.RetentionMet = true
	st.RetentionTargetDays = p.RetentionTargetDays
	st.NotRecording = p.NotRecording
	if plan.Planning {
		// The earliest disk not connected or working that holds video or
		// had cameras recording on it.
		for _, d := range disks {
			if d.OfflineSince.IsZero() || d.Writable() || d.RecordingsBytes() == 0 && d.Streams+d.Away+d.Stopped == 0 {
				continue
			}
			if st.OfflineSince == nil || d.OfflineSince.Before(*st.OfflineSince) {
				st.OfflineSince = timePtr(d.OfflineSince)
			}
		}
	}
	// While no disk that takes recordings can be counted (none known, not
	// connected, not answering, or its space not read), storage.retention
	// is kept as it was, neither resolved nor raised again: a disk that
	// drops out for less than the minute before storage.offline is raised
	// would otherwise resolve it and raise it again with a new start.
	if len(p.members) == 0 {
		switch {
		case !found:
			st.Error = "the recordings disk is not known"
		case !inUse.Readable():
			if st.OfflineSince == nil {
				st.OfflineSince = timePtr(inUse.OfflineSince)
			}
			st.Error = "the recordings disk is not connected"
			if inUse.State != media.DiskOffline {
				st.Error = "the recordings disk isn't answering"
			}
		default:
			st.Error = "the recordings disk can't be read"
			if inUse.Detail != "" {
				st.Error += ": " + inUse.Detail
			}
		}
		ov.undecided = append(ov.undecided, "storage.retention")
		return
	}
	if found && !inUse.Writable() && !plan.Planning {
		// Recording stopped, though recordings on it still play.
		st.OfflineSince = timePtr(inUse.OfflineSince)
	}
	st.Available = true
	// The pool: the disks that take recordings, a space group once
	// (build step 7).
	st.Total, st.Free, st.MinFree = p.Total, p.Free, p.Reserve

	_, cover := diskUsage(disks)
	early := s.Disks.DeletedEarly()
	now := time.Now()
	def := s.defaultRetention()
	for _, c := range cams {
		days := def
		if c.RetentionDays > 0 {
			days = c.RetentionDays
		}
		e, ok := early[c.ID]
		if !ok || days <= 0 || now.Sub(e.To) >= time.Duration(days)*24*time.Hour {
			continue
		}
		add(shortProblem(c, days, e, cover[c.ID], now))
	}
	if !p.scanned {
		// Not counted yet: a disk's first scan since the start (or since
		// it moved) has not ended. What depends on the figures is kept as
		// it was, not resolved and raised again a few minutes later.
		st.Error = "the recordings on the disk are not counted yet"
		ov.undecided = append(ov.undecided, "storage.retention")
		return
	}
	st.RecordingsBytes = p.RecordingsBytes
	st.PerDay = p.PerDay
	if st.PerDay <= 0 {
		return
	}
	st.DaysHeldEstimate = p.DaysHeldEstimate
	st.RetentionMet = p.RetentionMet
	if !st.RetentionMet {
		days := 0
		if p.DaysHeldEstimate != nil {
			days = *p.DaysHeldEstimate
		}
		title := fmt.Sprintf("The disk can't keep %s of recordings", plainDays(st.RetentionTargetDays))
		detail := fmt.Sprintf("At today's rate it holds about %s, so the oldest recordings will go before their time. Add a disk or keep recordings for less time.",
			plainDays(days))
		if len(p.members) >= 2 {
			title = fmt.Sprintf("The disks can't keep %s of recordings", plainDays(st.RetentionTargetDays))
			detail = fmt.Sprintf("At today's rate they hold about %s, so the oldest recordings will go before their time. Add a disk or keep recordings for less time.",
				plainDays(days))
		}
		add(HealthProblem{Key: "storage.retention", Severity: SeverityWarning, Area: store.HealthStorage, Title: title, Detail: detail})
	}
}

// coverage is what the disks' last scans found of one camera's
// recordings.
type coverage struct {
	// Oldest is the start of its oldest recording on any disk, and
	// Scanned when the earliest of the scans that found it ran.
	Oldest, Scanned time.Time
	// Away are the disks that hold some of its recordings but can't be
	// read now.
	Away []media.DiskStatus
}

// diskUsage adds up what the disks' last scans found, by stream, over the
// disks that can be read (their Newest, as media.Usage gives it, is the
// start of the newest segment: the scans' end of it, less a segment's 10
// minutes), and each camera's recordings on every disk.
func diskUsage(disks []media.DiskStatus) (map[string]media.PathUsage, map[int64]coverage) {
	usage := map[string]media.PathUsage{}
	cover := map[int64]coverage{}
	for _, d := range disks {
		away := map[int64]bool{}
		for _, p := range d.Paths {
			if p.Files == 0 {
				continue
			}
			cam := pathCamera(p.Path)
			c := cover[cam]
			if c.Oldest.IsZero() || p.Oldest.Before(c.Oldest) {
				c.Oldest = p.Oldest
			}
			if c.Scanned.IsZero() || d.ScannedAt.Before(c.Scanned) {
				c.Scanned = d.ScannedAt
			}
			if !d.Readable() && !away[cam] {
				away[cam] = true
				c.Away = append(c.Away, d)
			}
			cover[cam] = c
			if !d.Readable() {
				continue
			}
			u := usage[p.Path]
			u.Path = p.Path
			u.Bytes += p.Bytes
			u.Files += p.Files
			if u.Oldest.IsZero() || p.Oldest.Before(u.Oldest) {
				u.Oldest = p.Oldest
			}
			if n := p.Newest.Add(-10 * time.Minute); n.After(u.Newest) {
				u.Newest = n
			}
			usage[p.Path] = u
		}
	}
	return usage, cover
}

// pathCamera is the camera of a stream path such as cam12_hi; 0 for none.
func pathCamera(path string) int64 {
	var id int64
	if _, err := fmt.Sscanf(path, "cam%d_", &id); err != nil {
		return 0
	}
	return id
}

// shortProblem is storage.short for camera c, kept days, from what the
// storage guard deleted early (e) and the camera's recordings on the disks
// (section 11.1): the recordings before a time were deleted, so it holds
// less than its retention; or a stretch was deleted while older ones are
// kept (by a bookmark, or on another disk), a hole. A disk that can't be
// read now but holds some of its recordings is named.
func shortProblem(c store.Camera, days int, e media.Early, cov coverage, now time.Time) HealthProblem {
	when := func(t time.Time) string { return t.Local().Format("2 Jan 2006 15:04") }
	// The scans count only when they ran after the guard last deleted.
	known := !cov.Oldest.IsZero() && !cov.Scanned.Before(e.At)
	var detail string
	if known && !e.From.IsZero() && cov.Oldest.Before(e.From) {
		detail = fmt.Sprintf("The disk filled up, so %s's recordings from %s to %s were deleted early to make room.", c.Name, when(e.From), when(e.To))
	} else {
		oldest := e.To
		if known && cov.Oldest.After(oldest) {
			oldest = cov.Oldest
		}
		kept := int(now.Sub(oldest).Hours()/24 + 0.5)
		detail = fmt.Sprintf("The disk filled up, so recordings of %s from before %s were deleted early. Its oldest recording is from %s, so it holds about %s of its %d.",
			c.Name, when(e.To), when(oldest), plainDays(kept), days)
	}
	if len(cov.Away) > 0 {
		names := make([]string, len(cov.Away))
		for i, d := range cov.Away {
			names[i] = diskName(d)
		}
		verb := "is"
		if len(names) > 1 {
			verb = "are"
		}
		detail += fmt.Sprintf(" Some of its recordings are on %s, which %s not connected.", joinAnd(names), verb)
	}
	detail += " Add a disk or keep recordings for less time."
	return HealthProblem{Key: fmt.Sprintf("storage.short:%d", c.ID), Severity: SeverityWarning, Area: store.HealthStorage, CameraID: c.ID,
		Title: fmt.Sprintf("%s keeps less than %s", c.Name, plainDays(days)), Detail: detail}
}

// joinAnd joins names as "A", "A and B" or "A, B and C".
func joinAnd(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// clockProblem is storage.clock: deleting old recordings waits because the
// wall clock jumped ahead.
func clockProblem(jump media.ClockJump) HealthProblem {
	return HealthProblem{Key: "storage.clock", Severity: SeverityCritical, Area: store.HealthStorage, began: jump.Since,
		Title: "The server's clock jumped ahead", Actions: []string{ActionAcceptClock},
		Detail: fmt.Sprintf("It moved %s further than the time that passed, so recordings would look older than they are. "+
			"Old recordings are not deleted for now. Set the clock right. If the new time is right, "+
			`an admin can choose "The new time is right" in System health, or restart the server.`, plainDuration(jump.By))}
}

// uncheckedProblem is storage.unchecked: recordings the server can't read
// to check that they play.
func uncheckedProblem(u media.UncheckedRecordings) HealthProblem {
	return HealthProblem{Key: "storage.unchecked", Severity: SeverityWarning, Area: store.HealthStorage, began: u.Since,
		Title: "Some recordings can't be read",
		Detail: fmt.Sprintf("The server can't read %s, such as %s (%v), so it can't check that they play. They are kept, and checked again every minute. "+
			"Check the disk, and that the server's account may read them.", plural(u.Count, "recording"), u.First, u.Err)}
}

// setAsideProblem is storage.set_aside: n unplayable recordings that a
// bookmark or an incident keeps were moved to the folders aside.
func setAsideProblem(n int, aside string) HealthProblem {
	return HealthProblem{Key: "storage.set_aside", Severity: SeverityWarning, Area: store.HealthStorage,
		Title: "Recordings that can't be played were moved aside",
		Detail: fmt.Sprintf("%s in a bookmark or an incident could not be played, and hid the recordings around them. "+
			"They were moved to %s instead of being deleted, and are kept there. Keep them with the case if they are needed, then delete them.",
			plural(n, "recording"), aside)}
}
