// Command amaxvms runs the Amax VMS server.
//
//	amaxvms serve     start the HTTPS API (default)
//	amaxvms discover  list ONVIF cameras on the local network and exit
//	amaxvms probe     read one camera's details and streams over ONVIF
//	amaxvms install   install and start the server as a system service
//	amaxvms uninstall stop and remove the service, keeping its data
//	amaxvms admin     open the Amax Server Admin Tool on this computer
//	amaxvms setup-code  print the code for setting a new server up from another computer
//	amaxvms reset-password [username]  give an account a new password (run as administrator)
package main

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/accessctl"
	"github.com/Bucifer6/amax-vms/server/internal/alarms"
	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/api"
	"github.com/Bucifer6/amax-vms/server/internal/config"
	"github.com/Bucifer6/amax-vms/server/internal/detect"
	"github.com/Bucifer6/amax-vms/server/internal/embed"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/integrations"
	"github.com/Bucifer6/amax-vms/server/internal/lan"
	"github.com/Bucifer6/amax-vms/server/internal/logbuf"
	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/ort"
	"github.com/Bucifer6/amax-vms/server/internal/outbound"
	"github.com/Bucifer6/amax-vms/server/internal/relay"
	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
	"github.com/Bucifer6/amax-vms/server/internal/timesync"
	"github.com/Bucifer6/amax-vms/server/internal/tlsutil"
)

func main() {
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	if cmd == "serve" && runningAsService() {
		// Started by the Windows service manager, which stops it through
		// the service control handler rather than a signal.
		err = runService(args)
	} else {
		err = run(cmd, args)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "amaxvms:", err)
		os.Exit(1)
	}
}

func run(cmd string, args []string) error {
	var err error
	switch cmd {
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = serve(ctx, args)
	case "install":
		err = install(args)
	case "uninstall":
		err = uninstall()
	case "admin":
		err = admin(args)
	case "setup-code":
		err = setupCode(args)
	case "reset-password":
		err = resetPassword(args)
	case "add-disk":
		err = addDisk(args)
	case "disks":
		err = listDisks(args)
	case "discover":
		err = discover(args)
	case "probe":
		err = probe(args)
	case "ai-benchmark":
		err = aiBenchmark(args)
	case "service":
		err = serviceControl(args)
	case "tray":
		err = tray(args)
	default:
		err = fmt.Errorf("unknown command %q (use serve, admin, tray, setup-code, reset-password, add-disk, disks, discover, probe, ai-benchmark, service, install or uninstall)", cmd)
	}
	return err
}

// errRestart ends serve so the service manager starts the server again,
// which finishes restoring a settings backup. Every platform's service
// restarts the server when it stops with an error.
var errRestart = errors.New("restarting to finish restoring a settings backup")

func serve(ctx context.Context, args []string) error {
	cfg := config.Default()
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	fs.StringVar(&cfg.Listen, "listen", cfg.Listen, "HTTPS listen address")
	fs.StringVar(&cfg.DataDir, "data", cfg.DataDir, "data directory")
	recordingsDir := fs.String("recordings", "", "folder for recordings, such as one on a separate disk (default: recordings in the data directory); it must hold the "+media.RecordingsMarker+" file that install writes")
	mediamtxPath := fs.String("mediamtx", "", "path to the mediamtx binary (default: next to amaxvms, then PATH)")
	retention := fs.Int("retention-days", 30, "days to keep recordings")
	minFreeGB := fs.Float64("min-free-gb", 0, "free space to keep on the recordings disk, deleting the oldest recordings early if needed (0: 5% of the disk, 1 to 50 GB)")
	detectObjects := fs.Bool("detect-objects", true, "let cameras look for people and vehicles with the built-in model, while there is motion")
	ortPath := fs.String("onnxruntime", "", "path to the ONNX Runtime library that runs the AI models fast (default: next to amaxvms or in its lib folder; without it a slower built-in engine is used)")
	aiDevice := fs.String("ai-device", "auto", "where AI models run: auto (a graphics card when the ONNX Runtime library supports one, else the CPU), cpu, cuda, openvino or coreml")
	analyticsEvery := fs.Duration("analytics-interval", time.Second, "time between the pictures the server's own analytics look at, per camera")
	ntpListen := fs.String("ntp-listen", ":123", "UDP address of the server's NTP service, which cameras set their clocks from (empty: off; cameras then have their clocks set directly)")
	logFile := fs.String("log", "", "append the log to this file instead of the console, as the service does on Windows and macOS")
	fs.BoolVar(&outbound.AllowLoopback, "allow-local-calls", false, "let webhooks, rule actions, door unlock addresses and access systems call this computer itself (127.0.0.1), such as a Node-RED on the same computer")
	fs.Parse(args)

	var out io.Writer = os.Stderr
	if *logFile != "" {
		f, err := openLog(*logFile)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	// The newest lines also stay in memory, for Settings > System > Log.
	recent := logbuf.New(3000)
	log := slog.New(slog.NewTextHandler(io.MultiWriter(out, recent), nil))

	// A settings backup restored from the app replaces the settings, key
	// and certificate before anything opens them, and keeps the history.
	if ok, err := store.ApplyRestore(cfg.DataDir); errors.Is(err, store.ErrRestoreNotApplied) {
		log.Error("did not restore the settings backup; its files are in a restore-failed folder in the data directory", "err", err)
	} else if err != nil {
		return fmt.Errorf("restore settings backup: %w", err)
	} else if ok {
		log.Info("restored a settings backup; the previous files are in a before-restore folder in the data directory")
	}

	cert, created, err := tlsutil.EnsureCertificate(cfg.DataDir, tlsutil.LocalHosts())
	if err != nil {
		return err
	}
	if created {
		log.Info("created a self-signed TLS certificate", "dir", cfg.DataDir)
	}
	log.Info("TLS certificate", "sha256", tlsutil.Fingerprint(cert))

	// Versions before 0.15 let a bootstrap token sign in as admin. Accounts
	// and the first-run setup replace it.
	if had, err := config.RemoveOldAdminToken(cfg.DataDir); err != nil {
		log.Warn("cannot delete the old admin token file", "err", err)
	} else if had {
		log.Info("deleted the old admin token: sign in with a user account")
	}

	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	// Sessions that have ended (idle, or past their lifetime) are deleted
	// every hour, so the table doesn't grow with every sign-in.
	go func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			if n, err := db.PruneSessions(ctx); err != nil && ctx.Err() == nil {
				log.Warn("cannot delete ended sessions", "err", err)
			} else if n > 0 {
				log.Info("deleted ended sessions", "count", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	var restart atomic.Bool

	// A server with no account waits for its first-run setup, done from
	// the app. An app on another computer needs the setup code.
	hasUsers, err := db.HasUsers(ctx)
	if err != nil {
		return err
	}
	setupCode := ""
	if hasUsers {
		if err := config.RemoveSetupCode(cfg.DataDir); err != nil {
			log.Warn("cannot delete the setup code file", "err", err)
		}
	} else {
		code, _, err := config.EnsureSetupCode(cfg.DataDir)
		if err != nil {
			return err
		}
		setupCode = code
		if *logFile == "" && os.Getenv("INVOCATION_ID") == "" {
			fmt.Fprintf(out, "\nThis server is not set up yet. Open the Amax VMS app on this computer to set it up,\nor on another computer with this setup code: %s\n\n", code)
		}
		log.Info("waiting for first-run setup: open the Amax VMS app; from another computer it asks for the code in the setup.code file (amaxvms setup-code shows it)",
			"file", filepath.Join(cfg.DataDir, config.SetupCodeFile))
	}

	// Recordings go in the folder the service was given, else the one
	// picked at first-run setup, else the data directory.
	recordingsFixed := *recordingsDir != ""
	if !recordingsFixed {
		*recordingsDir = media.ChosenRecordingsDir(cfg.DataDir)
	}
	install, err := store.InstallID(cfg.DataDir)
	if err != nil {
		log.Warn("cannot read or make the server's install id; MQTT sessions are told apart by the settings only", "err", err)
	}
	// That folder is a recording disk: the first start of this version,
	// or of a new server, makes it the first. Its health problems are
	// keyed by the disk, so this comes before the health monitor takes
	// up the problems raised before the restart.
	recordingsIn := media.RecordingsInUse{DataDir: cfg.DataDir, Dir: *recordingsDir, Fixed: recordingsFixed, ServerID: install}
	recordingsDisk := startRecordingDisks(ctx, db, recordingsIn, log)

	bus := &events.Bus{}
	// Alarms open when the server stopped can't be known to have ended; close them now.
	if err := db.CloseOpenAlarms(ctx, time.Now()); err != nil {
		log.Warn("cannot close old alarms", "err", err)
	}
	watcher := &alarms.Watcher{Store: db, Bus: bus, Log: log}
	go watcher.Run(ctx)
	// Alarms nobody acknowledges in time are escalated, every 30 s.
	go (&alarms.Escalator{Store: db, Bus: bus, Log: log}).Run(ctx)
	liveBoxes := &analytics.Live{}
	latest := &analytics.Latest{}
	engine := &analytics.Engine{Store: db, Emit: watcher.Record, Log: log, Live: liveBoxes, Latest: latest, Interval: max(*analyticsEvery, 200*time.Millisecond)}
	// Each alarm and event keeps a small picture of its camera's view as
	// it starts: the analytics' own when fresh, else a snapshot.
	go (&alarms.Pictures{Store: db, Bus: bus, Log: log, Frames: latest, Snapshot: api.ONVIFSnapshot}).Run(ctx)
	ai := loadAI(*ortPath, *aiDevice, log)
	var site *detect.Site
	if *detectObjects {
		if det, err := detect.NewYOLOX(ai.Runtime); err != nil {
			log.Warn("object detection is off: cannot load the model", "err", err)
		} else {
			det.OnFallback = func(err error) {
				log.Warn("ONNX Runtime keeps failing to look for people and vehicles; the built-in engine does it from now on", "err", err)
			}
			// The site's own trained model, once installed, runs beside it.
			site = &detect.Site{Base: det, Dir: filepath.Join(cfg.DataDir, "models", "detector"), Runtime: ai.Runtime}
			if err := site.Load(); err != nil {
				log.Warn("the site detector could not be loaded; the built-in one carries on", "err", err)
			} else if c := site.Classes(); len(c) > 0 {
				log.Info("site detector on", "classes", c)
			}
			engine.Detector = site
			ai.Status.Engine = det.Engine
			log.Info("object detection on", "engine", det.Engine)
		}
	}
	engine.Found = func(ctx context.Context, o store.Object) {
		if err := db.AddObject(ctx, &o); err != nil && ctx.Err() == nil {
			log.Warn("cannot save a seen object for search", "camera", o.CameraID, "err", err)
		}
	}
	go engine.Run(ctx)
	searchModel := &embed.Service{Dir: filepath.Join(cfg.DataDir, "models", "siglip2"), Runtime: ai.Runtime, Store: db, Log: log, Bus: bus}
	go searchModel.Run(ctx)
	hooks := &events.Dispatcher{Source: db, Log: log}
	go hooks.Run(ctx, bus)
	apiServer := &api.Server{ObjectDetection: engine.Detector != nil, AI: ai.Status, SearchModel: searchModel, Started: time.Now(), DataDir: cfg.DataDir, Restart: func() { restart.Store(true); stopServing() }, Devices: api.ONVIFDevices{}, MinFree: uint64(*minFreeGB * (1 << 30)), Discover: onvif.Discover, Probe: api.ProbeCamera, PTZ: &api.ONVIFPTZ{}, Relays: &api.ONVIFRelays{Store: db}, Talk: &api.ONVIFTalk{}, Settings: api.ONVIFSettings{}, Mail: rules.SMTP, Store: db, Log: log, Bus: bus, Webhooks: hooks}
	// The site logs keep what happens to the server and its devices,
	// from here on; at the end, what is already published, such as the
	// server stopping, is written before the database closes.
	siteLog := apiServer.StartSystemLog()
	defer siteLog.Stop(2 * time.Second)
	// The devices table's MAC addresses and ports, read from each camera
	// when it is added or replaced and every hour.
	deviceChecks := apiServer.StartDeviceChecks()
	defer deviceChecks.Stop()
	if site != nil {
		apiServer.Site = site
	}
	apiServer.Live = liveBoxes
	apiServer.AnalyticsInterval = engine.Interval
	apiServer.SetupCode = setupCode
	apiServer.RecentLog = recent.Tail
	// Outputs a pulse left on when the server stopped are switched off.
	go apiServer.Relays.(*api.ONVIFRelays).Resume(ctx)
	apiServer.Volumes = media.Volumes
	apiServer.RecordingsDir, apiServer.RecordingsFixed, apiServer.RecordingsDisk = *recordingsDir, recordingsFixed, recordingsDisk
	apiServer.ChooseRecordings = func(dir string) error { return chooseFirstDisk(ctx, db, recordingsIn, dir, log) }
	apiServer.SetupDone = func() {
		if err := config.RemoveSetupCode(cfg.DataDir); err != nil {
			log.Warn("cannot delete the setup code file", "err", err)
		}
		log.Info("first-run setup done")
	}
	// Cameras keep their clocks on the server's: from its NTP service
	// where they can, else set directly over ONVIF.
	clocks := &timesync.Syncer{Store: db, Log: log, Bus: bus}
	if *ntpListen != "" {
		ntp := &timesync.NTPServer{Addr: *ntpListen}
		if err := ntp.Listen(); err != nil {
			clocks.NTPError = "cannot open the NTP port: " + err.Error()
			log.Info("the server's NTP service is off (another time service may have the port); camera clocks are set directly unless that service answers", "addr", *ntpListen, "err", err)
		} else {
			clocks.NTP = ntp
			go ntp.Serve(ctx)
			log.Info("NTP service for cameras", "addr", ntp.LocalAddr().String())
		}
	} else {
		clocks.NTPError = "the server's NTP service is turned off"
	}
	go clocks.Run(ctx)
	apiServer.Clocks = clocks
	host, _ := os.Hostname()
	links := &integrations.Manager{Store: db, Sink: apiServer.PointSink, Bus: bus, Log: log, InstallID: install}
	links.Start(ctx)
	apiServer.Integrations = links
	access := &accessctl.Manager{Store: db, Sink: apiServer.AccessSink(), Log: log}
	access.Start(ctx)
	apiServer.Access = access
	ruleEngine := &rules.Engine{Store: db, PTZ: apiServer.PTZ, Relays: apiServer.Relays, Devices: api.ONVIFDevices{}, Mail: rules.SMTP, Bus: bus, Log: log, Server: host,
		MQTT: links, SetPoint: apiServer.SetVirtualPoint}
	// Rules run until the server has stopped, so "server shutting down"
	// rules can still act.
	rulesCtx, stopRules := context.WithCancel(context.WithoutCancel(ctx))
	defer stopRules()
	go ruleEngine.Run(rulesCtx)

	dataAbs, _ := filepath.Abs(cfg.DataDir)
	recAbs := ""
	if *recordingsDir != "" {
		recAbs, _ = filepath.Abs(*recordingsDir)
	}
	mediaSet := media.Settings{DataDir: dataAbs, RecordingsDir: recAbs, PlaybackPort: playbackPort}.WithDefaults()

	// The server serves recorded video itself on the playback port,
	// answering as MediaMTX's playback server did (its own is off), and
	// checks each request as media-auth checks live video. Export reads
	// the recordings through it too. It runs whether or not MediaMTX is
	// installed, so recordings play and export without it, and it starts
	// before MediaMTX, which no longer listens there.
	//
	// The recording disks are probed every 10 seconds: whether each is
	// connected, the right disk, readable and writable. The first round
	// runs now, so health and recorded video start from what is there.
	//
	// Each disk is also looked after by itself, whether or not MediaMTX
	// runs (build step 5): the server deletes recordings past each
	// camera's retention, keeping bookmarked ones, on every disk it can
	// write to; when the disk the cameras record onto is nearly full, the
	// oldest go first; recordings that can't be played are deleted or
	// set aside; and each disk is scanned for what it holds. A disk that
	// hangs holds up only its own upkeep.
	//
	// The planner gives each camera stream a recording disk (build step
	// 6): it moves the streams of a disk that fails, fills or is drained
	// to another, and back once the disk they prefer works again. Busy
	// cameras (an open alarm or a recent event) move only when they must.
	busy := newBusyCameras()
	go busy.run(ctx, bus)
	disks, err := media.NewDisks(ctx, media.DisksConfig{Store: db, DataDir: dataAbs, InUse: mediaSet.RecordingsDir,
		ServerID: install, MinFree: apiServer.MinFree, Log: log,
		// A -recordings folder can't be removed or moved in the app.
		Fixed: recordingsFixed,
		Changed: func(c media.DiskChange) {
			bus.Publish(events.New(api.StorageDisks, 0, api.DiskChangeData(c)))
		},
		Retention: retentionPolicy(db, *retention),
		Cameras:   db.Cameras, Busy: busy.busy,
		Pruned: func(p media.DiskPruned) {
			bus.Publish(events.New(api.StoragePruned, 0, map[string]any{"files": p.Files, "bytes": p.Bytes, "free": p.Disk.Free, "total": p.Disk.Total,
				"disk_id": p.DiskID, "disk": p.Label}))
		}})
	if err != nil {
		return fmt.Errorf("read the recording disks: %w", err)
	}
	disks.Start(ctx)
	apiServer.Disks = disks
	apiServer.RetentionDays = *retention
	recorded, err := newRecordedVideo(ctx, db, disks, apiServer.AllowVideo, log)
	if err != nil {
		return err
	}
	apiServer.Recordings = recorded
	apiServer.PlaybackPort = mediaSet.PlaybackPort
	apiServer.CamerasChanged = disks.SetCameras
	// It keeps trying while it can't listen; System health says so.
	recordedAddr, recordedTLS := fmt.Sprintf(":%d", mediaSet.PlaybackPort), tlsutil.ServerConfig(cert)
	go serveRecordedVideo(ctx, func(ctx context.Context) error {
		return recorded.ListenAndServe(ctx, recordedAddr, recordedTLS)
	}, recordedAddr, log)

	// Live view and recording run in MediaMTX. Without it the API, and
	// the recordings already made, still work.
	//
	// Event history and the audit log wait, like video, while the clock
	// has jumped ahead and nobody has said the new time is right. The
	// disks watch the clock, with or without MediaMTX.
	clockHeld := func() bool { return disks.RetentionPaused().Paused }
	if bin, err := media.FindBinary(*mediamtxPath); err != nil {
		log.Warn("live view and recording are off; recordings already made still play and export", "reason", err)
	} else {
		// MediaMTX asks this loopback-only listener whether each viewer may watch.
		authLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		// MediaMTX's API lists camera addresses with their passwords, so
		// only the server, with credentials made fresh at each start, may
		// use it, not any program on this machine.
		apiPass := make([]byte, 24)
		if _, err := rand.Read(apiPass); err != nil {
			return err
		}
		apiServer.MediaAPIUser, apiServer.MediaAPIPass = "amaxvms-server", hex.EncodeToString(apiPass)
		authSrv := &http.Server{Handler: apiServer.MediaAuthHandler(), ReadHeaderTimeout: 5 * time.Second}
		go authSrv.Serve(authLn)
		defer authSrv.Close()

		mgr, err := media.NewManager(media.Settings{
			AuthURL:       "http://" + authLn.Addr().String() + "/media-auth",
			Binary:        bin,
			DataDir:       dataAbs,
			RecordingsDir: recAbs,
			CertFile:      filepath.Join(dataAbs, "server.crt"),
			KeyFile:       filepath.Join(dataAbs, "server.key"),
			RetentionDays: *retention,
			PlaybackPort:  mediaSet.PlaybackPort,
			APIUser:       apiServer.MediaAPIUser,
			APIPass:       apiServer.MediaAPIPass,
		}, log)
		if err != nil {
			return err
		}
		if lim, err := db.StreamLimits(ctx); err == nil {
			mgr.SetMaxReaders(lim.MaxViewersPerStream)
		}
		cams, err := db.Cameras(ctx)
		if err != nil {
			return err
		}
		// Recording on demand (Record now, a rule's record action) is
		// noted, so the sweep keeps it and a restart carries it on.
		mgr.SetRecordLog(db)
		if windows, err := db.RecordingWindows(ctx, time.Now()); err == nil {
			mgr.Resume(lastUntil(windows))
		} else {
			log.Warn("cannot read the recordings started on demand", "err", err)
		}
		// Each stream records onto the disk the planner gives it, and
		// stops only while no disk can take it. MediaMTX's recorder errors
		// have the disk checked at once, and a change of cameras, schedule
		// or Record now has the planner run. (While the folder in use is no
		// recording disk, recording stops while it can't take it, and
		// starts again by itself once it can, as before.)
		mgr.OnRecorderError(disks.RecorderError)
		mgr.OnSync(disks.Replan)
		disks.UseMedia(ctx, mgr)
		disks.OnRecordingsDown(mgr.SetRecordingsDown)
		if err := mgr.Sync(cams); err != nil {
			return err
		}
		apiServer.Media = mgr
		ruleEngine.SetRecorder(mgr)
		go mgr.Run(ctx)
		// Recording schedules start and stop recording on the minute.
		go mgr.RunSchedule(ctx, 20*time.Second, db.Cameras)

		// Watch MediaMTX for cameras going on or offline and recording stopping.
		// It also measures live video traffic, for the viewer limits.
		mon := &media.Monitor{APIURL: fmt.Sprintf("http://127.0.0.1:%d", mgr.Settings().APIPort), Bus: bus,
			APIUser: apiServer.MediaAPIUser, APIPass: apiServer.MediaAPIPass}
		apiServer.Monitor = mon
		go mon.Run(ctx, 3*time.Second)
		// A stream whose camera sends video but whose disk gets none is
		// found by the disks' freshness check and watchdog.
		disks.SetSourceReady(func() map[string]bool {
			ready := map[string]bool{}
			for _, st := range mon.Status() {
				if st.Online {
					ready[st.Path] = true
				}
			}
			return ready
		})
		// Open video whose viewer was signed out, disabled, removed or
		// had the camera taken away closes.
		go apiServer.RunVideoRevocation(ctx, 30*time.Second)
		// Cameras added before encrypted links existed move to HTTPS and
		// RTSPS where they can.
		go apiServer.SecureCameras(ctx)
	}

	// Webhook deliveries aren't given up for looking old while the clock
	// has jumped ahead, only after being tried for a day.
	hooks.SetClockHeld(clockHeld)
	go pruneAlarms(ctx, db, *retention, clockHeld, log)
	go pruneAudit(ctx, db, clockHeld, log)

	// The health monitor checks every part of the system every 30
	// seconds and raises health.problem events for what stays wrong.
	if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err == nil {
		apiServer.CertExpires = leaf.NotAfter
	}
	apiServer.ClockSynced = timesync.ClockSynced
	go apiServer.RunHealth(ctx)

	// Headers must come within 10 seconds and bodies keep arriving (the
	// API's handler sees to that), and a connection left idle between
	// requests is closed after 2 minutes, so slow or silent clients
	// can't hold connections until the server runs out. There is no
	// whole-request limit: event streams and exports run for hours.
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           apiServer.Handler(),
		TLSConfig:         tlsutil.ServerConfig(cert),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	// Remote access: apps outside the site reach the API, and the media
	// server's ports, through a relay the server connects out to.
	relayLn := relay.NewListener()
	hostName, _ := os.Hostname()
	remote := &relay.Manager{Cert: cert, API: relayLn, Log: log, Name: hostName, Local: func() map[string]string {
		return relayPorts(mediaSet, apiServer.Media != nil)
	}}
	remote.Start(ctx)
	apiServer.Remote = remote
	if err := apiServer.ApplyRemote(ctx); err != nil {
		log.Error("cannot start remote access", "err", err)
	}
	go func() {
		if err := srv.ServeTLS(relayLn, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("remote access stopped", "err", err)
		}
	}()

	go func() {
		<-ctx.Done()
		bus.Publish(events.New(store.RuleServerStopping, 0, nil))
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()

	// Apps on the network find the server by asking on its port, over UDP.
	fingerprint := tlsutil.Fingerprint(cert)
	port, _ := strconv.Atoi(strings.TrimPrefix(listenPort(cfg.Listen), ":"))
	finder := &lan.Responder{Addr: cfg.Listen, Log: log, Answer: func(ctx context.Context) lan.Answer {
		has, _ := db.HasUsers(ctx)
		return lan.Answer{Service: "amaxvms", Name: host, Port: port, Version: api.Version, SetupNeeded: !has, Fingerprint: fingerprint}
	}}
	go finder.Run(ctx)

	log.Info("Amax VMS server listening", "addr", "https://"+cfg.Listen)
	go func() {
		time.Sleep(2 * time.Second) // let the rules engine subscribe
		bus.Publish(events.New(store.RuleServerStarted, 0, map[string]any{"version": api.Version}))
	}()
	if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// Give "server shutting down" rules a moment to email or call out.
	done := make(chan struct{})
	go func() { time.Sleep(200 * time.Millisecond); ruleEngine.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
	if restart.Load() {
		return errRestart
	}
	return nil
}

func discover(args []string) error {
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	timeout := fs.Duration("timeout", 3*time.Second, "how long to wait for answers")
	asJSON := fs.Bool("json", false, "print JSON")
	fs.Parse(args)

	devices, err := onvif.Discover(context.Background(), *timeout)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(devices)
	}
	if len(devices) == 0 {
		fmt.Println("No ONVIF devices answered. Check that the cameras are on this network and ONVIF is enabled.")
		return nil
	}
	for _, d := range devices {
		fmt.Printf("%-16s %-28s %s\n", d.Host(), d.Name, d.Hardware)
		fmt.Printf("%-16s profiles: %v\n", "", d.Profiles)
		for _, x := range d.XAddrs {
			fmt.Printf("%-16s %s\n", "", x)
		}
	}
	return nil
}

func probe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	user := fs.String("user", "", "camera ONVIF username")
	pass := fs.String("pass", "", "camera ONVIF password")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: amaxvms probe -user NAME -pass PASSWORD ADDRESS")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("give exactly one camera address")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, profiles, err := api.ProbeCamera(ctx, onvif.DeviceURLForHost(fs.Arg(0)), *user, *pass)
	if err != nil {
		return err
	}
	fmt.Printf("%s %s  firmware %s  serial %s\n", info.Manufacturer, info.Model, info.FirmwareVersion, info.SerialNumber)
	for _, p := range profiles {
		fmt.Printf("  %-20s %-5s %4dx%-4d %2d fps %5d kbps  %s\n", p.Name, p.Encoding, p.Width, p.Height, p.FrameRate, p.Bitrate, p.StreamURI)
	}
	return nil
}

// retentionPolicy reads each camera's retention and the bookmarked
// recordings to keep.
func retentionPolicy(db *store.Store, defaultDays int) func(context.Context) (media.Retention, error) {
	return func(ctx context.Context) (media.Retention, error) {
		cams, err := db.Cameras(ctx)
		if err != nil {
			return media.Retention{}, err
		}
		marked, err := db.BookmarkedRanges(ctx)
		if err != nil {
			return media.Retention{}, err
		}
		r := media.Retention{DefaultDays: defaultDays, CameraDays: map[int64]int{}, Protected: marked, KeepAllDays: map[int64]int{}, OnEvents: map[int64]media.EventKeep{}}
		for _, c := range cams {
			if c.OnEvents() && !c.RecordingOff {
				r.OnEvents[c.ID] = media.EventKeep{Pre: c.PreEvent(), Post: c.PostEvent(), SkipMotion: c.RecordMode == store.RecordDetections, Since: c.RecordModeSince}
			}
			if c.RetentionDays > 0 {
				r.CameraDays[c.ID] = c.RetentionDays
			}
			if c.KeepAllDays > 0 {
				r.KeepAllDays[c.ID] = c.KeepAllDays
			}
		}
		if len(r.KeepAllDays) > 0 {
			// Events matter only for these cameras' video, which goes
			// back at most their retention.
			cams, days := eventCameras(r, defaultDays)
			since := time.Time{}
			if days > 0 {
				since = time.Now().AddDate(0, 0, -days)
			}
			if r.Events, err = db.AlarmRanges(ctx, cams, since); err != nil {
				return media.Retention{}, err
			}
		}
		if len(r.OnEvents) > 0 || len(r.KeepAllDays) > 0 {
			// Recording asked for on demand is kept like an event.
			if r.Forced, err = db.RecordingWindows(ctx, time.Time{}); err != nil {
				return media.Retention{}, err
			}
		}
		if len(r.OnEvents) > 0 {
			// Only recent segments are judged (older ones were judged by
			// earlier sweeps, or recorded while the server was down), so
			// only recent events are needed.
			r.SpansFrom = time.Now().Add(-6 * time.Hour)
			if r.Spans, err = db.EventSpans(ctx, r.SpansFrom.Add(-time.Hour)); err != nil {
				return media.Retention{}, err
			}
		}
		return r, nil
	}
}

// eventCameras lists the cameras that keep all of their video only some
// days, whose events' video retention must know, and how many days back
// their events matter: the longest any of them keeps video, or 0 when
// one keeps it until the disk is full, so every alarm counts.
func eventCameras(r media.Retention, defaultDays int) ([]int64, int) {
	cams := make([]int64, 0, len(r.KeepAllDays))
	days, forever := 0, false
	for id := range r.KeepAllDays {
		cams = append(cams, id)
		d := r.CameraDays[id]
		if d <= 0 {
			d = defaultDays
		}
		if d <= 0 {
			forever = true
		}
		days = max(days, d)
	}
	slices.Sort(cams)
	if forever {
		days = 0
	}
	return cams, days
}

// lastUntil gives, by camera, when the last of its recording windows
// ends.
func lastUntil(windows map[int64][][2]time.Time) map[int64]time.Time {
	out := map[int64]time.Time{}
	for cam, list := range windows {
		for _, w := range list {
			if w[1].After(out[cam]) {
				out[cam] = w[1]
			}
		}
	}
	return out
}

// pruneAlarms deletes event history (alarms, the footage search index,
// external data, recordings started on demand, door events and the site
// logs' system events) older than its retention, daily: the admin's
// setting, or as long as any camera keeps video
// (store.HistorySettings.Days). While held reports that the clock has
// jumped ahead, it deletes nothing and looks again hourly, as a clock a
// year ahead would otherwise take a year of history with it (see
// media.ClockJumpLimit).
func pruneAlarms(ctx context.Context, db *store.Store, retentionDays int, held func() bool, log *slog.Logger) {
	daily(ctx, held, "event history", log, func() {
		cams, err := db.Cameras(ctx)
		if err == nil {
			var set store.HistorySettings
			if set, err = db.HistorySettings(ctx); err == nil {
				pruneHistory(ctx, db, set.Days(retentionDays, cams), log)
			}
		}
		if err != nil && ctx.Err() == nil {
			log.Warn("cannot prune event history", "err", err)
		}
	})
}

// siteLogMost is the most system events the site logs keep
// (store.MaxSystemEvents); tests lower it.
var siteLogMost = store.MaxSystemEvents

// pruneHistory deletes event history from more than days ago; 0 keeps it.
// The site logs' system events are also cut to the newest siteLogMost,
// however long history is kept.
func pruneHistory(ctx context.Context, db *store.Store, days int, log *slog.Logger) {
	if n, err := db.TrimSystemEvents(ctx, siteLogMost); err != nil {
		log.Warn("cannot trim the site logs", "err", err)
	} else if n > 0 {
		log.Info("deleted the oldest site log entries past the most kept", "entries", n, "kept", siteLogMost)
	}
	if days <= 0 {
		return
	}
	before := time.Now().AddDate(0, 0, -days)
	if n, err := db.PruneAlarms(ctx, before); err != nil {
		log.Warn("cannot prune alarm history", "err", err)
	} else if n > 0 {
		log.Info("pruned old alarm history", "alarms", n, "days", days)
	}
	if n, err := db.PruneObjects(ctx, before); err != nil {
		log.Warn("cannot prune the footage search index", "err", err)
	} else if n > 0 {
		log.Info("pruned old footage search entries", "objects", n, "days", days)
	}
	if n, err := db.PruneData(ctx, before); err != nil {
		log.Warn("cannot prune external data", "err", err)
	} else if n > 0 {
		log.Info("pruned old external data", "records", n, "days", days)
	}
	if _, err := db.PruneRecordingWindows(ctx, before); err != nil {
		log.Warn("cannot prune the recordings started on demand", "err", err)
	}
	if n, err := db.PruneDoorEvents(ctx, before); err != nil {
		log.Warn("cannot prune door events", "err", err)
	} else if n > 0 {
		log.Info("pruned old door events", "events", n, "days", days)
	}
	if n, err := db.PruneSystemEvents(ctx, before); err != nil {
		log.Warn("cannot prune the site logs", "err", err)
	} else if n > 0 {
		log.Info("pruned old site log entries", "entries", n, "days", days)
	}
}

// pruneAudit deletes audit entries older than the audit log's retention
// (Settings, Audit log), daily, and not while held reports that the
// clock has jumped ahead. The deletion is itself in the log.
func pruneAudit(ctx context.Context, db *store.Store, held func() bool, log *slog.Logger) {
	daily(ctx, held, "the audit log", log, func() {
		if n, err := db.PruneAudit(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Warn("cannot prune the audit log", "err", err)
		} else if n > 0 {
			log.Info("pruned old audit entries", "entries", n)
		}
	})
}

// pruneEvery and pruneHeldEvery are how often daily runs prune, and how
// soon they look again while the clock holds them.
var pruneEvery, pruneHeldEvery = 24 * time.Hour, time.Hour

// daily runs prune now and every pruneEvery until ctx ends. While held
// reports true it skips the run, says so once, and tries again after
// pruneHeldEvery, so pruning resumes soon after an admin accepts the
// new time or the clock is set right.
func daily(ctx context.Context, held func() bool, what string, log *slog.Logger, prune func()) {
	wasHeld := false
	for {
		wait := pruneEvery
		if held != nil && held() {
			if !wasHeld {
				log.Warn("old "+what+" is not deleted while the clock has jumped ahead", "until", "the clock is set right, an admin says the new time is right, or the server restarts")
			}
			wasHeld, wait = true, pruneHeldEvery
		} else {
			wasHeld = false
			prune()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

type aiSetup struct {
	// Runtime is ONNX Runtime, or nil when it is not installed.
	Runtime *ort.Runtime
	Status  api.AIStatus
}

// loadAI loads ONNX Runtime when it is installed, on the device asked for
// or, with auto, a graphics card when there is one, else the CPU.
func loadAI(path, device string, log *slog.Logger) aiSetup {
	st := api.AIStatus{Device: "cpu", Engine: "built-in"}
	p, err := ort.Find(path)
	if err != nil {
		log.Info("AI runs on the built-in engine, which is slower", "reason", err)
		st.Note = "ONNX Runtime is not installed beside the server, so AI uses the slower built-in engine."
		return aiSetup{Status: st}
	}
	rt, err := ort.Load(p, ort.Options{Device: device})
	if err != nil {
		log.Warn("AI runs on the built-in engine, which is slower", "reason", err)
		st.Note = "ONNX Runtime could not be loaded: " + err.Error()
		return aiSetup{Status: st}
	}
	st.Runtime = "onnxruntime " + rt.Version
	st.Device = rt.Device
	st.Accelerated = !rt.OnCPU()
	log.Info("AI runs on ONNX Runtime", "version", rt.Version, "device", rt.Device)
	return aiSetup{Runtime: rt, Status: st}
}

// startRecordingDisks makes sure the recordings folder in use is a
// recording disk (media.StartRecordingDisks) and returns its id; 0 when
// it is not one. Recording goes on in the folder either way.
func startRecordingDisks(ctx context.Context, db *store.Store, in media.RecordingsInUse, log *slog.Logger) int64 {
	cams, err := db.Cameras(ctx)
	if err == nil {
		var id int64
		if id, err = media.StartRecordingDisks(ctx, db, in, cams, log); err == nil {
			return id
		}
	}
	log.Error("cannot make the recordings folder a recording disk; recording goes on in it, and this is tried again at the next start", "err", err)
	return 0
}

// chooseFirstDisk saves the recordings folder picked at first-run setup
// and makes it the first recording disk. If the disk can't be saved, the
// earlier choice is put back, so the folder in use stays the first disk.
func chooseFirstDisk(ctx context.Context, db *store.Store, in media.RecordingsInUse, dir string, log *slog.Logger) error {
	before := media.ChosenRecordingsDir(in.DataDir)
	if err := chooseRecordings(in.DataDir, dir); err != nil {
		return err
	}
	cams, err := db.Cameras(ctx)
	if err == nil {
		in.Dir, in.Fixed = media.ChosenRecordingsDir(in.DataDir), false
		err = media.SetupRecordingDisk(ctx, db, in, cams, log)
	}
	if err != nil {
		if perr := media.ChooseRecordingsDir(in.DataDir, before); perr != nil {
			log.Warn("cannot put back the recordings folder chosen before", "err", perr)
		}
		return fmt.Errorf("cannot make the recordings folder a recording disk: %w", err)
	}
	return nil
}

// chooseRecordings saves the recordings folder picked at first-run setup.
func chooseRecordings(dataDir, dir string) error {
	if dir != "" && !filepath.IsAbs(dir) {
		return fmt.Errorf("give the recordings folder's full path, such as %s", exampleFolder())
	}
	if hasControl(dir) {
		return errors.New("the recordings folder's name can't hold a line break or other control character")
	}
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	err := media.ChooseRecordingsDir(dataDir, dir)
	if err != nil && errors.Is(err, os.ErrPermission) {
		if hint := grantFolderHint(dir); hint != "" {
			return fmt.Errorf("%w. %s", err, hint)
		}
	}
	return err
}

func exampleFolder() string {
	if runtime.GOOS == "windows" {
		return `D:\Amax VMS Recordings`
	}
	return "/mnt/video/amaxvms-recordings"
}
