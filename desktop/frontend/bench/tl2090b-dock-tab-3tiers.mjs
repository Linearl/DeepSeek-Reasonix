#!/usr/bin/env node
// tl2090b DOM 验收 bench — dock tab 三档可复现 + 5 反例不可复现 + 阈值实测校准。
//
// 规格：tl2090 body（用户 20261208 拍板三原则）——
//   ①均衡：排布只有「一行 8 个」或「两行 4+4」两种合法形态（禁 5+3/6+2/7+1）；
//   ②信息量：完整两字 > 单字截断 > 纯图标（纯图标仅最差档）；
//   ③空间：第一行放不下全部 8 条图文必须两行。
// tl2090 已交付较好/更好两档（4+4 主干 ≤607px）；本件补「特别宽一行 8 个
// 等分全文字」档（@container min-width: 608px，12.5% 等分，base/theme 两层）。
//
// 断言面（rx 补差验收）：
//   T0 阈值邻域实测：530/604/608/612——530 必须 [4,4]（一行 8 个截断=原则③
//      反例，实测 528-540 带即此形态故阈值上调）、608/612 必须 [8] 全文字；
//   B1 较好档 @280：rows [4,4] + 全部 label 可见 + zh 标签截断中（scroll>
//      client）——单字截断合法形态
//   B2 更好档 @300：rows [4,4] + zh 标签全部完整两字（scroll≤client）
//   B3 特别宽档 @610：rows **[8]** + zh 标签全部完整 + 全部 label 可见
//   B4 断点锐利：@607 仍 [4,4]、@608 切 [8]
//   B5 5 反例不可复现（跨 8 宽度扫描 280/300/420/530/607/608/610/800）：
//      反例1 一行 8 个纯图标 / 反例2 一行 7 个纯图标 / 反例3 两行 5+3 纯图标 /
//      反例4 两行 6+2 纯图标 / 反例5 两行 5+3 带文字——全部被
//      「rows ∈ {[8],[4,4]} 且 rows=8 时 label 全可见全完整」排他断言覆盖
//   B6 非 wrap 回归（5 tab 单行）
//   tl2085 bench 26/26 处置：其断言对象（fit-content 自适应+icon-only）已随
//   tl2090 形态回滚不存在——tl2090 bench 24/24 + 本件覆盖三档几何+均衡排他，
//   对照说明见 docs/reasonix/handoff/包144-交付-tl2090b-20261208.md。
// 纯图标最差档说明：quarter cell（固定 25%/12.5% 等分）下 label 文字位不随
// dock 宽度收窄，恒有单字空间——纯图标档结构性不可复现（恒优于最差档，合规
// 原则②「仅最差档」限定），本 bench 不构造该档。
// zh 形态：page locale zh-CN → detectLocale fallback → zh 字典（标签 概览/
// 文件/改动/远程/待办/产物/参考/任务，两字=24px@font-scale 1）。
// 用法：node bench/tl2090b-dock-tab-3tiers.mjs [--port 4691] [--shot <目录>]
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
const port = Number(argOf("--port", process.env.REASONIX_TL2090B_PORT ?? 4691));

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
        truncated: label ? label.scrollWidth > label.clientWidth + 1 : null,
      };
    }),
  };
};

// 均衡+信息量排他判据（5 反例的排他形式）：
//   行形态 ∈ {[8], [4,4]}（反例3/4/5 的 5+3、反例2 的 7+1、一切 3 行态全排除）
//   rows=[8] 时 label 全可见全完整（反例1 的一行 8 个纯图标排除）
function assertBalancedAndInformative(m, tag) {
  const isLegal = m.rowCounts.length === 1 && m.rowCounts[0] === 8
    || (m.rowCounts.length === 2 && m.rowCounts[0] === 4 && m.rowCounts[1] === 4);
  assert(isLegal, `${tag} 均衡形态合法 rows=${JSON.stringify(m.rowCounts)}（∈{[8],[4,4]}，5 反例排他）`);
  if (m.rowCounts.length === 1 && m.rowCounts[0] === 8) {
    const hidden = m.tabs.filter((t) => t.labelDisplay === "none").length;
    const trunc = m.tabs.filter((t) => t.truncated).length;
    assert(hidden === 0 && trunc === 0, `${tag} 一行 8 个全文字、零纯图标（hidden ${hidden}/truncated ${trunc}——反例1 排除）`);
  }
}

async function settle(page, frames = 12) {
  await page.evaluate((count) => new Promise((resolve) => {
    const tick = () => (--count <= 0 ? resolve() : requestAnimationFrame(tick));
    requestAnimationFrame(tick);
  }), frames);
}

async function setDockWidth(page, width) {
  // stylesheet !important 压过 .layout 的 inline --workspace-width（React 所写），
  // 与 tl2068 bench 的 addStyleTag 注入-测量-撤除同模式；本 bench 生命周期内
  // 保留注入（注入值即被测宽度），页关闭即消失。
  await page.addStyleTag({ content: `.layout { --workspace-width: ${width}px !important; }` });
  await page.waitForTimeout(350);
  await settle(page);
}

const server = await createServer({
  root: frontendDir,
  logLevel: "silent",
  server: { host: "127.0.0.1", port, strictPort: true },
});
await server.listen();

const browser = await chromium.launch({ headless: true });

try {
  const page = await browser.newPage({ locale: "zh-CN", viewport: { width: 1280, height: 800 } });
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  await seedDockWidth(page, 280);
  await page.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&bench-tabs=1`, { waitUntil: "domcontentloaded" });
  await page.locator(".workbench-dock").waitFor();
  await page.waitForTimeout(900);
  await settle(page);

  const zhOk = await page.evaluate(() => document.querySelector(".workbench-dock__tab-label")?.textContent?.trim());
  assert(zhOk === "概览", `bench boots in zh locale (first label = "${zhOk}")`);

  // ---------- T0: 阈值邻域实测（604/608/612 + 反例带 530） ----------
  const calibration = {};
  const calWidths = [530, 604, 608, 612];
  for (const w of calWidths) {
    await setDockWidth(page, w);
    const m = await page.evaluate(MEASURE_TABS);
    const allFull = m.tabs.length === 8 && m.tabs.every((t) => !t.truncated);
    calibration[String(w)] = { rows: m.rowCounts, allFull };
    process.stdout.write(`  INFO  T0 dock=${w}: rows=${JSON.stringify(m.rowCounts)} allFull=${allFull} tabs=${m.tabs.length}\n`);
  }
  process.stdout.write(`  INFO  T0 keys=${Object.keys(calibration).join(",")}\n`);
  assert(Object.keys(calibration).length === calWidths.length, `T0 all widths measured (keys ${Object.keys(calibration).join(",")})`);
  // 反例形态排除（原则③）：一行 8 个出现时必须全文字；放不下的带宽必须两行。
  assert(!(calibration["530"].rows.length === 1 && calibration["530"].rows[0] === 8), `T0 @530 must stay two rows 4+4 (got ${JSON.stringify(calibration["530"].rows)} — 一行 8 个截断=原则③反例)`);
  assert(calibration["608"].rows.length === 1 && calibration["608"].rows[0] === 8 && calibration["608"].allFull, `T0 @608 one row of 8 with full zh labels (rows=${JSON.stringify(calibration["608"].rows)}, allFull=${calibration["608"].allFull})`);
  assert(calibration["612"].rows.length === 1 && calibration["612"].rows[0] === 8 && calibration["612"].allFull, `T0 @612 stays one row of 8 full labels`);

  // ---------- B1: 较好档 @280（4+4 单字截断） ----------
  await setDockWidth(page, 280);
  const m280 = await page.evaluate(MEASURE_TABS);
  assert(m280.dockWidth >= 270 && m280.dockWidth <= 292, `B1 dock ≈280 (got ${m280.dockWidth})`);
  assert(m280.rowCounts.length === 2 && m280.rowCounts[0] === 4 && m280.rowCounts[1] === 4, `B1 较好档 rows [4,4] (got ${JSON.stringify(m280.rowCounts)})`);
  assert(m280.tabs.every((t) => t.labelDisplay !== "none"), "B1 全部 label 可见（非纯图标）");
  assert(m280.tabs.some((t) => t.truncated), "B1 单字截断形态（scroll>client 存在——信息量≥较好档）");
  assert(m280.stripHeight <= 62, `B1 strip ≤2 rows (${m280.stripHeight}px)`);
  assert(m280.tabs.every((t) => typeof t.title === "string" && t.title.length > 0), "B1 keep: tooltip 8/8");
  await page.screenshot({ path: path.join(outDir, "tl2090b-tier1-280.png") });

  // ---------- B2: 更好档 @300（4+4 完整两字） ----------
  await setDockWidth(page, 300);
  const m300 = await page.evaluate(MEASURE_TABS);
  assert(m300.rowCounts.length === 2 && m300.rowCounts[0] === 4 && m300.rowCounts[1] === 4, `B2 更好档 rows [4,4] (got ${JSON.stringify(m300.rowCounts)})`);
  assert(m300.tabs.every((t) => !t.truncated), `B2 zh 标签全部完整两字 (truncated ${m300.tabs.filter((t) => t.truncated).length}/8)`);
  assert(m300.stripHeight <= 62, `B2 strip ≤2 rows (${m300.stripHeight}px)`);
  await page.screenshot({ path: path.join(outDir, "tl2090b-tier2-300.png") });

  // ---------- B4: 断点锐利（607 vs 608） ----------
  await setDockWidth(page, 607);
  const m607 = await page.evaluate(MEASURE_TABS);
  assert(m607.rowCounts.length === 2 && m607.rowCounts[0] === 4 && m607.rowCounts[1] === 4, `B4 @607 still two rows 4+4 (got ${JSON.stringify(m607.rowCounts)})`);
  await setDockWidth(page, 608);
  const m608 = await page.evaluate(MEASURE_TABS);
  assert(m608.rowCounts.length === 1 && m608.rowCounts[0] === 8, `B4 @608 switches to one row of 8 (got ${JSON.stringify(m608.rowCounts)})`);

  // ---------- B3: 特别宽档 @610（一行 8 个全文字） ----------
  await setDockWidth(page, 610);
  const m610 = await page.evaluate(MEASURE_TABS);
  assert(m610.rowCounts.length === 1 && m610.rowCounts[0] === 8, `B3 特别宽档 rows [8] (got ${JSON.stringify(m610.rowCounts)})`);
  assert(m610.tabs.every((t) => !t.truncated && t.labelDisplay !== "none"), "B3 zh 标签全部完整可见（反例1 排除实测）");
  assert(m610.tabs.every((t) => typeof t.title === "string" && t.title.length > 0), "B3 keep: tooltip 8/8 at wide tier");
  await page.screenshot({ path: path.join(outDir, "tl2090b-tier3-610.png") });

  // ---------- B5: 5 反例不可复现（跨宽度均衡+信息量排他扫描） ----------
  const scanWidths = [280, 300, 420, 530, 607, 608, 610, 800];
  for (const w of scanWidths) {
    await setDockWidth(page, w);
    const m = await page.evaluate(MEASURE_TABS);
    assertBalancedAndInformative(m, `B5 dock=${w}`);
  }
  assert(pageErrors.length === 0, `zh run emits no page errors (${pageErrors.length})`);
  await page.close();

  // ---------- B6: 非 wrap 回归（无 bench-tabs） ----------
  const p3 = await browser.newPage({ locale: "zh-CN", viewport: { width: 1280, height: 800 } });
  const p3Errors = [];
  p3.on("pageerror", (error) => p3Errors.push(error.message));
  await seedDockWidth(p3, 420);
  await p3.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1`, { waitUntil: "domcontentloaded" });
  await p3.locator(".workbench-dock").waitFor();
  await p3.waitForTimeout(900);
  await settle(p3);
  const m3 = await p3.evaluate(MEASURE_TABS);
  assert(!(m3.stripClass ?? "").includes("workbench-dock__tabs--wrap"), "B6 non-wrap form unchanged (no --wrap class)");
  assert(m3.tabs.length === 5, `B6 5 tabs in non-wrap form (got ${m3.tabs.length})`);
  assert(m3.rowCounts.length === 1 && m3.rowCounts[0] === 5, `B6 non-wrap single row of 5 (got ${JSON.stringify(m3.rowCounts)})`);
  assert(p3Errors.length === 0, `non-wrap run emits no page errors (${p3Errors.length})`);
  await p3.close();

  process.stdout.write(`\ntl2090b bench: ${passed} passed, ${failed} failed\n`);
} finally {
  await browser.close();
  await server.close();
}
if (failed > 0) process.exit(1);
