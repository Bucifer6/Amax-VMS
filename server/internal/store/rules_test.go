package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRuleValidate(t *testing.T) {
	good := func() Rule {
		return Rule{Name: " Night person ", Enabled: true, Cooldown: 60,
			When:    RuleTrigger{Event: RuleAlarmStarts, Kinds: []string{"Person", "person"}, Groups: []string{" Site A "}},
			Actions: []RuleAction{{Type: ActionEmail, To: []string{"Guard <guard@example.com>"}}, {Type: ActionHTTP, URL: "http://10.0.0.9/siren", Note: "dropped"}}}
	}
	r := good()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if r.Name != "Night person" || len(r.When.Kinds) != 1 || r.When.Groups[0] != "Site A" || r.Actions[0].To[0] != "guard@example.com" ||
		r.Actions[1].Method != "POST" || r.Actions[1].Note != "" {
		t.Errorf("cleaned rule = %+v", r)
	}
	for name, change := range map[string]func(*Rule){
		"no name":      func(r *Rule) { r.Name = " " },
		"bad event":    func(r *Rule) { r.When.Event = "x" },
		"no actions":   func(r *Rule) { r.Actions = nil },
		"bad email":    func(r *Rule) { r.Actions[0].To = []string{"nope"} },
		"bad url":      func(r *Rule) { r.Actions[1].URL = "file:///etc/passwd" },
		"bad method":   func(r *Rule) { r.Actions[1].Method = "PATCH" },
		"no preset":    func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionPTZPreset} },
		"bad time":     func(r *Rule) { r.When.Schedule = &RuleSchedule{From: "25:00", To: "06:00"} },
		"bad day":      func(r *Rule) { r.When.Schedule = &RuleSchedule{From: "18:00", To: "06:00", Days: []int{7}} },
		"bad cooldown": func(r *Rule) { r.Cooldown = -1 },
		"bad action":   func(r *Rule) { r.Actions[0].Type = "explode" },
		"no output":    func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionRelay} },
		"long output":  func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionRelay, Relay: "1", Seconds: MaxRelaySeconds + 1} },
		"bad chat":     func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionChat, Chat: "irc", URL: "https://x.example"} },
		"http chat":    func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionChat, Chat: "slack", URL: "http://x.example"} },
		"long popup":   func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionPopup, Note: strings.Repeat("x", 201)} },
		"long pop-up message": func(r *Rule) {
			r.Actions[0] = RuleAction{Type: ActionAlarm, Popup: true, Message: strings.Repeat("x", MaxPopupMessage+1)}
		},
		"alarm priority 5":  func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionAlarm, Priority: 5} },
		"alarm priority -1": func(r *Rule) { r.Actions[0] = RuleAction{Type: ActionAlarm, Priority: -1} },
		"no cond point": func(r *Rule) {
			r.When.Conditions = []RuleCondition{{Type: "point", State: PointActive}}
		},
		"bad cond state": func(r *Rule) {
			r.When.Conditions = []RuleCondition{{Type: "point", PointID: 1, State: "on"}}
		},
	} {
		r := good()
		change(&r)
		if err := r.Validate(); !errors.Is(err, ErrBadRule) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNewRuleParts(t *testing.T) {
	r := Rule{Name: "Fire", Enabled: true,
		When: RuleTrigger{Event: RulePointActive, Kinds: []string{"smoke"}, Points: []int64{3, 2, 3},
			Conditions: []RuleCondition{{Type: "point", PointID: 9, State: PointActive}}},
		Actions: []RuleAction{
			{Type: ActionAlarm, Note: " Evacuate ", URL: "dropped", Popup: true, Message: " Leave now ", Priority: PriorityCritical},
			{Type: ActionPopup, CameraID: 4, Popup: true, Message: "dropped", Priority: PriorityLow},
			{Type: ActionChat, Chat: "teams", URL: " https://example.webhook.office.com/x "},
		}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if a := r.Actions[1]; a.Popup || a.Message != "" || a.Priority != 0 {
		t.Errorf("a camera pop-up kept an alarm's pop-up or priority = %+v", a)
	}
	if r.Actions[0].Priority != PriorityCritical {
		t.Errorf("alarm priority = %d", r.Actions[0].Priority)
	}
	if len(r.When.Points) != 2 || r.Actions[0].Note != "Evacuate" || !r.Actions[0].Popup || r.Actions[0].Message != "Leave now" || r.Actions[0].URL != "" || r.Actions[2].URL != "https://example.webhook.office.com/x" {
		t.Errorf("cleaned = %+v", r)
	}
	if !r.MatchesSubject(RulePointActive, Camera{}, "smoke", 0, 2, time.Now()) || r.MatchesSubject(RulePointActive, Camera{}, "smoke", 0, 5, time.Now()) {
		t.Error("points filter")
	}
	r.When.Cameras = []int64{1}
	if r.MatchesSubject(RulePointActive, Camera{}, "smoke", 0, 2, time.Now()) {
		t.Error("a camera rule matched an event with no camera")
	}
}

func TestRelayActionDefaults(t *testing.T) {
	r := Rule{Name: "Gate", When: RuleTrigger{Event: RuleAlarmStarts},
		Actions: []RuleAction{{Type: ActionRelay, Relay: " 1 ", Note: "dropped"}}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if a := r.Actions[0]; a.Relay != "1" || a.Seconds != 5 || a.Note != "" {
		t.Errorf("relay action = %+v", a)
	}
}

func TestRuleSchedule(t *testing.T) {
	at := func(day time.Weekday, hm string) time.Time {
		// 2026-12-06 is a Sunday.
		t, _ := time.Parse("2006-01-02 15:04", "2026-12-06 "+hm)
		return t.AddDate(0, 0, int(day))
	}
	night := &RuleSchedule{Days: []int{1, 2, 3, 4, 5}, From: "18:00", To: "06:00"} // weeknights
	for _, c := range []struct {
		t    time.Time
		want bool
	}{
		{at(time.Monday, "18:00"), true},
		{at(time.Monday, "17:59"), false},
		{at(time.Tuesday, "05:59"), true}, // Monday night
		{at(time.Tuesday, "06:00"), false},
		{at(time.Saturday, "02:00"), true}, // Friday night
		{at(time.Saturday, "20:00"), false},
		{at(time.Monday, "03:00"), false}, // Sunday night
	} {
		if got := night.Contains(c.t); got != c.want {
			t.Errorf("%s: %v", c.t.Format("Mon 15:04"), got)
		}
	}
	day := &RuleSchedule{From: "08:00", To: "17:00"}
	if !day.Contains(at(time.Sunday, "12:00")) || day.Contains(at(time.Sunday, "17:00")) {
		t.Error("day window")
	}
	allDay := &RuleSchedule{Days: []int{0, 6}, From: "00:00", To: "00:00"}
	if !allDay.Contains(at(time.Saturday, "23:59")) || allDay.Contains(at(time.Friday, "12:00")) {
		t.Error("weekend window")
	}
}

func TestRuleMatches(t *testing.T) {
	r := Rule{When: RuleTrigger{Event: RuleAlarmStarts, Kinds: []string{"person"}, Groups: []string{"Site A"}}}
	cam := Camera{ID: 1, Group: "Site A/Gate"}
	now := time.Now()
	if !r.Matches(RuleAlarmStarts, cam, "person", now) {
		t.Error("should match")
	}
	if r.Matches(RuleAlarmStarts, cam, "motion", now) || r.Matches(RuleAlarmEnds, cam, "person", now) ||
		r.Matches(RuleAlarmStarts, Camera{ID: 2, Group: "Site B"}, "person", now) {
		t.Error("should not match")
	}
}

func TestRulesAndMailStore(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	r := Rule{Name: "B", Enabled: true, When: RuleTrigger{Event: RuleCameraOffline}, Actions: []RuleAction{{Type: ActionBookmark}}}
	if err := s.SaveRule(ctx, &r); err != nil {
		t.Fatal(err)
	}
	a := Rule{Name: "a", When: RuleTrigger{Event: RuleCameraOnline}, Actions: []RuleAction{{Type: ActionBookmark, Note: "back"}}}
	s.SaveRule(ctx, &a)
	list, _ := s.Rules(ctx)
	if len(list) != 2 || list[0].Name != "a" || list[1].Enabled != true || list[1].When.Event != RuleCameraOffline {
		t.Errorf("rules = %+v", list)
	}
	r.Enabled = false
	if err := s.SaveRule(ctx, &r); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Rule(ctx, r.ID); got.Enabled {
		t.Error("update not saved")
	}
	if err := s.DeleteRule(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRule(ctx, r.ID); err != ErrNotFound {
		t.Errorf("delete twice: %v", err)
	}
	missing := Rule{ID: 99, Name: "x", When: RuleTrigger{Event: RuleCameraOnline}, Actions: []RuleAction{{Type: ActionBookmark}}}
	if err := s.SaveRule(ctx, &missing); err != ErrNotFound {
		t.Errorf("update missing: %v", err)
	}

	m, _ := s.Mail(ctx)
	if m.Configured() || m.Port != 587 {
		t.Errorf("default mail = %+v", m)
	}
	if _, err := s.SetMail(ctx, MailSettings{Host: "smtp.example.com", Port: 587, Security: "starttls", Username: "u", Password: "pw", From: "vms@example.com"}, false); err != nil {
		t.Fatal(err)
	}
	var raw string
	s.db.QueryRow(`SELECT value FROM settings WHERE key = 'mail'`).Scan(&raw)
	if raw == "" || contains(raw, `"pw"`) {
		t.Errorf("password stored in the clear: %s", raw)
	}
	// An empty password keeps the old one, for the same server.
	m, _ = s.SetMail(ctx, MailSettings{Host: "SMTP.example.com", Port: 587, Security: "starttls", Username: "u", From: "VMS <vms@example.com>"}, false)
	if got, _ := s.Mail(ctx); got.Password != "pw" || !got.PasswordSet || got.From != `"VMS" <vms@example.com>` {
		t.Errorf("kept password: %+v", got)
	}
	if !m.PasswordSet {
		t.Error("PasswordSet")
	}
	// Another port and security is another server: it needs the
	// password again (SEC-4).
	if _, err := s.SetMail(ctx, MailSettings{Host: "smtp.example.com", Port: 465, Security: "tls", Username: "u", From: "vms@example.com"}, false); err != ErrMailPasswordAgain {
		t.Errorf("new port without the password: %v", err)
	}
	if _, err := s.SetMail(ctx, MailSettings{Host: "smtp.example.com", Port: 465, Security: "tls", Username: "u", Password: "pw", From: "vms@example.com"}, false); err != nil {
		t.Errorf("new port with the password: %v", err)
	}
	if _, err := s.SetMail(ctx, MailSettings{Host: "smtp.example.com", Port: 0, Security: "tls", From: "a@b.c"}, false); err != ErrBadMail {
		t.Errorf("bad port: %v", err)
	}
	s.SetMail(ctx, MailSettings{Host: "smtp.example.com", Port: 25, Security: "none", From: "a@b.c"}, true)
	if got, _ := s.Mail(ctx); got.PasswordSet {
		t.Error("password should be cleared")
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// TestBrokenRuleDoesNotStopOthers checks that a rule whose saved settings
// cannot be read is listed as broken, and the others still load.
func TestBrokenRuleDoesNotStopOthers(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	for _, name := range []string{"A", "B"} {
		r := Rule{Name: name, Enabled: true, When: RuleTrigger{Event: RuleAlarmStarts}, Actions: []RuleAction{{Type: ActionBookmark}}}
		if err := s.SaveRule(ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE rules SET body = '{"when": 5' WHERE name = 'A'`); err != nil {
		t.Fatal(err)
	}
	list, err := s.Rules(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("rules %+v %v", list, err)
	}
	if list[0].Broken == "" || list[0].When.Event != "" || list[1].Broken != "" || list[1].When.Event != RuleAlarmStarts {
		t.Errorf("rules %+v", list)
	}
	if r, err := s.Rule(ctx, list[0].ID); err != nil || r.Broken == "" {
		t.Errorf("rule %+v %v", r, err)
	}
	// Saved again with new settings, it works.
	fixed := Rule{ID: list[0].ID, Name: "A", Enabled: true, When: RuleTrigger{Event: RuleAlarmEnds}, Actions: []RuleAction{{Type: ActionBookmark}}}
	if err := s.SaveRule(ctx, &fixed); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Rule(ctx, fixed.ID); r.Broken != "" || r.When.Event != RuleAlarmEnds {
		t.Errorf("fixed rule %+v", r)
	}
}
