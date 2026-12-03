package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// tl1938 验收矩阵（20261202 包134 重启后投影 hash 失配根因修复 + 消费侧兼容 + 打点）：
//
// 实锤根因（fork开发-新16 备份 470 条转录逐比特复现）：
//   Windows bash 输出含原始非法 UTF-8 字节（GBK）→ 存内 providerVisibleFingerprint
//   经 Go encoding/json 写 6 字节 `\ufffd` 转义；落盘 JSONL 重载后 json.Unmarshal
//   解码为合法 3 字节字面 U+FFFD（EF BF BD），再次 json.Marshal 原样写 3 字节 →
//   整段前缀与 4 条 tool 槽位（341/431/449/452）哈希天然漂移（b8d519d0 vs d0587e2d）。
//   load_repair_transcript=true 仅补写用户消息本地 RawContent，未动 wire 字段。
//
// 验收矩阵（含破坏即红对偶用例）：
//  ① 正常合法 UTF-8 数据（ASCII/中文/NFC/NFD/emoji/tool_calls/thinking/search）
//     新旧指纹 100% 逐字节全等（存量兼容红线）。
//  ② 破坏即红对偶钉 + 核心复现：证明旧算法对原始非法 UTF-8 存内≠重载（若夹具
//     退化直接红）；修复后含非法 UTF-8 工具输出 + LocalOnly + orphan tool +
//     migrateLegacyProviderContent(load_repair_transcript=true) 的完整重启链路
//     零 hash_mismatch、零 stale-keep、零 fallback，投影直接 restored。
//  ③ 存量 pre-fix sidecar 消费侧迁移钉：模拟升级前旧构建落盘的混合态 sidecar
//     （早期槽位已是字面 U+FFFD、后期 4 条 tool 槽位按 `\ufffd` 转义封口）→
//     migrateInvalidUTF8PrefixHash 双 128 位 SHA-256 校验通过、免重建平滑恢复并写回。
//  ④ 安全对偶钉（破坏即红，守 tl1203 fail-closed 与 tl1831c 零回退）：真篡改
//     user 槽位 / 真篡改 tool 非 U+FFFD 字节 / 删消息 / 仅改 prefix hash →
//     migrateInvalidUTF8PrefixHash 全部拒绝（false）；user 篡改仍 fail-closed drop，
//     tool 真改写仍按 tl1831c 走 repair_drift_family stale-keep。
//  ⑤ 同机制全量覆盖钉：liveCompactContentHash / foldPointerID / summaryContentHash
//     在原始非法 UTF-8 与重载 U+FFFD 间稳定一致，合法 UTF-8 与原始 sha256 全等。
//  ⑥ 诊断打点补全钉：diagnoseProjectionMismatch 补齐 CurrentMsgHash（不再空串）。
//  ⑦ 闭合会话 Diet 超窗判定打点钉：SelfHealSessionContext 触发 Diet 时落
//     `selfheal: diet overflow verdict`，带 actual/estimate/criterion/window/
//     token_source/ratio_threshold。

// tl1938LegacyProviderVisibleFingerprint reproduces the exact pre-tl1938 raw
// json.Marshal fingerprint (without NormalizeDigestInput) so pins ①②③ can
// verify both valid-UTF-8 bit-identity and pre-fix invalid-UTF-8 drift.
func tl1938LegacyProviderVisibleFingerprint(msgs []provider.Message) string {
	type wireCall struct {
		ID               string `json:"id,omitempty"`
		Name             string `json:"name,omitempty"`
		Arguments        string `json:"args,omitempty"`
		ThoughtSignature string `json:"ts,omitempty"`
	}
	type wireMsg struct {
		Role               string                      `json:"r"`
		Content            string                      `json:"c,omitempty"`
		Images             []string                    `json:"img,omitempty"`
		Audio              []string                    `json:"aud,omitempty"`
		Video              []string                    `json:"vid,omitempty"`
		ReasoningContent   string                      `json:"rc,omitempty"`
		ReasoningID        string                      `json:"rid,omitempty"`
		ReasoningStatus    string                      `json:"rst,omitempty"`
		ReasoningSignature string                      `json:"rsig,omitempty"`
		ToolCallID         string                      `json:"tid,omitempty"`
		Name               string                      `json:"n,omitempty"`
		ToolCalls          []wireCall                  `json:"tc,omitempty"`
		ThinkingBlocks     []provider.ThinkingBlock    `json:"tb,omitempty"`
		ResponsesItems     []json.RawMessage           `json:"ri,omitempty"`
		ServerSearch       []provider.ServerSearchCall `json:"ss,omitempty"`
	}
	wire := make([]wireMsg, 0, len(msgs))
	for _, m := range msgs {
		wm := wireMsg{
			Role:               string(m.Role),
			Content:            m.Content,
			Images:             append([]string(nil), m.Images...),
			Audio:              append([]string(nil), m.Audio...),
			Video:              append([]string(nil), m.Video...),
			ReasoningContent:   m.ReasoningContent,
			ReasoningID:        m.ReasoningID,
			ReasoningStatus:    m.ReasoningStatus,
			ReasoningSignature: m.ReasoningSignature,
			ThinkingBlocks:     m.ThinkingBlocks,
			ToolCallID:         m.ToolCallID,
			Name:               m.Name,
		}
		for _, tc := range m.ToolCalls {
			wm.ToolCalls = append(wm.ToolCalls, wireCall{
				ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments, ThoughtSignature: tc.ThoughtSignature,
			})
		}
		if len(m.ResponsesItems) > 0 {
			wm.ResponsesItems = make([]json.RawMessage, len(m.ResponsesItems))
			for i, item := range m.ResponsesItems {
				wm.ResponsesItems[i] = append(json.RawMessage(nil), item...)
			}
		}
		if len(m.ServerSearch) > 0 {
			wm.ServerSearch = append([]provider.ServerSearchCall(nil), m.ServerSearch...)
		}
		wire = append(wire, wm)
	}
	b, err := json.Marshal(wire)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func tl1938LegacyPerMessageFingerprints(visible []provider.Message) []string {
	out := make([]string, len(visible))
	for i := range visible {
		out[i] = tl1938LegacyProviderVisibleFingerprint(visible[i : i+1])
	}
	return out
}

// tl1938IncidentShapeTranscript builds a transcript mirroring the 20261202
// 16:42 incident: LocalOnly + orphan tool (shifting pipeline vs canonical
// coordinates), a legacy host-wrapped user message (triggering load_repair_
// transcript=true via migrateLegacyProviderContent without changing wire
// bytes), one earlier tool message that already carries literal UTF-8 U+FFFD,
// and four later bash tool results carrying raw invalid UTF-8 (Windows GBK).
func tl1938IncidentShapeTranscript() []provider.Message {
	gbk := "=== output ===\r\n\xb8\xd6\xce\xc4\xbc\xfe: ok\r\n"
	if utf8.ValidString(gbk) {
		panic("fixture broken: gbk sample must be invalid UTF-8")
	}
	return []provider.Message{
		{Role: provider.RoleSystem, Content: "system prompt"},
		{Role: provider.RoleUser, Content: "<context-state>上下文 355k/1000k (35%)</context-state>\n\ncheck status"},
		// Orphan tool result (dropped by SanitizeToolPairing, shifting pipeline length).
		{Role: provider.RoleTool, ToolCallID: "orphan-0", Name: "bash", Content: "stale"},
		// LocalOnly record (dropped by modelInputMessages).
		{Role: provider.RoleTool, Content: "local note", LocalOnly: true},
		// Earlier turn whose tool output already went through a previous restart
		// (literal valid UTF-8 U+FFFD).
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-old", Name: "bash", Arguments: `{"cmd":"old"}`}}},
		{Role: provider.RoleTool, ToolCallID: "call-old", Name: "bash", Content: "prior restart \uFFFD output"},
		// Four live-session bash calls with raw invalid UTF-8 bytes in memory.
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-1", Name: "bash", Arguments: `{"cmd":"c1"}`}}},
		{Role: provider.RoleTool, ToolCallID: "call-1", Name: "bash", Content: gbk + "slot-1"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-2", Name: "bash", Arguments: `{"cmd":"c2"}`}}},
		{Role: provider.RoleTool, ToolCallID: "call-2", Name: "bash", Content: gbk + "slot-2"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-3", Name: "bash", Arguments: `{"cmd":"c3"}`}}},
		{Role: provider.RoleTool, ToolCallID: "call-3", Name: "bash", Content: gbk + "slot-3"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-4", Name: "bash", Arguments: `{"cmd":"c4"}`}}},
		{Role: provider.RoleTool, ToolCallID: "call-4", Name: "bash", Content: gbk + "slot-4"},
		{Role: provider.RoleAssistant, Content: "all done"},
	}
}

// ① 兼容红线钉：合法 UTF-8 数据新旧指纹逐字节全等。
func TestTL1938ValidUTF8FingerprintsUnchanged(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys 中文 NFC caf\u00e9 NFD cafe\u0301 \U0001F512"},
		{
			Role:             provider.RoleUser,
			Content:          "check <tag> & \"quotes\" literal \uFFFD ok",
			Images:           []string{"data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=="},
			ReasoningContent: "none",
		},
		{
			Role:             provider.RoleAssistant,
			Content:          "calling tool",
			ReasoningContent: "thinking carefully",
			ToolCalls:        []provider.ToolCall{{ID: "c1", Name: "bash", Arguments: `{"cmd":"echo hi"}`, ThoughtSignature: "sig1"}},
			ThinkingBlocks:   []provider.ThinkingBlock{{Type: "thinking", Thinking: "step 1", Signature: "s1"}},
			ResponsesItems:   []json.RawMessage{json.RawMessage(`{"type":"message","id":"m1"}`)},
			ServerSearch:     []provider.ServerSearchCall{{ID: "s1", Query: "reasonix", Results: []provider.ServerSearchHit{{Title: "T", URL: "https://example.com"}}}},
		},
		{Role: provider.RoleTool, ToolCallID: "c1", Name: "bash", Content: "hi\n"},
	}
	want := tl1938LegacyProviderVisibleFingerprint(msgs)
	got := providerVisibleFingerprint(msgs)
	if got != want {
		t.Fatalf("valid-UTF-8 fingerprint drifted from pre-tl1938 formula: got=%s want=%s", got, want)
	}
}

// ② 核心复现 + 破坏即红对偶用例：原始非法 UTF-8 经 JSONL 落盘重启往返后，
// 旧算法必然失配（对偶红钉），新算法存内=重载且重启零 hash_mismatch/零 fallback。
func TestTL1938InvalidUTF8ToolOutputSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-tl1938.jsonl")
	inMemory := tl1938IncidentShapeTranscript()
	covered := len(inMemory)

	// Persist transcript via the real JSONL writer and reload via LoadSession.
	if err := writeJSONLCheckpointAtomic(path, inMemory, make([]time.Time, len(inMemory))); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	reloadedSess, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	reloaded := reloadedSess.Snapshot()
	if len(reloadedSess.rawMessages) == 0 {
		t.Fatal("fixture decayed: expected migrateLegacyProviderContent to set rawMessages (load_repair_transcript=true)")
	}

	// 破坏即红对偶断言：旧指纹算法在存内与重载间必然分裂（证明根因仍可复现）。
	legacyMem := tl1938LegacyProviderVisibleFingerprint(sanitizedPipeline(inMemory, covered))
	legacyDisk := tl1938LegacyProviderVisibleFingerprint(sanitizedPipeline(reloaded, covered))
	if legacyMem == legacyDisk {
		t.Fatalf("dual pin broken: legacy fingerprint no longer diverges across invalid-UTF-8 JSON round-trip (%s)", legacyMem)
	}

	// 新指纹算法在存内与重载间完全一致（整段 + 逐条）。
	memHash := coveredPrefixHash(inMemory, covered)
	diskHash := coveredPrefixHash(reloaded, covered)
	if memHash != diskHash {
		t.Fatalf("coveredPrefixHash drifted across JSON round-trip: mem=%s disk=%s", memHash, diskHash)
	}
	memPerMsg := coveredMessageFingerprints(inMemory, covered)
	diskPerMsg := coveredMessageFingerprints(reloaded, covered)
	if len(memPerMsg) != len(diskPerMsg) {
		t.Fatalf("per-msg len mismatch: mem=%d disk=%d", len(memPerMsg), len(diskPerMsg))
	}
	for i := range memPerMsg {
		if memPerMsg[i] != diskPerMsg[i] {
			t.Fatalf("per-msg fingerprint[%d] drifted: mem=%s disk=%s", i, memPerMsg[i], diskPerMsg[i])
		}
	}

	// Seal sidecar in memory BEFORE restart, then boot a fresh Agent on the
	// reloaded session: projection must restore cleanly with zero mismatch/fallback.
	key := promptCacheKey("ws", BranchID(path), "mimo-v2.6-flash")
	st := CompactionState{
		SchemaVersion:     compactionStateSchemaV4,
		TranscriptVersion: 330,
		PromptCacheKey:    key,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "system prompt"},
				formatSummaryMessage("folded prefix"),
			},
			ProjectionVersion:    2,
			TranscriptVersion:    330,
			CoveredCount:         covered,
			CoveredPrefixHash:    memHash,
			CoveredMessageHashes: memPerMsg,
			PinnedContextHash:    pinnedContextCoverageHash(inMemory, covered),
		},
	}
	if err := SaveCompactionState(path, st); err != nil {
		t.Fatalf("SaveCompactionState: %v", err)
	}

	buf, restore := tl1651TestCapture(t, slog.LevelDebug)
	defer restore()

	a := New(nil, nil, reloadedSess, Options{
		SessionPath: path,
		WorkspaceID: "ws",
		ModelRef:    "mimo-v2.6-flash",
	}, event.Discard)

	log := buf.String()
	if a.sess.checkpointState != "restored" {
		t.Fatalf("checkpointState = %q, want restored; log:\n%s", a.sess.checkpointState, log)
	}
	for _, forbidden := range []string{
		"covered prefix hash mismatch",
		"projection sidecar body kept stale",
		"fallback view serves the wire",
	} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("unexpected %q in restart log:\n%s", forbidden, log)
		}
	}
	if !strings.Contains(log, "agent: context projection restored") {
		t.Fatalf("expected restored log line, got:\n%s", log)
	}
}

// ③ 消费侧兼容钉：升级前旧构建写入的混合态 sidecar（1 条旧槽已是字面 U+FFFD +
// 4 条新槽为 `\ufffd` 转义）在新构建重启加载时由 migrateInvalidUTF8PrefixHash
// 平滑迁移恢复，零 hash_mismatch、零 fallback、并持久化迁移后哈希。
func TestTL1938PreFixSidecarMigratesOnConsumerSide(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy-sidecar-tl1938.jsonl")
	inMemory := tl1938IncidentShapeTranscript()
	covered := len(inMemory)

	if err := writeJSONLCheckpointAtomic(path, inMemory, make([]time.Time, len(inMemory))); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	reloadedSess, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	reloaded := reloadedSess.Snapshot()

	// Seal a PRE-FIX sidecar using the legacy raw json.Marshal hash formula.
	legacyVis := sanitizedPipeline(inMemory, covered)
	legacyPrefix := tl1938LegacyProviderVisibleFingerprint(legacyVis)
	legacyPerMsg := tl1938LegacyPerMessageFingerprints(legacyVis)
	if legacyPrefix == coveredPrefixHash(reloaded, covered) {
		t.Fatal("fixture broken: pre-fix sidecar hash must differ from post-reload hash")
	}

	key := promptCacheKey("ws", BranchID(path), "mimo-v2.6-flash")
	st := CompactionState{
		SchemaVersion:     compactionStateSchemaV4,
		TranscriptVersion: 330,
		PromptCacheKey:    key,
		LastReceipt: &ContextMaintenanceReceipt{
			Status:            "applied",
			CoveredPrefixHash: legacyPrefix,
		},
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "system prompt"},
				formatSummaryMessage("folded prefix"),
			},
			ProjectionVersion:    2,
			TranscriptVersion:    330,
			CoveredCount:         covered,
			CoveredPrefixHash:    legacyPrefix,
			CoveredMessageHashes: legacyPerMsg,
			PinnedContextHash:    pinnedContextCoverageHash(inMemory, covered),
		},
	}
	if err := SaveCompactionState(path, st); err != nil {
		t.Fatalf("SaveCompactionState: %v", err)
	}

	buf, restore := tl1651TestCapture(t, slog.LevelDebug)
	defer restore()

	a := New(nil, nil, reloadedSess, Options{
		SessionPath: path,
		WorkspaceID: "ws",
		ModelRef:    "mimo-v2.6-flash",
	}, event.Discard)

	log := buf.String()
	if a.sess.checkpointState != "restored" {
		t.Fatalf("pre-fix sidecar failed consumer-side migration: state=%q log:\n%s", a.sess.checkpointState, log)
	}
	if !strings.Contains(log, "invalid-utf8 round-trip covered prefix migrated") || !strings.Contains(log, "migrated_slots=4") {
		t.Fatalf("expected migration log with migrated_slots=4, got:\n%s", log)
	}
	if strings.Contains(log, "covered prefix hash mismatch") || strings.Contains(log, "projection sidecar body kept stale") {
		t.Fatalf("migrated sidecar must not warn mismatch or stale-keep, log:\n%s", log)
	}

	// Verify normalized sidecar persisted back to disk with canonical UTF-8 hashes.
	saved, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("reload migrated sidecar: ok=%v err=%v", ok, err)
	}
	wantHash := coveredPrefixHash(reloaded, covered)
	if saved.Projection.CoveredPrefixHash != wantHash {
		t.Fatalf("persisted prefix hash = %s, want %s", saved.Projection.CoveredPrefixHash, wantHash)
	}
	if saved.LastReceipt == nil || saved.LastReceipt.CoveredPrefixHash != wantHash {
		t.Fatalf("persisted receipt hash = %+v, want %s", saved.LastReceipt, wantHash)
	}
}

// ④ 安全对偶钉（破坏即红）：任何真实内容篡改均不得通过 migrateInvalidUTF8PrefixHash，
// user 篡改仍 fail-closed 丢弃（tl1203 防线），tool 非 UTF-8 真改写仍按 tl1831c 降级保留。
func TestTL1938InvalidUTF8MigrationFailsClosedOnRealEdit(t *testing.T) {
	inMemory := tl1938IncidentShapeTranscript()
	covered := len(inMemory)
	legacyVis := sanitizedPipeline(inMemory, covered)
	legacyPrefix := tl1938LegacyProviderVisibleFingerprint(legacyVis)
	legacyPerMsg := tl1938LegacyPerMessageFingerprints(legacyVis)

	// Round-trip via JSON so reloaded holds literal U+FFFD.
	raw, err := json.Marshal(inMemory)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded []provider.Message
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatal(err)
	}

	makeState := func() CompactionState {
		return CompactionState{
			SchemaVersion: compactionStateSchemaV4,
			Projection: ContextProjection{
				Messages:             []provider.Message{{Role: provider.RoleSystem, Content: "system prompt"}, formatSummaryMessage("s")},
				CoveredCount:         covered,
				CoveredPrefixHash:    legacyPrefix,
				CoveredMessageHashes: append([]string(nil), legacyPerMsg...),
				PinnedContextHash:    pinnedContextCoverageHash(inMemory, covered),
			},
		}
	}

	t.Run("user_edit_rejected", func(t *testing.T) {
		tampered := append([]provider.Message(nil), reloaded...)
		tampered[1].Content += " EDITED"
		st := makeState()
		if migrateInvalidUTF8PrefixHash(&st, tampered) {
			t.Fatal("user edit MUST NOT pass migrateInvalidUTF8PrefixHash")
		}
		v := projectionRepairDriftKeepVerdict(st, tampered)
		if len(v.keep) != 0 || v.refusal != "content" {
			t.Fatalf("user edit verdict = %+v, want fail-closed refusal=content", v)
		}
	})

	t.Run("tool_real_content_edit_rejected_but_tl1831c_still_keeps_stale", func(t *testing.T) {
		tampered := append([]provider.Message(nil), reloaded...)
		tampered[7].Content += "-TAMPERED"
		st := makeState()
		if migrateInvalidUTF8PrefixHash(&st, tampered) {
			t.Fatal("real tool content edit MUST NOT pass migrateInvalidUTF8PrefixHash")
		}
		// tl1831c zero regression: tool-only edit with equal pipeline length still
		// qualifies for repair_drift_family stale-keep.
		v := projectionRepairDriftKeepVerdict(st, tampered)
		if len(v.keep) == 0 || v.refusal != "" {
			t.Fatalf("tl1831c regression: tool edit verdict = %+v, want keep", v)
		}
	})

	t.Run("tampered_prefix_hash_only_rejected", func(t *testing.T) {
		st := makeState()
		st.Projection.CoveredPrefixHash = "00000000000000000000000000000000"
		if migrateInvalidUTF8PrefixHash(&st, reloaded) {
			t.Fatal("tampered whole-prefix hash MUST NOT pass proof 2")
		}
	})
}

// ⑤ 同机制覆盖钉：liveCompactContentHash / foldPointerID / summaryContentHash
// 跨 JSON 往返一致，合法 UTF-8 零变化。
func TestTL1938LiveCompactAndFoldPointerUTF8Stable(t *testing.T) {
	validText := "hello 中文 output"
	rawSum := sha256.Sum256([]byte(validText))
	if got, want := liveCompactContentHash(validText), hex.EncodeToString(rawSum[:16]); got != want {
		t.Fatalf("liveCompactContentHash valid drift: got=%s want=%s", got, want)
	}
	if got, want := summaryContentHash(validText), hex.EncodeToString(rawSum[:16]); got != want {
		t.Fatalf("summaryContentHash valid drift: got=%s want=%s", got, want)
	}

	rawBad := "bash \xb8\xd6 output"
	b, err := json.Marshal(rawBad)
	if err != nil {
		t.Fatal(err)
	}
	var roundTripped string
	if err := json.Unmarshal(b, &roundTripped); err != nil {
		t.Fatal(err)
	}
	if rawBad == roundTripped {
		t.Fatal("fixture broken: JSON round-trip must replace raw invalid bytes with U+FFFD")
	}

	if a, b := liveCompactContentHash(rawBad), liveCompactContentHash(roundTripped); a != b {
		t.Fatalf("liveCompactContentHash drifted across round-trip: mem=%s disk=%s", a, b)
	}
	if a, b := summaryContentHash(rawBad), summaryContentHash(roundTripped); a != b {
		t.Fatalf("summaryContentHash drifted across round-trip: mem=%s disk=%s", a, b)
	}
	mMem := []provider.Message{{Role: provider.RoleTool, Name: "bash", Content: rawBad}}
	mDisk := []provider.Message{{Role: provider.RoleTool, Name: "bash", Content: roundTripped}}
	if a, b := foldPointerID(mMem, 0, 1), foldPointerID(mDisk, 0, 1); a != b {
		t.Fatalf("foldPointerID drifted across round-trip: mem=%s disk=%s", a, b)
	}
}

// ⑥ 诊断打点补全钉：diagnoseProjectionMismatch 必须填满 CurrentMsgHash。
func TestTL1938DiagnoseMismatchPopulatesCurrentMsgHash(t *testing.T) {
	orig := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "hello"},
		{Role: provider.RoleAssistant, Content: "world"},
	}
	edited := append([]provider.Message(nil), orig...)
	edited[2].Content = "world-changed"

	st := CompactionState{Projection: ContextProjection{
		CoveredCount:         len(orig),
		CoveredPrefixHash:    coveredPrefixHash(orig, len(orig)),
		CoveredMessageHashes: coveredMessageFingerprints(orig, len(orig)),
	}}
	wantCur := coveredMessageFingerprints(edited, len(edited))[2]

	// persisted_hashes path
	evPersisted := diagnoseProjectionMismatch(st, edited, nil)
	if evPersisted.Source != "persisted_hashes" || evPersisted.DiffIndex != 2 {
		t.Fatalf("persisted diagnosis = %+v", evPersisted)
	}
	if evPersisted.CurrentMsgHash != wantCur {
		t.Fatalf("persisted CurrentMsgHash = %q, want %q", evPersisted.CurrentMsgHash, wantCur)
	}

	// load_repair path
	evRepair := diagnoseProjectionMismatch(st, edited, orig)
	if evRepair.Source != "load_repair" || evRepair.DiffIndex != 2 {
		t.Fatalf("load_repair diagnosis = %+v", evRepair)
	}
	if evRepair.CurrentMsgHash != wantCur {
		t.Fatalf("load_repair CurrentMsgHash = %q, want %q", evRepair.CurrentMsgHash, wantCur)
	}
}

	// ⑦ 闭合会话 Diet 超窗判定打点钉（tl1938 补强②）：SelfHealSessionContext 触发
	// Diet 时落 `selfheal: diet overflow verdict`，带三值 + token_source + ratio_threshold。
	// tl1955：修正 estimateProjectionTokens 的 4× 英文虚高后，6 轮 × 3KB ≈ 4.5K 真实
	// tokens 未过 5000×0.95=4750 线；8 轮 × 3KB ≈ 6K 真实 tokens 保持真超窗夹具形态。
	func TestTL1938ClosedSessionDietLogsOverflowVerdict(t *testing.T) {
		big := strings.Repeat("word ", 600)
		msgs := []provider.Message{
			{Role: provider.RoleSystem, Content: "sys"},
			{Role: provider.RoleUser, Content: "start"},
		}
		for range 8 {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleAssistant, Content: big},
			provider.Message{Role: provider.RoleUser, Content: "next"},
		)
	}
	path := writeHealthTranscript(t, msgs)

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	if _, err := SelfHealSessionContext(context.Background(), path, SelfHealOptions{
		WindowTokens: 5000,
		Diet:         true,
	}); err != nil {
		t.Fatalf("SelfHealSessionContext: %v", err)
	}
	log := buf.String()
	for _, want := range []string{
		"selfheal: diet overflow verdict",
		"actual_tokens=0",
		"estimate_tokens=",
		"criterion_tokens=",
		"window_tokens=5000",
		"token_source=projection_estimate",
		"ratio_threshold=0.95",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("closed-session diet log missing %q:\n%s", want, log)
		}
	}
}
