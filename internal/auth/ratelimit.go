package auth

import (
	"sync"
	"time"
)

// Limiter is a per-key token bucket. It is intentionally in-memory: for a
// two-person deployment a single process owns the whole state.
type Limiter struct {
	mu       sync.Mutex
	buckets  map[string]*bucket
	burst    float64
	perToken time.Duration
	lastGC   time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewLimiter allows burst events immediately and refills one token every
// perToken. e.g. NewLimiter(10, 90*time.Second) == 10 tries per 15 minutes.
func NewLimiter(burst int, perToken time.Duration) *Limiter {
	if burst < 1 {
		burst = 1
	}
	if perToken <= 0 {
		perToken = time.Second
	}
	return &Limiter{
		buckets:  make(map[string]*bucket),
		burst:    float64(burst),
		perToken: perToken,
		lastGC:   time.Now(),
	}
}

// Allow consumes one token for key at time now.
func (l *Limiter) Allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.gcLocked(now)

	b, ok := l.buckets[key]
	if !ok {
		l.buckets[key] = &bucket{tokens: l.burst - 1, last: now}
		return true
	}
	elapsed := now.Sub(b.last)
	if elapsed > 0 {
		b.tokens += float64(elapsed) / float64(l.perToken)
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Reset drops all state; used by tests.
func (l *Limiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buckets = make(map[string]*bucket)
}

// gcLocked evicts idle buckets so a long-running process does not grow without
// bound. Callers must hold the mutex.
func (l *Limiter) gcLocked(now time.Time) {
	if now.Sub(l.lastGC) < 10*time.Minute || len(l.buckets) < 1024 {
		return
	}
	for k, b := range l.buckets {
		if now.Sub(b.last) > 30*time.Minute {
			delete(l.buckets, k)
		}
	}
	l.lastGC = now
}
