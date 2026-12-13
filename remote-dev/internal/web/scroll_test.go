package web

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"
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

	publisher.armReady(true, true)
	if !publisher.publish(false, false) {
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
	publisher.armReady(true, true)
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
		done <- publisher.publish(false, false)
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
	if !publisher.publish(false, false) {
		t.Fatal("publish after draining the queue failed")
	}
	if pane := readPaneMessage(t, writer); pane.Type != "pane" || pane.Alternate || pane.Mouse {
		t.Fatalf("pane = %#v", pane)
	}
}

func TestPanePublisherStopsWhenWriterIsClosed(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	publisher := newPanePublisher(writer)
	publisher.armReady(true, true)
	writer.closeWith("test_close", websocket.StatusNormalClosure, "test")

	if publisher.publish(false, false) {
		t.Fatal("publish succeeded after the writer closed")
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
