package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// An export keeps the time it asked for apart from the time its file
// covers, and the gaps in it, so a clip handed on can be checked for what
// it really holds.
func TestExportAskedRangeAndGaps(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	sha := strings.Repeat("cd", 32)
	e := Export{CameraID: 1, CameraName: "Gate", Stream: "hi", SHA256: strings.ToUpper(sha), Bytes: 99, By: "sam", At: t0.Add(time.Hour),
		Start: t0.Add(1500 * time.Millisecond), End: t0.Add(10*time.Minute + 2*time.Second),
		AskedStart: t0, AskedEnd: t0.Add(15 * time.Minute),
		Gaps: []ExportGap{{From: t0.Add(4 * time.Minute), To: t0.Add(4*time.Minute + 5*time.Second)}, {From: t0.Add(10*time.Minute + 2*time.Second), To: t0.Add(15 * time.Minute)}}}
	if err := s.AddExport(ctx, &e); err != nil {
		t.Fatal(err)
	}
	got, err := s.ExportsWithHash(ctx, sha)
	if err != nil || len(got) != 1 {
		t.Fatalf("exports %+v %v", got, err)
	}
	g := got[0]
	if !g.Start.Equal(e.Start) || !g.End.Equal(e.End) || !g.AskedStart.Equal(t0) || !g.AskedEnd.Equal(e.AskedEnd) {
		t.Errorf("times %+v", g)
	}
	if len(g.Gaps) != 2 || !g.Gaps[0].From.Equal(e.Gaps[0].From) || !g.Gaps[0].To.Equal(e.Gaps[0].To) ||
		!g.Gaps[1].From.Equal(e.Gaps[1].From) || !g.Gaps[1].To.Equal(e.Gaps[1].To) {
		t.Errorf("gaps %+v", g.Gaps)
	}
	b, _ := json.Marshal(g)
	for _, want := range []string{`"start":"2026-12-10T09:00:01.5Z"`, `"asked_start":"2026-12-10T09:00:00Z"`, `"asked_end":"2026-12-10T09:15:00Z"`,
		`"gaps":[{"from":"2026-12-10T09:04:00Z","to":"2026-12-10T09:04:05Z"}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("JSON lacks %s: %s", want, b)
		}
	}

	// Without an asked time, the export asked for what it covers; with
	// no gaps, the list is empty, not null.
	plain := Export{CameraID: 1, CameraName: "Gate", Stream: "lo", SHA256: strings.Repeat("ef", 32), By: "sam", At: t0,
		Start: t0, End: t0.Add(time.Minute)}
	if err := s.AddExport(ctx, &plain); err != nil {
		t.Fatal(err)
	}
	got, err = s.ExportsWithHash(ctx, plain.SHA256)
	if err != nil || len(got) != 1 {
		t.Fatalf("exports %+v %v", got, err)
	}
	if g := got[0]; !g.AskedStart.Equal(t0) || !g.AskedEnd.Equal(t0.Add(time.Minute)) || g.Gaps == nil || len(g.Gaps) != 0 {
		t.Errorf("plain export %+v", g)
	}
	var gaps string
	if err := s.db.QueryRow(`SELECT gaps FROM exports WHERE id = ?`, plain.ID).Scan(&gaps); err != nil || gaps != "" {
		t.Errorf("gaps column %q %v", gaps, err)
	}

	// A row from before the columns were kept reads as asking for what it
	// covers.
	if _, err := s.db.Exec(`UPDATE exports SET asked_start_ms = NULL, asked_end_ms = NULL WHERE id = ?`, plain.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.ExportsWithHash(ctx, plain.SHA256)
	if err != nil || len(got) != 1 || !got[0].AskedStart.Equal(t0) || !got[0].AskedEnd.Equal(t0.Add(time.Minute)) {
		t.Errorf("old row %+v %v", got, err)
	}
}
