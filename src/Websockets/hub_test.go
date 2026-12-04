package Websockets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// dialPair returns the server and client ends of a real WebSocket connection.
func dialPair(t *testing.T) (server, client *websocket.Conn) {
	t.Helper()
	serverConn := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		serverConn <- c
	}))
	t.Cleanup(srv.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return <-serverConn, client
}

// waitClosed fails unless the peer of client closes the connection within a second.
func waitClosed(t *testing.T, client *websocket.Conn) {
	t.Helper()
	client.SetReadDeadline(time.Now().Add(time.Second))
	for {
		if _, _, err := client.ReadMessage(); err != nil {
			if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
				t.Fatal("the hub did not close the connection")
			}
			return
		}
	}
}

func TestHubRun_StopClosesConnectionsAndReleasesCallers(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		hub.Run(ctx)
		close(stopped)
	}()

	serverConn, clientConn := dialPair(t)
	c := &Client{Hub: hub, Conn: serverConn, Send: make(chan interface{}, 4), UserID: 5}
	hub.Register(c)
	for deadline := time.Now().Add(time.Second); !hub.IsUserConnected(5); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("client not registered")
		}
	}

	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
	waitClosed(t, clientConn)

	released := make(chan struct{})
	go func() {
		hub.Unregister(c) // the read loop's cleanup still calls this
		late, lateClient := dialPair(t)
		hub.Register(&Client{Hub: hub, Conn: late, Send: make(chan interface{}, 1), UserID: 6})
		waitClosed(t, lateClient)
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("Register or Unregister blocked after the hub stopped")
	}
}
