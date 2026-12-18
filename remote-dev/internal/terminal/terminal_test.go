package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestValidateSize(t *testing.T) {
	valid := [][2]uint16{{1, 1}, {80, 24}, {1000, 1000}}
	for _, size := range valid {
		if err := ValidateSize(size[0], size[1]); err != nil {
			t.Errorf("ValidateSize(%d, %d) = %v", size[0], size[1], err)
		}
	}
	invalid := [][2]uint16{{0, 24}, {80, 0}, {1001, 24}, {80, 1001}}
	for _, size := range invalid {
		if err := ValidateSize(size[0], size[1]); err == nil {
			t.Errorf("ValidateSize(%d, %d) should fail", size[0], size[1])
		}
	}
}

const fakeTmuxScript = `#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >> "$TMUX_LOG"
case "${1:-}" in
  has-session) printf '%s' "${HAS_STDERR:-}" >&2; exit "${HAS_EXIT:-0}" ;;
  kill-session) printf '%s' "${KILL_STDERR:-}" >&2; exit "${KILL_EXIT:-0}" ;;
  list-windows) cat "${LIST_OUTPUT:-/dev/null}"; printf '%s' "${LIST_STDERR:-}" >&2; exit "${LIST_EXIT:-0}" ;;
  list-panes) cat "${PANE_OUTPUT:-/dev/null}"; printf '%s' "${PANE_STDERR:-}" >&2; exit "${PANE_EXIT:-0}" ;;
  copy-mode) printf '%s' "${COPY_STDERR:-}" >&2; exit "${COPY_EXIT:-0}" ;;
  send-keys) printf '%s' "${SEND_STDERR:-}" >&2; exit "${SEND_EXIT:-0}" ;;
  new-session) printf '%s' "${NEW_STDERR:-}" >&2; exit "${NEW_EXIT:-0}" ;;
  new-window) printf '%s' "${NEW_STDERR:-}" >&2; exit "${NEW_EXIT:-0}" ;;
  attach-session) printf '%s' "${ATTACH_STDERR:-}" >&2; exit "${ATTACH_EXIT:-0}" ;;
  set-option) printf '%s' "${SET_STDERR:-}" >&2; exit "${SET_EXIT:-0}" ;;
  select-window) printf '%s' "${SELECT_STDERR:-}" >&2; exit "${SELECT_EXIT:-0}" ;;
esac
exit 0
`

func installFakeTmux(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "tmux")
	if err := os.WriteFile(path, []byte(fakeTmuxScript), 0o755); err != nil {
		t.Fatalf("write fake tmux: %v", err)
	}
	logPath := filepath.Join(dir, "calls.log")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX_LOG", logPath)
	return logPath
}

func readCalls(t *testing.T, logPath string) string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read tmux log: %v", err)
	}
	return string(data)
}

func envContains(env []string, want string) bool {
	for _, entry := range env {
		if entry == want {
			return true
		}
	}
	return false
}

// isolateTmuxRuntime puts the test in the same environment as the service:
// no inherited TMUX/TMUX_PANE, and a private socket directory. Running tests
// from inside tmux otherwise changes tmux's output behavior and can mask real
// locale and formatting bugs.
func isolateTmuxRuntime(t *testing.T) {
	t.Helper()
	unsetEnvForTest(t, "TMUX")
	unsetEnvForTest(t, "TMUX_PANE")
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	// Keep a developer's ~/.tmux.conf from changing mode keys, history, or
	// mouse behavior in real-tmux tests.
	t.Setenv("HOME", t.TempDir())
}

func unsetEnvForTest(t *testing.T, key string) {
	t.Helper()
	value, ok := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if ok {
			_ = os.Setenv(key, value)
			return
		}
		_ = os.Unsetenv(key)
	})
}

func TestCommandLocaleScope(t *testing.T) {
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LC_CTYPE", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "de_DE:de")
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1,0")
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("TMUX_TMPDIR", "/tmp/keep-tmux-dir")

	backend := NewBackend(t.TempDir(), "remote-dev")
	plain := backend.command(context.Background(), "new-session")
	if !envContains(plain.Env, "LANG=C.UTF-8") {
		t.Fatalf("plain command LANG missing; env: %#v", plain.Env)
	}
	if envContains(plain.Env, "LC_ALL=C") || envContains(plain.Env, "LC_ALL=de_DE.UTF-8") {
		t.Fatalf("plain command must not pin LC_ALL; env: %#v", plain.Env)
	}
	if envContains(plain.Env, "LC_CTYPE=de_DE.UTF-8") {
		t.Fatalf("plain command must strip inherited LC_*; env: %#v", plain.Env)
	}
	if envContains(plain.Env, "LANGUAGE=de_DE:de") {
		t.Fatalf("plain command must strip inherited LANGUAGE; env: %#v", plain.Env)
	}
	if envContains(plain.Env, "TMUX=/tmp/tmux-1000/default,1,0") ||
		envContains(plain.Env, "TMUX_PANE=%1") {
		t.Fatalf("plain command must strip inherited tmux client variables; env: %#v", plain.Env)
	}
	if !envContains(plain.Env, "TMUX_TMPDIR=/tmp/keep-tmux-dir") {
		t.Fatalf("plain command must preserve TMUX_TMPDIR; env: %#v", plain.Env)
	}

	diagnostic := backend.diagnosticCommand(context.Background(), "list-windows")
	if !envContains(diagnostic.Env, "LC_ALL=C.UTF-8") {
		t.Fatalf("diagnostic command must pin a UTF-8 English locale; env: %#v", diagnostic.Env)
	}
	if envContains(diagnostic.Env, "LC_ALL=C") {
		t.Fatalf("diagnostic command must not use the C locale; env: %#v", diagnostic.Env)
	}
	if !envContains(diagnostic.Env, "LANG=C.UTF-8") {
		t.Fatalf("diagnostic command LANG missing; env: %#v", diagnostic.Env)
	}
}

func TestAttachArgs(t *testing.T) {
	backend := NewBackend("/workspaces/project", "remote-dev")
	got := strings.Join(backend.attachArgs(), " ")
	want := "attach-session -t =remote-dev"
	if got != want {
		t.Fatalf("attach args = %q, want %q", got, want)
	}
}

func tmuxCalls(t *testing.T, logPath string) []string {
	t.Helper()
	calls := strings.TrimSpace(readCalls(t, logPath))
	if calls == "" {
		return nil
	}
	return strings.Split(calls, "\n")
}

// waitForTmuxCalls allows the attached fake tmux client to record its call
// before the test inspects the log. pty.StartWithSize starts the process
// asynchronously, so a synchronous assertion would race the child script.
func waitForTmuxCalls(t *testing.T, logPath string, want []string) []string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := tmuxCalls(t, logPath)
		if reflect.DeepEqual(got, want) || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartPreparesExistingSessionBeforeAttach(t *testing.T) {
	logPath := installFakeTmux(t)
	workdir := t.TempDir()
	backend := NewBackend(workdir, "remote-dev")
	session, err := backend.Start(context.Background(), 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := []string{
		"has-session -t =remote-dev",
		"set-option -gw allow-passthrough on",
		"attach-session -t =remote-dev",
	}
	if got := waitForTmuxCalls(t, logPath, want); !reflect.DeepEqual(got, want) {
		t.Fatalf("tmux calls = %#v, want %#v", got, want)
	}
	_ = session.Close()
}

func TestStartCreatesSessionBeforePassthrough(t *testing.T) {
	logPath := installFakeTmux(t)
	t.Setenv("HAS_EXIT", "1")
	workdir := t.TempDir()
	backend := NewBackend(workdir, "remote-dev")
	session, err := backend.Start(context.Background(), 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := []string{
		"has-session -t =remote-dev",
		"new-session -d -s remote-dev -c " + workdir + " -- bash -l",
		"set-option -gw allow-passthrough on",
		"attach-session -t =remote-dev",
	}
	if got := waitForTmuxCalls(t, logPath, want); !reflect.DeepEqual(got, want) {
		t.Fatalf("tmux calls = %#v, want %#v", got, want)
	}
	_ = session.Close()
}

func TestStartPropagatesPassthroughError(t *testing.T) {
	logPath := installFakeTmux(t)
	t.Setenv("SET_EXIT", "1")
	t.Setenv("SET_STDERR", "unknown option")
	backend := NewBackend(t.TempDir(), "remote-dev")
	if _, err := backend.Start(context.Background(), 80, 24); err == nil ||
		!strings.Contains(err.Error(), "unknown option") {
		t.Fatalf("Start error = %v, want passthrough failure", err)
	}
	calls := readCalls(t, logPath)
	if strings.Contains(calls, "attach-session") {
		t.Fatalf("attached after passthrough failure; calls: %q", calls)
	}
}

func TestNewWindowPropagatesPassthroughError(t *testing.T) {
	logPath := installFakeTmux(t)
	t.Setenv("SET_EXIT", "1")
	t.Setenv("SET_STDERR", "unknown option")
	backend := NewBackend(t.TempDir(), "remote-dev")
	if err := backend.NewWindow(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "unknown option") {
		t.Fatalf("NewWindow error = %v, want passthrough failure", err)
	}
	calls := readCalls(t, logPath)
	if strings.Contains(calls, "new-window") {
		t.Fatalf("created window after passthrough failure; calls: %q", calls)
	}
}

func TestKillSessionMissingTmux(t *testing.T) {
	backend := NewBackend(t.TempDir(), "remote-dev")
	backend.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	if err := backend.KillSession(context.Background()); err == nil {
		t.Fatal("expected an error when tmux is missing")
	}
}

func TestKillSession(t *testing.T) {
	cases := []struct {
		name       string
		hasExit    string
		hasStderr  string
		killExit   string
		killStderr string
		wantErr    bool
		wantKill   bool
	}{
		{"missing session", "1", "can't find session: remote-dev", "0", "", false, false},
		{"missing server", "1", "error connecting to /tmp/tmux-1000/default (No such file or directory)", "0", "", false, false},
		{"success", "0", "", "0", "", false, true},
		{"session gone between checks", "0", "", "1", "No such session: remote-dev", false, true},
		{"real failure", "0", "", "1", "permission denied", true, true},
		{"check permission error", "1", "error connecting to /tmp/tmux-1000/default (Permission denied)", "0", "", true, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			logPath := installFakeTmux(t)
			t.Setenv("HAS_EXIT", testCase.hasExit)
			t.Setenv("HAS_STDERR", testCase.hasStderr)
			t.Setenv("KILL_EXIT", testCase.killExit)
			t.Setenv("KILL_STDERR", testCase.killStderr)

			backend := NewBackend(t.TempDir(), "remote-dev")
			err := backend.KillSession(context.Background())
			if (err != nil) != testCase.wantErr {
				t.Fatalf("KillSession error = %v, wantErr %v", err, testCase.wantErr)
			}
			calls := readCalls(t, logPath)
			if strings.Contains(calls, "kill-session") != testCase.wantKill {
				t.Fatalf("kill-session called = %v, want %v; calls: %q", strings.Contains(calls, "kill-session"), testCase.wantKill, calls)
			}
		})
	}
}

func setListOutput(t *testing.T, output string) {
	t.Helper()
	listPath := filepath.Join(t.TempDir(), "windows.txt")
	if err := os.WriteFile(listPath, []byte(output), 0o600); err != nil {
		t.Fatalf("write list output: %v", err)
	}
	t.Setenv("LIST_OUTPUT", listPath)
}

func TestListWindows(t *testing.T) {
	logPath := installFakeTmux(t)
	setListOutput(t, "@2\t1\t0\topencode\n@1\t0\t1\tbash\n@4\t2\t0\tname\twith\ttab\nmalformed\n@bad\t3\t0\tnope\n")

	backend := NewBackend(t.TempDir(), "remote-dev")
	windows, err := backend.ListWindows(context.Background())
	if err != nil {
		t.Fatalf("ListWindows: %v", err)
	}
	want := []Window{
		{ID: "@1", Index: 0, Name: "bash", Active: true},
		{ID: "@2", Index: 1, Name: "opencode"},
		{ID: "@4", Index: 2, Name: "name\twith\ttab"},
	}
	if !reflect.DeepEqual(windows, want) {
		t.Fatalf("windows = %#v, want %#v", windows, want)
	}
	calls := readCalls(t, logPath)
	wantCall := "list-windows -t =remote-dev -F #{window_id}\t#{window_index}\t#{window_active}\t#{window_name}"
	if !strings.Contains(calls, wantCall) {
		t.Fatalf("list-windows call = %q, want %q", calls, wantCall)
	}
}

func TestListWindowsMissingSession(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
	}{
		{name: "missing session", stderr: "can't find session: remote-dev"},
		{name: "missing server", stderr: "error connecting to /tmp/tmux-1000/default (No such file or directory)"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			installFakeTmux(t)
			setListOutput(t, "")
			t.Setenv("LIST_EXIT", "1")
			t.Setenv("LIST_STDERR", testCase.stderr)

			backend := NewBackend(t.TempDir(), "remote-dev")
			windows, err := backend.ListWindows(context.Background())
			if err != nil {
				t.Fatalf("ListWindows: %v", err)
			}
			if len(windows) != 0 {
				t.Fatalf("windows = %#v, want none", windows)
			}
		})
	}
}

func TestListWindowsError(t *testing.T) {
	installFakeTmux(t)
	setListOutput(t, "")
	t.Setenv("LIST_EXIT", "1")

	backend := NewBackend(t.TempDir(), "remote-dev")
	if _, err := backend.ListWindows(context.Background()); err == nil {
		t.Fatal("expected list-windows error")
	}
}

func TestListWindowsPermissionError(t *testing.T) {
	installFakeTmux(t)
	setListOutput(t, "")
	t.Setenv("LIST_EXIT", "1")
	t.Setenv("LIST_STDERR", "error connecting to /tmp/tmux-1000/default (Permission denied)")

	backend := NewBackend(t.TempDir(), "remote-dev")
	if _, err := backend.ListWindows(context.Background()); err == nil {
		t.Fatal("expected a permission error, not an empty list")
	}
}

func setPaneOutput(t *testing.T, output string) {
	t.Helper()
	panePath := filepath.Join(t.TempDir(), "panes.txt")
	if err := os.WriteFile(panePath, []byte(output), 0o600); err != nil {
		t.Fatalf("write pane output: %v", err)
	}
	t.Setenv("PANE_OUTPUT", panePath)
}

func TestPaneState(t *testing.T) {
	logPath := installFakeTmux(t)
	setPaneOutput(t, "%0\t0\t0\t0\t0\tbash\n%1\t1\t1\t0\t0\topencode\n")

	backend := NewBackend(t.TempDir(), "remote-dev")
	pane, err := backend.PaneState(context.Background())
	if err != nil {
		t.Fatalf("PaneState: %v", err)
	}
	want := PaneState{ID: "%1", Alternate: true, Command: "opencode"}
	if pane != want {
		t.Fatalf("pane = %#v, want %#v", pane, want)
	}
	calls := readCalls(t, logPath)
	wantCall := "list-panes -t =remote-dev: -F #{pane_id}\t#{pane_active}\t#{alternate_on}\t#{mouse_any_flag}\t#{pane_in_mode}\t#{pane_current_command}"
	if !strings.Contains(calls, wantCall) {
		t.Fatalf("list-panes call = %q, want %q", calls, wantCall)
	}
}

func TestPaneStateCommandWithSpaces(t *testing.T) {
	installFakeTmux(t)
	setPaneOutput(t, "%1\t1\t1\t0\t0\tpython3 -m http.server\n")

	backend := NewBackend(t.TempDir(), "remote-dev")
	pane, err := backend.PaneState(context.Background())
	if err != nil {
		t.Fatalf("PaneState: %v", err)
	}
	if pane.Command != "python3 -m http.server" {
		t.Fatalf("command = %q, want the full foreground command", pane.Command)
	}
}

func TestPaneStateClassifiesGone(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		want   error
	}{
		{"missing session", "can't find session: remote-dev", ErrSessionGone},
		{"missing server", "error connecting to /tmp/tmux-1000/default (No such file or directory)", ErrSessionGone},
		{"missing pane", "can't find pane: %9", ErrPaneGone},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			installFakeTmux(t)
			t.Setenv("PANE_EXIT", "1")
			t.Setenv("PANE_STDERR", testCase.stderr)
			backend := NewBackend(t.TempDir(), "remote-dev")
			if _, err := backend.PaneState(context.Background()); !errors.Is(err, testCase.want) {
				t.Fatalf("PaneState error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestPaneStateRejectsMalformed(t *testing.T) {
	cases := map[string]string{
		"empty":           "",
		"zero active":     "%0\t0\t0\t0\t0\tbash\n",
		"multiple active": "%0\t1\t0\t0\t0\tbash\n%1\t1\t0\t0\t0\tbash\n",
		"bad flag":        "%0\t1\t2\t0\t0\tbash\n",
		"bad id":          "@0\t1\t0\t0\t0\tbash\n",
		"short line":      "%0\t1\t0\t0\tbash\n",
		"long line":       "%0\t1\t0\t0\t0\tbash\textra\n",
	}
	for name, output := range cases {
		t.Run(name, func(t *testing.T) {
			installFakeTmux(t)
			setPaneOutput(t, output)
			backend := NewBackend(t.TempDir(), "remote-dev")
			_, err := backend.PaneState(context.Background())
			if err == nil {
				t.Fatal("expected a malformed-response error")
			}
			if errors.Is(err, ErrSessionGone) || errors.Is(err, ErrPaneGone) {
				t.Fatalf("malformed output must not be classified as gone: %v", err)
			}
		})
	}
}

func TestScrollCommands(t *testing.T) {
	cases := []struct {
		name       string
		lines      int
		pane       PaneState
		copyExit   string
		copyStderr string
		sendExit   string
		sendStderr string
		wantErr    error
		wantCopy   bool
		wantSend   string
	}{
		{name: "up", lines: 3, pane: PaneState{ID: "%1"}, wantCopy: true, wantSend: "-X -N 3 scroll-up"},
		{name: "down", lines: -2, pane: PaneState{ID: "%1"}, wantSend: "-X -N 2 scroll-down"},
		{name: "clamp up", lines: 99, pane: PaneState{ID: "%1"}, wantCopy: true, wantSend: "-X -N 24 scroll-up"},
		{name: "clamp down", lines: -99, pane: PaneState{ID: "%1"}, wantSend: "-X -N 24 scroll-down"},
		{name: "alternate is a no-op", lines: 3, pane: PaneState{ID: "%1", Alternate: true}},
		{name: "mouse is a no-op", lines: 3, pane: PaneState{ID: "%1", Mouse: true}},
		{name: "invalid pane", lines: 3, pane: PaneState{ID: "@1"}, wantErr: ErrInvalidPane},
		{name: "down at live view", lines: -1, pane: PaneState{ID: "%1"}, sendExit: "1", sendStderr: "not in a mode"},
		{name: "pane gone", lines: 1, pane: PaneState{ID: "%1"}, copyExit: "1", copyStderr: "can't find pane: %1", wantErr: ErrPaneGone, wantCopy: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			logPath := installFakeTmux(t)
			t.Setenv("COPY_EXIT", testCase.copyExit)
			t.Setenv("COPY_STDERR", testCase.copyStderr)
			t.Setenv("SEND_EXIT", testCase.sendExit)
			t.Setenv("SEND_STDERR", testCase.sendStderr)

			backend := NewBackend(t.TempDir(), "remote-dev")
			err := backend.Scroll(context.Background(), testCase.pane, testCase.lines)
			if testCase.wantErr == nil {
				if err != nil {
					t.Fatalf("Scroll: %v", err)
				}
			} else if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("Scroll error = %v, want %v", err, testCase.wantErr)
			}
			calls := readCalls(t, logPath)
			if strings.Contains(calls, "copy-mode") != testCase.wantCopy {
				t.Fatalf("copy-mode called = %v, want %v; calls: %q", strings.Contains(calls, "copy-mode"), testCase.wantCopy, calls)
			}
			if testCase.wantSend != "" && !strings.Contains(calls, testCase.wantSend) {
				t.Fatalf("send-keys call missing %q; calls: %q", testCase.wantSend, calls)
			}
		})
	}
}

func TestScrollRetriesNotInModeOnce(t *testing.T) {
	logPath := installFakeTmux(t)
	t.Setenv("SEND_EXIT", "1")
	t.Setenv("SEND_STDERR", "not in a mode")

	backend := NewBackend(t.TempDir(), "remote-dev")
	err := backend.Scroll(context.Background(), PaneState{ID: "%1"}, 1)
	if err == nil {
		t.Fatal("expected the retried scroll to fail")
	}
	calls := readCalls(t, logPath)
	if count := strings.Count(calls, "copy-mode -e -t %1"); count != 2 {
		t.Fatalf("copy-mode -e count = %d, want 2; calls: %q", count, calls)
	}
	if count := strings.Count(calls, "scroll-up"); count != 2 {
		t.Fatalf("scroll-up count = %d, want 2; calls: %q", count, calls)
	}
}

func TestCancelCopyMode(t *testing.T) {
	cases := []struct {
		name    string
		paneID  string
		stderr  string
		exit    string
		wantErr error
		wantArg string
	}{
		{name: "current pane", wantArg: "=remote-dev:"},
		{name: "explicit pane", paneID: "%2", wantArg: "%2"},
		{name: "not in mode", paneID: "%2", exit: "1", stderr: "not in a mode", wantArg: "%2"},
		{name: "pane gone", paneID: "%2", exit: "1", stderr: "can't find pane: %2", wantArg: "%2"},
		{name: "session gone", paneID: "%2", exit: "1", stderr: "can't find session: remote-dev", wantArg: "%2"},
		{name: "invalid pane", paneID: "@2", wantErr: ErrInvalidPane},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			logPath := installFakeTmux(t)
			t.Setenv("COPY_EXIT", testCase.exit)
			t.Setenv("COPY_STDERR", testCase.stderr)
			backend := NewBackend(t.TempDir(), "remote-dev")
			err := backend.CancelCopyMode(context.Background(), testCase.paneID)
			if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("CancelCopyMode error = %v, want %v", err, testCase.wantErr)
			}
			if testCase.wantArg != "" {
				calls := readCalls(t, logPath)
				if !strings.Contains(calls, "copy-mode -q -t "+testCase.wantArg) {
					t.Fatalf("copy-mode -q target missing; calls: %q", calls)
				}
			}
		})
	}
}

func TestCancelCopyModeInSession(t *testing.T) {
	logPath := installFakeTmux(t)
	setPaneOutput(t, "%0\t1\n%1\t0\n%2\t1\n")

	backend := NewBackend(t.TempDir(), "remote-dev")
	if err := backend.CancelCopyModeInSession(context.Background()); err != nil {
		t.Fatalf("CancelCopyModeInSession: %v", err)
	}
	calls := readCalls(t, logPath)
	for _, want := range []string{
		"list-panes -s -t =remote-dev:",
		"copy-mode -q -t %0",
		"copy-mode -q -t %2",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q; calls: %q", want, calls)
		}
	}
	if strings.Contains(calls, "copy-mode -q -t %1") {
		t.Fatalf("canceled a pane that was not in mode; calls: %q", calls)
	}
}

func TestCancelCopyModeInSessionGoneAndMalformed(t *testing.T) {
	t.Run("missing session is success", func(t *testing.T) {
		installFakeTmux(t)
		t.Setenv("PANE_EXIT", "1")
		t.Setenv("PANE_STDERR", "can't find session: remote-dev")
		backend := NewBackend(t.TempDir(), "remote-dev")
		if err := backend.CancelCopyModeInSession(context.Background()); err != nil {
			t.Fatalf("CancelCopyModeInSession: %v", err)
		}
	})
	t.Run("malformed is an error", func(t *testing.T) {
		installFakeTmux(t)
		setPaneOutput(t, "%0\t2\n")
		backend := NewBackend(t.TempDir(), "remote-dev")
		if err := backend.CancelCopyModeInSession(context.Background()); err == nil {
			t.Fatal("expected a malformed-response error")
		}
	})
}

func TestMissingTargetErrors(t *testing.T) {
	cases := []struct {
		name    string
		stderr  string
		session bool
		window  bool
	}{
		{"missing session", "can't find session: remote-dev", true, true},
		{"no such session", "No such session: remote-dev", true, true},
		{"missing server", "error connecting to /tmp/tmux-1000/default (No such file or directory)", true, true},
		{"connection refused", "error connecting to /tmp/tmux-1000/default (Connection refused)", true, true},
		{"permission denied", "error connecting to /tmp/tmux-1000/default (Permission denied)", false, false},
		{"missing window", "can't find window: @9", false, true},
		{"no such window", "no such window: @9", false, true},
		{"unrelated", "permission denied", false, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := missingSessionError(testCase.stderr); got != testCase.session {
				t.Fatalf("missingSessionError(%q) = %v, want %v", testCase.stderr, got, testCase.session)
			}
			if got := missingWindowError(testCase.stderr); got != testCase.window {
				t.Fatalf("missingWindowError(%q) = %v, want %v", testCase.stderr, got, testCase.window)
			}
		})
	}
}

func TestSelectWindow(t *testing.T) {
	cases := []struct {
		name   string
		id     string
		stderr string
		exit   string
		want   error
	}{
		{name: "valid", id: "@2"},
		{name: "invalid id", id: "2", want: ErrInvalidWindow},
		{name: "missing window", id: "@9", stderr: "can't find window: @9", exit: "1", want: ErrWindowNotFound},
		{name: "no such window", id: "@9", stderr: "no such window: @9", exit: "1", want: ErrWindowNotFound},
		{name: "missing session", id: "@9", stderr: "can't find session: remote-dev", exit: "1", want: ErrWindowNotFound},
		{name: "no such session", id: "@9", stderr: "No such session: remote-dev", exit: "1", want: ErrWindowNotFound},
		{name: "missing server", id: "@9", stderr: "error connecting to /tmp/tmux-1000/default (No such file or directory)", exit: "1", want: ErrWindowNotFound},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			logPath := installFakeTmux(t)
			t.Setenv("SELECT_STDERR", testCase.stderr)
			t.Setenv("SELECT_EXIT", testCase.exit)

			backend := NewBackend(t.TempDir(), "remote-dev")
			err := backend.SelectWindow(context.Background(), testCase.id)
			if testCase.want == nil {
				if err != nil {
					t.Fatalf("SelectWindow: %v", err)
				}
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("SelectWindow error = %v, want %v", err, testCase.want)
			}
			calls := readCalls(t, logPath)
			if testCase.want == ErrInvalidWindow {
				if strings.Contains(calls, "select-window") {
					t.Fatalf("select-window called for invalid id; calls: %q", calls)
				}
			} else if !strings.Contains(calls, "select-window -t =remote-dev:"+testCase.id) {
				t.Fatalf("select-window was not called; calls: %q", calls)
			}
		})
	}
}

func TestNewWindow(t *testing.T) {
	logPath := installFakeTmux(t)
	workdir := t.TempDir()
	backend := NewBackend(workdir, "remote-dev")
	if err := backend.NewWindow(context.Background()); err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	want := []string{
		"has-session -t =remote-dev",
		"set-option -gw allow-passthrough on",
		"new-window -t =remote-dev -c " + workdir + " -- bash -l",
	}
	if got := tmuxCalls(t, logPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("tmux calls = %#v, want %#v", got, want)
	}
}

func TestNewWindowError(t *testing.T) {
	installFakeTmux(t)
	t.Setenv("NEW_EXIT", "1")
	t.Setenv("NEW_STDERR", "create failed")

	backend := NewBackend(t.TempDir(), "remote-dev")
	if err := backend.NewWindow(context.Background()); err == nil {
		t.Fatal("expected new-window error")
	}
}

func TestNewWindowCreatesSession(t *testing.T) {
	logPath := installFakeTmux(t)
	workdir := t.TempDir()
	t.Setenv("HAS_EXIT", "1")

	backend := NewBackend(workdir, "remote-dev")
	if err := backend.NewWindow(context.Background()); err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	calls := readCalls(t, logPath)
	if strings.Contains(calls, "new-window") {
		t.Fatalf("new-window called when the session was missing; calls: %q", calls)
	}
	wantCalls := []string{
		"has-session -t =remote-dev",
		"new-session -d -s remote-dev -c " + workdir + " -- bash -l",
		"set-option -gw allow-passthrough on",
	}
	if got := tmuxCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("tmux calls = %#v, want %#v", got, wantCalls)
	}
}

func TestNewWindowCreateSessionError(t *testing.T) {
	installFakeTmux(t)
	t.Setenv("HAS_EXIT", "1")
	t.Setenv("NEW_EXIT", "1")
	t.Setenv("NEW_STDERR", "create failed")

	backend := NewBackend(t.TempDir(), "remote-dev")
	if err := backend.NewWindow(context.Background()); err == nil {
		t.Fatal("expected new-session error")
	}
}

func TestCopyModeWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed in this environment")
	}
	isolateTmuxRuntime(t)
	backend := NewBackend(t.TempDir(), fmt.Sprintf("rd-scroll-%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = backend.KillSession(context.Background())
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session, err := backend.Start(ctx, 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = session.Close() }()

	waitPane := func() PaneState {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			pane, queryErr := backend.PaneState(ctx)
			if queryErr == nil && pane.ID != "" {
				return pane
			}
			if time.Now().After(deadline) {
				t.Fatalf("pane did not appear: %v", queryErr)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	pane := waitPane()
	if pane.InMode {
		t.Fatalf("new pane is already in a mode: %#v", pane)
	}

	// Enter copy mode with -e and scroll up. A second scroll must work while
	// the pane is already in mode, and a scroll down must keep the mode until
	// the bottom is reached.
	if err := backend.Scroll(ctx, pane, 3); err != nil {
		t.Fatalf("Scroll up: %v", err)
	}
	pane = waitPane()
	if !pane.InMode {
		t.Fatalf("pane did not enter copy mode: %#v", pane)
	}
	if err := backend.Scroll(ctx, pane, 2); err != nil {
		t.Fatalf("Scroll again in mode: %v", err)
	}
	if err := backend.Scroll(ctx, pane, -1); err != nil {
		t.Fatalf("Scroll down in mode: %v", err)
	}
	if err := backend.Scroll(ctx, pane, 0); err != nil {
		t.Fatalf("zero scroll: %v", err)
	}
	// The -e flag exits copy mode at the live bottom; the adapter treats the
	// resulting not-in-mode diagnostic as success.
	if err := backend.Scroll(ctx, pane, -100); err != nil {
		t.Fatalf("Scroll to bottom: %v", err)
	}
	pane = waitPane()
	if pane.InMode {
		t.Fatalf("pane stayed in copy mode at the bottom: %#v", pane)
	}
	if err := backend.CancelCopyMode(ctx, pane.ID); err != nil {
		t.Fatalf("CancelCopyMode outside a mode: %v", err)
	}

	if err := backend.Scroll(ctx, pane, 3); err != nil {
		t.Fatalf("Scroll before cancel: %v", err)
	}
	if err := backend.CancelCopyMode(ctx, ""); err != nil {
		t.Fatalf("CancelCopyMode active pane: %v", err)
	}
	pane = waitPane()
	if pane.InMode {
		t.Fatalf("CancelCopyMode left the pane in a mode: %#v", pane)
	}

	clock := backend.command(ctx, "clock-mode", "-t", pane.ID)
	if output, clockErr := clock.CombinedOutput(); clockErr != nil {
		t.Fatalf("clock-mode: %v: %s", clockErr, strings.TrimSpace(string(output)))
	}
	pane = waitPane()
	if !pane.InMode {
		t.Fatalf("clock-mode did not enter a pane mode: %#v", pane)
	}
	if err := backend.CancelCopyModeInSession(ctx); err != nil {
		t.Fatalf("CancelCopyModeInSession: %v", err)
	}
	pane = waitPane()
	if pane.InMode {
		t.Fatalf("session cleanup left the pane in a mode: %#v", pane)
	}
}

func TestShellSessionWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed in this environment")
	}
	// Isolate the server and clear the ambient tmux client variables so this
	// test exercises the same environment as the service.
	isolateTmuxRuntime(t)
	workdir := t.TempDir()
	sessionName := "rd-test-" + time.Now().Format("150405")
	backend := NewBackend(workdir, sessionName)
	t.Cleanup(func() {
		_ = backend.KillSession(context.Background())
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	session, err := backend.Start(ctx, 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = session.Close() }()

	command := "printf 'REMOTE_DEV_LOCALE LC_ALL=%s LANG=%s\\n' " +
		"\"${LC_ALL-unset}\" \"$LANG\"\r"
	if _, err := session.Write([]byte(command)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	want := []byte("REMOTE_DEV_LOCALE LC_ALL=unset LANG=C.UTF-8")
	result := make(chan []byte, 1)
	go func() {
		buffer := make([]byte, 4096)
		accumulated := []byte{}
		for {
			count, readErr := session.Read(buffer)
			if count > 0 {
				accumulated = append(accumulated, buffer[:count]...)
				// The command echo contains the format string (%s), so only
				// the expanded output can match the full expected line.
				if bytes.Contains(accumulated, want) {
					result <- accumulated
					return
				}
			}
			if readErr != nil {
				result <- accumulated
				return
			}
		}
	}()
	select {
	case output := <-result:
		if !bytes.Contains(output, want) {
			t.Fatalf("pane locale = %q, want %q", output, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for shell output")
	}
}

func TestPassthroughOptionWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed in this environment")
	}
	isolateTmuxRuntime(t)
	workdir := t.TempDir()
	backend := NewBackend(workdir, fmt.Sprintf("rd-osc-opt-%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = backend.KillSession(context.Background())
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Leave a pre-existing session with the option off, matching an upgrade
	// or reconnect to a session created before this change.
	if output, err := backend.command(ctx, "new-session", "-d", "-s", backend.TmuxSession,
		"-c", workdir, "--", "bash", "-l").CombinedOutput(); err != nil {
		t.Fatalf("create pre-existing session: %v: %s", err, strings.TrimSpace(string(output)))
	}
	if output, err := backend.command(ctx, "set-option", "-gw", "allow-passthrough", "off").CombinedOutput(); err != nil {
		t.Fatalf("disable passthrough: %v: %s", err, strings.TrimSpace(string(output)))
	}

	session, err := backend.Start(ctx, 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = session.Close() }()

	output, err := backend.command(ctx, "show-options", "-gw", "allow-passthrough").Output()
	if err != nil {
		t.Fatalf("show-options: %v", err)
	}
	if got := strings.TrimSpace(string(output)); got != "allow-passthrough on" {
		t.Fatalf("allow-passthrough after Start = %q, want on", got)
	}

	if err := backend.NewWindow(ctx); err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	windows, err := backend.ListWindows(ctx)
	if err != nil {
		t.Fatalf("ListWindows: %v", err)
	}
	if len(windows) != 2 {
		t.Fatalf("windows after NewWindow = %#v, want two windows", windows)
	}
	output, err = backend.command(ctx, "show-options", "-gw", "allow-passthrough").Output()
	if err != nil {
		t.Fatalf("show-options after NewWindow: %v", err)
	}
	if got := strings.TrimSpace(string(output)); got != "allow-passthrough on" {
		t.Fatalf("allow-passthrough after NewWindow = %q, want on", got)
	}
}

func TestWrappedOsc52PassthroughWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed in this environment")
	}
	isolateTmuxRuntime(t)
	workdir := t.TempDir()
	backend := NewBackend(workdir, fmt.Sprintf("rd-osc52-%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = backend.KillSession(context.Background())
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session, err := backend.Start(ctx, 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = session.Close() }()

	var pane PaneState
	deadline := time.Now().Add(10 * time.Second)
	for {
		queried, queryErr := backend.PaneState(ctx)
		if queryErr == nil && queried.ID != "" {
			pane = queried
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pane did not appear: %v", queryErr)
		}
		time.Sleep(50 * time.Millisecond)
	}

	scriptPath := filepath.Join(workdir, "emit-osc52.sh")
	script := `#!/usr/bin/env bash
printf '\033Ptmux;\033\033]52;c;aGk=\033\033\\\033\\'
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	want := []byte("\x1b]52;c;aGk=\x1b\\")
	result := make(chan []byte, 1)
	go func() {
		buffer := make([]byte, 4096)
		accumulated := []byte{}
		for {
			count, readErr := session.Read(buffer)
			if count > 0 {
				accumulated = append(accumulated, buffer[:count]...)
				if bytes.Contains(accumulated, want) {
					result <- accumulated
					return
				}
			}
			if readErr != nil {
				result <- accumulated
				return
			}
		}
	}()

	if output, err := backend.command(ctx, "send-keys", "-t", pane.ID, "-l",
		"bash "+scriptPath).CombinedOutput(); err != nil {
		t.Fatalf("send-keys command: %v: %s", err, strings.TrimSpace(string(output)))
	}
	if output, err := backend.command(ctx, "send-keys", "-t", pane.ID, "Enter").CombinedOutput(); err != nil {
		t.Fatalf("send-keys Enter: %v: %s", err, strings.TrimSpace(string(output)))
	}

	select {
	case output := <-result:
		if !bytes.Contains(output, want) {
			t.Fatalf("attached output = %q, want forwarded OSC 52 %q", output, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for forwarded OSC 52 on attached session")
	}
}

func TestTabsWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed in this environment")
	}
	isolateTmuxRuntime(t)
	backend := NewBackend(t.TempDir(), fmt.Sprintf("rd-tabs-%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = backend.KillSession(context.Background())
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	windows, err := backend.ListWindows(ctx)
	if err != nil {
		t.Fatalf("ListWindows before session: %v", err)
	}
	if len(windows) != 0 {
		t.Fatalf("windows before session = %#v, want none", windows)
	}

	if err := backend.NewWindow(ctx); err != nil {
		t.Fatalf("NewWindow create session: %v", err)
	}
	windows, err = backend.ListWindows(ctx)
	if err != nil {
		t.Fatalf("ListWindows after create: %v", err)
	}
	if len(windows) != 1 || !windows[0].Active {
		t.Fatalf("windows after create = %#v, want one active window", windows)
	}

	// Window names must survive the diagnostic locale; the C locale rewrites
	// non-ASCII bytes in list-windows output.
	const utf8Name = "café-日本"
	rename := backend.command(ctx, "rename-window", "-t", windows[0].ID, utf8Name)
	var renameStderr bytes.Buffer
	rename.Stderr = &renameStderr
	if err := rename.Run(); err != nil {
		t.Fatalf("rename window: %v: %s", err, strings.TrimSpace(renameStderr.String()))
	}
	windows, err = backend.ListWindows(ctx)
	if err != nil {
		t.Fatalf("ListWindows after rename: %v", err)
	}
	if len(windows) != 1 || windows[0].Name != utf8Name {
		t.Fatalf("windows after rename = %#v, want name %q", windows, utf8Name)
	}

	if err := backend.NewWindow(ctx); err != nil {
		t.Fatalf("NewWindow add window: %v", err)
	}
	windows, err = backend.ListWindows(ctx)
	if err != nil {
		t.Fatalf("ListWindows after add: %v", err)
	}
	if len(windows) != 2 || windows[0].Index != 0 || windows[1].Index != 1 || !windows[1].Active {
		t.Fatalf("windows after add = %#v, want index 0 inactive and index 1 active", windows)
	}

	if err := backend.SelectWindow(ctx, windows[0].ID); err != nil {
		t.Fatalf("SelectWindow: %v", err)
	}
	windows, err = backend.ListWindows(ctx)
	if err != nil {
		t.Fatalf("ListWindows after select: %v", err)
	}
	if len(windows) != 2 || !windows[0].Active || windows[1].Active {
		t.Fatalf("windows after select = %#v, want index 0 active", windows)
	}
}
