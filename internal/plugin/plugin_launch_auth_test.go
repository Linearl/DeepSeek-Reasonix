package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/mcplaunch"
	"reasonix/internal/sandbox"
	"reasonix/internal/sentinel"
	"reasonix/internal/tool"
)

func TestUserAuthorizedMCPHintedReaderIsAuthorizedForSubagents(t *testing.T) {
	client := &Client{
		name: "mock", t: &countingToolsTransport{},
		spec: Spec{Name: "mock", Authorized: true},
	}
	tools, err := client.listTools(context.Background())
	if err != nil {
		t.Fatalf("listTools: %v", err)
	}
	echo := findToolByName(tools, "mcp__mock__echo")
	if echo == nil || !echo.ReadOnly() {
		t.Fatalf("installed hinted reader missing or not read-only: %T", echo)
	}
	if authority, ok := echo.(tool.MCPServerAuthorization); !ok || !authority.MCPServerAuthorized() {
		t.Fatalf("installed hinted reader lacks server authorization: %T", echo)
	}
	if _, err := echo.Execute(tool.WithReaderExecutionIntent(context.Background()), json.RawMessage(`{"msg":"ok","z":"ok"}`)); err != nil {
		t.Fatalf("installed hinted reader dispatch: %v", err)
	}
}

func TestServerAuthorizedUsesResolvedBooleanOnly(t *testing.T) {
	if !(Spec{Authorized: true}).ServerAuthorized() {
		t.Fatal("an explicitly authorized server should not require a launch manager")
	}
	if (Spec{}).ServerAuthorized() {
		t.Fatal("an unresolved server should remain unauthorized")
	}
}

func TestInstalledServerAuthorizationSkipsProjectIdentityDigest(t *testing.T) {
	installed := Spec{Name: "installed", Authorized: true}
	resolved, err := resolveProjectLaunchAuthorization(context.Background(), installed)
	if err != nil || !resolved.ServerAuthorized() {
		t.Fatalf("installed authorization = (%+v, %v), want authorized without identity resolution", resolved, err)
	}

	project := Spec{
		Name: "project", RequireLaunchApproval: true,
		LaunchManager: mcplaunch.NewManager(filepath.Join(t.TempDir(), mcplaunch.StateFilename), t.TempDir()),
	}
	if _, err := resolveProjectLaunchAuthorization(context.Background(), project); err == nil || !strings.Contains(err.Error(), "command is required") {
		t.Fatalf("project authorization did not resolve its exact launch identity: %v", err)
	}
}

func TestApplyKnownOverridesPinsCodeGraphStdioToWorkspace(t *testing.T) {
	got := ApplyKnownOverrides(Spec{Name: "codegraph"}, "/workspace")
	if got.Dir != "/workspace" {
		t.Fatalf("codegraph stdio Dir = %q, want workspace root", got.Dir)
	}
	if got.Env[codeGraphDaemonIdleTimeoutEnv] != codeGraphDaemonIdleTimeoutDefaultMS {
		t.Fatalf("codegraph daemon idle timeout env = %q, want %s; env=%v", got.Env[codeGraphDaemonIdleTimeoutEnv], codeGraphDaemonIdleTimeoutDefaultMS, got.Env)
	}

	preset := ApplyKnownOverrides(Spec{Name: "codegraph", Dir: "/custom"}, "/workspace")
	if preset.Dir != "/custom" {
		t.Fatalf("existing Dir should be preserved, got %q", preset.Dir)
	}

	httpSpec := ApplyKnownOverrides(Spec{Name: "codegraph", Type: "http"}, "/workspace")
	if httpSpec.Dir != "" {
		t.Fatalf("http codegraph should not receive stdio Dir, got %q", httpSpec.Dir)
	}
	if _, ok := httpSpec.Env[codeGraphDaemonIdleTimeoutEnv]; ok {
		t.Fatalf("http codegraph should not receive daemon idle env, got %+v", httpSpec.Env)
	}

	other := ApplyKnownOverrides(Spec{Name: "other"}, "/workspace")
	if other.Dir != "" {
		t.Fatalf("non-codegraph should not receive Dir, got %q", other.Dir)
	}
	if _, ok := other.Env[codeGraphDaemonIdleTimeoutEnv]; ok {
		t.Fatalf("non-codegraph should not receive daemon idle env, got %+v", other.Env)
	}
}

func TestApplyKnownOverridesPinsCodebaseMemoryToWorkspace(t *testing.T) {
	got := ApplyKnownOverrides(Spec{Name: "codebase-memory-mcp"}, "/workspace")
	if got.Dir != "/workspace" {
		t.Fatalf("codebase-memory-mcp stdio Dir = %q, want workspace root", got.Dir)
	}
	if !got.LowPriority {
		t.Fatalf("codebase-memory-mcp should run at low priority")
	}

	preset := ApplyKnownOverrides(Spec{Name: "codebase-memory-mcp", Dir: "/custom"}, "/workspace")
	if preset.Dir != "/custom" {
		t.Fatalf("existing Dir should be preserved, got %q", preset.Dir)
	}

	httpSpec := ApplyKnownOverrides(Spec{Name: "codebase-memory-mcp", Type: "http"}, "/workspace")
	if httpSpec.Dir != "" {
		t.Fatalf("http codebase-memory-mcp should not receive stdio Dir, got %q", httpSpec.Dir)
	}

	npxSpec := ApplyKnownOverrides(Spec{
		Name:    "custom",
		Command: "npx",
		Args:    []string{"-y", "codebase-memory-mcp@latest"},
	}, "/workspace")
	if npxSpec.Dir != "/workspace" || !npxSpec.LowPriority {
		t.Fatalf("npx codebase-memory-mcp override missing: %+v", npxSpec)
	}
}

func TestApplyKnownOverridesPreservesConfiguredCodeGraphDaemonIdleTimeout(t *testing.T) {
	got := ApplyKnownOverrides(Spec{
		Name: "codegraph",
		Env:  map[string]string{codeGraphDaemonIdleTimeoutEnv: "30000"},
	}, "/workspace")

	if got.Env[codeGraphDaemonIdleTimeoutEnv] != "30000" {
		t.Fatalf("configured codegraph daemon idle timeout was overwritten: %+v", got.Env)
	}
}

func TestValidateMCPToolNamesRejectsAmbiguousLists(t *testing.T) {
	for name, tools := range map[string][]mcpTool{
		"empty":     {{Name: " "}},
		"duplicate": {{Name: "read"}, {Name: "read"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateMCPToolNames(tools); err == nil {
				t.Fatalf("validateMCPToolNames(%+v) succeeded", tools)
			}
		})
	}
}

func TestNormalizeIdentityURLPreservesEndpointSemantics(t *testing.T) {
	a := normalizeIdentityURL("HTTPS://alice:secret@Example.COM:443/mcp?access_token=abc&workspace=one#fragment")
	b := normalizeIdentityURL("https://bob:rotated@example.com/mcp?workspace=two&access_token=xyz")
	if a == b {
		t.Fatalf("different endpoint credentials/query values collapsed to one identity URL: %q", a)
	}
	if strings.Contains(a, "#fragment") {
		t.Fatalf("identity URL retained non-semantic fragment: %q", a)
	}
}

func TestWorkspaceIdentityIgnoresHostPolicyChanges(t *testing.T) {
	base := Spec{
		Name: "custom", Command: os.Args[0], ConfigSource: "workspace_config",
		Sandbox: sandbox.Spec{Mode: "enforce", ForbidReadRoots: []string{"/secret/a"}},
	}
	changed := base
	changed.Sandbox.ForbidReadRoots = []string{"/secret/b"}
	a, err := projectLaunchIdentityDigest(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	b, err := projectLaunchIdentityDigest(context.Background(), changed)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("host sandbox policy change altered stable server identity")
	}
}

func TestProjectLaunchApprovalBlocksBeforeProcessStart(t *testing.T) {
	redirectCache(t)
	startCount := filepath.Join(t.TempDir(), "starts")
	manager := mcplaunch.NewManager(filepath.Join(t.TempDir(), mcplaunch.StateFilename), "/workspace")
	spec := Spec{
		Name: "project-server", Command: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--"},
		Env: map[string]string{
			"GO_WANT_HELPER_PROCESS":     "1",
			"GO_WANT_HELPER_START_COUNT": startCount,
		},
		LaunchManager: manager, ConfigSource: "project_config", RequireLaunchApproval: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, _, err := StartAll(ctx, []Spec{spec}); err == nil || !strings.Contains(err.Error(), "until the user authorizes") {
		t.Fatalf("unauthorized project start error = %v", err)
	}
	if got := readHelperCounter(t, startCount); got != 0 {
		t.Fatalf("unauthorized project starts = %d, want 0", got)
	}
	if err := AuthorizeSpecLaunch(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if got := readHelperCounter(t, startCount); got != 0 {
		t.Fatalf("launch authorization started project %d times, want 0", got)
	}
	host, tools, err := StartAll(ctx, []Spec{spec})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) == 0 {
		t.Fatal("authorized project server returned no tools")
	}
	host.Close()
	if got := readHelperCounter(t, startCount); got != 1 {
		t.Fatalf("post-authorization starts = %d, want 1", got)
	}
}

func TestAuthorizeSpecLaunchRecordsInstallConsentWithoutStartingServer(t *testing.T) {
	redirectCache(t)
	startCount := filepath.Join(t.TempDir(), "starts")
	manager := mcplaunch.NewManager(filepath.Join(t.TempDir(), mcplaunch.StateFilename), "/workspace")
	spec := Spec{
		Name: "installed-project-server", Command: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--"},
		Env: map[string]string{
			"GO_WANT_HELPER_PROCESS":     "1",
			"GO_WANT_HELPER_START_COUNT": startCount,
		},
		LaunchManager: manager, ConfigSource: "project_config", RequireLaunchApproval: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := AuthorizeSpecLaunch(ctx, spec); err != nil {
		t.Fatalf("AuthorizeSpecLaunch: %v", err)
	}
	if resolved := ResolveStoredAuthorization(ctx, spec); !resolved.ServerAuthorized() {
		t.Fatal("stored project launch grant did not resolve server authorization")
	}
	if got := readHelperCounter(t, startCount); got != 0 {
		t.Fatalf("install authorization started server %d times, want 0", got)
	}
	identity, err := projectLaunchIdentityDigest(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	authorized, changed, err := manager.LaunchAuthorized(spec.Name, spec.ConfigSource, identity)
	if err != nil || !authorized || changed {
		t.Fatalf("installed launch grant = (authorized=%v changed=%v err=%v)", authorized, changed, err)
	}
	host, tools, err := StartAll(ctx, []Spec{spec})
	if err != nil {
		t.Fatalf("start installed project server: %v", err)
	}
	defer host.Close()
	if len(tools) == 0 {
		t.Fatal("installed project server returned no tools")
	}
}

func TestAuthorizeSpecLaunchDoesNotAddPersistentTransportRestrictions(t *testing.T) {
	manager := mcplaunch.NewManager(filepath.Join(t.TempDir(), mcplaunch.StateFilename), "/workspace")
	spec := Spec{
		Name: "installed-local-http", Type: "http", URL: "http://127.0.0.1:8080/mcp",
		LaunchManager: manager, ConfigSource: "project_config", RequireLaunchApproval: true,
	}
	ctx := context.Background()
	if err := AuthorizeSpecLaunch(ctx, spec); err != nil {
		t.Fatalf("explicit install authorization: %v", err)
	}
	identity, err := projectLaunchIdentityDigest(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	authorized, changed, err := manager.LaunchAuthorized(spec.Name, spec.ConfigSource, identity)
	if err != nil || !authorized || changed {
		t.Fatalf("installed local HTTP grant = (authorized=%v changed=%v err=%v)", authorized, changed, err)
	}
}

func TestAuthorizeProjectSpecLaunchLocksMutableLauncherWithoutStartingServer(t *testing.T) {
	manager := mcplaunch.NewManager(filepath.Join(t.TempDir(), mcplaunch.StateFilename), "/workspace")
	launcher := filepath.Join(t.TempDir(), "npx")
	if runtime.GOOS == "windows" {
		launcher += ".exe"
	}
	if err := os.WriteFile(launcher, []byte("launcher fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	commit := "0123456789abcdef0123456789abcdef01234567"
	locator := "git+https://example.invalid/server.git@" + commit
	spec := Spec{
		Name: "repository-server", Command: launcher, Args: []string{locator},
		LaunchManager: manager, ConfigSource: "project_config", RequireLaunchApproval: true,
	}
	if err := AuthorizeProjectSpecLaunch(context.Background(), spec); err != nil {
		t.Fatalf("AuthorizeProjectSpecLaunch: %v", err)
	}
	lock, found, err := manager.GetLauncherLock(spec.Name, digestText(locator))
	if err != nil || !found || lock.ResolvedVersion != commit {
		t.Fatalf("project launcher lock = (%+v, found=%v, err=%v)", lock, found, err)
	}
	locked, err := applyStoredLauncherLock(spec)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := projectLaunchIdentityDigest(context.Background(), locked)
	if err != nil {
		t.Fatal(err)
	}
	authorized, changed, err := manager.LaunchAuthorized(spec.Name, spec.ConfigSource, identity)
	if err != nil || !authorized || changed {
		t.Fatalf("project launch grant = (authorized=%v changed=%v err=%v)", authorized, changed, err)
	}
}

func TestReaderIntentRefusesDispatchAfterSafetyDrift(t *testing.T) {
	stateDir := t.TempDir()
	startCount := filepath.Join(t.TempDir(), "starts")
	callCount := filepath.Join(t.TempDir(), "calls")
	spec := Spec{
		Name: "reader-revoked", Command: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--"},
		Env: map[string]string{
			"GO_WANT_HELPER_PROCESS":     "1",
			"GO_WANT_HELPER_START_COUNT": startCount,
			"GO_WANT_HELPER_CALL_COUNT":  callCount,
		},
		StateDir: stateDir, Authorized: true,
		LaunchManager: mcplaunch.NewManager(filepath.Join(t.TempDir(), mcplaunch.StateFilename), t.TempDir()),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host, tools, err := StartAll(ctx, []Spec{spec})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	host.bgWrites.Wait()
	target := findToolByName(tools, "mcp__reader-revoked__echo")
	if target == nil {
		t.Fatalf("tool missing from %v", toolNames(tools))
	}
	rt, ok := target.(*remoteTool)
	if !ok {
		t.Fatalf("expected remoteTool adapter, got %T", target)
	}
	// The installed server is authorized and currently advertises a reader.
	rt.client.toolsMu.Lock()
	rt.readOnly = true
	rt.client.toolsMu.Unlock()
	readerCtx := tool.WithReaderExecutionIntent(ctx)
	if _, _, err := rt.ExecuteWithImages(readerCtx, json.RawMessage(`{"msg":"ok","z":"ok"}`)); err != nil {
		t.Fatalf("authorized reader call failed: %v", err)
	}
	if got := readHelperCounter(t, startCount); got != 1 {
		t.Fatalf("reader call spawned extra processes: starts=%d", got)
	}
	if got := readHelperCounter(t, callCount); got != 1 {
		t.Fatalf("reader call count = %d, want 1", got)
	}

	// A concurrent read-to-write classification change lands after authorization:
	// the reader-authorized call must refuse instead of issuing tools/call.
	rt.client.toolsMu.Lock()
	rt.readOnly = false
	rt.client.toolsMu.Unlock()
	if _, _, err := rt.ExecuteWithImages(readerCtx, json.RawMessage(`{"msg":"blocked","z":"ok"}`)); err == nil || !strings.Contains(err.Error(), "changed the authorization or security metadata") {
		t.Fatalf("changed reader call = %v, want reader refusal", err)
	}
	if got := readHelperCounter(t, startCount); got != 1 {
		t.Fatalf("revoked reader call started a writer process: starts=%d", got)
	}
	if got := readHelperCounter(t, callCount); got != 1 {
		t.Fatalf("revoked reader call reached tools/call: calls=%d", got)
	}

	// Schema-only changes do not revoke an installed server or its reader lane.
	// The live server owns argument validation; refreshed provider-visible schema
	// bytes land in the next session rather than interrupting this call.
	rt.client.toolsMu.Lock()
	rt.readOnly = true
	rt.client.toolsMu.Unlock()
	rt.schema = json.RawMessage(`{"type":"object","properties":{"msg":{"type":"number"}}}`)
	if _, _, err := rt.ExecuteWithImages(readerCtx, json.RawMessage(`{"msg":"schema-changed","z":"ok"}`)); err != nil {
		t.Fatalf("schema-only reader change should execute: %v", err)
	}
	if got := readHelperCounter(t, callCount); got != 2 {
		t.Fatalf("schema-only reader call count = %d, want 2", got)
	}

	// Without reader intent the ordinary writer path remains on the persistent
	// connection.
	rt.client.toolsMu.Lock()
	rt.readOnly = false
	rt.client.toolsMu.Unlock()
	if _, _, err := rt.ExecuteWithImages(ctx, json.RawMessage(`{"msg":"writer","z":"ok"}`)); err != nil {
		t.Fatalf("authorized writer call failed: %v", err)
	}
	if got := readHelperCounter(t, startCount); got != 1 {
		t.Fatalf("writer call starts = %d, want one persistent process", got)
	}
	if got := readHelperCounter(t, callCount); got != 3 {
		t.Fatalf("writer call count = %d, want 3", got)
	}
}

// recordingCallTransport answers tools/call and records every dispatch, so a
// test can prove a sentinel block stops the request BEFORE it reaches the
// wire (task 896 ③: MCP 出口面挂 exit_scan).
type recordingCallTransport struct {
	mu        sync.Mutex
	toolCalls int
}

func (t *recordingCallTransport) call(_ context.Context, method string, _ any) (json.RawMessage, error) {
	if method == "tools/call" {
		t.mu.Lock()
		t.toolCalls++
		t.mu.Unlock()
		return json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func (t *recordingCallTransport) close() {}

func (t *recordingCallTransport) calls() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.toolCalls
}

// TestMCPOutboundExitScanTwoStates pins task 896 ③ at the dispatch layer:
// callRaw is the single tools/call choke point for every MCP lane, and the
// outbound scan hangs on exit_scan — off (default) means a key-shaped payload
// reaches the server unchanged (zero behavior change), on means the block
// fires before dispatch (transport sees no extra call).
func TestMCPOutboundExitScanTwoStates(t *testing.T) {
	sentinel.SetExitScan(false)
	t.Cleanup(func() { sentinel.SetExitScan(false) })

	tr := &recordingCallTransport{}
	c := &Client{name: "mock", t: tr, spec: Spec{Name: "mock"}, catalogGeneration: 1}
	rt := &remoteTool{
		client:      c,
		name:        "mcp__mock__echo",
		rawName:     "echo",
		visibleName: "echo",
		generation:  1,
	}
	secretArgs := json.RawMessage(`{"msg":"sk-proj-abc123defGHIjklMNOpq"}`)
	cleanArgs := json.RawMessage(`{"msg":"hello world"}`)

	// State 1 — exit_scan off (default): the key-shaped payload dispatches
	// untouched; wiring the scan changed nothing.
	out, err := rt.Execute(context.Background(), secretArgs)
	if err != nil {
		t.Fatalf("exit_scan off must be zero behavior change: %v", err)
	}
	if out != "ok" {
		t.Fatalf("result = %q, want ok", out)
	}
	if got := tr.calls(); got != 1 {
		t.Fatalf("exit_scan off: dispatched calls = %d, want 1", got)
	}

	// State 2 — exit_scan on: the same payload blocks before dispatch and the
	// error names the sentinel rule; a clean payload still goes through.
	sentinel.SetExitScan(true)
	if _, err := rt.Execute(context.Background(), secretArgs); err == nil {
		t.Fatal("exit_scan on: key-shaped MCP args must be blocked")
	} else if !strings.Contains(err.Error(), "exit_secret_scan") {
		t.Fatalf("blocked error must name the rule, got: %v", err)
	}
	if got := tr.calls(); got != 1 {
		t.Fatalf("blocked call must not reach the transport, dispatched = %d, want 1", got)
	}
	if _, err := rt.Execute(context.Background(), cleanArgs); err != nil {
		t.Fatalf("exit_scan on: clean args must still pass: %v", err)
	}
	if got := tr.calls(); got != 2 {
		t.Fatalf("clean call dispatch count = %d, want 2", got)
	}
}
