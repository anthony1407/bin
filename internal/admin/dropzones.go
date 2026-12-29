package admin

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"bin/internal/storage"
)

// Dropzones are public upload links: people without an account can upload
// files into one bucket prefix until the link expires. The token travels in
// the X-Dropzone-Token header, never in a URL the server logs; the page link
// carries it after "#", which browsers do not send.

const (
	dropzoneTokenHeader = "X-Dropzone-Token"
	maxDropzoneExpiry   = 30 * 24 * time.Hour
	maxDropzoneNote     = 500
	maxDropzonePrefix   = 512
	maxDropzoneName     = 255
	// maxNameAttempts bounds the "name (n).ext" variants tried when a file
	// with the uploaded name already exists; uploads never overwrite.
	maxNameAttempts = 100
	// A link accepts defaultDropzoneFiles files unless created with another
	// limit, up to maxDropzoneFiles: whoever holds it cannot fill the disk.
	defaultDropzoneFiles = 100
	maxDropzoneFiles     = 10000
)

type dropzoneJSON struct {
	ID        string    `json:"id"`
	Bucket    string    `json:"bucket"`
	Prefix    string    `json:"prefix"`
	Note      string    `json:"note"`
	MaxBytes  int64     `json:"maxBytes"`
	MaxFiles  int       `json:"maxFiles"` // 0: no limit
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Expired   bool      `json:"expired"`
	URL       string    `json:"url,omitempty"`
	// What was uploaded through the link.
	Uploads       int        `json:"uploads"`
	UploadedBytes int64      `json:"uploadedBytes"`
	LastUploadAt  *time.Time `json:"lastUploadAt,omitempty"`
}

func (h *Handler) toDropzoneJSON(r *http.Request, d storage.Dropzone) dropzoneJSON {
	j := dropzoneJSON{
		ID: d.ID, Bucket: d.Bucket, Prefix: d.Prefix, Note: d.Note, MaxBytes: d.MaxBytes, MaxFiles: d.MaxFiles,
		CreatedAt: d.Created, ExpiresAt: d.Expires, Expired: !d.Expires.After(time.Now()),
		Uploads: d.Uploads, UploadedBytes: d.UploadedBytes, LastUploadAt: optionalTime(d.LastUpload),
	}
	if token, err := h.opts.Keys.Box.Decrypt(d.TokenEnc); err == nil {
		j.URL = consoleBaseURL(r) + "/upload#" + token
	}
	return j
}

// consoleBaseURL is the console as the browser reached it.
func consoleBaseURL(r *http.Request) string {
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (h *Handler) listDropzones(w http.ResponseWriter, r *http.Request) {
	list, err := h.opts.Store.ListDropzones(r.Context())
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	out := make([]dropzoneJSON, 0, len(list))
	for _, d := range list {
		out = append(out, h.toDropzoneJSON(r, d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"dropzones": out})
}

func (h *Handler) createDropzone(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bucket    string `json:"bucket"`
		Prefix    string `json:"prefix"`
		Note      string `json:"note"`
		ExpiresIn int64  `json:"expiresIn"` // seconds
		MaxBytes  int64  `json:"maxBytes"`  // per file
		MaxFiles  int    `json:"maxFiles"`  // files the link accepts; 0: the default
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.MaxFiles == 0 {
		in.MaxFiles = defaultDropzoneFiles
	}
	setAuditBucket(r, in.Bucket)
	prefix := strings.TrimLeft(strings.TrimSpace(in.Prefix), "/")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	expires := time.Duration(in.ExpiresIn) * time.Second
	switch {
	case len(prefix) > maxDropzonePrefix || !utf8.ValidString(prefix):
		writeError(w, http.StatusBadRequest, "invalid_prefix", "The folder must be valid text of at most 512 bytes.")
		return
	case utf8.RuneCountInString(in.Note) > maxDropzoneNote:
		writeError(w, http.StatusBadRequest, "invalid_note", "The note is limited to 500 characters.")
		return
	case expires < time.Minute || expires > maxDropzoneExpiry:
		writeError(w, http.StatusBadRequest, "invalid_expiry", "expiresIn must be between 1 minute and 30 days.")
		return
	case in.MaxBytes < 1 || in.MaxBytes > maxSingleUpload:
		writeError(w, http.StatusBadRequest, "invalid_max_bytes", "maxBytes must be between 1 byte and 5 GiB.")
		return
	case in.MaxFiles < 1 || in.MaxFiles > maxDropzoneFiles:
		writeError(w, http.StatusBadRequest, "invalid_max_files", "maxFiles must be between 1 and 10000.")
		return
	}

	token := randomToken()
	d := storage.Dropzone{
		ID:        "dz_" + randomToken()[:12],
		TokenHash: hashToken(token),
		TokenEnc:  h.opts.Keys.Box.Encrypt(token),
		Bucket:    in.Bucket,
		Prefix:    prefix,
		Note:      strings.TrimSpace(in.Note),
		MaxBytes:  in.MaxBytes,
		MaxFiles:  in.MaxFiles,
		Expires:   time.Now().Add(expires),
	}
	setAuditResource(r, d.ID)
	if err := h.opts.Store.CreateDropzone(r.Context(), d); err != nil {
		h.storageError(w, r, err)
		return
	}
	d.Created = time.Now()
	h.opts.Log.Info("dropzone created", "id", d.ID, "bucket", d.Bucket, "prefix", d.Prefix, "expires_in", expires.String())
	writeJSON(w, http.StatusCreated, h.toDropzoneJSON(r, d))
}

type dropzoneUploadJSON struct {
	Key        string    `json:"key"`  // full object key
	Name       string    `json:"name"` // the key without the dropzone's prefix
	Size       int64     `json:"size"`
	UploadedAt time.Time `json:"uploadedAt"`
	Remote     string    `json:"remote,omitempty"`    // uploader IP
	UserAgent  string    `json:"userAgent,omitempty"` // uploader browser, as sent
}

// maxUserAgent bounds the stored User-Agent; real ones are a few hundred bytes.
const maxUserAgent = 512

// truncate cuts s to at most n bytes without splitting a UTF-8 character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// maxDropzoneUploadsListed bounds GET /dropzones/{id}/uploads.
const maxDropzoneUploadsListed = 500

// listDropzoneUploads returns what was uploaded through a dropzone, newest first.
func (h *Handler) listDropzoneUploads(w http.ResponseWriter, r *http.Request) {
	list, err := h.opts.Store.DropzoneUploads(r.Context(), r.PathValue("id"), maxDropzoneUploadsListed)
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	var prefix string
	if all, err := h.opts.Store.ListDropzones(r.Context()); err == nil {
		for _, d := range all {
			if d.ID == r.PathValue("id") {
				prefix = d.Prefix
			}
		}
	}
	out := make([]dropzoneUploadJSON, 0, len(list))
	for _, u := range list {
		out = append(out, dropzoneUploadJSON{
			Key: u.Key, Name: strings.TrimPrefix(u.Key, prefix), Size: u.Size, UploadedAt: u.Uploaded,
			Remote: u.Remote, UserAgent: u.UserAgent,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"uploads": out})
}

func (h *Handler) deleteDropzone(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	setAuditResource(r, id)
	if err := h.opts.Store.DeleteDropzone(r.Context(), id); err != nil {
		h.storageError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- public side -----------------------------------------------------------------------

// liveDropzone resolves the request's token, answering 404 when it is missing,
// unknown or expired; the three are not told apart.
func (h *Handler) liveDropzone(w http.ResponseWriter, r *http.Request) (storage.Dropzone, bool) {
	token := r.Header.Get(dropzoneTokenHeader)
	if token != "" {
		d, err := h.opts.Store.DropzoneByToken(r.Context(), hashToken(token))
		if err == nil {
			setAuditActor(r, "dropzone:"+d.ID)
			setAuditBucket(r, d.Bucket)
			return d, true
		}
		if !errors.Is(err, storage.ErrNoSuchDropzone) {
			h.storageError(w, r, err)
			return storage.Dropzone{}, false
		}
	}
	writeError(w, http.StatusNotFound, "no_such_dropzone", "This upload link is invalid or has expired.")
	return storage.Dropzone{}, false
}

// publicDropzone tells the upload page what the link allows. The bucket and
// folder stay private.
func (h *Handler) publicDropzone(w http.ResponseWriter, r *http.Request) {
	d, ok := h.liveDropzone(w, r)
	if !ok {
		return
	}
	out := map[string]any{"note": d.Note, "maxBytes": d.MaxBytes, "expiresAt": d.Expires}
	if d.MaxFiles > 0 {
		n, err := h.opts.Store.DropzoneUploadCount(r.Context(), d.ID)
		if err != nil {
			h.storageError(w, r, err)
			return
		}
		out["filesLeft"] = max(d.MaxFiles-n, 0)
	}
	writeJSON(w, http.StatusOK, out)
}

// cleanFileName keeps the last path element of an uploaded name, without
// control characters, or returns "" if nothing usable is left.
func cleanFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || name == "/" || !utf8.ValidString(name) || len(name) > maxDropzoneName {
		return ""
	}
	return name
}

// numberedName turns "report.pdf" into "report (2).pdf".
func numberedName(name string, n int) string {
	if n == 0 {
		return name
	}
	ext := path.Ext(name)
	if ext == name {
		ext = "" // ".env" has no extension to keep apart
	}
	return strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(n) + ")" + ext
}

// dropzoneSlots counts the uploads running through each dropzone, so those
// running at the same moment cannot exceed the link's file limit together: an
// upload takes a place before it stores anything. In memory is enough, since a
// data directory has one server and an upload does not outlive it.
type dropzoneSlots struct {
	mu sync.Mutex
	m  map[string]*dropzoneUse
}

// dropzoneUse is kept only while uploads run.
type dropzoneUse struct {
	stored  int // files received: read from the store by the first, then counted
	running int
}

func newDropzoneSlots() *dropzoneSlots { return &dropzoneSlots{m: map[string]*dropzoneUse{}} }

// take reserves a place for one file, or returns ok false when limit are
// stored or on their way. recorded reads how many the store has; it is asked
// only when nothing runs, so a file just recorded is never counted twice.
// The caller must call done once, saying whether the file was stored and only
// after recording it.
func (s *dropzoneSlots) take(id string, limit int, recorded func() (int, error)) (done func(stored bool), ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.m[id]
	if u == nil {
		n, err := recorded()
		if err != nil {
			return nil, false, err
		}
		u = &dropzoneUse{stored: n}
	}
	if u.stored+u.running >= limit {
		return nil, false, nil
	}
	u.running++
	s.m[id] = u
	return func(stored bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		u.running--
		if stored {
			u.stored++
		}
		if u.running == 0 {
			delete(s.m, id)
		}
	}, true, nil
}

// publicDropzoneUpload stores the body as one file under the dropzone prefix.
// Existing files are never replaced: a taken name gets a number appended.
func (h *Handler) publicDropzoneUpload(w http.ResponseWriter, r *http.Request) {
	d, ok := h.liveDropzone(w, r)
	if !ok {
		return
	}
	name := cleanFileName(r.URL.Query().Get("name"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "The file needs a name of at most 255 bytes.")
		return
	}
	if r.ContentLength < 0 {
		writeError(w, http.StatusLengthRequired, "length_required", "Content-Length is required.")
		return
	}
	if r.ContentLength > d.MaxBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The file is larger than this link allows.")
		return
	}
	stored := false
	if d.MaxFiles > 0 {
		done, ok, err := h.dropzoneSlots.take(d.ID, d.MaxFiles, func() (int, error) {
			return h.opts.Store.DropzoneUploadCount(r.Context(), d.ID)
		})
		if err != nil {
			h.storageError(w, r, err)
			return
		}
		if !ok {
			writeError(w, http.StatusForbidden, "file_limit_reached",
				"This upload link has received all the files it accepts, counting those being uploaded now.")
			return
		}
		defer func() { done(stored) }()
	}

	key := ""
	for n := 0; n < maxNameAttempts; n++ {
		candidate := d.Prefix + numberedName(name, n)
		if _, err := h.opts.Store.StatObject(r.Context(), d.Bucket, candidate); errors.Is(err, storage.ErrNoSuchKey) {
			key = candidate
			break
		} else if err != nil {
			h.storageError(w, r, err)
			return
		}
	}
	if key == "" {
		writeError(w, http.StatusConflict, "name_taken", "Too many files with this name were uploaded; rename the file.")
		return
	}
	setAuditResource(r, key)

	info, err := h.opts.Store.PutObject(r.Context(), d.Bucket, key, r.Body, r.ContentLength,
		storage.PutOptions{ContentType: contentType(r, key), IfNoneMatch: "*"})
	setAuditSize(r, info.Size)
	switch {
	case errors.Is(err, storage.ErrPrecondition):
		writeError(w, http.StatusConflict, "name_taken", "A file with this name was uploaded at the same moment; try again.")
		return
	case err != nil:
		h.storageError(w, r, err)
		return
	}
	stored = true
	h.recordDropzoneUpload(r, d.ID, key, info.Size)
	h.opts.Log.Info("dropzone upload", "id", d.ID, "bucket", d.Bucket, "key", key, "size", info.Size)
	writeJSON(w, http.StatusCreated, map[string]string{"name": strings.TrimPrefix(key, d.Prefix)})
}

// recordDropzoneUpload remembers a stored file. The record also counts
// towards the link's limit, so it is written even if the uploader has already
// hung up. If it fails the file stays, missing from the console's list.
func (h *Handler) recordDropzoneUpload(r *http.Request, id, key string, size int64) {
	if err := h.opts.Store.RecordDropzoneUpload(context.WithoutCancel(r.Context()), id, storage.DropzoneUpload{
		Key: key, Size: size, Remote: clientIP(r), UserAgent: truncate(r.UserAgent(), maxUserAgent),
	}); err != nil {
		h.opts.Log.Warn("dropzone: upload not recorded", "id", id, "key", key, "err", err)
	}
}
