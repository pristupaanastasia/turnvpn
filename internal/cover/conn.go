package cover

import (
	"math/rand"
	"net"
	"sync"
	"time"
)

const (
	adaptWindow = 200 * time.Millisecond
	minInterval = 2 * time.Millisecond
	maxInterval = 80 * time.Millisecond
)

// Options configures client cover generation.
type Options struct {
	// BytesPerSec is the adaptive cover target. <= 0 disables cover.
	BytesPerSec int
	// Jitter is the relative interval wobble in [0, 0.9]. 0 means no jitter
	// (a steady cadence). Negative selects DefaultJitter.
	Jitter float64
}

// AttachClient starts upstream cover on c when bytesPerSec > 0 and returns the
// conn WireGuard should use plus a stop function. Real writes pass through
// unchanged; a background goroutine injects cover datagrams on the same conn so
// they share DTLS framing with tunnel data. Cover is adaptive: it fills toward
// bytesPerSec and backs off while real client→server traffic already meets the
// target. bytesPerSec <= 0 leaves c unchanged. Interval jitter uses DefaultJitter.
//
// The returned conn's Close stops the generator and does not close c (the
// caller still owns the carrier). stop is idempotent.
func AttachClient(c net.Conn, bytesPerSec int) (net.Conn, func()) {
	return AttachClientOpts(c, Options{BytesPerSec: bytesPerSec, Jitter: DefaultJitter})
}

// AttachClientOpts is AttachClient with an explicit jitter setting.
func AttachClientOpts(c net.Conn, opt Options) (net.Conn, func()) {
	if c == nil || opt.BytesPerSec <= 0 {
		return c, func() {}
	}
	jitter := opt.Jitter
	if jitter < 0 {
		jitter = DefaultJitter
	}
	if jitter > 0.9 {
		jitter = 0.9
	}
	cc := &clientConn{
		Conn:   c,
		rate:   opt.BytesPerSec,
		jitter: jitter,
		done:   make(chan struct{}),
		rng:    rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	go cc.loop()
	stop := func() { cc.halt() }
	return cc, stop
}

// WrapServer returns a conn that drops cover datagrams on Read after they have
// already been decrypted by the carrier. Non-cover datagrams (real WireGuard
// messages, including stand-in payloads used by tests) pass through unchanged.
// Writes are not modified: this side does not emit cover.
func WrapServer(c net.Conn) net.Conn {
	if c == nil {
		return nil
	}
	return &serverConn{Conn: c}
}

type sample struct {
	at time.Time
	n  int
}

type clientConn struct {
	net.Conn
	rate   int
	jitter float64

	wmu    sync.Mutex
	done   chan struct{}
	halted sync.Once
	rng    *rand.Rand
	rngMu  sync.Mutex

	winMu sync.Mutex
	win   []sample
}

func (c *clientConn) halt() {
	// Do not Wait here: the generator may be blocked in the carrier Write, and
	// callers typically stop cover before closing the carrier. Signalling done
	// is enough; the loop exits on the next tick or when Write fails.
	c.halted.Do(func() { close(c.done) })
}

// Close stops cover generation. The underlying carrier is owned by the caller.
func (c *clientConn) Close() error {
	c.halt()
	return nil
}

func (c *clientConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	n, err := c.Conn.Write(p)
	c.wmu.Unlock()
	if n > 0 {
		c.account(n)
	}
	return n, err
}

func (c *clientConn) writeCover(p []byte) error {
	c.wmu.Lock()
	_, err := c.Conn.Write(p)
	c.wmu.Unlock()
	if err == nil {
		c.account(len(p))
	}
	return err
}

func (c *clientConn) account(n int) {
	now := time.Now()
	c.winMu.Lock()
	c.win = append(c.win, sample{at: now, n: n})
	c.trimLocked(now)
	c.winMu.Unlock()
}

func (c *clientConn) recentBytes() int {
	now := time.Now()
	c.winMu.Lock()
	defer c.winMu.Unlock()
	c.trimLocked(now)
	sum := 0
	for _, s := range c.win {
		sum += s.n
	}
	return sum
}

func (c *clientConn) trimLocked(now time.Time) {
	cut := now.Add(-adaptWindow)
	i := 0
	for i < len(c.win) && c.win[i].at.Before(cut) {
		i++
	}
	if i > 0 {
		c.win = append([]sample(nil), c.win[i:]...)
	}
}

func (c *clientConn) loop() {
	targetInWindow := int(float64(c.rate) * adaptWindow.Seconds())
	if targetInWindow < MinSize {
		targetInWindow = MinSize
	}
	for {
		select {
		case <-c.done:
			return
		default:
		}

		if c.recentBytes() >= targetInWindow {
			if !c.sleep(c.applyJitter(20 * time.Millisecond)) {
				return
			}
			continue
		}

		size := c.sampleSize()
		pkt, err := Generate(size)
		if err != nil {
			if !c.sleep(c.applyJitter(20 * time.Millisecond)) {
				return
			}
			continue
		}
		select {
		case <-c.done:
			return
		default:
		}
		if err := c.writeCover(pkt); err != nil {
			return
		}

		interval := time.Duration(float64(len(pkt)) / float64(c.rate) * float64(time.Second))
		if interval < minInterval {
			interval = minInterval
		}
		if interval > maxInterval {
			interval = maxInterval
		}
		if !c.sleep(c.applyJitter(interval)) {
			return
		}
	}
}

func (c *clientConn) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-c.done:
		return false
	case <-t.C:
		return true
	}
}

func (c *clientConn) applyJitter(d time.Duration) time.Duration {
	return applyJitter(d, c.jitter, c.randFloat)
}

func (c *clientConn) randFloat() float64 {
	c.rngMu.Lock()
	defer c.rngMu.Unlock()
	return c.rng.Float64()
}

// applyJitter stretches or shrinks d by up to ±jitter. jitter 0 leaves d unchanged.
func applyJitter(d time.Duration, jitter float64, rnd func() float64) time.Duration {
	if jitter <= 0 {
		if d < time.Millisecond {
			return time.Millisecond
		}
		return d
	}
	f := (1 - jitter) + rnd()*2*jitter
	out := time.Duration(float64(d) * f)
	if out < time.Millisecond {
		out = time.Millisecond
	}
	return out
}

// sampleSize draws a WebRTC-like size: ~25% small audio-like frames, the rest
// spread across typical video packet sizes.
func (c *clientConn) sampleSize() int {
	c.rngMu.Lock()
	defer c.rngMu.Unlock()
	if c.rng.Float64() < 0.25 {
		return MinSize + c.rng.Intn(120) // 80–199
	}
	return 200 + c.rng.Intn(MaxSize-200+1) // 200–1200
}

type serverConn struct {
	net.Conn
}

func (s *serverConn) Read(p []byte) (int, error) {
	for {
		n, err := s.Conn.Read(p)
		if n > 0 && IsCover(p[:n]) {
			if err != nil {
				return 0, err
			}
			continue
		}
		return n, err
	}
}
