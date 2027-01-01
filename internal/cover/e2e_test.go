package cover_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pristupaanastasia/turnvpn/internal/cover"
	"github.com/pristupaanastasia/turnvpn/internal/dgpipe"
	"github.com/pristupaanastasia/turnvpn/internal/wgclient"
	"github.com/pristupaanastasia/turnvpn/internal/wggw"
	"github.com/pristupaanastasia/turnvpn/internal/wgkey"
)

// TestCoverDoesNotBreakTunnel runs a real WireGuard client and gateway over a
// carrier that also carries cover traffic. The server filter drops cover; HTTP
// through the tunnel still succeeds.
func TestCoverDoesNotBreakTunnel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "exit-ok-cover")
	}))
	defer srv.Close()
	realTarget := srv.Listener.Addr().String()
	const routedTarget = "192.0.2.40:80"

	serverPriv, serverPub, err := wgkey.Generate()
	if err != nil {
		t.Fatal(err)
	}
	clientPriv, clientPub, err := wgkey.Generate()
	if err != nil {
		t.Fatal(err)
	}
	const clientIP = "10.6.0.2"

	cliCarrier, srvCarrier := dgpipe.Pair()
	cliCover, stopCover := cover.AttachClient(cliCarrier, cover.DefaultBytesPerSec)
	defer stopCover()
	srvFiltered := cover.WrapServer(srvCarrier)

	gw, err := wggw.New(srvFiltered, wggw.Config{
		ServerPrivKey: serverPriv,
		Peers:         []wggw.Peer{{PubKey: clientPub, AllowedIP: clientIP + "/32"}},
		MTU:           1420,
		Shape:         375_000, // 3 Mbit/s, the server default egress cap
		Logf:          t.Logf,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != routedTarget {
				return nil, fmt.Errorf("unexpected dial target %q", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", realTarget)
		},
	})
	if err != nil {
		t.Fatalf("gateway: %v", err)
	}
	defer gw.Close()
	defer srvCarrier.Close()

	cli, err := wgclient.New(cliCover, wgclient.Config{
		PrivKey:   clientPriv,
		ServerPub: serverPub,
		Address:   clientIP,
		MTU:       1420,
		Logf:      t.Logf,
	})
	if err != nil {
		t.Fatalf("wgclient: %v", err)
	}
	defer cli.Close()
	defer cliCarrier.Close()

	client := &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{DialContext: cli.DialContext},
	}
	resp, err := client.Get("http://" + routedTarget + "/")
	if err != nil {
		t.Fatalf("GET through tunnel with cover: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if got := string(body); got != "exit-ok-cover" {
		t.Fatalf("body = %q, want %q", got, "exit-ok-cover")
	}
}
