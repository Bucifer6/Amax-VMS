package timesync

import (
	"fmt"
	"strings"
	"time"
)

// PosixTZ describes loc as a POSIX TZ string, the form ONVIF cameras take
// their time zone in, such as "GMT0BST,M3.5.0/1,M10.5.0" for London. It
// reads the zone's daylight saving changes in the year of now, so a rule
// that changes in later years is caught when the server checks again.
// dst says whether the zone has daylight saving at all.
func PosixTZ(loc *time.Location, now time.Time) (tz string, dst bool) {
	year := now.In(loc).Year()
	start := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	end := time.Date(year+1, 1, 1, 0, 0, 0, 0, loc)
	var changes []time.Time
	for t := start; t.Before(end); {
		next := t.Add(24 * time.Hour)
		if offsetOf(t) != offsetOf(next) {
			changes = append(changes, findChange(t, next))
		}
		t = next
	}
	if len(changes) != 2 {
		// No daylight saving this year (or a one-off change): the zone's
		// standard time is its time at the end of the year.
		name, off := end.Add(-time.Hour).Zone()
		return posixName(name, off) + posixOffset(off), false
	}
	// Daylight saving is the part of the year with the larger offset.
	a, b := changes[0], changes[1]
	_, offA := a.Zone()
	_, offB := b.Zone()
	dstStart, dstEnd := a, b
	if offB > offA {
		// Southern hemisphere: daylight saving runs over the new year.
		dstStart, dstEnd = b, a
	}
	stdName, stdOff := dstEnd.Zone()
	dstName, dstOff := dstStart.Zone()
	s := posixName(stdName, stdOff) + posixOffset(stdOff) + posixName(dstName, dstOff)
	if dstOff-stdOff != 3600 {
		s += posixOffset(dstOff)
	}
	// Each change is given in the local time in force just before it.
	s += "," + posixRule(dstStart, stdOff) + "," + posixRule(dstEnd, dstOff)
	return s, true
}

func offsetOf(t time.Time) int {
	_, off := t.Zone()
	return off
}

// findChange returns the first instant in (a, b] with b's offset, to the
// second.
func findChange(a, b time.Time) time.Time {
	want := offsetOf(b)
	for b.Sub(a) > time.Second {
		mid := a.Add(b.Sub(a) / 2).Truncate(time.Second)
		if offsetOf(mid) == want {
			b = mid
		} else {
			a = mid
		}
	}
	return b
}

// posixName quotes a zone name that is not all letters, such as "+03".
func posixName(name string, off int) string {
	if len(name) >= 3 && strings.Trim(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") == "" {
		return name
	}
	if name == "" {
		name = fmt.Sprintf("%+03d", off/3600)
		if m := (abs(off) % 3600) / 60; m != 0 {
			name += fmt.Sprintf("%02d", m)
		}
	}
	return "<" + name + ">"
}

// posixOffset is the time to add to local time to get UTC, so east of
// Greenwich is negative.
func posixOffset(off int) string {
	west := -off
	sign := ""
	if west < 0 {
		sign = "-"
		west = -west
	}
	h, m, s := west/3600, (west%3600)/60, west%60
	out := fmt.Sprintf("%s%d", sign, h)
	if m != 0 || s != 0 {
		out += fmt.Sprintf(":%02d", m)
	}
	if s != 0 {
		out += fmt.Sprintf(":%02d", s)
	}
	return out
}

// posixRule is "Mm.w.d/time": month, week of the month (5 for the last),
// weekday (0 Sunday) and the local time of the change before it happens.
func posixRule(change time.Time, offBefore int) string {
	local := change.UTC().Add(time.Duration(offBefore) * time.Second)
	week := (local.Day()-1)/7 + 1
	if local.Day()+7 > daysIn(local.Month(), local.Year()) {
		week = 5
	}
	rule := fmt.Sprintf("M%d.%d.%d", int(local.Month()), week, int(local.Weekday()))
	secs := local.Hour()*3600 + local.Minute()*60 + local.Second()
	if secs != 7200 {
		rule += "/" + clock(secs)
	}
	return rule
}

func clock(secs int) string {
	h, m, s := secs/3600, (secs%3600)/60, secs%60
	out := fmt.Sprintf("%d", h)
	if m != 0 || s != 0 {
		out += fmt.Sprintf(":%02d", m)
	}
	if s != 0 {
		out += fmt.Sprintf(":%02d", s)
	}
	return out
}

func daysIn(m time.Month, year int) int {
	return time.Date(year, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
