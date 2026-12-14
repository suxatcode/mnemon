package store

import (
	"database/sql"
	"fmt"
	"time"
)

// Credential is the password hash for a principal. The principal row stays the
// identity notes are stored under; this is only the login secret.
type Credential struct {
	Principal    string
	PasswordHash string
}

func (db *DB) GetCredential(principal string) (*Credential, error) {
	var c Credential
	err := db.execer().QueryRow(
		`SELECT principal, password_hash FROM credentials WHERE principal = ?`, principal,
	).Scan(&c.Principal, &c.PasswordHash)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (db *DB) InsertCredential(principal, hash string) error {
	_, err := db.execer().Exec(
		`INSERT INTO credentials (principal, password_hash, created_at) VALUES (?, ?, ?)`,
		principal, hash, time.Now().UTC().Format(time.RFC3339))
	return err
}

type OAuthCode struct {
	Hash          string
	Principal     string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	ExpiresAt     time.Time
}

func (db *DB) InsertOAuthCode(c OAuthCode) error {
	_, err := db.execer().Exec(
		`INSERT INTO oauth_codes (code_hash, principal, client_id, redirect_uri, code_challenge, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.Hash, c.Principal, c.ClientID, c.RedirectURI, c.CodeChallenge,
		c.ExpiresAt.UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
	return err
}

// ConsumeOAuthCode returns the code and deletes it. A code works once.
func (db *DB) ConsumeOAuthCode(hash string) (*OAuthCode, error) {
	var out *OAuthCode
	err := db.InTransaction(func(tx *DB) error {
		var c OAuthCode
		var exp string
		err := tx.execer().QueryRow(
			`SELECT code_hash, principal, client_id, redirect_uri, code_challenge, expires_at
			 FROM oauth_codes WHERE code_hash = ?`, hash,
		).Scan(&c.Hash, &c.Principal, &c.ClientID, &c.RedirectURI, &c.CodeChallenge, &exp)
		if err != nil {
			return err
		}
		if c.ExpiresAt, err = time.Parse(time.RFC3339, exp); err != nil {
			return err
		}
		if _, err := tx.execer().Exec(`DELETE FROM oauth_codes WHERE code_hash = ?`, hash); err != nil {
			return err
		}
		out = &c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (db *DB) InsertRefreshToken(hash, principal string, expires time.Time) error {
	_, err := db.execer().Exec(
		`INSERT INTO refresh_tokens (token_hash, principal, expires_at, revoked, created_at)
		 VALUES (?, ?, ?, 0, ?)`,
		hash, principal, expires.UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
	return err
}

func (db *DB) LookupRefreshToken(hash string) (principal string, expires time.Time, revoked bool, err error) {
	var exp string
	var rev int
	err = db.execer().QueryRow(
		`SELECT principal, expires_at, revoked FROM refresh_tokens WHERE token_hash = ?`, hash,
	).Scan(&principal, &exp, &rev)
	if err != nil {
		return "", time.Time{}, false, err
	}
	expires, err = time.Parse(time.RFC3339, exp)
	return principal, expires, rev != 0, err
}

func (db *DB) RevokeRefreshToken(hash string) error {
	_, err := db.execer().Exec(`UPDATE refresh_tokens SET revoked = 1 WHERE token_hash = ?`, hash)
	return err
}

func (db *DB) InsertBrowserSession(hash, principal string, expires time.Time) error {
	_, err := db.execer().Exec(
		`INSERT INTO browser_sessions (token_hash, principal, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		hash, principal, expires.UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
	return err
}

func (db *DB) LookupBrowserSession(hash string) (principal string, expires time.Time, err error) {
	var exp string
	err = db.execer().QueryRow(
		`SELECT principal, expires_at FROM browser_sessions WHERE token_hash = ?`, hash,
	).Scan(&principal, &exp)
	if err != nil {
		return "", time.Time{}, err
	}
	expires, err = time.Parse(time.RFC3339, exp)
	return principal, expires, err
}

func (db *DB) DeleteBrowserSession(hash string) error {
	_, err := db.execer().Exec(`DELETE FROM browser_sessions WHERE token_hash = ?`, hash)
	return err
}

// OAuthTxn remembers an in-flight authorize request, including the PKCE
// verifier used when the request is forwarded to an external issuer.
type OAuthTxn struct {
	State         string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	ReturnState   string
	IDPVerifier   string
	ExpiresAt     time.Time
}

func (db *DB) InsertOAuthTxn(t OAuthTxn) error {
	_, err := db.execer().Exec(
		`INSERT INTO oauth_txns (state, client_id, redirect_uri, code_challenge, return_state, idp_verifier, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.State, t.ClientID, t.RedirectURI, t.CodeChallenge, t.ReturnState, t.IDPVerifier,
		t.ExpiresAt.UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
	return err
}

func (db *DB) ConsumeOAuthTxn(state string) (*OAuthTxn, error) {
	var out *OAuthTxn
	err := db.InTransaction(func(tx *DB) error {
		var t OAuthTxn
		var exp string
		err := tx.execer().QueryRow(
			`SELECT state, client_id, redirect_uri, code_challenge, return_state, idp_verifier, expires_at
			 FROM oauth_txns WHERE state = ?`, state,
		).Scan(&t.State, &t.ClientID, &t.RedirectURI, &t.CodeChallenge, &t.ReturnState, &t.IDPVerifier, &exp)
		if err != nil {
			return err
		}
		if t.ExpiresAt, err = time.Parse(time.RFC3339, exp); err != nil {
			return err
		}
		if _, err := tx.execer().Exec(`DELETE FROM oauth_txns WHERE state = ?`, state); err != nil {
			return err
		}
		out = &t
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ErrNotFound is a missing row. Callers use it to tell "no account" from a database failure.
var ErrNotFound = sql.ErrNoRows

func IsNotFound(err error) bool {
	return err == sql.ErrNoRows || (err != nil && fmt.Sprintf("%v", err) == sql.ErrNoRows.Error())
}
