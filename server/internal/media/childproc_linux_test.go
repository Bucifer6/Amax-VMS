package media

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// MediaMTX dies with the server, even when the server is killed (kill -9,
// or a crash): left running, it would keep recording and hold its ports,
// so the next server's MediaMTX could not start.
func TestMediaServerDiesWithTheServer(t *testing.T) {
	if os.Getenv("AMAXVMS_TEST_SERVER") == "1" {
		// The server: it starts "MediaMTX" and says its pid.
		cmd := mediaCommand(context.Background(), "sleep", "60")
		if err := cmd.Start(); err != nil {
			fmt.Println("error", err)
			os.Exit(2)
		}
		fmt.Println(cmd.Process.Pid)
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	server := exec.Command(os.Args[0], "-test.run=^TestMediaServerDiesWithTheServer$")
	server.Env = append(os.Environ(), "AMAXVMS_TEST_SERVER=1")
	out, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("server said %q", line)
	}
	if err := server.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = server.Wait()
	// Gone, or a zombie nobody has reaped yet (PID 1 in a container may
	// not reap).
	alive := func() bool {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return false
		}
		f := strings.Fields(string(b)[strings.LastIndexByte(string(b), ')')+1:])
		return len(f) > 0 && f[0] != "Z"
	}
	deadline := time.Now().Add(5 * time.Second)
	for alive() {
		if time.Now().After(deadline) {
			_ = exec.Command("kill", "-9", strconv.Itoa(pid)).Run()
			t.Fatal("MediaMTX still runs after the server was killed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
