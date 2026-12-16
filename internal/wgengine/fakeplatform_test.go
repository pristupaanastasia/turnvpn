package wgengine

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"

	"github.com/pristupaanastasia/turnvpn/internal/wgkey"
)

// fakeTun is an in-memory tun.Device: Read blocks until Close, Write is a sink. It
// lets a real wireguard-go device run (with conn.NewDefaultBind, an ephemeral UDP
// socket, no root) so Start/Stop/WaitDead can be exercised off-device.
type fakeTun struct {
	events chan tun.Event
	closed chan struct{}
	once   sync.Once
}

func newFakeTun() *fakeTun {
	return &fakeTun{events: make(chan tun.Event, 1), closed: make(chan struct{})}
}

func (f *fakeTun) File() *os.File { return nil }
func (f *fakeTun) Read([][]byte, []int, int) (int, error) {
	<-f.closed
	return 0, os.ErrClosed
}
func (f *fakeTun) Write([][]byte, int) (int, error) { return 0, nil }
func (f *fakeTun) MTU() (int, error)                { return 1420, nil }
func (f *fakeTun) Name() (string, error)            { return "utunTest", nil }
func (f *fakeTun) Events() <-chan tun.Event         { return f.events }
func (f *fakeTun) BatchSize() int                   { return 1 }
func (f *fakeTun) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

type fakePlatform struct {
	configured, routed, bypassCleaned, splitCleaned bool
	tunErr, cfgErr, routeErr, bypassErr, splitErr   error
}

func (p *fakePlatform) createTUN(int) (tunDevice, string, error) {
	if p.tunErr != nil {
		return nil, "", p.tunErr
	}
	return newFakeTun(), "utunTest", nil
}
func (p *fakePlatform) configureInterface(string, string, int) error {
	p.configured = true
	return p.cfgErr
}
func (p *fakePlatform) routeDefaultVia(string, func(string, ...any)) error {
	p.routed = true
	return p.routeErr
}
func (p *fakePlatform) installBypassRoutes([]string, func(string, ...any)) (func() error, error) {
	if p.bypassErr != nil {
		return nil, p.bypassErr
	}
	return func() error { p.bypassCleaned = true; return nil }, nil
}
func (p *fakePlatform) installSplitRoutes([]string, func(string, ...any)) (func() error, error) {
	if p.splitErr != nil {
		return nil, p.splitErr
	}
	return func() error { p.splitCleaned = true; return nil }, nil
}

func validKeys(t *testing.T) (priv, pub string) {
	t.Helper()
	priv, _, err := wgkey.Generate()
	if err != nil {
		t.Fatal(err)
	}
	_, pub, err = wgkey.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return priv, pub
}

func directCfg(t *testing.T) Config {
	priv, pub := validKeys(t)
	return Config{
		Mode:           ModeDirect,
		WGPriv:         priv,
		WGServerPub:    pub,
		WGAddr:         "10.6.0.2/32",
		DirectEndpoint: "203.0.113.9:51820",
		BypassHosts:    []string{"203.0.113.9:51820"},
	}
}

func TestEngineStartStopHappyPath(t *testing.T) {
	e := New()
	fp := &fakePlatform{}
	e.plat = fp

	if err := e.Start(context.Background(), directCfg(t)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer e.Stop()

	if !e.Running() {
		t.Fatal("engine should be running")
	}
	if e.Iface() != "utunTest" {
		t.Errorf("iface = %q, want utunTest", e.Iface())
	}
	if !fp.configured || !fp.routed {
		t.Errorf("platform not fully driven: configured=%v routed=%v", fp.configured, fp.routed)
	}

	// Second Start is rejected.
	if err := e.Start(context.Background(), directCfg(t)); err == nil {
		t.Error("second Start should fail")
	}

	// WaitDead returns when the context is cancelled (device still alive).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.WaitDead(ctx)

	e.Stop()
	if e.Running() {
		t.Error("engine still running after Stop")
	}
	if !fp.bypassCleaned {
		t.Error("bypass cleanup not run on Stop")
	}
}

func TestEngineStartCleansUpOnPlatformError(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*fakePlatform)
	}{
		{"tun error", func(p *fakePlatform) { p.tunErr = os.ErrPermission }},
		{"bypass error", func(p *fakePlatform) { p.bypassErr = os.ErrPermission }},
		{"configure error", func(p *fakePlatform) { p.cfgErr = os.ErrPermission }},
		{"route error", func(p *fakePlatform) { p.routeErr = os.ErrPermission }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := New()
			fp := &fakePlatform{}
			tc.mut(fp)
			e.plat = fp
			if err := e.Start(context.Background(), directCfg(t)); err == nil {
				e.Stop()
				t.Fatal("want error, got nil")
			}
			if e.Running() {
				e.Stop()
				t.Fatal("engine must not be running after a failed Start")
			}
		})
	}
}

func TestEngineFinishCleanupRunsSplitDelete(t *testing.T) {
	e := New()
	fp := &fakePlatform{}
	e.plat = fp
	cfg := directCfg(t)
	cfg.BypassCIDRs = []string{"77.88.0.0/18"}
	if err := e.Start(context.Background(), cfg); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Stop is fast and must NOT run the split cleanup (that is deferred).
	e.Stop()
	if fp.splitCleaned {
		t.Error("split cleanup ran during Stop; it must be deferred to FinishCleanup")
	}
	e.FinishCleanup()
	if !fp.splitCleaned {
		t.Error("FinishCleanup did not run the split cleanup")
	}
	e.FinishCleanup() // idempotent, must not panic
}

func TestEngineWaitDeadUnblocksOnStop(t *testing.T) {
	e := New()
	e.plat = &fakePlatform{}
	if err := e.Start(context.Background(), directCfg(t)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	done := make(chan struct{})
	go func() { e.WaitDead(context.Background()); close(done) }()
	time.Sleep(50 * time.Millisecond)
	e.Stop() // closing the device makes dev.Wait() return
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("WaitDead did not return after Stop")
	}
}
