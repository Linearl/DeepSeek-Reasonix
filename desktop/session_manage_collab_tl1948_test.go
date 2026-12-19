package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/i18n"
)

// tl1948: end-to-end reproduction, legacy degradation, dual red-when-removed,
// normal zero-regression, and three-locale error tests for move_topic_to_group.

func seedSessionFileWithMeta(t *testing.T, dir, name string, mutate func(*agent.BranchMeta)) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(`{"type":"append","message":{"role":"user","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := agent.UpdateBranchMeta(path, false, func(m *agent.BranchMeta) error {
		if mutate != nil {
			mutate(m)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return path
}

func decodeMoveToolResult(t *testing.T, raw string) (string, agent.MoveTopicToGroupResult) {
	t.Helper()
	var payload struct {
		Status string                       `json:"status"`
		Result agent.MoveTopicToGroupResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("unmarshal move_topic_to_group output: %v\nraw=%s", err, raw)
	}
	return payload.Status, payload.Result
}

// Acceptance 1a: Exact reproduction of the 2026-12-03 incident — two cross-project
// Heartbeat sessions under <state>/projects/<slug>/sessions moved from a global
// caller via both topic_id and contact_id targets.
func TestTL1948MoveTopicToGroupCrossProjectByTopicAndContactID(t *testing.T) {
	isolateDesktopUserDirs(t)
	novelRoot := t.TempDir()
	if err := addProject(novelRoot, "ai-novel"); err != nil {
		t.Fatal(err)
	}
	const (
		topic1   = "topic_20261104-113344_105e2f4014eccce9"
		contact1 = "sc_c6c1e3517b3bd0e442ed9979"
		topic2   = "topic_20261105-015958_6411f489daf1d16a"
		contact2 = "sc_72eee0a85f7ea54c75960156"
	)
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		idx := projectIndexByRoot(f.Projects, novelRoot)
		f.Projects[idx].Topics = []string{topic1, topic2}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	novelSessDir := config.ProjectSessionDir(novelRoot)
	seedSessionFileWithMeta(t, novelSessDir, "20261104-113347-novel1.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = topic1
		m.TopicTitle = "Heartbeat: 玫瑰窃贼守护"
		m.ContactID = contact1
		m.Scope = "project"
		m.WorkspaceRoot = novelRoot
	})
	seedSessionFileWithMeta(t, novelSessDir, "20261105-020001-novel2.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = topic2
		m.TopicTitle = "Heartbeat: 玫瑰窃贼完整版补章"
		m.ContactID = contact2
		m.Scope = "project"
		m.WorkspaceRoot = novelRoot
	})

	app := NewApp()
	app.ctx = context.Background()
	tool := agent.NewMoveTopicToGroupTool(agent.SessionCollabConfig{
		Enabled:       true,
		SessionDir:    desktopSessionDir(""),
		WorkspaceRoot: globalWorkspaceRoot(),
	}, app.moveCollabTopicToGroup)

	// Move topic1 by topic_id, then re-verify by contact_id; move topic2 by contact_id.
	out1, err := tool.Execute(t.Context(), []byte(`{"target":"`+topic1+`","group":"5.定时任务"}`))
	if err != nil {
		t.Fatalf("move by topic_id failed: %v", err)
	}
	status1, res1 := decodeMoveToolResult(t, out1)
	if status1 != "moved" || res1.Scope != "project" || !sameProjectRoot(res1.ProjectRoot, novelRoot) {
		t.Fatalf("topic1 move result = (%q, %#v), want moved in project %q", status1, res1, novelRoot)
	}

	out1b, err := tool.Execute(t.Context(), []byte(`{"target":"`+contact1+`","group":"5.定时任务"}`))
	if err != nil {
		t.Fatalf("move by contact_id (already_filed) failed: %v", err)
	}
	if status1b, _ := decodeMoveToolResult(t, out1b); status1b != "already_filed" {
		t.Fatalf("contact1 repeat status = %q, want already_filed", status1b)
	}

	out2, err := tool.Execute(t.Context(), []byte(`{"target":"`+contact2+`","group":"5.定时任务"}`))
	if err != nil {
		t.Fatalf("move topic2 by contact_id failed: %v", err)
	}
	status2, res2 := decodeMoveToolResult(t, out2)
	if status2 != "moved" || res2.Scope != "project" || !sameProjectRoot(res2.ProjectRoot, novelRoot) {
		t.Fatalf("topic2 move result = (%q, %#v), want moved in project %q", status2, res2, novelRoot)
	}

	groups, err := app.ListProjectGroups("project", novelRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Title != "5.定时任务" || !reflect.DeepEqual(groups[0].TopicIDs, []string{topic1, topic2}) {
		t.Fatalf("project groups = %#v, want 5.定时任务 containing [%s, %s]", groups, topic1, topic2)
	}
}

// Acceptance 1b & 1c: Legacy sessions missing workspace_root/scope (and sessions
// whose project attribution degrades to <state>/projects) must NOT fail with
// `project ".../projects" not found` — they resolve to their registered project
// when discoverable, or degrade cleanly to global scope when orphaned.
func TestTL1948MoveTopicToGroupLegacyMissingWorkspaceRootAndFallback(t *testing.T) {
	isolateDesktopUserDirs(t)
	regRoot := t.TempDir()
	if err := addProject(regRoot, "Registered"); err != nil {
		t.Fatal(err)
	}
	projectsStorageDir := filepath.Join(config.MemoryUserDir(), "projects")

	// Legacy #1: under a registered project's session dir, missing BOTH scope
	// and workspace_root in .meta (and not even pre-listed in desktop-projects.json).
	regSessDir := config.ProjectSessionDir(regRoot)
	legacyRegPath := seedSessionFileWithMeta(t, regSessDir, "legacy-no-ws.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = "topic_legacy_registered_no_ws"
		m.TopicTitle = "Legacy Registered Missing Root"
		m.ContactID = "sc_legacy_reg_001"
		// Deliberately leave m.Scope and m.WorkspaceRoot empty.
	})

	// Legacy #2: under an UNREGISTERED orphan project slug dir, missing scope
	// and workspace_root in .meta.
	orphanSessDir := filepath.Join(projectsStorageDir, "orphan-legacy-proj", "sessions")
	legacyOrphanPath := seedSessionFileWithMeta(t, orphanSessDir, "legacy-orphan.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = "topic_legacy_orphan_no_ws"
		m.TopicTitle = "Legacy Orphan Missing Root"
		m.ContactID = "sc_legacy_orphan_002"
		// Deliberately leave m.Scope and m.WorkspaceRoot empty.
	})

	app := NewApp()
	app.ctx = context.Background()
	tool := agent.NewMoveTopicToGroupTool(agent.SessionCollabConfig{
		Enabled:       true,
		SessionDir:    desktopSessionDir(""),
		WorkspaceRoot: globalWorkspaceRoot(),
	}, app.moveCollabTopicToGroup)

	// 1. Registered project dir legacy session resolves to its project scope.
	outReg, err := tool.Execute(t.Context(), []byte(`{"target":"topic_legacy_registered_no_ws","group":"5.定时任务"}`))
	if err != nil {
		t.Fatalf("legacy registered session move failed: %v", err)
	}
	statusReg, resReg := decodeMoveToolResult(t, outReg)
	if statusReg != "moved" || resReg.Scope != "project" || !sameProjectRoot(resReg.ProjectRoot, regRoot) {
		t.Fatalf("legacy registered move = (%q, %#v), want moved in project %q", statusReg, resReg, regRoot)
	}

	// 2. Orphan legacy session (missing workspace_root, unregistered project dir)
	//    degrades to global scope instead of failing.
	outOrphan, err := tool.Execute(t.Context(), []byte(`{"target":"sc_legacy_orphan_002","group":"5.定时任务"}`))
	if err != nil {
		t.Fatalf("legacy orphan session move failed: %v", err)
	}
	statusOrphan, resOrphan := decodeMoveToolResult(t, outOrphan)
	if statusOrphan != "moved" || resOrphan.Scope != "global" || resOrphan.ProjectRoot != "" {
		t.Fatalf("legacy orphan move = (%q, %#v), want degraded global scope", statusOrphan, resOrphan)
	}
	globalGroups, err := app.ListProjectGroups("global", "")
	if err != nil {
		t.Fatal(err)
	}
	foundOrphan := false
	for _, g := range globalGroups {
		if g.Title == "5.定时任务" && session.GroupContainsTopic(g, "topic_legacy_orphan_no_ws") {
			foundOrphan = true
		}
	}
	if !foundOrphan {
		t.Fatalf("orphan legacy topic not filed in global group 5.定时任务: %#v", globalGroups)
	}

	// 3. Corrupt caller input naming <state>/projects itself (the exact legacy bug
	//    payload) must STILL heal: registered session lands in its project,
	//    unregistered orphan degrades to global.
	resHealReg, err := app.moveCollabTopicToGroup("topic_legacy_registered_no_ws", legacyRegPath, "project", projectsStorageDir, "", "Recovered Group")
	if err != nil {
		t.Fatalf("moveCollabTopicToGroup with corrupt projects dir (registered) failed: %v", err)
	}
	if resHealReg.Scope != "project" || !sameProjectRoot(resHealReg.ProjectRoot, regRoot) {
		t.Fatalf("healed registered target = %#v, want project %q", resHealReg, regRoot)
	}

	resHealOrphan, err := app.moveCollabTopicToGroup("topic_legacy_orphan_no_ws", legacyOrphanPath, "project", projectsStorageDir, "", "Recovered Global")
	if err != nil {
		t.Fatalf("moveCollabTopicToGroup with corrupt projects dir (orphan) failed: %v", err)
	}
	if resHealOrphan.Scope != "global" || resHealOrphan.ProjectRoot != "" {
		t.Fatalf("healed orphan target = %#v, want global", resHealOrphan)
	}
}

// Twin scan guard: desktop/session_collab.go collabRoster() and
// projectRootForSessionDir() must not return <state>/projects either.
func TestTL1948CollabRosterAndProjectRootForSessionDir(t *testing.T) {
	isolateDesktopUserDirs(t)
	regRoot := t.TempDir()
	if err := addProject(regRoot, "Registered"); err != nil {
		t.Fatal(err)
	}
	projectsStorageDir := filepath.Join(config.MemoryUserDir(), "projects")

	regSessDir := config.ProjectSessionDir(regRoot)
	seedSessionFileWithMeta(t, regSessDir, "reg.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = "topic_roster_reg"
		m.TopicTitle = "Roster Reg"
	})
	gwSessDir := desktopSessionDir(globalWorkspaceRoot())
	seedSessionFileWithMeta(t, gwSessDir, "gw.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = "topic_roster_gw"
		m.TopicTitle = "Roster GW"
		m.Scope = "global"
	})
	orphanSessDir := filepath.Join(projectsStorageDir, "orphan-slug", "sessions")
	seedSessionFileWithMeta(t, orphanSessDir, "orphan.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = "topic_roster_orphan"
		m.TopicTitle = "Roster Orphan"
	})

	if got := projectRootForSessionDir(regSessDir); !sameProjectRoot(got, regRoot) {
		t.Fatalf("projectRootForSessionDir(registered) = %q, want %q", got, regRoot)
	}
	if got := projectRootForSessionDir(gwSessDir); got != "" {
		t.Fatalf("projectRootForSessionDir(global-workspace) = %q, want empty", got)
	}
	if got := projectRootForSessionDir(orphanSessDir); got != "" {
		t.Fatalf("projectRootForSessionDir(orphan) = %q, want empty (never <state>/projects)", got)
	}

	app := NewApp()
	roster := app.collabRoster()
	byTopic := map[string]struct{ scope, ws string }{}
	for _, id := range roster {
		byTopic[id.TopicID] = struct{ scope, ws string }{id.Scope, id.Workspace}
	}
	if got := byTopic["topic_roster_reg"]; got.scope != "project" || !sameProjectRoot(got.ws, regRoot) {
		t.Fatalf("roster reg = %+v, want project %q", got, regRoot)
	}
	if got := byTopic["topic_roster_gw"]; got.scope != "global" || got.ws != "" {
		t.Fatalf("roster gw = %+v, want global empty", got)
	}
	if got := byTopic["topic_roster_orphan"]; got.scope != "global" || got.ws != "" || sameDesktopPath(got.ws, projectsStorageDir) {
		t.Fatalf("roster orphan = %+v, want degraded global empty (never projects storage dir)", got)
	}
}

// Acceptance 2a (dual red-when-removed guard): bypassing collabGroupingTarget's
// degradation layer and handing MoveTopicToGroup/SaveSessionGroupsVersioned the
// old corrupt root (<state>/projects) or missing root ("") MUST fail — proving
// the fallback path is what turns the reproduction cases green.
func TestTL1948DualRedDirectBypassFailsOnCorruptOrEmptyRoot(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	projectsStorageDir := filepath.Join(config.MemoryUserDir(), "projects")

	if _, _, _, err := app.MoveTopicToGroup("project", projectsStorageDir, "topic_legacy", "", "5.定时任务"); err == nil {
		t.Fatal("direct MoveTopicToGroup with corrupt <state>/projects root must fail without fallback")
	}
	if _, _, _, err := app.MoveTopicToGroup("project", "", "topic_legacy", "", "5.定时任务"); err == nil {
		t.Fatal("direct MoveTopicToGroup with empty project root must fail without fallback")
	}
}

// Acceptance 2b: normal project-bound sessions experience zero regression on
// move_topic_to_group (old group removed, new group joined, repeat is already_filed).
func TestTL1948NormalProjectSessionMoveZeroRegression(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := t.TempDir()
	if err := addProject(root, "NormalProj"); err != nil {
		t.Fatal(err)
	}
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.Projects[projectIndexByRoot(f.Projects, root)].Topics = []string{"topic_normal_1"}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	sessDir := config.ProjectSessionDir(root)
	seedSessionFileWithMeta(t, sessDir, "normal.jsonl", func(m *agent.BranchMeta) {
		m.TopicID = "topic_normal_1"
		m.TopicTitle = "Normal Session"
		m.ContactID = "sc_normal_1"
		m.Scope = "project"
		m.WorkspaceRoot = root
	})

	app := NewApp()
	app.ctx = context.Background()
	if err := app.SaveSessionGroups("project", root, []desktopGroup{
		{ID: "grp-a", Title: "Alpha", TopicIDs: []string{"topic_normal_1"}},
	}); err != nil {
		t.Fatal(err)
	}

	tool := agent.NewMoveTopicToGroupTool(agent.SessionCollabConfig{
		Enabled:       true,
		SessionDir:    sessDir,
		WorkspaceRoot: root,
	}, app.moveCollabTopicToGroup)

	out, err := tool.Execute(t.Context(), []byte(`{"target":"sc_normal_1","group":"Beta"}`))
	if err != nil {
		t.Fatalf("normal move failed: %v", err)
	}
	status, res := decodeMoveToolResult(t, out)
	if status != "moved" || res.Scope != "project" || !sameProjectRoot(res.ProjectRoot, root) || !reflect.DeepEqual(res.RemovedFrom, []string{"Alpha"}) {
		t.Fatalf("normal move result = (%q, %#v), want moved in %q removed [Alpha]", status, res, root)
	}

	outAgain, err := tool.Execute(t.Context(), []byte(`{"target":"topic_normal_1","group":"Beta"}`))
	if err != nil {
		t.Fatalf("repeat normal move failed: %v", err)
	}
	if statusAgain, _ := decodeMoveToolResult(t, outAgain); statusAgain != "already_filed" {
		t.Fatalf("repeat status = %q, want already_filed", statusAgain)
	}
}

// Acceptance 2c: truly unresolvable cases (neither valid scope nor registered
// project; or explicit unregistered project) return human-readable localized
// errors across all three catalogs (en / zh / zh-TW) without leaking raw
// internal storage paths.
func TestTL1948UnresolvableAndUnregisteredErrorsAllLocales(t *testing.T) {
	isolateDesktopUserDirs(t)
	prevLang := i18n.CurrentLanguage()
	t.Cleanup(func() { i18n.DetectLanguage(prevLang) })

	app := NewApp()
	unregisteredPath := filepath.Join(t.TempDir(), "unregistered-slug")
	projectsStorageDir := filepath.Join(config.MemoryUserDir(), "projects")
	storageRootPrefix := strings.ToLower(config.MemoryUserDir())

	locales := []struct {
		lang                 string
		wantUnregisteredTmpl string
		wantUnresolvedTmpl   string
	}{
		{"en", i18n.English.ProjectNotRegisteredFmt, i18n.English.TopicGroupingUnresolvedFmt},
		{"zh", i18n.Chinese.ProjectNotRegisteredFmt, i18n.Chinese.TopicGroupingUnresolvedFmt},
		{"zh-TW", i18n.ChineseTraditional.ProjectNotRegisteredFmt, i18n.ChineseTraditional.TopicGroupingUnresolvedFmt},
	}

	for _, loc := range locales {
		t.Run(loc.lang, func(t *testing.T) {
			i18n.DetectLanguage(loc.lang)

			// 1. Neither valid scope nor registered project (empty scope, unknown topic, no session path).
			_, err := app.moveCollabTopicToGroup("topic_totally_unknown", "", "", "", "", "Team")
			if err == nil {
				t.Fatal("expected error when neither scope nor project can be resolved")
			}
			wantUnresolved := fmt.Sprintf(loc.wantUnresolvedTmpl, "topic_totally_unknown")
			if err.Error() != wantUnresolved {
				t.Fatalf("unresolved error (%s) = %q, want %q", loc.lang, err.Error(), wantUnresolved)
			}

			// 2. Unsupported scope with no registered owner.
			_, err = app.moveCollabTopicToGroup("topic_bad_scope", "", "bogus", "", "", "Team")
			if err == nil || err.Error() != fmt.Sprintf(loc.wantUnresolvedTmpl, "topic_bad_scope") {
				t.Fatalf("unsupported scope error (%s) = %v, want localized unresolved error", loc.lang, err)
			}

			// 3. Explicit unregistered external project via moveCollabTopicToGroup.
			_, err = app.moveCollabTopicToGroup("topic_unreg_ext", "", "project", unregisteredPath, "", "Team")
			if err == nil {
				t.Fatal("expected error for explicit unregistered external project")
			}
			wantUnreg := fmt.Sprintf(loc.wantUnregisteredTmpl, "unregistered-slug")
			if err.Error() != wantUnreg {
				t.Fatalf("unregistered project error (%s) = %q, want %q", loc.lang, err.Error(), wantUnreg)
			}
			if strings.Contains(strings.ToLower(err.Error()), "not found") {
				t.Fatalf("error must not use raw 'not found' wording: %q", err.Error())
			}

			// 4. Direct SaveSessionGroupsVersioned with <state>/projects must NOT leak
			//    the raw AppData/reasonix/projects directory path.
			_, err = app.SaveSessionGroupsVersioned("project", projectsStorageDir, 0, []desktopGroup{{ID: "g1", Title: "G1"}})
			if err == nil {
				t.Fatal("expected error when saving groups for <state>/projects")
			}
			wantStorageUnreg := fmt.Sprintf(loc.wantUnregisteredTmpl, "projects")
			if err.Error() != wantStorageUnreg {
				t.Fatalf("storage-dir error (%s) = %q, want %q", loc.lang, err.Error(), wantStorageUnreg)
			}
			if storageRootPrefix != "" && strings.Contains(strings.ToLower(err.Error()), storageRootPrefix) {
				t.Fatalf("error leaked raw internal storage path (%q): %q", storageRootPrefix, err.Error())
			}

			// 5. Direct SaveSessionGroups with <state>/projects/<slug> shows <slug>.
			slugPath := filepath.Join(projectsStorageDir, "D--1.workspace-ghost")
			err = app.SaveSessionGroups("project", slugPath, []desktopGroup{{ID: "g1", Title: "G1"}})
			if err == nil || err.Error() != fmt.Sprintf(loc.wantUnregisteredTmpl, "D--1.workspace-ghost") {
				t.Fatalf("slug-dir error (%s) = %v, want %q", loc.lang, err, fmt.Sprintf(loc.wantUnregisteredTmpl, "D--1.workspace-ghost"))
			}
		})
	}
}
