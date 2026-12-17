package web

import (
	"os/exec"
	"testing"
)

// runNodeTest runs a committed, dependency-free Node test file. It skips when
// Node is unavailable so the Go suite still works in minimal environments; CI
// and the devcontainer provide Node.
func runNodeTest(t *testing.T, file string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	output, err := exec.Command(node, "--test", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", file, err, output)
	}
}

// TestVoiceTextScript covers the pure speech-text helper.
func TestVoiceTextScript(t *testing.T) {
	runNodeTest(t, "testdata/voice-text.test.js")
}

// TestVoiceScript covers the generic voice runtime and source lifecycle.
func TestVoiceScript(t *testing.T) {
	runNodeTest(t, "testdata/voice.test.js")
}

// TestOpenCodeVoiceScript covers the OpenCode voice adapter and helpers.
func TestOpenCodeVoiceScript(t *testing.T) {
	runNodeTest(t, "testdata/opencode-voice.test.js")
}

// TestClientLogicScript covers the pure terminal input/buffer helpers.
func TestClientLogicScript(t *testing.T) {
	runNodeTest(t, "testdata/client-logic.test.js")
}
