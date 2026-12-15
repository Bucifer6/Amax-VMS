package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// reportRequest is what an alarm report was asked for.
type reportRequest struct {
	filter store.ReportFilter
	// camera and group repeat the camera or group asked for; scope says
	// it in words, for the audit log.
	camera int64
	group  string
	scope  string
}

// reportRequest reads an alarm report's query: after and before (RFC
// 3339; the 7 days up to now when left out, at most 366 days), camera
// (an id) and group (a group includes its subgroups). Only the cameras
// the user may see count. It writes the error and returns false when the
// query is wrong.
func (s *Server) reportRequest(w http.ResponseWriter, r *http.Request) (reportRequest, bool) {
	q := r.URL.Query()
	bad := func(msg string) (reportRequest, bool) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return reportRequest{}, false
	}
	now := time.Now()
	var after, before time.Time
	for name, dst := range map[string]*time.Time{"after": &after, "before": &before} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return bad(name + " must be an RFC 3339 time")
			}
			*dst = t
		}
	}
	switch {
	case after.IsZero() && before.IsZero():
		before = now
		after = now.AddDate(0, 0, -store.DefaultReportDays)
	case before.IsZero():
		before = now
	case after.IsZero():
		after = before.AddDate(0, 0, -store.DefaultReportDays)
	}
	if !after.Before(before) {
		return bad("the start of the range must be before its end")
	}
	if before.Sub(after) > store.MaxReportDays*24*time.Hour {
		return bad(fmt.Sprintf("a report covers at most %d days", store.MaxReportDays))
	}
	req := reportRequest{filter: store.ReportFilter{After: after, Before: before, Zone: reportZone, Now: now}}

	p := who(r)
	if v := q.Get("camera"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return bad("invalid camera")
		}
		cam, err := s.camera(r.Context(), p, id)
		if errors.Is(err, errNoCamera) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return reportRequest{}, false
		}
		if err != nil {
			s.internalError(w, "read camera", err)
			return reportRequest{}, false
		}
		req.camera = cam.ID
		req.filter.Only = store.Restriction{cam.ID}
		req.scope = fmt.Sprintf(", camera %d (%s)", cam.ID, cam.Name)
	}
	if v := q.Get("group"); v != "" {
		g, err := store.CleanGroup(v)
		if err != nil || g == "" {
			return bad(store.ErrBadGroup.Error())
		}
		cams, err := s.Store.Cameras(r.Context())
		if err != nil {
			s.internalError(w, "read cameras", err)
			return reportRequest{}, false
		}
		in := store.Restriction{}
		for _, c := range visibleCameras(p, cams) {
			if (c.Group == g || strings.HasPrefix(c.Group, g+"/")) && (req.camera == 0 || c.ID == req.camera) {
				in = append(in, c.ID)
			}
		}
		req.group = g
		req.filter.Only = in
		req.scope += ", group " + g
	}
	if req.filter.Only == nil {
		only, err := s.alarmRestriction(r.Context(), p)
		if err != nil {
			s.internalError(w, "read camera access", err)
			return reportRequest{}, false
		}
		req.filter.Only = only
		if only != nil {
			req.scope = ", the user's cameras"
		}
	}
	return req, true
}

// alarmReport counts up the alarms in a range: totals, by priority, kind,
// outcome, day and hour, the busiest cameras, response times, who handled
// them and the alarm rate. See store.AlarmReport.
func (s *Server) alarmReport(w http.ResponseWriter, r *http.Request) {
	req, ok := s.reportRequest(w, r)
	if !ok {
		return
	}
	rep, err := s.Store.AlarmReport(r.Context(), req.filter)
	if err != nil {
		s.internalError(w, "alarm report", err)
		return
	}
	rep.CameraID, rep.Group = req.camera, req.group
	writeJSON(w, http.StatusOK, rep)
}

// alarmReportCSV sends the alarms a report covers as CSV, one row each,
// newest first. It is audited.
func (s *Server) alarmReportCSV(w http.ResponseWriter, r *http.Request) {
	req, ok := s.reportRequest(w, r)
	if !ok {
		return
	}
	f := req.filter
	truncated, err := s.Store.ReportTruncated(r.Context(), f)
	if err != nil {
		s.internalError(w, "alarm report", err)
		return
	}
	name := fmt.Sprintf("alarms-%s-to-%s.csv", f.After.In(reportZone).Format(time.DateOnly), f.Before.Add(-time.Nanosecond).In(reportZone).Format(time.DateOnly))
	cw := startCSV(w, name, truncated, []string{"id", "started", "ended", "camera_id", "camera", "kind", "priority",
		"acked_at", "acked_by", "resolved_at", "resolved_by", "disposition", "escalations", "seconds_to_ack", "seconds_to_resolve"})
	n := 0
	_, err = s.Store.EachReportAlarm(r.Context(), f, func(a store.ReportAlarm) error {
		n++
		started := a.Started
		_ = cw.Write([]string{strconv.FormatInt(a.ID, 10), csvTime(&started), csvTime(a.Ended), strconv.FormatInt(a.CameraID, 10),
			csvText(a.CameraName), csvText(a.Kind), strconv.Itoa(a.Priority), csvTime(a.Acked), csvText(a.AckedBy),
			csvTime(a.Resolved), csvText(a.ResolvedBy), csvText(a.Disposition), strconv.Itoa(a.Escalations),
			csvSeconds(a.SecondsToAck()), csvSeconds(a.SecondsToResolve())})
		return cw.Error()
	})
	cw.Flush()
	if err == nil {
		err = cw.Error()
	}
	what := fmt.Sprintf("%d alarms from %s to %s%s", n, f.After.UTC().Format(time.RFC3339), f.Before.UTC().Format(time.RFC3339), req.scope)
	if truncated {
		what += fmt.Sprintf(", cut at %d", store.MaxReportAlarms)
	}
	if err != nil {
		s.Log.Warn("alarm report download stopped", "err", err)
		what += ", stopped before the end"
	}
	s.audit(r, "", "report.alarms.export", what)
}
