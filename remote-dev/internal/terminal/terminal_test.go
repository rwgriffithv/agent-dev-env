package terminal

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseTarget(t *testing.T) {
	if _, err := ParseTarget("shell"); err != nil {
		t.Fatalf("shell: %v", err)
	}
	if _, err := ParseTarget("opencode"); err != nil {
		t.Fatalf("opencode: %v", err)
	}
	for _, raw := range []string{"", "bash", "; rm -rf /", "SHELL"} {
		if _, err := ParseTarget(raw); err == nil {
			t.Errorf("ParseTarget(%q) should fail", raw)
		}
	}
}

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

func TestOpenCodeWindowDetection(t *testing.T) {
	cases := []struct {
		current string
		start   string
		want    bool
	}{
		{"opencode", "opencode", true},
		{"node", "/usr/local/bin/opencode", true},
		{"opencode", "", true},
		{"bash", "bash -lc opencode", false},
		{"vim", "vim opencode", false},
		{"bash", "bash", false},
		{"", "", false},
	}
	for _, testCase := range cases {
		if got := isOpenCodeWindow(testCase.current, testCase.start); got != testCase.want {
			t.Errorf("isOpenCodeWindow(%q, %q) = %v, want %v", testCase.current, testCase.start, got, testCase.want)
		}
	}
}

const fakeTmuxScript = `#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >> "$TMUX_LOG"
case "${1:-}" in
  has-session) exit "${HAS_EXIT:-0}" ;;
  kill-session) printf '%s' "${KILL_STDERR:-}" >&2; exit "${KILL_EXIT:-0}" ;;
  list-windows) cat "${LIST_OUTPUT:-/dev/null}"; exit "${LIST_EXIT:-0}" ;;
  new-window) exit "${NEW_EXIT:-0}" ;;
  select-window) exit "${SELECT_EXIT:-0}" ;;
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
		{"exited between checks", "0", "1", "can't find session: remote-dev", false, true},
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

func TestOpenWindowRejectsUnknownTarget(t *testing.T) {
	backend := NewBackend(t.TempDir(), "remote-dev")
	if err := backend.OpenWindow(context.Background(), TargetShell); err == nil {
		t.Fatal("expected unknown target error")
	}
}

func TestOpenWindowMissingOpenCode(t *testing.T) {
	backend := NewBackend(t.TempDir(), "remote-dev")
	backend.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	if err := backend.OpenWindow(context.Background(), TargetOpenCode); err == nil {
		t.Fatal("expected missing opencode error")
	}
}

func TestOpenWindow(t *testing.T) {
	cases := []struct {
		name       string
		listOutput string
		wantErr    bool
		wantCreate bool
	}{
		{"creates when absent", "", false, true},
		{"reuses opencode window", "opencode\topencode\topencode\n", false, false},
		{"rejects unrelated window", "opencode\tvim\tvim opencode\n", true, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			logPath := installFakeTmux(t)
			listPath := filepath.Join(t.TempDir(), "windows.txt")
			if err := os.WriteFile(listPath, []byte(testCase.listOutput), 0o600); err != nil {
				t.Fatalf("write list output: %v", err)
			}
			t.Setenv("LIST_OUTPUT", listPath)

			backend := NewBackend(t.TempDir(), "remote-dev")
			backend.LookPath = func(name string) (string, error) {
				if name == "opencode" {
					return "/usr/local/bin/opencode", nil
				}
				return "", exec.ErrNotFound
			}
			err := backend.OpenWindow(context.Background(), TargetOpenCode)
			if (err != nil) != testCase.wantErr {
				t.Fatalf("OpenWindow error = %v, wantErr %v", err, testCase.wantErr)
			}
			calls := readCalls(t, logPath)
			if strings.Contains(calls, "new-window") != testCase.wantCreate {
				t.Fatalf("new-window called = %v, want %v; calls: %q", strings.Contains(calls, "new-window"), testCase.wantCreate, calls)
			}
			if !testCase.wantErr && !strings.Contains(calls, "select-window") {
				t.Fatalf("select-window was not called; calls: %q", calls)
			}
		})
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
	session, err := backend.Start(ctx, TargetShell, 80, 24)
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
