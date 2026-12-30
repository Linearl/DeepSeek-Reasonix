package config

import (
	"strings"
	"testing"
)

// tl2596 — 草稿优化改写风格（experimental_draft_rewrite_style）配置面。
// 任务书锚点：默认（空/缺省）=逐字沿用 tl1024 现行提示词与请求拼装；非法值
// 回退默认；内部标识与译名分离（id 稳定英文，译名在桌面三语）。

func TestNormalizeDraftRewriteStyle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{DraftRewriteStyleLaurenTan, DraftRewriteStyleLaurenTan},
		{DraftRewriteStylePeterSteinberger, DraftRewriteStylePeterSteinberger},
		{DraftRewriteStyleMattPocock, DraftRewriteStyleMattPocock},
		{"  " + DraftRewriteStyleMattPocock + "  ", DraftRewriteStyleMattPocock},
		// 非法值一律折回默认：旧风格候选、大小写变体、前缀相似值、手写垃圾。
		{"garry_tan", ""},
		{"Lauren_Tan", ""},
		{"POTETO", ""},
		{"peter", ""},
		{"default", ""},
		{"\tgarbage\n", ""},
	}
	for _, tc := range cases {
		if got := NormalizeDraftRewriteStyle(tc.in); got != tc.want {
			t.Fatalf("NormalizeDraftRewriteStyle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// 合法 id 带首尾空白：Trim 后放行。
	if got := NormalizeDraftRewriteStyle("\tlauren_tan\n"); got != DraftRewriteStyleLaurenTan {
		t.Fatalf("NormalizeDraftRewriteStyle whitespace-trimmed legal id = %q, want lauren_tan", got)
	}
}

func TestSetExperimentalDraftRewriteStyle(t *testing.T) {
	c := Default()

	// 合法值逐一落盘。
	for _, style := range []string{DraftRewriteStyleLaurenTan, DraftRewriteStylePeterSteinberger, DraftRewriteStyleMattPocock} {
		if err := c.SetExperimentalDraftRewriteStyle(style); err != nil {
			t.Fatalf("SetExperimentalDraftRewriteStyle(%q): %v", style, err)
		}
		if c.Agent.ExperimentalDraftRewriteStyle != style {
			t.Fatalf("style = %q, want %q", c.Agent.ExperimentalDraftRewriteStyle, style)
		}
	}

	// 默认（空串）合法且可切回——切回默认不得残留上一风格。
	if err := c.SetExperimentalDraftRewriteStyle(DraftRewriteStyleDefault); err != nil {
		t.Fatalf("SetExperimentalDraftRewriteStyle(\"\"): %v", err)
	}
	if c.Agent.ExperimentalDraftRewriteStyle != "" {
		t.Fatalf("switching back to default must clear the field, got %q", c.Agent.ExperimentalDraftRewriteStyle)
	}

	// 非法值拒绝且字段保持原值（不静默改写用户配置）。
	c.Agent.ExperimentalDraftRewriteStyle = DraftRewriteStyleLaurenTan
	if err := c.SetExperimentalDraftRewriteStyle("garry_tan"); err == nil {
		t.Fatal("unknown style must be rejected by the setter")
	}
	if c.Agent.ExperimentalDraftRewriteStyle != DraftRewriteStyleLaurenTan {
		t.Fatalf("a rejected style must leave the field unchanged, got %q", c.Agent.ExperimentalDraftRewriteStyle)
	}
}

// 默认配置的渲染必须携带该键（显式渲染；omit-on-empty 会把已存非默认风格在
// 下次渲染时静默弹回默认——81/123 丢档教训的字符串版）。
func TestRenderTOMLCarriesDraftRewriteStyle(t *testing.T) {
	def := Default()
	defRender := RenderTOML(def)
	if !strings.Contains(defRender, `experimental_draft_rewrite_style = ""`) {
		t.Fatalf("default config render must pin the style key to empty, got:\n%s", defRender)
	}

	set := Default()
	set.Agent.ExperimentalDraftRewriteStyle = DraftRewriteStyleLaurenTan
	setRender := RenderTOML(set)
	if !strings.Contains(setRender, `experimental_draft_rewrite_style = "lauren_tan"`) {
		t.Fatalf("set config render must quote the style value, got:\n%s", setRender)
	}
}

// 落账门禁正向钉：新键必须在 Config 树上且被三表登记覆盖（本键登记在
// labFeatureTiers 的 draftRewriteStyle 条目）。删字段或删登记任一，这里先红。
func TestDraftRewriteStyleKeyLedgered(t *testing.T) {
	keys := collectExperimentalTOMLKeys(Default())
	found := false
	for _, k := range keys {
		if k == "experimental_draft_rewrite_style" {
			found = true
		}
	}
	if !found {
		t.Fatal("experimental_draft_rewrite_style disappeared from the Config tree (tl2596 key retired without a ledger update?)")
	}
	if missing := unregisteredExperimentalKeys([]string{"experimental_draft_rewrite_style"}); len(missing) != 0 {
		t.Fatalf("experimental_draft_rewrite_style is not covered by any ledger: %v", missing)
	}
}
