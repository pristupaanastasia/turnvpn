package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/dtls/v3"

	"github.com/pristupaanastasia/turnvpn/internal/authdtls"
	"github.com/pristupaanastasia/turnvpn/internal/labcall"
	"github.com/pristupaanastasia/turnvpn/internal/wggw"
	"github.com/pristupaanastasia/turnvpn/internal/wgkey"
)

func TestEstablishLabInCallTunnel(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	go func() {
		for {
			c, err := origin.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				buf := make([]byte, 1024)
				_, _ = c.Read(buf)
				_, _ = io.WriteString(c, "HTTP/1.0 200 OK\r\nContent-Length: 2\r\n\r\nhi")
				_ = c.Close()
			}(c)
		}
	}()

	serverPriv, _, _ := wgkey.Generate()
	serverPub, _ := wgkey.Public(serverPriv)
	clientPriv, clientPub, _ := wgkey.Generate()
	const (
		psk      = "lab-establish-secret"
		clientIP = "10.6.0.2"
	)

	dtlsLn, err := dtls.ListenWithOptions("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		dtls.WithPSK(authdtls.PSK(psk)),
		dtls.WithPSKIdentityHint(authdtls.IdentityHint()),
		dtls.WithCipherSuites(authdtls.Cipher),
		dtls.WithExtendedMasterSecret(dtls.RequireExtendedMasterSecret),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer dtlsLn.Close()
	go func() {
		conn, err := dtlsLn.Accept()
		if err != nil {
			return
		}
		_, _ = wggw.New(conn, wggw.Config{
			ServerPrivKey: serverPriv,
			Peers:         []wggw.Peer{{PubKey: clientPub, AllowedIP: clientIP + "/32"}},
			MTU:           1280,
			Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", origin.Addr().String())
			},
		})
	}()

	sig := newLabSignal(t)
	defer sig.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	exit, err := labcall.Join(ctx, labcall.Config{
		URL: sig.URL, Name: "turnvpn-exit", TunnelPeer: "turnvpn",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer exit.Close()

	clientSess, err := labcall.Join(ctx, labcall.Config{
		URL: sig.URL, Name: "turnvpn", TunnelPeer: "turnvpn-exit",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientSess.Close()

	exitPC, err := exit.WaitTunnel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bridgeUDP, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bridgeCtx, bridgeCancel := context.WithCancel(ctx)
	defer bridgeCancel()
	go func() { _ = labcall.BridgePacket(bridgeCtx, exitPC, bridgeUDP, dtlsLn.Addr()) }()

	tn := &tunnel{
		cfg: config{
			secret: psk, wgPriv: clientPriv, wgServerPub: serverPub, wgAddr: clientIP, mtu: 1280,
		},
		lab: clientSess, labInCall: true,
	}
	ref, err := tn.establish(ctx)
	if err != nil {
		t.Fatalf("establishLab: %v", err)
	}
	defer ref.teardown()

	httpClient := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: ref.client.DialContext}}
	resp, err := httpClient.Get("http://192.0.2.99:80/")
	if err != nil {
		t.Fatalf("GET through in-call tunnel: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "hi" {
		t.Fatalf("body = %q", body)
	}
}

type labSignal struct {
	*httptest.Server
	mu    sync.Mutex
	peers map[string]*labPeer
}

type labPeer struct {
	id, name string
	ws       *websocket.Conn
	writeMu  sync.Mutex
}

func (p *labPeer) send(v any) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_ = p.ws.WriteJSON(v)
}

func newLabSignal(t *testing.T) *labSignal {
	t.Helper()
	s := &labSignal{peers: map[string]*labPeer{}}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		s.serve(ws)
	})
	s.Server = httptest.NewServer(mux)
	return s
}

func (s *labSignal) serve(ws *websocket.Conn) {
	var me *labPeer
	defer func() {
		if me != nil {
			s.mu.Lock()
			delete(s.peers, me.id)
			s.mu.Unlock()
		}
		ws.Close()
	}()
	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type string          `json:"type"`
			Room string          `json:"room"`
			Name string          `json:"name"`
			To   string          `json:"to"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "join":
			id := msg.Name
			me = &labPeer{id: id, name: msg.Name, ws: ws}
			s.mu.Lock()
			var existing []map[string]string
			for _, p := range s.peers {
				existing = append(existing, map[string]string{"id": p.id, "name": p.name})
			}
			s.peers[id] = me
			others := make([]*labPeer, 0, len(s.peers))
			for _, p := range s.peers {
				if p.id != id {
					others = append(others, p)
				}
			}
			s.mu.Unlock()
			me.send(map[string]any{
				"type": "welcome", "peerId": id, "room": "lab", "peers": existing,
				"ice": map[string]any{"iceServers": []map[string]any{{
					"urls":     []string{"turn:203.0.113.9:3478?transport=udp"},
					"username": "1:lab:" + id, "credential": "x",
				}}},
			})
			for _, p := range others {
				p.send(map[string]any{"type": "peer-joined", "peerId": id, "name": msg.Name})
			}
		case "signal":
			s.mu.Lock()
			dest := s.peers[msg.To]
			s.mu.Unlock()
			if dest != nil && me != nil {
				dest.send(map[string]any{"type": "signal", "from": me.id, "data": json.RawMessage(msg.Data)})
			}
		}
	}
}
