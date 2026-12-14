package remoteserver

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/suxatcode/mnemon/internal/memorysvc"
	"github.com/suxatcode/mnemon/internal/remoteauth"
	"github.com/suxatcode/mnemon/internal/store"
)

func TestRegisterLoginAPIAndRevoke(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.UpsertPrincipal("ada@team", "user"); err != nil {
		t.Fatal(err)
	}
	svc := memorysvc.New(db, memorysvc.Options{EnforceACL: true, MaxInsights: 100, StoreName: "default"})
	api := httptest.NewServer(New(svc, remoteauth.OpaqueVerifier{DB: db}, db).WithUI(true).Handler())
	t.Cleanup(api.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	register(t, client, api.URL, "ada@team", "correct-horse")

	verifier, challenge := pkce(t)
	redirectURI := api.URL + "/ui/callback"
	authURL := api.URL + "/oauth/authorize?response_type=code&client_id=" + remoteauth.ClientWeb +
		"&redirect_uri=" + url.QueryEscape(redirectURI) +
		"&code_challenge=" + challenge + "&code_challenge_method=S256&state=xyz"
	noFollow := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusFound || !strings.Contains(loc, "code=") {
		t.Fatalf("authorize: %d %s", resp.StatusCode, loc)
	}
	pair := exchange(t, client, api.URL, queryParam(t, loc, "code"), verifier, redirectURI)

	status := postBearer(t, api.URL+"/v1/status", pair.AccessToken, `{}`)
	body, _ := io.ReadAll(status.Body)
	status.Body.Close()
	if status.StatusCode != http.StatusOK || !strings.Contains(string(body), "ada@team") {
		t.Fatalf("status %d %s", status.StatusCode, body)
	}

	if err := db.RevokePrincipalTokens("ada@team"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPrincipalDisabled("ada@team", true); err != nil {
		t.Fatal(err)
	}
	again := postBearer(t, api.URL+"/v1/status", pair.AccessToken, `{}`)
	again.Body.Close()
	if again.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked principal: want 401, got %d", again.StatusCode)
	}

	resp, err = client.Post(api.URL+"/oauth/register", "application/json", strings.NewReader(`{"email":"ada@team","password":"correct-horse"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("disabled principal was re-enabled by register")
	}
}

func register(t *testing.T, client *http.Client, base, email, password string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"email": email, "password": password})
	resp, err := client.Post(base+"/oauth/register", "application/json", strings.NewReader(string(payload)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register: %d", resp.StatusCode)
	}
}

func pkce(t *testing.T) (verifier, challenge string) {
	t.Helper()
	v, c, err := remoteauth.NewCodeVerifier()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(v))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != c {
		t.Fatal("pkce helper mismatch")
	}
	return v, c
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	Principal   string `json:"principal"`
}

func exchange(t *testing.T, client *http.Client, base, code, verifier, redirectURI string) tokenResponse {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{
		"grant_type": "authorization_code", "code": code, "code_verifier": verifier,
		"client_id": remoteauth.ClientWeb, "redirect_uri": redirectURI,
	})
	resp, err := client.Post(base+"/oauth/token", "application/json", strings.NewReader(string(payload)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
		t.Fatalf("token exchange: %d %+v", resp.StatusCode, out)
	}
	return out
}

func postBearer(t *testing.T, endpoint, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func queryParam(t *testing.T, rawURL, key string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get(key)
}
