package storage

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestExt(t *testing.T) {
	for key, want := range map[string]string{
		"a.JPG": "jpg", "dir.v2/readme": "", "dir/.env": "env", "a.tar.gz": "gz", "a.": "", "pdf": "", "": "",
	} {
		if got := Ext(key); got != want {
			t.Errorf("Ext(%q) = %q, want %q", key, got, want)
		}
	}
}

// A filter looks at the whole folder, not at the page the caller already has:
// pages stay full, and the last one says so.
func TestListFilter(t *testing.T) {
	defer func(n int) { listBatch = n }(listBatch)
	listBatch = 3
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now.Add(-48 * time.Hour) }
	mustCreate(t, s, "photos")
	for i := range 20 {
		put(t, s, "photos", fmt.Sprintf("a%02d.txt", i), "x", PutOptions{})
	}
	put(t, s, "photos", "b.JPG", "12345", PutOptions{})
	put(t, s, "photos", "sub/inside.jpg", "12345", PutOptions{})
	s.now = func() time.Time { return now }
	put(t, s, "photos", "c.png", "123", PutOptions{})
	put(t, s, "photos", "z.jpg", "1", PutOptions{})

	pics := Filter{Exts: []string{"jpg", "png"}}
	cases := []struct {
		name string
		opts ListOptions
		want []string
		more bool
	}{
		{"extension, no folders", ListOptions{Delimiter: "/", Filter: pics, MaxKeys: 10}, []string{"b.JPG", "c.png", "z.jpg"}, false},
		{"exactly a page", ListOptions{Delimiter: "/", Filter: pics, MaxKeys: 3}, []string{"b.JPG", "c.png", "z.jpg"}, false},
		{"first page", ListOptions{Delimiter: "/", Filter: pics, MaxKeys: 2}, []string{"b.JPG", "c.png"}, true},
		{"next page", ListOptions{Delimiter: "/", Filter: pics, MaxKeys: 2, After: "c.png"}, []string{"z.jpg"}, false},
		{"inside a folder", ListOptions{Prefix: "sub/", Delimiter: "/", Filter: pics, MaxKeys: 2}, []string{"sub/inside.jpg"}, false},
		{"every level", ListOptions{Filter: pics, MaxKeys: 10}, []string{"b.JPG", "c.png", "sub/inside.jpg", "z.jpg"}, false},
		{"size", ListOptions{Delimiter: "/", Filter: Filter{MinSize: 3}, MaxKeys: 10}, []string{"b.JPG", "c.png"}, false},
		{"since", ListOptions{Delimiter: "/", Filter: Filter{Since: now}, MaxKeys: 10}, []string{"c.png", "z.jpg"}, false},
		{"all together", ListOptions{Delimiter: "/", Filter: Filter{Exts: []string{"jpg"}, MinSize: 1, Since: now}, MaxKeys: 10}, []string{"z.jpg"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := s.ListObjects(ctx, "photos", tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := entries(r); !reflect.DeepEqual(got, tc.want) || r.IsTruncated != tc.more {
				t.Errorf("got %v truncated=%v, want %v truncated=%v", got, r.IsTruncated, tc.want, tc.more)
			}
			if tc.more && r.NextMarker != tc.want[len(tc.want)-1] {
				t.Errorf("next: %q", r.NextMarker)
			}
		})
	}
}

// A search goes on in pages, and hidden keys do not use them up.
func TestSearchPages(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "photos")
	putKeys(t, s, "photos", ".trash/beach1.jpg", ".trash/beach2.jpg", "beach1.jpg", "beach2.txt", "beach3.jpg", "city.jpg", "x/beach4.jpg")

	opts := ListOptions{MaxKeys: 2, Hide: ".trash/"}
	var got []string
	for page := 0; ; page++ {
		r, err := s.SearchObjects(ctx, "photos", "BEACH", opts)
		if err != nil || page > 3 {
			t.Fatal(page, err)
		}
		got = append(got, entries(r)...)
		if !r.IsTruncated {
			if page != 1 || r.NextMarker != "" {
				t.Errorf("last page %d, next %q", page, r.NextMarker)
			}
			break
		}
		opts.After = r.NextMarker
	}
	if want := []string{"beach1.jpg", "beach2.txt", "beach3.jpg", "x/beach4.jpg"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}

	r, _ := s.SearchObjects(ctx, "photos", "beach", ListOptions{MaxKeys: 10, Hide: ".trash/", Filter: Filter{Exts: []string{"txt"}}})
	if got := entries(r); !reflect.DeepEqual(got, []string{"beach2.txt"}) {
		t.Errorf("search with a filter: %v", got)
	}
	r, _ = s.SearchObjects(ctx, "photos", "beach", ListOptions{MaxKeys: 10, Prefix: ".trash/"})
	if got := entries(r); len(got) != 2 {
		t.Errorf("search in the trash: %v", got)
	}
}

func TestBucketBreakdown(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := first
	s.now = func() time.Time { return at }
	mustCreate(t, s, "photos")
	mustCreate(t, s, "empty")
	if err := s.SetBucketVersioning(ctx, "photos", VersioningEnabled); err != nil {
		t.Fatal(err)
	}
	put(t, s, "photos", "x/old.jpg", "1234", PutOptions{})
	at = first.Add(time.Hour)
	for i := range 12 {
		put(t, s, "photos", fmt.Sprintf("f%02d.TXT", i), strings.Repeat("x", i+1), PutOptions{})
	}
	put(t, s, "photos", "f11.TXT", "123456789012", PutOptions{}) // an older version stays
	put(t, s, "photos", "dump.20260101-120000", "12", PutOptions{})
	put(t, s, "photos", "gone.zip", "12", PutOptions{})
	if err := s.DeleteObject(ctx, "photos", "gone.zip"); err != nil {
		t.Fatal(err)
	}

	b, err := s.BucketBreakdown(ctx, "photos")
	if err != nil {
		t.Fatal(err)
	}
	if b.Usage != (Usage{Objects: 14, Bytes: 78 + 4 + 2}) || !b.Oldest.Equal(first) {
		t.Errorf("totals: %+v oldest %v", b.Usage, b.Oldest)
	}
	want := map[string]Usage{"jpg": {Objects: 1, Bytes: 4}, "txt": {Objects: 12, Bytes: 78}, "": {Objects: 1, Bytes: 2}}
	if !reflect.DeepEqual(b.Exts, want) {
		t.Errorf("extensions: %+v", b.Exts)
	}
	var sizes []int64
	for _, o := range b.Largest {
		sizes = append(sizes, o.Size)
	}
	// Of the two of 4 bytes, the first in key order is the one listed first.
	if !reflect.DeepEqual(sizes, []int64{12, 11, 10, 9, 8, 7, 6, 5, 4, 4}) || b.Largest[0].Key != "f11.TXT" || b.Largest[9].Key != "x/old.jpg" {
		t.Errorf("largest: %v %+v", sizes, b.Largest)
	}

	if b, err := s.BucketBreakdown(ctx, "empty"); err != nil || b.Objects != 0 || !b.Oldest.IsZero() || len(b.Largest) != 0 {
		t.Errorf("empty: %+v %v", b, err)
	}
	put(t, s, "empty", "a", "333", PutOptions{})
	put(t, s, "empty", "b", "1", PutOptions{})
	put(t, s, "empty", "c", "22", PutOptions{})
	b, _ = s.BucketBreakdown(ctx, "empty")
	if l := b.Largest; len(l) != 3 || l[0].Key != "a" || l[1].Key != "c" || l[2].Key != "b" {
		t.Errorf("fewer than fit: %+v", l)
	}
	if _, err := s.BucketBreakdown(ctx, "missing"); !errors.Is(err, ErrNoSuchBucket) {
		t.Errorf("missing: %v", err)
	}
}

// Free text after a dot must not grow the answer without end.
func TestBucketBreakdownBoundsExtensions(t *testing.T) {
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "photos")
	if _, err := s.write.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 700)
		INSERT INTO objects (bucket_id, key, version_id, size, etag, modified_at, is_latest, delete_marker)
		SELECT (SELECT id FROM buckets WHERE name = 'photos'), 'f.e' || i, 'null', 1, '', 1, 1, 0 FROM n`); err != nil {
		t.Skip("cannot insert rows directly:", err)
	}
	b, err := s.BucketBreakdown(context.Background(), "photos")
	if err != nil || b.Objects != 700 || len(b.Exts) != maxBreakdownExts+1 || b.Exts[""].Objects != 200 {
		t.Errorf("%d objects, %d extensions, %d in the rest, %v", b.Objects, len(b.Exts), b.Exts[""].Objects, err)
	}
}

// The breakdown reads every object of the bucket: from the index alone.
func TestBucketBreakdownUsesCoveringIndex(t *testing.T) {
	s := openTest(t, t.TempDir())
	var id, parent, unused int
	var detail string
	if err := s.read.QueryRow(`EXPLAIN QUERY PLAN SELECT key, size, modified_at FROM objects
		WHERE bucket_id = ? AND is_latest = 1 AND delete_marker = 0 ORDER BY key`, 1).Scan(&id, &parent, &unused, &detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "COVERING INDEX objects_current_usage") {
		t.Errorf("plan: %s", detail)
	}
}

func TestCreateBucketWith(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	in := Bucket{Name: "full", CreatedBy: "root", OwnerKey: "AK", Versioning: VersioningEnabled, QuotaBytes: 5, Policy: `{"mode":"public"}`}
	if err := s.CreateBucketWith(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetBucket(ctx, "full")
	if err != nil || got.CreatedBy != "root" || got.OwnerKey != "AK" || got.Versioning != VersioningEnabled || got.QuotaBytes != 5 || got.Policy != in.Policy {
		t.Errorf("%+v %v", got, err)
	}
	if err := s.CreateBucketWith(ctx, Bucket{Name: "other", Versioning: "On"}); !errors.Is(err, ErrInvalidVersioning) {
		t.Errorf("versioning: %v", err)
	}
	if _, err := s.GetBucket(ctx, "other"); !errors.Is(err, ErrNoSuchBucket) {
		t.Errorf("a refused bucket exists: %v", err)
	}
	if err := s.CreateBucketWith(ctx, in); !errors.Is(err, ErrBucketExists) {
		t.Errorf("again: %v", err)
	}
}
