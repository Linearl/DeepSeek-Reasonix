package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func TestCompactionStateAtomicSaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess.jsonl")
	st := CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		TranscriptVersion: 3,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "sys"},
				{Role: provider.RoleUser, Content: "summary-body"},
			},
			TranscriptVersion: 3,
			ProjectionVersion: 1,
			CoveredCount:      10,
			SummaryHash:       summaryContentHash("summary-body"),
			SourceTokens:      1000,
			ProjectionTokens:  200,
		},
		PromptCacheKey: "ws|sess|model",
		LastCacheState: CacheStateCold,
		Generation:     7,
		LastReceipt: &ContextMaintenanceReceipt{
			Status: "applied", Action: "summary", ProjectionVersion: 1,
			InputHash: "in", OutputHash: "out", SavedTokens: 800,
		},
	}
	if err := SaveCompactionState(path, st); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if got.SchemaVersion != compactionStateSchemaCurrent || got.TranscriptVersion != 3 {
		t.Fatalf("loaded state = %+v", got)
	}
	if len(got.Projection.Messages) != 2 || got.Projection.CoveredCount != 10 {
		t.Fatalf("projection = %+v", got.Projection)
	}
	if got.Generation != 7 || got.LastReceipt == nil || got.LastReceipt.OutputHash != "out" || got.LastReceipt.ProjectionVersion != 1 {
		t.Fatalf("v3 maintenance receipt not round-tripped: %+v", got)
	}
}

func TestLoadCompactionStateAcceptsLegacyV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.jsonl")
	legacy := CompactionState{
		SchemaVersion:     compactionStateSchemaV1,
		TranscriptVersion: 2,
		Projection: ContextProjection{
			Messages:          []provider.Message{{Role: provider.RoleUser, Content: "legacy summary"}},
			TranscriptVersion: 2,
			ProjectionVersion: 1,
			CoveredCount:      3,
		},
		LastTrigger: CompactionTriggerManual,
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ContextStatePath(path), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	got, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("load legacy V1: ok=%v err=%v", ok, err)
	}
	if got.SchemaVersion != compactionStateSchemaV1 || got.Projection.Messages[0].Content != "legacy summary" {
		t.Fatalf("legacy state changed: %+v", got)
	}
}

func TestSaveCompactionStateCreatesPreviousReaderBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "current.jsonl")
	if err := SaveCompactionState(path, CompactionState{
		Projection: ContextProjection{
			Messages:     []provider.Message{{Role: provider.RoleUser, Content: "logical summary"}, {Role: provider.RoleUser, Content: "retained anchor"}},
			CoveredCount: 2,
		},
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(ContextStatePath(path))
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		t.Fatal(err)
	}
	if header.SchemaVersion != compactionStateSchemaCurrent {
		t.Fatalf("written schema = %d, want %d", header.SchemaVersion, compactionStateSchemaCurrent)
	}
	if previousCompactionReaderAccepts(raw) {
		t.Fatal("V1-only reader would accept a sidecar with V2 logical message invariants")
	}
	if _, ok, err := LoadCompactionState(path); err != nil || !ok {
		t.Fatalf("current reader rejected V2 sidecar: ok=%v err=%v", ok, err)
	}
}

func previousCompactionReaderAccepts(raw []byte) bool {
	var header struct {
		SchemaVersion int `json:"schema_version"`
	}
	if json.Unmarshal(raw, &header) != nil {
		return false
	}
	return header.SchemaVersion == 0 || header.SchemaVersion == compactionStateSchemaV1
}

func TestCompactToProjectionLeavesCanonicalIntact(t *testing.T) {
	fp := &fakeProvider{reply: "GOAL: ship projection\nFACTS: keep path /tmp/x"}
	sess := NewSession("sys")
	// Build enough history that a fold is economical.
	for i := range 12 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "user turn " + strings.Repeat("x", 80) + " " + string(rune('A'+i%26))})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "assistant work " + strings.Repeat("y", 200)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c" + string(rune('0'+i%10)), Name: "read", Arguments: `{"path":"f"}`}}})
		sess.Add(provider.Message{Role: provider.RoleTool, ToolCallID: "c" + string(rune('0'+i%10)), Name: "read", Content: strings.Repeat("tool-out-", 40)})
	}
	before := append([]provider.Message(nil), sess.Messages...)
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "s.jsonl")
	a := New(fp, nil, sess, Options{
		ContextWindow: 50_000,
		CompactRatio:  0.85,
		RecentKeep:    2,
		SessionPath:   sessionPath,
		ModelRef:      "test/model",
	}, event.Discard)

	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	after := sess.Snapshot()
	// tl2152: canonical 权威道——原前缀逐字保留，digest 尾部追加恰一条
	//（压缩不再改写历史，但摘要落主记录 = before + 1）。
	if len(after) != len(before)+1 {
		t.Fatalf("canonical = before + appended summary: before=%d after=%d", len(before), len(after))
	}
	for i := range before {
		if before[i].Content != after[i].Content || before[i].Role != after[i].Role {
			t.Fatalf("canonical message %d changed", i)
		}
	}
	if !isCompactionSummary(after[len(after)-1]) {
		t.Fatalf("canonical tail must be the appended summary: %+v", after[len(after)-1])
	}
	if len(a.sess.compactionState.Projection.Messages) == 0 {
		t.Fatal("expected projection messages")
	}
	// Projection must be shorter than canonical.
	if estimateMessagesTokens(a.sess.compactionState.Projection.Messages) >= estimateMessagesTokens(before) {
		t.Fatalf("projection did not shrink: proj=%d src=%d",
			estimateMessagesTokens(a.sess.compactionState.Projection.Messages),
			estimateMessagesTokens(before))
	}
	// Sidecar must exist and reload with an applied summary receipt (v3 does not
	// persist the legacy last_mode field).
	st, ok, err := LoadCompactionState(sessionPath)
	if err != nil || !ok {
		t.Fatalf("reload sidecar: ok=%v err=%v", ok, err)
	}
	if st.LastReceipt == nil || st.LastReceipt.Status != "applied" || st.LastReceipt.Action != "summary" {
		t.Fatalf("last receipt = %+v, want applied summary", st.LastReceipt)
	}
	if st.Projection.ProjectionVersion == 0 {
		t.Fatal("reloaded projection version is zero")
	}
	// Model-visible must use projection.
	visible := a.modelVisibleMessages()
	if len(visible) == len(before) {
		t.Fatal("model-visible still full canonical")
	}
	// Summarizer must have been invoked with fold region (no tools schema).
	if len(fp.got) == 0 {
		t.Fatal("summarizer was not called")
	}
}

func TestCompactFailureDoesNotWriteMechanicalMarker(t *testing.T) {
	fp := &fakeProvider{streamErr: errors.New("boom")}
	sess := NewSession("sys")
	for range 10 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: strings.Repeat("u", 100)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("a", 200)})
	}
	before := append([]provider.Message(nil), sess.Messages...)
	a := New(fp, nil, sess, Options{ContextWindow: 2000, RecentKeep: 2, ArchiveDir: t.TempDir()}, event.Discard)
	err := a.CompactNow(context.Background(), "")
	if err == nil {
		t.Fatal("expected compaction error")
	}
	after := sess.Snapshot()
	if len(after) != len(before) {
		t.Fatalf("canonical changed on failure: %d → %d", len(before), len(after))
	}
	for _, m := range after {
		if strings.Contains(m.Content, "summary was unavailable") || strings.Contains(m.Content, "folded here to free context") {
			t.Fatalf("mechanical marker written into history: %q", m.Content)
		}
	}
	if len(a.sess.compactionState.Projection.Messages) != 0 {
		t.Fatal("failed compaction installed a projection")
	}
}

func TestFixedEarlyUserTurnsStableAcrossCompactions(t *testing.T) {
	fp := &fakeProvider{reply: "digest-1"}
	sess := NewSession("sys")
	// 30 distinct user turns so a "latest N" strategy would reshuffle. The
	// first four are large enough that usage-calibrated eligibility would reject
	// them at 1 token/char, but the fixed fallback estimate accepts them.
	for i := range 30 {
		user := "unique-user-fact-" + strings.Repeat(string(rune('a'+i%26)), 20) + "-" + strings.Repeat("0", i%10+1)
		if i < 4 {
			user = "fixed-early-" + string(rune('a'+i)) + strings.Repeat("x", 1200)
		}
		sess.Add(provider.Message{Role: provider.RoleUser, Content: user})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("work-", 50) + string(rune('A'+i%26))})
	}
	dir := t.TempDir()
	a := New(fp, nil, sess, Options{ContextWindow: 4000, RecentKeep: 2, ArchiveDir: dir, SessionPath: filepath.Join(dir, "s.jsonl")}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("compact1: %v", err)
	}
	firstPrefix := earlyUserPrefix(a.sess.compactionState.Projection.Messages)
	// Grow the session and compact again.
	for i := range 8 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "later-fact-" + strings.Repeat("z", 30) + string(rune('0'+i))})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("more-", 60)})
	}
	// Simulate a projected request reporting a very different calibration from
	// the pre-projection canonical estimate. This remains useful for tail sizing,
	// but must not change which early turns define the stable prefix.
	a.sess.output.lastUsage.Store(&provider.Usage{PromptTokens: charsOfMessages(sess.Messages)})
	a.setPromptTokenCalibration(charsOfMessages(sess.Messages), requestCalibrationShapeOf(provider.Request{Messages: sess.Messages}))
	if got := a.tokPerChar(); got < 0.9 || got > 1.1 {
		t.Fatalf("test did not install the intended dynamic calibration: %f", got)
	}
	fp.reply = "digest-2"
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("compact2: %v", err)
	}
	secondPrefix := earlyUserPrefix(a.sess.compactionState.Projection.Messages)
	if firstPrefix != secondPrefix {
		t.Fatalf("early user prefix drifted across compactions:\n1: %q\n2: %q", firstPrefix, secondPrefix)
	}
	// Exactly one summary in the projection (A1 rolling merge).
	summaries := 0
	for _, m := range a.sess.compactionState.Projection.Messages {
		if isCompactionSummary(m) {
			summaries++
		}
	}
	if summaries != 1 {
		t.Fatalf("summaries in projection = %d, want 1", summaries)
	}
}

func earlyUserPrefix(msgs []provider.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		if m.Role == provider.RoleSystem {
			continue
		}
		if isCompactionSummary(m) {
			break
		}
		if m.Role == provider.RoleUser {
			b.WriteString(m.Content)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func TestLocalOnlyExcludedFromCompactionRequest(t *testing.T) {
	fp := &fakeProvider{reply: "ok"}
	sess := NewSession("sys")
	for range 8 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: strings.Repeat("u", 80)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("a", 120)})
	}
	sess.Add(provider.Message{
		Role: provider.RoleTool, ToolCallID: provider.LocalOnlyToolID, Name: provider.LocalOnlyToolName,
		Content: "secret local only", LocalOnly: true,
	})
	a := New(fp, nil, sess, Options{ContextWindow: 2000, RecentKeep: 2, ArchiveDir: t.TempDir()}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("compact: %v", err)
	}
	for _, m := range fp.got {
		if strings.Contains(m.Content, "secret local only") {
			t.Fatal("LocalOnly content reached summarizer")
		}
	}
	for _, m := range a.sess.compactionState.Projection.Messages {
		if m.LocalOnly || strings.Contains(m.Content, "secret local only") {
			t.Fatal("LocalOnly content entered projection")
		}
	}
}

// Checkpoint installation no longer writes archive copies — the canonical
// transcript is the lossless store. ArchiveDir misconfiguration must not block
// a successful summary install.
func TestArchiveDirIgnoredOnCheckpointInstall(t *testing.T) {
	fp := &fakeProvider{reply: "digest"}
	sess := NewSession("sys")
	big := strings.Repeat("assistant work detail ", 200)
	for range 6 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "turn"})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: big})
	}
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "next"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "ok"})
	// Point archive at a file path so MkdirAll/Create would fail if archives were written.
	badArchive := filepath.Join(t.TempDir(), "not-a-dir")
	if err := writeFile(badArchive, []byte("x")); err != nil {
		t.Fatal(err)
	}
	a := New(fp, nil, sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.85, RecentKeep: 2, ArchiveDir: badArchive,
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow with unusable ArchiveDir: %v", err)
	}
	if len(a.sess.compactionState.Projection.Messages) == 0 {
		t.Fatal("expected projection despite unusable ArchiveDir")
	}
	if a.sess.compactionState.LastReceipt != nil && a.sess.compactionState.LastReceipt.Archive != "" {
		t.Fatalf("checkpoint must not create archives, got %q", a.sess.compactionState.LastReceipt.Archive)
	}
}

func writeFile(path string, b []byte) error {
	return os.WriteFile(path, b, 0o644)
}

func visibleContext(a *Agent) []provider.Message {
	if a == nil {
		return nil
	}
	if msgs := a.sess.compactionState.Projection.Messages; len(msgs) > 0 {
		canonical, _ := a.sess.conversation.snapshotMessagesVersion()
		return modelVisibleFromProjection(a.sess.compactionState.Projection, canonical)
	}
	if a.sess.conversation != nil {
		return a.sess.conversation.Snapshot()
	}
	return nil
}

func hasCompactionSummary(msgs []provider.Message) bool {
	return slices.ContainsFunc(msgs, isCompactionSummary)
}

func joinContents(msgs []provider.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestCompactReplacesHistory(t *testing.T) {
	prov := &fakeProvider{reply: "- goal: do X\n- changed file Y"}
	bigStep := strings.Repeat("important implementation detail ", 200)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "1", Name: "read_file", Arguments: "{}"}}},
		{Role: provider.RoleTool, ToolCallID: "1", Name: "read_file", Content: bigStep},
		{Role: provider.RoleAssistant, Content: bigStep},
		{Role: provider.RoleUser, Content: "next"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	dir := t.TempDir()
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.85, RecentKeep: 2, ArchiveDir: dir,
	}, event.Discard)
	beforeLen := len(sess.Messages)

	if err := a.compact(context.Background(), "manual", "", true); err != nil {
		t.Fatalf("compact: %v", err)
	}
	// Canonical transcript is never rewritten by projection compaction
	//（append-only 语义不变——tl2152 摘要以尾部追加落主记录，非 rewrite）。
	if got := sess.RewriteVersion(); got != 0 {
		t.Fatalf("rewrite version = %d, want 0 (canonical append-only intact)", got)
	}
	// tl2152: canonical = before + 尾部追加摘要。
	if len(sess.Messages) != beforeLen+1 {
		t.Fatalf("canonical len = before + appended summary: %d -> %d", beforeLen, len(sess.Messages))
	}

	proj := visibleContext(a)
	if !hasCompactionSummary(proj) {
		t.Fatalf("projection missing summary: %+v", proj)
	}
	if proj[0].Role != provider.RoleSystem {
		t.Errorf("message 0 = %s, want system", proj[0].Role)
	}
	// Tail preserved in projection.
	if proj[len(proj)-2].Content != "next" || proj[len(proj)-1].Content != "ok" {
		t.Errorf("recent tail not preserved: %+v", proj[len(proj)-2:])
	}
	var foundSummary bool
	for _, m := range proj {
		if strings.Contains(m.Content, "do X") {
			foundSummary = true
		}
	}
	if !foundSummary {
		t.Errorf("summary missing do X: %+v", proj)
	}

	// No new archive files: canonical is the lossless store.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("archive dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("archive dir entries = %d, want 0 (no new archives)", len(entries))
	}
}

func TestManualCompactReportsSummarizerFailure(t *testing.T) {
	// Manual compaction must not rewrite history or degrade to a mechanical
	// fold when the summarizer fails. The error is returned so the caller,
	// who is present, can retry or report it.
	prov := &fakeProvider{streamErr: errors.New("provider down")}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: "step one"},
		{Role: provider.RoleUser, Content: "more"},
		{Role: provider.RoleAssistant, Content: "step two"},
		{Role: provider.RoleUser, Content: "next"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	var got []event.Event
	sink := event.FuncSink(func(e event.Event) { got = append(got, e) })
	a := New(prov, tool.NewRegistry(), sess, Options{RecentKeep: 2, ArchiveDir: t.TempDir()}, sink)

	before := append([]provider.Message(nil), sess.Messages...)
	if err := a.compact(context.Background(), "manual", "", true); err == nil {
		t.Fatal("compact should error when summarizer fails")
	}
	if len(sess.Messages) != len(before) {
		t.Fatalf("canonical changed on summarizer failure: %d -> %d", len(before), len(sess.Messages))
	}
	for _, m := range sess.Messages {
		if strings.Contains(m.Content, "summary was unavailable") {
			t.Fatalf("mechanical marker written: %q", m.Content)
		}
	}
	if len(a.sess.compactionState.Projection.Messages) != 0 {
		t.Fatal("failed compact installed a projection")
	}
	// CompactionDone with empty summary resolves the UI placeholder.
	var done *event.Compaction
	for i := range got {
		if got[i].Kind == event.CompactionDone {
			done = &got[i].Compaction
		}
	}
	if done == nil {
		t.Fatal("expected CompactionDone on abort")
	}
}

func TestCompactRewriteVersionFeedsCacheDiagnostics(t *testing.T) {
	// Projection checkpoints do not rewrite the canonical transcript, so they
	// must not bump LogRewriteVersion or queue compact_* content-rewrite reasons.
	// The provider-visible change is the projection sidecar (version + summary).
	prov := &fakeProvider{reply: "- summary"}
	big := strings.Repeat("work detail ", 200)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleUser, Content: "more"},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleUser, Content: "e"},
		{Role: provider.RoleAssistant, Content: "f"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.85, RecentKeep: 2,
	}, event.Discard)
	beforeVersion := sess.RewriteVersion()

	if err := a.compact(context.Background(), "auto", "", true); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if sess.RewriteVersion() != beforeVersion {
		t.Fatalf("canonical rewrite version changed: %d -> %d", beforeVersion, sess.RewriteVersion())
	}
	if !hasCompactionSummary(visibleContext(a)) {
		t.Fatal("expected projection summary")
	}
	if got := a.currentProjectionVersion(); got != 1 {
		t.Fatalf("projection version = %d, want 1", got)
	}
	if reasons := sess.DrainContentRewriteReasons(); len(reasons) != 0 {
		t.Fatalf("projection compact queued canonical rewrite reasons %v; want none", reasons)
	}
}

func TestCompactSummarizesMidSessionUserTurns(t *testing.T) {
	// Small window so the recent-tail budget cannot swallow the mid-session
	// user turn under the fixed retained-tail budget.
	const window = 8_000
	// ~1500 tokens of work after the mid-fact pushes it out of the ~800-token tail.
	big := strings.Repeat("work output line with detail. ", 250)
	midFact := "by the way, always use pnpm not npm"
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "first task"},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleTool, ToolCallID: "1", Name: "read_file", Content: big},
		{Role: provider.RoleUser, Content: midFact},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleTool, ToolCallID: "2", Name: "read_file", Content: big},
		{Role: provider.RoleUser, Content: "next"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	// The summarizer is given a reply that drops the fact entirely: a mid-session
	// user turn must survive on its own, never on the digest having captured it.
	a := New(&fakeProvider{reply: "Standing facts: none"}, tool.NewRegistry(), sess,
		Options{ContextWindow: window, CompactRatio: 0.85, RecentKeep: 2}, event.Discard)

	if err := a.compact(context.Background(), "manual", "", true); err != nil {
		t.Fatalf("compact: %v", err)
	}

	// Canonical retains every user turn.
	var pinnedFirst, keptMidCanonical bool
	for _, m := range sess.Snapshot() {
		if m.Role == provider.RoleUser && m.Content == "first task" {
			pinnedFirst = true
		}
		if m.Role == provider.RoleUser && strings.Contains(m.Content, midFact) {
			keptMidCanonical = true
		}
	}
	if !pinnedFirst || !keptMidCanonical {
		t.Fatalf("canonical lost user turns (first=%v mid=%v)", pinnedFirst, keptMidCanonical)
	}
	proj := visibleContext(a)
	var projFirst, projMidVerbatim bool
	for _, m := range proj {
		if isCompactionSummary(m) {
			continue
		}
		if m.Role == provider.RoleUser && m.Content == "first task" {
			projFirst = true
		}
		if m.Role == provider.RoleUser && m.Content == midFact {
			projMidVerbatim = true
		}
	}
	if projFirst || projMidVerbatim {
		t.Fatalf("old user turns were retained verbatim (first=%v mid=%v): %+v", projFirst, projMidVerbatim, proj)
	}
	if strings.Contains(joinContents(proj), big) {
		t.Errorf("assistant/tool work was not folded out of projection")
	}
}

func TestCompactKeepsPriorDigests(t *testing.T) {
	// A1 rolling merge: prior digests enter the fold and the summarizer must
	// carry durable facts forward into a single latest summary. The fake
	// provider echoes the prior fact so we can assert the fold input included it.
	priorDigest := summaryTagOpen + "\n## Standing facts\n- db is orion_prod_42\n" + summaryTagClose
	big := strings.Repeat("work output ", 200)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: big}, // breaks leading-summary contiguity
		{Role: provider.RoleUser, Content: priorDigest},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleUser, Content: "next"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	prov := &fakeProvider{reply: "Standing facts: db is orion_prod_42"}
	a := New(prov, tool.NewRegistry(), sess,
		Options{RecentKeep: 2, ArchiveDir: t.TempDir()}, event.Discard)

	if err := a.compact(context.Background(), "manual", "", true); err != nil {
		t.Fatalf("compact: %v", err)
	}

	// Canonical retains the prior digest; projection has exactly one summary.
	var priorInCanonical bool
	for _, m := range sess.Snapshot() {
		if strings.Contains(m.Content, "orion_prod_42") {
			priorInCanonical = true
		}
	}
	if !priorInCanonical {
		t.Fatal("canonical lost prior digest")
	}
	proj := visibleContext(a)
	summaries := 0
	for _, m := range proj {
		if isCompactionSummary(m) {
			summaries++
		}
	}
	if summaries != 1 {
		t.Fatalf("projection summaries = %d, want 1 (rolling merge)", summaries)
	}
	if !strings.Contains(joinContents(proj), "orion_prod_42") {
		t.Fatalf("rolling summary lost prior fact: %+v", proj)
	}
	// Prior digest body was part of the fold sent to the summarizer.
	if !strings.Contains(joinContents(prov.got), "orion_prod_42") {
		t.Fatalf("prior digest not folded into summarizer input: %+v", prov.got)
	}
}

// tl1954 (破坏即红对偶用例): retired live-compact sidecar fields ("live_compact"
// / "live_compact_table") on an existing .context.json must decode silently,
// restore the projection cleanly without triggering a rebuild loop, and vanish
// on the next save — while genuinely corrupt sidecars still fail closed.
func TestLoadCompactionStateIgnoresRetiredLiveCompactFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-lc.jsonl")
	sess := NewSession("system")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "task"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "done"})
	msgs, version := sess.snapshotMessagesVersion()
	if err := sess.SaveSnapshot(path); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}

	st := restartProjectionState(path, msgs, version, len(msgs))
	st.LastReceipt = &ContextMaintenanceReceipt{
		OperationID:       "summary-1-out",
		Status:            "applied",
		Action:            "live_cut",
		Trigger:           "live_compact",
		ProjectionVersion: 1,
		CoveredCount:      len(msgs),
		CoveredPrefixHash: st.Projection.CoveredPrefixHash,
	}
	baseRaw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(baseRaw, &obj); err != nil {
		t.Fatal(err)
	}
	legacyPayload := map[string]any{
		"entries": []map[string]any{{
			"canonical_index": 2,
			"content_hash":    "deadbeef01234567",
			"tool_name":       "bash",
			"elided_tokens":   4096,
		}},
		"cut_count":           1,
		"elided_tokens_total": 4096,
	}
	obj["live_compact"] = legacyPayload
	obj["live_compact_table"] = legacyPayload
	withLegacyRaw, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ContextStatePath(path), withLegacyRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	got, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("LoadCompactionState rejected retired sidecar fields: ok=%v err=%v", ok, err)
	}
	if got.Projection.CoveredCount != len(msgs) || len(got.Projection.Messages) != 2 {
		t.Fatalf("loaded projection altered: %+v", got.Projection)
	}

	reopened := reopenProjectionAgent(t, path)
	if cs := reopened.ContextMaintenanceSnapshot().CheckpointState; cs != "restored" {
		t.Fatalf("checkpoint state = %q, want restored", cs)
	}
	if reopened.sess.rebuildPending.Load() {
		t.Fatal("retired sidecar fields must not kick a projection rebuild")
	}
	if n := len(reopened.modelVisibleMessages()); n != 2 {
		t.Fatalf("visible messages = %d, want 2", n)
	}

	// Re-saving drops retired unknown keys cleanly. (The legacy receipt's
	// trigger/action STRINGS ("live_compact"/"live_cut") legitimately ride
	// along as session history — the assertion targets the retired JSON KEYS.)
	if err := SaveCompactionState(path, got); err != nil {
		t.Fatalf("SaveCompactionState: %v", err)
	}
	resaved, err := os.ReadFile(ContextStatePath(path))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(resaved), `"live_compact":`) || strings.Contains(string(resaved), `"live_compact_table":`) {
		t.Fatalf("resaved sidecar must drop retired fields: %s", resaved)
	}

	// Dual check (破坏即红): genuinely corrupt JSON must still fail closed.
	corruptPath := filepath.Join(t.TempDir(), "corrupt.jsonl")
	if err := os.WriteFile(ContextStatePath(corruptPath), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadCompactionState(corruptPath); err == nil {
		t.Fatal("corrupt sidecar JSON must still return an error")
	}
}


func TestCompactSummarizesErrorMessagesDespiteDeprecatedKeep(t *testing.T) {
	prov := &fakeProvider{reply: "- normal work summarized"}
	big := strings.Repeat("normal work output ", 200)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "1", Name: "bash", Arguments: `{"cmd":"bad"}`}}},
		{Role: provider.RoleTool, ToolCallID: "1", Name: "bash", Content: "error: command failed"},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleUser, Content: "next"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.85, RecentKeep: 2, KeepPolicy: KeepErrors,
	}, event.Discard)

	if err := a.compact(context.Background(), "manual", "", true); err != nil {
		t.Fatalf("compact: %v", err)
	}
	// Canonical unchanged.
	if sess.Messages[3].Content != "error: command failed" {
		t.Fatalf("canonical error tool result changed: %+v", sess.Messages[3])
	}
	proj := visibleContext(a)
	var keptErr bool
	for _, m := range proj {
		if m.Role == provider.RoleTool && m.Content == "error: command failed" {
			keptErr = true
		}
	}
	if keptErr {
		t.Fatalf("error tool result was kept verbatim in projection: %+v", proj)
	}
	if !strings.Contains(joinContents(prov.got), "error: command failed") {
		t.Fatalf("error did not reach summary input:\n%s", joinContents(prov.got))
	}
}

func TestCompactSummarizesUserMarkedMessagesDespiteDeprecatedKeep(t *testing.T) {
	prov := &fakeProvider{reply: "- unmarked work summarized"}
	// Marked text is no longer protected; surrounding work keeps the fixture
	// large enough that the summary candidate reduces the request.
	marked := "[[keep]] exact requirement " + strings.Repeat("must stay verbatim ", 40)
	big := strings.Repeat("unmarked work output ", 300)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleUser, Content: marked},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleUser, Content: "more"},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleUser, Content: "next"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.85, RecentKeep: 2, KeepPolicy: KeepUserMarked,
	}, event.Discard)

	if err := a.compact(context.Background(), "manual", "", true); err != nil {
		t.Fatalf("compact: %v", err)
	}
	var keptCanonical, keptProj bool
	for _, m := range sess.Messages {
		if m.Content == marked {
			keptCanonical = true
			break
		}
	}
	for _, m := range visibleContext(a) {
		if m.Content == marked {
			keptProj = true
			break
		}
	}
	if !keptCanonical {
		t.Fatalf("marked message missing from canonical: %+v", sess.Messages)
	}
	if keptProj {
		t.Fatalf("marked message was kept verbatim in projection: %+v", visibleContext(a))
	}
	if !strings.Contains(joinContents(prov.got), "exact requirement") {
		t.Fatalf("marked message did not reach summary input:\n%s", joinContents(prov.got))
	}
}

func TestRunCompactsAfterFinalAnswer(t *testing.T) {
	// Maintenance runs on Prepare before sampling (ObserveUsage is a no-op).
	// A turn whose estimated prompt already crosses compact_ratio must install
	// the summary checkpoint on the sampling path so the final-answer request
	// rides the reduced view.
	const window = 10_000
	// ~2×4K tokens of foldable work so estimatedPromptTokens ≥ fold (8500).
	big := strings.Repeat("old work detail line with substance. ", 800)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: big},
		{Role: provider.RoleAssistant, Content: big},
	}}
	// fakeProvider replies "done" for the main sample; compact also uses the same
	// provider for the summary call (also returns "done", which is fine as a digest).
	a := New(&fakeProvider{reply: "done"}, tool.NewRegistry(), sess,
		Options{ContextWindow: window, CompactRatio: 0.85, RecentKeep: 2}, event.Discard)

	// 任务822: the fixture guard reads the canonical transcript — since 任务719
	// the model-visible view of an over-ceiling session is clamped to a bounded
	// tail, and the clamped estimate sits below the fold trigger by design.
	if before := a.estimatedPromptTokens(provider.ModelMessages(sess.Messages)); before < a.compactTrigger() {
		t.Fatalf("fixture est=%d below fold trigger %d", before, a.compactTrigger())
	}
	if err := a.Run(context.Background(), "what's the status?"); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !hasCompactionSummary(visibleContext(a)) {
		t.Fatalf("turn over the trigger did not install projection summary")
	}
	// Canonical rewrite version stays 0; projection carries the fold.
	if got := sess.RewriteVersion(); got != 0 {
		t.Fatalf("canonical rewrite version = %d, want 0", got)
	}
}

func TestCompactFoldsSingleLargeMessage(t *testing.T) {
	prov := &fakeProvider{reply: "- captured the large file contents"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleTool, ToolCallID: "1", Name: "read_file", Content: strings.Repeat("large output line\n", 500)},
		{Role: provider.RoleUser, Content: "next"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{RecentKeep: 2, ArchiveDir: t.TempDir()}, event.Discard)
	before := len(sess.Messages)

	if err := a.compact(context.Background(), "auto", "", false); err != nil {
		t.Fatalf("compact: %v", err)
	}
	// tl2152: canonical = before + 尾部追加摘要（append-only）。
	if len(sess.Messages) != before+1 {
		t.Fatalf("canonical = before + appended summary: %d -> %d", before, len(sess.Messages))
	}
	proj := visibleContext(a)
	if !hasCompactionSummary(proj) || !strings.Contains(joinContents(proj), "large file contents") {
		t.Fatalf("single large message was not summarized into projection: %+v", proj)
	}
	if len(prov.got) == 0 || !strings.Contains(prov.got[1].Content, "large output line") {
		t.Fatalf("summarizer did not receive the large message: %+v", prov.got)
	}
}
