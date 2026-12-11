package web

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// blockingConn never completes the close handshake until the test releases it,
// simulating a phone that changed networks and left a zombie socket.
type blockingConn struct {
	release chan struct{}
	closed  chan websocket.StatusCode
}

func newBlockingConn() *blockingConn {
	return &blockingConn{
		release: make(chan struct{}),
		closed:  make(chan websocket.StatusCode, 1),
	}
}

func (c *blockingConn) Write(context.Context, websocket.MessageType, []byte) error { return nil }

func (c *blockingConn) Close(code websocket.StatusCode, _ string) error {
	<-c.release
	c.closed <- code
	return nil
}

// noopConn implements wsConn without blocking.
type noopConn struct {
	mu   sync.Mutex
	code websocket.StatusCode
}

func (c *noopConn) Write(context.Context, websocket.MessageType, []byte) error { return nil }

func (c *noopConn) Close(code websocket.StatusCode, _ string) error {
	c.mu.Lock()
	c.code = code
	c.mu.Unlock()
	return nil
}

func TestWriterCloseDoesNotBlockOnHandshake(t *testing.T) {
	conn := newBlockingConn()
	writer := newWSWriter(conn)
	go writer.run()

	start := time.Now()
	writer.closeWith("replaced", closeReplaced, "replaced by a newer connection")
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("closeWith blocked for %v; replacement must not wait for the close handshake", elapsed)
	}
	select {
	case <-writer.finished():
	case <-time.After(time.Second):
		t.Fatal("writer was not marked finished")
	}

	close(conn.release)
	select {
	case code := <-conn.closed:
		if code != closeReplaced {
			t.Fatalf("close code = %v, want %v", code, closeReplaced)
		}
	case <-time.After(time.Second):
		t.Fatal("close handshake was never attempted")
	}
}

// A full output queue must throttle the producer rather than close the socket
// or drop data, and a close must release the blocked producer. This is the
// terminal-equivalent backpressure that keeps a slow mobile renderer from
// accumulating an unbounded backlog.
func TestWriterSendBlocksWhenQueueIsFull(t *testing.T) {
	writer := newWSWriter(&noopConn{})

	for index := 0; index < wsOutputQueue; index++ {
		if !writer.send(websocket.MessageBinary, []byte("x")) {
			t.Fatalf("send %d failed before the queue was full", index)
		}
	}

	blocked := make(chan bool, 1)
	go func() {
		blocked <- writer.send(websocket.MessageBinary, []byte("blocked"))
	}()

	select {
	case <-blocked:
		t.Fatal("send returned while the output queue was full")
	case <-time.After(50 * time.Millisecond):
	}

	writer.closeWith("test_close", websocket.StatusNormalClosure, "test")
	select {
	case ok := <-blocked:
		if ok {
			t.Fatal("blocked send reported success after the writer closed")
		}
	case <-time.After(time.Second):
		t.Fatal("blocked send was not released by the close")
	}
}

func TestCloseInfoKeepsFirstCause(t *testing.T) {
	writer := newWSWriter(&noopConn{})
	writer.closeWith("idle", closeIdleTimeout, "idle timeout")
	writer.closeWith("client_close", websocket.StatusNormalClosure, "client closed")

	cause, code, _ := writer.closeState()
	if cause != "idle" || code != closeIdleTimeout {
		t.Fatalf("close info = %q/%v, want idle/%v", cause, code, closeIdleTimeout)
	}
}

func TestClientCloseCodeDistinguishesTransportLoss(t *testing.T) {
	if got := clientCloseCode(errors.New("broken pipe")); got != -1 {
		t.Fatalf("transport error code = %d, want -1", got)
	}
	if got := clientCloseCode(websocket.CloseError{Code: websocket.StatusGoingAway, Reason: "away"}); got != websocket.StatusGoingAway {
		t.Fatalf("peer close code = %d, want %d", got, websocket.StatusGoingAway)
	}
}

func TestCloseHandshakeUsesNormalCodeForAbnormalTransport(t *testing.T) {
	conn := &noopConn{}
	writer := newWSWriter(conn)
	go writer.run()

	// -1 is the sentinel for "the transport died without a close frame". The
	// log keeps it, but the wire close must use a valid code.
	writer.closeWith("client_close", websocket.StatusCode(-1), "client closed")
	select {
	case <-writer.finished():
	case <-time.After(time.Second):
		t.Fatal("writer was not marked finished")
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		conn.mu.Lock()
		got := conn.code
		conn.mu.Unlock()
		if got != 0 {
			if got != websocket.StatusNormalClosure {
				t.Fatalf("wire close code = %d, want %d", got, websocket.StatusNormalClosure)
			}
			if _, logged, _ := writer.closeState(); logged != websocket.StatusCode(-1) {
				t.Fatalf("logged code = %d, want -1", logged)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("close handshake did not run")
}

func TestClientIPTrustsOnlyTheEdgeHeaderFromPrivatePeers(t *testing.T) {
	cases := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		want       string
	}{
		{"private peer with edge header", "172.18.0.4:1234", map[string]string{"CF-Connecting-IP": "203.0.113.7"}, "203.0.113.7"},
		{"private peer without header", "172.18.0.4:1234", nil, "172.18.0.4"},
		{"invalid edge header falls back to peer", "172.18.0.4:1234", map[string]string{"CF-Connecting-IP": "not-an-ip"}, "172.18.0.4"},
		{"public peer cannot assert the header", "203.0.113.9:5555", map[string]string{"CF-Connecting-IP": "198.51.100.2"}, "203.0.113.9"},
		{"X-Client-IP is never read", "172.18.0.4:1234", map[string]string{"X-Client-IP": "198.51.100.9"}, "172.18.0.4"},
	}
	for _, testCase := range cases {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = testCase.remoteAddr
		for name, value := range testCase.headers {
			request.Header.Set(name, value)
		}
		if got := ClientIP(request); got != testCase.want {
			t.Errorf("%s: ClientIP = %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

func TestSessionStatusEndpoint(t *testing.T) {
	server, _ := newTestServer(t)

	response, err := http.Get(server.URL + "/api/session/status")
	if err != nil {
		t.Fatalf("GET /api/session/status: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", response.StatusCode)
	}

	request, _ := http.NewRequest(http.MethodGet, server.URL+"/api/session/status", nil)
	request.AddCookie(&http.Cookie{Name: "__Host-rd_session", Value: "session-1"})
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("authenticated GET /api/session/status: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authenticated status = %d, want 200", response.StatusCode)
	}
}

// syncBuffer collects slog output while the server writes from other
// goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestTerminalCloseIsLoggedWithCause(t *testing.T) {
	var logs syncBuffer
	server, _ := newTestServerWithOptions(t, testAuthServer(t).URL, 0, slog.New(slog.NewTextHandler(&logs, nil)))
	conn, _, cancel := openTestSocket(t, server.URL)
	defer cancel()

	if err := conn.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatalf("close: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(logs.String(), "cause=client_close") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("terminal close cause was not logged; logs:\n%s", logs.String())
}
