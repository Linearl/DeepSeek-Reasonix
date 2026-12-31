package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
	"reasonix/internal/workspacelease"
)

// tl2394 隔离复测（管道级）：默认模式的证据门禁 + 写租约面对「读后外部
// 改动」的行为。调研08 原表被复核退回的要点：默认小文件路径还会核对整
// 文件快照（operation_evidence.go 的快照过滤），读后任何外部改动都会在
// 门禁被拦下要求重读，而非原表声称的「非重叠直接合并」。
// 样本走完整真实管线（scriptedProvider 发起真实 read_file / edit_file /
// multi_edit），外部写者用裸 os.WriteFile 在「读轮执行完、写轮校验前」
// 固定注入；竞态样本固定顺序复现三次，最终文件逐字节全等比对。
// 隔离 Agent 未挂 Options.WorkspaceLease（租约见
// TestTL2394PathLeaseModeSwitch）；证据门禁按默认开启；模型的重读由脚本
// 模拟——读写入口、门禁、账本、外部写者全部真实。
const t2394Initial = "标题\n甲\n尾注\n"

func t2394SeedFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func t2394Builtin(t *testing.T, name string) tool.Tool {
	t.Helper()
	toolObj, ok := tool.LookupBuiltin(name)
	if !ok {
		t.Fatalf("%s builtin is not registered", name)
	}
	return toolObj
}

func t2394ReadTurn(id, path string) []provider.Chunk {
	return []provider.Chunk{
		toolCallChunk(id, "read_file", `{"path":`+t2394JSONString(path)+`}`),
		{Type: provider.ChunkDone},
	}
}

func t2394EditTurn(t *testing.T, id, path, oldString, newString string) []provider.Chunk {
	return t2394EditCall(t, id, map[string]any{
		"path": path, "old_string": oldString, "new_string": newString,
	})
}

func t2394EditCall(t *testing.T, id string, args map[string]any) []provider.Chunk {
	return []provider.Chunk{
		toolCallChunk(id, "edit_file", string(t2394JSON(t, args))),
		{Type: provider.ChunkDone},
	}
}

func t2394JSONString(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func t2394JSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func t2394FinalBytes(t *testing.T, path, want, label string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s: final bytes diverge (label=%s)\n got: %q\nwant: %q", path, label, got, want)
	}
}

// A1 竞态样本（×3）。场景=默认模式（门禁开、无 expected、无令牌）。
// 时序：读 → 外部编辑器改尾注行（校验前注入）→ edit。
// 预期：门禁快照过滤把旧读观察全部滤掉 → 第一发拒（evidence required /
// state-gate 重读指引），文件保持外部内容；重读后重发成功合并。
// 这推翻调研08 原表 S1 的「RX 不拒」：默认模式下拒，只是拒绝发生在门禁
// 而非工具；合并仍达成，但付出一轮重读。
func TestTL2394DefaultModeDisjointExternalChangeNeedsReread(t *testing.T) {
	const external = "标题\n甲\n尾注B\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394SeedFile(t, "a1-disjoint.txt", t2394Initial)
		armed := false
		inner := &scriptedProvider{turns: [][]provider.Chunk{
			t2394ReadTurn("a1-read1", path),
			t2394EditTurn(t, "a1-edit1", path, "甲", "甲A"),
			nil, // before(2) 时填入重读
			nil, // before(3) 时填入重发
			textTurn("Done."),
		}}
		p := &inspectingProvider{inner: inner, before: func(round int, _ provider.Request) {
			switch round {
			case 1:
				// 读轮已执行完、写轮校验未开始：外部编辑器此刻存盘。
				if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
					t.Error(err)
					return
				}
				armed = true
			case 2:
				// 第一发 edit 已被门禁拒绝、重读尚未发起：此刻文件必须仍是
				// 外部内容——被拒的写没有留下任何字节。
				t2394FinalBytes(t, path, external, "attempt "+string(rune('0'+attempt))+" after the blocked edit")
				inner.turns[2] = t2394ReadTurn("a1-read2", path)
			case 3:
				inner.turns[3] = t2394EditTurn(t, "a1-edit2", path, "甲", "甲A")
			}
		}}
		a := newIncompleteReadTestAgent(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, t2394Builtin(t, "edit_file"))
		if err := a.Run(context.Background(), "Edit the sample file."); err != nil {
			t.Fatal(err)
		}
		if !armed {
			t.Fatalf("attempt %d: the external write never fired", attempt)
		}
		blocked := toolResultByID(a.Session(), "a1-edit1")
		if !strings.Contains(blocked, "evidence required") {
			t.Fatalf("attempt %d: the stale-snapshot edit must be blocked at the gate, got: %q", attempt, blocked)
		}
		if retried := toolResultByID(a.Session(), "a1-edit2"); strings.Contains(retried, "blocked") {
			t.Fatalf("attempt %d: the post-reread edit must pass, got: %q", attempt, retried)
		}
		t2394FinalBytes(t, path, "标题\n甲A\n尾注B\n", "attempt "+string(rune('0'+attempt))+" after reread")
	}
}

// A2 竞态样本（×3）。场景=默认模式，外部编辑器改的恰是编辑目标行（同区）。
// 预期：门禁声明阶段 Preview 在当前内容找不到 old_string → 以 native 错误
// 拒（old_string not found / WriteEvidenceStale），文件保持外部内容；
// 模型重读后改用当前文本重发成功。
func TestTL2394DefaultModeSameRegionExternalChangeRejectsThenRecovers(t *testing.T) {
	const external = "标题\n乙\n尾注\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394SeedFile(t, "a2-same.txt", t2394Initial)
		inner := &scriptedProvider{turns: [][]provider.Chunk{
			t2394ReadTurn("a2-read1", path),
			t2394EditTurn(t, "a2-edit1", path, "甲", "甲A"),
			nil,
			nil,
			textTurn("Done."),
		}}
		p := &inspectingProvider{inner: inner, before: func(round int, _ provider.Request) {
			switch round {
			case 1:
				if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
					t.Error(err)
					return
				}
			case 2:
				// 第一发 edit 已被拒：此刻文件必须仍是外部内容。
				t2394FinalBytes(t, path, external, "attempt "+string(rune('0'+attempt))+" after the blocked edit")
				inner.turns[2] = t2394ReadTurn("a2-read2", path)
			case 3:
				inner.turns[3] = t2394EditTurn(t, "a2-edit2", path, "乙", "甲新")
			}
		}}
		a := newIncompleteReadTestAgent(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, t2394Builtin(t, "edit_file"))
		if err := a.Run(context.Background(), "Edit the sample file."); err != nil {
			t.Fatal(err)
		}
		blocked := toolResultByID(a.Session(), "a2-edit1")
		if !strings.Contains(blocked, "old_string not found") {
			t.Fatalf("attempt %d: the same-region conflict must surface the native miss, got: %q", attempt, blocked)
		}
		t2394FinalBytes(t, path, "标题\n甲新\n尾注\n", "attempt "+string(rune('0'+attempt))+" after recovery")
	}
}

// A3 对照（×1）。默认模式、无外部写：读 → edit 直接成功（保护不误伤），
// 最终字节=编辑产物。
func TestTL2394DefaultModeWithoutExternalChangeApplies(t *testing.T) {
	path := t2394SeedFile(t, "a3-clean.txt", t2394Initial)
	inner := &scriptedProvider{turns: [][]provider.Chunk{
		t2394ReadTurn("a3-read", path),
		t2394EditTurn(t, "a3-edit", path, "甲", "甲A"),
		textTurn("Done."),
	}}
	p := &inspectingProvider{inner: inner, before: func(int, provider.Request) {}}
	a := newIncompleteReadTestAgent(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, t2394Builtin(t, "edit_file"))
	if err := a.Run(context.Background(), "Edit the sample file."); err != nil {
		t.Fatal(err)
	}
	if out := toolResultByID(a.Session(), "a3-edit"); strings.Contains(out, "blocked") {
		t.Fatalf("the uncontended edit must apply, got: %q", out)
	}
	t2394FinalBytes(t, path, "标题\n甲A\n尾注\n", "uncontended apply")
}

// A4 旧令牌样本（×3，半管道：读入口/声明入口/门禁/外部写全部真实，账本
// 记录与 source_token_test.go 同法构造）。时序：真实 read_file 落库
// （快照=该次读的 envelope 快照，令牌=构造的 r_tl2394_read1）→ 外部编辑器
// 改尾注 → 真实 edit_file 声明证据目标（重读当前内容、绑定当前快照）→
// checkOperationEvidence 携带旧令牌。
// 预期：旧令牌的快照与当前快照失配 → stale_or_partial_evidence，恢复文案
// 点名 changed since source_token，无令牌对照同样报过期。重读后新令牌放行。
func TestTL2394StaleSourceTokenRejectsExternalChange(t *testing.T) {
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394SeedFile(t, "a4-token.txt", t2394Initial)
		readTool := incompleteReadBuiltin(t)
		reader := readTool.(tool.ReadExecutor)
		observer := readTool.(tool.ModelTextObserver)
		editTool := t2394Builtin(t, "edit_file")
		readArgs := t2394JSON(t, map[string]any{"path": path})
		output, env, err := reader.ExecuteRead(context.Background(), readArgs)
		if err != nil {
			t.Fatal(err)
		}
		a, ledger := newEvidenceAgent(t, editTool, true)
		observed, ok := observer.ObserveModelText(readArgs, output)
		if !ok {
			t.Fatal("fixture has no numbered lines")
		}
		observed.Snapshot = env.Source.Snapshot
		ledger.RecordTextObservation(evidence.TextObservation{
			Path: observed.Path, StartLine: observed.StartLine, Snapshot: observed.Snapshot,
			LineHashes: observed.LineHashes, Token: "r_tl2394_read1",
		})

		// 外部编辑器改尾注行（非重叠区）。
		const external = "标题\n甲\n尾注B\n"
		if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
			t.Fatal(err)
		}

		staleCall := provider.ToolCall{Name: "edit_file", Arguments: string(t2394JSON(t, map[string]any{
			"path": path, "old_string": "甲", "new_string": "甲A", "source_token": "r_tl2394_read1",
		}))}
		check := a.checkOperationEvidence(context.Background(), staleCall, editTool, a.task.ledger.ObservationBoundary())
		if check.Satisfied {
			t.Fatalf("attempt %d: a stale token must not authorize the edit: %+v", attempt, check)
		}
		if check.Reason != "stale_or_partial_evidence" {
			t.Fatalf("attempt %d: reason = %q, want stale_or_partial_evidence", attempt, check.Reason)
		}
		if !strings.Contains(check.Recovery, "changed since source_token") {
			t.Fatalf("attempt %d: recovery must name the stale token: %q", attempt, check.Recovery)
		}
		t2394FinalBytes(t, path, external, "attempt "+string(rune('0'+attempt))+" rejected")

		// 同一旧快照有无令牌都应报过期，并要求重读相同的范围。
		bareCall := provider.ToolCall{Name: "edit_file", Arguments: string(t2394JSON(t, map[string]any{
			"path": path, "old_string": "甲", "new_string": "甲A",
		}))}
		bare := a.checkOperationEvidence(context.Background(), bareCall, editTool, a.task.ledger.ObservationBoundary())
		if bare.Satisfied || bare.Reason != check.Reason || !slices.Equal(bare.Missing, check.Missing) {
			t.Fatalf("attempt %d: without a token the snapshot filter must demand a reread: %+v", attempt, bare)
		}

		// 重读后的新令牌放行。
		output2, env2, err := reader.ExecuteRead(context.Background(), readArgs)
		if err != nil {
			t.Fatal(err)
		}
		observed2, ok := observer.ObserveModelText(readArgs, output2)
		if !ok {
			t.Fatal("fixture has no numbered lines")
		}
		observed2.Snapshot = env2.Source.Snapshot
		ledger.RecordTextObservation(evidence.TextObservation{
			Path: observed2.Path, StartLine: observed2.StartLine, Snapshot: observed2.Snapshot,
			LineHashes: observed2.LineHashes, Token: "r_tl2394_read2",
		})
		freshCall := provider.ToolCall{Name: "edit_file", Arguments: string(t2394JSON(t, map[string]any{
			"path": path, "old_string": "甲", "new_string": "甲A", "source_token": "r_tl2394_read2",
		}))}
		if fresh := a.checkOperationEvidence(context.Background(), freshCall, editTool, a.task.ledger.ObservationBoundary()); !fresh.Satisfied {
			t.Fatalf("attempt %d: a fresh token must pass: %+v", attempt, fresh)
		}
	}
}

// A5a 竞态样本（×3）。场景=显式乐观写入：LegacyEvidenceGates=true（证据
// 门禁关）+ OptimisticWrite=true（路径写者不取租约），expected 携带旧基线。
// 写者身份：外部编辑器改中间行（校验前注入）→ RX edit_file。
// 预期：expected 与磁盘失配 → "stale content" 拒（乐观写中止），
// 文件保持外部内容。expected 是该配置下唯一的并行防线且防线有效。
func TestTL2394OptimisticModeStaleExpectedRejects(t *testing.T) {
	const external = "标题\n乙\n尾注\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394SeedFile(t, "a5a-expected.txt", t2394Initial)
		inner := &scriptedProvider{turns: [][]provider.Chunk{
			t2394ReadTurn("a5a-read", path),
			t2394EditCall(t, "a5a-edit", map[string]any{
				"path": path, "old_string": "甲", "new_string": "甲A", "expected": t2394Initial,
			}),
			textTurn("Done."),
		}}
		p := &inspectingProvider{inner: inner, before: func(round int, _ provider.Request) {
			if round == 1 {
				if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
					t.Error(err)
				}
			}
		}}
		opts := Options{ContextWindow: 64_000, OptimisticWrite: true}
		opts.ReadPipeline.LegacyEvidenceGates = true
		a := newIncompleteReadTestAgentWithOptions(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, opts, t2394Builtin(t, "edit_file"))
		if err := a.Run(context.Background(), "Edit the sample file."); err != nil {
			t.Fatal(err)
		}
		out := toolResultByID(a.Session(), "a5a-edit")
		if !strings.Contains(out, "stale content") {
			t.Fatalf("attempt %d: the stale expected baseline must abort, got: %q", attempt, out)
		}
		t2394FinalBytes(t, path, external, "attempt "+string(rune('0'+attempt)))
	}
}

// A5b 竞态样本（×3）。场景=乐观租约开关开但证据门禁仍开（生产可组合态）：
// 外部编辑器改非编辑区（尾注行）、expected 携带旧基线。预期：门禁先拒
// （evidence required，快照过滤——old_string 仍命中所以不是 native miss），
// expected 根本轮不到比对——两道防线的次序是门禁在前。
// 这说明「显式乐观写入」的错误语义只在门禁关闭时可见（A5a）。
func TestTL2394GatePrecedesExpectedWhenBothOn(t *testing.T) {
	const external = "标题\n甲\n尾注B\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394SeedFile(t, "a5b-both.txt", t2394Initial)
		inner := &scriptedProvider{turns: [][]provider.Chunk{
			t2394ReadTurn("a5b-read", path),
			t2394EditCall(t, "a5b-edit", map[string]any{
				"path": path, "old_string": "甲", "new_string": "甲A", "expected": t2394Initial,
			}),
			textTurn("Done."),
		}}
		p := &inspectingProvider{inner: inner, before: func(round int, _ provider.Request) {
			if round == 1 {
				if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
					t.Error(err)
				}
			}
		}}
		a := newIncompleteReadTestAgent(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, t2394Builtin(t, "edit_file"))
		if err := a.Run(context.Background(), "Edit the sample file."); err != nil {
			t.Fatal(err)
		}
		out := toolResultByID(a.Session(), "a5b-edit")
		if !strings.Contains(out, "evidence required") {
			t.Fatalf("attempt %d: the gate must reject before the optimistic check, got: %q", attempt, out)
		}
		if strings.Contains(out, "stale content") {
			t.Fatalf("attempt %d: the optimistic check must not be reached: %q", attempt, out)
		}
		t2394FinalBytes(t, path, external, "attempt "+string(rune('0'+attempt)))
	}
}

// A5c 对照（×1）。门禁关+乐观开，expected=外部写后的真实内容 → 知情覆盖
// 成功，最终字节=新编辑产物。
func TestTL2394OptimisticModeFreshExpectedApplies(t *testing.T) {
	const external = "标题\n乙\n尾注\n"
	path := t2394SeedFile(t, "a5c-fresh.txt", t2394Initial)
	inner := &scriptedProvider{turns: [][]provider.Chunk{
		t2394ReadTurn("a5c-read", path),
		t2394EditCall(t, "a5c-edit", map[string]any{
			"path": path, "old_string": "乙", "new_string": "甲新", "expected": external,
		}),
		textTurn("Done."),
	}}
	p := &inspectingProvider{inner: inner, before: func(round int, _ provider.Request) {
		if round == 1 {
			if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
				t.Error(err)
			}
		}
	}}
	opts := Options{ContextWindow: 64_000, OptimisticWrite: true}
	opts.ReadPipeline.LegacyEvidenceGates = true
	a := newIncompleteReadTestAgentWithOptions(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, opts, t2394Builtin(t, "edit_file"))
	if err := a.Run(context.Background(), "Edit the sample file."); err != nil {
		t.Fatal(err)
	}
	if out := toolResultByID(a.Session(), "a5c-edit"); strings.Contains(out, "stale content") {
		t.Fatalf("a matching expected baseline must apply, got: %q", out)
	}
	t2394FinalBytes(t, path, "标题\n甲新\n尾注\n", "informed overwrite under optimistic mode")
}

// A5d 配置行为（×1）。同路径写租约在两种模式下的差别：默认模式写者等待
// 持锁者（有界等待后拒绝执行）；乐观模式写者绕过路径租约直接执行。
// 写入口全部是真实 edit_file（builtin.Workspace 构造，绑定同一工作区根）。
func TestTL2394PathLeaseModeSwitch(t *testing.T) {
	root, locks := t.TempDir(), t.TempDir()
	holder, err := workspacelease.New(root, locks, nil)
	if err != nil {
		t.Fatal(err)
	}
	bystander, err := workspacelease.New(root, locks, nil)
	if err != nil {
		t.Fatal(err)
	}
	holder.BeginRun()
	defer holder.EndRun()

	path := filepath.Join(root, "leased.txt")
	if err := os.WriteFile(path, []byte(t2394Initial), 0o644); err != nil {
		t.Fatal(err)
	}
	release, err := holder.HoldWriteForPath(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}

	newEditAgent := func(optimistic bool) *Agent {
		t.Helper()
		reg := tool.NewRegistry()
		for _, candidate := range (builtin.Workspace{Dir: root}).Tools("edit_file") {
			reg.Add(candidate)
		}
		opts := Options{WorkspaceLease: bystander, OptimisticWrite: optimistic}
		// 本样本只对比租约维度：两分支统一关掉证据门禁，避免门禁
		// （读证据要求）盖过租约差异。
		opts.ReadPipeline.LegacyEvidenceGates = true
		a := New(nil, reg, NewSession(""), opts, event.Discard)
		a.turn.deliveryCriteriaEstablished = true
		a.writeWorkspaceRoot = root
		return a
	}

	// 默认模式：租约被他人持有 → 有界等待后拒绝执行，文件不动。
	blocking := newEditAgent(false)
	bystander.BeginRun()
	defer bystander.EndRun()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	out := blocking.executeOne(ctx, &blocking.turn, provider.ToolCall{
		ID: "c1", Name: "edit_file",
		Arguments: string(t2394JSON(t, map[string]any{"path": path, "old_string": "甲", "new_string": "甲默认"})),
	})
	cancel()
	if !out.blocked {
		t.Fatalf("default mode must wait for the path lease and refuse: %+v out=%q", out, out.output)
	}
	t2394FinalBytes(t, path, t2394Initial, "default mode held off by the lease")
	release()

	// 乐观模式：不取路径租约，直接执行成功（并行防线交给 expected）。
	optimistic := newEditAgent(true)
	// 写恢复钩子要求调用 ID 已落在会话历史（真实回合里由 provider 消息承载）；
	// executeOne 直调时先注入等价的 assistant 消息。
	oargs := t2394JSON(t, map[string]any{
		"path": path, "old_string": "甲", "new_string": "甲乐观", "expected": t2394Initial,
	})
	optimistic.Session().Messages = append(optimistic.Session().Messages, provider.Message{
		Role:      provider.RoleAssistant,
		ToolCalls: []provider.ToolCall{{ID: "c2", Name: "edit_file", Arguments: string(oargs)}},
	})
	out = optimistic.executeOne(context.Background(), &optimistic.turn, provider.ToolCall{
		ID: "c2", Name: "edit_file", Arguments: string(oargs),
	})
	if out.blocked || out.errMsg != "" {
		t.Fatalf("optimistic mode must bypass the path lease: %+v out=%q", out, out.output)
	}
	t2394FinalBytes(t, path, "标题\n甲乐观\n尾注\n", "optimistic mode applied")
}

// A6 竞态样本（×3）。场景=默认模式 multi_edit 三步批，外部编辑器改第 2 步
// 目标行（校验前注入）。预期：门禁声明阶段 multi_edit 的 Preview 在当前
// 内容上重放批内步骤，第 2 步失配 → 整批以 native 错误拒绝（edit 2 +
// old_string not found），文件保持外部内容，任何步骤都不落盘。
func TestTL2394DefaultModeMultiEditMidBatchExternalConflict(t *testing.T) {
	const external = "标题\n乙\n尾注\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394SeedFile(t, "a6-multi.txt", t2394Initial)
		edits := []map[string]any{
			{"old_string": "标题", "new_string": "标题X"},
			{"old_string": "甲", "new_string": "甲B"},
			{"old_string": "尾注", "new_string": "尾注X"},
		}
		inner := &scriptedProvider{turns: [][]provider.Chunk{
			t2394ReadTurn("a6-read", path),
			{toolCallChunk("a6-multi", "multi_edit", string(t2394JSON(t, map[string]any{"path": path, "edits": edits}))), {Type: provider.ChunkDone}},
			textTurn("Done."),
		}}
		p := &inspectingProvider{inner: inner, before: func(round int, _ provider.Request) {
			if round == 1 {
				if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
					t.Error(err)
				}
			}
		}}
		a := newIncompleteReadTestAgent(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, t2394Builtin(t, "multi_edit"))
		if err := a.Run(context.Background(), "Edit the sample file."); err != nil {
			t.Fatal(err)
		}
		out := toolResultByID(a.Session(), "a6-multi")
		if !strings.Contains(out, "edit 2") || !strings.Contains(out, "old_string not found") {
			t.Fatalf("attempt %d: the batch must fail atomically on step 2, got: %q", attempt, out)
		}
		t2394FinalBytes(t, path, external, "attempt "+string(rune('0'+attempt))+" batch untouched")
	}
}
