package checker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Wave Q-K: CheckTCP interpolated the upstream-controlled request_id into the
// poll URL unescaped — resultURL = BaseURL + "/check-result/" + RequestID.
// A compromised or MITM'd check-host response (e.g. request_id "../../x" or
// "abc?evil=1") could steer the poll GET at another path/query on the origin.
// The id must fail closed unless it matches the charset check-host.net
// actually emits ([A-Za-z0-9_-]).
func TestCheckTCP_RejectsUnsafeRequestID(t *testing.T) {
	cases := []struct {
		name      string
		requestID string
	}{
		{"path traversal", "../../x"},
		{"query injection", "abc?evil=1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if strings.HasPrefix(r.URL.Path, "/check-tcp") {
					resp := map[string]interface{}{
						"ok":             1,
						"request_id":     tc.requestID,
						"permanent_link": "https://check-host.net/check-report/x",
						"nodes": map[string]interface{}{
							"ru1.node.check-host.net": []interface{}{"ru", "Russia", "Moscow", "1.2.3.4", "AS1"},
						},
					}
					json.NewEncoder(w).Encode(resp)
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()

			c := NewCheckHostClient(srv.URL, 10*time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()

			_, err := c.CheckTCP(ctx, "198.51.100.1:443", []string{"ru1.node.check-host.net"})
			if err == nil {
				t.Fatal("expected an error for an unsafe request id")
			}
			if !strings.Contains(err.Error(), "request id") {
				t.Errorf("error should name the rejected request id, got: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			for _, p := range paths {
				if strings.HasPrefix(p, "/check-result") {
					t.Errorf("poll request fired at upstream-steered path %q — unsafe id must be rejected before polling", p)
				}
			}
		})
	}
}
