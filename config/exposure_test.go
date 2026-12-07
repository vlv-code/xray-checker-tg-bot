package config

import "testing"

// TestWarnUnauthenticatedExposure pins the Q-A startup-spark predicate: the
// dashboard + API + /metrics are mounted WITHOUT auth whenever web is enabled,
// not public and metrics are unprotected. The predicate is a pure function of
// the effective config (no CLIConfig global), so the whole decision matrix is
// table-tested here. Behavior is unchanged by the wave — this only decides
// WHEN the startup WARN fires (see app/server.go buildServeMux).
func TestWarnUnauthenticatedExposure(t *testing.T) {
	tests := []struct {
		name             string
		webEnabled       bool
		webPublic        bool
		metricsProtected bool
		metricsHost      string
		want             bool
	}{
		// The stock default combo: everything on, no auth, wildcard bind.
		{"default combo exposes", true, false, false, "0.0.0.0", true},
		// Explicit auth: the exposure is closed, stay silent.
		{"protected metrics", true, false, true, "0.0.0.0", false},
		{"public mode requires protected", true, true, true, "0.0.0.0", false},
		// Web off: the predicate does not fire (plan scope is the dashboard
		// exposure; metrics-only exposure is out of Q-A scope).
		{"web disabled", false, false, false, "0.0.0.0", false},
		// Loopback binds are not network exposure.
		{"ipv4 loopback", true, false, false, "127.0.0.1", false},
		{"ipv4 loopback 127/8", true, false, false, "127.5.5.5", false},
		{"ipv6 loopback", true, false, false, "::1", false},
		{"localhost name", true, false, false, "localhost", false},
		{"localhost case-insensitive", true, false, false, "LOCALHOST", false},
		// Empty host = wildcard bind in Go's http.Server (all interfaces).
		{"empty host is wildcard", true, false, false, "", true},
		// Explicit non-loopback addresses.
		{"external ipv4", true, false, false, "198.51.100.10", true},
		{"external ipv6", true, false, false, "2001:db8::1", true},
		// Unprotected metrics on a protected web... impossible: web-public
		// requires metrics-protected (Validate), so public+unprotected never
		// reaches the open-mount branch; predicate still stays false there
		// because webPublic short-circuits.
		{"public without protected (invalid combo, predicate silent)", true, true, false, "0.0.0.0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WarnUnauthenticatedExposure(tt.webEnabled, tt.webPublic, tt.metricsProtected, tt.metricsHost); got != tt.want {
				t.Errorf("WarnUnauthenticatedExposure(%v, %v, %v, %q) = %v, want %v",
					tt.webEnabled, tt.webPublic, tt.metricsProtected, tt.metricsHost, got, tt.want)
			}
		})
	}
}
