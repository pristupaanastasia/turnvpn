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
// on macOS only. It is the headless core that the GUI app (desktop/, Wails) drives:
// the GUI launches it once under an admin prompt and controls it afterwards through
// the -stopfile / -statusfile seam, so no secret is ever passed on the command line
// (the GUI writes a 0600 -config file) and disconnecting needs no second prompt.
//
// Example (direct, manual):
//
//	sudo turnvpn-desktop -mode direct \
//	  -endpoint 203.0.113.9:51820 -wg-addr 10.6.0.2/32 \
//	  -wg-key <hex> -wg-server-pub <hex>
//
// Key generation needs no root:  turnvpn-desktop -genkey  -> "<privHex> <pubHex>"
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/pristupaanastasia/turnvpn/internal/cover"
	"github.com/pristupaanastasia/turnvpn/internal/wgengine"
	"github.com/pristupaanastasia/turnvpn/internal/wgkey"
)

// fileConfig is the on-disk config the GUI writes (0600) so no secret reaches the
// command line. Field names are snake_case to read well in the GUI's store.
type fileConfig struct {
	Mode        string   `json:"mode"`
	WGKey       string   `json:"wg_key"`
	WGServerPub string   `json:"wg_server_pub"`
	WGAddr      string   `json:"wg_addr"`
	MTU         int      `json:"mtu"`
	Endpoint    string   `json:"endpoint"`
	Peer        string   `json:"peer"`
	Secret      string   `json:"secret"`
	Identity    string   `json:"identity"`
	VKLink      string   `json:"vk_link"`
	Token       string   `json:"token"`
	AppKey      string   `json:"app_key"`
	TurnServer  string   `json:"turn_server"`
	TurnUser    string   `json:"turn_user"`
	TurnPass    string   `json:"turn_pass"`
	LabURL      string   `json:"lab_url"`
	LabRoom     string   `json:"lab_room"`
	LabName     string   `json:"lab_name"`
	LabRelay    *bool    `json:"lab_relay"`
	VKPeer      bool     `json:"vk_peer"`
	Bypass      []string `json:"bypass"`
	BypassCIDRs []string `json:"bypass_cidrs"`
	Cover       string   `json:"cover"`        // call mode: bitrate, "off", or empty = default
	CoverJitter string   `json:"cover_jitter"` // call mode: jitter fraction/percent, "off", or empty = default
}

// cliOpts is the parsed command line.
type cliOpts struct {
	fc                               fileConfig
	genkey                           bool
	configPath, stopFile, statusFile string
}

// parseCLI parses args into options on a private FlagSet (so it is testable and does
// not touch the global flag state).
func parseCLI(args []string) (cliOpts, error) {
	fs := flag.NewFlagSet("turnvpn-desktop", flag.ContinueOnError)
	genkey := fs.Bool("genkey", false, "print a fresh WireGuard keypair as \"<privHex> <pubHex>\" and exit (no root)")
	configPath := fs.String("config", "", "load the whole config from this JSON file (GUI mode; keeps secrets off the command line)")
	stopFile := fs.String("stopfile", "", "disconnect cleanly when this file appears (GUI control seam)")
	statusFile := fs.String("statusfile", "", "write {pid,mode,iface,started} here while connected (GUI control seam)")

	mode := fs.String("mode", "direct", "transport: direct | call")
	wgKey := fs.String("wg-key", env("TURNVPN_WG_KEY"), "this device's WireGuard private key (hex)")
	wgServerPub := fs.String("wg-server-pub", env("TURNVPN_WG_SERVER_PUB"), "server's WireGuard public key (hex)")
	wgAddr := fs.String("wg-addr", "10.6.0.2/32", "this device's tunnel address (CIDR)")
	mtu := fs.Int("mtu", 1420, "tun MTU")
	endpoint := fs.String("endpoint", "", "direct mode: VPS public wg0 endpoint host:port")
	peer := fs.String("peer", "", "call mode: VPS exit host:port (DTLS listener)")
	secret := fs.String("secret", env("TURNVPN_SECRET"), "call mode: DTLS shared secret")
	identity := fs.String("identity", "", "call mode: PSK identity for a server keyring (optional)")
	vkLink := fs.String("vk-link", "", "call mode: vk.ru/call/join/<token>")
	token := fs.String("token", "", "call mode: per-call guest token (past the captcha)")
	appKey := fs.String("app-key", "", "call mode: OK application key")
	turnServer := fs.String("turn-server", "", "call mode: TURN host:port; when set, VK credentials are not used")
	turnUser := fs.String("turn-user", "", "call mode: TURN username for -turn-server")
	turnPass := fs.String("turn-pass", env("TURNVPN_TURN_PASS"), "call mode: TURN password for -turn-server")
	labURL := fs.String("lab-url", "", "call mode: turnlab page or signaling URL; joins the lab room as a WebRTC peer")
	labRoom := fs.String("lab-room", "lab", "call mode: turnlab room name")
	labName := fs.String("lab-name", "turnvpn", "call mode: display name in the turnlab room")
	labRelay := fs.Bool("lab-relay", true, "call mode: force ICE relay through the lab TURN")
	vkPeer := fs.Bool("vk-peer", false, "call mode: also join the VK call as a WebRTC participant")
	bypass := fs.String("bypass", "", "comma-separated hosts to route around the tunnel (transport endpoints)")
	bypassCIDRs := fs.String("bypass-cidrs", "", "comma-separated CIDRs routed around the tunnel (split tunnel, e.g. Russian subnets)")
	coverTarget := fs.String("cover", env("TURNVPN_COVER"), "call mode: upstream cover-traffic target, e.g. 512kbit (empty = default 512kbit; 0/off disables; or env TURNVPN_COVER)")
	coverJitterFlag := fs.String("cover-jitter", env("TURNVPN_COVER_JITTER"), "call mode: cover interval jitter, e.g. 0.3 or 30% (empty = default 0.3; 0/off disables; or env TURNVPN_COVER_JITTER)")
	if err := fs.Parse(args); err != nil {
		return cliOpts{}, err
	}
	return cliOpts{
		fc: fileConfig{
			Mode: *mode, WGKey: *wgKey, WGServerPub: *wgServerPub, WGAddr: *wgAddr, MTU: *mtu,
			Endpoint: *endpoint, Peer: *peer, Secret: *secret, Identity: *identity,
			VKLink: *vkLink, Token: *token, AppKey: *appKey,
			TurnServer: *turnServer, TurnUser: *turnUser, TurnPass: *turnPass,
			LabURL: *labURL, LabRoom: *labRoom, LabName: *labName, LabRelay: labRelay, VKPeer: *vkPeer,
			Bypass: splitCSV(*bypass), BypassCIDRs: splitCSV(*bypassCIDRs),
			Cover: *coverTarget, CoverJitter: *coverJitterFlag,
		},
		genkey:     *genkey,
		configPath: *configPath,
		stopFile:   *stopFile,
		statusFile: *statusFile,
	}, nil
}

// printKeypair writes a fresh WireGuard keypair as "<privHex> <pubHex>".
func printKeypair(w io.Writer) error {
	priv, pub, err := wgkey.Generate()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s\n", priv, pub)
	return err
}

// resolveConfig returns the effective config: the config file if one was given, else
// the flag-built one, with defaults applied.
func resolveConfig(o cliOpts) (fileConfig, error) {
	fc := o.fc
	if o.configPath != "" {
		loaded, err := loadConfig(o.configPath)
		if err != nil {
			return fileConfig{}, err
		}
		fc = loaded
	}
	fc = fc.withDefaults()
	if _, err := cover.ParseTarget(fc.Cover); err != nil {
		return fileConfig{}, err
	}
	if _, err := cover.ParseJitter(fc.CoverJitter); err != nil {
		return fileConfig{}, err
	}
	return fc, nil
}

func main() {
	log.SetFlags(0)

	opts, err := parseCLI(os.Args[1:])
	if err != nil {
		os.Exit(2)
	}
	if opts.genkey {
		if err := printKeypair(os.Stdout); err != nil {
			log.Fatalf("turnvpn-desktop: genkey: %v", err)
		}
		return
	}

	fc, err := resolveConfig(opts)
	if err != nil {
		log.Fatalf("turnvpn-desktop: config: %v", err)
	}

	if os.Geteuid() != 0 {
		log.Fatal("turnvpn-desktop: must run as root (creates a utun and edits routes); use sudo")
	}

	cfg := fc.engineConfig(func(f string, a ...any) { log.Printf(f, a...) })

	eng := wgengine.New()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := eng.Start(ctx, cfg); err != nil {
		log.Fatalf("turnvpn-desktop: %v", err)
	}
	log.Printf("turnvpn-desktop: connected (%s) on %s — stop via signal or stopfile", cfg.Mode, eng.Iface())
	writeStatus(opts.statusFile, fc.Mode, eng.Iface())
	defer removeStatus(opts.statusFile)

	// Disconnect cleanly on signal, on the GUI's stopfile, or if the tunnel dies.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	dead := make(chan struct{})
	go func() { eng.WaitDead(context.Background()); close(dead) }()

	reason := waitForStop(sig, dead, opts.stopFile)
	log.Printf("turnvpn-desktop: disconnecting (%s)", reason)
	eng.Stop()                    // fast: tunnel down, default route restored
	removeStatus(opts.statusFile) // UI sees "disconnected" immediately
	eng.FinishCleanup()           // slow: delete split-tunnel routes (user already unblocked)
	log.Print("turnvpn-desktop: cleanup done")
}

func waitForStop(sig <-chan os.Signal, dead <-chan struct{}, stopFile string) string {
	var tick <-chan time.Time
	if stopFile != "" {
		_ = os.Remove(stopFile) // start clean; the GUI creates it to request stop
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		tick = t.C
	}
	for {
		select {
		case <-sig:
			return "signal"
		case <-dead:
			return "transport dropped"
		case <-tick:
			if _, err := os.Stat(stopFile); err == nil {
				return "stopfile"
			}
		}
	}
}

// withDefaults fills the fields that have a sensible default when left empty.
func (fc fileConfig) withDefaults() fileConfig {
	if fc.MTU == 0 {
		fc.MTU = 1420
	}
	if fc.WGAddr == "" {
		fc.WGAddr = "10.6.0.2/32"
	}
	return fc
}

// engineConfig maps the on-disk config onto the engine's config, adding the
// transport endpoint to the bypass list.
func (fc fileConfig) engineConfig(logf func(string, ...any)) wgengine.Config {
	return wgengine.Config{
		Mode:           wgengine.Mode(fc.Mode),
		WGPriv:         fc.WGKey,
		WGServerPub:    fc.WGServerPub,
		WGAddr:         fc.WGAddr,
		MTU:            fc.MTU,
		DirectEndpoint: fc.Endpoint,
		Peer:           fc.Peer,
		Secret:         fc.Secret,
		Identity:       fc.Identity,
		VKLink:         fc.VKLink,
		Token:          fc.Token,
		AppKey:         fc.AppKey,
		TurnServer:     fc.TurnServer,
		TurnUser:       fc.TurnUser,
		TurnPass:       fc.TurnPass,
		LabURL:         fc.LabURL,
		LabRoom:        fc.LabRoom,
		LabName:        fc.LabName,
		LabRelay:       labRelayDefault(fc.LabRelay),
		VKPeer:         fc.VKPeer,
		BypassHosts:    bypassHosts(fc),
		BypassCIDRs:    fc.BypassCIDRs,
		CoverBPS:       coverBPS(fc.Cover),
		CoverJitter:    coverJitter(fc.CoverJitter),
		Logf:           logf,
	}
}

// coverBPS maps the CLI/JSON cover setting onto wgengine.Config. Empty keeps the
// engine default (on). "off"/"0" becomes negative so the engine disables cover.
// A bad value also disables rather than crashing the helper after the GUI has
// already prompted for root; parseCLI/resolveConfig validate earlier when possible.
func labRelayDefault(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}

func coverBPS(s string) int {
	n, err := cover.ParseTarget(s)
	if err != nil {
		return -1
	}
	if n == 0 && s != "" {
		return -1
	}
	return n
}

// coverJitter maps the CLI/JSON jitter setting onto wgengine.Config. Empty keeps
// the engine default. "off"/"0" becomes negative so the engine disables jitter.
func coverJitter(s string) float64 {
	n, err := cover.ParseJitter(s)
	if err != nil {
		return -1
	}
	if n == 0 {
		return -1
	}
	return n
}

func loadConfig(path string) (fileConfig, error) {
	var fc fileConfig
	b, err := os.ReadFile(path)
	if err != nil {
		return fc, err
	}
	if err := json.Unmarshal(b, &fc); err != nil {
		return fc, fmt.Errorf("parse %s: %w", path, err)
	}
	return fc, nil
}

func writeStatus(path, mode, iface string) {
	if path == "" {
		return
	}
	b, _ := json.Marshal(struct {
		PID     int    `json:"pid"`
		Mode    string `json:"mode"`
		Iface   string `json:"iface"`
		Started string `json:"started"`
	}{os.Getpid(), mode, iface, time.Now().UTC().Format(time.RFC3339)})
	// World-readable: the GUI runs as the user, this process as root.
	if err := os.WriteFile(path, b, 0o644); err != nil {
		log.Printf("turnvpn-desktop: write statusfile: %v", err)
	}
}

func removeStatus(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

func env(k string) string { return strings.TrimSpace(os.Getenv(k)) }

func splitCSV(csv string) []string {
	var out []string
	for _, h := range strings.Split(csv, ",") {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// bypassHosts builds the route-around-the-tunnel list: whatever the config lists,
// plus the transport's own endpoint (the VPS in direct mode, the explicit peer in
// call mode — the TURN relay IP must be added explicitly until the carrier reports
// it).
func bypassHosts(fc fileConfig) []string {
	out := append([]string(nil), fc.Bypass...)
	switch wgengine.Mode(fc.Mode) {
	case wgengine.ModeDirect:
		if fc.Endpoint != "" {
			out = append(out, fc.Endpoint)
		}
	case wgengine.ModeCall:
		if fc.Peer != "" {
			out = append(out, fc.Peer)
		}
		if fc.TurnServer != "" {
			out = append(out, fc.TurnServer)
		}
	}
	return out
}
