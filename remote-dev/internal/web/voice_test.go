package web

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/config"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/opencode"
)

type fakeVoiceSource struct {
	mu              sync.Mutex
	sessionCalls    int
	sessionsForCall func(call int) ([]opencode.Session, error)
	subscribeCalls  int
	eventsForCall   func(call int) chan opencode.Event
	events          chan opencode.Event
	subscribeErr    error
	gotTypes        []string
}

func (f *fakeVoiceSource) RootSessions(_ context.Context) ([]opencode.Session, error) {
	f.mu.Lock()
	f.sessionCalls++
	call := f.sessionCalls
	f.mu.Unlock()
	if f.sessionsForCall == nil {
		return nil, nil
	}
	return f.sessionsForCall(call)
}

func (f *fakeVoiceSource) Subscribe(_ context.Context, types ...string) (<-chan opencode.Event, error) {
	f.mu.Lock()
	f.gotTypes = append([]string(nil), types...)
	f.subscribeCalls++
	call := f.subscribeCalls
	f.mu.Unlock()
	if f.subscribeErr != nil {
		return nil, f.subscribeErr
	}
	if f.eventsForCall != nil {
		return f.eventsForCall(call), nil
	}
	return f.events, nil
}

func (f *fakeVoiceSource) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessionCalls
}

func newVoiceTestServer(t *testing.T, source VoiceSource) *httptest.Server {
	t.Helper()
	return newVoiceTestServerWithAuth(t, source, testAuthServer(t).URL)
}

func newVoiceTestServerWithAuth(t *testing.T, source VoiceSource, authURL string) *httptest.Server {
	t.Helper()
	return newVoiceTestServerWithRevalidate(t, source, authURL, 0)
}

func newVoiceTestServerWithRevalidate(t *testing.T, source VoiceSource, authURL string, revalidate time.Duration) *httptest.Server {
	t.Helper()
	_, httpServer := newVoiceServerWithRevalidate(t, source, authURL, revalidate)
	return httpServer
}

func newVoiceServerWithRevalidate(t *testing.T, source VoiceSource, authURL string, revalidate time.Duration) (*Server, *httptest.Server) {
	t.Helper()
	cfg := config.Config{
		Domain:      "rdev.example.com",
		Username:    "dev@example.com",
		AuthURL:     authURL,
		Port:        8080,
		Workdir:     "/tmp",
		TmuxSession: "remote-dev",
		IdleTimeout: 30 * time.Minute,
	}
	server, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if revalidate > 0 {
		server.revalidateInterval = revalidate
	}
	server.Terminal = &fakeBackend{}
	server.Voice = source
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	return server, httpServer
}

func openVoiceStream(t *testing.T, serverURL string, authenticated bool) (*http.Response, context.CancelFunc) {
	t.Helper()
	return openVoiceStreamWith(t, serverURL, authenticated, nil, 0)
}

func openVoiceStreamWith(t *testing.T, serverURL string, authenticated bool, headers http.Header, timeout time.Duration) (*http.Response, context.CancelFunc) {
	t.Helper()
	ctx := context.Background()
	cancel := func() {}
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, serverURL+"/api/voice/stream", nil)
	if err != nil {
		cancel()
		t.Fatalf("new request: %v", err)
	}
	if authenticated {
		request.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: "session-1"})
	}
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		cancel()
		t.Fatalf("GET /api/voice/stream: %v", err)
	}
	return response, cancel
}

func readVoiceEvent(t *testing.T, reader *bufio.Reader) (string, string) {
	t.Helper()
	event, data, _ := readVoiceEventWithID(t, reader)
	return event, data
}

func readVoiceEventWithID(t *testing.T, reader *bufio.Reader) (string, string, string) {
	t.Helper()
	var event, data, id string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if event != "" || data != "" {
				return event, data, id
			}
		case strings.HasPrefix(line, ":"):
			// Heartbeat.
		case strings.HasPrefix(line, "id:"):
			id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
}

func TestVoiceStreamRequiresSession(t *testing.T) {
	source := &fakeVoiceSource{events: make(chan opencode.Event)}
	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStream(t, server.URL, false)
	defer cancel()
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.StatusCode)
	}
}

func TestVoiceStreamRejectsWrongAccount(t *testing.T) {
	source := &fakeVoiceSource{events: make(chan opencode.Event)}
	server := newVoiceTestServerWithAuth(t, source, testAuthServerForUsername(t, "other@example.com").URL)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.StatusCode)
	}
}

func TestVoiceStreamRefusesWhenUnconfigured(t *testing.T) {
	server := newVoiceTestServer(t, nil)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.StatusCode)
	}
}

func TestVoiceStreamRelaysOnlyRootSessionText(t *testing.T) {
	source := &fakeVoiceSource{
		sessionsForCall: func(int) ([]opencode.Session, error) {
			return []opencode.Session{{ID: "ses_root"}}, nil
		},
		events: make(chan opencode.Event, 8),
	}
	source.events <- textDelta("ses_child", "msg_child", 0, "subagent")
	source.events <- textDelta("ses_root", "msg_1", 0, "Hel")
	source.events <- textEnded("ses_root", "msg_1", 1, "Hello")

	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	if got := response.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("content-type = %q", got)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("cache-control = %q", got)
	}

	reader := bufio.NewReader(response.Body)
	event, data := readVoiceEvent(t, reader)
	if event != "status" || !strings.Contains(data, "connected") {
		t.Fatalf("first event = %q %q", event, data)
	}

	event, data = readVoiceEvent(t, reader)
	if event != "text" {
		t.Fatalf("second event = %q %q", event, data)
	}
	var delta voiceFrame
	if err := json.Unmarshal([]byte(data), &delta); err != nil {
		t.Fatalf("decode delta: %v", err)
	}
	if delta.Event != "delta" || delta.SessionID != "ses_root" || delta.MessageID != "msg_1" || delta.Delta != "Hel" || delta.Ordinal != 0 {
		t.Errorf("delta = %+v", delta)
	}

	event, data = readVoiceEvent(t, reader)
	if event != "text" {
		t.Fatalf("third event = %q %q", event, data)
	}
	var ended voiceFrame
	if err := json.Unmarshal([]byte(data), &ended); err != nil {
		t.Fatalf("decode ended: %v", err)
	}
	if ended.Event != "ended" || ended.SessionID != "ses_root" || ended.MessageID != "msg_1" || ended.Ordinal != 1 {
		t.Errorf("ended = %+v", ended)
	}
	if strings.Contains(data, `"text"`) {
		t.Errorf("ended frame relayed the full text: %s", data)
	}

	source.mu.Lock()
	types := append([]string(nil), source.gotTypes...)
	source.mu.Unlock()
	if strings.Join(types, ",") != strings.Join(voiceEventTypes, ",") {
		t.Errorf("subscribed types = %v, want %v", types, voiceEventTypes)
	}
}

func TestVoiceStreamFollowsViewedSession(t *testing.T) {
	source := &fakeVoiceSource{
		sessionsForCall: func(int) ([]opencode.Session, error) {
			return []opencode.Session{{ID: "ses_a"}, {ID: "ses_b"}}, nil
		},
		events: make(chan opencode.Event, 8),
	}
	source.events <- viewed("ses_b")
	source.events <- textDelta("ses_a", "msg_a", 0, "background")
	source.events <- textDelta("ses_b", "msg_b", 0, "foreground")

	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	if event, data := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q %q", event, data)
	}
	event, data, id := readVoiceEventWithID(t, reader)
	if event != "session" || id != "ses_b" || !strings.Contains(data, "ses_b") {
		t.Fatalf("viewed marker = %q %q id=%q", event, data, id)
	}
	event, data = readVoiceEvent(t, reader)
	if event != "text" || !strings.Contains(data, "ses_b") || !strings.Contains(data, "foreground") {
		t.Fatalf("second event = %q %q", event, data)
	}
}

func TestVoiceStreamResumesViewedSessionFromLastEventID(t *testing.T) {
	source := &fakeVoiceSource{
		sessionsForCall: func(int) ([]opencode.Session, error) {
			return []opencode.Session{{ID: "ses_a"}, {ID: "ses_b"}}, nil
		},
		events: make(chan opencode.Event, 4),
	}
	source.events <- textDelta("ses_a", "msg_a", 0, "background")
	source.events <- textDelta("ses_b", "msg_b", 0, "foreground")

	server := newVoiceTestServer(t, source)
	headers := http.Header{"Last-Event-ID": []string{"ses_b"}}
	response, cancel := openVoiceStreamWith(t, server.URL, true, headers, 5*time.Second)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	if event, data := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q %q", event, data)
	}
	event, data := readVoiceEvent(t, reader)
	if event != "text" || !strings.Contains(data, "ses_b") || !strings.Contains(data, "foreground") {
		t.Fatalf("text event = %q %q", event, data)
	}
}

func TestVoiceStreamPreservesViewedSessionAcrossUpstreamReconnect(t *testing.T) {
	first := make(chan opencode.Event, 4)
	second := make(chan opencode.Event, 4)
	source := &fakeVoiceSource{
		sessionsForCall: func(int) ([]opencode.Session, error) {
			return []opencode.Session{{ID: "ses_a"}, {ID: "ses_b"}}, nil
		},
		eventsForCall: func(call int) chan opencode.Event {
			if call == 1 {
				return first
			}
			return second
		},
	}
	first <- viewed("ses_b")
	first <- textDelta("ses_b", "msg_1", 0, "before.")
	close(first)
	second <- textDelta("ses_a", "msg_2", 0, "background.")
	second <- textDelta("ses_b", "msg_3", 0, "after.")

	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStreamWith(t, server.URL, true, nil, 6*time.Second)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	if event, data := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q %q", event, data)
	}
	if event, data, _ := readVoiceEventWithID(t, reader); event != "session" || !strings.Contains(data, "ses_b") {
		t.Fatalf("viewed marker = %q %q", event, data)
	}
	if event, data := readVoiceEvent(t, reader); event != "text" || !strings.Contains(data, "before") {
		t.Fatalf("first text = %q %q", event, data)
	}
	if event, data := readVoiceEvent(t, reader); event != "status" || !strings.Contains(data, "waiting") {
		t.Fatalf("waiting status = %q %q", event, data)
	}
	if event, data := readVoiceEvent(t, reader); event != "status" || !strings.Contains(data, "connected") {
		t.Fatalf("connected status = %q %q", event, data)
	}
	event, data := readVoiceEvent(t, reader)
	if event != "text" || !strings.Contains(data, "ses_b") || !strings.Contains(data, "after") {
		t.Fatalf("text after reconnect = %q %q", event, data)
	}
}

func TestVoiceRegistrationReleaseDoesNotClearSuccessor(t *testing.T) {
	server := &Server{}
	var firstCanceled, secondCanceled, thirdCanceled atomic.Bool

	first := server.registerVoiceStream(func() { firstCanceled.Store(true) })
	second := server.registerVoiceStream(func() { secondCanceled.Store(true) })
	if !first.replaced.Load() {
		t.Fatal("replaced stream was not marked")
	}
	if !firstCanceled.Load() {
		t.Fatal("replaced stream was not cancelled")
	}
	if server.voiceCurrent != second {
		t.Fatal("new stream did not take the slot")
	}

	// The superseded handler runs its deferred release after the new stream is
	// current. It must not cancel or clear its successor.
	server.releaseVoiceStream(first)
	if server.voiceCurrent != second {
		t.Fatal("releasing the replaced stream cleared its successor")
	}
	if secondCanceled.Load() {
		t.Fatal("releasing the replaced stream cancelled its successor")
	}

	third := server.registerVoiceStream(func() { thirdCanceled.Store(true) })
	server.CloseVoiceStreams()
	if server.voiceCurrent != nil {
		t.Fatal("shutdown left the voice slot occupied")
	}
	if !thirdCanceled.Load() {
		t.Fatal("shutdown did not cancel the active stream")
	}
	if third.replaced.Load() {
		t.Fatal("shutdown marked the stream as replaced")
	}
}

func TestVoiceStreamReplacesPreviousStream(t *testing.T) {
	source := &fakeVoiceSource{events: make(chan opencode.Event)}
	server := newVoiceTestServer(t, source)

	first, firstCancel := openVoiceStreamWith(t, server.URL, true, nil, 2*time.Second)
	defer firstCancel()
	defer func() { _ = first.Body.Close() }()
	firstReader := bufio.NewReader(first.Body)
	if event, _ := readVoiceEvent(t, firstReader); event != "status" {
		t.Fatalf("first event = %q, want status", event)
	}

	second, secondCancel := openVoiceStreamWith(t, server.URL, true, nil, 2*time.Second)
	defer secondCancel()
	defer func() { _ = second.Body.Close() }()
	secondReader := bufio.NewReader(second.Body)
	if event, _ := readVoiceEvent(t, secondReader); event != "status" {
		t.Fatalf("second event = %q, want status", event)
	}

	body, err := io.ReadAll(first.Body)
	if err != nil {
		t.Fatalf("first stream did not close after replacement: %v", err)
	}
	if !strings.Contains(string(body), "event: replaced") {
		t.Fatalf("first stream did not receive replaced event: %q", body)
	}
}

func TestCloseVoiceStreamsEndsActiveStream(t *testing.T) {
	source := &fakeVoiceSource{events: make(chan opencode.Event)}
	server, httpServer := newVoiceServerWithRevalidate(t, source, testAuthServer(t).URL, 0)

	response, cancel := openVoiceStreamWith(t, httpServer.URL, true, nil, 2*time.Second)
	defer cancel()
	defer func() { _ = response.Body.Close() }()
	reader := bufio.NewReader(response.Body)
	if event, _ := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q, want status", event)
	}

	server.CloseVoiceStreams()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("stream stayed open after CloseVoiceStreams: %v", err)
	}
	if strings.Contains(string(body), "event: replaced") {
		t.Fatalf("shutdown sent a takeover event: %q", body)
	}
}

func TestVoiceStreamRefreshesUnknownSession(t *testing.T) {
	source := &fakeVoiceSource{
		sessionsForCall: func(call int) ([]opencode.Session, error) {
			if call == 1 {
				return nil, nil
			}
			return []opencode.Session{{ID: "ses_new"}}, nil
		},
		events: make(chan opencode.Event, 4),
	}
	source.events <- textDelta("ses_new", "msg_1", 0, "Hi")

	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	if event, data := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q %q", event, data)
	}
	event, data := readVoiceEvent(t, reader)
	if event != "text" || !strings.Contains(data, "ses_new") {
		t.Fatalf("second event = %q %q", event, data)
	}
	if source.calls() < 2 {
		t.Fatalf("RootSessions calls = %d, want a refresh", source.calls())
	}
}

func TestVoiceStreamReconnectsWhenUpstreamUnavailable(t *testing.T) {
	source := &fakeVoiceSource{subscribeErr: io.ErrUnexpectedEOF}
	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	event, data := readVoiceEvent(t, reader)
	if event != "status" || !strings.Contains(data, "waiting") {
		t.Fatalf("first event = %q %q", event, data)
	}
}

func TestVoiceStreamClosesWhenSessionRevoked(t *testing.T) {
	var revoked atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/api/v1/sessions/current", func(w http.ResponseWriter, r *http.Request) {
		if revoked.Load() || r.Header.Get("Authorization") != "Bearer session-1" {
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
				"sub": "sub-1", "username": "dev@example.com", "name": "Remote Dev", "isActive": true,
			},
		})
	})
	authServer := httptest.NewServer(mux)
	t.Cleanup(authServer.Close)

	source := &fakeVoiceSource{events: make(chan opencode.Event)}
	server := newVoiceTestServerWithRevalidate(t, source, authServer.URL, 20*time.Millisecond)

	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	if event, _ := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q, want status", event)
	}

	revoked.Store(true)
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, reader)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("voice stream stayed open after the session was revoked")
	}
}

func TestVoiceStreamRelaysCurrentRootPrompts(t *testing.T) {
	source := &fakeVoiceSource{
		sessionsForCall: func(int) ([]opencode.Session, error) {
			return []opencode.Session{{ID: "ses_root"}}, nil
		},
		events: make(chan opencode.Event, 16),
	}
	source.events <- formCreated("ses_child", "frm_child", "Child form", "Which child?", nil, false)
	source.events <- formCreated("ses_root", "frm_1", "Questions", "Which approach?", []opencode.FormOption{{Label: "Option A", Description: "First way"}}, true)
	source.events <- opencode.Event{Type: "form.replied", Data: json.RawMessage(`{"id":"frm_1","sessionID":"ses_root","answer":{"q0":"secret answer"}}`)}
	source.events <- permissionAsked("ses_root", "per_1", "bash", []string{"git status"}, []string{"command"}, "Allow?")
	source.events <- permissionReplied("ses_root", "per_1", "once")

	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	if event, _ := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q, want status", event)
	}

	event, data := readVoiceEvent(t, reader)
	if event != "prompt" {
		t.Fatalf("form open event = %q %q", event, data)
	}
	var form voicePromptFrame
	if err := json.Unmarshal([]byte(data), &form); err != nil {
		t.Fatalf("decode form frame: %v", err)
	}
	if form.Action != "open" || form.Kind != "form" || form.ID != "frm_1" || form.SessionID != "ses_root" || form.Title != "Questions" {
		t.Errorf("form frame = %+v", form)
	}
	if len(form.Fields) != 1 || form.Fields[0].Title != "Which approach?" || !form.Fields[0].Custom {
		t.Errorf("form fields = %+v", form.Fields)
	}
	if len(form.Fields[0].Options) != 1 || form.Fields[0].Options[0].Label != "Option A" || form.Fields[0].Options[0].Description != "First way" {
		t.Errorf("form options = %+v", form.Fields[0].Options)
	}

	event, data = readVoiceEvent(t, reader)
	if event != "prompt" {
		t.Fatalf("form close event = %q %q", event, data)
	}
	var closed voicePromptFrame
	if err := json.Unmarshal([]byte(data), &closed); err != nil {
		t.Fatalf("decode closed form: %v", err)
	}
	if closed.Action != "closed" || closed.Kind != "form" || closed.ID != "frm_1" || closed.SessionID != "ses_root" {
		t.Errorf("closed form = %+v", closed)
	}
	if strings.Contains(data, "secret") || strings.Contains(data, "fields") {
		t.Errorf("closed form leaked answer or fields: %s", data)
	}

	event, data = readVoiceEvent(t, reader)
	if event != "prompt" {
		t.Fatalf("permission open event = %q %q", event, data)
	}
	var permission voicePromptFrame
	if err := json.Unmarshal([]byte(data), &permission); err != nil {
		t.Fatalf("decode permission frame: %v", err)
	}
	if permission.Action != "open" || permission.Kind != "permission" || permission.ID != "per_1" || permission.ActionName != "bash" || permission.Message != "Allow?" {
		t.Errorf("permission frame = %+v", permission)
	}
	if len(permission.Resources) != 1 || permission.Resources[0] != "git status" || !permission.AlwaysAllow {
		t.Errorf("permission fields = %+v", permission)
	}
	if strings.Contains(data, "command") || strings.Contains(data, "save") {
		t.Errorf("permission open leaked save patterns: %s", data)
	}

	event, data = readVoiceEvent(t, reader)
	if event != "prompt" {
		t.Fatalf("permission close event = %q %q", event, data)
	}
	var permissionClosed voicePromptFrame
	if err := json.Unmarshal([]byte(data), &permissionClosed); err != nil {
		t.Fatalf("decode closed permission: %v", err)
	}
	if permissionClosed.Action != "closed" || permissionClosed.Kind != "permission" || permissionClosed.ID != "per_1" {
		t.Errorf("closed permission = %+v", permissionClosed)
	}
	if strings.Contains(data, "once") {
		t.Errorf("closed permission leaked reply: %s", data)
	}
}

func TestVoiceStreamFollowsViewedSessionForPrompts(t *testing.T) {
	source := &fakeVoiceSource{
		sessionsForCall: func(int) ([]opencode.Session, error) {
			return []opencode.Session{{ID: "ses_a"}, {ID: "ses_b"}}, nil
		},
		events: make(chan opencode.Event, 8),
	}
	source.events <- viewed("ses_b")
	source.events <- formCreated("ses_a", "frm_a", "Old", "Old question?", nil, true)
	source.events <- formCreated("ses_b", "frm_b", "New", "New question?", nil, true)

	server := newVoiceTestServer(t, source)
	response, cancel := openVoiceStream(t, server.URL, true)
	defer cancel()
	defer func() { _ = response.Body.Close() }()

	reader := bufio.NewReader(response.Body)
	if event, _ := readVoiceEvent(t, reader); event != "status" {
		t.Fatalf("first event = %q, want status", event)
	}
	if event, data, id := readVoiceEventWithID(t, reader); event != "session" || id != "ses_b" {
		t.Fatalf("viewed marker = %q %q id=%q", event, data, id)
	}
	event, data := readVoiceEvent(t, reader)
	if event != "prompt" || !strings.Contains(data, `"frm_b"`) || !strings.Contains(data, `"ses_b"`) {
		t.Fatalf("prompt event = %q %q", event, data)
	}
}

func TestVoicePromptFor(t *testing.T) {
	if _, ok := voicePromptFor(opencode.Event{Type: "form.created", Data: json.RawMessage(`{"form":{"id":"frm_1"}}`)}); ok {
		t.Error("form.created without session accepted")
	}
	if _, ok := voicePromptFor(opencode.Event{Type: "form.cancelled", Data: json.RawMessage(`{"id":"frm_1"}`)}); ok {
		t.Error("form.cancelled without session accepted")
	}
	if _, ok := voicePromptFor(opencode.Event{Type: "permission.asked", Data: json.RawMessage(`{"action":"bash","sessionID":"s"}`)}); ok {
		t.Error("permission.asked without id accepted")
	}
	if _, ok := voicePromptFor(opencode.Event{Type: "permission.replied", Data: json.RawMessage(`{"sessionID":"s"}`)}); ok {
		t.Error("permission.replied without requestID accepted")
	}
	if _, ok := voicePromptFor(opencode.Event{Type: "session.tool.started", Data: json.RawMessage(`{}`)}); ok {
		t.Error("unrelated event accepted")
	}
	closed, ok := voicePromptFor(opencode.Event{Type: "form.replied", Data: json.RawMessage(`{"id":"frm_1","sessionID":"s","answer":{"q0":"secret"}}`)})
	if !ok || closed.Action != "closed" || closed.Title != "" || len(closed.Fields) != 0 {
		t.Errorf("form.replied frame = %+v ok=%v", closed, ok)
	}
	payload, err := json.Marshal(closed)
	if err != nil || strings.Contains(string(payload), "secret") {
		t.Errorf("closed frame = %s err=%v, want no answer", payload, err)
	}
}

func TestVoiceFrameFor(t *testing.T) {
	delta, ok := voiceFrameFor(opencode.Event{Type: "session.text.delta", Data: json.RawMessage(`{"sessionID":"s","assistantMessageID":"m","ordinal":2,"delta":"x"}`)})
	if !ok || delta.Event != "delta" || delta.Ordinal != 2 || delta.Delta != "x" {
		t.Errorf("delta frame = %+v ok=%v", delta, ok)
	}
	ended, ok := voiceFrameFor(opencode.Event{Type: "session.text.ended", Data: json.RawMessage(`{"sessionID":"s","assistantMessageID":"m","ordinal":3,"text":"done"}`)})
	if !ok || ended.Event != "ended" || ended.SessionID != "s" || ended.MessageID != "m" || ended.Ordinal != 3 {
		t.Errorf("ended frame = %+v ok=%v", ended, ok)
	}
	if payload, err := json.Marshal(ended); err != nil || strings.Contains(string(payload), `"text"`) {
		t.Errorf("ended frame = %s err=%v, want no text field", payload, err)
	}
	for _, event := range []opencode.Event{
		{Type: "session.tool.started", Data: json.RawMessage(`{"sessionID":"s"}`)},
		{Type: "session.text.delta", Data: json.RawMessage(`{"sessionID":""}`)},
		{Type: "session.text.delta", Data: json.RawMessage(`not-json`)},
	} {
		if frame, ok := voiceFrameFor(event); ok {
			t.Errorf("event %q produced frame %+v, want dropped", event.Type, frame)
		}
	}
}

func textDelta(sessionID, messageID string, ordinal int, delta string) opencode.Event {
	payload, _ := json.Marshal(opencode.TextDelta{SessionID: sessionID, MessageID: messageID, Ordinal: ordinal, Delta: delta})
	return opencode.Event{Type: "session.text.delta", Data: payload}
}

func textEnded(sessionID, messageID string, ordinal int, text string) opencode.Event {
	payload, _ := json.Marshal(opencode.TextEnded{SessionID: sessionID, MessageID: messageID, Ordinal: ordinal, Text: text})
	return opencode.Event{Type: "session.text.ended", Data: payload}
}

func viewed(sessionID string) opencode.Event {
	payload, _ := json.Marshal(map[string]string{"sessionID": sessionID})
	return opencode.Event{Type: "session.viewed", Data: payload}
}

func formCreated(sessionID, formID, title, fieldTitle string, options []opencode.FormOption, custom bool) opencode.Event {
	payload, _ := json.Marshal(opencode.FormCreated{Form: opencode.FormInfo{
		ID:        formID,
		SessionID: sessionID,
		Title:     title,
		Fields: []opencode.FormField{{
			Key:     "q0",
			Title:   fieldTitle,
			Type:    "string",
			Custom:  custom,
			Options: options,
		}},
	}})
	return opencode.Event{Type: "form.created", Data: payload}
}

func permissionAsked(sessionID, id, action string, resources, save []string, message string) opencode.Event {
	payload, _ := json.Marshal(opencode.PermissionAsked{
		ID:        id,
		SessionID: sessionID,
		Action:    action,
		Resources: resources,
		Save:      save,
		Message:   message,
	})
	return opencode.Event{Type: "permission.asked", Data: payload}
}

func permissionReplied(sessionID, id, reply string) opencode.Event {
	payload, _ := json.Marshal(opencode.PermissionReplied{
		SessionID: sessionID,
		RequestID: id,
		Reply:     reply,
	})
	return opencode.Event{Type: "permission.replied", Data: payload}
}
