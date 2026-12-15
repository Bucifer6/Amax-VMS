package api

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// csvText makes a text cell safe to open in a spreadsheet: one starting
// with = + - @ or a tab or return would be read as a formula, so it gets
// a leading apostrophe, as spreadsheets themselves do.
func csvText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// csvTime is a time in the server's zone, with its offset, or empty.
func csvTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.In(reportZone).Format(time.RFC3339)
}

// csvSeconds is a duration in seconds to a tenth, or empty when ok is false.
func csvSeconds(secs float64, ok bool) string {
	if !ok {
		return ""
	}
	return strconv.FormatFloat(secs, 'f', 1, 64)
}

// startCSV sends the headers of a CSV download and its first row.
// Truncated adds X-Truncated: true, for a download cut at its limit.
func startCSV(w http.ResponseWriter, name string, truncated bool, header []string) *csv.Writer {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	if truncated {
		h.Set("X-Truncated", "true")
	}
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	return cw
}
