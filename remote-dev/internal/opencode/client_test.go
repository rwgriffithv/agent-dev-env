package opencode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateServiceURL(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "ipv4 loopback", raw: "http://127.0.0.1:49374"},
		{name: "ipv6 loopback", raw: "http://[::1]:49374"},
		{name: "localhost", raw: "http://localhost:49374"},
		{name: "trailing slash", raw: "http://127.0.0.1:49374/"},
		{name: "https loopback", raw: "https://127.0.0.1:49374"},
		{name: "remote host", raw: "http://192.168.1.10:49374", wantErr: true},
		{name: "public host", raw: "http://example.com:49374", wantErr: true},
		{name: "non-http scheme", raw: "file:///tmp/service.json", wantErr: true},
		{name: "missing host", raw: "http://", wantErr: true},
		{name: "credentials", raw: "http://user:pass@127.0.0.1:49374", wantErr: true},
		{name: "query", raw: "http://127.0.0.1:49374?x=1", wantErr: true},
		{name: "path", raw: "http://127.0.0.1:49374/api", wantErr: true},
		{name: "empty", raw: "", wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			parsed, err := ValidateServiceURL(testCase.raw)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("ValidateServiceURL(%q) = %v, want error", testCase.raw, parsed)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateServiceURL(%q): %v", testCase.raw, err)
			}
			if parsed.Path != "" {
				t.Fatalf("path = %q, want empty", parsed.Path)
			}
		})
	}
}

func TestReadServiceFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "service.json")
	body := `{"id":"abc","version":"2.4.5","url":"http://127.0.0.1:49374","pid":108,"password":"secret"}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	service, err := ReadServiceFile(path)
	if err != nil {
		t.Fatalf("ReadServiceFile: %v", err)
	}
	if service.URL.String() != "http://127.0.0.1:49374" {
		t.Errorf("url = %q", service.URL.String())
	}
	if service.Password != "secret" {
		t.Errorf("password not read")
	}

	cases := []struct {
		name string
		body string
	}{
		{name: "missing password", body: `{"url":"http://127.0.0.1:49374"}`},
		{name: "bad json", body: `{`},
		{name: "remote url", body: `{"url":"http://example.com:49374","password":"secret"}`},
		{name: "oversized", body: `{"url":"http://127.0.0.1:49374","password":"` + strings.Repeat("x", maxServiceFileBytes) + `"}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			bad := filepath.Join(t.TempDir(), "service.json")
			if err := os.WriteFile(bad, []byte(testCase.body), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			if _, err := ReadServiceFile(bad); err == nil {
				t.Fatal("ReadServiceFile succeeded, want error")
			}
		})
	}

	if _, err := ReadServiceFile(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("ReadServiceFile on missing file succeeded")
	}
}

func TestNewToleratesNonTransportDefault(t *testing.T) {
	original := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })

	client := New(t.TempDir())
	if client.Stream == nil || client.HTTP == nil {
		t.Fatal("New returned a client without an HTTP transport")
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestDefaultStateDir(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-state")
	dir, err := DefaultStateDir()
	if err != nil {
		t.Fatalf("DefaultStateDir: %v", err)
	}
	if dir != "/tmp/xdg-state/opencode" {
		t.Fatalf("dir = %q", dir)
	}

	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/tmp/home")
	dir, err = DefaultStateDir()
	if err != nil {
		t.Fatalf("DefaultStateDir with HOME: %v", err)
	}
	if dir != "/tmp/home/.local/state/opencode" {
		t.Fatalf("dir = %q", dir)
	}

	// The XDG spec requires an absolute path; a relative value must not be
	// resolved against the process working directory.
	t.Setenv("XDG_STATE_HOME", "relative/state")
	dir, err = DefaultStateDir()
	if err != nil {
		t.Fatalf("DefaultStateDir with relative XDG: %v", err)
	}
	if dir != "/tmp/home/.local/state/opencode" {
		t.Fatalf("relative XDG dir = %q, want HOME fallback", dir)
	}
}

func TestLoopbackRedirect(t *testing.T) {
	loopback, err := url.Parse("http://127.0.0.1:49374/api/session")
	if err != nil {
		t.Fatalf("parse loopback url: %v", err)
	}
	if err := loopbackRedirect(&http.Request{URL: loopback}, nil); err != nil {
		t.Fatalf("loopback redirect rejected: %v", err)
	}

	remote, _ := url.Parse("https://example.com/api/session")
	if err := loopbackRedirect(&http.Request{URL: remote}, nil); err == nil {
		t.Fatal("non-loopback redirect accepted")
	}

	file, _ := url.Parse("file:///tmp/service.json")
	if err := loopbackRedirect(&http.Request{URL: file}, nil); err == nil {
		t.Fatal("non-http redirect accepted")
	}

	via := make([]*http.Request, 5)
	if err := loopbackRedirect(&http.Request{URL: loopback}, via); err == nil {
		t.Fatal("redirect chain was not bounded")
	}
}

func testClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	base, err := ValidateServiceURL(server.URL)
	if err != nil {
		t.Fatalf("ValidateServiceURL(%q): %v", server.URL, err)
	}
	return &Client{
		Directory: "/workspaces/project",
		Service: func() (Service, error) {
			return Service{URL: base, Password: "secret"}, nil
		},
		HTTP:   server.Client(),
		Stream: server.Client(),
	}
}

func TestRootSessions(t *testing.T) {
	var gotDirectory, gotParent, gotOrder, gotLimit string
	var gotUser, gotPassword string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/session" {
			http.NotFound(w, r)
			return
		}
		if name, password, ok := r.BasicAuth(); ok {
			gotUser, gotPassword = name, password
		}
		query := r.URL.Query()
		gotDirectory = query.Get("directory")
		gotParent = query.Get("parentID")
		gotOrder = query.Get("order")
		gotLimit = query.Get("limit")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[
			{"id":"ses_root","parentID":null,"title":"Root"},
			{"id":"ses_child","parentID":"ses_root","title":"Child"},
			{"id":"","parentID":null,"title":"Empty"}
		],"cursor":{}}`))
	}))
	defer server.Close()

	client := testClient(t, server)
	sessions, err := client.RootSessions(context.Background())
	if err != nil {
		t.Fatalf("RootSessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != "ses_root" {
		t.Fatalf("sessions = %+v, want only ses_root", sessions)
	}
	if gotUser != ServiceUsername || gotPassword != "secret" {
		t.Errorf("basic auth = %q/%q", gotUser, gotPassword)
	}
	if gotDirectory != "/workspaces/project" || gotParent != "null" || gotOrder != "desc" || gotLimit != "50" {
		t.Errorf("query = directory=%q parentID=%q order=%q limit=%q", gotDirectory, gotParent, gotOrder, gotLimit)
	}
}

func TestRootSessionsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	client := testClient(t, server)
	if _, err := client.RootSessions(context.Background()); err == nil {
		t.Fatal("RootSessions succeeded, want status error")
	}
}

func TestSkills(t *testing.T) {
	var gotPath, gotLocation string
	var gotUser, gotPassword string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotLocation = r.URL.Query().Get("location[directory]")
		if name, password, ok := r.BasicAuth(); ok {
			gotUser, gotPassword = name, password
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[
			{"id":"design-change","name":"Design Change","content":"ignored"},
			{"id":"review-council","name":"Review Council"},
			{"id":42,"name":"Non-string ID"},
			{"name":"Missing ID"},
			{"id":""},
			"not-an-object"
		]}`))
	}))
	defer server.Close()

	client := testClient(t, server)
	skills, err := client.Skills(context.Background())
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	if len(skills) != 2 || skills[0].ID != "design-change" || skills[1].ID != "review-council" {
		t.Fatalf("skills = %+v", skills)
	}
	if gotPath != "/api/skill" {
		t.Errorf("path = %q, want /api/skill", gotPath)
	}
	if gotLocation != "/workspaces/project" {
		t.Errorf("location[directory] = %q, want the workspace", gotLocation)
	}
	if gotUser != ServiceUsername || gotPassword != "secret" {
		t.Errorf("basic auth = %q/%q", gotUser, gotPassword)
	}
}

func TestSkillsEmptyData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":null}`))
	}))
	defer server.Close()
	client := testClient(t, server)
	skills, err := client.Skills(context.Background())
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	if len(skills) != 0 {
		t.Fatalf("skills = %+v, want empty", skills)
	}
}

func TestSkillsError(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"status": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		},
		"malformed json": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[`))
		},
	}
	for name, handler := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(handler)
			defer server.Close()
			client := testClient(t, server)
			if _, err := client.Skills(context.Background()); err == nil {
				t.Fatal("Skills succeeded, want an error")
			}
		})
	}
}

func TestSkillsOversizedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":["`))
		_, _ = w.Write([]byte(strings.Repeat("x", maxJSONBody+1)))
		_, _ = w.Write([]byte(`"]}`))
	}))
	defer server.Close()
	client := testClient(t, server)
	if _, err := client.Skills(context.Background()); err == nil {
		t.Fatal("Skills accepted an oversized body")
	}
}

func TestSubscribe(t *testing.T) {
	var gotTypes []string
	var gotUser, gotPassword string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/event" {
			http.NotFound(w, r)
			return
		}
		if name, password, ok := r.BasicAuth(); ok {
			gotUser, gotPassword = name, password
		}
		gotTypes = r.URL.Query()["types"]
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		lines := []string{
			": heartbeat\n\n",
			"data: {\"id\":\"e1\",\"type\":\"server.connected\",\"data\":{\"stream\":\"x\"}}\n\n",
			"data: not-json\n\n",
			"data: {\"id\":\"e2\",\"type\":\"session.text.delta\",\"data\":{\"sessionID\":\"ses_1\",\"assistantMessageID\":\"msg_1\",\"ordinal\":0,\"delta\":\"Hel\"}}\n\n",
			"data: {\"id\":\"e3\",\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses_1\",\"assistantMessageID\":\"msg_1\",\"ordinal\":1,\"text\":\"Hello\"}}\n\n",
		}
		for _, line := range lines {
			_, _ = w.Write([]byte(line))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer server.Close()

	client := testClient(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, err := client.Subscribe(ctx, "session.text.delta", "session.text.ended")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	var received []Event
	for event := range events {
		received = append(received, event)
	}
	if len(received) != 3 {
		t.Fatalf("events = %d, want 3: %+v", len(received), received)
	}
	if received[1].Type != "session.text.delta" {
		t.Fatalf("second event = %q", received[1].Type)
	}
	var delta TextDelta
	if err := json.Unmarshal(received[1].Data, &delta); err != nil {
		t.Fatalf("decode delta: %v", err)
	}
	if delta.SessionID != "ses_1" || delta.MessageID != "msg_1" || delta.Delta != "Hel" {
		t.Errorf("delta = %+v", delta)
	}
	if gotUser != ServiceUsername || gotPassword != "secret" {
		t.Errorf("basic auth = %q/%q", gotUser, gotPassword)
	}
	if strings.Join(gotTypes, ",") != "session.text.delta,session.text.ended" {
		t.Errorf("types = %v", gotTypes)
	}
}

func TestPromptPayloadDecoding(t *testing.T) {
	var created FormCreated
	if err := json.Unmarshal([]byte(`{"form":{"id":"frm_1","sessionID":"ses_1","title":"Questions","metadata":{"kind":"question"},"fields":[{"key":"q0","title":"Which?","description":"Pick one.","type":"string","custom":true,"default":"x","options":[{"value":"A","label":"Option A","description":"First"}]}]}}`), &created); err != nil {
		t.Fatalf("decode form.created: %v", err)
	}
	if created.Form.ID != "frm_1" || created.Form.SessionID != "ses_1" || created.Form.Title != "Questions" || len(created.Form.Fields) != 1 {
		t.Fatalf("created form = %+v", created.Form)
	}
	field := created.Form.Fields[0]
	if field.Title != "Which?" || field.Description != "Pick one." || field.Type != "string" || !field.Custom {
		t.Errorf("field = %+v", field)
	}
	if len(field.Options) != 1 || field.Options[0].Label != "Option A" || field.Options[0].Description != "First" {
		t.Errorf("options = %+v", field.Options)
	}

	var settled FormSettled
	if err := json.Unmarshal([]byte(`{"id":"frm_1","sessionID":"ses_1","answer":{"q0":"secret"}}`), &settled); err != nil {
		t.Fatalf("decode form settled: %v", err)
	}
	if settled.ID != "frm_1" || settled.SessionID != "ses_1" {
		t.Errorf("settled = %+v", settled)
	}

	var asked PermissionAsked
	if err := json.Unmarshal([]byte(`{"id":"per_1","sessionID":"ses_1","action":"bash","resources":["git status"],"save":["cmd"],"message":"Allow?","metadata":{"command":"secret"},"source":{"type":"tool","id":"x","messageID":"m"}}`), &asked); err != nil {
		t.Fatalf("decode permission.asked: %v", err)
	}
	if asked.ID != "per_1" || asked.SessionID != "ses_1" || asked.Action != "bash" || asked.Message != "Allow?" {
		t.Errorf("asked = %+v", asked)
	}
	if len(asked.Resources) != 1 || asked.Resources[0] != "git status" || len(asked.Save) != 1 || asked.Save[0] != "cmd" {
		t.Errorf("permission lists = %+v / %+v", asked.Resources, asked.Save)
	}

	var replied PermissionReplied
	if err := json.Unmarshal([]byte(`{"sessionID":"ses_1","requestID":"per_1","reply":"once"}`), &replied); err != nil {
		t.Fatalf("decode permission.replied: %v", err)
	}
	if replied.SessionID != "ses_1" || replied.RequestID != "per_1" || replied.Reply != "once" {
		t.Errorf("replied = %+v", replied)
	}
}

func TestSubscribeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	client := testClient(t, server)
	if _, err := client.Subscribe(context.Background(), "session.text.delta"); err == nil {
		t.Fatal("Subscribe succeeded, want status error")
	}
}

func TestReadEventsParsesData(t *testing.T) {
	body := ": heartbeat\n\ndata: {\"type\":\"session.text.delta\",\"data\":{}}\n\n"
	events := make(chan Event, 1)
	readEvents(context.Background(), strings.NewReader(body), events)

	select {
	case event := <-events:
		if event.Type != "session.text.delta" {
			t.Fatalf("event type = %q", event.Type)
		}
	default:
		t.Fatal("readEvents produced no event")
	}
}

func TestReadEventsBoundsOversizedLine(t *testing.T) {
	// A line larger than maxEventBytes must recycle the stream instead of
	// buffering it without limit.
	body := strings.Repeat("x", maxEventBytes+1) + "\n"
	events := make(chan Event, 1)
	done := make(chan struct{})
	go func() {
		readEvents(context.Background(), strings.NewReader(body), events)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readEvents did not return on an oversized line")
	}
	select {
	case event := <-events:
		t.Fatalf("unexpected event from oversized line: %+v", event)
	default:
	}
}
