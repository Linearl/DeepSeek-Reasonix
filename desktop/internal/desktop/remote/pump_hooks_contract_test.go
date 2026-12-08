package desktopremote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// pump_hooks_contract_test.go — tl2083 波3 批4 破坏即红对偶用例。
// W2 判据回壳红线：泵/发布链的 main 侧能力必须经 Hooks 回壳——
// runtime_state 帧接纳（AcceptRemoteRuntimeFrame）、权威状态探测
// （RemoteTabStatusProbe）、事件观测（OnRemoteEvent）。破坏形态：包内自建
// 接纳/探测/事件通道（W2 实证 28 红根因族）→ 本文件先红；hooks 漏装
// （双点纪律破坏）→ wired 断言红。零值 Registry（无 hooks）泵不崩 =
// nil 安全合同。

func TestRemoteTabPumpRuntimeFrameGoesThroughHook(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		// One runtime_state frame, then close the stream (pump exits).
		_, _ = w.Write([]byte("data: {\"kind\":\"runtime_state\",\"sessionPath\":\"/s1\",\"runtimeState\":{\"epoch\":1}}\n\n"))
	}))
	defer srv.Close()

	r := NewRegistry()
	r.Tabs["t1"] = &Tab{Gen: 7, Client: srv.Client(), Base: srv.URL}
	accepts := make(chan string, 4)
	r.SetHooks(Hooks{
		AcceptRemoteRuntimeFrame: func(tabID string, gen uint64, path string, frame json.RawMessage) {
			accepts <- tabID
		},
	})
	opened := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.RemoteTabPump(ctx, "t1", 7, opened)
	if err := <-opened; err != nil {
		t.Fatalf("pump open failed: %v", err)
	}
	select {
	case got := <-accepts:
		if got != "t1" {
			t.Fatalf("accept hook tab mismatch: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("runtime_state frame did not reach AcceptRemoteRuntimeFrame hook (W2 破坏形态: 包内自建接纳通道或 hook 漏装)")
	}
}

func TestPublishChainEventsAndStatusFlowThroughHooks(t *testing.T) {
	r := NewRegistry()
	tab := &Tab{Gen: 3, Routing: TabSessionRouting{CurrentPath: "/s1"}}
	tab.State = "ready"
	r.Tabs["t1"] = tab

	var events []string
	statusProbes := make(chan string, 8)
	r.SetHooks(Hooks{
		OnRemoteEvent: func(name string, _ any) { events = append(events, name) },
		RemoteTabStatusProbe: func(tabID string) (json.RawMessage, error) {
			statusProbes <- tabID
			return json.RawMessage(`{}`), nil
		},
	})

	frame := json.RawMessage(`{"kind":"turn_started","sessionPath":"/s1"}`)
	if !r.PublishRemoteTabFrame("t1", 3, "/s1", "turn_started", frame) {
		t.Fatalf("publish rejected a valid current-path frame")
	}
	// turn_started 同步面：meta 经 OnRemoteEvent 回壳（W2 红线：包内不得自建
	// 事件通道）；runtime 刷新 goroutine 经 RemoteTabStatusProbe 回壳。
	foundUpdated, foundEvent := false, false
	for _, name := range events {
		if name == "remote-tab:updated" {
			foundUpdated = true
		}
		if strings.HasSuffix(name, ":event") {
			foundEvent = true
		}
	}
	if !foundUpdated || !foundEvent {
		t.Fatalf("events did not flow through OnRemoteEvent hook: %v", events)
	}
	select {
	case got := <-statusProbes:
		if got != "t1" {
			t.Fatalf("status probe tab mismatch: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("refreshRuntime did not reach RemoteTabStatusProbe hook")
	}
	r.Tasks.Wait()

	// 当前路径 reconcile：探测走 hook 且返回 true（同步面）。
	if !r.ReconcileRemoteTabFramePath("t1", 3, "/s1") {
		t.Fatalf("current path should reconcile true via probe hook")
	}
	// 未知路径：探测确认后记为后台（reconcile=false，不再同步刷 /status）。
	if r.RouteRemoteTabFrame("t1", 3, "/s2", "notice") {
		t.Fatalf("non-current path unexpectedly treated as foreground")
	}
	if r.ReconcileRemoteTabFramePath("t1", 3, "/s2") {
		t.Fatalf("unknown path should not reconcile foreground")
	}
	// 两次同步 reconcile 均经探测 hook（异步 1 次已被上方 select 消费）。
	close(statusProbes)
	if n := len(statusProbes); n != 2 {
		t.Fatalf("status probe hook call count = %d, want 2", n)
	}
}

func TestZeroRegistryPumpNilHookSafety(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("data: {\"kind\":\"runtime_state\",\"runtimeState\":{}}\n\n"))
	}))
	defer srv.Close()
	r := NewRegistry()
	r.Tabs["t1"] = &Tab{Gen: 1, Client: srv.Client(), Base: srv.URL}
	opened := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.RemoteTabPump(ctx, "t1", 1, opened)
	}()
	if err := <-opened; err != nil {
		t.Fatalf("nil-hook pump open failed: %v", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("nil-hook pump did not exit (nil 安全合同破坏)")
	}
}
