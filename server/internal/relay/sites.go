package relay

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sites is the relay's list of servers allowed to use it without the join
// key. A server asks to join (Enrol) with its certificate, which names its
// site; the relay owner approves it on the admin page, or the server brings
// a one-time enrolment code the owner made there. Nothing here is secret
// from the sites' point of view: a site's own sign-in and certificate keep
// its video private; this only decides who may use the relay.
type Sites struct {
	// Path is the file the list is kept in; empty keeps it in memory.
	Path string

	mu   sync.Mutex
	data sitesFile
	seen map[string]time.Time
}

type sitesFile struct {
	Approved map[string]ApprovedSite `json:"approved"`
	Pending  map[string]PendingSite  `json:"pending"`
	// Codes maps the SHA-256 of each unused enrolment code to its details.
	Codes map[string]enrolCode `json:"codes"`
}

// ApprovedSite is a server the relay lets on.
type ApprovedSite struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Added time.Time `json:"added"`
	// How is "code" or "approved".
	How string `json:"how"`
	// LastSeen is when the server last connected; the relay keeps it in
	// memory only.
	LastSeen time.Time `json:"last_seen,omitzero"`
}

// PendingSite is a server waiting for the owner's approval.
type PendingSite struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	IP    string    `json:"ip"`
	Asked time.Time `json:"asked"`
	// Match is the short code the server's Remote access page shows, so
	// the owner approves the right one.
	Match string `json:"match"`
}

type enrolCode struct {
	Expires time.Time `json:"expires"`
	Note    string    `json:"note,omitempty"`
}

// CodeInfo describes an unused enrolment code (not the code itself).
type CodeInfo struct {
	Expires time.Time `json:"expires"`
	Note    string    `json:"note,omitempty"`
}

// How long things last.
const (
	CodeLife    = 24 * time.Hour
	pendingLife = 7 * 24 * time.Hour
	maxPending  = 50
	maxCodes    = 50
)

// ErrBadCode is returned for an enrolment code that is wrong, used or old.
var ErrBadCode = errors.New("that enrolment code is wrong, already used or out of date; make a new one on the relay's admin page")

// MatchCode is the short form of a site ID that both the server's page and
// the relay's admin page show, such as 3F0A-91BC.
func MatchCode(id string) string {
	if len(id) < 8 {
		return strings.ToUpper(id)
	}
	return strings.ToUpper(id[:4] + "-" + id[4:8])
}

// LoadSites reads the list kept at path, if there is one.
func LoadSites(path string) (*Sites, error) {
	s := &Sites{Path: path}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Sites) init() {
	if s.data.Approved == nil {
		s.data.Approved = map[string]ApprovedSite{}
	}
	if s.data.Pending == nil {
		s.data.Pending = map[string]PendingSite{}
	}
	if s.data.Codes == nil {
		s.data.Codes = map[string]enrolCode{}
	}
	if s.seen == nil {
		s.seen = map[string]time.Time{}
	}
}

// save writes the list; call with s.mu held.
func (s *Sites) save() error {
	if s.Path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// tidy drops old pending requests and codes; call with s.mu held.
func (s *Sites) tidy(now time.Time) {
	for id, p := range s.data.Pending {
		if now.Sub(p.Asked) > pendingLife {
			delete(s.data.Pending, id)
		}
	}
	for h, c := range s.data.Codes {
		if now.After(c.Expires) {
			delete(s.data.Codes, h)
		}
	}
}

// Approved reports whether a site may use the relay, and notes it was seen.
func (s *Sites) Approved(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	_, ok := s.data.Approved[id]
	if ok {
		s.seen[id] = time.Now()
	}
	return ok
}

func hashCode(code string) string {
	code = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// Enrol asks for a site to be let on. With a valid code it is approved at
// once (and the code used up); without one it waits for the owner.
// approved says which.
func (s *Sites) Enrol(id, name, ip, code string) (approved bool, err error) {
	name = cleanName(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	now := time.Now()
	s.tidy(now)
	if a, ok := s.data.Approved[id]; ok {
		if name != "" && a.Name != name {
			a.Name = name
			s.data.Approved[id] = a
			s.save()
		}
		return true, nil
	}
	if strings.TrimSpace(code) != "" {
		h := hashCode(code)
		if _, ok := s.data.Codes[h]; !ok {
			return false, ErrBadCode
		}
		delete(s.data.Codes, h)
		delete(s.data.Pending, id)
		s.data.Approved[id] = ApprovedSite{ID: id, Name: name, Added: now, How: "code"}
		return true, s.save()
	}
	if _, ok := s.data.Pending[id]; !ok && len(s.data.Pending) >= maxPending {
		return false, errors.New("too many servers are waiting for approval on this relay; try again later")
	}
	s.data.Pending[id] = PendingSite{ID: id, Name: name, IP: ip, Asked: now, Match: MatchCode(id)}
	return false, s.save()
}

// Approve lets a waiting site on.
func (s *Sites) Approve(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	p, ok := s.data.Pending[id]
	if !ok {
		if _, done := s.data.Approved[id]; done {
			return nil
		}
		return errors.New("no server with that ID is waiting")
	}
	delete(s.data.Pending, id)
	s.data.Approved[id] = ApprovedSite{ID: id, Name: p.Name, Added: time.Now(), How: "approved"}
	return s.save()
}

// Remove forgets a site, approved or waiting.
func (s *Sites) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	delete(s.data.Approved, id)
	delete(s.data.Pending, id)
	delete(s.seen, id)
	return s.save()
}

// NewCode makes a one-time enrolment code, such as K7QD-M2XP, good for
// CodeLife. Only its hash is kept.
func (s *Sites) NewCode(note string) (code string, expires time.Time, err error) {
	// No 0/O, 1/I/L: the code is read off one screen and typed on another.
	const alphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	code = string(b[:4]) + "-" + string(b[4:])
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	now := time.Now()
	s.tidy(now)
	if len(s.data.Codes) >= maxCodes {
		return "", time.Time{}, errors.New("too many unused codes; wait for some to run out")
	}
	expires = now.Add(CodeLife)
	s.data.Codes[hashCode(code)] = enrolCode{Expires: expires, Note: cleanName(note)}
	return code, expires, s.save()
}

// SiteList is what the admin page shows.
type SiteList struct {
	Approved []ApprovedSite `json:"approved"`
	Pending  []PendingSite  `json:"pending"`
	Codes    []CodeInfo     `json:"codes"`
}

// List returns the sites, newest first.
func (s *Sites) List() SiteList {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	s.tidy(time.Now())
	l := SiteList{Approved: []ApprovedSite{}, Pending: []PendingSite{}, Codes: []CodeInfo{}}
	for id, a := range s.data.Approved {
		a.LastSeen = s.seen[id]
		l.Approved = append(l.Approved, a)
	}
	for _, p := range s.data.Pending {
		l.Pending = append(l.Pending, p)
	}
	for _, c := range s.data.Codes {
		l.Codes = append(l.Codes, CodeInfo(c))
	}
	sort.Slice(l.Approved, func(i, j int) bool { return l.Approved[i].Added.After(l.Approved[j].Added) })
	sort.Slice(l.Pending, func(i, j int) bool { return l.Pending[i].Asked.After(l.Pending[j].Asked) })
	sort.Slice(l.Codes, func(i, j int) bool { return l.Codes[i].Expires.Before(l.Codes[j].Expires) })
	return l
}

// cleanName keeps a server's name short and printable.
func cleanName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, strings.TrimSpace(n))
	if r := []rune(n); len(r) > 60 {
		n = string(r[:60])
	}
	return n
}
