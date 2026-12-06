package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/settingsview"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

// 任务 1011 桌面后端：路径校验（修复永不写到会话目录之外）、需求 E 的
// v3 heads 分组列表、开关关闭时的零改动姿态。

// desktopHealFixture wrote a schema-2 session through the public agent API
// whose selected head was strictly dominated (ForkHead + SwitchHead). tl1280:
// the schema-2 head family left with the write-path slow lane, so the fixture
// now writes a flat schema-1 session with the same message count; the
// multi-head tests that used it retire with an explicit skip.
func desktopHealFixture(t *testing.T, dir, name string, messages int) string {
	t.Helper()
	path := filepath.Join(dir, name)
	s := agent.NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "root question"})
	for i := 1; i < messages; i++ {
		s.Add(provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("follow-up %d", i)})
	}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func Test1011DesktopHealRefusesPathsOutsideSessionDirs(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	inside := filepath.Join(desktopSessionDir(globalWorkspaceRoot()), "ok.jsonl")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := app.resolveSessionPathForHeal(inside); err != nil {
		t.Fatalf("session-dir path must pass: %v", err)
	}
	if _, err := app.resolveSessionPathForHeal(filepath.Join(t.TempDir(), "elsewhere.jsonl")); err == nil {
		t.Fatal("path outside the session directories must be refused — the heal never writes outside them")
	}
	if _, err := app.resolveSessionPathForHeal(""); err == nil {
		t.Fatal("empty path must be refused")
	}
}

func Test1011DesktopVersionGroupsListMultiHeadSessions(t *testing.T) {
	t.Skip("tl1236 schema-2 读退役善后(1227 后续): 需求 E 多头分组列表依赖单日志多头 fixture（ForkHead 对扁平新会话拒绝）——tl-1173 P1 起新会话扁平、tl1227 heads 垫片恒空后多头形态不可达，显式退役非静默")
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir(globalWorkspaceRoot())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := desktopHealFixture(t, dir, "heads.jsonl", 2)
	app := NewApp()
	groups, err := app.ListSessionVersionGroups()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range groups {
		if settingsview.SamePath(g.MainPath, path) {
			found = true
			if g.HeadCount < 2 {
				t.Fatalf("group head count = %d, want >= 2", g.HeadCount)
			}
			if g.Selected == "" {
				t.Fatal("group must carry the selected head")
			}
		}
	}
	if !found {
		t.Fatalf("multi-head session missing from the 需求 E panel list: %v", groups)
	}
}

func Test1011DesktopRepairOffPostureLeavesDataUntouched(t *testing.T) {
	t.Skip("tl1236 schema-2 读退役善后(1227 后续): 自愈关闭姿态 fixture 依赖 ForkHead 造单日志多头 head_lag 形态——tl-1173 P1 起新会话扁平、ForkHead 对扁平会话拒绝后场景不可达，显式退役非静默")
	isolateDesktopUserDirs(t)
	root := globalWorkspaceRoot()
	// 显式关闭：项目 reasonix.toml 写 false（设置页翻转即时生效的同一读取面）。
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte("[agent]\nexperimental_session_selfheal = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := desktopHealFixture(t, dir, "offposture.jsonl", 2)
	before := hashDesktopTree(t, dir)

	app := NewApp()
	activateWorkspaceRootForTest(t, app, root)
	if app.sessionSelfHealEnabled() {
		t.Fatal("explicit false must turn the heal off")
	}
	report, err := app.RepairSessionFor(path, true, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if report.Repaired {
		t.Fatalf("off posture must not repair: %+v", report)
	}
	if report.BackupDir != "" {
		t.Fatalf("off posture must not write a backup: %q", report.BackupDir)
	}
	after := hashDesktopTree(t, dir)
	for name, sum := range before {
		if after[name] != sum {
			t.Fatalf("off posture changed %s (验收硬条目: 开关关闭只提示不改数据)", name)
		}
	}
	if len(after) != len(before) {
		t.Fatalf("off posture grew files: before=%d after=%d", len(before), len(after))
	}
}

func Test1011DesktopRepairOnPostureFixesAndLogs(t *testing.T) {
	t.Skip("tl1236 schema-2 读退役善后(1227 后续): 自愈修复链依赖 ForkHead 造单日志多头 head_lag 形态——tl-1173 P1 起新会话扁平、ForkHead 对扁平会话拒绝后场景不可达，显式退役非静默")
	isolateDesktopUserDirs(t)
	root := globalWorkspaceRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte("[agent]\nexperimental_session_selfheal = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// tl1280: the head_lag promote leg left with the write-path slow lane
	// (SuggestedHeadID / HeadFrom / HeadTo are gone from the report). The
	// live surface this pins is the on-posture repair path itself: heal on ⇒
	// a broken (projection-overflow) session repairs, leaves a backup, and
	// records the action.
	path := desktopHealFixture(t, dir, "onposture.jsonl", 400)
	time.Sleep(10 * time.Millisecond)

	app := NewApp()
	activateWorkspaceRootForTest(t, app, root)
	if !app.sessionSelfHealEnabled() {
		t.Fatal("explicit true must turn the heal on")
	}
	check, err := app.InspectSessionHealthFor(path)
	if err != nil {
		t.Fatal(err)
	}
	if check.Healthy {
		t.Fatalf("fixture must inspect unhealthy (projection overflow): %+v", check)
	}
	report, err := app.RepairSessionFor(path, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Repaired {
		t.Fatalf("expected repair: %+v", report)
	}
	if report.BackupDir == "" {
		t.Fatal("repair must leave a backup dir")
	}
	records, err := app.ListSessionRepairRecordsFor(path)
	if err != nil || len(records) == 0 {
		t.Fatalf("repair records missing: %d err=%v", len(records), err)
	}
}

// hashDesktopTree fingerprints the regular files directly inside dir (the
// fixture layout is flat), so the zero-write assertions are byte-exact.
func hashDesktopTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		blob, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = fmt.Sprintf("%x", sha256.Sum256(blob))
	}
	return out
}

// activateWorkspaceRootForTest points the app's active tab at root so
// activeWorkspaceRoot() (the config the heal switch reads live) resolves to
// the fixture workspace instead of the process cwd.
func activateWorkspaceRootForTest(t *testing.T, app *App, root string) {
	t.Helper()
	app.mu.Lock()
	app.tabs["tab-1011"] = &WorkspaceTab{ID: "tab-1011", WorkspaceRoot: root}
	app.activeTabID = "tab-1011"
	app.mu.Unlock()
}

// Test1011DesktopVersionGroupsSamplePanel is the 需求 E acceptance against the
// real 20261019 backup: the panel must list the incident session with its 8
// heads and the "更长且更新" readings (7087 messages / 120 turns on 01M59JNK,
// marked as the suggestion over the rotation-pinned 01M51VB chain).
func Test1011DesktopVersionGroupsSamplePanel(t *testing.T) {
	sample := os.Getenv("TL1011_SAMPLE_DIR")
	if sample == "" {
		t.Skip("TL1011_SAMPLE_DIR not set; sample panel acceptance runs only against the 20261019 backup")
	}
	isolateDesktopUserDirs(t)
	root := globalWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(sample)
	if err != nil {
		t.Fatal(err)
	}
	var path string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") && !strings.HasSuffix(e.Name(), ".events.jsonl") && !strings.HasSuffix(e.Name(), ".Turns.jsonl") {
			blob, err := os.ReadFile(filepath.Join(sample, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, e.Name()), blob, 0o600); err != nil {
				t.Fatal(err)
			}
			path = filepath.Join(dir, e.Name())
			continue
		}
		blob, err := os.ReadFile(filepath.Join(sample, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), blob, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	app := NewApp()
	activateWorkspaceRootForTest(t, app, root)
	groups, err := app.ListSessionVersionGroups()
	if err != nil {
		t.Fatal(err)
	}
	var group *SessionVersionGroupView
	for i := range groups {
		if settingsview.SamePath(groups[i].MainPath, path) {
			group = &groups[i]
		}
	}
	if group == nil {
		t.Fatalf("the incident session (head_count=8) must appear in the panel: %d groups", len(groups))
	}
	if group.HeadCount != 8 {
		t.Errorf("panel head count = %d, want 8 (任务书样本读数)", group.HeadCount)
	}
	if group.Selected != "01M51VBWNBR0MXNBPJ25SNRYHC" {
		t.Errorf("panel selected head = %q, want the rotation-pinned 01M51VB chain", group.Selected)
	}
	// tl1280: the head_lag suggestion (SuggestedHeadID) left with the write-path
	// slow lane. The sample acceptance still pins the panel listing and the
	// unhealthy verdict (projection overflow on the incident sample).
	check, err := app.InspectSessionHealthFor(path)
	if err != nil {
		t.Fatal(err)
	}
	if check.Healthy {
		t.Fatal("the incident sample must inspect unhealthy")
	}
}
