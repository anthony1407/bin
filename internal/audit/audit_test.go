package audit

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"bin/internal/storage"
)

func TestRecorder(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := storage.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	rec := New(store, log)
	rec.Record(storage.AuditEntry{Source: S3, Actor: "AK1", Action: "PutObject", Bucket: "photos", Resource: "a.jpg", Status: 200})
	rec.Record(storage.AuditEntry{Source: Console, Actor: "root", Action: "DeleteBucket", Bucket: "old", Status: 409, Error: "bucket_not_empty"})
	rec.Record(storage.AuditEntry{Source: S3, Actor: Anonymous, Action: "GetObject", Bucket: "photos", Status: 403, Error: "AccessDenied"})
	rec.Flush()

	all, err := store.ListAudit(ctx, storage.AuditFilter{})
	if err != nil || len(all) != 3 {
		t.Fatalf("list: %d entries, %v", len(all), err)
	}
	if all[0].Actor != Anonymous || all[2].Action != "PutObject" {
		t.Errorf("not newest first: %+v", all)
	}
	for _, tc := range []struct {
		f    storage.AuditFilter
		want int
	}{
		{storage.AuditFilter{Source: Console}, 1},
		{storage.AuditFilter{Failed: true}, 2},
		{storage.AuditFilter{Bucket: "photos"}, 2},
		{storage.AuditFilter{Search: "a.JPG"}, 1},
		{storage.AuditFilter{Before: all[0].ID}, 2},
		{storage.AuditFilter{Limit: 1}, 1},
	} {
		if got, _ := store.ListAudit(ctx, tc.f); len(got) != tc.want {
			t.Errorf("%+v: %d entries, want %d", tc.f, len(got), tc.want)
		}
	}

	// Entries older than the retention are pruned.
	store.AddAudit(ctx, storage.AuditEntry{At: time.Now().AddDate(0, 0, -40), Source: S3, Actor: "AK1", Action: "PutObject", Status: 200})
	store.SetSetting(ctx, RetentionSetting, "30")
	rec.prune()
	if got, _ := store.ListAudit(ctx, storage.AuditFilter{}); len(got) != 3 {
		t.Errorf("after pruning: %d entries, want 3", len(got))
	}
	rec.Close()
	rec.Record(storage.AuditEntry{}) // after Close: dropped, never blocks
	var none *Recorder
	none.Record(storage.AuditEntry{})
	none.Flush()
	none.Close()
}

// Requests nobody signed can be sent without end: they must not fill the log.
func TestRefusedRequestsAreLimited(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := storage.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rec := New(store, log)
	send := func(n, status int, remote string) {
		for i := 0; i < n; i++ {
			rec.RecordUnidentified(storage.AuditEntry{Source: S3, Actor: Anonymous, Action: "GetObject", Status: status, Remote: remote})
		}
	}
	list := func(f storage.AuditFilter) []storage.AuditEntry {
		t.Helper()
		rec.Flush()
		f.Limit = 5000
		out, err := store.ListAudit(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	send(refusedPerRemote+5, 403, "1.1.1.1")
	if n := len(list(storage.AuditFilter{})); n != refusedPerRemote {
		t.Errorf("one address: %d entries, want %d", n, refusedPerRemote)
	}
	send(1, 403, "2.2.2.2") // others are still recorded
	send(refusedPerRemote+5, 200, "1.1.1.1")
	if n := len(list(storage.AuditFilter{})); n != 2*refusedPerRemote+6 {
		t.Errorf("other addresses and accepted requests: %d entries", n)
	}
	for i := 0; i < refusedTotal; i++ {
		send(1, 403, "10.0.0."+strconv.Itoa(i))
	}
	if n := len(list(storage.AuditFilter{Failed: true})); n != refusedTotal {
		t.Errorf("many addresses: %d entries, want %d", n, refusedTotal)
	}
	// Identified callers are never left out.
	for i := 0; i < 3; i++ {
		rec.Record(storage.AuditEntry{Source: S3, Actor: "AK1", Action: "PutObject", Status: 403, Remote: "1.1.1.1"})
	}
	if n := len(list(storage.AuditFilter{Actor: "AK1"})); n != 3 {
		t.Errorf("identified: %d entries", n)
	}

	rec.endWindow()
	sum := list(storage.AuditFilter{Search: RefusedAction})
	if len(sum) != 1 || sum[0].Resource != "66 more refused requests were not recorded one by one" || sum[0].Source != S3 {
		t.Errorf("summary: %+v", sum) // 5 of 1.1.1.1 and 61 of the many (the total counts all addresses)
	}
	send(refusedPerRemote+1, 403, "1.1.1.1") // a new window
	if n := len(list(storage.AuditFilter{Failed: true})); n != refusedTotal+3+1+refusedPerRemote {
		t.Errorf("after the window: %d entries", n)
	}
	rec.Close() // what was left out is not forgotten
	if sum, _ := store.ListAudit(ctx, storage.AuditFilter{Search: RefusedAction}); len(sum) != 2 {
		t.Errorf("%d summaries after closing, want 2", len(sum))
	}
}

func TestLongTextsAreClipped(t *testing.T) {
	e := storage.AuditEntry{Actor: strings.Repeat("a", 5000), Resource: strings.Repeat("ñ", 5000), Action: strings.Repeat("x", 64)}
	clipEntry(&e)
	if len(e.Actor) != 256 || len(e.Resource) > 2560 || len(e.Resource) < 2550 || !utf8.ValidString(e.Resource) || !strings.HasSuffix(e.Resource, "ñ…") {
		t.Errorf("clipped to %d and %d bytes: %q", len(e.Actor), len(e.Resource), e.Resource[len(e.Resource)-8:])
	}
	if e.Action != strings.Repeat("x", 64) {
		t.Error("a text within the limit changed")
	}
}
