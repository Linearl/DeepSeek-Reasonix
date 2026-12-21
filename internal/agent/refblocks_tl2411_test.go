package agent

import (
	"strings"
	"testing"
)

// A4: the reasoning-language derivation and the shared strip core must agree
// on the leftover text for the same sample set. The derivation additionally
// strips transient blocks first; samples here carry none, so outputs must be
// identical (B5 trips if one path grows a different whitelist again).
func TestReasoningLanguageSourceTextMatchesStripCore(t *testing.T) {
	samples := []string{
		"Referenced context:\n\n<file path=\"a.md\">\nA body\n</file>\n\n用户的正文",
		"Referenced context:\n\n<path-instructions target=\"docs/AGENTS.md\">\ninstructions\n</path-instructions>\n\n<file path=\"a.md\">\nA body\n</file>\n\n<file path=\"b.md\">\nB body\n</file>\n\n用户的正文",
		"Referenced context:\n\n<audio path=\"a.mp3\">\n[audio]\n</audio>\n\n用户的正文",
		"Referenced context:\n\n<video path=\"v.mp4\">\n[video]\n</video>\n\n<image path=\"i.png\">\n[image]\n</image>\n\n用户的正文",
		"Referenced context:\n\n<resource ref=\"@srv/res\">\ndata\n</resource>\n\n用户的正文",
		"普通消息，没有前言",
	}
	for _, in := range samples {
		want := StripReferencedContextBlocks(in)
		got := reasoningLanguageSourceText(in)
		if got != want {
			t.Fatalf("reasoningLanguageSourceText = %q, strip core = %q for %q", got, want, in)
		}
	}
}

// A7: a Chinese prompt with a large English document attached through a
// path-instructions block must still resolve to zh reasoning language. Before
// tl2411 the four-tag whitelist stopped at the unknown block and the English
// payload drowned out the four-han threshold.
func TestInferReasoningLanguageIgnoresReferenceBlocks(t *testing.T) {
	englishDoc := strings.Repeat("This document describes the architecture in English. ", 120)
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "path-instructions block with english doc, chinese prompt",
			input: "Referenced context:\n\n<path-instructions target=\"docs/AGENTS.md\">\n" + englishDoc + "\n</path-instructions>\n\n总结一下这份文档的要点",
			want:  "zh",
		},
		{
			name:  "audio then english file, chinese prompt",
			input: "Referenced context:\n\n<audio path=\"a.mp3\">\n[audio attachment]\n</audio>\n\n<file path=\"log.txt\">\n" + englishDoc + "\n</file>\n\n帮我排查这个报错问题",
			want:  "zh",
		},
		{
			name:  "video note only, chinese prompt",
			input: "Referenced context:\n\n<video path=\"v.mp4\">\n[video attachment]\n</video>\n\n这段视频应该怎么剪辑",
			want:  "zh",
		},
		{
			name:  "english prompt with english doc stays auto",
			input: "Referenced context:\n\n<path-instructions target=\"docs/AGENTS.md\">\n" + englishDoc + "\n</path-instructions>\n\nSummarize this document",
			want:  "auto",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := InferReasoningLanguageFromText(tc.input); got != tc.want {
				t.Fatalf("InferReasoningLanguageFromText = %q, want %q", got, tc.want)
			}
		})
	}
}
