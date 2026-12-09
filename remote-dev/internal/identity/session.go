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
	"sync"
	"time"
)

const (
	// AccessCookie and RefreshCookie are host-only (the __Host- prefix forbids
	// Domain and requires Path=/ and Secure). HttpOnly keeps them away from
	// application JavaScript.
	AccessCookie  = "__Host-rd_access"
	RefreshCookie = "__Host-rd_refresh"
	// CSRFCookie is the double-submit value. It is intentionally readable by
	// same-origin scripts so the terminal page can add the header.
	CSRFCookie = "__Host-rd_csrf"

	csrfTokenBytes = 32
	csrfMaxAge     = 30 * 24 * 60 * 60

	// refreshCacheTTL bounds how long a rotated token pair is reused for a
	// concurrent caller that presents the same old refresh token. The window is
	// deliberately short: the auth service treats a replayed rotated token as
	// theft, so the cache only absorbs the in-process race at token expiry.
	refreshCacheTTL = 5 * time.Second
	refreshCacheMax = 8
)

// ErrUnauthenticated means there is no usable session.
var ErrUnauthenticated = errors.New("unauthenticated")

// ErrWrongAccount means the auth identity is not the configured account.
var ErrWrongAccount = errors.New("wrong account")

// CookieOptions carries the auth service's token lifetimes.
type CookieOptions struct {
	AccessTTLSeconds  int
	RefreshTTLSeconds int
}

// DefaultCookieOptions is the fallback when auth /config is unavailable at
// startup. The values match the auth service defaults.
func DefaultCookieOptions() CookieOptions {
	return CookieOptions{AccessTTLSeconds: 8 * 60 * 60, RefreshTTLSeconds: 30 * 24 * 60 * 60}
}

// Session is a resolved authenticated browser session.
type Session struct {
	User             User
	AccessToken      string
	RefreshToken     string
	AccessExpiresAt  int64
	RefreshExpiresAt int64
}

// SessionManager resolves cookies through the auth service and keeps the
// single-account rule in one place.
type SessionManager struct {
	Client   *Client
	Username string
	Cookies  CookieOptions

	refreshMu    sync.Mutex
	refreshCache map[string]refreshEntry
	refreshCalls map[string]*refreshCall
	refreshStale map[string]struct{}
	// refreshTTL overrides refreshCacheTTL in tests; zero uses the default.
	refreshTTL time.Duration
}

type refreshEntry struct {
	tokens    *Tokens
	expiresAt time.Time
}

// refreshCall is one in-flight refresh shared by concurrent callers that hold
// the same old token. done closes after tokens and err are set.
type refreshCall struct {
	done   chan struct{}
	tokens *Tokens
	err    error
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

// Establish writes the session cookies after a successful login or refresh.
func (m *SessionManager) Establish(w http.ResponseWriter, tokens *Tokens) {
	accessTTL := m.Cookies.AccessTTLSeconds
	refreshTTL := m.Cookies.RefreshTTLSeconds
	if accessTTL <= 0 {
		accessTTL = DefaultCookieOptions().AccessTTLSeconds
	}
	if refreshTTL <= 0 {
		refreshTTL = DefaultCookieOptions().RefreshTTLSeconds
	}
	setCookie(w, AccessCookie, tokens.AccessToken, accessTTL, true)
	setCookie(w, RefreshCookie, tokens.RefreshToken, refreshTTL, true)
}

// Clear removes both session cookies.
func (m *SessionManager) Clear(w http.ResponseWriter) {
	setCookie(w, AccessCookie, "", -1, true)
	setCookie(w, RefreshCookie, "", -1, true)
}

// Forget drops a cached rotation for a refresh token that has been revoked.
// Logout calls it so a late request cannot resurrect a cleared session from the
// short-lived single-flight cache. If a refresh is in flight, mark it stale so
// the completing call does not re-cache the rotated pair.
func (m *SessionManager) Forget(refreshToken string) {
	if refreshToken == "" {
		return
	}
	m.refreshMu.Lock()
	delete(m.refreshCache, refreshToken)
	if _, inflight := m.refreshCalls[refreshToken]; inflight {
		if m.refreshStale == nil {
			m.refreshStale = make(map[string]struct{})
		}
		m.refreshStale[refreshToken] = struct{}{}
	}
	m.refreshMu.Unlock()
}

// Allowed compares the auth username to the configured account
// case-insensitively.
func (m *SessionManager) Allowed(user User) bool {
	return strings.EqualFold(strings.TrimSpace(user.Username), strings.TrimSpace(m.Username))
}

// Resolve returns a session for the request, refreshing server-side when the
// access token has expired. It writes refreshed or cleared cookies as needed.
func (m *SessionManager) Resolve(ctx context.Context, w http.ResponseWriter, r *http.Request, clientIP string) (*Session, error) {
	access, _ := r.Cookie(AccessCookie)
	refresh, _ := r.Cookie(RefreshCookie)

	if access != nil && access.Value != "" {
		user, err := m.Client.Me(ctx, access.Value, clientIP)
		if err == nil {
			if !m.Allowed(*user) {
				m.Clear(w)
				return nil, ErrWrongAccount
			}
			session := &Session{User: *user, AccessToken: access.Value}
			if refresh != nil {
				session.RefreshToken = refresh.Value
			}
			return session, nil
		}
		if !IsUnauthorized(err) {
			return nil, fmt.Errorf("resolve access token: %w", err)
		}
	}

	if refresh == nil || refresh.Value == "" {
		m.Clear(w)
		return nil, ErrUnauthenticated
	}

	tokens, err := m.refresh(ctx, refresh.Value, clientIP)
	if err != nil {
		if IsUnauthorized(err) || errors.Is(err, ErrUnauthenticated) {
			m.Clear(w)
			return nil, ErrUnauthenticated
		}
		return nil, fmt.Errorf("refresh session: %w", err)
	}
	if !m.Allowed(tokens.User) {
		m.Clear(w)
		return nil, ErrWrongAccount
	}
	m.Establish(w, tokens)
	return &Session{
		User:             tokens.User,
		AccessToken:      tokens.AccessToken,
		RefreshToken:     tokens.RefreshToken,
		AccessExpiresAt:  tokens.AccessExpiresAt,
		RefreshExpiresAt: tokens.RefreshExpiresAt,
	}, nil
}

// refresh performs refresh rotation once per old token and shares the rotated
// pair with concurrent callers that present the same token. Without this, two
// requests at token expiry would both call auth; the second would replay the
// rotated-away token and auth would revoke the whole family. The lock guards
// only the maps: the auth call runs unlocked so a slow response does not stall
// unrelated refreshes.
func (m *SessionManager) refresh(ctx context.Context, refreshToken, clientIP string) (*Tokens, error) {
	m.refreshMu.Lock()
	if entry, ok := m.refreshCache[refreshToken]; ok {
		if time.Now().Before(entry.expiresAt) {
			m.refreshMu.Unlock()
			return entry.tokens, nil
		}
		delete(m.refreshCache, refreshToken)
	}
	if call, ok := m.refreshCalls[refreshToken]; ok {
		m.refreshMu.Unlock()
		select {
		case <-call.done:
			return call.tokens, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &refreshCall{done: make(chan struct{})}
	if m.refreshCalls == nil {
		m.refreshCalls = make(map[string]*refreshCall)
	}
	m.refreshCalls[refreshToken] = call
	m.refreshMu.Unlock()

	tokens, err := m.Client.Refresh(ctx, refreshToken, clientIP)

	m.refreshMu.Lock()
	delete(m.refreshCalls, refreshToken)
	if _, stale := m.refreshStale[refreshToken]; stale {
		// Logout revoked this token while the call was in flight. Discard the
		// result instead of re-caching a session the browser already dropped.
		delete(m.refreshStale, refreshToken)
		tokens, err = nil, ErrUnauthenticated
	} else if err == nil {
		if m.refreshCache == nil {
			m.refreshCache = make(map[string]refreshEntry)
		}
		now := time.Now()
		for key, entry := range m.refreshCache {
			if !now.Before(entry.expiresAt) {
				delete(m.refreshCache, key)
			}
		}
		if len(m.refreshCache) >= refreshCacheMax {
			// A single-account deployment has at most a handful of live tokens;
			// clearing is simpler than tracking insertion order.
			m.refreshCache = make(map[string]refreshEntry)
		}
		ttl := m.refreshTTL
		if ttl <= 0 {
			ttl = refreshCacheTTL
		}
		// Stamp from completion, not from the pre-call timestamp: a slow auth
		// call longer than the TTL would otherwise store an already-expired
		// entry and let the next caller replay the old token.
		m.refreshCache[refreshToken] = refreshEntry{tokens: tokens, expiresAt: time.Now().Add(ttl)}
	}
	m.refreshMu.Unlock()

	call.tokens, call.err = tokens, err
	close(call.done)
	return tokens, err
}

// Revalidate rechecks a live session against auth without refreshing. A
// refresh would rotate the token that the browser still holds, so the next
// HTTP request would replay the old token and revoke the family. Callers that
// see ErrUnauthenticated should close the connection and let the browser
// reconnect, which performs the refresh exactly once through Resolve.
func (m *SessionManager) Revalidate(ctx context.Context, session *Session, clientIP string) error {
	user, err := m.Client.Me(ctx, session.AccessToken, clientIP)
	if err != nil {
		return err
	}
	if !m.Allowed(*user) {
		return ErrWrongAccount
	}
	return nil
}

// RefreshToken returns the refresh cookie value, if any.
func RefreshToken(r *http.Request) string {
	if cookie, err := r.Cookie(RefreshCookie); err == nil {
		return cookie.Value
	}
	return ""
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
