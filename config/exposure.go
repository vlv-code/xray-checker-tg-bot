package config

import (
	"net"
	"strings"
)

// WarnUnauthenticatedExposure is the Q-A startup-spark predicate: it reports
// whether the effective config mounts the web dashboard + API + /metrics
// WITHOUT authentication on a non-loopback host. The stock defaults
// (web-enabled=true, web-public=false, metrics-protected=false,
// metrics-host=0.0.0.0) hit this case, and the /metrics `address` label
// carries host:port of every proxy — visible to anyone reachable on the
// network.
//
// The predicate is deliberately PURE (no CLIConfig global, no side effects):
// app/server.go calls it once at startup and logs a WARN. Behavior of the
// server is unchanged — defaults are not flipped and no new flags are added
// (spark, not flap; changing security defaults requires a separate explicit
// user decision).
func WarnUnauthenticatedExposure(webEnabled, webPublic, metricsProtected bool, metricsHost string) bool {
	if !webEnabled || webPublic || metricsProtected {
		return false
	}
	return !isLoopbackHost(metricsHost)
}

// isLoopbackHost reports whether a listen host is bound to loopback only.
// Empty host means wildcard bind in Go's http.Server (all interfaces), so it
// is NOT loopback. "localhost" is matched case-insensitively; IP literals go
// through net.ParseIP so the full 127/8 range and ::1 are covered.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
