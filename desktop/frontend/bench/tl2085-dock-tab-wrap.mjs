#!/usr/bin/env node
// tl2085 DOM 验收 bench — 右侧边栏 dock tab 等分改自适应 + 窄态 icon-only +
// tooltip + detailview 分屏下限。
//
// 根因：`.workbench-dock__tabs--wrap .workbench-dock__tab` 硬编码
// flex: 0 0 calc(25% - 2.5px)（未扣 34px 图标+内边距开销），280px dock 下
// 8 个两字标签全部截断成单字；分屏详情列无宽度下限，窄宽度中文逐字竖排。
// 修复：两层（base+theme）改 flex: 1 1 auto + min-width: fit-content（118px
// 上限防异常拉伸）；≤340px dock 窄态 icon-only（保证任何合法 dock 宽 ≤2 行）；
// tab 补 wrap 态 title tooltip；分屏列表列上限 min(200px, 100%-180px) 保
// 详情列 180px 横排下限，分隔条同尺对齐。
//
// 断言面（验收矩阵）：
//   B1 dock=280px + 8 tab：wrap 类挂载、8 tab、零半个字（label 隐藏或完整）、
//      tab 条 ≤2 行、无横向滚动、每 tab 有 title tooltip
//   B2 破坏即红对偶（DOM 半边）：注入 quarter-cell bug 形态 + 强制显示 label
//      → 截断真实复现（断言必然转红）；撤注入 → 复绿
//   B3 dock=480px：label 完整显示、≤2 行、无 tab 宽度异常拉伸（≤118px 上限）、
//      八卡切换零回归（aria-selected 跟随 + 零 pageerror）
//   B4 非 wrap 回归（不带 bench-tabs）：5 tab 形态零回归（类、标签、切换）
//   B5 detailview：280px dock 开「任务」tab——若分屏渲染（面板非空）则详情列
//      ≥170px（180px 下限 - slack）；注入旧 grid 形态 → 收窄真实复现（红）→
//      撤注入复绿；面板空态时 NOTICE 跳过（静态半边守护，见 __tests__）
// 静态半边：src/__tests__/tl2085-dock-tab-wrap-adaptive.test.ts。
//
// dock 宽度走真实持久化链：预置 localStorage reasonix.layoutPreferences.v1
// 的 sizes.rightDockTreeWidth + reasonix.rightDock.userWidthActive=1（tl1129
// 用户宽度指示位——缺它窄态 preferred 会被 246 rail 公式打回）。
// 8 tab 场景需要 ?bench-tabs=1（bridge mock 的 DesktopStartupSettings 实验
// 位注入；真实构建不读该参数）。浏览器：PLAYWRIGHT_BROWSERS_PATH 已设则透传。
// 用法：node bench/tl2085-dock-tab-wrap.mjs [--port 4685] [--shot <目录>]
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
const port = Number(argOf("--port", process.env.REASONIX_TL2085_PORT ?? 4685));

const { chromium } = await import("playwright");

let passed = 0;
let failed = 0;
const notices = [];
function assert(condition, message) {
  if (!condition) {
    failed += 1;
    process.stdout.write(`  FAIL  ${message}\n`);
    throw new Error(`assertion failed: ${message}`);
  }
  passed += 1;
  process.stdout.write(`  PASS  ${message}\n`);
}
function notice(message) {
  notices.push(message);
  process.stdout.write(`  NOTICE ${message}\n`);
}

async function seedDockWidth(page, width) {
  // 走真实持久化链（layoutPreferences + tl1129 用户宽度指示位）。
  await page.addInitScript(([w]) => {
    window.localStorage.setItem("reasonix.layoutPreferences.v1", JSON.stringify({ sizes: { rightDockTreeWidth: w } }));
    window.localStorage.setItem("reasonix.rightDock.userWidthActive", "1");
  }, [width]);
}

const MEASURE_TABS = () => {
  const dock = document.querySelector(".workbench-dock");
  const strip = document.querySelector(".workbench-dock__tabs");
  const tabs = [...document.querySelectorAll(".workbench-dock__tabs .workbench-dock__tab")];
  return {
    dockWidth: dock ? +dock.getBoundingClientRect().width.toFixed(1) : null,
    stripClass: strip?.getAttribute("class") ?? null,
    stripWidth: strip ? +strip.getBoundingClientRect().width.toFixed(1) : null,
    stripHeight: strip ? +strip.getBoundingClientRect().height.toFixed(1) : null,
    stripClientWidth: strip ? strip.clientWidth : null,
    stripScrollWidth: strip ? strip.scrollWidth : null,
    tabs: tabs.map((tab) => {
      const label = tab.querySelector(".workbench-dock__tab-label");
      const style = label ? getComputedStyle(label) : null;
      return {
        title: tab.getAttribute("title"),
        text: label?.textContent ?? "",
        labelDisplay: style?.display ?? null,
        labelClient: label ? label.clientWidth : null,
        labelScroll: label ? label.scrollWidth : null,
        tabWidth: +tab.getBoundingClientRect().width.toFixed(1),
      };
    }),
  };
};

async function settle(page, frames = 12) {
  await page.evaluate((count) => new Promise((resolve) => {
    const tick = () => (--count <= 0 ? resolve() : requestAnimationFrame(tick));
    requestAnimationFrame(tick);
  }), frames);
}

// 半个字判定：label 可见时 scrollWidth 超过 clientWidth = 文本被裁（截断）。
const halfCharTabs = (m) => m.tabs.filter((t) => t.labelDisplay !== "none" && t.labelScroll > t.labelClient + 1);
const truncatedTabs = (m) => m.tabs.filter((t) => t.text.length > 0 && t.labelScroll > t.labelClient + 1);

const WIDEN_OK = ["加宽面板", "Widen panel", "加寬面板"];
const WIDEN_STALE = ["加宽预览", "Widen preview", "加寬預覽"];

const server = await createServer({
  root: frontendDir,
  logLevel: "silent",
  server: { host: "127.0.0.1", port, strictPort: true },
});
await server.listen();

const browser = await chromium.launch({ headless: true });

try {
  // ---------- B1: dock=280px，wrap 态 8 tab ----------
  const p1 = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  const p1Errors = [];
  p1.on("pageerror", (error) => p1Errors.push(error.message));
  await seedDockWidth(p1, 280);
  await p1.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&bench-tabs=1`, { waitUntil: "domcontentloaded" });
  await p1.locator(".workbench-dock").waitFor();
  await p1.waitForTimeout(900);
  await settle(p1);

  const m1 = await p1.evaluate(MEASURE_TABS);
  assert(m1.dockWidth !== null && m1.dockWidth >= 270 && m1.dockWidth <= 292, `B1 dock width ≈280 (got ${m1.dockWidth})`);
  assert((m1.stripClass ?? "").includes("workbench-dock__tabs--wrap"), "B1 wrap mode active (bench-tabs=1)");
  assert(m1.tabs.length === 8, `B1 8 dock tabs render (got ${m1.tabs.length})`);
  const hidden1 = m1.tabs.filter((t) => t.labelDisplay === "none").length;
  assert(halfCharTabs(m1).length === 0, `B1 zero half-char truncation at 280px (hidden labels: ${hidden1}/8, truncated: ${halfCharTabs(m1).length})`);
  assert(m1.stripHeight <= 62, `B1 tab strip ≤2 rows (height ${m1.stripHeight}px > 62px would mean 3 rows)`);
  assert(m1.stripScrollWidth <= m1.stripClientWidth + 1, `B1 no horizontal overflow (scroll ${m1.stripScrollWidth} vs client ${m1.stripClientWidth})`);
  assert(m1.tabs.every((t) => typeof t.title === "string" && t.title.length > 0), "B1 every tab carries a title tooltip");
  assert(m1.tabs.every((t) => t.title === t.text || t.labelDisplay === "none"), "B1 tooltip text matches the label (icon-only tabs keep the full name in title)");
  await p1.screenshot({ path: path.join(outDir, "tl2085-dock280.png") });

  // ---------- B2: 破坏即红对偶 —— 注入 quarter-cell bug 形态 ----------
  await p1.addStyleTag({
    content: `
      .workbench-dock__tabs--wrap .workbench-dock__tab { flex: 0 0 calc(25% - 2.5px) !important; min-width: 0 !important; max-width: calc(25% - 2.5px) !important; }
      .workbench-dock__tabs--wrap .workbench-dock__tab-label { display: inline !important; }
    `,
  });
  await settle(p1);
  const bug = await p1.evaluate(MEASURE_TABS);
  assert(truncatedTabs(bug).length >= 6, `B2 bug form reproduces single-char truncation (truncated ${truncatedTabs(bug).length}/8, want ≥6)`);
  // 对偶红：修复自身的「零半个字」判据（halfCharTabs==0）在 bug 形态下必然
  // 判假——即断言真实转红，而非仅数值漂移。
  assert(halfCharTabs(bug).length > 0, `B2 dual: the no-half-char assertion flips red under the bug form (${halfCharTabs(bug).length} truncated tabs visible)`);
  await p1.evaluate(() => {
    for (const el of document.querySelectorAll("style")) {
      if ((el.textContent ?? "").includes("calc(25% - 2.5px) !important")) el.remove();
    }
  });
  await settle(p1);
  const restored = await p1.evaluate(MEASURE_TABS);
  assert(halfCharTabs(restored).length === 0 && restored.stripHeight <= 62, "B2 dual: after removing the injection the fix reads green again");

  // ---------- B5: detailview 分屏下限（280px dock 开「任务」tab） ----------
  await p1.evaluate(() => {
    const tabs = [...document.querySelectorAll(".workbench-dock__tabs .workbench-dock__tab")];
    tabs[tabs.length - 1].click();
  });
  await p1.waitForTimeout(700);
  await settle(p1);
  const splitRendered = await p1.evaluate(() => Boolean(document.querySelector(".subagents-panel--split")));
  if (splitRendered) {
    const measureDetail = () => {
      const detail = document.querySelector(".subagents-panel--split .subagents-panel__detailview");
      const splitter = document.querySelector(".subagents-panel__splitter");
      return {
        detailWidth: detail ? +detail.getBoundingClientRect().width.toFixed(1) : null,
        splitterLeft: splitter ? +splitter.getBoundingClientRect().left.toFixed(1) : null,
        detailRight: detail ? +detail.getBoundingClientRect().left.toFixed(1) : null,
      };
    };
    const d1 = await p1.evaluate(measureDetail);
    assert(d1.detailWidth >= 170, `B5 detail column keeps the 180px floor at a 280px dock (got ${d1.detailWidth}px)`);
    if (d1.splitterLeft !== null && d1.detailRight !== null) {
      assert(Math.abs(d1.splitterLeft - d1.detailRight) <= 6, `B5 splitter pinned to the real list/detail boundary (splitter ${d1.splitterLeft} vs detail ${d1.detailRight})`);
    }
    // B5 对偶：注入旧 grid 形态（列表列硬 200px）→ 详情列收窄、断言转红
    await p1.addStyleTag({
      content: `.subagents-panel--split { grid-template-columns: var(--subagents-list-width, 200px) minmax(0, 1fr) !important; }`,
    });
    await settle(p1);
    const d2 = await p1.evaluate(measureDetail);
    assert(d2.detailWidth < 130, `B5 bug form reproduces the collapsed detail column (got ${d2.detailWidth}px, want <130)`);
    // 对偶红：修复自身的「详情列 ≥170px」判据在旧 grid 形态下必然判假。
    assert(d2.detailWidth < 170, `B5 dual: the detail-floor assertion flips red under the old grid form (${d2.detailWidth}px < 170)`);
    await p1.evaluate(() => {
      for (const el of document.querySelectorAll("style")) {
        if ((el.textContent ?? "").includes("grid-template-columns: var(--subagents-list-width, 200px) minmax(0, 1fr) !important")) el.remove();
      }
    });
    await settle(p1);
    const d3 = await p1.evaluate(measureDetail);
    assert(d3.detailWidth >= 170, `B5 dual: after removing the injection the floor reads green again (${d3.detailWidth}px)`);
    await p1.screenshot({ path: path.join(outDir, "tl2085-detailview-280.png") });
  } else {
    notice("B5: bench mock 面板为空态（无 .subagents-panel--split）——详情列几何由静态半边守护（__tests__/tl2085 断言⑤），DOM 半边跳过");
  }

  // widen 文案（若工具条渲染）：新文案在场、旧文案退场、aria-pressed 保持
  const widen = await p1.evaluate(() => {
    const btn = document.querySelector(".subagents-panel__wide");
    return btn ? { text: btn.textContent?.trim() ?? "", pressed: btn.getAttribute("aria-pressed") } : null;
  });
  if (widen) {
    assert(WIDEN_OK.includes(widen.text), `B5 widen copy updated (got "${widen.text}")`);
    assert(!WIDEN_STALE.includes(widen.text), "B5 stale widen copy gone");
    assert(widen.pressed === "true" || widen.pressed === "false", `B5 widen aria-pressed intact (got ${widen.pressed})`);
  } else {
    notice("B5: widen 工具条未渲染（bench 无子代理内容）——文案由静态半边守护（断言⑦）");
  }
  assert(p1Errors.length === 0, `280px run emits no page errors (${p1Errors.length})`);
  await p1.close();

  // ---------- B3: dock=480px，label 完整 + 零拉伸 + 八卡切换回归 ----------
  const p2 = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  const p2Errors = [];
  p2.on("pageerror", (error) => p2Errors.push(error.message));
  await seedDockWidth(p2, 480);
  await p2.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&bench-tabs=1`, { waitUntil: "domcontentloaded" });
  await p2.locator(".workbench-dock").waitFor();
  await p2.waitForTimeout(900);
  await settle(p2);
  const m2 = await p2.evaluate(MEASURE_TABS);
  assert(m2.dockWidth !== null && m2.dockWidth >= 470 && m2.dockWidth <= 492, `B3 dock width ≈480 (got ${m2.dockWidth})`);
  assert(m2.tabs.length === 8, `B3 8 tabs at 480px (got ${m2.tabs.length})`);
  assert(m2.tabs.every((t) => t.labelDisplay !== "none"), "B3 labels visible at 480px (icon-only tier not triggered)");
  assert(halfCharTabs(m2).length === 0, "B3 zero truncation at 480px");
  assert(m2.stripHeight <= 62, `B3 tab strip ≤2 rows (height ${m2.stripHeight}px)`);
  assert(m2.tabs.every((t) => t.tabWidth <= 121), `B3 no abnormal stretch: every tab ≤118px cap (worst ${Math.max(...m2.tabs.map((t) => t.tabWidth))}px)`);
  await p2.screenshot({ path: path.join(outDir, "tl2085-dock480.png") });

  // 八卡切换回归：逐个点击 → aria-selected 跟随 → 回「概览」
  const switchLog = await p2.evaluate(async () => {
    const tabs = [...document.querySelectorAll(".workbench-dock__tabs .workbench-dock__tab")];
    const log = [];
    for (const tab of tabs) {
      tab.click();
      await new Promise((r) => setTimeout(r, 120));
      log.push({
        text: tab.querySelector(".workbench-dock__tab-label")?.textContent ?? "",
        selected: tab.getAttribute("aria-selected"),
      });
    }
    return log;
  });
  assert(switchLog.length === 8 && switchLog.every((s) => s.selected === "true"), `B3 each of 8 tabs activates on click (${switchLog.filter((s) => s.selected === "true").length}/8)`);
  assert(new Set(switchLog.map((s) => s.text)).size === 8, "B3 8 distinct tab labels (八卡齐全)");
  assert(p2Errors.length === 0, `480px run emits no page errors (${p2Errors.length})`);
  await p2.close();

  // ---------- B4: 非 wrap 回归（不带 bench-tabs） ----------
  const p3 = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  const p3Errors = [];
  p3.on("pageerror", (error) => p3Errors.push(error.message));
  await seedDockWidth(p3, 420);
  await p3.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1`, { waitUntil: "domcontentloaded" });
  await p3.locator(".workbench-dock").waitFor();
  await p3.waitForTimeout(900);
  await settle(p3);
  const m3 = await p3.evaluate(MEASURE_TABS);
  assert(!(m3.stripClass ?? "").includes("workbench-dock__tabs--wrap"), "B4 non-wrap form unchanged (no --wrap class without bench-tabs)");
  assert(m3.tabs.length === 5, `B4 5 tabs in non-wrap form (got ${m3.tabs.length})`);
  assert(halfCharTabs(m3).length === 0, "B4 non-wrap labels untruncated at 420px");
  const nbSwitch = await p3.evaluate(async () => {
    const tabs = [...document.querySelectorAll(".workbench-dock__tabs .workbench-dock__tab")];
    let ok = 0;
    for (const tab of tabs) {
      tab.click();
      await new Promise((r) => setTimeout(r, 120));
      if (tab.getAttribute("aria-selected") === "true") ok += 1;
    }
    return ok;
  });
  assert(nbSwitch === 5, `B4 all 5 non-wrap tabs activate (${nbSwitch}/5)`);
  assert(p3Errors.length === 0, `non-wrap run emits no page errors (${p3Errors.length})`);
  await p3.close();

  for (const n of notices) process.stdout.write(`  NOTE  ${n}\n`);
  process.stdout.write(`\ntl2085 bench: ${passed} passed, ${failed} failed\n`);
} finally {
  await browser.close();
  await server.close();
}
if (failed > 0) process.exit(1);
