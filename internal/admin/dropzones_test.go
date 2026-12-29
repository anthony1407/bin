package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// upload sends a file to a dropzone the way the public page does: no session,
// only the token header.
func (e *env) dropzoneUpload(token, name, body string) (int, map[string]string) {
	e.t.Helper()
	req, _ := http.NewRequest("PUT", e.console+"/api/v1/public/dropzone/files?name="+urlQuery(name), strings.NewReader(body))
	req.Header.Set(dropzoneTokenHeader, token)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/141.0 Safari/537.36")
	resp, err := http.DefaultClient.Do(req) // no cookie jar: an outside uploader
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]string{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestDropzones(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "inbox"}, nil)

	var dz dropzoneJSON
	if code := e.call("POST", "/api/v1/dropzones", map[string]any{
		"bucket": "inbox", "prefix": "clients", "note": "Send the signed contract", "expiresIn": 3600, "maxBytes": 10,
	}, &dz); code != 201 || dz.Prefix != "clients/" || !strings.Contains(dz.URL, "/upload#") {
		t.Fatalf("create: %d %+v", code, dz)
	}
	token := dz.URL[strings.Index(dz.URL, "#")+1:]

	if code := e.call("POST", "/api/v1/dropzones", map[string]any{
		"bucket": "missing", "expiresIn": 3600, "maxBytes": 10,
	}, nil); code != 404 {
		t.Errorf("unknown bucket: %d", code)
	}

	// The public page learns the note and limits, not where files go.
	req, _ := http.NewRequest("GET", e.console+"/api/v1/public/dropzone", nil)
	req.Header.Set(dropzoneTokenHeader, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if resp.StatusCode != 200 || info["note"] != "Send the signed contract" || info["bucket"] != nil {
		t.Errorf("public info: %d %v", resp.StatusCode, info)
	}

	if code, out := e.dropzoneUpload(token, "../../secret/contract.pdf", "signed"); code != 201 || out["name"] != "contract.pdf" {
		t.Errorf("upload: %d %v", code, out)
	}
	// A second file with the same name is kept apart, never overwriting.
	if code, out := e.dropzoneUpload(token, "contract.pdf", "again"); code != 201 || out["name"] != "contract (1).pdf" {
		t.Errorf("same name: %d %v", code, out)
	}
	var listed struct{ Objects []objectJSON }
	e.call("GET", "/api/v1/buckets/inbox/objects?prefix=clients/", nil, &listed)
	if len(listed.Objects) != 2 || listed.Objects[0].Key != "clients/contract (1).pdf" || listed.Objects[1].Key != "clients/contract.pdf" {
		t.Errorf("stored: %+v", listed.Objects)
	}

	if code, _ := e.dropzoneUpload(token, "big.bin", "more than ten bytes"); code != 413 {
		t.Errorf("over the limit: %d", code)
	}
	if code, _ := e.dropzoneUpload("wrong-token", "x.txt", "x"); code != 404 {
		t.Errorf("bad token: %d", code)
	}
	if code, _ := e.dropzoneUpload(token, "..", "x"); code != 400 {
		t.Errorf("bad name: %d", code)
	}

	// Listing shows the link again; deleting it stops uploads at once.
	var list struct{ Dropzones []dropzoneJSON }
	if e.call("GET", "/api/v1/dropzones", nil, &list); len(list.Dropzones) != 1 || list.Dropzones[0].URL != dz.URL {
		t.Errorf("list: %+v", list.Dropzones)
	}
	// The console sees what came in through the link: rejected uploads are not counted.
	if got := list.Dropzones[0]; got.Uploads != 2 || got.UploadedBytes != int64(len("signed")+len("again")) || got.LastUploadAt == nil {
		t.Errorf("summary: %+v", got)
	}
	var uploads struct{ Uploads []dropzoneUploadJSON }
	if code := e.call("GET", "/api/v1/dropzones/"+dz.ID+"/uploads", nil, &uploads); code != 200 || len(uploads.Uploads) != 2 ||
		uploads.Uploads[0].Name != "contract (1).pdf" || uploads.Uploads[0].Key != "clients/contract (1).pdf" || uploads.Uploads[1].Size != 6 {
		t.Errorf("uploads: %d %+v", code, uploads.Uploads)
	}
	if u := uploads.Uploads[0]; u.Remote != "127.0.0.1" || !strings.Contains(u.UserAgent, "Chrome/141") {
		t.Errorf("uploader not recorded: %+v", u)
	}
	if code := e.call("DELETE", "/api/v1/dropzones/"+dz.ID, nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code, _ := e.dropzoneUpload(token, "late.txt", "x"); code != 404 {
		t.Errorf("after delete: %d", code)
	}
}

func TestCleanFileName(t *testing.T) {
	for in, want := range map[string]string{
		"report.pdf":             "report.pdf",
		"a/b/c.txt":              "c.txt",
		`C:\Users\me\photo.jpg`:  "photo.jpg",
		"bad\x00\nname.txt":      "badname.txt",
		"..":                     "",
		"":                       "",
		strings.Repeat("a", 300): "",
	} {
		if got := cleanFileName(in); got != want {
			t.Errorf("cleanFileName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := numberedName("archive.tar.gz", 2); got != "archive.tar (2).gz" {
		t.Errorf("numberedName = %q", got)
	}
	if got := numberedName(".env", 1); got != ".env (1)" {
		t.Errorf("numberedName = %q", got)
	}
}

// A link stops accepting files once it received maxFiles of them.
func TestDropzoneFileLimit(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "inbox"}, nil)
	var dz dropzoneJSON
	if code := e.call("POST", "/api/v1/dropzones", map[string]any{
		"bucket": "inbox", "expiresIn": 3600, "maxBytes": 10, "maxFiles": 2,
	}, &dz); code != 201 || dz.MaxFiles != 2 {
		t.Fatalf("create: %d %+v", code, dz)
	}
	token := dz.URL[strings.Index(dz.URL, "#")+1:]
	for i, want := range []int{201, 201, 403} {
		if code, _ := e.dropzoneUpload(token, "f.txt", "x"); code != want {
			t.Errorf("upload %d: %d, want %d", i+1, code, want)
		}
	}
	var def dropzoneJSON
	e.call("POST", "/api/v1/dropzones", map[string]any{"bucket": "inbox", "expiresIn": 3600, "maxBytes": 10}, &def)
	if def.MaxFiles != defaultDropzoneFiles {
		t.Errorf("default limit: %d", def.MaxFiles)
	}
	if code := e.call("POST", "/api/v1/dropzones", map[string]any{
		"bucket": "inbox", "expiresIn": 3600, "maxBytes": 10, "maxFiles": maxDropzoneFiles + 1,
	}, nil); code != 400 {
		t.Errorf("limit above the maximum: %d", code)
	}
}

// IPs whose failures left the window are forgotten once many are tracked.
func TestLoginLimiterForgetsOldIPs(t *testing.T) {
	now := time.Now()
	l := newLoginLimiter()
	l.now = func() time.Time { return now }
	for i := range sweepAbove {
		l.failAs("10.0."+strconv.Itoa(i/256)+"."+strconv.Itoa(i%256), "", 0)
	}
	now = now.Add(loginWindow + time.Second)
	l.failAs("192.0.2.1", "", 0)
	l.failAs("192.0.2.2", "", 0)
	if len(l.tries) != 4 { // each address, and the name tried from it
		t.Errorf("%d entries after the sweep, want 4", len(l.tries))
	}
}

// newDropzone makes a bucket "inbox" and a link into it for maxFiles files,
// and returns the link's ID and token.
func newDropzone(t *testing.T, e *env, maxFiles int) (id, token string) {
	t.Helper()
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "inbox"}, nil)
	var dz dropzoneJSON
	if code := e.call("POST", "/api/v1/dropzones", map[string]any{
		"bucket": "inbox", "expiresIn": 3600, "maxBytes": 10, "maxFiles": maxFiles,
	}, &dz); code != 201 {
		t.Fatalf("create: %d", code)
	}
	return dz.ID, dz.URL[strings.Index(dz.URL, "#")+1:]
}

// slowUpload starts a two-byte upload that stops after the first byte until
// the returned writer gets the other one. The channel gets its status. It
// skips the network, where a refusal only arrives once the body was sent.
func (e *env) slowUpload(token, name string) (*io.PipeWriter, <-chan int) {
	body, w := io.Pipe()
	req := httptest.NewRequest("PUT", "/api/v1/public/dropzone/files?name="+name, body)
	req.ContentLength = 2
	req.Header.Set(dropzoneTokenHeader, token)
	status := make(chan int, 1)
	go func() {
		answer := httptest.NewRecorder()
		e.handler.ServeHTTP(answer, req)
		body.Close() // as a server does: ends writes nobody reads
		status <- answer.Code
	}()
	go w.Write([]byte("a")) // a refused upload may never read it
	return w, status
}

// Uploads running at the same moment count towards the limit together.
func TestDropzoneLimitHoldsForUploadsAtTheSameMoment(t *testing.T) {
	e := newEnv(t)
	id, token := newDropzone(t, e, 2)

	const uploads = 6
	var writers []*io.PipeWriter
	results := make(chan int, uploads)
	for i := range uploads {
		w, status := e.slowUpload(token, "f"+strconv.Itoa(i))
		writers = append(writers, w)
		go func() { results <- <-status }()
	}
	// All but two are refused while those two still run.
	for range uploads - 2 {
		select {
		case code := <-results:
			if code != 403 {
				t.Errorf("status %d while two uploads run, want 403", code)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("more uploads than the limit are running")
		}
	}
	for _, w := range writers {
		go func() {
			w.Write([]byte("b"))
			w.Close()
		}()
	}
	for range 2 {
		select {
		case code := <-results:
			if code != 201 {
				t.Errorf("upload with a place: %d", code)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("an upload with a place never ended")
		}
	}
	if n, _ := e.store.DropzoneUploadCount(context.Background(), id); n != 2 {
		t.Errorf("%d files recorded, want 2", n)
	}
	if code, _ := e.dropzoneUpload(token, "late", "x"); code != 403 {
		t.Errorf("after the limit: %d", code)
	}
}

// An upload cut half way gives its place back.
func TestDropzoneCutUploadFreesItsPlace(t *testing.T) {
	e := newEnv(t)
	_, token := newDropzone(t, e, 1)
	// Of two, the one refused shows that the other holds the only place.
	w1, first := e.slowUpload(token, "cut1")
	w2, second := e.slowUpload(token, "cut2")
	other := first
	select {
	case code := <-first:
		other = second
		if code != 403 {
			t.Fatalf("status %d, want 403", code)
		}
	case code := <-second:
		if code != 403 {
			t.Fatalf("status %d, want 403", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("both uploads are running")
	}
	w1.CloseWithError(errors.New("connection lost"))
	w2.CloseWithError(errors.New("connection lost"))
	<-other
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, _ := e.dropzoneUpload(token, "whole", "x")
		if code == 201 {
			return
		}
		if code != 403 || time.Now().After(deadline) {
			t.Fatalf("after the cut: %d", code)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A file whose uploader left without waiting for the answer still counts:
// otherwise hanging up in time would get around the limit.
func TestDropzoneCountsUploadsOfClientsThatLeft(t *testing.T) {
	e := newEnv(t)
	id, token := newDropzone(t, e, 1)
	h := &Handler{opts: Options{Store: e.store, Log: slog.New(slog.DiscardHandler)}}
	gone, hangUp := context.WithCancel(context.Background())
	hangUp()
	h.recordDropzoneUpload(httptest.NewRequest("PUT", "/", nil).WithContext(gone), id, "gone", 1)
	if n, _ := e.store.DropzoneUploadCount(context.Background(), id); n != 1 {
		t.Errorf("%d uploads recorded, want 1", n)
	}
	if code, _ := e.dropzoneUpload(token, "more", "x"); code != 403 {
		t.Errorf("over the limit: %d", code)
	}
}

// A file recorded while others run is counted once, not twice.
func TestDropzoneSlots(t *testing.T) {
	s := newDropzoneSlots()
	recorded := 0
	take := func() func(bool) {
		done, ok, err := s.take("dz", 3, func() (int, error) { return recorded, nil })
		if err != nil || !ok {
			return nil
		}
		return done
	}
	a, b := take(), take()
	recorded++
	a(true)
	c := take()
	if c == nil {
		t.Fatal("no place for the third of three files")
	}
	if take() != nil {
		t.Fatal("a fourth file got a place")
	}
	b(false) // failed: its place is free again
	d := take()
	if d == nil {
		t.Fatal("a failed upload kept its place")
	}
	recorded += 2
	c(true)
	d(true)
	if len(s.m) != 0 {
		t.Errorf("%d dropzones still tracked with nothing running", len(s.m))
	}
	if take() != nil {
		t.Error("a place after the limit")
	}
	failed := errors.New("no database")
	if _, _, err := s.take("dz", 3, func() (int, error) { return 0, failed }); !errors.Is(err, failed) {
		t.Errorf("a failed count: %v", err)
	}
}
