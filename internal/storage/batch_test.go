package storage

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// A batch must leave what one delete per key leaves, in every versioning state.
func TestDeleteVersionsMatchesDeleteVersion(t *testing.T) {
	ctx := context.Background()
	for _, versioning := range []string{"", VersioningEnabled, VersioningSuspended} {
		t.Run("versioning "+versioning, func(t *testing.T) {
			dir := t.TempDir()
			s := openTest(t, dir)
			run := func(bucket string, del func([]DeleteItem) []DeleteOutcome) (string, string) {
				mustCreate(t, s, bucket)
				put(t, s, bucket, "null", "0", PutOptions{})
				if versioning != "" {
					s.SetBucketVersioning(ctx, bucket, VersioningEnabled)
				}
				put(t, s, bucket, "a", "1", PutOptions{})
				last := put(t, s, bucket, "a", "2", PutOptions{})
				put(t, s, bucket, "b", "3", PutOptions{})
				if versioning != "" {
					s.SetBucketVersioning(ctx, bucket, versioning)
				}
				out := del([]DeleteItem{{Key: "a", VersionID: last.VersionID}, {Key: "b"}, {Key: "b"},
					{Key: "null"}, {Key: "missing"}, {Key: "a", VersionID: "v123"}})
				outcomes := ""
				for _, o := range out {
					outcomes += fmt.Sprintf("%v %v %v; ", o.VersionID == NullVersion, o.DeleteMarker, o.Err)
				}
				if !errors.Is(out[5].Err, ErrInvalidVersion) || out[0].Err != nil {
					t.Errorf("%s: %+v", bucket, out)
				}
				left := ""
				list, _ := s.ListVersions(ctx, bucket, ListVersionsOptions{MaxKeys: 100})
				for _, v := range list.Versions {
					left += fmt.Sprintf("%s %v %v %d %v; ", v.Key, v.IsLatest, v.DeleteMarker, v.Size, v.VersionID == NullVersion)
				}
				return outcomes, left
			}
			wantOut, wantLeft := run("single", func(items []DeleteItem) (out []DeleteOutcome) {
				for _, it := range items {
					res, err := s.DeleteVersion(ctx, "single", it.Key, it.VersionID)
					out = append(out, DeleteOutcome{res, err})
				}
				return out
			})
			blobs := blobCount(t, dir)
			gotOut, gotLeft := run("batch", func(items []DeleteItem) []DeleteOutcome { return s.DeleteVersions(ctx, "batch", items) })
			if gotOut != wantOut || gotLeft != wantLeft {
				t.Errorf("outcomes\n got %s\nwant %s\nleft\n got %s\nwant %s", gotOut, wantOut, gotLeft, wantLeft)
			}
			if n := blobCount(t, dir); n != 2*blobs {
				t.Errorf("%d blobs, want %d", n, 2*blobs)
			}
		})
	}
}

// Batches larger than one transaction and one dequeue lose nothing, and keep
// the data of an object that is being read.
func TestDeleteManyAndPurgeKeys(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openTest(t, dir)
	mustCreate(t, s, "many")
	const n = deleteBatch + 5
	var items []DeleteItem
	var keys []string
	for i := range n {
		k := fmt.Sprintf("k%03d", i)
		put(t, s, "many", k, "x", PutOptions{})
		put(t, s, "many", "keep/"+k, "x", PutOptions{})
		items, keys = append(items, DeleteItem{Key: k}), append(keys, "keep/"+k)
	}
	_, d, err := s.OpenObject(ctx, "many", "k001")
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range s.DeleteVersions(ctx, "many", items) {
		if o.Err != nil {
			t.Fatalf("item %d: %v", i, o.Err)
		}
	}
	if got := blobCount(t, dir); got != n+1 {
		t.Errorf("%d blobs while one is read, want %d", got, n+1)
	}
	d.Close()
	if got := blobCount(t, dir); got != n {
		t.Errorf("%d blobs, want %d", got, n)
	}
	if done, err := s.PurgeKeys(ctx, "many", keys); done != n || err != nil {
		t.Errorf("purged %d, %v", done, err)
	}
	if got := blobCount(t, dir); got != 0 {
		t.Errorf("%d blobs after the purge", got)
	}
	var queued int
	s.read.QueryRow(`SELECT count(*) FROM gc_blobs`).Scan(&queued)
	if queued != 0 {
		t.Errorf("%d blobs still queued", queued)
	}
	for _, o := range s.DeleteVersions(ctx, "nowhere", items[:2]) {
		if !errors.Is(o.Err, ErrNoSuchBucket) {
			t.Errorf("missing bucket: %v", o.Err)
		}
	}
}
