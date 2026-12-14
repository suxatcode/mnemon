package remoteserver

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/suxatcode/mnemon/internal/remoteauth"
	"github.com/suxatcode/mnemon/internal/store"
)

const sessionCookie = "mnemon_session"

func (s *Server) oauthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /oauth/config", s.handleOAuthConfig)
	mux.HandleFunc("POST /oauth/register", s.handleRegister)
	mux.HandleFunc("POST /oauth/login", s.handleLogin)
	mux.HandleFunc("POST /oauth/logout", s.handleLogout)
	mux.HandleFunc("GET /oauth/authorize", s.handleAuthorize)
	mux.HandleFunc("GET /oauth/idp/callback", s.handleIDPCallback)
	mux.HandleFunc("POST /oauth/token", s.handleToken)
}

func (s *Server) handleOAuthConfig(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"registration": s.oauth.Registration}
	if s.oauth.External != nil {
		out["external"] = true
	}
	writeJSON(w, http.StatusOK, out)
}

type passwordBody struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var body passwordBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	principal, err := s.oauth.Register(body.Email, body.Password)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.startSession(w, r, principal); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not start session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"principal": principal})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body passwordBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	principal, err := s.oauth.Login(body.Email, body.Password)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err := s.startSession(w, r, principal); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not start session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"principal": principal})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.oauth.DropSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]any{"status": "logged_out"})
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")
	challenge := q.Get("code_challenge")
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" {
		writeErr(w, http.StatusBadRequest, "response_type=code and S256 are required")
		return
	}
	if err := remoteauth.AllowRedirect(clientID, redirectURI); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if challenge == "" {
		writeErr(w, http.StatusBadRequest, "code_challenge is required")
		return
	}
	if s.oauth.External != nil {
		s.beginExternal(w, r, clientID, redirectURI, challenge, q.Get("state"))
		return
	}
	raw := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		raw = c.Value
	}
	principal, err := s.oauth.SessionPrincipal(raw)
	if err != nil {
		next := publicBase(r) + r.URL.RequestURI()
		http.Redirect(w, r, "/ui/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}
	s.finishAuthorize(w, r, principal, clientID, redirectURI, challenge, q.Get("state"))
}

func (s *Server) beginExternal(w http.ResponseWriter, r *http.Request, clientID, redirectURI, challenge, retState string) {
	verifier, idpChallenge, err := remoteauth.NewCodeVerifier()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not start login")
		return
	}
	state, err := remoteauth.NewState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not start login")
		return
	}
	err = s.db.InsertOAuthTxn(store.OAuthTxn{
		State: state, ClientID: clientID, RedirectURI: redirectURI, CodeChallenge: challenge,
		ReturnState: retState, IDPVerifier: verifier, ExpiresAt: time.Now().UTC().Add(10 * time.Minute),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not start login")
		return
	}
	cb := publicBase(r) + "/oauth/idp/callback"
	loc, err := s.oauth.External.AuthorizeURL(r.Context(), cb, state, idpChallenge)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "identity provider is unreachable")
		return
	}
	http.Redirect(w, r, loc, http.StatusFound)
}

func (s *Server) handleIDPCallback(w http.ResponseWriter, r *http.Request) {
	if s.oauth.External == nil {
		writeErr(w, http.StatusNotFound, "external login is not configured")
		return
	}
	txn, err := s.db.ConsumeOAuthTxn(r.URL.Query().Get("state"))
	if err != nil || time.Now().UTC().After(txn.ExpiresAt) {
		writeErr(w, http.StatusBadRequest, "login expired")
		return
	}
	access, err := s.oauth.External.ExchangeCode(r.Context(), r.URL.Query().Get("code"), publicBase(r)+"/oauth/idp/callback", txn.IDPVerifier)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "identity provider rejected the login")
		return
	}
	ident, err := s.oauth.External.Verify(r.Context(), s.db, access)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	s.finishAuthorize(w, r, ident.Principal, txn.ClientID, txn.RedirectURI, txn.CodeChallenge, txn.ReturnState)
}

func (s *Server) finishAuthorize(w http.ResponseWriter, r *http.Request, principal, clientID, redirectURI, challenge, state string) {
	code, err := s.oauth.IssueCode(principal, clientID, redirectURI, challenge)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dest, err := url.Parse(redirectURI)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "redirect_uri is invalid")
		return
	}
	q := dest.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	dest.RawQuery = q.Encode()
	http.Redirect(w, r, dest.String(), http.StatusFound)
}

type tokenBody struct {
	GrantType    string `json:"grant_type"`
	Code         string `json:"code"`
	CodeVerifier string `json:"code_verifier"`
	ClientID     string `json:"client_id"`
	RedirectURI  string `json:"redirect_uri"`
	RefreshToken string `json:"refresh_token"`
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	body, err := readTokenBody(w, r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid token request")
		return
	}
	var pair remoteauth.TokenPair
	switch body.GrantType {
	case "authorization_code":
		pair, err = s.oauth.Exchange(body.Code, body.CodeVerifier, body.ClientID, body.RedirectURI)
	case "refresh_token":
		pair, err = s.oauth.Refresh(body.RefreshToken)
	default:
		writeErr(w, http.StatusBadRequest, "unsupported grant_type")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  pair.AccessToken,
		"refresh_token": pair.RefreshToken,
		"token_type":    "Bearer",
		"expires_in":    pair.ExpiresIn,
		"principal":     pair.Principal,
	})
}

func readTokenBody(w http.ResponseWriter, r *http.Request) (tokenBody, error) {
	var body tokenBody
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "application/x-www-form-urlencoded") {
		if err := r.ParseForm(); err != nil {
			return body, err
		}
		body.GrantType = r.Form.Get("grant_type")
		body.Code = r.Form.Get("code")
		body.CodeVerifier = r.Form.Get("code_verifier")
		body.ClientID = r.Form.Get("client_id")
		body.RedirectURI = r.Form.Get("redirect_uri")
		body.RefreshToken = r.Form.Get("refresh_token")
		return body, nil
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	return body, err
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, principal string) error {
	raw, err := s.oauth.NewSession(principal)
	if err != nil {
		return err
	}
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: raw, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: int(sessionSeconds),
	})
	return nil
}

const sessionSeconds = 12 * 60 * 60

func publicBase(r *http.Request) string {
	proto := r.Header.Get("X-Forwarded-Proto")
	if proto == "" {
		if r.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	return proto + "://" + r.Host
}
