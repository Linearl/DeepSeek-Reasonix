package appruntime

import (
	"context"
	"testing"
)

// TestEventChannelPinsWireName pins the frontend contract: the JS side
// subscribes to exactly this name (upstream: package-main eventChannel).
func TestEventChannelPinsWireName(t *testing.T) {
	if EventChannel != "agent:event" {
		t.Fatalf("EventChannel = %q, want agent:event (frontend subscription contract)", EventChannel)
	}
}

// TestBootContextNilSafe pins the pre-start accessor semantics: a nil wails
// ctx must fall back to Background so background goroutines get a usable
// context; a live ctx must pass through untouched.
func TestBootContextNilSafe(t *testing.T) {
	if got := BootContext(nil); got != context.Background() {
		t.Fatal("BootContext(nil) must return context.Background")
	}
	live := context.WithValue(context.Background(), struct{}{}, "booted")
	if got := BootContext(live); got != live {
		t.Fatal("BootContext must pass a live ctx through untouched")
	}
}
