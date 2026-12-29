package storage

import "sync"

// Hot read paths (object lookups, buckets, access keys) are served from
// in-memory caches. Every committed write to the database advances an epoch,
// which empties the caches that depend on it: they never need to know which
// rows a write touched, and a cached value is never older than the last write
// that could have changed it.
//
// There are two epochs. The object epoch is for object lookups. The config
// epoch is for everything else that is cached: buckets and their settings,
// access keys, groups, revoked share links and settings. Storing an object
// changes none of those, so a busy bucket does not make every request look up
// its key again. A write says what it changes (see writeKind); one that does
// not say empties everything.
//
// Ordering makes this safe without locking readers against writers: a reader
// takes the epoch before querying, and a writer advances it only after its
// commit. Whatever a reader caches under epoch e was read no earlier than e
// began; if a commit landed meanwhile, the epoch has moved on and the entry
// is never served.

// writeKind is what a write changes, as far as the caches are concerned.
type writeKind uint8

const (
	writesAnything writeKind = iota
	// writesObjects: only objects and what is stored with them. The usage
	// counters of the buckets table change too, but no cache holds them.
	writesObjects
	// writesUncached: only what no cache holds, such as the audit log,
	// unfinished uploads, and the progress of copies.
	writesUncached
)

// ConfigEpoch returns the current epoch of everything but objects. Callers
// caching data derived from the store take it before reading and discard
// their entries once it changes. Object data must not be cached by it.
func (s *Store) ConfigEpoch() uint64 { return s.configEpoch.Load() }

// bump advances the epochs a write affects. Call it after a write commits,
// never before.
func (s *Store) bump(kind writeKind) {
	switch kind {
	case writesUncached:
	case writesObjects:
		s.objectEpoch.Add(1)
	default:
		s.objectEpoch.Add(1)
		s.configEpoch.Add(1)
	}
}

// EpochCache is a bounded map whose entries are valid for one epoch only.
type EpochCache[K comparable, V any] struct {
	mu    sync.RWMutex
	epoch uint64
	max   int
	m     map[K]V
}

// NewEpochCache returns a cache holding at most max entries; when full, it
// starts over rather than tracking recency, which keeps hits lock-cheap.
func NewEpochCache[K comparable, V any](max int) *EpochCache[K, V] {
	return &EpochCache[K, V]{max: max, m: map[K]V{}}
}

// Get returns the value cached for k during epoch.
func (c *EpochCache[K, V]) Get(k K, epoch uint64) (V, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.epoch != epoch {
		var zero V
		return zero, false
	}
	v, ok := c.m[k]
	return v, ok
}

// Put caches v for k, read during epoch. Values from an epoch older than the
// cache's are dropped; a newer epoch empties the cache first.
func (c *EpochCache[K, V]) Put(k K, v V, epoch uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case epoch < c.epoch:
		return
	case epoch > c.epoch || len(c.m) >= c.max:
		c.epoch = epoch
		clear(c.m)
	}
	c.m[k] = v
}
