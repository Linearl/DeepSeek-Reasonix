package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// 任务 801 Phase 2 固化工具测试。验收标准（方案文档修订六/七 + Phase 2）：
// list 增量与阈值判定；write 结构化条目格式合规、DP 编号自增、5 版本备份轮转、
// 游标推进、源记忆（由 source 实现保证）不被删除。

type fakeSolidifySource struct {
	items []DecisionSolidifyItem
}

func (f fakeSolidifySource) DecisionMemoriesSince(since time.Time) []DecisionSolidifyItem {
	var out []DecisionSolidifyItem
	for _, it := range f.items {
		if it.UpdatedAt.After(since) {
			out = append(out, it)
		}
	}
	return out
}

func writeArgs(action string, patterns ...map[string]string) json.RawMessage {
	in := map[string]any{"action": action}
	if patterns != nil {
		in["patterns"] = patterns
	}
	raw, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	return raw
}

func TestDecisionSolidifyListIncrementalAndThreshold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	base := time.Now().UTC().Add(-2 * time.Hour)
	src := fakeSolidifySource{items: []DecisionSolidifyItem{
		{Name: "decision-old-aaa", Title: "old", Body: "body-old", UpdatedAt: base},
		{Name: "decision-new-bbb", Title: "new", Body: "body-new", UpdatedAt: base.Add(time.Hour)},
	}}
	tl := NewDecisionSolidifyTool(src, path, 5, false)
	// 首次 list：无游标 → 全量 2 条，未达阈值 5。
	out, err := tl.Execute(context.Background(), writeArgs("list"))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var view struct {
		PendingCount int  `json:"pendingCount"`
		Threshold    int  `json:"threshold"`
		ThresholdMet bool `json:"thresholdMet"`
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if view.PendingCount != 2 || view.Threshold != 5 || view.ThresholdMet {
		t.Fatalf("first list = %+v", view)
	}
	// 固化一批后游标推进：再 list 只剩新条目。
	if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
		"scene": "上游新增机制", "decision": "不自动跟随", "reason": "按我方需求判断", "source": "测试来源",
	})); err != nil {
		t.Fatalf("write: %v", err)
	}
	out, err = tl.Execute(context.Background(), writeArgs("list"))
	if err != nil {
		t.Fatalf("second list: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.PendingCount != 0 {
		t.Fatalf("cursor must exclude solidified memories, pending=%d", view.PendingCount)
	}
}

func TestDecisionSolidifyWriteFormatAndNumbering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
		"scene":    "上游新增机制与我方需求冲突时",
		"decision": "不自动跟随，按我方需求独立判断",
		"reason":   "判据是我方需求而非上游动作",
		"source":   "会话 fork开发-新6 压缩窗口 #3 的 3 条记忆",
	})); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
		"scene": "实验特性引发异常", "decision": "优先怀疑实验特性", "reason": "2026-10-05 六条判据之二", "source": "记忆 decision-x-123",
	})); err != nil {
		t.Fatalf("second write: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "## DP-0001（") || !strings.Contains(content, "## DP-0002（") {
		t.Fatalf("DP numbering must increment: %s", content)
	}
	for _, field := range []string{"- 场景：", "- 决策：", "- 理由：", "- 来源："} {
		if !strings.Contains(content, field) {
			t.Fatalf("entry must carry the four-field structure, missing %q:\n%s", field, content)
		}
	}
	if !strings.Contains(content, "# 决策模式") {
		t.Fatalf("first write must create the file header:\n%s", content)
	}
	if !strings.Contains(content, decisionSolidifyMetaMark) {
		t.Fatalf("cursor meta comment must be present:\n%s", content)
	}
	// 只允许一条游标行。
	if got := strings.Count(content, decisionSolidifyMetaMark); got != 1 {
		t.Fatalf("exactly one cursor meta line expected, got %d", got)
	}
}

func TestDecisionSolidifyBackupRotationFiveVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	for i := 0; i < 7; i++ {
		if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
			"scene": "s", "decision": "d", "reason": "r", "source": "src",
		})); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	// 7 次写入 → 当前 + 5 份备份（bak-1 是第 6 版内容，bak-5 是第 2 版内容；
	// 第 1 版被轮转出链）。
	for _, bak := range []string{".bak-1", ".bak-2", ".bak-3", ".bak-4", ".bak-5"} {
		if _, err := os.Stat(path + bak); err != nil {
			t.Fatalf("backup %s must exist after 7 writes: %v", bak, err)
		}
	}
	// bak 内容不重号：bak-1 含 DP-0006，bak-5 含 DP-0002。
	raw1, err := os.ReadFile(path + ".bak-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw1), "## DP-0006") {
		t.Fatalf(".bak-1 must hold the previous generation, got:\n%s", raw1)
	}
	raw5, err := os.ReadFile(path + ".bak-5")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw5), "## DP-0002") {
		t.Fatalf(".bak-5 must hold the fifth generation, got:\n%s", raw5)
	}
	if _, err := os.Stat(path + ".bak-6"); !os.IsNotExist(err) {
		t.Fatalf("no .bak-6 may leak: %v", err)
	}
	// 每代文件的编号从该代起点续排：当前文件是 7 次写入后的 DP-0001..0007。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`## DP-(\d{4})`)
	if got := len(re.FindAllString(string(raw), -1)); got != 7 {
		t.Fatalf("current file must hold 7 entries, got %d", got)
	}
}

func TestDecisionSolidifyWriteValidationAndUnavailable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	if _, err := tl.Execute(context.Background(), writeArgs("write")); err == nil {
		t.Fatal("write without patterns must fail")
	}
	if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
		"decision": "缺场景", "reason": "r", "source": "s",
	})); err == nil {
		t.Fatal("write without scene must fail")
	}
	if _, err := tl.Execute(context.Background(), writeArgs("bogus")); err == nil {
		t.Fatal("unknown action must fail")
	}
	// 未接线（开关未开 → boot 不注册）：报不可用而不是半成功。
	dead := NewDecisionSolidifyTool(nil, "", 5, false)
	if _, err := dead.Execute(context.Background(), writeArgs("list")); err == nil {
		t.Fatal("unwired tool must report unavailable")
	}
}

// TestDecisionSolidifyMetaCountRecomputesAfterMerge 覆盖 meta.solidifiedCount
// 从「旧计数 + 新增条数」改为「写后扫正文重算」的核心行为：有人工合并
// （两条并成一条、被合并方降为无场景/决策 bullet 的占位条目）后，计数必须
// 反映合并后的有效条目数，而不是继续累加。
func TestDecisionSolidifyMetaCountRecomputesAfterMerge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	for i := 0; i < 3; i++ {
		if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
			"scene": "s", "decision": "d", "reason": "r", "source": "src",
		})); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	meta := readSolidifyMeta(t, path)
	if meta.SolidifiedCount != 3 {
		t.Fatalf("after 3 writes meta.solidifiedCount must be 3, got %d", meta.SolidifiedCount)
	}

	// 人工合并：把 DP-0002 的场景/决策并进 DP-0001，DP-0002 降为占位条目
	// （只剩「- 本条已并入」bullet，没有「- 场景」/「- 决策」）。有效条目从 3 变 2。
	body := readSolidifyBody(t, path)
	merged := strings.Replace(body,
		"## DP-0002（",
		"## DP-0002（2026-12-08 被合并进 DP-0001）\n- 本条已并入 DP-0001\n- superseded_by：DP-0001\n\n## DP-0002X（",
		1)
	if merged == body {
		t.Fatalf("merge fixture must rewrite the DP-0002 heading, got:\n%s", body)
	}
	// 抹掉被合并条目的场景/决策 bullet，使其不进入有效计数。
	merged = stripSceneDecisionBullets(merged, "DP-0002X")
	if err := os.WriteFile(path, []byte(merged), 0o644); err != nil {
		t.Fatal(err)
	}

	// 再固化一条 ⇒ 有效条目应为 2（合并后）+ 1（新写）= 3。
	// 若沿用旧的累加实现，meta 会从 3 起累加得 4 —— 偏大 1 = 被合并掉的条数。
	if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
		"scene": "s", "decision": "d", "reason": "r", "source": "src",
	})); err != nil {
		t.Fatalf("write after merge: %v", err)
	}
	meta = readSolidifyMeta(t, path)
	if meta.SolidifiedCount != 3 {
		t.Fatalf("after merge(3→2)+1 write meta.solidifiedCount must be 3, got %d\n%s",
			meta.SolidifiedCount, readSolidifyBody(t, path))
	}
	if got := effectiveDecisionPatternCount(readSolidifyBody(t, path)); got != 3 {
		t.Fatalf("effectiveDecisionPatternCount must agree with meta: count=%d meta=%d",
			got, meta.SolidifiedCount)
	}
}

// TestDecisionSolidifyMetaCountIgnoresPlaceholderEntries 是上一条的对偶用例：
// 占位条目（有标题但无场景/决策 bullet）不得被计入 solidifiedCount。
// 破坏即红 —— 若计数逻辑退化为「数标题」，此用例必须失败。
func TestDecisionSolidifyMetaCountIgnoresPlaceholderEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
		"scene": "s", "decision": "d", "reason": "r", "source": "src",
	})); err != nil {
		t.Fatalf("write: %v", err)
	}
	body := readSolidifyBody(t, path)
	withPlaceholder := body + "\n## DP-0099（2026-12-08 被合并进 DP-0001）\n- 本条已并入 DP-0001\n- superseded_by：DP-0001\n"
	if err := os.WriteFile(path, []byte(withPlaceholder), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := effectiveDecisionPatternCount(withPlaceholder); got != 1 {
		t.Fatalf("placeholder entry must not be counted, got %d (want 1)", got)
	}
	if _, err := tl.Execute(context.Background(), writeArgs("write", map[string]string{
		"scene": "s", "decision": "d", "reason": "r", "source": "src",
	})); err != nil {
		t.Fatalf("write after placeholder: %v", err)
	}
	meta := readSolidifyMeta(t, path)
	if meta.SolidifiedCount != 2 {
		t.Fatalf("placeholder must not inflate meta count: got %d (want 2)\n%s",
			meta.SolidifiedCount, readSolidifyBody(t, path))
	}
}

// decisionPatternsSameSourceFixture 是「有效条目判定同源」夹具（tl2089 验收
// 7.4）：与本包 effectiveDecisionPatternCount 的同源副本
// internal/agent/decision_pattern_block.go decisionPatternsIndexLines（tl2136 迁入）的测试
// （internal/agent/decision_pattern_block_test.go
// TestDecisionPatternsIndexLinesMatchesSolidifyCount）使用**逐字节相同**的
// 夹具常量。两侧跨 module 无法直接复用代码，靠这对镜像用例钉住判定同源：
// 任一侧单独改「条目有效/无效」语义而不同步另一侧，两侧对同一夹具算出的
// 有效条目数不再相等，镜像用例即红。夹具含：2 条有效条目（DP-0001 双
// bullet、DP-0002 仅决策 bullet——「至少带其一」口径各验一半）+ 1 条被合并
// 占位条目（无场景/决策 bullet，不得计入）+ 头部引语 + 游标注释噪音。
const decisionPatternsSameSourceFixture = `# 决策模式（decision patterns）

> 本文件由任务 801 固化链维护，autopilot 会话启动时自动注入。

## DP-0001（2026-12-01 固化）
- 场景：回合开头出现宿主注入的恢复提示
- 决策：当作环境状态说明处理，从中断点续做
- 理由：宿主对已完成动作的通报，不是新指令
- 来源：decision-the-app-updated-and-a74554

## DP-0002（2026-12-02 固化）
- 决策：调查类请求交付评估报告，不顺手改代码
- 理由：用户原话：如果要修，我会显式指出
- 来源：用户沟通习惯

## DP-0003（2026-12-03 被合并进 DP-0001）
- 本条已并入 DP-0001
- superseded_by：DP-0001
<!-- decision-patterns-meta {"lastSolidifiedAt":"2026-12-03T10:00:00Z","solidifiedCount":2} -->`

// TestDecisionSolidifyCountMatchesInjectIndexSemantics 是镜像用例的固化侧
// 半边（镜像另一半在 internal/agent/decision_pattern_block_test.go
// TestDecisionPatternsIndexLinesMatchesSolidifyCount，夹具逐字节相同）：
// 固化侧对同源夹具必须算出 2 条有效条目——占位条目与噪音不得计入。
// 与 TestDecisionSolidifyMetaCountIgnoresPlaceholderEntries 的差别：那条
// 钉「占位不计入」本包行为，这条钉「与 agent 注入侧判定同源」。
func TestDecisionSolidifyCountMatchesInjectIndexSemantics(t *testing.T) {
	if got := effectiveDecisionPatternCount(decisionPatternsSameSourceFixture); got != 2 {
		t.Fatalf("solidify-side effective count must be 2 (must match the desktop inject side on the identical fixture), got %d", got)
	}
}

// readSolidifyBody 读取固化文件正文。
func readSolidifyBody(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// readSolidifyMeta 读取固化文件尾部的 meta 游标行。
func readSolidifyMeta(t *testing.T, path string) decisionPatternMeta {
	t.Helper()
	body := readSolidifyBody(t, path)
	if !strings.Contains(body, decisionSolidifyMetaMark) {
		t.Fatalf("meta comment line missing in:\n%s", body)
	}
	return parseDecisionMetaLine(body)
}

// stripSceneDecisionBullets 移除指定条目下的「- 场景」/「- 决策」bullet，
// 把它降级成注入链不认的占位条目。
func stripSceneDecisionBullets(body, id string) string {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	inTarget := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			inTarget = strings.Contains(trimmed, id+"（") || strings.Contains(trimmed, id+" ")
		}
		if inTarget && (strings.HasPrefix(trimmed, "- 场景") || strings.HasPrefix(trimmed, "- 决策")) {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
