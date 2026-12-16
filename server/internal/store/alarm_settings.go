package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Alarm priorities, lowest first. PriorityUnknown is only seen on alarms
// recorded before priorities existed, and is read as the kind's default.
const (
	PriorityUnknown  = 0
	PriorityLow      = 1
	PriorityNormal   = 2
	PriorityHigh     = 3
	PriorityCritical = 4
)

// defaultPriorities are the built-in priorities of the kinds that are not
// normal: raw motion is low; life safety and a person asking for help are
// critical; break-ins, tampering and alarms a person or rule raised are
// high. Every other kind is normal.
var defaultPriorities = map[string]int{
	"motion":      PriorityLow,
	"fire":        PriorityCritical,
	"smoke":       PriorityCritical,
	"heat":        PriorityCritical,
	"call_point":  PriorityCritical,
	"panic":       PriorityCritical,
	"manual":      PriorityCritical,
	"tamper":      PriorityHigh,
	"door_forced": PriorityHigh,
	"intruder":    PriorityHigh,
	"sprinkler":   PriorityHigh,
	"input":       PriorityHigh,
	RuleAlarmKind: PriorityHigh,
}

// RuleAlarmKind is the kind of alarm a rule raises. Events about these
// alarms never start rules, so a rule cannot feed itself.
const RuleAlarmKind = "rule"

// DefaultPriority is a kind's built-in priority, before any admin change.
func DefaultPriority(kind string) int {
	if p, ok := defaultPriorities[kind]; ok {
		return p
	}
	return PriorityNormal
}

// DefaultPriorities returns the kinds whose built-in priority is not
// normal, with their priorities.
func DefaultPriorities() map[string]int { return maps.Clone(defaultPriorities) }

// backfillPriority gives alarms recorded before priorities existed their
// kind's built-in priority.
func backfillPriority() string {
	var b strings.Builder
	b.WriteString(`UPDATE alarms SET priority = CASE kind`)
	for _, k := range slices.Sorted(maps.Keys(defaultPriorities)) {
		fmt.Fprintf(&b, ` WHEN '%s' THEN %d`, k, defaultPriorities[k])
	}
	fmt.Fprintf(&b, ` ELSE %d END WHERE priority = 0`, PriorityNormal)
	return b.String()
}

// Disposition is an outcome an operator picks when resolving an alarm,
// such as "False alarm: weather, animals or light".
type Disposition struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// AlarmSettings says how alarms are handled. It is one settings row.
type AlarmSettings struct {
	// Priorities overrides the built-in priority of kinds, 1 to 4.
	Priorities map[string]int `json:"priorities"`
	// Dispositions are the outcomes to pick from when resolving, in order.
	Dispositions []Disposition `json:"dispositions"`
	// RequireDisposition makes picking an outcome necessary to resolve.
	RequireDisposition bool `json:"require_disposition"`
	// Escalation is, by priority ("1" to "4"), how many minutes an alarm
	// may wait unacknowledged before it is escalated; 0 is never.
	Escalation map[string]int `json:"escalation"`
	// AutoAcknowledge lists the kinds the server acknowledges as soon as
	// an alarm of theirs starts, as an operator would, so they never wait
	// or escalate; they are still recorded and shown. Empty is none.
	// Motion and detections need no acknowledging, so they can't be here.
	AutoAcknowledge []string `json:"auto_acknowledge"`
}

// Limits on alarm settings.
const (
	MaxDispositions        = 30
	MaxDispositionLabel    = 100
	MaxPriorityOverrides   = 300
	MaxEscalationMinutes   = 24 * 60
	MaxAutoAcknowledge     = 100
	maxAlarmKindNameLength = 64
)

// ErrBadAlarmSettings is wrapped by every alarm settings validation error.
var ErrBadAlarmSettings = errors.New("invalid alarm settings")

const alarmSettingsKey = "alarm_settings"

var dispositionCode = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// DefaultAlarmSettings is used until an admin changes it.
func DefaultAlarmSettings() AlarmSettings {
	return AlarmSettings{
		Priorities: map[string]int{},
		Dispositions: []Disposition{
			{Code: "genuine", Label: "Genuine: police or keyholder called"},
			{Code: "false_environment", Label: "False alarm: weather, animals or light"},
			{Code: "false_equipment", Label: "False alarm: equipment fault"},
			{Code: "test", Label: "Test or maintenance"},
			{Code: "duplicate", Label: "Duplicate of another alarm"},
			{Code: "other", Label: "Other, see note"},
		},
		Escalation:      defaultEscalation(),
		AutoAcknowledge: []string{},
	}
}

func defaultEscalation() map[string]int {
	return map[string]int{"4": 2, "3": 5, "2": 15, "1": 0}
}

// Check validates the settings and puts them in a fixed form: kinds in
// lower case, labels trimmed, and every priority's escalation present
// (a missing one keeps its default).
func (a *AlarmSettings) Check() error {
	bad := func(format string, v ...any) error {
		return fmt.Errorf("%w: %s", ErrBadAlarmSettings, fmt.Sprintf(format, v...))
	}
	if len(a.Priorities) > MaxPriorityOverrides {
		return bad("at most %d kinds can have their own priority", MaxPriorityOverrides)
	}
	pri := make(map[string]int, len(a.Priorities))
	for k, p := range a.Priorities {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" || len(k) > maxAlarmKindNameLength {
			return bad("alarm kinds are 1 to %d characters", maxAlarmKindNameLength)
		}
		if p < PriorityLow || p > PriorityCritical {
			return bad("the priority of %q must be 1 (low) to 4 (critical)", k)
		}
		if _, dup := pri[k]; dup {
			return bad("%q has two priorities", k)
		}
		pri[k] = p
	}
	a.Priorities = pri
	if len(a.Dispositions) > MaxDispositions {
		return bad("at most %d outcomes", MaxDispositions)
	}
	out := make([]Disposition, 0, len(a.Dispositions))
	seen := map[string]bool{}
	for _, d := range a.Dispositions {
		d.Code = strings.TrimSpace(d.Code)
		if !dispositionCode.MatchString(d.Code) {
			return bad("an outcome's code is 1 to 32 lower-case letters, digits or _, not %q", d.Code)
		}
		if seen[d.Code] {
			return bad("two outcomes have the code %q", d.Code)
		}
		seen[d.Code] = true
		d.Label = strings.Join(strings.Fields(d.Label), " ")
		if d.Label == "" || len([]rune(d.Label)) > MaxDispositionLabel {
			return bad("the outcome %q needs a label of 1 to %d characters", d.Code, MaxDispositionLabel)
		}
		out = append(out, d)
	}
	a.Dispositions = out
	if a.RequireDisposition && len(a.Dispositions) == 0 {
		return bad("asking for an outcome needs at least one outcome to pick")
	}
	esc := defaultEscalation()
	for k, m := range a.Escalation {
		if _, ok := esc[k]; !ok {
			return bad("escalation is set for priorities 1 to 4, not %q", k)
		}
		if m < 0 || m > MaxEscalationMinutes {
			return bad("escalation is 0 (never) to %d minutes", MaxEscalationMinutes)
		}
		esc[k] = m
	}
	a.Escalation = esc
	if len(a.AutoAcknowledge) > MaxAutoAcknowledge {
		return bad("at most %d kinds can be acknowledged automatically", MaxAutoAcknowledge)
	}
	auto := make([]string, 0, len(a.AutoAcknowledge))
	for _, k := range a.AutoAcknowledge {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" || len(k) > maxAlarmKindNameLength {
			return bad("alarm kinds are 1 to %d characters", maxAlarmKindNameLength)
		}
		if !NeedsAcknowledging(k) {
			return bad("%s needs no acknowledging, so it can't be acknowledged automatically", strings.ReplaceAll(k, "_", " "))
		}
		if slices.Contains(auto, k) {
			return bad("%q is listed twice to acknowledge automatically", k)
		}
		auto = append(auto, k)
	}
	slices.Sort(auto)
	a.AutoAcknowledge = auto
	return nil
}

// AutoAcknowledges reports whether alarms of a kind are acknowledged
// automatically as they start.
func (a AlarmSettings) AutoAcknowledges(kind string) bool {
	return slices.Contains(a.AutoAcknowledge, kind)
}

// PriorityFor is the priority a new alarm of this kind gets.
func (a AlarmSettings) PriorityFor(kind string) int {
	if p, ok := a.Priorities[kind]; ok && p >= PriorityLow && p <= PriorityCritical {
		return p
	}
	return DefaultPriority(kind)
}

// EscalationMinutes is how long an alarm of this priority may wait; 0 is
// never escalated.
func (a AlarmSettings) EscalationMinutes(priority int) int {
	return a.Escalation[strconv.Itoa(priority)]
}

// HasDisposition reports whether code is one of the outcomes.
func (a AlarmSettings) HasDisposition(code string) bool {
	return slices.ContainsFunc(a.Dispositions, func(d Disposition) bool { return d.Code == code })
}

// AlarmSettings returns how alarms are handled.
func (s *Store) AlarmSettings(ctx context.Context) (AlarmSettings, error) {
	return alarmSettings(ctx, s.db)
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func alarmSettings(ctx context.Context, q queryRower) (AlarmSettings, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, alarmSettingsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultAlarmSettings(), nil
	}
	if err != nil {
		return AlarmSettings{}, err
	}
	a := DefaultAlarmSettings()
	if err := json.Unmarshal([]byte(v), &a); err != nil {
		return AlarmSettings{}, err
	}
	if a.Check() != nil {
		return DefaultAlarmSettings(), nil
	}
	return a, nil
}

// SetAlarmSettings checks and saves how alarms are handled. Alarms already
// raised keep their priority.
func (s *Store) SetAlarmSettings(ctx context.Context, a AlarmSettings) (AlarmSettings, error) {
	if err := a.Check(); err != nil {
		return AlarmSettings{}, err
	}
	b, err := json.Marshal(a)
	if err != nil {
		return AlarmSettings{}, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, alarmSettingsKey, string(b))
	return a, err
}
