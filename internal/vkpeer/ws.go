package vkpeer

import (
	"fmt"
	"sync"

	"github.com/gorilla/websocket"
)

// wsTransport carries vchat JSON messages as WebSocket frames. VK's ws2
// endpoint is the documented fallback when WebTransport is unavailable; each
// signaling message is one text/binary frame (no WT length prefix).
type wsTransport struct {
	conn *websocket.Conn
	msgs chan []byte

	closeOnce sync.Once
	writeMu   sync.Mutex
}

func newWSTransport(conn *websocket.Conn) *wsTransport {
	t := &wsTransport{conn: conn, msgs: make(chan []byte, 32)}
	go t.readLoop()
	return t
}

func (t *wsTransport) Send(b []byte) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return t.conn.WriteMessage(websocket.TextMessage, b)
}

func (t *wsTransport) Messages() <-chan []byte { return t.msgs }

func (t *wsTransport) Close() error {
	var err error
	t.closeOnce.Do(func() {
		err = t.conn.Close()
	})
	return err
}

func (t *wsTransport) readLoop() {
	defer close(t.msgs)
	for {
		_, raw, err := t.conn.ReadMessage()
		if err != nil {
			return
		}
		t.msgs <- raw
	}
}

func dialWS(signalingURL string) (*wsTransport, error) {
	conn, _, err := websocket.DefaultDialer.Dial(signalingURL, nil)
	if err != nil {
		return nil, fmt.Errorf("vkpeer: dial ws: %w", err)
	}
	return newWSTransport(conn), nil
}
