package admin

import (
	"encoding/json"
	"net"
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
	if try.reserveFrom(ip, account) > 0 || (account != "" && try.reserveAccount(account, limit) > 0) {
		return false
	}
	try.failed()
	return true
}

func (l *loginLimiter) succeedAs(t *testing.T, ip, account string) {
	t.Helper()
	try := l.begin("")
	defer try.cancel()
	if try.reserveFrom(ip, account) > 0 || try.reserveAccount(account, maxLoginFailures) > 0 {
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
		if l.failAs("2001:db8:0:"+strconv.Itoa(i)+"::1", "root", maxRootFailures) {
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
		if try.reserveFrom("192.0.2.1", "ana") > 0 || try.reserveAccount("ana", maxLoginFailures) > 0 {
			t.Fatal("refused without failures")
		}
		try.cancel()
	}
	if len(l.tries) != 0 {
		t.Errorf("entries left: %v", l.tries)
	}
}

// signInFrom signs in from a chosen address and returns the status and error.
func (e *env) signInFrom(ip, path, body string) (int, apiError) {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.RemoteAddr = net.JoinHostPort(ip, "1000")
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	var out apiError
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func loginForm(accessKey, secret string) string {
	return `{"accessKey":"` + accessKey + `","secretKey":"` + secret + `"}`
}

// People behind one address (an office, a proxy bin does not know) do not
// lock each other out.
func TestSharedAddress(t *testing.T) {
	e := newEnv(t)
	e.login()
	ana, _ := newUser(t, e, map[string]any{"name": "ana"})
	bob, _ := newUser(t, e, map[string]any{"name": "bob"})
	const office = "198.51.100.1"
	for range maxLoginFailures + 2 {
		e.signInFrom(office, "/api/v1/login", loginForm(ana.AccessKey, "forgotten"))
	}
	if code, _ := e.signInFrom(office, "/api/v1/login", loginForm(ana.AccessKey, "User-pass5")); code != 429 {
		t.Errorf("ana after her failures: %d", code)
	}
	if code, _ := e.signInFrom(office, "/api/v1/login", loginForm(bob.AccessKey, "User-pass5")); code != 200 {
		t.Errorf("bob, who failed nothing: %d", code)
	}
	if code, _ := e.signInFrom(office, "/api/v1/login", loginForm(rootAK, rootSK)); code != 200 {
		t.Errorf("root, who failed nothing: %d", code)
	}
}

// The limits do not tell which accounts exist: a made-up name is refused
// after as many failures, with the same answer.
func TestLimitDoesNotTellNamesApart(t *testing.T) {
	e := newEnv(t)
	e.login()
	for i, path := range []string{"/api/v1/login", "/api/v1/login/activate"} {
		key, _ := newUser(t, e, map[string]any{"name": "real" + strconv.Itoa(i)})
		attempts := func(ip, name string) string {
			var answers []string
			for range maxLoginFailures + 1 {
				code, out := e.signInFrom(ip, path, loginForm(name, "wrong"))
				answers = append(answers, strconv.Itoa(code)+" "+out.Error+" "+out.Message)
			}
			return strings.Join(answers, "\n")
		}
		real := attempts("203.0.113."+strconv.Itoa(2*i), key.AccessKey)
		fake := attempts("203.0.113."+strconv.Itoa(2*i+1), "NOSUCHACCOUNT0000000")
		if real != fake || strings.Count(fake, "429 too_many_attempts") != 1 {
			t.Errorf("%s: a real account answers\n%s\na made-up one\n%s", path, real, fake)
		}
	}
}

// One address cannot try a few passwords on every account.
func TestAddressLimitOverManyNames(t *testing.T) {
	l := newLoginLimiter()
	allowed := 0
	for i := range 3 * maxAddressFailures {
		if l.failAs("192.0.2.1", "user"+strconv.Itoa(i), maxLoginFailures) {
			allowed++
		}
	}
	if allowed != maxAddressFailures {
		t.Errorf("%d names tried, want %d", allowed, maxAddressFailures)
	}
	if l.blocked("192.0.2.1") == 0 || l.blocked("192.0.2.2") > 0 {
		t.Error("the address is not blocked, or its neighbour is")
	}
}

// All the addresses of one IPv6 network are one client's.
func TestLimitCountsIPv6Networks(t *testing.T) {
	l := newLoginLimiter()
	allowed := 0
	for i := range 3 * maxLoginFailures {
		if l.failAs("2001:db8:1:2::"+strconv.Itoa(i), "root", maxRootFailures) {
			allowed++
		}
	}
	if allowed != maxLoginFailures {
		t.Errorf("%d guesses from one network, want %d", allowed, maxLoginFailures)
	}
	if !l.failAs("2001:db8:1:3::1", "root", maxRootFailures) {
		t.Error("another network is refused too")
	}
}

// A directory takes "Ana" and "ana " for the same person, and so must the limit.
func TestLDAPNamesCountAsOne(t *testing.T) {
	e := newEnv(t)
	e.login()
	refused, err := net.Listen("tcp", "127.0.0.1:0") // a directory nobody answers at
	if err != nil {
		t.Fatal(err)
	}
	refused.Close()
	if code := e.call("PUT", "/api/v1/identity/ldap", map[string]any{
		"enabled": true, "serverAddr": refused.Addr().String(), "tlsMode": "none",
		"userDnSearchBase": "ou=people,dc=example,dc=com", "userDnSearchFilter": "(uid=%s)",
		"groupSearchBase": "ou=groups,dc=example,dc=com", "groupSearchFilter": "(member=%d)",
		"adminGroupDn": "cn=admins,ou=groups,dc=example,dc=com",
	}, nil); code != 200 {
		t.Fatalf("configure: %d", code)
	}
	names := []string{"ana maria", "Ana Maria", "ANA  MARIA", " ana maria "}
	last := 0
	for i := range maxLoginFailures + 1 {
		// An empty password is refused without asking the directory.
		last, _ = e.signInFrom("192.0.2.1", "/api/v1/login/ldap", `{"username":"`+names[i%len(names)]+`","password":""}`)
		if i < maxLoginFailures && last != 401 {
			t.Fatalf("failure %d: %d", i+1, last)
		}
	}
	if last != 429 {
		t.Errorf("after %d failures written in different ways: %d", maxLoginFailures, last)
	}
}
