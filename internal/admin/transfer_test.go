package admin

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"sort"
	"testing"
)

func TestCopyAndMoveObjects(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "src"}, nil)
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "dst"}, nil)
	e.call("PUT", "/api/v1/buckets/src/upload?key=a.txt", "a", nil)
	e.call("PUT", "/api/v1/buckets/src/upload?key=dir%2Fb.txt", "b", nil)
	e.call("PUT", "/api/v1/buckets/src/upload?key=dir%2Fsub%2Fc.txt", "c", nil)
	exists := func(bucket, key string) bool {
		return e.call("GET", "/api/v1/buckets/"+bucket+"/object?key="+key, nil, nil) == 200
	}
	var out struct{ Copied, Trashed int }

	// Copy into another bucket: originals stay, folders keep their layout.
	req := map[string]any{"keys": []string{"a.txt"}, "prefixes": []string{"dir/"}, "targetBucket": "dst", "targetPrefix": "archive"}
	if code := e.call("POST", "/api/v1/buckets/src/copy", req, &out); code != 200 || out.Copied != 3 || out.Trashed != 0 {
		t.Fatalf("copy: %d %+v", code, out)
	}
	for _, k := range []string{"archive/a.txt", "archive/dir/b.txt", "archive/dir/sub/c.txt"} {
		if !exists("dst", k) {
			t.Errorf("dst/%s not copied", k)
		}
	}
	if !exists("src", "a.txt") || !exists("src", "dir/sub/c.txt") {
		t.Error("copy removed originals")
	}

	// Move within the bucket: a rename, nothing goes to the trash.
	req = map[string]any{"prefixes": []string{"dir/"}, "targetPrefix": "moved/", "move": true}
	if code := e.call("POST", "/api/v1/buckets/src/copy", req, &out); code != 200 || out.Copied != 2 || out.Trashed != 0 {
		t.Fatalf("move: %d %+v", code, out)
	}
	for k, want := range map[string]bool{"moved/dir/b.txt": true, "moved/dir/sub/c.txt": true, "dir/b.txt": false, ".trash/dir/b.txt": false} {
		if exists("src", k) != want {
			t.Errorf("src/%s exists=%v after move, want %v", k, !want, want)
		}
	}

	// Move to another bucket: copies land, originals go to the source's trash.
	req = map[string]any{"prefixes": []string{"moved/"}, "targetBucket": "dst", "move": true}
	if code := e.call("POST", "/api/v1/buckets/src/copy", req, &out); code != 200 || out.Copied != 2 || out.Trashed != 2 {
		t.Fatalf("move across buckets: %d %+v", code, out)
	}
	if !exists("dst", "moved/dir/b.txt") || !exists("src", ".trash/moved/dir/b.txt") || exists("src", "moved/dir/b.txt") {
		t.Error("move across buckets: wrong layout")
	}

	// Moving a file onto itself is a no-op, not a trip to the trash.
	req = map[string]any{"keys": []string{"a.txt"}, "move": true}
	if code := e.call("POST", "/api/v1/buckets/src/copy", req, &out); code != 200 || out.Copied != 0 || !exists("src", "a.txt") {
		t.Errorf("move onto itself: %d %+v", code, out)
	}

	for name, bad := range map[string]map[string]any{
		"into itself":     {"prefixes": []string{"dir/"}, "targetPrefix": "dir/x/"},
		"into the trash":  {"keys": []string{"a.txt"}, "targetPrefix": ".trash/x"},
		"from the trash":  {"keys": []string{".trash/moved/dir/b.txt"}, "targetPrefix": "x"},
		"folder no slash": {"prefixes": []string{"moved"}, "targetPrefix": "x"},
	} {
		if code := e.call("POST", "/api/v1/buckets/src/copy", bad, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code := e.call("POST", "/api/v1/buckets/src/copy", map[string]any{"keys": []string{"missing.txt"}, "targetBucket": "dst"}, nil); code != 404 {
		t.Errorf("missing source: %d", code)
	}
}

// In a versioned bucket a move cannot be a rename: it copies, and the old
// key keeps its history behind a delete marker.
func TestMoveInVersionedBucket(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "ver"}, nil)
	e.call("PUT", "/api/v1/buckets/ver/versioning", map[string]string{"status": "Enabled"}, nil)
	for _, k := range []string{"a.txt", "b.txt", "c.txt"} {
		e.call("PUT", "/api/v1/buckets/ver/upload?key="+k, k, nil)
	}
	var out struct{ Moved int }
	if code := e.call("POST", "/api/v1/buckets/ver/trash", map[string]any{"keys": []string{"a.txt", "b.txt", "c.txt"}}, &out); code != 200 || out.Moved != 3 {
		t.Fatalf("trash: %d %+v", code, out)
	}
	for _, k := range []string{".trash/a.txt", ".trash/b.txt", ".trash/c.txt"} {
		if e.call("GET", "/api/v1/buckets/ver/object?key="+k, nil, nil) != 200 {
			t.Errorf("%s not in the trash", k)
		}
	}
	var versions struct{ Versions []struct{ DeleteMarker bool } }
	e.call("GET", "/api/v1/buckets/ver/versions?key=a.txt", nil, &versions)
	if len(versions.Versions) != 2 || !versions.Versions[0].DeleteMarker {
		t.Errorf("history of a.txt: %+v", versions.Versions)
	}
}

func TestFolderUsage(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "fold"}, nil)
	e.call("PUT", "/api/v1/buckets/fold/upload?key=dir%2Fa.txt", "aa", nil)
	e.call("PUT", "/api/v1/buckets/fold/upload?key=dir%2Fsub%2Fb.txt", "bbb", nil)
	var out struct {
		Folders map[string]struct {
			Objects, Size int64
		}
	}
	if code := e.call("POST", "/api/v1/buckets/fold/folders/usage", map[string]any{"prefixes": []string{"dir/", "none/"}}, &out); code != 200 {
		t.Fatalf("usage: %d", code)
	}
	if d := out.Folders["dir/"]; d.Objects != 2 || d.Size != 5 {
		t.Errorf("dir/: %+v", d)
	}
	if d := out.Folders["none/"]; d.Objects != 0 {
		t.Errorf("none/: %+v", d)
	}
}

func TestZipDownload(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "zips"}, nil)
	e.call("PUT", "/api/v1/buckets/zips/upload?key=docs%2Fa.txt", "alpha", nil)
	e.call("PUT", "/api/v1/buckets/zips/upload?key=docs%2Fpics%2Fb.txt", "beta", nil)
	e.call("PUT", "/api/v1/buckets/zips/upload?key=docs%2F..%2F..%2Fevil.txt", "x", nil)
	e.call("POST", "/api/v1/buckets/zips/folders", map[string]string{"prefix": "docs/empty"}, nil)

	var ticket struct{ URL string }
	// docs/pics/b.txt is selected on its own and inside its folder: it goes in once.
	req := map[string]any{"keys": []string{"docs/a.txt", "docs/../../evil.txt", "docs/pics/b.txt"}, "prefixes": []string{"docs/pics/", "docs/empty/"}, "base": "docs/"}
	if code := e.call("POST", "/api/v1/buckets/zips/zip", req, &ticket); code != 201 || ticket.URL == "" {
		t.Fatalf("ticket: %d %+v", code, ticket)
	}
	resp, err := e.client.Get(e.console + ticket.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("download: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(data)
	}
	sort.Strings(names)
	want := []string{"a.txt", "empty/", "evil.txt", "pics/b.txt"}
	if len(names) != len(want) {
		t.Fatalf("entries: %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("entries: %v, want %v", names, want)
		}
	}
	if got["a.txt"] != "alpha" || got["pics/b.txt"] != "beta" {
		t.Errorf("contents: %v", got)
	}

	// Tickets belong to their session.
	anon, err := (&http.Client{}).Get(e.console + ticket.URL)
	if err != nil {
		t.Fatal(err)
	}
	anon.Body.Close()
	if anon.StatusCode != 401 {
		t.Errorf("without a session: %d", anon.StatusCode)
	}
	if code := e.call("GET", "/api/v1/zip/nope", nil, nil); code != 404 {
		t.Errorf("unknown ticket: %d", code)
	}
}

// A copy or move never replaces a file without being told to, and never
// drops one of the selected files on another.
func TestTransferDoesNotLoseFiles(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "work"}, nil)
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "other"}, nil)
	upload := func(bucket, key, body string) {
		t.Helper()
		if code := e.call("PUT", "/api/v1/buckets/"+bucket+"/upload?key="+url.QueryEscape(key), body, nil); code >= 300 {
			t.Fatalf("upload %s: %d", key, code)
		}
	}
	size := func(bucket, key string) int64 {
		var o struct{ Size int64 }
		if e.call("GET", "/api/v1/buckets/"+bucket+"/object?key="+url.QueryEscape(key), nil, &o) != 200 {
			return -1
		}
		return o.Size
	}
	transfer := func(req map[string]any) (int, transferConflict) {
		var out transferConflict
		return e.call("POST", "/api/v1/buckets/work/copy", req, &out), out
	}

	upload("work", "a/report.txt", "1")
	upload("work", "b/report.txt", "22")
	upload("work", "done/report.txt", "333")
	upload("other", "report.txt", "4444")

	for name, req := range map[string]map[string]any{
		"move":                   {"keys": []string{"a/report.txt"}, "targetPrefix": "done", "move": true},
		"copy":                   {"keys": []string{"a/report.txt"}, "targetPrefix": "done"},
		"move to another bucket": {"keys": []string{"a/report.txt"}, "targetBucket": "other", "move": true},
	} {
		code, out := transfer(req)
		if code != 409 || out.Error != "target_exists" || len(out.Conflicts) != 1 || out.More {
			t.Errorf("%s over an existing file: %d %+v", name, code, out)
		}
	}
	for _, replace := range []bool{false, true} { // the same name twice is refused either way
		code, out := transfer(map[string]any{"keys": []string{"a/report.txt", "b/report.txt"}, "targetPrefix": "new", "move": true, "replace": replace})
		if code != 409 || out.Error != "duplicate_target" {
			t.Errorf("two files with one name, replace=%v: %d %+v", replace, code, out)
		}
	}
	for key, want := range map[string]int64{"a/report.txt": 1, "b/report.txt": 2, "done/report.txt": 3, "new/report.txt": -1} {
		if got := size("work", key); got != want {
			t.Errorf("%s after refused transfers: size %d, want %d", key, got, want)
		}
	}
	if size("other", "report.txt") != 4 {
		t.Error("other/report.txt changed")
	}

	if code, out := transfer(map[string]any{"keys": []string{"a/report.txt"}, "targetPrefix": "done", "move": true, "replace": true}); code != 200 {
		t.Fatalf("confirmed move: %d %+v", code, out)
	}
	if size("work", "done/report.txt") != 1 || size("work", "a/report.txt") != -1 {
		t.Error("confirmed move did not replace the file")
	}

	// Moving in/in/ up to in/ would put in/in/in/x where in/in/x still is.
	upload("work", "in/in/x", "1")
	upload("work", "in/in/in/x", "22")
	if code, out := transfer(map[string]any{"prefixes": []string{"in/in/"}, "move": true, "replace": true}); code != 409 || out.Error != "duplicate_target" {
		t.Errorf("overlapping move: %d %+v", code, out)
	}
	if size("work", "in/in/x") != 1 || size("work", "in/in/in/x") != 2 {
		t.Error("overlapping move lost a file")
	}

	// Folders merge: their markers are not files to replace.
	for _, f := range []string{"src/pics", "dst/pics"} {
		if code := e.call("POST", "/api/v1/buckets/work/folders", map[string]string{"prefix": f}, nil); code >= 300 {
			t.Fatalf("folder %s: %d", f, code)
		}
	}
	upload("work", "src/pics/1.png", "1")
	upload("work", "dst/pics/2.png", "2")
	if code, out := transfer(map[string]any{"prefixes": []string{"src/pics/"}, "targetPrefix": "dst", "move": true}); code != 200 {
		t.Errorf("merging folders: %d %+v", code, out)
	}
	if size("work", "dst/pics/1.png") != 1 || size("work", "dst/pics/2.png") != 1 {
		t.Error("merged folder misses files")
	}
}
