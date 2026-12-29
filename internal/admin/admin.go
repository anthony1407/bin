// Package admin implements the console listener: the JSON admin API under
// /api/v1 used by the web panel, and the panel itself (Options.Panel).
//
// Every endpoint except health, the sign-in endpoints (root, LDAP, OpenID and
// its /oauth_callback) and the dropzone upload page (which authorizes with
// the link's token) needs a session cookie; requests
// that change state also need the session's CSRF token in X-CSRF-Token and,
// when the browser sends one, an Origin matching the host.
package admin

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"bin/internal/audit"
	"bin/internal/auth"
	"bin/internal/buildinfo"
	"bin/internal/logging"
	"bin/internal/server"
	"bin/internal/storage"
)

// Options configures the console handler.
type Options struct {
	Store   *storage.Store
	Keys    *auth.Keyring
	Audit   *audit.Recorder // records console changes and sign-ins; nil records nothing
	Region  string
	DataDir string
	// S3Addr is the S3 listen address, used to build share links when
	// PublicURL is empty; PublicURL is the S3 endpoint as clients see it.
	S3Addr    string
	PublicURL string
	// SessionTTL is how long a console login lasts (default 12h).
	SessionTTL time.Duration
	Log        *slog.Logger
	// LogRequests logs one line per request; health probes only at debug level.
	LogRequests bool
	// LogLevel and LogFormat are reported by /info, read-only: they come from
	// BIN_LOG_LEVEL and BIN_LOG_FORMAT at startup.
	LogLevel  string
	LogFormat string
	// TLSExpires tells when the certificate bin serves HTTPS with expires;
	// nil when it serves plain HTTP.
	TLSExpires func() time.Time
	// LogRing holds the latest log lines for GET /logs; nil serves none.
	LogRing *logging.Ring
	// RunReplication runs replication rules on their schedule and empties
	// trashes past their retention; without it they only run on demand (tests).
	RunReplication bool
	// Panel serves everything outside /api/ (the embedded web panel).
	Panel http.Handler
}

// Handler serves the console.
type Handler struct {
	opts    Options
	started time.Time
	limiter *loginLimiter

	scrubMu sync.Mutex
	scrub   scrubStatus

	imports    *importJobs
	oidcStates *oidcStates
	repl       *replicator
	zips       *zipTickets
	totp       *totpSetups

	dropzoneSlots *dropzoneSlots
	exports       *importJobs // export runs, one job per bucket (see export.go)
}

// NewHandler returns the console HTTP handler.
func NewHandler(opts Options) http.Handler {
	if opts.SessionTTL == 0 {
		opts.SessionTTL = 12 * time.Hour
	}
	h := &Handler{opts: opts, started: time.Now(), limiter: newLoginLimiter(), imports: newImportJobs(opts.Store, opts.Log),
		oidcStates: newOIDCStates(), repl: newReplicator(), zips: newZipTickets(), totp: newTOTPSetups(),
		dropzoneSlots: newDropzoneSlots(),
		exports:       newExportJobs(opts.Store, opts.Log)}
	// Jobs a previous run of bin left unfinished are recorded as interrupted
	// (one call covers imports and exports: they share the table).
	h.imports.interrupt()
	if opts.RunReplication {
		go h.runReplicationScheduler()
		go h.runTrashPurge()
	}

	mux := http.NewServeMux()
	public := func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, h.audited(pattern, fn)) }
	// private routes are for admins only (see access.go); user routes are
	// also open to user sessions with what n needs on the path's bucket.
	private := func(pattern string, fn http.HandlerFunc) {
		mux.Handle(pattern, h.requireSession(h.audited(pattern, adminOnly(fn))))
	}
	user := func(pattern string, n need, fn http.HandlerFunc) {
		mux.Handle(pattern, h.requireSession(h.audited(pattern, forUsers(n, fn))))
	}

	public("GET /api/v1/health", h.health)
	public("POST /api/v1/login", h.login)
	public("POST /api/v1/login/activate", h.activateConsole)
	public("GET /api/v1/login/providers", h.loginProviders)
	public("POST /api/v1/login/ldap", h.loginLDAP)
	public("GET /api/v1/login/openid", h.loginOpenID)
	public("GET "+oauthCallbackPath, h.oauthCallback)
	user("POST /api/v1/logout", needSession, h.logout)
	user("GET /api/v1/session", needSession, h.session)
	user("POST /api/v1/account/password", needSession, h.changeOwnPassword)
	user("POST /api/v1/account/totp/setup", needSession, h.setupTOTP)
	user("POST /api/v1/account/totp/enable", needSession, h.enableTOTP)
	user("POST /api/v1/account/totp/disable", needSession, h.disableTOTP)
	user("GET /api/v1/sessions", needSession, h.listSessions)          // users: their own
	user("DELETE /api/v1/sessions/{id}", needSession, h.deleteSession) // users: their own
	user("GET /api/v1/info", needSession, h.info)                      // users get the S3 endpoint only

	user("GET /api/v1/buckets", needSession, h.listBuckets)   // users: their buckets
	user("POST /api/v1/buckets", needSession, h.createBucket) // users: if allowed to
	user("GET /api/v1/buckets/{bucket}", needRead, h.getBucket)
	user("DELETE /api/v1/buckets/{bucket}", needSession, h.deleteBucket) // users: their own empty buckets
	private("PUT /api/v1/buckets/{bucket}/tags", h.putTags)
	private("PUT /api/v1/buckets/{bucket}/quota", h.putQuota)
	private("PUT /api/v1/buckets/{bucket}/policy", h.putPolicy)
	private("PUT /api/v1/buckets/{bucket}/versioning", h.putVersioning)
	private("PUT /api/v1/buckets/{bucket}/cors", h.putCORS)
	user("GET /api/v1/buckets/{bucket}/versions", needRead, h.listVersions)
	user("DELETE /api/v1/buckets/{bucket}/versions", needWrite, h.deleteVersion)
	user("POST /api/v1/buckets/{bucket}/versions/restore", needWrite, h.restoreVersion)

	user("GET /api/v1/buckets/{bucket}/objects", needRead, h.listObjects)
	user("GET /api/v1/buckets/{bucket}/breakdown", needRead, h.bucketBreakdown)
	user("DELETE /api/v1/buckets/{bucket}/objects", needWrite, h.deleteObjects)
	user("POST /api/v1/buckets/{bucket}/trash", needWrite, h.trashObjects)
	user("POST /api/v1/buckets/{bucket}/trash/restore", needWrite, h.restoreObjects)
	private("PUT /api/v1/buckets/{bucket}/trash/retention", h.putTrashRetention)
	user("POST /api/v1/buckets/{bucket}/copy", needRead, h.copyObjects) // checks the target, and the source for a move
	user("POST /api/v1/buckets/{bucket}/zip", needRead, h.createZip)
	user("GET /api/v1/zip/{id}", needSession, h.downloadZip) // the ticket belongs to its session's user
	user("GET /api/v1/buckets/{bucket}/object", needRead, h.statObject)
	user("GET /api/v1/buckets/{bucket}/download", needRead, h.download)
	user("PUT /api/v1/buckets/{bucket}/upload", needWrite, h.upload)
	user("POST /api/v1/buckets/{bucket}/objects/existing", needWrite, h.existingObjects)
	user("POST /api/v1/buckets/{bucket}/folders", needWrite, h.createFolder)
	user("POST /api/v1/buckets/{bucket}/folders/usage", needRead, h.folderUsage)
	user("POST /api/v1/buckets/{bucket}/share", needRead, h.share)
	user("GET /api/v1/buckets/{bucket}/shares", needRead, h.listShares)
	user("DELETE /api/v1/shares/{id}", needSession, h.revokeShare) // checks the link's bucket
	user("POST /api/v1/buckets/{bucket}/uploads", needWrite, h.createUpload)
	user("PUT /api/v1/buckets/{bucket}/uploads/{id}/parts/{n}", needWrite, h.uploadPart)
	user("POST /api/v1/buckets/{bucket}/uploads/{id}/complete", needWrite, h.completeUpload)
	user("DELETE /api/v1/buckets/{bucket}/uploads/{id}", needWrite, h.abortUpload)

	private("GET /api/v1/access-keys", h.listKeys)
	private("POST /api/v1/access-keys", h.createKey)
	private("PATCH /api/v1/access-keys/{key}", h.updateKey)
	private("DELETE /api/v1/access-keys/{key}", h.deleteKey)
	private("PUT /api/v1/access-keys/{key}/password", h.putKeyPassword)
	private("DELETE /api/v1/access-keys/{key}/password", h.deleteKeyPassword)
	private("DELETE /api/v1/access-keys/{key}/totp", h.deleteKeyTOTP)
	private("GET /api/v1/access-keys/{key}/activity", h.keyActivity)

	private("GET /api/v1/groups", h.listGroups)
	private("POST /api/v1/groups", h.createGroup)
	private("PATCH /api/v1/groups/{name}", h.updateGroup)
	private("DELETE /api/v1/groups/{name}", h.deleteGroup)

	private("GET /api/v1/audit", h.listAudit)
	private("GET /api/v1/logs", h.listLogs)

	private("GET /api/v1/settings", h.getSettings)
	private("PUT /api/v1/settings", h.putSettings)
	private("POST /api/v1/settings/revoke-share-links", h.revokeShareLinks)
	private("GET /api/v1/scrub", h.scrubStatus)
	private("POST /api/v1/scrub", h.startScrub)

	private("GET /api/v1/speedtest/ping", h.speedtestPing)
	private("GET /api/v1/speedtest/download", h.speedtestDownload)
	private("POST /api/v1/speedtest/upload", h.speedtestUpload)

	private("POST /api/v1/import/test", h.handleImportTest)
	private("POST /api/v1/import/start", h.handleImportStart)
	private("GET /api/v1/import/jobs", h.listImportJobs)
	private("DELETE /api/v1/import/jobs/{id}", h.cancelImportJob)
	private("GET /api/v1/import/sources", h.listImportSources)
	private("POST /api/v1/import/sources", h.createImportSource)
	private("PUT /api/v1/import/sources/{id}", h.updateImportSource)
	private("DELETE /api/v1/import/sources/{id}", h.deleteImportSource)
	private("POST /api/v1/import/sources/{id}/run", h.runImportSource)

	private("POST /api/v1/export/test", h.testExport)
	private("GET /api/v1/export/targets", h.listExportTargets)
	private("POST /api/v1/export/targets", h.createExportTarget)
	private("PUT /api/v1/export/targets/{id}", h.updateExportTarget)
	private("DELETE /api/v1/export/targets/{id}", h.deleteExportTarget)
	private("POST /api/v1/export/targets/{id}/run", h.runExportTarget)
	private("GET /api/v1/export/jobs", h.listExportJobs)
	private("DELETE /api/v1/export/jobs/{id}", h.cancelExportJob)

	private("GET /api/v1/identity/openid", h.getOpenID)
	private("PUT /api/v1/identity/openid", h.putOpenID)
	private("POST /api/v1/identity/openid/test", h.testOpenID)
	private("GET /api/v1/identity/ldap", h.getLDAP)
	private("PUT /api/v1/identity/ldap", h.putLDAP)
	private("POST /api/v1/identity/ldap/test", h.testLDAP)

	private("GET /api/v1/replication/rules", h.listReplicationRules)
	private("POST /api/v1/replication/rules", h.createReplicationRule)
	private("PUT /api/v1/replication/rules/{id}", h.updateReplicationRule)
	private("DELETE /api/v1/replication/rules/{id}", h.deleteReplicationRule)
	private("POST /api/v1/replication/rules/{id}/run", h.runReplicationNow)

	private("GET /api/v1/dropzones", h.listDropzones)
	private("POST /api/v1/dropzones", h.createDropzone)
	private("DELETE /api/v1/dropzones/{id}", h.deleteDropzone)
	private("GET /api/v1/dropzones/{id}/uploads", h.listDropzoneUploads)
	// The upload page: no session, the dropzone token authorizes.
	public("GET /api/v1/public/dropzone", h.publicDropzone)
	public("PUT /api/v1/public/dropzone/files", h.publicDropzoneUpload)

	public("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "Unknown API endpoint.")
	})
	if opts.Panel != nil {
		mux.Handle("/", opts.Panel)
	} else {
		public("/", http.NotFound)
	}

	var next http.Handler = mux
	next = server.Recover(opts.Log, func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error.")
	}, next)
	next = server.AccessLog(opts.Log, server.LogOptions{
		Requests: opts.LogRequests,
		Quiet:    quietRequest,
	}, next)
	return server.WithRequestID("X-Request-Id", next)
}

// polledPaths are read by the console on a timer (the Logs page every two
// seconds, progress views every second or few). Their request lines go to the
// debug level, like health probes, so they do not bury real activity.
var polledPaths = map[string]bool{
	"/api/v1/health":            true,
	"/api/v1/logs":              true,
	"/api/v1/import/jobs":       true,
	"/api/v1/scrub":             true,
	"/api/v1/dropzones":         true,
	"/api/v1/replication/rules": true,
}

func quietRequest(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && polledPaths[r.URL.Path]
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": buildinfo.Version, "commit": buildinfo.Commit})
}

// --- JSON helpers -------------------------------------------------------------

type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	if sw, ok := w.(*statusWriter); ok {
		sw.errCode = code // for the audit log
	}
	writeJSON(w, status, apiError{Error: code, Message: message})
}

// maxJSONBody bounds JSON request bodies.
const maxJSONBody = 1 << 20

// readJSON decodes a JSON body into v, rejecting unknown fields.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid JSON body: "+err.Error())
		return false
	}
	return true
}

// storageError writes the response for a storage error and logs unexpected ones.
func (h *Handler) storageError(w http.ResponseWriter, r *http.Request, err error) {
	for _, m := range []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{storage.ErrNoSuchBucket, 404, "no_such_bucket", "The bucket does not exist."},
		{storage.ErrBucketExists, 409, "bucket_exists", "A bucket with this name already exists."},
		{storage.ErrInvalidBucketName, 400, "invalid_bucket_name", "Bucket names use 3-63 lowercase letters, digits, dots and hyphens, and start and end with a letter or digit."},
		{storage.ErrBucketNotEmpty, 409, "bucket_not_empty", "The bucket is not empty."},
		{storage.ErrNoSuchKey, 404, "no_such_key", "The object does not exist."},
		{storage.ErrNoSuchVersion, 404, "no_such_version", "The version does not exist."},
		{storage.ErrInvalidVersion, 400, "invalid_version", "The version ID is not valid."},
		{storage.ErrDeleteMarker, 409, "delete_marker", "That version is a delete marker: it has no content."},
		{storage.ErrInvalidVersioning, 400, "invalid_versioning", "Versioning can be Enabled or Suspended."},
		{storage.ErrKeyTooLong, 400, "key_too_long", "Object keys are limited to 1024 bytes."},
		{storage.ErrInvalidKey, 400, "invalid_key", "Object keys must be valid UTF-8."},
		{storage.ErrQuotaExceeded, 400, "quota_exceeded", "The bucket quota would be exceeded. Unfinished uploads count too, until they are completed or cancelled."},
		{storage.ErrDiskFull, 507, "disk_full", "The server does not have enough free disk space."},
		{storage.ErrNoSuchUpload, 404, "no_such_upload", "The upload does not exist."},
		{storage.ErrInvalidPart, 400, "invalid_part", "A listed part is missing or does not match."},
		{storage.ErrInvalidPartOrder, 400, "invalid_part_order", "Parts must be listed in ascending order."},
		{storage.ErrEntityTooSmall, 400, "part_too_small", "Every part but the last must be at least 5 MiB."},
		{storage.ErrIncompleteBody, 400, "incomplete_body", "The upload ended before all the announced bytes arrived."},
		{storage.ErrNoSuchAccessKey, 404, "no_such_access_key", "The access key does not exist."},
		{storage.ErrAccessKeyExists, 409, "access_key_exists", "The access key already exists."},
		{storage.ErrNoSuchGroup, 404, "no_such_group", "The group does not exist."},
		{storage.ErrGroupExists, 409, "group_exists", "A group with this name already exists."},
		{storage.ErrNoSuchDropzone, 404, "no_such_dropzone", "The upload link does not exist."},
		{storage.ErrNoSuchShareLink, 404, "no_such_share_link", "The share link does not exist."},
		{storage.ErrNoSuchReplicationRule, 404, "no_such_replication_rule", "The replication rule does not exist."},
		{storage.ErrNoSuchImportSource, 404, "no_such_import", "The saved import does not exist."},
		{storage.ErrNoSuchExportTarget, 404, "no_such_export", "The saved export does not exist."},
	} {
		if errors.Is(err, m.err) {
			writeError(w, m.status, m.code, m.message)
			return
		}
	}
	h.opts.Log.Error("console request failed", "id", server.RequestID(r.Context()), "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "Internal server error.")
}

// sameOrigin reports whether a browser-sent Origin header (if any) matches
// the host the request was sent to.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // not a browser cross-origin request
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}
