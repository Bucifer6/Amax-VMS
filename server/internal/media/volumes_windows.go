package media

import (
	"os"

	"golang.org/x/sys/windows"
)

const recordingsFolderName = "Amax VMS Recordings"

func volumes() []Volume {
	var out []Volume
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	sys := os.Getenv("SystemDrive") // such as C:
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		root := letter + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(p) != windows.DRIVE_FIXED {
			continue
		}
		label := "Local Disk"
		name := make([]uint16, windows.MAX_PATH+1)
		if windows.GetVolumeInformation(p, &name[0], uint32(len(name)), nil, nil, nil, nil, 0) == nil {
			if n := windows.UTF16ToString(name); n != "" {
				label = n
			}
		}
		out = append(out, Volume{Path: root, Label: label + " (" + letter + ":)", System: letter+":" == sys})
	}
	return out
}
