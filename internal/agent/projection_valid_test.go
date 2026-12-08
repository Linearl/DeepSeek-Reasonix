package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func TestProjectionValidRejectsEditedPrefix(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task-v1"},
		{Role: provider.RoleAssistant, Content: "done"},
		{Role: provider.RoleUser, Content: "next"},
	}
	st := CompactionState{
		TranscriptVersion: 2,
		PromptCacheKey:    "ws|sess|model",
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "sys"},
				{Role: provider.RoleUser, Content: "summary"},
			},
			TranscriptVersion: 2,
			CoveredCount:      3,
			CoveredPrefixHash: coveredPrefixHash(msgs, 3),
		},
	}
	if !projectionValid(st, msgs) {
		t.Fatal("expected valid projection for matching prefix")
	}
	// Append-only growth still valid.
	grown := append(append([]provider.Message(nil), msgs...), provider.Message{Role: provider.RoleAssistant, Content: "more"})
	if !projectionValid(st, grown) {
		t.Fatal("append-only growth should keep projection valid")
	}
	// Prefix edit invalidates.
	edited := append([]provider.Message(nil), msgs...)
	edited[1].Content = "task-EDITED"
	if projectionValid(st, edited) {
		t.Fatal("edited covered prefix must invalidate projection")
	}
}

func TestProjectionSurvivesDynamicSystemRefresh(t *testing.T) {
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "system-v1"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: "done"},
		{Role: provider.RoleUser, Content: "next"},
	}
	const key = "ws|session|model"
	st := CompactionState{
		TranscriptVersion: 4,
		PromptCacheKey:    key,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "system-v1"},
				formatSummaryMessage(SummaryKindFull, "earlier task completed"),
			},
			TranscriptVersion: 4,
			CoveredCount:      3,
			CoveredPrefixHash: coveredPrefixHash(canonical, 3),
		},
	}

	if !projectionValid(st, canonical) {
		t.Fatal("matching projection should be valid")
	}

	refreshed := append([]provider.Message(nil), canonical...)
	refreshed[0].Content = "system-v2"
	if !projectionValid(st, refreshed) {
		t.Fatal("dynamic system-only refresh invalidated the projection")
	}
	visible := modelVisibleFromProjection(st.Projection, refreshed)
	if len(visible) == 0 || visible[0].Content != "system-v2" {
		t.Fatalf("visible system = %+v, want refreshed system-v2", visible)
	}
	if len(visible) < 2 || !isCompactionSummary(visible[1]) {
		t.Fatalf("projection summary was not retained: %+v", visible)
	}

	edited := append([]provider.Message(nil), refreshed...)
	edited[1].Content = "different task"
	if projectionValid(st, edited) {
		t.Fatal("covered user edit was mistaken for a system-only refresh")
	}
}

func TestLoadProjectionSidecarRestoresAfterDynamicSystemRefresh(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	original := []provider.Message{
		{Role: provider.RoleSystem, Content: "system-v1"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: "done"},
		{Role: provider.RoleUser, Content: "next"},
	}
	key := promptCacheKey("ws", BranchID(path), "m")
	if err := SaveCompactionState(path, CompactionState{
		PromptCacheKey: key,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "system-v1"},
				formatSummaryMessage(SummaryKindFull, "earlier task completed"),
			},
			CoveredCount:      3,
			CoveredPrefixHash: coveredPrefixHash(original, 3),
		},
	}); err != nil {
		t.Fatal(err)
	}

	sess := NewSession("system-v2")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "task"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "done"})
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "next"})
	a := New(nil, nil, sess, Options{
		SessionPath: path,
		WorkspaceID: "ws",
		ModelRef:    "m",
	}, event.Discard)

	if a.sess.checkpointState != "restored" {
		t.Fatalf("checkpointState = %q, want restored", a.sess.checkpointState)
	}
	visible := a.modelVisibleMessages()
	if len(visible) != 3 || visible[0].Content != "system-v2" || !isCompactionSummary(visible[1]) || visible[2].Content != "next" {
		t.Fatalf("restored visible projection = %+v", visible)
	}
}

// 任务638: validity is content-authoritative. A lineage-key change (model hot
// switch) must NOT invalidate a projection whose covered prefix still matches;
// real content drift and missing hashes still fail closed regardless of keys.
func TestProjectionValidKeyChangeKeepsContentValidProjection(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
	}
	hash := coveredPrefixHash(msgs, 2)
	st := CompactionState{
		TranscriptVersion: 1,
		PromptCacheKey:    "ws|sess|model-a",
		Projection: ContextProjection{
			Messages:          []provider.Message{{Role: provider.RoleSystem, Content: "sys"}},
			CoveredCount:      2,
			CoveredPrefixHash: hash,
			TranscriptVersion: 1,
		},
	}
	// Model hot switch: key a -> b keeps a content-valid projection (rebind,
	// not invalidate — the runtime twin of the LoadProjectionSidecar fallback).
	if !projectionValid(st, msgs) {
		t.Fatal("lineage key change must not invalidate a content-valid projection")
	}
	// Blank stored key with a known current lineage: the sidecar path rebinds
	// these on load, so validity must agree (content decides).
	st.PromptCacheKey = ""
	if !projectionValid(st, msgs) {
		t.Fatal("blank stored key must not invalidate a content-valid projection")
	}
	// Real content drift fails closed no matter which key is stored.
	edited := append([]provider.Message(nil), msgs...)
	edited[1].Content = "task-EDITED"
	st.PromptCacheKey = "ws|sess|model-a"
	if projectionValid(st, edited) {
		t.Fatal("edited covered prefix must invalidate projection")
	}
	// Missing prefix hash is always rejected.
	st.Projection.CoveredPrefixHash = ""
	if projectionValid(st, msgs) {
		t.Fatal("missing CoveredPrefixHash must invalidate projection")
	}
}

func TestCoveredPrefixHashIncludesProviderVisibleFields(t *testing.T) {
	base := []provider.Message{{
		Role:               provider.RoleAssistant,
		Content:            "answer",
		ReasoningContent:   "think",
		ReasoningID:        "rid-1",
		ReasoningStatus:    "completed",
		ReasoningSignature: "sig-1",
		Images:             []string{"data:image/png;base64,AAA"},
		ToolCalls: []provider.ToolCall{{
			ID: "c1", Name: "f", Arguments: `{}`, ThoughtSignature: "ts-1",
		}},
		ResponsesItems: []json.RawMessage{json.RawMessage(`{"type":"web_search_call"}`)},
	}}
	h1 := coveredPrefixHash(base, 1)
	if h1 == "" {
		t.Fatal("empty fingerprint")
	}
	// Each provider-visible field change must move the hash.
	cases := []struct {
		name string
		mut  func([]provider.Message)
	}{
		{"images", func(m []provider.Message) { m[0].Images = []string{"data:image/png;base64,BBB"} }},
		{"reasoning_id", func(m []provider.Message) { m[0].ReasoningID = "rid-2" }},
		{"reasoning_status", func(m []provider.Message) { m[0].ReasoningStatus = "in_progress" }},
		{"reasoning_signature", func(m []provider.Message) { m[0].ReasoningSignature = "sig-2" }},
		{"thought_signature", func(m []provider.Message) { m[0].ToolCalls[0].ThoughtSignature = "ts-2" }},
		{"responses_items", func(m []provider.Message) {
			m[0].ResponsesItems = []json.RawMessage{json.RawMessage(`{"type":"other"}`)}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := []provider.Message{base[0]}
			mutated[0].ToolCalls = append([]provider.ToolCall(nil), base[0].ToolCalls...)
			mutated[0].Images = append([]string(nil), base[0].Images...)
			mutated[0].ResponsesItems = append([]json.RawMessage(nil), base[0].ResponsesItems...)
			tc.mut(mutated)
			if coveredPrefixHash(mutated, 1) == h1 {
				t.Fatalf("%s change did not alter coveredPrefixHash", tc.name)
			}
		})
	}
}

func TestLoadProjectionSidecarRebindsMatchingContentAcrossLineage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
	}
	hash := coveredPrefixHash(msgs, 2)
	if err := SaveCompactionState(path, CompactionState{
		SchemaVersion:     compactionStateSchemaV1,
		PromptCacheKey:    "ws|s|other-model",
		TranscriptVersion: 1,
		Projection: ContextProjection{
			Messages:          []provider.Message{{Role: provider.RoleSystem, Content: "sys summary"}},
			CoveredCount:      2,
			CoveredPrefixHash: hash,
		},
	}); err != nil {
		t.Fatal(err)
	}
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "task"})
	a := New(nil, nil, sess, Options{
		SessionPath: path,
		WorkspaceID: "ws",
		ModelRef:    "this-model",
	}, event.Discard)
	// New() already called LoadProjectionSidecar; the projection body matches
	// the canonical covered prefix, so it must be rebound to the current key
	// instead of being dropped (upgrade / model-switch path).
	if len(a.sess.compactionState.Projection.Messages) == 0 {
		t.Fatal("matching projection body was dropped on lineage change")
	}
	wantKey := promptCacheKey("ws", BranchID(path), "this-model")
	if a.sess.compactionState.PromptCacheKey != wantKey {
		t.Fatalf("PromptCacheKey = %q, want %q", a.sess.compactionState.PromptCacheKey, wantKey)
	}
	if a.sess.checkpointState != "restored" {
		t.Fatalf("checkpointState = %q, want restored", a.sess.checkpointState)
	}
	// The rebind must be persisted so the next launch does not re-downgrade.
	disk, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("sidecar should remain on disk: ok=%v err=%v", ok, err)
	}
	if disk.PromptCacheKey != wantKey {
		t.Fatalf("persisted PromptCacheKey = %q, want %q", disk.PromptCacheKey, wantKey)
	}
}

func TestLoadProjectionSidecarDropsForeignCacheKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
	}
	// Content validation must fail despite a model-only key change: lineage
	// rebinding cannot resurrect a projection whose canonical prefix differs.
	// The divergence is in a user turn — a system-only swap is tolerated (the
	// cross-model rebind test below), any other prefix edit is not.
	foreign := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task-EDITED"},
	}
	if err := SaveCompactionState(path, CompactionState{
		SchemaVersion:  compactionStateSchemaV1,
		PromptCacheKey: "ws|s|other-model",
		Projection: ContextProjection{
			Messages:          msgs,
			CoveredCount:      2,
			CoveredPrefixHash: coveredPrefixHash(foreign, 2),
		},
	}); err != nil {
		t.Fatal(err)
	}
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "task"})
	a := New(nil, nil, sess, Options{
		SessionPath: path,
		WorkspaceID: "ws",
		ModelRef:    "this-model",
	}, event.Discard)
	// New() already called LoadProjectionSidecar; mismatched content must drop
	// the projection body and keep the sidecar file for the other model.
	if len(a.sess.compactionState.Projection.Messages) != 0 {
		t.Fatalf("foreign projection loaded: %+v", a.sess.compactionState.Projection)
	}
	if _, ok, err := LoadCompactionState(path); err != nil || !ok {
		t.Fatalf("sidecar should remain on disk: ok=%v err=%v", ok, err)
	}
}

func TestProjectionContentValidToleratesSystemPromptSwap(t *testing.T) {
	oldSys, newSys := "sys-for-model-a", "sys-for-model-b"
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: oldSys},
		{Role: provider.RoleUser, Content: "task-v1"},
		{Role: provider.RoleAssistant, Content: "done"},
		{Role: provider.RoleUser, Content: "next"},
	}
	st := CompactionState{
		PromptCacheKey: "ws|sess|model-a",
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: oldSys},
				{Role: provider.RoleUser, Content: "summary"},
			},
			CoveredCount:      3,
			CoveredPrefixHash: coveredPrefixHash(msgs, 3),
		},
	}
	if !projectionContentValid(st, msgs) {
		t.Fatal("expected valid projection for the exact creation-time transcript")
	}
	// Model switch: only the leading system prompt was swapped in the carried
	// transcript; the fold body is model-agnostic, so content stays valid.
	swapped := append([]provider.Message(nil), msgs...)
	swapped[0] = provider.Message{Role: provider.RoleSystem, Content: newSys}
	if !projectionContentValid(st, swapped) {
		t.Fatal("system-only swap must keep projection content valid")
	}
	// A real prefix edit behind the swapped system still fails closed.
	edited := append([]provider.Message(nil), swapped...)
	edited[1].Content = "task-EDITED"
	if projectionContentValid(st, edited) {
		t.Fatal("user-turn edit behind the system swap must invalidate")
	}
	// Failure modes that must not unlock the retry path.
	if projectionContentValid(st, nil) {
		t.Fatal("empty transcript must invalidate")
	}
	noSys := append([]provider.Message(nil), swapped...)
	noSys[0] = provider.Message{Role: provider.RoleUser, Content: newSys}
	if projectionContentValid(st, noSys) {
		t.Fatal("transcript without a leading system message must not validate against a stored system")
	}
	projNoSys := st
	projNoSys.Projection.Messages = []provider.Message{{Role: provider.RoleUser, Content: "summary"}}
	if projectionContentValid(projNoSys, swapped) {
		t.Fatal("projection without a stored system must not unlock the swap retry")
	}
}

func TestLoadProjectionSidecarRebindsAcrossModelSystemSwap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys-for-model-a"},
		{Role: provider.RoleUser, Content: "task"},
	}
	if err := SaveCompactionState(path, CompactionState{
		SchemaVersion:     compactionStateSchemaV1,
		PromptCacheKey:    "ws|s|model-a",
		TranscriptVersion: 1,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "sys-for-model-a"},
				{Role: provider.RoleUser, Content: "fold summary"},
			},
			CoveredCount:      2,
			CoveredPrefixHash: coveredPrefixHash(msgs, 2),
		},
	}); err != nil {
		t.Fatal(err)
	}
	// The rebuilt controller resumes with the fresh system prompt of the new
	// model while the sidecar still carries the model-a key and hash.
	sess := NewSession("sys-for-model-b")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "task"})
	a := New(nil, nil, sess, Options{
		SessionPath: path,
		WorkspaceID: "ws",
		ModelRef:    "model-b",
	}, event.Discard)
	if len(a.sess.compactionState.Projection.Messages) == 0 {
		t.Fatal("projection was dropped on model switch despite a system-only prefix change")
	}
	wantKey := promptCacheKey("ws", BranchID(path), "model-b")
	if a.sess.compactionState.PromptCacheKey != wantKey {
		t.Fatalf("PromptCacheKey = %q, want %q", a.sess.compactionState.PromptCacheKey, wantKey)
	}
	if a.sess.checkpointState != "restored" {
		t.Fatalf("checkpointState = %q, want restored", a.sess.checkpointState)
	}
	// The visible view must carry the live system prompt of the new model.
	visible := a.modelVisibleMessages()
	if len(visible) == 0 || visible[0].Content != "sys-for-model-b" {
		t.Fatalf("visible[0] = %+v, want the model-b system prompt", visible)
	}
	if len(visible) != 2 || visible[1].Content != "fold summary" {
		t.Fatalf("visible = %+v, want the projection body after the live system", visible)
	}
}

func TestModelVisibleFromProjectionCarriesLiveSystem(t *testing.T) {
	proj := ContextProjection{
		Messages: []provider.Message{
			{Role: provider.RoleSystem, Content: "old-sys"},
			{Role: provider.RoleUser, Content: "summary"},
		},
		CoveredCount: 2,
	}
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "new-sys"},
		{Role: provider.RoleUser, Content: "summary"},
		{Role: provider.RoleUser, Content: "tail"},
	}
	visible := modelVisibleFromProjection(proj, canonical)
	if len(visible) != 3 {
		t.Fatalf("len(visible) = %d, want 3", len(visible))
	}
	if visible[0].Content != "new-sys" {
		t.Fatalf("visible[0].Content = %q, want the live system prompt", visible[0].Content)
	}
	if visible[1].Content != "summary" || visible[2].Content != "tail" {
		t.Fatalf("visible body spliced wrong: %+v", visible)
	}
	// Identical system prompts stay untouched (no copy churn on the hot path).
	same := modelVisibleFromProjection(proj, []provider.Message{
		{Role: provider.RoleSystem, Content: "old-sys"},
		{Role: provider.RoleUser, Content: "summary"},
	})
	if len(same) != 2 || same[0].Content != "old-sys" {
		t.Fatalf("identical system case changed: %+v", same)
	}
}

func TestForceThresholdOverHardCeilingConvergesByFold(t *testing.T) {
	// 任务516 前，本夹具的 ErrCompactionRequired 其实来自 307 ceiling 死锁：
	// 折叠成功，但在 hardInputCeiling=1（200 窗口小于 256 协议预留的退化
	// 窗口）下整单被拒，截断救援又因视图仍 ≥ hard 报错。516 改为安装部分
	// 进度后，同一夹具正常收敛：折叠安装、视图回到触发线以下、不再报错。
	// 「无可折叠区域 → ErrCompactionRequired」的契约不受影响，由
	// TestSummaryNoopForceCarriesNoFoldableRegion 直接钉住（summaryNoop 分支）。
	huge := strings.Repeat("word ", 5000)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "1", Name: "read", Arguments: "{}"}}},
		{Role: provider.RoleTool, ToolCallID: "1", Name: "read", Content: huge},
	}}
	a := New(&fakeProvider{reply: "unused"}, tool.NewRegistry(), sess, Options{
		ContextWindow: 200,
		CompactRatio:  0.5,
		RecentKeep:    2,
	}, event.Discard)

	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("prepare = %v, want the fold to install as partial progress and converge", err)
	}
	if final := a.ContextUsedTokens(); final >= a.compactTrigger() {
		t.Fatalf("view stayed at %d tokens, at/above the fold trigger %d", final, a.compactTrigger())
	}
	if latestDigest(a.sess.compactionState.Projection.Messages) == "" {
		t.Fatal("converged without installing a digest")
	}
}

// Task 424: the manual force path (the one the desktop cold-cache loop drives
// through Controller.Compact) is the summaryNoop Force branch when nothing
// foldable remains — the exact branch the loop parks on. Pinned including the
// exact wire text so the wrapped message cannot drift.
func TestSummaryNoopForceCarriesNoFoldableRegion(t *testing.T) {
	a := New(&fakeProvider{reply: "unused"}, tool.NewRegistry(),
		&Session{Messages: []provider.Message{{Role: provider.RoleUser, Content: "task"}}},
		Options{ContextWindow: 200}, event.Discard)

	_, err := a.contextManager().summaryNoop(ContextPreparePolicy{Trigger: CompactionTriggerManual, Force: true}, "hash-424", 100000, a.maintenanceOccupancyEstimate())
	if err == nil {
		t.Fatal("expected an error from the force noop branch")
	}
	if !errors.Is(err, ErrCompactionRequired) || !errors.Is(err, ErrNoFoldableRegion) {
		t.Fatalf("err = %v, want ErrCompactionRequired wrapping ErrNoFoldableRegion", err)
	}
	const want = "context exceeds provider limit and compaction failed: context is above the maintenance threshold but no foldable region remains"
	if err.Error() != want {
		t.Fatalf("error text drifted:\n got %q\nwant %q", err.Error(), want)
	}
}

func TestSummarizeOnceDoesNotRetry(t *testing.T) {
	fp := &retryUsageProvider{
		failOnce: errors.New("transient"),
		reply:    "digest body",
		usage1:   &provider.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12, RequestCount: 1},
		usage2:   &provider.Usage{PromptTokens: 11, CompletionTokens: 3, TotalTokens: 14, RequestCount: 1},
	}
	a := New(fp, tool.NewRegistry(), NewSession("sys"), Options{}, event.Discard)
	_, _, err := a.summarizeOnce(context.Background(), []provider.Message{
		{Role: provider.RoleUser, Content: "fold me"},
	}, "", false)
	if err == nil {
		t.Fatal("expected first-attempt failure to surface without retry")
	}
	if fp.calls != 1 {
		t.Fatalf("provider calls = %d, want exactly 1", fp.calls)
	}
}

// retryUsageProvider fails the first Stream, then returns reply + usage2.
type retryUsageProvider struct {
	calls    int
	failOnce error
	reply    string
	usage1   *provider.Usage
	usage2   *provider.Usage
}

func (p *retryUsageProvider) Name() string { return "retry-usage" }
func (p *retryUsageProvider) Stream(_ context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	p.calls++
	ch := make(chan provider.Chunk, 4)
	if p.calls == 1 && p.failOnce != nil {
		if p.usage1 != nil {
			ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: p.usage1}
		}
		ch <- provider.Chunk{Type: provider.ChunkError, Err: p.failOnce}
		close(ch)
		return ch, nil
	}
	ch <- provider.Chunk{Type: provider.ChunkText, Text: p.reply}
	if p.usage2 != nil {
		ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: p.usage2}
	}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func TestCompactInstallsCoveredPrefixHash(t *testing.T) {
	fp := &fakeProvider{reply: "digest"}
	sess := NewSession("sys")
	for range 8 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: strings.Repeat("u", 80)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("a", 120)})
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	a := New(fp, tool.NewRegistry(), sess, Options{
		ContextWindow: 2000,
		RecentKeep:    2,
		ArchiveDir:    dir,
		SessionPath:   path,
		WorkspaceID:   "ws",
		ModelRef:      "m",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	st := a.sess.compactionState
	if st.Projection.CoveredPrefixHash == "" {
		t.Fatal("CoveredPrefixHash not set")
	}
	if st.PromptCacheKey != promptCacheKey("ws", BranchID(path), "m") {
		t.Fatalf("PromptCacheKey = %q", st.PromptCacheKey)
	}
	msgs, _ := sess.snapshotMessagesVersion()
	if !projectionValid(st, msgs) {
		t.Fatal("fresh projection should validate")
	}
}
