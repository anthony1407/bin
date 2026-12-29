package sigv4

import (
	"net"
	"net/http"
	"sync"
	"time"

	"bin/internal/s3/s3err"
)

// Generated secrets cannot be guessed, but root's is chosen by a person and
// may be short. Wrong signatures against a short secret are therefore counted
// per access key and address, as failed sign-ins are in the console. Longer
// secrets are left alone: a limit would add nothing there and would let
// anyone who knows a key ID get the key's own clients refused.

const (
	// guessableSecret is the length from which a secret is not limited.
	guessableSecret = 16
	maxGuesses      = 100
	guessWindow     = 15 * time.Minute
	// guessSweepAbove is how many tracked callers make fail drop the expired ones.
	guessSweepAbove = 10000
)

var errTooManyGuesses = s3err.ErrSlowDown.WithMessage(
	"Too many requests with a wrong signature. Try again later.")

// guessLimiter counts wrong signatures in windows of guessWindow. Its zero
// value is ready to use.
type guessLimiter struct {
	mu        sync.Mutex
	m         map[string]guessCount
	lastSweep time.Time
}

type guessCount struct {
	n     int
	since time.Time
}

func (c guessCount) expired(now time.Time) bool { return now.Sub(c.since) >= guessWindow }

func (g *guessLimiter) blocked(id string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.m[id]
	return ok && !c.expired(now) && c.n >= maxGuesses
}

func (g *guessLimiter) fail(id string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.m == nil {
		g.m = map[string]guessCount{}
	}
	c, ok := g.m[id]
	if !ok || c.expired(now) {
		c = guessCount{since: now}
	}
	c.n++
	g.m[id] = c
	if len(g.m) > guessSweepAbove && now.Sub(g.lastSweep) >= guessWindow {
		g.lastSweep = now
		for other, oc := range g.m {
			if oc.expired(now) {
				delete(g.m, other)
			}
		}
	}
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
