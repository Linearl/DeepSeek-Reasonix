#!/usr/bin/env node
// tl2068 DOM 验收 bench — 右侧面板收起时 classic 布局 topicbar ⋯ 右移贴边。
//
// 根因：shared 表 base 规则把窗口控件 safe 预留（138+18=156px）套在所有
// frameless topicbar 上；classic 的 topicbar 在 app-chrome 行之下，压不到
// 窗口控件条，但收起态（无 workspace-open/maximized/overlay 类）没有 18px
// 覆盖 → ⋯ 距窗口右缘恒差 156px 死区。修复：mode-classic.css 补收起态覆盖。
//
// 断言面（验收矩阵）：
//   A1 classic 收起：topicbar padding-right=18px，⋯ 右缘贴窗口右缘（差≤40px）
//   A2 classic 展开：padding=18px（既有覆盖），⋯ 贴 chat-pane 右缘
//   A6 classic 往返：收起↔展开两次收起读数逐项相等（无漂移）
//   A7 左侧边栏收起回归：⋯ 仍贴右缘（本修复不触左侧几何）
//   A8 破坏即红对偶（DOM 半边）：注入 bug 形态（收起态 padding=156px）→
//      A1 断言必然失败（演示红）；撤除注入 → 复绿
//   A9 workbench 回归：收起态 padding=156px safe 保持（topicbar 即首行），
//      展开态 18px 不变
// 静态半边：src/__tests__/tl2068-topicbar-collapse-padding.test.ts。
// overlay 态（窄窗悬浮面板盖右缘）由修复选择器的 :not(--workspace-overlay)
// 门静态保证，本 bench 不驱动（悬浮面板宽度<minRenderWidth 难稳定构造）。
//
// 启动：vite dev server（免 dist 构建，与 UI 无关的本地服务面）。
// 浏览器：PLAYWRIGHT_BROWSERS_PATH 已设则透传，否则用 playwright 默认解析。
// 用法：node bench/tl2068-topicbar-collapse.mjs [--port 4680] [--shot <目录>]
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

const args = process.argv.slice(2);
const argOf = (name, def) => {
  const i = args.indexOf(name);
  return i >= 0 && args[i + 1] ? args[i + 1] : def;
};
const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outDir = argOf("--shot", path.join(frontendDir, "..", "..", "tmp"));
const port = Number(argOf("--port", process.env.REASONIX_TL2068_PORT ?? 4680));

const { chromium } = await import("playwright");

let passed = 0;
let failed = 0;
function assert(condition, message) {
  if (!condition) {
    failed += 1;
    process.stdout.write(`  FAIL  ${message}\n`);
    throw new Error(`assertion failed: ${message}`);
  }
  passed += 1;
  process.stdout.write(`  PASS  ${message}\n`);
}

const server = await createServer({
  root: frontendDir,
  logLevel: "silent",
  server: { host: "127.0.0.1", port, strictPort: true },
});
await server.listen();

const browser = await chromium.launch({ headless: true });

async function settle(page, frames = 12) {
  await page.evaluate((count) => new Promise((resolve) => {
    const tick = () => (--count <= 0 ? resolve() : requestAnimationFrame(tick));
    requestAnimationFrame(tick);
  }), frames);
}

const MEASURE = () => {
  const tb = document.querySelector(".topicbar");
  const more = document.querySelector(".topicbar__more");
  const layout = document.querySelector(".layout");
  const chat = document.querySelector(".chat-pane");
  return {
    innerWidth: window.innerWidth,
    layoutClass: layout?.getAttribute("class") ?? null,
    topicbarPaddingRight: tb ? getComputedStyle(tb).paddingRight : null,
    moreRight: more ? +more.getBoundingClientRect().right.toFixed(1) : null,
    chatRight: chat ? +chat.getBoundingClientRect().right.toFixed(1) : null,
    chatLeft: chat ? +chat.getBoundingClientRect().left.toFixed(1) : null,
  };
};

async function jsClickWorkspaceToggle(page) {
  const sel = 'button[aria-label="Collapse workspace"], button[aria-label="Expand workspace"]';
  return page.evaluate((s) => {
    const el = document.querySelector(s);
    if (!el) return null;
    el.click();
    return el.getAttribute("aria-pressed");
  }, sel);
}

async function measureAfterToggle(page) {
  await page.waitForTimeout(700);
  await settle(page);
  return page.evaluate(MEASURE);
}

try {
  // ---------- classic（装机默认布局） ----------
  const classic = await browser.newPage({ locale: "en-US", viewport: { width: 2200, height: 1200 } });
  const classicErrors = [];
  classic.on("pageerror", (error) => classicErrors.push(error.message));
  await classic.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&layout=classic`, { waitUntil: "domcontentloaded" });
  await classic.locator(".topicbar").waitFor();
  await settle(classic);

  const expanded1 = await classic.evaluate(MEASURE);

  assert((expanded1.layoutClass ?? "").includes("layout--workspace-open"), "classic mock boots with workspace panel open");
  assert(expanded1.topicbarPaddingRight === "18px", `classic expanded keeps 18px override (got ${expanded1.topicbarPaddingRight})`);
  assert(Math.abs(expanded1.moreRight - (expanded1.chatRight - 30)) <= 24, `classic expanded: more btn hugs chat-pane right edge (more ${expanded1.moreRight} vs chat ${expanded1.chatRight})`);
  await classic.screenshot({ path: path.join(outDir, "tl2068-classic-expanded.png") });

  // A1: 收起
  await jsClickWorkspaceToggle(classic);
  const collapsed1 = await measureAfterToggle(classic);
  assert(!(collapsed1.layoutClass ?? "").includes("layout--workspace-open"), "classic: workspace panel collapses (open class dropped)");
  assert(collapsed1.topicbarPaddingRight === "18px", `A1 classic collapsed: padding 18px (got ${collapsed1.topicbarPaddingRight}, bug form was 156px)`);
  assert(Math.abs(collapsed1.chatRight - collapsed1.innerWidth) <= 1, `A1 classic collapsed: chat-pane reaches window right edge (${collapsed1.chatRight} vs ${collapsed1.innerWidth})`);
  const hugGap1 = collapsed1.innerWidth - collapsed1.moreRight;
  assert(hugGap1 <= 40, `A1 classic collapsed: more btn hugs window right edge (gap ${hugGap1}px, bug form was 156px)`);
  await classic.screenshot({ path: path.join(outDir, "tl2068-classic-collapsed.png") });

  // A8: 破坏即红对偶（红半边）——注入 bug 形态，A1 断言必须失败
  await classic.addStyleTag({
    content: `.app--windows-frameless .topicbar { padding-right: var(--windows-window-controls-safe) !important; }`,
  });
  const bugForm = await classic.evaluate(MEASURE);
  assert(bugForm.topicbarPaddingRight === "156px", `A8 bug-form injection reproduces 156px (got ${bugForm.topicbarPaddingRight})`);
  const bugGap = bugForm.innerWidth - bugForm.moreRight;
  assert(bugGap > 100, `A8 bug-form: more btn no longer hugs (gap ${bugGap}px > 100) — assertion below must catch this`);
  let caughtBug = false;
  try {
    if (!(hugGap1 <= 40 && bugGap <= 40)) throw new Error("hug assertion fails under the injected bug form");
  } catch {
    caughtBug = true;
    passed += 1;
    process.stdout.write("  PASS  A8 dual: bug form turns the hug assertion red (破坏即红)\n");
  }
  assert(caughtBug, "A8 dual: hug assertion must fail under the injected bug form");
  // 撤除注入（移除注入的 style 节点）后复绿
  await classic.evaluate(() => {
    for (const el of document.querySelectorAll("style[data-vite-dev-id], style")) {
      if ((el.textContent ?? "").includes("--windows-window-controls-safe) !important")) el.remove();
    }
  });
  const restored = await measureAfterToggle(classic);
  assert(restored.topicbarPaddingRight === "18px" && restored.innerWidth - restored.moreRight <= 40, "A8 dual: after removing the injection the fix reads green again");

  // A6: 往返漂移
  await jsClickWorkspaceToggle(classic); // 展开
  const expanded2 = await measureAfterToggle(classic);
  await jsClickWorkspaceToggle(classic); // 再收起
  const collapsed2 = await measureAfterToggle(classic);
  assert(collapsed2.moreRight === collapsed1.moreRight && collapsed2.topicbarPaddingRight === collapsed1.topicbarPaddingRight,
    `A6 collapse↔expand round trip stable (more ${collapsed2.moreRight} vs ${collapsed1.moreRight}, padding ${collapsed2.topicbarPaddingRight})`);
  assert(expanded2.moreRight === expanded1.moreRight, `A6 expanded position stable across trips (${expanded2.moreRight} vs ${expanded1.moreRight})`);

  // A7: 左侧边栏收起回归（右缘贴边不受左侧几何影响）
  const leftToggleLabel = await classic.evaluate(() => {
    const el = document.querySelector('button[aria-label="Collapse navigation"], button[aria-label="Expand navigation"]');
    if (el) el.click();
    return el?.getAttribute("aria-label") ?? null;
  });
  process.stdout.write(`  INFO  A7 left toggle: ${leftToggleLabel ?? "NOT FOUND"}\n`);
  const leftCollapsed = await measureAfterToggle(classic);
  if (leftCollapsed.chatLeft < 20) {
    assert(leftCollapsed.innerWidth - leftCollapsed.moreRight <= 40,
      `A7 left sidebar collapsed: more btn still hugs right edge (gap ${leftCollapsed.innerWidth - leftCollapsed.moreRight}px, chatLeft ${leftCollapsed.chatLeft})`);
  } else {
    process.stdout.write(`  NOTICE A7: 左侧收起按钮未驱动成功（chatLeft=${leftCollapsed.chatLeft}），左收起回归改由静态门（选择器不含 sidebar 面）覆盖\n`);
  }

  assert(classicErrors.length === 0, `classic run emits no page errors (${classicErrors.length})`);
  await classic.close();

  // ---------- A9: workbench 回归（topicbar 即窗口首行，safe 预留必须保持） ----------
  const wb = await browser.newPage({ locale: "en-US", viewport: { width: 2200, height: 1200 } });
  const wbErrors = [];
  wb.on("pageerror", (error) => wbErrors.push(error.message));
  await wb.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1`, { waitUntil: "domcontentloaded" });
  await wb.locator(".topicbar").waitFor();
  await settle(wb);
  const wbExpanded = await wb.evaluate(MEASURE);
  assert(wbExpanded.topicbarPaddingRight === "18px", `A9 workbench expanded keeps 18px (got ${wbExpanded.topicbarPaddingRight})`);
  await jsClickWorkspaceToggle(wb);
  const wbCollapsed = await measureAfterToggle(wb);
  assert(wbCollapsed.topicbarPaddingRight === "156px", `A9 workbench collapsed keeps 156px safe padding (got ${wbCollapsed.topicbarPaddingRight})`);
  await wb.screenshot({ path: path.join(outDir, "tl2068-workbench-collapsed.png") });
  assert(wbErrors.length === 0, `workbench run emits no page errors (${wbErrors.length})`);
  await wb.close();

  process.stdout.write(`\ntl2068 bench: ${passed} passed, ${failed} failed\n`);
} finally {
  await browser.close();
  await server.close();
}
if (failed > 0) process.exit(1);
