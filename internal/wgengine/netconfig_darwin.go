//go:build darwin

package wgengine

import (
	"fmt"
	"net"
	"os/exec"
	"strings"

	"golang.zx2c4.com/wireguard/tun"
)

// createTUN opens a macOS utun device. The kernel assigns the number, so the real
// name ("utun7") is read back from the device.
func createTUN(mtu int) (tun.Device, string, error) {
	dev, err := tun.CreateTUN("utun", mtu)
	if err != nil {
		return nil, "", err
	}
	name, err := dev.Name()
	if err != nil {
		_ = dev.Close()
		return nil, "", err
	}
	return dev, name, nil
}

// configureInterface assigns the tunnel address and MTU and brings the link up.
// A WireGuard utun is point-to-point; for a host address we alias it to itself.
func configureInterface(ifname, cidr string, mtu int) error {
	ip, err := addrOf(cidr)
	if err != nil {
		return err
	}
	if err := run("ifconfig", ifname, "inet", ip, ip, "alias"); err != nil {
		return err
	}
	if err := run("ifconfig", ifname, "mtu", fmt.Sprint(mtu)); err != nil {
		return err
	}
	return run("ifconfig", ifname, "up")
}

// routeDefaultVia points the default route at the tunnel. It uses two /1 routes
// instead of overwriting 0.0.0.0/0, so the system default (which bypass routes
// depend on) stays intact; both vanish automatically when the utun goes down.
func routeDefaultVia(ifname string, logf func(string, ...any)) error {
	for _, net1 := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		if err := run("route", "-q", "-n", "add", "-inet", net1, "-interface", ifname); err != nil {
			return err
		}
	}
	logf("wgengine: default route via %s", ifname)
	return nil
}

// installBypassRoutes pins each destination to the physical gateway so it does not
// go through the tunnel. An entry is either a CIDR ("77.88.0.0/18" — a split-tunnel
// network, routed as-is) or a host / "host:port" (a transport endpoint, resolved to
// a /32). The returned cleanup removes exactly the routes it added.
func installBypassRoutes(dests []string, logf func(string, ...any)) (func() error, error) {
	if len(dests) == 0 {
		return func() error { return nil }, nil
	}
	gw, err := defaultGateway()
	if err != nil {
		return nil, fmt.Errorf("find default gateway: %w", err)
	}
	var added []string
	cleanup := func() error {
		for _, dst := range added {
			_ = run("route", "-q", "-n", "delete", "-inet", dst)
		}
		return nil
	}
	seen := map[string]bool{}
	for _, d := range dests {
		dst, err := bypassDest(d)
		if err != nil {
			_ = cleanup()
			return nil, fmt.Errorf("bypass dest %q: %w", d, err)
		}
		if seen[dst] {
			continue
		}
		seen[dst] = true
		if err := run("route", "-q", "-n", "add", "-inet", dst, gw); err != nil {
			_ = cleanup()
			return nil, fmt.Errorf("bypass route for %s: %w", dst, err)
		}
		added = append(added, dst)
		logf("wgengine: bypass %s via %s", dst, gw)
	}
	return cleanup, nil
}

// bypassDest normalizes a bypass entry to a route destination: a CIDR is kept as-is
// (an IPv6 CIDR is skipped — this installs IPv4 routes only), a host or "host:port"
// is resolved to a "<ip>/32".
func bypassDest(d string) (string, error) {
	if _, ipnet, err := net.ParseCIDR(d); err == nil {
		if ipnet.IP.To4() == nil {
			return "", fmt.Errorf("ipv6 CIDR not supported: %s", d)
		}
		return d, nil
	}
	ip, err := hostIP(d)
	if err != nil {
		return "", err
	}
	return ip + "/32", nil
}

// defaultGateway returns the current IPv4 default gateway from `route -n get default`.
func defaultGateway() (string, error) {
	out, err := exec.Command("route", "-n", "get", "default").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "gateway:") {
			gw := strings.TrimSpace(strings.TrimPrefix(line, "gateway:"))
			if net.ParseIP(gw) != nil {
				return gw, nil
			}
		}
	}
	return "", fmt.Errorf("no default gateway in: %s", strings.TrimSpace(string(out)))
}

// addrOf extracts the bare IP from a CIDR or plain address.
func addrOf(cidr string) (string, error) {
	if ip, _, err := net.ParseCIDR(cidr); err == nil {
		return ip.String(), nil
	}
	if ip := net.ParseIP(strings.TrimSpace(cidr)); ip != nil {
		return ip.String(), nil
	}
	return "", fmt.Errorf("wgengine: bad tunnel address %q", cidr)
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
