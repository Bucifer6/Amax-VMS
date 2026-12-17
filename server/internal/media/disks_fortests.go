package media

import (
	"context"
	"time"
)

// DiskHooks replace what the recording disks read from the computer, so
// that tests in other packages (the end-to-end test of recording disks in
// api, section 16.6 of docs/product/recording-disks-design.md) can drive
// them. The server never sets them.
type DiskHooks struct {
	// Now is the disks' clock; nil keeps time.Now.
	Now func() time.Time
	// Space gives a folder's total and free space; ok false reads the
	// disk's own. Nil reads every disk's own.
	Space func(dir string) (total, free uint64, ok bool)
	// WriteProbe fails a folder's write probe with the error it returns;
	// nil, or a nil error, writes the probe file as usual.
	WriteProbe func(dir string) error
}

// hookedFS is diskFS with DiskHooks' space and write probe.
type hookedFS struct {
	diskFS
	h DiskHooks
}

func (f hookedFS) Space(dir string) (volumeSpace, error) {
	if f.h.Space != nil {
		if total, free, ok := f.h.Space(dir); ok {
			return volumeSpace{Total: total, Free: free}, nil
		}
	}
	return f.diskFS.Space(dir)
}

func (f hookedFS) WriteProbe(dir string) error {
	if f.h.WriteProbe != nil {
		if err := f.h.WriteProbe(dir); err != nil {
			return err
		}
	}
	return f.diskFS.WriteProbe(dir)
}

// SetHooksForTests makes the disks read the clock, free space and write
// probes through h, and run plan passes in ctx. Call it before Start, or
// instead of Start with ProbeForTests, PlanForTests and UpkeepForTests,
// which run each step when the test says.
func (d *Disks) SetHooksForTests(ctx context.Context, h DiskHooks) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if h.Now != nil {
		d.now = h.Now
	}
	d.fs = hookedFS{diskFS: osDiskFS{}, h: h}
	d.plan.ctx = ctx
}

// ProbeForTests reads the disk list and probes every disk once, as Start
// does every 10 seconds.
func (d *Disks) ProbeForTests(ctx context.Context) {
	if err := d.reload(ctx); err != nil {
		d.log.Warn("cannot read the recording disks", "err", err)
	}
	d.probeRound(ctx)
}

// PlanForTests runs one plan pass now (section 3.4).
func (d *Disks) PlanForTests(ctx context.Context) { d.planPass(ctx) }

// UpkeepForTests runs one turn of every disk's upkeep (the guard, the
// unreadable check, retention and the scan, as due) at wall time wall,
// mono after the upkeep began on a clock that never jumps, and waits for
// it to end.
func (d *Disks) UpkeepForTests(ctx context.Context, wall time.Time, mono time.Duration) {
	d.upkeepTurn(ctx, wall, mono).Wait()
}

// SetSystemFoldersForTests replaces the system folders a new recording
// disk can't be in (on Linux /tmp is one, where tests make their
// folders), until restore is called.
func SetSystemFoldersForTests(dirs []string) (restore func()) {
	old := systemFolders
	systemFolders = func() []string { return dirs }
	return func() { systemFolders = old }
}

// ReadOnlyErrorForTests is the error the system gives for a write to a
// read-only disk (EROFS; ERROR_WRITE_PROTECT on Windows), for a
// DiskHooks.WriteProbe that makes a disk read-only.
func ReadOnlyErrorForTests() error { return errReadOnlyDisk }
