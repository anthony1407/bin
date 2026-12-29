# Admin API

The console listener (default `:9001`) serves the web panel and a JSON API
under `/api/v1`. The API is separate from the S3 API and uses its own
authentication: a session cookie obtained by signing in.

Sessions are of two kinds. **Admin** sessions (root, LDAP, OpenID) may use
every endpoint. **User** sessions belong to an access key whose user signed
in with its console password: they reach only the endpoints marked *users*
below, on the buckets the key may use (its scope or its groups', plus the
buckets it created), with the same read/write limits as through S3. Any other
endpoint answers them `403 access_denied`; so does a bucket outside their
access, existing or not.

## Authentication

| Step | Request | Notes |
|---|---|---|
| Sign in | `POST /api/v1/login` `{"accessKey","secretKey"}` | Root's credentials, or an access key and its user's **console password** in `secretKey` (never the S3 secret key). Sets the `bin_session` cookie (HttpOnly, SameSite=Strict, Secure over HTTPS) and returns `{"user","csrfToken","expiresAt","role","canCreateBuckets"}`; `role` is `admin` or `user`. |
| Activate console access | `POST /api/v1/login/activate` `{"accessKey","secretKey","password"}` | A user proves the key with its S3 secret key and chooses a console password (6–256 characters, with an uppercase letter, a lowercase letter, a number and a special character; else `400 invalid_password`); signs them in. Replaces an existing password (self-service reset). Ends the key's other console sessions. Not for root or internal keys. |
| Change own password | `POST /api/v1/account/password` `{"currentPassword","password"}` | User sessions only. `204`; the key's other sessions end, this one stays. |
| Current session | `GET /api/v1/session` | Returns the same body; use it to recover the CSRF token after a page reload. |
| Sign out | `POST /api/v1/logout` | Ends the session. |

| Second factor | `POST /api/v1/account/totp/setup` → `{"secret","url"}`; `POST /api/v1/account/totp/enable` `{"code"}`; `POST /api/v1/account/totp/disable` `{"code"}` | User sessions only. A TOTP secret (RFC 6238, SHA-1, 6 digits, 30 s) for an authenticator app; enabling needs a code from it and ends the user's other sessions. With it on, `POST /login` and `POST /login/activate` also need `"totp"`: without it they answer `401 totp_required`, with a wrong or reused code `401 invalid_totp`. Each code works once, also among requests sent at the same moment. `enable` answers `409 totp_enabled` if one is already on. |
| Sessions | `GET /api/v1/sessions` (admins: `?accessKey=` to filter); `DELETE /api/v1/sessions/{id}` | `{"sessions":[{"id","user","role","remote","userAgent","createdAt","expiresAt","current"}]}`. Users see and end only their own. |

After 10 failed attempts within 15 minutes on one account (password, code or
secret key), that account answers `429` with `Retry-After` whatever IP the
attempts come from, on top of the limits per IP below. For root the account limit is
100, so that no single address can lock it. Signing in forgives the earlier
failures on that same account only.

A user session ends at once when its key is disabled, expires, is deleted or
loses its console password. Console passwords are stored as argon2id hashes,
apart from the S3 secret key: changing one never touches the other.

Open to users (*users*): session, logout, own password, `GET /info` (only
`version`, `region`, `s3Endpoint`, `shareMaxExpirySeconds`), `GET /buckets`
(only their buckets; each with `access`: `read` or `write`), `POST /buckets`
(only if `canCreateBuckets`; never public; the creator owns the bucket; at
most `userBucketLimit` per user, each starting with the `userBucketQuotaBytes`
quota, both in `GET/PUT /settings`, defaults 10 and 50 GiB),
`DELETE /buckets/{bucket}` (only their own buckets, only when empty),
`GET /buckets/{bucket}`, and the object, version, trash, copy (write access to
the target, and to the source for a move), ZIP, share, folder and multipart
endpoints of their buckets. Bucket settings (policy, quota, versioning, CORS,
tags, trash retention, delete) stay admin-only.

Rules for every other endpoint:

- Without a valid session: `401 {"error":"not_signed_in"}` or `"session_expired"`.
- Requests other than GET/HEAD must send `X-CSRF-Token: <csrfToken>`, or get
  `403 bad_csrf_token`.
- A browser `Origin` header must match the host, or `403 bad_origin`.
- `POST /login` and the other sign-in forms answer `429` with `Retry-After`
  after 10 failures within 15 minutes with one name from one IP, whether the
  account exists or not, or after 100 from one IP in all. The IPv6 addresses
  of one /64 network count as one.
- Sessions last 12 hours. Changing root's credentials (at the next start) ends
  every admin session; changing an identity provider's configuration, or
  turning it off, ends the sessions opened through it, except the one that
  makes the change. Someone removed from the directory keeps an open session
  until it expires, or until it is ended in the sessions list.

Errors always look like `{"error": "<code>", "message": "<human text>"}`.

## Endpoints

### Server

| Method and path | Body / query | Response |
|---|---|---|
| `GET /api/v1/health` | (no session needed) | `{"status":"ok","version","commit"}` |
| `GET /api/v1/info` | | version, region, `s3Endpoint`, uptime, totals (`buckets`, `objects`, `bytes`), `disk {total, free}`, and the startup log settings `logLevel`, `logFormat`, `logRequests` (read-only) |
| `GET /api/v1/settings` | | `{"shareMaxExpirySeconds","auditRetentionDays","publicUrl","region"}` |
| `PUT /api/v1/settings` | any of `{"shareMaxExpirySeconds": 60..604800, "auditRetentionDays": 0..3650}` (0 days: keep forever) | settings |
| `POST /api/v1/settings/revoke-share-links` | | `204`; every share link issued so far stops working |
| `POST /api/v1/scrub` | `{"buckets": [...]}` (empty or missing: all buckets) | starts an integrity scan in the background; `404` for an unknown bucket, `409` if one is running |
| `GET /api/v1/scrub` | | `{"state": idle/running/done/failed, "buckets", "objects", "bytes", "corrupt": [{"bucket","key","versionId"?}]}`; every stored version is read, older ones included |

### Buckets

| Method and path | Body / query | Response |
|---|---|---|
| `GET /api/v1/buckets` | | `{"buckets": [bucket]}` |
| `POST /api/v1/buckets` | `{"name", "policy"?, "versioning"?, "quotaBytes"?}` (policy below; default private, unversioned, no limit) | `201` bucket, created with all its settings or not at all. Users may only give the name |
| `GET /api/v1/buckets/{bucket}` | | bucket |
| `DELETE /api/v1/buckets/{bucket}` | `?force=true` deletes the content first, every version and delete marker included | `204` |
| `PUT /api/v1/buckets/{bucket}/tags` | `{"tags": {"k":"v"}}` (replaces all; `{}` removes) | bucket |
| `PUT /api/v1/buckets/{bucket}/quota` | `{"bytes": n}` (0 = unlimited) | bucket |
| `PUT /api/v1/buckets/{bucket}/policy` | policy (below) | bucket |
| `PUT /api/v1/buckets/{bucket}/versioning` | `{"status": "Enabled" \| "Suspended"}` | bucket; `400 invalid_versioning` otherwise |
| `PUT /api/v1/buckets/{bucket}/cors` | `{"rules": [rule]}` (replaces all; `[]` removes) | bucket; `400 invalid_cors` with the reason |

A bucket is
`{"name","createdAt","objects","size","quotaBytes","policy","tags","versioning","cors"}`.
`versioning` is `""` (never versioned), `"Enabled"` or `"Suspended"`; a
versioned bucket never returns to `""`, as in S3. With versioning, `objects`
and `size` count every stored version, as the quota does. The quota also
counts the parts of unfinished multipart uploads, until they are completed or
aborted.

Uploads are refused with `507 disk_full` (`InsufficientStorage` in S3) when they
would leave less than 256 MiB free on the data disk (5% of disks under 5 GB).

A CORS rule is
`{"id"?, "allowedOrigins": [...], "allowedMethods": [...], "allowedHeaders"?: [...], "exposeHeaders"?: [...], "maxAgeSeconds"?}`,
the same rules the S3 API reads and writes with `GetBucketCors`/`PutBucketCors`:
methods among `GET PUT POST DELETE HEAD`, at most one `*` per origin and per
allowed header, at most 100 rules. The first rule that matches the origin, the
method and (in a preflight) every requested header wins.

A policy controls anonymous (unsigned) S3 access:

```json
{"mode": "private"}
{"mode": "public"}
{"mode": "custom", "rules": [
  {"prefix": "shared/", "access": "readonly"},
  {"prefix": "inbox/",  "access": "writeonly"},
  {"prefix": "tmp/",    "access": "readwrite"},
  {"prefix": "img/logo.png", "access": "readonly", "exact": true}
]}
```

`readonly` allows GET/HEAD of keys under the prefix and listing with that
prefix; `writeonly` allows uploads under it; `readwrite` allows both plus
deletes. With `"exact": true` a rule covers only the object whose key equals
`prefix` (not `img/logo.png.bak`), and never allows listing. `public` is
`readonly` on everything. Anonymous callers can never list buckets, copy, or
bulk-delete.

### Objects

Object keys travel in the `key` query parameter (URL-encoded).

| Method and path | Body / query | Response |
|---|---|---|
| `GET /api/v1/buckets/{bucket}/objects` | `prefix`, `delimiter` (default `/`), `after`, `limit` (≤1000); `search` looks for a text in the keys under the prefix, outside the trash unless the prefix is in it; `ext` (`jpg,png`), `minSize` (bytes) and `since` (RFC 3339) keep only the files that match, without folders; `deleted=true` lists the objects whose latest version is a delete marker | `{"objects": [object], "prefixes": [...], "truncated", "nextAfter"}` |
| `GET /api/v1/buckets/{bucket}/breakdown` | | `{"objects","size","extensions": {"jpg": {"objects","size"}},"largest": [10 objects],"oldest"}` of every current object, trash included; the `""` extension gathers the rest |
| `GET /api/v1/buckets/{bucket}/object?key=` | `versionId` for an older version | object with headers, metadata and checksums; `409 delete_marker` for a marker's version ID |
| `GET /api/v1/buckets/{bucket}/download?key=` | `inline=1` to preview; `versionId`; `Range` supported | the bytes (sandboxed by CSP) |
| `GET /api/v1/buckets/{bucket}/versions?key=` | | `{"versions": [{"versionId","isLatest","deleteMarker","size","etag","lastModified"}], "truncated"}`, newest first, at most 1000 |
| `DELETE /api/v1/buckets/{bucket}/versions?key=&versionId=` | | `{"versionId","deleteMarker"}`; removes that version for good. Removing the marker that hides an object brings it back |
| `POST /api/v1/buckets/{bucket}/versions/restore` | `{"key", "versionId"}` | object: the version copied over the key as a new version |
| `PUT /api/v1/buckets/{bucket}/upload?key=` | raw body, `Content-Length` required, up to 5 GiB; optional `If-Match` with the ETag the object must still have, or `If-None-Match: *` to store it only if the name is free. `edit=1` replaces only the contents, keeping the type, headers and metadata, and requires `If-Match` | `201` object; `412 object_changed` if the ETag is another, `412 object_exists` if the name is taken |
| `POST /api/v1/buckets/{bucket}/objects/existing` | `{"keys": [...]}`, at most 1000 | `{"existing": [...]}`: the keys that already hold an object, to ask before replacing them |
| `POST /api/v1/buckets/{bucket}/folders` | `{"prefix"}` | `201`; creates the empty `prefix/` object |
| `DELETE /api/v1/buckets/{bucket}/objects` | `{"keys": [...], "prefixes": [...]}` | `{"deleted": n}`; in a versioned bucket each delete adds a delete marker and keeps the versions |
| `POST /api/v1/buckets/{bucket}/copy` | `{"keys": [...], "prefixes": [...], "targetBucket"?, "targetPrefix"?, "move"?, "replace"?}` | `{"copied": n, "trashed": n}`; copies or moves files and folders into `targetPrefix`. `409 target_exists` with `{"conflicts": [up to 20 keys], "more"}` if files there would be replaced, unless `replace` is true; `409 duplicate_target` if two items would land on the same key. Nothing is transferred on a `409` |
| `POST /api/v1/buckets/{bucket}/trash` | `{"keys": [...], "prefixes": [...]}` | `{"moved": n}`: moves files and folders under `.trash/`, keeping their path |
| `POST /api/v1/buckets/{bucket}/trash/restore` | `{"keys": [...], "prefixes": [...], "replace"?}`, all under `.trash/` | `{"moved": n}`: moves them back. `409 target_exists`, as in copy, if newer files have taken their place, unless `replace` is true; nothing is moved then |
| `PUT /api/v1/buckets/{bucket}/trash/retention` | `{"days": 0..3650}` (0: keep until emptied) | bucket |
| `POST /api/v1/buckets/{bucket}/share` | `{"key", "expiresIn": seconds, "download": bool}` | `{"id", "url", "expiresAt"}` |
| `GET /api/v1/buckets/{bucket}/shares?key=` | | `{"links": [{"id","url","download","createdBy","createdAt","expiresAt"}]}`: the object's live links, longest-lived first |
| `DELETE /api/v1/shares/{id}` | | `204`; that link stops working at once, the others keep working |
| `POST /api/v1/buckets/{bucket}/uploads?key=` | | `{"uploadId"}` (files over 5 GiB) |
| `PUT /api/v1/buckets/{bucket}/uploads/{id}/parts/{n}?key=` | raw body, ≥ 5 MiB except the last | `{"number","etag","size"}` |
| `POST /api/v1/buckets/{bucket}/uploads/{id}/complete?key=` | `{"parts": [{"number","etag"}]}`; optional `If-None-Match: *` | object; `412 object_exists` if the name was taken meanwhile |
| `DELETE /api/v1/buckets/{bucket}/uploads/{id}?key=` | | `204` |

Objects carry `versionId` once their bucket has been versioned; objects of a
never-versioned bucket (the S3 "null" version) leave it out.

Share links are presigned S3 URLs signed with an internal read-only key
(never the root key). Their base URL is `BIN_PUBLIC_URL`, or else the host
the console was reached on with the S3 port. They last from 1 minute to the
`shareMaxExpirySeconds` setting, which cannot exceed 7 days (the SigV4 limit).

Each link is recorded: object listings include `shares` (live links) and
`shareExpiresAt` (when the last one ends), and the URL is kept encrypted so
the console can show it again. A revoked link's signature is still valid, so
the S3 API checks every presigned request against the revoked records and
answers `403 AccessDenied` ("This share link was revoked."). Links that ended
over a week ago are forgotten.

### Access keys

| Method and path | Body | Response |
|---|---|---|
| `GET /api/v1/access-keys` | | `{"accessKeys": [key]}` (never secrets) |
| `POST /api/v1/access-keys` | `{"name", "enabled"? (default true), "expiresAt"?, "allBuckets"?, "buckets"?: [...], "readOnly"?, "groups"?: [...], "password"?, "canCreateBuckets"?}` | `201` key **with `secretKey`**, shown only this once |
| `PATCH /api/v1/access-keys/{key}` | any of `name`, `enabled`, `expiresAt`, `noExpiry`, `allBuckets`, `buckets`, `readOnly`, `groups` (replaces the key's groups), `canCreateBuckets` | key |
| `DELETE /api/v1/access-keys/{key}` | | `204`; its console sessions end, and it stops owning the buckets it created |
| `PUT /api/v1/access-keys/{key}/password` | `{"password"}` | `204`: sets the user's console password; their sessions end |
| `DELETE /api/v1/access-keys/{key}/password` | | `204`: the user can no longer sign in to the console; S3 access unchanged |
| `DELETE /api/v1/access-keys/{key}/totp` | | `204`: removes the user's second factor (lost phone) |

A key is
`{"accessKey","name","enabled","createdAt","expiresAt","lastUsedAt","expired","allBuckets","buckets","readOnly","groups","consolePassword","canCreateBuckets","totp"}`
(`consolePassword` says whether one is set; it is never sent back).
Buckets record who created them (`createdBy` in bucket bodies); a key that
creates a bucket (console or S3, root excepted) owns it: read-write access to
it, whatever its scope, until the key is deleted.
`allBuckets` gives a key every bucket, future ones included; without it, the
key may use the ones in `buckets`, and none if the list is empty. When a
request leaves `allBuckets` out, an empty `buckets` list means every bucket
for a key without groups, and none for a key in groups. `400 invalid_scope` if
`allBuckets` is combined with a list or with groups. Secrets are stored encrypted with
the master key (`BIN_MASTER_KEY`, or `.bin/master.key` in the data directory).

### Groups

| Method and path | Body | Response |
|---|---|---|
| `GET /api/v1/groups` | | `{"groups": [group]}` |
| `POST /api/v1/groups` | `{"name", "description"?, "allBuckets"?, "buckets"?: [...], "readOnly"?, "members"?: [access keys]}` | `201` group |
| `PATCH /api/v1/groups/{name}` | any of `description`, `enabled`, `allBuckets`, `buckets`, `readOnly`, `members` (replaces the list) | group |
| `DELETE /api/v1/groups/{name}` | | `204` |

A group is
`{"name","description","enabled","createdAt","allBuckets","buckets","readOnly","members"}`.
Names use 1-64 letters, digits, `.`, `_` and `-`. An empty `buckets` list
sent without `allBuckets` means every bucket; with `"allBuckets": false` it
means none.

Deleting a bucket takes its name out of every key and group. One left without
buckets has no access: a bucket created later with the same name must be given
to it again.

A key that belongs to at least one group gets its access from its groups,
not from its own `buckets`/`readOnly`: it may do what any one of its
**enabled** groups allows. A key whose groups are all disabled has no access.
Joining a group takes `allBuckets` away from the key for good. After leaving
every group, or when its last group is deleted, a key keeps only the buckets
its own list names: none, if it is empty.

### Identity providers (OpenID Connect and LDAP)

People can sign in to the console with an OpenID Connect provider or an LDAP
directory. Only members of the configured admin group get in, with full
access, like root; root can always sign in, so a broken configuration cannot
lock anyone out. Sessions are named `openid:<preferred_username|email|sub>`
or `ldap:<username>` in the audit log.

| Method and path | Body | Response |
|---|---|---|
| `GET /api/v1/identity/openid` | | openid config |
| `PUT /api/v1/identity/openid` | openid config, plus `"clientSecret"` (write only; empty keeps the stored one) or `"removeClientSecret": true` (public client) | openid config |
| `POST /api/v1/identity/openid/test` | `{"configUrl"}` | `{"issuer","authorizationEndpoint","scopesSupported"?,"claimsSupported"?}` |
| `GET /api/v1/identity/ldap` | | ldap config |
| `PUT /api/v1/identity/ldap` | ldap config, plus `"lookupBindPassword"` (write only; empty keeps the stored one) | ldap config |
| `POST /api/v1/identity/ldap/test` | as for `PUT`; required fields may be missing | `{"status":"ok"}`: connected and bound with the lookup account |

A stored secret is only sent where it was saved for. With no secret in the
body, `400 secret_required` (`field` names it) answers a change of `configUrl`
or `serverAddr`, and a less protected LDAP connection (`tlsMode: none`, or
`tlsSkipVerify` turned on), when saving and when testing. An LDAP server
changed together with an empty `lookupBindDn` (anonymous searches) forgets the
stored password instead.

An openid config is
`{"enabled","configUrl","clientId","clientSecretSet","claimName","adminValue","displayName","scopes","redirectUri","defaultRedirectUri"}`.
`configUrl` is the provider's `/.well-known/openid-configuration` address.
`claimName` (default `groups`) is read from the ID token, or from UserInfo when
the ID token lacks it; it may be a list or a space or comma separated string,
and must contain `adminValue`. `redirectUri` defaults to
`<console>/oauth_callback` (`defaultRedirectUri`), which must be registered at
the provider.

An ldap config is
`{"enabled","serverAddr","tlsMode","tlsSkipVerify","lookupBindDn","lookupBindPasswordSet","userDnSearchBase","userDnSearchFilter","groupSearchBase","groupSearchFilter","adminGroupDn"}`.
`tlsMode` is `tls` (ldaps, default), `starttls` or `none`. In the filters,
`%s` is the username and `%d` the user's DN, both escaped. Sign-in binds with
the lookup account, finds exactly one user, binds as that user with the typed
password (an empty password is refused, as it would be an anonymous bind),
then searches the groups as the lookup account; `adminGroupDn` is compared
case-insensitively.

Sign-in endpoints, no session needed:

| Method and path | Body | Response |
|---|---|---|
| `GET /api/v1/login/providers` | | `{"openid": {"displayName"} \| null, "ldap": bool}` |
| `POST /api/v1/login/ldap` | `{"username","password"}` | session, as `POST /login`; `401` wrong credentials, `403 not_allowed` outside the admin group |
| `GET /api/v1/login/openid?next=/path` | | `302` to the provider |
| `GET /oauth_callback` | | `302` to `next`, or to `/login?error=<reason>` |

OpenID uses the authorization code flow with PKCE (S256), a nonce, and a state
bound to the browser by a cookie; each state works once, for 10 minutes.
LDAP sign-ins have the same limits per IP as `POST /login`.

### Replication rules

| Method and path | Body | Response |
|---|---|---|
| `GET /api/v1/replication/rules` | | `{"rules": [rule]}` |
| `POST /api/v1/replication/rules` | rule settings | `201` rule; when enabled, a first run starts at once |
| `PUT /api/v1/replication/rules/{id}` | rule settings (`secretKey` empty keeps the stored one) | rule; a run in progress is stopped |
| `DELETE /api/v1/replication/rules/{id}` | | `204`; objects already copied stay |
| `POST /api/v1/replication/rules/{id}/run` | | `202`; `409 already_running` |

Rule settings are
`{"name","direction","bucket","prefix","endpoint","accessKey","secretKey","region","remoteBucket","remotePrefix","intervalSeconds","mirrorDeletes","enabled"}`.
`direction` is `push` (bin to remote) or `pull` (remote to bin);
`intervalSeconds` goes from 60 to 86400; prefixes are folders (a trailing `/`
is added). Validation errors name the `field`. A rule as returned adds
`{"id","secretKeySet","createdAt","running","lastRunAt","nextRunAt","lastStatus","lastError","lastCopied","lastDeleted","lastFailed","lastBytes","totalCopied","totalBytes"}`.
The secret is stored encrypted and never returned.

Each run lists both sides and compares them with what the rule copied last
time, per object (the ETags on both sides), so unchanged objects are skipped
even when the two servers compute ETags differently. Copied
objects keep their content type, `Cache-Control`, `Content-Disposition`,
`Content-Encoding`, `Content-Language`, `Expires` (a push leaves it out if it
is not a date) and user metadata; pushes of up to 64 MiB go in one request.
With `mirrorDeletes`, an object the source no longer has is removed from the
destination only if the rule copied it and nobody changed it since. Changing
what a rule copies (direction, buckets, prefixes, endpoint) makes it compare
everything again. The remote endpoint has the same address restrictions as
the import below. Runs are scheduled, not triggered by each write; a rule
that was down catches up on its next run.

### Server log

| Method and path | Query | Response |
|---|---|---|
| `GET /api/v1/logs` | `after` (sequence number; 0: the latest lines), `limit` (up to 1000) | `{"entries": [{"seq","time","level","message","attrs"}], "latest", "started"}`, oldest first. The numbers start again from 1 when the server restarts, which `started` (its start time) tells |

The server keeps its latest 2,000 log lines in memory, at the configured
level. The console polls this endpoint; its own polling requests (logs,
progress and status views) are logged at debug level so they do not bury the
rest.

### Import from another S3 server

| Method and path | Body | Response |
|---|---|---|
| `POST /api/v1/import/test` | `{"endpoint", "accessKey", "secretKey", "region"?}` | `{"buckets": [{"name","size","objects","partial"?}]}` |
| `POST /api/v1/import/start` | same, plus `"buckets": [...]` | `{"jobs": [job], "skipped": [{"bucket","reason"}]}`; `409 nothing_imported` (with `skipped`) when no bucket could start |
| `GET /api/v1/import/jobs` | | `{"jobs": [job]}` newest first |
| `DELETE /api/v1/import/jobs/{id}` | | `204`; objects already copied stay |

`endpoint` is an `http://` or `https://` URL with no path. bin refuses to
connect to loopback, link-local (including the `169.254.169.254` metadata
service) and other cloud metadata addresses, checked on the address actually
dialed; private networks are allowed. Errors from the remote server are not
passed through: the answer says only whether the credentials, the region or
the connection failed.

Each selected bucket is created locally and copied once, two buckets at a
time, keeping the same headers and user metadata as replication. In a bucket that already
exists locally only new and changed files are copied, and its settings are
kept (`update` is then true, and `unchanged` counts the other files). A job
that copies nothing removes the bucket it created. A job is
`{"jobId","bucket","endpoint","state","copied","failed","update","unchanged","bytes","error"?,"startedAt","finishedAt"?}`
with `state` one of `queued`, `running`, `done`, `failed`, `canceled`.

Jobs are kept in the database, so the history outlives a restart: the newest
500 import jobs and 500 export jobs, plus any still running. A running job's
progress is saved every few seconds. A job that was queued or running when
bin stopped is listed as `failed`, with an error saying it was interrupted
and the counts it had reached. Running it again continues: what was already
copied is found unchanged and skipped. A saved import or export lists its
newest 50 jobs. Cancelling a job that has already finished answers
`409 job_finished`.

`size` and `objects` from the test count at most 10,000 objects per bucket;
`partial` marks a bucket that has more.

### Export to another S3 server

The mirror of import: bin sends its buckets to MinIO, AWS S3, Cloudflare R2
or any S3-compatible server. A saved export names the server and the buckets
(or all of them) and can be run again at any time.

| Method and path | Body | Response |
|---|---|---|
| `POST /api/v1/export/test` | `{"endpoint", "accessKey", "secretKey", "region"?}`, or `"target"` (a saved export's id) with no `secretKey` to use its stored one | `{"buckets": [{"name","objects","size","exists"}]}`: the local buckets, `exists` when the remote already has one of that name |
| `GET /api/v1/export/targets` | | `{"exports": [export]}` |
| `POST /api/v1/export/targets` | `{"name", "endpoint", "accessKey", "secretKey", "region"?, "buckets": [...] \| "allBuckets": true, "settings"?}` | `201` export |
| `PUT /api/v1/export/targets/{id}` | same; an empty `secretKey` keeps the stored one | export |
| `DELETE /api/v1/export/targets/{id}` | | `204`; what was sent stays on the remote |
| `POST /api/v1/export/targets/{id}/run` | | `{"jobs": [job]}`, one per bucket; `409 export_running` while a run of it is going |
| `GET /api/v1/export/jobs` | | `{"jobs": [job]}` newest first |
| `DELETE /api/v1/export/jobs/{id}` | | `204`; objects already sent stay |

An export is
`{"id","name","endpoint","accessKey","secretKeySet","region","buckets","allBuckets","settings","createdAt","lastRunAt","jobs"}`;
the secret key is stored encrypted with the master key and never returned.
Jobs are the same shape as import jobs. The endpoint rules and error
messages are those of import. `allBuckets` takes the buckets that exist when
the export runs, so buckets created later are included.

Each run creates the buckets the remote is missing and, per bucket, sends
only what is new or changed: an object is skipped when the remote has it
with the same size and either the same ETag or a newer modification time.
Every object is checked against its SHA-256 while it is read, so corrupt
data is never sent. The trash (`.trash/`) is never exported. With
`"settings": true` a run also sends the bucket's versioning, tags and
anonymous access policy. Deletions are not mirrored: an object deleted in
bin stays on the remote. On AWS bucket names are global, so a name taken by
another account fails with a message saying so.

### Dropzones

Upload links for people without an account.

| Method and path | Body | Response |
|---|---|---|
| `GET /api/v1/dropzones` | | `{"dropzones": [dropzone]}` newest first, expired ones included |
| `POST /api/v1/dropzones` | `{"bucket", "prefix"?, "note"?, "expiresIn": 60..2592000 (seconds), "maxBytes": 1..5 GiB (per file), "maxFiles"?: 1..10000 (default 100)}` | `201` dropzone |
| `DELETE /api/v1/dropzones/{id}` | | `204`; the link stops working at once |
| `GET /api/v1/dropzones/{id}/uploads` | | `{"uploads": [{"key","name","size","uploadedAt","remote","userAgent"}]}`, newest first, at most 500 |

A dropzone is
`{"id","bucket","prefix","note","maxBytes","maxFiles","createdAt","expiresAt","expired","url","uploads","uploadedBytes","lastUploadAt"?}`.
Every accepted upload is recorded with the uploader's IP (`remote`, the
connection's address: behind a reverse proxy, the proxy's) and User-Agent; the
upload page tells uploaders so. The record goes with its dropzone; the files
stay in the bucket.
`url` is the console's `/upload` page with the token after `#`, so browsers
never send it to the server. The token is stored hashed for lookups and
encrypted with the master key so the console can show the link again.
Deleting a bucket deletes its dropzones.

The upload page uses two endpoints that need no session; the token goes in
the `X-Dropzone-Token` header:

| Method and path | Body | Response |
|---|---|---|
| `GET /api/v1/public/dropzone` | | `{"note","maxBytes","expiresAt","filesLeft"?}` (the bucket and folder are not revealed) |
| `PUT /api/v1/public/dropzone/files?name=…` | raw file, `Content-Length` required | `201 {"name"}`: the name it was stored under |

A missing, unknown or expired token answers `404 no_such_dropzone`. The file
name is reduced to its last path element without control characters. Uploads
never replace a file: a taken name becomes `name (1).ext`, `name (2).ext`, and
so on. After `maxFiles` files, uploads answer `403 file_limit_reached`. Uploads
in progress count too, and one that fails gives its place back.

### Audit log

| Method and path | Query | Response |
|---|---|---|
| `GET /api/v1/audit` | `source` (`console`/`s3`), `bucket`, `actor` (exactly), `q` (search actor, action, bucket, resource), `failed=true`, `before` (entry id), `limit` (1..500, default 100) | `{"entries": [entry], "nextBefore"?}` newest first; pass `nextBefore` as `before` for the next page |
| `GET /api/v1/access-keys/{key}/activity` | | One user's activity: `{"buckets":[{"name","createdAt","objects","size","owned"}],"uploads","uploadBytes","downloads","downloadBytes","lastActivity","recent":[entry],"retentionDays","downloadsRecorded"}`. Buckets are the ones the key created (current contents); the rest comes from the audit log. |

An entry is
`{"id","at","source","actor","action","bucket","resource","status","error","remote","requestId","size"}`;
`size` is the bytes an upload stored or a download sent.

With `auditDownloads` on (`PUT /settings`, off by default), downloads are
recorded too: S3 `GetObject`, console `Download` (not inline previews) and
`DownloadZip`, each with its size.

Recorded: console sign-ins (the typed access key only when it is root's) and
every console change; S3 operations that change data (CreateBucket,
DeleteBucket, bucket tagging, PutObject, CopyObject, CompleteMultipartUpload,
AbortMultipartUpload, DeleteObject, DeleteObjects) and every request refused
with 403. Reads are not recorded. Refused requests of senders that are not
identified (unsigned, wrong signature, not signed in) are recorded one by one
up to 60 a minute per address and 600 in all; the rest are summed up in one
`RefusedRequests` entry a minute, per source. Entries older than `auditRetentionDays`
(default 30) are deleted hourly.
