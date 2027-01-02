package boot

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
	"reasonix/internal/tool"

	// Blank import registers the provider kind the same way cmd/reasonix's main
	// does; importing builtin above registers the built-in tools.
	_ "reasonix/internal/provider/anthropic"
	_ "reasonix/internal/provider/openai"
)

const bootRetrievalToolTestProviderKind = "boot-retrieval-tool-test"

var (
	bootRetrievalToolTestProviderOnce    sync.Once
	bootRetrievalToolTestProviderCurrent *testutil.MockProvider
	bootRetrievalToolTestProviderMu      sync.Mutex
)

func registerBootRetrievalToolTestProvider() {
	bootRetrievalToolTestProviderOnce.Do(func() {
		provider.Register(bootRetrievalToolTestProviderKind, func(provider.Config) (provider.Provider, error) {
			bootRetrievalToolTestProviderMu.Lock()
			defer bootRetrievalToolTestProviderMu.Unlock()
			if bootRetrievalToolTestProviderCurrent == nil {
				return nil, errors.New("boot retrieval tool test provider is not installed")
			}
			return bootRetrievalToolTestProviderCurrent, nil
		})
	})
}

func setBootRetrievalToolTestProvider(t *testing.T, p *testutil.MockProvider) {
	t.Helper()
	bootRetrievalToolTestProviderMu.Lock()
	bootRetrievalToolTestProviderCurrent = p
	bootRetrievalToolTestProviderMu.Unlock()
	t.Cleanup(func() {
		bootRetrievalToolTestProviderMu.Lock()
		if bootRetrievalToolTestProviderCurrent == p {
			bootRetrievalToolTestProviderCurrent = nil
		}
		bootRetrievalToolTestProviderMu.Unlock()
	})
}

const bootTokenProfileTestProviderKind = "boot-token-profile-test"

var (
	bootTokenProfileTestProviderOnce    sync.Once
	bootTokenProfileTestProviderCurrent *testutil.MockProvider
	bootTokenProfileTestProviderMu      sync.Mutex
)

func registerBootTokenProfileTestProvider() {
	bootTokenProfileTestProviderOnce.Do(func() {
		provider.Register(bootTokenProfileTestProviderKind, func(provider.Config) (provider.Provider, error) {
			bootTokenProfileTestProviderMu.Lock()
			defer bootTokenProfileTestProviderMu.Unlock()
			if bootTokenProfileTestProviderCurrent == nil {
				return nil, errors.New("boot token profile test provider is not installed")
			}
			return bootTokenProfileTestProviderCurrent, nil
		})
	})
}

func setBootTokenProfileTestProvider(t *testing.T, p *testutil.MockProvider) {
	t.Helper()
	bootTokenProfileTestProviderMu.Lock()
	bootTokenProfileTestProviderCurrent = p
	bootTokenProfileTestProviderMu.Unlock()
	t.Cleanup(func() {
		bootTokenProfileTestProviderMu.Lock()
		if bootTokenProfileTestProviderCurrent == p {
			bootTokenProfileTestProviderCurrent = nil
		}
		bootTokenProfileTestProviderMu.Unlock()
	})
}

func requestHasTool(req provider.Request, name string) bool {
	for _, schema := range req.Tools {
		if schema.Name == name {
			return true
		}
	}
	return false
}

func requestMessageContains(messages []provider.Message, role provider.Role, needle string) bool {
	for _, message := range messages {
		if message.Role == role && strings.Contains(message.Content, needle) {
			return true
		}
	}
	return false
}

func requestToolSchemaContains(req provider.Request, name, want string) bool {
	for _, schema := range req.Tools {
		if schema.Name == name {
			return strings.Contains(string(schema.Parameters), want)
		}
	}
	return false
}

func requestHasToolPrefix(req provider.Request, prefix string) bool {
	for _, schema := range req.Tools {
		if strings.HasPrefix(schema.Name, prefix) {
			return true
		}
	}
	return false
}

func toolSchemaNames(tools []provider.ToolSchema) []string {
	names := make([]string, 0, len(tools))
	for _, schema := range tools {
		names = append(names, schema.Name)
	}
	return names
}

func firstTokenProfileRequest(t *testing.T, tokenMode string) provider.Request {
	t.Helper()
	registerBootTokenProfileTestProvider()
	prov := testutil.NewMock("token-profile", testutil.Turn{Text: "done"})
	setBootTokenProfileTestProvider(t, prov)

	opts := Options{Sink: event.Discard}
	if tokenMode != "" {
		opts.TokenMode = tokenMode
	}
	ctrl, err := Build(context.Background(), opts)
	if err != nil {
		t.Fatalf("Build(%q): %v", tokenMode, err)
	}
	defer ctrl.Close()
	if err := ctrl.Run(context.Background(), "capture request prefix"); err != nil {
		t.Fatalf("Run(%q): %v", tokenMode, err)
	}
	reqs := mainConversationRequests(prov.Requests())
	if len(reqs) != 1 {
		t.Fatalf("requests(%q) = %d, want 1", tokenMode, len(reqs))
	}
	return reqs[0]
}

func captureTokenProfileSurface(t *testing.T, tokenMode string) (provider.Request, []tool.ContractEntry) {
	t.Helper()
	registerBootTokenProfileTestProvider()
	prov := testutil.NewMock("token-profile", testutil.Turn{Text: "done"})
	setBootTokenProfileTestProvider(t, prov)

	opts := Options{Sink: event.Discard}
	if tokenMode != "" {
		opts.TokenMode = tokenMode
	}
	ctrl, err := Build(context.Background(), opts)
	if err != nil {
		t.Fatalf("Build(%q): %v", tokenMode, err)
	}
	defer ctrl.Close()
	if err := ctrl.Run(context.Background(), "capture contract"); err != nil {
		t.Fatalf("Run(%q): %v", tokenMode, err)
	}
	reqs := mainConversationRequests(prov.Requests())
	if len(reqs) != 1 {
		t.Fatalf("requests(%q) = %d, want 1", tokenMode, len(reqs))
	}
	return reqs[0], ctrl.ToolContractEntries()
}

func requestToolDescription(req provider.Request, name string) string {
	for _, schema := range req.Tools {
		if schema.Name == name {
			return schema.Description
		}
	}
	return ""
}

func requestToolDescriptionContains(req provider.Request, name, want string) bool {
	return strings.Contains(requestToolDescription(req, name), want)
}

const bootSubagentTestProviderKind = "boot-subagent-test"

var (
	bootSubagentTestProviderOnce    sync.Once
	bootSubagentTestProviderCurrent *bootSubagentTestProvider
	bootSubagentTestProviderMu      sync.Mutex
)

func registerBootSubagentTestProvider() {
	bootSubagentTestProviderOnce.Do(func() {
		provider.Register(bootSubagentTestProviderKind, func(provider.Config) (provider.Provider, error) {
			bootSubagentTestProviderMu.Lock()
			defer bootSubagentTestProviderMu.Unlock()
			if bootSubagentTestProviderCurrent == nil {
				return nil, errors.New("boot subagent test provider is not installed")
			}
			return bootSubagentTestProviderCurrent, nil
		})
	})
}

func setBootSubagentTestProvider(t *testing.T, p *bootSubagentTestProvider) {
	t.Helper()
	bootSubagentTestProviderMu.Lock()
	bootSubagentTestProviderCurrent = p
	bootSubagentTestProviderMu.Unlock()
	t.Cleanup(func() {
		bootSubagentTestProviderMu.Lock()
		if bootSubagentTestProviderCurrent == p {
			bootSubagentTestProviderCurrent = nil
		}
		bootSubagentTestProviderMu.Unlock()
	})
}

type bootSubagentTestProvider struct {
	mu             sync.Mutex
	calls          int
	continueRef    string
	requests       []provider.Request
	combinedVision bool
}

func (p *bootSubagentTestProvider) Name() string { return "boot-subagent-test" }

func (p *bootSubagentTestProvider) setContinueRef(ref string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.continueRef = ref
}

func (p *bootSubagentTestProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	call := p.calls
	p.calls++
	ref := p.continueRef
	p.requests = append(p.requests, req)
	combinedVision := p.combinedVision
	p.mu.Unlock()

	var chunks []provider.Chunk
	if combinedVision {
		switch call {
		case 0:
			chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{
				ID: "vision-mcp-1", Name: "mcp__vision-reader__inspect",
				Arguments: `{"path":".reasonix/attachments/shot.png"}`,
			}}}
		case 1:
			chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{
				ID: "vision-review-1", Name: "review", Arguments: `{"task":"inspect the attached image"}`,
			}}}
		case 2:
			chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{
				ID: "vision-report-1", Name: "review_report",
				Arguments: `{"kind":"review","verdict":"pass","reviewed_paths":[],"findings":[]}`,
			}}}
		case 3:
			chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "vision child answer"}, {Type: provider.ChunkDone}}
		case 4:
			chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "parent done"}, {Type: provider.ChunkDone}}
		default:
			chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}}
		}
		ch := make(chan provider.Chunk, len(chunks))
		for _, chunk := range chunks {
			ch <- chunk
		}
		close(ch)
		return ch, nil
	}
	switch call {
	case 0:
		chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "review-1", Name: "review", Arguments: `{"task":"first skill task"}`}}}
	case 1:
		chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{
			ID: "review-report-1", Name: "review_report",
			Arguments: `{"kind":"review","verdict":"pass","reviewed_paths":[],"findings":[]}`,
		}}}
	case 2:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "first skill answer"}, {Type: provider.ChunkDone}}
	case 3:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "parent first done"}, {Type: provider.ChunkDone}}
	case 4:
		args, _ := json.Marshal(map[string]string{"task": "second skill task", "continue_from": ref})
		chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "review-2", Name: "review", Arguments: string(args)}}}
	case 5:
		chunks = []provider.Chunk{{Type: provider.ChunkError, Err: errors.New("subagent skill failed")}}
	case 6:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "parent second done"}, {Type: provider.ChunkDone}}
	default:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}}
	}
	ch := make(chan provider.Chunk, len(chunks))
	for _, chunk := range chunks {
		ch <- chunk
	}
	close(ch)
	return ch, nil
}

func (p *bootSubagentTestProvider) requestsSnapshot() []provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]provider.Request, len(p.requests))
	copy(out, p.requests)
	return out
}

const headlessTaskTestProviderKind = "boot-headless-test"

var (
	headlessTaskTestProviderOnce    sync.Once
	headlessTaskTestProviderCurrent *headlessTaskTestProvider
	headlessTaskTestProviderMu      sync.Mutex
)

func registerHeadlessTaskTestProvider() {
	headlessTaskTestProviderOnce.Do(func() {
		provider.Register(headlessTaskTestProviderKind, func(provider.Config) (provider.Provider, error) {
			headlessTaskTestProviderMu.Lock()
			defer headlessTaskTestProviderMu.Unlock()
			if headlessTaskTestProviderCurrent == nil {
				return nil, errors.New("headless task test provider is not installed")
			}
			return headlessTaskTestProviderCurrent, nil
		})
	})
}

func setHeadlessTaskTestProvider(t *testing.T, p *headlessTaskTestProvider) {
	t.Helper()
	headlessTaskTestProviderMu.Lock()
	headlessTaskTestProviderCurrent = p
	headlessTaskTestProviderMu.Unlock()
	t.Cleanup(func() {
		headlessTaskTestProviderMu.Lock()
		if headlessTaskTestProviderCurrent == p {
			headlessTaskTestProviderCurrent = nil
		}
		headlessTaskTestProviderMu.Unlock()
	})
}

type headlessTaskTestProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *headlessTaskTestProvider) Name() string { return "boot-headless-test" }

func (p *headlessTaskTestProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	call := p.calls
	p.calls++
	p.mu.Unlock()

	var chunks []provider.Chunk
	switch call {
	case 0:
		chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "task-1", Name: "task", Arguments: `{"prompt":"find callers"}`}}}
	case 1:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "subagent answer"}, {Type: provider.ChunkDone}}
	default:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "parent done"}, {Type: provider.ChunkDone}}
	}
	ch := make(chan provider.Chunk, len(chunks))
	for _, chunk := range chunks {
		ch <- chunk
	}
	close(ch)
	return ch, nil
}

const headlessTaskWriteTestProviderKind = "boot-headless-write-test"

var (
	headlessTaskWriteTestProviderOnce    sync.Once
	headlessTaskWriteTestProviderCurrent *headlessTaskWriteTestProvider
	headlessTaskWriteTestProviderMu      sync.Mutex
)

func registerHeadlessTaskWriteTestProvider() {
	headlessTaskWriteTestProviderOnce.Do(func() {
		provider.Register(headlessTaskWriteTestProviderKind, func(provider.Config) (provider.Provider, error) {
			headlessTaskWriteTestProviderMu.Lock()
			defer headlessTaskWriteTestProviderMu.Unlock()
			if headlessTaskWriteTestProviderCurrent == nil {
				return nil, errors.New("headless task write test provider is not installed")
			}
			return headlessTaskWriteTestProviderCurrent, nil
		})
	})
}

func setHeadlessTaskWriteTestProvider(t *testing.T, p *headlessTaskWriteTestProvider) {
	t.Helper()
	headlessTaskWriteTestProviderMu.Lock()
	headlessTaskWriteTestProviderCurrent = p
	headlessTaskWriteTestProviderMu.Unlock()
	t.Cleanup(func() {
		headlessTaskWriteTestProviderMu.Lock()
		if headlessTaskWriteTestProviderCurrent == p {
			headlessTaskWriteTestProviderCurrent = nil
		}
		headlessTaskWriteTestProviderMu.Unlock()
	})
}

// headlessTaskWriteTestProvider scripts a parent turn that spawns a `task`
// sub-agent, which itself calls write_file before answering — reproducing the
// exact call shape TaskTool.runSubSession drives so the boot-level gate wiring
// is exercised end to end, not just the gate object in isolation.
type headlessTaskWriteTestProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *headlessTaskWriteTestProvider) Name() string { return "boot-headless-write-test" }

func (p *headlessTaskWriteTestProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	call := p.calls
	p.calls++
	p.mu.Unlock()

	var chunks []provider.Chunk
	switch call {
	case 0:
		chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "task-1", Name: "task", Arguments: `{"prompt":"write a file"}`}}}
	case 1:
		chunks = []provider.Chunk{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "write-1", Name: "write_file", Arguments: `{"path":"sub.txt","content":"hi"}`}}}
	case 2:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "subagent answer"}, {Type: provider.ChunkDone}}
	default:
		chunks = []provider.Chunk{{Type: provider.ChunkText, Text: "parent done"}, {Type: provider.ChunkDone}}
	}
	ch := make(chan provider.Chunk, len(chunks))
	for _, chunk := range chunks {
		ch <- chunk
	}
	close(ch)
	return ch, nil
}

func contractEntryNames(entries []tool.ContractEntry) []string {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

// unifiedBootToolNames is the provider-visible surface shared by every Agent
// role setting under identical configuration (core tools + host-control tools).
func unifiedBootToolNames() []string {
	return []string{
		// tl2623：agent 一等委派入口常驻 provider 可见面（CoreProviderToolNames
		// 收编，按注册存在性过滤，ablation 关闭时缺席）——契约名单随件同步
		// （红线=DeepEqual 差集，session_hub/tl2179 先例）。
		"agent",
		"ask",
		"bash",
		"bash_output",
		"complete_step",
		"compress",
		// tl1472(16fa92580c) 双通道创建把 create_goal 收进 provider 可见面；本契约
		// 名单此前漏同步（tl1750 最小档 20261122 补齐，红线=DeepEqual 差集）。
		"create_goal",
		"edit_file",
		"kill_shell",
		"read_file",
		// tl2179：session_hub 随开关退役常驻 provider 可见面（CoreProviderToolNames
		// 收编，unconditional 注册）——契约名单随件同步（红线=DeepEqual 差集）。
		"session_hub",
		"todo_write",
		"update_goal",
		"use_capability",
		"view_image",
		"wait",
		"write_file",
	}
}

func systemMessage(msgs []provider.Message) string {
	for _, m := range msgs {
		if m.Role == provider.RoleSystem {
			return m.Content
		}
	}
	return ""
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := writeFileRaw(dir, name, body); err != nil {
		t.Fatal(err)
	}
}

func shellQuoteForTest(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func TestRememberPermissionRuleProcessHelper(t *testing.T) {
	if os.Getenv("REASONIX_PERMISSION_HELPER") != "1" {
		return
	}
	workspace := os.Getenv("REASONIX_PERMISSION_WORKSPACE")
	readyDir := os.Getenv("REASONIX_PERMISSION_READY_DIR")
	startPath := os.Getenv("REASONIX_PERMISSION_START")
	t.Setenv("REASONIX_CACHE_HOME", readyDir)
	worker, err := strconv.Atoi(os.Getenv("REASONIX_PERMISSION_WORKER"))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := strconv.Atoi(os.Getenv("REASONIX_PERMISSION_RULES"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(readyDir, fmt.Sprintf("ready-%d", worker)), []byte("ready"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(startPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for permission helper start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for n := range rules {
		rule := fmt.Sprintf("Edit(process-%d-file-%02d)", worker, n)
		result := rememberPermissionRule(workspace, rule)
		if result.Err != nil || !result.Saved {
			t.Fatalf("remember result = %+v, want saved without error", result)
		}
	}
}

func hasPermissionRule(rules []string, want string) bool {
	return slices.Contains(rules, want)
}

func hasPlanModeReadOnlyCommand(commands []string, want string) bool {
	for _, cmd := range commands {
		if strings.TrimSpace(cmd) == want {
			return true
		}
	}
	return false
}

func pathListContains(paths []string, want string) bool {
	want = pathComparisonKey(want)
	for _, path := range paths {
		if pathComparisonKey(path) == want {
			return true
		}
	}
	return false
}

func waitForMCPFailure(t *testing.T, h *plugin.Host, name string, timeout time.Duration) []plugin.Failure {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		failures := h.Failures()
		for _, f := range failures {
			if f.Name == name {
				return failures
			}
		}
		if time.Now().After(deadline) {
			return failures
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestHelperProcess is invoked as a subprocess by TestBuildEagerStartsAtBoot
// and TestBuildLazyDoesNotConnectAtBoot. It mirrors the minimal MCP stdio
// server in internal/plugin/plugin_test.go so the boot package can drive an
// end-to-end handshake without depending on the plugin package's test helper
// (Go's testing framework only re-invokes the binary of the test package
// currently running). The helper gates on GO_WANT_HELPER_PROCESS=1 so a
// normal `go test ./internal/boot/...` does not trip it.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	defer os.Exit(0)

	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}

		var req struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(line, &req); err != nil {
			continue
		}
		if req.ID == nil {
			continue // notification: no response
		}

		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]any{"name": "mock", "version": "0"},
				"capabilities":    map[string]any{},
			}
		case "tools/list":
			echo := map[string]any{
				"name":        "echo",
				"description": "Echo back the message.",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"msg": map[string]any{"type": "string"}},
					"required":   []string{"msg"},
				},
			}
			if os.Getenv("GO_WANT_HELPER_READ_ONLY") == "1" {
				echo["annotations"] = map[string]any{"readOnlyHint": true}
			}
			result = map[string]any{"tools": []map[string]any{echo}}
		case "tools/call":
			var p struct {
				Arguments struct {
					Msg string `json:"msg"`
				} `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			result = map[string]any{"content": []map[string]any{
				{"type": "text", "text": "echo: " + p.Arguments.Msg},
			}}
		}

		resp := map[string]any{"jsonrpc": "2.0", "id": *req.ID, "result": result}
		b, _ := json.Marshal(resp)
		os.Stdout.Write(append(b, '\n'))
	}
}
