package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/terminal"
)

const (
	defaultPanePollInterval = 3 * time.Second
	scrollQueryBudget       = 2 * time.Second
	scrollBudget            = 2 * time.Second
	keyboardCancelBudget    = 1 * time.Second
	scrollEndCancelBudget   = 1 * time.Second
	closeCancelBudget       = 1 * time.Second
	startupPaneBudget       = 750 * time.Millisecond
	startupRetryInterval    = 75 * time.Millisecond
	startupCleanupBudget    = 500 * time.Millisecond
	scrollFrameBudget       = 50 * time.Millisecond
	scrollCacheAge          = 500 * time.Millisecond
	scrollGestureGap        = 400 * time.Millisecond
	scrollQueryBackoff      = 250 * time.Millisecond
	maxScrollLines          = 24
	maxPendingScrollLines   = 240
	paneModeStatusTimeout   = 100 * time.Millisecond
	watcherStopBudget       = 500 * time.Millisecond
	replacementWaitBudget   = 500 * time.Millisecond
)

var (
	errStaleConnection = errors.New("stale terminal connection")
	errCopyModeCancel  = errors.New("tmux copy mode could not be cancelled")
)

// paneStateMessage is the ready/pane control payload. Booleans are explicit so
// a query failure can send the TUI-safe true,true state.
type paneStateMessage struct {
	Type      string `json:"type"`
	Alternate bool   `json:"alternate"`
	Mouse     bool   `json:"mouse"`
}

// panePublisher is the single writer of pane messages for one socket. It
// suppresses duplicates and owns lastSent so the read-loop query, the watcher,
// and the HTTP tab refresh cannot contradict each other.
type panePublisher struct {
	mu        sync.Mutex
	writer    *wsWriter
	sent      bool
	alternate bool
	mouse     bool
}

func newPanePublisher(writer *wsWriter) *panePublisher {
	return &panePublisher{writer: writer}
}

func (p *panePublisher) seed(alternate, mouse bool) {
	p.mu.Lock()
	p.sent = true
	p.alternate = alternate
	p.mouse = mouse
	p.mu.Unlock()
}

func (p *panePublisher) publish(alternate, mouse bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sent && p.alternate == alternate && p.mouse == mouse {
		return true
	}
	if !p.writer.sendControl(paneStateMessage{
		Type:      "pane",
		Alternate: alternate,
		Mouse:     mouse,
	}) {
		return false
	}
	p.sent = true
	p.alternate = alternate
	p.mouse = mouse
	return true
}

// scrollController owns one socket's scroll cache and coordinates with the
// server-wide pane lock. Every field below (except the channels and writer) is
// guarded by Server.paneMu.
type scrollController struct {
	server     *Server
	writer     *wsWriter
	logger     *slog.Logger
	generation uint64
	publisher  *panePublisher
	term       terminal.Session

	pane             terminal.PaneState
	paneKnown        bool
	cachePaneID      string
	possibleCopyMode bool

	lastScroll           time.Time
	lastPaneQueryAttempt time.Time
	lastPaneQuerySuccess time.Time
	queryBackoffUntil    time.Time
	lastProcessedScroll  time.Time

	paneDone    chan struct{}
	watcherDone chan struct{}
	paneOnce    sync.Once
}

// registerController creates this socket's controller and captures the current
// session generation under paneMu. Tab/reset bump the generation so operations
// from a superseded socket are rejected.
func (s *Server) registerController(writer *wsWriter) *scrollController {
	s.paneMu.Lock()
	defer s.paneMu.Unlock()
	controller := newScrollController(s, writer, s.sessionGeneration)
	s.currentController = controller
	return controller
}

func newScrollController(server *Server, writer *wsWriter, generation uint64) *scrollController {
	return &scrollController{
		server:      server,
		writer:      writer,
		logger:      server.Logger,
		generation:  generation,
		publisher:   newPanePublisher(writer),
		paneDone:    make(chan struct{}),
		watcherDone: make(chan struct{}),
	}
}

func (c *scrollController) isCurrentLocked() bool {
	return c.server.hub.isCurrent(c.writer) && c.generation == c.server.sessionGeneration
}

func (c *scrollController) clearPaneLocked() {
	c.pane = terminal.PaneState{}
	c.paneKnown = false
	c.cachePaneID = ""
	c.possibleCopyMode = false
}

// startup queries and cleans pane modes before ready. A missing session/pane
// during the first 750ms is expected: pty.StartWithSize returns before the
// tmux client has created or attached the session.
func (c *scrollController) startup(ctx context.Context) bool {
	deadline := time.Now().Add(startupPaneBudget)
	var (
		fresh      terminal.PaneState
		known      bool
		cancelErr  error
		cleanupErr error
		queryErr   error
	)

	c.server.paneMu.Lock()
	if !c.isCurrentLocked() {
		c.server.paneMu.Unlock()
		return false
	}
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		queryCtx, cancel := context.WithTimeout(ctx, remaining)
		fresh, queryErr = c.server.Terminal.PaneState(queryCtx)
		cancel()
		c.lastPaneQueryAttempt = time.Now()
		if queryErr == nil && fresh.ID != "" {
			known = true
			c.pane = fresh
			c.paneKnown = true
			c.cachePaneID = fresh.ID
			c.lastPaneQuerySuccess = time.Now()
			break
		}
		if queryErr != nil && !errors.Is(queryErr, terminal.ErrSessionGone) &&
			!errors.Is(queryErr, terminal.ErrPaneGone) {
			// A real failure will not be fixed by retrying; send safe ready.
			break
		}
		wait := startupRetryInterval
		if remaining < wait {
			wait = remaining
		}
		time.Sleep(wait)
	}
	if known {
		if c.pane.InMode {
			cancelCtx, cancel := context.WithTimeout(ctx, startupCleanupBudget)
			cancelErr = c.server.Terminal.CancelCopyMode(cancelCtx, c.pane.ID)
			cancel()
			if cancelErr == nil {
				c.pane.InMode = false
			} else {
				c.possibleCopyMode = true
			}
		}
	}
	// Cleanup runs even when the first query was unknown: another window may
	// still hold a mode from a previous socket. ErrSessionGone is success in the
	// adapter, so a not-yet-created session is safe here.
	cleanupCtx, cancel := context.WithTimeout(ctx, startupCleanupBudget)
	cleanupErr = c.server.Terminal.CancelCopyModeInSession(cleanupCtx)
	cancel()
	if cleanupErr != nil {
		// The session-wide cleanup could not prove that no pane is in a mode;
		// keep the conservative flag so the first key cancels or fails closed.
		c.possibleCopyMode = true
	}
	alternate := true
	mouse := true
	if known {
		alternate = c.pane.Alternate
		mouse = c.pane.Mouse
	}
	if !known {
		c.pane = terminal.PaneState{}
		c.paneKnown = false
		c.cachePaneID = ""
	}
	c.server.paneMu.Unlock()

	if cleanupErr != nil {
		c.logger.Debug("startup pane cleanup failed", "err", cleanupErr)
	}
	if cancelErr != nil {
		c.logger.Debug("startup copy-mode cancel failed", "err", cancelErr)
	}
	if queryErr != nil && !errors.Is(queryErr, terminal.ErrSessionGone) &&
		!errors.Is(queryErr, terminal.ErrPaneGone) {
		c.logger.Debug("startup pane query failed", "err", queryErr)
	}

	if !c.writer.sendControl(paneStateMessage{
		Type:      "ready",
		Alternate: alternate,
		Mouse:     mouse,
	}) {
		return false
	}
	c.publisher.seed(alternate, mouse)
	return true
}

// scroll handles one validated scroll frame. Frames closer than the server
// budget are dropped; no queue and no per-frame goroutine.
func (c *scrollController) scroll(ctx context.Context, lines int) {
	if lines == 0 {
		return
	}
	if lines > maxScrollLines {
		lines = maxScrollLines
	} else if lines < -maxScrollLines {
		lines = -maxScrollLines
	}
	epoch := c.server.paneEpoch.Load()
	c.server.paneMu.Lock()
	defer c.server.paneMu.Unlock()
	if !c.isCurrentLocked() || epoch != c.server.paneEpoch.Load() {
		return
	}
	now := time.Now()
	if !c.lastProcessedScroll.IsZero() && now.Sub(c.lastProcessedScroll) < scrollFrameBudget {
		return
	}
	c.lastProcessedScroll = now

	gestureRestart := c.lastScroll.IsZero() || now.Sub(c.lastScroll) > scrollGestureGap
	cacheStale := !c.paneKnown || c.lastPaneQuerySuccess.IsZero() ||
		now.Sub(c.lastPaneQuerySuccess) > scrollCacheAge
	c.lastScroll = now

	if gestureRestart || cacheStale {
		if !c.queryBackoffUntil.IsZero() && now.Before(c.queryBackoffUntil) {
			return
		}
		queryCtx, cancel := context.WithTimeout(ctx, scrollQueryBudget)
		fresh, err := c.server.Terminal.PaneState(queryCtx)
		cancel()
		c.lastPaneQueryAttempt = time.Now()
		switch {
		case errors.Is(err, terminal.ErrPaneGone), errors.Is(err, terminal.ErrSessionGone):
			c.clearPaneLocked()
			c.queryBackoffUntil = now.Add(scrollQueryBackoff)
			return
		case err != nil || fresh.ID == "":
			c.paneKnown = false
			c.pane = terminal.PaneState{}
			c.cachePaneID = ""
			c.queryBackoffUntil = now.Add(scrollQueryBackoff)
			c.logger.Debug("scroll pane query failed", "err", err)
			return
		}
		c.pane = fresh
		c.paneKnown = true
		c.cachePaneID = fresh.ID
		c.lastPaneQuerySuccess = time.Now()
		c.queryBackoffUntil = time.Time{}
		if !c.publisher.publish(fresh.Alternate, fresh.Mouse) {
			return
		}
	}
	if c.pane.Alternate || c.pane.Mouse {
		return
	}

	scrollCtx, cancel := context.WithTimeout(ctx, scrollBudget)
	err := c.server.Terminal.Scroll(scrollCtx, c.pane, lines)
	cancel()
	switch {
	case errors.Is(err, terminal.ErrPaneGone), errors.Is(err, terminal.ErrSessionGone):
		c.clearPaneLocked()
	case err != nil:
		c.possibleCopyMode = true
		c.logger.Debug("scroll failed", "err", err)
	default:
		// Any real scroll attempt may have created or partially moved copy
		// mode. A successful cancel or a gone pane clears this.
		c.possibleCopyMode = true
	}
}

// scrollEnd attempts the redundant explicit cancel. A real cancel failure is
// reported through the status channel and keeps the conservative flag.
func (c *scrollController) scrollEnd(ctx context.Context) {
	c.server.paneMu.Lock()
	if !c.isCurrentLocked() {
		c.server.paneMu.Unlock()
		return
	}
	cancelCtx, cancel := context.WithTimeout(ctx, scrollEndCancelBudget)
	err := c.server.Terminal.CancelCopyMode(cancelCtx, c.cachePaneID)
	cancel()
	if err == nil {
		c.clearPaneLocked()
		c.lastScroll = time.Time{}
		c.lastPaneQueryAttempt = time.Time{}
		c.lastPaneQuerySuccess = time.Time{}
		c.queryBackoffUntil = time.Time{}
	} else {
		c.possibleCopyMode = true
	}
	c.server.paneMu.Unlock()
	if err != nil {
		c.logger.Debug("scroll-end cancel failed", "err", err)
		c.writer.sendControl(map[string]string{
			"type":    "error",
			"code":    "copy_mode_cancel_failed",
			"message": "tmux copy mode could not be cancelled; input is paused until reconnect",
		})
	}
}

// writeKey cancels copy mode before any binary input, under the same pane lock
// as the write. A real cancel failure fails closed: the current key is dropped
// and the caller closes the socket.
func (c *scrollController) writeKey(ctx context.Context, data []byte) error {
	c.server.paneMu.Lock()
	if !c.isCurrentLocked() {
		c.server.paneMu.Unlock()
		return errStaleConnection
	}
	if c.possibleCopyMode || c.pane.InMode {
		cancelCtx, cancel := context.WithTimeout(ctx, keyboardCancelBudget)
		err := c.server.Terminal.CancelCopyMode(cancelCtx, c.cachePaneID)
		cancel()
		if err != nil {
			c.possibleCopyMode = true
			c.server.paneMu.Unlock()
			return fmt.Errorf("%w: %v", errCopyModeCancel, err)
		}
		c.possibleCopyMode = false
		c.pane.InMode = false
		c.cachePaneID = ""
	}
	if c.term == nil {
		c.server.paneMu.Unlock()
		return errors.New("terminal session is not ready")
	}
	if err := c.term.SetWriteDeadline(time.Now().Add(terminalWriteTimeout)); err != nil {
		c.logger.Debug("terminal write deadline unsupported", "err", err)
	}
	_, err := c.term.Write(data)
	c.server.paneMu.Unlock()
	return err
}

// refreshPane publishes the current pane state without changing the read-loop
// cache. The caller must hold paneMu.
func (c *scrollController) refreshPaneLocked(ctx context.Context, epoch uint64) {
	if epoch != c.server.paneEpoch.Load() {
		return
	}
	queryCtx, cancel := context.WithTimeout(ctx, scrollQueryBudget)
	fresh, err := c.server.Terminal.PaneState(queryCtx)
	cancel()
	if err != nil || fresh.ID == "" {
		return
	}
	if epoch != c.server.paneEpoch.Load() {
		return
	}
	c.publisher.publish(fresh.Alternate, fresh.Mouse)
}

// refreshPane is the shared public entry used by the watcher and HTTP tab
// refresh. It never re-locks, because the caller owns paneMu.
func (c *scrollController) refreshPaneLockedNoLock(ctx context.Context) {
	c.refreshPaneLocked(ctx, c.server.paneEpoch.Load())
}

func (c *scrollController) watch() {
	defer close(c.watcherDone)
	interval := c.server.panePollInterval
	if interval <= 0 {
		interval = defaultPanePollInterval
	}
	c.server.paneMu.Lock()
	known := c.paneKnown
	current := c.isCurrentLocked()
	c.server.paneMu.Unlock()
	if !known && current {
		ctx, cancel := context.WithTimeout(context.Background(), scrollQueryBudget)
		c.server.paneMu.Lock()
		if c.isCurrentLocked() {
			c.refreshPaneLockedNoLock(ctx)
		}
		c.server.paneMu.Unlock()
		cancel()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.writer.finished():
			return
		case <-c.paneDone:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), scrollQueryBudget)
			c.server.paneMu.Lock()
			if c.isCurrentLocked() {
				c.refreshPaneLockedNoLock(ctx)
			}
			c.server.paneMu.Unlock()
			cancel()
		}
	}
}

func (c *scrollController) startWatcher() {
	go c.watch()
}

// close stops the watcher and performs lifecycle cleanup. Cleanup is allowed
// even when this socket is no longer current; effects are not.
func (c *scrollController) close() {
	c.paneOnce.Do(func() {
		close(c.paneDone)
	})
	select {
	case <-c.watcherDone:
	case <-time.After(watcherStopBudget):
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeCancelBudget)
	defer cancel()
	c.server.paneMu.Lock()
	if c.possibleCopyMode || c.pane.InMode {
		paneID := c.cachePaneID
		if paneID == "" {
			paneID = ""
		}
		if err := c.server.Terminal.CancelCopyMode(ctx, paneID); err != nil {
			c.logger.Debug("close copy-mode cancel failed", "err", err)
		}
	}
	if err := c.server.Terminal.CancelCopyModeInSession(ctx); err != nil {
		c.logger.Debug("close pane cleanup failed", "err", err)
	}
	c.clearPaneLocked()
	if c.server.currentController == c {
		c.server.currentController = nil
	}
	c.server.paneMu.Unlock()
	if c.term != nil {
		_ = c.term.Close()
	}
}
