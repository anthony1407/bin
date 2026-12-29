package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o640); err != nil {
		t.Fatal(err)
	}
}

func openClosing(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, testLog)
	if err != nil {
		t.Fatal(err)
	}
	<-s.sweep.done
	return s
}

// Starting with an older meta.db must not cost the data written since: with
// the right one back in place, everything reads again.
func TestQuarantineSurvivesOlderMetadata(t *testing.T) {
	ctx := context.Background()
	dir, keep := t.TempDir(), t.TempDir()
	db := filepath.Join(dir, ".bin", "meta.db")
	old, right := filepath.Join(keep, "old.db"), filepath.Join(keep, "right.db")

	s := openClosing(t, dir)
	mustCreate(t, s, "bkt")
	put(t, s, "bkt", "before", "one", PutOptions{})
	s.Close()
	copyFile(t, db, old)

	s = openClosing(t, dir)
	put(t, s, "bkt", "after", "two", PutOptions{})
	u, _ := s.CreateUpload(ctx, "bkt", "big", UploadOptions{})
	part := putPart(t, s, "bkt", "big", u.ID, 1, randomBytes(1, 10))
	s.Close()
	copyFile(t, db, right)

	copyFile(t, old, db)
	s = openClosing(t, dir)
	if _, data := readAll(t, s, "bkt", "before"); data != "one" {
		t.Errorf("before = %q", data)
	}
	if n := countFiles(t, s.quarantineDir()); n != 2 {
		t.Errorf("%d blobs in quarantine, want 2", n)
	}
	s.Close()

	copyFile(t, right, db)
	s = openTest(t, dir)
	if _, data := readAll(t, s, "bkt", "after"); data != "two" {
		t.Errorf("after = %q", data)
	}
	completeAll(t, s, "bkt", "big", u.ID, part)
	if _, data := readAll(t, s, "bkt", "big"); len(data) != 10 {
		t.Errorf("big has %d bytes", len(data))
	}
	if n := countFiles(t, s.quarantineDir()); n != 0 {
		t.Errorf("%d blobs still in quarantine", n)
	}
}

func TestQuarantineExpires(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir)
	moved := time.Date(2026, 3, 1, 23, 59, 0, 0, time.UTC)
	at := moved
	s.now = func() time.Time { return at }
	blob := s.blobPath(newBlobID())
	s.mkdirDurable(filepath.Dir(blob))
	os.WriteFile(blob, []byte("x"), 0o640)
	if err := s.quarantine(blob); err != nil {
		t.Fatal(err)
	}
	// Not named as a day: not ours to delete.
	os.MkdirAll(filepath.Join(s.quarantineDir(), "notes"), 0o750)
	os.WriteFile(filepath.Join(s.quarantineDir(), "notes", "a"), nil, 0o640)

	at = moved.Add(QuarantineKeep - time.Second)
	if n, err := s.purgeQuarantine(); n != 0 || err != nil {
		t.Errorf("purged %d early, %v", n, err)
	}
	at = moved.Add(QuarantineKeep + time.Minute)
	if n, err := s.purgeQuarantine(); n != 1 || err != nil {
		t.Errorf("purged %d, %v, want 1", n, err)
	}
	if n := countFiles(t, s.quarantineDir()); n != 1 {
		t.Errorf("%d files left, want the foreign one", n)
	}
}
