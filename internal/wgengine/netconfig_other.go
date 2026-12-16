//go:build !darwin

package wgengine

import (
	"errors"

	"golang.zx2c4.com/wireguard/tun"
)

// errUnsupported is returned by the OS-specific tun/routing helpers on platforms
// this engine does not implement yet. macOS is the current target; Windows and
// Linux desktop support are future work (each needs its own tun creation and
// routing: WinTUN + netsh on Windows, netlink on Linux).
var errUnsupported = errors.New("wgengine: full-device tunnel is only implemented on macOS")

func createTUN(int) (tun.Device, string, error) { return nil, "", errUnsupported }

func configureInterface(string, string, int) error { return errUnsupported }

func routeDefaultVia(string, func(string, ...any)) error { return errUnsupported }

func installBypassRoutes([]string, func(string, ...any)) (func() error, error) {
	return nil, errUnsupported
}

func installSplitRoutes([]string, func(string, ...any)) (func() error, error) {
	return nil, errUnsupported
}
