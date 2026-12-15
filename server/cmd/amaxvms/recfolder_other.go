//go:build !linux && !darwin

package main

import (
	"io"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

// chosenRecordings returns the recordings folder picked at first-run
// setup, both as shown and as the folder install gives the service's
// account. On Windows that is safe: the folder is given only when the
// service moves off LocalSystem, which wrote the choice itself; later a
// folder the service had already is never given again (newFolders).
func chosenRecordings(dataDir string, _ io.Writer) (shown, give string) {
	d := media.ChosenRecordingsDir(dataDir)
	return d, d
}
