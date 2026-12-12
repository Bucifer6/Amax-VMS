package logbuf

import (
	"slices"
	"testing"
)

func TestRingKeepsNewestLines(t *testing.T) {
	r := New(3)
	r.Write([]byte("one\ntwo\nthr"))
	r.Write([]byte("ee\nfour\n"))
	if got := r.Tail(0); !slices.Equal(got, []string{"two", "three", "four"}) {
		t.Fatalf("Tail(0) = %q", got)
	}
	if got := r.Tail(2); !slices.Equal(got, []string{"three", "four"}) {
		t.Fatalf("Tail(2) = %q", got)
	}
	if got := New(5).Tail(10); len(got) != 0 {
		t.Fatalf("empty ring = %q", got)
	}
}
