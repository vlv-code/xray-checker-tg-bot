package nodes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"xray-checker/authlimit"
)

// Wave Q-C: per-IP brute-force limiter on the node ingest endpoint
// (POST /api/v1/nodes/report). Bearer tokens are sha256-compared constant
// time, but without a lockout an attacker can try unlimited tokens per
// second. The limiter reuses the web basic-auth AuthLimiter semantics
// (shared authlimit package): N failures from one IP lock that IP out for
// the lock duration; successes reset the counter; other IPs are unaffected.

// synthetic fixture token — not a real secret (public repo).
const ratelimitTestToken = "synthetic-ingest-token-qc"

func newRateLimitedRegistry(t *testing.T, lim *authlimit.Limiter) (*Registry, http.HandlerFunc) {
	t.Helper()
	r := NewRegistry([]NodeConfig{{Name: "ratelimit-node", Token: ratelimitTestToken}}, nil, nil)
	r.SetAuthLimiter(lim)
	return r, r.HandleReport()
}

func postIngest(handler http.HandlerFunc, remoteAddr, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/nodes/report", strings.NewReader(`{}`))
	req.RemoteAddr = remoteAddr
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

// TestNodeIngestRateLimit_LockoutAndRecovery pins the core contract: after
// maxFailures bearer failures from one IP, even the CORRECT token is refused
// from that IP (locked out); a different IP is unaffected; after the lock
// duration passes the correct token works again.
func TestNodeIngestRateLimit_LockoutAndRecovery(t *testing.T) {
	_, handler := newRateLimitedRegistry(t, authlimit.NewLimiter(3, 150*time.Millisecond, time.Minute))

	ip1 := "198.51.100.10:5001"
	ip2 := "198.51.100.11:5002"

	// 3 failures from ip1 (wrong bearer).
	for i := 1; i <= 3; i++ {
		rec := postIngest(handler, ip1, "synthetic-wrong-token")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d: expected 401, got %d", i, rec.Code)
		}
	}

	// 4th request from ip1 carries the CORRECT token but the IP is locked:
	// refused (wave Q-C deviation note: the audit text said 403; the shared
	// AuthLimiter contract — and the node reporter's retry semantics — use
	// 429 Too Many Requests + Retry-After, same as the web basic-auth
	// middleware this limiter is reused from).
	rec := postIngest(handler, ip1, ratelimitTestToken)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked IP with correct token: expected 429, got %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("locked response must carry Retry-After")
	}

	// A different IP is unaffected — correct token accepted.
	rec = postIngest(handler, ip2, ratelimitTestToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("other IP with correct token: expected 200, got %d", rec.Code)
	}

	// After the lock duration passes, ip1's correct token works again.
	time.Sleep(200 * time.Millisecond)
	rec = postIngest(handler, ip1, ratelimitTestToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("after TTL: expected 200, got %d", rec.Code)
	}
}

// TestNodeIngestRateLimit_LegitFlowNotBlocked pins the anti-false-positive
// side: a legitimate node reporting on its normal cadence (here: a burst of
// consecutive good reports from one IP, far beyond maxFailures) is NEVER
// locked — successes reset the failure counter.
func TestNodeIngestRateLimit_LegitFlowNotBlocked(t *testing.T) {
	_, handler := newRateLimitedRegistry(t, authlimit.NewLimiter(5, 30*time.Second, time.Minute))

	const ip = "203.0.113.9:4000"
	for i := 1; i <= 20; i++ {
		rec := postIngest(handler, ip, ratelimitTestToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("legit report %d: expected 200, got %d (legit flow must never be locked)", i, rec.Code)
		}
	}
}

// TestNodeIngestRateLimit_ConcurrentSmoke is the race pin: mixed good/bad
// traffic from two IPs under concurrency must stay consistent (CI runs
// -race). Every response is one of 200/401/429 and no panic/deadlock.
func TestNodeIngestRateLimit_ConcurrentSmoke(t *testing.T) {
	_, handler := newRateLimitedRegistry(t, authlimit.NewLimiter(5, 50*time.Millisecond, time.Minute))

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			ip := "192.0.2.1:6000"
			if g%2 == 1 {
				ip = "192.0.2.2:6001"
			}
			for i := 0; i < 10; i++ {
				bearer := ratelimitTestToken
				if i%3 == 0 {
					bearer = "synthetic-wrong-token"
				}
				rec := postIngest(handler, ip, bearer)
				switch rec.Code {
				case http.StatusOK, http.StatusUnauthorized, http.StatusTooManyRequests:
				default:
					t.Errorf("unexpected status %d", rec.Code)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
