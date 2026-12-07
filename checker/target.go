package checker

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"xray-checker/logger"
	"xray-checker/models"
)

// TargetDiagResult holds the check outcome for one target endpoint.
type TargetDiagResult struct {
	URL        string        `json:"url"`
	Success    bool          `json:"success"`
	StatusCode int           `json:"status_code"`
	Latency    time.Duration `json:"latency"`
	Error      string        `json:"error,omitempty"`
}

// NodeHealth holds reachability results for a proxy server node itself.
type NodeHealth struct {
	ResolvedIP string        `json:"resolved_ip,omitempty"`
	DNSErr     string        `json:"dns_err,omitempty"`
	DNSLatency time.Duration `json:"dns_latency,omitempty"`
	TCPPing    time.Duration `json:"tcp_ping,omitempty"`
	TCPErr     string        `json:"tcp_err,omitempty"`
	UDPPing    time.Duration `json:"udp_ping,omitempty"`
	UDPErr     string        `json:"udp_err,omitempty"`
	TLSErr     string        `json:"tls_err,omitempty"`
	TLSLatency time.Duration `json:"tls_latency,omitempty"`
}

// ProxyDiagReport holds diagnostic results across all target endpoints for one proxy.
type ProxyDiagReport struct {
	ProxyName  string              `json:"proxy_name"`
	Protocol   string              `json:"protocol"`
	Server     string              `json:"server"`
	Port       int                 `json:"port"`
	StableID   string              `json:"stable_id"`
	NodeHealth NodeHealth          `json:"node_health"`
	CheckHost  *CheckHostSummary   `json:"check_host,omitempty"`
	Chebur     *CheburcheckSummary `json:"chebur,omitempty"`
	Targets    []TargetDiagResult  `json:"targets"`
	Status     string              `json:"status"` // "online", "degraded", "offline", "disabled"
	Verdict    string              `json:"verdict"`
	Disabled   bool                `json:"disabled,omitempty"`
}

// TargetManager manages the list of target endpoints to test proxies against.
type TargetManager struct {
	mu      sync.RWMutex
	targets []string
}

// NewTargetManager creates a new TargetManager with initial targets.
func NewTargetManager(initialTargets []string) *TargetManager {
	tm := &TargetManager{
		targets: make([]string, 0),
	}
	for _, t := range initialTargets {
		// A dropped persisted target is silently lost otherwise — surface the
		// target and the validation reason so operators can fix the stored list.
		if err := tm.AddTarget(t); err != nil {
			logger.Warn("Dropping invalid initial target %q: %v", t, err)
		}
	}
	if len(tm.targets) == 0 {
		tm.targets = []string{
			"https://cp.cloudflare.com/generate_204",
			"https://www.gstatic.com/generate_204",
		}
	}
	return tm
}

// GetTargets returns a copy of current target URLs.
func (tm *TargetManager) GetTargets() []string {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	out := make([]string, len(tm.targets))
	copy(out, tm.targets)
	return out
}

// nat64WellKnownPrefix is 64:ff9b::/96 (RFC 6052): the well-known NAT64
// prefix under which an IPv4 address is embedded in the final 32 bits — an
// IPv6 transition path that can reach private/reserved IPv4 space.
var nat64WellKnownPrefix = net.IPNet{
	IP:   net.ParseIP("64:ff9b::").To16(),
	Mask: net.CIDRMask(96, 128),
}

func isBlockedTargetIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4.IsLoopback() || ip4.IsPrivate() || ip4.IsLinkLocalUnicast() || ip4.IsUnspecified() || ip4.IsMulticast() {
			return true
		}
		if ip4[0] == 0 || (ip4[0] == 169 && ip4[1] == 254) {
			return true
		}
		if ip4[0] == 100 && (ip4[1]&0xc0) == 64 {
			return true
		}
		// 198.18.0.0/15: RFC 2544 benchmarking range; 240.0.0.0/4: reserved
		// (former class E). Neither is routable public space. v4-mapped IPv6
		// (::ffff:a.b.c.d) already lands here via To4().
		if (ip4[0] == 198 && ip4[1] == 18) || ip4[0] >= 240 {
			return true
		}
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	return nat64WellKnownPrefix.Contains(ip)
}

// validateTargetURL enforces the SSRF guard for check-target URLs. Hostname
// checks cover literal IPs and the localhost/.local suffix families only:
// DNS is deliberately NOT resolved here, because targets are always dialed
// VIA the proxy transport (see RunDiagnostics), so a DNS name pointing at
// private space never routes from this host — and resolving it at config
// time would add a network dependency to validation (graceful degradation
// over crash-loops). The range blocks in isBlockedTargetIP close the
// non-routable IP literal surface (loopback, private, CGNAT, link-local,
// benchmark, reserved, NAT64).
func validateTargetURL(rawURL string) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, fmt.Errorf("target URL cannot be empty")
	}

	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid URL: must be http or https with valid host")
	}

	hostname := u.Hostname()
	if hostname == "" {
		return nil, fmt.Errorf("missing host in target URL")
	}

	if strings.EqualFold(hostname, "localhost") || strings.HasSuffix(strings.ToLower(hostname), ".localhost") || strings.HasSuffix(strings.ToLower(hostname), ".local") {
		return nil, fmt.Errorf("SSRF: local host %q is blocked", hostname)
	}

	if ip := net.ParseIP(hostname); ip != nil {
		if isBlockedTargetIP(ip) {
			return nil, fmt.Errorf("SSRF: access to private/reserved IP %s is blocked", ip)
		}
	}

	return u, nil
}

// AddTarget adds a validated target URL to the list.
func (tm *TargetManager) AddTarget(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if _, err := validateTargetURL(rawURL); err != nil {
		return err
	}

	tm.mu.Lock()
	defer tm.mu.Unlock()

	for _, existing := range tm.targets {
		if strings.EqualFold(existing, rawURL) {
			return fmt.Errorf("target URL already exists")
		}
	}

	tm.targets = append(tm.targets, rawURL)
	return nil
}

// RemoveTarget removes a target URL.
func (tm *TargetManager) RemoveTarget(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	tm.mu.Lock()
	defer tm.mu.Unlock()

	idx := -1
	for i, existing := range tm.targets {
		if strings.EqualFold(existing, rawURL) {
			idx = i
			break
		}
	}

	if idx == -1 {
		return fmt.Errorf("target URL not found")
	}

	tm.targets = append(tm.targets[:idx], tm.targets[idx+1:]...)
	return nil
}

// SetTargets atomically replaces the targets list with validated targets.
func (tm *TargetManager) SetTargets(newTargets []string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	valid := make([]string, 0, len(newTargets))
	for _, t := range newTargets {
		t = strings.TrimSpace(t)
		if _, err := validateTargetURL(t); err == nil {
			valid = append(valid, t)
		}
	}
	if len(valid) > 0 {
		tm.targets = valid
	}
}

// CheckSingleTarget tests an endpoint via the provided http.Client.
func CheckSingleTarget(client *http.Client, targetURL string) TargetDiagResult {
	var ttfb time.Duration
	start := time.Now()
	trace := &httptrace.ClientTrace{
		GotFirstResponseByte: func() {
			ttfb = time.Since(start)
		},
	}
	ctx := httptrace.WithClientTrace(context.Background(), trace)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return TargetDiagResult{
			URL:     targetURL,
			Success: false,
			Error:   err.Error(),
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return TargetDiagResult{
			URL:     targetURL,
			Success: false,
			Latency: time.Since(start),
			Error:   simplifyError(err),
		}
	}
	defer resp.Body.Close()

	if ttfb == 0 {
		ttfb = time.Since(start)
	}

	success := resp.StatusCode >= 200 && resp.StatusCode < 400
	var errStr string
	if !success {
		errStr = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}

	return TargetDiagResult{
		URL:        targetURL,
		Success:    success,
		StatusCode: resp.StatusCode,
		Latency:    ttfb,
		Error:      errStr,
	}
}

func simplifyError(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "context deadline exceeded") || strings.Contains(s, "Client.Timeout") || strings.Contains(s, "i/o timeout"):
		return "Timeout"
	case strings.Contains(s, "EOF"):
		return "EOF / Connection reset"
	case strings.Contains(s, "connection refused"):
		return "Connection refused"
	case strings.Contains(s, "no such host"):
		return "DNS resolution error"
	case strings.Contains(s, "certificate has expired"):
		return "Certificate expired"
	case strings.Contains(s, "certificate is not trusted") || strings.Contains(s, "unknown authority"):
		return "Untrusted certificate"
	default:
		return s
	}
}

// IsUDPProto returns true if the proxy protocol operates over UDP/QUIC rather than TCP.
func IsUDPProto(proto string) bool {
	p := strings.ToLower(strings.TrimSpace(proto))
	return p == "hysteria" || p == "hysteria2" || p == "tuic" || p == "wireguard"
}

// ProbeNodeHealth runs direct low-level reachability tests against the proxy node server.
func ProbeNodeHealth(server string, port int, protocol string, security string, sni string, allowInsecure bool) NodeHealth {
	var health NodeHealth

	// 1. DNS Resolution
	targetIP := server
	if net.ParseIP(server) != nil {
		health.ResolvedIP = server
	} else {
		dnsStart := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
		defer cancel()

		var r net.Resolver
		ips, err := r.LookupIP(ctx, "ip", server)
		health.DNSLatency = time.Since(dnsStart)
		if err != nil {
			health.DNSErr = simplifyError(err)
			return health
		}
		if len(ips) == 0 {
			health.DNSErr = "No IP found"
			return health
		}
		health.ResolvedIP = ips[0].String()
		targetIP = health.ResolvedIP
	}

	// For UDP-based protocols (Hysteria, Hysteria2, TUIC, Wireguard), test UDP reachability
	// directly since the node listens on UDP/QUIC rather than TCP.
	if IsUDPProto(protocol) {
		udpAddr := net.JoinHostPort(targetIP, fmt.Sprintf("%d", port))
		udpStart := time.Now()
		conn, err := net.DialTimeout("udp", udpAddr, 2500*time.Millisecond)
		if err != nil {
			health.UDPErr = simplifyError(err)
			return health
		}
		defer conn.Close()

		_ = conn.SetDeadline(time.Now().Add(1000 * time.Millisecond))
		_, err = conn.Write([]byte{0x00})
		if err != nil {
			health.UDPErr = simplifyError(err)
			return health
		}

		// Check if remote actively rejects via ICMP port unreachable or responds
		buf := make([]byte, 512)
		n, rErr := conn.Read(buf)
		if rErr != nil {
			errMsg := strings.ToLower(rErr.Error())
			if errors.Is(rErr, syscall.ECONNREFUSED) || strings.Contains(errMsg, "refused") {
				health.UDPErr = "connection refused (ICMP unreachable)"
				return health
			}
			var netErr net.Error
			if errors.As(rErr, &netErr) && netErr.Timeout() {
				// Silence after a garbage datagram is EXPECTED from QUIC
				// (Hysteria2/TUIC) and WireGuard servers — they drop invalid
				// packets without answering. A timeout proves nothing either
				// way, so report it as inconclusive (no error, no ping)
				// instead of condemning healthy nodes.
				return health
			}
			health.UDPErr = simplifyError(rErr)
			health.UDPPing = 0
			return health
		}
		if n > 0 {
			health.UDPPing = time.Since(udpStart)
			if health.UDPPing == 0 {
				health.UDPPing = time.Microsecond
			}
		}
		return health
	}

	// 2. TCP Ping
	tcpAddr := net.JoinHostPort(targetIP, fmt.Sprintf("%d", port))
	tcpStart := time.Now()
	conn, err := net.DialTimeout("tcp", tcpAddr, 2500*time.Millisecond)
	if err != nil {
		// Record a ping only on a successful dial: a timed-out dial would
		// otherwise expose a bogus ~2500ms "ping" in diagnostics.
		health.TCPErr = simplifyError(err)
		return health
	}
	health.TCPPing = time.Since(tcpStart)
	if health.TCPPing == 0 {
		health.TCPPing = time.Microsecond
	}
	defer conn.Close()

	// 3. TLS Probe (if security == "tls")
	if strings.EqualFold(security, "tls") {
		serverName := sni
		if serverName == "" {
			serverName = server
		}
		tlsConf := &tls.Config{
			ServerName:         serverName,
			InsecureSkipVerify: allowInsecure,
		}
		tlsConn := tls.Client(conn, tlsConf)
		_ = tlsConn.SetDeadline(time.Now().Add(2500 * time.Millisecond))
		tlsStart := time.Now()
		if err := tlsConn.Handshake(); err != nil {
			health.TLSErr = simplifyError(err)
		} else {
			health.TLSLatency = time.Since(tlsStart)
		}
	}

	return health
}

// DetermineVerdict produces a health status and concise root-cause diagnosis.
// End-to-end target connectivity through the proxy tunnel is the primary source of truth.
func DetermineVerdict(proto string, health NodeHealth, targets []TargetDiagResult) (status string, verdict string) {
	successCount := 0
	eofCount := 0
	forbiddenCount := 0
	timeoutCount := 0

	for _, t := range targets {
		if t.Success {
			successCount++
		} else {
			errLow := strings.ToLower(t.Error)
			if strings.Contains(errLow, "403") {
				forbiddenCount++
			} else if strings.Contains(errLow, "eof") || strings.Contains(errLow, "reset") {
				eofCount++
			} else if strings.Contains(errLow, "timeout") {
				timeoutCount++
			}
		}
	}

	// 1. If all targets succeeded, the proxy is 100% online!
	if len(targets) > 0 && successCount == len(targets) {
		return "online", "Полностью исправен"
	}

	// 2. If some targets succeeded, it is degraded
	if successCount > 0 {
		return "degraded", fmt.Sprintf("Частичная доступность (%d/%d сайтов доступны)", successCount, len(targets))
	}

	// 3. If no targets succeeded, investigate the root cause using low-level probes:
	if health.DNSErr != "" {
		return "offline", fmt.Sprintf("Сбой DNS домена ноды (%s)", health.DNSErr)
	}

	if IsUDPProto(proto) && health.UDPErr != "" {
		if strings.Contains(strings.ToLower(health.UDPErr), "refused") || strings.Contains(strings.ToLower(health.UDPErr), "unreachable") {
			return "offline", "UDP-порт недоступен (ICMP Port Unreachable / сервис остановлен)"
		}
		return "offline", fmt.Sprintf("Сбой UDP подключения (%s)", health.UDPErr)
	}

	if !IsUDPProto(proto) && health.TCPErr != "" {
		if strings.Contains(health.TCPErr, "Timeout") {
			return "offline", "Нода не отвечает на TCP (таймаут: хост недоступен с узла проверки)"
		}
		if strings.Contains(strings.ToLower(health.TCPErr), "refused") {
			return "offline", "TCP-соединение сброшено (порт закрыт / сервис на ноде остановлен)"
		}
		return "offline", fmt.Sprintf("Сбой TCP подключения (%s)", health.TCPErr)
	}

	if !IsUDPProto(proto) && health.TLSErr != "" {
		return "offline", fmt.Sprintf("Сбой TLS рукопожатия (%s)", health.TLSErr)
	}

	if forbiddenCount > 0 {
		return "offline", "Ограничение доступа со стороны целевых сервисов (HTTP 403 / Cloudflare Challenge)"
	}
	if eofCount > 0 {
		return "offline", "Сервер сбросил сессию (ошибка авторизации/UUID или закрыто сервером)"
	}
	if timeoutCount > 0 {
		return "offline", "Таймаут проксирования через туннель"
	}

	return "offline", "Проксирование через туннель завершилось ошибкой"
}

// EnrichVerdictWithCheckHost enriches a diagnostic verdict with objective Check-Host findings
func EnrichVerdictWithCheckHost(verdict string, ch *CheckHostSummary, dnsErr ...string) string {
	if ch == nil {
		return verdict
	}
	hasDNSErr := len(dnsErr) > 0 && dnsErr[0] != ""
	switch {
	case !ch.RUAvailable && ch.WorldAvailable:
		return fmt.Sprintf("%s | Check-Host: хост недоступен из узлов РФ, но отвечает из зарубежных сетей", verdict)
	case !ch.RUAvailable && !ch.WorldAvailable:
		if hasDNSErr {
			return fmt.Sprintf("%s | Check-Host: домен не резолвится также и на внешних узлах (РФ и Мир)", verdict)
		}
		return fmt.Sprintf("%s | Check-Host: хост недоступен как из РФ, так и из других стран", verdict)
	case ch.RUAvailable && ch.WorldAvailable:
		if hasDNSErr {
			return fmt.Sprintf("%s | Check-Host: внешние узлы смогли отрезолвить домен (возможен локальный сбой DNS на узле проверки)", verdict)
		}
		return fmt.Sprintf("%s | Check-Host: хост отвечает из РФ и других стран (вероятна фильтрация/DPI на узле проверки)", verdict)
	default:
		return fmt.Sprintf("%s | Check-Host: хост доступен из РФ, но недоступен из части внешних сетей", verdict)
	}
}

// EnrichVerdictWithCheckHostForProto wraps EnrichVerdictWithCheckHost and,
// for UDP-protocol proxies, appends the TCP-only caveat: the Check-Host API
// cannot verify UDP services, so the line reports TCP port reachability only
// (user decision 2026-11-16).
func EnrichVerdictWithCheckHostForProto(verdict string, ch *CheckHostSummary, proto, dnsErr string) string {
	enriched := EnrichVerdictWithCheckHost(verdict, ch, dnsErr)
	if ch != nil && IsUDPProto(proto) {
		enriched += " (TCP до порта; UDP не проверяется)"
	}
	return enriched
}

// alignTargetErrorsWithNodeHealth adjusts target error messages when the proxy tunnel
// could not be established at all (all targets failed due to low-level node DNS/TCP/UDP failure).
// If at least one target succeeded, the tunnel IS up and functioning, so target errors are preserved!
func alignTargetErrorsWithNodeHealth(health NodeHealth, proto string, targets []TargetDiagResult) {
	successCount := 0
	for _, t := range targets {
		if t.Success {
			successCount++
		}
	}
	if successCount > 0 {
		return // Tunnel is up and working, preserve real target-level error messages
	}

	if health.DNSErr != "" {
		for tIdx := range targets {
			if !targets[tIdx].Success {
				targets[tIdx].Error = fmt.Sprintf("Туннель не поднят (сбой DNS ноды: %s)", health.DNSErr)
			}
		}
	} else if health.TCPErr != "" {
		for tIdx := range targets {
			if !targets[tIdx].Success {
				targets[tIdx].Error = fmt.Sprintf("Туннель не поднят (сбой TCP ноды: %s)", health.TCPErr)
			}
		}
	} else if IsUDPProto(proto) && health.UDPErr != "" {
		for tIdx := range targets {
			if !targets[tIdx].Success {
				targets[tIdx].Error = fmt.Sprintf("Туннель не поднят (сбой UDP ноды: %s)", health.UDPErr)
			}
		}
	}
}

// RunDiagnostics executes concurrent tests against all given targets for each proxy.
func (pc *ProxyChecker) RunDiagnostics(targets []string) []ProxyDiagReport {
	// Singleflight (wave Q-J): user refresh taps arrive as concurrent bot
	// goroutines; without this guard N taps launch N full sweeps (SOCKS probes
	// + Check-Host polls per proxy). A tap landing mid-sweep is skipped with a
	// nil result — callers already treat nil as "no reports" (telegram
	// diag_cache serves only non-empty caches; the node report builder ranges
	// over the slice).
	if !pc.diagRunning.CompareAndSwap(false, true) {
		logger.Warn("Diagnostics refresh skipped: a sweep is already running")
		return nil
	}
	defer pc.diagRunning.Store(false)

	pc.mu.RLock()
	proxies := make([]*models.ProxyConfig, len(pc.proxies))
	copy(proxies, pc.proxies)
	diagConcurrency := pc.checkConcurrency
	diagTimeoutSec := pc.ipCheckTimeout
	pc.mu.RUnlock()

	if len(targets) == 0 {
		targets = []string{
			"https://cp.cloudflare.com/generate_204",
			"https://www.gstatic.com/generate_204",
		}
	}

	results := make([]ProxyDiagReport, len(proxies))
	var wg sync.WaitGroup

	// Bound the fan-out the same way CheckAllProxies does: every goroutine
	// opens its own SOCKS connections, spawns per-target probes, and offline
	// proxies add a synchronous Check-Host poll — a large subscription must
	// not launch all of that in a single burst.
	var sem chan struct{}
	if diagConcurrency > 0 {
		sem = make(chan struct{}, diagConcurrency)
	}

	type chCacheEntry struct {
		summary *CheckHostSummary
		err     error
	}
	var chCache sync.Map
	var chMu sync.Map

	// Cheburcheck enrichment shares the same dedup/singleflight pattern; the
	// cache is keyed by the bare server host (the probe API has no port
	// concept, so UDP and TCP proxies with the same server share one entry).
	type chebCacheEntry struct {
		summary *CheburcheckSummary
		err     error
	}
	var chebCache sync.Map
	var chebMu sync.Map

	for i, p := range proxies {
		wg.Add(1)
		go func(idx int, proxy *models.ProxyConfig) {
			defer wg.Done()
			// Panic guard (wave Q-J): an unrecovered panic in this goroutine
			// would take down the whole process from a user-triggered
			// diagnostic. Degrade to a per-index failed report instead.
			defer func() {
				if r := recover(); r != nil {
					logger.Error("Diagnostics panic for proxy %q (idx %d): %v", proxy.Name, idx, r)
					results[idx] = ProxyDiagReport{
						ProxyName: proxy.Name,
						Protocol:  proxy.Protocol,
						Server:    proxy.Server,
						Port:      proxy.Port,
						StableID:  proxy.StableID,
						Status:    "error",
						Verdict:   "Внутренняя ошибка диагностики",
					}
				}
			}()
			if sem != nil {
				sem <- struct{}{}
				defer func() { <-sem }()
			}

			if pc.IsProxyDisabled(proxy) {
				results[idx] = ProxyDiagReport{
					ProxyName: proxy.Name,
					Protocol:  proxy.Protocol,
					Server:    proxy.Server,
					Port:      proxy.Port,
					StableID:  proxy.StableID,
					Status:    "disabled",
					Verdict:   "Проверка отключена в настройках бота",
					Disabled:  true,
				}
				return
			}

			proxyURL := fmt.Sprintf("socks5://127.0.0.1:%d", pc.startPort+proxy.Index)
			proxyURLParsed, err := url.Parse(proxyURL)
			if err != nil {
				results[idx] = ProxyDiagReport{
					ProxyName: proxy.Name,
					Protocol:  proxy.Protocol,
					Server:    proxy.Server,
					Port:      proxy.Port,
					StableID:  proxy.StableID,
					Targets: []TargetDiagResult{{
						URL:     "local socks5",
						Success: false,
						Error:   err.Error(),
					}},
					Status:  "offline",
					Verdict: "Ошибка конфигурации локального SOCKS5 порта",
				}
				return
			}

			diagTimeout := time.Duration(diagTimeoutSec) * time.Second
			if diagTimeout <= 0 {
				diagTimeout = 10 * time.Second
			}
			transport := &http.Transport{
				Proxy:             http.ProxyURL(proxyURLParsed),
				DisableKeepAlives: true,
			}
			defer transport.CloseIdleConnections()
			client := &http.Client{
				Transport: transport,
				Timeout:   diagTimeout,
			}

			// Run Node health probe in parallel with target tests
			var health NodeHealth
			var nodeWg sync.WaitGroup
			nodeWg.Add(1)
			go func() {
				defer nodeWg.Done()
				defer func() {
					if r := recover(); r != nil {
						logger.Error("Node health probe panic for %q: %v", proxy.Server, r)
					}
				}()
				health = ProbeNodeHealth(proxy.Server, proxy.Port, proxy.Protocol, proxy.Security, proxy.SNI, proxy.AllowInsecure)
			}()

			targetResults := make([]TargetDiagResult, len(targets))
			var innerWg sync.WaitGroup
			for tIdx, targetURL := range targets {
				innerWg.Add(1)
				go func(resIdx int, tURL string) {
					defer innerWg.Done()
					defer func() {
						if r := recover(); r != nil {
							logger.Error("Target check panic for %q: %v", tURL, r)
							targetResults[resIdx] = TargetDiagResult{URL: tURL, Success: false, Error: "внутренняя ошибка проверки"}
						}
					}()
					targetResults[resIdx] = CheckSingleTarget(client, tURL)
				}(tIdx, targetURL)
			}
			innerWg.Wait()
			nodeWg.Wait()

			// Align target errors with low-level node health only if ALL targets failed
			// (if at least one target succeeded, the tunnel is functioning and target errors are preserved)
			alignTargetErrorsWithNodeHealth(health, proxy.Protocol, targetResults)

			status, verdict := DetermineVerdict(proxy.Protocol, health, targetResults)

			var checkHostSummary *CheckHostSummary
			var cheburSummary *CheburcheckSummary
			// Run Check-Host if the node has connectivity issues.
			// Deduplicate checks across proxies sharing the same host/port to avoid rate-limiting and timeouts.
			if status == "offline" && proxy.Server != "" {
				// UDP-protocol proxies are checked the same way as TCP ones —
				// TCP to the subscription port: the Check-Host API has no UDP
				// probe, so port reachability is the best objective signal
				// available (user decision 2026-11-16).
				checkKey := fmt.Sprintf("tcp:%s:%d", proxy.Server, proxy.Port)

				var chSummary *CheckHostSummary
				var chErr error

				if cached, ok := chCache.Load(checkKey); ok {
					entry := cached.(*chCacheEntry)
					chSummary, chErr = entry.summary, entry.err
				} else {
					muAny, _ := chMu.LoadOrStore(checkKey, &sync.Mutex{})
					keyMu := muAny.(*sync.Mutex)
					keyMu.Lock()
					if cached, ok := chCache.Load(checkKey); ok {
						entry := cached.(*chCacheEntry)
						chSummary, chErr = entry.summary, entry.err
					} else {
						chClient := pc.GetCheckHostClient()
						if chClient == nil {
							chClient = NewCheckHostClient("", 1500*time.Millisecond)
						}
						chCtx, chCancel := context.WithTimeout(context.Background(), 12*time.Second)
						fastNodes := make([]string, 0, len(DefaultFastRUNodes)+len(DefaultFastWorldNodes))
						fastNodes = append(fastNodes, DefaultFastRUNodes...)
						fastNodes = append(fastNodes, DefaultFastWorldNodes...)

						if proxy.Port > 0 {
							targetHost := fmt.Sprintf("%s:%d", proxy.Server, proxy.Port)
							chSummary, chErr = chClient.CheckTCP(chCtx, targetHost, fastNodes)
						}
						chCancel()
						chCache.Store(checkKey, &chCacheEntry{summary: chSummary, err: chErr})
					}
					keyMu.Unlock()
				}

				if chErr == nil && chSummary != nil {
					checkHostSummary = chSummary
					verdict = EnrichVerdictWithCheckHostForProto(verdict, chSummary, proxy.Protocol, health.DNSErr)
				}

				// Cheburcheck enrichment (active RF blocking probes) follows the
				// same dedup/singleflight pattern, keyed by the bare server host.
				// Only runs when a client with active scanners is wired; any
				// error is logged and skipped — the verdict is never degraded by
				// Cheburcheck failures.
				chebKey := proxy.Server
				var chebSummary *CheburcheckSummary
				var chebErr error
				if cached, ok := chebCache.Load(chebKey); ok {
					entry := cached.(*chebCacheEntry)
					chebSummary, chebErr = entry.summary, entry.err
				} else {
					muAny, _ := chebMu.LoadOrStore(chebKey, &sync.Mutex{})
					keyMu := muAny.(*sync.Mutex)
					keyMu.Lock()
					if cached, ok := chebCache.Load(chebKey); ok {
						entry := cached.(*chebCacheEntry)
						chebSummary, chebErr = entry.summary, entry.err
					} else {
						chebClient := pc.GetCheburClient()
						if chebClient != nil && chebClient.HasCredentials() {
							chebCtx, chebCancel := context.WithTimeout(context.Background(), 12*time.Second)
							chebSummary, chebErr = chebClient.CheckTarget(chebCtx, chebKey)
							chebCancel()
						}
						chebCache.Store(chebKey, &chebCacheEntry{summary: chebSummary, err: chebErr})
					}
					keyMu.Unlock()
				}
				if chebErr != nil {
					logger.Warn("cheburcheck enrichment for %s skipped: %v", chebKey, chebErr)
				} else if chebSummary != nil {
					cheburSummary = chebSummary
					verdict = EnrichVerdictWithChebur(verdict, chebSummary)
				}
			}

			results[idx] = ProxyDiagReport{
				ProxyName:  proxy.Name,
				Protocol:   proxy.Protocol,
				Server:     proxy.Server,
				Port:       proxy.Port,
				StableID:   proxy.StableID,
				NodeHealth: health,
				CheckHost:  checkHostSummary,
				Chebur:     cheburSummary,
				Targets:    targetResults,
				Status:     status,
				Verdict:    verdict,
			}
		}(i, p)
	}

	wg.Wait()
	return results
}
