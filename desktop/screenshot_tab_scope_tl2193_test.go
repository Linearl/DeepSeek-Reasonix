package main

// tl2193 残留修复（153候）：ScreenshotOverlay 旧截图流 tab 作用域化——确认
// 保存链的附件根=截图所属 tab 的 workspace root（SaveScreenshotAttachmentForTab
// 内联解析），不再锚后端活动 tab。
//
// 背景（tl2193 交付报告 §六残留风险第 2 条）：附件链 tab 作用域化覆盖了 8 个
// ForTab bind，但 ScreenshotOverlay 旧截图流无 tabId 未 tab 化——旧流仍走
// activeWorkspaceRoot 激活 tab 解析，20261212 启动激活竞态错位窗内会落错根
// （与 tl2193 主修同族伤害面的小残留）。
//
// 破坏即红（旧错误形态=无条件 SaveScreenshotAttachment / withActiveWorkspace
// 锚 activeWorkspaceRoot）→ TestScreenshotAttachmentForTabLandsInOwningTabRoot /
// TestScreenshotAttachmentSaveChainAnchorsOwningTabRoot 红（文件落进错误根）。
// 严格解析拒绝猜测 → TestScreenshotAttachmentForTabDeclinesUnknownAndRootlessTab。
// tl2193 既有 ForTab 测试零回归 → TestSavePastedImageForTab* 等同包既有族。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// screenshotTabScopeDataURL 复用 tl2193 的 PNG dataURL 造法（2×2 透明 PNG）。

// TestScreenshotAttachmentForTabLandsInOwningTabRoot 是破坏即红①的主对偶：
// 后端 activeTabID 停在 Harry_Potter tab（20261212 错位形态），向 Global tab
// 确认截图 → 附件必须落 Global 根，Harry_Potter 根零新增。把解析改回
// withActiveWorkspace/activeWorkspaceRoot（旧错误形态）即红。
func TestScreenshotAttachmentForTabLandsInOwningTabRoot(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	// 错位现场：后端激活 tab = Harry_Potter，用户实际在 Global tab 确认截图。
	app.activeTabID = "tab_hp"

	rel, err := app.SaveScreenshotAttachmentForTab("tab_gl", tl2193PNGDataURL(t))
	if err != nil {
		t.Fatalf("SaveScreenshotAttachmentForTab(global tab): %v", err)
	}
	if !strings.HasPrefix(filepath.ToSlash(rel), ".reasonix/attachments/") {
		t.Fatalf("rel path %q is outside .reasonix/attachments", rel)
	}
	if _, err := os.Stat(filepath.Join(globalRoot, filepath.FromSlash(rel))); err != nil {
		t.Fatalf("screenshot attachment not in owning tab root %s: %v", globalRoot, err)
	}
	if files := tl2193AttachmentFiles(t, hpRoot); len(files) != 0 {
		t.Fatalf("wrong-root leak into Harry_Potter attachments: %v", files)
	}
}

// TestScreenshotAttachmentSaveChainAnchorsOwningTabRoot 钉「截图确认保存链」
// 整链锚所属 tab（与 tl2193 粘贴链同款伤害面）：镜像前端确认链分叉——
// tabID 非空走 SaveScreenshotAttachmentForTab（根=该 tab），后端激活态任意。
// 这是前端 ScreenshotOverlay confirm 路由的 Go 侧对偶；改回无条件旧链即红。
func TestScreenshotAttachmentSaveChainAnchorsOwningTabRoot(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	app.activeTabID = "tab_hp"

	// 前端 confirm 的分叉（ScreenshotOverlay.tsx）：tabId ? ForTab : legacy。
	// 这里走 ForTab 半边，断言落所属 tab 根——即验收①「截图→落所属 tab 根」。
	tabID := "tab_gl"
	dataURL := tl2193PNGDataURL(t)
	rel, err := app.SaveScreenshotAttachmentForTab(tabID, dataURL)
	if err != nil {
		t.Fatalf("tab-scoped screenshot save: %v", err)
	}
	if _, err := os.Stat(filepath.Join(globalRoot, filepath.FromSlash(rel))); err != nil {
		t.Fatalf("screenshot landed outside the owning tab root %s: %v", globalRoot, err)
	}
	if files := tl2193AttachmentFiles(t, hpRoot); len(files) != 0 {
		t.Fatalf("screenshot confirm leaked into the backend-active tab root: %v", files)
	}
}

// TestScreenshotAttachmentForTabDeclinesUnknownAndRootlessTab 钉「严格解析拒绝
// 猜测」：未知 tab / 无根 tab / 空 tabID 一律报错且零写盘——截图链与粘贴链
// 同款 fail-loud，杜绝静默跨项目写（失败模式④）。
func TestScreenshotAttachmentForTabDeclinesUnknownAndRootlessTab(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	tl2193SeedTab(t, app, "tab_rootless", "")
	app.activeTabID = "tab_hp"
	dataURL := tl2193PNGDataURL(t)

	if _, err := app.SaveScreenshotAttachmentForTab("tab_missing", dataURL); err == nil {
		t.Fatal("unknown tab must decline, not guess a root")
	}
	if _, err := app.SaveScreenshotAttachmentForTab("tab_rootless", dataURL); err == nil {
		t.Fatal("rootless tab must decline, not guess a root")
	}
	if _, err := app.SaveScreenshotAttachmentForTab("", dataURL); err == nil {
		t.Fatal("empty tab id must decline, not guess a root")
	}
	if files := tl2193AttachmentFiles(t, hpRoot); len(files) != 0 {
		t.Fatalf("declined screenshot saves must not write anywhere (hp): %v", files)
	}
	if files := tl2193AttachmentFiles(t, globalRoot); len(files) != 0 {
		t.Fatalf("declined screenshot saves must not write anywhere (global): %v", files)
	}
}

// TestScreenshotAttachmentForTabZeroRegressionForProjectTab 是 Harry_Potter 自家
// 零回归半边：后端激活在 Global，Harry_Potter tab 自己确认截图仍落自己根。
func TestScreenshotAttachmentForTabZeroRegressionForProjectTab(t *testing.T) {
	app := relocateTestApp(t)
	hpRoot := t.TempDir()
	globalRoot := t.TempDir()
	tl2193SeedTab(t, app, "tab_hp", hpRoot)
	tl2193SeedTab(t, app, "tab_gl", globalRoot)
	app.activeTabID = "tab_gl"

	rel, err := app.SaveScreenshotAttachmentForTab("tab_hp", tl2193PNGDataURL(t))
	if err != nil {
		t.Fatalf("SaveScreenshotAttachmentForTab(hp tab): %v", err)
	}
	if _, err := os.Stat(filepath.Join(hpRoot, filepath.FromSlash(rel))); err != nil {
		t.Fatalf("screenshot attachment not in owning project root %s: %v", hpRoot, err)
	}
	if files := tl2193AttachmentFiles(t, globalRoot); len(files) != 0 {
		t.Fatalf("wrong-root leak into global attachments: %v", files)
	}
}
