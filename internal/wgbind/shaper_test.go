package wgbind

import (
	"testing"
	"time"

	"github.com/pristupaanastasia/turnvpn/internal/dgpipe"
)

// TestShaperPaces: once the burst is drained, the shaper blocks so the average rate
// is held (it cannot hand out a second burst immediately).
func TestShaperPaces(t *testing.T) {
	s := newShaper(100000) // 100 KB/s, burst ~100 KB
	s.take(100000)         // drain the burst
	start := time.Now()
	s.take(50000) // needs ~0.5s to refill at 100 KB/s
	if d := time.Since(start); d < 400*time.Millisecond {
		t.Fatalf("shaper did not pace: took %v, expected ~0.5s", d)
	}
}

func TestParseBitrate(t *testing.T) {
	for in, want := range map[string]int{
		"2mbit":   250000,
		"256kbit": 32000,
		"500kbps": 62500,
		"1000000": 125000, // bare = bits/sec
		"":        0,
	} {
		got, err := ParseBitrate(in)
		if err != nil {
			t.Fatalf("ParseBitrate(%q): %v", in, err)
		}
		if got != want {
			t.Errorf("ParseBitrate(%q) = %d, want %d", in, got, want)
		}
	}
	if _, err := ParseBitrate("abc"); err == nil {
		t.Error("bad bitrate accepted")
	}
}

func TestNewWithRateInstallsShaper(t *testing.T) {
	a, b := dgpipe.Pair()
	defer a.Close()
	defer b.Close()
	if NewWithRate(a, 0).shaper != nil {
		t.Error("rate 0 should not install a shaper")
	}
	if NewWithRate(b, 100000).shaper == nil {
		t.Error("positive rate should install a shaper")
	}
}

func TestParseCap(t *testing.T) {
	if got, err := ParseCap(""); err != nil || got != DefaultServerEgressBytesPerSec {
		t.Fatalf("ParseCap(\"\") = %d, %v; want default %d", got, err, DefaultServerEgressBytesPerSec)
	}
	for _, off := range []string{"0", "off", "OFF", "unlimited"} {
		got, err := ParseCap(off)
		if err != nil || got != 0 {
			t.Errorf("ParseCap(%q) = %d, %v; want 0", off, got, err)
		}
	}
	got, err := ParseCap("3mbit")
	if err != nil || got != DefaultServerEgressBytesPerSec {
		t.Errorf("ParseCap(3mbit) = %d, %v; want %d", got, err, DefaultServerEgressBytesPerSec)
	}
	if _, err := ParseCap("nope"); err == nil {
		t.Error("bad cap accepted")
	}
}

func TestIsControlPacket(t *testing.T) {
	hs := make([]byte, 148)
	hs[0] = 1
	if !IsControlPacket(hs) {
		t.Error("handshake initiation should be control")
	}
	ka := make([]byte, 32)
	ka[0] = 4
	if !IsControlPacket(ka) {
		t.Error("keepalive should be control")
	}
	data := make([]byte, 200)
	data[0] = 4
	if IsControlPacket(data) {
		t.Error("transport data should not be control")
	}
}

func TestShaperLetsControlThroughWhenDrained(t *testing.T) {
	s := newShaper(1000) // 1 KB/s, burst 1 KB
	s.take(1000)         // drain
	hs := make([]byte, 92)
	hs[0] = 2
	start := time.Now()
	s.pace(hs)
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("control packet waited %v on a drained shaper", d)
	}
}

func TestWrapRatePacesData(t *testing.T) {
	a, b := dgpipe.Pair()
	defer a.Close()
	defer b.Close()

	shaped := WrapRate(a, 20_000) // 20 KB/s, burst 20 KB
	// Drain the burst with one write, then a second write must wait.
	drain := make([]byte, 20_000)
	drain[0] = 4
	if _, err := shaped.Write(drain); err != nil {
		t.Fatal(err)
	}
	_ = b.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 32_000)
	if _, err := b.Read(buf); err != nil {
		t.Fatalf("read drain: %v", err)
	}

	payload := make([]byte, 10_000)
	payload[0] = 4
	start := time.Now()
	if _, err := shaped.Write(payload); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Fatalf("WrapRate did not pace data: took %v", d)
	}
}

func TestWrapRateDisabled(t *testing.T) {
	a, _ := dgpipe.Pair()
	defer a.Close()
	if WrapRate(a, 0) != a {
		t.Fatal("rate 0 should return the original conn")
	}
	if WrapRate(nil, 1000) != nil {
		t.Fatal("WrapRate(nil) should be nil")
	}
}
