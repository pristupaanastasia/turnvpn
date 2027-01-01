package labcall

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestWaitTunnelRequiresPeerName(t *testing.T) {
	s := &Session{}
	if _, err := s.WaitTunnel(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestPacketConnAddrAndDeadlines(t *testing.T) {
	var a dummyAddr
	if a.Network() == "" || a.String() == "" {
		t.Fatal("addr")
	}
	var to osTimeout
	if !to.Timeout() || to.Error() == "" || !to.Temporary() {
		t.Fatal("timeout")
	}
}

func TestSessionRoomAfterJoin(t *testing.T) {
	srv := newFakeLab(t)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := Join(ctx, Config{URL: srv.URL, Name: "solo"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Room() != "lab" {
		t.Fatalf("room %q", s.Room())
	}
	if err := s.send(map[string]string{"type": "ice-refresh"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	user, _, _ := s.Creds()
	if user == "" {
		t.Fatal("creds empty after ice refresh")
	}
}

func TestBridgePacketRelaysDatagrams(t *testing.T) {
	srv := newFakeLab(t)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	exit, err := Join(ctx, Config{URL: srv.URL, Name: "turnvpn-exit", TunnelPeer: "turnvpn"})
	if err != nil {
		t.Fatal(err)
	}
	defer exit.Close()
	client, err := Join(ctx, Config{URL: srv.URL, Name: "turnvpn", TunnelPeer: "turnvpn-exit"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	exitPC, err := exit.WaitTunnel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	clientPC, err := client.WaitTunnel(ctx)
	if err != nil {
		t.Fatal(err)
	}

	echo, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 64)
		n, addr, err := echo.ReadFrom(buf)
		if err != nil {
			return
		}
		_, _ = echo.WriteTo(buf[:n], addr)
	}()

	bridgeUDP, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bridgeCtx, bridgeCancel := context.WithCancel(ctx)
	defer bridgeCancel()
	go func() { _ = BridgePacket(bridgeCtx, exitPC, bridgeUDP, echo.LocalAddr()) }()

	if _, err := clientPC.WriteTo([]byte("bridge-me"), dummyAddr{}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	_ = clientPC.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, _, err := clientPC.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != "bridge-me" {
		t.Fatalf("got %q", buf[:n])
	}
}
