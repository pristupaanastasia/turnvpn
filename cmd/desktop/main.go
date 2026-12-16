// Command desktop is the computer-side full-device VPN client. Unlike cmd/client
// (a userspace-netstack SOCKS5 proxy, no root), this runs WireGuard on a real OS tun
// and routes the whole machine, with a pluggable transport:
//
//	-mode direct  — a plain WireGuard tunnel straight to the VPS's public wg0 port.
//	                Fast; for when the network is not restricted.
//	-mode call    — WireGuard carried over PSK-DTLS through a VK TURN relay (the
//	                turnvpn transport); survives whitelist-only shutdowns.
//
// It needs root (it creates a utun and edits the routing table) and currently runs
// on macOS only. It is the headless core that the GUI app (Wails) drives; running it
// directly is also the way to test a mode end-to-end before the GUI exists.
//
// Example (direct):
//
//	sudo turnvpn-desktop -mode direct \
//	  -endpoint 203.0.113.9:51820 -wg-addr 10.6.0.2/32 \
//	  -wg-key <hex> -wg-server-pub <hex>
//
// Secrets (keys, DTLS secret, call token) are passed as flags or environment and are
// never logged.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/pristupaanastasia/turnvpn/internal/wgengine"
)

func main() {
	log.SetFlags(0)

	mode := flag.String("mode", "direct", "transport: direct | call")
	wgKey := flag.String("wg-key", env("TURNVPN_WG_KEY"), "this device's WireGuard private key (hex)")
	wgServerPub := flag.String("wg-server-pub", env("TURNVPN_WG_SERVER_PUB"), "server's WireGuard public key (hex)")
	wgAddr := flag.String("wg-addr", "10.6.0.2/32", "this device's tunnel address (CIDR)")
	mtu := flag.Int("mtu", 1420, "tun MTU")

	// Direct mode.
	endpoint := flag.String("endpoint", "", "direct mode: VPS public wg0 endpoint host:port")

	// Call mode.
	peer := flag.String("peer", "", "call mode: VPS exit host:port (DTLS listener)")
	secret := flag.String("secret", env("TURNVPN_SECRET"), "call mode: DTLS shared secret")
	identity := flag.String("identity", "", "call mode: PSK identity for a server keyring (optional)")
	vkLink := flag.String("vk-link", "", "call mode: vk.ru/call/join/<token>")
	token := flag.String("token", "", "call mode: per-call guest token (past the captcha)")
	appKey := flag.String("app-key", "", "call mode: OK application key")

	bypass := flag.String("bypass", "", "comma-separated hosts to route around the tunnel (transport endpoints)")
	flag.Parse()

	if os.Geteuid() != 0 {
		log.Fatal("turnvpn-desktop: must run as root (creates a utun and edits routes); use sudo")
	}

	cfg := wgengine.Config{
		Mode:           wgengine.Mode(*mode),
		WGPriv:         *wgKey,
		WGServerPub:    *wgServerPub,
		WGAddr:         *wgAddr,
		MTU:            *mtu,
		DirectEndpoint: *endpoint,
		Peer:           *peer,
		Secret:         *secret,
		Identity:       *identity,
		VKLink:         *vkLink,
		Token:          *token,
		AppKey:         *appKey,
		BypassHosts:    bypassHosts(*bypass, *mode, *endpoint, *peer),
		Logf:           func(f string, a ...any) { log.Printf(f, a...) },
	}

	eng := wgengine.New()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := eng.Start(ctx, cfg); err != nil {
		log.Fatalf("turnvpn-desktop: %v", err)
	}
	log.Printf("turnvpn-desktop: connected (%s) on %s — Ctrl-C to disconnect", cfg.Mode, eng.Iface())

	// Disconnect cleanly on signal or if the tunnel dies on its own.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	done := make(chan struct{})
	go func() { eng.WaitDead(context.Background()); close(done) }()
	select {
	case <-sig:
		log.Print("turnvpn-desktop: disconnecting")
	case <-done:
		log.Print("turnvpn-desktop: transport dropped")
	}
	eng.Stop()
}

func env(k string) string { return strings.TrimSpace(os.Getenv(k)) }

// bypassHosts builds the route-around-the-tunnel list: whatever the user passed,
// plus the transport's own endpoint (the VPS in direct mode, the explicit peer in
// call mode — the TURN relay IP must be added by -bypass until the carrier reports
// it). Empty entries are dropped.
func bypassHosts(csv, mode, endpoint, peer string) []string {
	var out []string
	add := func(h string) {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	for _, h := range strings.Split(csv, ",") {
		add(h)
	}
	switch wgengine.Mode(mode) {
	case wgengine.ModeDirect:
		add(endpoint)
	case wgengine.ModeCall:
		add(peer)
	}
	return out
}
