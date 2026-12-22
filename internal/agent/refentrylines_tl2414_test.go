package agent

// tl2414 验收套件：①条目行不进标题/摘要来源（来源层+摘要消费点集成，标题
// 消费点集成在 tabcore）②A30 对偶 {N} 正文不误伤 ③破坏即红=两处接线临时
// 移除用例变红 ④守护=TestReferenceEntryLocaleSkeletonsInSync 钉模板漂移。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// a30StrippedMessage 复刻 tl2409 批A A30 场景经 StripReferencedContextPrefix
// 剥除引用块后的取材实况形态（input_test.go 同款输入剥后结果）：条目行直接
// 开头，正文含句中 {N}。
const a30StrippedMessage = "{1} [会话指针] 会话「联网调研1」（contact_id: sc_1; topic_id: topic_1）——如需内容请自行用 session_hub 的 tail 动作读取。\n" +
	"{2} 项目 Global 的分组「1.常用」\n" +
	"\n" +
	"关于压缩问题，你可以去找一下 {1}，另外 {2} 里也有相关讨论。再回看 {1}。"

const a30BodyOnly = "关于压缩问题，你可以去找一下 {1}，另外 {2} 里也有相关讨论。再回看 {1}。"

// TestStripNumberedReferenceEntryLinesRemovesEntryLines 验收①：条目行文本从
// 来源中消失，正文逐字节保留（仅移除条目行本身；残留的前导空行由消费方
// TrimSpace 处理，函数保持字节级确定性）。
func TestStripNumberedReferenceEntryLinesRemovesEntryLines(t *testing.T) {
	got := StripNumberedReferenceEntryLines(a30StrippedMessage)
	want := "\n" + a30BodyOnly
	if got != want {
		t.Fatalf("strip mismatch:\n got=%q\nwant=%q", got, want)
	}
	if strings.Contains(got, "会话指针") || strings.Contains(got, "会话「联网调研1」") {
		t.Fatalf("entry line text leaked into title/preview source: %q", got)
	}
	if strings.Contains(got, "分组「1.常用」") {
		t.Fatalf("topic-group entry line leaked into title/preview source: %q", got)
	}
}

// TestStripNumberedReferenceEntryLinesKeepsBodyPlaceholders 验收②（A30 对偶）：
// 含 {N} 的正文句不误伤。
func TestStripNumberedReferenceEntryLinesKeepsBodyPlaceholders(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "句中 {N} 逐字保留",
			in:   "先看 {1} 再看 {2}，最后回看 {10}。",
			want: "先看 {1} 再看 {2}，最后回看 {10}。",
		},
		{
			name: "正文整行以 {N} 开头但非条目模板形态（保留）",
			in:   "{1} 是本次引用的编号\n正文继续",
			want: "{1} 是本次引用的编号\n正文继续",
		},
		{
			name: "正文里的裸「项目 xx」句（无编号前缀、无模板结构，保留）",
			in:   "项目 计划（草案）今天讨论\n{1} [会话指针] 会话「x」（contact_id: c; topic_id: t）——如需内容请自行用 session_hub 的 tail 动作读取。\nok",
			want: "项目 计划（草案）今天讨论\nok",
		},
		{
			name: "纯条目消息剥成空（tail-first 跳过该轮、标题判空跳过）",
			in:   "{1} [会话指针] 会话「x」（contact_id: c; topic_id: t）——如需内容请自行用 session_hub 的 tail 动作读取。",
			want: "",
		},
		{
			name: "无条目特征文本原样返回（快路径）",
			in:   "普通正文，没有任何引用。\n第二行",
			want: "普通正文，没有任何引用。\n第二行",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripNumberedReferenceEntryLines(tc.in); got != tc.want {
				t.Fatalf("got=%q want=%q", got, tc.want)
			}
		})
	}
}

// TestIsNumberedReferenceEntryLineThreeLocales：三语模板逐形态表驱动（{var}
// 填样例值）；projectNoRoot 裸形态显式反向钉（不识别=宁漏勿误）。
func TestIsNumberedReferenceEntryLineThreeLocales(t *testing.T) {
	pointerTail := "——如需内容请自行用 session_hub 的 tail 动作读取。"
	cases := []struct {
		name string
		line string
		want bool
	}{
		// zh-CN
		{"zh 会话指针带 topic", "{1} [会话指针] 会话「s1」（contact_id: sc_1；topic_id: t_1）" + pointerTail, true},
		{"zh 会话指针无 topic", "{2} [会话指针] 会话「s2」（contact_id: sc_2）" + pointerTail, true},
		{"zh 分组带项目", "{3} 项目 Global 的分组「1.常用」", true},
		{"zh 分组无项目", "{4} 分组「1.常用」", true},
		{"zh 项目带 root", "{5} 项目 Demo（D:\\work\\demo）", true},
		{"zh 项目分组", "{6} 项目分组「1.常用」", true},
		{"zh 项目无 root 裸形态（正文不可区分，不识别）", "{7} 项目 Demo", false},
		// zh-TW
		{"tw 會話指標", "{1} [會話指標] 會話「s1」（contact_id: sc_1；topic_id: t_1）——如需內容請自行用 session_hub 的 tail 動作讀取。", true},
		{"tw 專案分組帶專案", "{2} 專案 Global 的分組「1.常用」", true},
		{"tw 分組無專案", "{3} 分組「1.常用」", true},
		{"tw 專案帶 root", "{4} 專案 Demo（D:\\work）", true},
		{"tw 專案分組", "{5} 專案分組「1.常用」", true},
		// en
		{"en session pointer", `{1} [Session pointer] Session "s1" (contact_id: sc_1; topic_id: t_1) — if you need its content, read it yourself via the session_hub tail action.`, true},
		{"en group of project", `{2} Group "g1" of project Demo`, true},
		{"en group bare", `{3} Group "g1"`, true},
		{"en project with root", `{4} Project Demo (D:\work)`, true},
		{"en project group", `{5} Project group "g1"`, true},
		{"en project bare（不识别）", `{6} Project Demo`, false},
		// 裸行（无编号前缀）：只认会话指针强前缀
		{"裸会话指针行（回退形态，识别）", "[会话指针] 会话「s」（contact_id: c）" + pointerTail, true},
		{"裸 en pointer", `[Session pointer] Session "s" (contact_id: c) — note`, true},
		{"裸分组行（无前缀不识别）", "分组「1.常用」", false},
		// 负例：正文形态
		{"句中 {N} 不是行", "先看 {1} 再说", false},
		{"正文项目计划行", "{1} 项目 计划（草案）", false},
		{"空行", "   ", false},
		{"纯文本", "普通正文", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNumberedReferenceEntryLine(tc.line); got != tc.want {
				t.Fatalf("IsNumberedReferenceEntryLine(%q) = %v, want %v", tc.line, got, tc.want)
			}
		})
	}
}

// TestSessionPreviewFromMessagesExcludesEntryLines 验收①摘要消费点集成 +
// 破坏即红锚：移除 sessionPreviewNoiseless 的排除调用 → 本用例变红。
func TestSessionPreviewFromMessagesExcludesEntryLines(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: "更早的一轮"},
		{Role: provider.RoleAssistant, Content: "回答"},
		{Role: provider.RoleUser, Content: a30StrippedMessage},
	}
	preview, turns := SessionPreviewFromMessages(msgs)
	if turns != 2 {
		t.Fatalf("turns = %d, want 2", turns)
	}
	if strings.Contains(preview, "会话指针") || strings.Contains(preview, "会话「联网调研1」") || strings.Contains(preview, "分组「1.常用」") {
		t.Fatalf("preview mixed in numbered entry line text: %q", preview)
	}
	if !strings.Contains(preview, "关于压缩问题") {
		t.Fatalf("preview lost the user prose: %q", preview)
	}
	if !strings.Contains(preview, "{1}") || !strings.Contains(preview, "{2}") {
		t.Fatalf("preview must keep body {N} placeholders verbatim: %q", preview)
	}

	// hover 摘录同源过滤。
	excerpts := SessionRecentExcerptsFromMessages(msgs, 8)
	if len(excerpts) != 2 {
		t.Fatalf("excerpts len = %d, want 2", len(excerpts))
	}
	for _, ex := range excerpts {
		if strings.Contains(ex, "会话指针") || strings.Contains(ex, "分组「1.常用」") {
			t.Fatalf("excerpt mixed in entry line text: %q", ex)
		}
	}

	// 纯条目消息（无正文）→ 噪声轮，tail-first 跳过到更早一轮。
	entryOnly := []provider.Message{
		{Role: provider.RoleUser, Content: "早轮正文"},
		{Role: provider.RoleUser, Content: "{1} [会话指针] 会话「x」（contact_id: c; topic_id: t）——如需内容请自行用 session_hub 的 tail 动作读取。"},
	}
	preview2, turns2 := SessionPreviewFromMessages(entryOnly)
	if turns2 != 2 {
		t.Fatalf("turns2 = %d, want 2", turns2)
	}
	if preview2 != "早轮正文" {
		t.Fatalf("entry-only turn must fall through to older turn, got %q", preview2)
	}
}

// localeSkeletonPrefixes：识别规则认可的模板骨架前缀集合（与
// refentrylines.go 各分支一一对应）。守护测试据此断言 locales 模板未漂移。
var localeSkeletonPrefixes = []string{
	"[会话指针]", "[會話指標]", "[Session pointer]",
	"项目分组「", "專案分組「", `Project group "`,
	"分组「", "分組「", `Group "`,
	"项目 ", "專案 ", "Project ",
}

// TestReferenceEntryLocaleSkeletonsInSync 守护（防漂移）：读 locales 三语
// 源文件，九键仍在且模板固定前缀被识别规则覆盖；模板改而 Go 清单未跟即红。
// locale 文件缺失 = t.Fatal（禁静默 SKIP）。
func TestReferenceEntryLocaleSkeletonsInSync(t *testing.T) {
	files := map[string]string{
		"zh":    filepath.Join("..", "..", "desktop", "frontend", "src", "locales", "zh.ts"),
		"zh-TW": filepath.Join("..", "..", "desktop", "frontend", "src", "locales", "zh-TW.ts"),
		"en":    filepath.Join("..", "..", "desktop", "frontend", "src", "locales", "en.ts"),
	}
	for tag, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("locale file %s unreadable (guard cannot run silently): %v", path, err)
		}
		content := string(b)
		for _, key := range []string{
			"composer.sessionPointerEntry",
			"composer.sessionPointerEntryNoTopic",
			"composer.sessionPointerEntryNoContact",
			"composer.sessionPointerEntryUnverified",
			"composer.referenceEntryTopicGroup",
			"composer.referenceEntryTopicGroupNoProject",
			"composer.referenceEntryProject",
			"composer.referenceEntryProjectNoRoot",
			"composer.referenceEntryProjectGroup",
		} {
			quoted := `"` + key + `":`
			idx := strings.Index(content, quoted)
			if idx < 0 {
				t.Fatalf("locale %s: template key %q vanished; tl2414 skeleton guard must be updated", tag, key)
			}
			rest := strings.TrimLeft(content[idx+len(quoted):], " \t")
			value, ok := scanTSStringLiteral(rest)
			if !ok {
				t.Fatalf("locale %s: template %q value unterminated", tag, key)
			}
			if !strings.Contains(value, "{") {
				t.Fatalf("locale %s: template %q lost its placeholder (got %q)", tag, key, value)
			}
			prefix := tsUnescape(value[:strings.Index(value, "{")])
			if !skeletonPrefixRecognized(prefix) {
				t.Fatalf("locale %s: template %q fixed prefix %q is not covered by the tl2414 skeleton set — entry-line exclusion will silently miss it", tag, key, prefix)
			}
		}
	}
}

// skeletonPrefixRecognized：模板固定文案前缀（到首个 { 之前）是否被识别
// 规则的某个前缀分支覆盖。
func skeletonPrefixRecognized(prefix string) bool {
	for _, p := range localeSkeletonPrefixes {
		if strings.HasPrefix(prefix, p) {
			return true
		}
	}
	return false
}

// scanTSStringLiteral：扫描一个 TS 字符串字面量（转义感知）；模板值内含
// 转义引号（en 的 Session "{title}"），朴素找下一个 `"` 会提前截断。
func scanTSStringLiteral(s string) (string, bool) {
	if len(s) == 0 || s[0] != '"' {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return s[1:i], true
		}
	}
	return "", false
}

// tsUnescape：模板前缀比对用 mini 反转义——只解 `\"` `\\` `\'`，其余转义
// 序列模板中不存在，保留原样（locale 文件改动引入新转义时守护红提醒）。
func tsUnescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '"', '\'', '\\':
				b.WriteByte(s[i+1])
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
