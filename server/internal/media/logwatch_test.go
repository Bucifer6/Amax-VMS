package media

import "testing"

// The lines MediaMTX v1.22.1 writes (internal/logger: the date and time,
// the level, then the path's and the recorder's prefixes), plain and, when
// its output is a terminal, with gookit/color's codes.
func TestRecorderErrorLines(t *testing.T) {
	const colourTime = "\x1b[90m2026/12/16 10:00:00 \x1b[0m"
	const colourErr = "\x1b[97;41mERR\x1b[0m"
	cases := []struct {
		line, path, msg string
	}{
		{"2026/12/16 10:00:00 ERR [path cam12_hi] [recorder] open /mnt/video2/cam12_hi/2026-12-16_10-00-00-000000.mp4: permission denied",
			"cam12_hi", "open /mnt/video2/cam12_hi/2026-12-16_10-00-00-000000.mp4: permission denied"},
		{colourTime + colourErr + " [path cam3_lo] [recorder] write /mnt/video2/cam3_lo/2026-12-16_10-00-00-000000.mp4: no space left on device",
			"cam3_lo", "write /mnt/video2/cam3_lo/2026-12-16_10-00-00-000000.mp4: no space left on device"},
		{"2026/12/16 10:00:00 ERR [path cam7_hi] [recorder] mkdir D:/video/cam7_hi: The device is not ready.\r",
			"cam7_hi", "mkdir D:/video/cam7_hi: The device is not ready."},
		// Not the recorder's, or not an error.
		{"2026/12/16 10:00:00 INF [path cam12_hi] [recorder] recording 1 track (H264)", "", ""},
		{"2026/12/16 10:00:00 WAR [path cam12_hi] [recorder] skipping track 2 (VP8)", "", ""},
		{"2026/12/16 10:00:00 ERR [path cam12_hi] [RTSP source] dial tcp 10.0.0.5:554: i/o timeout", "", ""},
		{colourTime + "\x1b[32mINF\x1b[0m [path cam12_hi] [recorder] recording 2 tracks (H264, MPEG-4 Audio)", "", ""},
		{"2026/12/16 10:00:00 ERR [RTSP] [conn 10.0.0.9:51234] [recorder] spoofed", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		path, msg, ok := RecorderError(c.line)
		if ok != (c.path != "") || path != c.path || msg != c.msg {
			t.Errorf("RecorderError(%q) = %q, %q, %v; want %q, %q", c.line, path, msg, ok, c.path, c.msg)
		}
	}
}

// Only a failure to write the recording's file says something about the
// disk; the recorder's other errors are the camera's or the codec's
// (MediaMTX v1.22.1, internal/recorder).
func TestWriteFailure(t *testing.T) {
	cases := map[string]bool{
		"open /mnt/video2/cam12_hi/2026-12-16_10-00-00-000000.mp4: permission denied":                true,
		"mkdir /mnt/video2/cam12_hi: read-only file system":                                          true,
		"write /mnt/video2/cam3_lo/2026-12-16_10-00-00-000000.mp4: no space left on device":          true,
		"write /mnt/nfs/cam3_lo/2026-12-16_10-00-00-000000.mp4: input/output error":                  true,
		"seek /mnt/video2/cam3_lo/2026-12-16_10-00-00-000000.mp4: input/output error":                true,
		"close /mnt/video2/cam3_lo/2026-12-16_10-00-00-000000.mp4: stale NFS file handle":            true,
		"mkdir D:/video/cam7_hi: The device is not ready.":                                           true,
		"open E:/Amax VMS Recordings/cam7_hi/2026-12-16_10-00-00-000000+0100.mp4: Access is denied.": true,
		"unable to extract DTS: too many reordered frames":                                           false,
		"MPEG-4 Video streams with B-frames are not supported (yet)":                                 false,
		"MPEG-1/2 Video streams with B-frames are not supported (yet)":                               false,
		"invalid AC-3 frame: invalid sync word":                                                      false,
		"reached maximum part size":                                                                  false,
		"detected drift between recording duration and absolute time, resetting":                     false,
		"terminated": false,
		"":           false,
	}
	for msg, want := range cases {
		if got := WriteFailure(msg); got != want {
			t.Errorf("WriteFailure(%q) = %v, want %v", msg, got, want)
		}
	}
}
