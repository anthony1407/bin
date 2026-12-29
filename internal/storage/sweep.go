package storage

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync"
)

// After every start, the files in blobs/ are compared with the metadata to
// find those nothing points at. With millions of files that takes minutes, so
// it happens in the background, while requests are served.
//
// Blobs written meanwhile look unreferenced until their metadata commits: the
// sweep skips every blob born after it started. All others were there before
// the start, and an ID is never used twice, so one that is unreferenced then
// stays so.

// sweep is the state shared between sweepBlobs and the writers of blobs.
type sweep struct {
	done chan struct{} // closed when it ends

	mu    sync.Mutex
	fresh map[string]bool // blobs born since it started; nil when not running
}

func (w *sweep) start() {
	w.done = make(chan struct{})
	w.fresh = map[string]bool{}
}

// born tells a running sweep about a new blob. Call it before the file
// appears in blobs/.
func (w *sweep) born(blob string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fresh != nil {
		w.fresh[blob] = true
	}
}

func (w *sweep) isFresh(blob string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fresh[blob]
}

func (w *sweep) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fresh = nil
}

// sweepBlobs repairs in the background what a crash can leave in blobs/:
//   - queued blobs whose deletion was interrupted: deleted
//   - blobs renamed into place whose metadata commit never happened: moved to
//     quarantine, as they may instead belong to metadata newer than this
func (s *Store) sweepBlobs(ctx context.Context, log *slog.Logger) {
	defer s.sweep.end()
	if err := s.collectQueued(ctx); err != nil && ctx.Err() == nil {
		log.Error("deleting queued blobs", "err", err)
	}
	orphans, err := s.quarantineOrphans(ctx)
	if orphans > 0 {
		log.Warn("orphan blobs moved to quarantine; if meta.db was replaced, put the right one back before they are deleted",
			"count", orphans, "dir", s.quarantineDir(), "kept_days", int(QuarantineKeep.Hours()/24))
	}
	if ctx.Err() != nil {
		return // closing: the next start sweeps again
	}
	if err != nil {
		log.Error("looking for orphan blobs", "err", err)
	}
	s.expireQuarantine(log)
}

// quarantineOrphans moves every unreferenced blob to quarantine and returns
// how many there were.
func (s *Store) quarantineOrphans(ctx context.Context) (int, error) {
	orphans := 0
	err := s.walkBlobs(ctx, filepath.Join(s.dir, "blobs"), func(path string, referenced bool) error {
		if referenced || s.sweep.isFresh(filepath.Base(path)) {
			return nil
		}
		err := s.quarantine(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // deleted, and dequeued, since it was listed
		}
		if err == nil {
			orphans++
		}
		return err
	})
	return orphans, err
}

// walkBatch is how many files walkBlobs looks up at once.
const walkBatch = 500

// walkBlobs calls fn for every file under dir (which may not exist), saying
// whether any metadata still points at the blob it is named after.
func (s *Store) walkBlobs(ctx context.Context, dir string, fn func(path string, referenced bool) error) error {
	paths := make([]string, 0, walkBatch)
	flush := func() error {
		names := make([]string, len(paths))
		for i, p := range paths {
			names[i] = filepath.Base(p)
		}
		used, err := s.referencedBlobs(ctx, names)
		if err != nil {
			return err
		}
		for i, p := range paths {
			if err := fn(p, used[names[i]]); err != nil {
				return err
			}
		}
		paths = paths[:0]
		return nil
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if path == dir && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return ctx.Err()
		}
		if paths = append(paths, path); len(paths) < walkBatch {
			return nil
		}
		return flush()
	})
	if err != nil {
		return err
	}
	return flush()
}

// referencedBlobs returns which of the blobs some metadata points at.
func (s *Store) referencedBlobs(ctx context.Context, blobs []string) (map[string]bool, error) {
	used := map[string]bool{}
	if len(blobs) == 0 {
		return used, nil
	}
	// One statement, so one snapshot: completing an upload moves its blobs
	// from one table to another.
	found, err := s.blobIDs(ctx, `WITH b(blob) AS (SELECT value FROM json_each(?1))
		SELECT blob FROM b WHERE
			EXISTS (SELECT 1 FROM objects o WHERE o.blob = b.blob)
			OR EXISTS (SELECT 1 FROM object_parts p WHERE p.blob = b.blob)
			OR EXISTS (SELECT 1 FROM upload_parts u WHERE u.blob = b.blob)
			OR EXISTS (SELECT 1 FROM gc_blobs g WHERE g.blob = b.blob)`, jsonList(blobs))
	if err != nil {
		return nil, err
	}
	for _, b := range found {
		used[b] = true
	}
	return used, nil
}
