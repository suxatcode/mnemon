package remoteauth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/suxatcode/mnemon/internal/model"
	"github.com/suxatcode/mnemon/internal/store"
)

const (
	ClientWeb = "mnemon-web"
	ClientCLI = "mnemon-cli"

	codeTTL    = 2 * time.Minute
	sessionTTL = 12 * time.Hour
	refreshTTL = 90 * 24 * time.Hour
)

// OAuth is the built-in authorization server. Tokens are opaque; nothing here is signed.
type OAuth struct {
	DB           *store.DB
	Registration bool
	External     *ExternalOIDC
}

func NewOAuth(db *store.DB) *OAuth {
	return &OAuth{DB: db, Registration: true}
}

func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) < 3 || len(email) > 200 || strings.ContainsAny(email, " \t\r\n") {
		return "", fmt.Errorf("enter the email address you already use here")
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at == len(email)-1 || strings.Count(email, "@") != 1 {
		return "", fmt.Errorf("enter the email address you already use here")
	}
	return email, nil
}

// Register creates a password for an email. An existing principal with no
// password is claimed, so notes stored under that email stay with the person.
// A disabled principal is not re-enabled.
func (o *OAuth) Register(email, password string) (string, error) {
	if !o.Registration {
		return "", fmt.Errorf("registration is closed")
	}
	email, err := NormalizeEmail(email)
	if err != nil {
		return "", err
	}
	if len(password) < 8 {
		return "", fmt.Errorf("password must be at least 8 characters")
	}
	if p, err := o.DB.GetPrincipal(email); err == nil {
		if p.Disabled {
			return "", fmt.Errorf("principal disabled")
		}
		if _, err := o.DB.GetCredential(email); err == nil {
			return "", fmt.Errorf("an account with that email already exists")
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return "", err
	} else if err := o.DB.UpsertPrincipal(email, model.RoleUser); err != nil {
		return "", err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	if err := o.DB.InsertCredential(email, hash); err != nil {
		return "", err
	}
	return email, nil
}

// Login checks the password and returns the principal. It does not mint a token.
func (o *OAuth) Login(email, password string) (string, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return "", err
	}
	p, err := o.DB.GetPrincipal(email)
	if err != nil {
		return "", fmt.Errorf("unknown email or password")
	}
	if p.Disabled {
		return "", fmt.Errorf("principal disabled")
	}
	cred, err := o.DB.GetCredential(email)
	if err != nil {
		return "", fmt.Errorf("unknown email or password")
	}
	if !CheckPassword(cred.PasswordHash, password) {
		return "", fmt.Errorf("unknown email or password")
	}
	return email, nil
}

// AllowRedirect accepts the web app's callback on any host, and the CLI's
// loopback callback. Anything else would let a code leak to another site.
func AllowRedirect(clientID, redirectURI string) error {
	u, err := url.Parse(redirectURI)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("redirect_uri is invalid")
	}
	switch clientID {
	case ClientWeb:
		if u.Path != "/ui/callback" {
			return fmt.Errorf("redirect_uri is not allowed")
		}
	case ClientCLI:
		host := u.Hostname()
		if u.Scheme != "http" || (host != "127.0.0.1" && host != "localhost") || u.Path != "/callback" {
			return fmt.Errorf("redirect_uri is not allowed")
		}
	default:
		return fmt.Errorf("unknown client")
	}
	return nil
}

func (o *OAuth) NewSession(principal string) (string, error) {
	raw, err := randomSecret()
	if err != nil {
		return "", err
	}
	if err := o.DB.InsertBrowserSession(HashToken(raw), principal, time.Now().UTC().Add(sessionTTL)); err != nil {
		return "", err
	}
	return raw, nil
}

func (o *OAuth) SessionPrincipal(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("no session")
	}
	principal, exp, err := o.DB.LookupBrowserSession(HashToken(raw))
	if err != nil {
		return "", fmt.Errorf("no session")
	}
	if time.Now().UTC().After(exp) {
		return "", fmt.Errorf("no session")
	}
	p, err := o.DB.GetPrincipal(principal)
	if err != nil || p.Disabled {
		return "", fmt.Errorf("principal disabled")
	}
	return principal, nil
}

func (o *OAuth) DropSession(raw string) {
	if raw == "" {
		return
	}
	_ = o.DB.DeleteBrowserSession(HashToken(raw))
}

// IssueCode stores a one-time authorization code bound to the PKCE challenge.
func (o *OAuth) IssueCode(principal, clientID, redirectURI, challenge string) (string, error) {
	if err := AllowRedirect(clientID, redirectURI); err != nil {
		return "", err
	}
	if challenge == "" {
		return "", fmt.Errorf("code_challenge is required")
	}
	raw, err := randomSecret()
	if err != nil {
		return "", err
	}
	err = o.DB.InsertOAuthCode(store.OAuthCode{
		Hash:          HashToken(raw),
		Principal:     principal,
		ClientID:      clientID,
		RedirectURI:   redirectURI,
		CodeChallenge: challenge,
		ExpiresAt:     time.Now().UTC().Add(codeTTL),
	})
	if err != nil {
		return "", err
	}
	return raw, nil
}

type TokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
	Principal    string
}

func (o *OAuth) Exchange(code, verifier, clientID, redirectURI string) (TokenPair, error) {
	if err := AllowRedirect(clientID, redirectURI); err != nil {
		return TokenPair{}, err
	}
	row, err := o.DB.ConsumeOAuthCode(HashToken(code))
	if err != nil {
		return TokenPair{}, fmt.Errorf("invalid code")
	}
	if time.Now().UTC().After(row.ExpiresAt) {
		return TokenPair{}, fmt.Errorf("invalid code")
	}
	if row.ClientID != clientID || row.RedirectURI != redirectURI {
		return TokenPair{}, fmt.Errorf("invalid code")
	}
	if !pkceMatches(verifier, row.CodeChallenge) {
		return TokenPair{}, fmt.Errorf("invalid code verifier")
	}
	return o.mintPair(row.Principal)
}

func (o *OAuth) Refresh(raw string) (TokenPair, error) {
	hash := HashToken(raw)
	principal, exp, revoked, err := o.DB.LookupRefreshToken(hash)
	if err != nil || revoked || time.Now().UTC().After(exp) {
		return TokenPair{}, fmt.Errorf("invalid refresh token")
	}
	p, err := o.DB.GetPrincipal(principal)
	if err != nil || p.Disabled {
		return TokenPair{}, fmt.Errorf("principal disabled")
	}
	_ = o.DB.RevokeRefreshToken(hash)
	return o.mintPair(principal)
}

func (o *OAuth) mintPair(principal string) (TokenPair, error) {
	access, ident, err := IssueOpaque(o.DB, principal, model.RoleUser, defaultAccessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	refresh, err := randomSecret()
	if err != nil {
		return TokenPair{}, err
	}
	if err := o.DB.InsertRefreshToken(HashToken(refresh), principal, time.Now().UTC().Add(refreshTTL)); err != nil {
		return TokenPair{}, err
	}
	_ = ident
	return TokenPair{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    int(defaultAccessTTL.Seconds()),
		Principal:    principal,
	}, nil
}

func pkceMatches(verifier, challenge string) bool {
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

func NewCodeVerifier() (verifier, challenge string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func NewState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
