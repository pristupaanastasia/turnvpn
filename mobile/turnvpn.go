// Package turnvpn is the gomobile-bindable entry point for the Android client.
// Kotlin calls Start() with the VpnService tun file descriptor; this runs a
// WireGuard device directly on that tun, carried over the turnvpn transport
// (TURN + PSK-DTLS) to the VPS exit, which terminates WireGuard and egresses to
// the open internet. WireGuard routes the whole device (TCP, UDP and QUIC), so no
// tun2socks and no DNS-over-TCP shim are needed; DNS resolves at the exit.
package turnvpn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"

	"github.com/pristupaanastasia/turnvpn/internal/carrier"
	"github.com/pristupaanastasia/turnvpn/internal/cover"
	"github.com/pristupaanastasia/turnvpn/internal/wgbind"
)

var state struct {
	mu      sync.Mutex
	dev     *device.Device
	closers []io.Closer
	running bool
}

func closeAll(cs []io.Closer) {
	for i := len(cs) - 1; i >= 0; i-- {
		_ = cs[i].Close()
	}
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// Start brings up the VPN: it establishes the DTLS-over-TURN carrier (credentials
// from the VK call token) and runs a WireGuard device on tunFd over it.
//
//	tunFd       — the VpnService tun file descriptor (an independent dup; see Kotlin)
//	mtu         — the tun MTU
//	peer        — the VPS exit "host:port" (running cmd/server)
//	secret      — the shared DTLS PSK, must match the server
//	vkLink      — the token from vk.ru/call/join/<token>
//	token       — the per-call guest token captured from a browser (past the captcha)
//	appKey      — the OK application key (public web-client key)
//	wgKey       — this device's WireGuard private key (hex; kept in the Keystore)
//	wgServerPub — the server's WireGuard public key (hex)
//	wgAddr      — this device's WireGuard tunnel address (e.g. "10.6.0.2")
//
// It returns an error if already running or on setup failure.
func Start(tunFd, mtu int, peer, secret, vkLink, token, appKey, wgKey, wgServerPub, wgAddr, identity string) error {
	return startCall(tunFd, mtu, peer, secret, wgKey, wgServerPub, wgAddr, identity, carrier.TokenCreds(appKey, vkLink, token))
}

// StartWithTURN is Start, but the TURN server and credentials are supplied
// directly. Any TURN server works, including a self-hosted coturn. The device
// traffic still goes through the VpnService tun, then WireGuard, then DTLS,
// then that TURN relay, to the VPS exit.
func StartWithTURN(tunFd, mtu int, peer, secret, turnServer, turnUser, turnPass, wgKey, wgServerPub, wgAddr, identity string) error {
	return startCall(tunFd, mtu, peer, secret, wgKey, wgServerPub, wgAddr, identity, carrier.StaticCreds(turnUser, turnPass, turnServer))
}

func startCall(tunFd, mtu int, peer, secret, wgKey, wgServerPub, wgAddr, identity string, creds carrier.Creds) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.running {
		return errors.New("turnvpn: already running")
	}

	peerAddr, err := net.ResolveUDPAddr("udp4", peer)
	if err != nil {
		return fmt.Errorf("turnvpn: resolve peer %q: %w", peer, err)
	}

	// Establish the carrier (bounded; surfaces credential/TURN/DTLS failures here so
	// the UI only shows "connected" once it succeeds).
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	carrierConn, closers, err := carrier.Dial(ctx, carrier.Config{
		Peer:     peerAddr,
		Secret:   secret,
		Identity: identity, // "" = single-secret mode
		Creds:    creds,
		Logf:     GoLog,
	})
	if err != nil {
		return err
	}

	tunDev, err := makeTUN(tunFd, mtu)
	if err != nil {
		closeAll(closers)
		return err
	}

	// Call-mode cover is on at the default rate. The Android UI has no knob yet;
	// disable requires a future toggle. Direct mode (StartDirect) does not cover.
	carrierConn, stopCover := cover.AttachClient(carrierConn, cover.DefaultBytesPerSec)
	closers = append(closers, closerFunc(func() error { stopCover(); return nil }))

	dev := device.NewDevice(tunDev, wgbind.New(carrierConn), device.NewLogger(device.LogLevelError, "turnvpn "))
	uapi := fmt.Sprintf(""+
		"private_key=%s\n"+
		"listen_port=0\n"+
		"replace_peers=true\n"+
		"public_key=%s\n"+
		"endpoint=127.0.0.1:1\n"+ // dummy; wgbind ignores it (one carrier = one peer)
		"allowed_ip=0.0.0.0/0\n"+
		"allowed_ip=::/0\n"+
		"persistent_keepalive_interval=25\n",
		wgKey, wgServerPub)
	if err := dev.IpcSet(uapi); err != nil {
		dev.Close()
		closeAll(closers)
		return fmt.Errorf("turnvpn: wireguard config: %w", err)
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		closeAll(closers)
		return fmt.Errorf("turnvpn: wireguard up: %w", err)
	}

	state.dev = dev
	state.closers = closers
	state.running = true
	return nil
}

// StartDirect brings up the VPN in DIRECT mode: a plain WireGuard tunnel straight to
// the VPS's public wg0 endpoint, with no TURN relay and no DTLS carrier. It is the
// fast path for when the network is not restricted (the "через звонок" transport is
// Start above). The app is kept out of the tunnel by the VpnService
// (addDisallowedApplication), so WireGuard's own UDP socket egresses normally.
//
//	tunFd       — the VpnService tun file descriptor (an independent dup; see Kotlin)
//	mtu         — the tun MTU (direct can use a larger MTU than call: no encapsulation)
//	endpoint    — the VPS public wg0 "host:port"
//	wgKey       — this device's WireGuard private key (hex)
//	wgServerPub — the server's WireGuard public key (hex)
//	wgAddr      — this device's WireGuard tunnel address (e.g. "10.6.0.2")
func StartDirect(tunFd, mtu int, endpoint, wgKey, wgServerPub, wgAddr string) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.running {
		return errors.New("turnvpn: already running")
	}
	if endpoint == "" {
		return errors.New("turnvpn: direct mode requires a VPS endpoint (host:port)")
	}

	tunDev, err := makeTUN(tunFd, mtu)
	if err != nil {
		return err
	}

	dev := device.NewDevice(tunDev, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "turnvpn "))
	uapi := fmt.Sprintf(""+
		"private_key=%s\n"+
		"listen_port=0\n"+
		"replace_peers=true\n"+
		"public_key=%s\n"+
		"endpoint=%s\n"+
		"allowed_ip=0.0.0.0/0\n"+
		"allowed_ip=::/0\n"+
		"persistent_keepalive_interval=25\n",
		wgKey, wgServerPub, endpoint)
	if err := dev.IpcSet(uapi); err != nil {
		dev.Close()
		return fmt.Errorf("turnvpn: wireguard config: %w", err)
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return fmt.Errorf("turnvpn: wireguard up: %w", err)
	}

	state.dev = dev
	state.closers = nil
	state.running = true
	return nil
}

// Stop tears down the WireGuard device and the carrier.
func Stop() {
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.running {
		return
	}
	if state.dev != nil {
		state.dev.Close()
		state.dev = nil
	}
	closeAll(state.closers)
	state.closers = nil
	state.running = false
}

// Hello is a trivial sanity call usable from Kotlin to verify the binding.
func Hello() string { return "turnvpn gomobile ok" }

// GoLog writes through the standard logger so carrier/transport progress is visible
// in logcat (gomobile routes Go log output there), which makes connect failures
// diagnosable from the device. It matches the carrier Logf shape.
func GoLog(format string, args ...any) { log.Printf("turnvpn: "+format, args...) }
