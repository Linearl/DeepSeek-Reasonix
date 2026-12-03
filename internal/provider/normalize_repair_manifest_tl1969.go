package provider

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// tl1969：NormalizeSession repair 幂等性门禁（清单 + AST 调用图闭包扫描 + 幂等 checker）。
//
// 背景：tl1785 的 projectionRepairDriftKeepVerdict（internal/agent/projection.go:910）
// 是三道结构门（corpus 存在 / pipeline 长度相等 / 分歧槽必须是 assistant 或 tool
// 角色），不是按规则枚举的白名单——「登记制」没有挂载点，repair 幂等性才是真靶面
// （tl1962 路径 7 活体：同一会话 686 次 repair、pre==post）。本文件把
// NormalizeSession（internal/agent/normalize.go:24 → NormalizeSessionMessages）
// 调用图闭包内的全部实现函数登记在册，三个方向共同把关：
//
//  1. 闭包普查（TestNormalizeRepairManifestCensus）：从 NormalizeSessionMessages
//     出发做包内 AST 调用图闭包，与 normalizeRepairManifest 双向差集断言——
//     新增 repair 实现函数（新规则）未登记 = 红；登记的函数被删/改名/改接线 = 红。
//     同时按函数锚 repair-write 位点数（selector 赋值 + interruptedToolResult
//     占位字面量）：既有函数体内新增或移除改写语句 = 红。
//  2. 幂等证据（TestNormalizeRepairRulesAreIdempotent）：每条规则至少一行
//     fixture，断言不动点契约 repair(repair(x)) == repair(x)，并要求第一遍
//     真改写（触发证据，防用例空转）；规则 ↔ 用例双向对齐（登记了规则没配
//     幂等用例 = 红）。
//  3. 破坏即红对偶：故意不幂等的伪规则必被 checker 识别；合成 fixture 包里
//     未登记的新 repair 函数必被扫描器扫出；扫描器/checker 被掏空时对偶用例
//     必红（防测试永绿）。
//
// 本门禁不改任何 repair 规则本身；规则修复归 tl1968 归因件。若某规则被坐实
// 不幂等：在 normalizeRepairManifest 里以 Idempotent=false 登记，对应幂等用例
// 自然跑红（已知红、候修复），不许 skip、不许删用例、不许改成恒绿。
//
// review checklist（新增/修改 repair 规则时的三步）单处维护在
// internal/agent/normalize.go 文件头，此处不重复正文。

// normalizeRepairEntry 登记 NormalizeSession 调用图闭包内的一个函数。
type normalizeRepairEntry struct {
	Func           string // 包内顶层函数名（闭包成员）
	Rule           string // 规则号（R1..R6）；纯判定/编排/共享子例程留空
	Kind           string // orchestration=编排 / rewrite=改写规则 / preserve=保序保留规则 / predicate=判定
	Trigger        string // 触发条件（浓缩版；全量三列表见交付报告）
	Mutates        string // 改写字段（浓缩版）
	Idempotent     bool   // 是否幂等；false 时幂等用例预期红（已知红候 tl1968）
	RepairWrites   int    // AST 锚：函数体内 selector 赋值 + interruptedToolResult 占位字面量 计数
	BehavioralCase bool   // 该规则必须在幂等表里有一行 rule 对应用例
}

// normalizeRepairManifest 是 NormalizeSession 调用图闭包的登记基线
// （20261203 全量枚举，扫描实证闭包成员与位点数，不抽样）。
var normalizeRepairManifest = []normalizeRepairEntry{
	{Func: "NormalizeSessionMessages", Rule: "", Kind: "orchestration",
		Trigger:    "每次 session load（internal/agent/session_load.go:427 经 NormalizeSession 进入）",
		Mutates:    "无自身改写（编排 attach→normalize，session 档固定 dropOrphanTools=false）",
		Idempotent: true, RepairWrites: 0, BehavioralCase: false},
	{Func: "attachStandaloneDecisionReceipts", Rule: "R1", Kind: "rewrite",
		Trigger:    "LocalOnly assistant 消息携带 DecisionReceipt 且前方存在非 LocalOnly assistant（短命收据编码迁移）",
		Mutates:    "收据 append 进目标 assistant.DecisionReceipts；丢弃该 LocalOnly 消息",
		Idempotent: true, RepairWrites: 1, BehavioralCase: true},
	{Func: "normalizeMessages", Rule: "R6", Kind: "preserve",
		Trigger:    "慢路径编排；session 档（dropOrphanTools=false）保留孤儿 tool / LocalOnly 消息（wire 档同函数体改为丢弃）",
		Mutates:    "m.ToolCalls ← 回填后结果（编排位）；保留语义本身=恒等",
		Idempotent: true, RepairWrites: 1, BehavioralCase: true},
	{Func: "tryNormalizeFastPath", Rule: "R5", Kind: "predicate",
		Trigger:    "无触发——well-formed 历史零分配直通（返回原 slice）",
		Mutates:    "无",
		Idempotent: true, RepairWrites: 0, BehavioralCase: true},
	{Func: "toolTurnWellFormed", Rule: "", Kind: "predicate",
		Trigger:    "快路径/慢路径共用判定：calls 与 results 数量相等、名字非空、id/name 逐位对齐",
		Mutates:    "无",
		Idempotent: true, RepairWrites: 0, BehavioralCase: false},
	{Func: "needsToolCallArgRepair", Rule: "", Kind: "predicate",
		Trigger:    "存在非空且 json 非法的 Arguments（R3 的触发判定）",
		Mutates:    "无",
		Idempotent: true, RepairWrites: 0, BehavioralCase: false},
	{Func: "repairToolCallArgs", Rule: "R3", Kind: "rewrite",
		Trigger:    "非空 Arguments 且 json 非法（#3953 半流式截断 args）",
		Mutates:    "ToolCalls[i].Arguments（copy-on-write）",
		Idempotent: true, RepairWrites: 2, BehavioralCase: true},
	{Func: "closeTruncatedJSON", Rule: "R3", Kind: "predicate",
		Trigger:    "R3 子例程：闭合成合法 JSON（仍非法则退化 \"{}\"）；纯函数",
		Mutates:    "无（返回新字符串）",
		Idempotent: true, RepairWrites: 0, BehavioralCase: false},
	{Func: "pairToolResults", Rule: "", Kind: "rewrite",
		Trigger:    "wire 档专用（dropOrphanTools=true 分支）：逐 call 配结果、缺者补占位；session 档运行期不触达，因函数体被闭包静态引用而在册",
		Mutates:    "结果消息的 ToolCallID/Name 重钉；追加 interruptedToolResult 占位（2 处）",
		Idempotent: true, RepairWrites: 5, BehavioralCase: false},
	{Func: "sessionToolResults", Rule: "R4", Kind: "rewrite",
		Trigger:    "assistant 带未应答 tool_call（中断轮）——只补占位，不丢不改已有结果",
		Mutates:    "追加 Message{Role:tool, Content:interruptedToolResult} 占位（2 处）",
		Idempotent: true, RepairWrites: 2, BehavioralCase: true},
	{Func: "backfillToolCallNames", Rule: "R2", Kind: "rewrite",
		Trigger:    "ToolCalls[k].Name == \"\"（#4727 旧会话），从 tool 结果按 id（idDistinct 成立）否则按位置取名",
		Mutates:    "ToolCalls[k].Name（copy-on-write；无源可取保持空=不动点）",
		Idempotent: true, RepairWrites: 2, BehavioralCase: true},
	{Func: "idDistinct", Rule: "", Kind: "predicate",
		Trigger:    "判定 id 键控配对是否安全（全部非空且批内唯一）",
		Mutates:    "无",
		Idempotent: true, RepairWrites: 0, BehavioralCase: false},
}

// scanNormalizeRepairClosure 解析 dir（go test 时即本包目录）下全部非测试 .go
// 文件，计算从 NormalizeSessionMessages 出发、限定包内顶层函数的调用图闭包，
// 返回 闭包成员 → repair-write 位点数。
//
// 名字解析口径：调用边按「被调名 == 包内顶层函数名」匹配（Ident 直呼与
// SelectorExpr 尾名都算）。方法调用撞名只会把无关函数多拉进闭包（过近似），
// 缺登记而红，不会漏登记而绿——fail-closed 方向安全。子目录（anthropic/、
// openai/、responses/ 等子包）不递归：session 归一化闭包不触达 wire 面。
func scanNormalizeRepairClosure(dir string) (map[string]int, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read dir %s: %w", dir, err)
	}
	funcs := map[string]*ast.FuncDecl{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s: %w", e.Name(), parseErr)
		}
		for _, decl := range file.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Body != nil {
				funcs[fd.Name.Name] = fd
			}
		}
	}
	calls := map[string][]string{}
	writes := map[string]int{}
	for name, fd := range funcs {
		fn := name
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				switch fun := node.Fun.(type) {
				case *ast.Ident:
					calls[fn] = append(calls[fn], fun.Name)
				case *ast.SelectorExpr:
					calls[fn] = append(calls[fn], fun.Sel.Name)
				}
			case *ast.AssignStmt:
				if node.Tok != token.ASSIGN {
					return true
				}
				for _, lhs := range node.Lhs {
					if _, isSel := lhs.(*ast.SelectorExpr); isSel {
						writes[fn]++
					}
				}
			case *ast.CompositeLit:
				typeID, isIdent := node.Type.(*ast.Ident)
				if !isIdent || typeID.Name != "Message" {
					return true
				}
				for _, elt := range node.Elts {
					kv, isKV := elt.(*ast.KeyValueExpr)
					if !isKV {
						continue
					}
					keyID, keyOK := kv.Key.(*ast.Ident)
					valID, valOK := kv.Value.(*ast.Ident)
					if keyOK && valOK && keyID.Name == "Content" && valID.Name == "interruptedToolResult" {
						writes[fn]++
					}
				}
			}
			return true
		})
	}
	const entry = "NormalizeSessionMessages"
	closure := map[string]int{}
	queue := []string{entry}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if _, seen := closure[name]; seen {
			continue
		}
		if _, defined := funcs[name]; !defined {
			continue // 标准库/外部/方法撞名：不入闭包
		}
		closure[name] = writes[name]
		queue = append(queue, calls[name]...)
	}
	return closure, nil
}

// NormalizeRepairIdempotencyViolations 对任意 repair 函数断言不动点契约
// repair(repair(x)) == repair(x)，返回违规描述（空切片=幂等）。
// 导出给 tl1968 归因件复用：喂候选输入与候选规则即可验证最小触发。
func NormalizeRepairIdempotencyViolations(name string, in []Message, repair func([]Message) []Message) []string {
	if repair == nil {
		return []string{name + ": repair 函数为 nil"}
	}
	once := repair(in)
	twice := repair(once)
	var violations []string
	if !reflect.DeepEqual(once, twice) {
		violations = append(violations, fmt.Sprintf(
			"%s: repair(repair(x)) != repair(x)（第一遍得 %d 条，第二遍得 %d 条——第二遍仍在改写）",
			name, len(once), len(twice)))
	}
	return violations
}
