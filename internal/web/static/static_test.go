package static

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Each file the page loads must be in the go:embed line, or the browser gets
// a 404 that no other test notices.
func TestFilesServed(t *testing.T) {
	srv := httptest.NewServer(http.FileServerFS(Files))
	defer srv.Close()

	for path, wantType := range map[string]string{
		"/":          "text/html",
		"/app.js":    "text/javascript",
		"/chat.js":   "text/javascript",
		"/style.css": "text/css",
	} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status %d, want 200", path, res.StatusCode)
		}
		if got := res.Header.Get("Content-Type"); !strings.HasPrefix(got, wantType) {
			t.Errorf("GET %s: Content-Type %q, want %s", path, got, wantType)
		}
	}
}
