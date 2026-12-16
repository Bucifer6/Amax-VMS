package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Rule events: what can start a rule.
const (
	RuleAlarmStarts   = "alarm.started"
	RuleAlarmEnds     = "alarm.ended"
	RuleCameraOffline = "camera.offline"
	RuleCameraOnline  = "camera.online"
	// RuleAlarmEscalated is an alarm nobody acknowledged in the time the
	// alarm settings give its priority; Kinds picks alarm kinds.
	RuleAlarmEscalated = "alarm.escalated"
	// RuleDoor is any door event; Kinds picks granted, denied, forced...
	RuleDoor = "door.event"
	// RulePointActive, RulePointFault and RulePointNormal follow points
	// from integrations; Kinds picks point kinds (smoke, pir...).
	RulePointActive = "point.active"
	RulePointFault  = "point.fault"
	RulePointNormal = "point.normal"
	// RuleLoginFailed is a failed sign-in, and RuleDiskFull old
	// recordings deleted early because the disk was full.
	RuleLoginFailed = "security.login_failed"
	RuleDiskFull    = "storage.pruned"
	// RuleObjectClass is a person or vehicle matching a class users
	// taught the footage search, such as "hi-vis vest"; Kinds picks the
	// classes by name. It comes a few seconds after the object leaves
	// the camera's view, once the search model has looked at it.
	RuleObjectClass = "object.class"
	// Device events: a camera added, removed or changed (settings, login
	// or a replacement device), and its main stream starting or
	// stopping recording.
	RuleCameraAdded      = "camera.added"
	RuleCameraRemoved    = "camera.removed"
	RuleCameraChanged    = "camera.changed"
	RuleRecordingStarted = "recording.started"
	RuleRecordingStopped = "recording.stopped"
	// Server events: the server starting and stopping, and an email
	// (from a rule) that could not be sent.
	RuleServerStarted  = "server.started"
	RuleServerStopping = "server.stopping"
	RuleMailFailed     = "mail.failed"
	// RuleUserAction is something a user did, from the audit log; Kinds
	// picks which (see UserActionKinds).
	RuleUserAction = "user.action"
	// RuleButton is an operator pressing the rule's action button in the
	// app. The rule's cameras say which camera tiles show the button; a
	// rule with no cameras is a site-wide button.
	RuleButton = "button.pressed"
	// RuleTime starts the rule at set times (Times) on the schedule's
	// days.
	RuleTime = "time.of_day"
	// RuleData is a record of external data, such as a number plate or a
	// till receipt, sent by another system; Sources limits the HTTP
	// integrations it comes from and Match the text it contains.
	RuleData = "data.received"
	// RuleHealthProblem is a problem the health check found and that
	// lasted a minute, such as a camera offline, the media server
	// stopped or a panel gone quiet; Kinds picks areas (HealthAreas).
	RuleHealthProblem = "health.problem"
	// RuleHealthResolved is such a problem clearing, for all-clear
	// messages; Kinds picks areas as for RuleHealthProblem.
	RuleHealthResolved = "health.resolved"
)

// UserActionKinds are the kinds of user action a rule can pick, for
// RuleUserAction.
var UserActionKinds = []string{"login", "logout", "password", "settings", "camera", "bookmark", "export", "ptz", "output", "door", "alarm"}

// UserActionKind sorts an audit log action into one of UserActionKinds,
// or "" for actions rules don't see (such as reading the log).
func UserActionKind(action string) string {
	switch {
	case action == "login":
		return "login"
	case action == "logout":
		return "logout"
	case action == "password.change":
		return "password"
	case strings.HasPrefix(action, "camera."):
		if action == "camera.update" || action == "camera.picture" || action == "camera.stream" || action == "camera.privacy" {
			return "settings"
		}
		return "camera" // added, removed, replaced, restarted, password
	case strings.HasPrefix(action, "bookmark."):
		return "bookmark"
	case action == "export", action == "export.incomplete":
		return "export"
	case strings.HasPrefix(action, "ptz."):
		return "ptz"
	case action == "relay.set":
		return "output"
	case action == "door.unlock":
		return "door"
	case strings.HasPrefix(action, "alarm."):
		return "alarm"
	case strings.HasPrefix(action, "user."), strings.HasPrefix(action, "rule."), strings.HasPrefix(action, "mail.update"),
		strings.HasPrefix(action, "webhook."), strings.HasPrefix(action, "remote."), strings.HasPrefix(action, "integration."),
		strings.HasPrefix(action, "point."), strings.HasPrefix(action, "map."), strings.HasPrefix(action, "access."),
		action == "door.update", action == "door.delete", strings.HasPrefix(action, "ai.class."),
		strings.HasPrefix(action, "ai.detector."), strings.HasPrefix(action, "email_groups."), strings.HasPrefix(action, "recording_templates."), strings.HasPrefix(action, "settings."):
		return "settings"
	}
	return ""
}

// RuleEvents lists what can start a rule.
var RuleEvents = []string{RuleAlarmStarts, RuleAlarmEnds, RuleAlarmEscalated, RuleCameraOffline, RuleCameraOnline,
	RuleDoor, RulePointActive, RulePointFault, RulePointNormal, RuleLoginFailed, RuleDiskFull, RuleObjectClass,
	RuleCameraAdded, RuleCameraRemoved, RuleCameraChanged, RuleRecordingStarted, RuleRecordingStopped,
	RuleServerStarted, RuleServerStopping, RuleMailFailed, RuleUserAction,
	RuleButton, RuleTime, RuleData, RuleHealthProblem, RuleHealthResolved}

// Rule actions.
const (
	ActionPTZPreset = "ptz_preset"
	ActionBookmark  = "bookmark"
	ActionEmail     = "email"
	ActionHTTP      = "http"
	ActionRelay     = "relay"
	// ActionAlarm raises an alarm for operators to acknowledge, with Note
	// and Priority; with Popup it also brings up a window showing Message.
	ActionAlarm = "alarm"
	// ActionPopup shows a camera (CameraID, 0 for the event's) on every
	// open app, with Note.
	ActionPopup = "popup"
	// ActionChat posts a message to a Teams, Slack or Google Chat
	// incoming webhook (Chat names which, URL is the webhook).
	ActionChat = "chat"
	// ActionSound plays an alert sound on every open app, with Note shown.
	ActionSound = "sound"
	// ActionView opens the saved view named View on every open app that
	// has one by that name.
	ActionView = "view"
	// ActionReboot restarts a camera (CameraID, 0 for the event's).
	ActionReboot = "reboot"
	// ActionPTZHome turns a PTZ camera to its home position.
	ActionPTZHome = "ptz_home"
	// ActionAckAlarm acknowledges the open alarms on a camera (CameraID,
	// 0 for the event's), such as clearing a motion alarm a door opening
	// explains: those of the kinds in Kinds, or else of the alarm's kind
	// that started the rule, or else of any kind. Critical alarms (fire,
	// panic...) are never acknowledged by a rule: they need a person.
	ActionAckAlarm = "ack_alarm"
	// ActionMQTT publishes Body to Topic on the broker of MQTT
	// integration IntegrationID.
	ActionMQTT = "mqtt"
	// ActionRecord makes a camera (CameraID, 0 for the event's) record for
	// Seconds even when its switch or schedule says not to.
	ActionRecord = "record"
	// ActionSetPoint sets point PointID, of an HTTP integration, to State:
	// a virtual input other rules can use as a condition.
	ActionSetPoint = "set_point"
)

// HTTPMethods are the methods the http action can call a URL with.
var HTTPMethods = []string{"GET", "POST", "PUT", "DELETE"}

// MaxRecordSeconds is the longest a record action makes a camera record:
// an hour.
const MaxRecordSeconds = 3600

// Placeholders are what action texts (URL, body, MQTT topic and message)
// can contain; the rules engine fills them in for each event.
var Placeholders = []string{"{rule}", "{event}", "{text}", "{camera}", "{camera_id}", "{kind}", "{time}", "{server}"}

// ChatServices are the chat systems a rule can post to.
var ChatServices = []string{"teams", "slack", "google_chat", "discord"}

// Rule does something when an event happens: for example, "when a person
// is seen on a car park camera at night, turn the PTZ camera to the gate
// and email the guard".
type Rule struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Description says what the rule is for, for other admins.
	Description string       `json:"description,omitempty"`
	Enabled     bool         `json:"enabled"`
	When        RuleTrigger  `json:"when"`
	Actions     []RuleAction `json:"actions"`
	// Cooldown is the least time, in seconds, between two runs of the rule
	// for one camera, so a busy scene doesn't send a flood of emails.
	Cooldown int `json:"cooldown"`
	// Plan is the response plan: steps for the operator, shown with the
	// alarms the rule starts on or raises.
	Plan    []string  `json:"plan,omitempty"`
	Updated time.Time `json:"updated_at"`
	// Broken says why the rule's saved settings could not be read, such
	// as after a hand edit or a downgrade. A broken rule never runs; it
	// works again once saved with new settings.
	Broken string `json:"broken,omitempty"`
}

// Limits on a response plan.
const (
	MaxPlanSteps = 20
	MaxPlanStep  = 300
)

// RuleTrigger says which events start a rule.
type RuleTrigger struct {
	// Event is one of the Rule* event constants.
	Event string `json:"event"`
	// Kinds limits alarm events to these kinds (motion, person, ...);
	// empty means any.
	Kinds []string `json:"kinds"`
	// Cameras and Groups limit the cameras; both empty means any camera.
	Cameras []int64  `json:"cameras"`
	Groups  []string `json:"groups"`
	// Schedule limits the rule to some times; nil means always.
	Schedule *RuleSchedule `json:"schedule"`
	// Doors and Points limit door and point events to these; empty
	// means any.
	Doors  []int64 `json:"doors,omitempty"`
	Points []int64 `json:"points,omitempty"`
	// Conditions must all hold when the event happens, such as "only
	// while the intruder alarm is set" (a point that is active when set).
	Conditions []RuleCondition `json:"conditions,omitempty"`
	// Times, for time.of_day rules, are "HH:MM" in the server's zone; the
	// schedule's days, if any, pick the days.
	Times []string `json:"times,omitempty"`
	// Sources and Match limit data.received rules to these HTTP
	// integrations and to records whose text contains Match (any case).
	Sources []int64 `json:"sources,omitempty"`
	Match   string  `json:"match,omitempty"`
	// SourceNames limits alarm events (started, ended and escalated) to
	// alarms from these sources, such as a camera's own "Day activity"
	// rule: an alarm's source matches one of them whatever its case.
	// Empty means any source. Kept on save when a request leaves it out,
	// so an older app can't clear it.
	SourceNames []string `json:"source_names,omitempty"`
}

// MaxSourceNames is the most source names a rule can pick, and
// MaxSourceName the longest one.
const (
	MaxSourceNames = 50
	MaxSourceName  = 100
)

// IsAlarmRuleEvent says whether a rule event is about an alarm, so its
// kinds and source names count.
func IsAlarmRuleEvent(event string) bool {
	return event == RuleAlarmStarts || event == RuleAlarmEnds || event == RuleAlarmEscalated
}

// RuleCondition is something that must be true for a rule to run.
type RuleCondition struct {
	// Type is "point": PointID must be in State (active, normal, fault).
	Type    string `json:"type"`
	PointID int64  `json:"point_id"`
	State   string `json:"state"`
}

// RuleSchedule is a weekly time window in the server's time zone. When To
// is before From the window runs past midnight, and Days names the day it
// starts on.
type RuleSchedule struct {
	// Days of the week, 0 Sunday to 6 Saturday; empty means every day.
	Days []int `json:"days"`
	// From and To are "HH:MM"; equal means all day.
	From string `json:"from"`
	To   string `json:"to"`
}

// RuleAction is one thing a rule does. Which fields count depends on Type.
type RuleAction struct {
	Type string `json:"type"`
	// CameraID is the PTZ camera to move; 0 means the camera that started
	// the rule.
	CameraID int64 `json:"camera_id,omitempty"`
	// Preset is the PTZ preset token.
	Preset string `json:"preset,omitempty"`
	// Note is the bookmark's note.
	Note string `json:"note,omitempty"`
	// To lists email addresses, and Groups email groups by name.
	To     []string `json:"to,omitempty"`
	Groups []string `json:"groups,omitempty"`
	// View is the saved view to open.
	View string `json:"view,omitempty"`
	// Method (GET or POST) and URL call another system, such as an I/O
	// box or a siren.
	Method string `json:"method,omitempty"`
	URL    string `json:"url,omitempty"`
	// Relay is the camera output to switch on for Seconds (CameraID as
	// for PTZ).
	Relay   string `json:"relay,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
	// Chat is teams, slack, google_chat or discord, with URL the
	// incoming webhook.
	Chat string `json:"chat,omitempty"`
	// Body and Headers go with an http call; Body is also the MQTT
	// message. Both may hold placeholders.
	Body    string            `json:"body,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// IntegrationID and Topic say where an mqtt action publishes.
	IntegrationID int64  `json:"integration_id,omitempty"`
	Topic         string `json:"topic,omitempty"`
	// PointID and State are what set_point sets.
	PointID int64  `json:"point_id,omitempty"`
	State   string `json:"state,omitempty"`
	// Popup makes an alarm action also bring up a window on every open
	// app, showing Message (or, when empty, what happened).
	Popup   bool   `json:"popup,omitempty"`
	Message string `json:"message,omitempty"`
	// Priority is the raised alarm's, 1 (low) to 4 (critical); 0 is the
	// alarm settings' priority for kind rule.
	Priority int `json:"priority,omitempty"`
	// Kinds are the alarm kinds ack_alarm acknowledges.
	Kinds []string `json:"kinds,omitempty"`
}

// MaxPopupMessage is the longest pop-up message an alarm can carry.
const MaxPopupMessage = 500

// MaxRelaySeconds is the longest an output is switched on: 10 minutes.
const MaxRelaySeconds = 600

// ErrBadRule is wrapped by every rule validation error.
var ErrBadRule = errors.New("invalid rule")

func badRule(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRule, fmt.Sprintf(format, a...))
}

// MaxRuleCooldown is a day.
const MaxRuleCooldown = 24 * 60 * 60

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Validate checks a rule and puts its lists in a fixed form.
func (r *Rule) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len([]rune(r.Name)) > 100 {
		return badRule("a rule needs a name of up to 100 characters")
	}
	r.Description = strings.TrimSpace(r.Description)
	if len([]rune(r.Description)) > 500 {
		return badRule("a description is at most 500 characters")
	}
	if !slices.Contains(RuleEvents, r.When.Event) {
		return badRule("unknown event %q", r.When.Event)
	}
	if len(r.When.Doors) > 100 || len(r.When.Points) > 100 || len(r.When.Conditions) > 10 {
		return badRule("too many doors, points or conditions")
	}
	slices.Sort(r.When.Doors)
	r.When.Doors = slices.Compact(r.When.Doors)
	slices.Sort(r.When.Points)
	r.When.Points = slices.Compact(r.When.Points)
	for _, c := range r.When.Conditions {
		if c.Type != "point" || c.PointID <= 0 {
			return badRule("a condition needs a point")
		}
		switch c.State {
		case PointActive, PointNormal, PointFault:
		default:
			return badRule("a condition's state is active, normal or fault")
		}
	}
	plan := r.Plan[:0:0]
	for _, step := range r.Plan {
		step = strings.Join(strings.Fields(step), " ")
		if step == "" {
			continue
		}
		if len([]rune(step)) > MaxPlanStep {
			return badRule("a response plan step is at most %d characters", MaxPlanStep)
		}
		plan = append(plan, step)
	}
	if len(plan) > MaxPlanSteps {
		return badRule("a response plan has at most %d steps", MaxPlanSteps)
	}
	r.Plan = plan
	if len(r.Plan) == 0 {
		r.Plan = nil
	}
	if r.Cooldown < 0 || r.Cooldown > MaxRuleCooldown {
		return badRule("cooldown is 0 to %d seconds", MaxRuleCooldown)
	}
	for i, k := range r.When.Kinds {
		r.When.Kinds[i] = strings.ToLower(strings.TrimSpace(k))
		if r.When.Kinds[i] == "" || len(k) > 50 {
			return badRule("alarm kinds can't be empty")
		}
	}
	slices.Sort(r.When.Kinds)
	r.When.Kinds = slices.Compact(r.When.Kinds)
	if r.When.Event == RuleUserAction {
		for _, k := range r.When.Kinds {
			if !slices.Contains(UserActionKinds, k) {
				return badRule("unknown user action %q", k)
			}
		}
	}
	if r.When.Event == RuleHealthProblem || r.When.Event == RuleHealthResolved {
		for _, k := range r.When.Kinds {
			if !slices.Contains(HealthAreas, k) {
				return badRule("unknown health area %q; use %s", k, strings.Join(HealthAreas, ", "))
			}
		}
	}
	acc := CameraAccess{Cameras: r.When.Cameras, Groups: r.When.Groups}
	if err := acc.clean(); err != nil {
		return badRule("cameras are ids and groups")
	}
	r.When.Cameras, r.When.Groups = acc.Cameras, acc.Groups
	if r.When.Kinds == nil {
		r.When.Kinds = []string{}
	}
	if sc := r.When.Schedule; sc != nil {
		if err := sc.Validate(); err != nil {
			return fmt.Errorf("%w: %s", ErrBadRule, err.Error())
		}
	}
	if err := r.When.validateExtra(); err != nil {
		return err
	}
	if len(r.Actions) == 0 || len(r.Actions) > 10 {
		return badRule("a rule needs 1 to 10 actions")
	}
	for i := range r.Actions {
		if err := r.Actions[i].validate(); err != nil {
			return err
		}
	}
	return nil
}

func (a *RuleAction) validate() error {
	switch a.Type {
	case ActionPTZPreset:
		a.Preset = strings.TrimSpace(a.Preset)
		if a.Preset == "" || len(a.Preset) > 64 || a.CameraID < 0 {
			return badRule("moving a camera needs a preset")
		}
		*a = RuleAction{Type: a.Type, CameraID: a.CameraID, Preset: a.Preset}
	case ActionBookmark:
		a.Note = strings.TrimSpace(a.Note)
		if len([]rune(a.Note)) > MaxBookmarkNote {
			return badRule("a bookmark note is at most %d characters", MaxBookmarkNote)
		}
		*a = RuleAction{Type: a.Type, Note: a.Note}
	case ActionEmail:
		if len(a.To)+len(a.Groups) == 0 || len(a.To) > 20 || len(a.Groups) > 10 {
			return badRule("an email goes to 1 to 20 addresses and up to 10 email groups")
		}
		for i, to := range a.To {
			addr, err := mail.ParseAddress(strings.TrimSpace(to))
			if err != nil {
				return badRule("%q is not an email address", to)
			}
			a.To[i] = addr.Address
		}
		groups := []string{}
		for _, g := range a.Groups {
			g = strings.Join(strings.Fields(g), " ")
			if g == "" || len([]rune(g)) > 60 {
				return badRule("an email group needs a name")
			}
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
		if len(groups) == 0 {
			groups = nil
		}
		*a = RuleAction{Type: a.Type, To: a.To, Groups: groups}
	case ActionSound:
		a.Note = strings.TrimSpace(a.Note)
		if len([]rune(a.Note)) > 200 {
			return badRule("a message is at most 200 characters")
		}
		*a = RuleAction{Type: a.Type, Note: a.Note}
	case ActionView:
		a.View = strings.TrimSpace(a.View)
		if a.View == "" || len([]rune(a.View)) > 100 {
			return badRule("opening a saved view needs the view's name")
		}
		*a = RuleAction{Type: a.Type, View: a.View}
	case ActionReboot, ActionPTZHome:
		if a.CameraID < 0 {
			return badRule("bad camera")
		}
		*a = RuleAction{Type: a.Type, CameraID: a.CameraID}
	case ActionAckAlarm:
		if a.CameraID < 0 {
			return badRule("bad camera")
		}
		if len(a.Kinds) > 20 {
			return badRule("acknowledging alarms takes at most 20 kinds")
		}
		kinds := []string{}
		for _, k := range a.Kinds {
			k = strings.ToLower(strings.TrimSpace(k))
			if k == "" || len(k) > 50 {
				return badRule("alarm kinds can't be empty")
			}
			kinds = append(kinds, k)
		}
		slices.Sort(kinds)
		kinds = slices.Compact(kinds)
		if len(kinds) == 0 {
			kinds = nil
		}
		*a = RuleAction{Type: a.Type, CameraID: a.CameraID, Kinds: kinds}
	case ActionHTTP:
		a.Method = strings.ToUpper(strings.TrimSpace(a.Method))
		if a.Method == "" {
			a.Method = "POST"
		}
		if !slices.Contains(HTTPMethods, a.Method) {
			return badRule("a URL is called with %s", strings.Join(HTTPMethods, ", "))
		}
		// The URL may hold placeholders, so it is checked with them
		// filled in with plain words.
		raw := strings.TrimSpace(a.URL)
		u, err := url.Parse(fillSample(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2000 {
			return badRule("calling a URL needs an http(s) URL")
		}
		// The address itself is fixed: placeholders, which can carry text
		// other systems sent, only go in its path and query.
		authority := raw[strings.Index(raw, "://")+3:]
		if i := strings.IndexAny(authority, "/?#"); i >= 0 {
			authority = authority[:i]
		}
		if strings.Contains(authority, "{") {
			return badRule("placeholders can't be in the URL's host; put them in its path or query")
		}
		if len(a.Body) > 8000 {
			return badRule("a body is at most 8000 characters")
		}
		if a.Method == "GET" {
			a.Body = ""
		}
		headers, err := cleanHeaders(a.Headers)
		if err != nil {
			return err
		}
		*a = RuleAction{Type: a.Type, Method: a.Method, URL: raw, Body: a.Body, Headers: headers}
	case ActionMQTT:
		a.Topic = strings.TrimSpace(a.Topic)
		if a.IntegrationID <= 0 {
			return badRule("publishing to MQTT needs one of the MQTT integrations")
		}
		if a.Topic == "" || len(a.Topic) > 200 || strings.ContainsAny(a.Topic, "+#") {
			return badRule("publishing to MQTT needs a topic, without + or #")
		}
		if len(a.Body) > 8000 {
			return badRule("a message is at most 8000 characters")
		}
		*a = RuleAction{Type: a.Type, IntegrationID: a.IntegrationID, Topic: a.Topic, Body: a.Body}
	case ActionRecord:
		if a.Seconds == 0 {
			a.Seconds = 60
		}
		if a.Seconds < 10 || a.Seconds > MaxRecordSeconds || a.CameraID < 0 {
			return badRule("recording runs for 10 to %d seconds", MaxRecordSeconds)
		}
		*a = RuleAction{Type: a.Type, CameraID: a.CameraID, Seconds: a.Seconds}
	case ActionSetPoint:
		if a.PointID <= 0 {
			return badRule("setting a point needs the point")
		}
		switch a.State {
		case PointActive, PointNormal:
		default:
			return badRule("a point is set to active or normal")
		}
		*a = RuleAction{Type: a.Type, PointID: a.PointID, State: a.State}
	case ActionRelay:
		a.Relay = strings.TrimSpace(a.Relay)
		if a.Seconds == 0 {
			a.Seconds = 5
		}
		if a.Relay == "" || len(a.Relay) > 64 || a.CameraID < 0 {
			return badRule("switching an output needs the output")
		}
		if a.Seconds < 1 || a.Seconds > MaxRelaySeconds {
			return badRule("an output is switched on for 1 to %d seconds", MaxRelaySeconds)
		}
		*a = RuleAction{Type: a.Type, CameraID: a.CameraID, Relay: a.Relay, Seconds: a.Seconds}
	case ActionAlarm, ActionPopup:
		a.Note = strings.TrimSpace(a.Note)
		if len([]rune(a.Note)) > 200 || a.CameraID < 0 {
			return badRule("a message is at most 200 characters")
		}
		a.Message = strings.TrimSpace(a.Message)
		if len([]rune(a.Message)) > MaxPopupMessage {
			return badRule("a pop-up message is at most %d characters", MaxPopupMessage)
		}
		if a.Type != ActionAlarm || !a.Popup {
			a.Popup, a.Message = false, ""
		}
		if a.Priority < PriorityUnknown || a.Priority > PriorityCritical {
			return badRule("an alarm's priority is 1 (low) to 4 (critical), or 0 for the usual")
		}
		if a.Type != ActionAlarm {
			a.Priority = PriorityUnknown
		}
		*a = RuleAction{Type: a.Type, CameraID: a.CameraID, Note: a.Note, Popup: a.Popup, Message: a.Message, Priority: a.Priority}
	case ActionChat:
		if !slices.Contains(ChatServices, a.Chat) {
			return badRule("chat is one of %s", strings.Join(ChatServices, ", "))
		}
		u, err := url.Parse(strings.TrimSpace(a.URL))
		if err != nil || u.Scheme != "https" || u.Host == "" || len(a.URL) > 2000 {
			return badRule("posting to chat needs the webhook's https address")
		}
		a.Note = strings.TrimSpace(a.Note)
		if len([]rune(a.Note)) > 200 {
			return badRule("a message is at most 200 characters")
		}
		*a = RuleAction{Type: a.Type, Chat: a.Chat, URL: u.String(), Note: a.Note}
	default:
		return badRule("unknown action %q", a.Type)
	}
	return nil
}

// Matches reports whether event typ on camera cam (with alarm kind, empty
// for other events) starts the rule at time t. It does not check Enabled
// or conditions. A zero cam is an event with no camera: it fails a rule
// limited to cameras.
func (r *Rule) Matches(typ string, cam Camera, kind string, t time.Time) bool {
	return r.MatchesSubject(typ, cam, kind, 0, 0, t)
}

// MatchesSubject is Matches for door and point events, with the door or
// point they are about.
func (r *Rule) MatchesSubject(typ string, cam Camera, kind string, door, point int64, t time.Time) bool {
	if r.When.Event != typ {
		return false
	}
	if len(r.When.Kinds) > 0 && !slices.Contains(r.When.Kinds, kind) {
		return false
	}
	if len(r.When.Doors) > 0 && !slices.Contains(r.When.Doors, door) {
		return false
	}
	if len(r.When.Points) > 0 && !slices.Contains(r.When.Points, point) {
		return false
	}
	switch typ {
	case RuleTime:
		// Times and days are checked by AtTime; the rule's cameras say
		// which camera the actions use.
		return true
	case RuleButton:
		// The rule's cameras say where the button shows; the app checks
		// the pressed tile is one of them.
		return r.When.Schedule.Contains(t)
	}
	if len(r.When.Cameras)+len(r.When.Groups) > 0 {
		acc := CameraAccess{Cameras: r.When.Cameras, Groups: r.When.Groups}
		if cam.ID == 0 || !acc.Allows(cam) {
			return false
		}
	}
	return r.When.Schedule.Contains(t)
}

// validateExtra checks the fields of button, time and data triggers.
func (w *RuleTrigger) validateExtra() error {
	if w.Event != RuleTime {
		w.Times = nil
	} else {
		if len(w.Times) == 0 || len(w.Times) > 24 {
			return badRule("a timed rule runs at 1 to 24 times a day")
		}
		for _, t := range w.Times {
			if !hhmm.MatchString(t) {
				return badRule("times are HH:MM")
			}
		}
		slices.Sort(w.Times)
		w.Times = slices.Compact(w.Times)
	}
	if err := w.cleanSourceNames(); err != nil {
		return err
	}
	if w.Event != RuleData {
		w.Sources, w.Match = nil, ""
		return nil
	}
	w.Match = strings.TrimSpace(w.Match)
	if len(w.Sources) > 50 || len([]rune(w.Match)) > 200 {
		return badRule("too many sources, or matching text over 200 characters")
	}
	slices.Sort(w.Sources)
	w.Sources = slices.Compact(w.Sources)
	return nil
}

// cleanSourceNames checks an alarm rule's source names: each trimmed,
// with its spaces made single, once whatever its case, in A to Z order.
// Other events have none.
func (w *RuleTrigger) cleanSourceNames() error {
	if !IsAlarmRuleEvent(w.Event) {
		w.SourceNames = nil
		return nil
	}
	if len(w.SourceNames) > MaxSourceNames {
		return badRule("a rule takes at most %d source names", MaxSourceNames)
	}
	names := []string{}
	for _, n := range w.SourceNames {
		n = strings.Join(strings.Fields(n), " ")
		if n == "" || len([]rune(n)) > MaxSourceName {
			return badRule("a source name is 1 to %d characters", MaxSourceName)
		}
		if !slices.ContainsFunc(names, func(o string) bool { return strings.EqualFold(o, n) }) {
			names = append(names, n)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	if len(names) == 0 {
		names = nil
	}
	w.SourceNames = names
	return nil
}

// MatchesSource reports whether an alarm from source starts the rule: it
// does when the rule picks no source names, or when source is one of
// them, whatever its case and spacing.
func (r *Rule) MatchesSource(source string) bool {
	if len(r.When.SourceNames) == 0 {
		return true
	}
	source = strings.Join(strings.Fields(source), " ")
	return slices.ContainsFunc(r.When.SourceNames, func(n string) bool { return strings.EqualFold(n, source) })
}

// AtTime reports whether a time.of_day rule is due at t (to the minute,
// in t's location): one of its times on one of its days.
func (r *Rule) AtTime(t time.Time) bool {
	if r.When.Event != RuleTime {
		return false
	}
	if sc := r.When.Schedule; sc != nil && len(sc.Days) > 0 && !slices.Contains(sc.Days, int(t.Weekday())) {
		return false
	}
	return slices.Contains(r.When.Times, t.Format("15:04"))
}

// MatchesData reports whether a data record from source with text starts
// a data.received rule.
func (r *Rule) MatchesData(source int64, text string) bool {
	if r.When.Event != RuleData {
		return false
	}
	if len(r.When.Sources) > 0 && !slices.Contains(r.When.Sources, source) {
		return false
	}
	return r.When.Match == "" || strings.Contains(strings.ToLower(text), strings.ToLower(r.When.Match))
}

// fillSample puts plain words in place of placeholders, to check a URL.
func fillSample(s string) string {
	for _, p := range Placeholders {
		s = strings.ReplaceAll(s, p, "x")
	}
	return s
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,64}$`)

func cleanHeaders(h map[string]string) (map[string]string, error) {
	if len(h) == 0 {
		return nil, nil
	}
	if len(h) > 20 {
		return nil, badRule("at most 20 headers")
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		k = strings.TrimSpace(k)
		if !headerName.MatchString(k) || len(v) > 2000 || strings.ContainsAny(v, "\r\n") {
			return nil, badRule("header %q is not valid", k)
		}
		switch strings.ToLower(k) {
		case "host", "content-length", "transfer-encoding", "connection":
			return nil, badRule("header %q is set by the server", k)
		}
		out[k] = v
	}
	return out, nil
}

// ErrBadSchedule is returned for a schedule with bad times or days.
var ErrBadSchedule = errors.New("a schedule has times as HH:MM and days from 0 (Sunday) to 6")

// Validate checks the schedule and sorts its days.
func (sc *RuleSchedule) Validate() error {
	if !hhmm.MatchString(sc.From) || !hhmm.MatchString(sc.To) {
		return ErrBadSchedule
	}
	for _, d := range sc.Days {
		if d < 0 || d > 6 {
			return ErrBadSchedule
		}
	}
	slices.Sort(sc.Days)
	sc.Days = slices.Compact(sc.Days)
	if sc.Days == nil {
		sc.Days = []int{}
	}
	return nil
}

func minutes(hm string) int {
	var h, m int
	fmt.Sscanf(hm, "%d:%d", &h, &m)
	return h*60 + m
}

// Contains reports whether t (in its own location) is inside the window;
// a nil schedule contains every time.
func (sc *RuleSchedule) Contains(t time.Time) bool {
	if sc == nil {
		return true
	}
	from, to := minutes(sc.From), minutes(sc.To)
	now := t.Hour()*60 + t.Minute()
	day := int(t.Weekday())
	onDay := func(d int) bool { return len(sc.Days) == 0 || slices.Contains(sc.Days, d) }
	switch {
	case from == to:
		return onDay(day)
	case from < to:
		return onDay(day) && now >= from && now < to
	default: // past midnight
		if now >= from {
			return onDay(day)
		}
		return now < to && onDay((day+6)%7)
	}
}

const rulesSchema = `
CREATE TABLE IF NOT EXISTS rules (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL,
	enabled    INTEGER NOT NULL DEFAULT 1,
	body       TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

type ruleBody struct {
	Description string       `json:"description,omitempty"`
	When        RuleTrigger  `json:"when"`
	Actions     []RuleAction `json:"actions"`
	Cooldown    int          `json:"cooldown"`
	Plan        []string     `json:"plan,omitempty"`
}

// Rules lists every rule, by name.
func (s *Store) Rules(ctx context.Context) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, enabled, body, updated_at FROM rules ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Rule returns one rule.
func (s *Store) Rule(ctx context.Context, id int64) (Rule, error) {
	r, err := scanRule(s.db.QueryRowContext(ctx, `SELECT id, name, enabled, body, updated_at FROM rules WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Rule{}, ErrNotFound
	}
	return r, err
}

func scanRule(row scanner) (Rule, error) {
	var r Rule
	var body string
	var enabled, updated int64
	if err := row.Scan(&r.ID, &r.Name, &enabled, &body, &updated); err != nil {
		return Rule{}, err
	}
	r.Updated = time.UnixMilli(updated).UTC()
	var b ruleBody
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		// One unreadable rule must not stop the others, so it is listed
		// as broken rather than failing the list.
		r.Enabled, r.Actions = enabled != 0, []RuleAction{}
		r.Broken = "the rule's saved settings cannot be read; set it up again and save it"
		return r, nil
	}
	r.Enabled, r.When, r.Actions, r.Cooldown, r.Plan = enabled != 0, b.When, b.Actions, b.Cooldown, b.Plan
	r.Description = b.Description
	return r, nil
}

// SaveRule adds a rule (ID 0) or replaces one, after validating it.
func (s *Store) SaveRule(ctx context.Context, r *Rule) error {
	if err := r.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(ruleBody{Description: r.Description, When: r.When, Actions: r.Actions, Cooldown: r.Cooldown, Plan: r.Plan})
	if err != nil {
		return err
	}
	r.Updated = time.Now().UTC().Truncate(time.Millisecond)
	if r.ID == 0 {
		res, err := s.db.ExecContext(ctx, `INSERT INTO rules (name, enabled, body, updated_at) VALUES (?, ?, ?, ?)`,
			r.Name, boolInt(r.Enabled), string(body), r.Updated.UnixMilli())
		if err != nil {
			return err
		}
		r.ID, err = res.LastInsertId()
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE rules SET name = ?, enabled = ?, body = ?, updated_at = ? WHERE id = ?`,
		r.Name, boolInt(r.Enabled), string(body), r.Updated.UnixMilli(), r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteRule removes a rule.
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
