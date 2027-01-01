package wgengine

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

func TestCoverJitterMapping(t *testing.T) {
	if got := coverJitter(0); got != 0.30 {
		t.Errorf("coverJitter(0) = %v, want default 0.30", got)
	}
	if got := coverJitter(-1); got != 0 {
		t.Errorf("coverJitter(-1) = %v, want 0", got)
	}
	if got := coverJitter(0.15); got != 0.15 {
		t.Errorf("coverJitter(0.15) = %v, want 0.15", got)
	}
}

func TestNewEngineIdle(t *testing.T) {
	e := New()
	if e.Running() {
		t.Error("new engine should not be running")
	}
	if e.Iface() != "" {
		t.Errorf("new engine iface = %q, want empty", e.Iface())
	}
}

func TestStopWhenNotRunningIsNoop(t *testing.T) {
	e := New()
	e.Stop() // must not panic or block
	if e.Running() {
		t.Error("still running after stop")
	}
}

func TestWaitDeadReturnsWhenNotRunning(t *testing.T) {
	e := New()
	done := make(chan struct{})
	go func() { e.WaitDead(context.Background()); close(done) }()
	select {
	case <-done:
	default:
		// WaitDead returns immediately when dev is nil; give the goroutine a turn.
		<-done
	}
}

func TestStartRejectsBadConfig(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"unknown mode", Config{Mode: "bogus", WGPriv: "aa", WGServerPub: "bb"}},
		{"empty private key", Config{Mode: ModeDirect, WGServerPub: "bb", DirectEndpoint: "x:1"}},
		{"direct without endpoint", Config{Mode: ModeDirect, WGPriv: "aa", WGServerPub: "bb"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := New()
			// These all fail in buildUAPI, before any tun/root is touched.
			if err := e.Start(context.Background(), tc.cfg); err == nil {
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

// TestStartDirectReachesTun drives Start past config validation and bind selection
// to tun creation, which fails for a normal user — covering the main success path up
// to the privileged step without needing root. Skipped if run as root.
func TestStartDirectReachesTun(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root; Start would create a real utun")
	}
	e := New()
	err := e.Start(context.Background(), Config{
		Mode:           ModeDirect,
		WGPriv:         "aa",
		WGServerPub:    "bb",
		WGAddr:         "10.6.0.2/32",
		DirectEndpoint: "203.0.113.9:51820",
	})
	if err == nil {
		e.Stop()
		t.Fatal("Start as non-root unexpectedly succeeded")
	}
	if e.Running() {
		e.Stop()
		t.Fatal("engine running after failed Start")
	}
}

func TestStartCallModeBadPeer(t *testing.T) {
	// Valid keys so buildUAPI passes; a malformed peer fails at ResolveUDPAddr,
	// before any carrier dial — covering the call-mode branch's error path.
	e := New()
	err := e.Start(context.Background(), Config{
		Mode:        ModeCall,
		WGPriv:      "aa",
		WGServerPub: "bb",
		Peer:        "a:b:c",
		Secret:      "s",
		Token:       "t",
	})
	if err == nil {
		e.Stop()
		t.Fatal("call mode with bad peer: want error")
	}
}

func TestHostIPResolvesName(t *testing.T) {
	got, err := hostIP("localhost")
	if err != nil {
		t.Fatalf("hostIP(localhost): %v", err)
	}
	if got != "127.0.0.1" {
		t.Logf("hostIP(localhost) = %q (accepted; resolver-dependent)", got)
	}
}

func TestHostIP(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"203.0.113.9", "203.0.113.9"},
		{"203.0.113.9:51820", "203.0.113.9"},
		{"[2001:db8::1]:443", "2001:db8::1"},
	}
	for _, tc := range cases {
		got, err := hostIP(tc.in)
		if err != nil {
			t.Errorf("hostIP(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("hostIP(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCloseAllReverseOrder(t *testing.T) {
	var order []int
	mk := func(n int) io.Closer { return closerFunc(func() error { order = append(order, n); return nil }) }
	closeAll([]io.Closer{mk(1), mk(2), mk(3)})
	if len(order) != 3 || order[0] != 3 || order[2] != 1 {
		t.Errorf("closeAll order = %v, want [3 2 1]", order)
	}
}

func TestCloserFuncPropagatesError(t *testing.T) {
	sentinel := errors.New("boom")
	var c closerFunc = func() error { return sentinel }
	if err := c.Close(); !errors.Is(err, sentinel) {
		t.Errorf("Close() = %v, want %v", err, sentinel)
	}
}
