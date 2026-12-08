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
	"reasonix/internal/unfiled"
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

// tl2089 验收10 破坏即红：「宿主块 + 短真人提问」的组合记录，候选文本只含
// 真人部分（不含宿主外壳/附件说明），且仍能命中候选。修复前必红——旧实现
// 整条过长度门/命中的是宿主文本里的 "do not "，产出要么为零、要么整条含
// 宿主说明（实证物证 decision-the-app-updated-and-a74554.md 同类）。
func TestDecisionExtractCombinedRecordKeepsRealQuestion(t *testing.T) {
	cases := []struct {
		name string
		raw  string // 整条 user 记录文本
		want string // 期望产出的真人原文
	}{
		{
			name: "reasoning-language 包裹",
			raw:  "<reasoning-language>\n必须使用简体中文书写全部可见思考文本。\n</reasoning-language>\n不对，先查一下再改，别直接动配置",
			want: "不对，先查一下再改，别直接动配置",
		},
		{
			name: "Referenced context 附件拼装",
			raw:  "Referenced context: /tmp/shot.png\nLook at the image directly; do not OCR or read the file unless the user asks.\n不对，搜索以后你要点击一下才会跳转啊，不能只输入",
			want: "不对，搜索以后你要点击一下才会跳转啊，不能只输入",
		},
		{
			// 第三轮核证：response-language 是出现量最大的宿主标签（全量
			// 2505 条），恰是私抄 8 标签清单漏掉的 7 个之一——用例覆盖
			// 「存在的」而非「想覆盖的」。
			name: "response-language 包裹（出现量最大标签）",
			raw:  "<response-language>\nFinal answer language preference: use Simplified Chinese for user-facing replies unless the user explicitly asks for another language.\n</response-language>\n你能先分析原因么",
			want: "你能先分析原因么",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sessions := t.TempDir()
			transcript := writeSession(t, sessions, "comb.jsonl", userLine(tc.raw))
			memDir := t.TempDir()
			store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
			a := decisionTestAgent(t, transcript, store, true)
			if err := a.extractDecisionPatterns(); err != nil {
				t.Fatalf("extractDecisionPatterns: %v", err)
			}
			saved := store.List()
			if len(saved) != 1 {
				t.Fatalf("combined record must yield exactly the real question, got %d: %+v", len(saved), saved)
			}
			if !strings.Contains(saved[0].Body, tc.want) {
				t.Fatalf("candidate must contain the real question %q, got:\n%s", tc.want, saved[0].Body)
			}
			// 候选文本不得夹带宿主外壳（剥离失败即红）。断言用权威清单
			// 遍历（TransientUserBlockTags + MidTurnSteerPrefix），不手写
			// 标签名——手写清单就是验收 13 禁止的第三份真相源。
			for _, tag := range TransientUserBlockTags {
				for _, frag := range []string{"<" + tag, "</" + tag} {
					if strings.Contains(saved[0].Body, frag) {
						t.Fatalf("candidate must not carry host tag fragment %q, got:\n%s", frag, saved[0].Body)
					}
				}
			}
			for _, host := range []string{MidTurnSteerPrefix, "Referenced context", "do not OCR"} {
				if strings.Contains(saved[0].Body, host) {
					t.Fatalf("candidate must not carry host text %q, got:\n%s", host, saved[0].Body)
				}
			}
		})
	}
}

// tl2089 验收11 模板名单单一真相源：提取链的宿主排除判定路径（stripHostBlocks
// 剥壳 → unfiled.IsSystemPrompt 整条判定）必须覆盖 internal/unfiled 权威全集
// 的代表样本——「unfiled 认得、提取链认不得」的分叉在此钉死。结构上无分叉：
// 主流程 extractDecisionPatterns 直接调用 unfiled.IsSystemPrompt 本体（非抄名单），
// unfiled 新增模板时提取链自动认得；本测试防的是判定路径被改坏（如剥壳后
// 误放行、或有人把 IsSystemPrompt 调用移除）。
func TestDecisionHostExclusionMatchesUnfiledAuthority(t *testing.T) {
	samples := []struct{ name, text string }{
		{"systemPrompts/SystemRecoveryPrompt", unfiled.SystemRecoveryPrompt},
		{"systemPrompts/process-restarted", "The process restarted while this autopilot goal was running. Continue it from where it stopped; do not restate the plan or wait for input."},
		{"systemPrompts/app-updated", decisionHostTemplateAppUpdated},
		{"prefix/context-state", "<context-state>compaction state wrapper</context-state>"},
		{"prefix/session-context", `<session-context version="1">host snapshot</session-context>`},
		{"prefix/cross-session", "[跨会话消息] sc_abc 派单正文"},
		{"prefix/merged", "[合并消息 ×2] 两条 inbox 折叠"},
		{"prefix/reply-nudge", "[跨会话回信提醒] 有一封信待回"},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			sessions := t.TempDir()
			transcript := writeSession(t, sessions, "auth.jsonl", userLine(tc.text))
			memDir := t.TempDir()
			store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
			a := decisionTestAgent(t, transcript, store, true)
			if err := a.extractDecisionPatterns(); err != nil {
				t.Fatalf("extractDecisionPatterns: %v", err)
			}
			if got := len(store.List()); got != 0 {
				t.Fatalf("unfiled-authority host sample %q must be excluded by the extraction path, got %d entries", tc.name, got)
			}
		})
	}
}

// tl2089 验收16（第四轮核证，混淆矩阵替代「候选条数」指标）：固定真值轴
// ——真裁决 = 剥掉三层宿主传输框架（XML 宿主块 / 宿主行前缀 / steer 包装句）
// 后的真人内容本身命中 marker + 长度门。同一批样本混排一次跑全链，断言
// FP = 0（TN 组零产出）且 TP 全中（TP 组每条恰好产出 1 条、含真人原文）。
// 「候选条数」随口径漂移（第十一、十二轮结论反复的根因），混淆矩阵不漂移。
// TN 组包含第四轮核证 18 条 FN 的两类实体：app-updated / process-restarted
// 模板整条（真值轴下它们本就是宿主模板，链路丢弃=正确行为）。
func TestDecisionExtractConfusionMatrixFixedTruthAxis(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		wantCount  int    // 真值轴下应产出的候选数
		wantSubstr string // wantCount=1 时：真人原文必须在候选里
	}{
		// ---- TP 组：真裁决（真人内容命中 marker）----
		{"TP/纯真人裁决", "不对，先查一下再改，别直接动配置", 1, "先查一下再改"},
		{"TP/reasoning-language 包裹", "<reasoning-language>\n必须使用简体中文书写。\n</reasoning-language>\n不对，先查一下再改", 1, "先查一下再改"},
		{"TP/response-language 包裹（出现量最大标签）", "<response-language>\nFinal answer language preference: use Simplified Chinese.\n</response-language>\n你能先分析原因么", 1, "先分析原因么"},
		{"TP/附件行拼装", "Referenced context: /tmp/shot.png\nLook at the image directly; do not OCR or read the file unless the user asks.\n不对，搜索以后你要点击一下才会跳转", 1, "点击一下才会跳转"},
		{"TP/steer 包装+真人裁决", MidTurnSteerPrefix + "\n先查一下再改，别直接动配置", 1, "先查一下再改"},
		{"TP/disposition 裁决", "这个以后都不要这样了，记住这个教训", 1, "以后都不要这样了"},
		// ---- TN 组：非真裁决（宿主框架 / 模板整条 / 无裁决词），零产出=FP 0 ----
		{"TN/session-context 快照整条", `<session-context version="1">\n## Environment\nOS: windows\n</session-context>`, 0, ""},
		{"TN/app-updated 模板整条", decisionHostTemplateAppUpdated, 0, ""},
		{"TN/process-restarted 模板整条", "The process restarted while this autopilot goal was running. Continue it from where it stopped; do not restate the plan or wait for input.", 0, ""},
		{"TN/SystemRecoveryPrompt 整条", unfiled.SystemRecoveryPrompt, 0, ""},
		{"TN/steer 包装+中性正文（do not 不得单独触发）", MidTurnSteerPrefix + "\n今天天气怎么样", 0, ""},
		{"TN/纯附件行无真人内容", "Referenced context: /tmp/shot.png\nLook at the image directly; do not OCR or read the file unless the user asks.", 0, ""},
		{"TN/真人普通提问无裁决词", "帮我看看这个文件的内容", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sessions := t.TempDir()
			transcript := writeSession(t, sessions, "cm.jsonl", userLine(tc.raw))
			memDir := t.TempDir()
			store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
			a := decisionTestAgent(t, transcript, store, true)
			if err := a.extractDecisionPatterns(); err != nil {
				t.Fatalf("extractDecisionPatterns: %v", err)
			}
			saved := store.List()
			if len(saved) != tc.wantCount {
				t.Fatalf("confusion-matrix cell %s: want %d candidate(s), got %d: %+v", tc.name, tc.wantCount, len(saved), saved)
			}
			if tc.wantCount == 1 && !strings.Contains(saved[0].Body, tc.wantSubstr) {
				t.Fatalf("TP cell %s: candidate must contain real ruling %q, got:\n%s", tc.name, tc.wantSubstr, saved[0].Body)
			}
		})
	}
}

// tl2089 验收17（第四轮核证，steer 包装句双向对偶）：mid-turn steer 包装句含
// `Do not treat`（命中 decisionRulingMarkers 的 do not ），必须同时——
// a 头（不误杀）：真人内容含裁决词时被保留并产出候选；
// b 头（不误放）：包装句本身（整条或剥壳后的中性正文）不得单独触发候选。
// 只测一头会漏另一头：不测 a 会把剥壳改成整条丢弃（漏真裁决），不测 b 会
// 回到修正前每条 steer 都假阳性的形态（583 FP 的结构性根因）。
func TestDecisionSteerWrapperDualPolarity(t *testing.T) {
	run := func(t *testing.T, raw string) []memory.Memory {
		t.Helper()
		sessions := t.TempDir()
		transcript := writeSession(t, sessions, "steer.jsonl", userLine(raw))
		memDir := t.TempDir()
		store := memory.Store{Dir: filepath.Join(memDir, "project"), GlobalDir: filepath.Join(memDir, "global")}
		a := decisionTestAgent(t, transcript, store, true)
		if err := a.extractDecisionPatterns(); err != nil {
			t.Fatalf("extractDecisionPatterns: %v", err)
		}
		return store.List()
	}

	t.Run("a头_真人裁决不被包装句误杀", func(t *testing.T) {
		saved := run(t, MidTurnSteerPrefix+"\n先查一下再改，别直接动配置")
		if len(saved) != 1 {
			t.Fatalf("real ruling behind steer wrapper must be kept, got %d: %+v", len(saved), saved)
		}
		if !strings.Contains(saved[0].Body, "先查一下再改") {
			t.Fatalf("candidate must contain the real ruling, got:\n%s", saved[0].Body)
		}
		for _, host := range []string{"Mid-turn steer", "Do not treat", MidTurnSteerPrefix} {
			if strings.Contains(saved[0].Body, host) {
				t.Fatalf("candidate must not carry the steer wrapper %q, got:\n%s", host, saved[0].Body)
			}
		}
	})

	t.Run("b1_包装句整条不单独触发", func(t *testing.T) {
		if saved := run(t, MidTurnSteerPrefix); len(saved) != 0 {
			t.Fatalf("bare steer wrapper (contains \"Do not\") must not trigger a candidate, got %d: %+v", len(saved), saved)
		}
	})

	t.Run("b2_包装句加中性正文不触发", func(t *testing.T) {
		if saved := run(t, MidTurnSteerPrefix+"\n今天天气怎么样"); len(saved) != 0 {
			t.Fatalf("steer with neutral body must not trigger a candidate, got %d: %+v", len(saved), saved)
		}
	})
}

// tl2089 验收18（第五轮核证 13.5）：origin 排除的独立守护用例。
// 第五轮破坏即红矩阵（13.2）实测：去掉 step0 的 if u.Host{continue} 后，
// 既有 TestDecision* 全部仍绿——守护缺口。成因：既有用例的宿主样本
// （app-updated / previous-turn-stopped）恰被 unfiled 兜底层同时覆盖，
// B6 环节被打断也看不出红（假绿）。真实风险量级（13.3 实测）：1151 条
// origin:host 记录中，剥壳后 593 条 unfiled 兜不住、32 条会被误收成候选。
//
// 本用例的样本因此必须选「unfiled 兜不住」的那类宿主模板（13.3 实测的
// 工具不可用提示原文），并在夹具里自证 unfiled.IsSystemPrompt(sample)==false
// 与 decisionRulingCandidate(sample)==true——两条自证保证「去掉 origin
// 排除必红」；样本任一自证失效即提示换样本，防止本用例自身退化成假绿。
func TestDecisionExtractOriginGuardCatchesUnfiledUncoveredHostTemplates(t *testing.T) {
	// 13.3 实测宿主模板原文（工具不可用提示）。
	const toolUnavailablePrompt = "The following tools are unavailable in the current workflow phase: update_goal. Do not call them again. Respond to the user's request with visible answer text now; call a different tool only if it is still needed to complete the request."
	// 生产组合形态：随轮注入块与工具不可用提示拼在同一条 origin:"host"
	// 记录里（真实 transcript 实测形态）——剥壳后残余即上面的宿主模板。
	const combinedHostRecord = "<context-state>window occupancy 120k/1000k (12%); compaction cycles at 80% — compaction is routine maintenance, not a quota; this session has no fixed total limit</context-state>\n\n<reasoning-language>\n必须使用简体中文书写全部可见思考/推理文本。\n</reasoning-language>\n\n" + toolUnavailablePrompt

	// 夹具自证①：样本不被 unfiled 兜住（这正是它与既有用例样本的本质差异；
	// unfiled 未来扩名单覆盖本样本时，此断言失败=提醒换样本）。
	if unfiled.IsSystemPrompt(toolUnavailablePrompt) {
		t.Fatal("fixture drift: sample is now covered by unfiled.IsSystemPrompt — this guard can no longer exercise the origin exclusion (would stay green if it were removed)")
	}
	// 夹具自证②：样本剥壳后够格成为候选（命中 marker 且长度合规）——
	// 否则去掉 origin 排除也会被长度门吃掉，用例同样假绿。
	if got := decisionUserProse(combinedHostRecord); got != toolUnavailablePrompt {
		t.Fatalf("fixture drift: strip must reduce the combined record to the bare host template, got %q", got)
	}
	if !decisionRulingCandidate(toolUnavailablePrompt) {
		t.Fatal("fixture drift: sample no longer qualifies as a candidate; removing the origin exclusion would stay green (the exact false-green trap this test exists to close)")
	}

	sessions := t.TempDir()
	ts := time.Now().UTC().Format(time.RFC3339)
	transcript := writeSession(t, sessions, "o.jsonl",
		fmt.Sprintf(`{"role":"user","origin":"host","content":%q,"ts":%q}`, toolUnavailablePrompt, ts),
		fmt.Sprintf(`{"role":"user","origin":"host","content":%q,"ts":%q}`, combinedHostRecord, ts),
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
		t.Fatalf("origin:host records must be excluded at step0 regardless of unfiled coverage, got %d memories: %+v", len(saved), saved)
	}
	if !strings.Contains(saved[0].Body, "不对，这个分支不该合并") {
		t.Fatalf("the only memory must be the genuine user ruling, got:\n%s", saved[0].Body)
	}
}
