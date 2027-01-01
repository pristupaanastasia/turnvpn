// Package cover generates and recognizes upstream COVER (decoy) datagrams on the
// DTLS carrier.
//
// Encryption hides *what* the tunnel carries; it does not hide the traffic
// *pattern*. A genuine video call is roughly symmetric and steady in both
// directions, while a tunnel is bursty and lopsided (mostly downstream while
// browsing, near-silent upstream). Cover traffic fills quiet client→server
// periods with junk datagrams so that direction looks more like outgoing call
// media. The server drops those datagrams after DTLS decryption and never
// forwards them to WireGuard or the internet.
//
// Cover datagrams ride the same DTLS records as real WireGuard messages, so an
// observer on the wire sees only indistinguishable ciphertext. After decryption
// a cover payload is marked with a 4-byte type that is not a WireGuard message
// type (WireGuard types are the little-endian integers 1–4). Real WireGuard
// packets are never rewritten, so an older peer that does not know about cover
// stays compatible: wireguard-go and kernel WireGuard already drop unknown
// message types, and a new server simply drops the marked datagrams itself.
package cover

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// DefaultBytesPerSec is the client cover target when the operator does not pick
// a rate: 512 kbit/s, a modest outgoing video-call bitrate that fills quiet
// upstream without saturating the tunnel.
const DefaultBytesPerSec = 512_000 / 8

// DefaultJitter is the relative interval/size wobble applied when the operator
// does not pick one: ±30%, enough that the cover stream is not a metronome.
const DefaultJitter = 0.30

const (
	// MinSize and MaxSize bound cover payloads so they sit in the same size
	// range as WebRTC media (small audio-like frames through ~MTU video packets)
	// and stay inside a TURN/DTLS datagram.
	MinSize = 80
	MaxSize = 1200

	headerSize = 4
)

// magic is the post-decrypt cover marker. The first byte is 0xC0, which cannot
// be a WireGuard type (those occupy a little-endian uint32 of 1, 2, 3 or 4).
var magic = [headerSize]byte{0xC0, 0x7E, 0x52, 0x01}

// IsCover reports whether a decrypted carrier datagram is a cover packet.
// Real WireGuard messages never match: their first four bytes are a type of 1–4.
func IsCover(p []byte) bool {
	return len(p) >= headerSize &&
		p[0] == magic[0] && p[1] == magic[1] && p[2] == magic[2] && p[3] == magic[3]
}

// LooksLikeWireGuard reports whether p starts with a WireGuard message type.
// Cover generation uses this only as a sanity check; the magic already cannot
// collide with types 1–4.
func LooksLikeWireGuard(p []byte) bool {
	if len(p) < 4 {
		return false
	}
	t := binary.LittleEndian.Uint32(p[:4])
	return t >= 1 && t <= 4
}

// Generate builds one cover datagram of the given size (clamped to [MinSize, MaxSize]).
// The payload after the marker is filled from crypto/rand so successive packets
// do not share a fixed blob.
func Generate(size int) ([]byte, error) {
	if size < MinSize {
		size = MinSize
	}
	if size > MaxSize {
		size = MaxSize
	}
	p := make([]byte, size)
	copy(p[:headerSize], magic[:])
	if _, err := rand.Read(p[headerSize:]); err != nil {
		return nil, fmt.Errorf("cover: rand: %w", err)
	}
	return p, nil
}

// ParseTarget parses a cover-rate setting. Empty means the default (on). "0",
// "off", "false", "no", "disable" and "disabled" turn cover off. Any other value
// is a bitrate in the same syntax as -shape ("512kbit", "1mbit", "256kbps") or a
// bare bits-per-second number. The result is bytes per second; 0 means disabled.
func ParseTarget(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "":
		return DefaultBytesPerSec, nil
	case "0", "off", "false", "no", "disable", "disabled":
		return 0, nil
	}
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "mbit") || strings.HasSuffix(s, "mbps"):
		mult = 1e6
		s = strings.TrimSuffix(strings.TrimSuffix(s, "mbit"), "mbps")
	case strings.HasSuffix(s, "kbit") || strings.HasSuffix(s, "kbps"):
		mult = 1e3
		s = strings.TrimSuffix(strings.TrimSuffix(s, "kbit"), "kbps")
	case strings.HasSuffix(s, "bit") || strings.HasSuffix(s, "bps"):
		s = strings.TrimSuffix(strings.TrimSuffix(s, "bit"), "bps")
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("cover: bad target %q", s)
	}
	return int(v * mult / 8), nil
}

// ParseJitter parses a cover jitter setting. Empty means DefaultJitter. "0",
// "off", "false", "no", "disable" and "disabled" turn jitter off (a steady
// metronome). Any other value is a relative fraction ("0.3") or a percent
// ("30%"). The result is clamped to [0, 0.9].
func ParseJitter(s string) (float64, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "":
		return DefaultJitter, nil
	case "0", "off", "false", "no", "disable", "disabled":
		return 0, nil
	}
	pct := strings.HasSuffix(s, "%")
	if pct {
		s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("cover: bad jitter %q", s)
	}
	if pct || v > 1 {
		v = v / 100
	}
	if v > 0.9 {
		v = 0.9
	}
	return v, nil
}
