package storage

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// Quarantine
//
// At startup, a blob no metadata points at is normally what a crash left
// between writing the data and committing it. But every blob written since a
// backup looks the same when an older meta.db is put in place, and deleting
// them would turn a recoverable mistake into data loss. So they are moved to
// .bin/quarantine/<day>/<blob> and deleted only QuarantineKeep later. If the
// metadata that knows them comes back, so do they, at the next start.

// QuarantineKeep is how long unreferenced blobs stay in quarantine.
const QuarantineKeep = 30 * 24 * time.Hour

func (s *Store) quarantineDir() string { return filepath.Join(s.dir, ".bin", "quarantine") }

// quarantine moves an unreferenced blob file out of blobs/.
func (s *Store) quarantine(path string) error {
	day := filepath.Join(s.quarantineDir(), s.now().UTC().Format(time.DateOnly))
	if err := s.mkdirDurable(day); err != nil {
		return err
	}
	return os.Rename(path, filepath.Join(day, filepath.Base(path)))
}

// restoreQuarantined moves back the quarantined blobs that the metadata
// refers to again, and returns how many. It runs before queued blobs are
// deleted, so one that is only waiting for deletion ends there.
func (s *Store) restoreQuarantined(ctx context.Context) (int, error) {
	restored := 0
	err := filepath.WalkDir(s.quarantineDir(), func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // nothing was ever quarantined
		}
		if err != nil || d.IsDir() {
			return err
		}
		used, err := s.blobReferenced(ctx, d.Name())
		if err != nil || !used {
			return err
		}
		dst := s.blobPath(d.Name())
		if _, err := os.Stat(dst); err == nil {
			return nil // the live file wins; this one expires
		}
		if err := s.mkdirDurable(filepath.Dir(dst)); err != nil {
			return err
		}
		if err := os.Rename(path, dst); err != nil {
			return err
		}
		restored++
		return syncDir(filepath.Dir(dst))
	})
	return restored, err
}

// purgeQuarantine deletes the days whose blobs have all been in quarantine
// for QuarantineKeep, and returns how many files they held. Anything there
// not named as a day is not ours, and stays.
func (s *Store) purgeQuarantine() (int, error) {
	days, err := os.ReadDir(s.quarantineDir())
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	purged := 0
	for _, d := range days {
		day, err := time.Parse(time.DateOnly, d.Name())
		if err != nil || !d.IsDir() {
			continue
		}
		// The day's last blob may have arrived just before midnight.
		if s.now().Before(day.Add(24*time.Hour + QuarantineKeep)) {
			continue
		}
		dir := filepath.Join(s.quarantineDir(), d.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			return purged, err
		}
		if err := os.RemoveAll(dir); err != nil {
			return purged, err
		}
		purged += len(files)
	}
	return purged, nil
}

// expireQuarantine is purgeQuarantine with its outcome in the log.
func (s *Store) expireQuarantine(log *slog.Logger) {
	n, err := s.purgeQuarantine()
	if err != nil {
		log.Error("deleting expired quarantined blobs", "err", err)
	}
	if n > 0 {
		log.Info("deleted quarantined blobs", "count", n, "kept_days", int(QuarantineKeep.Hours()/24))
	}
}
