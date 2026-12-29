package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeCert writes a self-signed certificate for 127.0.0.1 over the files.
func writeCert(t *testing.T, certFile, keyFile string, serial int64, expires time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: expires,
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	for name, block := range map[string]*pem.Block{
		certFile: {Type: "CERTIFICATE", Bytes: der}, keyFile: {Type: "PRIVATE KEY", Bytes: keyDER},
	} {
		if err := os.WriteFile(name, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
		// Files written in the same tick of the clock must differ too.
		os.Chtimes(name, time.Time{}, time.Now().Add(time.Duration(serial)*time.Second))
	}
}

func certFiles(t *testing.T) (certFile, keyFile string) {
	dir := t.TempDir()
	return filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
}

func serialOf(t *testing.T, c *Certificate) int64 {
	t.Helper()
	cert, err := c.get(nil)
	if err != nil {
		t.Fatal(err)
	}
	return cert.Leaf.SerialNumber.Int64()
}

func TestRunServesHTTPS(t *testing.T) {
	certFile, keyFile := certFiles(t)
	writeCert(t, certFile, keyFile, 1, time.Now().Add(90*24*time.Hour))
	cert, err := LoadCertificate(certFile, keyFile, discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan string, 1), make(chan error, 1)
	go func() {
		done <- Run(ctx, discard, func(b []Bound) { ready <- b[0].Addr.String() },
			Listener{Name: "t", Addr: "127.0.0.1:0", TLS: cert, Handler: http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Proto) })})
	}()
	addr := <-ready

	pool := x509.NewCertPool()
	pool.AddCert(cert.cert.Leaf)
	get := func(url string, conf *tls.Config) (int, string, error) {
		tr := &http.Transport{TLSClientConfig: conf, ForceAttemptHTTP2: true}
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get(url)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body), nil
	}
	if code, body, err := get("https://"+addr, &tls.Config{RootCAs: pool}); err != nil || code != 200 || body != "HTTP/1.1" {
		t.Errorf("https: %d %q %v", code, body, err)
	}
	if code, _, err := get("http://"+addr, nil); err != nil || code != http.StatusBadRequest {
		t.Errorf("plain http on the https port: %d %v", code, err)
	}
	if _, _, err := get("https://"+addr, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}); err == nil {
		t.Error("TLS 1.1 accepted")
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run: %v", err)
	}
}

func TestCertificateReload(t *testing.T) {
	certFile, keyFile := certFiles(t)
	writeCert(t, certFile, keyFile, 1, time.Now().Add(90*24*time.Hour))
	var logged bytes.Buffer
	c, err := LoadCertificate(certFile, keyFile, slog.New(slog.NewTextHandler(&logged, nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c.now = func() time.Time { return now }

	// A renewal is served once the files are looked at again.
	renewed := time.Now().Add(180 * 24 * time.Hour).Truncate(time.Second)
	writeCert(t, certFile, keyFile, 2, renewed)
	if s := serialOf(t, c); s != 1 {
		t.Errorf("serial %d right after the change", s)
	}
	now = now.Add(certCheckEvery)
	if s := serialOf(t, c); s != 2 {
		t.Errorf("serial %d after the renewal, want 2", s)
	}
	if !c.Expires().Equal(renewed) {
		t.Errorf("expires %v, want %v", c.Expires(), renewed)
	}

	// Half a renewal (the new certificate with the old key) changes nothing,
	// says so once, and works when the key arrives.
	oldKey, _ := os.ReadFile(keyFile)
	writeCert(t, certFile, keyFile, 3, renewed)
	newKey, _ := os.ReadFile(keyFile)
	os.WriteFile(keyFile, oldKey, 0o600)
	for range 3 {
		now = now.Add(certCheckEvery)
		if s := serialOf(t, c); s != 2 {
			t.Fatalf("serial %d with half a renewal, want 2", s)
		}
	}
	if n := strings.Count(logged.String(), "cannot be read"); n != 1 {
		t.Errorf("%d warnings about the unreadable renewal, want 1", n)
	}
	os.WriteFile(keyFile, newKey, 0o600)
	os.Chtimes(keyFile, time.Time{}, time.Now().Add(time.Hour))
	now = now.Add(certCheckEvery)
	if s := serialOf(t, c); s != 3 {
		t.Errorf("serial %d once complete, want 3", s)
	}
	// Files that are gone do not stop the server either.
	os.Remove(certFile)
	now = now.Add(certCheckEvery)
	if s := serialOf(t, c); s != 3 {
		t.Errorf("serial %d without the file, want 3", s)
	}
}

func TestCertificateExpiryWarning(t *testing.T) {
	certFile, keyFile := certFiles(t)
	writeCert(t, certFile, keyFile, 1, time.Now().Add(30*24*time.Hour))
	var logged bytes.Buffer
	c, err := LoadCertificate(certFile, keyFile, slog.New(slog.NewTextHandler(&logged, nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c.now = func() time.Time { return now }
	warnings := func() int { return strings.Count(logged.String(), "expires soon") }
	if warnings() != 0 {
		t.Error("warned 30 days before")
	}
	now = now.Add(24 * 24 * time.Hour)
	for range 3 {
		serialOf(t, c)
		now = now.Add(certCheckEvery)
	}
	if n := warnings(); n != 1 {
		t.Errorf("%d warnings 6 days before, want 1", n)
	}
}

func TestLoadCertificateErrors(t *testing.T) {
	certFile, keyFile := certFiles(t)
	if _, err := LoadCertificate(certFile, keyFile, discard); err == nil || !strings.Contains(err.Error(), "cert.pem") {
		t.Errorf("missing file: %v", err)
	}
	writeCert(t, certFile, keyFile, 1, time.Now().Add(time.Hour))
	otherCert, otherKey := certFiles(t)
	writeCert(t, otherCert, otherKey, 2, time.Now().Add(time.Hour))
	if _, err := LoadCertificate(certFile, otherKey, discard); err == nil {
		t.Error("a key of another certificate was accepted")
	}
}

// Port scanners fail handshakes all day: that is not worth a warning.
func TestHandshakeErrorsAreNotWarnings(t *testing.T) {
	var logged bytes.Buffer
	l := errorLog(slog.New(slog.NewTextHandler(&logged, nil)))
	l.Print("http: TLS handshake error from 192.0.2.1:1234: EOF")
	if logged.Len() != 0 {
		t.Errorf("logged: %s", logged.String())
	}
	l.Print("http: superfluous response.WriteHeader call")
	if !strings.Contains(logged.String(), "level=WARN") {
		t.Errorf("other errors: %q", logged.String())
	}
}
