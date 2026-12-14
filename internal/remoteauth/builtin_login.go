package remoteauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/suxatcode/mnemon/internal/remoteapi"
)

// LoginRequest signs a CLI in against a mnemon server that is its own identity provider.
type LoginRequest struct {
	Server      string
	Name        string
	DataDir     string
	CAFile      string
	ServerName  string
	MakeDefault bool
	OpenBrowser func(string) error
	Timeout     time.Duration
}

// Login opens a browser at the server's authorize URL and stores the opaque tokens.
func Login(ctx context.Context, req LoginRequest) (remoteapi.RemoteConfig, error) {
	if req.Server == "" {
		return remoteapi.RemoteConfig{}, fmt.Errorf("--server is required")
	}
	if req.Name == "" {
		req.Name = "team"
	}
	if req.Timeout <= 0 {
		req.Timeout = 5 * time.Minute
	}
	verifier, challenge, err := NewCodeVerifier()
	if err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	state, err := NewState()
	if err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	base := req.Server
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	authURL := strings.TrimRight(base, "/") + "/oauth/authorize?response_type=code&client_id=" + ClientCLI +
		"&redirect_uri=" + url.QueryEscape(redirectURI) +
		"&code_challenge=" + challenge + "&code_challenge_method=S256&state=" + state
	code, err := waitForCode(ctx, ln, state, authURL, OIDCLoginRequest{OpenBrowser: req.OpenBrowser, Timeout: req.Timeout})
	if err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	pair, err := exchangeBuiltin(ctx, base, code, verifier, redirectURI)
	if err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	dir := filepath.Join(req.DataDir, "tokens")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	tokenPath := filepath.Join(dir, req.Name+".token")
	if err := writeSecret(tokenPath, pair.AccessToken); err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	refreshPath := filepath.Join(dir, req.Name+".refresh")
	if err := writeSecret(refreshPath, pair.RefreshToken); err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	remote := remoteapi.RemoteConfig{
		Name:        req.Name,
		Server:      strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://"),
		Principal:   pair.Principal,
		TokenFile:   tokenPath,
		CAFile:      req.CAFile,
		ServerName:  req.ServerName,
		Workspace:   "default",
		Auth:        "oauth",
		RefreshFile: refreshPath,
		ExpiresAt:   time.Now().UTC().Add(time.Duration(pair.ExpiresIn) * time.Second).Format(time.RFC3339),
	}
	if err := saveRemote(req.DataDir, remote, req.MakeDefault); err != nil {
		return remoteapi.RemoteConfig{}, err
	}
	return remote, nil
}

type tokenPairJSON struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Principal    string `json:"principal"`
}

func exchangeBuiltin(ctx context.Context, base, code, verifier, redirectURI string) (tokenPairJSON, error) {
	payload, _ := json.Marshal(map[string]string{
		"grant_type": "authorization_code", "code": code, "code_verifier": verifier,
		"client_id": ClientCLI, "redirect_uri": redirectURI,
	})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/oauth/token", strings.NewReader(string(payload)))
	if err != nil {
		return tokenPairJSON{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return tokenPairJSON{}, err
	}
	defer resp.Body.Close()
	var pair tokenPairJSON
	if err := json.NewDecoder(resp.Body).Decode(&pair); err != nil {
		return tokenPairJSON{}, err
	}
	if resp.StatusCode != http.StatusOK || pair.AccessToken == "" {
		return tokenPairJSON{}, fmt.Errorf("token exchange failed")
	}
	return pair, nil
}
