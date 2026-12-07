package subscription

import (
	"bytes"
	"strings"
	"testing"

	"xray-checker/logger"
)

// Wave Q-F: parseLineByLine logged the first 50 chars of every broken config
// line — for a vless link that is (almost) the whole uuid, i.e. the client
// credential, straight into the log. The skip-warn must scrub the line via
// RedactURL first. The uuid below is a SYNTHETIC fixture (public repo — never
// put real secrets in tests).
const scrubTestUUID = "f47ac10b-58cc-4372-a567-0e02b2c3d479"

// TestParse_SkipWarnScrubUUID is the Q-F RED pin: broken vless lines that
// reach parseLineByLine must still produce the "Skipping invalid config
// line" warn (debuggability), but the log must NOT contain the uuid, while
// the host stays visible for diagnostics.
func TestParse_SkipWarnScrubUUID(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantKeep string // substring that must SURVIVE redaction (debuggability)
	}{
		{
			// Invalid port => url.Parse fails => RedactURL best-effort branch
			// (strip userinfo after scheme, cut query).
			name:     "invalid port",
			line:     "vless://" + scrubTestUUID + "@198.51.100.1:notaport",
			wantKeep: "198.51.100.1",
		},
		{
			// Empty host => url.Parse succeeds => userinfo dropped wholesale.
			name:     "empty host",
			line:     "vless://" + scrubTestUUID + "@",
			wantKeep: "",
		},
		{
			// Truncated line: authority is ONLY the uuid (no '@', no host).
			// RedactURL's best-effort branch cannot strip that (it cuts at
			// '@'), so the scrub helper must redact the whole authority.
			name:     "uuid-only truncated authority",
			line:     "vless://" + scrubTestUUID,
			wantKeep: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Capture hook is package-global; the subscription suite runs
			// sequentially (no t.Parallel anywhere in the package), so the
			// swap is safe here.
			var buf bytes.Buffer
			restore := logger.SetOutputForTest(&buf)
			defer restore()

			p := NewParser()
			if _, err := p.Parse(tc.line); err == nil {
				t.Fatalf("broken line must not parse: %q", tc.line)
			}

			logged := buf.String()
			if !strings.Contains(logged, "Skipping invalid config line") {
				t.Fatalf("expected the skip warn to fire for %q, log = %q", tc.line, logged)
			}
			if strings.Contains(logged, scrubTestUUID) {
				t.Errorf("uuid leaked into skip-warn log: %q", logged)
			}
			if tc.wantKeep != "" && !strings.Contains(logged, tc.wantKeep) {
				t.Errorf("redaction must keep the host for debuggability (%q), log = %q", tc.wantKeep, logged)
			}
		})
	}
}
