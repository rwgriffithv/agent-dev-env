package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/config"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/terminal"
)

type fakeSession struct {
	output        chan []byte
	input         chan []byte
	resize        chan [2]uint16
	writeDeadline chan time.Time
	closed        chan struct{}
	once          sync.Once
}

func newFakeSession() *fakeSession {
	return &fakeSession{
		output:        make(chan []byte, 8),
		input:         make(chan []byte, 8),
		resize:        make(chan [2]uint16, 8),
		writeDeadline: make(chan time.Time, 8),
		closed:        make(chan struct{}),
	}
}

func (s *fakeSession) Read(p []byte) (int, error) {
	select {
	case data := <-s.output:
		return copy(p, data), nil
	case <-s.closed:
		return 0, io.EOF
	}
}

func (s *fakeSession) Write(p []byte) (int, error) {
	copied := append([]byte(nil), p...)
	select {
	case s.input <- copied:
	default:
	}
	return len(p), nil
}

func (s *fakeSession) SetWriteDeadline(t time.Time) error {
	select {
	case s.writeDeadline <- t:
	default:
	}
	return nil
}

func (s *fakeSession) Resize(cols, rows uint16) error {
	select {
	case s.resize <- [2]uint16{cols, rows}:
	default:
	}
	return nil
}

func (s *fakeSession) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

type fakeBackend struct {
	mu          sync.Mutex
	session     *fakeSession
	checkErr    error
	startErr    error
	windows     []terminal.Window
	listErr     error
	selectErr   error
	newErr      error
	resetCalls  int
	selectCalls []string
	newCalls    int
}

func (b *fakeBackend) Check() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.checkErr
}

func (b *fakeBackend) Start(_ context.Context, _, _ uint16) (terminal.Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.startErr != nil {
		return nil, b.startErr
	}
	b.session = newFakeSession()
	return b.session, nil
}

func (b *fakeBackend) ListWindows(_ context.Context) ([]terminal.Window, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.listErr != nil {
		return nil, b.listErr
	}
	return append([]terminal.Window(nil), b.windows...), nil
}

func (b *fakeBackend) SelectWindow(_ context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.selectErr != nil {
		return b.selectErr
	}
	b.selectCalls = append(b.selectCalls, id)
	return nil
}

func (b *fakeBackend) NewWindow(_ context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.newErr != nil {
		return b.newErr
	}
	b.newCalls++
	return nil
}

func (b *fakeBackend) KillSession(_ context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.resetCalls++
	return nil
}

func (b *fakeBackend) current() *fakeSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session
}

func testAuthServer(t *testing.T) *httptest.Server {
	t.Helper()
	return testAuthServerForUsername(t, "dev@example.com")
}

func testAuthServerForUsername(t *testing.T, username string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	user := map[string]any{
		"sub": "sub-1", "username": username, "name": "Remote Dev", "isActive": true,
	}
	mux.HandleFunc("POST /auth/api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["password"] == "rate-limit" {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "rate_limited"})
			return
		}
		if body["password"] == "banned" {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "account_banned"})
			return
		}
		if body["password"] == "unknown-client" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
			return
		}
		if body["password"] != "a-long-unique-password" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_credentials"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sessionToken": "session-1",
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
	mux.HandleFunc("DELETE /auth/api/v1/sessions/current", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func newTestServer(t *testing.T) (*httptest.Server, *fakeBackend) {
	t.Helper()
	return newTestServerWithAuth(t, testAuthServer(t).URL, 0)
}

func newTestServerWithAuth(t *testing.T, authURL string, revalidate time.Duration) (*httptest.Server, *fakeBackend) {
	t.Helper()
	return newTestServerWithOptions(t, authURL, revalidate, nil)
}

func newTestServerWithOptions(t *testing.T, authURL string, revalidate time.Duration, logger *slog.Logger) (*httptest.Server, *fakeBackend) {
	t.Helper()
	_, backend, httpServer := newTestServerInstance(t, authURL, revalidate, logger)
	return httpServer, backend
}

func newTestServerInstance(t *testing.T, authURL string, revalidate time.Duration, logger *slog.Logger) (*Server, *fakeBackend, *httptest.Server) {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	cfg := config.Config{
		Domain:      "rdev.example.com",
		Username:    "dev@example.com",
		AuthURL:     authURL,
		Port:        8080,
		Workdir:     "/tmp",
		TmuxSession: "remote-dev",
		IdleTimeout: 30 * time.Minute,
	}
	server, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if revalidate > 0 {
		server.revalidateInterval = revalidate
	}
	// Most tests exercise the login path, not the anti-enumeration padding.
	server.loginDelay = 0
	backend := &fakeBackend{}
	server.Terminal = backend
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	return server, backend, httpServer
}

var csrfPattern = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

func TestHealthDoesNotLeakBackendError(t *testing.T) {
	server, backend := newTestServer(t)
	backend.mu.Lock()
	backend.checkErr = errors.New("workspace /secret/workspace is not available")
	backend.mu.Unlock()

	response, err := http.Get(server.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.StatusCode)
	}
	if strings.Contains(string(body), "/secret/workspace") {
		t.Fatalf("health response leaked the backend error: %q", body)
	}
}

func TestStatusRecorderDoesNotClaimFlush(t *testing.T) {
	recorder := httptest.NewRecorder()
	wrapped := &statusRecorder{ResponseWriter: recorder, status: http.StatusOK}
	if _, ok := interface{}(wrapped).(http.Flusher); ok {
		t.Fatal("statusRecorder must not claim Flush support it cannot guarantee")
	}
	if err := http.NewResponseController(wrapped).Flush(); err != nil {
		t.Fatalf("ResponseController could not reach the underlying flusher: %v", err)
	}
	if !recorder.Flushed {
		t.Fatal("underlying recorder was not flushed")
	}
}

func TestLoginFlow(t *testing.T) {
	server, _ := newTestServer(t)
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	page, err := client.Get(server.URL + "/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	body, _ := io.ReadAll(page.Body)
	_ = page.Body.Close()
	match := csrfPattern.FindSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("no csrf token in login page")
	}
	token := string(match[1])
	var csrfCookie *http.Cookie
	for _, cookie := range page.Cookies() {
		if cookie.Name == "__Host-rd_csrf" {
			csrfCookie = cookie
		}
	}
	if csrfCookie == nil {
		t.Fatal("no csrf cookie")
	}

	form := url.Values{
		"username":   {"dev@example.com"},
		"password":   {"a-long-unique-password"},
		"csrf_token": {token},
	}
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "https://rdev.example.com")
	request.AddCookie(csrfCookie)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", response.StatusCode)
	}
	names := map[string]bool{}
	for _, cookie := range response.Cookies() {
		names[cookie.Name] = true
	}
	if !names["__Host-rd_session"] {
		t.Fatalf("session cookie missing: %v", names)
	}
}

func postLogin(t *testing.T, serverURL, password string) *http.Response {
	t.Helper()
	return postLoginWithHeaders(t, serverURL, password, map[string]string{"Origin": "https://rdev.example.com"})
}

func postLoginWithHeaders(t *testing.T, serverURL, password string, headers map[string]string) *http.Response {
	t.Helper()
	return postLoginAs(t, serverURL, "dev@example.com", password, headers)
}

func postLoginAs(t *testing.T, serverURL, username, password string, headers map[string]string) *http.Response {
	t.Helper()
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	page, err := client.Get(serverURL + "/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	body, _ := io.ReadAll(page.Body)
	_ = page.Body.Close()
	match := csrfPattern.FindSubmatch(body)
	if len(match) != 2 {
		t.Fatal("no csrf token in login page")
	}
	var csrfCookie *http.Cookie
	for _, cookie := range page.Cookies() {
		if cookie.Name == "__Host-rd_csrf" {
			csrfCookie = cookie
		}
	}
	if csrfCookie == nil {
		t.Fatal("no csrf cookie")
	}
	form := url.Values{
		"username":   {username},
		"password":   {password},
		"csrf_token": {string(match[1])},
	}
	request, _ := http.NewRequest(http.MethodPost, serverURL+"/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	request.AddCookie(csrfCookie)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	return response
}

func TestLoginErrorMapping(t *testing.T) {
	server, _ := newTestServer(t)
	cases := []struct {
		password string
		status   int
		contains string
	}{
		{"wrong-password", http.StatusUnauthorized, "Invalid username or password"},
		{"rate-limit", http.StatusTooManyRequests, "Too many attempts"},
		{"banned", http.StatusForbidden, "not available"},
	}
	for _, testCase := range cases {
		response := postLogin(t, server.URL, testCase.password)
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if response.StatusCode != testCase.status {
			t.Errorf("password %q: status = %d, want %d", testCase.password, response.StatusCode, testCase.status)
		}
		if !strings.Contains(string(body), testCase.contains) {
			t.Errorf("password %q: body does not contain %q", testCase.password, testCase.contains)
		}
	}
}

func TestLoginUnknownUsernameUsesFailureDelay(t *testing.T) {
	server, _, httpServer := newTestServerInstance(t, testAuthServer(t).URL, 0, nil)
	server.loginDelay = 250 * time.Millisecond

	started := time.Now()
	response := postLoginAs(t, httpServer.URL, "nobody@example.com", "a-long-unique-password",
		map[string]string{"Origin": "https://rdev.example.com"})
	elapsed := time.Since(started)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.StatusCode)
	}
	if elapsed < 200*time.Millisecond {
		t.Fatalf("unknown username returned in %s; the fixed failure delay is missing", elapsed)
	}
}

func TestLoginRejectsBadCSRF(t *testing.T) {
	server, _ := newTestServer(t)
	form := url.Values{"username": {"dev@example.com"}, "password": {"a-long-unique-password"}, "csrf_token": {"wrong"}}
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "https://rdev.example.com")
	request.AddCookie(&http.Cookie{Name: "__Host-rd_csrf", Value: "a-valid-looking-token-that-is-long-enough"})
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.StatusCode)
	}
}

func TestLoginOriginPolicy(t *testing.T) {
	server, _ := newTestServer(t)
	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"configured origin", map[string]string{"Origin": "https://rdev.example.com"}, http.StatusSeeOther},
		{"chromium null origin the page cannot forge", map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}, http.StatusSeeOther},
		{"null origin without fetch metadata", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"null origin from a cross-site page", map[string]string{"Origin": "null", "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"foreign origin", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "same-origin"}, http.StatusForbidden},
		{"missing origin fails closed", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusForbidden},
	}
	for _, testCase := range cases {
		response := postLoginWithHeaders(t, server.URL, "a-long-unique-password", testCase.headers)
		_ = response.Body.Close()
		if response.StatusCode != testCase.want {
			t.Errorf("%s: status = %d, want %d", testCase.name, response.StatusCode, testCase.want)
		}
	}
}

func TestLoginPageReferrerPolicy(t *testing.T) {
	server, _ := newTestServer(t)
	response, err := http.Get(server.URL + "/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	_ = response.Body.Close()
	// no-referrer makes Chromium send "Origin: null" for form POSTs; see
	// allowOrigin.
	if got := response.Header.Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("Referrer-Policy = %q, want same-origin", got)
	}
}

func TestTerminalVoiceUi(t *testing.T) {
	templates, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		t.Fatalf("parse templates: %v", err)
	}
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, "terminal.html", terminalData{SessionName: "remote-dev", AssetVersion: assetVersion()}); err != nil {
		t.Fatalf("execute terminal.html: %v", err)
	}
	page := out.String()
	if strings.Contains(page, "voice-bar") || strings.Contains(page, "Read screen") || strings.Contains(page, "Hold to dictate") {
		t.Fatal("terminal.html still contains the footer voice controls")
	}
	if strings.Count(page, `id="voice-toggle"`) != 1 {
		t.Fatal("terminal.html must contain exactly one voice toggle")
	}
	if !strings.Contains(page, `aria-label="Voice"`) {
		t.Fatal("voice toggle has no accessible label")
	}
	textIndex := strings.Index(page, "/static/voice-text.js")
	voiceIndex := strings.Index(page, "/static/voice.js")
	if textIndex == -1 || voiceIndex == -1 || textIndex > voiceIndex {
		t.Fatal("voice-text.js must load before voice.js")
	}
	for _, needle := range []string{
		`role="textbox"`,
		`aria-describedby="buffer-help"`,
		`id="status-text"`,
		`role="dialog"`,
		`aria-labelledby="overlay-text"`,
	} {
		if !strings.Contains(page, needle) {
			t.Errorf("terminal.html is missing %s", needle)
		}
	}
}

func TestTerminalPageRequiresLogin(t *testing.T) {
	server, _ := newTestServer(t)
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Get(server.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want redirect", response.StatusCode)
	}
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("Location = %q", location)
	}
}

func TestTerminalAssetsAreVersioned(t *testing.T) {
	version := assetVersion()
	if len(version) != 12 {
		t.Fatalf("asset version = %q, want 12 hex characters", version)
	}
	if assetVersion() != version {
		t.Fatal("asset version is not stable between calls")
	}
	templates, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		t.Fatalf("parse templates: %v", err)
	}
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, "terminal.html", terminalData{SessionName: "remote-dev", AssetVersion: version}); err != nil {
		t.Fatalf("execute terminal.html: %v", err)
	}
	for _, asset := range []string{"xterm.css", "app.css", "xterm.js", "addon-fit.js", "app.js", "mobile.js", "voice-text.js", "voice.js"} {
		want := "/static/" + asset + "?v=" + version
		if !strings.Contains(out.String(), want) {
			t.Errorf("terminal.html missing versioned asset %q", want)
		}
	}
}

func TestWebSocketRejectsCrossOrigin(t *testing.T) {
	server, _ := newTestServer(t)
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := http.Header{}
	header.Set("Origin", "https://evil.example")
	header.Set("Cookie", "__Host-rd_session=session-1")
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header})
	if err == nil {
		_ = conn.Close(websocket.StatusNormalClosure, "")
		t.Fatal("expected cross-origin dial to fail")
	}
}

func TestWebSocketProtocol(t *testing.T) {
	server, backend := newTestServer(t)
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws?cols=100&rows=40"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	header := http.Header{}
	header.Set("Origin", "https://rdev.example.com")
	header.Set("Cookie", "__Host-rd_session=session-1")
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

	messageType, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read ready: %v", err)
	}
	if messageType != websocket.MessageText || !strings.Contains(string(data), `"ready"`) {
		t.Fatalf("first message = %s %s", messageType, data)
	}

	session := backend.current()
	if session == nil {
		t.Fatal("terminal was not started")
	}

	if err := conn.Write(ctx, websocket.MessageBinary, []byte("echo hi\n")); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	select {
	case input := <-session.input:
		if string(input) != "echo hi\n" {
			t.Fatalf("input = %q", input)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal did not receive input")
	}

	select {
	case deadline := <-session.writeDeadline:
		if deadline.IsZero() {
			t.Fatal("terminal write deadline was not set")
		}
	default:
		t.Fatal("terminal write deadline was not set before the write")
	}

	session.output <- []byte("hi\r\n")
	messageType, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if messageType != websocket.MessageBinary || string(data) != "hi\r\n" {
		t.Fatalf("output = %s %q", messageType, data)
	}

	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatalf("write resize: %v", err)
	}
	select {
	case size := <-session.resize:
		if size != [2]uint16{120, 40} {
			t.Fatalf("resize = %v", size)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resize was not forwarded")
	}
}

// mutableAuth lets a test revoke or reassign the session after the WebSocket
// is already open.
type mutableAuth struct {
	mu           sync.Mutex
	unauthorized bool
	username     string
}

func (a *mutableAuth) set(unauthorized bool, username string) {
	a.mu.Lock()
	a.unauthorized = unauthorized
	a.username = username
	a.mu.Unlock()
}

func (a *mutableAuth) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/api/v1/sessions/current", func(w http.ResponseWriter, _ *http.Request) {
		a.mu.Lock()
		unauthorized, username := a.unauthorized, a.username
		a.mu.Unlock()
		if unauthorized {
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
			"user": map[string]any{
				"sub": "sub-1", "username": username, "name": "Remote Dev", "isActive": true,
			},
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func openTestSocket(t *testing.T, serverURL string) (*websocket.Conn, context.Context, context.CancelFunc) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(serverURL, "http") + "/ws?cols=100&rows=40"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	header := http.Header{}
	header.Set("Origin", "https://rdev.example.com")
	header.Set("Cookie", "__Host-rd_session=session-1")
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		cancel()
		t.Fatalf("dial: %v", err)
	}
	messageType, data, err := conn.Read(ctx)
	if err != nil || messageType != websocket.MessageText || !strings.Contains(string(data), `"ready"`) {
		cancel()
		t.Fatalf("ready message: %v %s", err, data)
	}
	return conn, ctx, cancel
}

func TestWebSocketClosesOnRevokedSession(t *testing.T) {
	auth := &mutableAuth{username: "dev@example.com"}
	server, _ := newTestServerWithAuth(t, auth.server(t).URL, 50*time.Millisecond)
	conn, ctx, cancel := openTestSocket(t, server.URL)
	defer cancel()
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

	auth.set(true, "dev@example.com")
	_, _, err := conn.Read(ctx)
	if status := websocket.CloseStatus(err); status != closeExpired {
		t.Fatalf("close status = %v, err = %v; want %v", status, err, closeExpired)
	}
}

func TestWebSocketClosesOnWrongAccount(t *testing.T) {
	auth := &mutableAuth{username: "dev@example.com"}
	server, _ := newTestServerWithAuth(t, auth.server(t).URL, 50*time.Millisecond)
	conn, ctx, cancel := openTestSocket(t, server.URL)
	defer cancel()
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

	auth.set(false, "someone-else@example.com")
	_, _, err := conn.Read(ctx)
	if status := websocket.CloseStatus(err); status != closeRevoked {
		t.Fatalf("close status = %v, err = %v; want %v", status, err, closeRevoked)
	}
}

func TestWebSocketClosesWithShellExited(t *testing.T) {
	server, backend := newTestServer(t)
	conn, ctx, cancel := openTestSocket(t, server.URL)
	defer cancel()
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

	_ = backend.current().Close()
	for {
		_, _, err := conn.Read(ctx)
		if err == nil {
			// Drain the optional exit control message before the close frame.
			continue
		}
		if status := websocket.CloseStatus(err); status != closeShellExited {
			t.Fatalf("close status = %v, err = %v; want %v", status, err, closeShellExited)
		}
		return
	}
}

var terminalCSRFPattern = regexp.MustCompile(`data-csrf="([^"]+)"`)

func sessionAccessCookie() *http.Cookie {
	return &http.Cookie{Name: "__Host-rd_session", Value: "session-1"}
}

func tabCredentials(t *testing.T, serverURL string) (*http.Cookie, *http.Cookie, string) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodGet, serverURL+"/", nil)
	request.AddCookie(sessionAccessCookie())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(response.Body)
	match := terminalCSRFPattern.FindSubmatch(body)
	if len(match) != 2 {
		t.Fatal("no csrf token in terminal page")
	}
	var csrfCookie *http.Cookie
	for _, cookie := range response.Cookies() {
		if cookie.Name == "__Host-rd_csrf" {
			csrfCookie = cookie
		}
	}
	if csrfCookie == nil {
		t.Fatal("no csrf cookie")
	}
	return sessionAccessCookie(), csrfCookie, string(match[1])
}

func postTab(t *testing.T, serverURL, path, body string, access, csrf *http.Cookie, token string) *http.Response {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, serverURL+path, strings.NewReader(body))
	request.Header.Set("Origin", "https://rdev.example.com")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", token)
	request.AddCookie(access)
	request.AddCookie(csrf)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return response
}

func TestTabsList(t *testing.T) {
	server, backend := newTestServer(t)
	backend.windows = []terminal.Window{
		{ID: "@1", Index: 0, Name: "bash", Active: true},
		{ID: "@2", Index: 1, Name: "opencode"},
	}
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/api/tabs", nil)
	request.AddCookie(sessionAccessCookie())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET /api/tabs: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	var payload tabsResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(payload.Tabs) != 2 {
		t.Fatalf("tabs = %#v", payload.Tabs)
	}
	if payload.Tabs[0].ID != "@1" || !payload.Tabs[0].Active || payload.Tabs[1].Name != "opencode" {
		t.Fatalf("tabs = %#v", payload.Tabs)
	}
}

func TestTabsListEmpty(t *testing.T) {
	server, _ := newTestServer(t)
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/api/tabs", nil)
	request.AddCookie(sessionAccessCookie())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET /api/tabs: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	var payload tabsResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Tabs == nil {
		t.Fatal("tabs = null, want []")
	}
	if len(payload.Tabs) != 0 {
		t.Fatalf("tabs = %#v, want none", payload.Tabs)
	}
}

func TestTabsListRequiresSession(t *testing.T) {
	server, _ := newTestServer(t)
	response, err := http.Get(server.URL + "/api/tabs")
	if err != nil {
		t.Fatalf("GET /api/tabs: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.StatusCode)
	}
}

func TestTabsListError(t *testing.T) {
	server, backend := newTestServer(t)
	backend.listErr = errors.New("tmux unavailable")
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/api/tabs", nil)
	request.AddCookie(sessionAccessCookie())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET /api/tabs: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.StatusCode)
	}
}

func TestTabsMutationsRequireCSRF(t *testing.T) {
	cases := []struct {
		name string
		path string
		body string
	}{
		{name: "select", path: "/api/tabs/select", body: `{"id":"@1"}`},
		{name: "new", path: "/api/tabs/new", body: `{}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server, backend := newTestServer(t)
			request, _ := http.NewRequest(http.MethodPost, server.URL+testCase.path, strings.NewReader(testCase.body))
			request.Header.Set("Origin", "https://rdev.example.com")
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(sessionAccessCookie())
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatalf("POST %s: %v", testCase.path, err)
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", response.StatusCode)
			}
			backend.mu.Lock()
			defer backend.mu.Unlock()
			if len(backend.selectCalls) != 0 || backend.newCalls != 0 {
				t.Fatal("tab mutation applied without CSRF")
			}
		})
	}
}

func TestTabsMutationsRejectCrossOrigin(t *testing.T) {
	cases := []struct {
		name string
		path string
		body string
	}{
		{name: "select", path: "/api/tabs/select", body: `{"id":"@1"}`},
		{name: "new", path: "/api/tabs/new", body: `{}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server, backend := newTestServer(t)
			access, csrf, token := tabCredentials(t, server.URL)
			request, _ := http.NewRequest(http.MethodPost, server.URL+testCase.path, strings.NewReader(testCase.body))
			request.Header.Set("Origin", "https://evil.example")
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-CSRF-Token", token)
			request.AddCookie(access)
			request.AddCookie(csrf)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatalf("POST %s: %v", testCase.path, err)
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", response.StatusCode)
			}
			backend.mu.Lock()
			defer backend.mu.Unlock()
			if len(backend.selectCalls) != 0 || backend.newCalls != 0 {
				t.Fatal("tab mutation applied from a cross-origin request")
			}
		})
	}
}

func TestTabsSelect(t *testing.T) {
	server, backend := newTestServer(t)
	access, csrf, token := tabCredentials(t, server.URL)
	response := postTab(t, server.URL, "/api/tabs/select", `{"id":"@2"}`, access, csrf, token)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if len(backend.selectCalls) != 1 || backend.selectCalls[0] != "@2" {
		t.Fatalf("select calls = %#v", backend.selectCalls)
	}
}

func TestTabsSelectErrors(t *testing.T) {
	cases := []struct {
		name       string
		selectErr  error
		body       string
		wantStatus int
	}{
		{name: "invalid", selectErr: terminal.ErrInvalidWindow, body: `{"id":"nope"}`, wantStatus: http.StatusBadRequest},
		{name: "missing", selectErr: terminal.ErrWindowNotFound, body: `{"id":"@9"}`, wantStatus: http.StatusNotFound},
		{name: "unavailable", selectErr: errors.New("tmux unavailable"), body: `{"id":"@1"}`, wantStatus: http.StatusServiceUnavailable},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server, backend := newTestServer(t)
			backend.selectErr = testCase.selectErr
			access, csrf, token := tabCredentials(t, server.URL)
			response := postTab(t, server.URL, "/api/tabs/select", testCase.body, access, csrf, token)
			defer func() { _ = response.Body.Close() }()
			if response.StatusCode != testCase.wantStatus {
				t.Fatalf("status = %d, want %d", response.StatusCode, testCase.wantStatus)
			}
		})
	}
}

func TestTabsSelectInvalidRequest(t *testing.T) {
	server, backend := newTestServer(t)
	access, csrf, token := tabCredentials(t, server.URL)
	response := postTab(t, server.URL, "/api/tabs/select", `not-json`, access, csrf, token)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.StatusCode)
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if len(backend.selectCalls) != 0 {
		t.Fatal("tab selected for malformed request")
	}
}

func TestTabsNew(t *testing.T) {
	server, backend := newTestServer(t)
	access, csrf, token := tabCredentials(t, server.URL)
	response := postTab(t, server.URL, "/api/tabs/new", `{}`, access, csrf, token)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if backend.newCalls != 1 {
		t.Fatalf("new calls = %d, want 1", backend.newCalls)
	}
}

func TestTabsNewError(t *testing.T) {
	server, backend := newTestServer(t)
	backend.newErr = errors.New("tmux unavailable")
	access, csrf, token := tabCredentials(t, server.URL)
	response := postTab(t, server.URL, "/api/tabs/new", `{}`, access, csrf, token)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.StatusCode)
	}
}
