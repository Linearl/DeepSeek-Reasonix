package main

import (
	"os"
	"strings"
	"testing"
)

// The 30s unconditional loop is gone: the only remaining tickers are the
// metadata sync (30s, light) and the audit sweep (5min, bounded one-target).
// This pins the loop's absence at the source level so the CPU-burn shape
// cannot silently return.
func TestRefreshLoopIsWatchDriven(t *testing.T) {
	raw, err := os.ReadFile("session_catalog_lifecycle.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	if strings.Contains(src, "time.NewTicker(30 * time.Second)") {
		t.Fatal("the unconditional 30s reconcile loop must not return (task 389)")
	}
	if !strings.Contains(src, "watchSessionCatalog(ctx, catalog)") {
		t.Fatal("the refresh loop must delegate to the fsnotify watch (task 389 port)")
	}
}
