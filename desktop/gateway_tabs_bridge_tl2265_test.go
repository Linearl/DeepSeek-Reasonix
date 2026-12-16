package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/organization"
)

// tl2265 desktop-side tests: GET /tabs rows carry the session-group title the
// desktop sidebar files each topic under. The lookup rides the shared
// organization roster (loadSessionGroupTitles → organization.LoadFileCached —
// the same source serve /sessions and the virtual-project /sessions rows use),
// keyed by the tab's TopicID. Unfiled topics (and tabs without a topic) stay
// empty, which the omitempty tag drops from the wire.

// writeRosterTL2265 plants a minimal organization roster in the isolated
// REASONIX_HOME: one global session group and one per-project session group,
// with topic-both filed in BOTH (global first wins — the same first-seen
// order serve /sessions applies).
func writeRosterTL2265(t *testing.T, home, projRoot string) {
	t.Helper()
	f := organization.File{
		GlobalGroups: []organization.Group{{
			ID: "g-hot", Title: "1.常用", TopicIDs: []string{"topic-hot", "topic-both"},
		}},
		Projects: []organization.Project{{
			Root: projRoot,
			Groups: []organization.Group{{
				ID: "g-proj", Title: "项目内组", TopicIDs: []string{"topic-proj", "topic-both"},
			}},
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
	if err := os.WriteFile(filepath.Join(orgDir, "desktop-projects.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// newTabsGroupFixtureTL2265 isolates user dirs, plants the roster, and
// returns an app holding four tabs: a global-grouped one, a project-grouped
// one, a doubly-filed one, and an unfiled one.
func newTabsGroupFixtureTL2265(t *testing.T) *App {
	t.Helper()
	home := isolateDesktopUserDirs(t)
	projRoot := filepath.Join(home, "work", "proj")
	writeRosterTL2265(t, home, projRoot)
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"tab-hot": {
				ID: "tab-hot", Scope: "global", TopicID: "topic-hot",
				DisabledMCP: map[string]ServerView{},
			},
			"tab-proj": {
				ID: "tab-proj", Scope: "project", WorkspaceRoot: projRoot, TopicID: "topic-proj",
				DisabledMCP: map[string]ServerView{},
			},
			"tab-both": {
				ID: "tab-both", Scope: "global", TopicID: "topic-both",
				DisabledMCP: map[string]ServerView{},
			},
			"tab-none": {
				ID: "tab-none", Scope: "global", TopicID: "topic-none",
				DisabledMCP: map[string]ServerView{},
			},
		},
		tabOrder:    []string{"tab-hot", "tab-proj", "tab-both", "tab-none"},
		activeTabID: "tab-hot",
	}
	return app
}

func groupByTabTL2265(t *testing.T, app *App) map[string]string {
	t.Helper()
	entries, err := app.gatewayTabList()
	if err != nil {
		t.Fatalf("gatewayTabList: %v", err)
	}
	out := map[string]string{}
	for _, e := range entries {
		out[e.TabID] = e.Group
	}
	return out
}

// TestTabsGroupFillTL2265 (验收矩阵 B1/B2/B4): each tab's row carries the
// group title its topic files under — a global group for global tabs, a
// per-project group for project tabs — and a topic filed in both groups reads
// as the GLOBAL group (first-seen wins, the same order serve /sessions
// applies, so proxy mode and direct mode cannot disagree). If the desktop
// fill line is deleted or repointed at a different source (e.g. project-group
// titles), B1/B2/B4 go red.
func TestTabsGroupFillTL2265(t *testing.T) {
	app := newTabsGroupFixtureTL2265(t)
	got := groupByTabTL2265(t, app)
	// B1: global group title reaches the row.
	if got["tab-hot"] != "1.常用" {
		t.Fatalf("global-grouped tab group = %q, want 1.常用 (got map %v)", got["tab-hot"], got)
	}
	// B2: per-project group title reaches the row.
	if got["tab-proj"] != "项目内组" {
		t.Fatalf("project-grouped tab group = %q, want 项目内组 (got map %v)", got["tab-proj"], got)
	}
	// B4: doubly-filed topic resolves to the global group (first seen wins).
	if got["tab-both"] != "1.常用" {
		t.Fatalf("doubly-filed tab group = %q, want global 1.常用 (got map %v)", got["tab-both"], got)
	}
}

// TestTabsUnfiledGroupEmptyTL2265 (验收矩阵 B3·破坏即红对偶): a topic the
// roster does not file — and a tab without any topic — carry an empty Group,
// and the marshaled wire row keeps the group KEY with an empty-string value
// (key-always-present, ProjectState.Group alignment). A missing key or a
// mis-sourced fallback title breaks this.
func TestTabsUnfiledGroupEmptyTL2265(t *testing.T) {
	app := newTabsGroupFixtureTL2265(t)
	got := groupByTabTL2265(t, app)
	if got["tab-none"] != "" {
		t.Fatalf("unfiled tab group = %q, want empty (got map %v)", got["tab-none"], got)
	}
	entry, ok := app.gatewayTabEntry("tab-none")
	if !ok {
		t.Fatal("unfiled tab vanished from its own snapshot")
	}
	b, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(b, &row); err != nil {
		t.Fatalf("entry wire shape broken: %v (%s)", err, b)
	}
	if gotKey, present := row["group"]; !present || gotKey != "" {
		t.Fatalf("unfiled entry wire row group = (%v, %v), want key present with empty string: %s", gotKey, present, b)
	}
	// A tab with no topic at all stays unfiled too (the empty-topic guard
	// keeps a whitespace topicID from becoming a lookup hit on "").
	app.mu.Lock()
	app.tabs["tab-blank"] = &WorkspaceTab{ID: "tab-blank", Scope: "global", TopicID: "   ",
		DisabledMCP: map[string]ServerView{}}
	app.mu.Unlock()
	got = groupByTabTL2265(t, app)
	if got["tab-blank"] != "" {
		t.Fatalf("blank-topic tab group = %q, want empty (got map %v)", got["tab-blank"], got)
	}
}
