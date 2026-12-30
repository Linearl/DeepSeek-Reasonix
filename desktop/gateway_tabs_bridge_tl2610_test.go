package main

// tl2610 desktop-side protocol v2 tests: /tabs rows carry the scope-aware
// organization projection (赤途 guard on the gateway half), a NEW global
// session born from POST /tabs/open carries a topic ID and the default session
// title — never the workspace label "Global" — and the rename action's
// four-field binding guard refuses every mismatch before touching the
// registry.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	remote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
	"reasonix/internal/organization"
	"reasonix/internal/servepool"
)

// writeRosterTL2610 plants a roster in the isolated REASONIX_HOME store: the
// global side files t-2610-both in g-hot, the project side files the SAME
// t-2610-both in gp-1 — the cross-scope ghost shape the old topicID-only
// table resolved by first-seen order.
func writeRosterTL2610(t *testing.T, home, projRoot string) {
	t.Helper()
	f := organization.File{
		GlobalTopics: []string{"t-2610-global"},
		GlobalGroups: []organization.Group{
			{ID: "g-hot", Title: "1.常用", TopicIDs: []string{"t-2610-global", "t-2610-both"}},
			{ID: "g-empty", Title: "空组"},
		},
		Projects: []organization.Project{{
			Root:   projRoot,
			Topics: []string{"t-2610-proj"},
			Groups: []organization.Group{
				{ID: "gp-1", Title: "项目组", TopicIDs: []string{"t-2610-proj", "t-2610-both"}},
			},
		}},
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	orgDir := filepath.Join(home, "reasonix")
	if err := os.MkdirAll(orgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(orgDir, "desktop-projects.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	// The roster cache is keyed by path + mtime. Test setup (addProject,
	// catalog sync) may write the same file within the coarse Windows
	// timestamp tick, which would serve the pre-roster content; stamp a
	// distinct mtime so the planted roster is the version every reader sees.
	stamp := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

// TestTabsRowsCarryOrganizationTL2610 pins the tab-row projection: every row
// carries organization resolved by the tab's REAL ownership. The red anchors:
// a project-scope tab whose topic is ALSO filed in a global group must show
// the PROJECT group (the old first-seen topicID map answered the global group
// — restoring it flips tab-both-proj red), and the wire object keeps all six
// keys.
func TestTabsRowsCarryOrganizationTL2610(t *testing.T) {
	home := isolateDesktopUserDirs(t)
	projRoot := t.TempDir()
	writeRosterTL2610(t, home, projRoot)
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"tab-hot":         {ID: "tab-hot", Scope: "global", TopicID: "t-2610-global", DisabledMCP: map[string]ServerView{}},
			"tab-proj":        {ID: "tab-proj", Scope: "project", WorkspaceRoot: projRoot, TopicID: "t-2610-proj", DisabledMCP: map[string]ServerView{}},
			"tab-both-global": {ID: "tab-both-global", Scope: "global", TopicID: "t-2610-both", DisabledMCP: map[string]ServerView{}},
			"tab-both-proj":   {ID: "tab-both-proj", Scope: "project", WorkspaceRoot: projRoot, TopicID: "t-2610-both", DisabledMCP: map[string]ServerView{}},
			"tab-none":        {ID: "tab-none", Scope: "global", TopicID: "t-2610-nowhere", DisabledMCP: map[string]ServerView{}},
		},
		tabOrder:    []string{"tab-hot", "tab-proj", "tab-both-global", "tab-both-proj", "tab-none"},
		activeTabID: "tab-hot",
	}
	entries, err := app.gatewayTabList()
	if err != nil {
		t.Fatalf("gatewayTabList: %v", err)
	}
	byID := map[string]servepool.TabListEntry{}
	for _, e := range entries {
		byID[e.TabID] = e
	}
	check := func(tabID, wantGroup string, wantOrg *organization.SessionOrg) {
		t.Helper()
		e, ok := byID[tabID]
		if !ok {
			t.Fatalf("tab %q missing from the list", tabID)
		}
		if e.Group != wantGroup {
			t.Fatalf("tab %q group = %q, want %q", tabID, e.Group, wantGroup)
		}
		if wantOrg == nil {
			if e.Organization != nil {
				t.Fatalf("tab %q organization = %+v, want nil", tabID, e.Organization)
			}
			return
		}
		if e.Organization == nil {
			t.Fatalf("tab %q organization missing, want %+v", tabID, wantOrg)
		}
		got := e.Organization
		if got.GroupID == nil || *got.GroupID != *wantOrg.GroupID {
			t.Fatalf("tab %q groupId = %v, want %v", tabID, got.GroupID, wantOrg.GroupID)
		}
		if got.GroupScope != wantOrg.GroupScope {
			t.Fatalf("tab %q groupScope = %q, want %q", tabID, got.GroupScope, wantOrg.GroupScope)
		}
		if (got.GroupWorkspaceRoot == nil) != (wantOrg.GroupWorkspaceRoot == nil) ||
			(got.GroupWorkspaceRoot != nil && *got.GroupWorkspaceRoot != *wantOrg.GroupWorkspaceRoot) {
			t.Fatalf("tab %q groupWorkspaceRoot = %v, want %v", tabID, got.GroupWorkspaceRoot, wantOrg.GroupWorkspaceRoot)
		}
	}
	rootStr := projRoot
	globalStr := "g-hot"
	check("tab-hot", "1.常用", &organization.SessionOrg{GroupID: &globalStr, GroupScope: "global"})
	hot := byID["tab-hot"].Organization
	if hot.GroupWorkspaceRoot != nil {
		t.Fatalf("global tab workspaceRoot = %v, want nil", hot.GroupWorkspaceRoot)
	}
	projStr := "gp-1"
	check("tab-proj", "项目组", &organization.SessionOrg{GroupID: &projStr, GroupScope: "project", GroupWorkspaceRoot: &rootStr})
	// The ghost pair: same topic, two scopes, two different groups.
	check("tab-both-global", "1.常用", &organization.SessionOrg{GroupID: &globalStr, GroupScope: "global"})
	check("tab-both-proj", "项目组", &organization.SessionOrg{GroupID: &projStr, GroupScope: "project", GroupWorkspaceRoot: &rootStr})
	// Unfiled row: organization present with groupId null (pointer nil on the
	// wire), never omitted while the roster is readable.
	none := byID["tab-none"].Organization
	if none == nil || none.GroupID != nil {
		t.Fatalf("unfiled tab organization = %+v, want present with null groupId", none)
	}
	if byID["tab-none"].Group != "" {
		t.Fatalf("unfiled tab group = %q, want empty", byID["tab-none"].Group)
	}

	// Wire-shape anchor: the marshaled row keeps every protocol key.
	b, err := json.Marshal(byID["tab-both-proj"])
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(b, &row); err != nil {
		t.Fatal(err)
	}
	orgMap, ok := row["organization"].(map[string]any)
	if !ok {
		t.Fatalf("tab row organization missing on the wire: %s", b)
	}
	for _, key := range []string{"groupId", "groupParentId", "groupOrder", "topicOrder", "groupScope", "groupWorkspaceRoot"} {
		if _, present := orgMap[key]; !present {
			t.Fatalf("tab row organization lost key %q (field deleted?): %s", key, b)
		}
	}
	if orgMap["groupId"] != "gp-1" {
		t.Fatalf("tab row organization groupId = %v, want gp-1", orgMap["groupId"])
	}
	if root, _ := orgMap["groupWorkspaceRoot"].(string); root != projRoot && root != filepath.Clean(projRoot) {
		t.Fatalf("tab row organization workspaceRoot = %v, want %q", orgMap["groupWorkspaceRoot"], projRoot)
	}
}

// TestRemoteOpenNewGlobalCarriesDefaultTitleTL2610 (验收反例 6): a remote
// open of a NEW global session returns a stable topic ID and the default
// session title — never the workspace label "Global" — and the SAME identity
// and title reappear on the subsequent list read.
func TestRemoteOpenNewGlobalCarriesDefaultTitleTL2610(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{
		registry:    remote.NewRegistry(),
		tabs:        map[string]*WorkspaceTab{},
		tabOrder:    []string{},
		activeTabID: "",
	}
	resp := app.gatewayTabOpen(servepool.TabOpenRequest{Scope: "global", DeviceID: "dev-tl2610"})
	if resp.Code != "" || resp.Entry == nil {
		t.Fatalf("remote global open = %+v, want a tab entry", resp)
	}
	entry := resp.Entry
	if entry.TopicID == "" {
		t.Fatal("new global session entry carries no topicId (GC could not address it)")
	}
	if entry.Title == "" || entry.Title == globalWorkspaceTabLabel {
		t.Fatalf("new global session title = %q, want the default session title, not the workspace label", entry.Title)
	}
	if entry.Title != defaultTopicTitle {
		t.Fatalf("new global session title = %q, want defaultTopicTitle %q", entry.Title, defaultTopicTitle)
	}
	if entry.DesktopLabel != entry.Title {
		t.Fatalf("desktopLabel = %q, want the same default title %q", entry.DesktopLabel, entry.Title)
	}
	// The topic-title registry holds the default so renames and the desktop
	// sidebar agree (and the title cannot decay back to the workspace label).
	if got := loadTopicTitle("", entry.TopicID); got != defaultTopicTitle {
		t.Fatalf("registry title = %q, want %q", got, defaultTopicTitle)
	}
	// GET /tabs: the same row, same identity, same title.
	list, err := app.gatewayTabList()
	if err != nil {
		t.Fatalf("gatewayTabList: %v", err)
	}
	found := false
	for _, e := range list {
		if e.TabID == entry.TabID {
			found = true
			if e.TopicID != entry.TopicID || e.Title != entry.Title {
				t.Fatalf("list row = (%q,%q), want the open response's (%q,%q)", e.TopicID, e.Title, entry.TopicID, entry.Title)
			}
		}
	}
	if !found {
		t.Fatalf("opened tab %q missing from the tab list", entry.TabID)
	}

	// An explicit topic request keeps its identity untouched.
	resp = app.gatewayTabOpen(servepool.TabOpenRequest{Scope: "global", TopicID: "t-2610-keep"})
	if resp.Code != "" || resp.Entry == nil || resp.Entry.TopicID != "t-2610-keep" {
		t.Fatalf("open with explicit topic = %+v, want the requested topicId preserved", resp)
	}
}

// newRenameFixtureTL2610 isolates dirs, seeds a global topic with a registry
// title and an open tab bound to it, and returns the pieces the rename tests
// assert against.
func newRenameFixtureTL2610(t *testing.T) (*App, *WorkspaceTab, string, string) {
	t.Helper()
	isolateDesktopUserDirs(t)
	globalDir := desktopSessionDir("")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeTopicSessionWithPrompt(t, globalDir, "tl2610-rename.jsonl", "t-2610-rename", "旧名", "", "rename question", time.Now())
	if err := ensureTopicIndexed("global", "", "t-2610-rename", "旧名", topicTitleSourceAuto); err != nil {
		t.Fatalf("seed topic registry: %v", err)
	}
	app := NewApp()
	tab := &WorkspaceTab{
		ID: "tab-rename", Scope: "global", TopicID: "t-2610-rename",
		SessionPath: path, SessionGeneration: 2, DisabledMCP: map[string]ServerView{},
	}
	app.mu.Lock()
	app.tabs[tab.ID] = tab
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID
	app.mu.Unlock()
	return app, tab, path, tabBindVersion(2)
}

func renameBodyTL2610(t *testing.T, title, topicID, sessionPath, bindVersion string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]string{
		"title": title, "topicId": topicID, "sessionPath": sessionPath, "bindVersion": bindVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestTabActionRenameSuccessTL2610 (验收「重命名」成功半): a fully bound
// rename writes the registry via App.RenameTopic — the tab row, the desktop
// label source and the registry all flip to the new title, and the session
// file name is untouched.
func TestTabActionRenameSuccessTL2610(t *testing.T) {
	app, tab, path, bv := newRenameFixtureTL2610(t)
	resp := app.gatewayTabAction(tab.ID, "rename", "", renameBodyTL2610(t, "新名字", "t-2610-rename", path, bv))
	if resp.Code != "" || resp.Entry == nil {
		t.Fatalf("rename = %+v, want a success entry", resp)
	}
	if resp.Entry.Title != "新名字" || resp.Entry.DesktopLabel != "新名字" {
		t.Fatalf("renamed entry = (%q,%q), want 新名字", resp.Entry.Title, resp.Entry.DesktopLabel)
	}
	if resp.Entry.DesktopLabelSource != topicTitleSourceManual {
		t.Fatalf("desktopLabelSource = %q, want manual", resp.Entry.DesktopLabelSource)
	}
	if got := loadTopicTitle("", "t-2610-rename"); got != "新名字" {
		t.Fatalf("registry title after rename = %q, want 新名字 (rename must land in the registry, not a cache)", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("session file vanished after rename: %v", err)
	}
	if base := filepath.Base(path); base != "tl2610-rename.jsonl" {
		t.Fatalf("session file name changed to %q; renames must not touch file names", base)
	}
}

// TestTabActionRenameBindingMismatchTL2610 (破坏即红 anchors): each of the
// four binding fields mismatching refuses with bind_conflict BEFORE any side
// effect — the registry keeps the old title. Removing any single guard from
// tabActionRename flips its case green-tolerant and this test red.
func TestTabActionRenameBindingMismatchTL2610(t *testing.T) {
	app, tab, path, bv := newRenameFixtureTL2610(t)
	cases := []struct {
		name        string
		tabID       string
		topicID     string
		sessionPath string
		bindVersion string
		wantStatus  int
		wantCode    string
	}{
		{"wrong topic", tab.ID, "t-other", path, bv, 409, "bind_conflict"},
		{"wrong session path", tab.ID, "t-2610-rename", filepath.Join(filepath.Dir(path), "other.jsonl"), bv, 409, "bind_conflict"},
		{"stale bind version", tab.ID, "t-2610-rename", path, bv + "x", 409, "bind_conflict"},
		{"unknown tab route", "tab-other", "t-2610-rename", path, bv, 404, "tab_not_found"},
	}
	for _, tc := range cases {
		resp := app.gatewayTabAction(tc.tabID, "rename", "", renameBodyTL2610(t, "新名字", tc.topicID, tc.sessionPath, tc.bindVersion))
		if resp.Status != tc.wantStatus || resp.Code != tc.wantCode {
			t.Fatalf("%s: rename = %+v, want %d %s", tc.name, resp, tc.wantStatus, tc.wantCode)
		}
		if got := loadTopicTitle("", "t-2610-rename"); got != "旧名" {
			t.Fatalf("%s: registry title = %q after a refused rename, want 旧名 (side effect on a mismatch!)", tc.name, got)
		}
	}
}

// TestTabActionRenameBadBodyTL2610: a missing field, an empty body and a
// broken body are 400 invalid_body; an unknown tab with a valid body is 404
// tab_not_found — never a silent rename of nothing.
func TestTabActionRenameBadBodyTL2610(t *testing.T) {
	app, tab, path, bv := newRenameFixtureTL2610(t)
	if resp := app.gatewayTabAction(tab.ID, "rename", "", nil); resp.Status != 400 || resp.Code != "invalid_body" {
		t.Fatalf("empty body = %+v, want 400 invalid_body", resp)
	}
	if resp := app.gatewayTabAction(tab.ID, "rename", "", []byte("{broken")); resp.Status != 400 || resp.Code != "invalid_body" {
		t.Fatalf("broken body = %+v, want 400 invalid_body", resp)
	}
	if resp := app.gatewayTabAction(tab.ID, "rename", "", renameBodyTL2610(t, "新名字", "", path, bv)); resp.Status != 400 || resp.Code != "invalid_body" {
		t.Fatalf("missing topicId = %+v, want 400 invalid_body", resp)
	}
	if resp := app.gatewayTabAction("tab-unknown", "rename", "", renameBodyTL2610(t, "新名字", "t-2610-rename", path, bv)); resp.Status != 404 || resp.Code != "tab_not_found" {
		t.Fatalf("unknown tab = %+v, want 404 tab_not_found", resp)
	}
}

// TestServePoolSessionsRowsCarryOrganizationTL2610 pins the fourth sending
// point — the desktop's parameterized /sessions rows (virtual global +
// stopped/virtual projects): each row's organization resolves by the
// session's own ownership. The ghost topic filed on BOTH sides reads as the
// project group in the project list and the global group in the Global list;
// the old topicID-only table answered the global group in both — restoring it
// flips the project-list assertions red.
func TestServePoolSessionsRowsCarryOrganizationTL2610(t *testing.T) {
	home := isolateDesktopUserDirs(t)
	app := NewApp()
	projectRoot := t.TempDir()
	if err := addProject(projectRoot, "TL2610 Project"); err != nil {
		t.Fatalf("add project: %v", err)
	}
	projectDir := desktopSessionDir(projectRoot)
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	globalDir := desktopSessionDir("")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTopicSessionWithPrompt(t, projectDir, "tl2610-a.jsonl", "t-2610-proj", "项目标题A", projectRoot, "project question alpha", time.Now().Add(-2*time.Hour))
	writeTopicSessionWithPrompt(t, projectDir, "tl2610-ghost.jsonl", "t-2610-both", "幽灵标题", projectRoot, "ghost question", time.Now().Add(-2*time.Hour))
	writeTopicSessionWithPrompt(t, globalDir, "tl2610-g.jsonl", "t-2610-global", "全局标题", "", "global question", time.Now())
	writeTopicSessionWithPrompt(t, globalDir, "tl2610-gboth.jsonl", "t-2610-both", "幽灵标题", "", "global ghost question", time.Now())

	installSessionCatalogForTest(t, app, projectDir, "project", projectRoot)
	reconcileSessionCatalogForTest(t, app, globalDir, "global", "")
	if err := syncSessionCatalogMetadata(app, context.Background(), app.sessionCatalog.Load()); err != nil {
		t.Fatalf("sync session catalog metadata: %v", err)
	}
	// Plant the roster LAST (after every projects-file writer above) so the
	// planted groups are the last word on disk; the helper stamps a distinct
	// mtime on top.
	writeRosterTL2610(t, home, projectRoot)

	projRows, err := app.servePoolSessionsForRoot(projectRoot)
	if err != nil {
		t.Fatalf("project list: %v", err)
	}
	projByName := map[string]servepool.SessionEntry{}
	for _, e := range projRows {
		projByName[e.Name] = e
	}
	a, ok := projByName["tl2610-a"]
	if !ok {
		t.Fatalf("project list missing tl2610-a: %+v", projRows)
	}
	if a.Organization == nil || a.Organization.GroupID == nil || *a.Organization.GroupID != "gp-1" || a.Organization.GroupScope != "project" {
		// Diagnostics: dump what the projection loaded and what sits on disk,
		// so a stale/clobbered roster is visible in the failure itself.
		diag := ""
		if raw, err := os.ReadFile(filepath.Join(config.ReasonixHomeDir(), organization.ProjectsFile)); err == nil {
			diag = string(raw)
		} else {
			diag = "read err: " + err.Error()
		}
		t.Fatalf("tl2610-a organization = %+v, want gp-1/project; home=%q tree=%+v file=%s",
			a.Organization, config.ReasonixHomeDir(), organization.LoadProjection().Tree(), diag)
	}
	if a.Group != "项目组" {
		t.Fatalf("tl2610-a group = %q, want 项目组", a.Group)
	}
	if a.Organization.GroupWorkspaceRoot == nil || *a.Organization.GroupWorkspaceRoot != projectRoot && *a.Organization.GroupWorkspaceRoot != filepath.Clean(projectRoot) {
		t.Fatalf("tl2610-a workspaceRoot = %v, want %q", a.Organization.GroupWorkspaceRoot, projectRoot)
	}
	ghost, ok := projByName["tl2610-ghost"]
	if !ok {
		t.Fatalf("project list missing tl2610-ghost: %+v", projRows)
	}
	if ghost.Organization == nil || ghost.Organization.GroupID == nil || *ghost.Organization.GroupID != "gp-1" || ghost.Group != "项目组" {
		t.Fatalf("ghost row in project list = (%q,%+v), want the project group (scope-blind lookup regression)", ghost.Group, ghost.Organization)
	}

	globalRows, err := app.servePoolSessionsForRoot("")
	if err != nil {
		t.Fatalf("global list: %v", err)
	}
	globalByName := map[string]servepool.SessionEntry{}
	for _, e := range globalRows {
		globalByName[e.Name] = e
	}
	g, ok := globalByName["tl2610-g"]
	if !ok {
		t.Fatalf("global list missing tl2610-g: %+v", globalRows)
	}
	if g.Organization == nil || g.Organization.GroupID == nil || *g.Organization.GroupID != "g-hot" || g.Organization.GroupScope != "global" || g.Organization.GroupWorkspaceRoot != nil {
		t.Fatalf("tl2610-g organization = %+v, want g-hot/global/null-root", g.Organization)
	}
	gboth, ok := globalByName["tl2610-gboth"]
	if !ok {
		t.Fatalf("global list missing tl2610-gboth: %+v", globalRows)
	}
	if gboth.Organization == nil || gboth.Organization.GroupID == nil || *gboth.Organization.GroupID != "g-hot" || gboth.Group != "1.常用" {
		t.Fatalf("ghost row in global list = (%q,%+v), want the global group", gboth.Group, gboth.Organization)
	}
}
