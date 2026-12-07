// Package authlimit provides a per-IP brute-force limiter for authentication
// endpoints. Wave Q-C extracted it from web/handlers.go so the node ingest
// endpoint (nodes.Registry.HandleReport) can reuse the exact same semantics —
// the nodes package cannot import web (web imports nodes), so the limiter
// lives in a dependency-free leaf package.
//
// Semantics are unchanged from the web basic-auth middleware:
//   - bearer/basic failures accumulate per client IP within window;
//   - reaching maxFailures locks the IP out for lockDuration;
//   - a successful authentication resets the counter;
//   - the failure map is swept when it grows beyond 1000 stale entries.
package authlimit

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Limiter tracks per-IP authentication failures and locks out IPs that reach
// maxFailures within window. Safe for concurrent use (CI runs -race).
type Limiter struct {
	mu           sync.Mutex
	maxFailures  int
	lockDuration time.Duration
	window       time.Duration
	failures     map[string]*failureRecord
}

type failureRecord struct {
	count       int
	firstFail   time.Time
	lockedUntil time.Time
}

// NewLimiter builds a limiter with the given failure threshold, lockout
// duration and counting window.
func NewLimiter(maxFailures int, lockDuration time.Duration, window time.Duration) *Limiter {
	return &Limiter{
		maxFailures:  maxFailures,
		lockDuration: lockDuration,
		window:       window,
		failures:     make(map[string]*failureRecord),
	}
}

// MaxFailures returns the configured failure threshold (log messages).
func (l *Limiter) MaxFailures() int { return l.maxFailures }

// LockDuration returns the configured lockout duration (log messages and
// Retry-After hints).
func (l *Limiter) LockDuration() time.Duration { return l.lockDuration }

// IsLocked reports whether ip is currently in lockout.
func (l *Limiter) IsLocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.failures[ip]
	if !ok {
		return false
	}
	return time.Now().Before(rec.lockedUntil)
}

// RecordFailure registers one failed authentication for ip and returns
// whether THIS failure triggered the lockout, plus the in-window failure
// count.
func (l *Limiter) RecordFailure(ip string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()

	if len(l.failures) > 1000 {
		for k, v := range l.failures {
			if now.Sub(v.firstFail) > 10*time.Minute && now.After(v.lockedUntil) {
				delete(l.failures, k)
			}
		}
	}

	rec, ok := l.failures[ip]
	if !ok || now.Sub(rec.firstFail) > l.window {
		rec = &failureRecord{
			count:     1,
			firstFail: now,
		}
		l.failures[ip] = rec
	} else {
		rec.count++
	}

	if rec.count >= l.maxFailures {
		rec.lockedUntil = now.Add(l.lockDuration)
		return true, rec.count
	}
	return false, rec.count
}

// RecordSuccess clears the failure counter for ip (a legitimate node on its
// normal cadence never accumulates failures).
func (l *Limiter) RecordSuccess(ip string) {
	l.mu.Lock()
	delete(l.failures, ip)
	l.mu.Unlock()
}

// ClientIP extracts the IP from r.RemoteAddr, stripping the port.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
