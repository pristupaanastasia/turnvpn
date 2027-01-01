package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ruGeoURL is the authoritative "all Russian IPv4 allocations" list (country-level
// geo), aggregated into CIDRs. Fetched and cached so the split tunnel routes RU
// traffic by geo, not a hand list.
const ruGeoURL = "https://www.ipdeny.com/ipblocks/data/aggregated/ru-aggregated.zone"

// ruDirectList is the bundled split-tunnel list (CIDRs + hostnames) routed around
// the tunnel when SplitRU is on. Editable at desktop/ru-direct.txt.
//
//go:embed ru-direct.txt
var ruDirectList string

// parseRUList returns the non-comment, non-empty entries of the bundled list.
func parseRUList() []string {
	var out []string
	for _, line := range strings.Split(ruDirectList, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// App is the GUI controller. It owns no privileged state itself: the actual tunnel
// runs in the turnvpn-desktop CLI as root (it creates a utun and edits routes). The
// GUI launches that CLI once under a macOS admin prompt and then controls it through
// a run directory — a 0600 session config (so no secret is passed on the command
// line), a status file the CLI writes while up, and a stop file the GUI touches to
// disconnect (so disconnecting needs no second admin prompt).
type App struct {
	ctx context.Context
	dir string // ~/.holubvpn
}

// Config is the persisted client configuration, shared field-for-field with the
// CLI's -config file (snake_case JSON). Secrets live here in plaintext under the
// user's home; acceptable for a personal research tool, to be moved to the Keychain
// later.
type Config struct {
	Mode        string `json:"mode"`          // "direct" | "call"
	WGKey       string `json:"wg_key"`        // this device's private key (hex)
	WGPub       string `json:"wg_pub"`        // this device's public key (hex, shown in UI)
	WGServerPub string `json:"wg_server_pub"` // server public key (hex)
	WGAddr      string `json:"wg_addr"`       // tunnel address CIDR
	MTU         int    `json:"mtu"`

	Endpoint string `json:"endpoint"` // direct: VPS public wg0 host:port

	Peer     string `json:"peer"` // call: VPS exit host:port (DTLS)
	Secret   string `json:"secret"`
	Identity string `json:"identity"`
	VKLink   string `json:"vk_link"`
	Token    string `json:"token"`
	AppKey   string `json:"app_key"`

	TurnServer string `json:"turn_server"` // call: explicit TURN host:port; empty = VK call creds
	TurnUser   string `json:"turn_user"`
	TurnPass   string `json:"turn_pass"`
	LabURL     string `json:"lab_url"` // call: turnlab page/signaling URL; joins as a WebRTC peer
	LabRoom    string `json:"lab_room"`
	LabName    string `json:"lab_name"`
	LabRelay   *bool  `json:"lab_relay"`
	VKPeer     bool   `json:"vk_peer"`

	SplitRU     bool     `json:"split_ru"`     // route Russian services around the tunnel
	BypassCIDRs []string `json:"bypass_cidrs"` // filled from the bundled list at connect
	Cover       string   `json:"cover"`        // call mode: cover bitrate, "off", or empty = default
	CoverJitter string   `json:"cover_jitter"` // call mode: cover jitter, "off", or empty = default
}

// Status is what the UI polls.
type Status struct {
	Running bool   `json:"running"`
	Mode    string `json:"mode"`
	Iface   string `json:"iface"`
	Started string `json:"started"`
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	home, _ := os.UserHomeDir()
	a.dir = filepath.Join(home, ".holubvpn")
	_ = os.MkdirAll(a.runDir(), 0o700)
}

func (a *App) runDir() string      { return filepath.Join(a.dir, "run") }
func (a *App) configPath() string  { return filepath.Join(a.dir, "config.json") }
func (a *App) sessionPath() string { return filepath.Join(a.runDir(), "session.json") }
func (a *App) stopPath() string    { return filepath.Join(a.runDir(), "stop") }
func (a *App) statusPath() string  { return filepath.Join(a.runDir(), "status.json") }
func (a *App) logPath() string     { return filepath.Join(a.runDir(), "cli.log") }

// GetConfig returns the saved config (with sensible defaults on first run).
func (a *App) GetConfig() Config {
	var c Config
	if b, err := os.ReadFile(a.configPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Mode == "" {
		c.Mode = "direct"
	}
	if c.WGAddr == "" {
		c.WGAddr = "10.6.0.2/32"
	}
	if c.MTU == 0 {
		c.MTU = 1420
	}
	return c
}

// SaveConfig persists the config (0600 — it holds the private key and secret).
func (a *App) SaveConfig(c Config) error {
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(a.configPath(), b, 0o600)
}

// GenerateKeypair runs the CLI's keygen (no root) and returns "<privHex> <pubHex>".
func (a *App) GenerateKeypair() (map[string]string, error) {
	bin, err := a.binary()
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(bin, "-genkey").Output()
	if err != nil {
		return nil, fmt.Errorf("genkey: %w", err)
	}
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) != 2 {
		return nil, fmt.Errorf("genkey: unexpected output")
	}
	return map[string]string{"priv": parts[0], "pub": parts[1]}, nil
}

// ExitCountry geolocates the configured VPS endpoint (the exit) and returns a
// "<flag> <country>" label, e.g. "🇫🇷 France", or "" on failure. It looks up the
// server IP so the result is the exit country regardless of routing.
func (a *App) ExitCountry() string {
	c := a.GetConfig()
	hostport := c.Endpoint
	if c.Mode == "call" {
		hostport = c.Peer
	}
	host := strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" {
		return ""
	}
	ip := host
	if net.ParseIP(host) == nil {
		ips, err := net.LookupIP(host)
		if err != nil || len(ips) == 0 {
			return ""
		}
		ip = ips[0].String()
	}
	body, err := httpGet("https://ipwho.is/"+ip, 6*time.Second)
	if err != nil {
		return ""
	}
	var r struct {
		Country     string `json:"country"`
		CountryCode string `json:"country_code"`
	}
	if json.Unmarshal(body, &r) != nil || r.Country == "" {
		return ""
	}
	return strings.TrimSpace(flagEmoji(r.CountryCode) + " " + ruCountry(r.CountryCode, r.Country))
}

// ruCountryNames maps ISO country codes to Russian names (common exit countries);
// anything else falls back to the geo service's English name.
var ruCountryNames = map[string]string{
	"FR": "Франция", "DE": "Германия", "NL": "Нидерланды", "FI": "Финляндия",
	"SE": "Швеция", "GB": "Великобритания", "US": "США", "RU": "Россия",
	"UA": "Украина", "PL": "Польша", "CZ": "Чехия", "AT": "Австрия",
	"CH": "Швейцария", "IT": "Италия", "ES": "Испания", "PT": "Португалия",
	"RO": "Румыния", "BG": "Болгария", "LT": "Литва", "LV": "Латвия",
	"EE": "Эстония", "NO": "Норвегия", "DK": "Дания", "IE": "Ирландия",
	"BE": "Бельгия", "HU": "Венгрия", "GR": "Греция", "TR": "Турция",
	"CA": "Канада", "JP": "Япония", "SG": "Сингапур", "HK": "Гонконг",
	"AU": "Австралия", "IN": "Индия", "BR": "Бразилия", "KZ": "Казахстан",
	"AM": "Армения", "GE": "Грузия", "AZ": "Азербайджан", "MD": "Молдова",
	"BY": "Беларусь", "RS": "Сербия", "HR": "Хорватия", "SI": "Словения",
	"SK": "Словакия", "LU": "Люксембург", "IS": "Исландия", "AE": "ОАЭ",
	"IL": "Израиль", "CN": "Китай", "KR": "Южная Корея", "MX": "Мексика",
	"ZA": "ЮАР", "CY": "Кипр", "MT": "Мальта",
}

func ruCountry(cc, fallback string) string {
	if n, ok := ruCountryNames[strings.ToUpper(cc)]; ok {
		return n
	}
	return fallback
}

// flagEmoji turns a 2-letter ISO country code into its flag emoji.
func flagEmoji(cc string) string {
	if len(cc) != 2 {
		return ""
	}
	cc = strings.ToUpper(cc)
	const base = 0x1F1E6
	return string(rune(base+int(cc[0]-'A'))) + string(rune(base+int(cc[1]-'A')))
}

// Status reports whether the tunnel is up, from the CLI's status file.
func (a *App) Status() Status {
	b, err := os.ReadFile(a.statusPath())
	if err != nil {
		return Status{Running: false}
	}
	var s Status
	if err := json.Unmarshal(b, &s); err != nil {
		return Status{Running: false}
	}
	s.Running = true
	return s
}

// Connect starts the tunnel in the given mode (or the saved mode if empty). It
// writes a 0600 session config, clears any stale stop file, and launches the CLI
// once under an admin prompt. It returns after the CLI reports itself up (status
// file appears) or a timeout, surfacing the CLI log on failure.
func (a *App) Connect(mode string) error {
	if a.Status().Running {
		return fmt.Errorf("already connected")
	}
	bin, err := a.binary()
	if err != nil {
		return err
	}
	c := a.GetConfig()
	if mode != "" {
		c.Mode = mode
	}
	if c.Mode != "direct" && c.Mode != "call" {
		return fmt.Errorf("pick a mode (direct or call)")
	}
	if c.WGKey == "" || c.WGServerPub == "" {
		return fmt.Errorf("set your keys and the server key in Settings first")
	}
	if c.Mode == "direct" && c.Endpoint == "" {
		return fmt.Errorf("direct mode needs the VPS endpoint in Settings")
	}
	if c.Mode == "call" && (c.Peer == "" || c.Secret == "") {
		return fmt.Errorf("call mode needs the peer and secret")
	}
	if c.Mode == "call" && c.TurnServer != "" && (c.TurnUser == "" || c.TurnPass == "") {
		return fmt.Errorf("call mode with a TURN server needs the TURN username and password")
	}
	if c.Mode == "call" && c.TurnServer == "" && c.LabURL == "" && c.Token == "" {
		return fmt.Errorf("call mode needs a fresh call token, a turnlab URL, or a TURN server with username and password")
	}

	// A just-disconnected helper may still be finishing its split-route cleanup in
	// the background; wait for it to exit so our new routes don't race its deletes.
	for i := 0; i < 40 && helperRunning(); i++ {
		time.Sleep(500 * time.Millisecond)
	}

	if err := os.MkdirAll(a.runDir(), 0o700); err != nil {
		return err
	}
	_ = os.Remove(a.stopPath())
	_ = os.Remove(a.statusPath())

	// Expand the split-tunnel list into the session only when enabled: the full RU
	// geo CIDRs plus the custom domains/CIDRs from the bundled list.
	if c.SplitRU {
		c.BypassCIDRs = append(a.ruGeoCIDRs(), parseRUList()...)
	} else {
		c.BypassCIDRs = nil
	}

	sess, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.sessionPath(), sess, 0o600); err != nil {
		return err
	}

	// One admin prompt: launch the CLI as root, backgrounded and detached, logging
	// to the run dir. All three streams are redirected and stdin comes from
	// /dev/null, so `do shell script` returns immediately while the child keeps
	// running — nohup is both unnecessary and fails under osascript ("can't detach
	// from console"). Paths are space-free (~/.holubvpn), single-quoted for the
	// shell; the whole script is escaped for the AppleScript string literal.
	script := fmt.Sprintf("'%s' -config '%s' -stopfile '%s' -statusfile '%s' >'%s' 2>&1 </dev/null &",
		bin, a.sessionPath(), a.stopPath(), a.statusPath(), a.logPath())
	osa := fmt.Sprintf("do shell script %q with administrator privileges", script)
	if out, err := exec.Command("osascript", "-e", osa).CombinedOutput(); err != nil {
		return fmt.Errorf("launch (admin): %v: %s", err, strings.TrimSpace(string(out)))
	}

	// Wait for the CLI to come up (handshake + routes take a moment).
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		if a.Status().Running {
			return nil
		}
		time.Sleep(400 * time.Millisecond)
	}
	return fmt.Errorf("did not come up in time: %s", a.tailLog())
}

// Disconnect asks the running CLI to stop by touching the stop file (no admin
// prompt), then waits for the status file to disappear.
func (a *App) Disconnect() error {
	if !a.Status().Running {
		return nil
	}
	if err := os.WriteFile(a.stopPath(), []byte("stop\n"), 0o644); err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if !a.Status().Running {
			_ = os.Remove(a.stopPath())
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("did not stop in time")
}

// binary resolves the turnvpn-desktop CLI: an explicit override, then next to the
// GUI executable (how the packaged .app ships it), then the user's go bin, then PATH.
func (a *App) binary() (string, error) {
	if p := strings.TrimSpace(os.Getenv("HOLUBVPN_DESKTOP_BIN")); p != "" {
		if fileExists(p) {
			return p, nil
		}
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "turnvpn-desktop")
		if fileExists(cand) {
			return cand, nil
		}
		// Packaged macOS .app: Contents/MacOS/<gui> alongside the helper.
		cand = filepath.Join(filepath.Dir(exe), "..", "Resources", "turnvpn-desktop")
		if fileExists(cand) {
			return filepath.Clean(cand), nil
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		cand := filepath.Join(home, "go", "bin", "turnvpn-desktop")
		if fileExists(cand) {
			return cand, nil
		}
	}
	if p, err := exec.LookPath("turnvpn-desktop"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("turnvpn-desktop helper not found (build it with scripts/build-desktop.sh)")
}

func (a *App) tailLog() string {
	b, err := os.ReadFile(a.logPath())
	if err != nil {
		return "(no log)"
	}
	s := strings.TrimSpace(string(b))
	if len(s) > 400 {
		s = s[len(s)-400:]
	}
	return s
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// helperRunning reports whether a turnvpn-desktop tunnel process is still alive
// (e.g. finishing split-route cleanup after a disconnect).
func helperRunning() bool {
	out, _ := exec.Command("pgrep", "-f", "turnvpn-desktop -config").Output()
	return len(strings.TrimSpace(string(out))) > 0
}

func (a *App) ruGeoPath() string { return filepath.Join(a.dir, "ru-geo.zone") }

// ruGeoCIDRs returns the full RU geo CIDR list, from a <24h cache or a fresh fetch;
// on fetch failure it falls back to any cached copy (even stale), else empty.
func (a *App) ruGeoCIDRs() []string {
	path := a.ruGeoPath()
	if fi, err := os.Stat(path); err == nil && time.Since(fi.ModTime()) < 24*time.Hour {
		if c := readCIDRLines(path); len(c) > 0 {
			return c
		}
	}
	if body, err := httpGet(ruGeoURL, 20*time.Second); err == nil && len(body) > 0 {
		_ = os.MkdirAll(a.dir, 0o700)
		_ = os.WriteFile(path, body, 0o644)
		return parseCIDRLines(string(body))
	}
	return readCIDRLines(path) // stale fallback
}

func httpGet(url string, timeout time.Duration) ([]byte, error) {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

func readCIDRLines(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseCIDRLines(string(b))
}

func parseCIDRLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}
