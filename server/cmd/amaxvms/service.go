package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/config"
	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/ort"
)

// serviceName is the service's name in systemd, launchd and Windows.
const serviceName = "amaxvms"

// maxLogSize is how large the log file grows before it is started again,
// keeping the previous one as .old.
const maxLogSize = 50 << 20

// install copies the server and MediaMTX to the system location, writes
// the service definition and starts it. Running it again updates them,
// keeping the service's settings but for the flags given.
func install(args []string) error {
	fs, data, listen, retention, minFreeGB, recordings, allowLocal := installFlags()
	fs.Parse(args)
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if err := checkAdmin(); err != nil {
		return err
	}
	// The settings of a service installed before.
	var prev []string
	if _, a, err := (systemService{}).Definition(); err == nil && len(a) > 0 && a[0] == "serve" {
		prev = a
		if !given(fs, "data") {
			*data = parseServiceArgs("", a).DataDir
		}
	}
	dataDir, err := filepath.Abs(*data)
	if err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	// A running service holds its binaries; stop it before replacing them.
	if err := stopService(); err != nil {
		return err
	}
	binDir := serviceBinDir()
	installed, err := copyBinaries(filepath.Dir(exe), binDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return err
	}
	_, statErr := os.Stat(filepath.Join(dataDir, "amaxvms.db"))
	hadDB := statErr == nil
	recDir := ""
	if *recordings != "" {
		if recDir, err = filepath.Abs(*recordings); err != nil {
			return err
		}
		if err := media.MarkRecordingsDir(recDir); err != nil {
			return err
		}
	}
	var serveArgs []string
	if prev == nil {
		serveArgs = serviceArgs(dataDir, *listen, *retention, *minFreeGB)
		if recDir != "" {
			serveArgs = append(serveArgs, "-recordings", recDir)
		}
		if *allowLocal {
			// Written with its value, as the Admin Tool reads every flag
			// the service is given as taking one.
			serveArgs = append(serveArgs, "-allow-local-calls=true")
		}
	} else {
		serveArgs = reinstallArgs(fs, prev, dataDir, recDir)
	}
	c := parseServiceArgs(installed, serveArgs)
	giveRec := c.RecordingsDir
	if c.RecordingsDir == "" && !given(fs, "recordings") {
		// The folder picked at first-run setup. The service's account may
		// have written that choice, so it is given the folder only when
		// root wrote it (see chosenRecordings).
		c.RecordingsDir, giveRec = chosenRecordings(dataDir, os.Stderr)
	}
	if err := installService(installed, dataDir, giveRec, serveArgs); err != nil {
		return err
	}
	fmt.Printf("Amax VMS is installed as a service and running.\n")
	fmt.Printf("  Program: %s\n", binDir)
	fmt.Printf("  Data:    %s\n", dataDir)
	if c.RecordingsDir != "" {
		fmt.Printf("  Video:   %s\n", c.RecordingsDir)
	}
	fmt.Printf("  Address: https://<this computer>%s\n", listenPort(c.Listen))
	printSetupCode(dataDir, hadDB, 15*time.Second)
	if hint := logHint(dataDir); hint != "" {
		fmt.Println(hint)
	}
	return nil
}

// printSetupCode waits for a new server to write its setup code and
// prints how to set it up. A server that is already set up has none, so
// when there was a database before the install, only a code already
// there is shown.
func printSetupCode(dataDir string, hadDB bool, wait time.Duration) {
	for end := time.Now().Add(wait); ; time.Sleep(500 * time.Millisecond) {
		if code := config.ReadSetupCode(dataDir); code != "" {
			fmt.Printf("\nNot set up yet. Open the Amax VMS app on this computer to set the server up;\n"+
				"on another computer the app asks for this setup code: %s\n", code)
			return
		}
		if hadDB {
			return
		}
		if time.Now().After(end) {
			fmt.Printf("\nOnce the server has started, \"amaxvms setup-code\" shows the code for setting it up from another computer.\n")
			return
		}
	}
}

// setupCode prints the first-run setup code of the installed server.
func setupCode(args []string) error {
	fs := flag.NewFlagSet("setup-code", flag.ExitOnError)
	data := fs.String("data", defaultServiceDataDir(), "data directory")
	fs.Parse(args)
	code := config.ReadSetupCode(*data)
	if code == "" {
		if _, err := os.Stat(filepath.Join(*data, "amaxvms.db")); errors.Is(err, os.ErrPermission) {
			return errors.New("permission denied: run it as an administrator (sudo amaxvms setup-code)")
		}
		fmt.Println("There is no setup code: the server is already set up (sign in with your account), or it has not started yet.")
		return nil
	}
	fmt.Printf("Setup code: %s\nThe Amax VMS app asks for it when it sets the server up from another computer.\n", code)
	return nil
}

// uninstall stops and removes the service. The data directory, with its
// recordings, stays.
func uninstall() error {
	if err := checkAdmin(); err != nil {
		return err
	}
	if err := removeService(); err != nil {
		return err
	}
	fmt.Printf("The Amax VMS service is removed. Its data is kept; delete it yourself if it is no longer needed.\n")
	fmt.Printf("The program files in %s can be deleted.\n", serviceBinDir())
	return nil
}

// installFlags are install's flags. Given again, each replaces the
// service's setting; the defaults are for a new service.
func installFlags() (fs *flag.FlagSet, data, listen *string, retention *int, minFreeGB *float64, recordings *string, allowLocal *bool) {
	fs = flag.NewFlagSet("install", flag.ExitOnError)
	data = fs.String("data", defaultServiceDataDir(), "data directory: database, certificate and recordings")
	listen = fs.String("listen", ":7443", "HTTPS listen address")
	retention = fs.Int("retention-days", 30, "days to keep recordings")
	minFreeGB = fs.Float64("min-free-gb", 0, "free space to keep on the recordings disk (0: automatic)")
	recordings = fs.String("recordings", "", "folder for recordings on a disk of their own, such as D:\\AmaxRecordings (default: in the data directory)")
	allowLocal = fs.Bool("allow-local-calls", false, "let webhooks, rule actions, door unlock addresses and access systems call this computer itself (127.0.0.1)")
	return
}

// isLocalSystem reports whether a Windows service account is LocalSystem,
// which services installed by earlier releases ran as (no account named
// is LocalSystem too). Other accounts are an administrator's choice.
func isLocalSystem(account string) bool {
	switch strings.ToLower(account) {
	case "", "localsystem", `.\localsystem`, `nt authority\system`:
		return true
	}
	return false
}

// serviceAccountFor returns the account the Windows service is to run
// as when it is installed or started, cur being the one it has and own
// its own. A service on LocalSystem, as a new one and those installed by
// earlier releases are, moves to own once give has given that account
// dirs, its folders. If that fails it stays on LocalSystem, which can use
// them already, and warn says why, so an upgrade still starts the server.
// A service on its own account is given only the folders it didn't have
// (had), and fails if one can't be given. An account an administrator
// chose keeps the rights it has to the folders it had, and is given its
// new folders with own; give's account is the one given them besides
// own ("" for none).
func serviceAccountFor(cur, own string, had, dirs []string, give func(account string, dirs ...string) error, warn io.Writer) (string, error) {
	switch {
	case isLocalSystem(cur):
		if err := give("", dirs...); err != nil {
			fmt.Fprintf(warn, "The service runs as LocalSystem for now: its folders could not be given to %s: %v\n", own, err)
			return cur, nil
		}
		return own, nil
	case strings.EqualFold(cur, own):
		return cur, give("", newFolders(had, dirs...)...)
	}
	// Its rights may come from elsewhere, such as a NAS share that takes
	// no Windows permissions, so a folder that can't be given doesn't
	// stop the server.
	if add := newFolders(had, dirs...); len(add) > 0 {
		if err := give(cur, add...); err != nil {
			fmt.Fprintf(warn, "The service runs as %s: its new folders could not be given to it: %v\n", cur, err)
			for _, d := range add {
				fmt.Fprintf(warn, "If it can't use one, give it with\n  icacls \"%s\" /grant \"%s\"\n", d, icaclsAccount(cur)+":(OI)(CI)F")
			}
		}
	}
	return cur, nil
}

// folderGrants is the icacls command line that limits a folder to the
// system, administrators and the service's own account, and, when the
// service runs as an account an administrator chose, that account too.
// Only they may read the data folder: it holds the admin token, the TLS
// key and the recordings. The service's own account may change files
// but not their permissions; an account an administrator chose has full
// control, as it may be one they use for other things too.
func folderGrants(dir, own, account string) []string {
	args := []string{dir, "/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F",
		"/grant:r", own + ":(OI)(CI)M"}
	if account != "" && !isLocalSystem(account) && !strings.EqualFold(account, own) {
		args = append(args, "/grant:r", icaclsAccount(account)+":(OI)(CI)F")
	}
	return args
}

// icaclsAccount names a service's account as icacls takes it: the
// service manager writes a local account as .\name and the built-in
// service accounts by names icacls doesn't know, so those go by SID.
func icaclsAccount(account string) string {
	switch strings.ToLower(account) {
	case `nt authority\networkservice`:
		return "*S-1-5-20"
	case `nt authority\localservice`:
		return "*S-1-5-19"
	}
	if name, ok := strings.CutPrefix(account, `.\`); ok {
		return name
	}
	return account
}

// newFolders returns those of dirs that are not in had, leaving out "".
// Windows paths are the same whatever their case.
func newFolders(had []string, dirs ...string) []string {
	var out []string
	for _, d := range dirs {
		if d == "" || slices.ContainsFunc(had, func(h string) bool {
			return h != "" && strings.EqualFold(filepath.Clean(h), filepath.Clean(d))
		}) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// given reports whether flag name was on the command line.
func given(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

// reinstallArgs returns the arguments for a service installed before
// with prev (from "serve" on): its own, with only the flags given to
// install this time changed. So adding -allow-local-calls leaves the
// retention, free space and recordings folder the service had. recDir
// is the -recordings folder given, made absolute.
func reinstallArgs(fs *flag.FlagSet, prev []string, dataDir, recDir string) []string {
	set := map[string]string{"data": dataDir}
	fs.Visit(func(f *flag.Flag) {
		v := f.Value.String()
		switch f.Name {
		case "listen", "retention-days":
			set[f.Name] = v
		case "min-free-gb":
			set[f.Name] = ""
			if gb, _ := strconv.ParseFloat(v, 64); gb > 0 {
				set[f.Name] = strconv.FormatFloat(gb, 'f', -1, 64)
			}
		case "recordings":
			set[f.Name] = recDir
		case "allow-local-calls":
			set[f.Name] = ""
			if v == "true" {
				set[f.Name] = v
			}
		}
	})
	return setFlags(prev, set)
}

// serviceArgs are the command-line arguments the service starts with.
func serviceArgs(dataDir, listen string, retentionDays int, minFreeGB float64) []string {
	args := []string{"serve", "-data", dataDir, "-listen", listen, "-retention-days", strconv.Itoa(retentionDays)}
	if minFreeGB > 0 {
		args = append(args, "-min-free-gb", strconv.FormatFloat(minFreeGB, 'f', -1, 64))
	}
	return args
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// copyBinaries copies amaxvms and, when it is there, mediamtx from the
// release folder into the program folder, and returns where amaxvms is.
func copyBinaries(from, to string) (string, error) {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return "", err
	}
	main := filepath.Join(to, exeName("amaxvms"))
	same, err := samePath(from, to)
	if err != nil {
		return "", err
	}
	if same {
		return main, nil
	}
	for _, name := range []string{exeName("amaxvms"), exeName("mediamtx"), "MEDIAMTX-LICENSE", "YOLOX-LICENSE", ort.LibraryName(), "ONNXRUNTIME-LICENSE", "ONNXRUNTIME-NOTICES.txt", "README.md"} {
		err := copyFile(filepath.Join(from, name), filepath.Join(to, name))
		if errors.Is(err, os.ErrNotExist) && name != exeName("amaxvms") {
			continue
		}
		if err != nil {
			return "", err
		}
	}
	return main, nil
}

func samePath(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	tmp := to + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm()|0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, to)
}

// openLog opens the log file for appending. Past maxLogSize the file is
// kept as .old and a new one started, so the log never fills the disk.
func openLog(path string) (io.WriteCloser, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	l := &rotatingLog{path: path, max: maxLogSize}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

type rotatingLog struct {
	mu   sync.Mutex
	path string
	max  int64
	f    *os.File
	size int64
}

func (l *rotatingLog) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, info.Size()
	return nil
}

func (l *rotatingLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > 0 && l.size+int64(len(p)) > l.max {
		l.f.Close()
		_ = os.Rename(l.path, l.path+".old")
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

func (l *rotatingLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}

func listenPort(listen string) string {
	if i := strings.LastIndex(listen, ":"); i >= 0 {
		return listen[i:]
	}
	return listen
}

// runCmd runs a command, returning its output in the error when it fails.
func runCmd(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// serviceControl starts, stops or restarts the installed service, for
// the installer and the tray icon.
func serviceControl(args []string) error {
	if len(args) != 1 || (args[0] != "start" && args[0] != "stop" && args[0] != "restart") {
		return errors.New("use: amaxvms service start|stop|restart")
	}
	if err := checkAdmin(); err != nil {
		return err
	}
	return systemService{}.Control(args[0])
}
