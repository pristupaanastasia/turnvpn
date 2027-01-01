// Command labexit is the turnlab-side exit peer. It joins the same room as the
// turnvpn client, accepts the in-call "turnvpn" datachannel, and relays those
// DTLS datagrams to the local cmd/server UDP listener. The VPS/exit address is
// never a TURN permission on either call allocation: coturn only sees the other
// participant's relay candidate.
package main

import (
	"context"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/pristupaanastasia/turnvpn/internal/labcall"
)

func main() {
	labURL := flag.String("lab-url", "http://127.0.0.1:8080", "turnlab page or signaling URL")
	room := flag.String("lab-room", "lab", "turnlab room")
	name := flag.String("lab-name", "turnvpn-exit", "display name in the room")
	clientName := flag.String("client-name", "turnvpn", "display name of the turnvpn client peer")
	peer := flag.String("peer", "127.0.0.1:56000", "local cmd/server DTLS listen address")
	relay := flag.Bool("lab-relay", true, "force ICE relay through the lab TURN")
	flag.Parse()

	exit, err := net.ResolveUDPAddr("udp4", *peer)
	if err != nil {
		log.Fatalf("labexit: peer: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sess, err := labcall.Join(ctx, labcall.Config{
		URL: *labURL, Room: *room, Name: *name, ForceRelay: *relay,
		TunnelPeer: *clientName, Logf: log.Printf,
	})
	if err != nil {
		log.Fatalf("labexit: join: %v", err)
	}
	defer sess.Close()
	log.Printf("labexit: in room %s as %s, waiting for client %q", sess.Room(), *name, *clientName)

	dc, err := sess.WaitTunnel(ctx)
	if err != nil {
		log.Fatalf("labexit: tunnel: %v", err)
	}
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("labexit: udp: %v", err)
	}
	log.Printf("labexit: bridging datachannel to %s (local %s)", exit, udp.LocalAddr())
	if err := labcall.BridgePacket(ctx, dc, udp, exit); err != nil && ctx.Err() == nil {
		log.Fatalf("labexit: bridge: %v", err)
	}
}
