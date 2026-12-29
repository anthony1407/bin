package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// UploadExpiry is how long an unfinished multipart upload may sit idle
// (no part uploaded) before it is aborted and its parts deleted.
const UploadExpiry = 7 * 24 * time.Hour

// collectBatch bounds how many blobs collect looks up and dequeues at once.
const collectBatch = 500

// collect deletes queued blobs from disk and dequeues them. Blobs that are
// not queued, or are being read (see acquire), are left alone; failures leave
// them queued for the next sweep.
func (s *Store) collect(ctx context.Context, blobs ...string) {
	for chunk := range slices.Chunk(blobs, collectBatch) {
		s.collectChunk(ctx, chunk)
	}
}

func (s *Store) collectChunk(ctx context.Context, blobs []string) {
	free := make([]string, 0, len(blobs))
	s.mu.Lock()
	for _, b := range blobs {
		if s.inUse[b] > 0 {
			s.deferred[b] = true // the last reader's release collects it
		} else {
			free = append(free, b)
		}
	}
	s.mu.Unlock()
	if len(free) == 0 {
		return
	}
	// Blobs not queued are still live. A queued one never becomes live again.
	queued, err := s.queuedBlobs(ctx, `SELECT blob FROM gc_blobs WHERE blob IN (SELECT value FROM json_each(?))`, jsonList(free))
	if err != nil {
		return
	}
	removed := make([]string, 0, len(queued))
	for _, b := range queued {
		s.mu.Lock()
		if s.inUse[b] > 0 { // re-check: a reader may have arrived meanwhile
			s.deferred[b] = true
		} else if s.removeBlob(b) == nil {
			removed = append(removed, b)
		}
		s.mu.Unlock()
	}
	if len(removed) == 0 {
		return
	}
	// Dequeue outside the lock: the write may wait for a commit in progress,
	// and readers must not wait with it. A reader arriving now finds the blob
	// gone and looks the object up again. One statement: one disk write for
	// all of them.
	s.write.ExecContext(ctx, `DELETE FROM gc_blobs WHERE blob IN (SELECT value FROM json_each(?))`, jsonList(removed))
}

// jsonList encodes blob IDs as the argument of json_each.
func jsonList(blobs []string) string {
	b, _ := json.Marshal(blobs) // strings always encode
	return string(b)
}

// queuedBlobs runs a query that returns blob IDs.
func (s *Store) queuedBlobs(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.read.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var blobs []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		blobs = append(blobs, b)
	}
	return blobs, rows.Err()
}

// collectQueued retries every queued blob.
func (s *Store) collectQueued(ctx context.Context) error {
	queued, err := s.queuedBlobs(ctx, `SELECT blob FROM gc_blobs`)
	if err != nil {
		return err
	}
	s.collect(ctx, queued...)
	return nil
}

// recover runs at startup, before any request is served, and repairs what a
// crash can leave behind:
//   - files in .bin/tmp: uploads that never finished
//   - queued blobs whose deletion was interrupted
//   - blobs renamed into place whose metadata commit never happened: moved
//     to quarantine, as they may instead belong to metadata newer than this
func (s *Store) recover(ctx context.Context, log *slog.Logger) error {
	tmp := filepath.Join(s.dir, ".bin", "tmp")
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return err
	}
	for _, e := range entries {
		os.RemoveAll(filepath.Join(tmp, e.Name()))
	}
	restored, err := s.restoreQuarantined(ctx)
	if err != nil {
		return err
	}
	if restored > 0 {
		log.Warn("brought back quarantined blobs the metadata refers to", "count", restored)
	}
	if err := s.collectQueued(ctx); err != nil {
		return err
	}

	orphans := 0
	err = filepath.WalkDir(filepath.Join(s.dir, "blobs"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		used, err := s.blobReferenced(ctx, d.Name())
		if err != nil || used {
			return err
		}
		orphans++
		return s.quarantine(path)
	})
	if err != nil {
		return err
	}
	if len(entries) > 0 || orphans > 0 {
		log.Warn("recovered from an unclean shutdown", "temp_files", len(entries), "orphan_blobs", orphans)
	}
	if orphans > 0 {
		log.Warn("orphan blobs moved to quarantine; if meta.db was replaced, put the right one back before they are deleted",
			"count", orphans, "dir", s.quarantineDir(), "kept_days", int(QuarantineKeep.Hours()/24))
	}
	s.expireQuarantine(log)
	return nil
}

// blobReferenced reports whether any metadata still points at a blob.
func (s *Store) blobReferenced(ctx context.Context, blob string) (bool, error) {
	var one int
	err := s.read.QueryRowContext(ctx, `SELECT 1 FROM objects WHERE blob = ?1
		UNION ALL SELECT 1 FROM object_parts WHERE blob = ?1
		UNION ALL SELECT 1 FROM upload_parts WHERE blob = ?1
		UNION ALL SELECT 1 FROM gc_blobs WHERE blob = ?1
		LIMIT 1`, blob).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// gcLoop retries queued deletions and expires abandoned multipart uploads
// and quarantined blobs periodically until ctx ends.
func (s *Store) gcLoop(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := s.expireUploads(ctx, s.now().Add(-UploadExpiry)); err != nil {
				log.Error("expiring multipart uploads", "err", err)
			} else if n > 0 {
				log.Info("aborted abandoned multipart uploads", "count", n)
			}
			s.collectQueued(ctx)
			s.expireQuarantine(log)
			s.deleteExpiredSessions(ctx)
			s.pruneShareLinks(ctx)
		}
	}
}
