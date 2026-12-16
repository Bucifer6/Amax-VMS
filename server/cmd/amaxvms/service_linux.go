package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

const unitPath = "/etc/systemd/system/" + serviceName + ".service"

// serviceUser is the system account the service runs as.
const serviceUser = "amaxvms"

func defaultServiceDataDir() string { return "/var/lib/amaxvms" }
func serviceBinDir() string         { return "/opt/amaxvms" }
func runningAsService() bool        { return false }
func runService([]string) error     { return errors.New("not a Windows service") }

func logHint(string) string {
	return "Its log: journalctl -u " + serviceName + " -f"
}

func checkAdmin() error {
	if os.Geteuid() != 0 {
		return errors.New("installing a service needs root: run it with sudo")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("this system has no systemd; start amaxvms serve with your init system instead")
	}
	return nil
}

func stopService() error {
	if _, err := os.Stat(unitPath); err != nil {
		return nil
	}
	// A service that is installed but stopped is fine too.
	_ = exec.Command("systemctl", "stop", serviceName).Run()
	return nil
}

func installService(exe, dataDir, recDir string, args []string) error {
	for _, d := range []string{dataDir, recDir} {
		if d != "" && hasControl(d) {
			return fmt.Errorf("the folder %q has a control character, such as a line break, in its name", d)
		}
	}
	if err := ensureUser(dataDir); err != nil {
		return err
	}
	for _, d := range []string{dataDir, recDir} {
		if d == "" {
			continue
		}
		if err := giveTree(d); err != nil {
			return err
		}
	}
	if err := os.WriteFile(unitPath, []byte(systemdUnit(exe, dataDir, args, recDir)), 0o644); err != nil {
		return err
	}
	if err := runCmd("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := runCmd("systemctl", "enable", serviceName); err != nil {
		return err
	}
	return runCmd("systemctl", "restart", serviceName)
}

func removeService() error {
	if _, err := os.Stat(unitPath); errors.Is(err, os.ErrNotExist) {
		return errors.New("the service is not installed")
	}
	_ = exec.Command("systemctl", "disable", "--now", serviceName).Run()
	if err := os.Remove(unitPath); err != nil {
		return err
	}
	return runCmd("systemctl", "daemon-reload")
}

// ensureUser creates the system account the service runs as.
func ensureUser(home string) error {
	if exec.Command("id", "-u", serviceUser).Run() == nil {
		return nil
	}
	nologin := "/usr/sbin/nologin"
	if _, err := os.Stat(nologin); err != nil {
		nologin = "/bin/false"
	}
	return runCmd("useradd", "--system", "--no-create-home", "--home-dir", home, "--shell", nologin, serviceUser)
}

// systemdUnit is the service definition. The server runs as its own
// account and writes only to its data directory and its recording disks.
//
// A recording disk's entry carries systemd's "-" prefix, so a disk that
// is missing at boot does not stop the service starting: the server
// starts, records nothing onto that disk and says so in System health
// until it is back. For the same reason RequiresMountsFor= is not used.
// After= local-fs.target and remote-fs.target starts it once the disks
// in /etc/fstab are mounted, including network folders.
func systemdUnit(exe, dataDir string, args []string, recDir ...string) string {
	words := append([]string{exe}, args...)
	for i, w := range words {
		words[i] = systemdQuote(w)
	}
	rw := []string{systemdQuote(dataDir)}
	for _, d := range recDir {
		if d != "" {
			rw = append(rw, systemdQuote("-"+d))
		}
	}
	return fmt.Sprintf(`[Unit]
Description=Amax VMS server
Documentation=https://github.com/Bucifer6/Amax-VMS
Wants=network-online.target time-sync.target
After=network-online.target time-sync.target local-fs.target remote-fs.target

[Service]
Type=simple
User=%[1]s
Group=%[1]s
ExecStart=%[2]s
WorkingDirectory=%[3]s
Restart=on-failure
RestartSec=5
LimitNOFILE=65536
# Lets -listen use a port below 1024, such as :443.
AmbientCapabilities=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=full
ReadWritePaths=%[4]s

[Install]
WantedBy=multi-user.target
`, serviceUser, strings.Join(words, " "), strings.ReplaceAll(dataDir, "%", "%%"), strings.Join(rw, " "))
}

// systemdQuote quotes a word for a unit file when it needs it. A control
// character, such as a line break, is written as a C escape (\x0a), which
// systemd reads back, so a word never adds a line of its own to the unit.
func systemdQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'\\$%;") && !hasControl(s) {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '$' || c == '%':
			b.WriteByte(c)
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// systemService is the systemd service, for the Admin Tool.
type systemService struct{}

func elevate([]string) (bool, error) { return false, nil }

func (systemService) State() (svcState, error) {
	if _, err := os.Stat(unitPath); err != nil {
		return svcState{Detail: "not installed"}, nil
	}
	out, _ := exec.Command("systemctl", "is-active", serviceName).Output()
	state := strings.TrimSpace(string(out))
	return svcState{Installed: true, Running: state == "active", Detail: state}, nil
}

func (systemService) Control(action string) error {
	return runCmd("systemctl", action, serviceName)
}

func (systemService) Definition() (string, []string, error) {
	b, err := os.ReadFile(unitPath)
	if err != nil {
		return "", nil, err
	}
	return unitExec(string(b))
}

func (systemService) Apply(exe, dataDir, recDir string, args []string) error {
	return installService(exe, dataDir, recDir, args)
}

func (systemService) Logs(_ string, lines int) (string, error) {
	out, err := exec.Command("journalctl", "-u", serviceName, "-n", strconv.Itoa(lines), "--no-pager", "-o", "short-iso").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("journalctl: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func (systemService) Own(path string) error {
	return runCmd("chown", "-R", serviceUser+":"+serviceUser, path)
}

// GiveFolder gives a recording disk's folder, and everything in it, to
// the service's account ("amaxvms add-disk", the Admin Tool's Give
// access).
func (systemService) GiveFolder(dir string) error { return giveTree(dir) }

// Account is the account the service runs as, for the advice on disks
// the tool can't give it.
func (systemService) Account() media.ServiceAccount { return unixAccount(serviceUser) }

// grantFolderHint says how to give a folder the server can't write to
// the service's account.
func grantFolderHint(dir string) string {
	return fmt.Sprintf("The server runs as the %[1]s user: make the folder and give it to that user with\n  sudo mkdir -p '%[2]s' && sudo chown %[1]s: '%[2]s'\nthen try again", serviceUser, dir)
}

// unitExec reads the program and arguments from a unit's ExecStart.
func unitExec(unit string) (string, []string, error) {
	for _, line := range strings.Split(unit, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=")
		if !ok {
			continue
		}
		words := systemdSplit(rest)
		if len(words) == 0 {
			break
		}
		return words[0], words[1:], nil
	}
	return "", nil, errors.New("the service file has no ExecStart line")
}

// systemdSplit splits a command line written by systemdQuote.
func systemdSplit(s string) []string {
	var words []string
	var cur strings.Builder
	inWord, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quoted && c == '\\' && i+3 < len(s) && s[i+1] == 'x' && isHex(s[i+2]) && isHex(s[i+3]):
			n, _ := strconv.ParseUint(s[i+2:i+4], 16, 8)
			cur.WriteByte(byte(n))
			i += 3
		case quoted && c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case quoted && c == '"':
			quoted = false
		case !quoted && c == '"':
			quoted, inWord = true, true
		case (c == '$' || c == '%') && i+1 < len(s) && s[i+1] == c:
			cur.WriteByte(c)
			i++
			inWord = true
		case !quoted && (c == ' ' || c == '\t'):
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
