//go:build tl2581probe

// Diagnostic only. Characterizes current loss and recovery, not shipping behavior.
package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"reasonix/internal/servepool"
)

// Stop the SSE writer at a harmless frame, after subscribe and after the
// connected preamble. Leave both the production hub capacity and ticker intact.
type probeWriter2581 struct {
	*httptest.ResponseRecorder
	pause, resume chan struct{}
	frames        chan string
	ctx           context.Context
}

func (w *probeWriter2581) Write(b []byte) (int, error) {
	text := strings.TrimSpace(string(b))
	if strings.HasPrefix(text, "data: ") && strings.Contains(text, `"kind":"barrier"`) {
		close(w.pause)
		select {
		case <-w.resume:
		case <-time.After(3 * time.Second):
			// A regression that waits for a free slot must fail here instead of
			// blocking the publisher until the outer package timeout.
			text = "timeout waiting for publisher to release the writer"

		case <-w.ctx.Done():
			return 0, w.ctx.Err()
		}
	}
	select {
	case w.frames <- text:
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
	return len(b), nil
}

type probeStream2581 struct {
	app        *App
	slow       *probeWriter2581
	fast       <-chan []byte
	kind, mode string
	dropped    int
	latency    time.Duration
}

func read2581[T ~string | ~[]byte](t *testing.T, ch <-chan T) string {
	t.Helper()
	select {
	case b, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		return string(b)
	case <-time.After(3 * time.Second):
		t.Fatal("no frame within 3s")
	}
	return ""
}

func open2581(t *testing.T, kind, mode string) *probeStream2581 {
	t.Helper()
	a := &App{}
	hub := a.tabFanoutHub()
	fast, off := hub.subscribe()
	t.Cleanup(off)
	ctx, cancel := context.WithCancel(context.Background())
	w := &probeWriter2581{httptest.NewRecorder(), make(chan struct{}), make(chan struct{}), make(chan string, tabFanoutBuffer+20), ctx}
	g := servepool.NewGateway(nil, "tl2581-local-fixture")
	g.SetTabBridge(gatewayTabBridge{a: a})
	req := httptest.NewRequest("GET", "/tabs/events", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+g.Token())
	done := make(chan struct{})
	go func() { defer close(done); g.ServeHTTP(w, req) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("SSE handler did not close")
		}
	})
	if first := read2581(t, w.frames); first != ": connected" {
		t.Fatalf("preamble: %q", first)
	}
	if hub.subscriberCount() != 2 || cap(fast) != 128 {
		t.Fatal("unexpected fan-out setup")
	}
	s := &probeStream2581{app: a, slow: w, fast: fast, kind: kind, mode: mode}
	s.publish(t, "barrier")
	select {
	case <-w.pause:
	case <-time.After(3 * time.Second):
		t.Fatal("writer was not paused")
	}
	for i := 0; i < tabFanoutBuffer; i++ {
		s.publish(t, "filler")
	}
	start := time.Now()
	s.publish(t, kind)
	s.latency = time.Since(start)
	s.dropped = 1
	if mode != "request-only" {
		for i, name := range []string{"project-tree:runtime-changed", "runtime-state:changed", "project-tree:changed"} {
			if mode == "before-final" && i == 2 {
				s.drain(t)
			}
			a.publishTabRuntimePayload(name, []any{map[string]string{"reason": "runtime"}})
			if b := read2581(t, fast); !strings.Contains(b, `"name":"`+name+`"`) {
				t.Fatalf("normal runtime frame: %s", b)
			}
			if mode != "before-final" || i != 2 {
				s.dropped++
			}
		}
	}
	if mode == "before-final" {
		s.gap(t)
		if !strings.Contains(read2581(t, w.frames), `"name":"project-tree:changed"`) {
			t.Fatal("missing legacy signal after gap")
		}
	} else {
		s.drain(t)
	}
	return s
}

func (s *probeStream2581) publish(t *testing.T, kind string) {
	t.Helper()
	s.app.publishTabWireFrame(map[string]string{"tabId": "example", "kind": kind})
	if b := read2581(t, s.fast); !strings.Contains(b, `"kind":"`+kind+`"`) {
		t.Fatalf("normal subscriber lost %s: %s", kind, b)
	}
}
func (s *probeStream2581) drain(t *testing.T) {
	t.Helper()
	close(s.slow.resume)
	if !strings.Contains(read2581(t, s.slow.frames), `"kind":"barrier"`) {
		t.Fatal("missing barrier")
	}
	for i := 0; i < tabFanoutBuffer; i++ {
		if !strings.Contains(read2581(t, s.slow.frames), `"kind":"filler"`) {
			t.Fatalf("missing filler %d", i)
		}
	}
}
func (s *probeStream2581) gap(t *testing.T) {
	t.Helper()
	b := read2581(t, s.slow.frames)
	// A ping may be selected between the end of observation and the next frame.
	for b == ": ping" {
		b = read2581(t, s.slow.frames)
	}
	var gap struct {
		Type    string
		Dropped int
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(b, "data: ")), &gap); err != nil || gap.Type != "gap" || gap.Dropped != s.dropped {
		t.Fatalf("want gap %d, got %q", s.dropped, b)
	}
}

// These subscribers share one observation window, never a queue or app.
// No listener, phone, real configuration or application launch is required.
func TestTL2581SSEFirstPrompt(t *testing.T) {
	var quiet []*probeStream2581
	for _, kind := range []string{"approval_request", "ask_request"} {
		for _, mode := range []string{"request-only", "batch", "before-final"} {
			s := open2581(t, kind, mode)
			if mode == "before-final" {
				t.Logf("%s %s normal=%s lost=%d gap preceded last runtime frame", kind, mode, s.latency, s.dropped)
			} else {
				quiet = append(quiet, s)
			}
		}
	}
	start := time.Now()
	time.Sleep(31 * time.Second)
	for _, s := range quiet {
		pings := 0
		// Check the hub itself before causing a new publication. The writer
		// can be between receiving and flushing; its channel alone is not proof.
		hub := s.app.tabFanoutHub()
		hub.mu.Lock()
		var missing int64
		for sub := range hub.subs {
			if sub.ch != s.fast {
				missing = sub.dropped
			}
		}
		hub.mu.Unlock()
		if missing != int64(s.dropped) {
			t.Fatalf("loss no longer pending before next publication: %d", missing)
		}
		for len(s.slow.frames) > 0 {
			b := read2581(t, s.slow.frames)
			if b != ": ping" {
				t.Fatalf("%s %s unexpected quiet frame %q", s.kind, s.mode, b)
			}
			pings++
		}
		if pings < 2 {
			t.Fatalf("expected 2 live pings, got %d", pings)
		}
		s.publish(t, "after-drain")
		s.gap(t)
		next := read2581(t, s.slow.frames)
		for next == ": ping" {
			next = read2581(t, s.slow.frames)
		}
		if !strings.Contains(next, `"kind":"after-drain"`) {
			t.Fatal("no frame following gap")
		}
		t.Logf("%s %s normal=%s quiet=%s pings=%d prompt=0 gap=0 pending_loss=%d next_business_gap=%d", s.kind, s.mode, s.latency, time.Since(start), pings, missing, s.dropped)
	}
}
