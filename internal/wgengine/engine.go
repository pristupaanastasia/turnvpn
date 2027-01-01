// Package wgengine runs the computer-side WireGuard data plane on a real OS tun
// device (a full-device VPN, unlike cmd/client's userspace-netstack SOCKS proxy),
// with a pluggable transport so one binary serves both the "normal VPN" and the
// "through a call" mode.
//
// The same wireguard-go device, utun, keypair and peer are used in both modes; only
// the conn.Bind and the peer endpoint differ:
//
//   - ModeDirect — conn.NewDefaultBind(): WG's own UDP socket talks straight to the
//     VPS's public wg0 port.
//   - ModeCall   — wgbind over a carrier (PSK-DTLS through a VK TURN relay).
//
// Bringing the tunnel up also means owning the host's routing: the engine points the
// default route at the utun and installs bypass host-routes so the transport's own
// packets (the WireGuard endpoint, or the TURN relay) still leave via the physical
// gateway instead of looping back into the tunnel. Tun creation and routing are
// OS-specific (see netconfig_*.go); macOS is implemented, other OSes return an error.
package wgengine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"github.com/pristupaanastasia/turnvpn/internal/carrier"
	"github.com/pristupaanastasia/turnvpn/internal/cover"
	"github.com/pristupaanastasia/turnvpn/internal/labcall"
	"github.com/pristupaanastasia/turnvpn/internal/vkpeer"
	"github.com/pristupaanastasia/turnvpn/internal/wgbind"
)

// tunIface is wireguard-go's tun.Device interface, named so the engine and the test
// fake share one definition.
type tunIface = tun.Device

// Config is one tunnel bring-up.
type Config struct {
	Mode Mode

	// WireGuard identity and peer (hex keys, as elsewhere in the project).
	WGPriv      string // this device's private key
	WGServerPub string // the VPS's public key
	WGAddr      string // this device's tunnel address CIDR, e.g. "10.6.0.2/32"
	MTU         int    // tun MTU (0 → default 1420)

	// Direct mode: the VPS's public wg0 endpoint "host:port".
	DirectEndpoint string

	// Call mode: the turnvpn transport (TURN + PSK-DTLS).
	Peer     string // VPS exit "host:port" (the DTLS listener), reached through TURN
	Secret   string // DTLS PSK, must match the server
	Identity string // PSK identity for a server keyring ("" = single-secret)
	VKLink   string // vk.ru/call/join/<token>
	Token    string // per-call guest token captured past the captcha
	AppKey   string // OK application key (public web-client key)
	// Explicit TURN server. When TurnServer is set, the VK call is not used:
	// TurnUser and TurnPass are the credentials for that server (any coturn,
	// including TURN REST "expiry:label" usernames).
	TurnServer string
	TurnUser   string
	TurnPass   string

	// LabURL, when set, joins a turnlab room as a WebRTC peer. TURN creds then
	// come from that join unless TurnServer is also set.
	LabURL      string
	LabRoom     string
	LabName     string
	LabRelay    bool
	LabExitName string // room display name of cmd/labexit; default turnvpn-exit
	// VKPeer, when true, joins the VK call as a WebRTC participant (needs VKLink+Token).
	VKPeer bool

	// CoverBPS is the call-mode upstream cover target in bytes/sec. 0 means the
	// package default (on). Negative disables cover.
	CoverBPS int

	// CoverJitter is the call-mode cover interval wobble. 0 means the package
	// default. Negative disables jitter.
	CoverJitter float64

	// BypassHosts are hosts (or "host:port") whose traffic must leave via the
	// physical gateway, never the tunnel — otherwise the transport's own packets
	// loop. Direct mode must include the VPS; call mode must include the TURN relay.
	BypassHosts []string

	// BypassCIDRs are destination networks (e.g. "77.88.0.0/18") routed around the
	// tunnel via the physical gateway — a destination-based split tunnel. Used to
	// keep Russian services reaching the internet on the local IP while everything
	// else goes through the VPS. macOS can't split by app (that needs a Network
	// Extension), so split is by destination here.
	BypassCIDRs []string

	Logf func(string, ...any)
}

// platform is the OS-specific seam: tun creation and routing. The real
// implementation (realPlatform) is defined per-OS in netconfig_*.go; tests inject a
// fake so the Start/Stop orchestration can be exercised without root or a real tun.
type platform interface {
	createTUN(mtu int) (tunDevice, string, error)
	configureInterface(ifname, cidr string, mtu int) error
	routeDefaultVia(ifname string, logf func(string, ...any)) error
	installBypassRoutes(hosts []string, logf func(string, ...any)) (func() error, error)
	installSplitRoutes(cidrs []string, logf func(string, ...any)) (func() error, error)
}

// tunDevice is the subset of wireguard-go's tun.Device the engine needs; aliasing it
// keeps the fake in tests honest against the real interface.
type tunDevice = tunIface

// Engine owns one running tunnel. It is safe for concurrent Start/Stop/Running.
type Engine struct {
	mu      sync.Mutex
	dev     *device.Device
	closers []io.Closer
	ifname  string
	running bool
	logf    func(string, ...any)
	plat    platform

	// splitCleanup removes the (possibly thousands of) split-tunnel routes. It is
	// kept OUT of closers so Stop can tear the tunnel down fast (restoring
	// connectivity instantly) and this slow bulk delete runs afterwards via
	// FinishCleanup, once the UI already shows disconnected.
	splitCleanup func() error
}

// New returns an idle engine.
func New() *Engine { return &Engine{logf: func(string, ...any) {}, plat: realPlatform{}} }

// Running reports whether a tunnel is up.
func (e *Engine) Running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

// Iface returns the OS interface name of the running tunnel, or "".
func (e *Engine) Iface() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ifname
}

func closeAll(cs []io.Closer) {
	for i := len(cs) - 1; i >= 0; i-- {
		_ = cs[i].Close()
	}
}

// Start brings the tunnel up. It is an error to Start an already-running engine.
func (e *Engine) Start(ctx context.Context, cfg Config) (err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running {
		return errors.New("wgengine: already running")
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	e.logf = cfg.Logf
	mtu := cfg.MTU
	if mtu == 0 {
		mtu = 1420
	}

	uapi, err := buildUAPI(cfg.Mode, cfg.WGPriv, cfg.WGServerPub, cfg.DirectEndpoint)
	if err != nil {
		return err
	}

	// Select the transport bind. Everything opened here is torn down by closers on
	// any later failure, newest first.
	var (
		bind    conn.Bind
		closers []io.Closer
	)
	switch cfg.Mode {
	case ModeDirect:
		bind = conn.NewDefaultBind()
	case ModeCall:
		var peerAddr *net.UDPAddr
		if strings.TrimSpace(cfg.Peer) != "" {
			var rerr error
			peerAddr, rerr = net.ResolveUDPAddr("udp4", cfg.Peer)
			if rerr != nil {
				return fmt.Errorf("wgengine: resolve peer %q: %w", cfg.Peer, rerr)
			}
		}
		creds := carrier.TokenCreds(cfg.AppKey, cfg.VKLink, cfg.Token)
		labInCall := false
		if strings.TrimSpace(cfg.LabURL) != "" {
			exitName := cfg.LabExitName
			if exitName == "" {
				exitName = "turnvpn-exit"
			}
			lab, lerr := labcall.Join(ctx, labcall.Config{
				URL: cfg.LabURL, Room: cfg.LabRoom, Name: cfg.LabName,
				ForceRelay: cfg.LabRelay, TunnelPeer: exitName, Logf: cfg.Logf,
			})
			if lerr != nil {
				return fmt.Errorf("wgengine: lab join: %w", lerr)
			}
			closers = append(closers, lab)
			if strings.TrimSpace(cfg.TurnServer) == "" {
				labInCall = true
				waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				pc, werr := lab.WaitTunnel(waitCtx)
				cancel()
				if werr != nil {
					closeAll(closers)
					return fmt.Errorf("wgengine: lab tunnel: %w", werr)
				}
				dconn, derr := labcall.DialDTLS(ctx, pc, cfg.Secret, cfg.Identity)
				if derr != nil {
					closeAll(closers)
					return derr
				}
				closers = append(closers, dconn)
				coverRate := cfg.CoverBPS
				if coverRate == 0 {
					coverRate = cover.DefaultBytesPerSec
				}
				if coverRate < 0 {
					coverRate = 0
				}
				ccCover, stopCover := cover.AttachClientOpts(dconn, cover.Options{
					BytesPerSec: coverRate,
					Jitter:      coverJitter(cfg.CoverJitter),
				})
				closers = append(closers, closerFunc(func() error { stopCover(); return nil }))
				bind = wgbind.New(ccCover)
			}
		}
		if labInCall {
			break
		}
		if peerAddr == nil {
			closeAll(closers)
			return fmt.Errorf("wgengine: call mode needs -peer unless the in-call lab tunnel is used")
		}
		if cfg.VKPeer {
			vk, verr := vkpeer.Join(ctx, vkpeer.Config{
				AppKey: cfg.AppKey, Link: cfg.VKLink, Token: cfg.Token, Logf: cfg.Logf,
			})
			if verr != nil {
				closeAll(closers)
				return fmt.Errorf("wgengine: vk peer: %w", verr)
			}
			closers = append(closers, vk)
			if strings.TrimSpace(cfg.TurnServer) == "" && strings.TrimSpace(cfg.LabURL) == "" {
				creds = func(context.Context) (string, string, string, error) {
					u, p, a := vk.Creds()
					return u, p, a, nil
				}
			}
		}
		if strings.TrimSpace(cfg.TurnServer) != "" {
			creds = carrier.StaticCreds(cfg.TurnUser, cfg.TurnPass, cfg.TurnServer)
		}
		cc, cl, derr := carrier.Dial(ctx, carrier.Config{
			Peer:     peerAddr,
			Secret:   cfg.Secret,
			Identity: cfg.Identity,
			Creds:    creds,
			Logf:     cfg.Logf,
		})
		if derr != nil {
			closeAll(closers)
			return derr
		}
		// Keep the room membership (lab/vk) under the carrier so Stop tears the
		// tunnel down first and leaves the call afterwards.
		closers = append(closers, cl...)
		coverRate := cfg.CoverBPS
		if coverRate == 0 {
			coverRate = cover.DefaultBytesPerSec
		}
		if coverRate < 0 {
			coverRate = 0
		}
		ccCover, stopCover := cover.AttachClientOpts(cc, cover.Options{
			BytesPerSec: coverRate,
			Jitter:      coverJitter(cfg.CoverJitter),
		})
		closers = append(closers, closerFunc(func() error { stopCover(); return nil }))
		bind = wgbind.New(ccCover)
	default:
		return fmt.Errorf("wgengine: unknown mode %q", cfg.Mode)
	}
	fail := func(e error) error {
		closeAll(closers)
		return e
	}

	// Create the tun and configure WireGuard over the chosen bind.
	tunDev, ifname, terr := e.plat.createTUN(mtu)
	if terr != nil {
		return fail(fmt.Errorf("wgengine: create tun: %w", terr))
	}
	closers = append(closers, tunDev)

	dev := device.NewDevice(tunDev, bind, device.NewLogger(device.LogLevelError, "wgengine "))
	closers = append(closers, closerFunc(func() error { dev.Close(); return nil }))
	if err := dev.IpcSet(uapi); err != nil {
		return fail(fmt.Errorf("wgengine: wireguard config: %w", err))
	}

	// Route the transport's own packets around the tunnel BEFORE pointing the
	// default route at the utun, so the handshake can leave the machine. These are
	// few (the VPS / TURN relay) and must be in place first.
	routeCleanup, rerr := e.plat.installBypassRoutes(cfg.BypassHosts, cfg.Logf)
	if rerr != nil {
		return fail(fmt.Errorf("wgengine: bypass routes: %w", rerr))
	}
	closers = append(closers, closerFunc(routeCleanup))

	if err := e.plat.configureInterface(ifname, cfg.WGAddr, mtu); err != nil {
		return fail(fmt.Errorf("wgengine: configure %s: %w", ifname, err))
	}
	if err := dev.Up(); err != nil {
		return fail(fmt.Errorf("wgengine: wireguard up: %w", err))
	}
	if err := e.plat.routeDefaultVia(ifname, cfg.Logf); err != nil {
		return fail(fmt.Errorf("wgengine: default route: %w", err))
	}

	// Split-tunnel networks (potentially thousands of RU CIDRs) are installed in the
	// background AFTER the tunnel is up, so connect stays fast; they populate over a
	// few seconds. Until a CIDR's route lands it transiently uses the tunnel.
	splitCleanup, serr := e.plat.installSplitRoutes(cfg.BypassCIDRs, cfg.Logf)
	if serr != nil {
		return fail(fmt.Errorf("wgengine: split routes: %w", serr))
	}
	// Kept out of closers (see the field doc): run by FinishCleanup after Stop.
	e.splitCleanup = splitCleanup

	e.dev = dev
	e.closers = closers
	e.ifname = ifname
	e.running = true
	cfg.Logf("wgengine: up on %s (mode=%s)", ifname, cfg.Mode)
	return nil
}

// Stop tears the tunnel and transport down. It is a no-op if not running.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running {
		return
	}
	closeAll(e.closers)
	e.dev = nil
	e.closers = nil
	e.ifname = ""
	e.running = false
	e.logf("wgengine: stopped")
}

// FinishCleanup runs the deferred split-tunnel route deletion (the slow bulk delete
// kept out of Stop). Call it after Stop and after the UI has been told the tunnel is
// down. It is a no-op if there is nothing to clean, and safe to call more than once.
func (e *Engine) FinishCleanup() {
	e.mu.Lock()
	sc := e.splitCleanup
	e.splitCleanup = nil
	e.mu.Unlock()
	if sc != nil {
		_ = sc()
	}
}

// WaitDead blocks until the running device dies on its own (e.g. the transport
// dropped), or ctx is done. It returns immediately if not running.
func (e *Engine) WaitDead(ctx context.Context) {
	e.mu.Lock()
	dev := e.dev
	e.mu.Unlock()
	if dev == nil {
		return
	}
	// device.Wait() RETURNS a channel that is closed when the device stops; it does
	// not block. Receive from it (don't just call and discard, or WaitDead returns
	// instantly and tears the tunnel down the moment it comes up).
	select {
	case <-dev.Wait():
	case <-ctx.Done():
	}
}

// realPlatform wires the engine to the per-OS tun/routing helpers (netconfig_*.go).
type realPlatform struct{}

func (realPlatform) createTUN(mtu int) (tunDevice, string, error) { return createTUN(mtu) }
func (realPlatform) configureInterface(ifname, cidr string, mtu int) error {
	return configureInterface(ifname, cidr, mtu)
}
func (realPlatform) routeDefaultVia(ifname string, logf func(string, ...any)) error {
	return routeDefaultVia(ifname, logf)
}
func (realPlatform) installBypassRoutes(hosts []string, logf func(string, ...any)) (func() error, error) {
	return installBypassRoutes(hosts, logf)
}
func (realPlatform) installSplitRoutes(cidrs []string, logf func(string, ...any)) (func() error, error) {
	return installSplitRoutes(cidrs, logf)
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// coverJitter maps Config.CoverJitter onto cover.Options.Jitter: 0 keeps the
// package default, negative turns jitter off.
func coverJitter(v float64) float64 {
	if v == 0 {
		return cover.DefaultJitter
	}
	if v < 0 {
		return 0
	}
	return v
}

// hostIP extracts the bare IP string from "host" or "host:port", resolving a name.
func hostIP(hostport string) (string, error) {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.String(), nil
	}
	ips, err := net.LookupIP(h)
	if err != nil {
		return "", err
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			return v4.String(), nil
		}
	}
	if len(ips) > 0 {
		return ips[0].String(), nil
	}
	return "", fmt.Errorf("wgengine: no address for %q", hostport)
}
