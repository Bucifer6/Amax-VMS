package main

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestTrayIconIsAnICO(t *testing.T) {
	ico := trayIcon(dotRunning)
	if len(ico) != 6+16+40+32*32*4+4*32 {
		t.Fatalf("size %d", len(ico))
	}
	if binary.LittleEndian.Uint16(ico[2:]) != 1 || binary.LittleEndian.Uint16(ico[4:]) != 1 || ico[6] != 32 {
		t.Fatalf("header % x", ico[:22])
	}
	if binary.LittleEndian.Uint32(ico[18:]) != 22 || binary.LittleEndian.Uint32(ico[22:]) != 40 {
		t.Fatal("bad offsets")
	}
}

func TestAdminToolQuitsWhenItsWindowCloses(t *testing.T) {
	start := time.Now()
	tool := &adminTool{}
	if tool.closed(start, start.Add(time.Minute)) {
		t.Fatal("quit before the page opened")
	}
	if !tool.closed(start, start.Add(adminFirstVisit+time.Second)) {
		t.Fatal("waits for ever for a page that never opens")
	}
	tool.seen.Store(start.UnixMilli())
	if tool.closed(start, start.Add(time.Minute)) {
		t.Fatal("quit while the page is open")
	}
	// Goodbye, then a reload within moments: keeps going.
	tool.bye.Store(start.Add(time.Second).UnixMilli())
	tool.seen.Store(start.Add(2 * time.Second).UnixMilli())
	if tool.closed(start, start.Add(20*time.Second)) {
		t.Fatal("quit on a reload")
	}
	// Goodbye with nothing after it: quits.
	tool.bye.Store(start.Add(30 * time.Second).UnixMilli())
	if !tool.closed(start, start.Add(40*time.Second)) {
		t.Fatal("did not quit when the window closed")
	}
	tool.bye.Store(0)
	if !tool.closed(start, start.Add(2*time.Second+adminSilence+time.Second)) {
		t.Fatal("did not quit when the page went quiet")
	}
}
