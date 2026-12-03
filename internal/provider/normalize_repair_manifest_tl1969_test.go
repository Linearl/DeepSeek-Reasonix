package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// normalizeIdempotencyCase 幂等表一行：一规则至少一例。
type normalizeIdempotencyCase struct {
	rule        string // 规则号；复合行用 "+" 连接（如 kitchen sink）
	name        string
	input       []Message
	wantRewrite bool // 第一遍必须真的改写（触发证据，防用例空转）
	fastPath    bool // 额外断言零分配直通（同 backing array）
}

// normalizeIdempotencyCases 每次调用返回全新 fixture（防用例间/跑次间共享可变状态）。
// 一规则一用例下限：R1..R6 各至少一行；复合行覆盖多规则交互。
func normalizeIdempotencyCases() []normalizeIdempotencyCase {
	return []normalizeIdempotencyCase{
		{
			rule: "R1", name: "R1 decision-receipt 折叠后不动点",
			input: []Message{
				{Role: RoleUser, Content: "plan the refactor"},
				{Role: RoleAssistant, Content: "calling tool"},
				{Role: RoleAssistant, LocalOnly: true, DecisionReceipt: &DecisionReceipt{ID: "dr-1", Kind: "tool_choice", Outcome: "approved"}},
				{Role: RoleTool, ToolCallID: "call-1", Name: "read_file", Content: "ok"},
			},
			wantRewrite: true,
		},
		{
			rule: "R2", name: "R2 空工具名按 id 回填后不动点",
			input: []Message{
				{Role: RoleUser, Content: "read the file"},
				{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call-1", Name: "", Arguments: "{}"}}},
				{Role: RoleTool, ToolCallID: "call-1", Name: "read_file", Content: "data"},
			},
			wantRewrite: true,
		},
		{
			rule: "R2", name: "R2 空工具名按位置回填（id 缺失批次）后不动点",
			input: []Message{
				{Role: RoleAssistant, ToolCalls: []ToolCall{
					{ID: "", Name: "", Arguments: "{}"},
					{ID: "", Name: "", Arguments: "{}"},
				}},
				{Role: RoleTool, ToolCallID: "", Name: "read_file", Content: "a"},
				{Role: RoleTool, ToolCallID: "", Name: "exec", Content: "b"},
			},
			wantRewrite: true,
		},
		{
			rule: "R3", name: "R3 截断 args 闭合后不动点",
			input: []Message{
				{Role: RoleUser, Content: "list files"},
				{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call-1", Name: "exec", Arguments: `{"cmd":"ls"`}}},
				{Role: RoleTool, ToolCallID: "call-1", Name: "exec", Content: "out"},
			},
			wantRewrite: true,
		},
		{
			rule: "R3", name: "R3 不可闭合 args 退化 {} 后不动点",
			input: []Message{
				{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call-1", Name: "exec", Arguments: "not-json"}}},
				{Role: RoleTool, ToolCallID: "call-1", Name: "exec", Content: "out"},
			},
			wantRewrite: true,
		},
		{
			rule: "R4", name: "R4 未应答 call 补占位后不动点（部分应答）",
			input: []Message{
				{Role: RoleUser, Content: "run both"},
				{Role: RoleAssistant, ToolCalls: []ToolCall{
					{ID: "call-1", Name: "read_file", Arguments: "{}"},
					{ID: "call-2", Name: "exec", Arguments: "{}"},
				}},
				{Role: RoleTool, ToolCallID: "call-1", Name: "read_file", Content: "data"},
			},
			wantRewrite: true,
		},
		{
			rule: "R5", name: "R5 健康直通零分配",
			input: []Message{
				{Role: RoleUser, Content: "go"},
				{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call-1", Name: "read_file", Arguments: "{}"}}},
				{Role: RoleTool, ToolCallID: "call-1", Name: "read_file", Content: "data"},
				{Role: RoleAssistant, Content: "done"},
			},
			wantRewrite: false, fastPath: true,
		},
		{
			rule: "R6", name: "R6 孤儿 tool 与 LocalOnly 消息保序保留",
			input: []Message{
				{Role: RoleUser, Content: "resume"},
				{Role: RoleTool, ToolCallID: "ghost", Content: "orphan result"},
				{Role: RoleAssistant, LocalOnly: true, Content: "partial reasoning kept for replay"},
			},
			wantRewrite: false,
		},
		{
			rule: "R1+R2+R3+R4+R6", name: "kitchen sink 多规则同轮一阶收敛",
			input: []Message{
				{Role: RoleUser, Content: "run the migration"},
				{Role: RoleAssistant, Content: "working"},
				{Role: RoleAssistant, LocalOnly: true, DecisionReceipt: &DecisionReceipt{ID: "dr-1", Kind: "tool_choice", Outcome: "approved"}},
				{Role: RoleAssistant, ToolCalls: []ToolCall{
					{ID: "call-1", Name: "", Arguments: `{"path":"a.json"`},
					{ID: "call-2", Name: "exec", Arguments: "{}"},
				}},
				{Role: RoleTool, ToolCallID: "call-1", Name: "read_file", Content: "data"},
				{Role: RoleTool, ToolCallID: "ghost-orphan", Content: "orphan preserved"},
			},
			wantRewrite: true,
		},
	}
}

// TestNormalizeRepairRulesAreIdempotent 验收 2：每条规则断言
// normalize(normalize(x)) == normalize(x)（经门禁 checker），并要求触发证据。
// 若某规则被坐实不幂等：此测试跑红即「已知红候 tl1968」，不许 skip、不许删用例。
func TestNormalizeRepairRulesAreIdempotent(t *testing.T) {
	for _, tc := range normalizeIdempotencyCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			once := NormalizeSessionMessages(tc.input)
			if tc.wantRewrite && reflect.DeepEqual(tc.input, once) {
				t.Fatalf("规则 %s：fixture 第一遍输出与输入相同——用例空转，必须换成能真触发的输入", tc.rule)
			}
			if !tc.wantRewrite && !reflect.DeepEqual(tc.input, once) {
				t.Fatalf("规则 %s：预期直通/保留，但第一遍发生了改写——fixture 与 wantRewrite 不符", tc.rule)
			}
			if tc.fastPath {
				if len(once) == 0 || len(tc.input) == 0 || &once[0] != &tc.input[0] {
					t.Fatalf("规则 %s：预期零分配直通（同 backing array），实际分配了新数组", tc.rule)
				}
			}
			violations := NormalizeRepairIdempotencyViolations(tc.name, tc.input, NormalizeSessionMessages)
			for _, v := range violations {
				t.Fatalf("规则 %s 不幂等：%s（坐实后在 normalizeRepairManifest 登记 Idempotent=false 候 tl1968；不许 skip/删用例/改恒绿）", tc.rule, v)
			}
		})
	}
}

// TestNormalizeRepairManifestCensus 验收 1+4：闭包普查双向差集 + repair-write
// 位点锚 + 规则↔用例双向对齐。新增 repair 实现函数/改写语句未登记 = 红。
func TestNormalizeRepairManifestCensus(t *testing.T) {
	closure, err := scanNormalizeRepairClosure(".")
	if err != nil {
		t.Fatalf("扫描包目录失败: %v", err)
	}
	if len(closure) == 0 {
		t.Fatal("扫描结果为空——入口 NormalizeSessionMessages 不在本包或扫描器失效，绝不静默放行")
	}

	manifestByFunc := map[string]normalizeRepairEntry{}
	for _, e := range normalizeRepairManifest {
		if _, dup := manifestByFunc[e.Func]; dup {
			t.Fatalf("manifest 重复登记 %s", e.Func)
		}
		manifestByFunc[e.Func] = e
	}

	// 方向一：闭包 ⊆ 清单。新增未登记 = 红（新增即红）。
	var unregistered []string
	for fn := range closure {
		if _, ok := manifestByFunc[fn]; !ok {
			unregistered = append(unregistered, fmt.Sprintf("%s (repair-writes=%d)", fn, closure[fn]))
		}
	}
	sort.Strings(unregistered)
	if len(unregistered) > 0 {
		t.Fatalf("NormalizeSession 调用图闭包出现未登记函数（新增 repair 规则必须先登记再合入；review checklist 见 internal/agent/normalize.go 文件头）:\n  + %s",
			strings.Join(unregistered, "\n  + "))
	}

	// 方向二：清单 ⊆ 闭包。过期登记 = 红。
	var stale []string
	for _, e := range normalizeRepairManifest {
		if _, ok := closure[e.Func]; !ok {
			stale = append(stale, e.Func)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Fatalf("manifest 登记的函数已不在 NormalizeSession 调用图闭包里（改名/删除/改接线后更新登记）:\n  - %s",
			strings.Join(stale, "\n  - "))
	}

	// 方向三：repair-write 位点锚。既有函数体内新增/移除改写 = 红。
	var drifted []string
	for _, e := range normalizeRepairManifest {
		if got := closure[e.Func]; got != e.RepairWrites {
			drifted = append(drifted, fmt.Sprintf("%s: 登记锚=%d 实测=%d", e.Func, e.RepairWrites, got))
		}
	}
	sort.Strings(drifted)
	if len(drifted) > 0 {
		t.Fatalf("repair-write 位点数漂移（函数体内新增或移除了改写语句；确属有意改动则刷新登记并在交付报告写明）:\n  %s",
			strings.Join(drifted, "\n  "))
	}

	// 方向四：规则 ↔ 幂等用例双向对齐。登记了规则没配用例 = 红；用例引用未登记规则 = 红。
	tableRules := map[string]bool{}
	for _, tc := range normalizeIdempotencyCases() {
		if tc.rule == "" {
			t.Fatalf("幂等用例 %q 缺 rule 标识", tc.name)
		}
		for _, part := range strings.Split(tc.rule, "+") {
			tableRules[strings.TrimSpace(part)] = true
		}
	}
	var missingCase, orphanRule []string
	for _, e := range normalizeRepairManifest {
		if e.BehavioralCase && !tableRules[e.Rule] {
			missingCase = append(missingCase, e.Rule+"("+e.Func+")")
		}
	}
	for r := range tableRules {
		found := false
		for _, e := range normalizeRepairManifest {
			if e.Rule == r {
				found = true
				break
			}
		}
		if !found {
			orphanRule = append(orphanRule, r)
		}
	}
	sort.Strings(missingCase)
	sort.Strings(orphanRule)
	if len(missingCase) > 0 || len(orphanRule) > 0 {
		t.Fatalf("规则↔用例双向对齐失败；登记了规则但缺幂等用例: %v；用例引用了未登记规则: %v", missingCase, orphanRule)
	}
}

// TestNormalizeRepairGateFlagsNonIdempotentFakeRule 验收 3 对偶（行为面）：
// 故意不幂等的伪规则（每过一遍就追加一条占位结果）必被 checker 识别；
// checker 被掏空（恒空返回）时本用例必红——防测试永绿。
func TestNormalizeRepairGateFlagsNonIdempotentFakeRule(t *testing.T) {
	fake := func(msgs []Message) []Message {
		out := append([]Message(nil), msgs...)
		return append(out, Message{Role: RoleTool, ToolCallID: "fake-every-pass", Content: interruptedToolResult})
	}
	violations := NormalizeRepairIdempotencyViolations("fake-append-every-pass", normalizeIdempotencyCases()[6].input, fake)
	if len(violations) == 0 {
		t.Fatal("门禁未能识别故意不幂等的伪规则——checker 已失效（防测试永绿对偶被破坏）")
	}

	// 反向对照：同一输入喂真门禁（幂等规则）不得误报。
	if falsePositives := NormalizeRepairIdempotencyViolations("healthy passthrough control", normalizeIdempotencyCases()[6].input, NormalizeSessionMessages); len(falsePositives) != 0 {
		t.Fatalf("门禁对幂等真规则误报: %v", falsePositives)
	}
}

// TestNormalizeRepairCensusDetectsUnregisteredRule 验收 3 对偶（结构面）：
// 合成 fixture 包里未登记的新 repair 函数必被扫描器扫出、既有函数体内的
// selector 赋值必被计数；扫描器被掏空时本用例必红——防测试永绿。
// fixture 写入 t.TempDir()，不触碰仓库源码。
func TestNormalizeRepairCensusDetectsUnregisteredRule(t *testing.T) {
	dir := t.TempDir()
	fixture := `package fixture

func NormalizeSessionMessages(m []message) []message { return normalizeMessages(m) }

func normalizeMessages(m []message) []message { return registeredHelper(m) }

func registeredHelper(m []message) []message {
	m.next = nil // selector 赋值：repair-write 位点
	return unregisteredNewRepair(m)
}

func unregisteredNewRepair(m []message) []message { return m }
`
	if err := os.WriteFile(filepath.Join(dir, "fixture.go"), []byte(fixture), 0o644); err != nil {
		t.Fatalf("写 fixture 失败: %v", err)
	}
	closure, err := scanNormalizeRepairClosure(dir)
	if err != nil {
		t.Fatalf("扫描 fixture 失败: %v", err)
	}
	if got := closure["NormalizeSessionMessages"]; got != 0 {
		t.Fatalf("入口 repair-write 计数错误: got=%d want=0", got)
	}
	if _, hit := closure["normalizeMessages"]; !hit {
		t.Fatal("扫描器闭包遍历断链（normalizeMessages 不在闭包）")
	}
	if got := closure["registeredHelper"]; got != 1 {
		t.Fatalf("扫描器未能数出 selector 赋值位点（防永绿：扫描器失效时本断言必红）: got=%d want=1", got)
	}
	if _, hit := closure["unregisteredNewRepair"]; !hit {
		t.Fatal("扫描器未扫出未登记的新 repair 函数（新增即红失灵——防测试永绿）")
	}
}
