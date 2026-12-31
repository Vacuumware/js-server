package antispam

import (
	"sync"
	"time"
)

const (
	// MaxKeys caps the keys tracked by one limiter.
	MaxKeys = 100_000
	// IPLimit is the per-IP limit per IPWindow, shared by /t and /in.
	IPLimit  = 60
	IPWindow = time.Minute
	// TokenLimit is the number of submissions one token may make.
	TokenLimit = 20
	// sweepInterval is the shortest time between two sweeps of a full map.
	sweepInterval = time.Minute
)

// Limiter counts events per key until each key's expiry. It is a
// mutex-guarded map capped at a fixed number of keys; it fails closed when
// full.
type Limiter struct {
	mu        sync.Mutex
	limit     int
	maxKeys   int
	entries   map[string]*entry
	lastSweep time.Time
	swept     bool
}

type entry struct {
	count   int
	expires time.Time
}

// NewLimiter allows limit events per key, tracking at most maxKeys keys.
func NewLimiter(limit, maxKeys int) *Limiter {
	return &Limiter{limit: limit, maxKeys: maxKeys, entries: map[string]*entry{}}
}

// Allow counts one event for key and reports whether it is within the
// limit. expires is when a new or restarted count for key ends. An existing
// key updates in place, restarting its count once expired. A new key on a
// full map triggers a sweep of expired keys only if the last sweep was at
// least a minute ago; if the map is still full, the event is refused.
func (l *Limiter) Allow(key string, now, expires time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		if len(l.entries) >= l.maxKeys {
			l.sweep(now)
		}
		if len(l.entries) >= l.maxKeys {
			return false
		}
		e = &entry{expires: expires}
		l.entries[key] = e
	} else if !now.Before(e.expires) {
		*e = entry{expires: expires}
	}
	if e.count >= l.limit {
		return false
	}
	e.count++
	return true
}

func (l *Limiter) sweep(now time.Time) {
	if l.swept && now.Sub(l.lastSweep) < sweepInterval {
		return
	}
	l.swept, l.lastSweep = true, now
	for k, e := range l.entries {
		if !now.Before(e.expires) {
			delete(l.entries, k)
		}
	}
}

// Len returns the number of tracked keys.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}
