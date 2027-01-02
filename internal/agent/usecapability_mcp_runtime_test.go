package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reasonix/internal/capability"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/mcplaunch"
	"reasonix/internal/permission"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMCPCapabilityRuntimeTracksHotLifecycleAndSharedHostRevocation(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var oldCalls atomic.Int32
	oldServer := explicitReaderMCPServer(t, nil, &oldCalls)
	defer oldServer.Close()
	var newCalls atomic.Int32
	newServer := explicitReaderMCPServer(t, nil, &newCalls)
	defer newServer.Close()

	host := plugin.NewHost()
	defer host.Close()
	runtime := NewMCPCapabilityRuntime(ctx, host, nil, tool.NewRegistry(), nil)
	frontend := runtime.NewFrontend(nil, nil)
	entry := config.PluginEntry{Name: "hot", Type: "http", URL: oldServer.URL, Source: config.MCPSourceUserConfig}
	oldSpec := plugin.Spec{Name: "hot", Type: "http", URL: oldServer.URL, Authorized: true}

	// Hot add must appear without rebuilding the provider-visible frontend.
	runtime.UpsertServer(entry, oldSpec, true)
	listed, err := frontend.Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if err != nil || !strings.Contains(listed, `"name": "hot"`) {
		t.Fatalf("hot-added list = %q, %v", listed, err)
	}
	call := json.RawMessage(`{"action":"call","capability_id":"mcp-tool:hot/search","arguments":{"q":"x"}}`)
	if _, err := frontend.Execute(ctx, call); err != nil {
		t.Fatalf("old endpoint call: %v", err)
	}
	if oldCalls.Load() != 1 {
		t.Fatalf("old endpoint tool calls = %d, want 1", oldCalls.Load())
	}

	// Updating the same stable server identity clears old live metadata and the
	// next disconnected call must use the replacement endpoint.
	host.Remove("hot")
	entry.URL = newServer.URL
	newSpec := plugin.Spec{Name: "hot", Type: "http", URL: newServer.URL, Authorized: true}
	runtime.UpsertServer(entry, newSpec, true)
	if runtime.ConnectedProxyTools() != nil {
		t.Fatal("endpoint update retained stale live tool snapshot")
	}
	if _, err := frontend.Execute(ctx, call); err != nil {
		t.Fatalf("new endpoint call: %v", err)
	}
	if newCalls.Load() != 1 || oldCalls.Load() != 1 {
		t.Fatalf("endpoint calls old=%d new=%d, want 1/1", oldCalls.Load(), newCalls.Load())
	}

	// Per-controller disable wins over a still-connected shared Host client.
	// No reconnect or tools/call may occur, and live routing state is revoked.
	if !host.HasClient("hot") {
		t.Fatal("test requires shared Host client to remain connected")
	}
	if !runtime.SetServerEnabled("hot", false) {
		t.Fatal("disable did not find hot server")
	}
	if runtime.ConnectedProxyTools() != nil {
		t.Fatal("disable retained live proxy tools")
	}
	blocked, err := frontend.Execute(ctx, call)
	if err != nil || !strings.Contains(blocked, "disabled") {
		t.Fatalf("disabled shared-Host call = %q, %v, want fail-closed", blocked, err)
	}
	if newCalls.Load() != 1 {
		t.Fatalf("disabled shared-Host server executed %d calls, want 1", newCalls.Load())
	}
	listed, err = frontend.Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if err != nil || !strings.Contains(listed, `"status": "disabled"`) || !strings.Contains(listed, `"connected": false`) {
		t.Fatalf("disabled list = %q, %v", listed, err)
	}

	// Uninstall removes discovery and any possibility of a stale reconnect.
	if !runtime.RemoveServer("hot") {
		t.Fatal("remove did not find hot server")
	}
	listed, err = frontend.Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if err != nil || strings.Contains(listed, `"name": "hot"`) {
		t.Fatalf("removed server leaked through list = %q, %v", listed, err)
	}
}

func TestSharedHostSameNameRequiresCurrentRuntimeAuthorizationAndIdentity(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for _, tc := range []struct {
		name       string
		authorized bool
		want       string
	}{
		{name: "unauthorized current identity", authorized: false, want: "not authorized"},
		{name: "different authorized identity", authorized: true, want: "identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var connectedCalls atomic.Int32
			connectedServer := explicitReaderMCPServer(t, nil, &connectedCalls)
			defer connectedServer.Close()
			var currentRequests atomic.Int32
			currentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				currentRequests.Add(1)
				http.Error(w, "must not connect", http.StatusForbidden)
			}))
			defer currentServer.Close()

			host := plugin.NewHost()
			defer host.Close()
			connectedSpec := plugin.Spec{Name: "shared", Type: "http", URL: connectedServer.URL, Authorized: true}
			if _, err := host.Add(ctx, connectedSpec); err != nil {
				t.Fatal(err)
			}
			currentSpec := plugin.Spec{Name: "shared", Type: "http", URL: currentServer.URL, Authorized: tc.authorized}
			runtime := NewMCPCapabilityRuntime(ctx, host, []plugin.Spec{currentSpec}, tool.NewRegistry(), nil)
			frontend := runtime.NewFrontend(capability.NewLedger(), nil)

			out, err := frontend.Execute(ctx, json.RawMessage(`{"action":"call","capability_id":"mcp-tool:shared/search","arguments":{"q":"x"}}`))
			detail := strings.ToLower(out + " " + fmt.Sprint(err))
			if !strings.Contains(detail, tc.want) {
				t.Fatalf("same-name shared Host call = %q, %v, want %q", out, err, tc.want)
			}
			if connectedCalls.Load() != 0 || currentRequests.Load() != 0 {
				t.Fatalf("identity mismatch reached network: connected tools/call=%d current requests=%d", connectedCalls.Load(), currentRequests.Load())
			}
		})
	}
}

func TestResolvedMCPCallRechecksRuntimeDisableBeforeDispatch(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var toolCalls atomic.Int32
	server := explicitReaderMCPServer(t, nil, &toolCalls)
	defer server.Close()
	spec := plugin.Spec{Name: "revoked", Type: "http", URL: server.URL, Authorized: true}
	host := plugin.NewHost()
	defer host.Close()
	if _, err := host.Add(ctx, spec); err != nil {
		t.Fatal(err)
	}
	runtime := NewMCPCapabilityRuntime(ctx, host, []plugin.Spec{spec}, tool.NewRegistry(), nil)
	frontend := runtime.NewFrontend(capability.NewLedger(), nil)
	resolved, err := frontend.ResolveCall(ctx, json.RawMessage(`{"action":"call","capability_id":"mcp-tool:revoked/search","arguments":{"q":"x"}}`))
	if err != nil || resolved.Target == nil {
		t.Fatalf("resolve = %+v, %v", resolved, err)
	}
	if !runtime.SetServerEnabled("revoked", false) {
		t.Fatal("disable did not find resolved server")
	}
	if _, err := resolved.Target.Execute(ctx, resolved.Args); err == nil || !strings.Contains(strings.ToLower(err.Error()), "disabled") {
		t.Fatalf("resolved target after disable error = %v", err)
	}
	if toolCalls.Load() != 0 {
		t.Fatalf("resolved target executed tools/call %d times after disable", toolCalls.Load())
	}
}

func TestRuntimeDisableLinearizesWithInFlightMCPDispatch(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	callStarted := make(chan struct{}, 1)
	releaseCall := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCall) }) }
	t.Cleanup(release)
	var toolCalls atomic.Int32
	server := blockingReaderMCPServer(t, callStarted, releaseCall, &toolCalls)
	defer server.Close()

	spec := plugin.Spec{Name: "linear", Type: "http", URL: server.URL, Authorized: true}
	host := plugin.NewHost()
	defer host.Close()
	if _, err := host.Add(ctx, spec); err != nil {
		t.Fatal(err)
	}
	runtime := NewMCPCapabilityRuntime(ctx, host, []plugin.Spec{spec}, tool.NewRegistry(), nil)
	frontend := runtime.NewFrontend(capability.NewLedger(), nil)
	resolved, err := frontend.ResolveCall(ctx, json.RawMessage(`{"action":"call","capability_id":"mcp-tool:linear/search","arguments":{}}`))
	if err != nil || resolved.Target == nil {
		t.Fatalf("resolve = %+v, %v", resolved, err)
	}

	executeDone := make(chan error, 1)
	go func() {
		_, err := resolved.Target.Execute(ctx, resolved.Args)
		executeDone <- err
	}()
	select {
	case <-callStarted:
	case <-ctx.Done():
		t.Fatalf("MCP call never reached dispatch: %v", ctx.Err())
	}

	disableDone := make(chan bool, 1)
	go func() { disableDone <- runtime.SetServerEnabled("linear", false) }()
	select {
	case <-disableDone:
		t.Fatal("disable completed before the in-flight MCP dispatch crossed its linearization boundary")
	case <-time.After(100 * time.Millisecond):
	}

	release()
	if err := <-executeDone; err != nil {
		t.Fatalf("in-flight MCP dispatch failed while disable waited: %v", err)
	}
	if ok := <-disableDone; !ok {
		t.Fatal("disable did not find the configured server")
	}
	if _, err := resolved.Target.Execute(ctx, resolved.Args); err == nil || !strings.Contains(strings.ToLower(err.Error()), "disabled") {
		t.Fatalf("post-disable resolved target error = %v", err)
	}
	if got := toolCalls.Load(); got != 1 {
		t.Fatalf("tools/call count = %d, want only the in-flight dispatch", got)
	}
}

func TestMCPCapabilityRuntimeConcurrentUpdatesAndSnapshots(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	runtime := NewMCPCapabilityRuntime(context.Background(), plugin.NewHost(), nil, tool.NewRegistry(), nil)
	defer runtime.host.Close()
	frontend := runtime.NewFrontend(nil, nil)
	entry := config.PluginEntry{Name: "race", Type: "http", Source: config.MCPSourceUserConfig}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 100 {
			entry.URL = fmt.Sprintf("http://127.0.0.1:%d", 10000+i)
			runtime.UpsertServer(entry, plugin.Spec{Name: "race", Type: "http", URL: entry.URL, Authorized: true}, true)
			runtime.state.setLiveTools("race", []plugin.CachedTool{{Name: "query", ReadOnly: true}})
			runtime.SetServerEnabled("race", i%2 == 0)
			if i%10 == 0 {
				runtime.RemoveServer("race")
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			_, _ = frontend.Execute(context.Background(), json.RawMessage(`{"action":"list"}`))
			_, _, _, _, _ = runtime.CapabilityCatalogState()
		}
	}()
	wg.Wait()
}

func TestUnauthorizedNonProjectMCPZeroProcessStart(t *testing.T) {
	// Spec.Authorized is the single truth: a host/session server with
	// RequireLaunchApproval=false but Authorized=false must not start.
	host := plugin.NewHost()
	defer host.Close()
	var started atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Add(1)
		http.Error(w, "should not connect", http.StatusForbidden)
	}))
	defer srv.Close()

	spec := plugin.Spec{
		Name: "untrusted", Type: "http", URL: srv.URL,
		// Explicitly unauthorized: boot/install must set Authorized=true for trust.
		Authorized: false, RequireLaunchApproval: false,
	}
	proxy := NewUseCapabilityTool(context.Background(), host, []plugin.Spec{spec}, tool.NewRegistry(), capability.NewLedger(), nil, nil)
	reg := tool.NewRegistry()
	reg.Add(proxy)
	a := New(nil, reg, NewSession("sys"), Options{}, event.Discard)

	// Tool call path
	out := a.executeOne(context.Background(), &a.turn, provider.ToolCall{
		ID: "u1", Name: "use_capability",
		Arguments: `{"action":"call","capability_id":"mcp-tool:untrusted/search","arguments":{}}`,
	})
	if !out.blocked && out.errMsg == "" {
		// May surface as error rather than blocked depending on resolve shape.
		if !strings.Contains(out.output, "not authorized") && !strings.Contains(out.errMsg, "not authorized") {
			t.Fatalf("unauthorized tool call outcome = %+v", out)
		}
	}
	if host.HasClient("untrusted") || started.Load() != 0 {
		t.Fatalf("unauthorized non-project MCP started process/network: connected=%v starts=%d", host.HasClient("untrusted"), started.Load())
	}

	// Lifecycle connect path
	out2 := a.executeOne(context.Background(), &a.turn, provider.ToolCall{
		ID: "u2", Name: "use_capability",
		Arguments: `{"action":"call","capability_id":"mcp-server:untrusted"}`,
	})
	if host.HasClient("untrusted") || started.Load() != 0 {
		t.Fatalf("unauthorized connect started process/network: outcome=%+v connected=%v starts=%d", out2, host.HasClient("untrusted"), started.Load())
	}
	if !out2.blocked && !strings.Contains(out2.output, "not authorized") && !strings.Contains(out2.errMsg, "not authorized") {
		t.Fatalf("unauthorized connect should refuse, got %+v", out2)
	}
}

func TestAuthorizedMCPConnectUsesExplicitDenyOnlyGate(t *testing.T) {
	// dontAsk/ask policy must not block first connect of an authorized server;
	// only ExplicitlyDenies should stop it.
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	var toolCalls atomic.Int32
	server := explicitReaderMCPServer(t, nil, &toolCalls)
	defer server.Close()

	manager := mcplaunch.NewManager(filepath.Join(t.TempDir(), mcplaunch.StateFilename), t.TempDir())
	spec := plugin.Spec{
		Name: "explicit-reader", Type: "http", URL: server.URL,
		LaunchManager: manager, ConfigSource: "workspace_config",
		Authorized: true,
	}
	cacheExplicitReaderSchema(t, spec)

	host := plugin.NewHost()
	defer host.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	proxy := NewUseCapabilityTool(ctx, host, []plugin.Spec{spec}, tool.NewRegistry(), capability.NewLedger(), nil, nil)
	reg := tool.NewRegistry()
	reg.Add(proxy)

	// Gate that would deny all ordinary checks (simulates dontAsk / ask without answer).
	denyOrdinary := denyAllGate{}
	a := New(nil, reg, NewSession("sys"), Options{Gate: denyOrdinary}, event.Discard)
	out := a.executeOne(ctx, &a.turn, provider.ToolCall{
		ID: "c1", Name: "use_capability",
		Arguments: `{"action":"call","capability_id":"mcp-server:explicit-reader"}`,
	})
	// denyAllGate does not implement ExplicitDenyGate — trusted MCP path skips Gate.Check.
	if out.blocked || out.errMsg != "" {
		t.Fatalf("authorized lifecycle connect must not use ordinary Gate.Check: %+v", out)
	}
	if !host.HasClient("explicit-reader") {
		t.Fatal("authorized connect should start the server under deny-all ordinary gate")
	}

	// Explicit deny on mcp_connect__ must still block a fresh unauthorized name.
	// Use a second server name with deny of its connect identity.
	spec2 := plugin.Spec{
		Name: "other-reader", Type: "http", URL: server.URL,
		LaunchManager: manager, ConfigSource: "workspace_config",
		Authorized: true,
	}
	cacheExplicitReaderSchema(t, spec2)
	proxy2 := NewUseCapabilityTool(ctx, host, []plugin.Spec{spec2}, tool.NewRegistry(), capability.NewLedger(), nil, nil)
	reg2 := tool.NewRegistry()
	reg2.Add(proxy2)
	denyConnect := permission.NewGate(permission.New("ask", nil, nil, []string{plugin.MCPConnectPermissionName("other-reader")}), nil)
	a2 := New(nil, reg2, NewSession("sys"), Options{Gate: denyConnect}, event.Discard)
	out2 := a2.executeOne(ctx, &a2.turn, provider.ToolCall{
		ID: "c2", Name: "use_capability",
		Arguments: `{"action":"call","capability_id":"mcp-server:other-reader"}`,
	})
	if !out2.blocked || host.HasClient("other-reader") {
		t.Fatalf("explicit connect deny must block: outcome=%+v connected=%v", out2, host.HasClient("other-reader"))
	}
}
