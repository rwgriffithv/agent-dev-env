package web

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/terminal"
)

func readPaneMessage(t *testing.T, writer *wsWriter) paneStateMessage {
	t.Helper()
	select {
	case message := <-writer.ch:
		if message.typ != websocket.MessageText {
			t.Fatalf("message type = %v, want text", message.typ)
		}
		var payload paneStateMessage
		if err := json.Unmarshal(message.data, &payload); err != nil {
			t.Fatalf("decode pane message: %v", err)
		}
		return payload
	case <-time.After(time.Second):
		t.Fatal("pane message was not queued")
		return paneStateMessage{}
	}
}

func TestPanePublisherOrdersReadyBeforePendingPane(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)

	publisher.armReady(paneFlags{Alternate: true, Mouse: true})
	if !publisher.publish(paneFlags{}) {
		t.Fatal("publish while ready was pending failed")
	}
	if len(writer.ch) != 0 {
		t.Fatalf("pane was queued before ready: %d messages", len(writer.ch))
	}
	if !publisher.sendReady() {
		t.Fatal("sendReady failed")
	}

	ready := readPaneMessage(t, writer)
	if ready.Type != "ready" || !ready.Alternate || !ready.Mouse {
		t.Fatalf("ready = %#v", ready)
	}
	pane := readPaneMessage(t, writer)
	if pane.Type != "pane" || pane.Alternate || pane.Mouse {
		t.Fatalf("pane = %#v", pane)
	}
}

func TestPanePublisherDropsWhenQueueIsFullWithoutBlocking(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	publisher.armReady(paneFlags{Alternate: true, Mouse: true})
	if !publisher.sendReady() {
		t.Fatal("sendReady failed")
	}
	if ready := readPaneMessage(t, writer); ready.Type != "ready" {
		t.Fatalf("ready = %#v", ready)
	}

	for index := 0; index < wsOutputQueue; index++ {
		writer.ch <- wsMessage{typ: websocket.MessageText, data: []byte("x")}
	}

	done := make(chan bool, 1)
	go func() {
		done <- publisher.publish(paneFlags{})
	}()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("publish reported a closed writer while the queue was full")
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("publish blocked on a full output queue")
	}

	// The dropped frame must not be recorded as sent: the next attempt still
	// tries to queue the changed state once capacity returns.
	for index := 0; index < wsOutputQueue; index++ {
		<-writer.ch
	}
	if !publisher.publish(paneFlags{}) {
		t.Fatal("publish after draining the queue failed")
	}
	if pane := readPaneMessage(t, writer); pane.Type != "pane" || pane.Alternate || pane.Mouse {
		t.Fatalf("pane = %#v", pane)
	}
}

func TestPanePublisherStopsWhenWriterIsClosed(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	publisher.armReady(paneFlags{Alternate: true, Mouse: true})
	writer.closeWith("test_close", websocket.StatusNormalClosure, "test")

	if publisher.publish(paneFlags{}) {
		t.Fatal("publish succeeded after the writer closed")
	}
}

func TestIsOpenCodeCommand(t *testing.T) {
	cases := map[string]bool{
		"opencode":                true,
		" OpenCode ":              true,
		"/usr/local/bin/opencode": true,
		"opencode.exe":            true,
		"C:\\tools\\opencode.exe": true,
		"":                        false,
		"bash":                    false,
		"node":                    false,
		"opencode-helper":         false,
		"myopencode":              false,
		"opencode --some-flag":    false,
	}
	for command, want := range cases {
		if got := isOpenCodeCommand(command); got != want {
			t.Errorf("isOpenCodeCommand(%q) = %v, want %v", command, got, want)
		}
	}
}

func TestPanePublisherPublishesOpenCodeOnlyChange(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	publisher.armReady(paneFlags{Alternate: true, Mouse: true, OpenCode: true})
	if !publisher.sendReady() {
		t.Fatal("sendReady failed")
	}
	if ready := readPaneMessage(t, writer); ready.Type != "ready" || !ready.Opencode {
		t.Fatalf("ready = %#v", ready)
	}

	if !publisher.publish(paneFlags{Alternate: true, Mouse: true}) {
		t.Fatal("opencode-only publish failed")
	}
	pane := readPaneMessage(t, writer)
	if pane.Type != "pane" || pane.Opencode || !pane.Alternate || !pane.Mouse {
		t.Fatalf("pane = %#v", pane)
	}
}

func TestPanePublisherSuppressesDuplicateFlags(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	flags := paneFlags{Alternate: true, Mouse: true, OpenCode: true}
	publisher.armReady(flags)
	if !publisher.sendReady() {
		t.Fatal("sendReady failed")
	}
	_ = readPaneMessage(t, writer)

	if !publisher.publish(flags) {
		t.Fatal("duplicate publish failed")
	}
	if len(writer.ch) != 0 {
		t.Fatalf("duplicate state was queued: %d messages", len(writer.ch))
	}
}

func TestPanePublisherClearOpenCodeKeepsOtherFlags(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	publisher.armReady(paneFlags{Alternate: true, Mouse: true, OpenCode: true})
	if !publisher.sendReady() {
		t.Fatal("sendReady failed")
	}
	_ = readPaneMessage(t, writer)

	if !publisher.clearOpenCode() {
		t.Fatal("clearOpenCode failed")
	}
	pane := readPaneMessage(t, writer)
	if pane.Type != "pane" || pane.Opencode || !pane.Alternate || !pane.Mouse {
		t.Fatalf("pane = %#v", pane)
	}
}

func TestPanePublisherKeepsOpenCodePendingUntilReady(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	publisher.armReady(paneFlags{Alternate: true, Mouse: true})
	if !publisher.publish(paneFlags{Alternate: true, Mouse: true, OpenCode: true}) {
		t.Fatal("publish while ready was pending failed")
	}
	if !publisher.sendReady() {
		t.Fatal("sendReady failed")
	}
	if ready := readPaneMessage(t, writer); ready.Type != "ready" || ready.Opencode {
		t.Fatalf("ready = %#v", ready)
	}
	pane := readPaneMessage(t, writer)
	if pane.Type != "pane" || !pane.Opencode {
		t.Fatalf("pane = %#v", pane)
	}
}

func TestPanePublisherRetriesDroppedOpenCodeChange(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	publisher.armReady(paneFlags{Alternate: true, Mouse: true, OpenCode: true})
	if !publisher.sendReady() {
		t.Fatal("sendReady failed")
	}
	_ = readPaneMessage(t, writer)

	for index := 0; index < wsOutputQueue; index++ {
		writer.ch <- wsMessage{typ: websocket.MessageText, data: []byte("x")}
	}
	if !publisher.publish(paneFlags{Alternate: true, Mouse: true}) {
		t.Fatal("publish with a full queue failed")
	}
	for index := 0; index < wsOutputQueue; index++ {
		<-writer.ch
	}
	if !publisher.publish(paneFlags{Alternate: true, Mouse: true}) {
		t.Fatal("publish after draining the queue failed")
	}
	pane := readPaneMessage(t, writer)
	if pane.Type != "pane" || pane.Opencode {
		t.Fatalf("pane = %#v", pane)
	}
}

func TestRefreshPaneFailureClearsOpenCode(t *testing.T) {
	server, backend, _ := newTestServerInstance(t, testAuthServer(t).URL, 0, nil)
	writer := newWSWriter(&noopConn{})
	server.hub.register(writer)
	controller := server.registerController(writer)

	backend.mu.Lock()
	backend.paneState = terminal.PaneState{ID: "%1", Alternate: true, Mouse: true, Command: "opencode"}
	backend.mu.Unlock()
	server.paneMu.Lock()
	controller.refreshPaneLockedNoLock(context.Background())
	server.paneMu.Unlock()
	if pane := readPaneMessage(t, writer); !pane.Opencode {
		t.Fatalf("pane = %#v, want opencode", pane)
	}

	backend.mu.Lock()
	backend.paneErr = errors.New("tmux query failed")
	backend.mu.Unlock()
	server.paneMu.Lock()
	controller.refreshPaneLockedNoLock(context.Background())
	server.paneMu.Unlock()
	pane := readPaneMessage(t, writer)
	if pane.Opencode || !pane.Alternate || !pane.Mouse {
		t.Fatalf("pane after failed refresh = %#v, want preserved mode with opencode false", pane)
	}
}

func TestFinishTabSwitchFailureClearsOpenCode(t *testing.T) {
	server, backend, _ := newTestServerInstance(t, testAuthServer(t).URL, 0, nil)
	writer := newWSWriter(&noopConn{})
	server.hub.register(writer)
	controller := server.registerController(writer)

	backend.mu.Lock()
	backend.paneState = terminal.PaneState{ID: "%1", Alternate: true, Mouse: true, Command: "opencode"}
	backend.mu.Unlock()
	server.paneMu.Lock()
	controller.refreshPaneLockedNoLock(context.Background())
	server.paneMu.Unlock()
	if pane := readPaneMessage(t, writer); !pane.Opencode {
		t.Fatalf("pane = %#v, want opencode", pane)
	}

	backend.mu.Lock()
	backend.paneErr = errors.New("tmux query failed")
	backend.mu.Unlock()
	server.paneMu.Lock()
	_ = server.finishTabSwitch(context.Background())
	server.paneMu.Unlock()
	if pane := readPaneMessage(t, writer); pane.Opencode {
		t.Fatalf("pane after failed tab switch = %#v, want opencode false", pane)
	}
}

func TestScrollEndLeavesManualCopyMode(t *testing.T) {
	server, backend, _ := newTestServerInstance(t, testAuthServer(t).URL, 0, nil)
	writer := newWSWriter(&noopConn{})
	server.hub.register(writer)
	controller := server.registerController(writer)
	server.paneMu.Lock()
	controller.pane.InMode = true
	controller.cachePaneID = "%1"
	server.paneMu.Unlock()

	controller.scrollEnd(context.Background())
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if len(backend.cancelCalls) != 0 || backend.cleanupCalls != 0 {
		t.Fatalf("manual copy mode was touched: cancel=%#v cleanup=%d",
			backend.cancelCalls, backend.cleanupCalls)
	}
}

func TestWriteKeyLeavesManualCopyMode(t *testing.T) {
	server, backend, _ := newTestServerInstance(t, testAuthServer(t).URL, 0, nil)
	writer := newWSWriter(&noopConn{})
	server.hub.register(writer)
	controller := server.registerController(writer)
	session := newFakeSession()
	controller.term = session
	server.paneMu.Lock()
	controller.pane.InMode = true
	controller.cachePaneID = "%1"
	server.paneMu.Unlock()

	if err := controller.writeKey(context.Background(), []byte("x")); err != nil {
		t.Fatalf("writeKey: %v", err)
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if len(backend.cancelCalls) != 0 {
		t.Fatalf("manual copy mode was touched: cancel=%#v", backend.cancelCalls)
	}
	select {
	case input := <-session.input:
		if string(input) != "x" {
			t.Fatalf("input = %q", input)
		}
	default:
		t.Fatal("key was not written")
	}
}

func TestCloseCreatesCleanupContextAfterPaneLock(t *testing.T) {
	server, backend, _ := newTestServerInstance(t, testAuthServer(t).URL, 0, nil)
	backend.cleanupCtx = make(chan error, 1)
	writer := newWSWriter(&noopConn{})
	controller := newScrollController(server, writer, server.sessionGeneration)

	server.paneMu.Lock()
	done := make(chan struct{})
	go func() {
		controller.close()
		close(done)
	}()
	// Wait past the watcher and cleanup budgets while holding the lock. The
	// cleanup context must be created after the lock wait, not before it.
	time.Sleep(watcherStopBudget + closeCancelBudget + 100*time.Millisecond)
	server.paneMu.Unlock()

	select {
	case err := <-backend.cleanupCtx:
		if err != nil {
			t.Fatalf("cleanup context was already expired: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cleanup did not run")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("close did not finish")
	}
}
