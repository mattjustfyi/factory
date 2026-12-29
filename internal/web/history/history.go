// Package history passes the Audit tab's questions on to the audit service,
// which isn't on the internet itself.
package history

import (
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// timeout is a little longer than the audit service gives itself.
const timeout = 12 * time.Second

// Handler passes a GET on to path, such as /history, on the audit service at
// auditURL, such as http://audit:8080, with the same parameters and answer.
func Handler(auditURL, path string) http.Handler {
	client := &http.Client{Timeout: timeout}
	auditURL = strings.TrimSuffix(auditURL, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		params := url.Values{}
		for _, name := range []string{"id", "from", "to", "readings"} {
			if v := r.URL.Query().Get(name); v != "" {
				params.Set(name, v)
			}
		}
		// The detail of a failure goes to the log, not to the public page.
		fail := func(err error) {
			slog.ErrorContext(r.Context(), "read history", "err", err)
			http.Error(w, "couldn't read the audit trail", http.StatusBadGateway)
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, auditURL+path+"?"+params.Encode(), nil)
		if err != nil {
			fail(err)
			return
		}
		res, err := client.Do(req)
		if err != nil {
			fail(err)
			return
		}
		defer res.Body.Close()
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
	})
}
