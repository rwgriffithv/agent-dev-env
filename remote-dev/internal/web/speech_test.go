package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type speechMintRequest struct {
	Authorization string         `json:"-"`
	Purpose       string         `json:"purpose"`
	TTLSeconds    int            `json:"ttlSeconds"`
	Claims        map[string]any `json:"claims"`
}

type fakeSpeechAuth struct {
	mu       sync.Mutex
	requests []speechMintRequest
	fail     map[string]int
}

func (a *fakeSpeechAuth) recorded() []speechMintRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]speechMintRequest(nil), a.requests...)
}

func (a *fakeSpeechAuth) handler() http.Handler {
	user := map[string]any{
		"sub": "sub-1", "username": "dev@example.com", "name": "Remote Dev", "isActive": true,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/api/v1/sessions/current", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer session-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_session"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{
				"id": "sid-1", "createdAt": "2026-12-11T00:00:00Z",
				"lastSeenAt":        "2026-12-11T00:00:00Z",
				"idleExpiresAt":     time.Now().Unix() + 1800,
				"absoluteExpiresAt": time.Now().Unix() + 43200,
				"clientId":          "remote-dev", "userAgent": nil, "clientIp": nil,
			},
			"user": user,
		})
	})
	mux.HandleFunc("POST /auth/api/v1/capabilities", func(w http.ResponseWriter, r *http.Request) {
		request := speechMintRequest{Authorization: r.Header.Get("Authorization")}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_request"})
			return
		}
		a.mu.Lock()
		a.requests = append(a.requests, request)
		status := a.fail[request.Purpose]
		a.mu.Unlock()
		if request.Authorization != "Bearer session-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_session"})
			return
		}
		if status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "denied"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":     "token-" + request.Purpose,
			"jti":       "jti-" + request.Purpose,
			"expiresAt": time.Now().Add(time.Hour).Unix(),
			"purpose":   request.Purpose,
			"audience":  "speech",
			"sub":       "user:sub-1",
		})
	})
	return mux
}

func newSpeechTestServer(t *testing.T) (*Server, *httptest.Server, *fakeSpeechAuth) {
	t.Helper()
	auth := &fakeSpeechAuth{fail: map[string]int{}}
	authServer := httptest.NewServer(auth.handler())
	t.Cleanup(authServer.Close)
	server, _, httpServer := newTestServerInstance(t, authServer.URL, 0, nil)
	server.Config.SpeechURL = "http://speech:8083"
	server.Config.SpeechInterruptProfile = "interrupt"
	return server, httpServer, auth
}

func postSpeechCapability(t *testing.T, serverURL string, access, csrf *http.Cookie, csrfToken string) *http.Response {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, serverURL+"/api/speech/capability", nil)
	request.Header.Set("Origin", "https://rdev.example.com")
	if csrfToken != "" {
		request.Header.Set("X-CSRF-Token", csrfToken)
	}
	if access != nil {
		request.AddCookie(access)
	}
	if csrf != nil {
		request.AddCookie(csrf)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("POST /api/speech/capability: %v", err)
	}
	return response
}

func TestSpeechCapabilityMintsConfiguredPurposes(t *testing.T) {
	_, httpServer, auth := newSpeechTestServer(t)
	access, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	response := postSpeechCapability(t, httpServer.URL, access, csrf, csrfToken)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, want 200: %s", response.StatusCode, body)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	var payload speechCapabilityResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(payload.Modes) != 2 || payload.Modes[0] != "stt" || payload.Modes[1] != "interrupt" {
		t.Fatalf("modes = %v, want [stt interrupt]", payload.Modes)
	}
	if payload.STT == nil || payload.STT.Token != "token-speech_stt" ||
		payload.STT.MaxSessionSeconds != 600 || payload.STT.ExpiresAt <= 0 {
		t.Fatalf("stt = %#v", payload.STT)
	}
	if payload.Interrupt == nil || payload.Interrupt.Token != "token-speech_interrupt" ||
		payload.Interrupt.PhraseProfile != "interrupt" || payload.Interrupt.MaxSessionSeconds != 600 ||
		payload.Interrupt.ExpiresAt <= 0 {
		t.Fatalf("interrupt = %#v", payload.Interrupt)
	}
	if payload.TTS == nil || payload.TTS.Token != "token-speech_tts" ||
		payload.TTS.MaxChars != 1000 || payload.TTS.MaxRequests != 100 || payload.TTS.ExpiresAt <= 0 {
		t.Fatalf("tts = %#v", payload.TTS)
	}

	requests := auth.recorded()
	if len(requests) != 3 {
		t.Fatalf("mint requests = %d, want 3", len(requests))
	}
	byPurpose := map[string]speechMintRequest{}
	for _, request := range requests {
		byPurpose[request.Purpose] = request
		if request.Authorization != "Bearer session-1" {
			t.Fatalf("%s authorization = %q", request.Purpose, request.Authorization)
		}
		if request.TTLSeconds != 600 {
			t.Fatalf("%s ttl = %d, want 600", request.Purpose, request.TTLSeconds)
		}
	}
	if got := byPurpose["speech_stt"].Claims["max_session_seconds"]; got != float64(600) {
		t.Fatalf("stt claims = %#v", byPurpose["speech_stt"].Claims)
	}
	if got := byPurpose["speech_interrupt"].Claims["phrase_profile"]; got != "interrupt" {
		t.Fatalf("interrupt claims = %#v", byPurpose["speech_interrupt"].Claims)
	}
	if got := byPurpose["speech_tts"].Claims["max_chars"]; got != float64(1000) {
		t.Fatalf("tts claims = %#v", byPurpose["speech_tts"].Claims)
	}
	if got := byPurpose["speech_tts"].Claims["max_requests"]; got != float64(100) {
		t.Fatalf("tts claims = %#v", byPurpose["speech_tts"].Claims)
	}
}

func TestSpeechCapabilityIgnoresPhrasesRequestAndMintsNoPhrases(t *testing.T) {
	_, httpServer, auth := newSpeechTestServer(t)
	access, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	request, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/api/speech/capability",
		strings.NewReader(`{"phrasesProfile":"commands"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://rdev.example.com")
	request.Header.Set("X-CSRF-Token", csrfToken)
	request.AddCookie(access)
	request.AddCookie(csrf)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("POST /api/speech/capability: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, want 200: %s", response.StatusCode, body)
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(response.Body).Decode(&raw); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if _, ok := raw["phrases"]; ok {
		t.Fatal("remote-dev capability response must not include phrases")
	}
	var payload speechCapabilityResponse
	if err := json.Unmarshal(raw["modes"], &payload.Modes); err != nil {
		t.Fatalf("decode modes: %v", err)
	}
	if len(payload.Modes) != 2 || payload.Modes[0] != "stt" || payload.Modes[1] != "interrupt" {
		t.Fatalf("modes = %v, want [stt interrupt]", payload.Modes)
	}
	for _, request := range auth.recorded() {
		if request.Purpose == "speech_phrases" {
			t.Fatal("remote-dev must not mint speech_phrases")
		}
	}
}

func TestSpeechCapabilityOmitsInterruptWithoutProfile(t *testing.T) {
	server, httpServer, auth := newSpeechTestServer(t)
	server.Config.SpeechInterruptProfile = ""
	access, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	response := postSpeechCapability(t, httpServer.URL, access, csrf, csrfToken)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, want 200: %s", response.StatusCode, body)
	}
	var payload speechCapabilityResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.STT == nil || payload.TTS == nil {
		t.Fatalf("payload = %#v", payload)
	}
	if payload.Interrupt != nil {
		t.Fatalf("interrupt = %#v, want nil", payload.Interrupt)
	}
	if len(payload.Modes) != 1 || payload.Modes[0] != "stt" {
		t.Fatalf("modes = %v, want [stt]", payload.Modes)
	}
	for _, request := range auth.recorded() {
		if request.Purpose == "speech_interrupt" {
			t.Fatal("interrupt was minted without a configured profile")
		}
	}
}

func TestSpeechCapabilityDisabledWithoutSpeechURL(t *testing.T) {
	server, httpServer, auth := newSpeechTestServer(t)
	server.Config.SpeechURL = ""
	access, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	response := postSpeechCapability(t, httpServer.URL, access, csrf, csrfToken)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	var payload speechCapabilityResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Modes == nil || len(payload.Modes) != 0 || payload.STT != nil || payload.Interrupt != nil || payload.TTS != nil {
		t.Fatalf("payload = %#v", payload)
	}
	if requests := auth.recorded(); len(requests) != 0 {
		t.Fatalf("mint requests = %d, want 0", len(requests))
	}
}

func TestSpeechCapabilityFailsClosedOnMintFailure(t *testing.T) {
	_, httpServer, auth := newSpeechTestServer(t)
	auth.fail["speech_tts"] = http.StatusForbidden
	access, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	response := postSpeechCapability(t, httpServer.URL, access, csrf, csrfToken)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.StatusCode)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var payload apiResult
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Error != "speech_unavailable" {
		t.Fatalf("error = %q", payload.Error)
	}
}

func TestSpeechCapabilityRequiresSession(t *testing.T) {
	_, httpServer, _ := newSpeechTestServer(t)
	_, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	response := postSpeechCapability(t, httpServer.URL, nil, csrf, csrfToken)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.StatusCode)
	}
	var payload apiResult
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Error != "unauthenticated" {
		t.Fatalf("error = %q", payload.Error)
	}
}

func TestSpeechCapabilityRequiresOriginAndCSRF(t *testing.T) {
	_, httpServer, _ := newSpeechTestServer(t)
	access, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	request, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/api/speech/capability", nil)
	request.Header.Set("Origin", "https://evil.example")
	request.Header.Set("X-CSRF-Token", csrfToken)
	request.AddCookie(access)
	request.AddCookie(csrf)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want 403", response.StatusCode)
	}

	response = postSpeechCapability(t, httpServer.URL, access, csrf, "")
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("missing csrf status = %d, want 403", response.StatusCode)
	}
}

func TestSpeechCapabilityDoesNotNeedManagementToken(t *testing.T) {
	_, httpServer, auth := newSpeechTestServer(t)
	access, csrf, csrfToken := tabCredentials(t, httpServer.URL)

	response := postSpeechCapability(t, httpServer.URL, access, csrf, csrfToken)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	for _, request := range auth.recorded() {
		if strings.Contains(request.Authorization, "management") {
			t.Fatalf("capability mint used a management credential: %q", request.Authorization)
		}
	}
}
