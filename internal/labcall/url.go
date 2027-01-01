// Package labcall joins a turnlab conference as a real WebRTC peer: it speaks
// the lab's WebSocket signaling, exchanges SDP/ICE with the other participants,
// and publishes a silent audio track plus a datachannel so the browser UI lists
// this process as a call participant. The TURN credentials issued on join are
// the same REST creds the VPN carrier can allocate with.
package labcall

import (
	"fmt"
	"net/url"
	"strings"
)

// SignalingURL turns a lab page URL, signaling origin, or raw WebSocket URL into
// the /ws endpoint the turnlab signaling server (and its nginx proxy) expose.
//
// Accepted forms:
//
//	http://127.0.0.1:8080          → ws://127.0.0.1:8080/ws   (browser origin)
//	https://lab.example            → wss://lab.example/ws
//	ws://127.0.0.1:8081            → ws://127.0.0.1:8081/ws   (direct signaling)
//	ws://127.0.0.1:8080/ws         → unchanged
func SignalingURL(labURL string) (string, error) {
	raw := strings.TrimSpace(labURL)
	if raw == "" {
		return "", fmt.Errorf("labcall: empty lab URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("labcall: parse lab URL: %w", err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("labcall: lab URL %q needs http(s) or ws(s)", labURL)
	}
	if u.Host == "" {
		return "", fmt.Errorf("labcall: lab URL %q has no host", labURL)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/ws"
	}
	return u.String(), nil
}
