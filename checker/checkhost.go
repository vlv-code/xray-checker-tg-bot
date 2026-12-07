package checker

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"xray-checker/logger"
)

// CheckHostNodeResult holds individual node check results
type CheckHostNodeResult struct {
	Node    string        `json:"node"`
	Country string        `json:"country"`
	City    string        `json:"city"`
	IP      string        `json:"ip"`
	Success bool          `json:"success"`
	Latency time.Duration `json:"latency"`
	Error   string        `json:"error"`
}

// CheckHostSummary contains the aggregate check result for a host
type CheckHostSummary struct {
	Host           string                `json:"host"`
	CheckKind      string                `json:"checkKind,omitempty"`
	RequestID      string                `json:"request_id"`
	PermanentLink  string                `json:"permanent_link"`
	Results        []CheckHostNodeResult `json:"results"`
	RUAvailable    bool                  `json:"ru_available"`
	WorldAvailable bool                  `json:"world_available"`
	Verdict        string                `json:"verdict"`
}

// RUStats returns the total, successful, and average latency for RU nodes.
func (s *CheckHostSummary) RUStats() (total int, success int, avgLatency time.Duration) {
	if s == nil {
		return 0, 0, 0
	}
	var latSum time.Duration
	for _, r := range s.Results {
		if strings.EqualFold(r.Country, "ru") {
			total++
			if r.Success {
				success++
				latSum += r.Latency
			}
		}
	}
	if success > 0 {
		avgLatency = latSum / time.Duration(success)
	}
	return
}

// WorldStats returns the total, successful, and average latency for non-RU nodes.
func (s *CheckHostSummary) WorldStats() (total int, success int, avgLatency time.Duration) {
	if s == nil {
		return 0, 0, 0
	}
	var latSum time.Duration
	for _, r := range s.Results {
		if !strings.EqualFold(r.Country, "ru") {
			total++
			if r.Success {
				success++
				latSum += r.Latency
			}
		}
	}
	if success > 0 {
		avgLatency = latSum / time.Duration(success)
	}
	return
}

var (
	// DefaultFastRUNodes are the Russian nodes used for quick diagnostics.
	// Pinned to the live fleet (https://check-host.net/nodes/hosts, verified
	// 2026-11-27): ru2 was retired upstream, ru1 is its replacement.
	DefaultFastRUNodes = []string{"ru1.node.check-host.net", "ru3.node.check-host.net"}

	// DefaultFastWorldNodes are the representative global nodes. fi1 (Finland)
	// was retired upstream 2026-11-27; se1 keeps a Nordic vantage.
	DefaultFastWorldNodes = []string{
		"de1.node.check-host.net",
		"nl1.node.check-host.net",
		"se1.node.check-host.net",
		"pl2.node.check-host.net",
		"us1.node.check-host.net",
	}

	// DefaultWorldwideNodes are selected for full multi-region audits.
	// Same live-fleet pin as above: ru2→ru1, fi1→se1.
	DefaultWorldwideNodes = []string{
		// Russia
		"ru1.node.check-host.net", "ru3.node.check-host.net",
		// Europe
		"de1.node.check-host.net", "nl1.node.check-host.net", "se1.node.check-host.net",
		"pl2.node.check-host.net", "uk1.node.check-host.net", "fr2.node.check-host.net",
		"ch1.node.check-host.net", "es1.node.check-host.net",
		// Americas
		"us1.node.check-host.net", "us5.node.check-host.net", "ca1.node.check-host.net", "br1.node.check-host.net",
		// Asia & Middle East
		"jp1.node.check-host.net", "sg1.node.check-host.net", "hk1.node.check-host.net",
		"kz1.node.check-host.net", "tr1.node.check-host.net",
	}
)

// droppedNodeWarnTTL is the re-warn window for dropped-node WARNs (wave
// Q-E): within the window a repeated dropped node stays silent; after it,
// one WARN per window per process.
const droppedNodeWarnTTL = 60 * time.Minute

// droppedNodeWarns dedups the "check-host dropped requested node" WARN:
// clients here are frequently constructed per audit, so a per-client set
// would reset every cycle and re-spam the log (the wave-P1 fleet rot
// produced two WARNs per host per audit on every instance). The dedup
// carries a TTL (wave Q-E): the anti-spam intent is preserved — at most one
// WARN per dropped node per window instead of per cycle — while a
// TRANSIENT drop (429 / partial accept) re-warns after the window instead
// of being swallowed for the whole process lifetime.
var droppedNodeWarns = newOnceSet(droppedNodeWarnTTL, nil)

// onceSet is a tiny concurrency-safe dedup set: add reports whether the key
// is NEW (exactly one concurrent caller wins). With ttl <= 0 a key is new
// exactly once per process lifetime (P1-WIP semantics — the zero value keeps
// that behavior, so the original TestOnceSet_* pins run unmodified); with
// ttl > 0 the entry expires and re-arms after the window (Q-E). now injects
// the clock for deterministic TTL tests (nil = time.Now).
type onceSet struct {
	m   sync.Map
	ttl time.Duration
	now func() time.Time
}

func newOnceSet(ttl time.Duration, now func() time.Time) *onceSet {
	return &onceSet{ttl: ttl, now: now}
}

func (s *onceSet) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *onceSet) add(key string) bool {
	if s.ttl <= 0 {
		_, loaded := s.m.LoadOrStore(key, struct{}{})
		return !loaded
	}
	now := s.currentTime()
	expiry := now.Add(s.ttl)
	v, loaded := s.m.LoadOrStore(key, expiry)
	if !loaded {
		return true // first sight: warn
	}
	exp, ok := v.(time.Time)
	if !ok || now.Before(exp) {
		return false // inside the window: silence
	}
	// Expired entry: re-arm it. Exactly one concurrent caller wins the CAS
	// (same previous expiry value), so a post-expiry thundering herd emits a
	// single re-warn, never a burst.
	return s.m.CompareAndSwap(key, v, expiry)
}

// rateLimiter implements a token bucket rate limiter.
type rateLimiter struct {
	mu         sync.Mutex
	rate       float64 // tokens per second
	burst      float64
	tokens     float64
	lastRefill time.Time
}

func newRateLimiter(rate float64, burst int) *rateLimiter {
	return &rateLimiter{
		rate:       rate,
		burst:      float64(burst),
		tokens:     float64(burst),
		lastRefill: time.Now(),
	}
}

func (rl *rateLimiter) Wait(ctx context.Context) error {
	for {
		rl.mu.Lock()
		now := time.Now()
		elapsed := now.Sub(rl.lastRefill).Seconds()
		rl.lastRefill = now
		rl.tokens += elapsed * rl.rate
		if rl.tokens > rl.burst {
			rl.tokens = rl.burst
		}

		if rl.tokens >= 1.0 {
			rl.tokens -= 1.0
			rl.mu.Unlock()
			return nil
		}

		needed := 1.0 - rl.tokens
		waitSec := needed / rl.rate
		rl.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(waitSec * float64(time.Second))):
		}
	}
}

// CheckHostClient handles communication with check-host.net API
type CheckHostClient struct {
	BaseURL      string
	HTTPClient   *http.Client
	PollInterval time.Duration
	limiter      *rateLimiter
}

// NewCheckHostClient creates a new CheckHostClient
func NewCheckHostClient(baseURL string, pollInterval time.Duration) *CheckHostClient {
	if baseURL == "" {
		baseURL = "https://check-host.net"
	}
	if pollInterval <= 0 {
		pollInterval = 1500 * time.Millisecond
	}
	jar, _ := cookiejar.New(nil)
	return &CheckHostClient{
		BaseURL: baseURL,
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
			Jar:     jar,
		},
		PollInterval: pollInterval,
		limiter:      newRateLimiter(4.0, 4), // 4 requests/sec, burst 4
	}
}

type checkInitResponse struct {
	Ok            int                    `json:"ok"`
	RequestID     string                 `json:"request_id"`
	PermanentLink string                 `json:"permanent_link"`
	Nodes         map[string]interface{} `json:"nodes"`
	Error         string                 `json:"error"`
}

// isSafeRequestID reports whether id may be embedded in a check-host poll URL
// path. Real request ids are alphanumeric tokens; anything outside
// [A-Za-z0-9_-] (traversal, query/fragment injection, whitespace, control
// characters) is rejected — wave Q-K.
func isSafeRequestID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// CheckTCP runs a TCP connection check on host (host:port) using specified nodes
func (c *CheckHostClient) CheckTCP(ctx context.Context, host string, nodes []string) (*CheckHostSummary, error) {
	return c.checkInternal(ctx, "check-tcp", host, nodes)
}

// CheckPing runs an ICMP ping check on host (domain or IP) using specified nodes
func (c *CheckHostClient) CheckPing(ctx context.Context, host string, nodes []string) (*CheckHostSummary, error) {
	return c.checkInternal(ctx, "check-ping", host, nodes)
}

func (c *CheckHostClient) checkInternal(ctx context.Context, checkType, host string, nodes []string) (*CheckHostSummary, error) {
	if len(nodes) == 0 {
		nodes = append(DefaultFastRUNodes, DefaultFastWorldNodes...)
	}

	// 1. Send check request
	q := url.Values{}
	q.Set("host", host)
	for _, n := range nodes {
		q.Add("node", n)
	}

	reqURL := fmt.Sprintf("%s/%s?%s", c.BaseURL, checkType, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	if c.limiter != nil {
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, err
		}
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send check request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("check-host init returned status %d", resp.StatusCode)
	}

	var initResp checkInitResponse
	// Cap the decode at 64KB: the API response is small JSON, and a corrupt or
	// hostile endpoint must not be able to stream unbounded data into memory.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&initResp); err != nil {
		return nil, fmt.Errorf("failed to parse init response: %w", err)
	}
	if initResp.Ok != 1 || initResp.RequestID == "" {
		return nil, fmt.Errorf("check-host failed: %s", initResp.Error)
	}
	// Wave Q-K: RequestID is upstream-controlled and lands in the poll URL
	// path below (and in CheckHostSummary). A malformed id (path traversal,
	// query injection, control characters) would steer those requests; fail
	// closed unless it matches the charset check-host.net actually emits.
	if !isSafeRequestID(initResp.RequestID) {
		return nil, fmt.Errorf("check-host init returned an unsafe request id (len %d)", len(initResp.RequestID))
	}

	// Node metadata from initResp.Nodes: map[nodeID] -> [country, countryName, city, ip, asn]
	nodeMeta := make(map[string]CheckHostNodeResult)
	for nID, raw := range initResp.Nodes {
		var res CheckHostNodeResult
		res.Node = nID
		if arr, ok := raw.([]interface{}); ok {
			if len(arr) > 0 {
				if c, ok := arr[0].(string); ok {
					res.Country = strings.ToLower(c)
				}
			}
			if len(arr) > 2 {
				if city, ok := arr[2].(string); ok {
					res.City = city
				}
			}
			if len(arr) > 3 {
				if ip, ok := arr[3].(string); ok {
					res.IP = ip
				}
			}
		}
		nodeMeta[nID] = res
	}

	// check-host.net silently drops unknown/retired requested nodes: their IDs
	// never appear in the accepted node list nor in check-result. Warn once per
	// dropped node per process (see droppedNodeWarns); the completion loop below
	// tracks accepted nodes only.
	for _, nID := range nodes {
		if _, accepted := nodeMeta[nID]; !accepted {
			if droppedNodeWarns.add(nID) {
				logger.Warn("check-host dropped requested node %s (host %s): not in accepted node list", nID, host)
			}
		}
	}

	// 2. Poll for results
	resultURL := fmt.Sprintf("%s/check-result/%s", c.BaseURL, initResp.RequestID)
	ticker := time.NewTicker(c.PollInterval)
	defer ticker.Stop()

	var finalResults map[string]interface{}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			if c.limiter != nil {
				if err := c.limiter.Wait(ctx); err != nil {
					return nil, err
				}
			}

			resReq, err := http.NewRequestWithContext(ctx, http.MethodGet, resultURL, nil)
			if err != nil {
				return nil, err
			}
			resReq.Header.Set("Accept", "application/json")
			resReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

			resResp, err := c.HTTPClient.Do(resReq)
			if err != nil {
				continue
			}

			var resultMap map[string]interface{}
			err = json.NewDecoder(io.LimitReader(resResp.Body, 64<<10)).Decode(&resultMap)
			resResp.Body.Close()
			if err != nil {
				continue
			}

			// Check if all ACCEPTED nodes have finished (non-nil results).
			// Requested-but-dropped nodes never appear in check-result and
			// would otherwise stall polling until the context deadline.
			// Accepted-but-pending (nil) nodes still keep the poll waiting.
			allFinished := true
			for nID := range nodeMeta {
				val, exists := resultMap[nID]
				if !exists || val == nil {
					allFinished = false
					break
				}
			}

			finalResults = resultMap
			if allFinished {
				goto DonePolling
			}
		}
	}

DonePolling:
	resultsList := make([]CheckHostNodeResult, 0, len(nodeMeta))
	ruCount, ruSuccess := 0, 0
	worldCount, worldSuccess := 0, 0

	for nID, meta := range nodeMeta {
		rawVal := finalResults[nID]
		if rawVal != nil {
			if arr, ok := rawVal.([]interface{}); ok && len(arr) > 0 {
				// 1. TCP result format: [{"time": float, "address": "..."}] or [{"error": "..."}]
				if item, ok := arr[0].(map[string]interface{}); ok {
					if t, ok := item["time"].(float64); ok {
						meta.Success = true
						meta.Latency = time.Duration(t * float64(time.Second))
					} else if errMsg, ok := item["error"].(string); ok {
						meta.Success = false
						meta.Error = errMsg
					}
				} else if attempts, ok := arr[0].([]interface{}); ok {
					// 2. Ping result format: [[["OK", float, "ip"], ["OK", float], ...]]
					for _, attRaw := range attempts {
						if att, ok := attRaw.([]interface{}); ok && len(att) >= 2 {
							if status, ok := att[0].(string); ok && status == "OK" {
								meta.Success = true
								if t, ok := att[1].(float64); ok {
									meta.Latency = time.Duration(t * float64(time.Second))
								}
								break
							}
						}
					}
				}
			}
		} else {
			meta.Success = false
			meta.Error = "No response / pending"
		}

		if meta.Country == "ru" {
			ruCount++
			if meta.Success {
				ruSuccess++
			}
		} else {
			worldCount++
			if meta.Success {
				worldSuccess++
			}
		}

		resultsList = append(resultsList, meta)
	}

	// Sort results: RU first, then alphabetically by country and city
	sort.Slice(resultsList, func(i, j int) bool {
		if resultsList[i].Country == "ru" && resultsList[j].Country != "ru" {
			return true
		}
		if resultsList[i].Country != "ru" && resultsList[j].Country == "ru" {
			return false
		}
		if resultsList[i].Country != resultsList[j].Country {
			return resultsList[i].Country < resultsList[j].Country
		}
		return resultsList[i].City < resultsList[j].City
	})

	ruAvailable := ruSuccess > 0
	worldAvailable := worldSuccess > 0

	summary := &CheckHostSummary{
		Host:           host,
		CheckKind:      strings.TrimPrefix(checkType, "check-"),
		RequestID:      initResp.RequestID,
		PermanentLink:  initResp.PermanentLink,
		Results:        resultsList,
		RUAvailable:    ruAvailable,
		WorldAvailable: worldAvailable,
		Verdict:        EvaluateCheckHostVerdict(ruAvailable, worldAvailable),
	}

	return summary, nil
}

// EvaluateCheckHostVerdict returns neutral, objective availability verdict
func EvaluateCheckHostVerdict(ruAvailable, worldAvailable bool) string {
	switch {
	case !ruAvailable && worldAvailable:
		return "Хост недоступен из узлов РФ, но отвечает из зарубежных сетей (Европа/США)"
	case !ruAvailable && !worldAvailable:
		return "Хост недоступен как из РФ, так и из других стран"
	case ruAvailable && worldAvailable:
		return "Хост доступен из всех проверяемых сетей"
	default:
		return "Хост доступен из РФ, но недоступен из части внешних сетей"
	}
}

// FormatCheckHostReport formats full Check-Host results into clean Telegram markdown
func FormatCheckHostReport(summary *CheckHostSummary) string {
	var sb strings.Builder

	// Explicit kind→label map (wave O-A1): "tcp" → "(TCP)", "ping" →
	// "(PING)"; unknown/empty kinds keep the historical "(TCP)" label for
	// back-compat instead of relying on a catch-all default branch.
	kindLabels := map[string]string{
		"tcp":  "(TCP)",
		"ping": "(PING)",
	}
	kindLabel := kindLabels[summary.CheckKind]
	if kindLabel == "" {
		kindLabel = "(TCP)"
	}
	sb.WriteString(fmt.Sprintf("🌐 <b>Результаты Check-Host для</b> <code>%s</code> <b>%s:</b>\n\n", html.EscapeString(summary.Host), kindLabel))

	var ruLines, euLines, amLines, asLines []string

	for _, res := range summary.Results {
		icon := "✅"
		statusText := fmt.Sprintf("%.0f ms", float64(res.Latency.Milliseconds()))
		if !res.Success {
			icon = "❌"
			statusText = res.Error
			if statusText == "" {
				statusText = "Timeout"
			}
		}
		// External API data must be escaped exactly once before it lands in
		// the HTML-parse-mode Telegram message.
		statusText = html.EscapeString(statusText)

		line := fmt.Sprintf("  • %s (%s): %s %s", html.EscapeString(res.City), html.EscapeString(strings.ToUpper(res.Country)), icon, statusText)

		switch res.Country {
		case "ru":
			ruLines = append(ruLines, line)
		case "de", "nl", "fi", "pl", "uk", "gb", "fr", "ch", "es", "at", "bg", "it", "ro", "se":
			euLines = append(euLines, line)
		case "us", "ca", "br":
			amLines = append(amLines, line)
		default:
			asLines = append(asLines, line)
		}
	}

	if len(ruLines) > 0 {
		sb.WriteString("🇷🇺 <b>Россия:</b>\n")
		sb.WriteString(strings.Join(ruLines, "\n"))
		sb.WriteString("\n\n")
	}

	if len(euLines) > 0 {
		sb.WriteString("🇪🇺 <b>Европа:</b>\n")
		sb.WriteString(strings.Join(euLines, "\n"))
		sb.WriteString("\n\n")
	}

	if len(amLines) > 0 {
		sb.WriteString("🇺🇸 <b>Америка:</b>\n")
		sb.WriteString(strings.Join(amLines, "\n"))
		sb.WriteString("\n\n")
	}

	if len(asLines) > 0 {
		sb.WriteString("🌏 <b>Азия / Другие:</b>\n")
		sb.WriteString(strings.Join(asLines, "\n"))
		sb.WriteString("\n\n")
	}

	if summary.Verdict != "" {
		sb.WriteString(fmt.Sprintf("💡 <b>Вывод:</b> <i>%s</i>\n", html.EscapeString(summary.Verdict)))
	}

	if summary.PermanentLink != "" {
		sb.WriteString(fmt.Sprintf("🔗 <a href=\"%s\">Постоянная ссылка на отчёт</a>\n", html.EscapeString(summary.PermanentLink)))
	}

	return sb.String()
}
