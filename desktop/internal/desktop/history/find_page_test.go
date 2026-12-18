package history

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFindPageText(t *testing.T) {
	for _, tc := range []struct {
		role, text, query string
		want, partial     bool
	}{
		{"assistant", strings.Repeat("中文", 500) + "🍉Unique" + strings.Repeat("其他", 500), "🍉unique", true, false},
		{"tool", "error: 无法读取文件", "无法", true, false},
		{"system", "internal", "internal", false, false},
		{"user", "data:image/png;base64,ABCDEF", "abc", false, true},
		{"user", "normal", "  ", false, false},
	} {
		page := FindPage{}
		page.Match("id", 2, FindRecord{Role: tc.role, Fields: []string{tc.text}}, strings.ToLower(strings.TrimSpace(tc.query)))
		if (len(page.Hits) > 0) != tc.want || page.Partial != tc.partial {
			t.Fatalf("role=%s query=%s hits=%d partial=%v", tc.role, tc.query, len(page.Hits), page.Partial)
		}
		if tc.want {
			s := page.Hits[0].Snippet
			if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 180 || !strings.Contains(strings.ToLower(s), tc.query) {
				t.Fatal("snippet must be bounded, valid and centered on match")
			}
		}
	}
}

func TestFindPageTextPartialPreview(t *testing.T) {
	page := FindPage{}
	page.Match("id", 1, FindRecord{Role: "tool", Fields: []string{"", "needle", "needle"}, Partial: true}, "needle")
	if !page.Partial || len(page.Hits) != 1 || page.Hits[0].EntryID != "id" {
		t.Fatalf("expected one partial preview match, got %+v", page)
	}
}
