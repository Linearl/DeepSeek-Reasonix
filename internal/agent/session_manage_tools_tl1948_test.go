package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/topicregistry"
)

// tl1948: scanAddressable used filepath.Dir(filepath.Dir(projectSessions)) over
// config.AllProjectSessionDirs() (<state>/projects/<slug>/sessions), which
// stripped BOTH "sessions" and "<slug>" and handed every cross-project session
// the parent dir <state>/projects as its workspaceRoot. move_topic_to_group
// then failed with `project "<state>/projects" not found`.
func TestScanAddressableCrossProjectRecoversRealWorkspaceRoot(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("REASONIX_STATE_HOME", stateHome)
	t.Setenv("REASONIX_HOME", stateHome)
	t.Setenv("AppData", stateHome)
	t.Setenv("HOME", stateHome)
	t.Setenv("USERPROFILE", stateHome)

	callerSessionDir := filepath.Join(t.TempDir(), "caller-global-sessions")
	if err := os.MkdirAll(callerSessionDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Exact reproduction of the two failing production Heartbeat sessions:
	//    lived under <state>/projects/<slug>/sessions with real workspace_root.
	realProjectRoot := filepath.Join(t.TempDir(), "ai-novel")
	if err := os.MkdirAll(realProjectRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	projectSessionsDir := config.ProjectSessionDir(realProjectRoot)
	if err := os.MkdirAll(projectSessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	novelPath := filepath.Join(projectSessionsDir, "20261104-113347-novel.jsonl")
	writeEmpty(t, novelPath)
	if err := UpdateBranchMeta(novelPath, false, func(m *BranchMeta) error {
		m.TopicID = "topic_20261104-113344_105e2f4014eccce9"
		m.TopicTitle = "Heartbeat: 玫瑰窃贼守护"
		m.ContactID = "sc_c6c1e3517b3bd0e442ed9979"
		m.Scope = "project"
		m.WorkspaceRoot = realProjectRoot
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Legacy session under another project dir missing workspace_root:
	//    - one with a topicregistry owner (must recover real owner.Root),
	//    - one completely unindexed (must yield Workspace == "", never <state>/projects).
	legacyRegRoot := filepath.Join(t.TempDir(), "legacy-reg-proj")
	legacyRegDir := config.ProjectSessionDir(legacyRegRoot)
	if err := os.MkdirAll(legacyRegDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyRegPath := filepath.Join(legacyRegDir, "legacy-reg.jsonl")
	writeEmpty(t, legacyRegPath)
	if err := UpdateBranchMeta(legacyRegPath, false, func(m *BranchMeta) error {
		m.TopicID = "topic_legacy_reg"
		m.TopicTitle = "Legacy Indexed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	resetTL1208Registry(t, func() {
		topicregistry.Configure("", filepath.Join(stateHome, "fake-projects.json"), func() topicregistry.SourceView {
			return topicregistry.SourceView{
				Projects: []topicregistry.ProjectTopics{
					{Root: legacyRegRoot, Topics: []string{"topic_legacy_reg"}},
				},
			}
		})
	})

	orphanDir := filepath.Join(config.MemoryUserDir(), "projects", "orphan-legacy-slug", "sessions")
	if err := os.MkdirAll(orphanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orphanPath := filepath.Join(orphanDir, "legacy-orphan.jsonl")
	writeEmpty(t, orphanPath)
	if err := UpdateBranchMeta(orphanPath, false, func(m *BranchMeta) error {
		m.TopicID = "topic_legacy_orphan"
		m.TopicTitle = "Legacy Orphan"
		// Deliberately empty Scope & WorkspaceRoot.
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Session with corrupt meta pointing into <state>/projects itself.
	projectsRoot := filepath.Join(config.MemoryUserDir(), "projects")
	corruptPath := filepath.Join(orphanDir, "legacy-corrupt-meta.jsonl")
	writeEmpty(t, corruptPath)
	if err := UpdateBranchMeta(corruptPath, false, func(m *BranchMeta) error {
		m.TopicID = "topic_corrupt_meta"
		m.TopicTitle = "Legacy Corrupt Meta"
		m.Scope = "project"
		m.WorkspaceRoot = projectsRoot
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 4. Desktop global-workspace sessions live under projects/<gw-slug>/sessions
	//    and must resolve as scope="global", workspace="".
	gwRoot := filepath.Join(config.MemoryUserDir(), "global-workspace")
	gwSessionsDir := config.ProjectSessionDir(gwRoot)
	if err := os.MkdirAll(gwSessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gwPath := filepath.Join(gwSessionsDir, "gw-session.jsonl")
	writeEmpty(t, gwPath)
	if err := UpdateBranchMeta(gwPath, false, func(m *BranchMeta) error {
		m.TopicID = "topic_gw_global"
		m.TopicTitle = "Global Workspace Chat"
		m.Scope = "global"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 5. Real repository nested UNDER global-workspace (e.g.
	//    global-workspace/github-repo/reasonix) must still be treated as a valid
	//    project root — only global-workspace itself is excluded.
	nestedRepoRoot := filepath.Join(gwRoot, "github-repo", "reasonix")
	if err := os.MkdirAll(nestedRepoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	nestedSessDir := config.ProjectSessionDir(nestedRepoRoot)
	if err := os.MkdirAll(nestedSessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nestedPath := filepath.Join(nestedSessDir, "nested-repo.jsonl")
	writeEmpty(t, nestedPath)
	if err := UpdateBranchMeta(nestedPath, false, func(m *BranchMeta) error {
		m.TopicID = "topic_nested_under_gw"
		m.TopicTitle = "Nested Repo Chat"
		m.Scope = "project"
		m.WorkspaceRoot = nestedRepoRoot
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ids := ScanAddressable(callerSessionDir, "")
	byTopic := map[string]sessioncollab.Identity{}
	for _, id := range ids {
		byTopic[id.TopicID] = id
	}

	// Case 1: real cross-project session keeps real project root (never <state>/projects).
	gotNovel, ok := byTopic["topic_20261104-113344_105e2f4014eccce9"]
	if !ok {
		t.Fatalf("missing cross-project topic in scan: %+v", ids)
	}
	if gotNovel.Scope != "project" || !strings.EqualFold(filepath.Clean(gotNovel.Workspace), filepath.Clean(realProjectRoot)) {
		t.Fatalf("cross-project identity = (scope=%q, workspace=%q), want (project, %q)", gotNovel.Scope, gotNovel.Workspace, realProjectRoot)
	}

	// Case 2a: missing workspace_root recovered via topicregistry.
	gotLegacyReg, ok := byTopic["topic_legacy_reg"]
	if !ok {
		t.Fatalf("missing legacy_reg topic in scan")
	}
	if gotLegacyReg.Scope != "project" || !strings.EqualFold(filepath.Clean(gotLegacyReg.Workspace), filepath.Clean(legacyRegRoot)) {
		t.Fatalf("legacy_reg identity = (scope=%q, workspace=%q), want (project, %q)", gotLegacyReg.Scope, gotLegacyReg.Workspace, legacyRegRoot)
	}

	// Case 2b: orphan legacy session must NOT carry <state>/projects or <state>/projects/<slug>.
	gotOrphan, ok := byTopic["topic_legacy_orphan"]
	if !ok {
		t.Fatalf("missing legacy_orphan topic in scan")
	}
	if gotOrphan.Workspace != "" {
		t.Fatalf("orphan legacy session must not fabricate a workspace root, got %q", gotOrphan.Workspace)
	}

	// Case 3: corrupt meta WorkspaceRoot=<state>/projects must be stripped.
	gotCorrupt, ok := byTopic["topic_corrupt_meta"]
	if !ok {
		t.Fatalf("missing corrupt_meta topic in scan")
	}
	if gotCorrupt.Workspace != "" {
		t.Fatalf("corrupt storage workspace root must be rejected, got %q", gotCorrupt.Workspace)
	}

	// Case 4: global-workspace session resolves to global with empty workspace.
	gotGW, ok := byTopic["topic_gw_global"]
	if !ok {
		t.Fatalf("missing global-workspace topic in scan")
	}
	if gotGW.Scope != "global" || gotGW.Workspace != "" {
		t.Fatalf("global-workspace identity = (scope=%q, workspace=%q), want (global, \"\")", gotGW.Scope, gotGW.Workspace)
	}

	// Case 5: real repo nested beneath global-workspace keeps project scope + root.
	gotNested, ok := byTopic["topic_nested_under_gw"]
	if !ok {
		t.Fatalf("missing nested-under-gw topic in scan")
	}
	if gotNested.Scope != "project" || !strings.EqualFold(filepath.Clean(gotNested.Workspace), filepath.Clean(nestedRepoRoot)) {
		t.Fatalf("nested repo identity = (scope=%q, workspace=%q), want (project, %q)", gotNested.Scope, gotNested.Workspace, nestedRepoRoot)
	}

	// Verify move_topic_to_group passes the recovered real project root for BOTH
	// topic_id and contact_id targets.
	for _, target := range []string{
		"topic_20261104-113344_105e2f4014eccce9",
		"sc_c6c1e3517b3bd0e442ed9979",
	} {
		var gotScope, gotWS string
		tool := NewMoveTopicToGroupTool(SessionCollabConfig{
			Enabled:    true,
			SessionDir: callerSessionDir,
		}, func(topicID, sessionPath, scope, workspaceRoot, groupID, groupTitle string) (MoveTopicToGroupResult, error) {
			gotScope, gotWS = scope, workspaceRoot
			return MoveTopicToGroupResult{TopicID: topicID, Scope: scope, ProjectRoot: workspaceRoot, GroupID: "g1", Group: groupTitle}, nil
		})
		if _, err := tool.Execute(t.Context(), []byte(`{"target":"`+target+`","group":"5.定时任务"}`)); err != nil {
			t.Fatalf("move_topic_to_group(%q): %v", target, err)
		}
		if gotScope != "project" || !strings.EqualFold(filepath.Clean(gotWS), filepath.Clean(realProjectRoot)) {
			t.Fatalf("move_topic_to_group(%q) forwarded (scope=%q, ws=%q), want (project, %q)", target, gotScope, gotWS, realProjectRoot)
		}
	}
}
