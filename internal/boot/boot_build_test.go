package boot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/agent/testutil"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/memory"
	"reasonix/internal/provider"

	// Blank import registers the provider kind the same way cmd/reasonix's main
	// does; importing builtin above registers the built-in tools.
	_ "reasonix/internal/provider/anthropic"
	_ "reasonix/internal/provider/openai"
)

func TestAgentKeepPolicyFromConfig(t *testing.T) {
	if got := agentKeepPolicy(nil); got != agent.KeepErrors|agent.KeepUserMarked {
		t.Fatalf("nil keep policy = %v, want KeepErrors|KeepUserMarked", got)
	}
	if got := agentKeepPolicy([]string{}); got != 0 {
		t.Fatalf("empty keep policy = %v, want 0", got)
	}
	if got := agentKeepPolicy([]string{"errors", "user_marked"}); got != agent.KeepErrors|agent.KeepUserMarked {
		t.Fatalf("combined keep policy = %v, want errors|user_marked", got)
	}
}

// TestBuildFoldsProjectMemoryIntoSystemPrompt is the end-to-end proof of the
// cache-first wiring: a project REASONIX.md is discovered at boot and folded
// into the session's system message (the cached prefix), and the `remember`
// tool is registered. It builds a real Controller from a throwaway project dir.
func TestBuildFoldsProjectMemoryIntoSystemPrompt(t *testing.T) {
	dir := robustTempDir(t)
	t.Chdir(dir)

	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE SYSTEM PROMPT"

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)
	writeFile(t, dir, "REASONIX.md", "Project rule: always run go vet before committing.")

	ctrl, err := Build(context.Background(), Options{}) // RequireKey false: no network/key needed
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	// The system message is the cached prefix; it must contain both the base
	// prompt and the discovered memory.
	sys := systemMessage(ctrl.History())
	if !strings.Contains(sys, "BASE SYSTEM PROMPT") {
		t.Fatalf("base prompt missing from system message:\n%s", sys)
	}
	if !strings.Contains(sys, "always run go vet before committing") {
		t.Fatalf("project REASONIX.md not folded into system message:\n%s", sys)
	}
	// Base must come first so it stays a valid cache prefix when memory changes.
	if strings.Index(sys, "BASE SYSTEM PROMPT") > strings.Index(sys, "always run go vet") {
		t.Fatalf("memory should follow the base prompt, not precede it:\n%s", sys)
	}

	if mem := ctrl.Memory(); mem == nil || len(mem.Docs) == 0 {
		t.Fatal("controller memory set is empty after discovering REASONIX.md")
	}
}

func TestBuildRunsCleanupPendingReconciler(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)
	sessionDir := filepath.Join(t.TempDir(), "sessions")
	called := false
	ctrl, err := Build(context.Background(), Options{
		SessionDir: sessionDir,
		CleanupPendingReconciler: func(got string) error {
			called = true
			if filepath.Clean(got) != filepath.Clean(sessionDir) {
				t.Fatalf("reconciler dir = %q, want %q", got, sessionDir)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	if !called {
		t.Fatal("cleanup-pending reconciler was not called")
	}
}

func TestBuildRunsCleanupPendingDespiteSafeModeEnv(t *testing.T) {
	// v1.20+: REASONIX_SAFE_MODE no longer skips cleanup reconciliation.
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	t.Setenv("REASONIX_SAFE_MODE", "1")

	called := false
	ctrl, err := Build(context.Background(), Options{
		SessionDir: filepath.Join(t.TempDir(), "sessions"),
		CleanupPendingReconciler: func(string) error {
			called = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	if !called {
		t.Fatal("cleanup-pending reconciler must still run when REASONIX_SAFE_MODE is set")
	}
}

func TestBuildRegistersUsableHistoryAndMemoryRetrievalTools(t *testing.T) {
	isolateConfigHome(t)
	historyIndexReady := bootTestHistoryIndexReady(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-retrieval-tool-test"
model = "x"
`)

	sessionDir := filepath.Join(t.TempDir(), "sessions")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	past := agent.NewSession("")
	past.Add(provider.Message{Role: provider.RoleUser, Content: "Should the history layer use vector embeddings?"})
	past.Add(provider.Message{Role: provider.RoleAssistant, Content: "Decision: port lightweight BM25 history retrieval without a vector database."})
	if err := past.Save(filepath.Join(sessionDir, "past.jsonl")); err != nil {
		t.Fatalf("save past session: %v", err)
	}

	store := memory.StoreFor(config.MemoryUserDir(), dir)
	if _, err := store.Save(memory.Memory{
		Name:        "synthesis-cache-policy",
		Description: "Stable conclusions should be reused from memory",
		Type:        memory.TypeFeedback,
		Body:        "Use a synthesis cache document when expensive retrieval produced a stable conclusion.",
	}); err != nil {
		t.Fatalf("save memory: %v", err)
	}

	registerBootRetrievalToolTestProvider()
	// Optional retrieval tools are reached through the stable use_capability
	// proxy without appearing on the provider-visible surface.
	prov := testutil.NewMock("boot-retrieval-tool-test",
		testutil.Turn{ToolCalls: []provider.ToolCall{
			{ID: "history-1", Name: "use_capability", Arguments: `{"action":"call","capability_id":"tool:history","arguments":{"operation":"search","query":"BM25 vector database","scope":"project","limit":5}}`},
			{ID: "memory-1", Name: "use_capability", Arguments: `{"action":"call","capability_id":"tool:memory","arguments":{"operation":"search","query":"synthesis cache stable conclusion","limit":5}}`},
		}},
		testutil.Turn{Text: "done"},
	)
	setBootRetrievalToolTestProvider(t, prov)

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard, SessionDir: sessionDir})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	waitForBootTestHistoryIndex(t, historyIndexReady)

	sys := systemMessage(ctrl.History())
	for _, forbidden := range []string{
		"Decision: port lightweight BM25 history retrieval without a vector database.",
		"Use a synthesis cache document when expensive retrieval produced a stable conclusion.",
	} {
		if strings.Contains(sys, forbidden) {
			t.Fatalf("retrieval content should stay behind on-demand tools, not enter the cache-stable system prompt:\n%s", sys)
		}
	}

	// Full registry still has history/memory for use_capability dispatch.
	registered := map[string]bool{}
	for _, e := range ctrl.AllToolContractEntries() {
		registered[e.Name] = true
	}
	for _, want := range []string{"history", "memory", "remember", "forget", "use_capability"} {
		if !registered[want] {
			t.Fatalf("capability registry missing %q", want)
		}
	}

	if err := ctrl.Run(context.Background(), "recover past context"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	reqs := prov.Requests()
	if len(reqs) == 0 {
		t.Fatal("provider received no requests")
	}
	// Provider-visible surface stays lean: use_capability only.
	if !requestHasTool(reqs[0], "use_capability") {
		t.Fatalf("first request missing use_capability; tools=%v", toolSchemaNames(reqs[0].Tools))
	}
	for _, hidden := range []string{"history", "memory", "remember", "forget"} {
		if requestHasTool(reqs[0], hidden) {
			t.Fatalf("first request must not expose %q top-level; tools=%v", hidden, toolSchemaNames(reqs[0].Tools))
		}
	}

	toolResults := map[string]string{}
	for _, msg := range ctrl.History() {
		if msg.Role == provider.RoleTool {
			toolResults[msg.Name] += "\n" + msg.Content
		}
	}
	// use_capability returns the underlying tool output in its own result text.
	combined := toolResults["use_capability"] + toolResults["history"] + toolResults["memory"]
	if !strings.Contains(combined, "port lightweight BM25 history retrieval") {
		t.Fatalf("history tool result did not include saved session decision:\n%s", combined)
	}
	if !strings.Contains(combined, "synthesis-cache-policy") ||
		!strings.Contains(combined, "stable conclusion") {
		t.Fatalf("memory tool result did not include saved memory:\n%s", combined)
	}
}

func TestBuildHeadlessRunRunsTaskSubagentWithoutSessionPath(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerHeadlessTaskTestProvider()
	prov := &headlessTaskTestProvider{}
	setHeadlessTaskTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-headless-test"
model = "x"
`)

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	// Deliberately NOT calling SetSessionPath — this is the headless run path.
	if err := ctrl.Run(context.Background(), "use a task subagent"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := ctrl.SessionPath(); got != "" {
		t.Fatalf("headless run should keep an empty session path, got %q", got)
	}

	var toolContent strings.Builder
	for _, msg := range ctrl.History() {
		if msg.Role == provider.RoleTool {
			toolContent.WriteString("\n" + msg.Content)
		}
	}
	if strings.Contains(toolContent.String(), "parent session is required") {
		t.Fatalf("task subagent failed in headless run mode: %s", toolContent.String())
	}
	if !strings.Contains(toolContent.String(), "subagent answer") {
		t.Fatalf("task tool result = %q, want sub-agent answer", toolContent.String())
	}
	if strings.Contains(toolContent.String(), "Subagent reference") {
		t.Fatalf("ephemeral headless run should not persist a transcript reference: %s", toolContent.String())
	}
}

// TestBuildHeadlessApprovalModePropagatesToTaskSubagentGate pins boot.Build's
// actual wiring for the fix: a `task` sub-agent spawned from a headless run
// must honor the same --permission-mode contract as the parent executor
// instead of the mode-unaware default gate that boot used to build
// unconditionally. Ask and Auto must fail closed on write_file's
// explicit ask rule even inside the sub-agent; only yolo may bypass it.
func TestBuildHeadlessApprovalModePropagatesToTaskSubagentGate(t *testing.T) {
	runTaskWriteOnce := func(t *testing.T, mode string) bool {
		t.Helper()
		isolateConfigHome(t)
		dir := robustTempDir(t)
		t.Chdir(dir)

		registerHeadlessTaskWriteTestProvider()
		prov := &headlessTaskWriteTestProvider{}
		setHeadlessTaskWriteTestProvider(t, prov)
		writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[permissions]
mode = "ask"
ask = ["write_file"]

[[providers]]
name = "test-model"
kind = "boot-headless-write-test"
model = "x"
`)

		ctrl, err := Build(context.Background(), Options{Sink: event.Discard, HeadlessApprovalMode: mode})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		defer ctrl.Close()

		if err := ctrl.Run(context.Background(), "use a task subagent to write a file without tests"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		_, statErr := os.Stat(filepath.Join(dir, "sub.txt"))
		return statErr == nil
	}

	if written := runTaskWriteOnce(t, "ask"); written {
		t.Fatalf("ask: task sub-agent wrote sub.txt despite having no approval UI")
	}
	if written := runTaskWriteOnce(t, "auto"); written {
		t.Fatalf("auto: task sub-agent wrote sub.txt despite the explicit ask rule on write_file")
	}
	if written := runTaskWriteOnce(t, "yolo"); !written {
		t.Fatal("yolo: task sub-agent did not write sub.txt, want the ask rule bypassed")
	}
}

// TestBuildIgnoresRetiredAutoRecoveryKillSwitch freezes the contract that the
// short-lived global and project keys no longer disable built-in Auto Guard.
func TestBuildIgnoresRetiredAutoRecoveryKillSwitch(t *testing.T) {
	isolateConfigHome(t)
	userCfg := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userCfg), 0o755); err != nil {
		t.Fatalf("mkdir user config: %v", err)
	}
	if err := os.WriteFile(userCfg, []byte(`
default_model = "test-model"

[agent]
auto_recovery_checkpoint = "on"
system_prompt = "GLOBAL"

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`), 0o644); err != nil {
		t.Fatalf("write user config: %v", err)
	}

	dir := robustTempDir(t)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
auto_recovery_checkpoint = "off"
system_prompt = "PROJECT"

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)

	ctrl, err := Build(context.Background(), Options{WorkspaceRoot: dir, Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	// Retired keys do not block construction or fresh-session rotation.
	fresh := filepath.Join(dir, "fresh-session.jsonl")
	ctrl.SetFreshSessionPath(fresh)
	if got := ctrl.SessionPath(); got != fresh {
		t.Fatalf("fresh session path = %q, want %q", got, fresh)
	}
}

func TestRecoveryHeadlessModeUsesExplicitFrontendCapability(t *testing.T) {
	if recoveryHeadlessMode(Options{}) {
		t.Fatal("interactive frontend without HeadlessApprovalMode must remain answerable")
	}
	if recoveryHeadlessMode(Options{ApprovalTimeout: time.Minute}) {
		t.Fatal("a bounded bot approval timeout must not make recovery headless")
	}
	if !recoveryHeadlessMode(Options{HeadlessApprovalMode: control.ToolApprovalAuto}) {
		t.Fatal("reasonix run Auto mode must fail closed instead of waiting for a card")
	}
	if !recoveryHeadlessMode(Options{HeadlessApprovalMode: control.ToolApprovalAsk}) {
		t.Fatal("all explicit headless permission modes must use the non-waiting recovery path")
	}
}

// TestBuildInteractiveApprovalModeSwitchPropagatesToTaskSubagentGate pins the
// interactive counterpart of TestBuildHeadlessApprovalModePropagatesToTaskSubagentGate:
// boot.Build with no HeadlessApprovalMode — the interactive REPL's boot path,
// which always starts a session at the default Ask posture and switches modes
// later at runtime via Shift+Tab (Controller.SetToolApprovalMode) — followed
// by a runtime switch to auto must also reach the task sub-agent's gate.
// Before this fix, the sub-agent gate was captured once at boot with the
// mode-unaware default and had no rebuild hook, so a
// later SetToolApprovalMode(auto) call updated only the parent executor.
func TestBuildInteractiveApprovalModeSwitchPropagatesToTaskSubagentGate(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerHeadlessTaskWriteTestProvider()
	prov := &headlessTaskWriteTestProvider{}
	setHeadlessTaskWriteTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[permissions]
mode = "ask"
ask = ["write_file"]

[[providers]]
name = "test-model"
kind = "boot-headless-write-test"
model = "x"
`)

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	ctrl.SetToolApprovalMode("auto")

	if err := ctrl.Run(context.Background(), "use a task subagent to write a file"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "sub.txt")); statErr == nil {
		t.Fatal("auto (interactive mode switch): task sub-agent wrote sub.txt despite the explicit ask rule on write_file")
	}
}
