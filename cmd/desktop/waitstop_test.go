package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWaitForStopOnSignal(t *testing.T) {
	sig := make(chan os.Signal, 1)
	dead := make(chan struct{})
	sig <- syscall.SIGINT
	if got := waitForStop(sig, dead, ""); got != "signal" {
		t.Errorf("reason = %q, want signal", got)
	}
}

func TestWaitForStopOnDead(t *testing.T) {
	sig := make(chan os.Signal, 1)
	dead := make(chan struct{})
	close(dead)
	if got := waitForStop(sig, dead, ""); got != "transport dropped" {
		t.Errorf("reason = %q, want transport dropped", got)
	}
}

func TestWaitForStopOnStopFile(t *testing.T) {
	sig := make(chan os.Signal, 1)
	dead := make(chan struct{})
	stop := filepath.Join(t.TempDir(), "stop")

	result := make(chan string, 1)
	go func() { result <- waitForStop(sig, dead, stop) }()

	// waitForStop removes any stale stop file on entry, so create it after a beat.
	time.Sleep(200 * time.Millisecond)
	if err := os.WriteFile(stop, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-result:
		if got != "stopfile" {
			t.Errorf("reason = %q, want stopfile", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waitForStop did not detect the stop file")
	}
}
