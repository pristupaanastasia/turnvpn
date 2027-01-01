package labcall

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

const iceRefreshEvery = 4 * time.Minute

// Config is one lab-room join.
type Config struct {
	URL        string // lab page, signaling origin, or ws(s) URL
	Room       string // default "lab"
	Name       string // default "turnvpn"
	ForceRelay bool   // ICE relay-only, matching the lab browser default
	// TunnelPeer, when set, opens the "turnvpn" datachannel toward the room
	// participant with that display name. The WireGuard/DTLS tunnel then rides
	// inside this call peer instead of a second TURN allocation.
	TunnelPeer string
	Logf       func(string, ...any)
}

// Session is a live lab participant: signaling + one PeerConnection per remote
// peer. Close leaves the room.
type Session struct {
	cfg    Config
	ws     *websocket.Conn
	peerID string
	room   string
	ice    *iceBlock

	api *webrtc.API

	mu    sync.Mutex
	pcs   map[string]*peerLink
	names map[string]string
	creds struct{ user, pass, addr string }

	tunnelReady chan net.PacketConn
	tunnelPC    net.PacketConn

	writeMu     sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	refreshDone chan struct{}
	logf        func(string, ...any)
}

type peerLink struct {
	pc            *webrtc.PeerConnection
	offerer       bool
	remoteSet     bool
	pendingRemote []webrtc.ICECandidateInit
	track         *webrtc.TrackLocalStaticSample
	cancel        context.CancelFunc
}

// Join dials lab signaling, enters the room, and starts the mesh WebRTC loop.
// It returns after the welcome (TURN creds issued). The session stays in the
// room until Close or ctx cancel.
func Join(ctx context.Context, cfg Config) (*Session, error) {
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.Room == "" {
		cfg.Room = "lab"
	}
	if cfg.Name == "" {
		cfg.Name = "turnvpn"
	}
	wsURL, err := SignalingURL(cfg.URL)
	if err != nil {
		return nil, err
	}

	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	ws, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("labcall: dial %s: %w", wsURL, err)
	}

	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		ws.Close()
		return nil, fmt.Errorf("labcall: codecs: %w", err)
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(me))

	runCtx, cancel := context.WithCancel(context.Background())
	s := &Session{
		cfg:         cfg,
		ws:          ws,
		api:         api,
		pcs:         make(map[string]*peerLink),
		names:       make(map[string]string),
		tunnelReady: make(chan net.PacketConn, 1),
		cancel:      cancel,
		done:        make(chan struct{}),
		refreshDone: make(chan struct{}),
		logf:        cfg.Logf,
	}

	if err := s.send(joinMsg{Type: "join", Room: cfg.Room, Name: cfg.Name}); err != nil {
		cancel()
		ws.Close()
		return nil, fmt.Errorf("labcall: join: %w", err)
	}

	welcome, err := s.readUntilWelcome(ctx)
	if err != nil {
		cancel()
		ws.Close()
		return nil, err
	}
	s.peerID = welcome.PeerID
	s.room = welcome.Room
	s.ice = welcome.ICE
	for _, p := range welcome.Peers {
		s.noteName(p.ID, p.Name)
	}
	user, pass, addr, err := TURNCreds(welcome.ICE)
	if err != nil {
		cancel()
		ws.Close()
		return nil, err
	}
	s.creds.user, s.creds.pass, s.creds.addr = user, pass, addr
	s.logf("labcall: joined room %s as %s (peer %s), turn %s", s.room, cfg.Name, s.peerID, addr)

	go s.loop(runCtx)
	go s.refreshLoop(runCtx)
	return s, nil
}

// PeerID is the signaling id assigned on join.
func (s *Session) PeerID() string { return s.peerID }

// Room is the joined room name.
func (s *Session) Room() string { return s.room }

// Creds returns the TURN REST credentials issued for this participant.
func (s *Session) Creds() (user, pass, addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.creds.user, s.creds.pass, s.creds.addr
}

// Close leaves the room and tears down every PeerConnection.
func (s *Session) Close() error {
	s.cancel()
	s.writeMu.Lock()
	_ = s.ws.WriteJSON(map[string]string{"type": "leave"})
	s.writeMu.Unlock()
	_ = s.ws.Close()
	<-s.done
	<-s.refreshDone
	s.hangupAll()
	return nil
}

func (s *Session) readUntilWelcome(ctx context.Context) (*inbound, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(15 * time.Second)
	}
	_ = s.ws.SetReadDeadline(deadline)
	defer s.ws.SetReadDeadline(time.Time{})
	for {
		_, raw, err := s.ws.ReadMessage()
		if err != nil {
			return nil, fmt.Errorf("labcall: waiting for welcome: %w", err)
		}
		var msg inbound
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msg.Type == "error" {
			return nil, fmt.Errorf("labcall: signaling: %s", msg.Error)
		}
		if msg.Type == "welcome" {
			if msg.PeerID == "" {
				return nil, fmt.Errorf("labcall: welcome carried no peerId")
			}
			return &msg, nil
		}
	}
}

func (s *Session) loop(ctx context.Context) {
	defer close(s.done)
	for {
		if ctx.Err() != nil {
			return
		}
		_, raw, err := s.ws.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logf("labcall: signaling read: %v", err)
			return
		}
		var msg inbound
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if err := s.handle(ctx, msg); err != nil {
			s.logf("labcall: handle %s: %v", msg.Type, err)
		}
	}
}

func (s *Session) refreshLoop(ctx context.Context) {
	defer close(s.refreshDone)
	t := time.NewTicker(iceRefreshEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.send(map[string]string{"type": "ice-refresh"}); err != nil {
				s.logf("labcall: ice-refresh: %v", err)
			}
		}
	}
}

func (s *Session) handle(ctx context.Context, msg inbound) error {
	switch msg.Type {
	case "peer-joined":
		// Existing participants offer to the newcomer, matching web/app.js.
		s.noteName(msg.PeerID, msg.Name)
		return s.callPeer(ctx, msg.PeerID)
	case "signal":
		return s.onSignal(ctx, msg.From, msg.Data)
	case "peer-left":
		s.hangup(msg.PeerID)
		return nil
	case "ice":
		return s.applyICE(msg.ICE)
	case "error":
		s.logf("labcall: signaling error: %s", msg.Error)
		return nil
	default:
		return nil
	}
}

func (s *Session) iceServers() []webrtc.ICEServer {
	s.mu.Lock()
	ice := s.ice
	s.mu.Unlock()
	if ice == nil {
		return nil
	}
	out := make([]webrtc.ICEServer, 0, len(ice.ICEServers))
	for _, srv := range ice.ICEServers {
		item := webrtc.ICEServer{URLs: srv.URLs}
		if srv.Username != "" {
			item.Username = srv.Username
			item.Credential = srv.Credential
			item.CredentialType = webrtc.ICECredentialTypePassword
		}
		out = append(out, item)
	}
	return out
}

func (s *Session) pcConfig() webrtc.Configuration {
	cfg := webrtc.Configuration{ICEServers: s.iceServers()}
	if s.cfg.ForceRelay {
		cfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	return cfg
}

func (s *Session) makePC(ctx context.Context, peerID string, offerer bool) (*peerLink, error) {
	pc, err := s.api.NewPeerConnection(s.pcConfig())
	if err != nil {
		return nil, err
	}
	track, err := newSilentTrack()
	if err != nil {
		pc.Close()
		return nil, err
	}
	if _, err := pc.AddTrack(track); err != nil {
		pc.Close()
		return nil, err
	}
	peerCtx, peerCancel := context.WithCancel(ctx)
	go pumpSilence(peerCtx, track)

	link := &peerLink{pc: pc, offerer: offerer, track: track, cancel: peerCancel}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		_ = s.send(signalOut{Type: "signal", To: peerID, Data: map[string]any{
			"kind":      "ice",
			"candidate": c.ToJSON(),
		}})
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		s.logf("labcall: pc %s: %s", peerID, st)
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		dc.OnOpen(func() { s.logf("labcall: datachannel %s from %s open", dc.Label(), peerID) })
		if dc.Label() == TunnelLabel {
			s.attachTunnel(dc)
		}
	})
	if offerer {
		dc, err := pc.CreateDataChannel("lab-load", nil)
		if err != nil {
			peerCancel()
			pc.Close()
			return nil, err
		}
		dc.OnOpen(func() { s.logf("labcall: datachannel to %s open", peerID) })
		if s.wantsTunnel(peerID) {
			tdc, err := pc.CreateDataChannel(TunnelLabel, nil)
			if err != nil {
				peerCancel()
				pc.Close()
				return nil, err
			}
			s.attachTunnel(tdc)
		}
	}

	s.mu.Lock()
	if old := s.pcs[peerID]; old != nil {
		if old.cancel != nil {
			old.cancel()
		}
		old.pc.Close()
	}
	s.pcs[peerID] = link
	s.mu.Unlock()
	return link, nil
}

func (s *Session) callPeer(ctx context.Context, peerID string) error {
	if peerID == "" || peerID == s.peerID {
		return nil
	}
	link, err := s.makePC(ctx, peerID, true)
	if err != nil {
		return err
	}
	offer, err := link.pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := link.pc.SetLocalDescription(offer); err != nil {
		return err
	}
	return s.send(signalOut{Type: "signal", To: peerID, Data: map[string]any{
		"kind": "sdp",
		"sdp":  link.pc.LocalDescription(),
	}})
}

func (s *Session) onSignal(ctx context.Context, from string, data json.RawMessage) error {
	if from == "" || len(data) == 0 {
		return nil
	}
	var kind signalKind
	if err := json.Unmarshal(data, &kind); err != nil {
		return err
	}
	switch kind.Kind {
	case "sdp":
		var p sdpPayload
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		var desc sessionDesc
		if err := json.Unmarshal(p.SDP, &desc); err != nil {
			return err
		}
		return s.onSDP(ctx, from, desc)
	case "ice":
		var p icePayload
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		if len(p.Candidate) == 0 || string(p.Candidate) == "null" {
			return nil
		}
		var cand webrtc.ICECandidateInit
		if err := json.Unmarshal(p.Candidate, &cand); err != nil {
			return err
		}
		return s.onICE(from, cand)
	default:
		return nil
	}
}

func (s *Session) onSDP(ctx context.Context, from string, desc sessionDesc) error {
	s.mu.Lock()
	link := s.pcs[from]
	s.mu.Unlock()

	switch desc.Type {
	case "offer":
		if link == nil {
			var err error
			link, err = s.makePC(ctx, from, false)
			if err != nil {
				return err
			}
		}
		if err := link.pc.SetRemoteDescription(webrtc.SessionDescription{
			Type: webrtc.SDPTypeOffer, SDP: desc.SDP,
		}); err != nil {
			return err
		}
		s.flushRemote(link)
		answer, err := link.pc.CreateAnswer(nil)
		if err != nil {
			return err
		}
		if err := link.pc.SetLocalDescription(answer); err != nil {
			return err
		}
		return s.send(signalOut{Type: "signal", To: from, Data: map[string]any{
			"kind": "sdp",
			"sdp":  link.pc.LocalDescription(),
		}})
	case "answer":
		if link == nil {
			return fmt.Errorf("answer from unknown peer %s", from)
		}
		if err := link.pc.SetRemoteDescription(webrtc.SessionDescription{
			Type: webrtc.SDPTypeAnswer, SDP: desc.SDP,
		}); err != nil {
			return err
		}
		s.flushRemote(link)
		return nil
	default:
		return nil
	}
}

func (s *Session) onICE(from string, cand webrtc.ICECandidateInit) error {
	s.mu.Lock()
	link := s.pcs[from]
	if link == nil {
		s.mu.Unlock()
		return nil
	}
	if !link.remoteSet {
		link.pendingRemote = append(link.pendingRemote, cand)
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return link.pc.AddICECandidate(cand)
}

func (s *Session) flushRemote(link *peerLink) {
	s.mu.Lock()
	link.remoteSet = true
	pending := link.pendingRemote
	link.pendingRemote = nil
	s.mu.Unlock()
	for _, c := range pending {
		if err := link.pc.AddICECandidate(c); err != nil {
			s.logf("labcall: queued candidate: %v", err)
		}
	}
}

func (s *Session) applyICE(ice *iceBlock) error {
	if ice == nil {
		return nil
	}
	user, pass, addr, err := TURNCreds(ice)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ice = ice
	s.creds.user, s.creds.pass, s.creds.addr = user, pass, addr
	ids := make([]string, 0, len(s.pcs))
	for id := range s.pcs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	s.logf("labcall: refreshed TURN creds for %s", addr)
	for _, id := range ids {
		s.mu.Lock()
		link := s.pcs[id]
		s.mu.Unlock()
		if link == nil || !link.offerer || link.pc.SignalingState() != webrtc.SignalingStateStable {
			continue
		}
		_ = link.pc.SetConfiguration(s.pcConfig())
		offer, err := link.pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
		if err != nil {
			continue
		}
		if err := link.pc.SetLocalDescription(offer); err != nil {
			continue
		}
		_ = s.send(signalOut{Type: "signal", To: id, Data: map[string]any{
			"kind": "sdp",
			"sdp":  link.pc.LocalDescription(),
		}})
	}
	return nil
}

func (s *Session) hangup(peerID string) {
	s.mu.Lock()
	link := s.pcs[peerID]
	delete(s.pcs, peerID)
	s.mu.Unlock()
	if link != nil {
		if link.cancel != nil {
			link.cancel()
		}
		if link.pc != nil {
			_ = link.pc.Close()
		}
	}
}

func (s *Session) hangupAll() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.pcs))
	for id := range s.pcs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.hangup(id)
	}
}

func (s *Session) send(v any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.ws.WriteJSON(v)
}
