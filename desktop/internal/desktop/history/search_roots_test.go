package history

import (
	"testing"

	"reasonix/internal/historycatalog"
)

// tl2065 续段 A（scca）域钉：FilterSearchRoots 自 root history_search_collect.go
// 迁入。钉三档过滤语义（project 同根放行/异根与 global 排除项目条目/缺省全放行），
// root 侧端到端 = binds_history 搜索装配。
func TestFilterSearchRootsScopeSemantics(t *testing.T) {
	roots := []historycatalog.Root{
		{Path: "/ws/a", Scope: "project", WorkspaceRoot: "/ws/a"},
		{Path: "/ws/b", Scope: "project", WorkspaceRoot: "/ws/b"},
		{Path: "/global", Scope: "global"},
	}
	got := FilterSearchRoots(roots, "project", "/ws/a")
	if len(got) != 1 || got[0] != "/ws/a" {
		t.Fatalf("project scope = %v, want [/ws/a] (same-root project only)", got)
	}
	got = FilterSearchRoots(roots, "global", "")
	if len(got) != 1 || got[0] != "/global" {
		t.Fatalf("global scope = %v, want [/global] (project entries dropped)", got)
	}
	got = FilterSearchRoots(roots, "all", "")
	if len(got) != 3 {
		t.Fatalf("default scope = %v, want all three roots", got)
	}
	if got := FilterSearchRoots(nil, "project", "/ws/a"); got == nil || len(got) != 0 {
		t.Fatalf("nil roots must yield empty non-nil slice, got %v", got)
	}
}
