package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// openOld creates a data directory whose database is at an old schema
// version, filled by the given statements.
func openOld(t *testing.T, version int, fill ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, ".bin", "meta.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, q := range append(append([]string{}, migrations[:version]...), append(fill, fmt.Sprintf("PRAGMA user_version = %d", version))...) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("statement %d: %v", i, err)
		}
	}
	return dir
}

// Migration 21 writes down the full access that an empty scope used to mean,
// except for keys that got their access from a group.
func TestMigrateScopes(t *testing.T) {
	ctx := context.Background()
	key := func(ak, name, scope string, enabled, internal int) string {
		return fmt.Sprintf(`INSERT INTO access_keys (access_key, secret_enc, name, enabled, internal, created_at, scope)
			VALUES ('%s', 'x', '%s', %d, %d, 1, '%s')`, ak, name, enabled, internal, scope)
	}
	s := openTest(t, openOld(t, 20,
		key("full", "App", "", 1, 0),
		key("readonly", "App", `{"readOnly":true}`, 1, 0),
		key("photos", "App", `{"buckets":["photos"],"readOnly":true}`, 1, 0),
		key("share", "", `{"readOnly":true}`, 1, 1),
		key("off", "Paused app", "", 0, 0),
		key("broken", "App", "{", 1, 0),
		key("member", "App", "", 1, 0),
		key("memberro", "App", `{"readOnly":true}`, 1, 0),
		key("memberof", "App", `{"buckets":["photos"]}`, 1, 0),
		key("ana", "ana", "", 0, 0),                // an import left it without access
		key("svc", "Access key of luis", "", 0, 0), // this one too
		`INSERT INTO buckets (name, created_at) VALUES ('photos', 1), ('a', 1)`,
		`INSERT INTO groups (name, created_at, scope) VALUES ('admins', 1, ''), ('readers', 1, '{"readOnly":true}'), ('team', 1, '{"buckets":["a"]}')`,
		`INSERT INTO group_members (group_name, access_key) VALUES ('admins', 'member'), ('team', 'memberro'), ('team', 'memberof')`,
	))
	for ak, want := range map[string]string{
		"full": `{"all":true}`, "readonly": `{"readOnly":true,"all":true}`, "photos": `{"buckets":["photos"],"readOnly":true}`,
		"share": `{"readOnly":true,"all":true}`, "off": `{"all":true}`, "broken": "{",
		"member": "", "memberro": `{"readOnly":true}`, "memberof": `{"buckets":["photos"]}`,
		"ana": "", "svc": "",
	} {
		if k, err := s.GetAccessKey(ctx, ak); err != nil || k.Scope != want {
			t.Errorf("%s: %q, want %q (%v)", ak, k.Scope, want, err)
		}
	}
	for name, want := range map[string]string{"admins": `{"all":true}`, "readers": `{"readOnly":true,"all":true}`, "team": `{"buckets":["a"]}`} {
		if g, err := s.GetGroup(ctx, name); err != nil || g.Scope != want {
			t.Errorf("group %s: %q, want %q (%v)", name, g.Scope, want, err)
		}
	}
}

// Migration 23 takes the buckets deleted before it out of the scopes, without
// turning a scope left empty into full access.
func TestMigrateDeletedBuckets(t *testing.T) {
	ctx := context.Background()
	scopes := map[string]string{
		"some": `{"buckets":["gone","photos","old"],"readOnly":true}`, "none": `{"buckets":["gone"]}`,
		"intact": `{"buckets":["photos"]}`, "every": `{"all":true}`, "empty": "", "broken": "{",
	}
	want := map[string]string{
		"some": `{"buckets":["photos"],"readOnly":true}`, "none": `{"buckets":[]}`,
		"intact": `{"buckets":["photos"]}`, "every": `{"all":true}`, "empty": "", "broken": "{",
	}
	fill := []string{`INSERT INTO buckets (name, created_at) VALUES ('photos', 1)`}
	for name, scope := range scopes {
		fill = append(fill,
			fmt.Sprintf(`INSERT INTO access_keys (access_key, secret_enc, created_at, scope) VALUES ('%s', 'x', 1, '%s')`, name, scope),
			fmt.Sprintf(`INSERT INTO groups (name, created_at, scope) VALUES ('%s', 1, '%s')`, name, scope))
	}
	s := openTest(t, openOld(t, 22, fill...))
	for name, scope := range want {
		if k, err := s.GetAccessKey(ctx, name); err != nil || k.Scope != scope {
			t.Errorf("key %s: %q, want %q (%v)", name, k.Scope, scope, err)
		}
		if g, err := s.GetGroup(ctx, name); err != nil || g.Scope != scope {
			t.Errorf("group %s: %q, want %q (%v)", name, g.Scope, scope, err)
		}
	}
}

// Migration 22 counts the parts of the uploads that were already in progress.
func TestMigratePendingBytes(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, openOld(t, 20,
		`INSERT INTO buckets (id, name, created_at) VALUES (1, 'photos', 1), (2, 'empty', 1)`,
		`INSERT INTO uploads (id, bucket_id, key, created_at) VALUES ('u1', 1, 'a', 4e18), ('u2', 1, 'b', 4e18)`,
		`INSERT INTO upload_parts (upload_id, part_number, blob, size, etag, sha256, modified_at)
			VALUES ('u1', 1, 'aa01', 10, 'e', x'00', 1), ('u1', 2, 'aa02', 5, 'e', x'00', 1), ('u2', 1, 'aa03', 7, 'e', x'00', 1)`,
	))
	if n := pendingBytes(t, s, "photos"); n != 22 {
		t.Errorf("pending = %d, want 22", n)
	}
	if n := pendingBytes(t, s, "empty"); n != 0 {
		t.Errorf("empty bucket: pending = %d", n)
	}
	if err := s.AbortUpload(ctx, "photos", "a", "u1"); err != nil {
		t.Fatal(err)
	}
	if n := pendingBytes(t, s, "photos"); n != 7 {
		t.Errorf("after an abort: pending = %d, want 7", n)
	}
}
