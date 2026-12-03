package agent

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/store"
	"reasonix/internal/tool"
)

func cacheHeaderFromContext(ctx context.Context) string {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://opencode.ai/zen/go/v1/responses", nil)
	provider.ApplyOpenCodeGoHeaders(req, "https://opencode.ai/zen/go/v1", provider.NewClientIdentityHeaders())
	return req.Header.Get("x-opencode-session")
}

type cacheSessionCapturingProvider struct {
	name          string
	seenSessions  []string
	seenToolNames [][]string
	responses     []string
}

func (p *cacheSessionCapturingProvider) Name() string { return p.name }

func (p *cacheSessionCapturingProvider) Stream(ctx context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.seenSessions = append(p.seenSessions, cacheHeaderFromContext(ctx))
	names := make([]string, 0, len(req.Tools))
	for _, td := range req.Tools {
		names = append(names, td.Name)
	}
	p.seenToolNames = append(p.seenToolNames, names)

	idx := len(p.seenSessions) - 1
	answer := "ok"
	if idx < len(p.responses) {
		answer = p.responses[idx]
	}
	ch := make(chan provider.Chunk, 2)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: answer}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

// TestTL1950ReadOnlyTaskPersistenceAndStableCacheIdentity verifies Acceptance
// Criterion 5 and the CacheSessionIdentity requirement:
//   - read_only_task under a persisted parent session returns sa_... ref,
//     persists <ref>.jsonl and <ref>.meta.json (ReadOnly=true), exposes only
//     read-only tools, and never writes a .context.json sidecar;
//   - continuing the same subagent across rounds reuses the exact same
//     CacheSessionIdentity ("subagent:" + ref) without activating .context.json;
//   - headless read_only_task (no ParentSession) remains ephemeral.
func TestTL1950ReadOnlyTaskPersistenceAndStableCacheIdentity(t *testing.T) {
	root := t.TempDir()
	sessionDir := t.TempDir()
	subagentsDir := filepath.Join(sessionDir, "subagents")

	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	reg.Add(fakeTool{name: "write_file", readOnly: false})

	prov := &cacheSessionCapturingProvider{
		name:      "capture",
		responses: []string{"round 1 research", "round 2 follow-up", "headless answer"},
	}
	storeInst := NewSubagentStore(subagentsDir)
	task := NewTaskTool(prov, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(storeInst, root, "base-model", "high").
		WithScheduler(NewSubagentScheduler(4, 4))

	ctx := withCallContext(context.Background(), "call-ro-1", event.Discard, nil, false)
	ctx = WithParentSession(ctx, "parent-ro-sess")

	out1, err := NewReadOnlyTaskTool(task).Execute(ctx, []byte(`{"prompt":"inspect parser"}`))
	if err != nil {
		t.Fatalf("read_only_task round 1: %v", err)
	}
	ref := subagentRefFromOutput(t, out1)
	if !strings.HasPrefix(ref, "sa_") {
		t.Fatalf("ref = %q, want sa_ prefix", ref)
	}

	// Verify .jsonl and .meta.json landed on disk, ReadOnly=true, and NO .context.json exists.
	jsonlPath := filepath.Join(subagentsDir, ref+".jsonl")
	if _, err := os.Stat(jsonlPath); err != nil {
		t.Fatalf("persisted transcript missing at %s: %v", jsonlPath, err)
	}
	contextSidecar := store.SessionContext(jsonlPath)
	if _, err := os.Stat(contextSidecar); !os.IsNotExist(err) {
		t.Fatalf("subagent must never write .context.json, found %s (err=%v)", contextSidecar, err)
	}
	meta, err := storeInst.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if !meta.ReadOnly {
		t.Fatalf("persisted meta.ReadOnly = false, want true")
	}

	// Strictly read-only toolset: write_file must NOT be exposed.
	if len(prov.seenToolNames) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(prov.seenToolNames))
	}
	for _, name := range prov.seenToolNames[0] {
		if name == "write_file" {
			t.Fatalf("read_only_task exposed write tool %q: %v", name, prov.seenToolNames[0])
		}
	}

	// Continue the same ref in round 2 and verify stable CacheSessionIdentity.
	if _, err := task.Execute(ctx, []byte(`{"prompt":"follow up","continue_from":"`+ref+`"}`)); err != nil {
		t.Fatalf("continue round 2: %v", err)
	}
	wantHeader := cacheHeaderFromContext(provider.WithCacheSession(context.Background(), "subagent:"+ref))
	if len(prov.seenSessions) != 2 || prov.seenSessions[0] != wantHeader || prov.seenSessions[1] != wantHeader {
		t.Fatalf("cache headers = %v, want [%q, %q]", prov.seenSessions, wantHeader, wantHeader)
	}
	if _, err := os.Stat(contextSidecar); !os.IsNotExist(err) {
		t.Fatalf("continued subagent must never create .context.json, found %s", contextSidecar)
	}

	// Headless (no ParentSession) stays ephemeral and gets a distinct random cache ID.
	headlessCtx := withCallContext(context.Background(), "call-ro-headless", event.Discard, nil, false)
	headlessOut, err := NewReadOnlyTaskTool(task).Execute(headlessCtx, []byte(`{"prompt":"headless inspect"}`))
	if err != nil {
		t.Fatalf("headless read_only_task: %v", err)
	}
	if strings.Contains(headlessOut, "Subagent reference:") {
		t.Fatalf("headless read_only_task leaked subagent ref:\n%s", headlessOut)
	}
	if len(prov.seenSessions) != 3 || prov.seenSessions[2] == "" || prov.seenSessions[2] == wantHeader {
		t.Fatalf("headless cache header = %q, want non-empty ephemeral id distinct from %q", prov.seenSessions[2], wantHeader)
	}
}
