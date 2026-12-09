package identity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAuth is a minimal in-memory auth service for adapter tests.
type fakeAuth struct {
	mu       sync.Mutex
	users    map[string]*User
	deleted  map[string]*User
	password map[string]string
	access   string
	refresh  string
	user     User
	nextID   int
	// loginStatus lets a test force a specific login error.
	loginStatus int
	// refreshStatus lets a test force a refresh error.
	refreshStatus int
	// refreshDelay makes the refresh handler slow so a test can exercise the
	// rotation cache when auth takes longer than its TTL.
	refreshDelay time.Duration
	// revokeCalls counts successful management revoke calls by sub.
	revokeCalls map[string]int
	// revokeStatus forces a revoke error when non-zero.
	revokeStatus int
}

func newFakeAuth() *fakeAuth {
	user := User{Sub: "sub-1", Username: "dev@example.com", Name: "Remote Dev", IsActive: true}
	return &fakeAuth{
		users:       map[string]*User{"sub-1": &user},
		deleted:     map[string]*User{},
		password:    map[string]string{"dev@example.com": "a-long-unique-password"},
		access:      "access-1",
		refresh:     "refresh-1",
		user:        user,
		revokeCalls: map[string]int{},
	}
}

func (f *fakeAuth) tokens() Tokens {
	return Tokens{
		AccessToken:      f.access,
		AccessExpiresAt:  1,
		RefreshToken:     f.refresh,
		RefreshExpiresAt: 2,
		User:             f.user,
	}
}

func (f *fakeAuth) requireManagement(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "Bearer management-token" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

func (f *fakeAuth) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /auth/api/v1/config", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, AuthConfig{PasswordMinLength: 8, AccessTTLSeconds: 3600, RefreshTTLSeconds: 7200})
	})
	mux.HandleFunc("POST /auth/api/v1/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Identifier string `json:"identifier"`
			Password   string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if f.loginStatus != 0 {
			writeError(w, f.loginStatus, "forced")
			return
		}
		f.mu.Lock()
		password := f.password[body.Identifier]
		f.mu.Unlock()
		if password == "" || password != body.Password {
			writeError(w, http.StatusUnauthorized, "invalid_credentials")
			return
		}
		writeJSON(w, http.StatusOK, f.tokens())
	})
	mux.HandleFunc("POST /auth/api/v1/refresh", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RefreshToken string `json:"refreshToken"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		delay := f.refreshDelay
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.refreshStatus != 0 || body.RefreshToken != f.refresh {
			status := f.refreshStatus
			if status == 0 {
				status = http.StatusUnauthorized
			}
			writeError(w, status, "invalid_refresh_token")
			return
		}
		f.nextID++
		f.access = fmt.Sprintf("access-%d", f.nextID+1)
		f.refresh = fmt.Sprintf("refresh-%d", f.nextID+1)
		writeJSON(w, http.StatusOK, f.tokens())
	})
	mux.HandleFunc("POST /auth/api/v1/logout", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})
	mux.HandleFunc("GET /auth/api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		access, user := f.access, f.user
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+access {
			writeError(w, http.StatusUnauthorized, "invalid_access_token")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user": user, "expiresAt": 1})
	})
	mux.HandleFunc("GET /auth/api/v1/users", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		username := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("username")))
		deleted := r.URL.Query().Get("deleted") == "true"
		items := []User{}
		source := f.users
		if deleted {
			source = f.deleted
		}
		for _, user := range source {
			if username == "" || strings.ToLower(user.Username) == username {
				items = append(items, *user)
			}
		}
		total := len(items)
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 200 {
				limit = parsed
			}
		}
		if limit < len(items) {
			items = items[:limit]
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	})
	mux.HandleFunc("POST /auth/api/v1/users", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var body struct {
			Username string `json:"username"`
			Name     string `json:"name"`
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.nextID++
		user := User{Sub: fmt.Sprintf("sub-%d", f.nextID+1), Username: body.Username, Name: body.Name, IsActive: true}
		f.users[user.Sub] = &user
		f.password[body.Username] = body.Password
		f.mu.Unlock()
		writeJSON(w, http.StatusCreated, user)
	})
	mux.HandleFunc("PATCH /auth/api/v1/users/{sub}", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var body struct {
			Username string `json:"username"`
			IsActive *bool  `json:"isActive"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		user := f.users[r.PathValue("sub")]
		if user != nil {
			if body.Username != "" && body.Username != user.Username {
				if password, ok := f.password[user.Username]; ok {
					delete(f.password, user.Username)
					f.password[body.Username] = password
				}
				user.Username = body.Username
			}
			if body.IsActive != nil {
				user.IsActive = *body.IsActive
			}
		}
		f.mu.Unlock()
		if user == nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, user)
	})
	mux.HandleFunc("POST /auth/api/v1/users/{sub}/revoke-tokens", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		sub := r.PathValue("sub")
		f.mu.Lock()
		_, ok := f.users[sub]
		status := f.revokeStatus
		if ok && status == 0 {
			f.revokeCalls[sub]++
		}
		f.mu.Unlock()
		switch {
		case status != 0:
			writeError(w, status, "forced")
		case !ok:
			writeError(w, http.StatusNotFound, "not_found")
		default:
			writeJSON(w, http.StatusOK, map[string]bool{"success": true})
		}
	})
	mux.HandleFunc("POST /auth/api/v1/users/{sub}/password", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		user := f.users[r.PathValue("sub")]
		changed := false
		if user != nil && f.password[user.Username] != body.Password {
			f.password[user.Username] = body.Password
			changed = true
		}
		f.mu.Unlock()
		if user == nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true, "changed": changed})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func newFakeAuthServer(t *testing.T) (*fakeAuth, *httptest.Server) {
	t.Helper()
	fake := newFakeAuth()
	server := httptest.NewServer(fake.handler())
	t.Cleanup(server.Close)
	return fake, server
}
