// Package terminal owns the local PTY and the fixed tmux targets. The browser
// can never supply a command, argv, path, user, or container name.
package terminal

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/creack/pty"
)

// Target is one of the fixed terminal entry points.
type Target string

const (
	TargetShell    Target = "shell"
	TargetOpenCode Target = "opencode"
)

// ParseTarget maps the only accepted client values.
func ParseTarget(raw string) (Target, error) {
	switch Target(raw) {
	case TargetShell:
		return TargetShell, nil
	case TargetOpenCode:
		return TargetOpenCode, nil
	default:
		return "", fmt.Errorf("unknown terminal target")
	}
}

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
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "LANG=C.UTF-8")
	return cmd
}

func (b *Backend) ensureSession(ctx context.Context) error {
	check := b.command(ctx, "has-session", "-t", "="+b.TmuxSession)
	if err := check.Run(); err == nil {
		return nil
	}
	create := b.command(ctx, "new-session", "-d", "-s", b.TmuxSession, "--", "bash", "-l")
	var stderr bytes.Buffer
	create.Stderr = &stderr
	if err := create.Run(); err != nil {
		return fmt.Errorf("create tmux session: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Start creates or attaches the fixed target and returns a PTY session.
func (b *Backend) Start(ctx context.Context, target Target, cols, rows uint16) (Session, error) {
	if err := ValidateSize(cols, rows); err != nil {
		return nil, err
	}
	if err := b.Check(); err != nil {
		return nil, err
	}
	switch target {
	case TargetShell:
		return b.start(ctx, []string{"new-session", "-A", "-s", b.TmuxSession, "--", "bash", "-l"}, cols, rows)
	case TargetOpenCode:
		if _, err := b.LookPath("opencode"); err != nil {
			return nil, fmt.Errorf("opencode is not installed in this image")
		}
		if err := b.ensureSession(ctx); err != nil {
			return nil, err
		}
		if err := b.selectOpenCodeWindow(ctx); err != nil {
			return nil, err
		}
		return b.start(ctx, []string{"attach-session", "-t", "=" + b.TmuxSession}, cols, rows)
	default:
		return nil, fmt.Errorf("unknown terminal target")
	}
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

// OpenWindow creates and selects the fixed OpenCode window. It is used by the
// toolbar after the first release; it never accepts a command from the client.
func (b *Backend) OpenWindow(ctx context.Context, target Target) error {
	if target != TargetOpenCode {
		return fmt.Errorf("unknown terminal target")
	}
	if _, err := b.LookPath("opencode"); err != nil {
		return fmt.Errorf("opencode is not installed in this image")
	}
	operationCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := b.ensureSession(operationCtx); err != nil {
		return err
	}
	return b.selectOpenCodeWindow(operationCtx)
}

func (b *Backend) selectOpenCodeWindow(ctx context.Context) error {
	const windowName = "opencode"
	list := b.command(ctx, "list-windows", "-t", "="+b.TmuxSession, "-F",
		"#{window_name}\t#{pane_current_command}\t#{pane_start_command}")
	output, err := list.Output()
	if err != nil {
		return fmt.Errorf("list tmux windows: %w", err)
	}
	exists := false
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) < 3 {
			continue
		}
		if strings.TrimSpace(fields[0]) != windowName {
			continue
		}
		// Reuse only a window that is actually running OpenCode. A user may
		// have renamed an unrelated window to "opencode"; selecting it would
		// hijack their shell.
		if isOpenCodeWindow(fields[1], fields[2]) {
			exists = true
			break
		}
		return fmt.Errorf("a tmux window named %q already exists but is not running opencode; rename or close it", windowName)
	}
	if !exists {
		create := b.command(ctx, "new-window", "-t", "="+b.TmuxSession, "-n", windowName, "--", "opencode")
		var stderr bytes.Buffer
		create.Stderr = &stderr
		if err := create.Run(); err != nil {
			return fmt.Errorf("open opencode window: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
	}
	selectWindow := b.command(ctx, "select-window", "-t", "="+b.TmuxSession+":"+windowName)
	if err := selectWindow.Run(); err != nil {
		return fmt.Errorf("select opencode window: %w", err)
	}
	return nil
}

// isOpenCodeWindow reports whether the tmux window is the fixed OpenCode
// window. pane_current_command is a single process name; pane_start_command is
// a command line whose first token must be opencode. Checking only the first
// token avoids treating "vim opencode" (editing a file with that name) as the
// OpenCode window.
func isOpenCodeWindow(currentCommand, startCommand string) bool {
	if filepath.Base(strings.TrimSpace(currentCommand)) == "opencode" {
		return true
	}
	fields := strings.Fields(startCommand)
	if len(fields) == 0 {
		return false
	}
	return filepath.Base(fields[0]) == "opencode"
}

// KillSession ends the fixed tmux session. The explicit reset action is the
// only path that destroys the shell's persistent state.
func (b *Backend) KillSession(ctx context.Context) error {
	if _, err := b.LookPath("tmux"); err != nil {
		return fmt.Errorf("tmux is not installed in this image; rebuild the base agent-dev-env image")
	}
	operationCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// A missing session is already the desired state.
	if err := b.command(operationCtx, "has-session", "-t", "="+b.TmuxSession).Run(); err != nil {
		return nil
	}
	var stderr bytes.Buffer
	kill := b.command(operationCtx, "kill-session", "-t", "="+b.TmuxSession)
	kill.Stderr = &stderr
	if err := kill.Run(); err != nil {
		// The session may have exited between has-session and kill-session.
		if strings.Contains(stderr.String(), "can't find session") {
			return nil
		}
		return fmt.Errorf("kill tmux session: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
