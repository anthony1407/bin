package admin

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// failAs records a failed attempt from ip, against account unless it is "".
// It reports whether the attempt was let through.
func (l *loginLimiter) failAs(ip, account string, limit int) bool {
	try := l.begin("")
	defer try.cancel()
	if try.reserve(ip, maxLoginFailures) > 0 || (account != "" && try.reserveAccount(account, limit) > 0) {
		return false
	}
	try.failed()
	return true
}

func (l *loginLimiter) succeedAs(t *testing.T, ip, account string) {
	t.Helper()
	try := l.begin("")
	defer try.cancel()
	if try.reserve(ip, maxLoginFailures) > 0 || try.reserveAccount(account, maxLoginFailures) > 0 {
		t.Fatalf("sign-in of %s from %s refused", account, ip)
	}
	try.succeeded()
}

// A user signing in must not clear the count of their guesses at root's
// secret: alternating both used to give endless guesses.
func TestSignInDoesNotForgiveGuessesAtRoot(t *testing.T) {
	e := newEnv(t)
	e.login()
	key, _ := newUser(t, e, map[string]any{"name": "mallory"})
	guesses := 0
	for i := range 3 * maxLoginFailures {
		if i%(maxLoginFailures-1) == 0 {
			e.asUser().signIn(key.AccessKey, "User-pass5")
		}
		if e.asUser().signIn(rootAK, "guess-"+strconv.Itoa(i)) == http.StatusUnauthorized {
			guesses++
		}
	}
	if guesses != maxLoginFailures {
		t.Errorf("%d guesses at root's secret were checked, want %d", guesses, maxLoginFailures)
	}
}

func TestSignInForgivesOwnFailures(t *testing.T) {
	l := newLoginLimiter()
	const ip = "192.0.2.1"
	for range 5 { // someone who often needs a few tries is never locked out
		for range maxLoginFailures - 1 {
			if !l.failAs(ip, "ana", maxLoginFailures) {
				t.Fatal("refused before the limit")
			}
		}
		l.succeedAs(t, ip, "ana")
	}
	if len(l.tries) != 0 {
		t.Errorf("entries left after signing in: %v", l.tries)
	}
}

// Guesses at root's secret spread over many addresses are limited too.
func TestRootLimitAcrossAddresses(t *testing.T) {
	l := newLoginLimiter()
	now := time.Now()
	l.now = func() time.Time { return now }
	allowed := 0
	for i := range 3 * maxRootFailures {
		if l.failAs("2001:db8::"+strconv.Itoa(i), "root", maxRootFailures) {
			allowed++
		}
	}
	if allowed != maxRootFailures {
		t.Errorf("%d guesses allowed, want %d", allowed, maxRootFailures)
	}
	now = now.Add(loginWindow + time.Second)
	if !l.failAs("192.0.2.1", "root", maxRootFailures) {
		t.Error("still locked after the window")
	}

	// End to end: the sign-in form applies it.
	e := newEnv(t)
	signIn := func(ip, secret string) int {
		r := httptest.NewRequest("POST", "/api/v1/login", strings.NewReader(`{"accessKey":"`+rootAK+`","secretKey":"`+secret+`"}`))
		r.RemoteAddr = ip + ":1000"
		w := httptest.NewRecorder()
		e.handler.ServeHTTP(w, r)
		return w.Code
	}
	for i := range maxRootFailures {
		if code := signIn("198.51.100."+strconv.Itoa(i), "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("guess %d: %d", i+1, code)
		}
	}
	if code := signIn("203.0.113.1", rootSK); code != http.StatusTooManyRequests {
		t.Errorf("root after %d failures from other addresses: %d", maxRootFailures, code)
	}
}

// Attempts sent at the same time get no more guesses than the limit.
func TestLoginBurst(t *testing.T) {
	e := newEnv(t)
	const burst = 4 * maxLoginFailures
	codes := make([]int, burst)
	var wg sync.WaitGroup
	for i := range burst {
		u := e.asUser()
		wg.Go(func() { codes[i] = u.signIn("nobody", "Wrong-pass"+strconv.Itoa(i)) })
	}
	wg.Wait()
	count := map[int]int{}
	for _, c := range codes {
		count[c]++
	}
	if count[http.StatusUnauthorized] != maxLoginFailures || count[http.StatusTooManyRequests] != burst-maxLoginFailures {
		t.Errorf("answers to %d simultaneous attempts: %v", burst, count)
	}
}

// Attempts that neither fail nor succeed (a missing second factor, a server
// error) give their place back.
func TestCanceledAttemptIsNotCounted(t *testing.T) {
	l := newLoginLimiter()
	for range 3 * maxLoginFailures {
		try := l.begin("")
		if try.reserve("192.0.2.1", maxLoginFailures) > 0 || try.reserveAccount("ana", maxLoginFailures) > 0 {
			t.Fatal("refused without failures")
		}
		try.cancel()
	}
	if len(l.tries) != 0 {
		t.Errorf("entries left: %v", l.tries)
	}
}
