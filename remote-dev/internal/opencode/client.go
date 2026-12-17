// Package opencode is a small, read-only client for the OpenCode service that
// the terminal's TUI already runs inside this container. It discovers the
// service from OpenCode's state file, lists root sessions for the workspace,
// and subscribes to the server-sent event stream.
//
// It never starts a server, never proxies chat, and never writes OpenCode
// state. The voice relay uses it only to learn which assistant text the model
// is presenting for the current session; tool calls, reasoning, shell output,
// and subagent sessions are excluded by event type and session identity.
package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// ServiceUsername is the fixed Basic-auth username for the managed local
	// service. The password is generated per run and lives in service.json.
	ServiceUsername = "opencode"

	serviceFileName = "service.json"
	sessionPath     = "/api/session"
	eventPath       = "/api/event"
	skillPath       = "/api/skill"

	// maxJSONBody bounds the session list so a misbehaving service cannot make
	// the app allocate without limit.
	maxJSONBody = 4 << 20
	// maxServiceFileBytes bounds the user-owned service descriptor. It is a
	// small JSON object; a larger file is malformed or hostile.
	maxServiceFileBytes = 64 << 10
	// maxEventBytes bounds a single SSE line. Assistant deltas are small; this
	// is only a sanity cap before the stream is recycled.
	maxEventBytes = 1 << 20
)

// Service is the loopback endpoint and credential discovered from OpenCode's
// state file. The password is never logged or serialized by this package.
type Service struct {
	URL      *url.URL
	Password string
}

// ServiceSource returns the current service descriptor. It is called for every
// request so a restarted service (new port or password) is picked up without
// restarting the app.
type ServiceSource func() (Service, error)

// Event is one server-sent event from /api/event. Data is kept raw so the
// caller can decode only the types it subscribes to.
type Event struct {
	ID   string          `json:"id"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// TextDelta is the payload of session.text.delta. Ordinal is the text-part
// index, not a per-delta sequence: every delta for one part repeats the same
// ordinal and must be appended in arrival order.
type TextDelta struct {
	SessionID string `json:"sessionID"`
	MessageID string `json:"assistantMessageID"`
	Ordinal   int    `json:"ordinal"`
	Delta     string `json:"delta"`
}

// TextEnded is the payload of session.text.ended. Text carries the complete
// assistant message, but the relay deliberately does not forward it: the
// browser must not replay text emitted before voice was enabled.
type TextEnded struct {
	SessionID string `json:"sessionID"`
	MessageID string `json:"assistantMessageID"`
	Ordinal   int    `json:"ordinal"`
	Text      string `json:"text"`
}

// FormOption is one selectable choice in a form prompt.
type FormOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// FormField is one field in a form prompt. Only the UI text and custom flag
// are decoded; answer values and defaults stay out of the voice relay.
type FormField struct {
	Key         string       `json:"key,omitempty"`
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	Type        string       `json:"type,omitempty"`
	Custom      bool         `json:"custom,omitempty"`
	Options     []FormOption `json:"options,omitempty"`
}

// FormInfo is the prompt subset of a form.created payload. The full form
// metadata and field constraints are deliberately ignored.
type FormInfo struct {
	ID        string      `json:"id"`
	SessionID string      `json:"sessionID"`
	Title     string      `json:"title,omitempty"`
	Fields    []FormField `json:"fields,omitempty"`
}

// FormCreated is the payload of form.created.
type FormCreated struct {
	Form FormInfo `json:"form"`
}

// FormSettled is the common payload subset of form.replied and
// form.cancelled. The answer is deliberately not decoded or relayed.
type FormSettled struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionID"`
}

// PermissionAsked is the prompt subset of permission.asked. Metadata and
// source details are deliberately not decoded; no answer or token is relayed.
type PermissionAsked struct {
	ID        string   `json:"id"`
	SessionID string   `json:"sessionID"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	Save      []string `json:"save,omitempty"`
	Message   string   `json:"message,omitempty"`
}

// PermissionReplied is the payload of permission.replied. The reply is
// decoded only for completeness; the browser receives a close marker.
type PermissionReplied struct {
	SessionID string `json:"sessionID"`
	RequestID string `json:"requestID"`
	Reply     string `json:"reply,omitempty"`
}

// Session is the subset of a session list row the client needs. ParentID is
// empty for root sessions; subagent sessions are children and are excluded.
type Session struct {
	ID       string `json:"id"`
	ParentID string `json:"parentID"`
	Title    string `json:"title"`
}

// Skill is one registered skill. Only the exact ID is kept; name, content, and
// frontmatter are deliberately ignored.
type Skill struct {
	ID string `json:"id"`
}

// Client talks to the current OpenCode service. Directory scopes session
// discovery to the workspace the terminal owns.
type Client struct {
	Directory string
	Service   ServiceSource
	HTTP      *http.Client
	Stream    *http.Client
}

// New returns a client that discovers the service under the standard OpenCode
// state directory on every call.
func New(directory string) *Client {
	streamTransport := http.DefaultTransport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		cloned := base.Clone()
		cloned.ResponseHeaderTimeout = 10 * time.Second
		streamTransport = cloned
	}
	return &Client{
		Directory: directory,
		Service: func() (Service, error) {
			stateDir, err := DefaultStateDir()
			if err != nil {
				return Service{}, err
			}
			return LocateService(stateDir)
		},
		HTTP:   &http.Client{Timeout: 10 * time.Second, CheckRedirect: loopbackRedirect},
		Stream: &http.Client{Transport: streamTransport, CheckRedirect: loopbackRedirect},
	}
}

// DefaultStateDir returns the OpenCode state directory: $XDG_STATE_HOME/opencode
// when that variable is an absolute path, otherwise
// $HOME/.local/state/opencode. The XDG spec says a relative value is invalid;
// ignore it rather than resolving against the process working directory.
func DefaultStateDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "opencode"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "opencode"), nil
}

// LocateService reads service.json from stateDir.
func LocateService(stateDir string) (Service, error) {
	return ReadServiceFile(filepath.Join(stateDir, serviceFileName))
}

// ReadServiceFile parses and validates one service.json file. The file is
// user-owned internal state: it is treated as unstable, and a missing or
// malformed file degrades to "no TTS" rather than an error dialog.
func ReadServiceFile(path string) (Service, error) {
	file, err := os.Open(path)
	if err != nil {
		return Service{}, fmt.Errorf("read opencode service file: %w", err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxServiceFileBytes+1))
	if err != nil {
		return Service{}, fmt.Errorf("read opencode service file: %w", err)
	}
	if len(data) > maxServiceFileBytes {
		return Service{}, fmt.Errorf("opencode service file is larger than %d bytes", maxServiceFileBytes)
	}
	var raw struct {
		URL      string `json:"url"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Service{}, fmt.Errorf("parse opencode service file: %w", err)
	}
	if strings.TrimSpace(raw.Password) == "" {
		return Service{}, fmt.Errorf("opencode service file has no password")
	}
	base, err := ValidateServiceURL(raw.URL)
	if err != nil {
		return Service{}, err
	}
	return Service{URL: base, Password: raw.Password}, nil
}

// ValidateServiceURL accepts only a loopback HTTP(S) origin. Anyone who can
// write service.json can already run code as this user, but the app still
// refuses to send the password anywhere but loopback.
func ValidateServiceURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("opencode service url is not a url: %w", err)
	}
	switch parsed.Scheme {
	case "http", "https":
	default:
		return nil, fmt.Errorf("opencode service url must be http or https")
	}
	if parsed.Host == "" {
		return nil, fmt.Errorf("opencode service url has no host")
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("opencode service url must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("opencode service url must be a bare origin")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return nil, fmt.Errorf("opencode service url must be a bare origin")
	}
	if !isLoopbackHost(parsed.Hostname()) {
		return nil, fmt.Errorf("opencode service url must be loopback")
	}
	parsed.Path = ""
	return parsed, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackRedirect keeps a redirect from carrying the client away from the
// local service. Go already drops Authorization on cross-host redirects, so
// this is about keeping the loopback contract explicit, not about secrecy.
func loopbackRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("opencode service redirected too many times")
	}
	if request.URL.Scheme != "http" && request.URL.Scheme != "https" {
		return fmt.Errorf("opencode service redirect must stay http or https")
	}
	if !isLoopbackHost(request.URL.Hostname()) {
		return fmt.Errorf("opencode service redirect left loopback")
	}
	return nil
}

// RootSessions lists root sessions for the configured workspace, newest first.
// Child sessions (subagents) are filtered defensively even though the query
// already asks the service for roots only.
func (c *Client) RootSessions(ctx context.Context) ([]Session, error) {
	service, err := c.Service()
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("directory", c.Directory)
	query.Set("parentID", "null")
	query.Set("order", "desc")
	query.Set("limit", "50")
	endpoint := service.URL.ResolveReference(&url.URL{Path: sessionPath, RawQuery: query.Encode()})

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build opencode session request: %w", err)
	}
	request.SetBasicAuth(ServiceUsername, service.Password)
	request.Header.Set("Accept", "application/json")

	response, err := c.httpClient().Do(request)
	if err != nil {
		return nil, fmt.Errorf("list opencode sessions: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list opencode sessions: status %d", response.StatusCode)
	}
	var payload struct {
		Data []Session `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxJSONBody)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode opencode sessions: %w", err)
	}
	roots := make([]Session, 0, len(payload.Data))
	for _, session := range payload.Data {
		if session.ID == "" || session.ParentID != "" {
			continue
		}
		roots = append(roots, session)
	}
	return roots, nil
}

// Skills lists the registered skills for the configured workspace. The
// location is a deep-object query: /api/skill ignores a top-level directory
// parameter. IDs are decoded leniently so one malformed entry does not discard
// the catalog.
func (c *Client) Skills(ctx context.Context) ([]Skill, error) {
	service, err := c.Service()
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("location[directory]", c.Directory)
	endpoint := service.URL.ResolveReference(&url.URL{Path: skillPath, RawQuery: query.Encode()})

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build opencode skill request: %w", err)
	}
	request.SetBasicAuth(ServiceUsername, service.Password)
	request.Header.Set("Accept", "application/json")

	response, err := c.httpClient().Do(request)
	if err != nil {
		return nil, fmt.Errorf("list opencode skills: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list opencode skills: status %d", response.StatusCode)
	}
	var payload struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxJSONBody)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode opencode skills: %w", err)
	}
	skills := make([]Skill, 0, len(payload.Data))
	for _, entry := range payload.Data {
		var raw struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(entry, &raw); err != nil {
			continue
		}
		var id string
		if err := json.Unmarshal(raw.ID, &id); err != nil || id == "" {
			continue
		}
		skills = append(skills, Skill{ID: id})
	}
	return skills, nil
}

// Subscribe opens the server-wide event stream filtered to the given types and
// returns a channel of decoded events. The request is made synchronously so
// discovery and authentication errors surface immediately. Once connected the
// channel closes when the stream ends; the caller reconnects while the browser
// stays connected.
func (c *Client) Subscribe(ctx context.Context, types ...string) (<-chan Event, error) {
	service, err := c.Service()
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	for _, eventType := range types {
		query.Add("types", eventType)
	}
	endpoint := service.URL.ResolveReference(&url.URL{Path: eventPath, RawQuery: query.Encode()})

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build opencode event request: %w", err)
	}
	request.SetBasicAuth(ServiceUsername, service.Password)
	request.Header.Set("Accept", "text/event-stream")

	response, err := c.streamClient().Do(request)
	if err != nil {
		return nil, fmt.Errorf("subscribe opencode events: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, fmt.Errorf("subscribe opencode events: status %d", response.StatusCode)
	}

	events := make(chan Event, 128)
	go func() {
		defer close(events)
		defer func() { _ = response.Body.Close() }()
		readEvents(ctx, response.Body, events)
	}()
	return events, nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) streamClient() *http.Client {
	if c.Stream != nil {
		return c.Stream
	}
	return http.DefaultClient
}

// readEvents decodes SSE data lines until the body ends or ctx is canceled.
// Comments (heartbeats) are ignored, and a malformed event is skipped instead
// of tearing down the stream.
func readEvents(ctx context.Context, body io.Reader, events chan<- Event) {
	scanner := bufio.NewScanner(body)
	// Scanner.Buffer bounds one line. A line longer than maxEventBytes is not a
	// valid event we can use, so the stream is recycled instead of growing the
	// buffer without limit.
	scanner.Buffer(make([]byte, 0, 64*1024), maxEventBytes)
	var data bytes.Buffer
	for scanner.Scan() {
		trimmed := strings.TrimRight(scanner.Text(), "\r")
		switch {
		case trimmed == "":
			if data.Len() > 0 {
				var event Event
				if json.Unmarshal(data.Bytes(), &event) == nil && event.Type != "" {
					select {
					case events <- event:
					case <-ctx.Done():
						return
					}
				}
				data.Reset()
			}
		case strings.HasPrefix(trimmed, ":"):
			// Heartbeat comment.
		case strings.HasPrefix(trimmed, "data:"):
			value := strings.TrimPrefix(trimmed, "data:")
			value = strings.TrimPrefix(value, " ")
			extra := 0
			if data.Len() > 0 {
				extra = 1 // newline joining multi-line data
			}
			if data.Len()+len(value)+extra > maxEventBytes {
				data.Reset()
				continue
			}
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(value)
		}
		select {
		case <-ctx.Done():
			return
		default:
		}
	}
	// scanner.Err() is either an I/O error or bufio.ErrTooLong. Both mean the
	// stream is unusable; returning lets the caller reconnect.
}
