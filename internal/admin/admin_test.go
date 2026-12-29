package admin

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	h := NewHandler(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/health", nil))
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || body["status"] != "ok" || body["version"] == "" {
		t.Errorf("got %d %v", rec.Code, body)
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Error("missing request id")
	}
}

func TestUnknownAPIRouteIsJSON(t *testing.T) {
	h := NewHandler(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/nope", nil))
	if rec.Code != 404 || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("got %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// The settings page shows when bin's own certificate expires.
func TestInfoCertificateExpiry(t *testing.T) {
	e := newEnv(t)
	e.login()
	var info struct {
		IsTLS      bool
		TLSExpires *time.Time
	}
	if code := e.call("GET", "/api/v1/info", nil, &info); code != 200 || info.IsTLS || info.TLSExpires != nil {
		t.Errorf("without a certificate: %d %+v", code, info)
	}
	expires := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	h := &Handler{opts: Options{Store: e.store, TLSExpires: func() time.Time { return expires }}}
	w := httptest.NewRecorder()
	h.info(w, httptest.NewRequest("GET", "https://bin.example/api/v1/info", nil))
	json.Unmarshal(w.Body.Bytes(), &info)
	if !info.IsTLS || info.TLSExpires == nil || !info.TLSExpires.Equal(expires) {
		t.Errorf("with one: %s", w.Body)
	}
}
