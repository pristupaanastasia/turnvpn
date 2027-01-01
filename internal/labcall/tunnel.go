package labcall

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// TunnelLabel is the datachannel that carries DTLS datagrams inside the call
// peer. One message is one DTLS record, so the channel preserves datagrams.
const TunnelLabel = "turnvpn"

// packetConn adapts a WebRTC datachannel to a datagram net.PacketConn. The
// remote address is a dummy: the channel is already bound to one call peer.
type packetConn struct {
	dc     *webrtc.DataChannel
	rx     chan []byte
	closed chan struct{}
	once   sync.Once

	mu       sync.Mutex
	deadline time.Time
}

func newPacketConn(dc *webrtc.DataChannel) *packetConn {
	c := &packetConn{
		dc:     dc,
		rx:     make(chan []byte, 256),
		closed: make(chan struct{}),
	}
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		buf := append([]byte(nil), msg.Data...)
		select {
		case c.rx <- buf:
		case <-c.closed:
		}
	})
	dc.OnClose(func() { c.once.Do(func() { close(c.closed) }) })
	return c
}

func (c *packetConn) ReadFrom(p []byte) (int, net.Addr, error) {
	c.mu.Lock()
	dl := c.deadline
	c.mu.Unlock()
	var timer <-chan time.Time
	if !dl.IsZero() {
		d := time.Until(dl)
		if d <= 0 {
			return 0, dummyAddr{}, osTimeout{}
		}
		t := time.NewTimer(d)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-c.closed:
		return 0, dummyAddr{}, io.EOF
	case <-timer:
		return 0, dummyAddr{}, osTimeout{}
	case msg := <-c.rx:
		n := copy(p, msg)
		return n, dummyAddr{}, nil
	}
}

func (c *packetConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	select {
	case <-c.closed:
		return 0, io.EOF
	default:
	}
	if err := c.dc.Send(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *packetConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.dc.Close()
}

func (c *packetConn) LocalAddr() net.Addr { return dummyAddr{} }
func (c *packetConn) SetDeadline(t time.Time) error {
	return c.SetReadDeadline(t)
}
func (c *packetConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}
func (c *packetConn) SetWriteDeadline(time.Time) error { return nil }

type dummyAddr struct{}

func (dummyAddr) Network() string { return "labcall" }
func (dummyAddr) String() string  { return "turnvpn-datachannel" }

type osTimeout struct{}

func (osTimeout) Error() string   { return "i/o timeout" }
func (osTimeout) Timeout() bool   { return true }
func (osTimeout) Temporary() bool { return true }

// WaitTunnel blocks until the turnvpn datachannel to TunnelPeer is open and
// returns it as a datagram PacketConn. The call peer's own ICE/TURN session is
// the only allocation; this channel rides inside that PeerConnection.
func (s *Session) WaitTunnel(ctx context.Context) (net.PacketConn, error) {
	if s.cfg.TunnelPeer == "" {
		return nil, fmt.Errorf("labcall: TunnelPeer is empty")
	}
	s.mu.Lock()
	if s.tunnelPC != nil {
		pc := s.tunnelPC
		s.mu.Unlock()
		return pc, nil
	}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case pc := <-s.tunnelReady:
		if pc == nil {
			return nil, fmt.Errorf("labcall: tunnel closed before it opened")
		}
		s.mu.Lock()
		s.tunnelPC = pc
		s.mu.Unlock()
		return pc, nil
	}
}

func (s *Session) noteName(peerID, name string) {
	if peerID == "" {
		return
	}
	s.mu.Lock()
	if s.names == nil {
		s.names = make(map[string]string)
	}
	if name != "" {
		s.names[peerID] = name
	}
	s.mu.Unlock()
}

func (s *Session) peerName(peerID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.names[peerID]
}

func (s *Session) wantsTunnel(peerID string) bool {
	if s.cfg.TunnelPeer == "" {
		return false
	}
	return s.peerName(peerID) == s.cfg.TunnelPeer
}

func (s *Session) attachTunnel(dc *webrtc.DataChannel) {
	if dc == nil || dc.Label() != TunnelLabel {
		return
	}
	ready := func() {
		pc := newPacketConn(dc)
		select {
		case s.tunnelReady <- pc:
		default:
		}
		s.logf("labcall: in-call tunnel datachannel open")
	}
	if dc.ReadyState() == webrtc.DataChannelStateOpen {
		ready()
		return
	}
	dc.OnOpen(ready)
}

// BridgePacket relays datagrams between a call datachannel and a local UDP
// socket aimed at the DTLS exit. The exit itself is never a TURN peer.
func BridgePacket(ctx context.Context, dc net.PacketConn, udp net.PacketConn, exit net.Addr) error {
	errc := make(chan error, 2)
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := dc.ReadFrom(buf)
			if err != nil {
				errc <- err
				return
			}
			if _, err := udp.WriteTo(buf[:n], exit); err != nil {
				errc <- err
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := udp.ReadFrom(buf)
			if err != nil {
				errc <- err
				return
			}
			if _, err := dc.WriteTo(buf[:n], dummyAddr{}); err != nil {
				errc <- err
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		_ = dc.Close()
		_ = udp.Close()
		return ctx.Err()
	case err := <-errc:
		_ = dc.Close()
		_ = udp.Close()
		return err
	}
}
