package admin

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bin/internal/auth"
	"bin/internal/cors"
	"bin/internal/server"
	"bin/internal/storage"
)

type bucketJSON struct {
	Name       string            `json:"name"`
	CreatedAt  time.Time         `json:"createdAt"`
	Objects    int64             `json:"objects"`
	Size       int64             `json:"size"`
	QuotaBytes int64             `json:"quotaBytes"`
	Policy     auth.Policy       `json:"policy"`
	Tags       map[string]string `json:"tags"`
	Versioning string            `json:"versioning"` // "", "Enabled" or "Suspended"
	CORS       []cors.Rule       `json:"cors"`
	TrashDays  int               `json:"trashDays"` // 0: the trash keeps files until emptied
	CreatedBy  string            `json:"createdBy"` // who created it; "" when not recorded
	// Access is what the session may do with the bucket's files: "write"
	// (admins, read-write users) or "read".
	Access string `json:"access"`
	// Owned is set for a user's own bucket (one they created): they may delete it once empty.
	Owned bool `json:"owned"`
}

func (h *Handler) bucketJSON(r *http.Request, b storage.Bucket, u storage.Usage) bucketJSON {
	policy, _ := auth.ParsePolicy(b.Policy)
	tags, err := h.opts.Store.BucketTags(r.Context(), b.Name)
	if err != nil {
		tags = map[string]string{}
	}
	rules, _ := cors.Parse(b.CORS)
	if rules == nil {
		rules = []cors.Rule{}
	}
	access := "read"
	if may(r, b.Name, true) {
		access = "write"
	}
	return bucketJSON{
		Name: b.Name, CreatedAt: b.CreatedAt, Objects: u.Objects, Size: u.Bytes,
		QuotaBytes: b.QuotaBytes, Policy: policy, Tags: tags, Versioning: b.Versioning, CORS: rules,
		TrashDays: b.TrashDays, CreatedBy: b.CreatedBy, Access: access,
		Owned: b.OwnerKey != "" && b.OwnerKey == sessionOf(r).AccessKey,
	}
}

func (h *Handler) listBuckets(w http.ResponseWriter, r *http.Request) {
	buckets, err := h.opts.Store.ListBuckets(r.Context())
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	usage, err := h.opts.Store.BucketUsage(r.Context())
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	grants, user := userGrants(r)
	out := make([]bucketJSON, 0, len(buckets))
	for _, b := range buckets {
		if user && !grants.AllowsBucket(b.Name) {
			continue // users see the buckets they may use, nothing of the others
		}
		out = append(out, h.bucketJSON(r, b, usage[b.Name]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": out})
}

func (h *Handler) createBucket(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       string       `json:"name"`
		Policy     *auth.Policy `json:"policy"`     // optional: anonymous access from the start
		Versioning string       `json:"versioning"` // optional: "Enabled"
		QuotaBytes int64        `json:"quotaBytes"` // optional; 0: no limit
	}
	if !readJSON(w, r, &in) {
		return
	}
	setAuditBucket(r, in.Name)
	sess := sessionOf(r)
	bucket := storage.Bucket{Name: in.Name, CreatedBy: sess.User, Versioning: in.Versioning, QuotaBytes: in.QuotaBytes}
	if _, user := userGrants(r); user {
		// Users create buckets only when an admin allowed it, never public
		// ones (anonymous access is an admin setting), and own what they create.
		k, err := h.opts.Store.GetAccessKey(r.Context(), sess.AccessKey)
		if err != nil || !k.CanCreateBuckets {
			writeError(w, http.StatusForbidden, "access_denied", "Your account may not create buckets. Ask an administrator.")
			return
		}
		if in.Policy != nil && in.Policy.Mode != "private" {
			writeError(w, http.StatusForbidden, "access_denied", "Only an administrator can make a bucket public.")
			return
		}
		if in.Versioning != "" || in.QuotaBytes != 0 {
			writeError(w, http.StatusForbidden, "access_denied", "Only an administrator can choose the versioning and quota of a bucket.")
			return
		}
		limit, err := h.intSetting(r, settingUserBucketLimit, defaultUserBucketLimit)
		if err != nil {
			h.storageError(w, r, err)
			return
		}
		owned, err := h.opts.Store.BucketsOwnedBy(r.Context(), sess.AccessKey)
		if err != nil {
			h.storageError(w, r, err)
			return
		}
		if limit > 0 && int64(len(owned)) >= limit {
			writeError(w, http.StatusForbidden, "bucket_limit_reached",
				"Your account owns "+strconv.Itoa(len(owned))+" buckets, the most a user may create. Ask an administrator.")
			return
		}
		bucket.OwnerKey = sess.AccessKey
		// A user's bucket starts with the configured quota; an admin may change it.
		if bucket.QuotaBytes, err = h.intSetting(r, settingUserBucketQuota, defaultUserBucketQuota); err != nil {
			h.storageError(w, r, err)
			return
		}
	}
	if in.QuotaBytes < 0 {
		writeError(w, http.StatusBadRequest, "invalid_quota", "The quota must be zero (no limit) or a positive number of bytes.")
		return
	}
	if in.Policy != nil {
		if err := in.Policy.Validate(); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_policy", err.Error())
			return
		}
		if in.Policy.Mode != "private" {
			bucket.Policy = in.Policy.String()
		}
	}
	if err := h.opts.Store.CreateBucketWith(r.Context(), bucket); err != nil {
		h.storageError(w, r, err)
		return
	}
	h.opts.Log.Info("bucket created from the console", "bucket", in.Name, "by", sess.User)
	if bucket.Policy != "" {
		h.opts.Log.Warn("bucket opened to anonymous access from the console", "bucket", in.Name, "mode", in.Policy.Mode)
	}
	b, _ := h.opts.Store.GetBucket(r.Context(), in.Name)
	writeJSON(w, http.StatusCreated, h.bucketJSON(r, b, storage.Usage{}))
}

func (h *Handler) getBucket(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("bucket")
	b, err := h.opts.Store.GetBucket(r.Context(), name)
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	usage, err := h.opts.Store.BucketUsage(r.Context())
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.bucketJSON(r, b, usage[name]))
}

// deleteBucket removes a bucket; with ?force=true it first deletes every
// object in it, older versions and delete markers included.
func (h *Handler) deleteBucket(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("bucket")
	force := r.URL.Query().Get("force") == "true"
	if _, user := userGrants(r); user {
		// Users delete only buckets they created, and only empty ones: what is
		// in them goes through the trash first, so nothing is lost by a slip.
		b, err := h.opts.Store.GetBucket(r.Context(), name)
		if err != nil || b.OwnerKey != sessionOf(r).AccessKey {
			denyUser(w)
			return
		}
		if force {
			writeError(w, http.StatusForbidden, "access_denied",
				"Empty the bucket (and its trash) first: only administrators delete a bucket with its content.")
			return
		}
	}
	if force {
		n, err := h.opts.Store.PurgePrefix(r.Context(), name, "")
		if err != nil {
			h.storageError(w, r, err)
			return
		}
		server.Annotate(r.Context(), slog.Int("objects_deleted", n))
	}
	if err := h.opts.Store.DeleteBucket(r.Context(), name); err != nil {
		h.storageError(w, r, err)
		return
	}
	h.opts.Log.Info("bucket deleted from the console", "bucket", name)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) putTags(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Tags map[string]string `json:"tags"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Tags) > 50 {
		writeError(w, http.StatusBadRequest, "too_many_tags", "A bucket can have at most 50 tags.")
		return
	}
	for k, v := range in.Tags {
		if k == "" || len(k) > 128 || len(v) > 256 {
			writeError(w, http.StatusBadRequest, "invalid_tag", "Tag keys need 1-128 characters and values at most 256.")
			return
		}
	}
	if err := h.opts.Store.SetBucketTags(r.Context(), r.PathValue("bucket"), in.Tags); err != nil {
		h.storageError(w, r, err)
		return
	}
	h.getBucket(w, r)
}

func (h *Handler) putQuota(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bytes int64 `json:"bytes"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Bytes < 0 {
		writeError(w, http.StatusBadRequest, "invalid_quota", "The quota must be zero (no limit) or a positive number of bytes.")
		return
	}
	if err := h.opts.Store.SetBucketQuota(r.Context(), r.PathValue("bucket"), in.Bytes); err != nil {
		h.storageError(w, r, err)
		return
	}
	h.getBucket(w, r)
}

func (h *Handler) putPolicy(w http.ResponseWriter, r *http.Request) {
	var in auth.Policy
	if !readJSON(w, r, &in) {
		return
	}
	if err := in.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}
	name := r.PathValue("bucket")
	if err := h.opts.Store.SetBucketPolicy(r.Context(), name, in.String()); err != nil {
		h.storageError(w, r, err)
		return
	}
	if in.Mode != "private" {
		h.opts.Log.Warn("bucket opened to anonymous access from the console", "bucket", name, "mode", in.Mode)
	}
	h.getBucket(w, r)
}

// putVersioning turns versioning on ("Enabled") or pauses it ("Suspended").
// A versioned bucket can never go back to unversioned, as in S3.
func (h *Handler) putVersioning(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status string `json:"status"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name := r.PathValue("bucket")
	if err := h.opts.Store.SetBucketVersioning(r.Context(), name, in.Status); err != nil {
		h.storageError(w, r, err)
		return
	}
	h.opts.Log.Info("bucket versioning changed from the console", "bucket", name, "status", in.Status)
	h.getBucket(w, r)
}

// putCORS replaces the bucket's CORS rules; an empty list removes them.
func (h *Handler) putCORS(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Rules []cors.Rule `json:"rules"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Rules) > 0 {
		if err := cors.Validate(in.Rules); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_cors", strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
			return
		}
	}
	name := r.PathValue("bucket")
	if err := h.opts.Store.SetBucketCORS(r.Context(), name, cors.Encode(in.Rules)); err != nil {
		h.storageError(w, r, err)
		return
	}
	h.opts.Log.Info("bucket CORS rules changed from the console", "bucket", name, "rules", len(in.Rules))
	h.getBucket(w, r)
}
