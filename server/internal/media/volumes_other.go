//go:build !linux && !darwin && !windows

package media

const recordingsFolderName = "amaxvms-recordings"

func volumes() []Volume { return []Volume{{Path: "/", System: true}} }
