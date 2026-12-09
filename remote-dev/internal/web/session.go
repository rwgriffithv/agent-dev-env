package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
)

// sessionOutcome classifies a session resolution so every route can present
// the same auth result in its own transport without re-deciding auth
// semantics. This is the single place that maps identity errors to outcomes.
type sessionOutcome int

const (
	sessionOK sessionOutcome = iota
	sessionUnauthenticated
	sessionWrongAccount
	sessionUnavailable
)

// resolveSession runs the shared Resolve call and classifies the result. The
// caller owns presentation (redirect, JSON, SSE, or WebSocket close) and any
// logging that needs the concrete error.
func (s *Server) resolveSession(w http.ResponseWriter, r *http.Request, timeout time.Duration) (*identity.Session, sessionOutcome, error) {
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	session, err := s.Sessions.Resolve(ctx, w, r, ClientIP(r))
	switch {
	case err == nil:
		return session, sessionOK, nil
	case errors.Is(err, identity.ErrUnauthenticated):
		return nil, sessionUnauthenticated, err
	case errors.Is(err, identity.ErrWrongAccount):
		return nil, sessionWrongAccount, err
	default:
		return nil, sessionUnavailable, err
	}
}

// writeHTTPSessionError writes the plain-text response used by routes that do
// not speak JSON.
func writeHTTPSessionError(w http.ResponseWriter, outcome sessionOutcome) {
	switch outcome {
	case sessionUnauthenticated:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	case sessionWrongAccount:
		http.Error(w, "forbidden", http.StatusForbidden)
	default:
		http.Error(w, "session unavailable", http.StatusServiceUnavailable)
	}
}
