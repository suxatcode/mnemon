package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestIndexServedWithPlaceholderFallback(t *testing.T) {
	rec := get(t, "/ui/")
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content type %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("index cache-control %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("index missing CSP header")
	}
	if !Built() && !strings.Contains(rec.Body.String(), "make webui") {
		t.Fatalf("placeholder not served: %s", rec.Body.String())
	}
}

func TestSPARouteFallsBackToIndex(t *testing.T) {
	rec := get(t, "/ui/node/abc123")
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content type %q", rec.Header().Get("Content-Type"))
	}
}

func TestMissingAssetIs404(t *testing.T) {
	if rec := get(t, "/ui/assets/nope.js"); rec.Code != 404 {
		t.Fatalf("status %d", rec.Code)
	}
}
