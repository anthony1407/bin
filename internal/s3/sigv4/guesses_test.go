package sigv4

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"bin/internal/s3/s3err"
)

func signedGet(remote string) *http.Request {
	r := httptest.NewRequest("GET", "/b/k", nil)
	r.RemoteAddr = remote
	sign(r, UnsignedPayload)
	return r
}

func TestShortSecretGuessesAreLimited(t *testing.T) {
	now := testNow
	v := testVerifier()
	v.Now = func() time.Time { return now }
	v.Store = StaticStore{testAK: "short"} // requests are signed with testSecret
	for i := range maxGuesses {
		if _, err := v.Verify(signedGet("192.0.2.1:1000")); !errors.Is(err, s3err.ErrSignatureDoesNotMatch) {
			t.Fatalf("guess %d: %v", i+1, err)
		}
	}
	if _, err := v.Verify(signedGet("192.0.2.1:2000")); !errors.Is(err, s3err.ErrSlowDown) {
		t.Errorf("after %d guesses: %v", maxGuesses, err)
	}
	if _, err := v.Verify(signedGet("192.0.2.2:1000")); !errors.Is(err, s3err.ErrSignatureDoesNotMatch) {
		t.Errorf("another address: %v", err)
	}
	for i := range maxGuesses { // any address of one IPv6 network is the same caller
		v.Verify(signedGet("[2001:db8:1:2::" + strconv.Itoa(i) + "]:1000"))
	}
	if _, err := v.Verify(signedGet("[2001:db8:1:2:ffff::]:1000")); !errors.Is(err, s3err.ErrSlowDown) {
		t.Errorf("after %d guesses from one IPv6 network: %v", maxGuesses, err)
	}
	now = now.Add(guessWindow)
	r := signedGet("192.0.2.1:1000")
	if _, err := v.Verify(r); errors.Is(err, s3err.ErrSlowDown) {
		t.Error("still limited after the window")
	}
}

// Wrong signatures never lock out the clients of a secret nobody can guess.
func TestLongSecretIsNeverLimited(t *testing.T) {
	v := testVerifier()
	for range maxGuesses + 1 {
		r := signedGet("192.0.2.1:1000")
		r.URL.Path = "/b/other"
		if _, err := v.Verify(r); !errors.Is(err, s3err.ErrSignatureDoesNotMatch) {
			t.Fatal(err)
		}
	}
	if _, err := v.Verify(signedGet("192.0.2.1:1000")); err != nil {
		t.Errorf("right signature: %v", err)
	}
}

func TestUnsignedAmzHeadersAreRefused(t *testing.T) {
	presigned := func(name string) *http.Request {
		u, err := Presign("PUT", "http://bin.example/b/k", testAK, testSecret, "us-east-1", time.Hour, testNow)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("PUT", u, nil)
		r.Header.Set(name, "x")
		return r
	}
	header := func(name string) *http.Request {
		r := signedGet("192.0.2.1:1000")
		if r.Header.Get(name) == "" {
			r.Header.Set(name, "x")
		}
		return r
	}
	for name, ok := range map[string]bool{
		"X-Amz-Copy-Source": false, "X-Amz-Meta-Owner": false, "X-Amz-Tagging": false,
		"X-Amz-Date": true, "X-Amz-Content-Sha256": true, "X-Amz-Cf-Id": true, "Content-Type": true,
	} {
		for kind, r := range map[string]*http.Request{"presigned": presigned(name), "header": header(name)} {
			_, err := testVerifier().Verify(r)
			if ok && err != nil {
				t.Errorf("%s, unsigned %s: %v", kind, name, err)
			}
			if !ok && !errors.Is(err, s3err.ErrAccessDenied) {
				t.Errorf("%s, unsigned %s: got %v, want AccessDenied", kind, name, err)
			}
		}
	}

	r := httptest.NewRequest("PUT", "/b/k", nil)
	r.Header.Set("X-Amz-Copy-Source", "b/other")
	sign(r, UnsignedPayload, "x-amz-copy-source")
	if _, err := testVerifier().Verify(r); err != nil {
		t.Errorf("signed copy source: %v", err)
	}
}
