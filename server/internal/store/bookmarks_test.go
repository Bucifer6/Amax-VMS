package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBookmarks(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	end := t0.Add(time.Minute)
	for i, b := range []Bookmark{
		{CameraID: 1, Start: t0, Note: "Van at the gate", By: "op"},
		{CameraID: 1, Start: t0.Add(time.Hour), End: &end, Note: "bad", By: "op"},
		{CameraID: 2, Start: t0.Add(2 * time.Hour), Note: "Person climbs 100% fence", By: "john"},
	} {
		err := st.AddBookmark(ctx, &b)
		if (i == 1) != errors.Is(err, ErrBadBookmark) {
			t.Fatalf("%d: err = %v", i, err)
		}
	}
	if err := st.AddBookmark(ctx, &Bookmark{CameraID: 1, Start: t0, Note: "  "}); !errors.Is(err, ErrBadBookmark) {
		t.Errorf("blank note: %v", err)
	}
	all, _ := st.Bookmarks(ctx, BookmarkFilter{})
	if len(all) != 2 || all[0].CameraID != 2 {
		t.Fatalf("all = %+v", all)
	}
	got, _ := st.Bookmarks(ctx, BookmarkFilter{Text: "VAN"})
	if len(got) != 1 || got[0].Note != "Van at the gate" || !got[0].Start.Equal(t0) {
		t.Errorf("search = %+v", got)
	}
	// % in the search is literal, not a wildcard.
	if got, _ := st.Bookmarks(ctx, BookmarkFilter{Text: "100%"}); len(got) != 1 {
		t.Errorf("literal %%: %+v", got)
	}
	if got, _ := st.Bookmarks(ctx, BookmarkFilter{Text: "%"}); len(got) != 1 {
		t.Errorf("only %%: %+v", got)
	}
	got, _ = st.Bookmarks(ctx, BookmarkFilter{CameraID: 1, After: t0.Add(-time.Hour), Before: t0.Add(time.Hour)})
	if len(got) != 1 {
		t.Errorf("range = %+v", got)
	}
	if err := st.DeleteBookmark(ctx, got[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Bookmark(ctx, got[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

func TestBookmarkedRanges(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	end := at.Add(5 * time.Minute)
	st.AddBookmark(ctx, &Bookmark{CameraID: 1, Start: at, Note: "moment"})
	st.AddBookmark(ctx, &Bookmark{CameraID: 1, Start: at, End: &end, Note: "stretch"})
	st.AddBookmark(ctx, &Bookmark{CameraID: 2, Start: at, Note: "other"})
	r, err := st.BookmarkedRanges(ctx)
	if err != nil || len(r[1]) != 2 || len(r[2]) != 1 {
		t.Fatalf("%v %v", r, err)
	}
	for _, x := range r[1] {
		if !x[0].Equal(at.Add(-time.Minute)) {
			t.Errorf("start %v", x[0])
		}
	}
	if !r[1][1][1].Equal(end.Add(time.Minute)) && !r[1][0][1].Equal(end.Add(time.Minute)) {
		t.Errorf("no range ends after the stretch: %v", r[1])
	}
}
