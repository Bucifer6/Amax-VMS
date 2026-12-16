package media

import (
	"regexp"
	"strings"
)

// colourCode matches the terminal colour codes MediaMTX writes when its
// output looks like a terminal.
var colourCode = regexp.MustCompile("\x1b\\[[0-9;]*m")

// recorderErrLine matches an error MediaMTX's recorder logs for a path
// (MediaMTX v1.22.1, internal/recorder: "[path <name>] [recorder] ..."
// at level ERR), after the date and time.
var recorderErrLine = regexp.MustCompile(`(?:^|\s)ERR \[path ([^\]\s]+)\] \[recorder\] (.*)$`)

// RecorderError reads a line of MediaMTX's output (section 4.3 of
// docs/product/recording-disks-design.md). For an error its recorder
// logged, such as
//
//	2026/12/16 10:00:00 ERR [path cam12_hi] [recorder] open /mnt/video2/…: permission denied
//
// it returns the stream's path and the message; ok is false for any
// other line. Colour codes are ignored.
func RecorderError(line string) (path, msg string, ok bool) {
	if !strings.Contains(line, "[recorder]") {
		return "", "", false
	}
	m := recorderErrLine.FindStringSubmatch(colourCode.ReplaceAllString(line, ""))
	if m == nil {
		return "", "", false
	}
	return m[1], strings.TrimSpace(m[2]), true
}

// fileOpError matches an error of a call on a file or folder as Go writes
// it (*fs.PathError: "<op> <path>: <error>"), which is how MediaMTX's
// recorder reports a segment it could not make, write or close (MediaMTX
// v1.22.1, internal/recorder/format_fmp4_segment.go: os.MkdirAll,
// os.Create, then writes, seeks and reads on the file).
var fileOpError = regexp.MustCompile(`^(?:open|mkdir|write|read|seek|close|sync|fsync|stat|lstat|truncate|remove|rename) \S.*: \S`)

// WriteFailure reports whether msg, an error MediaMTX's recorder logged
// (RecorderError), is a failure to write the recording's file: only those
// say something about the disk (section 4.3). Its other errors are the
// camera's or the codec's, such as "unable to extract DTS: …",
// "MPEG-4 Video streams with B-frames are not supported (yet)", "invalid
// AC-3 frame: …" or "reached maximum part size", which the recorder logs
// the same way and after which it starts again every 2 seconds.
func WriteFailure(msg string) bool {
	return fileOpError.MatchString(msg)
}
