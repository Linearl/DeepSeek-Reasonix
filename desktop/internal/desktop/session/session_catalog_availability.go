package session

// session_catalog_availability.go — 包144 tl2077 ①catalog 簇 C4：目录可用性聚合与
// 元数据页合并（迁自根 session_catalog_availability.go + binds_session.go 的两个
// App 方法；分层归属=域服务）。
//
// 可用性聚合依赖 targets 端口（锁内 tab 收集留根）与页类型；字段保持未导出
// （根侧零构造点，仅本包消费）。元数据合并把 metadata 页并入 catalog 页的
// pending/degraded 窗口，维持升级/降级窗口的侧栏连续性。

import (
	"os"
	"sort"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/sessioncatalog"
)

type CatalogWorkspaceAvailability struct {
	usable   bool
	complete bool
	ready    int
	pending  int
	failed   int
}

func (availability CatalogWorkspaceAvailability) decorate(page ProjectTopicPage, revision uint64) ProjectTopicPage {
	page.Revision = max(page.Revision, revision)
	page.Complete = availability.complete
	page.ReadyDirectories = availability.ready
	page.PendingDirectories = availability.pending
	page.FailedDirectories = availability.failed
	return page
}

func CatalogWorkspaceAvailabilityFor(host CatalogViewHost, catalog *sessioncatalog.Catalog, scope, workspaceRoot string) CatalogWorkspaceAvailability {
	availability := CatalogWorkspaceAvailability{}
	if catalog == nil {
		return availability
	}
	ctx, cancel := host.CatalogReadContext()
	defer cancel()
	scope, workspaceRoot = NormalizeDesktopTopicScope(scope, workspaceRoot)
	for _, target := range host.SessionCatalogTargets() {
		if target.Scope != scope || scope == "project" && !SameProjectRoot(target.WorkspaceRoot, workspaceRoot) {
			continue
		}
		if _, err := os.Stat(target.Path); os.IsNotExist(err) {
			continue
		}
		switch catalog.DirectoryStatus(ctx, target.Path).State {
		case "ready":
			availability.ready++
		case "degraded":
			availability.failed++
		default:
			availability.pending++
		}
	}
	hasRecords := catalog.HasWorkspaceRecords(ctx, scope, workspaceRoot)
	availability.usable = hasRecords || availability.ready > 0
	availability.complete = availability.pending == 0 && availability.failed == 0 && availability.ready > 0
	if availability.ready+availability.pending+availability.failed == 0 && hasRecords {
		availability.complete = true
	}
	return availability
}

func MergeMetadataTopics(host CatalogViewHost, f tabcore.DesktopProjectFile, req ProjectTopicPageRequest, page ProjectTopicPage) ProjectTopicPage {
	metadata := MetadataTopicPage(host, f, req)
	manualOrder := ManualTopicOrderFor(f, req.Scope, req.WorkspaceRoot)
	seen := make(map[string]struct{}, len(page.Items)+len(metadata.Items))
	for _, item := range page.Items {
		seen[item.TopicID] = struct{}{}
	}
	for _, item := range metadata.Items {
		if _, exists := seen[item.TopicID]; exists {
			continue
		}
		seen[item.TopicID] = struct{}{}
		page.Items = append(page.Items, item)
	}
	sort.SliceStable(page.Items, func(i, j int) bool {
		return ProjectTopicLess(page.Items[i], page.Items[j], req.SortMode, manualOrder)
	})
	limit := req.Limit
	if limit <= 0 {
		limit = sessioncatalog.DefaultLimit
	}
	if limit > sessioncatalog.MaxLimit {
		limit = sessioncatalog.MaxLimit
	}
	hasMore := page.NextCursor != "" || metadata.NextCursor != "" || len(page.Items) > limit
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
	}
	page.NextCursor = ""
	if hasMore && len(page.Items) > 0 {
		page.NextCursor = EncodeProjectNodeCursor(page.Items[len(page.Items)-1], req.SortMode, manualOrder)
	}
	return page
}
