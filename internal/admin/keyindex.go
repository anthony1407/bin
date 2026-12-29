package admin

import (
	"hash/maphash"
	"strings"

	"github.com/minio/minio-go/v7"
)

// keyIndex remembers something about each key of a remote listing, which may
// have millions, without the keys: only a 64-bit hash of each, seeded anew
// every time. Two keys of a million share one with a probability of about 1 in
// 40 million; the later one then stands for both, which can only skip or
// repeat a copy, and the next run, with another seed, puts it right.
type keyIndex[V any] struct {
	seed maphash.Seed
	m    map[uint64]V
}

func newKeyIndex[V any]() *keyIndex[V] {
	return &keyIndex[V]{seed: maphash.MakeSeed(), m: map[uint64]V{}}
}

func (x *keyIndex[V]) hash(s string) uint64 { return maphash.String(x.seed, s) }

func (x *keyIndex[V]) put(key string, v V) { x.m[x.hash(key)] = v }

func (x *keyIndex[V]) get(key string) (V, bool) {
	v, ok := x.m[x.hash(key)]
	return v, ok
}

// remoteETags indexes the ETags of a remote listing by relative key.
type remoteETags struct{ *keyIndex[uint64] }

func newRemoteETags() remoteETags { return remoteETags{newKeyIndex[uint64]()} }

func (x remoteETags) add(key, etag string) { x.put(key, x.hash(etag)) }

// is reports whether the remote has key with this ETag.
func (x remoteETags) is(key, etag string) bool {
	h, ok := x.get(key)
	return ok && h == x.hash(etag)
}

func remoteETag(obj minio.ObjectInfo) string { return strings.Trim(obj.ETag, `"`) }
