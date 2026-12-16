package store

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

var hexID = regexp.MustCompile(`^[0-9a-f]{24}$`)

// Sessions from before v0.22, which kept no id or where they came from,
// stay signed in after the upgrade and each get an id of their own. So
// do sessions an older server starts after a downgrade, which leave the
// id empty: they don't clash with each other.
func TestSessionsFromBeforeGetAnID(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.AddUser(ctx, "sam", "correct horse battery", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	a, _, _, _ := s.NewSession(ctx, u.ID)
	b, _, _, _ := s.NewSession(ctx, u.ID)
	for _, q := range []string{
		`DROP INDEX sessions_public`,
		`ALTER TABLE sessions DROP COLUMN public_id`,
		`ALTER TABLE sessions DROP COLUMN ip`,
		`ALTER TABLE sessions DROP COLUMN client`,
		`ALTER TABLE sessions DROP COLUMN device`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	s.Close()

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, tok := range []string{a, b} {
		_, ses, err := s.UserForSession(ctx, tok)
		if err != nil {
			t.Fatalf("signed out by the upgrade: %v", err)
		}
		if !hexID.MatchString(ses.ID) || ses.Client != "" || ses.Device != "" {
			t.Errorf("session after the upgrade: %+v", ses)
		}
		ids[ses.ID] = true
	}
	if len(ids) != 2 {
		t.Errorf("ids %v, want two different ones", ids)
	}
	// An older server signs two people in: no id, no clash.
	for _, h := range []string{"h1", "h2"} {
		if _, err := s.db.Exec(`INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen) VALUES (?, ?, ?, ?, ?)`,
			h, u.ID, time.Now().Unix(), time.Now().Add(time.Hour).Unix(), time.Now().Unix()); err != nil {
			t.Fatalf("an older server can't sign in: %v", err)
		}
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	list, err := s.SignedInSessions(ctx)
	if err != nil || len(list) != 4 {
		t.Fatalf("list: %+v %v", list, err)
	}
	for _, x := range list {
		if !hexID.MatchString(x.ID) {
			t.Errorf("no id: %+v", x)
		}
		ids[x.ID] = true
	}
	if len(ids) != 4 {
		t.Errorf("ids %v, want four different ones", ids)
	}
}

// The list holds the sessions still signed in, with where each came
// from, and ending them by id, or all but one, ends only those.
func TestSignedInSessionsAndEndingThem(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	amy, _ := s.AddUser(ctx, "amy", "amy's password", RoleOperator)
	bob, _ := s.AddUser(ctx, "Bob", "bob's password", RoleViewer)
	gone, _ := s.AddUser(ctx, "gone", "gone's password", RoleViewer)
	long := strings.Repeat("é", 150)
	app, _, _, err := s.NewSessionFrom(ctx, amy.ID, SessionFrom{IP: "10.0.0.5", Client: " Amax app 0.22; Windows\r\n", Device: "FRONT\x00DESK"})
	if err != nil {
		t.Fatal(err)
	}
	script, _, _, _ := s.NewSessionFrom(ctx, amy.ID, SessionFrom{IP: "10.0.0.6", Client: "API", Device: long})
	bobs, _, _, _ := s.NewSessionFrom(ctx, bob.ID, SessionFrom{Client: "API"})
	idle, _, _, _ := s.NewSession(ctx, bob.ID)
	s.db.Exec(`UPDATE sessions SET last_seen = ?, created_at = ? WHERE token_hash = ?`, time.Now().Add(-SessionIdle-time.Minute).Unix(), time.Now().Add(-48*time.Hour).Unix(), hashToken(idle))
	s.NewSession(ctx, gone.ID)
	off := true
	if _, err := s.UpdateUser(ctx, gone.ID, UserUpdate{Disabled: &off}); err != nil {
		t.Fatal(err)
	}

	list, err := s.SignedInSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Username != "amy" || list[1].Username != "amy" || list[2].Username != "Bob" {
		t.Fatalf("list: %+v", list)
	}
	byHash := map[string]SignedIn{}
	for _, x := range list {
		byHash[x.TokenHash] = x
	}
	x := byHash[TokenHash(app)]
	if x.Client != "Amax app 0.22; Windows" || x.Device != "FRONTDESK" || x.IP != "10.0.0.5" || x.Role != RoleOperator || x.UserID != amy.ID {
		t.Errorf("app session: %+v", x)
	}
	if d := byHash[TokenHash(script)].Device; len([]rune(d)) != MaxSessionText {
		t.Errorf("a long device name is %d runes", len([]rune(d)))
	}
	// Bidi overrides and isolates, zero-width characters, private-use
	// and unassigned runes, and line separators are dropped too, so a
	// name can't show reversed or disguised in the list or audit log.
	sneaky := SessionFrom{Client: "Amax app 0.22; \u202eswodniW\u202c", Device: "PC\u200b\u2066X\u2069\ufeff\u200d\ue000\U000e0001\u2028Y"}.Clean()
	if sneaky.Client != "Amax app 0.22; swodniW" || sneaky.Device != "PCXY" {
		t.Errorf("format characters kept: client=%q device=%q", sneaky.Client, sneaky.Device)
	}
	if kept := (SessionFrom{Device: "Bürokamera 2 · 東京"}).Clean().Device; kept != "Bürokamera 2 · 東京" {
		t.Errorf("a plain name changed: %q", kept)
	}

	// By id: unknown and already-ended ids are skipped.
	ended, err := s.EndSessionsByID(ctx, []string{byHash[TokenHash(script)].ID, "000000000000000000000000"}, false, "")
	if err != nil || len(ended) != 1 || ended[0].Device == "" {
		t.Fatalf("ended %+v %v", ended, err)
	}
	if _, _, err := s.UserForSession(ctx, script); err == nil {
		t.Error("the ended session still works")
	}
	if again, _ := s.EndSessionsByID(ctx, []string{ended[0].ID}, false, ""); len(again) != 0 {
		t.Errorf("ended again: %+v", again)
	}
	// All but one.
	ended, err = s.EndSessionsByID(ctx, nil, true, x.ID)
	if err != nil || len(ended) != 1 || ended[0].TokenHash != TokenHash(bobs) {
		t.Fatalf("all but amy's app: %+v %v", ended, err)
	}
	if _, _, err := s.UserForSession(ctx, app); err != nil {
		t.Errorf("the kept session ended: %v", err)
	}
	if list, _ := s.SignedInSessions(ctx); len(list) != 1 {
		t.Errorf("left: %+v", list)
	}
}
