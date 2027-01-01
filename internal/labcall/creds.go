package labcall

import (
	"fmt"
	"net"
	"strings"
)

// TURNCreds picks a UDP TURN server and REST credentials from a welcome/ice
// block. turns: URLs are skipped: the VPN carrier speaks plain TURN.
func TURNCreds(ice *iceBlock) (user, pass, addr string, err error) {
	if ice == nil {
		return "", "", "", fmt.Errorf("labcall: join carried no ICE servers")
	}
	for _, s := range ice.ICEServers {
		if s.Username == "" || s.Credential == "" {
			continue
		}
		for _, u := range s.URLs {
			hostport, ok := turnHostPort(u)
			if !ok {
				continue
			}
			return s.Username, s.Credential, hostport, nil
		}
	}
	return "", "", "", fmt.Errorf("labcall: ICE servers carried no turn: URL with credentials")
}

func turnHostPort(u string) (string, bool) {
	u = strings.TrimSpace(u)
	u = strings.SplitN(u, "?", 2)[0]
	if strings.HasPrefix(u, "turns:") {
		return "", false
	}
	if !strings.HasPrefix(u, "turn:") {
		return "", false
	}
	hostport := strings.TrimPrefix(u, "turn:")
	if _, _, err := net.SplitHostPort(hostport); err != nil {
		return "", false
	}
	return hostport, true
}
