package vkpeer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pristupaanastasia/turnvpn/internal/okapi"
	"github.com/pristupaanastasia/turnvpn/internal/wttransport"
)

func TestSignalingParamsFromDescriptor(t *testing.T) {
	login := &okapi.AnonymLoginResult{UID: "42"}
	desc := &okapi.Descriptor{ID: "conv", Token: "tok", DeviceIdx: 3}
	p := signalingParams(login, desc)
	if p.UserID != 42 || p.ConversationID != "conv" || p.Token != "tok" || p.DeviceIdx != 3 {
		t.Fatalf("params = %+v", p)
	}
	u, err := wttransport.BuildSignalingURL("wss://videowebrtc.okcdn.ru/ws2", p, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "conversationId=conv") || !strings.Contains(u, "token=tok") {
		t.Errorf("signaling URL = %s", u)
	}
}

func TestJoinRequiresLinkAndToken(t *testing.T) {
	if _, err := Join(context.Background(), Config{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestJoinWSFallbackAgainstMock(t *testing.T) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"notification","notification":"connection",
			"conversationParams":{"stun":{"urls":["stun:127.0.0.1:3478"]},"turn":{"urls":["turn:203.0.113.9:3478"],"username":"u","credential":"c"}},
			"conversation":{"id":"c1"},"peerId":{"id":1,"type":"WEB_TRANSPORT"}}`))
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer wsSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), "auth.anonymLogin"):
			_, _ = io.WriteString(w, `{"session_key":"SK","uid":"7"}`)
		case strings.Contains(string(body), "vchat.joinConversationByLink"):
			_, _ = io.WriteString(w, `{"endpoint":"`+wsURL+`","id":"conv","token":"sig","device_idx":1,`+
				`"turn_server":{"urls":["turn:203.0.113.9:3478?transport=udp"],"username":"USERVAL","credential":"PASSVAL"}}`)
		default:
			t.Errorf("unexpected body %s", body)
		}
	}))
	defer api.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := Join(ctx, Config{
		AppKey: "app", APIServer: api.URL, Link: "link", Token: "tok",
		Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	defer sess.Close()
	user, pass, addr := sess.Creds()
	if user != "USERVAL" || pass != "PASSVAL" || addr != "203.0.113.9:3478" {
		t.Fatalf("creds = %q %q %q", user, pass, addr)
	}
}
