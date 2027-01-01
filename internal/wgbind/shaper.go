package wgbind

import (
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultServerEgressBytesPerSec is the per-client server→client cap when the
// operator does not pick one: 3 Mbit/s. That sits in the middle of a typical
// video-call envelope (roughly 2–5 Mbit/s for 720p–1080p) so the tunnel stays
// narrow without making interactive use unusable. 0 / "off" disables the cap.
const DefaultServerEgressBytesPerSec = 3_000_000 / 8

// shaper is a token bucket that paces byte emission to a fixed average rate, so a
// bursty tunnel looks more like a constant-bitrate call on the wire (footprint
// shaping). It is applied to the carrier's outbound WireGuard packets.
type shaper struct {
	mu     sync.Mutex
	rate   float64 // bytes per second
	burst  float64 // max accumulated tokens (~1s)
	tokens float64
	last   time.Time
}

func newShaper(bytesPerSec int) *shaper {
	r := float64(bytesPerSec)
	return &shaper{rate: r, burst: r, tokens: r, last: time.Now()}
}

// take blocks until n bytes of budget are available, pacing the caller to the rate.
func (s *shaper) take(n int) {
	for {
		s.mu.Lock()
		now := time.Now()
		s.tokens += s.rate * now.Sub(s.last).Seconds()
		if s.tokens > s.burst {
			s.tokens = s.burst
		}
		s.last = now
		if s.tokens >= float64(n) {
			s.tokens -= float64(n)
			s.mu.Unlock()
			return
		}
		wait := time.Duration((float64(n) - s.tokens) / s.rate * float64(time.Second))
		s.mu.Unlock()
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		time.Sleep(wait)
	}
}

// pace waits for budget unless p is a WireGuard control packet. Control traffic
// (handshake, cookie reply, keepalive) is never delayed, so a drained bucket
// cannot stall tunnel setup or liveness. The shaper never drops packets.
func (s *shaper) pace(p []byte) {
	if s == nil || IsControlPacket(p) {
		return
	}
	s.take(len(p))
}

// IsControlPacket reports whether p is a WireGuard handshake, cookie reply, or
// keepalive. Those messages stay unshaped so the egress cap cannot starve
// control traffic or drop the tunnel.
func IsControlPacket(p []byte) bool {
	if len(p) < 4 {
		return true
	}
	switch binary.LittleEndian.Uint32(p[:4]) {
	case 1, 2, 3: // handshake initiation, response, cookie reply
		return true
	case 4:
		// Empty transport messages are keepalives (32 bytes on the wire).
		return len(p) <= 32
	default:
		return false
	}
}

// WrapRate returns a conn whose Writes are paced to bytesPerSec. Reads pass
// through unchanged. bytesPerSec <= 0 returns c as-is. Used by the kernel exit,
// which does not go through Bind.Send.
func WrapRate(c net.Conn, bytesPerSec int) net.Conn {
	if c == nil || bytesPerSec <= 0 {
		return c
	}
	return &rateConn{Conn: c, shaper: newShaper(bytesPerSec)}
}

type rateConn struct {
	net.Conn
	shaper *shaper
}

func (c *rateConn) Write(p []byte) (int, error) {
	c.shaper.pace(p)
	return c.Conn.Write(p)
}

// ParseBitrate parses a human bitrate ("2mbit", "256kbit", "500kbps") or a bare
// number (bits per second) into bytes per second. "" returns 0 (unlimited).
func ParseBitrate(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, nil
	}
	mult := 1.0 // -> bits/sec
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
		return 0, fmt.Errorf("wgbind: bad bitrate %q", s)
	}
	return int(v * mult / 8), nil // bytes/sec
}

// ParseCap parses a server egress-cap setting. Empty means
// DefaultServerEgressBytesPerSec (on). "0", "off", "false", "no", "disable",
// "disabled" and "unlimited" turn the cap off. Any other value is a bitrate in
// the same syntax as ParseBitrate. The result is bytes per second; 0 means off.
func ParseCap(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "":
		return DefaultServerEgressBytesPerSec, nil
	case "0", "off", "false", "no", "disable", "disabled", "unlimited":
		return 0, nil
	}
	return ParseBitrate(s)
}
