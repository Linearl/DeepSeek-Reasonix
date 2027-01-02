package serve

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"testing"

	"reasonix/internal/provider"
)

// tl2660 逐项编码/完整数组拆分的定向测试：增量与仅游标路径不再构造用不到的
// 完整数组体，而全量响应的 wire 字节、逐项序列与拆分前逐字节一致。

// tl2660Msgs 覆盖编码器的每个转义分支：换行/引号/反斜杠/HTML 转义/中文/emoji、
// reasoning、tool 行、toolCalls 参数中的嵌套 JSON 引号、notice 行——正是
// strings.Builder 拼接与 json.Marshal 最容易分叉的输入。
func tl2660Msgs() []historyMessage {
	return []historyMessage{
		{Role: "user", Content: "line1\nline2 \"quoted\" \\backslash <html> & amp 汉字🙂\t"},
		{Role: "assistant", Content: "answer", Reasoning: "推理\"引号\"\n换行"},
		{Role: "tool", ToolCallID: "call_1", ToolName: "bash", Content: "ok\n"},
		{Role: "assistant", ToolCalls: []historyToolCall{
			{ID: "call_1", Name: "bash", Arguments: `{"cmd":"ls -la \"dir\"","n":1}`},
		}},
		{Role: "notice", Content: "↪ steer 文本"},
	}
}

// TestTL2660ArrayBodyEqualsJsonMarshal 钉住拆分后的等价契约：逐项编码拼接出的
// 数组体与 json.Marshal(msgs) 逐字节一致，每个逐项字节与其元素编码一致——
// 全量响应、增量 envelope 与游标链吃到的仍是同一份编码。空列表回 "[]"（生产
// 路径 historyMessages 恒返回非 nil，nil 切片的 json.Marshal("null") 分支不可达）。
func TestTL2660ArrayBodyEqualsJsonMarshal(t *testing.T) {
	for _, msgs := range [][]historyMessage{{}, tl2660Msgs()} {
		items, err := marshalHistoryItems(msgs)
		if err != nil {
			t.Fatalf("marshalHistoryItems: %v", err)
		}
		if len(items) != len(msgs) {
			t.Fatalf("items = %d, want %d", len(items), len(msgs))
		}
		want, wantErr := json.Marshal(msgs)
		if wantErr != nil {
			t.Fatalf("json.Marshal(msgs): %v", wantErr)
		}
		if body := historyArrayBody(items); !bytes.Equal(body, want) {
			t.Fatalf("array body drifted from json.Marshal: %.120s != %.120s", body, want)
		}
		for i := range msgs {
			item, itemErr := json.Marshal(&msgs[i])
			if itemErr != nil {
				t.Fatalf("json.Marshal(item %d): %v", i, itemErr)
			}
			if !bytes.Equal(items[i], item) {
				t.Fatalf("item %d drifted: %.120s != %.120s", i, items[i], item)
			}
		}
	}
}

// TestTL2660FullBodyByteIdentityEndToEnd 全量 HTTP 路径的 wire 字节回归：响应体
// 必须仍是逐项编码拼出的那个数组（与拆分前 byte-identical），且和同一渲染列表的
// json.Marshal 一致。转义字符/工具行在真实渲染管线上复验。
func TestTL2660FullBodyByteIdentityEndToEnd(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "带\"引号\"与\n换行的提问"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "回答 <tag> & 中文", ReasoningContent: "推理"})
	f.sess.Add(provider.Message{Role: provider.RoleTool, Name: "bash", ToolCallID: "call_9", Content: "tool\toutput"})

	msgs := historyMessages(f.sess.Snapshot())
	_, _, body := f.get(t, "/history", nil)
	items, err := marshalHistoryItems(msgs)
	if err != nil {
		t.Fatalf("marshalHistoryItems: %v", err)
	}
	if !bytes.Equal([]byte(body), historyArrayBody(items)) {
		t.Fatal("full response body != historyArrayBody(items) — 拼接契约破坏")
	}
	want, _ := json.Marshal(msgs)
	if !bytes.Equal([]byte(body), want) {
		t.Fatalf("full response body != json.Marshal(msgs): %.160s != %.160s", body, want)
	}
}

// TestTL2660DeltaTailEqualsConcatenatedFull 派单要求的破坏即红对偶：跳过拼接后，
// 增量响应的最终消息序列与「拼接版全量数组」的对应尾巴逐项等价——delta items
// [since:] 必须逐字节等于全量 items [since:]（同一份逐项编码，不存在第二份）。
func TestTL2660DeltaTailEqualsConcatenatedFull(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q1"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a1 \"quoted\""})

	cursor := f.requestCursor(t)
	since, prefix := cursorParts(t, cursor)

	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q2 <html>"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a2\nsecond line"})

	_, _, body := f.get(t, "/history?since="+strconv.Itoa(since)+"&prefix="+prefix, nil)
	env := deltaEnvelope(t, body)
	if env.Reset {
		t.Fatal("valid cursor answered reset=true")
	}

	msgs := historyMessages(f.sess.Snapshot())
	items, err := marshalHistoryItems(msgs)
	if err != nil {
		t.Fatalf("marshalHistoryItems: %v", err)
	}
	if since+len(env.Messages) != len(items) {
		t.Fatalf("tail length %d + since %d != full %d", len(env.Messages), since, len(items))
	}
	for i, raw := range env.Messages {
		if string(raw) != string(items[since+i]) {
			t.Fatalf("delta item %d != concatenated full item %d: %.120s != %.120s", i, since+i, raw, items[since+i])
		}
	}
}

// TestTL2660DeltaPathsSkipArrayBody 可计数证据（验收 A「确认无用拼接消失」）：
// AST 扫 history_delta.go——writeHistoryDelta / historyCursorFor 体内不得引用
// historyArrayBody，marshalHistoryItems 体内不得再出现 strings.Builder 拼接；
// 拼接只允许活在 historyArrayBody 体内（本体守卫防扫描空转）。任何一条路径
// 重新把用不到的完整数组拼回来即红。
func TestTL2660DeltaPathsSkipArrayBody(t *testing.T) {
	src, err := os.ReadFile("history_delta.go")
	if err != nil {
		t.Fatalf("read history_delta.go: %v", err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "history_delta.go", src, 0)
	if err != nil {
		t.Fatalf("parse history_delta.go: %v", err)
	}

	usesBuilder := func(fn *ast.FuncDecl) bool {
		found := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.SelectorExpr:
				// var buf strings.Builder 的类型引用与 buf.WriteByte 的方法调用
				// 都是 SelectorExpr（裸调用才是 Ident），两形态一并覆盖。
				if v.Sel.Name == "Builder" || v.Sel.Name == "Grow" ||
					v.Sel.Name == "WriteByte" || v.Sel.Name == "WriteString" {
					found = true
				}
			}
			return true
		})
		return found
	}
	callsArrayBody := func(fn *ast.FuncDecl) bool {
		found := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "historyArrayBody" {
					found = true
				}
			}
			return true
		})
		return found
	}

	fns := map[string]*ast.FuncDecl{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		fns[fn.Name.Name] = fn
	}

	for _, name := range []string{"writeHistoryDelta", "historyCursorFor"} {
		fn, ok := fns[name]
		if !ok {
			t.Fatalf("func %s not found in history_delta.go — guard read the wrong file", name)
		}
		if callsArrayBody(fn) {
			t.Errorf("%s still builds the full-array body (historyArrayBody call) — tl2660 拼接回归", name)
		}
	}
	if fn := fns["marshalHistoryItems"]; fn == nil {
		t.Fatal("func marshalHistoryItems not found in history_delta.go")
	} else if usesBuilder(fn) {
		t.Error("marshalHistoryItems still concatenates (strings.Builder/Grow/WriteByte) — tl2660 拼接回归")
	}
	arrayBodyFn, ok := fns["historyArrayBody"]
	if !ok {
		t.Fatal("func historyArrayBody not found in history_delta.go — the split target vanished")
	}
	if !usesBuilder(arrayBodyFn) {
		t.Fatal("historyArrayBody has no concatenation — the guard saw nothing; scan is vacuous")
	}
}
