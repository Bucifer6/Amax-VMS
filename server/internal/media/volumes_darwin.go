package media

import (
	"os"
	"path/filepath"
)

const recordingsFolderName = "Amax VMS Recordings"

func volumes() []Volume {
	out := []Volume{{Path: "/", Label: "System disk", System: true}}
	root, _ := os.Stat("/")
	ents, _ := os.ReadDir("/Volumes")
	for _, e := range ents {
		p := filepath.Join("/Volumes", e.Name())
		// The system disk appears here too, as a link to /.
		if info, err := os.Stat(p); err != nil || !info.IsDir() || os.SameFile(info, root) {
			continue
		}
		out = append(out, Volume{Path: p, Label: e.Name()})
	}
	return out
}
