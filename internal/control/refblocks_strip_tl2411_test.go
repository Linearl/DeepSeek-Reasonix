package control

import (
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

// refBlockSample builds the exact on-the-wire shape controller.ResolveRefs
// produces for one @-reference block (appendRefBlock in refs.go):
// "<tag attr>\nBODY\n</tag>", joined by "\n\n", with the preamble ahead.
func refBlockSample(tag, attr, body string) string {
	return "<" + tag + " " + attr + ">\n" + body + "\n</" + tag + ">"
}

func refPreamble(blocks ...string) string {
	return "Referenced context:\n\n" + strings.Join(blocks, "\n\n")
}

// A3: interleaved sequences in the shapes real transcripts carry
// (path-instructions leading the file blocks is the docs/AGENTS.md shape).
func TestStripReferencedContextPrefixInterleaved(t *testing.T) {
	cases := []struct {
		name   string
		blocks []string
	}{
		{
			name: "path-instructions then two files",
			blocks: []string{
				refBlockSample("path-instructions", `target="docs/AGENTS.md"`, "Follow the instructions in AGENTS.md"),
				refBlockSample("file", `path="a.md"`, "A content"),
				refBlockSample("file", `path="b.md"`, "B content"),
			},
		},
		{
			name: "audio then file",
			blocks: []string{
				refBlockSample("audio", `path="note.mp3"`, "[audio attachment]"),
				refBlockSample("file", `path="notes.md"`, "notes body"),
			},
		},
		{
			name: "video then image",
			blocks: []string{
				refBlockSample("video", `path="clip.mp4"`, "[video attachment]"),
				refBlockSample("image", `path="frame.png"`, "[image attachment]"),
			},
		},
		{
			name: "three images",
			blocks: []string{
				refBlockSample("image", `path="1.png"`, "[image 1]"),
				refBlockSample("image", `path="2.png"`, "[image 2]"),
				refBlockSample("image", `path="3.png"`, "[image 3]"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := refPreamble(tc.blocks...) + "\n\n用户的正文"
			got := StripReferencedContextPrefix(input)
			if got != "用户的正文" {
				t.Fatalf("got %q, want %q", got, "用户的正文")
			}
		})
	}
}

// A5: the strip must not widen. No preamble = byte-identical return
// (whitespace included); an unknown tag or plain text after the preamble is
// preserved as the user's own words.
func TestStripReferencedContextPrefixNoFalseStrip(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "no preamble returns as-is including whitespace",
			input: "  前导空白\n正文 <file path=\"x\">字样不算块</file>\n尾随  ",
			want:  "  前导空白\n正文 <file path=\"x\">字样不算块</file>\n尾随  ",
		},
		{
			name:  "unknown tag after preamble preserved",
			input: "Referenced context:\n\n<div class=\"x\">html</div>\n\n正文",
			want:  "<div class=\"x\">html</div>\n\n正文",
		},
		{
			name:  "plain text after preamble preserved",
			input: "Referenced context:\n\n这是普通文本不是块",
			want:  "这是普通文本不是块",
		},
		{
			name:  "user text mentioning a closing tag survives when body holds one",
			input: refPreamble(refBlockSample("image", `path="shot.png"`, "[image]")) + "\n\n正文讨论 </file> 字样",
			want:  "正文讨论 </file> 字样",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := StripReferencedContextPrefix(tc.input)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Task-brief check item 1 (B6 counterpart): the referenced file's body itself
// contains a line "</file>" (e.g. a docs page quoting markup). Picking the
// FIRST closing tag truncates early and leaks the rest of the body as user
// text. The real closing tag is the one followed by the "\n\n" seam or end of
// message.
func TestStripReferencedContextPrefixClosingTagInsideBody(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "bare closing tag inside body",
			input: refPreamble(refBlockSample("file", `path="doc.md"`, "示例代码：\n</file>\n后续说明")) + "\n\n用户的正文",
			want:  "用户的正文",
		},
		{
			name: "bare closing tag in first of two file blocks",
			input: refPreamble(
				refBlockSample("file", `path="a.md"`, "A1\n</file>\nA2"),
				refBlockSample("file", `path="b.md"`, "B body"),
			) + "\n\n用户的正文",
			want: "用户的正文",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := StripReferencedContextPrefix(tc.input)
			if got != tc.want {
				t.Fatalf("got %q, want %q — early truncation leaked referenced content", got, tc.want)
			}
		})
	}
}

// Task-brief check item 2 (title material): agent.UserMessageText prefers
// RawContent, so fresh sessions are unaffected. Raw-less turns (legacy/
// migrated records) fall back through UserPreviewText and DO carry the
// reference blocks into the title pipeline input — downstream
// StripReferencedContextPrefix (tabcore/types.go topic-title basis) must
// remove them; before this fix audio/video/path-instructions leaked.
func TestTitleMaterialChainStripsReferenceBlocks(t *testing.T) {
	body := refPreamble(
		refBlockSample("path-instructions", `target="docs/AGENTS.md"`, strings.Repeat("Long English document text. ", 200)),
	) + "\n\n总结这份文档的要点"

	rawless := provider.Message{Role: provider.RoleUser, Content: body}
	gotRawless := agent.UserMessageText(rawless)
	if !strings.Contains(gotRawless, "<path-instructions") {
		t.Fatalf("expected the raw-less fallback to carry the reference block into the title pipeline input (that is the leak under reproduction), got %q", gotRawless)
	}

	stripped := StripReferencedContextPrefix(StripComposePrefixes(gotRawless))
	if stripped != "总结这份文档的要点" {
		t.Fatalf("title-material chain got %q, want %q", stripped, "总结这份文档的要点")
	}

	withRaw := provider.Message{Role: provider.RoleUser, Content: body, RawContent: "总结这份文档的要点"}
	if got := agent.UserMessageText(withRaw); got != "总结这份文档的要点" {
		t.Fatalf("UserMessageText with RawContent = %q, want the raw text untouched", got)
	}
}
