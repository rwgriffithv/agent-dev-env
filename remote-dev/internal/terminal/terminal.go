// Package terminal owns the local PTY and the fixed tmux session. The browser
// can never supply a command, argv, path, user, or container name.
package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/creack/pty"
)

// Window is one tmux window in the fixed session. ID is the stable tmux window
// ID (@N); Index is the tmux window index shown to the user.
type Window struct {
	ID     string
	Index  int
	Name   string
	Active bool
}

var (
	// ErrInvalidWindow means the client supplied a malformed tmux window ID.
	ErrInvalidWindow = errors.New("invalid tmux window id")
	// ErrWindowNotFound means the tmux window no longer exists.
	ErrWindowNotFound = errors.New("tmux window not found")
	// ErrInvalidPane means the server generated a malformed tmux pane ID.
	ErrInvalidPane = errors.New("invalid tmux pane id")
	// ErrNotInMode means tmux reported that the pane is not in a mode.
	ErrNotInMode = errors.New("tmux pane is not in a mode")
	// ErrPaneGone means the pane no longer exists. Callers treat this as a
	// benign cleanup result, never as a copy-mode failure.
	ErrPaneGone = errors.New("tmux pane no longer exists")
	// ErrSessionGone means the fixed session or its tmux server is gone.
	ErrSessionGone = errors.New("tmux session no longer exists")
)

// PaneState is the tmux pane the PTY currently displays. ID is a
// server-generated %N pane ID; the browser never supplies it. Command is the
// pane's foreground command name, used only to recognize the OpenCode TUI.
type PaneState struct {
	ID        string
	Alternate bool
	Mouse     bool
	InMode    bool
	Command   string
}

const (
	paneQueryTimeout   = 2 * time.Second
	scrollTimeout      = 2 * time.Second
	paneActionTimeout  = 2 * time.Second
	sessionPrepTimeout = 10 * time.Second
	// maxScrollLines matches the web layer's protocol clamp; the adapter
	// validates the same contract at its own boundary.
	maxScrollLines = 24
)

const (
	MinCols = 1
	MaxCols = 1000
	MinRows = 1
	MaxRows = 1000
)

// ValidateSize bounds a resize request.
func ValidateSize(cols, rows uint16) error {
	if cols < MinCols || cols > MaxCols || rows < MinRows || rows > MaxRows {
		return fmt.Errorf("terminal size out of bounds")
	}
	return nil
}

// Session is a live PTY attached to a tmux client. The interface keeps the
// web layer testable with a fake.
type Session interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	// SetWriteDeadline bounds one Write. A shell that stops reading input can
	// otherwise block the caller forever; the web layer sets a deadline before
	// each client frame and closes the socket when it expires.
	SetWriteDeadline(t time.Time) error
	Resize(cols, rows uint16) error
	Close() error
}

type ptySession struct {
	file *os.File
	cmd  *exec.Cmd
}

func (s *ptySession) Read(p []byte) (int, error) { return s.file.Read(p) }

func (s *ptySession) Write(p []byte) (int, error) { return s.file.Write(p) }

// SetWriteDeadline applies a deadline to the PTY master. The pty is pollable,
// so a write to a full line-discipline buffer returns os.ErrDeadlineExceeded
// instead of hanging the WebSocket handler.
func (s *ptySession) SetWriteDeadline(t time.Time) error {
	return s.file.SetWriteDeadline(t)
}

// Resize updates the PTY window size, which tmux forwards to the session.
func (s *ptySession) Resize(cols, rows uint16) error {
	if err := ValidateSize(cols, rows); err != nil {
		return err
	}
	return pty.Setsize(s.file, &pty.Winsize{Cols: cols, Rows: rows})
}

// Close closes the PTY master. The tmux client exits; the tmux server and its
// sessions continue so a reconnect reattaches.
func (s *ptySession) Close() error {
	return s.file.Close()
}

// Backend spawns local tmux clients.
type Backend struct {
	Workdir     string
	TmuxSession string
	LookPath    func(string) (string, error)
}

// NewBackend returns a backend bound to one workspace and session name.
func NewBackend(workdir, tmuxSession string) *Backend {
	return &Backend{
		Workdir:     workdir,
		TmuxSession: tmuxSession,
		LookPath:    exec.LookPath,
	}
}

// Check validates the runtime dependencies without contacting auth. It is used
// by /healthz and the healthcheck subcommand.
func (b *Backend) Check() error {
	if _, err := b.LookPath("tmux"); err != nil {
		return fmt.Errorf("tmux is not installed in this image; rebuild the base agent-dev-env image")
	}
	info, err := os.Stat(b.Workdir)
	if err != nil {
		return fmt.Errorf("workspace %s is not available: %w", b.Workdir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("workspace %s is not a directory", b.Workdir)
	}
	return nil
}

func (b *Backend) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "tmux", args...)
	cmd.Dir = b.Workdir
	cmd.Env = tmuxEnv()
	return cmd
}

// tmuxEnv pins the tmux environment to UTF-8. LC_ALL is deliberately not set
// here: the tmux server and every pane inherit this environment, so forcing C
// would break UTF-8 in the interactive shell. Inherited locale overrides,
// language priority, and client socket variables are stripped so the service
// talks to the default server and English diagnostics stay deterministic.
func tmuxEnv() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "LC_") ||
			strings.HasPrefix(entry, "TMUX=") || strings.HasPrefix(entry, "TMUX_PANE=") ||
			strings.HasPrefix(entry, "LANGUAGE=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "TERM=xterm-256color", "LANG=C.UTF-8")
}

// diagnosticCommand runs a tmux query or control command with English
// diagnostics in a UTF-8 locale. LC_ALL must not be C: outside a tmux client
// session, tmux sanitizes format output under the C locale, replacing tab
// separators and non-ASCII window names with underscores. C.UTF-8 keeps the
// diagnostics deterministic without corrupting list-windows output.
func (b *Backend) diagnosticCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := b.command(ctx, args...)
	cmd.Env = append(cmd.Env, "LC_ALL=C.UTF-8")
	return cmd
}

// sessionExists reports whether the fixed session is running. A missing tmux
// server is treated like a missing session; callers that create a session will
// surface a real error if the failure has another cause.
func (b *Backend) sessionExists(ctx context.Context) bool {
	return b.command(ctx, "has-session", "-t", "="+b.TmuxSession).Run() == nil
}

// createSession starts the fixed session with one login-shell window. The
// explicit -c keeps the shell in the workspace even when an existing tmux
// server was started from another directory.
func (b *Backend) createSession(ctx context.Context) error {
	create := b.command(ctx, "new-session", "-d", "-s", b.TmuxSession, "-c", b.Workdir, "--", "bash", "-l")
	var stderr bytes.Buffer
	create.Stderr = &stderr
	if err := create.Run(); err != nil {
		return fmt.Errorf("create tmux session: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Start creates or attaches the fixed tmux shell session and returns a PTY.
// It prepares the session (including tmux passthrough) before attaching so
// existing sessions and reconnects get the current terminal policy.
func (b *Backend) Start(ctx context.Context, cols, rows uint16) (Session, error) {
	if err := ValidateSize(cols, rows); err != nil {
		return nil, err
	}
	if err := b.Check(); err != nil {
		return nil, err
	}
	operationCtx, cancel := context.WithTimeout(ctx, sessionPrepTimeout)
	defer cancel()
	if _, err := b.prepareSession(operationCtx); err != nil {
		return nil, err
	}
	return b.start(ctx, b.attachArgs(), cols, rows)
}

// attachArgs attaches the PTY to the fixed session after prepareSession has
// created it if needed and applied the session options.
func (b *Backend) attachArgs() []string {
	return []string{"attach-session", "-t", "=" + b.TmuxSession}
}

// prepareSession ensures the fixed session exists, configures the tmux options
// remote-dev owns, and reports whether this call created the session. The
// workspace -c applies when the session is created; attaching to an existing
// session keeps its cwd.
func (b *Backend) prepareSession(ctx context.Context) (bool, error) {
	created := false
	if !b.sessionExists(ctx) {
		if err := b.createSession(ctx); err != nil {
			return false, err
		}
		created = true
	}
	if err := b.setAllowPassthrough(ctx); err != nil {
		return created, err
	}
	return created, nil
}

// setAllowPassthrough enables tmux DCS passthrough for visible panes. The
// global window option applies to existing and future windows in the session.
// A tmux server must already exist; prepareSession ensures the session first.
func (b *Backend) setAllowPassthrough(ctx context.Context) error {
	cmd := b.diagnosticCommand(ctx, "set-option", "-gw", "allow-passthrough", "on")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("enable tmux passthrough: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (b *Backend) start(ctx context.Context, args []string, cols, rows uint16) (Session, error) {
	cmd := b.command(ctx, args...)
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, fmt.Errorf("start terminal: %w", err)
	}
	session := &ptySession{file: file, cmd: cmd}
	// Reap the tmux client when it exits; the tmux server owns the shell.
	go func() { _ = cmd.Wait() }()
	return session, nil
}

// ListWindows returns the tmux windows in the fixed session, sorted by index.
// It is read-only: a missing session or tmux server is reported as an empty
// list, and opening the list never creates a session.
func (b *Backend) ListWindows(ctx context.Context) ([]Window, error) {
	if err := b.Check(); err != nil {
		return nil, err
	}
	operationCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list := b.diagnosticCommand(operationCtx, "list-windows", "-t", "="+b.TmuxSession, "-F",
		"#{window_id}\t#{window_index}\t#{window_active}\t#{window_name}")
	var stderr bytes.Buffer
	list.Stderr = &stderr
	output, err := list.Output()
	if err != nil {
		if missingSessionError(stderr.String()) {
			return []Window{}, nil
		}
		return nil, fmt.Errorf("list tmux windows: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	windows := make([]Window, 0)
	for _, line := range strings.Split(string(output), "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\t", 4)
		if len(fields) != 4 || !validWindowID(fields[0]) {
			continue
		}
		index, parseErr := strconv.Atoi(fields[1])
		if parseErr != nil || index < 0 {
			continue
		}
		windows = append(windows, Window{
			ID:     fields[0],
			Index:  index,
			Name:   fields[3],
			Active: strings.TrimSpace(fields[2]) == "1",
		})
	}
	sort.Slice(windows, func(i, j int) bool {
		return windows[i].Index < windows[j].Index
	})
	return windows, nil
}

// PaneState returns the active pane in the session's current window. A
// missing session or server is reported as ErrSessionGone, never as a
// zero-value shell pane. The query uses list-panes because display-message
// exits successfully with empty fields for a missing session.
func (b *Backend) PaneState(ctx context.Context) (PaneState, error) {
	operationCtx, cancel := context.WithTimeout(ctx, paneQueryTimeout)
	defer cancel()
	list := b.diagnosticCommand(operationCtx, "list-panes", "-t", "="+b.TmuxSession+":", "-F",
		"#{pane_id}\t#{pane_active}\t#{alternate_on}\t#{mouse_any_flag}\t#{pane_in_mode}\t#{pane_current_command}")
	var stderr bytes.Buffer
	list.Stderr = &stderr
	output, err := list.Output()
	if err != nil {
		if operationCtx.Err() != nil {
			return PaneState{}, operationCtx.Err()
		}
		if missingSessionError(stderr.String()) {
			return PaneState{}, ErrSessionGone
		}
		if missingPaneError(stderr.String()) {
			return PaneState{}, ErrPaneGone
		}
		return PaneState{}, fmt.Errorf("query tmux pane: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parsePaneState(string(output))
}

// parsePaneState selects exactly one active pane from list-panes output. A
// malformed line or zero/multiple active panes is an error, not a shell pane.
func parsePaneState(output string) (PaneState, error) {
	trimmed := strings.TrimSuffix(output, "\n")
	if trimmed == "" {
		return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
	}
	var active *PaneState
	for _, line := range strings.Split(trimmed, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 6 || !validPaneID(fields[0]) {
			return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
		}
		activeValue, err := parsePaneFlag(fields[1])
		if err != nil {
			return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
		}
		alternate, err := parsePaneFlag(fields[2])
		if err != nil {
			return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
		}
		mouse, err := parsePaneFlag(fields[3])
		if err != nil {
			return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
		}
		inMode, err := parsePaneFlag(fields[4])
		if err != nil {
			return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
		}
		if !activeValue {
			continue
		}
		if active != nil {
			return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
		}
		active = &PaneState{
			ID:        fields[0],
			Alternate: alternate,
			Mouse:     mouse,
			InMode:    inMode,
			Command:   fields[5],
		}
	}
	if active == nil {
		return PaneState{}, fmt.Errorf("query tmux pane: malformed response")
	}
	return *active, nil
}

func parsePaneFlag(value string) (bool, error) {
	switch value {
	case "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("invalid pane flag")
	}
}

func validPaneID(id string) bool {
	if len(id) < 2 || id[0] != '%' {
		return false
	}
	for _, digit := range id[1:] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// Scroll moves the pane's copy-mode viewport. Upward scrolling enters copy
// mode at the bottom and scrolls back; downward scrolling returns toward the
// live view. Alternate-screen and mouse-tracking apps are left to xterm.
func (b *Backend) Scroll(ctx context.Context, pane PaneState, lines int) error {
	if lines == 0 {
		return nil
	}
	if lines > maxScrollLines {
		lines = maxScrollLines
	} else if lines < -maxScrollLines {
		lines = -maxScrollLines
	}
	if pane.Alternate || pane.Mouse {
		return nil
	}
	if !validPaneID(pane.ID) {
		return fmt.Errorf("%w: %q", ErrInvalidPane, pane.ID)
	}
	operationCtx, cancel := context.WithTimeout(ctx, scrollTimeout)
	defer cancel()

	if lines > 0 {
		if err := b.runPaneCommand(operationCtx, "copy-mode", "-e", "-t", pane.ID); err != nil {
			return err
		}
		err := b.runPaneCommand(operationCtx, "send-keys", "-t", pane.ID, "-X", "-N",
			strconv.Itoa(lines), "scroll-up")
		if !errors.Is(err, ErrNotInMode) {
			return err
		}
		// The pane can lose copy mode between the two commands. Enter it once
		// more and retry the scroll; never retry any other error.
		if retryErr := b.runPaneCommand(operationCtx, "copy-mode", "-e", "-t", pane.ID); retryErr != nil {
			return retryErr
		}
		return b.runPaneCommand(operationCtx, "send-keys", "-t", pane.ID, "-X", "-N",
			strconv.Itoa(lines), "scroll-up")
	}
	err := b.runPaneCommand(operationCtx, "send-keys", "-t", pane.ID, "-X", "-N",
		strconv.Itoa(-lines), "scroll-down")
	if errors.Is(err, ErrNotInMode) {
		// Already at the live view.
		return nil
	}
	return err
}

// CancelCopyMode exits copy mode (or another pane mode) on the target pane.
// Missing panes and sessions are successful cleanup: no pane can contain a
// mode if it no longer exists.
func (b *Backend) CancelCopyMode(ctx context.Context, paneID string) error {
	target := "=" + b.TmuxSession + ":"
	if paneID != "" {
		if !validPaneID(paneID) {
			return fmt.Errorf("%w: %q", ErrInvalidPane, paneID)
		}
		target = paneID
	}
	operationCtx, cancel := context.WithTimeout(ctx, paneActionTimeout)
	defer cancel()
	err := b.runPaneCommand(operationCtx, "copy-mode", "-q", "-t", target)
	if err == nil || errors.Is(err, ErrPaneGone) || errors.Is(err, ErrSessionGone) ||
		errors.Is(err, ErrNotInMode) {
		return nil
	}
	return err
}

// CancelCopyModeInSession exits pane modes in every window of the session. It
// is used at lifecycle boundaries (startup, close, tab, reset, replacement),
// never per key. list-panes sees all windows with -s.
func (b *Backend) CancelCopyModeInSession(ctx context.Context) error {
	operationCtx, cancel := context.WithTimeout(ctx, paneActionTimeout)
	defer cancel()
	list := b.diagnosticCommand(operationCtx, "list-panes", "-s", "-t", "="+b.TmuxSession+":", "-F",
		"#{pane_id}\t#{pane_in_mode}")
	var stderr bytes.Buffer
	list.Stderr = &stderr
	output, err := list.Output()
	if err != nil {
		if operationCtx.Err() != nil {
			return operationCtx.Err()
		}
		if missingSessionError(stderr.String()) {
			return nil
		}
		return fmt.Errorf("list tmux panes: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(output), "\n"), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 2 || !validPaneID(fields[0]) {
			return fmt.Errorf("list tmux panes: malformed response")
		}
		inMode, parseErr := parsePaneFlag(fields[1])
		if parseErr != nil {
			return fmt.Errorf("list tmux panes: malformed response")
		}
		if !inMode {
			continue
		}
		cancelErr := b.runPaneCommand(operationCtx, "copy-mode", "-q", "-t", fields[0])
		if cancelErr != nil && !errors.Is(cancelErr, ErrPaneGone) && !errors.Is(cancelErr, ErrSessionGone) {
			return cancelErr
		}
	}
	return nil
}

// runPaneCommand runs one pane-targeted tmux command and classifies the
// diagnostics callers must distinguish from real failures.
func (b *Backend) runPaneCommand(ctx context.Context, args ...string) error {
	cmd := b.diagnosticCommand(ctx, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		message := stderr.String()
		switch {
		case missingSessionError(message):
			return ErrSessionGone
		case missingPaneError(message):
			return ErrPaneGone
		case notInModeError(message):
			return ErrNotInMode
		default:
			return fmt.Errorf("tmux %s: %w: %s", args[0], err, strings.TrimSpace(message))
		}
	}
	return nil
}

func missingPaneError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "can't find pane") ||
		strings.Contains(lower, "no such pane") ||
		strings.Contains(lower, "pane not found")
}

func notInModeError(message string) bool {
	return strings.Contains(strings.ToLower(message), "not in a mode")
}

// SelectWindow switches the fixed session to one tmux window.
func (b *Backend) SelectWindow(ctx context.Context, id string) error {
	if !validWindowID(id) {
		return fmt.Errorf("%w: %q", ErrInvalidWindow, id)
	}
	if err := b.Check(); err != nil {
		return err
	}
	operationCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	selectWindow := b.diagnosticCommand(operationCtx, "select-window", "-t", "="+b.TmuxSession+":"+id)
	var stderr bytes.Buffer
	selectWindow.Stderr = &stderr
	if err := selectWindow.Run(); err != nil {
		if missingWindowError(stderr.String()) {
			return fmt.Errorf("%w: %s", ErrWindowNotFound, strings.TrimSpace(stderr.String()))
		}
		return fmt.Errorf("select tmux window: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// NewWindow creates and selects a login-shell window in the fixed session. If
// the session is not running, it starts the session with that one window. The
// session is prepared (including tmux passthrough) before creating a window.
func (b *Backend) NewWindow(ctx context.Context) error {
	if err := b.Check(); err != nil {
		return err
	}
	operationCtx, cancel := context.WithTimeout(ctx, sessionPrepTimeout)
	defer cancel()
	created, err := b.prepareSession(operationCtx)
	if err != nil {
		return err
	}
	if created {
		return nil
	}
	create := b.command(operationCtx, "new-window", "-t", "="+b.TmuxSession, "-c", b.Workdir, "--", "bash", "-l")
	var stderr bytes.Buffer
	create.Stderr = &stderr
	if err := create.Run(); err != nil {
		return fmt.Errorf("new tmux window: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func validWindowID(id string) bool {
	if len(id) < 2 || id[0] != '@' {
		return false
	}
	for _, digit := range id[1:] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// missingWindowError recognizes tmux's stale-target diagnostics. A killed
// session is treated like a missing window so the client refreshes its list.
func missingWindowError(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "can't find window") ||
		strings.Contains(lower, "no such window") ||
		missingSessionText(lower)
}

// missingSessionError recognizes tmux's missing-session and missing-server
// diagnostics. Both mean the fixed session is not available.
func missingSessionError(stderr string) bool {
	return missingSessionText(strings.ToLower(stderr))
}

// missingSessionText matches the diagnostics for a missing session or a tmux
// server that is not running. Other connection failures, such as a permission
// error, are real errors and must not be treated as an empty session.
func missingSessionText(lower string) bool {
	if strings.Contains(lower, "can't find session") ||
		strings.Contains(lower, "no such session") ||
		strings.Contains(lower, "session not found") ||
		strings.Contains(lower, "no server running") {
		return true
	}
	if !strings.Contains(lower, "error connecting to") {
		return false
	}
	return strings.Contains(lower, "no such file or directory") ||
		strings.Contains(lower, "connection refused")
}

// KillSession ends the fixed tmux session. The explicit reset action is the
// only path that destroys the shell's persistent state.
func (b *Backend) KillSession(ctx context.Context) error {
	if _, err := b.LookPath("tmux"); err != nil {
		return fmt.Errorf("tmux is not installed in this image; rebuild the base agent-dev-env image")
	}
	operationCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// A missing session is already the desired state. Any other check failure
	// (for example a socket permission error) must surface instead of silently
	// reporting a successful reset.
	check := b.diagnosticCommand(operationCtx, "has-session", "-t", "="+b.TmuxSession)
	var checkStderr bytes.Buffer
	check.Stderr = &checkStderr
	if err := check.Run(); err != nil {
		if missingSessionError(checkStderr.String()) ||
			(checkStderr.Len() == 0 && operationCtx.Err() == nil) {
			return nil
		}
		return fmt.Errorf("check tmux session: %w: %s", err, strings.TrimSpace(checkStderr.String()))
	}
	var stderr bytes.Buffer
	kill := b.diagnosticCommand(operationCtx, "kill-session", "-t", "="+b.TmuxSession)
	kill.Stderr = &stderr
	if err := kill.Run(); err != nil {
		// The session may have exited between has-session and kill-session.
		if missingSessionError(stderr.String()) {
			return nil
		}
		return fmt.Errorf("kill tmux session: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
