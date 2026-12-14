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
	sessions map[string]User
	user     User
	nextID   int
	// loginStatus lets a test force a specific login error.
	loginStatus int
	// loginClientID records the clientId sent by the last login.
	loginClientID string
	// client is the last registered first-party client.
	client      *ClientInput
	clientID    string
	clientCalls int
	// revokeCalls counts successful revoke-all calls by sub.
	revokeCalls map[string]int
	// revokeStatus forces a revoke error when non-zero.
	revokeStatus int
	// purposes and minter call counters cover speech capability reconciliation.
	purposes     map[string]*AuthPurpose
	purposeCalls int
	minterCalls  int
	minterStatus int
	// mint fields record the last capability mint.
	mintCalls  int
	mintAuth   string
	mintBody   map[string]any
	mintStatus int
}

func newFakeAuth() *fakeAuth {
	user := User{Sub: "sub-1", Username: "dev@example.com", Name: "Remote Dev", IsActive: true}
	return &fakeAuth{
		users:       map[string]*User{"sub-1": &user},
		deleted:     map[string]*User{},
		password:    map[string]string{"dev@example.com": "a-long-unique-password"},
		sessions:    map[string]User{"session-1": user},
		user:        user,
		revokeCalls: map[string]int{},
		purposes:    map[string]*AuthPurpose{},
	}
}

func (f *fakeAuth) issueSessionLocked(user User) LoginResult {
	f.nextID++
	token := fmt.Sprintf("session-%d", f.nextID+1)
	f.sessions[token] = user
	return LoginResult{
		SessionToken: token,
		Session: SessionInfo{
			ID:                fmt.Sprintf("sid-%d", f.nextID+1),
			CreatedAt:         "2026-12-11T00:00:00Z",
			LastSeenAt:        "2026-12-11T00:00:00Z",
			IdleExpiresAt:     time.Now().Unix() + 1800,
			AbsoluteExpiresAt: time.Now().Unix() + 43200,
			ClientID:          "remote-dev",
		},
		User: user,
	}
}

func (f *fakeAuth) requireManagement(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "Bearer management-token" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

func bearerToken(r *http.Request) string {
	const prefix = "Bearer "
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, prefix) {
		return ""
	}
	return strings.TrimPrefix(value, prefix)
}

func (f *fakeAuth) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, AuthConfig{
			PasswordMinLength:         8,
			SessionIdleTTLSeconds:     1800,
			SessionAbsoluteTTLSeconds: 43200,
			AccessTTLSeconds:          900,
			TokenTTLSeconds:           3600,
			Issuer:                    "https://auth.test",
			JWKSURL:                   "https://auth.test/.well-known/jwks.json",
		})
	})
	mux.HandleFunc("POST /auth/api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Identifier string `json:"identifier"`
			Password   string `json:"password"`
			ClientID   string `json:"clientId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.loginClientID = body.ClientID
		status := f.loginStatus
		f.mu.Unlock()
		if status != 0 {
			writeError(w, status, "forced")
			return
		}
		if body.ClientID == "" || body.ClientID == "unknown" {
			writeError(w, http.StatusUnauthorized, "invalid_client")
			return
		}
		f.mu.Lock()
		password := f.password[body.Identifier]
		user, ok := f.users["sub-1"]
		f.mu.Unlock()
		if !ok || password == "" || password != body.Password || !strings.EqualFold(user.Username, body.Identifier) {
			writeError(w, http.StatusUnauthorized, "invalid_credentials")
			return
		}
		f.mu.Lock()
		result := f.issueSessionLocked(*user)
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /auth/api/v1/sessions/current", func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		f.mu.Lock()
		user, ok := f.sessions[token]
		f.mu.Unlock()
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_session")
			return
		}
		writeJSON(w, http.StatusOK, LoginResult{
			Session: SessionInfo{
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
		token := bearerToken(r)
		f.mu.Lock()
		delete(f.sessions, token)
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})
	mux.HandleFunc("PUT /auth/api/v1/admin/clients/{clientID}", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var input ClientInput
		_ = json.NewDecoder(r.Body).Decode(&input)
		f.mu.Lock()
		f.client = &input
		f.clientID = r.PathValue("clientID")
		f.clientCalls++
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"clientId": r.PathValue("clientID"), "name": input.Name, "kind": input.Kind,
			"enabled": input.Enabled, "canIntrospect": false, "createdAt": "", "updatedAt": "",
			"audiences": input.Audiences, "scopes": input.Scopes,
		})
	})
	mux.HandleFunc("GET /auth/api/v1/admin/clients/{clientID}", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.client == nil || f.clientID != r.PathValue("clientID") {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"clientId": f.clientID, "name": f.client.Name, "kind": f.client.Kind,
			"enabled": f.client.Enabled, "canIntrospect": false, "createdAt": "", "updatedAt": "",
			"audiences": f.client.Audiences, "scopes": f.client.Scopes,
		})
	})
	mux.HandleFunc("GET /auth/api/v1/admin/users", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("POST /auth/api/v1/admin/users", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("PATCH /auth/api/v1/admin/users/{sub}", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var body struct {
			Username string `json:"username"`
			IsActive *bool  `json:"isActive"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sub := r.PathValue("sub")
		f.mu.Lock()
		user := f.users[sub]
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
				if !*body.IsActive {
					f.revokeSessionsLocked(sub)
				}
			}
		}
		f.mu.Unlock()
		if user == nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, user)
	})
	mux.HandleFunc("POST /auth/api/v1/admin/users/{sub}/sessions/revoke-all", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		sub := r.PathValue("sub")
		f.mu.Lock()
		_, ok := f.users[sub]
		status := f.revokeStatus
		if ok && status == 0 {
			f.revokeCalls[sub]++
			f.revokeSessionsLocked(sub)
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
	mux.HandleFunc("GET /auth/api/v1/admin/capability-purposes/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		name := r.PathValue("name")
		f.mu.Lock()
		purpose := f.purposes[name]
		var copy AuthPurpose
		if purpose != nil {
			copy = *purpose
			copy.ServiceMinters = append([]string{}, purpose.ServiceMinters...)
			copy.SessionMinters = append([]string{}, purpose.SessionMinters...)
		}
		f.mu.Unlock()
		if purpose == nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, copy)
	})
	mux.HandleFunc("PUT /auth/api/v1/admin/capability-purposes/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var input PurposeInput
		_ = json.NewDecoder(r.Body).Decode(&input)
		name := r.PathValue("name")
		f.mu.Lock()
		f.purposeCalls++
		f.purposes[name] = &AuthPurpose{
			Name:                 name,
			Audience:             input.Audience,
			Description:          input.Description,
			DefaultTTLSeconds:    input.DefaultTTLSeconds,
			MaxTTLSeconds:        input.MaxTTLSeconds,
			ClaimSchema:          string(input.ClaimSchema),
			Revocable:            input.Revocable,
			RequireIntrospection: input.RequireIntrospection,
			MaxMintsPerMinute:    input.MaxMintsPerMinute,
			Enabled:              input.Enabled,
			ServiceMinters:       append([]string{}, input.ServiceMinters...),
			SessionMinters:       append([]string{}, input.SessionMinters...),
		}
		stored := f.purposes[name]
		var copy AuthPurpose
		if stored != nil {
			copy = *stored
		}
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, copy)
	})
	mux.HandleFunc("PUT /auth/api/v1/admin/capability-purposes/{name}/minters", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var input struct {
			ServiceMinters []string `json:"serviceMinters"`
			SessionMinters []string `json:"sessionMinters"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		name := r.PathValue("name")
		f.mu.Lock()
		status := f.minterStatus
		purpose := f.purposes[name]
		if status == 0 && purpose != nil {
			purpose.ServiceMinters = append([]string{}, input.ServiceMinters...)
			purpose.SessionMinters = append([]string{}, input.SessionMinters...)
			f.minterCalls++
		}
		var copy AuthPurpose
		if purpose != nil {
			copy = *purpose
		}
		f.mu.Unlock()
		if status != 0 {
			writeError(w, status, "forced")
			return
		}
		if purpose == nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, copy)
	})
	mux.HandleFunc("POST /auth/api/v1/capabilities", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.mintCalls++
		f.mintAuth = r.Header.Get("Authorization")
		f.mintBody = body
		status := f.mintStatus
		f.mu.Unlock()
		if status != 0 {
			writeError(w, status, "forced")
			return
		}
		purpose, _ := body["purpose"].(string)
		writeJSON(w, http.StatusCreated, MintedCapability{
			Token: "token-" + purpose, JTI: "jti-" + purpose,
			ExpiresAt: time.Now().Add(time.Minute).Unix(), Purpose: purpose,
			Audience: "speech", Sub: "user:sub-1",
		})
	})
	mux.HandleFunc("POST /auth/api/v1/admin/users/{sub}/password", func(w http.ResponseWriter, r *http.Request) {
		if !f.requireManagement(w, r) {
			return
		}
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sub := r.PathValue("sub")
		f.mu.Lock()
		user := f.users[sub]
		changed := false
		if user != nil && f.password[user.Username] != body.Password {
			f.password[user.Username] = body.Password
			changed = true
			f.revokeSessionsLocked(sub)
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

func (f *fakeAuth) revokeSessionsLocked(sub string) {
	for token, user := range f.sessions {
		if user.Sub == sub {
			delete(f.sessions, token)
		}
	}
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
