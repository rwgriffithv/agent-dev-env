package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/opencode"
)

const (
	voiceHeartbeatInterval = 15 * time.Second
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

// voiceSink serializes SSE writes and applies a per-write deadline. A peer
// that stops reading must not pin the relay and its upstream subscription
// indefinitely.
type voiceSink struct {
	w       io.Writer
	flusher http.Flusher
	rc      *http.ResponseController
}

func newVoiceSink(w http.ResponseWriter, flusher http.Flusher) *voiceSink {
	return &voiceSink{w: w, flusher: flusher, rc: http.NewResponseController(w)}
}

func (s *voiceSink) write(payload string) bool {
	// Ignore ErrNotSupported: httptest recorders and some transports cannot
	// set a deadline. The live server can, and the heartbeat retries.
	_ = s.rc.SetWriteDeadline(time.Now().Add(voiceWriteTimeout))
	if _, err := io.WriteString(s.w, payload); err != nil {
		return false
	}
	s.flusher.Flush()
	return true
}

// voiceStream relays new assistant text for the workspace's root sessions to
// the browser as server-sent events. It is authenticated like every other
// route and is read-only: nothing is stored and no OpenCode state changes.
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

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	s.Logger.Info("voice stream opened", "client", ClientIP(r))
	defer s.Logger.Info("voice stream closed", "client", ClientIP(r))

	// The SSE connection is long-lived. Recheck the live session on the same
	// interval as the terminal WebSocket so an auth-side revocation ends the
	// stream instead of letting it keep relaying assistant text. Cancelling
	// lets EventSource reconnect through Resolve, which refreshes exactly once.
	streamCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go s.revalidateVoiceStream(streamCtx, cancel, session, r)

	s.relayVoice(streamCtx, newVoiceSink(w, flusher))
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
// session starts speaking without a page reload.
func (s *Server) relayVoice(ctx context.Context, sink *voiceSink) {
	heartbeat := time.NewTicker(voiceHeartbeatInterval)
	defer heartbeat.Stop()

	rootIDs := map[string]struct{}{}
	currentSession := ""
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
		// Let the first text event for an unknown session trigger one immediate
		// refresh (a session may have been created after the initial list),
		// then fall back to the rate limit for later unknown events. A new
		// upstream stream also forgets the previous current session; a viewed
		// event or the first root text re-establishes it.
		lastRefresh = time.Time{}
		currentSession = ""
		events, err := s.Voice.Subscribe(ctx, "session.text.delta", "session.text.ended", "session.viewed")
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

// pumpVoice forwards text events until the upstream stream closes. It returns
// false when the browser connection is gone.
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
	return sink.write(fmt.Sprintf("event: text\ndata: %s\n\n", payload))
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
