// Package audit records who did what, from the console and the S3 API, in
// the metadata database. Entries are written in the background so requests
// never wait for them; old entries are pruned by a retention setting.
package audit

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"bin/internal/storage"
)

// Sources of entries.
const (
	Console = "console"
	S3      = "s3"
)

// Anonymous is the actor of unsigned requests.
const Anonymous = "(anonymous)"

// RetentionSetting holds how many days entries are kept; "0" keeps them forever.
const RetentionSetting = "audit_retention_days"

// DefaultRetentionDays applies until the setting is changed.
const DefaultRetentionDays = 30

// DownloadsSetting, "true", also records downloads (S3 GetObject, console
// downloads and ZIPs), with their size. Off by default: on busy servers reads
// far outnumber writes and the log grows accordingly.
const DownloadsSetting = "audit_downloads"

const (
	queueSize     = 4096
	batchSize     = 256
	pruneInterval = time.Hour
)

// Refused requests of callers nobody identified are recorded one by one only
// up to these limits per minute; the rest are counted and summed up in one
// entry (see endWindow). Anyone can send them, so they must not be able to
// fill the disk with the log or bury what matters in it.
const (
	refusedWindow    = time.Minute
	refusedPerRemote = 60
	refusedTotal     = 600
)

// RefusedAction is the action of the entry that sums up refused requests.
const RefusedAction = "RefusedRequests"

// Recorder queues entries and writes them in batches. A nil *Recorder
// records nothing, so handlers can run without one (e.g. in tests).
type Recorder struct {
	store *storage.Store
	log   *slog.Logger
	queue chan storage.AuditEntry
	flush chan chan struct{}
	stop  context.CancelFunc
	done  chan struct{}

	mu      sync.Mutex
	dropped int64
	refused map[string]int // refused requests recorded in this window, by remote
	total   int            // and in all
	skipped map[string]int // refused requests not recorded in this window, by source

	// The downloads setting, read once per config epoch (a write may have
	// changed it) instead of on every download.
	dlMu    sync.Mutex
	dlEpoch uint64
	dlOn    bool
	dlRead  bool
}

// DownloadsOn reports whether downloads are recorded too.
func (r *Recorder) DownloadsOn(ctx context.Context) bool {
	if r == nil {
		return false
	}
	epoch := r.store.ConfigEpoch()
	r.dlMu.Lock()
	defer r.dlMu.Unlock()
	if !r.dlRead || r.dlEpoch != epoch {
		v, ok, err := r.store.Setting(ctx, DownloadsSetting)
		if err != nil {
			return r.dlOn // keep the last known value through a transient error
		}
		r.dlOn, r.dlEpoch, r.dlRead = ok && v == "true", epoch, true
	}
	return r.dlOn
}

// New starts a recorder writing to store.
func New(store *storage.Store, log *slog.Logger) *Recorder {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Recorder{
		store: store,
		log:   log,
		queue: make(chan storage.AuditEntry, queueSize),
		flush: make(chan chan struct{}),
		stop:  cancel,
		done:  make(chan struct{}),

		refused: map[string]int{},
		skipped: map[string]int{},
	}
	go r.run(ctx)
	return r
}

// Record queues an entry. When the queue is full (the database cannot keep
// up) the entry is dropped and counted, rather than slowing requests down.
func (r *Recorder) Record(e storage.AuditEntry) {
	if r == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	clipEntry(&e)
	select {
	case r.queue <- e:
	default:
		r.mu.Lock()
		r.dropped++
		r.mu.Unlock()
	}
}

// RecordUnidentified queues the entry of a request whose sender is not
// known: unsigned, with a wrong signature, or not signed in. Refused ones are
// limited; see refusedWindow.
func (r *Recorder) RecordUnidentified(e storage.AuditEntry) {
	if r == nil {
		return
	}
	if e.Status >= 400 {
		r.mu.Lock()
		skip := r.total >= refusedTotal || r.refused[e.Remote] >= refusedPerRemote
		if skip {
			r.skipped[e.Source]++
		} else {
			r.total++
			r.refused[e.Remote]++
		}
		r.mu.Unlock()
		if skip {
			return
		}
	}
	r.Record(e)
}

// endWindow starts counting refused requests anew, and records how many were
// left out of the log.
func (r *Recorder) endWindow() {
	r.mu.Lock()
	skipped := r.skipped
	r.refused, r.total, r.skipped = map[string]int{}, 0, map[string]int{}
	r.mu.Unlock()
	for source, n := range skipped {
		r.write(storage.AuditEntry{
			At: time.Now(), Source: source, Actor: Anonymous, Action: RefusedAction, Status: 403,
			Resource: strconv.Itoa(n) + " more refused requests were not recorded one by one",
		})
		r.log.Warn("too many refused requests to record one by one", "source", source, "not_recorded", n)
	}
}

// clipEntry bounds the texts of an entry: most come from the request, whose
// sender could otherwise store up to a header's worth of them each time.
func clipEntry(e *storage.AuditEntry) {
	for _, f := range []struct {
		s   *string
		max int
	}{
		{&e.Actor, 256}, {&e.Action, 64}, {&e.Bucket, 255}, {&e.Resource, 2560}, // two keys and their buckets
		{&e.Error, 128}, {&e.Remote, 64}, {&e.RequestID, 128},
	} {
		*f.s = clip(*f.s, f.max)
	}
}

// clip shortens s to at most max bytes, without splitting a character.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	const mark = "…"
	n := max - len(mark)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + mark
}

// Flush waits until every entry queued so far is stored.
func (r *Recorder) Flush() {
	if r == nil {
		return
	}
	ack := make(chan struct{})
	select {
	case r.flush <- ack:
		<-ack
	case <-r.done:
	}
}

// Close stores what is queued and stops the recorder.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.stop()
	<-r.done
}

func (r *Recorder) run(ctx context.Context) {
	defer close(r.done)
	prune := time.NewTicker(pruneInterval)
	defer prune.Stop()
	window := time.NewTicker(refusedWindow)
	defer window.Stop()
	r.prune()
	for {
		select {
		case e := <-r.queue:
			r.write(e)
		case ack := <-r.flush:
			r.drain()
			close(ack)
		case <-prune.C:
			r.prune()
		case <-window.C:
			r.endWindow()
		case <-ctx.Done():
			r.drain()
			r.endWindow()
			return
		}
	}
}

// write stores first plus whatever else is already queued, in batches.
func (r *Recorder) write(first storage.AuditEntry) {
	batch := []storage.AuditEntry{first}
	for len(batch) < batchSize {
		select {
		case e := <-r.queue:
			batch = append(batch, e)
			continue
		default:
		}
		break
	}
	if err := r.store.AddAudit(context.Background(), batch...); err != nil {
		r.log.Error("cannot write the audit log", "entries", len(batch), "err", err)
	}
	r.mu.Lock()
	dropped := r.dropped
	r.dropped = 0
	r.mu.Unlock()
	if dropped > 0 {
		r.log.Warn("audit log queue was full; entries were dropped", "dropped", dropped)
	}
}

func (r *Recorder) drain() {
	for {
		select {
		case e := <-r.queue:
			r.write(e)
		default:
			return
		}
	}
}

// RetentionDays returns the configured retention.
func RetentionDays(ctx context.Context, store *storage.Store) (int, error) {
	v, ok, err := store.Setting(ctx, RetentionSetting)
	if err != nil || !ok {
		return DefaultRetentionDays, err
	}
	days, err := strconv.Atoi(v)
	if err != nil || days < 0 {
		return DefaultRetentionDays, nil
	}
	return days, nil
}

func (r *Recorder) prune() {
	ctx := context.Background()
	days, err := RetentionDays(ctx, r.store)
	if err != nil || days == 0 {
		return
	}
	n, err := r.store.PruneAudit(ctx, time.Now().AddDate(0, 0, -days))
	if err != nil {
		r.log.Error("cannot prune the audit log", "err", err)
	} else if n > 0 {
		r.log.Info("pruned the audit log", "entries", n, "retention_days", days)
	}
}
