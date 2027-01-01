package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pristupaanastasia/turnvpn/internal/cover"
	"github.com/pristupaanastasia/turnvpn/internal/wgengine"
)

func TestSplitCSV(t *testing.T) {
	got := splitCSV(" a , ,b,c ")
	want := []string{"a", "b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitCSV = %v, want %v", got, want)
	}
	if got := splitCSV(""); got != nil {
		t.Errorf("splitCSV(\"\") = %v, want nil", got)
	}
}

func TestBypassHostsAddsTransportEndpoint(t *testing.T) {
	direct := bypassHosts(fileConfig{Mode: string(wgengine.ModeDirect), Endpoint: "vps:51820", Bypass: []string{"8.8.8.8"}})
	if !contains(direct, "vps:51820") || !contains(direct, "8.8.8.8") {
		t.Errorf("direct bypass = %v, want VPS endpoint + extras", direct)
	}
	call := bypassHosts(fileConfig{Mode: string(wgengine.ModeCall), Peer: "vps:56000", TurnServer: "turn.example:3478"})
	if !contains(call, "vps:56000") || !contains(call, "turn.example:3478") {
		t.Errorf("call bypass = %v, want the peer and the TURN server", call)
	}
}

func TestLoadConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")
	orig := fileConfig{
		Mode: "direct", WGKey: "aa", WGServerPub: "bb", WGAddr: "10.6.0.9/32",
		MTU: 1380, Endpoint: "vps:51820", Bypass: []string{"1.1.1.1"},
	}
	b, _ := json.Marshal(orig)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig(path)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if !reflect.DeepEqual(got, orig) {
		t.Errorf("loadConfig round trip = %+v, want %+v", got, orig)
	}
	if _, err := loadConfig(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("loadConfig(missing): want error")
	}
	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(path); err == nil {
		t.Error("loadConfig(bad json): want error")
	}
}

func TestWriteAndRemoveStatus(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "status.json")
	writeStatus(path, "direct", "utun7")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("status not written: %v", err)
	}
	var s struct {
		PID   int    `json:"pid"`
		Mode  string `json:"mode"`
		Iface string `json:"iface"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("status json: %v", err)
	}
	if s.Mode != "direct" || s.Iface != "utun7" || s.PID != os.Getpid() {
		t.Errorf("status = %+v", s)
	}
	removeStatus(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("status file not removed")
	}
	// Empty path is a tolerated no-op.
	writeStatus("", "direct", "utun7")
	removeStatus("")
}

func TestWithDefaults(t *testing.T) {
	got := fileConfig{}.withDefaults()
	if got.MTU != 1420 {
		t.Errorf("MTU = %d, want 1420", got.MTU)
	}
	if got.WGAddr != "10.6.0.2/32" {
		t.Errorf("WGAddr = %q, want 10.6.0.2/32", got.WGAddr)
	}
	kept := fileConfig{MTU: 1380, WGAddr: "10.6.0.9/32"}.withDefaults()
	if kept.MTU != 1380 || kept.WGAddr != "10.6.0.9/32" {
		t.Errorf("withDefaults overwrote set values: %+v", kept)
	}
}

func TestEngineConfigMapping(t *testing.T) {
	fc := fileConfig{
		Mode: "direct", WGKey: "aa", WGServerPub: "bb", WGAddr: "10.6.0.2/32",
		MTU: 1420, Endpoint: "vps:51820", Secret: "s", Identity: "id",
		VKLink: "lnk", Token: "tok", AppKey: "ak", Peer: "vps:56000",
	}
	cfg := fc.engineConfig(nil)
	if string(cfg.Mode) != "direct" || cfg.WGPriv != "aa" || cfg.WGServerPub != "bb" ||
		cfg.DirectEndpoint != "vps:51820" || cfg.Secret != "s" || cfg.Identity != "id" ||
		cfg.VKLink != "lnk" || cfg.Token != "tok" || cfg.AppKey != "ak" || cfg.MTU != 1420 {
		t.Errorf("engineConfig mapping wrong: %+v", cfg)
	}
	if !contains(cfg.BypassHosts, "vps:51820") {
		t.Errorf("direct bypass missing endpoint: %v", cfg.BypassHosts)
	}
}

func TestParseCLI(t *testing.T) {
	o, err := parseCLI([]string{
		"-mode", "call", "-wg-key", "aa", "-wg-server-pub", "bb",
		"-peer", "vps:56000", "-secret", "s", "-token", "tok",
		"-bypass", "1.1.1.1,2.2.2.2", "-statusfile", "/tmp/st", "-stopfile", "/tmp/sp",
	})
	if err != nil {
		t.Fatalf("parseCLI: %v", err)
	}
	if o.fc.Mode != "call" || o.fc.WGKey != "aa" || o.fc.Peer != "vps:56000" ||
		o.fc.Token != "tok" || o.statusFile != "/tmp/st" || o.stopFile != "/tmp/sp" {
		t.Errorf("parsed opts wrong: %+v", o)
	}
	if len(o.fc.Bypass) != 2 {
		t.Errorf("bypass = %v, want 2 entries", o.fc.Bypass)
	}

	g, err := parseCLI([]string{"-genkey"})
	if err != nil || !g.genkey {
		t.Errorf("genkey flag not parsed: %+v err=%v", g, err)
	}

	if _, err := parseCLI([]string{"-nonexistent-flag"}); err == nil {
		t.Error("unknown flag: want error")
	}
}

func TestPrintKeypair(t *testing.T) {
	var buf strings.Builder
	if err := printKeypair(&buf); err != nil {
		t.Fatalf("printKeypair: %v", err)
	}
	parts := strings.Fields(strings.TrimSpace(buf.String()))
	if len(parts) != 2 || len(parts[0]) != 64 || len(parts[1]) != 64 {
		t.Errorf("printKeypair output = %q", buf.String())
	}
}

func TestResolveConfig(t *testing.T) {
	// From flags (no config file): defaults applied.
	fc, err := resolveConfig(cliOpts{fc: fileConfig{Mode: "direct"}})
	if err != nil {
		t.Fatalf("resolveConfig: %v", err)
	}
	if fc.MTU != 1420 || fc.WGAddr != "10.6.0.2/32" {
		t.Errorf("defaults not applied: %+v", fc)
	}

	// From a config file.
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	b, _ := json.Marshal(fileConfig{Mode: "call", WGKey: "zz", MTU: 1300})
	os.WriteFile(path, b, 0o600)
	fc, err = resolveConfig(cliOpts{configPath: path, fc: fileConfig{Mode: "direct"}})
	if err != nil {
		t.Fatalf("resolveConfig file: %v", err)
	}
	if fc.Mode != "call" || fc.WGKey != "zz" || fc.MTU != 1300 {
		t.Errorf("config file not used: %+v", fc)
	}

	if _, err := resolveConfig(cliOpts{configPath: filepath.Join(dir, "missing")}); err == nil {
		t.Error("missing config file: want error")
	}
}

func TestEnvTrims(t *testing.T) {
	t.Setenv("TURNVPN_TEST_VAR", "  val  ")
	if got := env("TURNVPN_TEST_VAR"); got != "val" {
		t.Errorf("env = %q, want %q", got, "val")
	}
}

func TestCoverBPS(t *testing.T) {
	if got := coverBPS(""); got != cover.DefaultBytesPerSec {
		t.Errorf("coverBPS(\"\") = %d, want default %d", got, cover.DefaultBytesPerSec)
	}
	if got := coverBPS("off"); got >= 0 {
		t.Errorf("coverBPS(off) = %d, want negative (disabled)", got)
	}
	if got := coverBPS("256kbit"); got != 32000 {
		t.Errorf("coverBPS(256kbit) = %d, want 32000", got)
	}
	if got := coverBPS("nope"); got >= 0 {
		t.Errorf("coverBPS(bad) = %d, want negative", got)
	}
}

func TestCoverJitter(t *testing.T) {
	if got := coverJitter(""); got != cover.DefaultJitter {
		t.Errorf("coverJitter(\"\") = %v, want default %v", got, cover.DefaultJitter)
	}
	if got := coverJitter("off"); got >= 0 {
		t.Errorf("coverJitter(off) = %v, want negative (disabled)", got)
	}
	if got := coverJitter("30%"); got != 0.3 {
		t.Errorf("coverJitter(30%%) = %v, want 0.3", got)
	}
	if got := coverJitter("nope"); got >= 0 {
		t.Errorf("coverJitter(bad) = %v, want negative", got)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
