package session

// 迁移自根（tl2011 波C3' 测试先行：纯域测试随主体）。

import (
	"reasonix/desktop/internal/desktop/tabcore"
	"testing"
)

// 任务 285 验收①（宿主侧）：分组解析与侧栏同一事实源（loadProjectsFile 的
// groups 表），首个命中组生效；空标题组跳过；未命中给 not-ok（字段缺席，
// 绝不猜）。纯表驱动，不触碰用户真实配置。
func TestSessionGroupTitleForTopic(t *testing.T) {
	groups := []tabcore.DesktopGroup{
		{ID: "g1", Title: "审计", TopicIDs: []string{"topic-audit"}},
		{ID: "g2", Title: "", TopicIDs: []string{"topic-untitled"}},
		{ID: "g3", Title: "调研", TopicIDs: []string{"topic-research", "topic-research-2"}},
	}
	for _, tc := range []struct {
		name   string
		topic  string
		want   string
		wantOK bool
	}{
		{"命中组", "topic-audit", "审计", true},
		{"多成员组的第二个成员", "topic-research-2", "调研", true},
		{"空标题组不算已知", "topic-untitled", "", false},
		{"未命中", "topic-nowhere", "", false},
		{"空 topic 直接 miss", "  ", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SessionGroupTitleForTopic(groups, tc.topic)
			if got != tc.want || (got != "") != tc.wantOK {
				t.Fatalf("SessionGroupTitleForTopic = %q, want %q (ok=%v)", got, tc.want, tc.wantOK)
			}
		})
	}
	if got := SessionGroupTitleForTopic(nil, "topic-audit"); got != "" {
		t.Fatalf("nil groups = %q, want empty", got)
	}
}
