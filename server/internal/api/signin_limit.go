package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Every check of a password, an authenticator code or the setup code
// counts against three limits:
//
//   - Its address: 5 failures in 15 minutes block it (s.limiter).
//   - Its IPv6 /64: 20 failures in 15 minutes block the whole /64
//     (s.prefixes). Any host can take as many addresses in its /64 as it
//     likes, so the address limit alone doesn't hold there. The budget is
//     bigger than one address's because a /64 is often a whole office,
//     where a few people mistyping their passwords mustn't lock everyone
//     out.
//   - Its account: after 5 failures as one username in 15 minutes, from
//     anywhere, each further check of it waits a short time first, from 1
//     second doubling to at most a minute, one at a time (s.accounts).
//     That slows guessing one user's password or code from many addresses
//     to about one a minute without locking the user out where they sign
//     in: the addresses they signed in from in the last 30 days are not
//     held up. These come from the audit log, so a restart doesn't forget
//     them. Anywhere else, each wait lets one check through, to whoever
//     asks first, so while the guessing goes on a user at a new address
//     may not get in. The username is counted whether or not it exists, so
//     the answers don't tell which usernames are real.
//
//     A signed-in user's own checks (their password again for a step-up,
//     a password change, two-factor sign-in) back off the same way by
//     their session instead (s.sessionChecks). Guesses at their username
//     at sign-in don't hold them up then, wherever they are now, and
//     guessing the password with a stolen session is still slowed down
//     from any number of addresses.

// prefixMaxFails is how many failures block an IPv6 /64.
const prefixMaxFails = 20

// addressKey is the address limits count: an IPv4 address also when
// written as IPv4-mapped IPv6, without an IPv6 zone.
func addressKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	return a.Unmap().WithZone("").String()
}

// prefixKey is the IPv6 /64 ip is in, or "" for IPv4.
func prefixKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	a = a.Unmap().WithZone("")
	if !a.Is6() {
		return ""
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ""
	}
	return p.String()
}

// placeKey is where a user signs in from, as remembered for the account
// limit: their /64 for IPv6, whose last half changes daily on most
// devices, or else their address.
func placeKey(ip string) string {
	if p := prefixKey(ip); p != "" {
		return p
	}
	return addressKey(ip)
}

const (
	// accountFreeFails is how many failures as one username in
	// loginWindow cost nothing more.
	accountFreeFails = 5
	// knownFor is how long a place a user signed in from stays known.
	knownFor = store.SessionLifetime
	// knownMax is how many places are remembered for each account.
	knownMax = 32
)

// accountMaxBackoff is the longest a check of an account waits.
var accountMaxBackoff = time.Minute

// accountGuard slows guessing at one account from many addresses.
type accountGuard struct {
	mu   sync.Mutex
	acct map[string]*accountFails
	// known is where each account signed in from, and when.
	known map[string]map[string]time.Time

	// loadMu guards loading known from the audit log (see loadPlaces):
	// loaded is true once it has been, and tried is when it last failed.
	loadMu sync.Mutex
	loaded bool
	tried  time.Time
}

type accountFails struct {
	fails []time.Time
	// until is when the next check of the account may start.
	until time.Time
	// busy counts the account's checks under way.
	busy int
}

// accountName is the account a username names: usernames are not case
// sensitive.
func accountName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// backoff is the wait after the nth failure in a row.
func backoff(n int) time.Duration {
	if n < accountFreeFails {
		return 0
	}
	shift := min(n-accountFreeFails, 30)
	return min(time.Second<<shift, accountMaxBackoff)
}

// begin reserves a check of the account name from place. It answers
// ok false, with how long to wait, while the account is backing off.
// reserved says whether it holds a place, to be freed with done.
func (g *accountGuard) begin(name, place string, now time.Time) (reserved, ok bool, wait time.Duration) {
	name = accountName(name)
	if name == "" {
		return false, true, 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if t, known := g.known[name][place]; known && now.Sub(t) < knownFor {
		return false, true, 0 // where the user signs in: never held up
	}
	a := g.get(name, now)
	if len(a.fails)+a.busy < accountFreeFails {
		a.busy++
		return true, true, 0
	}
	if a.busy > 0 || now.Before(a.until) {
		return false, false, max(a.until.Sub(now), time.Second)
	}
	a.busy++
	return true, true, 0
}

// done frees the place begin reserved. Call failed first if it failed.
func (g *accountGuard) done(name string) {
	name = accountName(name)
	g.mu.Lock()
	defer g.mu.Unlock()
	if a := g.acct[name]; a != nil && a.busy > 0 {
		a.busy--
	}
}

// failed records a failure as name. It reports whether this failure is
// the one that starts the account backing off.
func (g *accountGuard) failed(name string, now time.Time) bool {
	name = accountName(name)
	if name == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.get(name, now)
	a.fails = append(a.fails, now)
	if n := len(a.fails); n >= accountFreeFails {
		a.until = now.Add(backoff(n))
	}
	return len(a.fails) == accountFreeFails
}

// succeeded remembers that name signed in from place at now.
func (g *accountGuard) succeeded(name, place string, now time.Time) {
	name = accountName(name)
	if name == "" || place == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.known == nil {
		g.known = map[string]map[string]time.Time{}
	}
	places := g.known[name]
	if places == nil {
		places = map[string]time.Time{}
		g.known[name] = places
	}
	if t, ok := places[place]; ok && t.After(now) {
		return // known since later
	}
	places[place] = now
	for len(places) > knownMax {
		oldest, at := "", now
		for p, t := range places {
			if t.Before(at) {
				oldest, at = p, t
			}
		}
		if oldest == "" {
			break
		}
		delete(places, oldest)
	}
}

// get returns name's failures, without those past loginWindow. Call it
// with g.mu held.
func (g *accountGuard) get(name string, now time.Time) *accountFails {
	if g.acct == nil {
		g.acct = map[string]*accountFails{}
	}
	if len(g.acct) > 10000 {
		// Many usernames tried: forget those with nothing left to count,
		// so the map can't grow without end.
		for k, a := range g.acct {
			if a.busy == 0 && !now.Before(a.until) && (len(a.fails) == 0 || now.Sub(a.fails[len(a.fails)-1]) >= loginWindow) {
				delete(g.acct, k)
			}
		}
	}
	a := g.acct[name]
	if a == nil {
		a = &accountFails{}
		g.acct[name] = a
	}
	keep := a.fails[:0]
	for _, t := range a.fails {
		if now.Sub(t) < loginWindow {
			keep = append(keep, t)
		}
	}
	a.fails = keep
	return a
}

// loadRetry is how soon loadPlaces tries again after it failed.
const loadRetry = time.Minute

// loadPlaces fills in, the first time it is called, where each user
// signed in from in the last knownFor, from the audit log. Without it, a
// restart or an upgrade would forget them, and guesses at an account
// would hold its user up everywhere.
func (s *Server) loadPlaces(ctx context.Context) {
	g := &s.accounts
	g.loadMu.Lock()
	defer g.loadMu.Unlock()
	now := time.Now()
	if g.loaded || s.Store == nil || now.Sub(g.tried) < loadRetry {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	ins, err := s.Store.SignIns(ctx, now.Add(-knownFor))
	if err != nil {
		g.tried = now
		s.Log.Error("cannot read where users signed in from", "err", err)
		return
	}
	for _, in := range ins {
		g.succeeded(in.Username, placeKey(in.IP), in.At)
	}
	g.loaded = true
}

// signInCheck is a check of a password or code under way, holding its
// place in the limits on its address, its IPv6 /64 and its account.
type signInCheck struct {
	s                     *Server
	ip, addr, prefix, acc string
	// guard limits acc: s.accounts, where acc is a username, or
	// s.sessionChecks, where it is a session.
	guard *accountGuard
	// reserved is true when it holds a place in the account's limit.
	reserved bool
}

// beginCheck reserves a check of account's password or code (empty for
// the setup code, which is no account's) for the request. A signed-in
// user's request counts by its session rather than the account. When a
// limit refuses it, it answers 429 with Retry-After (msg says why for the
// address limits) and returns nil. Call done on what it returns once the
// check is over.
func (s *Server) beginCheck(w http.ResponseWriter, r *http.Request, account, msg string) *signInCheck {
	ip := clientIP(r)
	c := &signInCheck{s: s, ip: ip, addr: addressKey(ip), prefix: prefixKey(ip), acc: account, guard: &s.accounts}
	place, slowed := placeKey(ip), "too many failed sign-ins for this account; try again in a minute"
	if tok := who(r).Token; tok != "" {
		sum := sha256.Sum256([]byte(tok))
		c.acc, c.guard = hex.EncodeToString(sum[:]), &s.sessionChecks
		place, slowed = "", "too many wrong passwords or codes; try again in a minute"
	}
	if !s.limiter.begin(r.Context(), c.addr) {
		tooMany(w, s.limiter.retryAfter(c.addr, time.Now()), msg)
		return nil
	}
	if c.prefix != "" && !s.prefixes.begin(r.Context(), c.prefix) {
		s.limiter.done(c.addr)
		tooMany(w, s.prefixes.retryAfter(c.prefix, time.Now()), msg)
		return nil
	}
	if c.guard == &s.accounts && account != "" {
		s.loadPlaces(r.Context())
	}
	reserved, ok, wait := c.guard.begin(c.acc, place, time.Now())
	if !ok {
		c.done()
		tooMany(w, wait, slowed)
		return nil
	}
	c.reserved = reserved
	return c
}

// failed records that the check failed. It returns what this failure
// blocked, for security.login_blocked: the address or IPv6 /64 now
// refused, and whether the account now backs off.
func (c *signInCheck) failed() (blocked string, accountSlowed bool) {
	now := time.Now()
	if c.s.limiter.failed(c.addr, now) {
		blocked = c.addr
	}
	if c.prefix != "" && c.s.prefixes.failed(c.prefix, now) && blocked == "" {
		blocked = c.prefix
	}
	return blocked, c.guard.failed(c.acc, now)
}

// succeeded remembers where the account signed in from, so a back-off
// started by guesses from elsewhere doesn't hold the user up there.
func (c *signInCheck) succeeded() {
	c.guard.succeeded(c.acc, placeKey(c.ip), time.Now())
}

// done frees the places the check held.
func (c *signInCheck) done() {
	c.s.limiter.done(c.addr)
	if c.prefix != "" {
		c.s.prefixes.done(c.prefix)
	}
	if c.reserved {
		c.guard.done(c.acc)
		c.reserved = false
	}
}
