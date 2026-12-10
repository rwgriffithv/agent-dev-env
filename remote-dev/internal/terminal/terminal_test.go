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
  has-session) exit "${HAS_EXIT:-0}" ;;
  kill-session) printf '%s' "${KILL_STDERR:-}" >&2; exit "${KILL_EXIT:-0}" ;;
  list-windows) cat "${LIST_OUTPUT:-/dev/null}"; printf '%s' "${LIST_STDERR:-}" >&2; exit "${LIST_EXIT:-0}" ;;
  new-session) printf '%s' "${NEW_STDERR:-}" >&2; exit "${NEW_EXIT:-0}" ;;
  new-window) printf '%s' "${NEW_STDERR:-}" >&2; exit "${NEW_EXIT:-0}" ;;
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
		killExit   string
		killStderr string
		wantErr    bool
		wantKill   bool
	}{
		{"missing session", "1", "0", "", false, false},
		{"success", "0", "0", "", false, true},
		{"session gone between checks", "0", "1", "No such session: remote-dev", false, true},
		{"real failure", "0", "1", "permission denied", true, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			logPath := installFakeTmux(t)
			t.Setenv("HAS_EXIT", testCase.hasExit)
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
	calls := readCalls(t, logPath)
	want := "new-window -t =remote-dev -c " + workdir + " -- bash -l"
	if !strings.Contains(calls, want) {
		t.Fatalf("new-window call = %q, want %q", calls, want)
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
	want := "new-session -d -s remote-dev -c " + workdir + " -- bash -l"
	if !strings.Contains(calls, want) {
		t.Fatalf("new-session call = %q, want %q", calls, want)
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

func TestShellSessionWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed in this environment")
	}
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

	if _, err := session.Write([]byte("printf 'REMOTE_DEV_MARKER\\r'\r")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	result := make(chan bool, 1)
	go func() {
		buffer := make([]byte, 4096)
		accumulated := []byte{}
		for {
			count, readErr := session.Read(buffer)
			if count > 0 {
				accumulated = append(accumulated, buffer[:count]...)
				if bytes.Contains(accumulated, []byte("REMOTE_DEV_MARKER")) {
					result <- true
					return
				}
			}
			if readErr != nil {
				result <- false
				return
			}
		}
	}()
	select {
	case found := <-result:
		if !found {
			t.Fatal("marker was not printed by the shell")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for shell output")
	}
}

func TestTabsWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed in this environment")
	}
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
