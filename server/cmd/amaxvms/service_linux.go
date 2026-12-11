package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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
	if err := ensureUser(dataDir); err != nil {
		return err
	}
	for _, d := range []string{dataDir, recDir} {
		if d == "" {
			continue
		}
		if err := runCmd("chown", "-R", serviceUser+":"+serviceUser, d); err != nil {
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
// account and writes only to its data directory.
func systemdUnit(exe, dataDir string, args []string, recDir ...string) string {
	words := append([]string{exe}, args...)
	for i, w := range words {
		words[i] = systemdQuote(w)
	}
	rw := []string{systemdQuote(dataDir)}
	for _, d := range recDir {
		if d != "" {
			rw = append(rw, systemdQuote(d))
		}
	}
	return fmt.Sprintf(`[Unit]
Description=Amax VMS server
Documentation=https://github.com/Bucifer6/Amax-VMS
Wants=network-online.target
After=network-online.target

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

// systemdQuote quotes a word for a unit file when it needs it.
func systemdQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'\\$%;") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`, `%`, `%%`)
	return `"` + r.Replace(s) + `"`
}
