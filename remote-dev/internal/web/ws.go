package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/terminal"
)

const (
	wsReadLimit    = 64 * 1024
	wsControlLimit = 4 * 1024
	wsOutputQueue  = 256
	wsWriteTimeout = 10 * time.Second
	// wsPingInterval stays well below the shortest idle timeout on the path.
	// Cloudflare WARP proxy mode closes connections after roughly 10 seconds
	// without traffic, so a 30-second ping leaves an idle terminal dead.
	wsPingInterval = 5 * time.Second
	// terminalWriteTimeout bounds one client frame written to the PTY. A shell
	// that stops reading input can otherwise pin the handler and its tmux
	// client indefinitely.
	terminalWriteTimeout = 10 * time.Second
	defaultCols          = 80
	defaultRows          = 24
	closeIdleTimeout     = websocket.StatusCode(4000)
	closeReplaced        = websocket.StatusCode(4001)
	closeBadRequest      = websocket.StatusCode(4002)
	closeExpired         = websocket.StatusCode(4003)
	closeRevoked         = websocket.StatusCode(4004)
	closeShellExited     = websocket.StatusCode(4005)
	closeCopyModeFailed  = websocket.StatusCode(4006)
)

// defaultRevalidateInterval bounds how long an auth-side revocation can go
// unnoticed on an already-open terminal. Server.revalidateInterval overrides it
// in tests.
const defaultRevalidateInterval = 5 * time.Minute

type wsMessage struct {
	typ  websocket.MessageType
	data []byte
}

// wsConn is the subset of *websocket.Conn used by wsWriter. It exists so tests
// can provide a connection whose Close never completes the handshake and prove
// that a replacement is not blocked by a dead peer.
type wsConn interface {
	Write(ctx context.Context, typ websocket.MessageType, data []byte) error
	Close(code websocket.StatusCode, reason string) error
}

// wsWriter serializes writes and bounds the output queue. When a slow client
// fills the queue, senders block and the PTY reader throttles the terminal
// instead of dropping output or growing memory. A peer that stops reading is
// still disconnected by the write timeout, and a closed writer releases every
// blocked sender.
type wsWriter struct {
	conn        wsConn
	ch          chan wsMessage
	done        chan struct{}
	handlerDone chan struct{}
	once        sync.Once
	mu          sync.Mutex
	cause       string
	code        websocket.StatusCode
	reason      string
}

func newWSWriter(conn wsConn) *wsWriter {
	return &wsWriter{
		conn:        conn,
		ch:          make(chan wsMessage, wsOutputQueue),
		done:        make(chan struct{}),
		handlerDone: make(chan struct{}),
	}
}

func (w *wsWriter) run() {
	for {
		select {
		case <-w.done:
			w.closeHandshake()
			return
		case message := <-w.ch:
			ctx, cancel := context.WithTimeout(context.Background(), wsWriteTimeout)
			err := w.conn.Write(ctx, message.typ, message.data)
			cancel()
			if err != nil {
				w.closeWith("write_error", websocket.StatusInternalError, "write failed")
				w.closeHandshake()
				return
			}
		}
	}
}

// send queues one frame. Queueing is best-effort: a close racing with the
// enqueue can still drop the frame while send returns true. Callers must stop
// when send returns false; true is not delivery confirmation.
func (w *wsWriter) send(typ websocket.MessageType, data []byte) bool {
	select {
	case <-w.done:
		return false
	default:
	}
	copied := append([]byte(nil), data...)
	// Block until the writer drains a slot. This is terminal backpressure:
	// a phone that renders slower than the TUI produces output makes the PTY
	// read wait instead of accumulating an unbounded client-side backlog.
	select {
	case w.ch <- wsMessage{typ: typ, data: copied}:
		// Best-effort narrowing: closeWith may still win after this check,
		// leaving the frame queued while the writer exits. Do not treat true
		// as delivery confirmation.
		select {
		case <-w.done:
			return false
		default:
			return true
		}
	case <-w.done:
		return false
	}
}

func (w *wsWriter) sendControl(payload any) bool {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	return w.send(websocket.MessageText, encoded)
}

// trySend queues one frame without waiting for queue capacity. It returns
// open=false when the writer is closed and queued=false, open=true when the
// queue is full. A dropped control frame is safe because the caller can retry
// on its next tick; terminal output must keep using the blocking send.
func (w *wsWriter) trySend(typ websocket.MessageType, data []byte) (queued, open bool) {
	select {
	case <-w.done:
		return false, false
	default:
	}
	copied := append([]byte(nil), data...)
	select {
	case w.ch <- wsMessage{typ: typ, data: copied}:
		select {
		case <-w.done:
			return false, false
		default:
			return true, true
		}
	default:
		return false, true
	}
}

func (w *wsWriter) trySendControl(payload any) (queued, open bool) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return false, true
	}
	return w.trySend(websocket.MessageText, encoded)
}

// closeWith records the first reason the socket ended and stops the writer.
// The close frame itself is sent by closeHandshake on the writer's own
// goroutine. The caller must not wait: the library's close handshake can take
// up to 5s to write and 5s for the peer's frame, and a phone that changed
// networks can leave a zombie socket behind. A replacement connection starts
// its terminal while the old handshake is still outstanding.
func (w *wsWriter) closeWith(cause string, code websocket.StatusCode, reason string) {
	w.once.Do(func() {
		w.mu.Lock()
		w.cause = cause
		w.code = code
		w.reason = reason
		w.mu.Unlock()
		close(w.done)
	})
}

// closeHandshake performs the one close attempt. The error is intentionally
// ignored: the peer is finished either way, this is the last use of the
// connection, and the library bounds the attempt with its own deadlines.
func (w *wsWriter) closeHandshake() {
	_, code, reason := w.closeState()
	if code < 0 {
		// -1 means the transport failed without a peer close frame. The peer
		// is gone, so there is nobody to receive a code; substitute a normal
		// one because the library cannot wire-encode the -1 sentinel.
		code = websocket.StatusNormalClosure
	}
	_ = w.conn.Close(code, reason)
}

// closeState returns the first recorded close cause, or empty values if the
// connection never closed through a known path.
func (w *wsWriter) closeState() (string, websocket.StatusCode, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cause, w.code, w.reason
}

// clientCloseCode returns the close code carried by a read error, or -1 when
// the transport failed without a close frame. The sentinel is only for
// logging; closeHandshake substitutes a wire-valid code before sending.
func clientCloseCode(err error) websocket.StatusCode {
	return websocket.CloseStatus(err)
}

func (w *wsWriter) finished() <-chan struct{} { return w.done }

// closed reports whether the writer has recorded a close. It is a non-blocking
// check for control paths that must not produce effects after an idle, revoked,
// or expired decision.
func (w *wsWriter) closed() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

// closeNow asks the transport to drop immediately. It is used only after a
// bounded wait for a replaced handler, so a zombie peer cannot pin the new
// connection. The normal close handshake still gets the first chance to send
// the replacement close code.
func (w *wsWriter) closeNow() {
	if closer, ok := w.conn.(interface{ CloseNow() error }); ok {
		_ = closer.CloseNow()
	}
}

// terminalHub enforces one active browser socket per account. A second
// connection replaces the first so a sleeping phone can reconnect. The atomic
// pointer lets pane operations check ownership without taking a second lock.
type terminalHub struct {
	current atomic.Pointer[wsWriter]
}

func (h *terminalHub) register(w *wsWriter) *wsWriter {
	return h.current.Swap(w)
}

func (h *terminalHub) unregister(w *wsWriter) {
	h.current.CompareAndSwap(w, nil)
}

func (h *terminalHub) isCurrent(w *wsWriter) bool {
	return h.current.Load() == w
}

type controlMessage struct {
	Type  string  `json:"type"`
	Cols  *uint16 `json:"cols"`
	Rows  *uint16 `json:"rows"`
	Lines *int    `json:"lines"`
}

func (s *Server) terminalWS(w http.ResponseWriter, r *http.Request) {
	if err := s.allowOrigin(r); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	session, outcome, err := s.resolveSession(w, r, 10*time.Second)
	switch outcome {
	case sessionOK:
	case sessionUnauthenticated, sessionWrongAccount:
		writeHTTPSessionError(w, outcome)
		return
	default:
		s.Logger.Error("websocket authorization failed", "err", err)
		writeHTTPSessionError(w, sessionUnavailable)
		return
	}

	query := r.URL.Query()
	cols, rows, err := parseDimensions(query.Get("cols"), query.Get("rows"))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:  []string{s.Config.Domain},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		s.Logger.Warn("websocket accept failed", "err", err, "client", ClientIP(r))
		return
	}
	conn.SetReadLimit(wsReadLimit)

	writer := newWSWriter(conn)
	go writer.run()
	// controller.close runs before this channel closes (LIFO), so a replacement
	// that waits for handlerDone knows pane/key cleanup has finished.
	defer close(writer.handlerDone)
	opened := time.Now()
	var bytesIn, bytesOut atomic.Int64
	// Register the log first so it runs after the close defer below and can
	// report the cause that the close path recorded.
	defer func() {
		cause, code, _ := writer.closeState()
		s.Logger.Info("terminal closed",
			"client", ClientIP(r),
			"cause", cause,
			"code", int(code),
			"duration_ms", time.Since(opened).Milliseconds(),
			"bytes_in", bytesIn.Load(),
			"bytes_out", bytesOut.Load(),
		)
	}()
	// The default covers a handler return without a more specific close path;
	// the read loop records the peer's own code when it can.
	defer writer.closeWith("client_close", websocket.StatusNormalClosure, "")
	if previous := s.hub.register(writer); previous != nil {
		previous.closeWith("replaced", closeReplaced, "replaced by a newer connection")
		// Give the normal close handshake a chance to deliver 4001, then force
		// a zombie transport down and wait for the old handler's cleanup.
		select {
		case <-previous.handlerDone:
		case <-time.After(replacementWaitBudget):
			previous.closeNow()
			select {
			case <-previous.handlerDone:
			case <-time.After(replacementWaitBudget):
			}
		}
	}
	defer s.hub.unregister(writer)
	controller := s.registerController(writer)
	defer controller.close()

	// Start is serialized with tab/reset/close: a reset must not kill the
	// session while the new PTY is being attached, and a tab change must not
	// race the session creation.
	s.paneMu.Lock()
	term, err := s.Terminal.Start(r.Context(), cols, rows)
	s.paneMu.Unlock()
	if err != nil {
		s.Logger.Error("terminal start failed", "err", err)
		writer.sendControl(map[string]string{"type": "error", "code": "terminal_unavailable", "message": "terminal unavailable"})
		// Give the queued control message a moment to flush before closing.
		select {
		case <-time.After(100 * time.Millisecond):
		case <-writer.finished():
		}
		writer.closeWith("start_failed", closeBadRequest, "terminal unavailable")
		return
	}
	controller.term = term

	s.Logger.Info("terminal open", "username", session.User.Username, "client", ClientIP(r))

	if !controller.startup(r.Context()) {
		return
	}
	controller.startWatcher()

	idle := s.Config.IdleTimeout
	if idle <= 0 {
		idle = 30 * time.Minute
	}
	idleTimer := time.AfterFunc(idle, func() {
		s.Logger.Info("terminal idle timeout", "client", ClientIP(r))
		writer.closeWith("idle", closeIdleTimeout, "idle timeout")
	})
	defer idleTimer.Stop()

	pingDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(wsPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-writer.finished():
				return
			case <-pingDone:
				return
			case <-ticker.C:
				if !writer.sendControl(map[string]string{"type": "ping"}) {
					return
				}
			}
		}
	}()
	defer close(pingDone)

	// Revalidate the session periodically so an auth-side revocation (logout,
	// password reset, admin revoke, deactivation) ends a live terminal instead
	// of waiting for the next HTTP request. The lookup also refreshes the
	// session's idle expiry. On 401/403, close and let the browser reconnect.
	revalidateInterval := s.revalidateInterval
	if revalidateInterval <= 0 {
		revalidateInterval = defaultRevalidateInterval
	}
	revalidateDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(revalidateInterval)
		defer ticker.Stop()
		for {
			select {
			case <-writer.finished():
				return
			case <-revalidateDone:
				return
			case <-ticker.C:
				checkCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				checkErr := s.Sessions.Revalidate(checkCtx, session, ClientIP(r))
				cancel()
				switch {
				case checkErr == nil:
				case errors.Is(checkErr, identity.ErrWrongAccount):
					s.Logger.Warn("terminal session revoked", "reason", "wrong_account", "client", ClientIP(r))
					writer.closeWith("revoked", closeRevoked, "session revoked")
					return
				case identity.IsUnauthorized(checkErr):
					s.Logger.Info("terminal session expired", "client", ClientIP(r))
					writer.closeWith("expired", closeExpired, "session expired; reconnect")
					return
				default:
					s.Logger.Warn("terminal session revalidation failed", "err", checkErr, "client", ClientIP(r))
				}
			}
		}
	}()
	defer close(revalidateDone)

	go func() {
		buffer := make([]byte, 32*1024)
		for {
			count, readErr := term.Read(buffer)
			if count > 0 {
				bytesOut.Add(int64(count))
				if !writer.send(websocket.MessageBinary, buffer[:count]) {
					return
				}
			}
			if readErr != nil {
				writer.sendControl(map[string]any{"type": "exit", "code": 0})
				// Give the queued exit message a moment to flush before the
				// close frame. The distinct code lets the browser show the
				// "shell ended" overlay without auto-reconnecting; a normal
				// 1000 close would look like a transient drop.
				select {
				case <-time.After(100 * time.Millisecond):
				case <-writer.finished():
				}
				writer.closeWith("shell_exit", closeShellExited, "shell exited")
				return
			}
		}
	}()

	for {
		messageType, data, readErr := conn.Read(r.Context())
		if readErr != nil {
			// Keep the peer's own code when it sent a close frame. A transport
			// failure has no close frame and CloseStatus returns -1; recording
			// that sentinel keeps a dead link distinguishable from a clean
			// client close in the log.
			writer.closeWith("client_close", clientCloseCode(readErr), "client closed")
			return
		}
		bytesIn.Add(int64(len(data)))
		idleTimer.Reset(idle)
		switch messageType {
		case websocket.MessageBinary:
			// The controller holds paneMu across cancel + write so a
			// replacement or tab change cannot interleave. A real copy-mode
			// cancel failure drops this key and closes the socket rather than
			// reordering it after a later key.
			if err := controller.writeKey(r.Context(), data); err != nil {
				switch {
				case errors.Is(err, errStaleConnection):
					// A replacement or reset already owns the pane. Record a
					// normal close before the PTY cleanup runs so the read
					// goroutine does not turn this into a shell-exit frame.
					writer.closeWith("stale_connection", websocket.StatusNormalClosure, "")
					return
				case errors.Is(err, errCopyModeCancel):
					writer.sendControl(map[string]string{
						"type":    "error",
						"code":    "copy_mode_cancel_failed",
						"message": "scroll copy mode could not be cancelled; the current input was dropped",
					})
					select {
					case <-time.After(paneModeStatusTimeout):
					case <-writer.finished():
					}
					writer.closeWith("copy_mode_cancel_failed", closeCopyModeFailed, "copy mode cancel failed")
					return
				default:
					writer.closeWith("terminal_write_failed", websocket.StatusInternalError, "terminal write failed")
					return
				}
			}
		case websocket.MessageText:
			if len(data) > wsControlLimit {
				writer.closeWith("protocol_error", closeBadRequest, "control message too large")
				return
			}
			var control controlMessage
			if err := json.Unmarshal(data, &control); err != nil {
				writer.sendControl(map[string]string{"type": "error", "code": "invalid_control", "message": "invalid control message"})
				continue
			}
			switch control.Type {
			case "resize":
				if control.Cols == nil || control.Rows == nil {
					writer.sendControl(map[string]string{"type": "error", "code": "invalid_resize", "message": "resize requires cols and rows"})
					continue
				}
				if err := controller.resize(*control.Cols, *control.Rows); err != nil {
					if errors.Is(err, errStaleConnection) {
						writer.closeWith("stale_connection", websocket.StatusNormalClosure, "")
						return
					}
					writer.sendControl(map[string]string{"type": "error", "code": "invalid_resize", "message": "resize out of bounds"})
				}
			case "scroll":
				if control.Lines == nil {
					writer.sendControl(map[string]string{"type": "error", "code": "invalid_control", "message": "scroll requires integer lines"})
					continue
				}
				controller.scroll(r.Context(), *control.Lines)
			case "scroll-end":
				if control.Lines != nil {
					writer.sendControl(map[string]string{"type": "error", "code": "invalid_control", "message": "scroll-end does not accept lines"})
					continue
				}
				controller.scrollEnd(r.Context())
			case "ping":
				writer.sendControl(map[string]string{"type": "pong"})
			default:
				writer.sendControl(map[string]string{"type": "error", "code": "invalid_control", "message": "unknown control type"})
			}
		default:
			writer.closeWith("protocol_error", closeBadRequest, "unsupported message type")
			return
		}
	}
}

func parseDimensions(rawCols, rawRows string) (uint16, uint16, error) {
	cols := defaultCols
	rows := defaultRows
	if rawCols != "" {
		parsed, err := strconv.Atoi(rawCols)
		if err != nil {
			return 0, 0, err
		}
		cols = parsed
	}
	if rawRows != "" {
		parsed, err := strconv.Atoi(rawRows)
		if err != nil {
			return 0, 0, err
		}
		rows = parsed
	}
	if cols < terminal.MinCols || cols > terminal.MaxCols || rows < terminal.MinRows || rows > terminal.MaxRows {
		return 0, 0, errors.New("dimensions out of bounds")
	}
	return uint16(cols), uint16(rows), nil
}
