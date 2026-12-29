package storage

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// Writes that leave the config caches alone must really change nothing those
// caches hold: triggers on every table and column behind them watch. The
// object writes among them must still empty the object cache.
func TestWritesLeaveOnlyUnrelatedCaches(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "plain")
	mustCreate(t, s, "kept")
	if err := s.SetBucketVersioning(ctx, "kept", VersioningEnabled); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE seen (what TEXT)`,
		`CREATE TRIGGER w_bucket AFTER UPDATE OF ` + strings.TrimSpace(bucketColumns) + ` ON buckets BEGIN INSERT INTO seen VALUES ('buckets'); END`,
		`CREATE TRIGGER w_bucket_i AFTER INSERT ON buckets BEGIN INSERT INTO seen VALUES ('buckets'); END`,
		`CREATE TRIGGER w_bucket_d AFTER DELETE ON buckets BEGIN INSERT INTO seen VALUES ('buckets'); END`,
	} {
		if _, err := s.write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"access_keys", "groups", "group_members", "share_links", "settings"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := s.write.Exec(`CREATE TRIGGER w_` + table + op + ` AFTER ` + op + ` ON ` + table +
				` BEGIN INSERT INTO seen VALUES ('` + table + `'); END`); err != nil {
				t.Fatal(err)
			}
		}
	}

	var upload Upload
	var part PartInfo
	step := func(name string, objects bool, fn func() error) {
		t.Helper()
		config, object := s.ConfigEpoch(), s.objectEpoch.Load()
		if err := fn(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if s.ConfigEpoch() != config {
			t.Errorf("%s emptied the config caches", name)
		}
		if moved := s.objectEpoch.Load() != object; moved != objects {
			t.Errorf("%s: object cache emptied %v, want %v", name, moved, objects)
		}
		var what string
		if s.read.QueryRow(`SELECT what FROM seen LIMIT 1`).Scan(&what) == nil {
			t.Errorf("%s changed %s, which is cached", name, what)
			s.write.Exec(`DELETE FROM seen`)
		}
	}
	for _, b := range []string{"plain", "kept"} {
		for _, k := range []string{"a", "b", "c", "dir/x", "dir/y"} {
			step("put", true, func() error {
				_, err := s.PutObject(ctx, b, k, strings.NewReader("1"), 1, PutOptions{})
				return err
			})
		}
		step("copy", true, func() error { _, err := s.CopyObject(ctx, b, "a", b, "copy", CopyOptions{}); return err })
		step("delete", true, func() error { return s.DeleteObject(ctx, b, "a") })
		step("delete many", true, func() error { return s.DeleteVersions(ctx, b, []DeleteItem{{Key: "b"}})[0].Err })
		step("purge", true, func() error { _, err := s.PurgeKeys(ctx, b, []string{"b", "c"}); return err })
		step("delete prefix", true, func() error { _, err := s.DeletePrefix(ctx, b, "dir/"); return err })
		step("purge prefix", true, func() error { _, err := s.PurgePrefix(ctx, b, "copy"); return err })
		step("start upload", false, func() (err error) { upload, err = s.CreateUpload(ctx, b, "big", UploadOptions{}); return err })
		step("part", false, func() (err error) {
			part, err = s.PutPart(ctx, b, "big", upload.ID, 1, bytes.NewReader([]byte("part")), 4, PartOptions{})
			return err
		})
		step("complete", true, func() error {
			_, err := s.CompleteUpload(ctx, b, "big", upload.ID, CompleteOptions{ObjectSize: -1, Parts: []CompletePart{{Number: 1, ETag: part.ETag}}})
			return err
		})
		step("abort", false, func() error {
			u, err := s.CreateUpload(ctx, b, "big", UploadOptions{})
			if err != nil {
				return err
			}
			return s.AbortUpload(ctx, b, "big", u.ID)
		})
		step("expire", false, func() error {
			s.CreateUpload(ctx, b, "big", UploadOptions{})
			_, err := s.expireUploads(ctx, time.Now().Add(time.Hour))
			return err
		})
	}
	step("rename", true, func() error {
		put(t, s, "plain", "from", "1", PutOptions{})
		_, err := s.RenameObjects(ctx, "plain", []Rename{{"from", "to"}})
		return err
	})
	step("replication state", false, func() error {
		// No such rule: the foreign key refuses it, after the caches were spared.
		s.SetReplicatedObject(ctx, "none", "k", ReplicatedObject{})
		return s.ForgetReplicatedObject(ctx, "none", "k")
	})
	step("job", false, func() error { return s.SaveTransferJob(ctx, TransferJob{ID: "j", Kind: "import", State: "done"}) })

	// The others empty everything.
	config, object := s.ConfigEpoch(), s.objectEpoch.Load()
	if err := s.SetBucketVersioning(ctx, "plain", VersioningEnabled); err != nil {
		t.Fatal(err)
	}
	if s.ConfigEpoch() == config || s.objectEpoch.Load() == object {
		t.Error("a settings change left a cache")
	}
}

func TestReplicatedPages(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "bkt")
	if err := s.CreateReplicationRule(ctx, ReplicationRule{ID: "r", Name: "r", Direction: "push", Bucket: "bkt"}); err != nil {
		t.Fatal(err)
	}
	keys := []string{"", "a", "b&<ñ>", "c", "d"} // "" is the marker of the rule's folder
	for _, k := range keys {
		if err := s.SetReplicatedObject(ctx, "r", k, ReplicatedObject{LocalETag: "l" + k, RemoteETag: "r" + k}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	var after *string
	for {
		page, state, err := s.ReplicatedPage(ctx, "r", after, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, k := range page {
			if state[k].LocalETag != "l"+k {
				t.Errorf("%q: %+v", k, state[k])
			}
			s.ForgetReplicatedObject(ctx, "r", k) // while paging
		}
		got = append(got, page...)
		after = &page[len(page)-1]
	}
	if strings.Join(got, "|") != strings.Join(keys, "|") {
		t.Errorf("pages gave %q", got)
	}
	s.SetReplicatedObject(ctx, "r", keys[2], ReplicatedObject{LocalETag: "l"})
	if state, err := s.ReplicatedObjects(ctx, "r", keys); err != nil || len(state) != 1 || state[keys[2]].LocalETag != "l" {
		t.Errorf("lookup: %v %v", state, err)
	}
}
