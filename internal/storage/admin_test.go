package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAccessKeys(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	exp := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := s.CreateAccessKey(ctx, AccessKey{AccessKey: "AK1", SecretEnc: "enc", Name: "laptop", Enabled: true, Expires: exp, Scope: `{"readOnly":true}`}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAccessKey(ctx, AccessKey{AccessKey: "AK1", SecretEnc: "x"}); !errors.Is(err, ErrAccessKeyExists) {
		t.Errorf("duplicate: %v", err)
	}
	s.CreateAccessKey(ctx, AccessKey{AccessKey: "SHARE", SecretEnc: "x", Internal: true, Enabled: true})

	k, err := s.GetAccessKey(ctx, "AK1")
	if err != nil || k.Name != "laptop" || !k.Expires.Equal(exp) || !k.LastUsed.IsZero() || k.Scope != `{"readOnly":true}` {
		t.Errorf("get: %+v, %v", k, err)
	}
	list, _ := s.ListAccessKeys(ctx)
	if len(list) != 1 || list[0].AccessKey != "AK1" {
		t.Errorf("internal keys must be hidden: %+v", list)
	}
	k, err = s.UpdateAccessKey(ctx, "AK1", func(k *AccessKey) error { k.Enabled = false; k.Name = "old laptop"; return nil })
	if err != nil || k.Enabled || k.Name != "old laptop" {
		t.Errorf("update: %+v, %v", k, err)
	}
	s.TouchAccessKey(ctx, "AK1", exp)
	if k, _ := s.GetAccessKey(ctx, "AK1"); !k.LastUsed.Equal(exp) || k.Enabled {
		t.Errorf("after touch: %+v", k)
	}
	if err := s.DeleteAccessKey(ctx, "AK1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAccessKey(ctx, "AK1"); !errors.Is(err, ErrNoSuchAccessKey) {
		t.Errorf("after delete: %v", err)
	}
	if err := s.DeleteAccessKey(ctx, "AK1"); !errors.Is(err, ErrNoSuchAccessKey) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestSessionsAndSettings(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	now := time.Now()
	s.CreateSession(ctx, Session{TokenHash: "live", CSRF: "c1", User: "root", Expires: now.Add(time.Hour)})
	s.CreateSession(ctx, Session{TokenHash: "old", CSRF: "c2", User: "root", Expires: now.Add(-time.Second)})
	if sess, err := s.GetSession(ctx, "live"); err != nil || sess.CSRF != "c1" {
		t.Errorf("live: %+v, %v", sess, err)
	}
	if _, err := s.GetSession(ctx, "old"); !errors.Is(err, ErrNoSession) {
		t.Errorf("expired session accepted: %v", err)
	}
	s.DeleteSession(ctx, "live")
	if _, err := s.GetSession(ctx, "live"); !errors.Is(err, ErrNoSession) {
		t.Errorf("deleted session accepted: %v", err)
	}

	if _, ok, _ := s.Setting(ctx, "share_max_expiry"); ok {
		t.Error("unset setting found")
	}
	s.SetSetting(ctx, "share_max_expiry", "3600")
	s.SetSetting(ctx, "share_max_expiry", "7200")
	if v, ok, _ := s.Setting(ctx, "share_max_expiry"); !ok || v != "7200" {
		t.Errorf("setting = %q %v", v, ok)
	}
}

func pendingBytes(t *testing.T, s *Store, bucket string) (n int64) {
	t.Helper()
	if err := s.read.QueryRow(`SELECT pending_bytes FROM buckets WHERE name = ?`, bucket).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Writes stop before the disk is full, while deleting still works.
func TestDiskReserve(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "disk")
	total, free := uint64(1<<40), uint64(diskReserve+10)
	s.diskSpace = func(string) (uint64, uint64, error) { return total, free, nil }
	write := func(size int) error {
		_, err := s.PutObject(ctx, "disk", "k", strings.NewReader(strings.Repeat("x", size)), int64(size), PutOptions{})
		return err
	}
	if err := write(10); err != nil {
		t.Errorf("within the free space: %v", err)
	}
	if err := write(11); !errors.Is(err, ErrDiskFull) {
		t.Errorf("into the reserve: %v", err)
	}
	u, _ := s.CreateUpload(ctx, "disk", "big", UploadOptions{})
	if _, err := s.PutPart(ctx, "disk", "big", u.ID, 1, strings.NewReader("12345678901"), 11, PartOptions{}); !errors.Is(err, ErrDiskFull) {
		t.Errorf("part into the reserve: %v", err)
	}
	total, free = 1000, 60 // a small disk keeps 5%
	if err := write(10); err != nil {
		t.Errorf("small disk: %v", err)
	}
	if err := write(11); !errors.Is(err, ErrDiskFull) {
		t.Errorf("small disk, into the reserve: %v", err)
	}
	free = 0
	if err := s.DeleteObject(ctx, "disk", "k"); err != nil {
		t.Errorf("deleting with a full disk: %v", err)
	}
	s.diskSpace = func(string) (uint64, uint64, error) { return 0, 0, errors.New("unknown") }
	if err := write(10); err != nil {
		t.Errorf("free space unknown: %v", err)
	}
}

func TestDeleteAdminSessions(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	s.CreateAccessKey(ctx, AccessKey{AccessKey: "ldap:key", Enabled: true})
	for hash, user := range map[string]string{"root": "root", "ana": "ldap:ana", "luis": "ldap:luis", "eva": "openid:eva", "key": "ldap:key"} {
		sess := Session{TokenHash: hash, User: user, Expires: time.Now().Add(time.Hour)}
		if hash == "key" { // a user's session is never an administrator's, whatever its name
			sess.AccessKey = user
		}
		if err := s.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteAdminSessions(ctx, "ldap:", "luis"); err != nil {
		t.Fatal(err)
	}
	for hash, want := range map[string]bool{"root": true, "ana": false, "luis": true, "eva": true, "key": true} {
		if _, err := s.GetSession(ctx, hash); (err == nil) != want {
			t.Errorf("%s: %v, want alive=%v", hash, err, want)
		}
	}
}

func TestQuota(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "quota")
	if err := s.SetBucketQuota(ctx, "quota", 100); err != nil {
		t.Fatal(err)
	}
	put(t, s, "quota", "a", strings.Repeat("x", 60), PutOptions{})
	if _, err := s.PutObject(ctx, "quota", "b", strings.NewReader(strings.Repeat("y", 50)), 50, PutOptions{}); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("over quota: %v", err)
	}
	// Replacing an object only counts the difference.
	put(t, s, "quota", "a", strings.Repeat("z", 90), PutOptions{})
	if b, _ := s.GetBucket(ctx, "quota"); b.QuotaBytes != 100 {
		t.Errorf("quota = %d", b.QuotaBytes)
	}
	// Parts are checked as they arrive, against what other uploads hold too.
	u, _ := s.CreateUpload(ctx, "quota", "big", UploadOptions{})
	part := func(id string, n, size int) error {
		_, err := s.PutPart(ctx, "quota", "big", id, n, bytes.NewReader(randomBytes(30, size)), int64(size), PartOptions{})
		return err
	}
	if err := part(u.ID, 1, 20); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("part over quota: %v", err)
	}
	if err := part(u.ID, 1, 8); err != nil {
		t.Errorf("part within quota: %v", err)
	}
	if err := part(u.ID, 1, 10); err != nil {
		t.Errorf("replacing a part only counts the difference: %v", err)
	}
	u2, _ := s.CreateUpload(ctx, "quota", "big", UploadOptions{})
	if err := part(u2.ID, 1, 1); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("a second upload ignores the first one's parts: %v", err)
	}
	if _, err := s.PutObject(ctx, "quota", "c", strings.NewReader("c"), 1, PutOptions{}); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("objects ignore unfinished parts: %v", err)
	}
	s.AbortUpload(ctx, "quota", "big", u.ID)
	if err := part(u2.ID, 1, 10); err != nil {
		t.Errorf("an aborted upload still counts: %v", err)
	}
	// Completing does not count the parts twice.
	_, parts, _, _ := s.ListParts(ctx, "quota", "big", u2.ID, 0, 10)
	if _, err := s.CompleteUpload(ctx, "quota", "big", u2.ID, CompleteOptions{Parts: []CompletePart{{Number: 1, ETag: parts[0].ETag}}, ObjectSize: -1}); err != nil {
		t.Errorf("completing at exactly the quota: %v", err)
	}
	if n := pendingBytes(t, s, "quota"); n != 0 {
		t.Errorf("%d bytes still pending", n)
	}
	// Completion is checked too: the quota may have been lowered meanwhile.
	s.SetBucketQuota(ctx, "quota", 0)
	u, _ = s.CreateUpload(ctx, "quota", "big", UploadOptions{})
	p := putPart(t, s, "quota", "big", u.ID, 1, randomBytes(30, 20))
	s.SetBucketQuota(ctx, "quota", 100)
	if _, err := s.CompleteUpload(ctx, "quota", "big", u.ID, CompleteOptions{Parts: []CompletePart{{Number: 1, ETag: p.ETag}}, ObjectSize: -1}); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("multipart over quota: %v", err)
	}
	if n := pendingBytes(t, s, "quota"); n != 20 {
		t.Errorf("a refused completion left %d bytes pending, want 20", n)
	}
	s.SetBucketQuota(ctx, "quota", 0)
	put(t, s, "quota", "b", strings.Repeat("y", 500), PutOptions{})
	if err := s.SetBucketQuota(ctx, "missing", 1); !errors.Is(err, ErrNoSuchBucket) {
		t.Errorf("missing bucket: %v", err)
	}
}

func TestUsageSearchAndDeletePrefix(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "photos")
	mustCreate(t, s, "empty")
	for _, k := range []string{"2024/Beach.jpg", "2024/city.png", "2025/beach-2.JPG", "notes.txt"} {
		put(t, s, "photos", k, "1234", PutOptions{})
	}
	u, err := s.BucketUsage(ctx)
	if err != nil || u["photos"] != (Usage{Objects: 4, Bytes: 16}) || u["empty"] != (Usage{}) {
		t.Errorf("usage: %+v, %v", u, err)
	}

	found, _ := s.SearchObjects(ctx, "photos", "beach", ListOptions{MaxKeys: 10})
	if len(found.Objects) != 2 || found.Objects[0].Key != "2024/Beach.jpg" || found.Objects[1].Key != "2025/beach-2.JPG" {
		t.Errorf("search: %+v", found)
	}
	found, _ = s.SearchObjects(ctx, "photos", "beach", ListOptions{Prefix: "2025/", MaxKeys: 10})
	if len(found.Objects) != 1 {
		t.Errorf("search in prefix: %+v", found)
	}

	n, err := s.DeletePrefix(ctx, "photos", "2024/")
	if err != nil || n != 2 {
		t.Errorf("delete prefix: %d, %v", n, err)
	}
	n, _ = s.DeletePrefix(ctx, "photos", "")
	if n != 2 {
		t.Errorf("empty bucket: %d", n)
	}
	if err := s.DeleteBucket(ctx, "photos"); err != nil {
		t.Errorf("bucket should be empty: %v", err)
	}
}

func TestScrub(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "aaa")
	mustCreate(t, s, "bbb")
	mustCreate(t, s, "ccc")
	put(t, s, "aaa", "good", "fine data", PutOptions{})
	bad := put(t, s, "bbb", "bad", strings.Repeat("rot", 1000), PutOptions{})
	put(t, s, "ccc", "also-good", "more data", PutOptions{})
	raw, _ := os.ReadFile(s.blobPath(bad.blob))
	raw[10] ^= 1
	os.WriteFile(s.blobPath(bad.blob), raw, 0o640)

	calls := 0
	res, err := s.Scrub(ctx, nil, func(ScrubResult) { calls++ })
	if err != nil || res.Objects != 3 || calls != 3 || len(res.Corrupt) != 1 || res.Corrupt[0].Key != "bad" || res.Corrupt[0].Bucket != "bbb" {
		t.Errorf("scrub: %+v, %v", res, err)
	}
	res, _ = s.Scrub(ctx, []string{"aaa"}, nil)
	if res.Objects != 1 || len(res.Corrupt) != 0 {
		t.Errorf("scrub one bucket: %+v", res)
	}
	res, _ = s.Scrub(ctx, []string{"aaa", "bbb"}, nil)
	if res.Objects != 2 || len(res.Corrupt) != 1 {
		t.Errorf("scrub two buckets: %+v", res)
	}
}

// Prefixes with characters of several bytes match like any other.
func TestNonASCIIPrefix(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "docs")
	for _, k := range []string{"Diseños/año.png", "Diseños/b.png", "Diseño.png", "日本/año.png"} {
		put(t, s, "docs", k, "x", PutOptions{})
	}
	for _, prefix := range []string{"Diseños/", "日本/"} {
		found, err := s.SearchObjects(ctx, "docs", "año", ListOptions{Prefix: prefix, MaxKeys: 10})
		if err != nil || len(found.Objects) != 1 || found.Objects[0].Key != prefix+"año.png" {
			t.Errorf("search under %s: %+v %v", prefix, found, err)
		}
	}
	if n, err := s.PurgePrefix(ctx, "docs", "Diseños/"); err != nil || n != 2 {
		t.Errorf("purge: %d %v", n, err)
	}
	for k, want := range map[string]bool{"Diseños/b.png": false, "Diseño.png": true, "日本/año.png": true} {
		if _, err := s.StatObject(ctx, "docs", k); (err == nil) != want {
			t.Errorf("%s after the purge: %v", k, err)
		}
	}
}
