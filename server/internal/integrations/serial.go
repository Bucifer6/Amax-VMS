package integrations

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// address patterns shared by the fire panel preset: a loop and device
// address such as "L1 D012", "Loop 1 Dev 12" or "1/012", or a zone. Go
// allows a group name twice, so both spellings fill loop and device.
const (
	devicePat = `(?:L(?:oop)?\s*(?P<loop>\d{1,2})\s*[/:.,-]?\s*(?:D(?:ev(?:ice)?)?|S(?:ensor)?|A(?:ddr)?|Pt|Point)?\s*(?P<device>\d{1,3})|\b(?P<loop>\d{1,2})[/.](?P<device>\d{1,3})\b)`
	zonePat   = `(?:Z(?:one|n)?\s*[:.-]?\s*(?P<zone>\d{1,4}))`
)

// FirePanelPatterns is a starting point for fire panels that print events
// in English, such as "FIRE  L1 D012 Kitchen smoke" or "FAULT Zone 3".
// Panels differ, so admins adjust them while watching the panel's lines.
var FirePanelPatterns = []store.LinePattern{
	{Match: `(?i)\b(?:system\s+)?reset\b`, Action: "reset"},
	{Match: `(?i)\b(?:clear(?:ed)?|restored?|normal|cancel(?:led)?)\b.*?` + devicePat, Action: store.PointNormal},
	{Match: `(?i)\b(?:clear(?:ed)?|restored?|normal|cancel(?:led)?)\b.*?` + zonePat, Action: store.PointNormal},
	{Match: `(?i)\b(?:fault|trouble|disabl\w*)\b.*?` + devicePat, Action: store.PointFault},
	{Match: `(?i)\b(?:fault|trouble|disabl\w*)\b.*?` + zonePat, Action: store.PointFault},
	{Match: `(?i)\b(?:fire|alarm|pre-?alarm)\b.*?` + devicePat, Action: store.PointActive, Kind: "fire"},
	{Match: `(?i)\b(?:fire|alarm|pre-?alarm)\b.*?` + zonePat, Action: store.PointActive, Kind: "fire"},
}

type compiled struct {
	re *regexp.Regexp
	p  store.LinePattern
}

// Parser turns panel lines into updates.
type Parser struct {
	patterns []compiled
	kind     string
}

// NewParser compiles patterns; kind is given to points the patterns don't
// set one for.
func NewParser(patterns []store.LinePattern, kind string) (*Parser, error) {
	p := &Parser{kind: kind}
	for i, lp := range patterns {
		re, err := store.CompilePattern(lp)
		if err != nil {
			return nil, fmt.Errorf("pattern %d: %w", i+1, err)
		}
		p.patterns = append(p.patterns, compiled{re, lp})
	}
	return p, nil
}

// Parse reads one line; ok is false when no pattern matches it.
func (p *Parser) Parse(line string) (u Update, ok bool) {
	for _, c := range p.patterns {
		m := c.re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if c.p.Action == "reset" {
			return Update{Reset: true, Text: line}, true
		}
		key := keyFrom(c.re.SubexpNames(), m)
		if key == "" {
			key = "PANEL"
		}
		kind := c.p.Kind
		if kind == "" {
			kind = p.kind
		}
		return Update{Key: key, State: c.p.Action, Kind: kind, Text: line}, true
	}
	return Update{}, false
}

// CleanLine drops printer control codes (escape sequences, form feeds) and
// extra spaces from a line.
func CleanLine(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		switch {
		case r == 0x1b:
			esc = true
			continue
		case esc:
			// ESC is followed by one command letter, sometimes with digits.
			if r >= '@' && r <= '~' && !(r >= '0' && r <= '9') {
				esc = false
			}
			continue
		case r < 0x20 || r == 0x7f:
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func splitLines(data []byte, atEOF bool) (int, []byte, error) {
	for i, c := range data {
		if c == '\n' || c == '\r' || c == '\f' {
			return i + 1, data[:i], nil
		}
	}
	if len(data) >= 1024 || (atEOF && len(data) > 0) {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// runSerial connects to an IP serial converter's TCP port and reads the
// panel's printer output until the connection drops.
func runSerial(ctx context.Context, in store.Integration, emit func(Update), seen func(string), up func()) error {
	parser, err := NewParser(in.Config.Patterns, in.Config.Kind)
	if err != nil {
		return err
	}
	// The converter may be on this computer, but not a cloud metadata
	// service (see outbound.Dialer).
	conn, err := outbound.Dialer(10*time.Second).DialContext(ctx, "tcp", in.Config.Address)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	up()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 2048), 2048)
	sc.Split(splitLines)
	for sc.Scan() {
		line := CleanLine(sc.Text())
		if line == "" {
			continue
		}
		seen(line)
		if u, ok := parser.Parse(line); ok {
			emit(u)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New("the converter closed the connection")
}
