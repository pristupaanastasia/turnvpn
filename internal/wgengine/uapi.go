package wgengine

import (
	"errors"
	"fmt"
	"strings"
)

// Mode selects how WireGuard datagrams leave this machine.
//
//   - ModeDirect  — a plain WireGuard tunnel: WG's own UDP socket sends straight to
//     the VPS's public wg0 port. Fast and native, but trivially fingerprinted and
//     useless when that port is blocked or outside a whitelist.
//   - ModeCall    — the turnvpn transport: WG rides a custom conn.Bind (wgbind) over
//     a PSK-DTLS connection carried through a VK TURN relay, disguised as call media.
//     Survives whitelist-only shutdowns; needs a live call token.
//
// Both modes drive the SAME wireguard-go device on the SAME utun with the SAME keys
// and peer — only the bind and the peer endpoint differ. The VPS terminates both in
// one kernel wg0, so they share one exit and one peer list.
type Mode string

const (
	ModeDirect Mode = "direct"
	ModeCall   Mode = "call"
)

// buildUAPI renders the wireguard-go IpcSet configuration for a mode.
//
// In call mode the endpoint is a dummy: wgbind carries exactly one peer over one
// carrier conn and ignores the configured endpoint (see internal/wgbind). In direct
// mode the endpoint is the VPS's real public wg0 "host:port", reached by WG's own
// UDP socket. listen_port is 0 (ephemeral) in both modes — the client never needs a
// stable source port.
//
// Keys are hex (wireguard-go accepts hex private_key/public_key), matching how the
// Android binding and cmd/client pass them.
func buildUAPI(mode Mode, wgPrivHex, wgServerPubHex, directEndpoint string) (string, error) {
	if strings.TrimSpace(wgPrivHex) == "" {
		return "", errors.New("wgengine: empty WireGuard private key")
	}
	if strings.TrimSpace(wgServerPubHex) == "" {
		return "", errors.New("wgengine: empty server WireGuard public key")
	}

	var endpoint string
	switch mode {
	case ModeCall:
		// Dummy; wgbind ignores it (one carrier == one peer).
		endpoint = "127.0.0.1:1"
	case ModeDirect:
		if strings.TrimSpace(directEndpoint) == "" {
			return "", errors.New("wgengine: direct mode requires a VPS endpoint (host:port)")
		}
		endpoint = directEndpoint
	default:
		return "", fmt.Errorf("wgengine: unknown mode %q", mode)
	}

	return fmt.Sprintf(""+
		"private_key=%s\n"+
		"listen_port=0\n"+
		"replace_peers=true\n"+
		"public_key=%s\n"+
		"endpoint=%s\n"+
		"allowed_ip=0.0.0.0/0\n"+
		"allowed_ip=::/0\n"+
		"persistent_keepalive_interval=25\n",
		wgPrivHex, wgServerPubHex, endpoint), nil
}
