package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRealIP(t *testing.T) {
	trusted, err := ParseTrustedProxies("172.16.0.0/12, 10.0.0.5")
	if err != nil {
		t.Fatal(err)
	}
	var seen string
	h := RealIP(trusted, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.RemoteAddr }))
	for _, tc := range []struct {
		name, remote, xff, realIP, want string
	}{
		{"proxy forwards the client", "172.21.0.1:5000", "203.0.113.7", "", "203.0.113.7:5000"},
		{"client cannot forge left entries", "172.21.0.1:5000", "1.1.1.1, 203.0.113.7", "", "203.0.113.7:5000"},
		{"chained trusted proxies are skipped", "172.21.0.1:5000", "203.0.113.7, 10.0.0.5", "", "203.0.113.7:5000"},
		{"X-Real-IP without X-Forwarded-For", "10.0.0.5:5000", "", "198.51.100.2", "198.51.100.2:5000"},
		{"untrusted peer: headers ignored", "198.51.100.9:5000", "1.1.1.1", "2.2.2.2", "198.51.100.9:5000"},
		{"malformed header: keep the proxy", "172.21.0.1:5000", "not-an-ip", "", "172.21.0.1:5000"},
		{"no header: keep the proxy", "172.21.0.1:5000", "", "", "172.21.0.1:5000"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if tc.realIP != "" {
			r.Header.Set("X-Real-IP", tc.realIP)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if seen != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, seen, tc.want)
		}
	}
}

func TestRealIPDisabled(t *testing.T) {
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	if h := RealIP(nil, next); h == nil {
		t.Fatal("nil handler")
	}
	if _, err := ParseTrustedProxies("10.0.0.0/33"); err == nil {
		t.Error("bad CIDR accepted")
	}
	if _, err := ParseTrustedProxies("proxy.example.com"); err == nil {
		t.Error("host name accepted")
	}
}

func TestClientNetwork(t *testing.T) {
	for ip, want := range map[string]string{
		"203.0.113.7":            "203.0.113.7",
		"::ffff:203.0.113.7":     "203.0.113.7",
		"2001:db8:1:2:3:4:5:6":   "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::1":   "2001:db8:1:2::/64",
		"2001:db8:1:3::1":        "2001:db8:1:3::/64",
		"fe80::1%eth0":           "fe80::/64",
		"not an address, though": "not an address, though",
	} {
		if got := ClientNetwork(ip); got != want {
			t.Errorf("%s: %s, want %s", ip, got, want)
		}
	}
}

func TestWarnUntrustedProxy(t *testing.T) {
	trusted, _ := ParseTrustedProxies("172.16.0.0/12")
	for _, tc := range []struct {
		name, remote, xff string
		want              int
	}{
		{"unknown proxy", "192.168.1.10:5000", "203.0.113.7", 1},
		{"proxy on the same machine", "127.0.0.1:5000", "203.0.113.7", 1},
		{"trusted proxy", "172.21.0.1:5000", "203.0.113.7", 0},
		{"direct client", "192.168.1.10:5000", "", 0},
		{"header forged from outside", "198.51.100.9:5000", "203.0.113.7", 0},
	} {
		var logged bytes.Buffer
		served := 0
		h := WarnUntrustedProxy(slog.New(slog.NewTextHandler(&logged, nil)), trusted)(
			http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
		for range 3 {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.remote
			if tc.xff != "" {
				r.Header.Set("X-Forwarded-For", tc.xff)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
		}
		if n := strings.Count(logged.String(), "BIN_TRUSTED_PROXIES"); n != tc.want || served != 3 {
			t.Errorf("%s: %d warnings, want %d; served %d", tc.name, n, tc.want, served)
		}
	}
}
