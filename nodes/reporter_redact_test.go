package nodes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Wave Q-H: Reporter errors wrapped the raw *url.Error, whose text carries the
// FULL report URL — including any query-parameter secret (e.g. ?token=...) —
// into every log line and retry chain (app/checker.go "Report to master
// failed"). The token rides in the Authorization header, but deployments that
// pass credentials in the REPORT_URL query must not leak them via errors.
// Synthetic fixture only (public repo — never real secrets in tests).
const redactTestSecret = "SUPER-SECRET-TOKEN-QH"

func TestReporterSend_RedactsURLSecretsFromErrors(t *testing.T) {
	t.Run("connection refused carries no query secret", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL + "/report?token=" + redactTestSecret
		srv.Close() // connection refused on the next dial

		r := NewReporter(url, "synthetic-bearer")
		_, err := r.Send(ReportPayload{})
		if err == nil {
			t.Fatal("expected a send error against a closed server")
		}
		if strings.Contains(err.Error(), redactTestSecret) {
			t.Errorf("secret leaked into error: %v", err)
		}
	})

	t.Run("request build failure carries no query secret", func(t *testing.T) {
		// Invalid URL escape => http.NewRequest fails at URL parse (the
		// "building report request" site), and the *url.Error text embeds
		// the full URL.
		r := NewReporter("http://127.0.0.1:80/report%zz?token="+redactTestSecret, "synthetic-bearer")
		_, err := r.Send(ReportPayload{})
		if err == nil {
			t.Fatal("expected a request-build error for a malformed URL")
		}
		if strings.Contains(err.Error(), redactTestSecret) {
			t.Errorf("secret leaked into error: %v", err)
		}
	})
}
