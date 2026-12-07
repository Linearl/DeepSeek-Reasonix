package session

// session_catalog_view_test.go — 包144 tl2077 ①catalog 簇 C3/C4 随件（破坏即红）。
//
// 迁入本包的视图装配函数机制钉：740 归属权威门（catalog 归档改写 tab 观点 /
// catalog 未索引保 tab 观点）、遮罩聚合（topic 键合并 + session 键 + running 并集）、
// 550③ 空白行判定、topicSummaryKey 折叠、recovery-only 隐藏判读、排序谓词、
// 侧栏排序族（含 __global__ token）、树快照 Global 节点无条件在场（tl1655）、
// 置顶壳行字段透传。根包端到端回归保持：740 三态/窗口副本/元数据壳/tl1331
// 喂入等守卫经根侧包装（包级函数）继续在岗。

import (
	"context"
	"path/filepath"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/sessioncatalog"
)

// fakeViewHost 是视图装配钉的最小宿主：默认全部零值安全（空标题册、无远程、
// 空 targets），逐测试按需覆写字段。
type fakeViewHost struct {
	catalog    *sessioncatalog.Catalog
	snapshots  []CatalogRuntimeSnapshot
	titles     map[string]string
	sources    map[string]string
	created    map[string]int64
	remote     []tabcore.ProjectNode
	status     SessionCatalogStatus
	indexDone  bool
	controller func(ctrl control.SessionAPI, activity string) (string, bool)
}

func (h *fakeViewHost) BootContext() context.Context { return context.Background() }
func (h *fakeViewHost) CatalogReadContext() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}
func (h *fakeViewHost) Catalog() *sessioncatalog.Catalog { return h.catalog }
func (h *fakeViewHost) CatalogRuntimeSnapshots() []CatalogRuntimeSnapshot {
	return h.snapshots
}
func (h *fakeViewHost) LocalizedTopicTitle(title, source string) string { return title }
func (h *fakeViewHost) CollabSessionInfo(contactID string) (string, string, bool) {
	return "", "", false
}
func (h *fakeViewHost) LiveSessionPathForTopic(scope, workspaceRoot, topicID string) string {
	return ""
}
func (h *fakeViewHost) SessionDisplayLabelForPath(sessionPath, topicLabel string) string {
	return topicLabel
}
func (h *fakeViewHost) SessionRuntimeKey(path string) string { return path }
func (h *fakeViewHost) CatalogControllerStatus(ctrl control.SessionAPI, activity string) (string, bool) {
	if h.controller != nil {
		return h.controller(ctrl, activity)
	}
	return "", false
}
func (h *fakeViewHost) CatalogStateStatus(state event.RuntimeStateSnapshot, activity string) (string, bool) {
	return "", false
}
func (h *fakeViewHost) LoadTopicTitles(root string) map[string]string {
	if h.titles == nil {
		return map[string]string{}
	}
	return h.titles
}
func (h *fakeViewHost) LoadTopicTitleSources(root string) map[string]string {
	if h.sources == nil {
		return map[string]string{}
	}
	return h.sources
}
func (h *fakeViewHost) LoadTopicCreatedAts(root string) map[string]int64 {
	if h.created == nil {
		return map[string]int64{}
	}
	return h.created
}
func (h *fakeViewHost) WorkspaceName(root string) string                   { return "ws" }
func (h *fakeViewHost) RemoteProjectNodes() ([]tabcore.ProjectNode, error) { return h.remote, nil }
func (h *fakeViewHost) SessionCatalogTargets() []sessioncatalog.DirectoryTarget {
	return nil
}
func (h *fakeViewHost) CurrentSessionCatalogStatus() SessionCatalogStatus { return h.status }
func (h *fakeViewHost) CatalogIndexingDone(status SessionCatalogStatus) bool {
	return h.indexDone
}
func (h *fakeViewHost) GlobalWorkspaceRoot() string { return "/global-root" }
func (h *fakeViewHost) ListProjectTopics(req ProjectTopicPageRequest) (ProjectTopicPage, error) {
	return ProjectTopicPage{Items: []tabcore.ProjectNode{}}, nil
}

type stubCtrl struct {
	control.SessionAPI
	path string
}

func (c stubCtrl) SessionPath() string { return c.path }

func openInMemoryCatalog(t *testing.T) *sessioncatalog.Catalog {
	t.Helper()
	catalog, err := sessioncatalog.Open(context.Background(), sessioncatalog.Options{InMemory: true})
	if err != nil {
		t.Fatalf("open in-memory catalog: %v", err)
	}
	t.Cleanup(func() { _ = catalog.Close(context.Background()) })
	return catalog
}

func TestApplyCatalogFiledIdentityRewritesToCatalogFiling(t *testing.T) {
	catalog := openInMemoryCatalog(t)
	sessionPath := filepath.Join(t.TempDir(), "mirror.jsonl")
	if err := catalog.UpsertSession(context.Background(), sessioncatalog.SessionRecord{
		Path: sessionPath, Scope: "project", WorkspaceRoot: "/p", LogicalTopicID: "topic-filed",
	}); err != nil {
		t.Fatalf("upsert record: %v", err)
	}
	snapshots := []CatalogRuntimeSnapshot{{
		Scope: "global", WorkspaceRoot: "", TopicID: "topic-tab", SessionPath: sessionPath,
	}}
	ApplyCatalogFiledIdentity(&fakeViewHost{catalog: catalog}, snapshots)
	if snapshots[0].Scope != "project" || snapshots[0].WorkspaceRoot != "/p" || snapshots[0].TopicID != "topic-filed" {
		t.Fatalf("filing gate = %+v, want the catalog filing project/topic-filed", snapshots[0])
	}
}

func TestApplyCatalogFiledIdentityKeepsTabOpinionWhileCatalogLags(t *testing.T) {
	catalog := openInMemoryCatalog(t)
	snapshots := []CatalogRuntimeSnapshot{{
		Scope: "global", WorkspaceRoot: "", TopicID: "topic-fresh", SessionPath: filepath.Join(t.TempDir(), "fresh.jsonl"),
	}}
	ApplyCatalogFiledIdentity(&fakeViewHost{catalog: catalog}, snapshots)
	if snapshots[0].Scope != "global" || snapshots[0].TopicID != "topic-fresh" {
		t.Fatalf("unindexed live topic re-filed = %+v, want the tab's own opinion kept", snapshots[0])
	}
}

func TestCatalogRuntimeOverlaysAggregatesByTopicAndSessionKey(t *testing.T) {
	host := &fakeViewHost{snapshots: []CatalogRuntimeSnapshot{
		{Scope: "global", TopicID: "t1", Open: true, Ctrl: stubCtrl{path: "/s/a.jsonl"}},
		{Scope: "global", TopicID: "t1", Ctrl: stubCtrl{path: "/s/b.jsonl"}},
		{Scope: "global", TopicID: "t2"},
	}}
	host.controller = func(ctrl control.SessionAPI, activity string) (string, bool) {
		if sc, ok := ctrl.(stubCtrl); ok && sc.path == "/s/b.jsonl" {
			return "thinking", true
		}
		return "idle", false
	}
	topics, sessions := CatalogRuntimeOverlays(host)
	got := topics[TopicSummaryKey("global", "", "t1")]
	if !got.Open || !got.Running || got.Status != "idle" {
		t.Fatalf("t1 overlay = %+v, want open||running union with first-status idle", got)
	}
	if _, ok := topics[TopicSummaryKey("global", "", "t2")]; !ok {
		t.Fatalf("t2 overlay missing: %+v", topics)
	}
	if len(sessions) != 2 || sessions["/s/a.jsonl"].Open != true || sessions["/s/b.jsonl"].Running != true {
		t.Fatalf("session overlays = %+v, want per-path open/running projections", sessions)
	}
}

func TestRuntimeTopicRowIsBlankContract(t *testing.T) {
	row := tabcore.ProjectNode{Label: tabcore.DefaultTopicTitle}
	if !RuntimeTopicRowIsBlank(row, nil) {
		t.Fatalf("unnamed idle row without content = blank, want true")
	}
	if RuntimeTopicRowIsBlank(tabcore.ProjectNode{Label: "named"}, nil) {
		t.Fatalf("named row = visible, want false")
	}
	if RuntimeTopicRowIsBlank(tabcore.ProjectNode{Label: tabcore.DefaultTopicTitle, Running: true}, nil) {
		t.Fatalf("running row = visible, want false")
	}
	if RuntimeTopicRowIsBlank(tabcore.ProjectNode{Label: tabcore.DefaultTopicTitle, Pinned: true}, nil) {
		t.Fatalf("pinned row = visible, want false")
	}
}

func TestTopicSummaryKeyFoldsProjectRootSpellings(t *testing.T) {
	if got := TopicSummaryKey("global", "", "t"); got != "global::t" {
		t.Fatalf("global key = %q", got)
	}
	a := TopicSummaryKey("project", "/w/", "t")
	b := TopicSummaryKey("project", "/w", "t")
	if a == "" || a != b {
		t.Fatalf("project keys for equivalent roots diverge: %q vs %q", a, b)
	}
}

func TestTopicHiddenAsRecoveryOnlyContract(t *testing.T) {
	summary := tabcore.TopicSummary{HasRecoveryOnly: true}
	if !TopicHiddenAsRecoveryOnly(summary, false, nil) {
		t.Fatalf("idle recovery-only topic = hidden, want true")
	}
	if TopicHiddenAsRecoveryOnly(summary, true, nil) {
		t.Fatalf("pinned recovery-only topic = visible, want false")
	}
	if TopicHiddenAsRecoveryOnly(summary, false, []tabcore.RuntimeSessionStatus{{Open: true}}) {
		t.Fatalf("open runtime session keeps the row, want false")
	}
	if TopicHiddenAsRecoveryOnly(tabcore.TopicSummary{HasRecoveryOnly: true, HasNormalSession: true}, false, nil) {
		t.Fatalf("normal session present = visible, want false")
	}
}

func TestProjectTopicLessOrderContract(t *testing.T) {
	pinned := tabcore.ProjectNode{TopicID: "p", Pinned: true, SortOrder: 5}
	manualFirst := tabcore.ProjectNode{TopicID: "m1", SortOrder: 0}
	manualSecond := tabcore.ProjectNode{TopicID: "m2", SortOrder: 1}
	// created 模式翻转键：createdAt 权威（ProjectTopicSortValue 语义，C1b 已钉），
	// 谓词必须不改写键语义。
	staleButCreated := tabcore.ProjectNode{TopicID: "s", CreatedAt: 500, LastActivityAt: 100}
	fresh := tabcore.ProjectNode{TopicID: "f", CreatedAt: 0, LastActivityAt: 200}
	if !ProjectTopicLess(pinned, manualFirst, "", true) {
		t.Fatalf("pinned must sort before unpinned under manual order")
	}
	if !ProjectTopicLess(manualFirst, manualSecond, "", true) {
		t.Fatalf("manual rank 0 must sort before rank 1")
	}
	if !ProjectTopicLess(fresh, staleButCreated, "", false) {
		t.Fatalf("default mode: fresher activity must sort first")
	}
	if !ProjectTopicLess(staleButCreated, fresh, "created", false) {
		t.Fatalf("created mode: creation recency must sort first")
	}
}

func TestManualTopicOrderForReadsRegistryFace(t *testing.T) {
	f := tabcore.DesktopProjectFile{
		GlobalManualTopicOrder: true,
		Projects:               []tabcore.DesktopProject{{Root: "/p", ManualTopicOrder: false}},
	}
	if !ManualTopicOrderFor(f, "global", "") {
		t.Fatalf("global manual order flag lost")
	}
	if ManualTopicOrderFor(f, "project", "/p") {
		t.Fatalf("project manual order flag lost")
	}
	if ManualTopicOrderFor(tabcore.DesktopProjectFile{}, "project", "/missing") {
		t.Fatalf("missing project must default to false")
	}
}

func TestProjectTreeOrderKeepsGlobalTokenAndPins(t *testing.T) {
	global := tabcore.ProjectNode{Key: "global_folder", Kind: "global_folder", Root: "/global-root"}
	alpha := tabcore.ProjectNode{Key: "project_//a", Kind: "project", Root: "//a"}
	beta := tabcore.ProjectNode{Key: "project_//b", Kind: "project", Root: "//b"}
	ordered := ApplyProjectTreeOrder([]tabcore.ProjectNode{beta, alpha, global}, []string{"__global__", "//a", "//b"})
	if ordered[0].Kind != "global_folder" || ordered[1].Root != "//a" || ordered[2].Root != "//b" {
		t.Fatalf("project tree order = %+v, want global-token first then //a //b", ordered)
	}
	pinned := ApplyPinnedProjectOrder([]tabcore.ProjectNode{beta, alpha}, []string{"//a"})
	if pinned[0].Root != "//a" || pinned[1].Root != "//b" {
		t.Fatalf("pinned order = %+v, want //a pinned to front", pinned)
	}
	if key := ProjectTreeOrderKey(global); key != "__global__" {
		t.Fatalf("global order key = %q, want the token", key)
	}
}

func TestGetProjectTreeSnapshotKeepsGlobalFolderUnconditional(t *testing.T) {
	host := &fakeViewHost{status: SessionCatalogStatus{Revision: 7, Indexed: 3, Total: 5}, indexDone: true}
	snapshot := GetProjectTreeSnapshot(host, tabcore.DesktopProjectFile{})
	if len(snapshot.Projects) == 0 || snapshot.Projects[0].Kind != "global_folder" {
		t.Fatalf("tl1655: empty projects file must still render the Global folder, got %+v", snapshot.Projects)
	}
	if snapshot.Revision != 7 || !snapshot.IndexingDone || snapshot.Indexed != 3 || snapshot.Total != 5 {
		t.Fatalf("snapshot status fields = %+v, want status passthrough", snapshot)
	}
}

func TestPinnedTopicShellsCarryShellFields(t *testing.T) {
	host := &fakeViewHost{
		titles:  map[string]string{"t-pin": "置顶会话"},
		created: map[string]int64{"t-pin": 42},
	}
	shells := PinnedTopicShells(host, "global", "", []string{"t-pin"}, []string{"t-pin"}, "", nil)
	if len(shells) != 1 {
		t.Fatalf("shells = %d, want 1", len(shells))
	}
	shell := shells[0]
	if !shell.Pinned || shell.Label != "置顶会话" || shell.CreatedAt != 42 {
		t.Fatalf("shell fields = %+v, want pinned/title/createdAt passthrough", shell)
	}
	if shell.SortOrder != 0 {
		t.Fatalf("manual-order shell index = %d, want the registry face index 0", shell.SortOrder)
	}
	if empty := PinnedTopicShells(host, "global", "", nil, nil, "", nil); len(empty) != 0 {
		t.Fatalf("no pinned ids must render no shells, got %d", len(empty))
	}
}

func TestCatalogSessionShellForTopicZeroFallback(t *testing.T) {
	host := &fakeViewHost{}
	if path, activity := CatalogSessionShellForTopic(host, "global", "", "t-x"); path != "" || activity != 0 {
		t.Fatalf("catalog-less shell = (%q, %d), want zero fallback", path, activity)
	}
	if path, _ := CatalogSessionShellForTopic(host, "global", "", "  "); path != "" {
		t.Fatalf("blank topic id must short-circuit, got %q", path)
	}
}

func TestRuntimeOnlyProjectTopicsScopesSnapshots(t *testing.T) {
	// 夹具带真实标题：无标题无内容的 runtime 行会被 RuntimeTopicRowIsBlank 隐藏
	//（550③ 契约），这里钉的是 scope 过滤而非可见性。
	host := &fakeViewHost{snapshots: []CatalogRuntimeSnapshot{
		{Scope: "project", WorkspaceRoot: "/p", TopicID: "p1", TopicTitle: "p1-title"},
		{Scope: "project", WorkspaceRoot: "/other", TopicID: "p2", TopicTitle: "p2-title"},
		{Scope: "global", TopicID: "g1", TopicTitle: "g1-title"},
	}}
	nodes, _ := RuntimeOnlyProjectTopicsWithSessions(host, "global", "")
	if len(nodes) != 1 || nodes[0].TopicID != "g1" {
		t.Fatalf("global scope rows = %+v, want only g1 (project rows excluded)", nodes)
	}
	nodes, _ = RuntimeOnlyProjectTopicsWithSessions(host, "project", "/p")
	if len(nodes) != 1 || nodes[0].TopicID != "p1" {
		t.Fatalf("project scope rows = %+v, want only p1", nodes)
	}
}

func TestMergeMetadataTopicsKeepsPageAuthoritativeTailOrder(t *testing.T) {
	host := &fakeViewHost{}
	page := ProjectTopicPage{Items: []tabcore.ProjectNode{{TopicID: "catalog-1"}, {TopicID: "catalog-2"}}}
	merged := MergeMetadataTopics(host, tabcore.DesktopProjectFile{}, ProjectTopicPageRequest{Scope: "global", Limit: 1}, page)
	if len(merged.Items) != 1 || merged.Items[0].TopicID != "catalog-1" {
		t.Fatalf("merged page = %+v, want the catalog row kept under limit 1", merged.Items)
	}
	if merged.NextCursor == "" {
		t.Fatalf("hasMore with a clipped page must produce a cursor")
	}
}

func TestCatalogWorkspaceAvailabilityZeroedWithoutCatalog(t *testing.T) {
	availability := CatalogWorkspaceAvailabilityFor(&fakeViewHost{}, nil, "global", "")
	if availability.usable || availability.complete || availability.ready != 0 {
		t.Fatalf("catalog-less availability = %+v, want zeroed", availability)
	}
}
