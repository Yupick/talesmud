package mudserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/talesmud/talesmud/pkg/entities"
)

// wsHeartbeatHarness runs a real HandleConnections endpoint with short
// heartbeat periods so ping/pong and read-deadline behaviour is testable in
// milliseconds instead of the production 54s/90s.
type wsHeartbeatHarness struct {
	srv  *server
	user *entities.User
	url  string
}

func newWSHeartbeatHarness(t *testing.T, pongWait, pingPeriod time.Duration) *wsHeartbeatHarness {
	t.Helper()
	srv, _, user := newTestMud(t)
	srv.wsPongWait = pongWait
	srv.wsPingPeriod = pingPeriod

	// Game.Run is not started here: drain the connect/disconnect channels so
	// the read loop can finish instead of blocking on OnUserQuit.
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case <-srv.Game.OnUserQuit:
			case <-srv.Game.OnUserJoined:
			case <-stop:
				return
			}
		}
	}()

	router := gin.New()
	router.GET("/ws", func(c *gin.Context) {
		c.Set("user", user)
		srv.HandleConnections(c)
	})
	httpSrv := httptest.NewServer(router)
	t.Cleanup(httpSrv.Close)

	return &wsHeartbeatHarness{
		srv:  srv,
		user: user,
		url:  "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/ws",
	}
}

func (h *wsHeartbeatHarness) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(h.url, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func (h *wsHeartbeatHarness) waitDetached(t *testing.T, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if _, ok := h.srv.Clients.Get(h.user.ID); !ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("server never detached the session")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestWebsocketHeartbeatKeepsPongingPeerAlive verifies the real RFC6455
// heartbeat: the transport sends control pings, the peer answers pong, and
// each pong renews the server read deadline. The connection must stay alive
// well past pongWait with no application traffic.
func TestWebsocketHeartbeatKeepsPongingPeerAlive(t *testing.T) {
	const pongWait = 250 * time.Millisecond
	h := newWSHeartbeatHarness(t, pongWait, 40*time.Millisecond)
	ws := h.dial(t)

	var pings atomic.Int32
	ws.SetPingHandler(func(appData string) error {
		pings.Add(1)
		return ws.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(time.Second))
	})

	readDone := make(chan error, 1)
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				readDone <- err
				return
			}
		}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for pings.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("received %d control ping(s), want at least 3", pings.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Three full read-deadline windows pass, kept alive only by pongs.
	time.Sleep(3 * pongWait)

	if _, ok := h.srv.Clients.Get(h.user.ID); !ok {
		t.Fatal("peer was disconnected despite answering every control ping")
	}
	select {
	case err := <-readDone:
		t.Fatalf("client read loop ended while the peer was alive: %v", err)
	default:
	}

	_ = ws.Close()
	h.waitDetached(t, 3*time.Second)
}

// TestWebsocketActiveTrafficRenewsReadDeadline covers a client that keeps
// sending application data but never answers control pings. Gorilla only
// auto-pongs while ReadMessage runs, so this peer deliberately never reads.
// Each successful ReadJSON on the server must renew the read deadline, keeping
// the session attached well past 3x pongWait.
func TestWebsocketActiveTrafficRenewsReadDeadline(t *testing.T) {
	const pongWait = 150 * time.Millisecond
	h := newWSHeartbeatHarness(t, pongWait, 30*time.Millisecond)
	ws := h.dial(t)

	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		ticker := time.NewTicker(45 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				// "hello" is consumed before command dispatch, so it never
				// saturates OnMessageReceived.
				if err := ws.WriteJSON(map[string]string{"type": "hello"}); err != nil {
					return
				}
			}
		}
	}()

	time.Sleep(4 * pongWait) // >3x the pongWait deadline window

	if _, ok := h.srv.Clients.Get(h.user.ID); !ok {
		close(stop)
		t.Fatal("active client that sends data but no pongs was detached")
	}
	close(stop)
	<-writerDone

	_ = ws.Close()
	h.waitDetached(t, 3*time.Second)
}

// TestWebsocketClientPingRenewsReadDeadline covers the other liveness proof:
// a peer that sends control pings. The server's SetPingHandler replies with a
// pong and renews the read deadline, so the session survives without pongs.
func TestWebsocketClientPingRenewsReadDeadline(t *testing.T) {
	const pongWait = 150 * time.Millisecond
	h := newWSHeartbeatHarness(t, pongWait, 30*time.Millisecond)
	ws := h.dial(t)

	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		ticker := time.NewTicker(45 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if err := ws.WriteControl(websocket.PingMessage, []byte("keepalive"), time.Now().Add(time.Second)); err != nil {
					return
				}
			}
		}
	}()

	time.Sleep(4 * pongWait)

	if _, ok := h.srv.Clients.Get(h.user.ID); !ok {
		close(stop)
		t.Fatal("client sending control pings was detached")
	}
	close(stop)
	<-writerDone

	_ = ws.Close()
	h.waitDetached(t, 3*time.Second)
}

// TestWebsocketSilentPeerClosedByReadDeadline is the zombie case: the peer
// connects but never reads, so it never sees a ping and never sends a pong.
// The server read deadline must expire, run the normal detach path and stop
// the transport writeLoop without leaking it.
func TestWebsocketSilentPeerClosedByReadDeadline(t *testing.T) {
	baselineLoops := countWriteLoops()
	h := newWSHeartbeatHarness(t, 150*time.Millisecond, 30*time.Millisecond)
	ws := h.dial(t)

	// Deliberately do not read: gorilla can only auto-pong while ReadMessage
	// is running, so this peer stays silent.
	h.waitDetached(t, 3*time.Second)

	// The server has closed the socket; drain any buffered frame, then the
	// read must fail instead of hanging.
	_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			break
		}
	}

	deadline := time.Now().Add(3 * time.Second)
	for countWriteLoops() > baselineLoops {
		if time.Now().After(deadline) {
			t.Fatalf("writeLoop leaked after read-deadline close: %d (baseline %d)",
				countWriteLoops(), baselineLoops)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestWSTransportHeartbeatCloseIsIdempotent checks the transport-level close
// path while the ping ticker is running: repeated Close must not panic, sends
// after close must fail fast, and the single writeLoop goroutine must exit.
func TestWSTransportHeartbeatCloseIsIdempotent(t *testing.T) {
	baselineLoops := countWriteLoops()
	peerDone := make(chan struct{})
	upgraded := make(chan *websocket.Conn, 1)
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		upgraded <- peer
		defer close(peerDone)
		for {
			if _, _, err := peer.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(httpSrv.Close)

	ws := dialWS(t, httpSrv.URL)
	select {
	case <-upgraded:
	case <-time.After(5 * time.Second):
		t.Fatal("peer never upgraded")
	}

	tr := newWSTransportConfig(ws, "heartbeat-peer", 200*time.Millisecond, 20*time.Millisecond)
	t.Cleanup(func() { tr.Close(0, "") })

	// Let a few heartbeat ticks fire while the peer reads.
	time.Sleep(80 * time.Millisecond)

	tr.Close(0, "")
	tr.Close(0, "")
	if err := tr.Send("after-close"); err == nil {
		t.Fatal("Send after Close must report an error")
	}

	select {
	case <-peerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("peer socket stayed open after Close")
	}

	deadline := time.Now().Add(3 * time.Second)
	for countWriteLoops() > baselineLoops {
		if time.Now().After(deadline) {
			t.Fatalf("writeLoop leaked after idempotent Close: %d (baseline %d)",
				countWriteLoops(), baselineLoops)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
