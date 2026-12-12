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
// would break UTF-8 in the interactive shell. Inherited locale overrides are
// stripped for the same reason.
func tmuxEnv() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "LC_") {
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
func (b *Backend) Start(ctx context.Context, cols, rows uint16) (Session, error) {
	if err := ValidateSize(cols, rows); err != nil {
		return nil, err
	}
	if err := b.Check(); err != nil {
		return nil, err
	}
	return b.start(ctx, b.startArgs(), cols, rows)
}

// startArgs keeps the workspace explicit. An existing tmux server may have
// been started from another directory; without -c the shell pane would inherit
// that directory instead of the configured workspace.
func (b *Backend) startArgs() []string {
	return []string{"new-session", "-A", "-s", b.TmuxSession, "-c", b.Workdir, "--", "bash", "-l"}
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
// the session is not running, it starts the session with that one window.
func (b *Backend) NewWindow(ctx context.Context) error {
	if err := b.Check(); err != nil {
		return err
	}
	operationCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !b.sessionExists(operationCtx) {
		return b.createSession(operationCtx)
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
