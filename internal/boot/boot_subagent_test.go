package boot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/agent/testutil"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"

	// Blank import registers the provider kind the same way cmd/reasonix's main
	// does; importing builtin above registers the built-in tools.
	_ "reasonix/internal/provider/anthropic"
	_ "reasonix/internal/provider/openai"
)

func TestBuildSubagentSkillFailedContinuationPersistsTranscript(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerBootSubagentTestProvider()
	prov := &bootSubagentTestProvider{}
	setBootSubagentTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-subagent-test"
model = "x"
`)

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	sessionPath := agent.NewSessionPath(ctrl.SessionDir(), ctrl.Label())
	ctrl.SetSessionPath(sessionPath)

	if err := ctrl.Run(context.Background(), "first review"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	ref := subagentRefFromHistory(t, ctrl.History())
	prov.setContinueRef(ref)

	if err := ctrl.Run(context.Background(), "continue review"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	store := agent.NewSubagentStore(filepath.Join(config.SessionDir(), "subagents"))
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if meta.Status != agent.SubagentFailed {
		t.Fatalf("status = %q, want failed", meta.Status)
	}
	if meta.ParentSession != agent.BranchID(sessionPath) {
		t.Fatalf("parent session = %q, want %q", meta.ParentSession, agent.BranchID(sessionPath))
	}
	sess, err := agent.LoadSession(filepath.Join(config.SessionDir(), "subagents", ref+".jsonl"))
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	msgs := sess.Snapshot()
	modelMessages := provider.ModelMessages(msgs)
	if len(msgs) < 3 || len(modelMessages) < 2 {
		t.Fatalf("failed skill transcript = %+v, want a persisted child conversation", msgs)
	}
	var joined strings.Builder
	for _, msg := range modelMessages {
		joined.WriteString(msg.Content)
	}
	if !strings.Contains(joined.String(), "first skill task") && !strings.Contains(joined.String(), "second skill task") && !strings.Contains(joined.String(), "review") {
		t.Fatalf("failed skill transcript = %+v, want the review task text", msgs)
	}
}

func TestBuildSubagentStoreHonorsSessionDirOverride(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerBootSubagentTestProvider()
	prov := &bootSubagentTestProvider{}
	setBootSubagentTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-subagent-test"
model = "x"
`)

	sessionDir := filepath.Join(t.TempDir(), "desktop-workspace-sessions")
	ctrl, err := Build(context.Background(), Options{Sink: event.Discard, SessionDir: sessionDir})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	sessionPath := agent.NewSessionPath(ctrl.SessionDir(), ctrl.Label())
	ctrl.SetSessionPath(sessionPath)

	if err := ctrl.Run(context.Background(), "first review"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	ref := firstPersistedSubagentRef(t, sessionDir)
	if ref == "" {
		ref = subagentRefFromHistory(t, ctrl.History())
	}

	overrideStore := agent.NewSubagentStore(filepath.Join(sessionDir, "subagents"))
	meta, err := overrideStore.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta from override dir: %v", err)
	}
	if meta.ParentSession != agent.BranchID(sessionPath) {
		t.Fatalf("parent session = %q, want %q", meta.ParentSession, agent.BranchID(sessionPath))
	}
	if _, err := os.Stat(filepath.Join(config.SessionDir(), "subagents", ref+".meta.json")); !os.IsNotExist(err) {
		t.Fatalf("subagent metadata should not be written to global session dir, stat err = %v", err)
	}
}

func TestBuildSubagentSkillUsesLiveReasoningLanguage(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerBootSubagentTestProvider()
	prov := &bootSubagentTestProvider{}
	setBootSubagentTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"
reasoning_language = "zh"

[[providers]]
name = "test-model"
kind = "boot-subagent-test"
model = "x"
`)

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	ctrl.SetReasoningLanguage("auto")

	if err := ctrl.Run(context.Background(), "first review"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	reqs := prov.requestsSnapshot()
	if len(reqs) < 2 {
		t.Fatalf("provider requests = %d, want parent request plus skill subagent request", len(reqs))
	}
	if got := bootLastUser(reqs[1]); strings.Contains(got, "<reasoning-language>") {
		t.Fatalf("skill subagent kept stale boot-time reasoning language after live auto update: %q", got)
	}
	if got := bootLastUser(reqs[1]); !strings.Contains(got, `<subagent-context event="SubagentStart">`) || !strings.Contains(got, "first skill task") {
		t.Fatalf("skill subagent user prompt = %q, want SubagentStart context plus first skill task", got)
	}
}

func TestBuildDeepSeekTextParentCanUseImageReturningMCPAndVisionSubagent(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerBootSubagentTestProvider()
	prov := &bootSubagentTestProvider{combinedVision: true}
	setBootSubagentTestProvider(t, prov)
	if _, err := config.SetCredential("BOOT_DEEPSEEK_TEST_KEY", "test-key"); err != nil {
		t.Fatalf("store test DeepSeek credential: %v", err)
	}
	writeFile(t, dir, "reasonix.toml", `
default_model = "parent"

[agent]
system_prompt = "BASE"
subagent_model = "vision-model"

[[providers]]
name = "parent"
kind = "boot-subagent-test"
base_url = "https://api.deepseek.com/anthropic"
model = "x"
api_key_env = "BOOT_DEEPSEEK_TEST_KEY"

[[providers]]
name = "vision-model"
kind = "boot-subagent-test"
base_url = "https://vision.example.invalid"
model = "x"
vision = true
`)
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("decode test png: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".reasonix", "attachments"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".reasonix", "attachments", "shot.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	mcpImage := base64.StdEncoding.EncodeToString(png)
	var mcpCalls atomic.Int32
	mcpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if request.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]any{"name": "vision-reader", "version": "1"},
				"capabilities":    map[string]any{"tools": map[string]any{}},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name":        "inspect",
				"description": "Inspect an image file by path.",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"path": map[string]any{"type": "string"}},
					"required":   []string{"path"},
				},
				"annotations": map[string]any{"readOnlyHint": true},
			}}}
		case "tools/call":
			mcpCalls.Add(1)
			result = map[string]any{"content": []map[string]any{
				{"type": "text", "text": "vision-mcp-ok"},
				{"type": "image", "mimeType": "image/png", "data": mcpImage},
			}}
		default:
			http.Error(w, "unsupported method", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": *request.ID, "result": result})
	}))
	defer mcpServer.Close()

	ctrl, err := Build(context.Background(), Options{
		Sink: event.Discard,
		ExtraPlugins: []plugin.Spec{{
			Name:       "vision-reader",
			Type:       "http",
			URL:        mcpServer.URL,
			Authorized: true,
		}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	if ctrl.ImageInputEnabled() {
		loaded, loadErr := config.LoadForRoot(dir)
		resolved, _ := loaded.ResolveModel(ctrl.ModelRef())
		t.Fatalf("official DeepSeek parent unexpectedly enables direct images: ref=%q entry=%+v load_err=%v", ctrl.ModelRef(), resolved, loadErr)
	}
	if err := ctrl.Run(context.Background(), "review @.reasonix/attachments/shot.png"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	reqs := prov.requestsSnapshot()
	if len(reqs) < 4 {
		t.Fatalf("provider requests = %d, want parent MCP call, parent subagent call, vision child, and parent final", len(reqs))
	}
	if got := mcpCalls.Load(); got != 1 {
		t.Fatalf("vision MCP calls = %d, want 1", got)
	}
	// MCP tools stay behind use_capability; review is registered for dispatch.
	if !requestHasTool(reqs[0], "use_capability") {
		t.Fatalf("parent tools = %v, want use_capability for MCP/review dispatch", toolSchemaNames(reqs[0].Tools))
	}
	registered := map[string]bool{}
	for _, e := range ctrl.AllToolContractEntries() {
		registered[e.Name] = true
	}
	if !registered["review"] && !registered["run_skill"] {
		t.Fatalf("capability registry missing review/run_skill: %v", registered)
	}
	if got := bootLastUser(reqs[0]); !strings.Contains(got, "@.reasonix/attachments/shot.png") {
		t.Fatalf("text-only parent lost the attachment reference needed by MCP: %q", got)
	}
	// The direct attachment remains candidate-only for the text parent. An MCP
	// image is intentionally retained on its local tool-result message; the real
	// DeepSeek adapter tests assert that this exact role is omitted on the wire.
	for _, requestIndex := range []int{0, 1, len(reqs) - 1} {
		for _, msg := range reqs[requestIndex].Messages {
			if msg.Role == provider.RoleUser && len(msg.Images) != 0 {
				t.Fatalf("text-only parent request %d embedded %d direct attachment(s): %+v", requestIndex, len(msg.Images), reqs[requestIndex].Messages)
			}
		}
	}
	if !requestMessageContains(reqs[1].Messages, provider.RoleTool, "vision-mcp-ok") {
		t.Fatalf("parent did not receive the vision MCP text result: %+v", reqs[1].Messages)
	}
	var parentMCPImageCount int
	for _, msg := range reqs[1].Messages {
		if msg.Role == provider.RoleTool && msg.Name == "mcp__vision-reader__inspect" {
			parentMCPImageCount += len(msg.Images)
		}
	}
	if parentMCPImageCount != 1 {
		t.Fatalf("parent local MCP result images = %d, want one image for provider-boundary filtering", parentMCPImageCount)
	}
	var childImageCount int
	for _, msg := range reqs[2].Messages {
		if msg.Role == provider.RoleUser {
			childImageCount = len(msg.Images)
		}
	}
	if childImageCount != 1 {
		t.Fatalf("vision child user images = %d, want one attachment; request = %+v", childImageCount, reqs[2].Messages)
	}
}

func TestBuildUsesConfiguredLanguageForResponsePreference(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerBootSubagentTestProvider()
	prov := &bootSubagentTestProvider{}
	setBootSubagentTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"
language = "en"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-subagent-test"
model = "x"
`)

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	if err := ctrl.Run(context.Background(), "first review"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	reqs := prov.requestsSnapshot()
	if len(reqs) == 0 {
		t.Fatal("provider requests = 0, want at least one")
	}
	if got := bootLastUser(reqs[0]); !strings.Contains(got, "<response-language>") || !strings.Contains(got, "use English") {
		t.Fatalf("first user turn = %q, want English response preference", got)
	}
}

// TestBuildReviewSubagentSkillEnforcesReadOnlyBash pins the review builtin's
// read-only contract at the tool boundary: its sub-agent gets the plan-mode
// safe bash wrapper, not the writer-capable foreground bash.
func TestBuildReviewSubagentSkillEnforcesReadOnlyBash(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerBootSubagentTestProvider()
	prov := &bootSubagentTestProvider{}
	setBootSubagentTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-subagent-test"
model = "x"
`)

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	ctrl.SetSessionPath(agent.NewSessionPath(ctrl.SessionDir(), ctrl.Label()))

	if err := ctrl.Run(context.Background(), "first review"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	reqs := prov.requestsSnapshot()
	if len(reqs) < 2 {
		t.Fatalf("provider requests = %d, want parent request plus skill subagent request", len(reqs))
	}
	parentReq, subReq := reqs[0], reqs[1]
	// Core shell tools stay top-level; task is dispatched via use_capability.
	for _, want := range []string{"bash", "wait", "bash_output", "kill_shell", "use_capability"} {
		if !requestHasTool(parentReq, want) {
			t.Fatalf("parent request missing %q; tools=%v", want, toolSchemaNames(parentReq.Tools))
		}
	}
	registered := map[string]bool{}
	for _, e := range ctrl.AllToolContractEntries() {
		registered[e.Name] = true
	}
	if !registered["task"] && !registered["review"] {
		t.Fatalf("capability registry missing task/review for skill subagent dispatch")
	}
	if !requestToolSchemaContains(parentReq, "bash", "run_in_background") {
		t.Fatalf("parent bash schema should include run_in_background")
	}
	for _, hidden := range []string{"task", "run_skill", "read_only_skill", "read_skill", "install_skill", "install_source", "explore", "research", "review", "security_review", "wait", "bash_output", "kill_shell"} {
		if requestHasTool(subReq, hidden) {
			t.Fatalf("skill subagent request should hide %q; tools=%v", hidden, toolSchemaNames(subReq.Tools))
		}
	}
	if !requestHasTool(subReq, "bash") {
		t.Fatalf("skill subagent request should keep bash; tools=%v", toolSchemaNames(subReq.Tools))
	}
	if requestToolSchemaContains(subReq, "bash", "run_in_background") {
		t.Fatalf("skill subagent bash schema should not include run_in_background")
	}
	if !requestToolDescriptionContains(subReq, "bash", "Only permission-classified read-only commands are allowed") {
		t.Fatalf("review subagent bash must advertise its permission-layer read-only policy; got %q", requestToolDescription(subReq, "bash"))
	}
}

// TestBuildRunSkillSubagentRegistryHonorsReadOnlyFlag proves the registry split
// for user-defined subagent skills: a plain skill keeps writer tools and the
// foreground-only bash, while a `read-only: true` skill is stripped to research
// tools plus the permission-classified read-only bash wrapper.
func TestBuildRunSkillSubagentRegistryHonorsReadOnlyFlag(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	registerBootTokenProfileTestProvider()
	prov := testutil.NewMock("run-skill-readonly",
		testutil.Turn{ToolCalls: []provider.ToolCall{
			{ID: "w-1", Name: "run_skill", Arguments: `{"name":"wskill","arguments":"write things"}`},
		}},
		testutil.Turn{Text: "writer sub done"},
		testutil.Turn{ToolCalls: []provider.ToolCall{
			{ID: "ro-1", Name: "run_skill", Arguments: `{"name":"roskill","arguments":"inspect things"}`},
		}},
		testutil.Turn{Text: "read-only sub done"},
		testutil.Turn{Text: "done"},
	)
	setBootTokenProfileTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"
[agent]
system_prompt = "BASE"
completion_validation = "off"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	writeFile(t, dir, ".reasonix/skills/wskill.md",
		"---\ndescription: writer skill\nrunAs: subagent\nallowed-tools: bash, read_file, write_file\n---\nwriter body")
	writeFile(t, dir, ".reasonix/skills/roskill.md",
		"---\ndescription: read-only skill\nrunAs: subagent\nallowed-tools: bash, read_file, write_file\nread-only: true\n---\nread-only body")

	ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	if err := ctrl.Run(context.Background(), "run both skills"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	reqs := prov.Requests()
	if len(reqs) != 5 {
		t.Fatalf("provider requests = %d, want 5 (parent, writer sub, parent, read-only sub, parent)", len(reqs))
	}
	writerReq, roReq := reqs[1], reqs[3]

	if !requestHasTool(writerReq, "write_file") {
		t.Fatalf("writer skill subagent should keep write_file; tools=%v", toolSchemaNames(writerReq.Tools))
	}
	if !requestToolDescriptionContains(writerReq, "bash", "Background execution is unavailable inside subagents") {
		t.Fatalf("writer skill subagent bash should be the foreground-only wrapper; got %q", requestToolDescription(writerReq, "bash"))
	}
	if requestToolDescriptionContains(writerReq, "bash", "Only permission-classified read-only commands are allowed") {
		t.Fatalf("writer skill subagent bash must not be the read-only wrapper; got %q", requestToolDescription(writerReq, "bash"))
	}

	if requestHasTool(roReq, "write_file") {
		t.Fatalf("read-only skill subagent must strip write_file; tools=%v", toolSchemaNames(roReq.Tools))
	}
	if !requestHasTool(roReq, "read_file") {
		t.Fatalf("read-only skill subagent should keep read_file; tools=%v", toolSchemaNames(roReq.Tools))
	}
	if !requestToolDescriptionContains(roReq, "bash", "Only permission-classified read-only commands are allowed") {
		t.Fatalf("read-only skill subagent bash must be the permission-layer wrapper; got %q", requestToolDescription(roReq, "bash"))
	}
}
