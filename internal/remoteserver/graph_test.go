package remoteserver

import (
	"compress/gzip"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxatcode/mnemon/internal/memorysvc"
	"github.com/suxatcode/mnemon/internal/model"
	"github.com/suxatcode/mnemon/internal/remoteapi"
	"github.com/suxatcode/mnemon/internal/remoteauth"
	"github.com/suxatcode/mnemon/internal/remoteclient"
	"github.com/suxatcode/mnemon/internal/store"
)

// TestGraphAndUnlinkHTTP exercises the viewer contract end to end: auth,
// the graph projection (deduped edges, timestamps), unlink, and gzip.
func TestGraphAndUnlinkHTTP(t *testing.T) {
	work := t.TempDir()
	certPath, keyPath, caPath := writeTestCert(t, work)
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(work, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key := []byte("0123456789abcdef0123456789abcdef")
	token, _, err := remoteauth.Issuer{DB: db, Key: key}.Issue("alice@example.com", model.RoleUser, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	svc := memorysvc.New(db, memorysvc.Options{EnforceACL: true, MaxInsights: 1000, StoreName: "default"})
	handler := New(svc, remoteauth.StoreVerifier{DB: db, Key: key}, db).Handler()

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv := &http.Server{Handler: handler}
	go srv.Serve(ln)

	tokenFile := filepath.Join(work, "token")
	if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := remoteclient.Dial(remoteapi.RemoteConfig{
		Server:     ln.Addr().String(),
		Principal:  "alice@example.com",
		TokenFile:  tokenFile,
		CAFile:     caPath,
		ServerName: "localhost",
	})
	if err != nil {
		t.Fatal(err)
	}

	var ids []string
	for _, content := range []string{"graph contract node one", "graph contract node two"} {
		resp, err := client.Remember(remoteapi.RememberRequest{Content: content, Category: "fact", Importance: 3, NoDiff: true})
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(resp.JSON, &out); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, out.ID)
	}
	if _, err := client.Link(remoteapi.LinkRequest{SourceID: ids[0], TargetID: ids[1], Type: "causal", Weight: 0.9}); err != nil {
		t.Fatal(err)
	}

	graph, err := client.Graph(remoteapi.GraphRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Nodes []struct {
			ID        string `json:"id"`
			CreatedAt string `json:"created_at"`
			UpdatedAt string `json:"updated_at"`
			Owner     string `json:"owner_principal"`
		} `json:"nodes"`
		Edges []struct {
			Source    string            `json:"source"`
			Target    string            `json:"target"`
			Type      string            `json:"type"`
			Metadata  map[string]string `json:"metadata"`
			CreatedAt string            `json:"created_at"`
		} `json:"edges"`
		Stats struct {
			NodeCount int `json:"node_count"`
			EdgeCount int `json:"edge_count"`
			EdgeRows  int `json:"edge_rows"`
		} `json:"stats"`
	}
	if err := json.Unmarshal(graph.JSON, &g); err != nil {
		t.Fatal(err)
	}
	if g.Stats.NodeCount != 2 {
		t.Fatalf("want 2 nodes, got %d: %s", g.Stats.NodeCount, graph.JSON)
	}
	causal := 0
	for _, e := range g.Edges {
		if e.Type == "causal" {
			causal++
			if e.Metadata["created_by"] != "alice@example.com" {
				t.Fatalf("edge created_by: %v", e.Metadata)
			}
			if e.CreatedAt == "" {
				t.Fatal("edge missing created_at")
			}
		}
	}
	if causal != 1 {
		t.Fatalf("want 1 deduped causal edge, got %d", causal)
	}
	for _, n := range g.Nodes {
		if n.CreatedAt == "" || n.UpdatedAt == "" {
			t.Fatalf("node %s missing timestamps", n.ID)
		}
	}

	if _, err := client.Unlink(remoteapi.UnlinkRequest{SourceID: ids[1], TargetID: ids[0], Type: "causal"}); err != nil {
		t.Fatal(err)
	}
	graph, err = client.Graph(remoteapi.GraphRequest{EdgeTypes: []string{"causal"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(graph.JSON, &g); err != nil {
		t.Fatal(err)
	}
	if g.Stats.EdgeCount != 0 {
		t.Fatalf("causal edge still present after unlink: %s", graph.JSON)
	}

	// Raw request pinning the gzip contract and the 401 without a token.
	insecure := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	base := "https://" + ln.Addr().String()

	req, _ := http.NewRequest("POST", base+"/v1/graph", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := insecure.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("want gzip response, got %q", resp.Header.Get("Content-Encoding"))
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"nodes"`) {
		t.Fatalf("gzip body missing nodes: %s", body)
	}

	for _, path := range []string{"/v1/graph", "/v1/unlink"} {
		resp, err := insecure.Post(base+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s without token: want 401, got %d", path, resp.StatusCode)
		}
	}
}
