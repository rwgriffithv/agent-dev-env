package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// SessionCookie is the single opaque session credential. The __Host- prefix
	// forbids Domain and requires Path=/ and Secure; HttpOnly keeps it away from
	// application JavaScript.
	SessionCookie = "__Host-rd_session"
	// CSRFCookie is the double-submit value. It is intentionally readable by
	// same-origin scripts so the terminal page can add the header.
	CSRFCookie = "__Host-rd_csrf"

	csrfTokenBytes = 32
	csrfMaxAge     = 30 * 24 * 60 * 60
)

// ErrUnauthenticated means there is no usable session.
var ErrUnauthenticated = errors.New("unauthenticated")

// ErrWrongAccount means the auth identity is not the configured account.
var ErrWrongAccount = errors.New("wrong account")

// Session is a resolved authenticated browser session.
type Session struct {
	User      User
	Token     string
	ExpiresAt int64
}

// SessionManager resolves the session cookie through the auth service and
// keeps the single-account rule in one place.
type SessionManager struct {
	Client   *Client
	Username string
}

func setCookie(w http.ResponseWriter, name, value string, maxAge int, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Secure:   true,
		HttpOnly: httpOnly,
		SameSite: http.SameSiteLaxMode,
	})
}

// Establish writes the single session cookie after a successful login.
func (m *SessionManager) Establish(w http.ResponseWriter, result *LoginResult) {
	maxAge := int(result.Session.AbsoluteExpiresAt - time.Now().Unix())
	if maxAge < 0 {
		maxAge = 0
	}
	setCookie(w, SessionCookie, result.SessionToken, maxAge, true)
}

// Clear removes the session cookie.
func (m *SessionManager) Clear(w http.ResponseWriter) {
	setCookie(w, SessionCookie, "", -1, true)
}

// Allowed compares the auth username to the configured account
// case-insensitively and rejects identities auth still returns but marks
// unusable. This is defense in depth: the auth service should already refuse
// inactive, banned, or deleted accounts.
func (m *SessionManager) Allowed(user User) bool {
	if !user.IsActive || user.DeletedAt != nil {
		return false
	}
	if user.BannedUntil != nil && *user.BannedUntil > time.Now().Unix() {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(user.Username), strings.TrimSpace(m.Username))
}

// Resolve returns a session for the request by validating the opaque session
// token against the auth service. Expired/revoked tokens clear the cookie.
func (m *SessionManager) Resolve(ctx context.Context, w http.ResponseWriter, r *http.Request, clientIP string) (*Session, error) {
	cookie, err := r.Cookie(SessionCookie)
	if err != nil || cookie.Value == "" {
		m.Clear(w)
		return nil, ErrUnauthenticated
	}
	result, err := m.Client.CurrentSession(ctx, cookie.Value, clientIP)
	if err != nil {
		if IsUnauthorized(err) {
			m.Clear(w)
			return nil, ErrUnauthenticated
		}
		return nil, fmt.Errorf("resolve session: %w", err)
	}
	if !m.Allowed(result.User) {
		m.Clear(w)
		return nil, ErrWrongAccount
	}
	return &Session{User: result.User, Token: cookie.Value, ExpiresAt: result.Session.AbsoluteExpiresAt}, nil
}

// Revalidate rechecks a live session against auth without rotating anything.
func (m *SessionManager) Revalidate(ctx context.Context, session *Session, clientIP string) error {
	result, err := m.Client.CurrentSession(ctx, session.Token, clientIP)
	if err != nil {
		return err
	}
	if !m.Allowed(result.User) {
		return ErrWrongAccount
	}
	return nil
}

// CSRF implements the double-submit cookie pattern plus a server-generated
// per-browser token. The cookie is not HttpOnly; the form/header must match.
type CSRF struct{}

// Token returns the current token, creating it when absent or malformed.
func (CSRF) Token(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(CSRFCookie); err == nil && validCSRFToken(cookie.Value) {
		return cookie.Value
	}
	token := randomToken()
	setCookie(w, CSRFCookie, token, csrfMaxAge, false)
	return token
}

// Rotate issues a fresh token. It is called after login so a pre-login token
// cannot be reused for authenticated state-changing requests.
func (CSRF) Rotate(w http.ResponseWriter) string {
	token := randomToken()
	setCookie(w, CSRFCookie, token, csrfMaxAge, false)
	return token
}

// Verify checks the submitted token against the cookie.
func (CSRF) Verify(r *http.Request) error {
	cookie, err := r.Cookie(CSRFCookie)
	if err != nil || !validCSRFToken(cookie.Value) {
		return fmt.Errorf("missing csrf cookie")
	}
	submitted := r.Header.Get("X-CSRF-Token")
	if submitted == "" {
		submitted = r.FormValue("csrf_token")
	}
	if submitted == "" {
		return fmt.Errorf("missing csrf token")
	}
	if subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(submitted)) != 1 {
		return fmt.Errorf("invalid csrf token")
	}
	return nil
}

func validCSRFToken(token string) bool {
	if len(token) < 32 || len(token) > 128 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil
}

func randomToken() string {
	buffer := make([]byte, csrfTokenBytes)
	if _, err := rand.Read(buffer); err != nil {
		// crypto/rand failure is unrecoverable for a login surface.
		panic("remote-dev: crypto/rand unavailable: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(buffer)
}
