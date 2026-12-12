package main

// tl2193 破坏即红 + 验收测试：附件写/读根单一真相源（根=消息所属 tab 的
// workspace root，与 rx 读侧同源）。
//
// 事故形态（20261212）：启动激活竞态（前端 activeTabFromBackend remembered
// 分支 vs 后端 settleRestoredTabSkeleton 发布 desktop-tabs.json ActiveTab）
// 使前端视图=Global 而后端 activeTabID=Harry_Potter 错位 ~15 分钟；旧形态
// active-tab 锚的粘贴把 Global 会话剪贴板图写进
// D:\1.workspace\Harry_Potter\.reasonix\attachments\。
//
// 破坏即红①：把 attachmentWorkspaceRootForTab 改回 activeWorkspaceRoot()（
// 旧错误形态）→ TestSavePastedImageForTabLandsInOwningTabRoot /
// TestAttachDroppedForTabAnchorsOwningTabRoot 红（文件落进错误根）。
// 破坏即红②：摘掉 registerProjectRoot 的 isBuiltinWorkspaceRoot 豁免 →
// TestRegisterProjectRootNeverRedirectsBuiltinWorkspace 红（Global 根被
// relocatedRoots 映射重定向进 Harry_Potter）。

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tl2193SeedTab(t *testing.T, app *App, id, root string) *WorkspaceTab {
	t.Helper()
	tab := &WorkspaceTab{ID: id, WorkspaceRoot: root}
	app.tabs[id] = tab
	app.tabOrder = append(app.tabOrder, id)
	return tab
}

func tl2193PNGDataURL(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func tl2193AttachmentFiles(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, ".reasonix", "attachments"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read attachments of %s: %v", root, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestSavePastedImageForTabLandsInOwningTabRoot 是破坏即红①的主对偶：后端
// activeTabID 停在 Harry_Potter tab（20261212 错位形态），向 Global tab 粘贴
// → 文件必须落 Global 根，Harry_Potter 根零新增。
func TestSavePastedImageForTabLandsInOwningTabRoot(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	// 错位现场：后端激活 tab = Harry_Potter，用户实际在 Global tab 粘贴。
	app.activeTabID = "tab_hp"

	rel, err := app.SavePastedImageForTab("tab_gl", tl2193PNGDataURL(t))
	if err != nil {
		t.Fatalf("SavePastedImageForTab(global tab): %v", err)
	}
	if !strings.HasPrefix(filepath.ToSlash(rel), ".reasonix/attachments/") {
		t.Fatalf("rel path %q is outside .reasonix/attachments", rel)
	}
	if _, err := os.Stat(filepath.Join(globalRoot, filepath.FromSlash(rel))); err != nil {
		t.Fatalf("attachment not in owning tab root %s: %v", globalRoot, err)
	}
	if files := tl2193AttachmentFiles(t, hpRoot); len(files) != 0 {
		t.Fatalf("wrong-root leak into Harry_Potter attachments: %v", files)
	}
}

// TestSavePastedImageForTabZeroRegressionForProjectTab 是验收⑤的 Harry_Potter
// 自家零回归半边：后端激活在 Global，Harry_Potter tab 自己粘贴仍落自己根。
func TestSavePastedImageForTabZeroRegressionForProjectTab(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	app.activeTabID = "tab_gl"

	rel, err := app.SavePastedImageForTab("tab_hp", tl2193PNGDataURL(t))
	if err != nil {
		t.Fatalf("SavePastedImageForTab(hp tab): %v", err)
	}
	if _, err := os.Stat(filepath.Join(hpRoot, filepath.FromSlash(rel))); err != nil {
		t.Fatalf("attachment not in owning project root %s: %v", hpRoot, err)
	}
	if files := tl2193AttachmentFiles(t, globalRoot); len(files) != 0 {
		t.Fatalf("wrong-root leak into global attachments: %v", files)
	}
}

// TestAttachmentSaveForTabDeclinesUnknownAndRootlessTab 钉「拒绝而非猜测」：
// 未知 tab / 无根 tab / 空 tabID 一律报错且零写盘——杜绝静默跨项目写。
func TestAttachmentSaveForTabDeclinesUnknownAndRootlessTab(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	tl2193SeedTab(t, app, "tab_rootless", "")
	app.activeTabID = "tab_hp"
	dataURL := tl2193PNGDataURL(t)

	if _, err := app.SavePastedImageForTab("tab_missing", dataURL); err == nil {
		t.Fatal("unknown tab must decline, not guess a root")
	}
	if _, err := app.SavePastedImageForTab("tab_rootless", dataURL); err == nil {
		t.Fatal("rootless tab must decline, not guess a root")
	}
	if _, err := app.SavePastedImageForTab("", dataURL); err == nil {
		t.Fatal("empty tab id must decline, not guess a root")
	}
	if files := tl2193AttachmentFiles(t, hpRoot); len(files) != 0 {
		t.Fatalf("declined saves must not write anywhere (hp): %v", files)
	}
	if files := tl2193AttachmentFiles(t, globalRoot); len(files) != 0 {
		t.Fatalf("declined saves must not write anywhere (global): %v", files)
	}
}

// TestAttachmentDataURLForTabReadsOwningTabRoot 钉预览读侧同源（验收②本地
// 渲染面）：写读同 tab 根可回读；跨 tab 根读拒绝（文件不在彼处）。
func TestAttachmentDataURLForTabReadsOwningTabRoot(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	app.activeTabID = "tab_hp"

	rel, err := app.SavePastedImageForTab("tab_gl", tl2193PNGDataURL(t))
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := app.AttachmentDataURLForTab("tab_gl", rel); err != nil {
		t.Fatalf("owning-tab read: %v", err)
	}
	if _, err := app.AttachmentDataURLForTab("tab_hp", rel); err == nil {
		t.Fatal("cross-tab read must fail: the file lives in the owning tab root only")
	}
}

// TestAttachDroppedForTabAnchorsOwningTabRoot 把拖拽链钉在同一真相源。
func TestAttachDroppedForTabAnchorsOwningTabRoot(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	app.activeTabID = "tab_hp"

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "drop.png")
	if err := os.WriteFile(outside, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	item, err := app.AttachDroppedForTab("tab_gl", outside)
	if err != nil {
		t.Fatalf("AttachDroppedForTab(global tab): %v", err)
	}
	if item.Kind != "attachment" {
		t.Fatalf("out-of-tree image drop should copy as attachment, got kind=%q path=%q", item.Kind, item.Path)
	}
	if _, err := os.Stat(filepath.Join(globalRoot, filepath.FromSlash(item.Path))); err != nil {
		t.Fatalf("dropped attachment not in owning tab root %s: %v", globalRoot, err)
	}
	if files := tl2193AttachmentFiles(t, hpRoot); len(files) != 0 {
		t.Fatalf("wrong-root leak into Harry_Potter attachments: %v", files)
	}
}

// TestRegisterProjectRootNeverRedirectsBuiltinWorkspace 是破坏即红②（验收④
// 豁免钉）：注册表带 global-workspace→Harry_Potter 的 relocatedRoots 映射时，
// registerProjectRoot(Global) 仍必须短路（isBuiltinWorkspaceRoot）——内置
// 工作区不进任何项目迁移映射/收敛归属。摘掉豁免 = Global 根被重定向进
// Harry_Potter 注册条目 → 本测试红。
func TestRegisterProjectRootNeverRedirectsBuiltinWorkspace(t *testing.T) {
	app := relocateTestApp(t)
	globalWS := globalWorkspaceRoot()
	hpRoot := t.TempDir()
	if sameProjectRoot(normalizeProjectRoot(globalWS), normalizeProjectRoot(hpRoot)) {
		t.Fatalf("test roots collide: %s vs %s", globalWS, hpRoot)
	}
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		// resolve 键是精确匹配，registerProjectRoot 用 normalizeProjectRoot 后的
		// 拼写查映射——种子必须记录同一键拼写，否则豁免摘除后 redirect 根本不
		// 触发，红证失效。
		f.RecordRelocatedRoot(normalizeProjectRoot(globalWS), hpRoot)
		return true, nil
	}); err != nil {
		t.Fatalf("seed relocated mapping: %v", err)
	}

	app.registerProjectRoot(globalWS)

	loaded := loadProjectsFile()
	for _, p := range loaded.Projects {
		if sameProjectRoot(p.Root, hpRoot) {
			t.Fatalf("builtin workspace was redirected through the relocated mapping into %s — the isBuiltinWorkspaceRoot exemption regressed", hpRoot)
		}
		if sameProjectRoot(p.Root, globalWS) {
			t.Fatalf("builtin workspace must never be registered as a project")
		}
	}
}
