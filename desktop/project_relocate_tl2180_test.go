package main

// tl2180 破坏即红：「更改项目文件夹的位置」迁移后元数据丢失+旧条目残留。
//
// 四条对偶用例，全部走真实 RelocateProject 链（desktop-projects.json 落盘断言）：
//  1. 迁移=原地移动单条目：color/topics/pinned/sidebar 全跟随、旧 root 注册零残留、
//     relocatedRoots 映射落盘（验收①+②）。
//  2. 迁移失败零改动：新路径不存在 / 新路径被其它项目占用 → 报错且注册表逐字节不变
//     （验收④：不留半途状态）。
//  3. 项目 slug 会话目录的 branch-meta sidecar 必须被重写（原实现只扫平铺 legacy
//     目录——层2 旧根复活链的燃料，破坏即红）。
//  4. 迁移后 stale-root 补登链（registerProjectRoot / registerTopic EnsureProject）
//     被持久化映射重定向到新根，旧条目零复活；跨项目双挂在写口收敛（验收③）。

import (
	"os"
	"path/filepath"
	"testing"

	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/agent"
	"reasonix/internal/config"
)

func relocateTestApp(t *testing.T) *App {
	t.Helper()
	isolateDesktopUserDirs(t)
	app := &App{
		registry:         desktopremote.NewRegistry(),
		tabs:             map[string]*WorkspaceTab{},
		detachedSessions: map[string]*WorkspaceTab{},
		tabOrder:         []string{},
	}
	installNoopRuntimeEvents(app)
	return app
}

func seedRelocateRegistry(t *testing.T, oldRoot string, topics []string) {
	t.Helper()
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.Projects = append(f.Projects, desktopProject{
			Root:   oldRoot,
			Title:  "anc_host_rebuild_v2",
			Color:  "green",
			Topics: topics,
		})
		f.PinnedProjects = []string{oldRoot}
		f.SidebarOrder = []string{desktopGlobalOrderToken, oldRoot}
		return true, nil
	}); err != nil {
		t.Fatalf("seed registry: %v", err)
	}
}

func loadRelocateRegistry(t *testing.T) desktopProjectFile {
	t.Helper()
	return loadProjectsFile()
}

func countProjectsWithRoot(f desktopProjectFile, root string) int {
	n := 0
	for _, p := range f.Projects {
		if sameProjectRoot(p.Root, root) {
			n++
		}
	}
	return n
}

// TestRelocateProjectMovesSingleEntryWithMetadata 是验收①+②的对偶：迁移后注册表
// 单条目（新 root），color/topics/pinned/sidebar 全跟随，旧 root 注册零残留，
// 迁移映射落盘供 stale-root 链重定向。
func TestRelocateProjectMovesSingleEntryWithMetadata(t *testing.T) {
	app := relocateTestApp(t)
	oldRoot := t.TempDir()
	newRoot := filepath.Join(t.TempDir(), "moved")
	if err := os.MkdirAll(newRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	seedRelocateRegistry(t, oldRoot, []string{"topic_a", "topic_b"})

	if err := app.RelocateProject(oldRoot, newRoot); err != nil {
		t.Fatalf("relocate: %v", err)
	}

	f := loadRelocateRegistry(t)
	if got := len(f.Projects); got != 1 {
		t.Fatalf("registry holds %d projects after relocate, want exactly 1", got)
	}
	moved := f.Projects[0]
	if !sameProjectRoot(moved.Root, newRoot) {
		t.Fatalf("entry root = %s, want new root %s", moved.Root, newRoot)
	}
	if moved.Color != "green" {
		t.Fatalf("color did not follow the move: %q", moved.Color)
	}
	if len(moved.Topics) != 2 || moved.Topics[0] != "topic_a" || moved.Topics[1] != "topic_b" {
		t.Fatalf("topics did not follow the move: %v", moved.Topics)
	}
	if got := countProjectsWithRoot(f, oldRoot); got != 0 {
		t.Fatalf("old root still registered (%d entries) — 验收①旧条目零残留即红", got)
	}
	for _, list := range [][]string{f.PinnedProjects, f.SidebarOrder} {
		for _, entry := range list {
			if sameProjectRoot(entry, oldRoot) {
				t.Fatalf("old root survives a path list (%v) — key 重写缺失", list)
			}
		}
	}
	if f.RelocatedRoots[oldRoot] == "" {
		t.Fatalf("relocatedRoots mapping missing for %s — stale-root 链将复活旧条目", oldRoot)
	}
}

// TestRelocateProjectFailureLeavesRegistryUntouched 是验收④的对偶：新路径不存在
// 或已被其它项目占用时，报错且注册表零改动（不留半途状态、不丢数据）。
func TestRelocateProjectFailureLeavesRegistryUntouched(t *testing.T) {
	app := relocateTestApp(t)
	oldRoot := t.TempDir()
	seedRelocateRegistry(t, oldRoot, []string{"topic_a"})
	before := loadRelocateRegistry(t)

	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if err := app.RelocateProject(oldRoot, missing); err == nil {
		t.Fatalf("relocate to a missing folder must fail")
	}
	if after := loadRelocateRegistry(t); !relocateRegistryEqual(before, after) {
		t.Fatalf("failed relocate mutated the registry — 验收④零改动即红")
	}

	// Conflict: another project already occupies the new root.
	occupied := t.TempDir()
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.Projects = append(f.Projects, desktopProject{Root: occupied})
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	before = loadRelocateRegistry(t)
	if err := app.RelocateProject(oldRoot, occupied); err == nil {
		t.Fatalf("relocate onto an occupied root must fail")
	}
	if after := loadRelocateRegistry(t); !relocateRegistryEqual(before, after) {
		t.Fatalf("conflicted relocate mutated the registry — 验收④零改动即红")
	}
	if got := countProjectsWithRoot(loadRelocateRegistry(t), oldRoot); got != 1 {
		t.Fatalf("old entry lost after failed relocate: %d", got)
	}
}

func relocateRegistryEqual(a, b desktopProjectFile) bool {
	if len(a.Projects) != len(b.Projects) {
		return false
	}
	for i := range a.Projects {
		if a.Projects[i].Root != b.Projects[i].Root || a.Projects[i].Color != b.Projects[i].Color {
			return false
		}
	}
	return samePathsIgnoreOrder(a.PinnedProjects, b.PinnedProjects) &&
		samePathsIgnoreOrder(a.SidebarOrder, b.SidebarOrder) &&
		relocateMapsEqual(a.RelocatedRoots, b.RelocatedRoots)
}

func samePathsIgnoreOrder(x, y []string) bool {
	if len(x) != len(y) {
		return false
	}
	used := make([]bool, len(y))
	for _, a := range x {
		found := false
		for j, b := range y {
			if !used[j] && a == b {
				used[j], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func relocateMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// TestRelocateProjectRewritesProjectSessionSidecars 是层2核心缺陷的对偶：
// 项目会话住在 per-root slug 目录（config.ProjectSessionDir），原实现只扫平铺
// legacy 目录——项目会话的 branch-meta 从未被重写，旧根元数据原样残留给修复链。
func TestRelocateProjectRewritesProjectSessionSidecars(t *testing.T) {
	app := relocateTestApp(t)
	oldRoot := t.TempDir()
	newRoot := filepath.Join(t.TempDir(), "moved")
	if err := os.MkdirAll(newRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	seedRelocateRegistry(t, oldRoot, nil)

	projectDir := config.ProjectSessionDir(oldRoot)
	if projectDir == "" {
		t.Fatalf("ProjectSessionDir unresolved — test env broken")
	}
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessionPath := filepath.Join(projectDir, "20261211-080000-abc.jsonl")
	// The scan enumerates transcript files and derives each sidecar from its
	// path, so the transcript itself must exist (production always has one).
	if err := os.WriteFile(sessionPath, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err := agent.EnsureBranchMeta(sessionPath)
	if err != nil {
		t.Fatal(err)
	}
	meta.Scope = "project"
	meta.WorkspaceRoot = oldRoot
	meta.TopicID = "topic_a"
	if err := agent.SaveBranchMeta(sessionPath, meta); err != nil {
		t.Fatal(err)
	}

	if err := app.RelocateProject(oldRoot, newRoot); err != nil {
		t.Fatalf("relocate: %v", err)
	}

	after, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		t.Fatalf("branch meta lost: ok=%v err=%v", ok, err)
	}
	if !sameProjectRoot(after.WorkspaceRoot, newRoot) {
		t.Fatalf("project slug dir sidecar still carries the old root (%s) — 平铺目录漏扫即红", after.WorkspaceRoot)
	}
}

// TestRelocateProjectRealignsLiveTabs 是活 tab 重对齐的对偶：迁移后开着的
// project tab 不能再拿旧根去补注册。
func TestRelocateProjectRealignsLiveTabs(t *testing.T) {
	app := relocateTestApp(t)
	oldRoot := t.TempDir()
	newRoot := filepath.Join(t.TempDir(), "moved")
	if err := os.MkdirAll(newRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	seedRelocateRegistry(t, oldRoot, nil)
	tab := &WorkspaceTab{ID: "tab1", Scope: "project", WorkspaceRoot: oldRoot, TopicID: "topic_a"}
	app.tabs[tab.ID] = tab

	if err := app.RelocateProject(oldRoot, newRoot); err != nil {
		t.Fatalf("relocate: %v", err)
	}
	if !sameProjectRoot(tab.WorkspaceRoot, newRoot) {
		t.Fatalf("live tab still carries the old root (%s) — 补注册复活链未掐断即红", tab.WorkspaceRoot)
	}
}

// TestRelocatedRootRedirectsStaleRegistrationChains 是验收②/③的对偶：迁移后
// stale-root 补登链（registerProjectRoot / registerTopic EnsureProject）被持久化
// 映射重定向到新根——旧条目零复活、topic 零双挂。
func TestRelocatedRootRedirectsStaleRegistrationChains(t *testing.T) {
	app := relocateTestApp(t)
	oldRoot := t.TempDir()
	newRoot := filepath.Join(t.TempDir(), "moved")
	if err := os.MkdirAll(newRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	seedRelocateRegistry(t, oldRoot, []string{"topic_a"})
	if err := app.RelocateProject(oldRoot, newRoot); err != nil {
		t.Fatalf("relocate: %v", err)
	}

	// 模拟迁移完成前启动的补注册链（拿着旧根来）：注册根。
	app.registerProjectRoot(oldRoot)

	// 模拟拿着旧根的 topic 补登（EnsureProject——原实现这里复活无色旧条目）。
	if err := registerTopic("project", oldRoot, topicRegisterOpts{EnsureProject: true}, "topic_a"); err != nil {
		t.Fatalf("stale registerTopic: %v", err)
	}

	f := loadRelocateRegistry(t)
	if got := countProjectsWithRoot(f, oldRoot); got != 0 {
		t.Fatalf("stale chain resurrected the old root (%d entries) — 重定向缺失即红", got)
	}
	if got := countProjectsWithRoot(f, newRoot); got != 1 {
		t.Fatalf("new root entries = %d, want 1", got)
	}
	for _, p := range f.Projects {
		if sameProjectRoot(p.Root, newRoot) {
			if p.Color != "green" {
				t.Fatalf("new entry lost its color — 迁移元数据丢失回归")
			}
			if len(p.Topics) != 1 || p.Topics[0] != "topic_a" {
				t.Fatalf("topic registration landed wrong: %v", p.Topics)
			}
		}
	}
}

// TestRegisterTopicConvergesCrossProjectDuplicate 是验收③（topic 不双挂）的对偶：
// 同一 topic id 已挂在 A 项目时再登记进 B 项目，写口必须把 A 侧摘除——
// 任何时刻同一 topic 只能挂一个项目条目。
func TestRegisterTopicConvergesCrossProjectDuplicate(t *testing.T) {
	relocateTestApp(t)
	rootA := t.TempDir()
	rootB := t.TempDir()
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.Projects = append(f.Projects,
			desktopProject{Root: rootA, Color: "green", Topics: []string{"topic_x"}},
			desktopProject{Root: rootB, Topics: []string{"topic_y"}},
		)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := registerTopic("project", rootB, topicRegisterOpts{EnsureProject: true}, "topic_x"); err != nil {
		t.Fatalf("registerTopic: %v", err)
	}

	f := loadRelocateRegistry(t)
	hits := 0
	for _, p := range f.Projects {
		if containsDesktopString(p.Topics, "topic_x") {
			hits++
			if !sameProjectRoot(p.Root, rootB) {
				t.Fatalf("topic_x still held by the previous owner %s — 双挂未收敛即红", p.Root)
			}
		}
	}
	if hits != 1 {
		t.Fatalf("topic_x listed under %d project entries, want exactly 1 — 双挂即红", hits)
	}
}

// TestRegisterTopicWithoutEnsureProjectKeepsHolders 钉孤儿边：owner 条目不存在
// 且本次登记不建项目（EnsureProject=false）时，跨项目收敛不得落地——否则唯一
// 持有者被摘空，topic 从所有项目消失（数据丢失形态）。
func TestRegisterTopicWithoutEnsureProjectKeepsHolders(t *testing.T) {
	relocateTestApp(t)
	rootA := t.TempDir()
	rootB := t.TempDir()
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.Projects = append(f.Projects, desktopProject{Root: rootA, Color: "green", Topics: []string{"topic_x"}})
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := registerTopic("project", rootB, topicRegisterOpts{}, "topic_x"); err != nil {
		t.Fatalf("registerTopic: %v", err)
	}

	f := loadRelocateRegistry(t)
	if len(f.Projects) != 1 {
		t.Fatalf("no-project-create registration must not add entries: %d", len(f.Projects))
	}
	if len(f.Projects[0].Topics) != 1 || f.Projects[0].Topics[0] != "topic_x" {
		t.Fatalf("sole holder was stripped — 孤儿边即红: %v", f.Projects[0].Topics)
	}
}

// TestResolveRelocatedRootHandlesChainAndRoundTrip 钉映射语义：链式迁移一路解析
// 到终点；回迁（A→B 再 B→A）后起点不再被重定向（环即按原根返回）。
func TestResolveRelocatedRootHandlesChainAndRoundTrip(t *testing.T) {
	f := desktopProjectFile{}
	f.RecordRelocatedRoot(`C:\a`, `C:\b`)
	f.RecordRelocatedRoot(`C:\b`, `C:\c`)
	if got := f.ResolveRelocatedRoot(`C:\a`); got != `C:\c` {
		t.Fatalf("chained resolve = %s, want C:\\c", got)
	}
	// 回迁：C:\c → C:\a。先清 C:\a 的旧映射，再登记，避免链环。
	f.RecordRelocatedRoot(`C:\c`, `C:\a`)
	if got := f.ResolveRelocatedRoot(`C:\c`); got != `C:\a` {
		t.Fatalf("round-trip resolve = %s, want C:\\a", got)
	}
	if got := f.ResolveRelocatedRoot(`C:\a`); got != `C:\a` {
		t.Fatalf("cyclic start must resolve to itself, got %s", got)
	}
}
