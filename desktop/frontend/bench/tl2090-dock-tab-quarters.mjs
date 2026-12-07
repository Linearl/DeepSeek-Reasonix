#!/usr/bin/env node
// tl2090 DOM 验收 bench — dock tab 四等分恢复（每行 4 个、文字可见、禁纯图标）。
//
// 背景：tl2085 的 fit-content 自适应 + ≤340px icon-only 在真机 dock 宽度下把
// tab 条推成纯图标两行（6+2 零文字），用户 20261208 拍板反转：截单字可接受、
// 纯图标不行。返修=回滚两层 quarter cell（Task 452 原形态）；tl2085 保留项
// （tooltip/detailview min()/三语文案/mock 钩子）不动。
//
// 断言面（rx 验收两条 + 回归）：
//   B1 dock=280px + 8 tab：**每行 4 个**（offsetTop 分组 [4,4]）、label 全部
//      可见（display ≠ none——截单字是允许形态）、tab 条 ≤2 行、无横向溢出、
//      tooltip 8/8（tl2085 保留项）
//   B2 破坏即红对偶：注入 icon-only（display:none）→「文字可见」判据真实翻红
//      （8/8 隐藏）→ 撤注入复绿
//   B3 dock=480px：每行 4 个、label 可见、八卡切换零回归（aria-selected 跟随
//      + 零 pageerror）
//   B4 非 wrap 回归（不带 bench-tabs）：5 tab 形态零回归
// 静态半边：src/__tests__/tl2090-dock-tab-quarters-restore.test.ts（含保留项
// 复核与 icon-only 反向钉）。
//
// dock 宽度走真实持久化链（layoutPreferences rightDockTreeWidth + tl1129 用户
// 宽度指示位）；8 tab 场景需 ?bench-tabs=1（bridge mock 专属，真实构建不读）。
// 用法：node bench/tl2090-dock-tab-quarters.mjs [--port 4690] [--shot <目录>]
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
const port = Number(argOf("--port", process.env.REASONIX_TL2090_PORT ?? 4690));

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

async function seedDockWidth(page, width) {
  await page.addInitScript(([w]) => {
    window.localStorage.setItem("reasonix.layoutPreferences.v1", JSON.stringify({ sizes: { rightDockTreeWidth: w } }));
    window.localStorage.setItem("reasonix.rightDock.userWidthActive", "1");
  }, [width]);
}

const MEASURE_TABS = () => {
  const dock = document.querySelector(".workbench-dock");
  const strip = document.querySelector(".workbench-dock__tabs");
  const tabs = [...document.querySelectorAll(".workbench-dock__tabs .workbench-dock__tab")];
  const rows = {};
  tabs.forEach((tab) => {
    const top = Math.round(tab.getBoundingClientRect().top);
    rows[top] = (rows[top] ?? 0) + 1;
  });
  return {
    dockWidth: dock ? +dock.getBoundingClientRect().width.toFixed(1) : null,
    stripClass: strip?.getAttribute("class") ?? null,
    stripHeight: strip ? +strip.getBoundingClientRect().height.toFixed(1) : null,
    stripClientWidth: strip ? strip.clientWidth : null,
    stripScrollWidth: strip ? strip.scrollWidth : null,
    rowCounts: Object.values(rows),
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

const hiddenLabels = (m) => m.tabs.filter((t) => t.labelDisplay === "none").length;

const server = await createServer({
  root: frontendDir,
  logLevel: "silent",
  server: { host: "127.0.0.1", port, strictPort: true },
});
await server.listen();

const browser = await chromium.launch({ headless: true });

try {
  // ---------- B1: dock=280px，wrap 态 8 tab，四等分恢复 ----------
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
  assert(
    m1.rowCounts.length === 2 && m1.rowCounts[0] === 4 && m1.rowCounts[1] === 4,
    `B1 rx 验收② 每行 4 个恢复 (rows ${JSON.stringify(m1.rowCounts)}, bug form was [6,2])`,
  );
  assert(m1.stripHeight <= 62, `B1 tab strip ≤2 rows (height ${m1.stripHeight}px)`);
  assert(hiddenLabels(m1) === 0, `B1 rx 验收① 文字可见、非纯图标 (hidden labels: ${hiddenLabels(m1)}/8)`);
  assert(m1.stripScrollWidth <= m1.stripClientWidth + 1, `B1 no horizontal overflow (scroll ${m1.stripScrollWidth} vs client ${m1.stripClientWidth})`);
  assert(m1.tabs.every((t) => typeof t.title === "string" && t.title.length > 0), "B1 keep: every tab still carries a title tooltip (tl2085 retained)");
  await p1.screenshot({ path: path.join(outDir, "tl2090-dock280.png") });

  // ---------- B2: 破坏即红对偶 —— 注入 icon-only（用户否决形态） ----------
  await p1.addStyleTag({
    content: `.workbench-dock__tabs--wrap .workbench-dock__tab-label { display: none !important; }`,
  });
  await settle(p1);
  const bug = await p1.evaluate(MEASURE_TABS);
  assert(hiddenLabels(bug) === 8, `B2 bug form reproduces the icon-only state (${hiddenLabels(bug)}/8 hidden)`);
  // 对偶红：rx 验收① 的「文字可见」判据在 icon-only 形态下必然判假。
  assert(hiddenLabels(bug) > 0, "B2 dual: the labels-visible assertion flips red under the injected icon-only form (破坏即红)");
  await p1.evaluate(() => {
    for (const el of document.querySelectorAll("style")) {
      if ((el.textContent ?? "").includes("display: none !important")) el.remove();
    }
  });
  await settle(p1);
  const restored = await p1.evaluate(MEASURE_TABS);
  assert(hiddenLabels(restored) === 0 && restored.rowCounts.join(",") === "4,4", "B2 dual: after removing the injection the quarter layout reads green again");
  await p1.close();

  // ---------- B3: dock=480px，四等分 + 八卡切换回归 ----------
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
  assert(
    m2.rowCounts.length === 2 && m2.rowCounts[0] === 4 && m2.rowCounts[1] === 4,
    `B3 每行 4 个 at 480px (rows ${JSON.stringify(m2.rowCounts)})`,
  );
  assert(hiddenLabels(m2) === 0, "B3 labels visible at 480px (non-icon-only)");
  assert(m2.stripHeight <= 62, `B3 tab strip ≤2 rows (height ${m2.stripHeight}px)`);
  await p2.screenshot({ path: path.join(outDir, "tl2090-dock480.png") });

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
  assert(hiddenLabels(m3) === 0, "B4 non-wrap labels visible at 420px");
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

  process.stdout.write(`\ntl2090 bench: ${passed} passed, ${failed} failed\n`);
} finally {
  await browser.close();
  await server.close();
}
if (failed > 0) process.exit(1);
