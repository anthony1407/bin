package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A blob written while the sweep runs has no metadata until its commit: the
// sweep must leave it alone, and take the ones left from before.
func TestSweepSparesNewBlobs(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	old, _, _, err := s.writeBlob(strings.NewReader("old"), 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.sweep.start()
	fresh, _, _, err := s.writeBlob(strings.NewReader("new"), 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.quarantineOrphans(ctx); n != 1 || err != nil {
		t.Errorf("%d quarantined, %v, want the old one", n, err)
	}
	if _, err := os.Stat(s.blobPath(old)); err == nil {
		t.Error("the old orphan is still in blobs/")
	}
	if _, err := os.Stat(s.blobPath(fresh)); err != nil {
		t.Errorf("the new blob was moved: %v", err)
	}
	s.sweep.end()
	close(s.sweep.done) // as Close expects
}

// Sweeping while objects are written, replaced and deleted loses nothing.
func TestSweepDuringWrites(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir())
	mustCreate(t, s, "busy")
	for i := range walkBatch + 20 { // more than one lookup
		put(t, s, "busy", fmt.Sprintf("before/%d", i), "x", PutOptions{})
	}
	s.sweep.start()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				key := fmt.Sprintf("w%d/%d", w, i%20)
				if _, err := s.PutObject(ctx, "busy", key, strings.NewReader(key), int64(len(key)), PutOptions{}); err != nil {
					t.Error(err)
					return
				}
				if i%5 == 0 {
					s.DeleteObject(ctx, "busy", key)
				}
			}
		})
	}
	for range 10 {
		if n, err := s.quarantineOrphans(ctx); n != 0 || err != nil {
			t.Errorf("%d live blobs quarantined, %v", n, err)
		}
	}
	close(stop)
	wg.Wait()
	s.sweep.end()
	close(s.sweep.done)
	list, err := s.ListObjects(ctx, "busy", ListOptions{MaxKeys: 5000})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range list.Objects {
		readAll(t, s, "busy", o.Key)
	}
}

// Closing right after opening stops the sweep and leaves the data as it was.
func TestCloseDuringSweep(t *testing.T) {
	dir := t.TempDir()
	s := openClosing(t, dir)
	mustCreate(t, s, "bkt")
	for i := range 50 {
		put(t, s, "bkt", fmt.Sprint(i), "x", PutOptions{})
	}
	s.Close()
	for range 5 {
		s, err := Open(dir, testLog)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if n := countFiles(t, filepath.Join(dir, "blobs")); n != 50 {
		t.Errorf("%d blobs, want 50", n)
	}
}
