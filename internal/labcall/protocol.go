package labcall

import "encoding/json"

// Wire messages matching turnlab signaling/server.js and web/app.js.

type joinMsg struct {
	Type string `json:"type"`
	Room string `json:"room"`
	Name string `json:"name"`
}

type iceServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

type iceBlock struct {
	TTL        int         `json:"ttl"`
	Realm      string      `json:"realm"`
	ICEServers []iceServer `json:"iceServers"`
}

type peerInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type inbound struct {
	Type   string          `json:"type"`
	PeerID string          `json:"peerId"`
	Room   string          `json:"room"`
	Name   string          `json:"name"`
	Peers  []peerInfo      `json:"peers"`
	ICE    *iceBlock       `json:"ice"`
	From   string          `json:"from"`
	Data   json.RawMessage `json:"data"`
	Error  string          `json:"error"`
}

type signalOut struct {
	Type string `json:"type"`
	To   string `json:"to"`
	Data any    `json:"data"`
}

type sdpPayload struct {
	Kind string          `json:"kind"`
	SDP  json.RawMessage `json:"sdp"`
}

type icePayload struct {
	Kind      string          `json:"kind"`
	Candidate json.RawMessage `json:"candidate"`
}

type signalKind struct {
	Kind string `json:"kind"`
}

type sessionDesc struct {
	Type string `json:"type"`
	SDP  string `json:"sdp"`
}
