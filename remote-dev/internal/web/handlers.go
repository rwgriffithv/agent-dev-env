package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/opencode"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/terminal"
)

type loginData struct {
	CSRF         string
	Error        string
	AssetVersion string
}

type terminalData struct {
	CSRF         string
	SessionName  string
	AssetVersion string
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	if err := s.Terminal.Check(); err != nil {
		// The error can include the workspace path; log it and return a
		// generic body because health endpoints are reachable unauthenticated.
		s.Logger.Warn("health check failed", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, outcome, _ := s.resolveSession(w, r, 10*time.Second); outcome == sessionOK {
		s.redirect(w, r, "/")
		return
	}
	s.render(w, http.StatusOK, "login.html", loginData{
		CSRF:         s.CSRF.Token(w, r),
		AssetVersion: assetVersion(),
	})
}

func (s *Server) renderLoginError(w http.ResponseWriter, r *http.Request, status int, message string) {
	s.render(w, status, "login.html", loginData{
		CSRF:         s.CSRF.Token(w, r),
		Error:        message,
		AssetVersion: assetVersion(),
	})
}

// waitLoginFailure pads a failed login to a fixed minimum duration. The
// unknown-username path returns without an auth round trip, so without this it
// is measurably faster than a wrong-password rejection.
func (s *Server) waitLoginFailure(ctx context.Context, started time.Time) {
	delay := s.loginDelay
	if delay <= 0 {
		return
	}
	remaining := delay - time.Since(started)
	if remaining <= 0 {
		return
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	if err := r.ParseForm(); err != nil {
		s.renderLoginError(w, r, http.StatusBadRequest, "The sign-in form could not be read.")
		return
	}
	if err := s.allowOrigin(r); err != nil {
		s.Logger.Warn("login rejected", "reason", "origin", "origin", r.Header.Get("Origin"), "client", ClientIP(r))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := (s.CSRF).Verify(r); err != nil {
		s.Logger.Warn("login rejected", "reason", "csrf", "client", ClientIP(r))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	if username == "" || password == "" {
		s.renderLoginError(w, r, http.StatusBadRequest, "Enter your username and password.")
		return
	}
	// This deployment has exactly one account. Reject other identifiers
	// without forwarding them to auth, so this endpoint cannot be used to
	// probe the shared auth service for unrelated accounts.
	if !strings.EqualFold(username, s.Config.Username) {
		s.Logger.Warn("login rejected", "reason", "unknown_account", "client", ClientIP(r))
		s.waitLoginFailure(r.Context(), started)
		s.renderLoginError(w, r, http.StatusUnauthorized, "Invalid username or password.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result, err := s.Auth.Login(ctx, username, password, s.Config.ClientID, ClientIP(r))
	if err != nil {
		var apiErr *identity.APIError
		switch {
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests:
			retry := ""
			if apiErr.RetryAfter > 0 {
				retry = " Try again in " + (time.Duration(apiErr.RetryAfter) * time.Second).String() + "."
				w.Header().Set("Retry-After", strconv.Itoa(apiErr.RetryAfter))
			}
			s.Logger.Warn("login rate limited", "client", ClientIP(r))
			s.renderLoginError(w, r, http.StatusTooManyRequests, "Too many attempts."+retry)
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden:
			s.Logger.Warn("login rejected", "reason", "account_unavailable", "client", ClientIP(r))
			s.renderLoginError(w, r, http.StatusForbidden, "This account is not available.")
		case errors.As(err, &apiErr) && apiErr.Code == "invalid_client":
			s.Logger.Error("login rejected", "reason", "invalid_client", "client", ClientIP(r))
			s.renderLoginError(w, r, http.StatusUnauthorized, "Sign-in is not configured for remote-dev.")
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
			s.Logger.Warn("login rejected", "reason", "invalid_credentials", "client", ClientIP(r))
			s.waitLoginFailure(r.Context(), started)
			s.renderLoginError(w, r, http.StatusUnauthorized, "Invalid username or password.")
		default:
			s.Logger.Error("login failed", "err", err, "client", ClientIP(r))
			s.renderLoginError(w, r, http.StatusServiceUnavailable, "Sign-in is temporarily unavailable.")
		}
		return
	}

	if !s.Sessions.Allowed(result.User) {
		s.Sessions.Clear(w)
		s.Logger.Warn("login rejected", "reason", "wrong_account", "client", ClientIP(r))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.Sessions.Establish(w, result)
	s.CSRF.Rotate(w)
	s.Logger.Info("login succeeded", "username", result.User.Username, "client", ClientIP(r))
	s.redirect(w, r, "/")
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxCSRFBodyBytes)
	if err := r.ParseForm(); err != nil {
		s.Logger.Warn("logout rejected", "reason", "form", "err", err, "client", ClientIP(r))
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := s.allowOrigin(r); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := (s.CSRF).Verify(r); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	sessionToken := ""
	if cookie, err := r.Cookie(identity.SessionCookie); err == nil {
		sessionToken = cookie.Value
	}
	if sessionToken != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		if err := s.Auth.Logout(ctx, sessionToken, ClientIP(r)); err != nil {
			s.Logger.Warn("logout revoke failed", "err", err)
		}
		cancel()
	}
	s.Sessions.Clear(w)
	s.Logger.Info("logout", "client", ClientIP(r))
	s.redirect(w, r, "/login")
}

func (s *Server) terminalPage(w http.ResponseWriter, r *http.Request) {
	_, outcome, err := s.resolveSession(w, r, 10*time.Second)
	switch outcome {
	case sessionOK:
	case sessionUnauthenticated:
		s.redirect(w, r, "/login")
		return
	case sessionWrongAccount:
		s.Logger.Warn("session rejected", "reason", "wrong_account", "client", ClientIP(r))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	default:
		s.Logger.Error("session resolution failed", "err", err, "client", ClientIP(r))
		http.Error(w, "session unavailable", http.StatusServiceUnavailable)
		return
	}
	s.render(w, http.StatusOK, "terminal.html", terminalData{
		CSRF:         s.CSRF.Token(w, r),
		SessionName:  s.Config.TmuxSession,
		AssetVersion: assetVersion(),
	})
}

type tabWindow struct {
	ID     string `json:"id"`
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type tabsResponse struct {
	Tabs []tabWindow `json:"tabs"`
}

type selectTabRequest struct {
	ID string `json:"id"`
}

func (s *Server) listTabs(w http.ResponseWriter, r *http.Request) {
	if _, err := s.authorizeSession(w, r); err != nil {
		return
	}
	windows, err := s.Terminal.ListWindows(r.Context())
	if err != nil {
		s.Logger.Error("tabs list failed", "err", err)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "tabs_unavailable"})
		return
	}
	tabs := make([]tabWindow, len(windows))
	for index, window := range windows {
		tabs[index] = tabWindow{
			ID:     window.ID,
			Index:  window.Index,
			Name:   window.Name,
			Active: window.Active,
		}
	}
	s.Logger.Info("tabs listed", "count", len(tabs), "client", ClientIP(r))
	s.writeJSON(w, http.StatusOK, tabsResponse{Tabs: tabs})
}

// paneTransactionContext is detached from the HTTP request so a client
// disconnect cannot leave a tab/reset transaction half-applied or a copy mode
// behind. The transaction still has a bounded lifetime.
func paneTransactionContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
}

// finishTabSwitch publishes the new active pane after a tab change. The caller
// holds paneMu. A target cleanup failure does not undo the switch; it is
// returned so the caller can report a degraded tab change while the new state
// is still published.
func (s *Server) finishTabSwitch(ctx context.Context) error {
	s.paneEpoch.Add(1)
	// The target pane can already be in a mode, especially when the tab was
	// selected without a socket. Cancel it and publish the new state.
	cancelErr := s.Terminal.CancelCopyMode(ctx, "")
	if cancelErr != nil {
		s.Logger.Debug("tab target copy-mode cancel failed", "err", cancelErr)
	}
	if controller := s.currentController; controller != nil {
		// The cached pane belongs to the old tab. Clear it so the next scroll
		// queries the new current pane instead of scrolling the old window.
		controller.clearPaneLocked()
		controller.lastScroll = time.Time{}
		if cancelErr != nil {
			// The new target may still be in a mode; the next key must cancel
			// before writing and fail closed if that cancel also fails.
			controller.possibleCopyMode = true
		}
		controller.refreshPaneLocked(ctx, s.paneEpoch.Load())
	}
	return cancelErr
}

func (s *Server) selectTab(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeAPI(w, r); err != nil {
		return
	}
	var request selectTabRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		s.writeJSON(w, http.StatusBadRequest, apiResult{Error: "invalid_request"})
		return
	}
	ctx, cancel := paneTransactionContext(r)
	defer cancel()
	s.paneMu.Lock()
	if err := s.Terminal.CancelCopyModeInSession(ctx); err != nil {
		s.paneMu.Unlock()
		s.Logger.Error("tab select cleanup failed", "err", err)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "tabs_unavailable"})
		return
	}
	if err := s.Terminal.SelectWindow(ctx, request.ID); err != nil {
		s.paneMu.Unlock()
		switch {
		case errors.Is(err, terminal.ErrInvalidWindow):
			s.writeJSON(w, http.StatusBadRequest, apiResult{Error: "invalid_tab"})
		case errors.Is(err, terminal.ErrWindowNotFound):
			s.writeJSON(w, http.StatusNotFound, apiResult{Error: "tab_not_found"})
		default:
			s.Logger.Error("tab select failed", "err", err)
			s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "tabs_unavailable"})
		}
		return
	}
	cleanupErr := s.finishTabSwitch(ctx)
	s.paneMu.Unlock()
	if cleanupErr != nil {
		s.Logger.Error("tab select target cleanup failed", "err", cleanupErr)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "tabs_unavailable"})
		return
	}
	s.Logger.Info("tab selected", "id", request.ID, "client", ClientIP(r))
	s.writeJSON(w, http.StatusOK, apiResult{Success: true})
}

func (s *Server) newTab(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeAPI(w, r); err != nil {
		return
	}
	ctx, cancel := paneTransactionContext(r)
	defer cancel()
	s.paneMu.Lock()
	if err := s.Terminal.CancelCopyModeInSession(ctx); err != nil {
		s.paneMu.Unlock()
		s.Logger.Error("tab create cleanup failed", "err", err)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "tabs_unavailable"})
		return
	}
	if err := s.Terminal.NewWindow(ctx); err != nil {
		s.paneMu.Unlock()
		s.Logger.Error("tab create failed", "err", err)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "tabs_unavailable"})
		return
	}
	cleanupErr := s.finishTabSwitch(ctx)
	s.paneMu.Unlock()
	if cleanupErr != nil {
		s.Logger.Error("tab create target cleanup failed", "err", cleanupErr)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "tabs_unavailable"})
		return
	}
	s.Logger.Info("tab created", "client", ClientIP(r))
	s.writeJSON(w, http.StatusOK, apiResult{Success: true})
}

// SkillSource is the narrow read port for the dictation skill catalog. The
// concrete *opencode.Client satisfies it; the web layer only needs exact IDs.
type SkillSource interface {
	Skills(ctx context.Context) ([]opencode.Skill, error)
}

const (
	maxSkillIDLength = 64
	maxSkillIDs      = 256
)

var safeSkillID = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

type skillsResponse struct {
	Skills []string `json:"skills"`
}

// listSkills returns the exact registered skill IDs for the configured
// workspace. It is authenticated and read-only: no CSRF token is required. The
// server owns the safe-ID filter; IDs outside the portable kebab grammar are
// ignored rather than repaired.
func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) {
	if _, err := s.authorizeSession(w, r); err != nil {
		return
	}
	if s.Skills == nil {
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "skills_unavailable"})
		return
	}
	skills, err := s.Skills.Skills(r.Context())
	if err != nil {
		s.Logger.Error("skills list failed", "err", err)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "skills_unavailable"})
		return
	}
	ids := make([]string, 0, len(skills))
	seen := make(map[string]struct{}, len(skills))
	for _, skill := range skills {
		id := skill.ID
		if len(id) > maxSkillIDLength || !safeSkillID.MatchString(id) {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) > maxSkillIDs {
		ids = ids[:maxSkillIDs]
	}
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusOK, skillsResponse{Skills: ids})
}

func (s *Server) resetSession(w http.ResponseWriter, r *http.Request) {
	if err := s.authorizeAPI(w, r); err != nil {
		return
	}
	ctx, cancel := paneTransactionContext(r)
	defer cancel()
	s.paneMu.Lock()
	// Killing the session removes every pane and mode. A cleanup failure must
	// not block the explicit reset.
	if err := s.Terminal.CancelCopyModeInSession(ctx); err != nil {
		s.Logger.Debug("reset pane cleanup failed", "err", err)
	}
	if err := s.Terminal.KillSession(ctx); err != nil {
		s.paneMu.Unlock()
		s.Logger.Error("session reset failed", "err", err)
		s.writeJSON(w, http.StatusInternalServerError, apiResult{Error: "reset_failed"})
		return
	}
	s.paneEpoch.Add(1)
	s.sessionGeneration++
	if controller := s.currentController; controller != nil {
		controller.clearPaneLocked()
		controller.lastScroll = time.Time{}
		controller.lastPaneQuerySuccess = time.Time{}
		controller.queryBackoffUntil = time.Time{}
	}
	s.paneMu.Unlock()
	s.Logger.Info("session reset", "client", ClientIP(r))
	s.writeJSON(w, http.StatusOK, apiResult{Success: true})
}

// sessionStatusResponse is deliberately minimal: the client only needs to know
// whether the session is still usable.
type sessionStatusResponse struct {
	Authenticated bool `json:"authenticated"`
}

// apiResult is the JSON body for the small state-changing endpoints. A typed
// struct keeps the shape explicit instead of building maps at each call site.
type apiResult struct {
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
}

// sessionStatus is the lightweight session probe used by the terminal client
// before it navigates to /login. A GET has no CSRF requirement: it changes no
// state and returns no session data. Resolve performs the normal server-side
// touch, so a successful probe slides the idle window for the retried
// WebSocket upgrade instead of forcing a page reload.
func (s *Server) sessionStatus(w http.ResponseWriter, r *http.Request) {
	_, outcome, err := s.resolveSession(w, r, 10*time.Second)
	switch outcome {
	case sessionOK:
		s.writeJSON(w, http.StatusOK, sessionStatusResponse{Authenticated: true})
	case sessionUnauthenticated:
		s.writeJSON(w, http.StatusUnauthorized, sessionStatusResponse{})
	case sessionWrongAccount:
		s.writeJSON(w, http.StatusForbidden, sessionStatusResponse{})
	default:
		s.Logger.Warn("session status failed", "err", err, "client", ClientIP(r))
		s.writeJSON(w, http.StatusServiceUnavailable, sessionStatusResponse{})
	}
}

// authorizeAPI applies the origin, CSRF, and session checks shared by
// state-changing JSON endpoints. It writes the error response and returns the
// error so the caller can stop.
func (s *Server) authorizeAPI(w http.ResponseWriter, r *http.Request) error {
	_, err := s.authorizeAPISession(w, r)
	return err
}

// authorizeAPISession is authorizeAPI plus the resolved session for handlers
// that must act on the browser's auth credential without exposing it.
func (s *Server) authorizeAPISession(w http.ResponseWriter, r *http.Request) (*identity.Session, error) {
	// CSRF.Verify may fall back to a form value when the header is absent, so
	// bound the body before it can parse. Login and logout cap separately.
	r.Body = http.MaxBytesReader(w, r.Body, maxCSRFBodyBytes)
	if err := s.allowOrigin(r); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil, err
	}
	if err := (s.CSRF).Verify(r); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil, err
	}
	return s.authorizeSession(w, r)
}

// authorizeSession applies the session check shared by read-only and
// state-changing JSON endpoints. It writes the JSON error and returns the
// error so the caller can stop.
func (s *Server) authorizeSession(w http.ResponseWriter, r *http.Request) (*identity.Session, error) {
	session, outcome, err := s.resolveSession(w, r, 10*time.Second)
	switch outcome {
	case sessionOK:
		return session, nil
	case sessionUnauthenticated:
		s.writeJSON(w, http.StatusUnauthorized, apiResult{Error: "unauthenticated"})
		// Return a non-nil sentinel rather than relying on resolveSession's
		// error: the caller treats nil as authorized, and this invariant must
		// not depend on another function's internals.
		return nil, errors.New("api authorization: unauthenticated")
	case sessionWrongAccount:
		s.writeJSON(w, http.StatusForbidden, apiResult{Error: "forbidden"})
		return nil, errors.New("api authorization: wrong account")
	default:
		s.Logger.Error("api authorization failed", "err", err)
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "unavailable"})
		if err == nil {
			err = errors.New("api authorization: session unavailable")
		}
		return nil, err
	}
}
