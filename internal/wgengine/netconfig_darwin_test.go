//go:build darwin

package wgengine

import (
	"os"
	"testing"
)

func TestRunCommand(t *testing.T) {
	if err := run("true"); err != nil {
		t.Errorf("run(true) error: %v", err)
	}
	if err := run("false"); err == nil {
		t.Error("run(false): want error")
	}
	if err := run("definitely-not-a-real-command-xyz"); err == nil {
		t.Error("run(missing): want error")
	}
}

// The following exercise the privileged helpers' failure paths: run as the normal
// user (how the pre-push gate runs tests), the kernel refuses the operation, so the
// function returns an error without creating any state. If somehow run as root we
// skip, to avoid mutating the host.
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("running as root; skipping privileged-failure path")
	}
}

func TestCreateTUNNeedsRoot(t *testing.T) {
	skipIfRoot(t)
	dev, name, err := createTUN(1420)
	if err == nil {
		_ = dev.Close()
		t.Fatalf("createTUN as non-root unexpectedly succeeded (%s)", name)
	}
}

func TestConfigureInterfaceNeedsRoot(t *testing.T) {
	skipIfRoot(t)
	if err := configureInterface("utun-nope", "10.6.0.2/32", 1420); err == nil {
		t.Error("configureInterface as non-root: want error")
	}
	if err := configureInterface("utun-nope", "bad-cidr", 1420); err == nil {
		t.Error("configureInterface with bad address: want error")
	}
}

func TestRouteDefaultViaNeedsRoot(t *testing.T) {
	skipIfRoot(t)
	if err := routeDefaultVia("utun-nope", func(string, ...any) {}); err == nil {
		t.Error("routeDefaultVia as non-root: want error")
	}
}

func TestInstallBypassRoutesWithHostNeedsRoot(t *testing.T) {
	skipIfRoot(t)
	if _, err := defaultGateway(); err != nil {
		t.Skip("no default gateway on this host; skipping")
	}
	// Resolves + looks up the gateway, then the privileged `route add` fails.
	if _, err := installBypassRoutes([]string{"203.0.113.9:51820"}, func(string, ...any) {}); err == nil {
		t.Error("installBypassRoutes with host as non-root: want error")
	}
	// A bad host fails at resolution, before any gateway work.
	if _, err := installBypassRoutes([]string{"not a host"}, func(string, ...any) {}); err == nil {
		t.Error("installBypassRoutes with bad host: want error")
	}
}

func TestAddrOf(t *testing.T) {
	cases := []struct{ in, want string }{
		{"10.6.0.2/32", "10.6.0.2"},
		{"10.6.0.2/24", "10.6.0.2"},
		{"10.6.0.2", "10.6.0.2"},
		{"  10.6.0.2  ", "10.6.0.2"},
	}
	for _, tc := range cases {
		got, err := addrOf(tc.in)
		if err != nil {
			t.Errorf("addrOf(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("addrOf(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if _, err := addrOf("not-an-ip"); err == nil {
		t.Error("addrOf(bad): want error")
	}
}

func TestBypassDest(t *testing.T) {
	// CIDR kept as-is.
	if got, err := bypassDest("77.88.0.0/18"); err != nil || got != "77.88.0.0/18" {
		t.Errorf("bypassDest(cidr) = %q, %v", got, err)
	}
	// Host/host:port resolved to /32.
	if got, err := bypassDest("203.0.113.9:51820"); err != nil || got != "203.0.113.9/32" {
		t.Errorf("bypassDest(host:port) = %q, %v", got, err)
	}
	if got, err := bypassDest("203.0.113.9"); err != nil || got != "203.0.113.9/32" {
		t.Errorf("bypassDest(ip) = %q, %v", got, err)
	}
	// IPv6 CIDR rejected (IPv4 routes only here).
	if _, err := bypassDest("2001:db8::/32"); err == nil {
		t.Error("bypassDest(ipv6 cidr): want error")
	}
}

func TestInstallBypassRoutesEmptyIsNoop(t *testing.T) {
	// No hosts means no gateway lookup and no route changes — a clean no-op cleanup.
	cleanup, err := installBypassRoutes(nil, func(string, ...any) {})
	if err != nil {
		t.Fatalf("empty bypass: unexpected error: %v", err)
	}
	if err := cleanup(); err != nil {
		t.Errorf("no-op cleanup error: %v", err)
	}
}

func TestDefaultGatewayReadable(t *testing.T) {
	// Read-only and needs no root; on a machine with no default route it errors,
	// which is fine — we only assert it does not panic and is self-consistent.
	gw, err := defaultGateway()
	if err == nil && gw == "" {
		t.Error("defaultGateway returned nil error but empty gateway")
	}
}
