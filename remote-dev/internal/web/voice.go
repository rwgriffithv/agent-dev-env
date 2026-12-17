package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/opencode"
)

const (
	// voiceHeartbeatInterval keeps the SSE stream active through proxies with
	// short idle timers. Cloudflare WARP proxy mode closes an idle connection
	// after roughly 10 seconds, so the old 15-second heartbeat was too slow.
	voiceHeartbeatInterval = 5 * time.Second
	voiceRefreshInterval   = 2 * time.Second
	voiceBackoffMin        = 1 * time.Second
	voiceBackoffMax        = 10 * time.Second
	voiceWriteTimeout      = 10 * time.Second
)

// VoiceSource is the read-only OpenCode event source used by the voice relay.
// The concrete implementation is *opencode.Client; tests use a fake.
type VoiceSource interface {
	RootSessions(ctx context.Context) ([]opencode.Session, error)
	Subscribe(ctx context.Context, types ...string) (<-chan opencode.Event, error)
}

// voiceFrame is the SSE payload for one assistant text event. The browser only
// needs deltas and a final flush marker; SessionID and MessageID let it keep
// messages apart, and Ordinal identifies the text part (deltas of one part
// share it). The upstream full text is deliberately not relayed: speaking it
// would replay text emitted before the user enabled voice.
type voiceFrame struct {
	Event     string `json:"event"`
	SessionID string `json:"sessionID"`
	MessageID string `json:"messageID"`
	Ordinal   int    `json:"ordinal"`
	Delta     string `json:"delta,omitempty"`
}

// voicePromptFrame is the SSE payload for one interactive OpenCode prompt
// open/close event. It carries only prompt UI text and identifiers; answers,
// permissions metadata, and user replies are deliberately omitted.
type voicePromptFrame struct {
	Action      string             `json:"action"`
	Kind        string             `json:"kind"`
	ID          string             `json:"id"`
	SessionID   string             `json:"sessionID"`
	Title       string             `json:"title,omitempty"`
	Fields      []voicePromptField `json:"fields,omitempty"`
	ActionName  string             `json:"actionName,omitempty"`
	Resources   []string           `json:"resources,omitempty"`
	AlwaysAllow bool               `json:"alwaysAllow,omitempty"`
	Message     string             `json:"message,omitempty"`
}

type voicePromptField struct {
	Key         string              `json:"key,omitempty"`
	Title       string              `json:"title,omitempty"`
	Description string              `json:"description,omitempty"`
	Type        string              `json:"type,omitempty"`
	Custom      bool                `json:"custom,omitempty"`
	Options     []voicePromptOption `json:"options,omitempty"`
}

type voicePromptOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// voiceEventTypes lists the upstream OpenCode events relayed to the browser.
// Only read-only event subscription is used.
var voiceEventTypes = []string{
	"session.text.delta",
	"session.text.ended",
	"session.viewed",
	"form.created",
	"form.replied",
	"form.cancelled",
	"permission.asked",
	"permission.replied",
}

// voiceSink serializes SSE writes and applies a per-write deadline. A peer
// that stops reading must not pin the relay and its upstream subscription
// indefinitely. Flushing goes through http.ResponseController so a wrapper
// without a Flush method still reaches the real writer, and an unsupported
// writer is reported truthfully.
type voiceSink struct {
	w  io.Writer
	rc *http.ResponseController
}

func newVoiceSink(w http.ResponseWriter) *voiceSink {
	return &voiceSink{w: w, rc: http.NewResponseController(w)}
}

func (s *voiceSink) write(payload string) bool {
	// Ignore ErrNotSupported: httptest recorders and some transports cannot
	// set a deadline. The live server can, and the heartbeat retries.
	_ = s.rc.SetWriteDeadline(time.Now().Add(voiceWriteTimeout))
	if _, err := io.WriteString(s.w, payload); err != nil {
		return false
	}
	if err := s.rc.Flush(); err != nil {
		return false
	}
	return true
}

// voiceRegistration identifies one active SSE stream. replaced records that a
// newer stream took the slot, so the old handler can tell the browser to stop
// reconnecting and taking it back.
type voiceRegistration struct {
	cancel   context.CancelFunc
	replaced atomic.Bool
}

// registerVoiceStream makes the new SSE connection the single voice stream for
// this server/account. The previous stream is marked replaced and cancelled so
// it stops relaying and releases its upstream subscription. releaseVoiceStream
// clears the slot only when this registration is still the current one.
func (s *Server) registerVoiceStream(cancel context.CancelFunc) *voiceRegistration {
	registration := &voiceRegistration{cancel: cancel}
	s.voiceMu.Lock()
	if s.voiceCurrent != nil {
		s.voiceCurrent.replaced.Store(true)
		s.voiceCurrent.cancel()
	}
	s.voiceCurrent = registration
	s.voiceMu.Unlock()
	return registration
}

// releaseVoiceStream cancels this stream and clears the slot only when it is
// still current. A replaced or shut-down stream must not clear its successor.
func (s *Server) releaseVoiceStream(registration *voiceRegistration) {
	registration.cancel()
	s.voiceMu.Lock()
	if s.voiceCurrent == registration {
		s.voiceCurrent = nil
	}
	s.voiceMu.Unlock()
}

// CloseVoiceStreams cancels the active SSE relay during shutdown so a
// long-lived response does not hold up http.Server.Shutdown for the full drain
// window.
func (s *Server) CloseVoiceStreams() {
	s.voiceMu.Lock()
	if s.voiceCurrent != nil {
		s.voiceCurrent.cancel()
		s.voiceCurrent = nil
	}
	s.voiceMu.Unlock()
}

// voiceStream relays new assistant text and structured interactive prompt
// open/close events for the workspace's root sessions to the browser as
// server-sent events. It is authenticated like every other route and is
// read-only: nothing is stored and no OpenCode state changes.
func (s *Server) voiceStream(w http.ResponseWriter, r *http.Request) {
	if s.Voice == nil {
		http.Error(w, "voice unavailable", http.StatusServiceUnavailable)
		return
	}

	// Cookie auth only. This is a same-origin GET that changes no state, so it
	// needs no Origin or CSRF check (EventSource does not send Origin for
	// same-origin GETs), but it does require a live session.
	session, outcome, err := s.resolveSession(w, r, 10*time.Second)
	switch outcome {
	case sessionOK:
	case sessionUnauthenticated, sessionWrongAccount:
		writeHTTPSessionError(w, outcome)
		return
	default:
		s.Logger.Error("voice authorization failed", "err", err, "client", ClientIP(r))
		writeHTTPSessionError(w, sessionUnavailable)
		return
	}

	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := controller.Flush(); err != nil {
		s.Logger.Warn("voice stream cannot flush", "err", err)
		return
	}

	s.Logger.Info("voice stream opened", "client", ClientIP(r))
	defer s.Logger.Info("voice stream closed", "client", ClientIP(r))

	// The SSE connection is long-lived. Recheck the live session on the same
	// interval as the terminal WebSocket so an auth-side revocation ends the
	// stream instead of letting it keep relaying assistant text. Cancelling
	// lets EventSource reconnect through Resolve, which refreshes exactly once.
	// Only one stream is kept per account; a new one replaces the previous.
	streamCtx, cancel := context.WithCancel(r.Context())
	sink := newVoiceSink(w)
	registration := s.registerVoiceStream(cancel)
	defer s.releaseVoiceStream(registration)
	go s.revalidateVoiceStream(streamCtx, cancel, session, r)

	// EventSource re-sends the last event ID after an automatic reconnect.
	// The relay emits one for each session.viewed event (and on text), so the
	// viewed root survives a transport drop instead of adopting the first
	// session that happens to speak next.
	resumedSession := ""
	if lastEventID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastEventID != "" {
		if decoded, err := url.QueryUnescape(lastEventID); err == nil {
			resumedSession = decoded
		}
	}

	s.relayVoice(streamCtx, sink, resumedSession)
	if registration.replaced.Load() {
		// Tell the old EventSource that this close is intentional. Without it,
		// EventSource reconnects automatically and replaces the new stream.
		writeVoiceReplaced(sink)
	}
}

// writeVoiceReplaced tells a superseded browser to stop reconnecting. It is
// best-effort: the peer may already be gone.
func writeVoiceReplaced(sink *voiceSink) {
	_ = sink.write("event: replaced\ndata: {}\n\n")
}

// revalidateVoiceStream closes the SSE stream when the session is revoked or
// its access token expires. Transient failures are logged and retried.
func (s *Server) revalidateVoiceStream(ctx context.Context, cancel context.CancelFunc, session *identity.Session, r *http.Request) {
	interval := s.revalidateInterval
	if interval <= 0 {
		interval = defaultRevalidateInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkCtx, checkCancel := context.WithTimeout(ctx, 10*time.Second)
			checkErr := s.Sessions.Revalidate(checkCtx, session, ClientIP(r))
			checkCancel()
			switch {
			case checkErr == nil:
			case identity.IsUnauthorized(checkErr):
				s.Logger.Info("voice session expired", "client", ClientIP(r))
				cancel()
				return
			case errors.Is(checkErr, identity.ErrWrongAccount):
				s.Logger.Warn("voice session revoked", "reason", "wrong_account", "client", ClientIP(r))
				cancel()
				return
			default:
				s.Logger.Warn("voice session revalidation failed", "err", checkErr, "client", ClientIP(r))
			}
		}
	}
}

// relayVoice keeps the browser connection open while it (re)connects to the
// local OpenCode service. Root session IDs are refreshed on every reconnect
// and, rate-limited, when text arrives for an unknown session, so a new TUI
// session starts speaking without a page reload. The viewed session is kept
// across upstream reconnects; resumedSession seeds it after a browser
// EventSource reconnect.
func (s *Server) relayVoice(ctx context.Context, sink *voiceSink, resumedSession string) {
	heartbeat := time.NewTicker(voiceHeartbeatInterval)
	defer heartbeat.Stop()

	rootIDs := map[string]struct{}{}
	currentSession := resumedSession
	var lastRefresh time.Time
	refresh := func(force bool) {
		if !force && time.Since(lastRefresh) < voiceRefreshInterval {
			return
		}
		lastRefresh = time.Now()
		refreshCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		sessions, err := s.Voice.RootSessions(refreshCtx)
		if err != nil {
			s.Logger.Debug("voice session discovery failed", "err", err)
			return
		}
		ids := make(map[string]struct{}, len(sessions))
		for _, session := range sessions {
			if session.ID != "" && session.ParentID == "" {
				ids[session.ID] = struct{}{}
			}
		}
		rootIDs = ids
	}

	backoff := voiceBackoffMin
	for {
		refresh(true)
		if currentSession != "" && len(rootIDs) > 0 {
			if _, known := rootIDs[currentSession]; !known {
				// A stale EventSource ID or a deleted root must not pin the
				// relay; fall back to the viewed/first-text path.
				currentSession = ""
			}
		}
		// Let the first text or prompt event for an unknown session trigger one
		// immediate refresh (a session may have been created after the initial
		// list), then fall back to the rate limit for later unknown events.
		lastRefresh = time.Time{}
		events, err := s.Voice.Subscribe(ctx, voiceEventTypes...)
		if err != nil {
			s.Logger.Debug("voice subscribe failed", "err", err)
			if !writeVoiceStatus(sink, "waiting") {
				return
			}
		} else {
			if !writeVoiceStatus(sink, "connected") {
				return
			}
			backoff = voiceBackoffMin
			if !s.pumpVoice(ctx, sink, events, &rootIDs, &currentSession, refresh, heartbeat.C) {
				return
			}
			if ctx.Err() != nil {
				return
			}
			if !writeVoiceStatus(sink, "waiting") {
				return
			}
		}

		if !waitForVoice(ctx, sink, backoff, heartbeat.C) {
			return
		}
		backoff *= 2
		if backoff > voiceBackoffMax {
			backoff = voiceBackoffMax
		}
	}
}

// pumpVoice forwards text and prompt events until the upstream stream closes.
// It returns false when the browser connection is gone.
func (s *Server) pumpVoice(
	ctx context.Context,
	sink *voiceSink,
	events <-chan opencode.Event,
	rootIDs *map[string]struct{},
	currentSession *string,
	refresh func(bool),
	heartbeat <-chan time.Time,
) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-heartbeat:
			if !writeVoiceHeartbeat(sink) {
				return false
			}
		case event, ok := <-events:
			if !ok {
				return true
			}
			if event.Type == "session.viewed" {
				var viewed struct {
					SessionID string `json:"sessionID"`
				}
				if err := json.Unmarshal(event.Data, &viewed); err != nil || viewed.SessionID == "" {
					continue
				}
				if _, known := (*rootIDs)[viewed.SessionID]; !known {
					// A viewed event is an explicit switch; refresh even if
					// the last discovery just ran.
					refresh(true)
					if _, known = (*rootIDs)[viewed.SessionID]; !known {
						continue
					}
				}
				*currentSession = viewed.SessionID
				// Remember the choice across EventSource reconnects. The
				// client ignores the event body, but the SSE id field is
				// replayed in Last-Event-ID.
				if !writeVoiceSession(sink, viewed.SessionID) {
					return false
				}
				continue
			}
			if prompt, ok := voicePromptFor(event); ok {
				if _, known := (*rootIDs)[prompt.SessionID]; !known {
					refresh(false)
					if _, known = (*rootIDs)[prompt.SessionID]; !known {
						continue
					}
				}
				if *currentSession == "" {
					*currentSession = prompt.SessionID
				}
				if prompt.SessionID != *currentSession {
					continue
				}
				if !writeVoicePrompt(sink, prompt) {
					return false
				}
				continue
			}
			frame, ok := voiceFrameFor(event)
			if !ok {
				continue
			}
			if _, known := (*rootIDs)[frame.SessionID]; !known {
				refresh(false)
				if _, known = (*rootIDs)[frame.SessionID]; !known {
					continue
				}
			}
			// Follow the session the TUI reports as viewed. If no viewed event
			// has been seen yet (older service or a stream that started
			// mid-session), the first root session with text becomes current.
			if *currentSession == "" {
				*currentSession = frame.SessionID
			}
			if frame.SessionID != *currentSession {
				continue
			}
			if !writeVoiceText(sink, frame) {
				return false
			}
		}
	}
}

func voiceFrameFor(event opencode.Event) (voiceFrame, bool) {
	switch event.Type {
	case "session.text.delta":
		var delta opencode.TextDelta
		if err := json.Unmarshal(event.Data, &delta); err != nil || delta.SessionID == "" {
			return voiceFrame{}, false
		}
		return voiceFrame{
			Event:     "delta",
			SessionID: delta.SessionID,
			MessageID: delta.MessageID,
			Ordinal:   delta.Ordinal,
			Delta:     delta.Delta,
		}, true
	case "session.text.ended":
		var ended opencode.TextEnded
		if err := json.Unmarshal(event.Data, &ended); err != nil || ended.SessionID == "" {
			return voiceFrame{}, false
		}
		return voiceFrame{
			Event:     "ended",
			SessionID: ended.SessionID,
			MessageID: ended.MessageID,
			Ordinal:   ended.Ordinal,
		}, true
	default:
		return voiceFrame{}, false
	}
}

func voicePromptFor(event opencode.Event) (voicePromptFrame, bool) {
	switch event.Type {
	case "form.created":
		var created opencode.FormCreated
		if err := json.Unmarshal(event.Data, &created); err != nil {
			return voicePromptFrame{}, false
		}
		form := created.Form
		if form.ID == "" || form.SessionID == "" {
			return voicePromptFrame{}, false
		}
		fields := make([]voicePromptField, 0, len(form.Fields))
		for _, field := range form.Fields {
			options := make([]voicePromptOption, 0, len(field.Options))
			for _, option := range field.Options {
				options = append(options, voicePromptOption{
					Label:       option.Label,
					Description: option.Description,
				})
			}
			fields = append(fields, voicePromptField{
				Key:         field.Key,
				Title:       field.Title,
				Description: field.Description,
				Type:        field.Type,
				Custom:      field.Custom,
				Options:     options,
			})
		}
		return voicePromptFrame{
			Action:    "open",
			Kind:      "form",
			ID:        form.ID,
			SessionID: form.SessionID,
			Title:     form.Title,
			Fields:    fields,
		}, true
	case "form.replied", "form.cancelled":
		var settled opencode.FormSettled
		if err := json.Unmarshal(event.Data, &settled); err != nil || settled.ID == "" || settled.SessionID == "" {
			return voicePromptFrame{}, false
		}
		return voicePromptFrame{
			Action:    "closed",
			Kind:      "form",
			ID:        settled.ID,
			SessionID: settled.SessionID,
		}, true
	case "permission.asked":
		var asked opencode.PermissionAsked
		if err := json.Unmarshal(event.Data, &asked); err != nil || asked.ID == "" || asked.SessionID == "" {
			return voicePromptFrame{}, false
		}
		return voicePromptFrame{
			Action:      "open",
			Kind:        "permission",
			ID:          asked.ID,
			SessionID:   asked.SessionID,
			ActionName:  asked.Action,
			Resources:   asked.Resources,
			AlwaysAllow: len(asked.Save) > 0,
			Message:     asked.Message,
		}, true
	case "permission.replied":
		var replied opencode.PermissionReplied
		if err := json.Unmarshal(event.Data, &replied); err != nil || replied.RequestID == "" || replied.SessionID == "" {
			return voicePromptFrame{}, false
		}
		return voicePromptFrame{
			Action:    "closed",
			Kind:      "permission",
			ID:        replied.RequestID,
			SessionID: replied.SessionID,
		}, true
	default:
		return voicePromptFrame{}, false
	}
}

func writeVoicePrompt(sink *voiceSink, frame voicePromptFrame) bool {
	payload, err := json.Marshal(frame)
	if err != nil {
		return false
	}
	return sink.write(fmt.Sprintf("event: prompt\ndata: %s\n\n", payload))
}

func writeVoiceStatus(sink *voiceSink, state string) bool {
	payload, err := json.Marshal(map[string]string{"state": state})
	if err != nil {
		return false
	}
	return sink.write(fmt.Sprintf("event: status\ndata: %s\n\n", payload))
}

func writeVoiceText(sink *voiceSink, frame voiceFrame) bool {
	payload, err := json.Marshal(frame)
	if err != nil {
		return false
	}
	id := voiceSSEID(frame.SessionID)
	if id == "" {
		return sink.write(fmt.Sprintf("event: text\ndata: %s\n\n", payload))
	}
	// The id keeps Last-Event-ID on the speaking session even when no
	// session.viewed event has been observed on this connection.
	return sink.write(fmt.Sprintf("id: %s\nevent: text\ndata: %s\n\n", id, payload))
}

// writeVoiceSession records an explicit viewed-session change as an SSE id so
// an automatic EventSource reconnect resumes the same root before any text.
func writeVoiceSession(sink *voiceSink, sessionID string) bool {
	id := voiceSSEID(sessionID)
	if id == "" {
		return true
	}
	payload, err := json.Marshal(map[string]string{"sessionID": sessionID})
	if err != nil {
		return false
	}
	return sink.write(fmt.Sprintf("id: %s\nevent: session\ndata: %s\n\n", id, payload))
}

// voiceSSEID escapes a session ID for the SSE id field. Query escaping keeps
// CR/LF/NUL out of the line while staying reversible for Last-Event-ID.
func voiceSSEID(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return url.QueryEscape(sessionID)
}

func writeVoiceHeartbeat(sink *voiceSink) bool {
	return sink.write(": heartbeat\n\n")
}

// waitForVoice sleeps between upstream reconnects while keeping the browser
// stream alive with heartbeat comments. It returns false when the request is
// gone.
func waitForVoice(ctx context.Context, sink *voiceSink, wait time.Duration, heartbeat <-chan time.Time) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-heartbeat:
			if !writeVoiceHeartbeat(sink) {
				return false
			}
		case <-timer.C:
			return true
		}
	}
}
