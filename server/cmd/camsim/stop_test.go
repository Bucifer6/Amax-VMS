//go:build linux

package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain runs the stop test's child: camsim's MediaMTX start and stop,
// with a fake MediaMTX, until a stop signal comes.
func TestMain(m *testing.M) {
	if bin := os.Getenv("CAMSIM_STOP_CHILD"); bin != "" {
		ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
		defer stop()
		video, err := startVideo(ctx, os.Getenv("CAMSIM_STOP_DIR"), bin, 1, 1, tlsCert{}, 320, 240, 5)
		if err != nil {
			os.Exit(3)
		}
		os.Stdout.WriteString("ready\n")
		<-ctx.Done()
		stopVideo(stop, video)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A camsim stopped with kill (SIGTERM) stops its MediaMTX too: before,
// MediaMTX was left running, still streaming, so a camera stayed online
// in an offline test and the next camsim could not take the RTSP port.
func TestStopStopsMediaMTX(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "mediamtx.pid")
	fake := filepath.Join(dir, "mediamtx")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho $$ > "+pidFile+"\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "CAMSIM_STOP_CHILD="+fake, "CAMSIM_STOP_DIR="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		t.Fatalf("child: %q", line)
	}
	var pid int
	for start := time.Now(); pid == 0; time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		if time.Since(start) > 5*time.Second {
			t.Fatal("the fake MediaMTX did not start")
		}
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	for start := time.Now(); running(pid); time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatalf("MediaMTX (pid %d) still runs after camsim stopped", pid)
		}
	}
}

// running reports whether process pid runs (a zombie does not).
func running(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	return i < 0 || i+2 >= len(s) || s[i+2] != 'Z'
}
