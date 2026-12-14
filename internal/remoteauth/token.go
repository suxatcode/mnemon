package remoteauth

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"

	"github.com/suxatcode/mnemon/internal/model"
	"github.com/suxatcode/mnemon/internal/store"
)

const defaultAccessTTL = 12 * time.Hour

// Identity is the verified actor.
type Identity struct {
	Principal string
	Role      string
	JTI       string
}

// Verifier validates a bearer token.
type Verifier interface {
	Verify(token string) (Identity, error)
}

// OpaqueVerifier checks a random bearer token by its hash. The raw token is
// never stored. JTI on the result is that hash, so revoke-by-id still works.
type OpaqueVerifier struct {
	DB *store.DB
}

func (v OpaqueVerifier) Verify(token string) (Identity, error) {
	if token == "" {
		return Identity{}, fmt.Errorf("invalid token")
	}
	tok, err := v.DB.LookupIssuedToken(HashToken(token))
	if err != nil {
		return Identity{}, fmt.Errorf("unknown token")
	}
	if tok.Revoked {
		return Identity{}, fmt.Errorf("token revoked")
	}
	if time.Now().UTC().After(tok.ExpiresAt) {
		return Identity{}, fmt.Errorf("token expired")
	}
	p, err := v.DB.GetPrincipal(tok.Principal)
	if err != nil {
		return Identity{}, fmt.Errorf("unknown principal")
	}
	if p.Disabled {
		return Identity{}, fmt.Errorf("principal disabled")
	}
	return Identity{Principal: p.Principal, Role: p.Role, JTI: tok.JTI}, nil
}

// IssueOpaque creates the principal if needed and returns a raw bearer token.
// A negative ttl is already expired, so tests can cross that boundary without sleeping.
// A zero ttl uses the default access lifetime.
func IssueOpaque(db *store.DB, principal, role string, ttl time.Duration) (string, Identity, error) {
	if role != model.RoleUser && role != model.RoleOrg {
		return "", Identity{}, fmt.Errorf("role must be user or org")
	}
	if ttl == 0 {
		ttl = defaultAccessTTL
	}
	if err := db.UpsertPrincipal(principal, role); err != nil {
		return "", Identity{}, err
	}
	raw, err := randomSecret()
	if err != nil {
		return "", Identity{}, err
	}
	hash := HashToken(raw)
	exp := time.Now().UTC().Add(ttl)
	if err := db.InsertIssuedToken(hash, principal, exp); err != nil {
		return "", Identity{}, err
	}
	return raw, Identity{Principal: principal, Role: role, JTI: hash}, nil
}

func randomSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "mn_" + base64.RawURLEncoding.EncodeToString(b), nil
}
