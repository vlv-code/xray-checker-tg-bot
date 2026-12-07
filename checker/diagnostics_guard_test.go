package checker

import (
	"strings"
	"sync"
	"testing"
	"time"

	"xray-checker/models"
)

// Wave Q-J: RunDiagnostics spawns per-proxy goroutines (plus inner node-health
// and target-check goroutines) with NO recover — a single panic inside any of
// them kills the whole process, and RunDiagnostics has no singleflight: N
// concurrent refresh taps (telegram callbacks) launch N full sweeps. Both
// defects are pinned here.

// TestRunDiagnostics_PanicInWorker_ProducesFailedReport is the recover RED
// pin: a panic inside one proxy's worker must not take the process down and
// must not drop the sibling reports — the panicking index gets a failed
// report instead. The seam is pc.disabledFilter, a func field executed
// inside the per-proxy goroutine (via IsProxyDisabled); production wires it
// from the bot's disabled list, the test injects a panic for one proxy.
//
// BEFORE the fix this test crashes the entire test binary (unrecovered panic
// in a goroutine) — the defect itself.
func TestRunDiagnostics_PanicInWorker_ProducesFailedReport(t *testing.T) {
	pc := &ProxyChecker{ipCheckTimeout: 1, startPort: 10800}
	pc.disabledFilter = func(server, stableID string) bool {
		if stableID == "s-boom" {
			panic("injected diagnostics panic")
		}
		return false
	}
	pc.UpdateProxies([]*models.ProxyConfig{
		{Name: "ok-proxy", Protocol: "vless", Server: "192.0.2.1", Port: 443, StableID: "s-ok", Index: 0},
		{Name: "boom-proxy", Protocol: "vless", Server: "192.0.2.2", Port: 443, StableID: "s-boom", Index: 1},
	})

	reports := pc.RunDiagnostics([]string{"http://127.0.0.1:1/nonexistent"})

	if len(reports) != 2 {
		t.Fatalf("expected 2 reports (panic must not drop siblings), got %d", len(reports))
	}
	if reports[1].Status != "error" {
		t.Errorf("panicked proxy report: Status = %q, want %q", reports[1].Status, "error")
	}
	if !strings.Contains(reports[1].Verdict, "Внутренняя ошибка") {
		t.Errorf("panicked proxy verdict = %q, want internal-error text", reports[1].Verdict)
	}
	if reports[1].ProxyName != "boom-proxy" {
		t.Errorf("failed report lost proxy identity: %q", reports[1].ProxyName)
	}
	if reports[0].Status == "error" {
		t.Errorf("healthy sibling must not be marked error: %+v", reports[0])
	}
}

// TestRunDiagnostics_SingleflightSkipsConcurrentSweep is the singleflight RED
// pin: while one sweep is in flight, a concurrent RunDiagnostics must return
// immediately with a nil result (the checkHostRunning skip pattern), NOT
// launch a second full sweep. The seam holds the first sweep inside its
// worker via the disabledFilter func field (which blocks until released).
func TestRunDiagnostics_SingleflightSkipsConcurrentSweep(t *testing.T) {
	pc := &ProxyChecker{ipCheckTimeout: 1, startPort: 10900}
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }

	pc.disabledFilter = func(server, stableID string) bool {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return false
	}
	pc.UpdateProxies([]*models.ProxyConfig{
		{Name: "p1", Protocol: "vless", Server: "192.0.2.3", Port: 443, StableID: "s1", Index: 0},
	})

	firstDone := make(chan []ProxyDiagReport, 1)
	go func() { firstDone <- pc.RunDiagnostics([]string{"http://127.0.0.1:1/x"}) }()

	// Wait until the first sweep is inside its worker (guard already held).
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first sweep did not start")
	}

	go func() { time.Sleep(300 * time.Millisecond); doRelease() }()

	start := time.Now()
	skipped := pc.RunDiagnostics([]string{"http://127.0.0.1:1/x"})
	elapsed := time.Since(start)
	doRelease() // unblock the first sweep even if the assertions below fail

	first := <-firstDone
	if len(first) != 1 {
		t.Errorf("first sweep must complete normally, got %d reports", len(first))
	}
	if skipped != nil {
		t.Errorf("concurrent refresh must be skipped with a nil result, got %d reports", len(skipped))
	}
	if elapsed > 150*time.Millisecond {
		t.Errorf("concurrent refresh blocked for %v — it must return immediately while a sweep runs", elapsed)
	}
}
