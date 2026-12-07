package history

import (
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/historycatalog"
)

// FilterSearchRoots applies the history search request's root-scope filter to
// the catalog roots: "project" keeps same-root project entries, "global"
// drops project entries, anything else keeps all.
//
// tl2065 续段 A（scca）自 root history_search_collect.go 迁入（轻宿主注入
// 形态）：原 historySearchRootFilter(a *App, req HistorySearchRequest) 仅消费
// historyCatalogRoots(a.sessionCatalogTargets()) 产物与 req 的
// Scope/WorkspaceRoot 两字段，迁包后显式传参；sameProjectRoot 改调 session
// 域包原函数（root 侧同名垫片语义恒等）。过滤语义逐字节未动。
func FilterSearchRoots(roots []historycatalog.Root, scope, workspaceRoot string) []string {
	rootFilter := []string{}
	for _, root := range roots {
		if scope == "project" && (root.Scope != "project" || !session.SameProjectRoot(root.WorkspaceRoot, workspaceRoot)) {
			continue
		}
		if scope == "global" && root.Scope == "project" {
			continue
		}
		rootFilter = append(rootFilter, root.Path)
	}
	return rootFilter
}
