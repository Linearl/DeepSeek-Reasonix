package session

// session_catalog_topic_rows.go — 包143 ①catalog 簇 C1b：项目树话题行的纯装配函数
// （迁自根 session_catalog_runtime.go；分层归属=域服务）。迁入件全部不依赖 App：
// scope 规整、排序键、live 话题让位判定、目录话题摘要分类、创建时模型缓存、转录空白判定、
// 空壳可见性、手动排序回退。留根（后续段随宿主端口迁移）：runtimeTopicRowIsBlank 与
// catalogRuntimeSnapshot/Overlay 类型（root 视图投影态）、分页装配入口、事件发射。
// 消费面宽的两名（NormalizeDesktopTopicScope / ProjectTopicSortValue）经根 catalog_shims.go
// 垫片续用；其余迁入件按 D14「未导出不留壳」直接改写调用点。

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/sessioncatalog"
)

// NormalizeDesktopTopicScope folds a (scope, workspaceRoot) pair onto the two
// canonical shapes: "global" with no root, or "project" with a trimmed root.
func NormalizeDesktopTopicScope(scope, workspaceRoot string) (string, string) {
	if strings.TrimSpace(scope) != "project" {
		return "global", ""
	}
	return "project", strings.TrimSpace(workspaceRoot)
}

// ProjectTopicSortValue is the activity sort key: the later of creation and
// last activity, unless a mode or a zero value says otherwise.
func ProjectTopicSortValue(createdAt, lastActivityAt int64, sortMode string) int64 {
	if strings.TrimSpace(sortMode) == "created" {
		if createdAt > 0 {
			return createdAt
		}
		return lastActivityAt
	}
	if lastActivityAt > 0 {
		return lastActivityAt
	}
	return createdAt
}

// LiveTopicFiledElsewhere reports whether a runtime-only topic's known sessions
// are all catalog-filed onto a different scope/root — the 740 lag contract: a
// session the catalog does not know, a lookup error, or a record without a
// logical topic answers no, so the row stays visible rather than hiding a live
// conversation.
func LiveTopicFiledElsewhere(ctx context.Context, catalog *sessioncatalog.Catalog, paths []string, reqScope, reqRoot string) bool {
	if catalog == nil || len(paths) == 0 {
		return false
	}
	known := 0
	for _, path := range paths {
		record, found, err := catalog.GetSession(ctx, strings.TrimSpace(path))
		if err != nil || !found {
			continue
		}
		// A record without a logical topic paints no ordinary row on any page
		// (the catalog only draws topic rows), so it can never be evidence
		// that the conversation "belongs elsewhere" — dropping the runtime
		// row on its filing alone would hide the conversation from the
		// sidebar entirely (740: never hide a conversation this app runs).
		if strings.TrimSpace(record.LogicalTopicID) == "" {
			continue
		}
		known++
		scope, root := NormalizeDesktopTopicScope(record.Scope, record.WorkspaceRoot)
		if scope == reqScope && (scope != "project" || SameProjectRoot(root, reqRoot)) {
			return false
		}
	}
	return known > 0
}

// LiveTopicProjectedOnPage reports whether every catalog-known session of a
// runtime-only topic already projects onto a topic on this page. Any session
// the catalog has not indexed yet keeps the live row (that is the lag case
// withLiveTopics exists for), and an off-page projection also keeps it so an
// open conversation never disappears from the first page.
func LiveTopicProjectedOnPage(ctx context.Context, catalog *sessioncatalog.Catalog, paths []string, indexed map[string]bool) bool {
	if catalog == nil || len(paths) == 0 {
		return false
	}
	for _, path := range paths {
		record, ok, err := catalog.GetSession(ctx, path)
		if err != nil || !ok {
			return false
		}
		if !indexed[record.TopicID] {
			return false
		}
	}
	return true
}

// TopicSummaryFromCatalogTopic classifies a catalog topic's visible sessions
// into the recovery/normal summary the tree rows render.
func TopicSummaryFromCatalogTopic(topic sessioncatalog.TopicRecord, visible []sessioncatalog.SessionRecord) tabcore.TopicSummary {
	summary := tabcore.TopicSummary{Turns: topic.Turns, LastActivityAt: topic.LastActivityAt}
	if len(visible) == 0 {
		// Catalog still has only covered recovery copies for this topic.
		if topic.RecoveryState == "recovery_only" {
			summary.HasRecoveryOnly = true
		}
		return summary
	}
	for _, session := range visible {
		if session.RecoveryCopy {
			summary.HasRecoveryOnly = true
			continue
		}
		if session.Recovered || strings.TrimSpace(session.RecoveryDigest) != "" {
			summary.HasAdoptedRecovery = true
			if session.Turns > summary.AdoptedRecoveryTurns {
				summary.AdoptedRecoveryTurns = session.Turns
			}
			continue
		}
		summary.HasNormalSession = true
	}
	if topic.RecoveryState == "recovery_only" && !summary.HasNormalSession && !summary.HasAdoptedRecovery {
		summary.HasRecoveryOnly = true
	}
	return summary
}

// metaModelCache memoizes the creation-time model per session path. The value
// is BranchMeta.Model — stamped at session creation (fork/new) and never the
// live selector value, so a stable path-keyed cache is semantically exact:
// a continued/forked session gets a NEW path and reads fresh. Bounded: past
// the cap the whole map resets (sidebar-sized workloads never approach it).
var metaModelCacheMu sync.Mutex

var metaModelCache = map[string]string{}

const metaModelCacheCap = 4096

// CachedSessionMetaModel reads the session's creation-time model through the
// path-keyed cache above.
func CachedSessionMetaModel(sessionPath string) string {
	metaModelCacheMu.Lock()
	if model, ok := metaModelCache[sessionPath]; ok {
		metaModelCacheMu.Unlock()
		return model
	}
	metaModelCacheMu.Unlock()
	meta, _, err := agent.LoadBranchMeta(sessionPath)
	if err != nil {
		return ""
	}
	model := strings.TrimSpace(meta.Model)
	if model == "" {
		return ""
	}
	metaModelCacheMu.Lock()
	if len(metaModelCache) >= metaModelCacheCap {
		metaModelCache = map[string]string{}
	}
	metaModelCache[sessionPath] = model
	metaModelCacheMu.Unlock()
	return model
}

// ResetMetaModelCacheForTest clears the creation-time model cache (the white-box
// test seam; the cap overflow is the production reset path).
func ResetMetaModelCacheForTest() {
	metaModelCacheMu.Lock()
	metaModelCache = map[string]string{}
	metaModelCacheMu.Unlock()
}

// RuntimeSessionTranscriptBlank reports whether one transcript holds no
// conversation. Missing and zero-byte files are blank — a freshly rotated
// session has no file yet and a never-used tab persists a zero-byte stub —
// so both read as blank no matter when the snapshot runs. An existing file
// that cannot be decoded keeps the row: render filtering stays conservative,
// and only the discard path owns the strict sessionPathHasNoContent
// semantics.
//
// tl1228: the content answer comes from agent's bounded probe (same verdict
// as the LoadSession+HasContent it replaces, none of the payload
// materialization — this check runs per transcript row on tree renders). The
// Err variant preserves this caller's own error direction: undecodable input
// keeps the row, exactly what the replaced LoadSession error branch did.
func RuntimeSessionTranscriptBlank(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return true
	}
	resolved, ok := PinnedTabSessionPath(filepath.Dir(path), path)
	if !ok {
		return false
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return true
	}
	if info.IsDir() {
		return false
	}
	if info.Size() == 0 {
		return true
	}
	has, err := agent.ProbeSessionConversationContent(resolved)
	if err != nil {
		return false
	}
	return !has
}

// OrdinaryTreeHidesBlankShell is the one stable visibility rule for unnamed
// catalog topics (task 550 ③). A default-titled topic holding no conversation
// content — no turns and no preview in any of its sessions — is a blank tab:
// it renders only in the tab bar, regardless of render timing, catalog
// repair state, or whether a tab currently holds it open. Renaming (the
// auto title after the first turn) is the single visible transition, and a
// pinned topic stays an explicit user row.
func OrdinaryTreeHidesBlankShell(topic sessioncatalog.TopicRecord, running bool) bool {
	if topic.Pinned || topic.Turns > 0 || running {
		return false
	}
	if !IsDefaultTopicTitle(topic.Title) && strings.TrimSpace(topic.Title) != "" {
		return false
	}
	for _, session := range topic.Sessions {
		if session.Turns > 0 || strings.TrimSpace(session.Preview) != "" {
			return false
		}
	}
	return true
}

// ApplyManualOrderFallback re-ranks a catalog page by the workspace's manual
// topic order when the catalog cursor pagination dropped it (tl1524 family:
// inside every sync window the stale catalog order used to win and dragged
// order appeared to snap back). Rows missing from the manual list sink to the
// tail; without an order (or past the first page) the page passes through.
func ApplyManualOrderFallback(req ProjectTopicPageRequest, page ProjectTopicPage, f tabcore.DesktopProjectFile) ProjectTopicPage {
	if strings.TrimSpace(req.Cursor) != "" || len(page.Items) < 2 {
		return page
	}
	var order []string
	manual := false
	if scope, _ := NormalizeDesktopTopicScope(req.Scope, req.WorkspaceRoot); scope == "global" {
		order, manual = f.GlobalTopics, f.GlobalManualTopicOrder
	} else {
		root := strings.TrimSpace(req.WorkspaceRoot)
		for i := range f.Projects {
			if strings.EqualFold(strings.TrimSpace(f.Projects[i].Root), root) {
				order, manual = f.Projects[i].Topics, f.Projects[i].ManualTopicOrder
				break
			}
		}
	}
	if !manual || len(order) == 0 {
		return page
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		if _, dup := rank[id]; !dup {
			rank[id] = i
		}
	}
	if len(rank) == 0 {
		return page
	}
	items := page.Items
	sort.SliceStable(items, func(i, j int) bool {
		ri, oki := rank[items[i].TopicID]
		rj, okj := rank[items[j].TopicID]
		if oki != okj {
			return oki // rows missing from the manual list sink to the tail
		}
		if oki && okj {
			return ri < rj
		}
		return false
	})
	page.Items = items
	return page
}
