package checker

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Wave Q-D: host-IP race on the FIRST cycle (ip check mode). The cycle-level
// guard in CheckAllProxies only covers its own call path; checkByIP can be
// reached with an unresolved pc.currentIP (startup fan-out racing the IP
// fetch, or a runtime checkMethod switch landing mid-cycle). The fix is the
// lazy singleflight: checkByIP resolves the host IP on demand through
// GetCurrentIP (ipFetchMu collapses concurrent misses, 1h cache afterwards)
// instead of emitting meaningless "host IP unknown" verdicts.
//
// Endpoint semantics (mirrors production, where ONE echo URL serves both
// vantages): ipEcho is pc.ipCheck — the HOST IP endpoint fetched DIRECT by
// GetCurrentIP (pc.httpClient); proxyEcho is the URL checkByIP fetches
// THROUGH the proxy transport (the proxy's egress IP).

// newLazyHostIPChecker builds a ProxyChecker with an empty currentIP (first
// cycle): ipEcho answers hostIP after `delay` and counts direct hits;
// proxyEcho answers proxyIP through the proxy client. Returns the checker,
// the proxy-side echo server and the ipEcho hit counter.
func newLazyHostIPChecker(t *testing.T, delay time.Duration, hostIP, proxyIP string) (*ProxyChecker, *httptest.Server, *int32) {
	t.Helper()
	var hits int32
	ipEcho := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		time.Sleep(delay)
		w.Write([]byte(hostIP))
	}))
	t.Cleanup(ipEcho.Close)

	proxyEcho := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(proxyIP))
	}))
	t.Cleanup(proxyEcho.Close)

	pc := &ProxyChecker{
		ipCheck:    ipEcho.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
	return pc, proxyEcho, &hits
}

// TestCheckByIP_LazyHostIP_FirstCycleConcurrentWorkers is the Q-D RED pin:
// N concurrent first-cycle workers with an EMPTY currentIP and a slow host-IP
// endpoint must produce ZERO "host IP unknown" verdicts — all of them
// coalesce into a single on-demand fetch and compare against the resolved
// host IP.
func TestCheckByIP_LazyHostIP_FirstCycleConcurrentWorkers(t *testing.T) {
	// host 203.0.113.7, proxy egress 198.51.100.50 (different) => success.
	pc, proxyEcho, hits := newLazyHostIPChecker(t, 300*time.Millisecond, "203.0.113.7", "198.51.100.50")

	const workers = 8
	var wg sync.WaitGroup
	outcomes := make([]checkOutcome, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			outcomes[idx] = pc.checkByIP(proxyEcho.Client(), proxyEcho.URL)
		}(i)
	}
	wg.Wait()

	for i, o := range outcomes {
		if o.err != nil && strings.Contains(o.err.Error(), "host IP unknown") {
			t.Errorf("worker %d: first-cycle fan-out must not produce 'host IP unknown' verdicts, got %v", i, o.err)
		}
		if !o.success {
			t.Errorf("worker %d: expected success verdict (proxy egress != host IP), got %+v", i, o)
		}
	}
	// Singleflight: all 8 concurrent misses collapse into ONE endpoint hit.
	if got := atomic.LoadInt32(hits); got != 1 {
		t.Errorf("ip echo endpoint hits = %d, want 1 (concurrent misses must coalesce)", got)
	}
}

// TestCheckByIP_SecondCycleCacheUnchanged pins the "цикл 2 работает как
// прежде" half: once resolved, the host IP is served from the cache — the
// endpoint is NOT hit again within hostIPCacheTTL.
func TestCheckByIP_SecondCycleCacheUnchanged(t *testing.T) {
	pc, proxyEcho, hits := newLazyHostIPChecker(t, 10*time.Millisecond, "203.0.113.7", "198.51.100.50")

	if o := pc.checkByIP(proxyEcho.Client(), proxyEcho.URL); !o.success {
		t.Fatalf("first call: expected success, got %v", o.err)
	}
	if o := pc.checkByIP(proxyEcho.Client(), proxyEcho.URL); !o.success {
		t.Fatalf("second call: expected success, got %v", o.err)
	}
	if got := atomic.LoadInt32(hits); got != 1 {
		t.Errorf("ip echo endpoint hits = %d, want 1 (second cycle must serve from cache)", got)
	}
}

// TestCheckByIP_HostIPOutageKeepsFallback pins that the lazy resolution does
// NOT paper over a real outage: when the host IP endpoint is unreachable, the
// verdict still reports "host IP unknown" (the comparison would be
// meaningless) instead of misdiagnosing a transparent-proxy leak.
func TestCheckByIP_HostIPOutageKeepsFallback(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close() // connection refused

	proxyEcho := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("198.51.100.50"))
	}))
	defer proxyEcho.Close()

	pc := &ProxyChecker{
		ipCheck:    deadURL,
		httpClient: &http.Client{Timeout: 2 * time.Second},
	}
	o := pc.checkByIP(proxyEcho.Client(), proxyEcho.URL)
	if o.err == nil || !strings.Contains(o.err.Error(), "host IP unknown") {
		t.Fatalf("outage must keep the 'host IP unknown' fallback verdict, got %v", o.err)
	}
}
