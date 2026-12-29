package admin

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Brute-force protection of every sign-in form. Failures are counted per
// address and per account. An attempt takes its place in both counts before
// its credentials are checked, so a burst of simultaneous attempts gets no
// more guesses than the limit, and gives it back if it did not fail.
//
// Signing in forgives only the failures made against that same account: a
// user of the console must not be able to clear the count of their guesses
// at someone else's password, root's above all.

const (
	maxLoginFailures = 10
	loginWindow      = 15 * time.Minute

	// maxRootFailures is the limit on root's account from all addresses
	// together. It is higher than a user's because a locked root has no
	// administrator to turn to: one address alone, stopped by its own limit,
	// can never reach it.
	maxRootFailures = 100
)

// sweepAbove is how many tracked IPs make the limiter drop the ones whose
// failures all left the window (at most once per window): an IP that failed
// once and never came back would otherwise be kept forever, and rotating
// addresses (cheap with IPv6) would grow the map without bound.
const sweepAbove = 10000

// accountLimit is the limiter entry of one account: failures against it count
// whatever IP they come from, so spreading guesses over many addresses does
// not help. (It also means someone can lock an account for a while by
// failing on purpose; the window is short and an admin can still help.)
func accountLimit(accessKey string) string { return "key:" + accessKey }

// loginTry is one attempt, counted under one or more entries of the limiter.
type loginTry struct {
	at      time.Time
	account string // whose credentials were tried; "" if unknown
	pending bool   // still being checked
}

// loginLimiter refuses attempts on an entry (an IP or an account) that has
// too many failures within loginWindow, until the window passes.
type loginLimiter struct {
	mu        sync.Mutex
	tries     map[string][]*loginTry
	now       func() time.Time
	lastSweep time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{tries: map[string][]*loginTry{}, now: time.Now}
}

// filter keeps the tries of an entry that keep accepts.
func (l *loginLimiter) filter(entry string, keep func(*loginTry) bool) []*loginTry {
	old := l.tries[entry]
	kept := old[:0]
	for _, t := range old {
		if keep(t) {
			kept = append(kept, t)
		}
	}
	clear(old[len(kept):])
	if len(kept) == 0 {
		delete(l.tries, entry)
		return nil
	}
	l.tries[entry] = kept
	return kept
}

func (l *loginLimiter) recent(entry string) []*loginTry {
	cutoff := l.now().Add(-loginWindow)
	return l.filter(entry, func(t *loginTry) bool { return t.at.After(cutoff) })
}

// wait returns how long an entry with these tries must wait, or 0.
func (l *loginLimiter) wait(tries []*loginTry, limit int) time.Duration {
	if len(tries) < limit {
		return 0
	}
	for _, t := range tries {
		if t.pending {
			return time.Second // its place may be given back at any moment
		}
	}
	return tries[len(tries)-limit].at.Add(loginWindow).Sub(l.now())
}

// blocked returns how long ip must wait, or 0.
func (l *loginLimiter) blocked(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.wait(l.recent(ip), maxLoginFailures)
}

// signInAttempt is an attempt in progress. It ends with failed or succeeded;
// cancel, deferred, gives its place back when neither happened.
type signInAttempt struct {
	l       *loginLimiter
	try     *loginTry
	entries []string
	settled bool
}

// begin starts an attempt on account's credentials ("" while unknown).
func (l *loginLimiter) begin(account string) *signInAttempt {
	return &signInAttempt{l: l, try: &loginTry{at: l.now(), account: account, pending: true}}
}

// reserve counts the attempt under entry, unless it reached limit: then it
// returns how long to wait.
func (a *signInAttempt) reserve(entry string, limit int) time.Duration {
	l := a.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if wait := l.wait(l.recent(entry), limit); wait > 0 {
		return wait
	}
	l.tries[entry] = append(l.tries[entry], a.try)
	a.entries = append(a.entries, entry)
	if len(l.tries) > sweepAbove && l.now().Sub(l.lastSweep) >= loginWindow {
		l.lastSweep = l.now()
		for other := range l.tries {
			l.recent(other) // deletes the entry once nothing recent is left
		}
	}
	return 0
}

// reserveAccount counts the attempt against an existing account too.
func (a *signInAttempt) reserveAccount(accessKey string, limit int) time.Duration {
	a.l.mu.Lock()
	a.try.account = accessKey
	a.l.mu.Unlock()
	return a.reserve(accountLimit(accessKey), limit)
}

// failed leaves the attempt counted.
func (a *signInAttempt) failed() {
	a.l.mu.Lock()
	defer a.l.mu.Unlock()
	a.settled, a.try.pending = true, false
}

// succeeded forgets the attempt and the earlier failures on its account,
// under the same entries.
func (a *signInAttempt) succeeded() {
	a.remove(func(t *loginTry) bool {
		return t == a.try || (!t.pending && t.account != "" && t.account == a.try.account)
	})
}

// cancel forgets an attempt that neither failed nor succeeded.
func (a *signInAttempt) cancel() {
	a.remove(func(t *loginTry) bool { return t == a.try })
}

func (a *signInAttempt) remove(drop func(*loginTry) bool) {
	a.l.mu.Lock()
	defer a.l.mu.Unlock()
	if a.settled {
		return
	}
	a.settled = true
	for _, entry := range a.entries {
		a.l.filter(entry, func(t *loginTry) bool { return !drop(t) })
	}
}

const (
	tooManySignIns   = "Too many failed sign-in attempts. Try again later."
	tooManyOnAccount = "Too many failed attempts on this account. Try again later."
)

// mustWait answers 429 and returns true when wait is not zero.
func mustWait(w http.ResponseWriter, wait time.Duration, message string) bool {
	if wait <= 0 {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	writeError(w, http.StatusTooManyRequests, "too_many_attempts", message)
	return true
}
