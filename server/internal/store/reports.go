package store

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Report limits: a report covers at most MaxReportDays, and at most
// MaxReportAlarms alarms (the newest), so a very busy range can't take
// the server's memory.
const (
	MaxReportDays   = 366
	MaxReportAlarms = 200_000
	// DefaultReportDays is the range a report covers when none is given.
	DefaultReportDays = 7
)

// rateWindow is the EEMUA 191 alarm rate period.
const rateWindow = 10 * time.Minute

// topCameras is how many cameras a report ranks.
const topCameras = 10

// NoDisposition labels resolved alarms given no outcome.
const NoDisposition = "No outcome given"

// ReportFilter picks the alarms a report covers: those that started at or
// after After and before Before, on the cameras Only lets through.
type ReportFilter struct {
	// Only, when not nil, keeps to these cameras; an empty list keeps none.
	Only          Restriction
	After, Before time.Time
	// Zone is the time zone days and hours are counted in; nil is UTC.
	Zone *time.Location
	// Now is when "waiting now" is judged; zero is now.
	Now time.Time
	// Limit is the most alarms read; 0 is MaxReportAlarms.
	Limit int
}

func (f ReportFilter) limit() int {
	if f.Limit <= 0 || f.Limit > MaxReportAlarms {
		return MaxReportAlarms
	}
	return f.Limit
}

func (f ReportFilter) zone() *time.Location {
	if f.Zone == nil {
		return time.UTC
	}
	return f.Zone
}

func (f ReportFilter) now() time.Time {
	if f.Now.IsZero() {
		return time.Now()
	}
	return f.Now
}

// ReportAlarm is one alarm as a report reads it.
type ReportAlarm struct {
	ID       int64
	CameraID int64
	// CameraName is the camera's name now; empty when it was removed or
	// the alarm has no camera.
	CameraName  string
	Kind        string
	Priority    int
	Started     time.Time
	Ended       *time.Time
	Acked       *time.Time
	AckedBy     string
	Resolved    *time.Time
	ResolvedBy  string
	Disposition string
	Escalations int
	// AutoAcknowledged says the server acknowledged it as it started
	// (AlarmSettings.AutoAcknowledge), not an operator.
	AutoAcknowledged bool
	// Waiting is true while nobody has acknowledged it and it isn't
	// snoozed, at the filter's Now. Motion and detections, which need no
	// acknowledgement, never wait.
	Waiting bool
}

// SecondsToAck is how long the alarm waited to be acknowledged; ok is false
// while it hasn't been.
func (a ReportAlarm) SecondsToAck() (float64, bool) { return secondsSince(a.Started, a.Acked) }

// SecondsToResolve is how long the alarm took to resolve; ok is false while
// it hasn't been.
func (a ReportAlarm) SecondsToResolve() (float64, bool) { return secondsSince(a.Started, a.Resolved) }

func secondsSince(from time.Time, to *time.Time) (float64, bool) {
	if to == nil {
		return 0, false
	}
	return max(to.Sub(from).Seconds(), 0), true
}

// FalseAlarm reports whether the alarm was resolved as a false alarm: with
// an outcome whose code starts with "false_".
func (a ReportAlarm) FalseAlarm() bool {
	return a.Resolved != nil && strings.HasPrefix(a.Disposition, "false_")
}

// reportWhere is the WHERE clause and arguments for f.
func (f ReportFilter) where() (string, []any) {
	where := "a.started_at >= ? AND a.started_at < ?"
	args := []any{f.After.UTC().UnixMilli(), f.Before.UTC().UnixMilli()}
	if f.Only != nil {
		_, only := f.Only.sqlArgs()
		where += " AND a.camera_id IN (SELECT value FROM json_each(?))"
		args = append(args, only)
	}
	return where, args
}

// ReportTruncated reports whether more alarms match f than a report reads.
func (s *Store) ReportTruncated(ctx context.Context, f ReportFilter) (bool, error) {
	where, args := f.where()
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM alarms a WHERE `+where+` LIMIT 1 OFFSET ?`, append(args, f.limit())...).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// eachPage is how many rows a walk such as EachAudit reads at once. It
// reads them all before handing them on, so a client slow to take a
// download never holds a read open, which would stop the database's
// write-ahead log being checkpointed and let it grow without end.
const eachPage = 500

// EachReportAlarm calls fn for each alarm f picks, newest first, up to
// the limit. It reports whether there were more than that.
func (s *Store) EachReportAlarm(ctx context.Context, f ReportFilter, fn func(ReportAlarm) error) (truncated bool, err error) {
	where, args := f.where()
	limit := f.limit()
	nowMS := f.now().UTC().UnixMilli()
	n := 0
	var last *ReportAlarm
	for {
		// One more than the limit tells whether there are more.
		want := min(eachPage, limit+1-n)
		page, err := s.reportPage(ctx, where, args, last, want, nowMS)
		if err != nil {
			return false, err
		}
		for _, a := range page {
			if n == limit {
				return true, nil
			}
			n++
			if err := fn(a); err != nil {
				return false, err
			}
		}
		if len(page) < want {
			return false, nil
		}
		last = &page[len(page)-1]
	}
}

// reportPage reads up to size of the alarms a report picks, newest first,
// after last (nil from the newest).
func (s *Store) reportPage(ctx context.Context, where string, args []any, last *ReportAlarm, size int, nowMS int64) ([]ReportAlarm, error) {
	args = slices.Clone(args)
	if last != nil {
		at := last.Started.UnixMilli()
		where += " AND (a.started_at < ? OR (a.started_at = ? AND a.id < ?))"
		args = append(args, at, at, last.ID)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.camera_id, COALESCE(c.name, ''), a.kind, a.priority, a.started_at, a.ended_at,
		a.acked_at, a.acked_by, a.resolved_at, a.resolved_by, a.disposition, a.escalations, a.snoozed_until, a.acked_auto
		FROM alarms a LEFT JOIN cameras c ON c.id = a.camera_id
		WHERE `+where+` ORDER BY a.started_at DESC, a.id DESC LIMIT ?`, append(args, size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]ReportAlarm, 0, size)
	for rows.Next() {
		var a ReportAlarm
		var started int64
		var ended, acked, resolved, snoozed sql.NullInt64
		if err := rows.Scan(&a.ID, &a.CameraID, &a.CameraName, &a.Kind, &a.Priority, &started, &ended,
			&acked, &a.AckedBy, &resolved, &a.ResolvedBy, &a.Disposition, &a.Escalations, &snoozed, &a.AutoAcknowledged); err != nil {
			return nil, err
		}
		a.Started = time.UnixMilli(started).UTC()
		for _, v := range []struct {
			n   sql.NullInt64
			dst **time.Time
		}{{ended, &a.Ended}, {acked, &a.Acked}, {resolved, &a.Resolved}} {
			if v.n.Valid {
				t := time.UnixMilli(v.n.Int64).UTC()
				*v.dst = &t
			}
		}
		if a.Priority < PriorityLow || a.Priority > PriorityCritical {
			a.Priority = DefaultPriority(a.Kind)
		}
		a.Waiting = !acked.Valid && !resolved.Valid && (!snoozed.Valid || snoozed.Int64 <= nowMS) && NeedsAcknowledging(a.Kind)
		page = append(page, a)
	}
	return page, rows.Err()
}

// AlarmReport is what happened to the alarms in a range: how many, how
// urgent, what they turned out to be, how fast they were handled and by
// whom. Durations are in seconds, to a tenth.
type AlarmReport struct {
	After  time.Time `json:"after"`
	Before time.Time `json:"before"`
	// TimeZone is the zone by_day and by_hour count in, such as "GMT".
	TimeZone string `json:"time_zone"`
	// CameraID and Group repeat the camera or group asked for.
	CameraID int64  `json:"camera_id,omitempty"`
	Group    string `json:"group,omitempty"`

	Totals        ReportTotals       `json:"totals"`
	ByPriority    map[string]int     `json:"by_priority"`
	ByKind        []KindCount        `json:"by_kind"`
	ByDisposition []DispositionCount `json:"by_disposition"`
	// FalseAlarmRate is the share (0 to 1) of resolved alarms that were
	// false alarms; nil when none were resolved.
	FalseAlarmRate *float64       `json:"false_alarm_rate"`
	ByDay          []DayCount     `json:"by_day"`
	ByHour         []int          `json:"by_hour"`
	TopCameras     []CameraCount  `json:"top_cameras"`
	TimeToAck      ResponseTimes  `json:"time_to_ack"`
	TimeToResolve  ResponseTimes  `json:"time_to_resolve"`
	Operators      []OperatorLoad `json:"operators"`
	AlarmRate      AlarmRate      `json:"alarm_rate"`
	// Truncated is true when the range held more than MaxReportAlarms
	// alarms; the report then covers the newest of them.
	Truncated bool `json:"truncated"`
	// Generated is when the report was made.
	Generated time.Time `json:"generated_at"`
}

// ReportTotals counts a report's alarms.
type ReportTotals struct {
	Alarms       int `json:"alarms"`
	Acknowledged int `json:"acknowledged"`
	Resolved     int `json:"resolved"`
	// Escalated counts alarms escalated at least once.
	Escalated int `json:"escalated"`
	// Waiting counts alarms still to acknowledge now, not snoozed (not
	// motion or detections, which need no acknowledgement).
	Waiting     int `json:"waiting"`
	FalseAlarms int `json:"false_alarms"`
}

// KindCount is how many alarms of a kind there were.
type KindCount struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// DispositionCount is how many resolved alarms had an outcome. Code is
// empty for those resolved with none.
type DispositionCount struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// DayCount is a day's alarms, by priority.
type DayCount struct {
	// Day is the date in the report's zone, such as "2026-12-01".
	Day        string         `json:"day"`
	Count      int            `json:"count"`
	ByPriority map[string]int `json:"by_priority"`
}

// CameraCount is a camera's alarms.
type CameraCount struct {
	CameraID int64 `json:"camera_id"`
	// Name is empty for a camera since removed.
	Name        string `json:"name"`
	Count       int    `json:"count"`
	FalseAlarms int    `json:"false_alarms"`
}

// Durations sums up a set of response times.
type Durations struct {
	// MedianSeconds and P90Seconds are nil when Count is 0.
	MedianSeconds *float64 `json:"median_seconds"`
	P90Seconds    *float64 `json:"p90_seconds"`
	Count         int      `json:"count"`
}

// ResponseTimes are response times overall and by priority ("1" to "4").
type ResponseTimes struct {
	Durations
	ByPriority map[string]Durations `json:"by_priority"`
}

// OperatorLoad is what one user handled.
type OperatorLoad struct {
	Username     string `json:"username"`
	Acknowledged int    `json:"acknowledged"`
	Resolved     int    `json:"resolved"`
	// MedianAckSeconds is nil when they acknowledged none.
	MedianAckSeconds *float64 `json:"median_ack_seconds"`
}

// AlarmRate is the EEMUA 191 alarm rate: the average number of alarms
// per 10 minutes over the range (up to now), and the most that started
// within any 10 minutes, from PeakAt.
type AlarmRate struct {
	AveragePer10Minutes float64    `json:"average_per_10_minutes"`
	PeakPer10Minutes    int        `json:"peak_per_10_minutes"`
	PeakAt              *time.Time `json:"peak_at,omitempty"`
}

// priorityKeys are the priorities, as a report's keys.
var priorityKeys = []string{"1", "2", "3", "4"}

func priorityCounts() map[string]int {
	m := make(map[string]int, len(priorityKeys))
	for _, k := range priorityKeys {
		m[k] = 0
	}
	return m
}

// AlarmReport counts up the alarms f picks.
func (s *Store) AlarmReport(ctx context.Context, f ReportFilter) (AlarmReport, error) {
	set, err := s.AlarmSettings(ctx)
	if err != nil {
		return AlarmReport{}, err
	}
	zone := f.zone()
	now := f.now()
	rep := AlarmReport{
		After: f.After.UTC(), Before: f.Before.UTC(), Generated: now.UTC(),
		ByPriority: priorityCounts(), ByHour: make([]int, 24),
		ByKind: []KindCount{}, ByDisposition: []DispositionCount{}, TopCameras: []CameraCount{}, Operators: []OperatorLoad{},
	}
	rep.TimeZone, _ = now.In(zone).Zone()

	// Every day in the range, so a chart has no gaps.
	days := map[string]int{}
	first := f.After.In(zone)
	last := f.Before.Add(-time.Nanosecond).In(zone)
	for d := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, zone); !d.After(last); d = time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, zone) {
		day := d.Format(time.DateOnly)
		days[day] = len(rep.ByDay)
		rep.ByDay = append(rep.ByDay, DayCount{Day: day, ByPriority: priorityCounts()})
	}

	kinds := map[string]int{}
	dispositions := map[string]int{}
	type camCount struct{ count, falseAlarms int }
	cams := map[int64]*camCount{}
	camNames := map[int64]string{}
	type load struct {
		acked, resolved int
		ack             []float64
	}
	users := map[string]*load{}
	user := func(name string) *load {
		l := users[name]
		if l == nil {
			l = &load{}
			users[name] = l
		}
		return l
	}
	var ack, resolve []float64
	ackBy, resolveBy := map[string][]float64{}, map[string][]float64{}
	var starts []int64

	rep.Truncated, err = s.EachReportAlarm(ctx, f, func(a ReportAlarm) error {
		p := strconv.Itoa(a.Priority)
		rep.Totals.Alarms++
		rep.ByPriority[p]++
		kinds[a.Kind]++
		local := a.Started.In(zone)
		if i, ok := days[local.Format(time.DateOnly)]; ok {
			rep.ByDay[i].Count++
			rep.ByDay[i].ByPriority[p]++
		}
		rep.ByHour[local.Hour()]++
		starts = append(starts, a.Started.UnixMilli())
		if a.Escalations > 0 {
			rep.Totals.Escalated++
		}
		if a.Waiting {
			rep.Totals.Waiting++
		}
		if a.CameraID != 0 {
			c := cams[a.CameraID]
			if c == nil {
				c = &camCount{}
				cams[a.CameraID] = c
				camNames[a.CameraID] = a.CameraName
			}
			c.count++
			if a.FalseAlarm() {
				c.falseAlarms++
			}
		}
		// An alarm the server acknowledged as it started had nobody
		// respond to it, so it says nothing of how fast operators are.
		if secs, ok := a.SecondsToAck(); ok {
			rep.Totals.Acknowledged++
			if !a.AutoAcknowledged {
				ack = append(ack, secs)
				ackBy[p] = append(ackBy[p], secs)
				if a.AckedBy != "" {
					l := user(a.AckedBy)
					l.acked++
					l.ack = append(l.ack, secs)
				}
			}
		}
		if secs, ok := a.SecondsToResolve(); ok {
			rep.Totals.Resolved++
			resolve = append(resolve, secs)
			resolveBy[p] = append(resolveBy[p], secs)
			dispositions[a.Disposition]++
			if a.FalseAlarm() {
				rep.Totals.FalseAlarms++
			}
			if a.ResolvedBy != "" {
				user(a.ResolvedBy).resolved++
			}
		}
		return nil
	})
	if err != nil {
		return AlarmReport{}, err
	}

	for k, n := range kinds {
		rep.ByKind = append(rep.ByKind, KindCount{Kind: k, Count: n})
	}
	slices.SortFunc(rep.ByKind, func(a, b KindCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Kind, b.Kind)
	})

	// Outcomes in the settings' order, then any since taken out of them.
	order := map[string]int{}
	labels := map[string]string{"": NoDisposition}
	for i, d := range set.Dispositions {
		order[d.Code] = i
		labels[d.Code] = d.Label
	}
	for code, n := range dispositions {
		label, ok := labels[code]
		if !ok {
			label = code
		}
		rep.ByDisposition = append(rep.ByDisposition, DispositionCount{Code: code, Label: label, Count: n})
	}
	rank := func(code string) int {
		if i, ok := order[code]; ok {
			return i
		}
		return len(order)
	}
	slices.SortFunc(rep.ByDisposition, func(a, b DispositionCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		if ra, rb := rank(a.Code), rank(b.Code); ra != rb {
			return ra - rb
		}
		return strings.Compare(a.Code, b.Code)
	})
	if rep.Totals.Resolved > 0 {
		rate := math.Round(float64(rep.Totals.FalseAlarms)/float64(rep.Totals.Resolved)*10000) / 10000
		rep.FalseAlarmRate = &rate
	}

	for id, c := range cams {
		rep.TopCameras = append(rep.TopCameras, CameraCount{CameraID: id, Name: camNames[id], Count: c.count, FalseAlarms: c.falseAlarms})
	}
	slices.SortFunc(rep.TopCameras, func(a, b CameraCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return int(a.CameraID - b.CameraID)
	})
	if len(rep.TopCameras) > topCameras {
		rep.TopCameras = rep.TopCameras[:topCameras]
	}

	rep.TimeToAck = responseTimes(ack, ackBy)
	rep.TimeToResolve = responseTimes(resolve, resolveBy)

	for name, l := range users {
		rep.Operators = append(rep.Operators, OperatorLoad{Username: name, Acknowledged: l.acked, Resolved: l.resolved, MedianAckSeconds: summarise(l.ack).MedianSeconds})
	}
	slices.SortFunc(rep.Operators, func(a, b OperatorLoad) int {
		if a.Acknowledged+a.Resolved != b.Acknowledged+b.Resolved {
			return b.Acknowledged + b.Resolved - a.Acknowledged - a.Resolved
		}
		return strings.Compare(strings.ToLower(a.Username), strings.ToLower(b.Username))
	})

	end := f.Before
	if now.Before(end) {
		end = now
	}
	rep.AlarmRate = alarmRate(starts, f.After, end)
	return rep, nil
}

// responseTimes sums up durations overall and by priority.
func responseTimes(all []float64, byPriority map[string][]float64) ResponseTimes {
	rt := ResponseTimes{Durations: summarise(all), ByPriority: make(map[string]Durations, len(priorityKeys))}
	for _, k := range priorityKeys {
		rt.ByPriority[k] = summarise(byPriority[k])
	}
	return rt
}

// summarise gives the median and 90th percentile of some durations.
func summarise(d []float64) Durations {
	if len(d) == 0 {
		return Durations{}
	}
	slices.Sort(d)
	med, p90 := tenth(percentile(d, 0.5)), tenth(percentile(d, 0.9))
	return Durations{MedianSeconds: &med, P90Seconds: &p90, Count: len(d)}
}

// percentile reads a percentile from sorted values, going straight
// between the two nearest when it falls between them.
func percentile(sorted []float64, p float64) float64 {
	pos := p * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return sorted[lo] + (sorted[hi]-sorted[lo])*(pos-float64(lo))
}

func tenth(x float64) float64 { return math.Round(x*10) / 10 }

// alarmRate works out the EEMUA 191 alarm rate from alarm start times (in
// milliseconds, in any order) over a range.
func alarmRate(starts []int64, from, to time.Time) AlarmRate {
	var r AlarmRate
	if len(starts) == 0 {
		return r
	}
	periods := max(float64(to.Sub(from))/float64(rateWindow), 1)
	r.AveragePer10Minutes = math.Round(float64(len(starts))/periods*100) / 100
	slices.Sort(starts)
	window := rateWindow.Milliseconds()
	j := 0
	for i, t := range starts {
		for t-starts[j] >= window {
			j++
		}
		if n := i - j + 1; n > r.PeakPer10Minutes {
			r.PeakPer10Minutes = n
			at := time.UnixMilli(starts[j]).UTC()
			r.PeakAt = &at
		}
	}
	return r
}
