package media

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// probeFile is the file a disk probe writes, syncs and removes in each
// recording disk's folder, to see that the disk takes writes.
const probeFile = ".amaxvms-probe"

// probeSize is how much a disk probe writes.
const probeSize = 4 << 10

// volumeSpace is the size and free space of the volume holding a folder,
// and whether it is mounted read-only.
type volumeSpace struct {
	Total, Free uint64
	ReadOnly    bool
}

// diskFS is the file calls a disk probe makes, which tests replace.
type diskFS interface {
	Lstat(name string) (fs.FileInfo, error)
	Stat(name string) (fs.FileInfo, error)
	MkdirAll(dir string) error
	ReadMarker(dir string) (Marker, error)
	WriteMarker(dir string, m Marker) error
	Space(dir string) (volumeSpace, error)
	// WriteProbe creates probeFile in dir, writes probeSize random bytes
	// to it, syncs, closes and removes it.
	WriteProbe(dir string) error
}

// osDiskFS is diskFS on the real file system.
type osDiskFS struct{}

func (osDiskFS) Lstat(name string) (fs.FileInfo, error) { return os.Lstat(name) }
func (osDiskFS) Stat(name string) (fs.FileInfo, error)  { return os.Stat(name) }
func (osDiskFS) MkdirAll(dir string) error              { return os.MkdirAll(dir, 0o700) }
func (osDiskFS) ReadMarker(dir string) (Marker, error)  { return ReadMarker(dir) }
func (osDiskFS) WriteMarker(dir string, m Marker) error { return WriteMarker(dir, m) }
func (osDiskFS) Space(dir string) (volumeSpace, error)  { return volumeStat(dir) }

func (osDiskFS) WriteProbe(dir string) (err error) {
	b := make([]byte, probeSize)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	name := filepath.Join(dir, probeFile)
	f, err := os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if rerr := os.Remove(name); err == nil && rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		err = rerr
	}
	return err
}

// classifyDiskErr gives the state and reason of a disk whose probe met
// err (section 4.1 of docs/product/recording-disks-design.md). An error
// it does not know is a read or write error.
func classifyDiskErr(err error) (state, reason string) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return DiskOffline, ReasonMissingFolder
	case errors.Is(err, fs.ErrPermission):
		return DiskNoAccess, ReasonNoAccess
	}
	if state, reason, ok := classifyErrno(err); ok {
		return state, reason
	}
	return DiskError, ReasonIOError
}
