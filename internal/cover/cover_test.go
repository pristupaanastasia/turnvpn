package cover

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/pristupaanastasia/turnvpn/internal/dgpipe"
)

func TestIsCoverAndWireGuardTypes(t *testing.T) {
	pkt, err := Generate(200)
	if err != nil {
		t.Fatal(err)
	}
	if !IsCover(pkt) {
		t.Fatal("generated packet not recognized as cover")
	}
	if LooksLikeWireGuard(pkt) {
		t.Fatal("cover packet must not look like a WireGuard type")
	}

	for _, typ := range []uint32{1, 2, 3, 4} {
		wg := make([]byte, 64)
		binary.LittleEndian.PutUint32(wg, typ)
		if IsCover(wg) {
			t.Errorf("WireGuard type %d classified as cover", typ)
		}
		if !LooksLikeWireGuard(wg) {
			t.Errorf("WireGuard type %d not recognized", typ)
		}
	}
	if IsCover([]byte("wg-packet")) {
		t.Error("plain test payload classified as cover")
	}
	if IsCover([]byte{0xC0, 0x7E}) {
		t.Error("truncated magic classified as cover")
	}
}

func TestGenerateSizeAndVariety(t *testing.T) {
	a, err := Generate(10) // clamped up to MinSize
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != MinSize {
		t.Errorf("small size clamped to %d, got %d", MinSize, len(a))
	}
	b, err := Generate(5000)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != MaxSize {
		t.Errorf("large size clamped to %d, got %d", MaxSize, len(b))
	}
	c, err := Generate(300)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Generate(300)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(c[4:], d[4:]) {
		t.Error("two cover payloads were identical; want random bodies")
	}
}

func TestParseTarget(t *testing.T) {
	cases := map[string]int{
		"":         DefaultBytesPerSec,
		"512kbit":  64000,
		"1mbit":    125000,
		"256kbps":  32000,
		"8000":     1000,
		"0":        0,
		"off":      0,
		"OFF":      0,
		"disabled": 0,
	}
	for in, want := range cases {
		got, err := ParseTarget(in)
		if err != nil {
			t.Errorf("ParseTarget(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseTarget(%q) = %d, want %d", in, got, want)
		}
	}
	if _, err := ParseTarget("nope"); err == nil {
		t.Error("bad target accepted")
	}
	if _, err := ParseTarget("-1kbit"); err == nil {
		t.Error("negative target accepted")
	}
}

func TestAttachDisabledLeavesConnAlone(t *testing.T) {
	a, b := dgpipe.Pair()
	defer a.Close()
	defer b.Close()
	got, stop := AttachClient(a, 0)
	defer stop()
	if got != a {
		t.Fatal("disabled cover should return the original conn")
	}
}

func TestClientGeneratesServerDrops(t *testing.T) {
	cliRaw, srvRaw := dgpipe.Pair()
	defer cliRaw.Close()
	defer srvRaw.Close()

	cli, stop := AttachClient(cliRaw, 256_000) // 2 Mbit/s so packets appear quickly
	defer stop()
	srv := WrapServer(srvRaw)

	gotCh := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 2048)
		_ = srv.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := srv.Read(buf)
		if err != nil {
			gotCh <- nil
			return
		}
		gotCh <- append([]byte(nil), buf[:n]...)
	}()

	// Real payload must survive while cover datagrams in between are dropped.
	real := []byte{4, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8} // WG transport type
	if _, err := cli.Write(real); err != nil {
		t.Fatalf("client write: %v", err)
	}

	select {
	case got := <-gotCh:
		if got == nil {
			t.Fatal("server filter read failed")
		}
		if IsCover(got) {
			t.Fatal("server filter delivered a cover packet")
		}
		if !bytes.Equal(got, real) {
			t.Fatalf("server got %v, want real payload", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for filtered read")
	}
}

func TestServerFilterDropsCoverKeepsOther(t *testing.T) {
	a, b := dgpipe.Pair()
	defer a.Close()
	defer b.Close()
	srv := WrapServer(b)

	coverPkt, err := Generate(180)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Write(coverPkt); err != nil {
		t.Fatal(err)
	}
	real := []byte("wg-packet")
	if _, err := a.Write(real); err != nil {
		t.Fatal(err)
	}

	_ = srv.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 2048)
	n, err := srv.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(buf[:n], real) {
		t.Fatalf("got %q, want real payload after dropping cover", buf[:n])
	}
}

func TestClientCoverPacketsReachPeer(t *testing.T) {
	cliRaw, peer := dgpipe.Pair()
	defer cliRaw.Close()
	defer peer.Close()

	_, stop := AttachClient(cliRaw, 512_000)
	defer stop()

	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, err := peer.Read(buf)
	if err != nil {
		t.Fatalf("peer read: %v", err)
	}
	if !IsCover(buf[:n]) {
		t.Fatalf("first datagram was not cover: %x", buf[:n])
	}
	if len(buf[:n]) < MinSize || len(buf[:n]) > MaxSize {
		t.Fatalf("cover size %d outside [%d,%d]", n, MinSize, MaxSize)
	}
}

func TestClientCoverSizesVary(t *testing.T) {
	cliRaw, peer := dgpipe.Pair()
	defer cliRaw.Close()
	defer peer.Close()

	_, stop := AttachClient(cliRaw, 1_000_000)
	defer stop()

	seen := map[int]int{}
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	for i := 0; i < 12; i++ {
		n, err := peer.Read(buf)
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if !IsCover(buf[:n]) {
			t.Fatalf("packet %d not cover", i)
		}
		seen[n]++
	}
	if len(seen) < 2 {
		t.Fatalf("cover sizes did not vary: %v", seen)
	}
}

func TestAdaptiveBackoffWhenBusy(t *testing.T) {
	cliRaw, peer := dgpipe.Pair()
	defer cliRaw.Close()
	defer peer.Close()

	cli, stop := AttachClient(cliRaw, 8_000) // 64 kbit/s
	defer stop()

	var mu sync.Mutex
	coverCount := 0
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		buf := make([]byte, 2048)
		for {
			_ = peer.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
			n, err := peer.Read(buf)
			if n > 0 && IsCover(buf[:n]) {
				mu.Lock()
				coverCount++
				mu.Unlock()
			}
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				return
			}
		}
	}()

	payload := bytes.Repeat([]byte{4, 0, 0, 0}, 100) // 400 bytes, WG type 4
	end := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(end) {
		if _, err := cli.Write(payload); err != nil {
			t.Fatalf("busy write: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	_ = peer.Close()
	<-readerDone

	mu.Lock()
	n := coverCount
	mu.Unlock()
	// At 64 kbit/s an idle client would emit dozens of packets in 400ms. While
	// busy well above the target, cover should stay scarce.
	if n > 15 {
		t.Fatalf("adaptive cover sent %d packets while upstream was busy", n)
	}
}

func TestParseJitter(t *testing.T) {
	cases := map[string]float64{
		"":     DefaultJitter,
		"0":    0,
		"off":  0,
		"0.3":  0.3,
		"30%":  0.3,
		"30":   0.3,
		"0.95": 0.9, // clamped
	}
	for in, want := range cases {
		got, err := ParseJitter(in)
		if err != nil {
			t.Errorf("ParseJitter(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseJitter(%q) = %v, want %v", in, got, want)
		}
	}
	if _, err := ParseJitter("nope"); err == nil {
		t.Error("bad jitter accepted")
	}
	if _, err := ParseJitter("-0.1"); err == nil {
		t.Error("negative jitter accepted")
	}
}

func TestApplyJitter(t *testing.T) {
	base := 40 * time.Millisecond
	if got := applyJitter(base, 0, func() float64 { return 0.99 }); got != base {
		t.Errorf("jitter 0 changed interval: %v", got)
	}
	lo := applyJitter(base, 0.3, func() float64 { return 0 })
	hi := applyJitter(base, 0.3, func() float64 { return 1 })
	if d := lo - 28*time.Millisecond; d < -time.Microsecond || d > time.Microsecond {
		t.Errorf("low jitter = %v, want ~28ms", lo)
	}
	if d := hi - 52*time.Millisecond; d < -time.Microsecond || d > time.Microsecond {
		t.Errorf("high jitter = %v, want ~52ms", hi)
	}
}

func TestAttachClientOptsZeroJitterStillCovers(t *testing.T) {
	cliRaw, peer := dgpipe.Pair()
	defer cliRaw.Close()
	defer peer.Close()

	_, stop := AttachClientOpts(cliRaw, Options{BytesPerSec: 256_000, Jitter: 0})
	defer stop()

	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, err := peer.Read(buf)
	if err != nil {
		t.Fatalf("peer read: %v", err)
	}
	if !IsCover(buf[:n]) {
		t.Fatalf("expected cover with jitter 0, got %x", buf[:n])
	}
}

func TestWrapServerNil(t *testing.T) {
	if WrapServer(nil) != nil {
		t.Fatal("WrapServer(nil) should be nil")
	}
	c, stop := AttachClient(nil, 1000)
	stop()
	if c != nil {
		t.Fatal("AttachClient(nil) should return nil")
	}
}

func TestClientConnCloseStopsGenerator(t *testing.T) {
	cliRaw, peer := dgpipe.Pair()
	defer cliRaw.Close()
	defer peer.Close()

	cli, stop := AttachClient(cliRaw, 256_000)
	if err := cli.Close(); err != nil {
		t.Fatal(err)
	}
	stop() // idempotent with Close

	_ = peer.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	buf := make([]byte, 2048)
	if _, err := peer.Read(buf); err == nil {
		t.Fatal("expected no cover after Close")
	}
}

func TestServerFilterCoverThenError(t *testing.T) {
	a, b := dgpipe.Pair()
	srv := WrapServer(b)
	coverPkt, err := Generate(120)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Write(coverPkt); err != nil {
		t.Fatal(err)
	}
	_ = a.Close()
	_ = srv.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 2048)
	if _, err := srv.Read(buf); err == nil {
		t.Fatal("expected error after cover then closed peer")
	}
	_ = b.Close()
}
