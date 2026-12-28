package tabs

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func get(t *testing.T, path string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	res := rec.Result()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(body)
}

var loaded = regexp.MustCompile(`(?:src|href)="(/[^"]*)"`)

// Every tab opens, marks itself as the open one, and links only to things that
// exist: the other tabs, and its own files, never another tab's.
func TestTabs(t *testing.T) {
	for _, tab := range all {
		res, body := get(t, "/"+tab.Path)
		if res.StatusCode != http.StatusOK {
			t.Errorf("GET /%s: status %d, want 200", tab.Path, res.StatusCode)
		}
		if got := res.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
			t.Errorf("GET /%s: Content-Type %q, want text/html", tab.Path, got)
		}
		if want := `<a href="/` + tab.Path + `" aria-current="page">` + tab.Name + `</a>`; !strings.Contains(body, want) {
			t.Errorf("/%s doesn't have %s", tab.Path, want)
		}
		if n := strings.Count(body, "aria-current"); n != 1 {
			t.Errorf("/%s marks %d tabs as open, want 1", tab.Path, n)
		}

		for _, m := range loaded.FindAllStringSubmatch(body, -1) {
			link := m[1]
			res, _ := get(t, link)
			if res.StatusCode != http.StatusOK {
				t.Errorf("/%s links to %s: status %d, want 200", tab.Path, link, res.StatusCode)
			}
			wantType := "text/html"
			switch {
			case strings.HasSuffix(link, ".css"):
				wantType = "text/css"
			case strings.HasSuffix(link, ".js"):
				wantType = "text/javascript"
			}
			if got := res.Header.Get("Content-Type"); !strings.HasPrefix(got, wantType) {
				t.Errorf("GET %s: Content-Type %q, want %s", link, got, wantType)
			}
			if wantType != "text/html" && link != "/layout.css" && !strings.HasPrefix(link, "/"+tab.Path+"/") {
				t.Errorf("/%s loads another tab's file, %s", tab.Path, link)
			}
		}
	}
}

func TestDefaultTab(t *testing.T) {
	res, _ := get(t, "/")
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/"+defaultTab {
		t.Errorf("GET /: status %d to %q, want 302 to /%s", res.StatusCode, res.Header.Get("Location"), defaultTab)
	}
}

func TestNotFound(t *testing.T) {
	for _, path := range []string{"/nothing", "/layout.html", "/data-hub/index.html", "/graphql"} {
		if res, _ := get(t, path); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, res.StatusCode)
		}
	}
}
