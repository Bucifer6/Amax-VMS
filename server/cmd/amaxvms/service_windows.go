package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

const serviceDisplayName = "Amax VMS server"

func defaultServiceDataDir() string {
	return filepath.Join(envOr("ProgramData", `C:\ProgramData`), "Amax VMS")
}

func serviceBinDir() string {
	return filepath.Join(envOr("ProgramFiles", `C:\Program Files`), "Amax VMS")
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func logHint(dataDir string) string {
	return "Its log: " + filepath.Join(dataDir, "amaxvms.log")
}

func runningAsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// runService runs the server under the service manager, which asks it to
// stop through Execute rather than a signal.
func runService(args []string) error {
	restartOnErrorExit()
	return svc.Run(serviceName, &handler{args: args})
}

// restartOnErrorExit makes sure Windows starts the service again when it
// stops itself with an error, for services installed by 0.15.0 and
// earlier, which lacked that setting. It runs as the service, which may
// change its own settings; a failure only means a restart waits for the
// next start.
func restartOnErrorExit() {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return
	}
	defer s.Close()
	if on, err := s.RecoveryActionsOnNonCrashFailures(); err == nil && !on {
		s.SetRecoveryActionsOnNonCrashFailures(true)
	}
}

type handler struct{ args []string }

func (h *handler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, h.args) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			if err != nil {
				// The service has no console: keep the reason in the log.
				h.logError(err)
				// A non-zero exit makes the service manager restart it.
				return true, 1
			}
			return false, 0
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case <-done:
				case <-time.After(20 * time.Second):
				}
				return false, 0
			}
		}
	}
}

func (h *handler) logError(err error) {
	for i, a := range h.args {
		if (a == "-log" || a == "--log") && i+1 < len(h.args) {
			if f, ferr := openLog(h.args[i+1]); ferr == nil {
				fmt.Fprintf(f, "%s amaxvms stopped: %v\n", time.Now().Format(time.RFC3339), err)
				f.Close()
			}
		}
	}
}

func checkAdmin() error {
	m, err := mgr.Connect()
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return errors.New("installing a service needs an administrator: run it from a command prompt opened with Run as administrator")
		}
		return err
	}
	return m.Disconnect()
}

func stopService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return nil // not installed
	}
	defer s.Close()
	return stopAndWait(s)
}

func stopAndWait(s *mgr.Service) error {
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	if st.State != svc.StopPending {
		if _, err := s.Control(svc.Stop); err != nil {
			return fmt.Errorf("cannot stop the service: %w", err)
		}
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		time.Sleep(300 * time.Millisecond)
		if st, err = s.Query(); err != nil {
			return err
		}
		if st.State == svc.Stopped {
			return nil
		}
	}
	return errors.New("the service did not stop within 30 seconds")
}

// serviceAccount is the account the service runs as: a virtual account
// Windows keeps for this service alone, with no password and no rights
// beyond the folders it is given. The server reads camera replies,
// uploads and video from the network, so a flaw there must not hand over
// the whole computer, as it would under LocalSystem, which services
// installed by earlier releases ran as.
const serviceAccount = `NT SERVICE\` + serviceName

// giveFolders gives the data and recordings folders to the service's
// own account and, when it runs as an account an administrator chose,
// to that account too (see folderGrants). Its own account exists once
// the service does, so this comes after the service is created and
// before it is moved to that account. Giving a folder goes through every
// file in it, which takes a while on a large recordings disk, so a
// folder is given once.
func giveFolders(account string, dirs ...string) error {
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if err := runCmd("icacls", folderGrants(d, serviceAccount, account)...); err != nil {
			return err
		}
	}
	return nil
}

// installService sets the service up, or updates the one there, and
// starts it. Installers run it on an upgrade too, so it keeps an account
// an administrator chose, such as one with rights to a NAS share for the
// recordings, giving it only new folders, and moves only a service on
// LocalSystem to its own account.
func installService(exe, dataDir, recDir string, args []string) error {
	args = append(args, "-log", filepath.Join(dataDir, "amaxvms.log"))
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	cfg := mgr.Config{
		DisplayName:      serviceDisplayName,
		Description:      "Records and serves the cameras of Amax VMS.",
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true,
		SidType:          windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}
	// A new service starts out on LocalSystem and moves to its own
	// account below, as one from an earlier release does: that account
	// comes with the service, and must be given its folders first.
	s, err := m.OpenService(serviceName)
	if err != nil {
		if s, err = m.CreateService(serviceName, exe, cfg, args...); err != nil {
			return err
		}
	}
	defer s.Close()
	cur, err := s.Config()
	if err != nil {
		return err
	}
	// The folders it had, which its account has been given already.
	var had []string
	if words, err := windows.DecomposeCommandLine(cur.BinaryPathName); err == nil && len(words) > 0 {
		c := serviceSettings(words[0], words[1:])
		had = []string{c.DataDir, c.RecordingsDir}
	}
	account, err := serviceAccountFor(cur.ServiceStartName, serviceAccount, had, []string{dataDir, recDir}, giveFolders, os.Stderr)
	if err != nil {
		return err
	}
	if account != cur.ServiceStartName {
		cur.ServiceStartName, cur.SidType = account, windows.SERVICE_SID_TYPE_UNRESTRICTED
	}
	cur.DisplayName, cur.Description, cur.StartType, cur.DelayedAutoStart = cfg.DisplayName, cfg.Description, cfg.StartType, cfg.DelayedAutoStart
	cur.BinaryPathName = commandLine(exe, args)
	if err := s.UpdateConfig(cur); err != nil {
		return err
	}
	// Start again after a failure: after 5 s, then 10 s and 60 s.
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}, uint32((24 * time.Hour).Seconds())); err != nil {
		return err
	}
	// Without this, Windows only restarts a service that crashes, not one
	// that stops itself with an error code, which is how the server asks to
	// be started again after first-run setup picks a recordings disk or a
	// settings backup is restored. Without it the server stayed stopped.
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return err
	}
	return s.Start()
}

// leaveLocalSystem moves a service still on LocalSystem to its own
// account when it is started, giving that account its folders first, as
// install does; it stays on LocalSystem when they can't be given. A
// service an administrator moved to another account is left alone, and
// on any failure the service keeps the account it had.
func leaveLocalSystem(s *mgr.Service) error {
	cur, err := s.Config()
	if err != nil {
		return err
	}
	if !isLocalSystem(cur.ServiceStartName) {
		return nil
	}
	words, err := windows.DecomposeCommandLine(cur.BinaryPathName)
	if err != nil || len(words) == 0 {
		return fmt.Errorf("can't read the service's command line: %v", err)
	}
	// With the recordings folder picked at first-run setup, as the
	// service's command line doesn't name it.
	c := serviceSettings(words[0], words[1:])
	account, err := serviceAccountFor(cur.ServiceStartName, serviceAccount, nil, []string{c.DataDir, c.RecordingsDir}, giveFolders, os.Stderr)
	if err != nil || account == cur.ServiceStartName {
		return err
	}
	cur.ServiceStartName, cur.SidType = account, windows.SERVICE_SID_TYPE_UNRESTRICTED
	return s.UpdateConfig(cur)
}

func removeService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return errors.New("the service is not installed")
	}
	defer s.Close()
	if err := stopAndWait(s); err != nil {
		return err
	}
	return s.Delete()
}

// commandLine quotes a program and its arguments as Windows expects.
func commandLine(exe string, args []string) string {
	words := []string{windows.EscapeArg(exe)}
	for _, a := range args {
		words = append(words, windows.EscapeArg(a))
	}
	return strings.Join(words, " ")
}

// systemService is the Windows service, for the Admin Tool.
type systemService struct{}

// elevate starts the Admin Tool again as an administrator, which Windows
// asks the user to allow, when it was started without.
func elevate(args []string) (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	cmdline := "admin"
	for _, a := range args {
		cmdline += " " + windows.EscapeArg(a)
	}
	params, _ := windows.UTF16PtrFromString(cmdline)
	// Its console starts minimised: the tool opens a window of its own.
	if err := windows.ShellExecute(0, verb, file, params, nil, windows.SW_SHOWMINNOACTIVE); err != nil {
		return true, fmt.Errorf("the Admin Tool needs an administrator: %w", err)
	}
	return true, nil
}

func withService(f func(*mgr.Service) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return errors.New("the service is not installed")
	}
	defer s.Close()
	return f(s)
}

func (systemService) State() (svcState, error) {
	var st svcState
	err := withService(func(s *mgr.Service) error {
		q, err := s.Query()
		if err != nil {
			return err
		}
		st.Installed = true
		st.Running = q.State == svc.Running
		st.Detail = map[svc.State]string{
			svc.Stopped: "stopped", svc.StartPending: "starting", svc.StopPending: "stopping",
			svc.Running: "running", svc.ContinuePending: "continuing", svc.PausePending: "pausing", svc.Paused: "paused",
		}[q.State]
		return nil
	})
	if err != nil && !st.Installed {
		return svcState{Detail: "not installed"}, nil
	}
	return st, err
}

func (systemService) Control(action string) error {
	return withService(func(s *mgr.Service) error {
		// Services installed by 0.15.0 and earlier lack this setting.
		s.SetRecoveryActionsOnNonCrashFailures(true)
		q, err := s.Query()
		if err != nil {
			return err
		}
		// A service still stopping can't be started: let it finish.
		if action == "stop" || action == "restart" || q.State == svc.StopPending {
			if err := stopAndWait(s); err != nil {
				return err
			}
		} else if action == "start" && (q.State == svc.Running || q.State == svc.StartPending) {
			return nil
		}
		if action == "start" || action == "restart" {
			if err := leaveLocalSystem(s); err != nil {
				fmt.Fprintf(os.Stderr, "The service still runs as LocalSystem: %v\n", err)
			}
			return s.Start()
		}
		return nil
	})
}

// hideConsole closes the console window the program was started with,
// when nothing else uses it (such as a command prompt someone typed in).
func hideConsole() {
	k := windows.NewLazySystemDLL("kernel32.dll")
	list := k.NewProc("GetConsoleProcessList")
	var pids [4]uint32
	n, _, _ := list.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n == 1 {
		k.NewProc("FreeConsole").Call()
	}
}

func (systemService) Definition() (string, []string, error) {
	var words []string
	err := withService(func(s *mgr.Service) error {
		c, err := s.Config()
		if err != nil {
			return err
		}
		words, err = windows.DecomposeCommandLine(c.BinaryPathName)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	if len(words) == 0 {
		return "", nil, errors.New("the service has no program")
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

// Own has nothing to do on Windows: files the tool writes in the data
// folder take its permissions, which give the service's account its use.
func (systemService) Own(string) error { return nil }

// serviceStartName is the account the service runs as.
func serviceStartName() (string, error) {
	var name string
	err := withService(func(s *mgr.Service) error {
		c, err := s.Config()
		name = c.ServiceStartName
		return err
	})
	return name, err
}

// GiveFolder gives a recording disk's folder to the service's own account
// and, when it runs as an account an administrator chose, to that account
// too, as install gives the data folder ("amaxvms add-disk", the Admin
// Tool's Give access).
func (systemService) GiveFolder(dir string) error {
	cur, err := serviceStartName()
	if err != nil {
		return err
	}
	if isLocalSystem(cur) || strings.EqualFold(cur, serviceAccount) {
		cur = ""
	}
	return giveFolders(cur, dir)
}

// Account is the account the service runs as, with the computer's name
// and domain, for the advice on network folders.
func (systemService) Account() media.ServiceAccount {
	a := media.CurrentAccount()
	a.Name, a.Virtual = serviceAccount, true
	if cur, err := serviceStartName(); err == nil && cur != "" {
		dom, _, _ := strings.Cut(strings.ToUpper(cur), `\`)
		a.Name = cur
		a.Virtual = isLocalSystem(cur) || dom == "NT SERVICE" || dom == "NT AUTHORITY"
	}
	return a
}

// grantFolderHint says how to give a folder the server can't write to
// the service's account.
func grantFolderHint(dir string) string {
	return fmt.Sprintf("The server runs as %s: make the folder in a command prompt opened with Run as administrator and give it to that account with\n  mkdir \"%s\"\n  icacls \"%s\" /grant \"%s:(OI)(CI)M\"\nthen try again", serviceAccount, dir, dir, serviceAccount)
}
