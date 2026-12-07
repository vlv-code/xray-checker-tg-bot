// Package redact scrubs secrets (query-parameter tokens, userinfo
// credentials) from URLs and HTTP errors before they reach logs or error
// chains. It is a stdlib-only leaf shared by packages that cannot import each
// other directly: wave Q-H extracted it from subscription/fetcher.go because
// nodes cannot import subscription (subscription -> config -> nodes would
// close an import cycle).
package redact

import (
	"errors"
	"net/url"
	"strings"
)

// RedactURLError rewrites a *url.Error so that its embedded URL carries no
// secrets (query parameters such as ?token=..., userinfo credentials) while
// the operation name and the wrapped cause stay intact — the inner error
// remains reachable via errors.Is/errors.As. Non-*url.Error values pass
// through unchanged.
func RedactURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return &url.Error{
			Op:  urlErr.Op,
			URL: RedactURL(urlErr.URL),
			Err: urlErr.Err,
		}
	}
	return err
}

// RedactURL returns a copy of rawURL with sensitive parts (query parameters
// e.g. ?token=..., userinfo credentials, fragments) redacted, suitable for
// logging and error reporting without credential leakage.
func RedactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		// Best-effort redaction for URLs that do not even parse.
		s := rawURL
		if idx := strings.IndexByte(s, '?'); idx >= 0 {
			s = s[:idx] + "?<redacted>"
		}
		if schemeEnd := strings.Index(s, "://"); schemeEnd >= 0 {
			if at := strings.IndexByte(s[schemeEnd+3:], '@'); at >= 0 {
				s = s[:schemeEnd+3] + s[schemeEnd+3+at+1:]
			}
		}
		return s
	}
	u.User = nil
	if u.RawQuery != "" {
		u.RawQuery = "<redacted>"
	}
	u.Fragment = ""
	return u.String()
}
