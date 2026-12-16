package recordings

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// mtxDecode is MediaMTX v1.22.1's recordstore.Path.Decode, copied for
// comparison (the "%s" and "%path" parts are left out: Amax does not use
// them in the file name).
func mtxDecode(format, v string) (time.Time, bool) {
	re := format
	for _, ch := range []uint8{'\\', '.', '+', '*', '?', '^', '$', '(', ')', '[', ']', '{', '}', '|'} {
		re = strings.ReplaceAll(re, string(ch), "\\"+string(ch))
	}
	re = strings.ReplaceAll(re, "%Y", "([0-9]{4})")
	re = strings.ReplaceAll(re, "%m", "([0-9]{2})")
	re = strings.ReplaceAll(re, "%d", "([0-9]{2})")
	re = strings.ReplaceAll(re, "%H", "([0-9]{2})")
	re = strings.ReplaceAll(re, "%M", "([0-9]{2})")
	re = strings.ReplaceAll(re, "%S", "([0-9]{2})")
	re = strings.ReplaceAll(re, "%f", "([0-9]{6})")
	re = strings.ReplaceAll(re, "%z", "(Z|\\+[0-9]{4}|-[0-9]{4})")
	r := regexp.MustCompile(re)

	var groupMapping []string
	cur := format
	for {
		i := strings.Index(cur, "%")
		if i < 0 {
			break
		}
		cur = cur[i:]
		for _, va := range []string{"%Y", "%m", "%d", "%H", "%M", "%S", "%f", "%z"} {
			if strings.HasPrefix(cur, va) {
				groupMapping = append(groupMapping, va)
			}
		}
		cur = cur[1:]
	}

	matches := r.FindStringSubmatch(v)
	if matches == nil {
		return time.Time{}, false
	}

	values := map[string]string{}
	for i, match := range matches[1:] {
		values[groupMapping[i]] = match
	}

	var year, hour, minute, second, micros int
	var month time.Month = 1
	day := 1
	loc := time.Local

	for k, v := range values {
		tmp, _ := strconv.ParseInt(v, 10, 32)
		switch k {
		case "%Y":
			year = int(tmp)
		case "%m":
			month = time.Month(int(tmp))
		case "%d":
			day = int(tmp)
		case "%H":
			hour = int(tmp)
		case "%M":
			minute = int(tmp)
		case "%S":
			second = int(tmp)
		case "%f":
			micros = int(tmp)
		case "%z":
			loc = timeLocationDecode(v)
		}
	}

	return time.Date(year, month, day, hour, minute, second, micros*1000, loc), true
}

// Amax's recordPath, without the folder part, and the one before it.
const (
	amaxNameFormat   = "%Y-%m-%d_%H-%M-%S-%f%z.mp4"
	legacyNameFormat = "%Y-%m-%d_%H-%M-%S-%f.mp4"
)

func sameInstantAndZone(a, b time.Time) bool {
	an, ao := a.Zone()
	bn, bo := b.Zone()
	return a.Equal(b) && an == bn && ao == bo && a.Location().String() == b.Location().String()
}

func TestSegmentStartMatchesMediaMTX(t *testing.T) {
	for _, name := range []string{
		"2008-11-07_11-22-00-500000Z.mp4",
		"2008-11-07_11-22-00-000000Z.mp4",
		"2008-11-07_11-22-00-000001Z.mp4",
		"2008-11-07_11-22-00-999999Z.mp4",
		"2008-11-07_11-22-00-000001+0130.mp4",
		"2008-11-07_04-53-02-999999-0500.mp4",
		"2024-03-31_01-59-59-123456+0100.mp4",
		"2024-10-27_02-30-00-654321+0200.mp4",
		"1999-12-31_23-59-59-999999-1200.mp4",
		"2030-01-01_00-00-00-000000+1400.mp4",
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := SegmentStart(name)
			if !ok {
				t.Fatal("not accepted")
			}
			want, ok := mtxDecode(amaxNameFormat, name)
			if !ok {
				t.Fatal("MediaMTX does not accept it")
			}
			if !sameInstantAndZone(got, want) {
				t.Errorf("got %v, MediaMTX %v", got, want)
			}
			if got.Nanosecond() != want.Nanosecond() {
				t.Errorf("microseconds differ: %d, MediaMTX %d", got.Nanosecond(), want.Nanosecond())
			}
			if !IsSegmentName(name) {
				t.Error("IsSegmentName refuses it")
			}
		})
	}
}

func TestSegmentStartKeepsMicrosecondsAndZone(t *testing.T) {
	got, ok := SegmentStart("2008-11-07_11-22-00-000001+0130.mp4")
	if !ok {
		t.Fatal("not accepted")
	}
	if got.Nanosecond() != 1000 {
		t.Errorf("nanoseconds %d, want 1000", got.Nanosecond())
	}
	if _, off := got.Zone(); off != 90*60 {
		t.Errorf("zone offset %d, want 5400", off)
	}
	if got.Format(time.RFC3339Nano) != "2008-11-07T11:22:00.000001+01:30" {
		t.Errorf("formatted %s", got.Format(time.RFC3339Nano))
	}

	utc, _ := SegmentStart("2008-11-07_11-22-00-999999Z.mp4")
	if utc.Location() != time.UTC {
		t.Errorf("Z must be time.UTC, got %v", utc.Location())
	}
}

func TestSegmentStartLegacyNamesAreLocal(t *testing.T) {
	name := "2015-05-19_22-15-25-000427.mp4"
	got, ok := SegmentStart(name)
	if !ok {
		t.Fatal("legacy name not accepted")
	}
	if got.Location() != time.Local {
		t.Errorf("location %v, want Local", got.Location())
	}
	want, _ := mtxDecode(legacyNameFormat, name)
	if !sameInstantAndZone(got, want) {
		t.Errorf("got %v, MediaMTX with the old recordPath %v", got, want)
	}
	if !want.Equal(time.Date(2015, 5, 19, 22, 15, 25, 427000, time.Local)) {
		t.Errorf("unexpected %v", want)
	}
}

func TestSegmentStartRefusesOtherNames(t *testing.T) {
	for _, name := range []string{
		"",
		"2008-11-07_11-22-00-500000Z.ts",
		"2008-11-07_11-22-00-500000Z.mp4.part",
		"2008-11-07_11-22-00-500000Z.mp4x",
		"x2008-11-07_11-22-00-500000Z.mp4",
		"2008-11-07_11-22-00-50000Z.mp4",
		"2008-11-07_11-22-00-5000000Z.mp4",
		"2008-11-07_11-22-00Z.mp4",
		"2008-11-07 11-22-00-500000Z.mp4",
		"2008-11-07_11-22-00-500000+01.mp4",
		"2008-11-07_11-22-00-500000+01:30.mp4",
		"2008-11-07_11-22-00-500000z.mp4",
		"08-11-07_11-22-00-500000Z.mp4",
		"notes.txt",
		"../2008-11-07_11-22-00-500000Z.mp4",
		"sub/2008-11-07_11-22-00-500000Z.mp4",
	} {
		if _, ok := SegmentStart(name); ok {
			t.Errorf("%q accepted", name)
		}
		if IsSegmentName(name) {
			t.Errorf("IsSegmentName(%q)", name)
		}
	}
}

func TestSegmentNameRoundTrip(t *testing.T) {
	// Names written by the test helper, as MediaMTX writes them, read back
	// to the same instant and zone.
	for _, start := range []time.Time{
		time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.UTC),
		time.Date(2008, 11, 7, 11, 22, 0, 1000, time.FixedZone("myzone", 5400)),
		time.Date(2008, 11, 7, 4, 53, 2, 999999000, time.FixedZone("myzone", -5*3600)),
	} {
		got, ok := SegmentStart(segName(start))
		if !ok || !sameInstantAndZone(got, start) {
			t.Errorf("%s: got %v %v", segName(start), got, ok)
		}
	}
}

func TestIsStreamPath(t *testing.T) {
	for name, want := range map[string]bool{
		"cam1_hi":      true,
		"cam1_lo":      true,
		"cam1234_hi":   true,
		"cam_hi":       false,
		"cam1_mid":     false,
		"cam1_hi/sub":  false,
		"../cam1_hi":   false,
		"Cam1_hi":      false,
		"cam1_hi ":     false,
		"cam-1_hi":     false,
		"":             false,
		"cam1_hi\x00":  false,
		"cam1_hi\n":    false,
		"xcam1_hi":     false,
		"cam1_hi_lo":   false,
		"cam１_hi":      false,
		"cam1_hi/..":   false,
		"group/cam1":   false,
		"cam99999_lo":  true,
		"cam0_hi":      true,
		"cam1_HI":      false,
		"cam1_hi.mp4":  false,
		"cam1_hi/":     false,
		"/cam1_hi":     false,
		"cam1_hi\\..":  false,
		"cam1_lo/../x": false,
	} {
		if got := IsStreamPath(name); got != want {
			t.Errorf("IsStreamPath(%q) = %v", name, got)
		}
	}
}

func TestCheckPathName(t *testing.T) {
	for _, name := range []string{"cam1_hi", "group/cam1", "a.b-c_d", "x/y/z"} {
		if err := checkPathName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for name, msg := range map[string]string{
		"":               "cannot be empty",
		"/cam1_hi":       "can't begin with a slash",
		"cam1_hi/":       "can't end with a slash",
		"..":             "can't contain dot path segments",
		".":              "can't contain dot path segments",
		"group/../cam1":  "can't contain dot path segments",
		"../x":           "can't contain dot path segments",
		"cam1_hi/..":     "can't contain dot path segments",
		"a/./b":          "can't contain dot path segments",
		"cam1_hi\\..":    "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"..\\x":          "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"c:/x":           "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"cam 1":          "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"cam1_hi\x00":    "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"cam<1>&x":       "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"cam%2F..%2Fx":   "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"~^.*$":          "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"cam1_hi?x=1":    "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"cam1_hi#frag":   "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"caméra":         "can contain only alphanumeric characters, underscore, dot, minus, slash",
		"cam1_hi:stream": "can contain only alphanumeric characters, underscore, dot, minus, slash",
	} {
		err := checkPathName(name)
		if err == nil || err.Error() != msg {
			t.Errorf("%q: %v, want %q", name, err, msg)
		}
	}

	err := badPathError("../x", checkPathName("../x"))
	if !errors.Is(err, ErrBadPath) {
		t.Error("not ErrBadPath")
	}
	if err.Error() != "invalid path name: can't contain dot path segments (../x)" {
		t.Errorf("message %q", err.Error())
	}
}

func TestPathDirStaysInsideRoot(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"cam1_hi", "group/cam1"} {
		d, ok := pathDir(root, p)
		if !ok || !strings.HasPrefix(d, root) {
			t.Errorf("%q: %q %v", p, d, ok)
		}
	}
	for _, p := range []string{"..", "../x", "a/../../x", "/abs", ""} {
		if d, ok := pathDir(root, p); ok {
			t.Errorf("%q accepted: %q", p, d)
		}
	}
}
