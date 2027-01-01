// Package vkpeer joins a VK Звонки conversation as a WebRTC participant.
//
// The REST path turnvpn already uses (anonymLogin + joinConversationByLink)
// only extracts TURN credentials; observers never see a media peer. This
// package takes the same descriptor, opens the SFU signaling channel
// (WebTransport preferred, ws2 WebSocket fallback), and answers the SFU offer
// with pion — the Vector 2 stack restored from git history.
//
// Live join still needs a human-captured per-call token. Captcha is not solved
// here. The WebSocket fallback framing is the project's documented model
// (JSON messages on ws2); it has not been re-validated against a live call in
// this change.
package vkpeer

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/pion/webrtc/v4"

	"github.com/pristupaanastasia/turnvpn/internal/carrier"
	"github.com/pristupaanastasia/turnvpn/internal/okapi"
	"github.com/pristupaanastasia/turnvpn/internal/vchat"
	"github.com/pristupaanastasia/turnvpn/internal/vkcall"
	"github.com/pristupaanastasia/turnvpn/internal/wttransport"
)

const httpTimeout = 30 * time.Second

// Config is one VK participant join.
type Config struct {
	AppKey    string
	APIServer string // OK API base; empty = okapi default
	Link      string // vk.ru/call/join/<token> token
	Token     string // per-call guest token (a.token)
	Name      string
	Logf      func(string, ...any)
}

// Session is a live VK call participant plus the TURN creds from the same join.
type Session struct {
	user, pass, addr string
	cancel           context.CancelFunc
	done             chan struct{}
	closeFn          func()
	once             sync.Once
}

// Creds returns the TURN credentials from the join descriptor.
func (s *Session) Creds() (user, pass, addr string) {
	return s.user, s.pass, s.addr
}

// Close leaves the call.
func (s *Session) Close() error {
	s.once.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		if s.closeFn != nil {
			s.closeFn()
		}
		if s.done != nil {
			<-s.done
		}
	})
	return nil
}

// Join authenticates, joins the conversation, dials signaling, and starts
// answering the SFU in the background. It returns as soon as signaling is up
// and TURN creds are known; Connected happens asynchronously.
func Join(ctx context.Context, cfg Config) (*Session, error) {
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.AppKey == "" {
		cfg.AppKey = "CGMMEJLGDIHBABABA"
	}
	if cfg.Link == "" || cfg.Token == "" {
		return nil, fmt.Errorf("vkpeer: join needs -vk-link and a call token")
	}

	cl := &okapi.Client{AppKey: cfg.AppKey, APIServer: cfg.APIServer, HTTP: &http.Client{Timeout: httpTimeout}}
	login, err := cl.AnonymLogin(ctx, uuid.NewString())
	if err != nil {
		return nil, fmt.Errorf("vkpeer: anonymLogin: %w", err)
	}
	desc, err := cl.JoinConversationByLink(ctx, cfg.Link, okapi.JoinOptions{AnonymToken: cfg.Token})
	if err != nil {
		return nil, fmt.Errorf("vkpeer: joinConversationByLink: %w", err)
	}
	ts := desc.TurnServer
	if len(ts.URLs) == 0 || ts.Username == "" || ts.Credential == "" {
		return nil, fmt.Errorf("vkpeer: descriptor carried no turn_server credentials")
	}
	user, pass, addr := ts.Username, ts.Credential, carrier.NormalizeTurnAddr(ts.URLs[0])

	params := signalingParams(login, desc)
	transport, closer, err := dialSignaling(ctx, desc, params)
	if err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	sess := &Session{
		user: user, pass: pass, addr: addr,
		cancel:  cancel,
		done:    done,
		closeFn: closer,
	}

	go func() {
		defer close(done)
		conn := vchat.NewConn(transport)
		defer conn.Close()
		factory, err := vkcall.NewPeerFactory()
		if err != nil {
			cfg.Logf("vkpeer: peer factory: %v", err)
			return
		}
		pc, answerer, ci, err := vkcall.Join(runCtx, conn, factory)
		if err != nil {
			cfg.Logf("vkpeer: join signaling: %v", err)
			return
		}
		defer pc.Close()
		answerer.Logf = cfg.Logf
		if ci != nil {
			cfg.Logf("vkpeer: SFU connection notification, conversation %s", ci.Conversation.ID)
		}
		pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
			cfg.Logf("vkpeer: peer connection state: %s", st)
		})
		if err := answerer.Run(runCtx); err != nil {
			cfg.Logf("vkpeer: answerer: %v", err)
		}
	}()

	cfg.Logf("vkpeer: signaling up, turn %s (media peer answering SFU)", addr)
	return sess, nil
}

func signalingParams(login *okapi.AnonymLoginResult, desc *okapi.Descriptor) wttransport.SignalingParams {
	var uid int64
	if login != nil && login.UID != "" {
		if v, err := strconv.ParseInt(login.UID, 10, 64); err == nil {
			uid = v
		}
	}
	return wttransport.SignalingParams{
		UserID:         uid,
		DeviceIdx:      desc.DeviceIdx,
		ConversationID: desc.ID,
		Token:          desc.Token,
		Capabilities:   okapi.DefaultCapabilities,
		ClientType:     okapi.WebClientType,
		Platform:       "web",
		AppVersion:     "turnvpn",
		Device:         "turnvpn-vkpeer",
		UserAgent:      "turnvpn/vkpeer",
	}
}

func dialSignaling(ctx context.Context, desc *okapi.Descriptor, params wttransport.SignalingParams) (vchat.Transport, func(), error) {
	if desc.WtEndpoint != "" {
		sigURL, err := wttransport.BuildSignalingURL(desc.WtEndpoint, params, true)
		if err != nil {
			return nil, nil, err
		}
		dialCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		wt, err := wttransport.Dial(dialCtx, sigURL, wttransport.DialOptions{})
		if err == nil {
			return wt, func() { _ = wt.Close() }, nil
		}
		if desc.Endpoint == "" {
			return nil, nil, fmt.Errorf("vkpeer: webtransport: %w", err)
		}
		// Fall through to ws2.
	}
	if desc.Endpoint == "" {
		return nil, nil, fmt.Errorf("vkpeer: descriptor has no signaling endpoint")
	}
	sigURL, err := wttransport.BuildSignalingURL(desc.Endpoint, params, false)
	if err != nil {
		return nil, nil, err
	}
	ws, err := dialWS(ctx, sigURL)
	if err != nil {
		return nil, nil, err
	}
	return ws, func() { _ = ws.Close() }, nil
}
