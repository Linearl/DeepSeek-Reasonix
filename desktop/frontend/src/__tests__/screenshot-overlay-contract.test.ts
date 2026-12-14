// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/screenshot-overlay-contract.test.ts
//
// tl 1087: source-contract coverage for the parts of the screenshot overlay
// that need a real 2d context and pixel geometry — which jsdom cannot host,
// so composer-screenshot.test.tsx covers only the wiring. What is pinned here
// is the flow the user asked for, as it appears in the component source: the
// four tools, the undo/redo stack hookup, double-click confirm, Ctrl+S save,
// Esc cancel, the selection-size readout, and the crop-to-selection export.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

const here = dirname(fileURLToPath(import.meta.url));
const overlaySource = readFileSync(resolve(here, "../components/ScreenshotOverlay.tsx"), "utf8");
const modelSource = readFileSync(resolve(here, "../lib/screenshotAnnotation.ts"), "utf8");
const composerSource = readFileSync(resolve(here, "../components/Composer.tsx"), "utf8");
// tl2065 大收拢：screenshot App 方法迁 binds_app.go（screenshot_app.go 留助手）
// ——后端钉并集读（rot154 批4，crash-jank 并集查先例）。
const backendSource = readFileSync(resolve(here, "../../../screenshot_app.go"), "utf8") +
  readFileSync(resolve(here, "../../../binds_app.go"), "utf8");
// tl 1412: the annotation painter moved to lib/annotationRender.ts (shared
// with the image-viewer annotation editor); the painting contracts below
// read that file instead of the overlay component.
const renderSource = readFileSync(resolve(here, "../lib/annotationRender.ts"), "utf8");

console.log("\ntl 1087 screenshot overlay contract");

ok(
  /SCREENSHOT_TOOLS/.test(overlaySource) && /"rect" \| "arrow" \| "text" \| "mosaic"/.test(modelSource),
  "the four tl 1087 tools are the shipped tool list (rect/arrow/text/mosaic)",
);

ok(
  /onDoubleClick=\{\(\) => \{[\s\S]*?if \(selectionRef\.current\) void confirm\(\)/.test(overlaySource),
  "double-clicking the selection confirms (attaches the image)",
);

ok(
  /event\.key\.toLowerCase\(\) === "s"/.test(overlaySource) && /saveToFile\(\)/.test(overlaySource),
  "Ctrl+S opens the save-to-file flow before confirming",
);

ok(
  /event\.key === "Escape"[\s\S]*?onClose\(\)/.test(overlaySource),
  "Escape cancels the overlay",
);

ok(
  /doUndo\(\)|undoAnnotation/.test(overlaySource) && /doRedo\(\)|redoAnnotation/.test(overlaySource),
  "the toolbar wires undo and redo to the history stack",
);

ok(
  /hitTestSelectionHandle/.test(overlaySource) && /resizeSelectionByHandle/.test(overlaySource),
  "selection handles hit-test and resize through the pure model",
);

ok(
  /Math\.round\(selection\.width\).*×.*Math\.round\(selection\.height\)/s.test(overlaySource),
  "the selection shows a live pixel size readout",
);

ok(
  /drawImage\(region, 0, 0\)/.test(overlaySource) && /screenshotRegionToCanvas/.test(overlaySource),
  "the export crops to the selection instead of shipping the whole screen",
);

ok(
  /SaveScreenshotAttachment\(dataUrl\)/.test(overlaySource),
  "confirm saves through the workspace attachment link (no clipboard)",
);

// tl2193 残留修复（153候）：确认保存链按 tabId 路由——有 tabId 走
// SaveScreenshotAttachmentForTab（根=所属 tab 的 workspace root），无 tabId
// 显式走旧链。破坏即红：把路由改回无条件 SaveScreenshotAttachment（旧错误
// 形态）→ 下面三条断言红。
ok(
  /tabId \? app\.SaveScreenshotAttachmentForTab\(tabId, dataUrl\) : app\.SaveScreenshotAttachment\(dataUrl\)/.test(overlaySource),
  "confirm routes the attachment save by tabId (ForTab when owned, legacy otherwise)",
);

ok(
  /tabId\?: string;/.test(overlaySource) && /ScreenshotOverlay\(\{ open, onClose, onConfirm, tabId \}/.test(overlaySource),
  "the overlay takes the owning tabId and threads it into the confirm save",
);

ok(
  /tabId=\{tabId\}/.test(composerSource),
  "the Composer hands its tabId to the screenshot overlay",
);

ok(
  /ReleaseScreenshotCapture/.test(overlaySource),
  "the backend capture temp file is released when the overlay closes",
);

ok(
  /CaptureScreenshotAtCursor\(\)/.test(overlaySource),
  "the capture is grabbed from the backend at the cursor's monitor (tl 1087 plan A)",
);

console.log("\ntl 1087 composer screenshot wiring");

ok(
  /composer-screenshot-trigger/.test(composerSource) && /setScreenshotOverlayOpen\(true\)/.test(composerSource),
  "the composer toolbar button opens the overlay",
);

ok(
  // tl1847 预存红收口（tl1450 漂移）：tl1450-creation 步骤② (5eddbd9508)
  // 删 creation 布局时把 !heroMode 从 gating 中移除（三布局→两布局，
  // hero 概念退役），本断言未跟随——基线即红 21 天。对齐现状：按钮只由
  // attachmentInputEnabled gate。
  /\{attachmentInputEnabled && \(\s*<div className="composer-screenshot-picker">/.test(composerSource),
  "the screenshot button is gated by attachmentInputEnabled (tl1450: hero gate removed with the creation layout)",
);

ok(
  /e\.key === "Escape" && screenshotOverlayOpen/.test(composerSource),
  "Escape is routed to the overlay, never to the composer's stop shortcut",
);

console.log("\ntl 1087 backend screenshot contract");

ok(
  /func \(a \*App\) CaptureScreenshotAtCursor\(\)/.test(backendSource) &&
    /func \(a \*App\) ReleaseScreenshotCapture\(/.test(backendSource) &&
    /func \(a \*App\) SaveScreenshotAttachment\(/.test(backendSource) &&
    /func \(a \*App\) SaveScreenshotAttachmentForTab\(/.test(backendSource) &&
    /func \(a \*App\) SaveScreenshotToPath\(/.test(backendSource) &&
    /func \(a \*App\) PickScreenshotExportFile\(/.test(backendSource),
  "backend exposes capture/release/attachment-save (legacy+ForTab)/file-save bindings",
);

ok(
  /reasonix-screenshot-/.test(backendSource),
  "the temp-dir guard prefix matches what CaptureScreenshotAtCursor creates",
);

console.log("\ntl 1088 screenshot overlay contract");

ok(
  /"ellipse" \| "pen" \| "number"/.test(modelSource) && /"ellipse",\s*"pen",\s*"number"/.test(modelSource),
  "the tl 1088 tool union and toolbar order include ellipse/pen/number",
);

ok(
  /buildPenAnnotation/.test(overlaySource) && /penPointsRef/.test(overlaySource),
  "the pen tool accumulates a polyline through a ref (off the render path)",
);

ok(
  /buildNumberAnnotation/.test(overlaySource) && /stampNumber\(numberCounter\)/.test(overlaySource),
  "the number tool stamps an auto-incrementing badge at the click point",
);

ok(
  // tl 1412: the painter lives in lib/annotationRender.ts; the overlay must
  // import it from there so both hosts share one rendering semantics.
  /import \{ drawAnnotation \} from "\.\.\/lib\/annotationRender"/.test(overlaySource) &&
    /case "ellipse"/.test(renderSource) && /ctx\.ellipse\(/.test(renderSource),
  "the ellipse tool strokes an ellipse through the canvas (shared tl 1412 renderer)",
);

ok(
  /copyToClipboard/.test(overlaySource) && /CopyScreenshotToClipboard\(dataUrl\)/.test(overlaySource),
  "the toolbar's copy button writes the final PNG through the backend clipboard path",
);

ok(
  /navigator\.clipboard\.write\(\[new ClipboardItem/.test(overlaySource),
  "clipboard copy falls back to the browser Clipboard API when the backend path is unavailable",
);

ok(
  /CaptureScreenshotVirtualDesktop\(\)/.test(overlaySource) && /crossMonitor/.test(overlaySource),
  "the cross-monitor toggle re-captures through the virtual-desktop binding",
);

ok(
  /func \(a \*App\) CaptureScreenshotVirtualDesktop\(/.test(backendSource),
  "the backend exposes the virtual-desktop capture binding",
);

ok(
  /func \(a \*App\) CopyScreenshotToClipboard\(/.test(backendSource) ||
    readFileSync(resolve(here, "../../../internal/desktop/screenshot/screenshot_clipboard_windows.go"), "utf8").includes("func writeClipboardImage("),
  "the backend clipboard write path exists (CF_PNG + CF_DIB via syscall)",
);

console.log("\ntl 1167 screenshot preview contract");

const enSource = readFileSync(resolve(here, "../locales/en.ts"), "utf8");
const zhSource = readFileSync(resolve(here, "../locales/zh.ts"), "utf8");
const zhTWSource = readFileSync(resolve(here, "../locales/zh-TW.ts"), "utf8");

ok(
  /loadCapturePreview\(shot\.path\)/.test(overlaySource) &&
    /app\.ScreenshotPreviewDataURL\(path\)/.test(overlaySource) &&
    !/AttachmentDataURL\(shot\.path\)/.test(overlaySource),
  "the overlay loads the capture preview through the screenshot-specific bridge (the capture path is absolute; AttachmentDataURL must keep rejecting it)",
);

ok(
  !/\.catch\(\(\) => ""\)/.test(overlaySource),
  "the silent empty-string preview fallback is gone — a failed preview must be visible, never a black frame",
);

ok(
  /class PreviewLoadError/.test(overlaySource) && /console\.warn\("\[screenshot\] preview load failed"/.test(overlaySource),
  "preview failures are logged and carry the backend reason into the overlay's error state",
);

ok(
  /screenshot\.previewFailed/.test(enSource) && /screenshot\.previewFailed/.test(zhSource) && /screenshot\.previewFailed/.test(zhTWSource),
  "all three locales carry the visible preview-failure message",
);

// tl2065 收拢并集读（rot154 批4）：守卫行（prefix/temp/abs）迁 binds_app.go。
const previewBackendSource = readFileSync(resolve(here, "../../../screenshot_app.go"), "utf8") +
  readFileSync(resolve(here, "../../../binds_app.go"), "utf8");
ok(
  /func \(a \*App\) ScreenshotPreviewDataURL\(/.test(backendSource),
  "the backend exposes the screenshot preview bridge",
);
ok(
  /reasonix-screenshot-/.test(previewBackendSource) && /os\.TempDir\(\)/.test(previewBackendSource) &&
    /filepath\.IsAbs/.test(previewBackendSource),
  "the preview bridge guards on the same capture-dir prefix as release, plus absolute path and temp-root containment",
);

// tl 1370 cursor-follow: while the overlay is open in single-monitor mode the
// picture must follow the cursor across display boundaries (WeChat/Snipaste
// baseline), re-capturing through the same chain the toggle uses — and the
// tl 1088 virtual-desktop chain stays untouched by the follow path.
const followBackendSource = readFileSync(resolve(here, "../../../internal/desktop/screenshot/screenshot_screen_windows.go"), "utf8");
ok(
  /export const CURSOR_FOLLOW_POLL_MS = 250/.test(overlaySource),
  "the cursor-follow poll interval is a named throttle constant (boundary-crossing detection, not per-move)",
);
ok(
  /app\.ScreenshotCursorMonitor\(\)/.test(overlaySource) && /device === followMonitorRef\.current/.test(overlaySource),
  "the follow loop samples the cursor's monitor and compares it against the captured display's identity",
);
ok(
  /followMonitorRef\.current = await sampleCursorMonitor\(\)/.test(overlaySource) && /if \(!open \|\| crossMonitor\) return;/.test(overlaySource),
  "the follow loop baselines at open time and stands down while the tl 1088 cross-monitor toggle is on",
);
ok(
  /followMonitorRef\.current = device;\s*\n\s*await recapture\(false\)/.test(overlaySource),
  "a display boundary crossing re-captures the cursor's display through the same chain as the toggle",
);
ok(
  /virtual \? await app\.CaptureScreenshotVirtualDesktop\(\) : await app\.CaptureScreenshotAtCursor\(\)/.test(overlaySource),
  "the virtual-desktop capture only rides the toggle branch; the follow path captures the cursor's display",
);
ok(
  /if \(captureInflightRef\.current\) return;/.test(overlaySource) && /captureInflightRef\.current = true/.test(overlaySource),
  "captures are serialised through an in-flight guard (a crossing storm cannot stack re-captures)",
);
// tl1942a 迁移重构：cursorMonitorKey() 改名 cursorMonitorFromPoint()（同一
// 「光标所在 monitor 纯查询」语义，共享给 DXGI capture 与 tl1370 follow——
// needle 随件换锚，tl2039 预存红收口；旧红被 ENOENT 崩掩盖）。
ok(
  /func cursorMonitorFromPoint\(/.test(followBackendSource) && /func \(a \*App\) ScreenshotCursorMonitor\(/.test(previewBackendSource),
  "the backend exposes the cursor-monitor identity query (pure query, no capture side effect)",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
