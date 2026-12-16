// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: internal/recordstore/path.go (Path.Decode, timeLocationDecode) and
// internal/conf/path.go (IsValidPathName).

package recordings

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// reSegmentName matches the file names MediaMTX writes with Amax's
// recordPath, "%path/%Y-%m-%d_%H-%M-%S-%f%z", and the older names without
// a zone.
var reSegmentName = regexp.MustCompile(
	`^([0-9]{4})-([0-9]{2})-([0-9]{2})_([0-9]{2})-([0-9]{2})-([0-9]{2})-([0-9]{6})(Z|\+[0-9]{4}|-[0-9]{4})?\.mp4$`)

var reStreamPath = regexp.MustCompile(`^cam[0-9]+_(hi|lo)$`)

var rePathName = regexp.MustCompile(`^[0-9a-zA-Z_\-/\.]+$`)

// timeLocationDecode is MediaMTX's, unchanged.
func timeLocationDecode(s string) *time.Location {
	if s == "Z" {
		return time.UTC
	}

	var sign int
	if s[0] == '+' {
		sign = 1
	} else {
		sign = -1
	}

	v1, _ := strconv.ParseInt(s[1:3], 10, 32)
	v2, _ := strconv.ParseInt(s[3:5], 10, 32)

	off := sign * (int(v1)*3600 + int(v2)*60)

	return time.FixedZone("myzone", off)
}

// SegmentStart reads the start time from a segment file name, exactly as
// MediaMTX's recordstore.Path.Decode does for Amax's recordPath: six digits
// of microseconds, and the zone "Z" (UTC) or "±hhmm" (a fixed zone). A
// name without a zone, written before Amax added one, is read as local
// time. ok is false for any other name.
func SegmentStart(name string) (time.Time, bool) {
	m := reSegmentName.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}

	num := func(s string) int {
		v, _ := strconv.ParseInt(s, 10, 32)
		return int(v)
	}

	loc := time.Local
	if m[8] != "" {
		loc = timeLocationDecode(m[8])
	}

	return time.Date(num(m[1]), time.Month(num(m[2])), num(m[3]),
		num(m[4]), num(m[5]), num(m[6]), num(m[7])*1000, loc), true
}

// IsSegmentName reports whether name is a segment file name that
// SegmentStart accepts.
func IsSegmentName(name string) bool {
	return reSegmentName.MatchString(name)
}

// IsStreamPath reports whether name is one of the server's own recorded
// stream paths: cam<ID>_hi or cam<ID>_lo.
func IsStreamPath(name string) bool {
	return reStreamPath.MatchString(name)
}

// checkPathName is MediaMTX's conf.IsValidPathName, unchanged. It refuses
// "." and ".." segments, so a valid name cannot leave the folder it is
// joined to.
func checkPathName(name string) error {
	if name == "" {
		return errors.New("cannot be empty")
	}

	if name[0] == '/' {
		return errors.New("can't begin with a slash")
	}

	if name[len(name)-1] == '/' {
		return errors.New("can't end with a slash")
	}

	if !rePathName.MatchString(name) {
		return errors.New("can contain only alphanumeric characters, underscore, dot, minus, slash")
	}

	// prevent directory traversal attacks
	for segment := range strings.SplitSeq(name, "/") {
		if segment == "." || segment == ".." {
			return errors.New("can't contain dot path segments")
		}
	}

	return nil
}
