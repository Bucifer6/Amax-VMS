package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

const (
	launchdLabel = "com.amaxvms.server"
	plistPath    = "/Library/LaunchDaemons/" + launchdLabel + ".plist"
)

// serviceUser is the hidden system account, and group, the server runs
// as. The server reads camera replies, uploads and video from the
// network, so a flaw there must not hand over the whole computer, as it
// would if it ran as root, which services installed by earlier releases
// did. Its name starts with an underscore, as macOS's own daemons' do.
const serviceUser = "_amaxvms"

func defaultServiceDataDir() string { return "/Library/Application Support/Amax VMS" }
func serviceBinDir() string         { return "/usr/local/amaxvms" }
func runningAsService() bool        { return false }
func runService([]string) error     { return errors.New("not a Windows service") }

func logHint(dataDir string) string {
	return "Its log: " + filepath.Join(dataDir, "amaxvms.log")
}

func checkAdmin() error {
	if os.Geteuid() != 0 {
		return errors.New("installing a service needs an administrator: run it with sudo")
	}
	return nil
}

func stopService() error {
	if _, err := os.Stat(plistPath); err != nil {
		return nil
	}
	// Not loaded is fine too.
	_ = exec.Command("launchctl", "bootout", "system/"+launchdLabel).Run()
	return nil
}

func installService(exe, dataDir, recDir string, args []string) error {
	if err := ensureServiceUser(dataDir); err != nil {
		return err
	}
	for _, d := range []string{dataDir, recDir} {
		if d == "" {
			continue
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
		if err := giveTree(d); err != nil {
			return err
		}
	}
	args = append(args, "-log", filepath.Join(dataDir, "amaxvms.log"))
	if err := os.WriteFile(plistPath, []byte(launchdPlist(exe, dataDir, args)), 0o644); err != nil {
		return err
	}
	return runCmd("launchctl", "bootstrap", "system", plistPath)
}

func removeService() error {
	if _, err := os.Stat(plistPath); errors.Is(err, os.ErrNotExist) {
		return errors.New("the service is not installed")
	}
	_ = exec.Command("launchctl", "bootout", "system/"+launchdLabel).Run()
	return os.Remove(plistPath)
}

// ensureServiceUser creates the hidden account and group the server runs
// as, with the data folder as its home, the way macOS's own daemons have
// theirs. It has no password and can't sign in.
func ensureServiceUser(home string) error {
	if exec.Command("dscl", ".", "-read", "/Users/"+serviceUser).Run() == nil {
		return nil
	}
	users, err := exec.Command("dscl", ".", "-list", "/Users", "UniqueID").Output()
	if err != nil {
		return fmt.Errorf("can't list this Mac's accounts: %w", err)
	}
	groups, err := exec.Command("dscl", ".", "-list", "/Groups", "PrimaryGroupID").Output()
	if err != nil {
		return fmt.Errorf("can't list this Mac's groups: %w", err)
	}
	uids, gids := dsclIDs(string(users)), dsclIDs(string(groups))
	id, err := freeSystemID(uids, gids)
	if err != nil {
		return err
	}
	gid, ok := gids[serviceUser]
	if !ok {
		gid = id
		if err := dsclCreate("/Groups/"+serviceUser,
			"PrimaryGroupID", strconv.Itoa(gid),
			"RealName", "Amax VMS server",
			"Password", "*"); err != nil {
			return err
		}
	}
	return dsclCreate("/Users/"+serviceUser,
		"UniqueID", strconv.Itoa(id),
		"PrimaryGroupID", strconv.Itoa(gid),
		"UserShell", "/usr/bin/false",
		"NFSHomeDirectory", home,
		"RealName", "Amax VMS server",
		"Password", "*",
		"IsHidden", "1")
}

// dsclCreate makes a directory record and sets its attributes, given as
// name and value pairs.
func dsclCreate(record string, attrs ...string) error {
	if err := runCmd("dscl", ".", "-create", record); err != nil {
		return err
	}
	for i := 0; i+1 < len(attrs); i += 2 {
		if err := runCmd("dscl", ".", "-create", record, attrs[i], attrs[i+1]); err != nil {
			return err
		}
	}
	return nil
}

// launchdPlist is the launch daemon definition: started at boot, and
// started again if it stops, as the server's own account.
func launchdPlist(exe, dataDir string, args []string) string {
	var b strings.Builder
	for _, a := range append([]string{exe}, args...) {
		fmt.Fprintf(&b, "\t\t<string>%s</string>\n", html.EscapeString(a))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%[1]s</string>
	<key>UserName</key>
	<string>%[4]s</string>
	<key>GroupName</key>
	<string>%[4]s</string>
	<key>ProgramArguments</key>
	<array>
%[2]s	</array>
	<key>WorkingDirectory</key>
	<string>%[3]s</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>SoftResourceLimits</key>
	<dict>
		<key>NumberOfFiles</key>
		<integer>65536</integer>
	</dict>
</dict>
</plist>
`, launchdLabel, b.String(), html.EscapeString(dataDir), serviceUser)
}

// systemService is the launch daemon, for the Admin Tool.
type systemService struct{}

func elevate([]string) (bool, error) { return false, nil }

func (systemService) State() (svcState, error) {
	if _, err := os.Stat(plistPath); err != nil {
		return svcState{Detail: "not installed"}, nil
	}
	out, err := exec.Command("launchctl", "print", "system/"+launchdLabel).Output()
	if err != nil {
		return svcState{Installed: true, Detail: "stopped"}, nil
	}
	running := strings.Contains(string(out), "state = running")
	detail := "starting"
	if running {
		detail = "running"
	}
	return svcState{Installed: true, Running: running, Detail: detail}, nil
}

func (systemService) Control(action string) error {
	loaded := exec.Command("launchctl", "print", "system/"+launchdLabel).Run() == nil
	switch action {
	case "stop":
		if !loaded {
			return nil
		}
		return runCmd("launchctl", "bootout", "system/"+launchdLabel)
	case "start":
		if loaded {
			return runCmd("launchctl", "kickstart", "system/"+launchdLabel)
		}
		return runCmd("launchctl", "bootstrap", "system", plistPath)
	default:
		if loaded {
			return runCmd("launchctl", "kickstart", "-k", "system/"+launchdLabel)
		}
		return runCmd("launchctl", "bootstrap", "system", plistPath)
	}
}

func (systemService) Definition() (string, []string, error) {
	b, err := os.ReadFile(plistPath)
	if err != nil {
		return "", nil, err
	}
	words, err := plistArgs(b)
	if err != nil {
		return "", nil, err
	}
	if len(words) == 0 {
		return "", nil, errors.New("the service file has no program")
	}
	return words[0], words[1:], nil
}

func (systemService) Apply(exe, dataDir, recDir string, args []string) error {
	if err := stopService(); err != nil {
		return err
	}
	return installService(exe, dataDir, recDir, args)
}

func (systemService) Logs(dataDir string, lines int) (string, error) {
	return tailFile(filepath.Join(dataDir, "amaxvms.log"), lines)
}

// Own gives a path the tool wrote, as root, to the account the server
// runs as. A service installed by a release before the server had an
// account of its own still runs as root, which owns the path already, and
// the account may not exist yet: it is made when the service moves to it
// (Save and restart in the Admin Tool, or install, which the installer
// runs on an upgrade).
func (systemService) Own(path string) error {
	b, err := os.ReadFile(plistPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	owner, err := plistString(b, "UserName")
	if err != nil || owner == "" || owner == "root" {
		return err
	}
	if group, _ := plistString(b, "GroupName"); group != "" {
		owner += ":" + group
	}
	return runCmd("chown", "-R", owner, path)
}

// GiveFolder gives a recording disk's folder, and everything in it, to
// the account the service runs as ("amaxvms add-disk", the Admin Tool's
// Give access). A folder that is the account's already is left as it is,
// as on Linux (chownTree): going through every recording of a large disk
// again would hold the tool up for minutes.
func (s systemService) GiveFolder(dir string) error {
	if uid, err := strconv.Atoi(s.Account().UID); err == nil && uid != 0 && ownedBy(dir, uid) {
		return nil
	}
	return s.Own(dir)
}

// Account is the account the service runs as, for the advice on disks
// the tool can't give it.
func (systemService) Account() media.ServiceAccount {
	name := serviceUser
	if b, err := os.ReadFile(plistPath); err == nil {
		if u, _ := plistString(b, "UserName"); u != "" {
			name = u
		}
	}
	return unixAccount(name)
}

// plistString reads the string a launchd plist's top-level key has, or
// "" when it has none.
func plistString(b []byte, key string) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	depth, found := 0, false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "dict" {
				depth--
			}
		case xml.StartElement:
			switch {
			case t.Name.Local == "dict":
				depth++
			case found:
				var v string
				if t.Name.Local != "string" {
					return "", nil
				}
				err := d.DecodeElement(&v, &t)
				return v, err
			case t.Name.Local == "key" && depth == 1:
				var k string
				if err := d.DecodeElement(&k, &t); err != nil {
					return "", err
				}
				found = k == key
			}
		}
	}
}

// grantFolderHint says how to give a folder the server can't write to
// the service's account.
func grantFolderHint(dir string) string {
	return fmt.Sprintf("The server runs as the %[1]s user: make the folder and give it to that user with\n  sudo mkdir -p '%[2]s' && sudo chown %[1]s: '%[2]s'\nthen try again", serviceUser, dir)
}

// plistArgs reads ProgramArguments from a launchd plist.
func plistArgs(b []byte) ([]string, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	var words []string
	lastKey, inArgs, depth := "", false, 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return words, nil
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			if ee, ok := tok.(xml.EndElement); ok && inArgs && ee.Name.Local == "array" {
				depth--
				if depth == 0 {
					return words, nil
				}
			}
			continue
		}
		switch se.Name.Local {
		case "key":
			var k string
			if err := d.DecodeElement(&k, &se); err != nil {
				return nil, err
			}
			lastKey = k
		case "array":
			if lastKey == "ProgramArguments" {
				inArgs = true
				depth++
			}
		case "string":
			var v string
			if err := d.DecodeElement(&v, &se); err != nil {
				return nil, err
			}
			if inArgs {
				words = append(words, v)
			}
		}
	}
}
