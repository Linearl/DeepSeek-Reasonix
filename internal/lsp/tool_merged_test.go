package lsp

// tl2178 破坏即红对偶（验收标准 2）：lsp 四个 action 各自经「聚合件新路径」
// 与「旧名弃用别名」两条路径执行，结果必须一致——
//   - 参数校验对偶：缺参/未知 action 的错误文案两条路径逐字节相等（校验逻辑
//     只在旧 posTool/diagTool——委托不复制即天然一致，本测试防退化）；
//   - 路由对偶：别名注入的 action 与聚合件直传的 action 落到同一实现路径
//     （用「configured-but-missing server」的 notInstalledError 同文案钉住，
//     无需真语言服务器，测试全绿不 SKIP）。
// lsp 返回纯文本（非 JSON），别名不做结果注入——deprecated 标注走别名描述，
// 由 TestLspAliasDescriptionsMarkDeprecated 钉住。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

func mergedTestManager(t *testing.T) *Manager {
	t.Helper()
	return NewManager(t.TempDir(), map[string]ServerSpec{
		"elixir": {Command: "no-such-elixir-ls-xyz", LanguageID: "elixir", Extensions: []string{".ex", ".exs"}, InstallHint: "mix archive.install"},
	})
}

func TestLspMergedActionsMatchAliases(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name      string
		action    string
		mergedArg string
		aliasArg  string
	}{
		{"definition", "definition", `{"action":"definition","file":"a.ex","line":1,"symbol":"foo"}`, `{"file":"a.ex","line":1,"symbol":"foo"}`},
		{"references", "references", `{"action":"references","file":"a.ex","line":1,"symbol":"foo"}`, `{"file":"a.ex","line":1,"symbol":"foo"}`},
		{"hover", "hover", `{"action":"hover","file":"a.ex","line":1,"symbol":"foo"}`, `{"file":"a.ex","line":1,"symbol":"foo"}`},
		{"diagnostics", "diagnostics", `{"action":"diagnostics","file":"a.ex"}`, `{"file":"a.ex"}`},
	} {
		// 路径 A：聚合件（带 action）。路径 B：旧名别名（不带 action，别名注入）。
		mA := mergedTestManager(t)
		outA, errA := NewLspTool(mA).Execute(ctx, json.RawMessage(tc.mergedArg))
		mB := mergedTestManager(t)
		var aliasTool tool.Tool
		switch tc.action {
		case "definition":
			aliasTool = Tools(mB)[1]
		case "references":
			aliasTool = Tools(mB)[2]
		case "hover":
			aliasTool = Tools(mB)[3]
		case "diagnostics":
			aliasTool = Tools(mB)[4]
		}
		if aliasTool == nil || aliasTool.Name() != "lsp_"+tc.action {
			t.Fatalf("%s: alias registry position wrong: %v", tc.name, aliasTool)
		}
		outB, errB := aliasTool.Execute(ctx, json.RawMessage(tc.aliasArg))

		// 错误面等价（configured-but-missing → 同一 notInstalledError 文案）。
		if (errA == nil) != (errB == nil) {
			t.Fatalf("%s: error presence diverged: %v vs %v", tc.name, errA, errB)
		}
		if errA != nil && errA.Error() != errB.Error() {
			t.Fatalf("%s: error text diverged (破坏即红对偶失败): %q vs %q", tc.name, errA, errB)
		}
		if errA == nil && outA != outB {
			t.Fatalf("%s: output diverged (破坏即红对偶失败): %q vs %q", tc.name, outA, outB)
		}
		if errA == nil && !strings.Contains(outA, "no-such-elixir-ls-xyz") {
			t.Fatalf("%s: expected the install-hint error mentioning the missing server, got %q", tc.name, outA)
		}
		if errA != nil && !errors.As(errA, new(*notInstalledError)) && !strings.Contains(errA.Error(), "no-such-elixir-ls-xyz") {
			t.Fatalf("%s: expected notInstalledError surface, got %v", tc.name, errA)
		}
	}
}

// TestLspMergedValidationEquivalence pins the arg-validation parity: the
// merged entry must refuse the same malformed inputs with the same text the
// old tools used (the validation lives in the old structs — this fails if
// anyone copies the checks into the merger).
func TestLspMergedValidationEquivalence(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		arg  string
		want string
	}{
		{"missing action", `{"file":"a.go","line":1,"symbol":"x"}`, "action is required"},
		{"unknown action", `{"action":"fenangle","file":"a.go"}`, `unknown action "fenangle"`},
		{"missing symbol", `{"action":"definition","file":"a.go","line":1}`, "file, line (>=1) and symbol are required"},
		{"missing diagnostics file", `{"action":"diagnostics"}`, "file is required"},
	} {
		m := mergedTestManager(t)
		_, err := NewLspTool(m).Execute(ctx, json.RawMessage(tc.arg))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error = %v, want containing %q", tc.name, err, tc.want)
		}
	}
}

// TestLspAliasDescriptionsMarkDeprecated pins the transition-window surface:
// the old names must describe themselves as deprecated aliases pointing at the
// merged entry (text results carry no injected marker — the description is the
// only model-visible hint).
func TestLspAliasDescriptionsMarkDeprecated(t *testing.T) {
	m := mergedTestManager(t)
	for _, tt := range Tools(m)[1:] {
		if !strings.Contains(tt.Description(), "Deprecated alias (tl2178)") || !strings.Contains(tt.Description(), "lsp(action=") {
			t.Fatalf("%s: description must mark the deprecation, got %q", tt.Name(), tt.Description())
		}
	}
}
