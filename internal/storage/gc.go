package storage

import (
	"context"
	"encoding/json"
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
	queued, err := s.blobIDs(ctx, `SELECT blob FROM gc_blobs WHERE blob IN (SELECT value FROM json_each(?))`, jsonList(free))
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

// jsonList encodes strings as the argument of json_each.
func jsonList(blobs []string) string {
	b, _ := json.Marshal(blobs) // strings always encode
	return string(b)
}

// blobIDs runs a query that returns blob IDs.
func (s *Store) blobIDs(ctx context.Context, query string, args ...any) ([]string, error) {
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
	queued, err := s.blobIDs(ctx, `SELECT blob FROM gc_blobs`)
	if err != nil {
		return err
	}
	s.collect(ctx, queued...)
	return nil
}

// recover runs at startup, before any request is served. It deletes the files
// in .bin/tmp, from uploads that never finished, and brings back quarantined
// blobs that requests may need.
func (s *Store) recover(ctx context.Context, log *slog.Logger) error {
	tmp := filepath.Join(s.dir, ".bin", "tmp")
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return err
	}
	for _, e := range entries {
		os.RemoveAll(filepath.Join(tmp, e.Name()))
	}
	if len(entries) > 0 {
		log.Warn("recovered from an unclean shutdown", "temp_files", len(entries))
	}
	restored, err := s.restoreQuarantined(ctx)
	if err != nil {
		return err
	}
	if restored > 0 {
		log.Warn("brought back quarantined blobs the metadata refers to", "count", restored)
	}
	return nil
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
