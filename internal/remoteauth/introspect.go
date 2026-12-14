package remoteauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/suxatcode/mnemon/internal/model"
	"github.com/suxatcode/mnemon/internal/store"
)

const (
	ProvisionAuto      = "auto"
	ProvisionAllowlist = "allowlist"
)

// ExternalOIDC is an optional issuer. Tokens are checked with RFC 7662
// introspection, not with the issuer's public keys.
type ExternalOIDC struct {
	Issuer         string
	ClientID       string
	ClientSecret   string
	PrincipalClaim string
	AllowClaim     string
	AllowValue     string
	Provision      string
	HTTP           *http.Client

	mu   sync.Mutex
	disc *discovered
}

type discovered struct {
	Authorization string
	Token         string
	Introspection string
}

type doc struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	IntrospectionEndpoint string `json:"introspection_endpoint"`
}

func (e *ExternalOIDC) client() *http.Client {
	if e.HTTP != nil {
		return e.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (e *ExternalOIDC) discovery(ctx context.Context) (discovered, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.disc != nil {
		return *e.disc, nil
	}
	endpoint := strings.TrimRight(e.Issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return discovered{}, err
	}
	resp, err := e.client().Do(req)
	if err != nil {
		return discovered{}, fmt.Errorf("oidc discovery: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return discovered{}, fmt.Errorf("oidc discovery: http %d", resp.StatusCode)
	}
	var d doc
	if err := json.Unmarshal(body, &d); err != nil {
		return discovered{}, err
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.IntrospectionEndpoint == "" {
		return discovered{}, fmt.Errorf("oidc discovery missing endpoints")
	}
	e.disc = &discovered{Authorization: d.AuthorizationEndpoint, Token: d.TokenEndpoint, Introspection: d.IntrospectionEndpoint}
	return *e.disc, nil
}

func (e *ExternalOIDC) claim() string {
	if e.PrincipalClaim == "" {
		return "preferred_username"
	}
	return e.PrincipalClaim
}

// Verify introspects an access token from the external issuer.
func (e *ExternalOIDC) Verify(ctx context.Context, db *store.DB, raw string) (Identity, error) {
	disc, err := e.discovery(ctx)
	if err != nil {
		return Identity{}, err
	}
	form := url.Values{"token": {raw}}
	if e.ClientID != "" {
		form.Set("client_id", e.ClientID)
	}
	if e.ClientSecret != "" {
		form.Set("client_secret", e.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.Introspection, strings.NewReader(form.Encode()))
	if err != nil {
		return Identity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := e.client().Do(req)
	if err != nil {
		return Identity{}, fmt.Errorf("introspection: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return Identity{}, fmt.Errorf("introspection: http %d", resp.StatusCode)
	}
	var claims map[string]any
	if err := json.Unmarshal(body, &claims); err != nil {
		return Identity{}, err
	}
	active, _ := claims["active"].(bool)
	if !active {
		return Identity{}, fmt.Errorf("invalid token")
	}
	if e.AllowClaim != "" {
		if !claimHas(claims[e.AllowClaim], e.AllowValue) {
			return Identity{}, fmt.Errorf("invalid token")
		}
	}
	principal, _ := claims[e.claim()].(string)
	if principal == "" {
		if u, ok := claims["username"].(string); ok {
			principal = u
		}
	}
	if principal == "" {
		return Identity{}, fmt.Errorf("invalid token")
	}
	p, err := db.GetPrincipal(principal)
	if err != nil {
		if e.Provision == ProvisionAllowlist {
			return Identity{}, fmt.Errorf("unknown principal")
		}
		if err := db.UpsertPrincipal(principal, model.RoleUser); err != nil {
			return Identity{}, err
		}
		p, err = db.GetPrincipal(principal)
		if err != nil {
			return Identity{}, err
		}
	}
	if p.Disabled {
		return Identity{}, fmt.Errorf("principal disabled")
	}
	return Identity{Principal: p.Principal, Role: p.Role}, nil
}

func claimHas(v any, want string) bool {
	switch t := v.(type) {
	case string:
		return t == want
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok && s == want {
				return true
			}
		}
	}
	return false
}

// AuthorizeURL is the external issuer's login redirect for one transaction.
func (e *ExternalOIDC) AuthorizeURL(ctx context.Context, redirectURI, state, challenge string) (string, error) {
	disc, err := e.discovery(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {e.ClientID},
		"redirect_uri":          {redirectURI},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"openid profile"},
	}
	return disc.Authorization + "?" + q.Encode(), nil
}

// ExchangeCode trades an external authorization code for an access token.
func (e *ExternalOIDC) ExchangeCode(ctx context.Context, code, redirectURI, verifier string) (string, error) {
	disc, err := e.discovery(ctx)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {e.ClientID},
		"code_verifier": {verifier},
	}
	if e.ClientSecret != "" {
		form.Set("client_secret", e.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := e.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token exchange: http %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("token exchange: no access token")
	}
	return out.AccessToken, nil
}
