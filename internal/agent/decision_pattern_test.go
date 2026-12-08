package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/memory"
)

// 任务 801（决策模式提取 MVP）测试。验收标准（方案文档 Phase 1）：
// 1. 开关关闭 = 零行为（不读盘不写盘，行为与引入前一致）；
// 2. 开启后压缩触发时对裁决轮次产出决策记忆条目；
// 3. 非裁决轮次零产出（信噪比验证）；
// 4. 增量游标推进后不重复产出；
// 5. transcript 缺失等失败不 panic、不阻断。

func decisionTestAgent(t *testing.T, transcript string, store memory.Store, enabled bool) *Agent {
	t.Helper()
	a := &Agent{}
	if transcript != "" {
		a.SetSessionPath(transcript)
	}
	a.decisionExtract = DecisionExtractOptions{Enabled: enabled, Memory: store}
	return a
}

func userLine(text string) string {
	return fmt.Sprintf(`{"role":"user","content":%q,"ts":%q}`, text, time.Now().UTC().Format(time.RFC3339))
}

// writeSession drops one transcript file into dir and returns its path. The
// scanner reads by explicit path, so the mtime bump is just hygiene.
func writeSession(t *testing.T, dir, name string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDecisionRulingCandidateWordlist(t *testing.T) {
	hits := []string{
		"不对，应该用 worktree 才对",
		"你理解错了，我说的是压缩事件触发",
		"别这样，直接改 config 就行",
		"No, that's the wrong branch to merge into",
		"搞错了，重新做一遍",
	}
	for _, h := range hits {
		if !decisionRulingCandidate(h) {
			t.Fatalf("expected ruling candidate: %q", h)
		}
	}
	misses := []string{
		"请继续按计划执行",
		"帮我看一下这个函数的实现",
		"好的，收到",
		"短", // 过短
		strings.Repeat("很长的一段日志内容", 100), // 超长
	}
	for _, m := range misses {
		if decisionRulingCandidate(m) {
			t.Fatalf("expected non-ruling input rejected: %q", m)
		}
	}
}

func TestDecisionExtractDisabledIsZeroBehavior(t *testing.T) {
	sessions := t.TempDir()
	transcript := writeSession(t, sessions, "a.jsonl", userLine("不对，应该用 worktree"))
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	a := decisionTestAgent(t, transcript, store, false)
	// 关闭态：同步返回，无 goroutine，无任何写入。
	a.maybeExtractDecisionPatterns(true)
	a.maybeExtractDecisionPatterns(false)
	if got := store.List(); len(got) != 0 {
		t.Fatalf("disabled switch must not write memories, got %d", len(got))
	}
	entries, err := os.ReadDir(store.Dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err == nil && len(entries) != 0 {
		t.Fatalf("disabled switch must not touch the memory dir, found %d entries", len(entries))
	}
}

func TestDecisionExtractSavesRulingRoundsOnly(t *testing.T) {
	sessions := t.TempDir()
	transcript := writeSession(t, sessions, "a.jsonl",
		userLine("不对，应该用 worktree 才对"),
		userLine("请继续按计划执行"),         // 非裁决轮次：零产出
		userLine("你理解错了，我说的是压缩事件触发"), // 裁决轮次
		userLine("帮我看一下这个函数的实现"),     // 非裁决轮次
	)
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	a := decisionTestAgent(t, transcript, store, true)
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("extractDecisionPatterns: %v", err)
	}
	saved := store.List()
	if len(saved) != 2 {
		t.Fatalf("expected exactly 2 ruling memories, got %d: %+v", len(saved), saved)
	}
	for _, m := range saved {
		if m.Type != memory.TypeFeedback {
			t.Fatalf("entry %s: type = %q, want feedback", m.Name, m.Type)
		}
		if m.Activation != memory.ActivationRelevant {
			t.Fatalf("entry %s: activation = %q, want relevant", m.Name, m.Activation)
		}
		if m.Scope != memory.FactScopeProject {
			t.Fatalf("entry %s: scope = %q, want project", m.Name, m.Scope)
		}
		if !strings.Contains(m.Body, "a.jsonl") {
			t.Fatalf("entry %s: body must carry the source session for traceability:\n%s", m.Name, m.Body)
		}
		if !strings.HasPrefix(m.Name, "decision-") {
			t.Fatalf("entry %s: name must be namespaced decision-*", m.Name)
		}
	}
}

func TestDecisionExtractIncrementalCursorPreventsRescan(t *testing.T) {
	sessions := t.TempDir()
	transcript := writeSession(t, sessions, "b.jsonl", userLine("不对，这个分支不该合并"))
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	a := decisionTestAgent(t, transcript, store, true)
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("first extract: %v", err)
	}
	if got := len(store.List()); got != 1 {
		t.Fatalf("first extract should save 1, got %d", got)
	}
	// Transcript unchanged: the cursor must prevent a second save.
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("second extract: %v", err)
	}
	if got := len(store.List()); got != 1 {
		t.Fatalf("unchanged transcript must not duplicate, got %d", got)
	}
	// New ruling round appended after the cursor: exactly one more save.
	if err := os.WriteFile(transcript, []byte(strings.Join([]string{
		userLine("不对，这个分支不该合并"),
		userLine("别这样，测试先跑再提交"),
	}, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("third extract: %v", err)
	}
	if got := len(store.List()); got != 2 {
		t.Fatalf("appended ruling round should add exactly one entry, got %d", got)
	}
}

func TestDecisionExtractMissingTranscriptDoesNotBlock(t *testing.T) {
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	a := decisionTestAgent(t, filepath.Join(t.TempDir(), "missing.jsonl"), store, true)
	err := a.extractDecisionPatterns()
	if err == nil {
		t.Fatal("expected a descriptive error for the log, not silence")
	}
	if got := store.List(); len(got) != 0 {
		t.Fatalf("failed extract must not write memories, got %d", len(got))
	}
	// 绑定了 transcript 的提取在空 store 路径下也不得 panic（防御性）。
	empty := decisionTestAgent(t, "", store, true)
	_ = empty.extractDecisionPatterns()
}

func TestDecisionFactNameStableAndDistinct(t *testing.T) {
	a := decisionFactName("不对，应该用 worktree 才对")
	b := decisionFactName("不对，应该用 worktree 才对")
	c := decisionFactName("不对，应该直接改主仓")
	if a != b {
		t.Fatalf("same text must hash to the same name: %q vs %q", a, b)
	}
	if a == c {
		t.Fatalf("different texts must not collide: %q", a)
	}
	if !strings.HasPrefix(a, "decision-") {
		t.Fatalf("name must carry the decision- namespace: %q", a)
	}
}

// tl2089 缺陷1扩面：处置裁决类指令（「怎么做」的带理由裁决）必须命中，
// 与既有否定/纠正词表共用同一道长度门。破坏即红——扩面前该组全数漏报。
func TestDecisionRulingCandidateDispositionWordlist(t *testing.T) {
	hits := []string{
		"先查一下再改，这不是一行改动", // 缺陷1 原文实证例
		"不要直接改，先分析根因",
		"退一步重新定位问题",
		"得先把测试跑绿再提交",
		"先别合并，等回归稳定",
		"重新分析这条失败路径",
		"先测一下这个假设",
	}
	for _, h := range hits {
		if !decisionRulingCandidate(h) {
			t.Fatalf("expected disposition ruling candidate: %q", h)
		}
	}
	// 既有否定/纠正行为回归护栏：扩面不得吞掉原词表。
	if !decisionRulingCandidate("不对，应该用 worktree 才对") {
		t.Fatal("existing negative ruling must still hit")
	}
	// 非裁决输入维持零产出。
	for _, m := range []string{"请继续按计划执行", "好的，收到"} {
		if decisionRulingCandidate(m) {
			t.Fatalf("expected non-ruling input rejected: %q", m)
		}
	}
}

// tl2089 验收1 端到端半边：处置裁决措辞经真实提取链产出 decision- 记忆
// （判定函数级命中由 TestDecisionRulingCandidateDispositionWordlist 钉住）。
func TestDecisionExtractSavesDispositionRuling(t *testing.T) {
	sessions := t.TempDir()
	transcript := writeSession(t, sessions, "dp.jsonl", userLine("先查一下再改，这不是一行改动"))
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	a := decisionTestAgent(t, transcript, store, true)
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("extractDecisionPatterns: %v", err)
	}
	saved := store.List()
	if len(saved) != 1 {
		t.Fatalf("disposition ruling must be extracted, got %d: %+v", len(saved), saved)
	}
	if !strings.HasPrefix(saved[0].Name, "decision-") || !strings.Contains(saved[0].Body, "先查一下再改") {
		t.Fatalf("saved entry must be the disposition ruling, name=%s body:\n%s", saved[0].Name, saved[0].Body)
	}
}

// 宿主注入的两条固定续跑模板原文（desktop/autonomous_update_resume.go
// autonomousUpdateResumePrompt 与 desktop/autopilot_resume.go
// autopilotAbnormalResumePrompt）。它们在 transcript 里是 role:"user"，
// 小写化后命中英文 marker "do not " —— tl2089 缺陷2 的实证源头。
const (
	decisionHostTemplateAppUpdated = "The app updated and restarted itself while this autopilot session was working. Continue from where it stopped; do not restate the plan or wait for input."
	decisionHostTemplatePrevTurn   = "Your previous turn stopped abnormally before the work could finish. Continue the interrupted work from where it stopped and carry it to completion; do not restate the plan and do not wait for input."
)

// tl2089 缺陷2 破坏即红对偶①：「宿主模板被当裁决」。新形态 transcript 带
// origin:"host"（按来源排除），遗留形态无 origin 字段（固定句式名单兜底）；
// 修复前两条模板各产出一条 decision- 记忆（实测物证
// decision-the-app-updated-and-a74554.md / decision-your-previous-turn-stopped-8470a5.md），
// 本用例在旧代码上必须红。真人裁决轮次同场必须照常产出。
func TestDecisionExtractIgnoresHostInjectedMessages(t *testing.T) {
	sessions := t.TempDir()
	ts := time.Now().UTC().Format(time.RFC3339)
	transcript := writeSession(t, sessions, "h.jsonl",
		fmt.Sprintf(`{"role":"user","origin":"host","content":%q,"ts":%q}`, decisionHostTemplateAppUpdated, ts),
		fmt.Sprintf(`{"role":"user","content":%q,"ts":%q}`, decisionHostTemplatePrevTurn, ts), // 遗留形态：无 origin
		userLine("不对，这个分支不该合并"),
	)
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	a := decisionTestAgent(t, transcript, store, true)
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("extractDecisionPatterns: %v", err)
	}
	saved := store.List()
	if len(saved) != 1 {
		t.Fatalf("host-injected templates must not become decision memories, got %d: %+v", len(saved), saved)
	}
	if !strings.Contains(saved[0].Body, "不对，这个分支不该合并") {
		t.Fatalf("the only memory must be the genuine user ruling, got:\n%s", saved[0].Body)
	}
}

// tl2089 缺陷3 破坏即红对偶②：「同内容反复计入 pending」。同名条目
// （decisionFactName = 内容 hash，同内容必同名）重复提取时旧实现 upsert
// 刷新 updated_at，导致已固化内容（updated_at < lastSolidifiedAt 的判定被
// 打破）反复回到 pending 列表（实证：revision 刷到 8/1302）。本用例模拟
// 游标丢失后的全量重扫：修复前 UpdatedAt 被刷新、条目重新落入 pending
// （用例必须红）；修复后跳过重复 Save，UpdatedAt 原样。
func TestDecisionExtractSameContentDoesNotRefreshPending(t *testing.T) {
	sessions := t.TempDir()
	transcript := writeSession(t, sessions, "d.jsonl", userLine("不对，这个分支不该合并"))
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	a := decisionTestAgent(t, transcript, store, true)
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("first extract: %v", err)
	}
	first := store.List()
	if len(first) != 1 {
		t.Fatalf("first extract must save 1, got %d", len(first))
	}
	// 模拟固化链落游标：此后 updated_at 晚于该时刻的条目 = pending
	// （与 internal/boot/decision_solidify_source.go 的筛选同口径）。
	solidifiedAt := time.Now().UTC()
	// 游标丢失（状态文件被删）→ 全量重扫同一 transcript。
	if err := os.Remove(filepath.Join(store.Dir, decisionExtractStateFile)); err != nil {
		t.Fatal(err)
	}
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("second extract: %v", err)
	}
	second := store.List()
	if len(second) != 1 {
		t.Fatalf("same content must not duplicate, got %d", len(second))
	}
	if got, want := second[0].UpdatedAt, first[0].UpdatedAt; !got.Equal(want) {
		t.Fatalf("re-extract must not refresh updated_at: got %s want %s", got, want)
	}
	if second[0].UpdatedAt.After(solidifiedAt) {
		t.Fatalf("solidified entry re-counted as pending (updated_at %s > lastSolidifiedAt %s)",
			second[0].UpdatedAt, solidifiedAt)
	}
}

// 状态文件损坏时从零重扫（最坏多一轮，同名去重兜底），绝不因状态文件失败。
func TestDecisionExtractCorruptStateRecovers(t *testing.T) {
	sessions := t.TempDir()
	transcript := writeSession(t, sessions, "c.jsonl", userLine("错了，配置要重启才生效"))
	memDir := t.TempDir()
	store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
	statePath := filepath.Join(store.Dir, decisionExtractStateFile)
	if err := os.MkdirAll(store.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := decisionTestAgent(t, transcript, store, true)
	if err := a.extractDecisionPatterns(); err != nil {
		t.Fatalf("extract with corrupt state: %v", err)
	}
	if got := len(store.List()); got != 1 {
		t.Fatalf("corrupt state must not block extraction, got %d", got)
	}
	// 状态文件已被重写为合法格式。
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state decisionExtractState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("state file must be rewritten as valid JSON: %v", err)
	}
}
