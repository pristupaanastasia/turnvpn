package wgengine

import (
	"strings"
	"testing"
)

func TestBuildUAPICallModeDummyEndpoint(t *testing.T) {
	got, err := buildUAPI(ModeCall, "aa", "bb", "")
	if err != nil {
		t.Fatalf("call mode: unexpected error: %v", err)
	}
	// Call mode must not require a direct endpoint and must emit the dummy that
	// wgbind ignores.
	if !strings.Contains(got, "endpoint=127.0.0.1:1\n") {
		t.Errorf("call mode: want dummy endpoint, got:\n%s", got)
	}
	for _, want := range []string{
		"private_key=aa\n",
		"public_key=bb\n",
		"allowed_ip=0.0.0.0/0\n",
		"allowed_ip=::/0\n",
		"persistent_keepalive_interval=25\n",
		"listen_port=0\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("call mode: missing %q in:\n%s", want, got)
		}
	}
}

func TestBuildUAPIDirectModeRealEndpoint(t *testing.T) {
	got, err := buildUAPI(ModeDirect, "aa", "bb", "203.0.113.9:51820")
	if err != nil {
		t.Fatalf("direct mode: unexpected error: %v", err)
	}
	if !strings.Contains(got, "endpoint=203.0.113.9:51820\n") {
		t.Errorf("direct mode: want real endpoint, got:\n%s", got)
	}
}

func TestBuildUAPIDirectModeRequiresEndpoint(t *testing.T) {
	if _, err := buildUAPI(ModeDirect, "aa", "bb", ""); err == nil {
		t.Fatal("direct mode with empty endpoint: want error, got nil")
	}
}

func TestBuildUAPIRejectsEmptyKeys(t *testing.T) {
	if _, err := buildUAPI(ModeCall, "", "bb", ""); err == nil {
		t.Fatal("empty private key: want error")
	}
	if _, err := buildUAPI(ModeCall, "aa", "  ", ""); err == nil {
		t.Fatal("blank server pubkey: want error")
	}
}

func TestBuildUAPIRejectsUnknownMode(t *testing.T) {
	if _, err := buildUAPI(Mode("bogus"), "aa", "bb", ""); err == nil {
		t.Fatal("unknown mode: want error")
	}
}
