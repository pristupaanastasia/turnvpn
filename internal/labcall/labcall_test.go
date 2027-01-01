package labcall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

func TestSignalingURL(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:8080":    "ws://127.0.0.1:8080/ws",
		"https://lab.example/":     "wss://lab.example/ws",
		"ws://127.0.0.1:8081":      "ws://127.0.0.1:8081/ws",
		"ws://127.0.0.1:8080/ws":   "ws://127.0.0.1:8080/ws",
		"wss://lab.example/ws":     "wss://lab.example/ws",
		"http://127.0.0.1:8080/ws": "ws://127.0.0.1:8080/ws",
	}
	for in, want := range cases {
		got, err := SignalingURL(in)
		if err != nil {
			t.Errorf("SignalingURL(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("SignalingURL(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := SignalingURL(""); err == nil {
		t.Error("empty URL should fail")
	}
	if _, err := SignalingURL("ftp://x"); err == nil {
		t.Error("ftp URL should fail")
	}
}

func TestTURNCredsPicksUDPTurn(t *testing.T) {
	ice := &iceBlock{ICEServers: []iceServer{{
		URLs: []string{
			"turns:203.0.113.9:5349?transport=tcp",
			"turn:203.0.113.9:3478?transport=udp",
		},
		Username:   "1:lab:abcd",
		Credential: "secret",
	}}}
	user, pass, addr, err := TURNCreds(ice)
	if err != nil {
		t.Fatal(err)
	}
	if user != "1:lab:abcd" || pass != "secret" || addr != "203.0.113.9:3478" {
		t.Fatalf("got %s %s %s", user, pass, addr)
	}
}

func TestTURNCredsRejectsEmpty(t *testing.T) {
	if _, _, _, err := TURNCreds(nil); err == nil {
		t.Error("nil ice should fail")
	}
	if _, _, _, err := TURNCreds(&iceBlock{}); err == nil {
		t.Error("empty ice should fail")
	}
}

func TestLiveTurnlabSignaling(t *testing.T) {
	url := strings.TrimSpace(os.Getenv("LABCALL_LIVE_URL"))
	if url == "" {
		t.Skip("LABCALL_LIVE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	a, err := Join(ctx, Config{URL: url, Room: "lab", Name: "alice", ForceRelay: false, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Join(ctx, Config{URL: url, Room: "lab", Name: "turnvpn", ForceRelay: false, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if a.connectedTo(b.PeerID()) && b.connectedTo(a.PeerID()) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("live peers did not connect: %v %v", a.states(), b.states())
}

func TestJoinAndMeshTwoPeers(t *testing.T) {
	srv := newFakeLab(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	a, err := Join(ctx, Config{URL: srv.URL, Room: "lab", Name: "alice", ForceRelay: false})
	if err != nil {
		t.Fatalf("join alice: %v", err)
	}
	defer a.Close()

	user, pass, addr := a.Creds()
	if user == "" || pass == "" || addr != "203.0.113.9:3478" {
		t.Fatalf("alice creds = %q %q %q", user, pass, addr)
	}

	b, err := Join(ctx, Config{URL: srv.URL, Room: "lab", Name: "turnvpn", ForceRelay: false})
	if err != nil {
		t.Fatalf("join turnvpn: %v", err)
	}
	defer b.Close()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if a.connectedTo(b.PeerID()) && b.connectedTo(a.PeerID()) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("peers did not connect: alice pcs=%v turnvpn pcs=%v", a.states(), b.states())
}

func (s *Session) connectedTo(peerID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	link := s.pcs[peerID]
	if link == nil || link.pc == nil {
		return false
	}
	return link.pc.ConnectionState() == webrtc.PeerConnectionStateConnected
}

func (s *Session) states() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.pcs))
	for id, link := range s.pcs {
		if link != nil && link.pc != nil {
			out[id] = link.pc.ConnectionState().String()
		}
	}
	return out
}

// fakeLab is a tiny stand-in for turnlab signaling/server.js: join, welcome with
// TURN REST creds, peer-joined, and signal relay.
type fakeLab struct {
	*httptest.Server
	mu    sync.Mutex
	peers map[string]*fakePeer
}

type fakePeer struct {
	id, name, room string
	ws             *websocket.Conn
	writeMu        sync.Mutex
}

func (p *fakePeer) send(v any) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_ = p.ws.WriteJSON(v)
}

func newFakeLab(t *testing.T) *fakeLab {
	t.Helper()
	f := &fakeLab{peers: make(map[string]*fakePeer)}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		f.serve(ws)
	})
	f.Server = httptest.NewServer(mux)
	return f
}

func (f *fakeLab) serve(ws *websocket.Conn) {
	var me *fakePeer
	defer func() {
		if me != nil {
			f.leave(me)
		}
		ws.Close()
	}()
	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var msg inbound
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "join":
			id := "p" + strings.ReplaceAll(msg.Name, " ", "") + time.Now().Format("150405.000")
			room := msg.Room
			if room == "" {
				room = "lab"
			}
			me = &fakePeer{id: id, name: msg.Name, room: room, ws: ws}
			f.mu.Lock()
			existing := make([]peerInfo, 0)
			for _, p := range f.peers {
				if p.room == room {
					existing = append(existing, peerInfo{ID: p.id, Name: p.name})
				}
			}
			f.peers[id] = me
			f.mu.Unlock()
			me.send(map[string]any{
				"type":   "welcome",
				"peerId": id,
				"room":   room,
				"peers":  existing,
				"ice": iceBlock{ICEServers: []iceServer{{
					URLs:       []string{"turn:203.0.113.9:3478?transport=udp"},
					Username:   "999:" + room + ":" + id,
					Credential: "lab-secret",
				}}},
			})
			f.broadcast(room, id, map[string]any{"type": "peer-joined", "peerId": id, "name": msg.Name})
		case "signal":
			var out struct {
				Type string          `json:"type"`
				To   string          `json:"to"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(raw, &out); err != nil || me == nil {
				continue
			}
			f.mu.Lock()
			dest := f.peers[out.To]
			f.mu.Unlock()
			if dest != nil {
				dest.send(map[string]any{"type": "signal", "from": me.id, "data": json.RawMessage(out.Data)})
			}
		case "leave":
			if me != nil {
				f.leave(me)
				me = nil
			}
		}
	}
}

func (f *fakeLab) broadcast(room, except string, msg any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, p := range f.peers {
		if p.room == room && id != except {
			p.send(msg)
		}
	}
}

func (f *fakeLab) leave(me *fakePeer) {
	f.mu.Lock()
	delete(f.peers, me.id)
	room := me.room
	id := me.id
	f.mu.Unlock()
	f.broadcast(room, id, map[string]any{"type": "peer-left", "peerId": id})
}
