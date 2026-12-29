package admin

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"bin/internal/storage"
)

func smallPages(t *testing.T) {
	old := listPage
	listPage = 2
	t.Cleanup(func() { listPage = old })
}

// Everything that goes over a listing in pages works the same with pages
// smaller than the listing.
func TestSmallPages(t *testing.T) {
	smallPages(t)
	for name, test := range map[string]func(*testing.T){
		"push": TestReplicationPush, "pull": TestReplicationPull, "push many": TestReplicationManyObjects,
		"skip trash": TestReplicationSkipsTrash, "export": TestExportToRemote, "zip": TestZipDownload,
		"trash": TestTrashAndRestore, "versioned trash": TestVersionedTrashFreesSpace, "restore": TestRestoreWarnsBeforeReplacing,
		"purge": TestPurgeTrash, "copy": TestCopyAndMoveObjects, "move versioned": TestMoveInVersionedBucket,
		"transfer": TestTransferDoesNotLoseFiles,
	} {
		t.Run(name, test)
	}
}

func (e *env) keys(bucket string) string {
	e.t.Helper()
	list, err := e.store.ListObjects(context.Background(), bucket, storage.ListOptions{MaxKeys: 1000})
	if err != nil {
		e.t.Fatal(err)
	}
	var keys []string
	for _, o := range list.Objects {
		keys = append(keys, o.Key)
	}
	return strings.Join(keys, " ")
}

// Folders larger than a page move to the trash and back whole; one that
// covers the trash does not trash it again.
func TestTrashFolderInPages(t *testing.T) {
	smallPages(t)
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "docs"}, nil)
	for _, k := range []string{"!a", ".hidden/x", "f/1", "f/2", "f/3", "f/4", "f/5"} {
		e.store.PutObject(context.Background(), "docs", k, strings.NewReader("x"), 1, storage.PutOptions{})
	}
	var out struct{ Moved int }
	trash := func(body map[string]any) {
		t.Helper()
		if code := e.call("POST", "/api/v1/buckets/docs/trash", body, &out); code != 200 {
			t.Fatalf("trash %v: %d", body, code)
		}
	}
	trash(map[string]any{"keys": []string{"!a"}, "prefixes": []string{"f/"}})
	if out.Moved != 6 {
		t.Errorf("moved %d, want 6", out.Moved)
	}
	trash(map[string]any{"prefixes": []string{"."}})
	if want := ".trash/!a .trash/.hidden/x .trash/f/1 .trash/f/2 .trash/f/3 .trash/f/4 .trash/f/5"; e.keys("docs") != want || out.Moved != 1 {
		t.Errorf("moved %d, left %s", out.Moved, e.keys("docs"))
	}

	// A conflict on the last page is found before anything moves.
	e.store.PutObject(context.Background(), "docs", "f/5", strings.NewReader("newer"), 5, storage.PutOptions{})
	before := e.keys("docs")
	if code := e.call("POST", "/api/v1/buckets/docs/trash/restore", map[string]any{"prefixes": []string{".trash/f/"}}, nil); code != 409 || e.keys("docs") != before {
		t.Errorf("restore over a newer file: %d, now %s", code, e.keys("docs"))
	}
	if code := e.call("POST", "/api/v1/buckets/docs/trash/restore", map[string]any{"prefixes": []string{".trash/f/"}, "replace": true}, &out); code != 200 || out.Moved != 5 {
		t.Errorf("restore: %d, moved %d", code, out.Moved)
	}
	if want := ".trash/!a .trash/.hidden/x f/1 f/2 f/3 f/4 f/5"; e.keys("docs") != want {
		t.Errorf("after restoring: %s", e.keys("docs"))
	}
}

// When the remote's listing breaks off half way, what was not listed must not
// count as deleted there.
func TestPullKeepsFilesWhenListingFails(t *testing.T) {
	remote, rc := newRemote(t)
	ctx := context.Background()
	rc.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String("src")})
	for _, k := range []string{"a", "b"} {
		rc.PutObject(ctx, &awss3.PutObjectInput{Bucket: aws.String("src"), Key: aws.String(k), Body: strings.NewReader(k)})
	}
	broken := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		listing := r.URL.Query().Has("list-type")
		if listing && r.URL.Query().Has("continuation-token") {
			http.Error(w, "", http.StatusForbidden)
			return
		}
		req, _ := http.NewRequest(r.Method, remote.URL+r.URL.RequestURI(), r.Body)
		req.Header, req.Host, req.ContentLength = r.Header, r.Host, r.ContentLength
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		if listing && broken { // only "a", and there is more
			s := string(body)
			i, j := strings.LastIndex(s, "<Contents>"), strings.LastIndex(s, "</Contents>")+len("</Contents>")
			s = strings.Replace(s[:i]+s[j:], "<IsTruncated>false</IsTruncated>",
				"<IsTruncated>true</IsTruncated><NextContinuationToken>more</NextContinuationToken>", 1)
			body = []byte(s)
			w.Header().Del("Content-Length")
		}
		w.WriteHeader(resp.StatusCode)
		w.Write(body)
	}))
	t.Cleanup(proxy.Close)

	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "dst"}, nil)
	var rule replicationRuleJSON
	if code := e.call("POST", "/api/v1/replication/rules", map[string]any{
		"name": "in", "direction": "pull", "bucket": "dst", "endpoint": proxy.URL, "accessKey": remoteAK, "secretKey": remoteSK,
		"region": "us-east-1", "remoteBucket": "src", "intervalSeconds": 300, "mirrorDeletes": true, "enabled": false,
	}, &rule); code != 201 {
		t.Fatalf("rule: %d", code)
	}
	if r := e.runRule(rule.ID); r.LastStatus != "ok" || r.LastCopied != 2 {
		t.Fatalf("first run: %+v", r)
	}
	broken = true
	if r := e.runRule(rule.ID); r.LastStatus != "error" || r.LastDeleted != 0 {
		t.Errorf("run with a broken listing: %+v", r)
	}
	if got := e.keys("dst"); got != "a b" {
		t.Errorf("files after it: %q", got)
	}
}

func TestZipOverlappingFolders(t *testing.T) {
	smallPages(t)
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "zips"}, nil)
	for _, k := range []string{"d/1", "d/2", "d/in/3", "d/in/4", "d/in/5"} {
		e.store.PutObject(context.Background(), "zips", k, strings.NewReader(k), int64(len(k)), storage.PutOptions{})
	}
	for _, prefixes := range [][]string{{"d/in/", "d/"}, {"d/", "d/in/"}, {"d/", "d/"}} {
		if got := e.zipNames("zips", map[string]any{"keys": []string{"d/2", "d/2"}, "prefixes": prefixes}); got != "d/1 d/2 d/in/3 d/in/4 d/in/5" {
			t.Errorf("%v: %s", prefixes, got)
		}
	}
}

// zipNames downloads a selection and returns its sorted entry names.
func (e *env) zipNames(bucket string, selection map[string]any) string {
	e.t.Helper()
	var ticket struct{ URL string }
	if code := e.call("POST", "/api/v1/buckets/"+bucket+"/zip", selection, &ticket); code != 201 {
		e.t.Fatalf("ticket: %d", code)
	}
	resp, err := e.client.Get(e.console + ticket.URL)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		e.t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}
