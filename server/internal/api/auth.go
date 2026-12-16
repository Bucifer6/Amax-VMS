package api

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
	"github.com/Bucifer6/amax-vms/server/internal/totp"
)

// principal is whoever made a request.
type principal struct {
	Name string
	Role store.Role
	// UserID is the signed-in user, 0 for the bootstrap admin token.
	UserID int64
	// TwoFactor is true when the user signs in with an authenticator code.
	TwoFactor bool
	// Token is the session token, empty for the bootstrap admin token.
	Token string
	// Access limits the cameras the user sees; nil means all.
	Access *store.CameraAccess
	// SignedIn is when the session started (when the password, and code,
	// were last checked); zero for the bootstrap admin token.
	SignedIn time.Time
	// SessionID is the session's public id, and From where it was signed
	// in from; empty for the bootstrap admin token.
	SessionID string
	From      store.SessionFrom
}

type ctxKey struct{}

func who(r *http.Request) principal {
	p, _ := r.Context().Value(ctxKey{}).(principal)
	return p
}

// authenticate accepts a user's session token.
func (s *Server) authenticate(ctx context.Context, token string) (principal, bool) {
	if token == "" {
		return principal{}, false
	}
	if s.testToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.testToken)) == 1 {
		return principal{Name: "system", Role: store.RoleAdmin}, true
	}
	if s.Store == nil {
		return principal{}, false
	}
	u, ses, err := s.Store.UserForSession(ctx, token)
	if err != nil {
		return principal{}, false
	}
	return principal{Name: u.Username, Role: u.Role, UserID: u.ID, TwoFactor: u.TwoFactor, Token: token, Access: u.Access, SignedIn: ses.Created, SessionID: ses.ID, From: ses.SessionFrom}, true
}

// require lets a request through only with a valid token whose role is at least min.
func (s *Server) require(min store.Role, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		p, ok := s.authenticate(r.Context(), token)
		ok = ok && hasBearer
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="amax-vms"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if !p.Role.AtLeast(min) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "your role does not allow this"})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// auditTimeout bounds writing one audit entry.
const auditTimeout = 5 * time.Second

// audit records an action by the request's user. Failures are logged only.
// The entry is written even when the client has gone (net/http cancels
// the request's context then), so an export cut off half-way is still
// recorded.
func (s *Server) audit(r *http.Request, actor, action, target string) {
	if s.Store == nil {
		return
	}
	if actor == "" {
		actor = who(r).Name
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), auditTimeout)
	defer cancel()
	if err := s.Store.Audit(ctx, actor, action, target, clientIP(r)); err != nil {
		s.Log.Error("cannot write audit log", "err", err)
	}
	// Rules can follow what users do. The event goes to admins only.
	if kind := store.UserActionKind(action); kind != "" {
		s.publish(store.RuleUserAction, 0, map[string]any{"kind": kind, "action": action, "actor": actor, "target": target, "ip": clientIP(r)})
	}
}

// loginLimiter slows password guessing: after 5 failures from one
// address (or another limit, see max) in 15 minutes, further attempts
// from it are refused until the window passes. An attempt holds its place while its password is checked, so
// requests sent together can't all get past the limit: with 5 checks
// already under way, the next waits for one of them to finish.
type loginLimiter struct {
	// max is how many failures block an address; 0 means loginMaxFails.
	max  int
	mu   sync.Mutex
	fail map[string][]time.Time
	// busy counts each IP's attempts being checked now.
	busy map[string]int
	// freed is closed, and replaced, whenever an attempt finishes.
	freed chan struct{}
}

const (
	loginWindow   = 15 * time.Minute
	loginMaxFails = 5
)

// loginWait is the longest an attempt waits for others from its address
// to finish.
var loginWait = 10 * time.Second

// limit is how many failures block an address.
func (l *loginLimiter) limit() int {
	if l.max > 0 {
		return l.max
	}
	return loginMaxFails
}

func (l *loginLimiter) blocked(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(ip, now)) >= l.limit()
}

// begin reserves an attempt for ip, waiting while the address's attempts
// under way could use up what it has left. It reports false when the
// address is blocked, or still would have to wait after loginWait; a
// true answer must be followed by done once the check is over.
func (l *loginLimiter) begin(ctx context.Context, ip string) bool {
	timer := time.NewTimer(loginWait)
	defer timer.Stop()
	for {
		l.mu.Lock()
		fails := len(l.recent(ip, time.Now()))
		if fails >= l.limit() {
			l.mu.Unlock()
			return false
		}
		if fails+l.busy[ip] < l.limit() {
			if l.busy == nil {
				l.busy = map[string]int{}
			}
			l.busy[ip]++
			l.mu.Unlock()
			return true
		}
		if l.freed == nil {
			l.freed = make(chan struct{})
		}
		freed := l.freed
		l.mu.Unlock()
		select {
		case <-freed:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// done ends an attempt begin reserved. Call failed first if it failed.
func (l *loginLimiter) done(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy[ip]--; l.busy[ip] <= 0 {
		delete(l.busy, ip)
	}
	if l.freed != nil {
		close(l.freed)
		l.freed = nil
	}
}

// failed records a failure from ip. It reports whether this failure is
// the one that blocks the address.
func (l *loginLimiter) failed(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail == nil {
		l.fail = map[string][]time.Time{}
	}
	if len(l.fail) > 10000 {
		// Many addresses failing: drop the ones whose window has passed,
		// so the map can't grow without end.
		for k := range l.fail {
			l.recent(k, now)
		}
	}
	l.fail[ip] = append(l.recent(ip, now), now)
	return len(l.fail[ip]) == l.limit()
}

// retryAfter is how long until ip may try again.
func (l *loginLimiter) retryAfter(ip string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.recent(ip, now)
	if len(recent) < l.limit() {
		return time.Second
	}
	return recent[len(recent)-l.limit()].Add(loginWindow).Sub(now)
}

func (l *loginLimiter) recent(ip string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range l.fail[ip] {
		if now.Sub(t) < loginWindow {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.fail, ip)
	} else {
		l.fail[ip] = keep
	}
	return keep
}

// tooMany answers 429, asking the client to wait at least wait.
func tooMany(w http.ResponseWriter, wait time.Duration, msg string) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Round(time.Second)/time.Second)+1))
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": msg})
}

// intakeMaxFails is how many requests with a missing or unknown token an
// address may send to the endpoints other systems send to (POST
// /api/v1/data, /api/v1/points/events and /api/v1/access/events) in
// loginWindow before the rest are refused.
const intakeMaxFails = 5

// badIntakeToken answers a request to an intake endpoint whose token is
// missing or unknown, with msg. Bad tokens are counted per address on a
// budget of their own (s.intake), apart from sign-ins: a bridge left on
// an old token can't lock people out of signing in from its address, nor
// can mistyped passwords there make the server drop a panel's alarms. A
// request with a valid token is never refused for them. Past the budget
// the address gets 429 until the window passes. Each one counted is
// audited and announced like a failed sign-in, so a guessing address is
// noticed; system says what kind of token it was.
func (s *Server) badIntakeToken(w http.ResponseWriter, r *http.Request, system, msg string) {
	ip := clientIP(r)
	key := addressKey(ip)
	now := time.Now()
	if s.intake.blocked(key, now) {
		tooMany(w, s.intake.retryAfter(key, now), "too many requests with a wrong token; try again later")
		return
	}
	blocks := s.intake.failed(key, now)
	s.audit(r, system, "intake.failed", r.URL.Path)
	s.publish(events.LoginFailed, 0, map[string]any{"ip": ip, "username": "", "token": system})
	if blocks {
		s.publish(events.LoginRateLimit, 0, map[string]any{"ip": ip, "token": system})
	}
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msg})
}

// serverBusy answers a sign-in the server has no time to check now,
// because many are being checked already.
func serverBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": store.ErrBusy.Error()})
}

// login checks a username and password, and the authenticator app's code for
// users with two-factor sign-in, and returns a session token. Failed
// attempts are counted per address, per IPv6 /64 and per account (see
// beginCheck): too many block the address for 15 minutes, or slow down
// guesses at the account.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		// Code is the authenticator app's code, for users with two-factor
		// sign-in. Without it they get 401 with two_factor_required.
		Code string `json:"code"`
		// Device is the computer's name, for the list of who is signed in.
		Device string `json:"device"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	check := s.beginCheck(w, r, req.Username, "too many failed logins; try again in 15 minutes")
	if check == nil {
		return
	}
	defer check.done()
	// failed records a failed attempt and announces it, and anything it
	// blocks.
	failed := func(what string) {
		blocked, slowed := check.failed()
		s.audit(r, req.Username, "login.failed", what)
		s.publish(events.LoginFailed, 0, map[string]any{"ip": ip, "username": eventUsername(req.Username)})
		if blocked != "" {
			// Sent once, when this failure is the one that blocks the address.
			s.publish(events.LoginRateLimit, 0, map[string]any{"ip": blocked})
		} else if slowed {
			// Sent once, when guesses at the account start to wait.
			s.publish(events.LoginRateLimit, 0, map[string]any{"ip": ip, "username": eventUsername(req.Username)})
		}
	}
	from := s.sessionFrom(r, req.Device)
	token, u, exp, err := s.Store.LoginFrom(r.Context(), req.Username, req.Password, req.Code, from)
	if errors.Is(err, store.ErrTwoFactorRequired) {
		// The password was right; this is not a failure.
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error(), "two_factor_required": true})
		return
	}
	if errors.Is(err, store.ErrBusy) {
		serverBusy(w)
		return
	}
	if errors.Is(err, store.ErrBadCode) {
		failed("two-factor code")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error(), "two_factor_required": true})
		return
	}
	if errors.Is(err, store.ErrBadLogin) {
		failed("")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "wrong username or password"})
		return
	}
	if err != nil {
		s.internalError(w, "login", err)
		return
	}
	check.succeeded()
	s.audit(r, u.Username, "login", "")
	s.sessionStarted(r.Context(), u, token, from)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expires_at": exp, "user": u})
}

// logout ends the session the request was made with.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	if p.Token != "" {
		if err := s.Store.Logout(r.Context(), p.Token); err != nil {
			s.internalError(w, "logout", err)
			return
		}
		s.audit(r, "", "logout", "")
		s.sessionEnded(store.SignedIn{ID: p.SessionID, UserID: p.UserID, Username: p.Name, Role: p.Role, SessionFrom: p.From}, "signed_out", p.Name)
		s.closeRevokedVideoSoon()
	}
	w.WriteHeader(http.StatusNoContent)
}

// endMySessions signs the user out on every other device, for one who
// left an app signed in somewhere. This device stays signed in.
func (s *Server) endMySessions(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	if p.UserID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the admin token has no sessions to end"})
		return
	}
	ended, err := s.Store.EndUserSessions(r.Context(), p.UserID, p.Token)
	if err != nil {
		s.internalError(w, "end sessions", err)
		return
	}
	n := len(ended)
	s.audit(r, "", "sessions.end", fmt.Sprintf("%d other sessions", n))
	s.sessionsEnded(ended, "ended", p.Name)
	s.closeRevokedVideoSoon()
	writeJSON(w, http.StatusOK, map[string]any{"ended": n})
}

// endUserSessions signs a user out everywhere, for an admin dealing with
// a lost laptop or a token that got out. The account itself is unchanged.
func (s *Server) endUserSessions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u, err := s.Store.UserByID(r.Context(), id)
	if !s.userError(w, err) {
		return
	}
	if !s.confirmIdentity(w, r, "", "", "sign a user out everywhere") {
		return
	}
	ended, err := s.Store.EndUserSessions(r.Context(), id, "")
	if err != nil {
		s.internalError(w, "end sessions", err)
		return
	}
	n := len(ended)
	s.audit(r, "", "sessions.end", fmt.Sprintf("%s: %d sessions", u.Username, n))
	s.sessionsEnded(ended, "ended", who(r).Name)
	s.closeRevokedVideoSoon()
	writeJSON(w, http.StatusOK, map[string]any{"ended": n})
}

// stepUpWindow is how long after signing in a user may do something
// that asks for their password again without typing it.
var stepUpWindow = 10 * time.Minute

// confirmIdentity checks a user's password, and code with two-factor
// sign-in, again before something that hands out every secret, weakens
// what is kept, or changes who may do what, so a stolen session token
// alone can't do it. A session started within stepUpWindow has just had
// them checked. It answers the request and returns false when they are
// needed and missing or wrong. password and code are what the request's
// body gave; without them they are taken from its headers (see
// confirmHeaders).
func (s *Server) confirmIdentity(w http.ResponseWriter, r *http.Request, password, code, what string) bool {
	return s.checkIdentity(w, r, password, code, what, false)
}

// confirmTyped is confirmIdentity for an action the app always asks the
// password for: a password or code the request carries is checked even
// within stepUpWindow, so a wrong one never passes.
func (s *Server) confirmTyped(w http.ResponseWriter, r *http.Request, what string) bool {
	hp, hc := confirmHeaders(r)
	return s.checkIdentity(w, r, "", "", what, hp != "" || hc != "")
}

// checkIdentity is confirmIdentity; typed checks what the request gives
// even after a sign-in moments ago.
func (s *Server) checkIdentity(w http.ResponseWriter, r *http.Request, password, code, what string, typed bool) bool {
	p := who(r)
	if p.UserID == 0 || !typed && time.Since(p.SignedIn) < stepUpWindow {
		return true // the bootstrap token, or a sign-in moments ago
	}
	hp, hc := confirmHeaders(r)
	if password == "" {
		password = hp
	}
	if strings.TrimSpace(code) == "" {
		code = hc
	}
	if password == "" || p.TwoFactor && strings.TrimSpace(code) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "enter your password" + map[bool]string{true: " and the code from your authenticator app", false: ""}[p.TwoFactor] + " to " + what,
			"password_required": true, "two_factor_required": p.TwoFactor})
		return false
	}
	check := s.beginCheck(w, r, p.Name, "too many failed attempts; try again in 15 minutes")
	if check == nil {
		return false
	}
	defer check.done()
	_, err := s.Store.CheckPassword(r.Context(), p.Name, password)
	if err == nil && p.TwoFactor {
		err = s.Store.CheckCode(r.Context(), p.UserID, code)
	}
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrBusy):
		serverBusy(w)
	case errors.Is(err, store.ErrBadLogin), errors.Is(err, store.ErrBadCode):
		check.failed()
		s.audit(r, "", "password.confirm_failed", what)
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "your password or code is wrong", "password_required": true, "two_factor_required": p.TwoFactor})
	default:
		s.internalError(w, "confirm identity", err)
	}
	return false
}

// confirmHeaders reads the password and code confirmIdentity asks for
// from the X-Confirm-Password header (base64url, so any text fits) and
// X-Confirm-Code. Requests whose body is something else, such as a
// backup file or a new user's own password, send them there.
func confirmHeaders(r *http.Request) (password, code string) {
	if h := strings.TrimSpace(r.Header.Get("X-Confirm-Password")); h != "" {
		if b, err := base64.URLEncoding.DecodeString(h); err == nil {
			password = string(b)
		} else if b, err := base64.RawURLEncoding.DecodeString(h); err == nil {
			password = string(b)
		}
	}
	return password, strings.TrimSpace(r.Header.Get("X-Confirm-Code"))
}

// me returns the signed-in user's name and role, and whether they have
// two-factor sign-in.
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	writeJSON(w, http.StatusOK, map[string]any{"username": p.Name, "role": p.Role, "two_factor": p.TwoFactor})
}

// changePassword lets any user change their own password. It checks the
// current one, and with two-factor sign-in a code from the app as
// signing in does, ends every session the user had (on all devices), and
// returns a new session token so this device stays signed in. That
// session counts as a fresh sign-in for confirmIdentity, which is why it
// needs the code: without it a stolen session and the password alone
// would get past every step-up.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	if p.Token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the admin token has no password to change"})
		return
	}
	check := s.beginCheck(w, r, p.Name, "too many failed attempts; try again in 15 minutes")
	if check == nil {
		return
	}
	defer check.done()
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
		// Code is the authenticator app's code, for users with two-factor
		// sign-in. Without it they get 403 with two_factor_required.
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.New) < 10 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrWeakPassword.Error()})
		return
	}
	u, err := s.Store.CheckPassword(r.Context(), p.Name, req.Current)
	if errors.Is(err, store.ErrBusy) {
		serverBusy(w)
		return
	}
	if errors.Is(err, store.ErrBadLogin) {
		check.failed()
		s.audit(r, "", "password.change_failed", "")
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your current password is wrong"})
		return
	}
	if err != nil {
		s.internalError(w, "change password", err)
		return
	}
	if u.TwoFactor && !s.checkOwnCode(w, r, check, u.ID, req.Code, "password.change_failed", "enter the code from your authenticator app too") {
		return
	}
	if _, err := s.Store.UpdateUser(r.Context(), u.ID, store.UserUpdate{Password: &req.New}); !s.userError(w, err) {
		return
	}
	// The new session is this one again: it keeps what signed in.
	token, u, exp, err := s.Store.NewSessionFrom(r.Context(), u.ID, store.SessionFrom{IP: clientIP(r), Client: p.From.Client, Device: p.From.Device})
	if err != nil {
		s.internalError(w, "change password", err)
		return
	}
	s.audit(r, "", "password.change", "")
	s.closeRevokedVideoSoon()
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expires_at": exp, "user": u})
}

// listUsers lists every user account.
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.Users(r.Context())
	if err != nil {
		s.internalError(w, "list users", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

// addUser adds a user account with a role and, optionally, the cameras it
// may see. Unless the admin signed in moments ago, it asks for their
// password again (confirmIdentity): a new admin signs in afresh, so an
// old token could otherwise get round every other step-up through one.
func (s *Server) addUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string     `json:"username"`
		Password string     `json:"password"`
		Role     store.Role `json:"role"`
		// Access is the cameras the user may see; absent or null means all.
		Access json.RawMessage `json:"camera_access"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	_, access, err := decodeAccess(req.Access)
	if !s.userError(w, err) {
		return
	}
	// What would be refused anyway is, before the password is asked for.
	if !s.userError(w, store.CheckNewUser(req.Username, req.Password)) {
		return
	}
	if !req.Role.Valid() {
		s.userError(w, store.ErrBadRole)
		return
	}
	if !s.confirmIdentity(w, r, "", "", "add a user") {
		return
	}
	// The access list is saved with the account, so a bad one can't leave
	// an account behind that sees every camera.
	u, err := s.Store.AddUserWithAccess(r.Context(), req.Username, req.Password, req.Role, access)
	if errors.Is(err, store.ErrUsernameTaken) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if !s.userError(w, err) {
		return
	}
	s.audit(r, "", "user.add", u.Username+" ("+string(u.Role)+")"+accessNote(u.Access))
	writeJSON(w, http.StatusCreated, u)
}

// updateUser changes a user's role, password, cameras or whether the account
// is disabled, or turns off their two-factor sign-in. Fields left out are
// kept. Unless the admin signed in moments ago, it asks for their password
// again (confirmIdentity). Admins change their own password and turn off
// their own two-factor sign-in under /api/v1/me, which ask for the
// current password or a code, not here.
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Role     *store.Role `json:"role"`
		Password *string     `json:"password"`
		Disabled *bool       `json:"disabled"`
		// TwoFactor false turns off the user's two-factor sign-in. It can't
		// be turned on for someone else: they set up their own app.
		TwoFactor *bool `json:"two_factor"`
		// Access is the cameras the user may see; null means all.
		Access json.RawMessage `json:"camera_access"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.TwoFactor != nil && *req.TwoFactor {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "users turn on two-factor sign-in themselves"})
		return
	}
	setAccess, access, err := decodeAccess(req.Access)
	if !s.userError(w, err) {
		return
	}
	if p := who(r); p.UserID != 0 && p.UserID == id {
		if req.Password != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "change your own password with POST /api/v1/me/password, which asks for your current one"})
			return
		}
		if req.TwoFactor != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "turn off your own two-factor sign-in with POST /api/v1/me/two-factor/disable, which asks for a code"})
			return
		}
	}
	// What would be refused anyway is, before the password is asked for.
	if req.Password != nil && len(*req.Password) < 10 {
		s.userError(w, store.ErrWeakPassword)
		return
	}
	if req.Role != nil && !req.Role.Valid() {
		s.userError(w, store.ErrBadRole)
		return
	}
	if !s.confirmIdentity(w, r, "", "", "change this user") {
		return
	}
	u, err := s.Store.UpdateUser(r.Context(), id, store.UserUpdate{Role: req.Role, Password: req.Password, Disabled: req.Disabled,
		TwoFactorOff: req.TwoFactor != nil, SetAccess: setAccess, Access: access})
	if !s.userError(w, err) {
		return
	}
	var changed []string
	if req.Role != nil {
		changed = append(changed, "role="+string(*req.Role))
	}
	if req.Password != nil {
		changed = append(changed, "password")
	}
	if req.Disabled != nil {
		changed = append(changed, "disabled="+strconv.FormatBool(*req.Disabled))
	}
	if req.TwoFactor != nil {
		changed = append(changed, "two-factor off")
	}
	if setAccess {
		changed = append(changed, "cameras:"+accessNote(u.Access))
	}
	s.audit(r, "", "user.update", u.Username+": "+strings.Join(changed, ", "))
	s.closeRevokedVideoSoon()
	writeJSON(w, http.StatusOK, u)
}

// deleteUser removes a user account.
func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u, err := s.Store.UserByID(r.Context(), id)
	if !s.userError(w, err) {
		return
	}
	if !s.confirmIdentity(w, r, "", "", "remove a user") {
		return
	}
	if !s.userError(w, s.Store.DeleteUser(r.Context(), id)) {
		return
	}
	s.audit(r, "", "user.delete", u.Username)
	s.closeRevokedVideoSoon()
	w.WriteHeader(http.StatusNoContent)
}

// userError writes the response for a user-store error and reports whether there was none.
func (s *Server) userError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
	case errors.Is(err, store.ErrLastAdmin):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrWeakPassword), errors.Is(err, store.ErrBadRole), errors.Is(err, store.ErrBadUsername), errors.Is(err, store.ErrBadAccess):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		s.internalError(w, "update user", err)
	}
	return false
}

// MaxViewerClip is the longest recording a user who may not export can
// fetch from the playback port in one request: the clips the app plays
// are at most this long.
const MaxViewerClip = 30 * time.Minute

// viewerClip reports whether a playback request's query asks for no more
// than MaxViewerClip of recording. Listing recordings asks for none.
func viewerClip(query string) bool {
	v, err := url.ParseQuery(query)
	if err != nil {
		return false
	}
	if !v.Has("duration") {
		return true
	}
	secs, err := strconv.ParseFloat(v.Get("duration"), 64)
	return err == nil && secs >= 0 && secs <= MaxViewerClip.Seconds()
}

// MediaAuthHandler answers MediaMTX's "may this request go ahead?" calls.
// Serve it only on a loopback listener. Viewers pass their session token as
// the password (or as a Bearer token); localhost may use MediaMTX's API.
func (s *Server) MediaAuthHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			// ID is MediaMTX's id for the session, to close the stream
			// if the viewer's access ends.
			ID       string `json:"id"`
			IP       string `json:"ip"`
			User     string `json:"user"`
			Password string `json:"password"`
			Token    string `json:"token"`
			Action   string `json:"action"`
			Path     string `json:"path"`
			Protocol string `json:"protocol"`
			// Query is the request's query, such as a recording's
			// start and duration.
			Query string `json:"query"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.Action {
		case "api", "metrics", "pprof":
			// The API lists camera addresses with their passwords: only
			// the server itself, from this machine, may use it.
			ip := net.ParseIP(req.IP)
			if ip != nil && ip.IsLoopback() && s.MediaAPIUser != "" &&
				subtle.ConstantTimeCompare([]byte(req.User), []byte(s.MediaAPIUser)) == 1 &&
				subtle.ConstantTimeCompare([]byte(req.Password), []byte(s.MediaAPIPass)) == 1 {
				w.WriteHeader(http.StatusOK)
				return
			}
		case "read", "playback":
			// The server serves recorded video itself (AllowVideo), so
			// MediaMTX asks only about live video now; playback is
			// answered the same way all the same.
			exp, err := s.allowVideo(r.Context(), videoRequest{
				Action: req.Action, Path: req.Path, Query: req.Query, IP: req.IP,
				User: req.User, Password: req.Password, Token: req.Token,
				ID: req.ID, Protocol: req.Protocol,
			})
			if err == nil {
				writeJSON(w, http.StatusOK, map[string]any{"expireAt": exp})
				return
			}
		}
		// publish and anything unknown are always refused
		w.WriteHeader(http.StatusUnauthorized)
	})
}

// setupTwoFactor starts setting up two-factor sign-in for the signed-in
// user, after checking their password. It returns the secret and the
// otpauth link for a QR code; sign-in is unchanged until it is confirmed.
// A user who has it on already needs a code from the app they use now
// too, as for turning it off, so a stolen session and the password can't
// swap in another phone.
func (s *Server) setupTwoFactor(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	if p.UserID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the admin token has no account to protect"})
		return
	}
	check := s.beginCheck(w, r, p.Name, "too many failed attempts; try again in 15 minutes")
	if check == nil {
		return
	}
	defer check.done()
	var req struct {
		Password string `json:"password"`
		// Code is a code from the authenticator app in use, needed to
		// replace it.
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	u, err := s.Store.CheckPassword(r.Context(), p.Name, req.Password)
	if errors.Is(err, store.ErrBusy) {
		serverBusy(w)
		return
	} else if errors.Is(err, store.ErrBadLogin) {
		check.failed()
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your password is wrong"})
		return
	} else if err != nil {
		s.internalError(w, "two-factor setup", err)
		return
	}
	if u.TwoFactor && !s.checkOwnCode(w, r, check, u.ID, req.Code, "2fa.setup_failed", "enter the code from the authenticator app you use now to replace it") {
		return
	}
	secret, err := s.Store.StartTwoFactor(r.Context(), p.UserID)
	if err != nil {
		s.internalError(w, "two-factor setup", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "uri": totp.URI("Amax VMS", p.Name, secret)})
}

// checkOwnCode checks the code from the signed-in user's authenticator
// app before a change to their own sign-in. Without a code it answers 403
// with two_factor_required and missing; a wrong one counts as a failed
// attempt and is audited as action. It returns whether the code was
// right.
func (s *Server) checkOwnCode(w http.ResponseWriter, r *http.Request, check *signInCheck, userID int64, code, action, missing string) bool {
	if strings.TrimSpace(code) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": missing, "two_factor_required": true})
		return false
	}
	switch err := s.Store.CheckCode(r.Context(), userID, code); {
	case err == nil:
		return true
	case errors.Is(err, store.ErrBadCode):
		check.failed()
		s.audit(r, "", action, "two-factor code")
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "two_factor_required": true})
	default:
		s.internalError(w, action, err)
	}
	return false
}

// enableTwoFactor turns on two-factor sign-in once a code shows the app
// has the secret.
func (s *Server) enableTwoFactor(w http.ResponseWriter, r *http.Request) {
	s.twoFactorCode(w, r, "2fa.enable", s.Store.EnableTwoFactor)
}

// disableTwoFactor turns off the signed-in user's two-factor sign-in,
// with a current code.
func (s *Server) disableTwoFactor(w http.ResponseWriter, r *http.Request) {
	s.twoFactorCode(w, r, "2fa.disable", s.Store.DisableTwoFactor)
}

// twoFactorCode checks the signed-in user's authenticator code with
// apply, which turns two-factor sign-in on or off, and audits it as action.
// Wrong codes count towards the failed attempts from the address and by
// the session (see beginCheck).
func (s *Server) twoFactorCode(w http.ResponseWriter, r *http.Request, action string, apply func(context.Context, int64, string) error) {
	p := who(r)
	if p.UserID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the admin token has no account to protect"})
		return
	}
	check := s.beginCheck(w, r, p.Name, "too many failed attempts; try again in 15 minutes")
	if check == nil {
		return
	}
	defer check.done()
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	switch err := apply(r.Context(), p.UserID, req.Code); {
	case err == nil:
	case errors.Is(err, store.ErrBadCode):
		check.failed()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	case errors.Is(err, store.ErrNoTwoFactorSetup):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	default:
		s.internalError(w, action, err)
		return
	}
	s.audit(r, "", action, "")
	w.WriteHeader(http.StatusNoContent)
}

// accessNote describes a camera access list for the audit log.
func accessNote(a *store.CameraAccess) string {
	if a == nil {
		return ""
	}
	return fmt.Sprintf(" %d cameras, groups %q", len(a.Cameras), a.Groups)
}

// eventUsername is a username someone typed at the sign-in page, as
// failed sign-in events carry it: anyone can type anything there, so it
// is cut to 64 characters before it reaches rules, emails and chats.
func eventUsername(name string) string { return truncate(name, 64) }
