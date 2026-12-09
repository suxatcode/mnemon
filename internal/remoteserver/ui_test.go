package remoteserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suxatcode/mnemon/internal/memorysvc"
	"github.com/suxatcode/mnemon/internal/remoteauth"
	"github.com/suxatcode/mnemon/internal/store"
)

func TestUIGate(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := memorysvc.New(db, memorysvc.Options{EnforceACL: true, MaxInsights: 100, StoreName: "default"})
	key := []byte("0123456789abcdef0123456789abcdef")

	off := httptest.NewServer(New(svc, remoteauth.StoreVerifier{DB: db, Key: key}, db).Handler())
	t.Cleanup(off.Close)
	for _, path := range []string{"/ui/", "/"} {
		resp, err := http.Get(off.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("UI off: GET %s want 404, got %d", path, resp.StatusCode)
		}
	}

	on := httptest.NewServer(New(svc, remoteauth.StoreVerifier{DB: db, Key: key}, db).WithUI(true).Handler())
	t.Cleanup(on.Close)
	resp, err := http.Get(on.URL + "/ui/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("UI on: GET /ui/ want 200, got %d", resp.StatusCode)
	}
	// Root redirects into the app; the API and probes stay untouched.
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = noRedirect.Get(on.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/ui/" {
		t.Fatalf("root redirect: got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, err = http.Post(on.URL+"/v1/graph", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/v1/graph with UI on: want 401 without token, got %d", resp.StatusCode)
	}
	resp, err = http.Get(on.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/health with UI on: want 200, got %d", resp.StatusCode)
	}
}
