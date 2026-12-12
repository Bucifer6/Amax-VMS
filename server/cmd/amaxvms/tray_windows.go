package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

// tray shows the server's state as an icon in the taskbar's notification
// area, with a menu to open the app and the Admin Tool and to start,
// stop and restart the server. It runs as the signed-in user, started at
// sign-in; starting and stopping the service asks Windows for an
// administrator as usual.
func tray(args []string) error {
	if len(args) > 0 {
		return errors.New("use: amaxvms tray")
	}
	// One icon per user.
	name, _ := windows.UTF16PtrFromString(`Local\AmaxVMSServerTray`)
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil
	}
	if err == nil {
		defer windows.CloseHandle(h)
	}
	hideConsole()
	systray.Run(trayReady, func() {})
	return nil
}

func trayReady() {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	icons := map[string][]byte{
		"running": trayIcon(dotRunning),
		"busy":    trayIcon(dotBusy),
		"stopped": trayIcon(dotStopped),
	}
	systray.SetIcon(icons["busy"])
	systray.SetTooltip("Amax VMS server")

	status := systray.AddMenuItem("Amax VMS server", "")
	status.Disable()
	systray.AddSeparator()
	app := filepath.Join(dir, "App", "amax_vms.exe")
	openApp := systray.AddMenuItem("Open Amax VMS", "Live view, playback and alarms")
	if _, err := os.Stat(app); err != nil {
		openApp.Hide()
	}
	openAdmin := systray.AddMenuItem("Open the Server Admin Tool", "Service, storage, settings, backups and log")
	systray.AddSeparator()
	start := systray.AddMenuItem("Start the server", "")
	stop := systray.AddMenuItem("Stop the server", "Cameras are not recorded while it is stopped")
	restart := systray.AddMenuItem("Restart the server", "")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Hide this icon", "The server keeps running; the icon comes back at the next sign-in")

	refresh := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-openApp.ClickedCh:
				runDetached(app)
			case <-openAdmin.ClickedCh:
				runDetached(exe, "admin")
			case <-start.ClickedCh:
				asAdmin(exe, "service start")
			case <-stop.ClickedCh:
				asAdmin(exe, "service stop")
			case <-restart.ClickedCh:
				asAdmin(exe, "service restart")
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
			select {
			case refresh <- struct{}{}:
			default:
			}
		}
	}()

	go func() {
		last := ""
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			state := queryService()
			if state != last {
				last = state
				text, icon := "Amax VMS server: "+state, "busy"
				switch state {
				case "running":
					icon = "running"
				case "stopped", "not installed":
					icon = "stopped"
				}
				systray.SetIcon(icons[icon])
				systray.SetTooltip(text)
				status.SetTitle(text)
				if state == "running" {
					start.Disable()
					stop.Enable()
					restart.Enable()
				} else if state == "stopped" {
					start.Enable()
					stop.Disable()
					restart.Disable()
				} else {
					start.Disable()
					stop.Disable()
					restart.Disable()
				}
			}
			select {
			case <-tick.C:
			case <-refresh:
				time.Sleep(time.Second)
			}
		}
	}()
}

// queryService reads the service's state with the rights any signed-in
// user has.
func queryService() string {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return "unknown"
	}
	defer windows.CloseServiceHandle(m)
	name, _ := windows.UTF16PtrFromString(serviceName)
	s, err := windows.OpenService(m, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return "not installed"
	}
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(s, &st); err != nil {
		return "unknown"
	}
	switch st.CurrentState {
	case windows.SERVICE_RUNNING:
		return "running"
	case windows.SERVICE_STOPPED:
		return "stopped"
	case windows.SERVICE_START_PENDING:
		return "starting"
	case windows.SERVICE_STOP_PENDING:
		return "stopping"
	}
	return "unknown"
}

func runDetached(name string, args ...string) {
	c := exec.Command(name, args...)
	c.SysProcAttr = &windows.SysProcAttr{HideWindow: true}
	if c.Start() == nil {
		go c.Wait()
	}
}

// asAdmin runs the program as an administrator, which Windows asks the
// user to allow, without a console window.
func asAdmin(exe, params string) {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	p, _ := windows.UTF16PtrFromString(params)
	windows.ShellExecute(0, verb, file, p, nil, windows.SW_HIDE)
}
