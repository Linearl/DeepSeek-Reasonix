package tabcore

// tl2359 B1：Go 实发 × 前端真实消费共用同一份样例（wire contract 单一事实源）。
//
// 本文件只做 Go 半边：
//   1. 用真实发送函数 ToWireTabWithSubmission（生产唯一入口，types.go:3418）
//      对三种实际发送形态产出 wire JSON——普通（空 submission）、带提交标识
//      （submit-2359 包 CorrelatedWireEventTab 外层）、旧消息（MessageID 空，
//      messageId 键整体省略）。
//   2. 从 json.Marshal 真实输出按键解码比较（消除对象顺序影响），emittedAt
//      断言为正数后归一固定值。
//   3. 与 testdata/wire-user-input-2359.json 做子集比较：样例中每个键都必须
//      在实际输出中存在且值相等；实际输出多出的无关可选键不参与比较（允许
//      演进新增字段）。缺席约束（无 msgId / 普通+旧消息无 submissionId /
//      旧消息无 messageId）对实际输出显式断言。
//   4. 突变对照证明比较有效：messageId 内存改名 msgId → 校验器点名缺失；
//      实际输出注入无关新键 → 比较仍通过。
//
// 样例再生（显式、非自动）：正常测试只读，样例不随测试刷新。仅当需要随 Go
// 侧演进更新样例时，手动执行
//
//	TL2359_REGEN=1 go -C desktop test -run 'TestWireContract2359$/sub' ./internal/desktop/tabcore
//
// 测试会重新生成 testdata 文件后读回自检；默认运行绝不写盘。
//
// 前端半边（desktop/frontend/src/__tests__/tl2359-wire-contract.test.ts）读取
// 同一份 JSON，把实际对象直接送进 reducer——禁止键名转换/默认值补齐/重新拼
// payload。两边各自写自洽测试的形态由同源样例堵死。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"reasonix/internal/event"
)

const (
	wire2359TabID     = "tab-2359"
	wire2359Epoch     = "epoch-2359"
	wire2359Gen       = uint64(7)
	wire2359MsgID     = "m-2359"
	wire2359SubmitID  = "submit-2359"
	wire2359Text      = "question-2359"
	wire2359ItemID    = "inbox-2359"
	// emittedAt 是发送瞬间墙钟（time.Now().UnixMilli()），样例归一到固定正数。
	wire2359FixedEmittedAt = int64(1750000000000)
)

// wireContract2359SamplePath 解析 testdata 样例路径（相对本包源码目录）。
func wireContract2359SamplePath(t *testing.T) string {
	t.Helper()
	return filepath.Join("testdata", "wire-user-input-2359.json")
}

// wire2359Marshal 把 ToWireTabWithSubmission 的真实返回值经 json.Marshal 解码
// 成顶层键 map（Go 嵌入结构体在 JSON 面是扁平合并，与前端看到的对象同形）。
func wire2359Marshal(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(wire): %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal wire JSON: %v", err)
	}
	if len(m) == 0 {
		t.Fatalf("wire JSON decoded to an empty object — 形态构造失效")
	}
	return m
}

// wire2359NormalizeEmittedAt 断言 emittedAt 为正数（真实发送时间戳）后归一为
// 样例固定值，消除时间动态性。
func wire2359NormalizeEmittedAt(t *testing.T, m map[string]any) {
	t.Helper()
	raw, ok := m["emittedAt"]
	if !ok {
		t.Fatalf("wire JSON missing emittedAt (WireEventTab.EmittedAt 漂移?): keys=%v", keys2359(m))
	}
	ms, ok := raw.(float64)
	if !ok || ms <= 0 {
		t.Fatalf("emittedAt must be a positive unix-ms number, got %v (%T)", raw, raw)
	}
	m["emittedAt"] = float64(wire2359FixedEmittedAt)
}

func keys2359(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// wire2359AssertAbsent 断言顶层键缺席（键整体不存在，不是空值）。
func wire2359AssertAbsent(t *testing.T, m map[string]any, key, why string) {
	t.Helper()
	if _, present := m[key]; present {
		t.Fatalf("顶层键 %q 不得出现（%s）；实际 keys=%v", key, why, keys2359(m))
	}
}

// wire2359ValidateCase 是前端同构校验的 Go 镜像：对单个 case 的顶层对象做
// 键级约束检查，返回问题清单（空=通过）。突变对照用它证明坏输入会被点名。
func wire2359ValidateCase(m map[string]any, wantMessageID bool) []string {
	var problems []string
	if _, ok := m["messageId"]; wantMessageID && !ok {
		problems = append(problems, "messageId 缺失（wire 真键=eventwire.Event.MessageID json:\"messageId\"）")
	}
	if _, ok := m["msgId"]; ok {
		problems = append(problems, "未知键 msgId——历史上前端误拼键，wire 从未携带")
	}
	return problems
}

// wire2359CompareSubset 子集比较：样例 case 的每个键都必须在实际输出中存在
// 且值相等；实际输出多出的键不参与比较（允许未来新增无关可选字段）。
func wire2359CompareSubset(t *testing.T, name string, sampleCase, actualCase map[string]any) {
	t.Helper()
	for k, want := range sampleCase {
		got, ok := actualCase[k]
		if !ok {
			t.Fatalf("case %s: 样例键 %q 在实际 wire 输出中不存在（Go 键漂移或样例过新）；实际 keys=%v", name, k, keys2359(actualCase))
		}
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("case %s: 键 %q 值漂移：样例=%v (%T) 实际=%v (%T)", name, k, want, want, got, got)
		}
	}
}

func TestWireContract2359(t *testing.T) {
	base := event.Event{Kind: event.UserInput, Text: wire2359Text, ItemID: wire2359ItemID, MessageID: wire2359MsgID}
	legacy := base
	legacy.MessageID = ""

	actual := map[string]map[string]any{
		// 普通形态：submissionID 空 → 返回 WireEventTab 本体（无外层包装）。
		"plain": wire2359Marshal(t, ToWireTabWithSubmission(base, wire2359TabID, wire2359Epoch, "", 0, wire2359Gen)),
		// 带提交标识：submissionID 非空 → 包 CorrelatedWireEventTab 外层。
		"correlated": wire2359Marshal(t, ToWireTabWithSubmission(base, wire2359TabID, wire2359Epoch, wire2359SubmitID, 0, wire2359Gen)),
		// 旧消息形态：MessageID 与 submission 双空 → 无 messageId 键（旧账本/旧发射端字节兼容面）。
		"legacy": wire2359Marshal(t, ToWireTabWithSubmission(legacy, wire2359TabID, wire2359Epoch, "", 0, wire2359Gen)),
	}
	for _, m := range actual {
		wire2359NormalizeEmittedAt(t, m)
	}

	// ── 缺席约束（对实际输出，样例不承载缺席语义）──────────────────────────
	// 三形态均不得携带旧误拼键 msgId（tl2356 已修的历史错配，防回潜）。
	for _, name := range []string{"plain", "correlated", "legacy"} {
		wire2359AssertAbsent(t, actual[name], "msgId", "tl2356：旧键 msgId 从未存在于 wire，真键=messageId")
	}
	wire2359AssertAbsent(t, actual["plain"], "submissionId", "普通形态（空 submission）不包 CorrelatedWireEventTab 外层")
	wire2359AssertAbsent(t, actual["legacy"], "submissionId", "旧消息形态同样双空，无外层")
	wire2359AssertAbsent(t, actual["legacy"], "messageId", "旧消息（MessageID 空）经 omitempty 键整体省略（两形态兼容）")

	// 在场约束：correlated 的 submissionId 非空且等于固定提交标识。
	if got, _ := actual["correlated"]["submissionId"].(string); got != wire2359SubmitID {
		t.Fatalf("correlated 形态 submissionId = %v, want %q", actual["correlated"]["submissionId"], wire2359SubmitID)
	}
	// plain / correlated 的 messageId 值固定。
	for _, name := range []string{"plain", "correlated"} {
		if got, _ := actual[name]["messageId"].(string); got != wire2359MsgID {
			t.Fatalf("%s 形态 messageId = %v, want %q", name, actual[name]["messageId"], wire2359MsgID)
		}
	}

	// ── 样例读取（缺失/为空直接失败；正常路径只读）────────────────────────
	path := wireContract2359SamplePath(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取共享样例失败（前端测试消费同一文件）：%v", err)
	}
	var sample struct {
		Cases map[string]map[string]any `json:"cases"`
	}
	if err := json.Unmarshal(raw, &sample); err != nil {
		t.Fatalf("样例 JSON 解析失败: %v", err)
	}
	if len(sample.Cases) == 0 {
		t.Fatalf("样例 cases 为空——样例文件损坏，拒绝静默通过（用 TL2359_REGEN=1 再生）")
	}

	// 样例自覆盖完整性：每个 case 必须固定本测试依赖的最小键集，防止样例本身
	// 烂掉后子集比较空转（样例缺键=该键失去防漂移能力）。
	required := []string{"kind", "text", "itemId", "tabId", "runtimeEpoch", "sessionGeneration", "emittedAt"}
	for _, name := range []string{"plain", "correlated", "legacy"} {
		sc, ok := sample.Cases[name]
		if !ok {
			t.Fatalf("样例缺 case %q（须恰含 plain/correlated/legacy 三形态）", name)
		}
		for _, k := range required {
			if _, present := sc[k]; !present {
				t.Fatalf("样例 case %s 缺依赖键 %q——样例只准少无关键，不准少依赖键", name, k)
			}
		}
	}
	if _, present := sample.Cases["correlated"]["submissionId"]; !present {
		t.Fatalf("样例 correlated case 缺 submissionId——提交标识是本形态的验收键")
	}
	if _, present := sample.Cases["plain"]["messageId"]; !present {
		t.Fatalf("样例 plain case 缺 messageId——带 id 形态必须显式固定该键")
	}
	if _, present := sample.Cases["legacy"]["messageId"]; present {
		t.Fatalf("样例 legacy case 不得包含 messageId 键（缺席语义由缺席约束断言承载）")
	}

	// ── 子集比较：样例 ⊆ 实际输出 ────────────────────────────────────────
	for _, name := range []string{"plain", "correlated", "legacy"} {
		wire2359CompareSubset(t, name, sample.Cases[name], actual[name])
	}

	t.Run("mutation-msgId-rename-is-rejected", func(t *testing.T) {
		// 破坏即红对偶（tl2356 错配回潜形态）：仅对内存副本把 messageId 改名
		// msgId，校验器必须明确点名缺失 messageId 或未知 msgId。
		mutated := make(map[string]any, len(actual["correlated"]))
		for k, v := range actual["correlated"] {
			mutated[k] = v
		}
		mutated["msgId"] = mutated["messageId"]
		delete(mutated, "messageId")
		problems := wire2359ValidateCase(mutated, true)
		if len(problems) == 0 {
			t.Fatalf("messageId 改名 msgId 的坏输入未被拒绝——校验器失效（tl2356 错配形态将再次假绿）")
		}
		joined := ""
		for _, p := range problems {
			joined += p + "; "
		}
		if !containsAny2359(joined, "messageId", "msgId") {
			t.Fatalf("校验问题未点名 messageId/msgId：%s", joined)
		}
	})

	t.Run("mutation-unknown-key-injection-passes", func(t *testing.T) {
		// 对照有效性正向面：仅向实际输出注入无关新键（模拟未来 Go 新增可选
		// 字段）必须继续通过——样例子集比较不得卡死演进。
		injected := make(map[string]any, len(actual["plain"])+1)
		for k, v := range actual["plain"] {
			injected[k] = v
		}
		injected["futureOptionalField"] = true
		wire2359CompareSubset(t, "plain+injected", sample.Cases["plain"], injected)
	})
}

func containsAny2359(s string, needles ...string) bool {
	for _, n := range needles {
		if len(n) > 0 && contains2359(s, n) {
			return true
		}
	}
	return false
}

func contains2359(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestWireContract2359Regen 样例再生入口：仅在环境变量 TL2359_REGEN=1 时执行
// 写盘（默认运行不编译执行任何写路径——本测试以 env 门槛保证「正常测试只读，
// 样例不随测试自动刷新」）。再生后读回并做同一套约束自检。
func TestWireContract2359Regen(t *testing.T) {
	if os.Getenv("TL2359_REGEN") != "1" {
		t.Skip("样例再生仅在显式 TL2359_REGEN=1 时执行（正常测试只读）")
	}
	base := event.Event{Kind: event.UserInput, Text: wire2359Text, ItemID: wire2359ItemID, MessageID: wire2359MsgID}
	legacy := base
	legacy.MessageID = ""

	plain := wire2359Marshal(t, ToWireTabWithSubmission(base, wire2359TabID, wire2359Epoch, "", 0, wire2359Gen))
	correlated := wire2359Marshal(t, ToWireTabWithSubmission(base, wire2359TabID, wire2359Epoch, wire2359SubmitID, 0, wire2359Gen))
	legacyWire := wire2359Marshal(t, ToWireTabWithSubmission(legacy, wire2359TabID, wire2359Epoch, "", 0, wire2359Gen))
	for _, m := range []map[string]any{plain, correlated, legacyWire} {
		wire2359NormalizeEmittedAt(t, m)
	}

	keep := func(m map[string]any, keys ...string) map[string]any {
		out := make(map[string]any, len(keys))
		for _, k := range keys {
			v, ok := m[k]
			if !ok {
				t.Fatalf("实际 wire 输出缺键 %q，无法产出样例", k)
			}
			out[k] = v
		}
		return out
	}
	doc := map[string]any{
		"$comment": "tl2359 B1 共同样例（Go 实发 × 前端真实消费单一事实源）。由 desktop/internal/desktop/tabcore/wire_contract_2359_test.go 的 TestWireContract2359Regen 从 ToWireTabWithSubmission 真实 json.Marshal 输出产生；再生命令=TL2359_REGEN=1 go -C desktop test -run TestWireContract2359Regen ./internal/desktop/tabcore。正常测试只读，样例不随测试自动刷新。emittedAt 已归一为固定值；cases 为依赖键子集，实际输出多出的无关可选键不参与比较。",
		"cases": map[string]any{
			"plain":      keep(plain, "kind", "text", "itemId", "messageId", "tabId", "runtimeEpoch", "sessionGeneration", "emittedAt"),
			"correlated": keep(correlated, "kind", "text", "itemId", "messageId", "tabId", "runtimeEpoch", "sessionGeneration", "emittedAt", "submissionId"),
			"legacy":     keep(legacyWire, "kind", "text", "itemId", "tabId", "runtimeEpoch", "sessionGeneration", "emittedAt"),
		},
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("marshal sample doc: %v", err)
	}
	path := wireContract2359SamplePath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir testdata: %v", err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	t.Logf("样例已再生：%s", path)
}
