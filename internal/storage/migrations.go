package storage

import (
	"context"
	"database/sql"
	"fmt"
)

// migrations are applied in order, each in its own transaction. Never edit a
// migration that has shipped; append a new one instead.
var migrations = []string{
	// 1: buckets.
	`CREATE TABLE buckets (
		id          INTEGER PRIMARY KEY,
		name        TEXT    NOT NULL UNIQUE,
		created_at  INTEGER NOT NULL,              -- unix nanoseconds
		versioning  TEXT    NOT NULL DEFAULT '',   -- '', 'Enabled', 'Suspended' (v1.1)
		object_lock INTEGER NOT NULL DEFAULT 0,    -- reserved for v1.1
		quota_bytes INTEGER NOT NULL DEFAULT 0,    -- 0 = unlimited
		policy      TEXT    NOT NULL DEFAULT ''    -- bucket policy JSON; '' = private
	);
	CREATE TABLE bucket_tags (
		bucket_id INTEGER NOT NULL REFERENCES buckets(id) ON DELETE CASCADE,
		key       TEXT    NOT NULL,
		value     TEXT    NOT NULL,
		PRIMARY KEY (bucket_id, key)
	) WITHOUT ROWID;`,

	// 2: objects, versioning-ready. Unversioned buckets only ever hold
	// version_id 'null'; with versioning (v1.1) older versions keep
	// is_latest = 0 and deletes become delete markers.
	`CREATE TABLE objects (
		id            INTEGER PRIMARY KEY,
		bucket_id     INTEGER NOT NULL REFERENCES buckets(id),
		key           TEXT    NOT NULL,
		version_id    TEXT    NOT NULL DEFAULT 'null',
		is_latest     INTEGER NOT NULL DEFAULT 1,
		delete_marker INTEGER NOT NULL DEFAULT 0,
		blob          TEXT,                         -- NULL for delete markers
		size          INTEGER NOT NULL DEFAULT 0,
		etag          TEXT    NOT NULL DEFAULT '',  -- unquoted
		sha256        BLOB,                         -- integrity hash of the blob
		content_type  TEXT    NOT NULL DEFAULT '',
		headers       TEXT    NOT NULL DEFAULT '{}', -- Cache-Control, Content-Disposition, ...
		user_meta     TEXT    NOT NULL DEFAULT '{}', -- x-amz-meta-* without the prefix
		checksums     TEXT    NOT NULL DEFAULT '{}', -- algorithm -> base64
		checksum_type TEXT    NOT NULL DEFAULT '',
		parts         TEXT    NOT NULL DEFAULT '',   -- multipart layout (JSON), '' for single PUTs
		modified_at   INTEGER NOT NULL,
		UNIQUE (bucket_id, key, version_id)
	);
	CREATE UNIQUE INDEX objects_latest ON objects (bucket_id, key) WHERE is_latest = 1;
	CREATE INDEX objects_blob ON objects (blob);
	-- Blobs no longer referenced, queued in the same transaction that
	-- dropped them and deleted from disk after commit.
	CREATE TABLE gc_blobs (
		blob      TEXT    PRIMARY KEY,
		queued_at INTEGER NOT NULL
	) WITHOUT ROWID;`,

	// 3: multipart uploads. A completed multipart object keeps its parts as
	// separate blobs (no concatenation), each with its own SHA-256; objects
	// stored by a single PUT keep using objects.blob. The never-used JSON
	// "parts" column is replaced by the object_parts table.
	`ALTER TABLE objects DROP COLUMN parts;
	ALTER TABLE objects ADD COLUMN parts_count INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE object_parts (
		object_id    INTEGER NOT NULL REFERENCES objects(id) ON DELETE CASCADE,
		part_number  INTEGER NOT NULL,
		blob         TEXT    NOT NULL,
		start_offset INTEGER NOT NULL,             -- position of the part in the object
		size         INTEGER NOT NULL,
		etag         TEXT    NOT NULL,
		sha256       BLOB    NOT NULL,
		checksum     TEXT    NOT NULL DEFAULT '',  -- the upload's algorithm, base64
		PRIMARY KEY (object_id, part_number)
	) WITHOUT ROWID;
	CREATE INDEX object_parts_blob ON object_parts (blob);
	CREATE TABLE uploads (
		id                 TEXT    PRIMARY KEY,
		bucket_id          INTEGER NOT NULL REFERENCES buckets(id),
		key                TEXT    NOT NULL,
		created_at         INTEGER NOT NULL,
		content_type       TEXT    NOT NULL DEFAULT '',
		headers            TEXT    NOT NULL DEFAULT '{}',
		user_meta          TEXT    NOT NULL DEFAULT '{}',
		checksum_algorithm TEXT    NOT NULL DEFAULT '',
		checksum_type      TEXT    NOT NULL DEFAULT ''  -- FULL_OBJECT or COMPOSITE
	) WITHOUT ROWID;
	CREATE INDEX uploads_key ON uploads (bucket_id, key, created_at);
	CREATE TABLE upload_parts (
		upload_id   TEXT    NOT NULL REFERENCES uploads(id) ON DELETE CASCADE,
		part_number INTEGER NOT NULL,
		blob        TEXT    NOT NULL,
		size        INTEGER NOT NULL,
		etag        TEXT    NOT NULL,
		sha256      BLOB    NOT NULL,
		checksum    TEXT    NOT NULL DEFAULT '',
		modified_at INTEGER NOT NULL,
		PRIMARY KEY (upload_id, part_number)
	) WITHOUT ROWID;
	CREATE INDEX upload_parts_blob ON upload_parts (blob);`,

	// 4: administration. Access key secrets are stored encrypted with the
	// master key; sessions are stored by the hash of their token, never the
	// token itself.
	`CREATE TABLE access_keys (
		access_key   TEXT    PRIMARY KEY,
		secret_enc   TEXT    NOT NULL,
		name         TEXT    NOT NULL DEFAULT '',
		enabled      INTEGER NOT NULL DEFAULT 1,
		internal     INTEGER NOT NULL DEFAULT 0,  -- managed by bin itself, hidden from listings
		created_at   INTEGER NOT NULL,
		expires_at   INTEGER NOT NULL DEFAULT 0,  -- 0 = never
		last_used_at INTEGER NOT NULL DEFAULT 0,
		scope        TEXT    NOT NULL DEFAULT ''  -- JSON, interpreted by package auth; '' = full access
	) WITHOUT ROWID;
	CREATE TABLE sessions (
		token_hash TEXT    PRIMARY KEY,
		csrf       TEXT    NOT NULL,
		user       TEXT    NOT NULL,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	) WITHOUT ROWID;
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	) WITHOUT ROWID;`,

	// 5: groups and the audit log. A key that belongs to a group gets its
	// access from its enabled groups instead of its own scope.
	`CREATE TABLE groups (
		name        TEXT    PRIMARY KEY,
		description TEXT    NOT NULL DEFAULT '',
		enabled     INTEGER NOT NULL DEFAULT 1,
		created_at  INTEGER NOT NULL,
		scope       TEXT    NOT NULL DEFAULT ''  -- JSON, interpreted by package auth; '' = full access
	) WITHOUT ROWID;
	CREATE TABLE group_members (
		group_name TEXT NOT NULL REFERENCES groups(name) ON DELETE CASCADE,
		access_key TEXT NOT NULL REFERENCES access_keys(access_key) ON DELETE CASCADE,
		PRIMARY KEY (group_name, access_key)
	) WITHOUT ROWID;
	CREATE INDEX group_members_key ON group_members (access_key);
	CREATE TABLE audit_log (
		id         INTEGER PRIMARY KEY,
		at         INTEGER NOT NULL,              -- unix nanoseconds
		source     TEXT    NOT NULL,              -- 'console' or 's3'
		actor      TEXT    NOT NULL,              -- access key or console user; '(anonymous)'
		action     TEXT    NOT NULL,              -- e.g. PutObject, CreateAccessKey, Login
		bucket     TEXT    NOT NULL DEFAULT '',
		resource   TEXT    NOT NULL DEFAULT '',   -- object key, access key, group, ...
		status     INTEGER NOT NULL,              -- HTTP status of the response
		error      TEXT    NOT NULL DEFAULT '',   -- error code, '' on success
		remote     TEXT    NOT NULL DEFAULT '',   -- client IP
		request_id TEXT    NOT NULL DEFAULT ''
	);
	CREATE INDEX audit_log_at ON audit_log (at);`,

	// 6: dropzones, public upload links into one bucket prefix. They are found
	// by the hash of their token; the token itself is kept encrypted so the
	// console can show the link again.
	`CREATE TABLE dropzones (
		id         TEXT    PRIMARY KEY,
		token_hash TEXT    NOT NULL UNIQUE,
		token_enc  TEXT    NOT NULL,
		bucket     TEXT    NOT NULL,
		prefix     TEXT    NOT NULL DEFAULT '',
		note       TEXT    NOT NULL DEFAULT '',
		max_bytes  INTEGER NOT NULL,             -- per file
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	) WITHOUT ROWID;`,

	// 7: per-bucket usage counters, kept by triggers in the same transaction
	// as every object row change, so quota checks and usage reports read one
	// row instead of summing the bucket. used_bytes counts every version, as
	// quotas do; used_objects counts rows that are not delete markers.
	`ALTER TABLE buckets ADD COLUMN used_objects INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE buckets ADD COLUMN used_bytes INTEGER NOT NULL DEFAULT 0;
	UPDATE buckets SET
		used_objects = (SELECT count(*) FROM objects WHERE bucket_id = buckets.id AND delete_marker = 0),
		used_bytes = (SELECT coalesce(sum(size), 0) FROM objects WHERE bucket_id = buckets.id);
	CREATE TRIGGER objects_usage_insert AFTER INSERT ON objects BEGIN
		UPDATE buckets SET used_objects = used_objects + (NEW.delete_marker = 0), used_bytes = used_bytes + NEW.size
		WHERE id = NEW.bucket_id;
	END;
	CREATE TRIGGER objects_usage_delete AFTER DELETE ON objects BEGIN
		UPDATE buckets SET used_objects = used_objects - (OLD.delete_marker = 0), used_bytes = used_bytes - OLD.size
		WHERE id = OLD.bucket_id;
	END;
	CREATE TRIGGER objects_usage_update AFTER UPDATE OF bucket_id, size, delete_marker ON objects BEGIN
		UPDATE buckets SET used_objects = used_objects - (OLD.delete_marker = 0), used_bytes = used_bytes - OLD.size
		WHERE id = OLD.bucket_id;
		UPDATE buckets SET used_objects = used_objects + (NEW.delete_marker = 0), used_bytes = used_bytes + NEW.size
		WHERE id = NEW.bucket_id;
	END;`,

	// 8: what was uploaded through each dropzone, for the console. Rows go
	// with their dropzone; the objects themselves stay in the bucket.
	`CREATE TABLE dropzone_uploads (
		id          INTEGER PRIMARY KEY,
		dropzone_id TEXT    NOT NULL REFERENCES dropzones(id) ON DELETE CASCADE,
		key         TEXT    NOT NULL,              -- full object key, prefix included
		size        INTEGER NOT NULL,
		uploaded_at INTEGER NOT NULL,              -- unix nanoseconds
		remote      TEXT    NOT NULL DEFAULT '',   -- uploader IP
		user_agent  TEXT    NOT NULL DEFAULT ''    -- uploader browser, as sent
	);
	CREATE INDEX dropzone_uploads_dropzone ON dropzone_uploads (dropzone_id, uploaded_at);`,

	// 9: share links, recorded so the console can show which objects are
	// shared and until when, and revoke one link without the others. A link
	// is found by the hash of its signature; the URL itself is kept encrypted
	// so the console can show it again.
	`CREATE TABLE share_links (
		id             TEXT    PRIMARY KEY,
		bucket         TEXT    NOT NULL,
		key            TEXT    NOT NULL,
		signature_hash TEXT    NOT NULL UNIQUE,
		url_enc        TEXT    NOT NULL,
		download       INTEGER NOT NULL DEFAULT 0,  -- forces "save as"
		created_by     TEXT    NOT NULL DEFAULT '',
		created_at     INTEGER NOT NULL,
		expires_at     INTEGER NOT NULL,
		revoked_at     INTEGER NOT NULL DEFAULT 0   -- 0 = not revoked
	) WITHOUT ROWID;
	CREATE INDEX share_links_object ON share_links (bucket, key, expires_at);`,

	// 10: replication rules: a local bucket folder kept in step with one on
	// another S3 server, pushed (local -> remote) or pulled (remote -> local)
	// on a schedule. replication_state remembers, per object, the versions
	// last copied on each side, so unchanged objects are skipped even when
	// the two servers compute ETags differently, and mirrored deletes only
	// touch objects the rule itself copied.
	`CREATE TABLE replication_rules (
		id               TEXT    PRIMARY KEY,
		name             TEXT    NOT NULL,
		direction        TEXT    NOT NULL,             -- 'push' or 'pull'
		bucket           TEXT    NOT NULL,
		prefix           TEXT    NOT NULL DEFAULT '',
		endpoint         TEXT    NOT NULL,
		access_key       TEXT    NOT NULL,
		secret_enc       TEXT    NOT NULL,             -- encrypted with the master key
		region           TEXT    NOT NULL DEFAULT '',
		remote_bucket    TEXT    NOT NULL,
		remote_prefix    TEXT    NOT NULL DEFAULT '',
		interval_seconds INTEGER NOT NULL,
		mirror_deletes   INTEGER NOT NULL DEFAULT 0,
		enabled          INTEGER NOT NULL DEFAULT 1,
		created_at       INTEGER NOT NULL,
		last_run_at      INTEGER NOT NULL DEFAULT 0,   -- 0 = never
		last_status      TEXT    NOT NULL DEFAULT '',  -- '', 'ok' or 'error'
		last_error       TEXT    NOT NULL DEFAULT '',
		last_copied      INTEGER NOT NULL DEFAULT 0,
		last_deleted     INTEGER NOT NULL DEFAULT 0,
		last_failed      INTEGER NOT NULL DEFAULT 0,
		last_bytes       INTEGER NOT NULL DEFAULT 0,
		total_copied     INTEGER NOT NULL DEFAULT 0,
		total_bytes      INTEGER NOT NULL DEFAULT 0
	) WITHOUT ROWID;
	CREATE TABLE replication_state (
		rule_id     TEXT NOT NULL REFERENCES replication_rules(id) ON DELETE CASCADE,
		key         TEXT NOT NULL,                     -- relative to the rule's prefixes
		local_etag  TEXT NOT NULL,
		remote_etag TEXT NOT NULL,
		PRIMARY KEY (rule_id, key)
	) WITHOUT ROWID;`,

	// 11: CORS rules per bucket (JSON, interpreted by package cors). Version
	// listings scan a bucket's rows in key order, newest version first.
	`ALTER TABLE buckets ADD COLUMN cors TEXT NOT NULL DEFAULT '';  -- '' = no CORS configuration
	CREATE INDEX objects_versions ON objects (bucket_id, key, id);`,

	// 12: how many days deleted files stay in a bucket's trash (.trash/)
	// before they are removed for good.
	`ALTER TABLE buckets ADD COLUMN trash_days INTEGER NOT NULL DEFAULT 0;  -- 0 = kept until emptied`,

	// 13: saved imports: a remote S3 server and what to import from it, run
	// again on demand to bring what is new there.
	`CREATE TABLE import_sources (
		id          TEXT    PRIMARY KEY,
		name        TEXT    NOT NULL,
		endpoint    TEXT    NOT NULL,
		access_key  TEXT    NOT NULL,
		secret_enc  TEXT    NOT NULL,
		region      TEXT    NOT NULL DEFAULT '',
		buckets     TEXT    NOT NULL DEFAULT '[]',  -- JSON list of remote bucket names
		settings    INTEGER NOT NULL DEFAULT 1,     -- also copy bucket settings
		iam         INTEGER NOT NULL DEFAULT 0,     -- also recreate users and policies
		created_at  INTEGER NOT NULL,
		last_run_at INTEGER NOT NULL DEFAULT 0
	) WITHOUT ROWID;`,

	// 14: folder totals (count, size, last change of the current objects
	// under a prefix) read from this index alone, without visiting the rows.
	`CREATE INDEX objects_current_usage ON objects (bucket_id, key, size, modified_at)
		WHERE is_latest = 1 AND delete_marker = 0;`,

	// 15: how many files a dropzone link accepts, so a leaked link cannot
	// fill the disk. Links made before the limit existed keep none (0).
	`ALTER TABLE dropzones ADD COLUMN max_files INTEGER NOT NULL DEFAULT 0;`,

	// 16: console sign-in for users. A key with a password (argon2id, PHC
	// string) may sign in to the console, scoped to its buckets; its sessions
	// name it. Buckets remember who created them, and the key that created one
	// owns it (read-write access) until the key is deleted.
	`ALTER TABLE access_keys ADD COLUMN password_hash TEXT NOT NULL DEFAULT '';      -- '' = no console sign-in
	ALTER TABLE access_keys ADD COLUMN can_create_buckets INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE sessions ADD COLUMN access_key TEXT NOT NULL DEFAULT '';           -- '' = an admin session
	ALTER TABLE buckets ADD COLUMN created_by TEXT NOT NULL DEFAULT '';            -- for the record; '' = unknown
	ALTER TABLE buckets ADD COLUMN owner_key TEXT NOT NULL DEFAULT '';             -- '' = no owner key
	CREATE INDEX buckets_owner_key ON buckets (owner_key) WHERE owner_key != '';`,

	// 17: where each console session was opened from, so people can see and
	// end their sessions; and an optional second factor (TOTP) for users, its
	// secret encrypted with the master key. totp_last_step makes each code
	// work once.
	`ALTER TABLE sessions ADD COLUMN remote TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN user_agent TEXT NOT NULL DEFAULT '';
	ALTER TABLE access_keys ADD COLUMN totp_secret_enc TEXT NOT NULL DEFAULT '';   -- '' = no second factor
	ALTER TABLE access_keys ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;`,

	// 18: how many bytes each audited upload (or download) moved, and an index
	// to show one user's activity without scanning the whole log.
	`ALTER TABLE audit_log ADD COLUMN size INTEGER NOT NULL DEFAULT 0;   -- bytes; 0 when not a transfer
	CREATE INDEX audit_log_actor ON audit_log (actor, id);`,

	// 19: saved exports: a remote S3 server and which buckets of bin to send
	// there, run again on demand to send what is new or changed.
	`CREATE TABLE export_targets (
		id          TEXT    PRIMARY KEY,
		name        TEXT    NOT NULL,
		endpoint    TEXT    NOT NULL,
		access_key  TEXT    NOT NULL,
		secret_enc  TEXT    NOT NULL,
		region      TEXT    NOT NULL DEFAULT '',
		buckets     TEXT    NOT NULL DEFAULT '[]',  -- JSON list of local bucket names
		all_buckets INTEGER NOT NULL DEFAULT 0,     -- every bucket at the time of each run
		settings    INTEGER NOT NULL DEFAULT 1,     -- also send versioning, tags, anonymous access
		created_at  INTEGER NOT NULL,
		last_run_at INTEGER NOT NULL DEFAULT 0
	) WITHOUT ROWID;`,

	// 20: the history of import and export jobs, so it outlives a restart.
	// A job still queued or running when bin stops is marked interrupted at
	// the next start.
	`CREATE TABLE transfer_jobs (
		id          TEXT    PRIMARY KEY,
		kind        TEXT    NOT NULL,              -- import or export
		bucket      TEXT    NOT NULL,
		endpoint    TEXT    NOT NULL,
		source      TEXT    NOT NULL DEFAULT '',   -- saved import or export it ran from
		state       TEXT    NOT NULL,
		copied      INTEGER NOT NULL DEFAULT 0,
		failed      INTEGER NOT NULL DEFAULT 0,
		unchanged   INTEGER NOT NULL DEFAULT 0,
		bytes       INTEGER NOT NULL DEFAULT 0,
		is_update   INTEGER NOT NULL DEFAULT 0,
		error       TEXT    NOT NULL DEFAULT '',
		settings    TEXT    NOT NULL DEFAULT '[]',  -- JSON list of bucket settings copied
		notes       TEXT    NOT NULL DEFAULT '[]',  -- JSON list
		started_at  INTEGER NOT NULL,
		finished_at INTEGER NOT NULL DEFAULT 0
	) WITHOUT ROWID;
	CREATE INDEX transfer_jobs_kind ON transfer_jobs (kind, started_at);`,

	// 21: scopes say "all": true to reach every bucket. Until now an empty
	// scope meant that, so a key that lost its last group (whose own scope had
	// never been set) got full access. Groups, and keys in no group, keep the
	// access they had. Keys in a group get none of their own beyond the
	// buckets they name; neither do the disabled keys an import left for the
	// administrator to put in a group, which it named after their user.
	`UPDATE groups SET scope = CASE WHEN json_valid(scope) THEN json_set(scope, '$.all', json('true')) ELSE '{"all":true}' END
		WHERE CASE WHEN json_valid(scope) THEN coalesce(json_array_length(scope, '$.buckets'), 0) = 0 ELSE scope = '' END;
	UPDATE access_keys SET scope = CASE WHEN json_valid(scope) THEN json_set(scope, '$.all', json('true')) ELSE '{"all":true}' END
		WHERE CASE WHEN json_valid(scope) THEN coalesce(json_array_length(scope, '$.buckets'), 0) = 0 ELSE scope = '' END
		AND NOT EXISTS (SELECT 1 FROM group_members m WHERE m.access_key = access_keys.access_key)
		AND NOT (enabled = 0 AND internal = 0 AND (name = access_key OR name LIKE 'Access key of %'));`,

	// 22: bytes of the parts of unfinished multipart uploads, kept by
	// triggers like used_bytes (7), so that quotas count them. Deleting an
	// upload deletes its parts first, while its bucket can still be found.
	`ALTER TABLE buckets ADD COLUMN pending_bytes INTEGER NOT NULL DEFAULT 0;
	UPDATE buckets SET pending_bytes = (SELECT coalesce(sum(p.size), 0)
		FROM upload_parts p JOIN uploads u ON u.id = p.upload_id WHERE u.bucket_id = buckets.id);
	CREATE TRIGGER upload_parts_pending_insert AFTER INSERT ON upload_parts BEGIN
		UPDATE buckets SET pending_bytes = pending_bytes + NEW.size
		WHERE id = (SELECT bucket_id FROM uploads WHERE id = NEW.upload_id);
	END;
	CREATE TRIGGER upload_parts_pending_delete AFTER DELETE ON upload_parts BEGIN
		UPDATE buckets SET pending_bytes = pending_bytes - OLD.size
		WHERE id = (SELECT bucket_id FROM uploads WHERE id = OLD.upload_id);
	END;
	CREATE TRIGGER uploads_pending_delete BEFORE DELETE ON uploads BEGIN
		DELETE FROM upload_parts WHERE upload_id = OLD.id;
	END;`,

	// 23: deleting a bucket now takes its name out of the scopes. The names
	// left by earlier deletions go too: they would give access to a bucket
	// created later with the same name, and kept the key from being saved.
	`UPDATE groups SET scope = json_set(scope, '$.buckets', json((SELECT json_group_array(value)
			FROM json_each(scope, '$.buckets') WHERE value IN (SELECT name FROM buckets))))
		WHERE CASE WHEN json_valid(scope) THEN EXISTS (SELECT 1 FROM json_each(scope, '$.buckets')
			WHERE value NOT IN (SELECT name FROM buckets)) END;
	UPDATE access_keys SET scope = json_set(scope, '$.buckets', json((SELECT json_group_array(value)
			FROM json_each(scope, '$.buckets') WHERE value IN (SELECT name FROM buckets))))
		WHERE CASE WHEN json_valid(scope) THEN EXISTS (SELECT 1 FROM json_each(scope, '$.buckets')
			WHERE value NOT IN (SELECT name FROM buckets)) END;`,
}

// migrate brings the schema to the latest version, tracked in user_version.
func migrate(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this binary supports (%d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
