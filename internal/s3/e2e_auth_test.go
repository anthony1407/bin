package s3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"bin/internal/auth"
	"bin/internal/checksum"
	"bin/internal/s3/sigv4"
	"bin/internal/secrets"
	"bin/internal/storage"
)

type authEnv struct {
	url   string
	store *storage.Store
	keys  *auth.Keyring
	root  *awss3.Client
}

// newAuthE2E runs the S3 API with the real keyring: root plus stored keys.
func newAuthE2E(t *testing.T) authEnv {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := storage.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	box, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	keys := &auth.Keyring{RootAccessKey: testAK, RootSecretKey: testSecret, Store: store, Box: box, Log: log}
	srv := httptest.NewServer(NewHandler(Options{
		Store: store, Region: "us-east-1", HostID: "h", Owner: Owner{ID: "o", DisplayName: "bin"},
		Auth: &sigv4.Verifier{Region: "us-east-1", Store: keys}, Keys: keys, Log: log,
	}))
	t.Cleanup(srv.Close)
	return authEnv{url: srv.URL, store: store, keys: keys, root: clientFor(srv.URL, testAK, testSecret)}
}

func clientFor(url, ak, sk string) *awss3.Client {
	return awss3.New(awss3.Options{
		BaseEndpoint: aws.String(url), Region: "us-east-1", UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(ak, sk, ""),
	})
}

func (e authEnv) newKey(t *testing.T, scope auth.Scope) *awss3.Client {
	t.Helper()
	ak, sk := auth.NewCredentials()
	if err := e.store.CreateAccessKey(context.Background(), storage.AccessKey{
		AccessKey: ak, SecretEnc: e.keys.Box.Encrypt(sk), Enabled: true, Scope: scope.String(),
	}); err != nil {
		t.Fatal(err)
	}
	return clientFor(e.url, ak, sk)
}

func (e authEnv) put(t *testing.T, bucket, key, body string) {
	t.Helper()
	if _, err := e.root.PutObject(context.Background(), &awss3.PutObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(key), Body: strings.NewReader(body),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestE2EScopedAccessKey(t *testing.T) {
	ctx := context.Background()
	e := newAuthE2E(t)
	mustBucket(t, e.root, "photos")
	mustBucket(t, e.root, "backups")
	e.put(t, "photos", "a.jpg", "jpeg")
	e.put(t, "backups", "db.sql", "dump")

	ro := e.newKey(t, auth.Scope{Buckets: []string{"photos"}, ReadOnly: true})
	if _, body := getBody(t, ro, &awss3.GetObjectInput{Bucket: aws.String("photos"), Key: aws.String("a.jpg")}); body != "jpeg" {
		t.Errorf("read in scope: %q", body)
	}
	list, err := ro.ListBuckets(ctx, &awss3.ListBucketsInput{})
	if err != nil || len(list.Buckets) != 1 || aws.ToString(list.Buckets[0].Name) != "photos" {
		t.Errorf("ListBuckets must be filtered: %+v, %v", list, err)
	}
	for name, err := range map[string]error{
		"write in scope": func() error {
			_, err := ro.PutObject(ctx, &awss3.PutObjectInput{Bucket: aws.String("photos"), Key: aws.String("b"), Body: strings.NewReader("x")})
			return err
		}(),
		"delete in scope": func() error {
			_, err := ro.DeleteObject(ctx, &awss3.DeleteObjectInput{Bucket: aws.String("photos"), Key: aws.String("a.jpg")})
			return err
		}(),
		"read out of scope": func() error {
			_, err := ro.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String("backups"), Key: aws.String("db.sql")})
			return err
		}(),
		"create bucket": func() error {
			_, err := ro.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String("newone")})
			return err
		}(),
	} {
		if code := apiCode(err); code != "AccessDenied" {
			t.Errorf("%s: %v", name, err)
		}
	}

	rw := e.newKey(t, auth.Scope{Buckets: []string{"photos"}})
	if _, err := rw.PutObject(ctx, &awss3.PutObjectInput{Bucket: aws.String("photos"), Key: aws.String("b"), Body: strings.NewReader("x")}); err != nil {
		t.Errorf("write with a read-write scoped key: %v", err)
	}
	_, err = rw.CopyObject(ctx, &awss3.CopyObjectInput{Bucket: aws.String("photos"), Key: aws.String("stolen"), CopySource: aws.String("backups/db.sql")})
	if code := apiCode(err); code != "AccessDenied" {
		t.Errorf("copy from an out-of-scope bucket: %v", err)
	}
}

// anon sends an unsigned request.
func anon(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// Deleting from the console moves files to .trash/: no policy may keep them
// downloadable or listable by anonymous users, even "public" or a rule that
// covers the whole bucket.
func TestE2ETrashIsNeverPublic(t *testing.T) {
	ctx := context.Background()
	e := newAuthE2E(t)
	mustBucket(t, e.root, "site")
	e.put(t, "site", "index.html", "hi")
	e.put(t, "site", ".trash/deleted.txt", "gone")
	for _, p := range []auth.Policy{
		{Mode: "public"},
		{Mode: "custom", Rules: []auth.Rule{{Prefix: "", Access: auth.ReadWrite}}},
		{Mode: "custom", Rules: []auth.Rule{{Prefix: ".trash/", Access: auth.ReadWrite}}},
	} {
		e.store.SetBucketPolicy(ctx, "site", p.String())
		name := p.String()
		if code, _ := anon(t, "GET", e.url+"/site/.trash/deleted.txt", ""); code != 403 {
			t.Errorf("%s: trashed file served: %d", name, code)
		}
		if code, _ := anon(t, "PUT", e.url+"/site/.trash/planted.txt", "x"); code != 403 {
			t.Errorf("%s: write into the trash: %d", name, code)
		}
		if code, _ := anon(t, "GET", e.url+"/site?list-type=2&prefix=.trash/", ""); code != 403 {
			t.Errorf("%s: trash listed: %d", name, code)
		}
		for _, u := range []string{"/site?list-type=2", "/site?list-type=2&delimiter=/", "/site", "/site?list-type=2&prefix=."} {
			if code, body := anon(t, "GET", e.url+u, ""); code == 200 && strings.Contains(body, ".trash") {
				t.Errorf("%s: %s shows the trash: %s", name, u, body)
			}
		}
	}
	// Nor do the markers of short pages name what is in it.
	e.store.SetBucketPolicy(ctx, "site", auth.Policy{Mode: "public"}.String())
	for _, u := range []string{"/site?list-type=2&max-keys=1", "/site?max-keys=1", "/site?max-keys=1&delimiter=/"} {
		code, body := anon(t, "GET", e.url+u, "")
		if code != 200 || !strings.Contains(body, "<Key>index.html</Key>") || !strings.Contains(body, "<IsTruncated>false</IsTruncated>") ||
			strings.Contains(body, "Next") {
			t.Errorf("%s: %d %s", u, code, body)
		}
	}
	// Signed requests still see it: the console and the bucket's users do.
	if out, err := e.root.ListObjectsV2(ctx, &awss3.ListObjectsV2Input{Bucket: aws.String("site"), Prefix: aws.String(".trash/")}); err != nil || len(out.Contents) != 1 {
		t.Errorf("signed listing of the trash: %v %v", out, err)
	}
}

func TestE2EAnonymousPolicies(t *testing.T) {
	ctx := context.Background()
	e := newAuthE2E(t)
	mustBucket(t, e.root, "site")
	e.put(t, "site", "index.html", "<h1>hi</h1>")
	e.put(t, "site", "shared/photo.jpg", "jpeg")
	e.put(t, "site", "private/secret.txt", "secret")

	if code, _ := anon(t, "GET", e.url+"/site/index.html", ""); code != 403 {
		t.Errorf("private bucket served anonymously: %d", code)
	}
	if code, _ := anon(t, "GET", e.url+"/missing/index.html", ""); code != 403 {
		t.Errorf("missing bucket must look like a denied one: %d", code)
	}

	e.store.SetBucketPolicy(ctx, "site", auth.Policy{Mode: "public"}.String())
	if code, body := anon(t, "GET", e.url+"/site/index.html", ""); code != 200 || body != "<h1>hi</h1>" {
		t.Errorf("public read: %d %q", code, body)
	}
	if code, body := anon(t, "GET", e.url+"/site?list-type=2", ""); code != 200 || !strings.Contains(body, "index.html") {
		t.Errorf("public list: %d", code)
	}
	if code, _ := anon(t, "PUT", e.url+"/site/defaced.html", "x"); code != 403 {
		t.Errorf("public bucket accepted an anonymous write: %d", code)
	}
	if code, _ := anon(t, "GET", e.url+"/", ""); code != 403 {
		t.Errorf("anonymous ListBuckets: %d", code)
	}

	e.store.SetBucketPolicy(ctx, "site", auth.Policy{Mode: "custom", Rules: []auth.Rule{
		{Prefix: "shared/", Access: auth.ReadOnly},
		{Prefix: "inbox/", Access: auth.WriteOnly},
	}}.String())
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/site/shared/photo.jpg", 200},
		{"GET", "/site/private/secret.txt", 403},
		{"GET", "/site/index.html", 403},
		{"GET", "/site?list-type=2&prefix=shared/", 200},
		{"GET", "/site?list-type=2", 403},
		{"PUT", "/site/inbox/drop.txt", 200},
		{"GET", "/site/inbox/drop.txt", 403},
		{"DELETE", "/site/inbox/drop.txt", 403},
		{"PUT", "/site/shared/overwrite.jpg", 403},
	} {
		body := ""
		if tc.method == "PUT" {
			body = "dropped"
		}
		if code, _ := anon(t, tc.method, e.url+tc.path, body); code != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, code, tc.want)
		}
	}
	if _, body := getBody(t, e.root, &awss3.GetObjectInput{Bucket: aws.String("site"), Key: aws.String("inbox/drop.txt")}); body != "dropped" {
		t.Errorf("anonymous upload content: %q", body)
	}
}

// Uploads without credentials may be aws-chunked, announced as SDKs do when
// they do not sign: only the data is stored, and it is checked.
func TestE2EAnonymousChunkedUpload(t *testing.T) {
	ctx := context.Background()
	e := newAuthE2E(t)
	mustBucket(t, e.root, "site")
	e.store.SetBucketPolicy(ctx, "site", auth.Policy{Mode: "custom", Rules: []auth.Rule{{Prefix: "inbox/", Access: auth.WriteOnly}}}.String())
	const data = "hello chunked world"
	framed := "5\r\nhello\r\ne\r\n chunked world\r\n0\r\n"
	crc := checksum.CRC32.New()
	crc.Write([]byte(data))
	good := checksum.Encode(crc.Sum(nil))
	sum := sha256.Sum256([]byte(data))
	trailer := func(v string) string { return framed + "x-amz-checksum-crc32:" + v + "\r\n\r\n" }
	for name, tc := range map[string]struct {
		body    string
		headers map[string]string
		want    int
	}{
		"content encoding only": {trailer(good), map[string]string{"Content-Encoding": "aws-chunked",
			"X-Amz-Decoded-Content-Length": "19", "X-Amz-Trailer": "x-amz-checksum-crc32"}, 200},
		"compressed too": {trailer(good), map[string]string{"Content-Encoding": "gzip,aws-chunked",
			"X-Amz-Decoded-Content-Length": "19", "X-Amz-Trailer": "x-amz-checksum-crc32"}, 200},
		"payload header only": {framed + "\r\n", map[string]string{"X-Amz-Content-Sha256": "STREAMING-UNSIGNED-PAYLOAD-TRAILER",
			"X-Amz-Decoded-Content-Length": "19"}, 200},
		"plain":           {data, nil, 200},
		"plain, unsigned": {data, map[string]string{"X-Amz-Content-Sha256": "UNSIGNED-PAYLOAD"}, 200},
		"plain with hash": {data, map[string]string{"X-Amz-Content-Sha256": hex.EncodeToString(sum[:])}, 200},
		"wrong hash":      {data + "!", map[string]string{"X-Amz-Content-Sha256": hex.EncodeToString(sum[:])}, 400},
		"wrong checksum": {trailer("AAAAAA=="), map[string]string{"Content-Encoding": "aws-chunked",
			"X-Amz-Decoded-Content-Length": "19", "X-Amz-Trailer": "x-amz-checksum-crc32"}, 400},
		"no length":     {trailer(good), map[string]string{"Content-Encoding": "aws-chunked"}, 411},
		"not framed":    {data, map[string]string{"Content-Encoding": "aws-chunked", "X-Amz-Decoded-Content-Length": "19"}, 400},
		"signed chunks": {framed, map[string]string{"X-Amz-Content-Sha256": "STREAMING-AWS4-HMAC-SHA256-PAYLOAD", "X-Amz-Decoded-Content-Length": "19"}, 400},
		"unknown mode":  {framed, map[string]string{"X-Amz-Content-Sha256": "STREAMING-SOMETHING", "X-Amz-Decoded-Content-Length": "19"}, 400},
	} {
		t.Run(name, func(t *testing.T) {
			key := "inbox/" + name
			req, _ := http.NewRequest("PUT", e.url+"/site/"+url.PathEscape(key), strings.NewReader(tc.body))
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			msg, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("%d, want %d: %s", resp.StatusCode, tc.want, msg)
			}
			got, err := e.root.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String("site"), Key: aws.String(key)})
			if tc.want != 200 {
				if err == nil {
					t.Error("a refused upload was stored")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer got.Body.Close()
			if b, _ := io.ReadAll(got.Body); string(b) != data {
				t.Errorf("stored %q", b)
			}
			want := ""
			if name == "compressed too" {
				want = "gzip"
			}
			if enc := aws.ToString(got.ContentEncoding); enc != want {
				t.Errorf("content encoding %q, want %q", enc, want)
			}
		})
	}
}

func TestE2EQuota(t *testing.T) {
	ctx := context.Background()
	e := newAuthE2E(t)
	mustBucket(t, e.root, "small")
	e.store.SetBucketQuota(ctx, "small", 10)
	e.put(t, "small", "a", "12345")
	_, err := e.root.PutObject(ctx, &awss3.PutObjectInput{Bucket: aws.String("small"), Key: aws.String("b"), Body: strings.NewReader("123456")})
	if code := apiCode(err); code != "QuotaExceeded" {
		t.Errorf("over quota: %v", err)
	}
}

// A presigned upload URL must not become a copy of another object by adding
// a header its signer never saw.
func TestE2EPresignedPutCannotCopy(t *testing.T) {
	e := newAuthE2E(t)
	ctx := context.Background()
	for _, b := range []string{"secret", "drop"} {
		if _, err := e.root.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String(b)}); err != nil {
			t.Fatal(err)
		}
	}
	e.put(t, "secret", "plans.txt", "top secret")
	u, err := sigv4.Presign("PUT", e.url+"/drop/in.txt", testAK, testSecret, "us-east-1", time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	send := func(copySource string) int {
		req, _ := http.NewRequest("PUT", u, strings.NewReader("mine"))
		if copySource != "" {
			req.Header.Set("X-Amz-Copy-Source", copySource)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := send("secret/plans.txt"); code != 403 {
		t.Errorf("copy through a presigned upload: %d", code)
	}
	if _, err := e.store.StatObject(ctx, "drop", "in.txt"); err == nil {
		t.Error("the copy was made")
	}
	if code := send(""); code != 200 {
		t.Errorf("plain presigned upload: %d", code)
	}
}
