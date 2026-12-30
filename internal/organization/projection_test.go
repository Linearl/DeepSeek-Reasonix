package organization

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tl2610 protocol v2 projection tests (docs/reasonix/design/RX-GC会话组织投影
// 协议-v2-20261230.md). These pin the ONE shared sender implementation every
// list endpoint routes through: scope-aware membership lookup (never
// topicID-only), roster slice order as groupOrder, the persisted topic list as
// the ungrouped topicOrder, dangling parents rendered at root, empty groups in
// the tree, and "unavailable roster → omit, never fabricate".

func projectionFixture() File {
	return File{
		GlobalTopics: []string{"t-unfiled-1", "t-both"},
		GlobalGroups: []Group{
			{ID: "g-root", Title: "1.常用", TopicIDs: []string{"t-hot", "t-both"}},
			{ID: "g-child", Title: "子组", Parent: "g-root", TopicIDs: []string{"t-child"}},
			{ID: "g-sib-a", Title: "同名", Parent: "g-root"},
			{ID: "g-sib-b", Title: "同名", Parent: "g-root"},
			{ID: "g-empty", Title: "空组", Parent: "g-root"},
			{ID: "g-ghost-child", Title: "悬空子组", Parent: "g-missing"},
		},
		Projects: []Project{{
			Root:   `C:\proj\alpha`,
			Topics: []string{"p-unfiled"},
			Groups: []Group{
				{ID: "gp-1", Title: "项目内组", TopicIDs: []string{"t-both", "p-hot"}},
			},
		}},
	}
}

// TestProjectionTreeNestingOrderAndEmptyGroups (验收反例 1/2): two nesting
// levels, two same-name siblings, and an empty group all reach the tree with
// slice-order sibling indexes, correct parent links and display paths.
// Dropping parentId/order from the wire struct or restoring title-based
// sibling merging breaks the raw key/sibling assertions below.
func TestProjectionTreeNestingOrderAndEmptyGroups(t *testing.T) {
	tree := NewProjection(projectionFixture()).Tree()
	if len(tree.Groups) != 7 {
		t.Fatalf("tree groups = %d, want 7 (5 global + empty + ghost + 1 project): %+v", len(tree.Groups), tree.Groups)
	}
	byID := map[string]OrganizationGroup{}
	for _, g := range tree.Groups {
		byID[g.ID] = g
	}
	// Roots in slice order: g-root 0, ghost-child 1 (dangling parent renders
	// at top level exactly like the desktop's known-id filter).
	if byID["g-root"].ParentID != nil || byID["g-root"].Order != 0 {
		t.Fatalf("g-root = %+v, want root order 0", byID["g-root"])
	}
	if byID["g-ghost-child"].ParentID != nil || byID["g-ghost-child"].Order != 1 {
		t.Fatalf("dangling-parent group = %+v, want rendered at root order 1", byID["g-ghost-child"])
	}
	// Children of g-root keep slice order: g-child 0, sib-a 1, sib-b 2, empty 3.
	for id, want := range map[string]int{"g-child": 0, "g-sib-a": 1, "g-sib-b": 2, "g-empty": 3} {
		g := byID[id]
		if g.ParentID == nil || *g.ParentID != "g-root" || g.Order != want {
			t.Fatalf("%s = %+v, want parent g-root order %d", id, g, want)
		}
	}
	// Same-title siblings stay two independent groups (验收反例 2).
	if byID["g-sib-a"].Title != "同名" || byID["g-sib-b"].Title != "同名" || byID["g-sib-a"].ID == byID["g-sib-b"].ID {
		t.Fatalf("same-name siblings merged or retitled: %+v / %+v", byID["g-sib-a"], byID["g-sib-b"])
	}
	// Empty groups reach the tree so a client can render them without
	// reconstructing from session rows.
	if byID["g-empty"].Title != "空组" {
		t.Fatalf("empty group missing from tree: %+v", byID["g-empty"])
	}
	// Scope fields: global nodes carry null workspaceRoot.
	for _, id := range []string{"g-root", "g-child", "g-empty", "g-ghost-child"} {
		if byID[id].Scope != ScopeGlobal || byID[id].WorkspaceRoot != nil {
			t.Fatalf("%s scope/root = %+v, want global/null", id, byID[id])
		}
	}
	// Project node carries its workspace root.
	pg := byID["gp-1"]
	if pg.Scope != ScopeProject || pg.WorkspaceRoot == nil || *pg.WorkspaceRoot != `C:\proj\alpha` {
		t.Fatalf("project group = %+v, want project scope with root", pg)
	}
	// Display path root → node (显示便利字段, never a join key).
	child := byID["g-child"]
	if len(child.GroupPath) != 2 || child.GroupPath[0].ID != "g-root" || child.GroupPath[1].ID != "g-child" {
		t.Fatalf("g-child groupPath = %+v, want [g-root g-child]", child.GroupPath)
	}
	if len(byID["g-root"].GroupPath) != 1 || byID["g-root"].GroupPath[0].ID != "g-root" {
		t.Fatalf("g-root groupPath = %+v, want [g-root]", byID["g-root"].GroupPath)
	}
}

// TestProjectionSessionOrgFields pins the exact wire object for a grouped
// session: groupId/groupParentId/groupOrder/topicOrder/groupScope/
// groupWorkspaceRoot, serialized with nulls (protocol `string|null` /
// `integer|null`). Removing any field from SessionOrg deletes the wire key and
// the raw-JSON assertions go red.
func TestProjectionSessionOrgFields(t *testing.T) {
	p := NewProjection(projectionFixture())
	org := p.Project(ScopeGlobal, "", "t-child")
	if org == nil {
		t.Fatal("grouped global topic projected nil")
	}
	b, err := json.Marshal(org)
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(b, &row); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"groupId", "groupParentId", "groupOrder", "topicOrder", "groupScope", "groupWorkspaceRoot"} {
		if _, ok := row[key]; !ok {
			t.Fatalf("organization wire object lost key %q: %s", key, b)
		}
	}
	if row["groupId"] != "g-child" || row["groupParentId"] != "g-root" {
		t.Fatalf("group identity = %s, want g-child under g-root", b)
	}
	if row["groupOrder"] != float64(0) || row["topicOrder"] != float64(0) {
		t.Fatalf("orders = %s, want groupOrder 0 topicOrder 0", b)
	}
	if row["groupScope"] != "global" || row["groupWorkspaceRoot"] != nil {
		t.Fatalf("scope pair = %s, want global/null", b)
	}
	// Root-group member: parentId serializes null, not absent.
	org = p.Project(ScopeGlobal, "", "t-hot")
	b, _ = json.Marshal(org)
	if !strings.Contains(string(b), `"groupId":"g-root"`) || !strings.Contains(string(b), `"groupParentId":null`) {
		t.Fatalf("root-group member = %s, want g-root with null parent", b)
	}
}

// TestProjectionScopeNoCrossTalk is the 赤途 regression pin (验收反例 3):
// one topicID filed in BOTH a global group and a project group resolves to
// the global group for a global-scope session and to the project group (with
// its workspace root) for a project-scope session. Reverting to the old
// topicID-only table (first-seen wins, no scope) makes the project-side
// assertions red.
func TestProjectionScopeNoCrossTalk(t *testing.T) {
	p := NewProjection(projectionFixture())
	g := p.Project(ScopeGlobal, "", "t-both")
	if g == nil || g.GroupID == nil || *g.GroupID != "g-root" {
		t.Fatalf("global lookup = %+v, want group g-root", g)
	}
	if g.GroupWorkspaceRoot != nil {
		t.Fatalf("global lookup workspaceRoot = %v, want nil", g.GroupWorkspaceRoot)
	}
	pr := p.Project(ScopeProject, `C:\proj\alpha`, "t-both")
	if pr == nil || pr.GroupID == nil || *pr.GroupID != "gp-1" {
		t.Fatalf("project lookup = %+v, want group gp-1", pr)
	}
	if pr.GroupWorkspaceRoot == nil || *pr.GroupWorkspaceRoot != `C:\proj\alpha` {
		t.Fatalf("project lookup workspaceRoot = %v, want the project root", pr.GroupWorkspaceRoot)
	}
	if pr.GroupParentID != nil {
		t.Fatalf("project lookup parentId = %v, want nil (gp-1 is a root group)", pr.GroupParentID)
	}
	// GroupTitle mirrors the same scope-aware lookup (the old `group` field).
	if title := p.GroupTitle(ScopeGlobal, "", "t-both"); title != "1.常用" {
		t.Fatalf("global GroupTitle = %q, want 1.常用", title)
	}
	if title := p.GroupTitle(ScopeProject, `C:\proj\alpha`, "t-both"); title != "项目内组" {
		t.Fatalf("project GroupTitle = %q, want 项目内组", title)
	}
	// A project-scope lookup against an unregistered root stays empty — it
	// must NOT fall through to the global roster.
	if title := p.GroupTitle(ScopeProject, `C:\proj\other`, "t-both"); title != "" {
		t.Fatalf("unregistered-root GroupTitle = %q, want empty", title)
	}
}

// TestProjectionUngroupedTopicOrder pins the two "implement-first" decisions
// from the task body: topicOrder inside a group is the TopicIDs slice index
// (the order the desktop renders), and an ungrouped topic's topicOrder is its
// position in the scope's persisted topic list (GlobalTopics / project.Topics,
// pinned appended); topics absent from every list sit at the tail.
func TestProjectionUngroupedTopicOrder(t *testing.T) {
	p := NewProjection(projectionFixture())
	// Grouped: index into the group's TopicIDs.
	if org := p.Project(ScopeGlobal, "", "t-both"); org.TopicOrder != 1 {
		t.Fatalf("t-both topicOrder = %d, want 1 (second in g-root.TopicIDs)", org.TopicOrder)
	}
	// Ungrouped global: position in GlobalTopics (t-unfiled-1 → 0).
	if org := p.Project(ScopeGlobal, "", "t-unfiled-1"); org.GroupID != nil || org.TopicOrder != 0 {
		t.Fatalf("ungrouped global = %+v, want groupId null topicOrder 0", org)
	}
	// Unknown topic: the tail slot (the fixture lists two global topics, so
	// the tail index is 2).
	if org := p.Project(ScopeGlobal, "", "t-nowhere"); org.TopicOrder != 2 {
		t.Fatalf("unknown topic topicOrder = %d, want tail 2", org.TopicOrder)
	}
	// Ungrouped project: position in project.Topics.
	if org := p.Project(ScopeProject, `C:\proj\alpha`, "p-unfiled"); org.GroupID != nil || org.TopicOrder != 0 || org.GroupScope != ScopeProject {
		t.Fatalf("ungrouped project = %+v, want project scope topicOrder 0", org)
	}
	// A topic present only in PinnedTopics still gets a deterministic slot.
	f := projectionFixture()
	f.GlobalPinnedTopics = []string{"t-pinned-only"}
	p = NewProjection(f)
	if org := p.Project(ScopeGlobal, "", "t-pinned-only"); org.TopicOrder != 2 {
		t.Fatalf("pinned-only topicOrder = %d, want 2 (after GlobalTopics)", org.TopicOrder)
	}
}

// TestProjectionUnavailableRosterOmits (验收「缺名单」): a missing or null
// roster makes the projection unavailable — Project returns nil (senders omit
// the field), the tree answers empty, GroupTitle stays empty. No error, no
// fabricated levels.
func TestProjectionUnavailableRosterOmits(t *testing.T) {
	home := t.TempDir()
	SetHomeDir(func() string { return home })
	t.Cleanup(func() { SetHomeDir(nil) })
	p := LoadProjection()
	if p.Available() {
		t.Fatal("missing roster read as available")
	}
	if org := p.Project(ScopeGlobal, "", "t-x"); org != nil {
		t.Fatalf("Project on missing roster = %+v, want nil", org)
	}
	if title := p.GroupTitle(ScopeGlobal, "", "t-x"); title != "" {
		t.Fatalf("GroupTitle on missing roster = %q, want empty", title)
	}
	tree := p.Tree()
	if tree.Groups == nil || len(tree.Groups) != 0 {
		t.Fatalf("Tree on missing roster = %+v, want empty non-nil groups", tree)
	}
	b, _ := json.Marshal(tree)
	if string(b) != `{"groups":[]}` {
		t.Fatalf("missing-roster tree wire = %s, want {\"groups\":[]}", b)
	}
	// A literal `null` body reads the same as a missing file.
	if err := os.WriteFile(filepath.Join(home, ProjectsFile), []byte("null"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := LoadProjection(); p.Available() {
		t.Fatal("null roster body read as available")
	}
}

// TestProjectionEmptyRosterStaysAvailable (验收「空名单」形态): a readable
// roster with no groups at all keeps the projection AVAILABLE — rows still
// carry scope-only organization objects and the tree answers an empty list;
// the sender must not confuse "no groups" with "no roster".
func TestProjectionEmptyRosterStaysAvailable(t *testing.T) {
	home := t.TempDir()
	SetHomeDir(func() string { return home })
	t.Cleanup(func() { SetHomeDir(nil) })
	if err := os.WriteFile(filepath.Join(home, ProjectsFile), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := LoadProjection()
	if !p.Available() {
		t.Fatal("empty-but-readable roster read as unavailable")
	}
	org := p.Project(ScopeGlobal, "", "t-any")
	if org == nil {
		t.Fatal("empty-roster Project = nil, want a scope-only object")
	}
	if org.GroupID != nil || org.GroupScope != ScopeGlobal {
		t.Fatalf("empty-roster Project = %+v, want ungrouped global scope", org)
	}
	tree := p.Tree()
	if len(tree.Groups) != 0 {
		t.Fatalf("empty-roster tree = %+v, want no groups", tree.Groups)
	}
}

// TestLoadProjectionCacheFollowsHome pins the path-keyed roster cache: re-pointing
// the home resolver must re-read, never serve the previous store's roster
// (tests and embedded hosts re-point SetHomeDir). Both stores carry the SAME
// mtime on purpose: with the old mtime-only cache key the second read serves
// store A's roster and this goes red deterministically.
func TestLoadProjectionCacheFollowsHome(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	write := func(dir, id, title string) {
		f := File{GlobalGroups: []Group{{ID: id, Title: title}}}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ProjectsFile), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(dirA, "ga", "A组")
	stamp := time.Now()
	if err := os.Chtimes(filepath.Join(dirA, ProjectsFile), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	SetHomeDir(func() string { return dirA })
	t.Cleanup(func() { SetHomeDir(nil) })
	first := LoadProjection().Tree()
	if len(first.Groups) != 1 || first.Groups[0].ID != "ga" {
		t.Fatalf("first home tree = %+v, want ga", first.Groups)
	}
	write(dirB, "gb", "B组")
	if err := os.Chtimes(filepath.Join(dirB, ProjectsFile), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	SetHomeDir(func() string { return dirB })
	second := LoadProjection().Tree()
	if len(second.Groups) != 1 || second.Groups[0].ID != "gb" {
		t.Fatalf("re-pointed home tree = %+v, want gb (stale cache served the old store)", second.Groups)
	}
}

// TestSessionOwnerRules pins the ownership resolver the senders feed their
// lookups with: explicit scope wins, a legacy sidecar without scope follows a
// project-shaped root, builtin roots read as the global scope, and the
// listing context's fallback root only applies when the row carries nothing.
func TestSessionOwnerRules(t *testing.T) {
	home := t.TempDir()
	SetHomeDir(func() string { return home })
	t.Cleanup(func() { SetHomeDir(nil) })
	builtin := filepath.Join(home, "global-workspace")
	proj := t.TempDir()

	if scope, root := SessionOwner(ScopeGlobal, "", proj); scope != ScopeGlobal || root != "" {
		t.Fatalf("explicit global = (%q,%q), want global/empty", scope, root)
	}
	if scope, root := SessionOwner(ScopeProject, proj, ""); scope != ScopeProject || root == "" {
		t.Fatalf("explicit project = (%q,%q), want project/root", scope, root)
	}
	if scope, root := SessionOwner("", proj, ""); scope != ScopeProject || root == "" {
		t.Fatalf("legacy root-only = (%q,%q), want project/root", scope, root)
	}
	if scope, _ := SessionOwner("", builtin, ""); scope != ScopeGlobal {
		t.Fatalf("builtin-root legacy row = %q, want global", scope)
	}
	if scope, root := SessionOwner("", "", proj); scope != ScopeProject || root == "" {
		t.Fatalf("fallback root = (%q,%q), want project/root", scope, root)
	}
	if scope, _ := SessionOwner("", "", builtin); scope != ScopeGlobal {
		t.Fatalf("builtin fallback = %q, want global", scope)
	}
	if scope, _ := SessionOwner("", "", ""); scope != ScopeGlobal {
		t.Fatalf("nothing at all = %q, want global", scope)
	}
	// A project-scoped row with an empty root falls back to the listing root.
	if scope, root := SessionOwner(ScopeProject, "", proj); scope != ScopeProject || root == "" {
		t.Fatalf("project fallback = (%q,%q), want project/root", scope, root)
	}
}
