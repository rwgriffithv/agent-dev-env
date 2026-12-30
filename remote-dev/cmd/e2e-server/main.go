//go:build e2e

// Command e2e-server is a browser-E2E fixture for remote-dev. It runs the real
// web.Server over TLS with an in-memory auth service and the real local
// PTY/tmux terminal backend, so the login, CSRF, session, speech-capability,
// and terminal bridge paths are exercised without Docker, OpenCode, or the
// speech service. tmux must be installed on PATH.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/config"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/web"
)

const (
	fixtureDomain   = "127.0.0.1:18080"
	fixtureUsername = "dev@example.com"
	fixturePassword = "a-long-unique-password"
)

type fakeAuth struct {
	mu       sync.Mutex
	nextID   int
	sessions map[string]identity.User
	user     identity.User
}

func newFakeAuth() *fakeAuth {
	user := identity.User{
		Sub:      "sub-1",
		Username: fixtureUsername,
		Name:     "Remote Dev",
		IsActive: true,
	}
	return &fakeAuth{
		sessions: map[string]identity.User{"session-1": user},
		user:     user,
	}
}

func (a *fakeAuth) session(token string) (identity.User, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	user, ok := a.sessions[token]
	return user, ok
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func bearerToken(request *http.Request) string {
	const prefix = "Bearer "
	value := request.Header.Get("Authorization")
	if len(value) <= len(prefix) || value[:len(prefix)] != prefix {
		return ""
	}
	return value[len(prefix):]
}

func (a *fakeAuth) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Identifier string `json:"identifier"`
			Password   string `json:"password"`
			ClientID   string `json:"clientId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		if body.ClientID == "" || body.Identifier != fixtureUsername || body.Password != fixturePassword {
			writeError(w, http.StatusUnauthorized, "invalid_credentials")
			return
		}
		a.mu.Lock()
		a.nextID++
		nextID := a.nextID
		token := fmt.Sprintf("session-%d", nextID+1)
		a.sessions[token] = a.user
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, identity.LoginResult{
			SessionToken: token,
			Session: identity.SessionInfo{
				ID:                fmt.Sprintf("sid-%d", nextID+1),
				CreatedAt:         "2026-12-11T00:00:00Z",
				LastSeenAt:        "2026-12-11T00:00:00Z",
				IdleExpiresAt:     time.Now().Unix() + 1800,
				AbsoluteExpiresAt: time.Now().Unix() + 43200,
				ClientID:          "remote-dev",
			},
			User: a.user,
		})
	})
	mux.HandleFunc("GET /auth/api/v1/sessions/current", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.session(bearerToken(r))
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_session")
			return
		}
		writeJSON(w, http.StatusOK, identity.LoginResult{
			Session: identity.SessionInfo{
				ID:                "sid-1",
				CreatedAt:         "2026-12-11T00:00:00Z",
				LastSeenAt:        "2026-12-11T00:00:00Z",
				IdleExpiresAt:     time.Now().Unix() + 1800,
				AbsoluteExpiresAt: time.Now().Unix() + 43200,
				ClientID:          "remote-dev",
			},
			User: user,
		})
	})
	mux.HandleFunc("DELETE /auth/api/v1/sessions/current", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		delete(a.sessions, bearerToken(r))
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})
	mux.HandleFunc("POST /auth/api/v1/capabilities", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.session(bearerToken(r)); !ok {
			writeError(w, http.StatusUnauthorized, "invalid_session")
			return
		}
		var body struct {
			Purpose string `json:"purpose"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Purpose == "" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		writeJSON(w, http.StatusOK, identity.MintedCapability{
			Token:     "capability-" + body.Purpose,
			JTI:       "jti-" + body.Purpose,
			ExpiresAt: time.Now().Add(10 * time.Minute).Unix(),
			Purpose:   body.Purpose,
			Audience:  "speech",
			Sub:       "user:sub-1",
		})
	})
	return mux
}

func main() {
	workdir, err := os.MkdirTemp("", "remote-dev-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e-server:", err)
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(workdir) }()

	// Keep tmux state inside this fixture run so local E2E never touches a
	// developer's existing tmux server or sessions.
	tmuxDir := filepath.Join(workdir, "tmux")
	if err := os.Mkdir(tmuxDir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "e2e-server:", err)
		os.Exit(1)
	}
	if err := os.Setenv("TMUX_TMPDIR", tmuxDir); err != nil {
		fmt.Fprintln(os.Stderr, "e2e-server:", err)
		os.Exit(1)
	}

	auth := newFakeAuth()
	authServer := httptest.NewServer(auth.handler())
	defer authServer.Close()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	tmuxSession := fmt.Sprintf("remote-dev-e2e-%d", os.Getpid())
	server, err := web.New(config.Config{
		Domain:                 fixtureDomain,
		Username:               fixtureUsername,
		AuthURL:                authServer.URL,
		ClientID:               "remote-dev",
		Workdir:                workdir,
		TmuxSession:            tmuxSession,
		LogLevel:               "warn",
		SpeechURL:              "http://speech.invalid:8083",
		SpeechInterruptProfile: "interrupt",
	}, logger)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e-server:", err)
		os.Exit(1)
	}

	listener, err := net.Listen("tcp", fixtureDomain)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e-server:", err)
		os.Exit(1)
	}
	httpServer := httptest.NewUnstartedServer(server.Handler())
	_ = httpServer.Listener.Close()
	httpServer.Listener = listener
	httpServer.StartTLS()
	defer httpServer.Close()

	fmt.Printf("https://%s\n", fixtureDomain)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Terminal.KillSession(cleanupCtx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e-server cleanup:", err)
	}
}
