package admin

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"bin/internal/storage"
)

// Every way of copying to or from another server keeps the standard headers
// and the exact bytes, compressed ones included.
func TestRemoteCopiesKeepHeaders(t *testing.T) {
	remote, rc := newRemote(t)
	ctx := context.Background()
	e := newEnv(t)
	e.login()

	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	io.WriteString(zw, "<h1>hello hello hello hello</h1>")
	zw.Close()
	expires := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	headers := map[string]string{
		"Cache-Control": "max-age=60", "Content-Disposition": `attachment; filename="p.html"`,
		"Content-Encoding": "gzip", "Content-Language": "es", "Expires": "Wed, 02 Jan 2030 03:04:05 GMT",
	}
	meta := map[string]string{"author": "ana", "expires": "never"} // the second is named like a header
	creds := map[string]any{"endpoint": remote.URL, "accessKey": remoteAK, "secretKey": remoteSK, "region": "us-east-1"}
	with := func(extra map[string]any) map[string]any {
		for k, v := range creds {
			extra[k] = v
		}
		return extra
	}

	checkLocal := func(how, bucket, key string) {
		t.Helper()
		info, d, err := e.store.OpenObject(ctx, bucket, key)
		if err != nil {
			t.Errorf("%s: %v", how, err)
			return
		}
		defer d.Close()
		if b, _ := io.ReadAll(d.Verified()); !bytes.Equal(b, zipped.Bytes()) {
			t.Errorf("%s: stored other bytes (%d, want %d)", how, len(b), zipped.Len())
		}
		for k, v := range headers {
			if info.Headers[k] != v {
				t.Errorf("%s: %s = %q, want %q", how, k, info.Headers[k], v)
			}
		}
		if info.ContentType != "text/html" || info.UserMeta["author"] != "ana" || info.UserMeta["expires"] != "never" {
			t.Errorf("%s: type %q, metadata %v", how, info.ContentType, info.UserMeta)
		}
	}
	checkRemote := func(how, bucket, key string) {
		t.Helper()
		got, err := rc.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
		if err != nil {
			t.Errorf("%s: %v", how, err)
			return
		}
		defer got.Body.Close()
		if b, _ := io.ReadAll(got.Body); !bytes.Equal(b, zipped.Bytes()) {
			t.Errorf("%s: sent other bytes (%d, want %d)", how, len(b), zipped.Len())
		}
		for k, v := range map[string]*string{
			"Cache-Control": got.CacheControl, "Content-Disposition": got.ContentDisposition,
			"Content-Encoding": got.ContentEncoding, "Content-Language": got.ContentLanguage, "Expires": got.ExpiresString,
		} {
			if aws.ToString(v) != headers[k] {
				t.Errorf("%s: %s = %q, want %q", how, k, aws.ToString(v), headers[k])
			}
		}
		if aws.ToString(got.ContentType) != "text/html" || got.Metadata["author"] != "ana" || got.Metadata["expires"] != "never" {
			t.Errorf("%s: type %q, metadata %v", how, aws.ToString(got.ContentType), got.Metadata)
		}
	}

	// From the remote: import and pull.
	rc.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String("site")})
	if _, err := rc.PutObject(ctx, &awss3.PutObjectInput{
		Bucket: aws.String("site"), Key: aws.String("p.html"), Body: bytes.NewReader(zipped.Bytes()), ContentType: aws.String("text/html"),
		CacheControl: aws.String(headers["Cache-Control"]), ContentDisposition: aws.String(headers["Content-Disposition"]),
		ContentEncoding: aws.String("gzip"), ContentLanguage: aws.String("es"), Expires: &expires, Metadata: meta,
	}); err != nil {
		t.Fatal(err)
	}
	var started struct{ Jobs []importJob }
	if code := e.call("POST", "/api/v1/import/start", with(map[string]any{"buckets": []string{"site"}}), &started); code != 200 || len(started.Jobs) != 1 {
		t.Fatalf("import: %d %+v", code, started)
	}
	e.waitImport(started.Jobs[0].ID)
	checkLocal("import", "site", "p.html")

	replicate := func(direction, bucket, remoteBucket string) {
		t.Helper()
		var rule replicationRuleJSON
		if code := e.call("POST", "/api/v1/replication/rules", with(map[string]any{
			"name": direction, "direction": direction, "bucket": bucket, "remoteBucket": remoteBucket,
			"intervalSeconds": 300, "enabled": false,
		}), &rule); code != 201 {
			t.Fatalf("%s rule: %d", direction, code)
		}
		if r := e.runRule(rule.ID); r.LastStatus != "ok" || r.LastCopied != 1 {
			t.Errorf("%s: %+v", direction, r)
		}
	}
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "pulled"}, nil)
	replicate("pull", "pulled", "site")
	checkLocal("pull", "pulled", "p.html")

	// To the remote: push and export.
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "outgoing"}, nil)
	if _, err := e.store.PutObject(ctx, "outgoing", "p.html", bytes.NewReader(zipped.Bytes()), int64(zipped.Len()),
		storage.PutOptions{ContentType: "text/html", Headers: headers, UserMeta: meta}); err != nil {
		t.Fatal(err)
	}
	rc.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String("pushed")})
	replicate("push", "outgoing", "pushed")
	checkRemote("push", "pushed", "p.html")

	var target exportTargetJSON
	if code := e.call("POST", "/api/v1/export/targets", with(map[string]any{"name": "t", "buckets": []string{"outgoing"}}), &target); code != 201 {
		t.Fatalf("target: %d", code)
	}
	e.call("POST", "/api/v1/export/targets/"+target.ID+"/run", nil, nil)
	e.waitExport(target.ID, 1)
	checkRemote("export", "outgoing", "p.html")
}

func TestRemotePutOptionsSkipsBadExpires(t *testing.T) {
	opts := remotePutOptions(storage.ObjectInfo{Headers: map[string]string{"Expires": "soon", "Cache-Control": "no-store"}})
	if !opts.Expires.IsZero() || opts.CacheControl != "no-store" {
		t.Errorf("%+v", opts)
	}
}
