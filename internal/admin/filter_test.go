package admin

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

type listJSON struct {
	Objects   []objectJSON `json:"objects"`
	Prefixes  []string     `json:"prefixes"`
	Truncated bool         `json:"truncated"`
	NextAfter string       `json:"nextAfter"`
}

func (l listJSON) keys() string {
	var out []string
	for _, o := range l.Objects {
		out = append(out, o.Key)
	}
	return strings.Join(out, " ")
}

// A bucket is created with all its settings or not at all.
func TestCreateBucketWithSettings(t *testing.T) {
	e := newEnv(t)
	e.login()
	const buckets = "/api/v1/buckets"
	var b bucketJSON
	if code := e.call("POST", buckets, map[string]any{"name": "full", "policy": map[string]string{"mode": "public"},
		"versioning": "Enabled", "quotaBytes": 1 << 30}, &b); code != 201 || b.Versioning != "Enabled" || b.QuotaBytes != 1<<30 || b.Policy.Mode != "public" {
		t.Errorf("create: %d %+v", code, b)
	}
	for name, tc := range map[string]struct {
		body map[string]any
		want string
	}{
		"quota":      {map[string]any{"quotaBytes": -1}, "invalid_quota"},
		"versioning": {map[string]any{"versioning": "On"}, "invalid_versioning"},
		"policy":     {map[string]any{"policy": map[string]string{"mode": "open"}}, "invalid_policy"},
	} {
		tc.body["name"] = "bad-" + name
		var failed apiError
		if code := e.call("POST", buckets, tc.body, &failed); code != 400 || failed.Error != tc.want {
			t.Errorf("%s: %d %+v", name, code, failed)
		}
		if code := e.call("GET", buckets+"/bad-"+name, nil, nil); code != 404 {
			t.Errorf("%s: the refused bucket exists: %d", name, code)
		}
	}

	// These settings are the administrator's, and a user's bucket gets the
	// configured quota from the start.
	e.call("PUT", "/api/v1/settings", map[string]any{"userBucketQuotaBytes": 1 << 20}, nil)
	_, u := newUser(t, e, map[string]any{"name": "maker", "buckets": []string{"full"}, "canCreateBuckets": true})
	for _, body := range []map[string]any{{"versioning": "Enabled"}, {"quotaBytes": 1 << 40}, {"quotaBytes": -1}} {
		body["name"] = "mine"
		if code := u.call("POST", buckets, body, nil); code != 403 {
			t.Errorf("user with %v: %d", body, code)
		}
	}
	if code := u.call("POST", buckets, map[string]any{"name": "mine"}, &b); code != 201 || b.QuotaBytes != 1<<20 {
		t.Errorf("user bucket: %d %+v", code, b)
	}
}

func TestListFiltersAndSearch(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.call("POST", "/api/v1/buckets", map[string]string{"name": "data"}, nil)
	put := func(key, body string) {
		t.Helper()
		if code := e.call("PUT", "/api/v1/buckets/data/upload?key="+url.QueryEscape(key), body, nil); code != 201 {
			t.Fatalf("upload %s: %d", key, code)
		}
	}
	for i := range 5 {
		put(fmt.Sprintf("a%d.txt", i), "x")
	}
	put("photo.JPG", "12345")
	put("sub/other.png", "12345")
	put(".trash/a-old.txt", "x")
	list := func(query string) listJSON {
		t.Helper()
		var l listJSON
		if code := e.call("GET", "/api/v1/buckets/data/objects?"+query, nil, &l); code != 200 {
			t.Fatalf("%s: %d", query, code)
		}
		return l
	}

	if l := list("limit=2&ext=JPG,png"); l.keys() != "photo.JPG" || l.Truncated || len(l.Prefixes) != 0 {
		t.Errorf("ext: %+v", l)
	}
	if l := list("minSize=5"); l.keys() != "photo.JPG" {
		t.Errorf("minSize: %+v", l)
	}
	if l := list("since=" + url.QueryEscape(time.Now().Add(time.Hour).Format(time.RFC3339))); l.keys() != "" {
		t.Errorf("since: %+v", l)
	}
	if l := list("since=2020-01-01T00:00:00.123Z&ext=jpg"); l.keys() != "photo.JPG" {
		t.Errorf("since with milliseconds: %+v", l)
	}
	for _, bad := range []string{"minSize=x", "minSize=-1", "since=today", "ext=" + strings.Repeat("a,", 100)} {
		var failed apiError
		if code := e.call("GET", "/api/v1/buckets/data/objects?"+bad, nil, &failed); code != 400 || failed.Error != "invalid_filter" {
			t.Errorf("%.20s: %d %+v", bad, code, failed)
		}
	}

	first := list("search=a&limit=3")
	if first.keys() != "a0.txt a1.txt a2.txt" || !first.Truncated || first.NextAfter != "a2.txt" {
		t.Errorf("search: %+v", first)
	}
	if l := list("search=a&limit=3&after=" + first.NextAfter); l.keys() != "a3.txt a4.txt" || l.Truncated {
		t.Errorf("search, next page: %+v", l)
	}
	if l := list("search=a&prefix=.trash/"); l.keys() != ".trash/a-old.txt" {
		t.Errorf("search in the trash: %+v", l)
	}
	if l := list("search=o&ext=png"); l.keys() != "sub/other.png" {
		t.Errorf("search with a filter: %+v", l)
	}
}

func TestBreakdownEndpoint(t *testing.T) {
	e := newEnv(t)
	e.login()
	for _, name := range []string{"data", "private"} {
		e.call("POST", "/api/v1/buckets", map[string]string{"name": name}, nil)
	}
	const path = "/api/v1/buckets/data/breakdown"
	var b struct {
		Objects, Size int64
		Extensions    map[string]usageJSON
		Largest       []objectJSON
		Oldest        *time.Time
	}
	if code := e.call("GET", path, nil, &b); code != 200 || b.Objects != 0 || b.Largest == nil || b.Extensions == nil || b.Oldest != nil {
		t.Errorf("empty: %d %+v", code, b)
	}
	e.call("PUT", "/api/v1/buckets/data/upload?key=sub/a.jpg", "12345", nil)
	e.call("PUT", "/api/v1/buckets/data/upload?key=b.txt", "12", nil)
	_, u := newUser(t, e, map[string]any{"name": "reader", "buckets": []string{"data"}})
	if code := u.call("GET", path, nil, &b); code != 200 || b.Objects != 2 || b.Size != 7 ||
		b.Extensions["jpg"] != (usageJSON{1, 5}) || b.Largest[0].Key != "sub/a.jpg" || b.Oldest == nil {
		t.Errorf("breakdown: %d %+v", code, b)
	}
	if code := u.call("GET", "/api/v1/buckets/private/breakdown", nil, nil); code != 403 && code != 404 {
		t.Errorf("another bucket: %d", code)
	}
}
