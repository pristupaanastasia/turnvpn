package labcall

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/pion/dtls/v3"

	"github.com/pristupaanastasia/turnvpn/internal/authdtls"
)

// DialDTLS runs a mutually authenticated DTLS handshake over an in-call
// datachannel PacketConn. No TURN Allocate and no CreatePermission happen here:
// ICE already brought the PeerConnection up on the call peer's own allocation.
func DialDTLS(ctx context.Context, pc net.PacketConn, secret, identity string) (net.Conn, error) {
	if pc == nil {
		return nil, fmt.Errorf("labcall: nil tunnel packet conn")
	}
	pskIdentity := authdtls.IdentityHint()
	if identity != "" {
		pskIdentity = []byte(identity)
	}
	dconn, err := dtls.ClientWithOptions(pc, dummyAddr{},
		dtls.WithPSK(authdtls.PSK(secret)),
		dtls.WithPSKIdentityHint(pskIdentity),
		dtls.WithCipherSuites(authdtls.Cipher),
		dtls.WithExtendedMasterSecret(dtls.RequireExtendedMasterSecret),
	)
	if err != nil {
		return nil, err
	}
	hctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := dconn.HandshakeContext(hctx); err != nil {
		_ = dconn.Close()
		return nil, fmt.Errorf("labcall: dtls handshake over datachannel: %w", err)
	}
	return dconn, nil
}
