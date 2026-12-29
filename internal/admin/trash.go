package admin

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"bin/internal/server"
	"bin/internal/storage"
)

// The console's trash: deleting from the explorer moves objects under
// .trash/ in the same bucket, keeping their path, so they can be restored.
// The moves happen here, server side, rather than through the browser, as
// renames when the bucket allows it (see relocate). A trashed object's
// modification time is when it was trashed, which the retention purge goes by.

const trashPrefix = storage.TrashPrefix

// trashPurgeTick is how often trashes are checked for expired files.
const trashPurgeTick = time.Hour

// maxTrashDays bounds the retention setting (about ten years).
const maxTrashDays = 3650

// listPage is how many objects eachUnder hands over at a time; tests lower it.
var listPage = 1000

// eachUnder calls fn with the current objects under prefix, a page at a time,
// so the memory it takes does not depend on how many there are. fn may delete
// or move the objects it gets.
func (h *Handler) eachUnder(ctx context.Context, bucket, prefix string, fn func([]storage.ObjectInfo) error) error {
	after := ""
	for {
		page, err := h.opts.Store.ListObjects(ctx, bucket, storage.ListOptions{Prefix: prefix, After: after, MaxKeys: listPage})
		if err != nil {
			return err
		}
		if len(page.Objects) > 0 {
			if err := fn(page.Objects); err != nil {
				return err
			}
		}
		if !page.IsTruncated {
			return nil
		}
		after = page.NextMarker
	}
}

// eachKey calls fn with keys and then with those of everything under
// prefixes, some at a time.
func (h *Handler) eachKey(ctx context.Context, bucket string, keys, prefixes []string, fn func([]string) error) error {
	if len(keys) > 0 {
		if err := fn(keys); err != nil {
			return err
		}
	}
	for _, p := range prefixes {
		if err := h.eachUnder(ctx, bucket, p, func(objs []storage.ObjectInfo) error {
			under := make([]string, len(objs))
			for i, o := range objs {
				under[i] = o.Key
			}
			return fn(under)
		}); err != nil {
			return err
		}
	}
	return nil
}

// moveObject copies an object to its new key (verifying its data) and then
// deletes the old one, so a failure never loses it. A source in the trash is
// a copy made by trashing: it is purged with its versions, not hidden behind
// a delete marker that would keep its space taken.
func (h *Handler) moveObject(ctx context.Context, bucket, from, to string) error {
	if _, err := h.opts.Store.CopyObject(ctx, bucket, from, bucket, to, storage.CopyOptions{}); err != nil {
		return err
	}
	if strings.HasPrefix(from, trashPrefix) {
		_, err := h.opts.Store.PurgeKey(ctx, bucket, from)
		return err
	}
	return h.opts.Store.DeleteObject(ctx, bucket, from)
}

type trashRequest struct {
	Keys     []string `json:"keys"`
	Prefixes []string `json:"prefixes"` // folders, moved with everything inside
	// Replace lets a restore replace files that took the place of the trashed ones.
	Replace bool `json:"replace"`
}

// trashObjects moves objects and folders to the bucket's trash.
func (h *Handler) trashObjects(w http.ResponseWriter, r *http.Request) {
	h.moveTrash(w, r, false, func(key string) (string, bool) {
		return trashPrefix + key, key != "" && !strings.HasPrefix(key, trashPrefix)
	}, "Items already in the trash are deleted for good, not trashed again.")
}

// restoreObjects moves objects and folders out of the trash, back to where
// they were deleted from. When newer files are in their place, it answers 409
// with them and moves nothing, unless the request says to replace them.
func (h *Handler) restoreObjects(w http.ResponseWriter, r *http.Request) {
	h.moveTrash(w, r, true, func(key string) (string, bool) {
		return strings.TrimPrefix(key, trashPrefix), strings.HasPrefix(key, trashPrefix) && key != trashPrefix
	}, "Only items in the trash can be restored.")
}

// moveTrash moves what the request names to where target says. With warn, it
// does not replace existing files unless asked to.
func (h *Handler) moveTrash(w http.ResponseWriter, r *http.Request, warn bool, target func(string) (string, bool), invalid string) {
	var in trashRequest
	if !readJSON(w, r, &in) {
		return
	}
	bucket := r.PathValue("bucket")
	for _, k := range append(append([]string{}, in.Keys...), in.Prefixes...) {
		if _, ok := target(k); !ok {
			writeError(w, http.StatusBadRequest, "invalid_key", invalid)
			return
		}
	}
	ctx := r.Context()
	if warn && !in.Replace {
		var taken []string
		if err := h.eachKey(ctx, bucket, in.Keys, in.Prefixes, func(keys []string) error {
			if len(taken) > maxConflicts {
				return nil
			}
			targets := make([]string, 0, len(keys))
			for _, k := range keys {
				if to, _ := target(k); !strings.HasSuffix(to, "/") { // folder markers are empty: nothing to lose
					targets = append(targets, to)
				}
			}
			more, err := h.opts.Store.ExistingKeys(ctx, bucket, targets, maxConflicts+1-len(taken))
			taken = append(taken, more...)
			return err
		}); err != nil {
			h.storageError(w, r, err)
			return
		}
		if len(taken) > 0 {
			writeTransferConflict(w, taken)
			return
		}
	}
	// Moving while listing is safe: what lands in the trash is not trashed
	// again, and what leaves it is no longer there to restore.
	moved := 0
	err := h.eachKey(ctx, bucket, in.Keys, in.Prefixes, func(keys []string) error {
		moves := make([]storage.Rename, 0, len(keys))
		for _, k := range keys {
			// A prefix like "." covers the trash itself, which stays as it is.
			if to, ok := target(k); ok {
				moves = append(moves, storage.Rename{From: k, To: to})
			}
		}
		n, err := h.relocate(ctx, bucket, moves)
		moved += n
		return err
	})
	server.Annotate(ctx, slog.Int("moved", moved))
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"moved": moved})
}

// putTrashRetention sets how many days trashed files are kept; 0 keeps them
// until the trash is emptied.
func (h *Handler) putTrashRetention(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Days int `json:"days"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Days < 0 || in.Days > maxTrashDays {
		writeError(w, http.StatusBadRequest, "invalid_retention", "Keep trashed files 1 to 3650 days, or 0 to keep them until the trash is emptied.")
		return
	}
	name := r.PathValue("bucket")
	if err := h.opts.Store.SetBucketTrashDays(r.Context(), name, in.Days); err != nil {
		h.storageError(w, r, err)
		return
	}
	h.opts.Log.Info("trash retention changed from the console", "bucket", name, "days", in.Days)
	h.getBucket(w, r)
}

func (h *Handler) runTrashPurge() {
	t := time.NewTicker(trashPurgeTick)
	defer t.Stop()
	for ; ; <-t.C {
		if _, err := h.purgeTrash(context.Background(), time.Now()); err != nil {
			h.opts.Log.Error("trash: purging expired files", "err", err)
		}
	}
}

// purgeTrash deletes for good (every version), in every bucket with a
// retention, the trashed files older than it. It returns how many were deleted.
func (h *Handler) purgeTrash(ctx context.Context, now time.Time) (int, error) {
	buckets, err := h.opts.Store.ListBuckets(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, b := range buckets {
		if b.TrashDays <= 0 {
			continue
		}
		cutoff := now.Add(-time.Duration(b.TrashDays) * 24 * time.Hour)
		n := 0
		err := h.eachUnder(ctx, b.Name, trashPrefix, func(objs []storage.ObjectInfo) error {
			var expired []string
			for _, o := range objs {
				if !o.ModTime.After(cutoff) {
					expired = append(expired, o.Key)
				}
			}
			purged, err := h.opts.Store.PurgeKeys(ctx, b.Name, expired)
			n += purged
			return err
		})
		if n > 0 {
			h.opts.Log.Info("trash: expired files deleted", "bucket", b.Name, "deleted", n, "days", b.TrashDays)
		}
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
