package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Recording disks added at the server computer itself, by an
// administrator of that computer (section 14 of
// docs/product/recording-disks-design.md): "amaxvms add-disk" and the
// Admin Tool's Recording disks. They can do what the server, which runs
// with the least rights, can't: make a folder where only an
// administrator may, and give it to the server's account. They act only
// on a folder an administrator typed or clicked, and only after the same
// folder rules the server's own Add applies (media.CheckRecordingFolder).
// "amaxvms disks" lists the disks, for support.

// diskService is what the disk tools need from the service.
type diskService interface {
	// GiveFolder gives a recording disk's folder, and everything in it,
	// to the service's account.
	GiveFolder(dir string) error
	// Own gives a file the tool wrote, such as the database's, to the
	// service's account.
	Own(path string) error
	// Account is the account the service runs as.
	Account() media.ServiceAccount
}

// diskTool adds, gives and lists the recording disks of the server whose
// data folder is dataDir.
type diskTool struct {
	dataDir string
	svc     diskService
	// inUse is the folder the server records into (the -recordings
	// folder, else the one the recordings-folder file names, else
	// <data>/recordings), and fixed whether -recordings names it.
	inUse string
	fixed bool
	// wait is how long each look at a folder may take: a network folder
	// that hangs gives not_connected rather than holding the tool up.
	wait time.Duration
}

// systemDirs, when set (in tests), stand for the folders the operating
// system keeps for itself, which the tools never give the service's
// account, nor anything in them; nil uses media's list, the one the
// server's own Add uses. The data folder may be in one (/var/lib/amaxvms,
// ProgramData).
var systemDirs []string

// toolActor is who the audit log says added a disk with a tool, as the
// Admin Tool's restore and reset-password say.
const toolActor = "server computer"

// toolFolderWait is how long the tools wait for a folder to answer.
const toolFolderWait = 10 * time.Second

// newDiskTool is the disk tools for the service's settings c.
func newDiskTool(svc diskService, c serviceConfig) diskTool {
	t := diskTool{dataDir: c.DataDir, svc: svc, wait: toolFolderWait}
	if flagRec := parseServiceArgs(c.Exe, c.args).RecordingsDir; flagRec != "" {
		t.inUse, t.fixed = flagRec, true
	} else if c.RecordingsDir != "" {
		t.inUse = c.RecordingsDir
	} else {
		t.inUse = filepath.Join(c.DataDir, "recordings")
	}
	if a, err := filepath.Abs(t.inUse); err == nil {
		t.inUse = a
	}
	return t
}

// waitAtMost runs f, waiting at most d: a folder that does not answer in time
// is media.ErrNoAnswer. f may go on in the background.
func waitAtMost[T any](ctx context.Context, d time.Duration, f func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f()
		done <- result{v, err}
	}()
	t := time.NewTimer(d)
	defer t.Stop()
	var zero T
	select {
	case r := <-done:
		return r.v, r.err
	case <-t.C:
		return zero, fmt.Errorf("%w within %s", media.ErrNoAnswer, d)
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// grantNeeded means the tool can't give the folder to the server's
// account (a network folder, or a disk with no owners of its own):
// Grant says what an administrator does instead.
type grantNeeded struct{ Grant media.Grant }

func (e *grantNeeded) Error() string {
	if e.Grant.Command != "" {
		return e.Grant.Text + "\n  " + e.Grant.Command
	}
	return e.Grant.Text
}

// toolAdd is a folder to add as a recording disk.
type toolAdd struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	// Adopt takes over the recordings of another server in the folder.
	Adopt bool `json:"adopt"`
}

// toolAdded is what diskTool.add did.
type toolAdded struct {
	Disk store.RecordingDisk
	// Given: the folder was a listed disk already (one waiting for
	// access), and was only made and given to the server's account.
	Given bool
	// Adopted is the other server whose recordings were taken over.
	Adopted string
}

// folderLook is what the tool finds at a folder.
type folderLook struct {
	exists, isDir, parent bool
	marker                media.Marker
}

// lookAt looks at dir: whether it is there, and its marker.
func lookAt(dir string) (folderLook, error) {
	var l folderLook
	fi, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		_, perr := os.Stat(filepath.Dir(dir))
		l.parent = perr == nil
		return l, nil
	case err != nil:
		return l, err
	}
	l.exists, l.isDir, l.parent = true, fi.IsDir(), true
	if l.isDir {
		m, err := media.ReadMarker(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, media.ErrBadMarker) {
			return l, err
		}
		l.marker = m
	}
	return l, nil
}

// readInstallID is the server's id, without making one: "" when the
// server has not made it yet (it then fills in the marker itself).
func readInstallID(dataDir string) string {
	b, err := os.ReadFile(filepath.Join(dataDir, "install.id"))
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if len(id) < 8 {
		return ""
	}
	return id
}

// Refusals of the tools before the server has listed its disks.
var (
	// errNotStarted: the database lists no recording disk yet (one from
	// before recording disks, or a server that has not started since
	// the upgrade). The server lists the folder in use as its first disk
	// when it starts only while it lists none, so a disk added before
	// that would take its place.
	errNotStarted = errors.New("the server has not listed its recording disks yet: start it once (it lists the folder it records into as its first disk), then add the disk")
	// errNotSetUp: first-run setup, which chooses the first disk's
	// folder, is not done yet.
	errNotSetUp = errors.New("finish the server's first-run setup in the app first, as it chooses the first recording disk; then add more disks")
)

// folderWrongDisk is the refusal of a listed disk's folder where another
// disk is connected (its marker names another disk), as the disk list
// calls that state.
const folderWrongDisk = "wrong_disk"

// knownOrigin reports whether a disk's folder is one an earlier version
// may have recorded into, whose marker may have no ids.
func knownOrigin(o string) bool {
	return o == store.DiskFirst || o == store.DiskFlag || o == store.DiskSetup
}

// notConnected is the refusal of a folder that does not answer, or whose
// disk can't be found.
func notConnected(format string, args ...any) error {
	return &media.FolderError{Code: media.FolderNotConnected, Msg: fmt.Sprintf(format, args...)}
}

// open opens the server's database. Close it with the function it
// returns, which gives the database's files, which the tool may have
// made as an administrator, to the service's account, as reset-password
// does: all of them after a change (write), else the journal files it
// made (while the server runs they are its already).
func (t diskTool) open(write bool) (*store.Store, func(), error) {
	files := []string{"amaxvms.db", "amaxvms.db-wal", "amaxvms.db-shm"}
	had := map[string]bool{}
	for _, name := range files {
		had[name] = !write && fileExists(filepath.Join(t.dataDir, name))
	}
	db, err := openExisting(t.dataDir)
	if err != nil {
		return nil, nil, err
	}
	return db, func() {
		db.Close()
		for _, name := range files {
			if p := filepath.Join(t.dataDir, name); !had[name] && fileExists(p) {
				_ = t.svc.Own(p)
			}
		}
	}, nil
}

// add adds the folder a.Path as a recording disk (section 14.1): it checks
// it with the folder rules (New, or Give, which keeps the rules on the
// path, for a listed folder or one whose marker says it is this
// server's), refuses one on the same disk as a listed disk, makes it,
// lists it (origin tool, waiting for access until the server's probe
// finds it can write there), marks it and gives it to the server's
// account. A folder that is a listed disk already (one waiting for
// access) is only made, marked and given. On a network folder or a disk
// with no owners of its own, which the tool can't give, it returns a
// *grantNeeded, unless the disk's mount makes every file the server's
// account's already (uid= on exFAT, FAT, NTFS or a CIFS share). Until
// the server has listed its first disk it returns errNotStarted, and
// for a new disk before first-run setup errNotSetUp. Other refusals are
// *media.FolderError.
//
// The running server reads the disk list every 10 seconds; it then
// checks that the new disk does not share its space with a listed one
// (the write-and-delete test, which needs the other disks' upkeep held,
// as only the server can) and records onto it.
func (t diskTool) add(ctx context.Context, a toolAdd) (toolAdded, error) {
	dir := strings.TrimSpace(a.Path)
	if hasControl(dir) {
		return toolAdded{}, &media.FolderError{Code: media.FolderBadPath, Why: media.WhyControl, Msg: "the folder's path holds a control character, such as a line break"}
	}
	if !filepath.IsAbs(dir) {
		return toolAdded{}, &media.FolderError{Code: media.FolderBadPath, Why: media.WhyRelative, Msg: "give the folder's full path"}
	}
	dir = filepath.Clean(dir)
	if runtime.GOOS == "windows" && media.MappedDrive(dir) {
		return toolAdded{}, &media.FolderError{Code: media.FolderNotConnected, Why: media.WhyMappedDrive,
			Msg: fmt.Sprintf("the server can't use the drive letter %s, which is a network drive or can't be seen by the service; give the folder's full network path (\\\\server\\share\\folder) instead", filepath.VolumeName(dir))}
	}
	db, done, err := t.open(true)
	if err != nil {
		return toolAdded{}, err
	}
	defer done()
	rows, err := db.RecordingDisks(ctx)
	if err != nil {
		return toolAdded{}, err
	}
	adopted, err := db.AdoptedServers(ctx)
	if err != nil {
		return toolAdded{}, err
	}
	if len(rows) == 0 {
		return toolAdded{}, errNotStarted
	}
	var listed *store.RecordingDisk
	var others []store.RecordingDisk
	for i, r := range rows {
		if store.SameDiskPath(r.Path, dir) {
			listed = &rows[i]
		} else {
			others = append(others, r)
		}
	}
	if listed == nil {
		// A second disk before setup would stop setup choosing the
		// first one's folder.
		set, err := db.HasUsers(ctx)
		if err != nil {
			return toolAdded{}, err
		}
		if !set {
			return toolAdded{}, errNotSetUp
		}
	}

	look, err := waitAtMost(ctx, t.wait, func() (folderLook, error) { return lookAt(dir) })
	switch {
	case errors.Is(err, media.ErrNoAnswer):
		return toolAdded{}, notConnected("the folder %s did not answer; check that its disk is connected", dir)
	case err != nil:
		return toolAdded{}, err
	case look.exists && !look.isDir:
		return toolAdded{}, &media.FolderError{Code: media.FolderBadPath, Why: media.WhySystem, Msg: fmt.Sprintf("%s is a file, not a folder", dir)}
	}
	// A listed disk found at another folder: the server moves it there
	// when the folder is added in the app, as it knows whether the disk
	// is still connected at its own folder.
	if look.marker.Disk != "" {
		for _, r := range others {
			if r.UID == look.marker.Disk {
				return toolAdded{}, &media.FolderError{Code: media.FolderAlreadyAdded, DiskID: r.ID,
					Msg: fmt.Sprintf("that folder holds %s, which is listed at %s; if the disk has moved, add the folder in the app (Server settings › Recording disks), which moves the disk there", r.Label, r.Path)}
			}
		}
		// A listed disk's folder where another disk is connected: its
		// recordings are not this disk's, so the marker is not rewritten.
		if listed != nil && look.marker.Disk != listed.UID {
			return toolAdded{}, &media.FolderError{Code: folderWrongDisk, DiskID: listed.ID,
				Msg: fmt.Sprintf("a different disk is connected at %s, the folder of %s; connect %s there again, or sort it out in the app (Server settings › Recording disks)", dir, listed.Label, listed.Label)}
		}
	}

	serverID := readInstallID(t.dataDir)
	exe, _ := os.Executable()
	env := media.FolderEnv{DataDir: t.dataDir, ServerID: serverID, Adopted: adopted, Disks: others, Adopt: a.Adopt, SystemFolders: systemDirs}
	if exe != "" {
		env.ProgramDir = filepath.Dir(exe)
	}
	// The tool runs as an administrator and gives the folder away, so
	// the rules on the path always apply, even to a listed folder: the
	// database, which the server's account can write, may name any
	// folder. Only a folder marked as this server's (or as the listed
	// disk's) may hold recordings already. A listed folder with no
	// marker was never checked by an administrator: the server may not
	// have been able to read it when the app added it, so what it holds
	// is checked as for a new folder.
	mode := media.CheckNew
	marked := listed != nil && look.marker.Disk != "" && look.marker.Disk == listed.UID
	if marked || env.ModeFor(dir, look.marker) == media.CheckKnown {
		mode = media.CheckGive
	}
	if _, err := waitAtMost(ctx, t.wait, func() (struct{}, error) { return struct{}{}, media.CheckRecordingFolder(dir, env, mode) }); err != nil {
		if errors.Is(err, media.ErrNoAnswer) {
			return toolAdded{}, notConnected("the folder %s did not answer; check that its disk is connected", dir)
		}
		return toolAdded{}, err
	}
	if !look.exists && !look.parent {
		return toolAdded{}, notConnected("the folder above %s can't be found; check that its disk is connected", dir)
	}
	other := look.marker.Server != "" && look.marker.Server != serverID && !slices.Contains(adopted, look.marker.Server)
	if other && !a.Adopt {
		return toolAdded{}, &media.FolderError{Code: media.FolderForeign, Server: look.marker.Server,
			Msg: fmt.Sprintf("that folder holds recordings from another Amax VMS server (%s); add it with -adopt to take them over", look.marker.Server)}
	}

	// One disk per space (D10): a volume id shared with a listed disk.
	at := dir
	if !look.exists {
		at = filepath.Dir(dir)
	}
	vol, err := waitAtMost(ctx, t.wait, func() (media.VolumeInfo, error) { return media.VolumeOf(at) })
	if err != nil && errors.Is(err, media.ErrNoAnswer) {
		return toolAdded{}, notConnected("the folder %s did not answer; check that its disk is connected", dir)
	}
	if len(vol.IDs) > 0 {
		for _, r := range others {
			o, err := waitAtMost(ctx, t.wait, func() (media.VolumeInfo, error) { return media.VolumeOf(r.Path) })
			if err == nil && vol.SharesWith(o) {
				return toolAdded{}, &media.FolderError{Code: media.FolderSameDisk, DiskID: r.ID,
					Msg: fmt.Sprintf("that folder is on the same disk as %s; pick a folder on another disk", r.Label)}
			}
		}
	}

	acct := t.svc.Account()
	g := media.GrantFor(dir, vol, acct)
	give := g.Kind == media.GrantCommand
	// A disk whose mount sets every file's owner (exFAT, FAT, NTFS, a
	// CIFS share: the mount kinds) mounted with the server's account as
	// owner: what the tool makes there is the account's too. A network
	// share that keeps real owners (NFS) is not: the folder and marker
	// made here would be root's, or nobody's.
	forced := g.Kind == media.GrantMount && accountOwns(acct, at)
	if !give && !forced {
		return toolAdded{}, &grantNeeded{Grant: g}
	}

	uid := ""
	switch {
	case listed != nil:
		uid = listed.UID
	case store.ValidDiskUID(look.marker.Disk):
		uid = look.marker.Disk
	default:
		if uid, err = store.NewDiskUID(); err != nil {
			return toolAdded{}, err
		}
	}
	out := toolAdded{Given: listed != nil}
	if other {
		out.Adopted = look.marker.Server
	}
	if !look.exists {
		if _, err := waitAtMost(ctx, t.wait, func() (struct{}, error) { return struct{}{}, os.MkdirAll(dir, 0o750) }); err != nil {
			return toolAdded{}, notConnected("the folder %s can't be made: %v", dir, err)
		}
		if forced && !accountOwns(acct, dir) {
			os.Remove(dir)
			return toolAdded{}, &grantNeeded{Grant: g}
		}
	}
	if listed == nil {
		// Listed first, with the other server's id in the same step, so
		// it is never lost from both the marker and the database. It
		// waits for access until the server's probe finds it can write
		// there: if this tool stops before it gives the folder, the
		// server makes and marks it once an administrator has.
		row := store.RecordingDisk{UID: uid, Path: dir, Label: strings.TrimSpace(a.Label), Mode: store.DiskRecord, Origin: store.DiskTool,
			FSType: vol.FSType, Network: vol.Network, AwaitAccess: true}
		if err := db.AddAppDisk(ctx, &row, out.Adopted, toolActor, "local"); err != nil {
			if errors.Is(err, store.ErrDiskTaken) {
				return toolAdded{}, &media.FolderError{Code: media.FolderAlreadyAdded, Msg: "that folder is a recording disk already"}
			}
			return toolAdded{}, err
		}
		out.Disk = row
	} else {
		if out.Adopted != "" {
			if err := db.AdoptForDisk(ctx, *listed, out.Adopted, toolActor, "local"); err != nil {
				return toolAdded{}, err
			}
		}
		out.Disk = *listed
	}
	m := media.Marker{Server: serverID, Disk: uid}
	if m.Server == "" {
		m.Server = look.marker.Server
	}
	if _, err := waitAtMost(ctx, t.wait, func() (struct{}, error) { return struct{}{}, media.WriteMarker(dir, m) }); err != nil {
		return out, fmt.Errorf("the disk is listed, but its folder can't be marked: %w", err)
	}
	if give {
		if err := t.svc.GiveFolder(dir); err != nil {
			return out, fmt.Errorf("the disk is listed, but its folder can't be given to the server's account: %w", err)
		}
		// A folder that was the account's already is left as it is, but
		// for the marker the tool has just written.
		_ = t.svc.Own(filepath.Join(dir, media.RecordingsMarker))
	}
	return out, nil
}

// toolDisk is a recording disk as the tools list it.
type toolDisk struct {
	ID     int64  `json:"id"`
	Label  string `json:"label"`
	Path   string `json:"path"`
	Mode   string `json:"mode"`
	Origin string `json:"origin"`
	// InUse: the folder the server records into when it has no other
	// disk (named by -recordings or the recordings-folder file); Fixed:
	// -recordings names it.
	InUse bool `json:"in_use"`
	Fixed bool `json:"fixed"`
	// State is what the tool finds now: ok, waiting (for access),
	// not_connected or wrong_disk; Detail says more.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// OfflineSince is since when the server last found it not connected
	// or failing.
	OfflineSince *time.Time `json:"offline_since,omitempty"`
	// SpaceChecked: the server has checked it shares its space with no
	// other disk (a disk added with a tool takes recordings from then).
	SpaceChecked bool   `json:"space_checked"`
	Total        uint64 `json:"total"`
	Free         uint64 `json:"free"`
	// RecordingsBytes, Oldest and Newest are the server's last count of
	// the recordings on it.
	RecordingsBytes int64      `json:"recordings_bytes"`
	Oldest          *time.Time `json:"oldest,omitempty"`
	Newest          *time.Time `json:"newest,omitempty"`
	// Grant says how to let the server write to a disk waiting for
	// access.
	Grant *media.Grant `json:"grant,omitempty"`
}

// list lists the recording disks, each with what the tool finds at its
// folder now (each look waits at most t.wait) and the server's last
// count of its recordings. It changes nothing.
func (t diskTool) list(ctx context.Context) ([]toolDisk, error) {
	db, done, err := t.open(false)
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := db.RecordingDisks(ctx)
	if err != nil {
		return nil, err
	}
	paths, err := db.DiskPaths(ctx)
	if err != nil {
		return nil, err
	}
	acct := t.svc.Account()
	out := make([]toolDisk, len(rows))
	looks := make([]func(), len(rows))
	for i, r := range rows {
		d := toolDisk{ID: r.ID, Label: r.Label, Path: r.Path, Mode: r.Mode, Origin: r.Origin, OfflineSince: r.OfflineSince,
			SpaceChecked: r.SpaceChecked != nil || knownOrigin(r.Origin), State: "ok"}
		d.InUse = store.SameDiskPath(r.Path, t.inUse)
		d.Fixed = d.InUse && t.fixed
		for _, p := range paths {
			if p.DiskID != r.ID || p.Files == 0 {
				continue
			}
			d.RecordingsBytes += p.Bytes
			if !p.Oldest.IsZero() && (d.Oldest == nil || p.Oldest.Before(*d.Oldest)) {
				o := p.Oldest
				d.Oldest = &o
			}
			if !p.Newest.IsZero() && (d.Newest == nil || p.Newest.After(*d.Newest)) {
				n := p.Newest
				d.Newest = &n
			}
		}
		out[i] = d
		looks[i] = func() {
			d := &out[i]
			type found struct {
				look  folderLook
				space media.Disk
				err   error
			}
			f, err := waitAtMost(ctx, t.wait, func() (found, error) {
				var f found
				f.look, f.err = lookAt(r.Path)
				if f.err == nil && f.look.exists {
					f.space, _ = media.DiskSpace(r.Path)
				}
				return f, nil
			})
			switch {
			case err != nil:
				d.State, d.Detail = "not_connected", "its folder did not answer"
			case f.err != nil && errors.Is(f.err, fs.ErrPermission):
				d.State, d.Detail = "not_connected", "its folder can't be read"
			case f.err != nil:
				d.State, d.Detail = "not_connected", f.err.Error()
			case r.AwaitAccess:
				d.State, d.Detail = "waiting", "the server can't write to its folder yet"
				g := media.GrantFor(r.Path, media.VolumeInfo{FSType: r.FSType, Network: r.Network}, acct)
				d.Grant = &g
			case !f.look.exists:
				d.State, d.Detail = "not_connected", "its folder can't be found"
			case f.look.marker.Disk != "" && f.look.marker.Disk != r.UID:
				d.State, d.Detail = "wrong_disk", "a different disk is connected at its folder"
			case f.look.marker.Disk == "" && !knownOrigin(r.Origin) && !fileExists(filepath.Join(r.Path, media.RecordingsMarker)):
				d.State, d.Detail = "not_connected", "its folder has no "+media.RecordingsMarker+" file"
			}
			d.Total, d.Free = f.space.Total, f.space.Free
		}
	}
	// Each disk is looked at on its own, so one that hangs holds up only
	// its own line.
	waits := make(chan struct{}, len(looks))
	for _, l := range looks {
		go func() {
			l()
			waits <- struct{}{}
		}()
	}
	for range looks {
		<-waits
	}
	return out, nil
}

// addDisk is "amaxvms add-disk [-data dir] [-label name] [-adopt] <folder>".
func addDisk(args []string) error {
	fl := flag.NewFlagSet("add-disk", flag.ExitOnError)
	data := fl.String("data", "", "data directory (default: the installed server's)")
	label := fl.String("label", "", "the disk's name in the app (default: Disk and its number)")
	adopt := fl.Bool("adopt", false, "take over the recordings of another Amax VMS server found in the folder")
	fl.Usage = func() {
		fmt.Fprintln(fl.Output(), "Usage: amaxvms add-disk [-data folder] [-label name] [-adopt] <folder>")
		fmt.Fprintln(fl.Output(), "Adds a folder, usually on another disk, as a recording disk: makes it, marks it and gives it to the server's account. Run it as an administrator. With a folder the server already lists but can't write to, it only gives it to the server's account.")
		fl.PrintDefaults()
	}
	fl.Parse(args)
	if fl.NArg() != 1 {
		fl.Usage()
		return errors.New("give one folder")
	}
	if err := checkAdmin(); err != nil {
		return fmt.Errorf("adding a recording disk needs an administrator of this computer: run it with sudo, or on Windows from a command prompt opened with Run as administrator (%v)", err)
	}
	t := cliDiskTool(*data)
	got, err := t.add(context.Background(), toolAdd{Path: fl.Arg(0), Label: *label, Adopt: *adopt})
	var g *grantNeeded
	if errors.As(err, &g) {
		fmt.Println(g.Error())
		os.Exit(2)
	}
	if err != nil {
		return err
	}
	switch {
	case got.Given:
		fmt.Printf("%s at %s is the server's now. The server records onto it within a minute.\n", got.Disk.Label, got.Disk.Path)
	default:
		fmt.Printf("Added %s at %s. The server records onto it within a minute.\n", got.Disk.Label, got.Disk.Path)
	}
	if got.Adopted != "" {
		fmt.Printf("Its recordings from server %s are this server's now.\n", got.Adopted)
	}
	return nil
}

// cliDiskTool is the disk tools for the command line: for the installed
// service's data folder, or data.
func cliDiskTool(data string) diskTool {
	c := parseServiceArgs("", nil)
	if exe, args, err := (systemService{}).Definition(); err == nil {
		c = serviceSettings(exe, args)
	}
	if data != "" && !store.SameDiskPath(data, c.DataDir) {
		c = serviceConfig{DataDir: data, RecordingsDir: media.ChosenRecordingsDir(data)}
	}
	return newDiskTool(systemService{}, c)
}

// listDisks is "amaxvms disks [-data dir] [-json]".
func listDisks(args []string) error {
	fl := flag.NewFlagSet("disks", flag.ExitOnError)
	data := fl.String("data", "", "data directory (default: the installed server's)")
	asJSON := fl.Bool("json", false, "print the list as JSON")
	fl.Usage = func() {
		fmt.Fprintln(fl.Output(), "Usage: amaxvms disks [-data folder] [-json]")
		fmt.Fprintln(fl.Output(), "Lists the recording disks: each one's folder, what is found there now, its free space and the server's last count of its recordings. It changes nothing.")
		fl.PrintDefaults()
	}
	fl.Parse(args)
	disks, err := cliDiskTool(*data).list(context.Background())
	if errors.Is(err, os.ErrPermission) {
		return errors.New("permission denied: listing the recording disks needs an administrator of this computer; run it with sudo, or on Windows from a command prompt opened with Run as administrator")
	}
	if err != nil {
		return err
	}
	return printDisks(os.Stdout, disks, *asJSON)
}

// printDisks writes the disk list as a table, or as JSON.
func printDisks(w io.Writer, disks []toolDisk, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"disks": disks})
	}
	if len(disks) == 0 {
		fmt.Fprintln(w, "There are no recording disks yet: the server lists its first when it starts.")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tDISK\tFOLDER\tSTATE\tFREE\tRECORDINGS")
	for _, d := range disks {
		state := diskStateText(d)
		free := "-"
		if d.Total > 0 {
			free = size(d.Free) + " of " + size(d.Total)
		}
		rec := "-"
		if d.RecordingsBytes > 0 {
			rec = size(uint64(d.RecordingsBytes))
			if d.Oldest != nil && d.Newest != nil {
				rec += fmt.Sprintf(" (%s to %s)", d.Oldest.Local().Format("2006-01-02"), d.Newest.Local().Format("2006-01-02"))
			}
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Label, d.Path, state, free, rec)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, d := range disks {
		if d.Grant != nil {
			fmt.Fprintf(w, "\n%s: %s\n", d.Label, d.Grant.Text)
			if d.Grant.Command != "" {
				fmt.Fprintf(w, "  %s\n", d.Grant.Command)
			}
		}
	}
	return nil
}

// diskStateText says in words what a disk's line in the list shows.
func diskStateText(d toolDisk) string {
	var parts []string
	switch d.State {
	case "ok":
		parts = append(parts, "connected")
	case "waiting":
		parts = append(parts, "waiting for access")
	case "wrong_disk":
		parts = append(parts, "another disk is connected there")
	default:
		parts = append(parts, "not connected")
		if d.Detail != "" {
			parts[0] += " (" + d.Detail + ")"
		}
	}
	if d.InUse {
		parts = append(parts, "in use")
	}
	if d.Fixed {
		parts = append(parts, "set by -recordings")
	}
	if d.Mode == store.DiskDrain {
		parts = append(parts, "takes no new recordings")
	} else if !d.SpaceChecked && d.State == "ok" {
		parts = append(parts, "the server checks it before it records there")
	}
	if d.OfflineSince != nil && d.State == "ok" {
		parts = append(parts, "the server last found it not connected at "+d.OfflineSince.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, ", ")
}

// size is a number of bytes in words, as the Admin Tool shows it.
func size(b uint64) string {
	switch {
	case b >= 1e12:
		return fmt.Sprintf("%.2f TB", float64(b)/1e12)
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	}
	return fmt.Sprintf("%d KB", max(1, (b+500)/1000))
}
