package session

// session_catalog_metadata_test.go — 包143 ①catalog 簇 C2 随件（破坏即红）。
//
// 投影钉（纯函数直测）：全局/项目两 scope 的注册面 = Topics ∪ PinnedTopics、删除名单
// 过滤、手动排序 SortOrder、置顶旗、标题兜底「新的会话」、项目标题兜底 WorkspaceName、
// 创建时间/标题来源透传；端到端烟测：投影喂进内存引擎后 ListTopics 可读回。

import (
	"context"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/sessioncatalog"
)

type fakeMetaHost struct {
	titles   map[string]map[string]string
	sources  map[string]map[string]string
	created  map[string]map[string]int64
	wsNames  map[string]string
	wsCalled int
}

func (h *fakeMetaHost) book(m map[string]map[string]string, root string) map[string]string {
	if m[root] == nil {
		return map[string]string{}
	}
	return m[root]
}

func (h *fakeMetaHost) LoadTopicTitles(root string) map[string]string { return h.book(h.titles, root) }
func (h *fakeMetaHost) LoadTopicTitleSources(root string) map[string]string {
	return h.book(h.sources, root)
}
func (h *fakeMetaHost) LoadTopicCreatedAts(root string) map[string]int64 {
	if h.created[root] == nil {
		return map[string]int64{}
	}
	return h.created[root]
}
func (h *fakeMetaHost) WorkspaceName(root string) string {
	h.wsCalled++
	if n, ok := h.wsNames[root]; ok {
		return n
	}
	return "fallback-ws"
}

func TestCatalogMetadataProjectionBuildsRegistryFace(t *testing.T) {
	host := &fakeMetaHost{
		titles:  map[string]map[string]string{"": {"t-a": " 标题A "}, "/p": {}},
		sources: map[string]map[string]string{"": {"t-a": "manual"}},
		created: map[string]map[string]int64{"": {"t-a": 1700000000}},
		wsNames: map[string]string{"/p": "项目甲"},
	}
	f := tabcore.DesktopProjectFile{
		GlobalTitle:            " 全局 ",
		GlobalTopics:           []string{"t-a", "t-gone", "t-b"},
		GlobalPinnedTopics:     []string{"t-b"},
		GlobalManualTopicOrder: true,
		DeletedTopics:          []string{"t-gone"},
		Projects: []tabcore.DesktopProject{{
			Root: "/p", Topics: []string{"p-1"}, PinnedTopics: []string{"p-2"}, ManualTopicOrder: false,
		}},
	}
	projects, topics := CatalogMetadataProjection(f, host)

	if len(projects) != 2 {
		t.Fatalf("projects = %d, want global + one project", len(projects))
	}
	if projects[0].Scope != "global" || projects[0].Title != "全局" {
		t.Fatalf("global project record = %+v, want trimmed title", projects[0])
	}
	if projects[1].Title != "项目甲" || host.wsCalled == 0 {
		t.Fatalf("project title = %q (wsCalled=%d), want the WorkspaceName fallback", projects[1].Title, host.wsCalled)
	}
	if projects[1].SortOrder != 0 {
		t.Fatalf("project sort order = %d, want 0", projects[1].SortOrder)
	}

	byID := map[string]sessioncatalog.TopicMetadata{}
	for _, tm := range topics {
		byID[tm.TopicID] = tm
	}
	if len(byID) != 4 {
		t.Fatalf("topics = %d (%v), want t-a/t-b + p-1/p-2 without the deleted one", len(byID), byID)
	}
	if _, ok := byID["t-gone"]; ok {
		t.Fatalf("a deleted topic made it into the projection")
	}
	a := byID["t-a"]
	if a.Title != "标题A" || a.TitleSource != "manual" || a.CreatedAt != 1700000000 || a.Pinned || a.SortOrder != 1 {
		t.Fatalf("t-a = %+v, want trimmed title/source/created, unpinned, manual order 1 (pinned topic ranks first)", a)
	}
	b := byID["t-b"]
	if !b.Pinned || b.SortOrder != 0 || b.Title != tabcore.DefaultTopicTitle {
		t.Fatalf("t-b = %+v, want pinned-only topic fed first (order 0) with default title", b)
	}
	if p1 := byID["p-1"]; p1.Pinned || p1.SortOrder != -1 || p1.Scope != "project" {
		t.Fatalf("p-1 = %+v, want unpinned, SortOrder -1 without manual order", p1)
	}
	if p2 := byID["p-2"]; !p2.Pinned {
		t.Fatalf("pinned-only project topic must still register: %+v", p2)
	}
}

func TestCatalogMetadataProjectionGlobalFallbacks(t *testing.T) {
	host := &fakeMetaHost{}
	projects, _ := CatalogMetadataProjection(tabcore.DesktopProjectFile{}, host)
	if len(projects) != 1 || projects[0].Title != "Global" {
		t.Fatalf("empty file projects = %+v, want the Global fallback", projects)
	}
	projects, _ = CatalogMetadataProjection(tabcore.DesktopProjectFile{Projects: []tabcore.DesktopProject{{Root: "/x", Title: "  命名  "}}}, host)
	if projects[1].Title != "命名" {
		t.Fatalf("a saved title must not hit the WorkspaceName fallback: %+v", projects[1])
	}
}

func TestSyncSessionCatalogMetadataFeedsTheEngine(t *testing.T) {
	host := &fakeMetaHost{titles: map[string]map[string]string{"": {"t-e2e": "端到端"}}}
	f := tabcore.DesktopProjectFile{GlobalTopics: []string{"t-e2e"}}
	catalog, err := sessioncatalog.Open(context.Background(), sessioncatalog.Options{InMemory: true})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = catalog.Close(ctx)
		cancel()
	})
	before := catalog.Status().Revision
	if err := SyncSessionCatalogMetadataBounded(context.Background(), catalog, f, host); err != nil {
		t.Fatalf("bounded sync: %v", err)
	}
	// The projection pins above prove the content; this pin proves the wiring:
	// a metadata change must actually reach the engine (revision advances).
	if after := catalog.Status().Revision; after == before {
		t.Fatalf("engine revision unchanged (%d) — the sync never reached the engine", after)
	}
}
