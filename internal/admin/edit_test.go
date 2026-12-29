package admin

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"bin/internal/storage"
)

// put uploads through the console with an optional If-Match.
func (e *env) put(path, body, ifMatch string, out *apiError) int {
	e.t.Helper()
	return e.conditional("PUT", path, body, "If-Match", ifMatch, out)
}

// conditional sends a console request with a conditional header, if given.
func (e *env) conditional(method, path, body, header, value string, out *apiError) int {
	e.t.Helper()
	req, err := http.NewRequest(method, e.console+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("X-CSRF-Token", e.csrf)
	req.Header.Set("Content-Type", "text/plain")
	if value != "" {
		req.Header.Set(header, value)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	*out = apiError{}
	if res.StatusCode >= 400 {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

// The panel's text editor replaces the contents of an object and nothing else,
// and only when they are still the ones it showed.
func TestEditKeepsTheRestOfTheObject(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "data"}, nil)
	opts := storage.PutOptions{
		ContentType: "application/yaml",
		Headers:     map[string]string{"Cache-Control": "max-age=60"},
		UserMeta:    map[string]string{"owner": "ops"},
	}
	first, err := e.store.PutObject(ctx, "data", "app.conf", strings.NewReader("a: 1"), 4, opts)
	if err != nil {
		t.Fatal(err)
	}
	const edit = "/api/v1/buckets/data/upload?edit=1&key="
	var failed apiError

	if code := e.put(edit+"app.conf", "a: 2", "", &failed); code != 400 || failed.Error != "etag_required" {
		t.Errorf("edit without If-Match: %d %+v", code, failed)
	}
	if code := e.put(edit+"app.conf", "a: 2", `"`+first.ETag+`"`, &failed); code != 201 {
		t.Fatalf("edit: %d %+v", code, failed)
	}
	got, err := e.store.StatObject(ctx, "data", "app.conf")
	if err != nil {
		t.Fatal(err)
	}
	if got.ContentType != opts.ContentType || !maps.Equal(got.Headers, opts.Headers) || !maps.Equal(got.UserMeta, opts.UserMeta) {
		t.Errorf("the edit changed more than the contents: %+v", got)
	}
	if got.ETag == first.ETag {
		t.Error("the edit was not stored")
	}

	// Somebody else changed it meanwhile: their version stays.
	if code := e.put(edit+"app.conf", "a: 3", `"`+first.ETag+`"`, &failed); code != 412 || failed.Error != "object_changed" {
		t.Errorf("edit over a newer version: %d %+v", code, failed)
	}
	if after, _ := e.store.StatObject(ctx, "data", "app.conf"); after.ETag != got.ETag {
		t.Error("a refused edit replaced the object")
	}
	if code := e.put(edit+"deleted.txt", "x", `"`+first.ETag+`"`, &failed); code != 404 {
		t.Errorf("edit of an object that is gone: %d %+v", code, failed)
	}
	if code := e.put("/api/v1/buckets/data/upload?key=app.conf", "new", "", &failed); code != 201 {
		t.Errorf("plain upload: %d %+v", code, failed)
	}
}

// The panel asks before an upload replaces files, and what it takes for new
// does not replace one that appeared meanwhile.
func TestUploadsDoNotReplaceSilently(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "data"}, nil)
	var failed apiError
	const upload = "/api/v1/buckets/data/upload?key="
	for _, key := range []string{"docs/a.txt", "b.txt", "gone.txt"} {
		if code := e.put(upload+key, "old", "", &failed); code != 201 {
			t.Fatalf("%s: %d %+v", key, code, failed)
		}
	}
	e.call("DELETE", "/api/v1/buckets/data/objects", map[string]any{"keys": []string{"gone.txt"}}, nil)

	existing := func(keys ...string) []string {
		t.Helper()
		var out struct{ Existing []string }
		if code := e.call("POST", "/api/v1/buckets/data/objects/existing", map[string]any{"keys": keys}, &out); code != 200 || out.Existing == nil {
			t.Fatalf("existing: %d %+v", code, out)
		}
		slices.Sort(out.Existing)
		return out.Existing
	}
	if got := existing("docs/a.txt", "a.txt", "b.txt", "gone.txt"); !slices.Equal(got, []string{"b.txt", "docs/a.txt"}) {
		t.Errorf("existing: %v", got)
	}
	if got := existing("new.txt"); len(got) != 0 {
		t.Errorf("nothing exists: %v", got)
	}
	if code := e.call("POST", "/api/v1/buckets/data/objects/existing", map[string]any{"keys": make([]string, maxExistingKeys+1)}, nil); code != 400 {
		t.Errorf("too many keys: %d", code)
	}

	content := func(key, want string) {
		t.Helper()
		info, err := e.store.StatObject(ctx, "data", key)
		if err != nil || info.Size != int64(len(want)) {
			t.Errorf("%s holds %d bytes, want %q (%v)", key, info.Size, want, err)
		}
	}
	if code := e.conditional("PUT", upload+"b.txt", "replaced", "If-None-Match", "*", &failed); code != 412 || failed.Error != "object_exists" {
		t.Errorf("upload over an existing file: %d %+v", code, failed)
	}
	content("b.txt", "old")
	if code := e.conditional("PUT", upload+"new.txt", "first", "If-None-Match", "*", &failed); code != 201 {
		t.Errorf("upload of a new file: %d %+v", code, failed)
	}
	content("new.txt", "first")

	// The same for a file sent in parts, decided when it is completed.
	complete := func(key, ifNoneMatch string) int {
		t.Helper()
		var up struct{ UploadID string }
		e.call("POST", "/api/v1/buckets/data/uploads?key="+key, nil, &up)
		base := "/api/v1/buckets/data/uploads/" + up.UploadID
		var part struct{ ETag string }
		if code := e.call("PUT", base+"/parts/1?key="+key, "in parts", &part); code != 200 {
			t.Fatalf("part: %d", code)
		}
		body, _ := json.Marshal(map[string]any{"parts": []map[string]any{{"number": 1, "etag": part.ETag}}})
		return e.conditional("POST", base+"/complete?key="+key, string(body), "If-None-Match", ifNoneMatch, &failed)
	}
	if code := complete("b.txt", "*"); code != 412 || failed.Error != "object_exists" {
		t.Errorf("parts over an existing file: %d %+v", code, failed)
	}
	content("b.txt", "old")
	if code := complete("big.bin", "*"); code != 200 {
		t.Errorf("parts of a new file: %d %+v", code, failed)
	}
	if code := complete("b.txt", ""); code != 200 {
		t.Errorf("parts that may replace: %d %+v", code, failed)
	}
	content("b.txt", "in parts")
}

// Deleting a bucket ends the access to it, and to a later one with its name,
// without giving more to a key or a group that named no other.
func TestDeletedBucketLeavesScopes(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login()
	for _, b := range []string{"gone", "kept"} {
		e.call("POST", "/api/v1/buckets", map[string]string{"name": b}, nil)
	}
	var both, only, member keyJSON
	e.call("POST", "/api/v1/access-keys", map[string]any{"name": "both", "buckets": []string{"gone", "kept"}, "readOnly": true}, &both)
	e.call("POST", "/api/v1/access-keys", map[string]any{"name": "only", "buckets": []string{"gone"}}, &only)
	e.call("POST", "/api/v1/groups", map[string]any{"name": "team", "buckets": []string{"gone"}}, nil)
	e.call("POST", "/api/v1/access-keys", map[string]any{"name": "member", "groups": []string{"team"}}, &member)

	client := s3Client(e.s3URL, only.AccessKey, only.SecretKey)
	viaGroup := s3Client(e.s3URL, member.AccessKey, member.SecretKey)
	write := func(c *awss3.Client, bucket string) string {
		_, err := c.PutObject(ctx, &awss3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("x"), Body: strings.NewReader("x")})
		if err == nil {
			return ""
		}
		return smithyCode(err)
	}
	if a, b := write(client, "gone"), write(viaGroup, "gone"); a != "" || b != "" {
		t.Fatalf("before deleting it: %q %q", a, b)
	}
	if code := e.call("DELETE", "/api/v1/buckets/gone?force=true", nil, nil); code != 204 {
		t.Fatalf("delete bucket: %d", code)
	}

	var list struct{ AccessKeys []keyJSON }
	e.call("GET", "/api/v1/access-keys", nil, &list)
	for _, k := range list.AccessKeys {
		if want := map[string]string{"both": "kept"}[k.Name]; k.AllBuckets || strings.Join(k.Buckets, ",") != want {
			t.Errorf("%s after deleting the bucket: all=%v %v, want %q", k.Name, k.AllBuckets, k.Buckets, want)
		}
		if k.Name == "both" && !k.ReadOnly {
			t.Error("read-only was lost")
		}
	}
	var groups struct{ Groups []groupJSON }
	e.call("GET", "/api/v1/groups", nil, &groups)
	if g := groups.Groups[0]; g.AllBuckets || len(g.Buckets) != 0 {
		t.Errorf("group after deleting its only bucket: all=%v %v", g.AllBuckets, g.Buckets)
	}

	// Another bucket with the same name is another bucket.
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "gone"}, nil)
	for _, b := range []string{"gone", "kept"} {
		if a, g := write(client, b), write(viaGroup, b); a != "AccessDenied" || g != "AccessDenied" {
			t.Errorf("access to %s: key %q, group %q", b, a, g)
		}
	}

	// What the forms send back can be saved, and means the same.
	var g groupJSON
	if code := e.call("PATCH", "/api/v1/groups/team", map[string]any{"description": "x", "allBuckets": false, "buckets": []string{}}, &g); code != 200 || g.AllBuckets {
		t.Errorf("saving the group: %d %+v", code, g)
	}
	if code := e.call("PATCH", "/api/v1/groups/team", map[string]any{"allBuckets": true, "buckets": []string{"kept"}}, nil); code != 400 {
		t.Errorf("every bucket and a list: %d", code)
	}
	g = groupJSON{}
	if code := e.call("PATCH", "/api/v1/groups/team", map[string]any{"buckets": []string{}}, &g); code != 200 || !g.AllBuckets {
		t.Errorf("an empty list without allBuckets still means every bucket: %d %+v", code, g)
	}
}

func TestCreateKeyDisabled(t *testing.T) {
	e := newEnv(t)
	e.login()
	for _, c := range []struct {
		body map[string]any
		want bool
	}{
		{map[string]any{"name": "off", "enabled": false}, false},
		{map[string]any{"name": "on", "enabled": true}, true},
		{map[string]any{"name": "default"}, true},
	} {
		var k keyJSON
		if code := e.call("POST", "/api/v1/access-keys", c.body, &k); code != 201 {
			t.Fatalf("%v: %d", c.body, code)
		}
		stored, err := e.store.GetAccessKey(context.Background(), k.AccessKey)
		if err != nil {
			t.Fatal(err)
		}
		if k.Enabled != c.want || stored.Enabled != c.want {
			t.Errorf("%v: answered enabled=%v, stored %v", c.body, k.Enabled, stored.Enabled)
		}
	}
}
