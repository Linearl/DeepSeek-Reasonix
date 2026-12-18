#!/usr/bin/env node
// Run: PLAYWRIGHT_BROWSERS_PATH=.pw-browsers node bench/context-metrics-layout.mjs
//
// tl2344 验收证据②：概览「会话指标」pair 自适应布局真浏览器实测（任务书：
// 「仅检查 CSS 字符串不足以验收」）。Chromium + 全量 styles.css 注入 + 复刻
// ContextPanel 渲染结构的 harness，逐容器宽度测行数/溢出/数值完整性。
//
// 矩阵覆盖：容器 222/286/319/320/420 CSS px × 简中/繁中/英文 × 默认与大字号；
// 截图基准五值 2+2+1；大额费用、超长时长、超长请求数逐对独立退让（4 行）；
// 双对齐退 5 行；≈¥0.0148 / ≈¥1,234,567,890.12 / 未知费用 / 十亿累计等
// 数值边界逐字完整显示（strong 无内部裁切、行间无叠字、rows 无横向溢出）。
// 容器查询按 content-box 评估，harness 将 body padding 清零后直接设宽。

import path from "node:path";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
// 仓内 .pw-browsers 缺席时回退系统默认缓存（%LOCALAPPDATA%\ms-playwright）——
// 只设过 env 找不到可执行文件会让 launch 直接爆。
import { existsSync } from "node:fs";
if (existsSync(path.join(root, ".pw-browsers"))) {
  process.env.PLAYWRIGHT_BROWSERS_PATH = path.join(root, ".pw-browsers");
}
const { chromium } = await import("playwright");

const stylesCss = readFileSync(path.join(root, "src/styles.css"), "utf8");

// 三语 label/value 文案（照 src/locales/*.ts 逐字，tl2344 harness 不经 React）。
const I18N = {
  zh: { hit: "平均命中", cost: "会话费用", time: "运行时间", requests: "请求数", tokens: "累计 tokens", peak: "高峰", mixed: "峰谷混合", unavailable: "费用不可估算" },
  "zh-TW": { hit: "平均命中", cost: "本次費用", time: "執行時間", requests: "請求數", tokens: "累計 tokens", peak: "高峰", mixed: "混合費率", unavailable: "費用不可估算" },
  en: { hit: "avg hit", cost: "Session cost", time: "Runtime", requests: "Requests", tokens: "Total tokens", peak: "peak", mixed: "mixed rates", unavailable: "Cost not estimable" },
};

// 读数组项：[labelKey, value]；badge 可选挂 head。与 ContextPanel.tsx 848-881
// 渲染结构同构（pair 内两项 + 通栏 tokens + 可选行）。
function statHtml(label, value, { wide = false, badge = null, badgeTone = "peak", interactive = false } = {}) {
  const badgeHtml = badge ? `<span class="context-panel__rate-band context-panel__rate-band--${badgeTone}" title="t">${badge}</span>` : "";
  return `<div class="context-panel__mini-stat${wide ? " context-panel__mini-stat--wide" : ""}${interactive ? " context-panel__mini-stat--interactive" : ""}" aria-label="${label}: ${value}">
    <div class="context-panel__mini-stat-head"><span class="context-panel__mini-stat-label">${label}</span>${badgeHtml}</div>
    <strong title="t">${value}</strong>
  </div>`;
}

function harnessHtml(t, stats) {
  return `<div class="context-panel"><div class="context-panel__body" style="padding:0">
  <section class="context-panel__section context-panel__session-section">
    <div class="context-panel__session-metrics"><div class="context-panel__summary-rows">
      <div class="context-panel__summary-pair">${stats[0]}${stats[1]}</div>
      <div class="context-panel__summary-pair">${stats[2]}${stats[3]}</div>
      ${stats.slice(4).join("")}
    </div></div>
  </section>
</div></div>`;
}

function fiveStats(t, { cost = "≈¥99.87", time = "1天12小时", requests = "4256", badge = null } = {}) {
  return [
    statHtml(t.hit, "96.9%"),
    statHtml(t.cost, cost, { badge, interactive: true }),
    statHtml(t.time, time),
    statHtml(t.requests, requests),
    statHtml(t.tokens, "≈917,000,176", { wide: true }),
  ];
}

let passed = 0;
let failed = 0;
function ok(value, label) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 900, height: 1400 } });
await page.setContent(`<style>${stylesCss}</style><div id="mount"></div>`, { waitUntil: "load" });

// 装载 harness 并测量：返回行数/各项 offsetTop/完整性与溢出读数。
async function measure(containerWidth, statsHtml, { textSize = "default" } = {}) {
  await page.evaluate(({ containerWidth, statsHtml, textSize }) => {
    if (textSize === "default") document.documentElement.removeAttribute("data-text-size");
    else document.documentElement.setAttribute("data-text-size", textSize);
    document.getElementById("mount").innerHTML = statsHtml;
    const body = document.querySelector(".context-panel__body");
    body.style.width = `${containerWidth}px`;
  }, { containerWidth, statsHtml, textSize });
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
  return page.evaluate(() => {
    const rows = document.querySelector(".context-panel__summary-rows");
    const stats = [...rows.querySelectorAll(":scope .context-panel__mini-stat")];
    const rects = stats.map((s) => s.getBoundingClientRect());
    let overlap = false;
    for (let i = 0; i < rects.length; i++) {
      for (let j = i + 1; j < rects.length; j++) {
        const a = rects[i], b = rects[j];
        if (Math.abs(a.top - b.top) < 2 && Math.min(a.right, b.right) - Math.max(a.left, b.left) > 0.5) overlap = true;
      }
    }
    return {
      rowCount: new Set(stats.map((s) => s.offsetTop)).size,
      rowsWidth: Math.round(rows.clientWidth),
      cardHeight: Math.round(rows.getBoundingClientRect().height),
      strongClipped: stats.some((s) => { const st = s.querySelector("strong"); return st.scrollWidth > st.clientWidth; }),
      rowsOverflow: rows.scrollWidth > rows.clientWidth + 0.5,
      overlap,
      values: stats.map((s) => s.querySelector("strong")?.textContent),
    };
  });
}

function assertLayout(m, expectedRows, label) {
  ok(m.rowCount === expectedRows && !m.strongClipped && !m.rowsOverflow && !m.overlap,
    `${label} → ${m.rowCount} 行（期望 ${expectedRows}）、卡内宽 ${m.rowsWidth}px、卡高 ${m.cardHeight}px、${m.strongClipped ? "数值被裁!" : "数值完整"}、${m.rowsOverflow ? "横向溢出!" : "无溢出"}、${m.overlap ? "叠字!" : "无叠字"}`);
}

console.log("\ncontext metrics pair layout (tl2344 真浏览器实测)");

// ── 截图基准：常规五值，简中/繁中/英文 × 五容器宽，全部 2+2+1 三行 ────────
for (const [locale, t] of Object.entries(I18N)) {
  for (const w of [222, 286, 319, 320, 420]) {
    const m = await measure(w, harnessHtml(t, fiveStats(t)));
    assertLayout(m, 3, `${locale} 常规五值 @${w}`);
  }
}

// ── 大字号（accessibility step）：常规五值不塌行、数值完整 ─────────────────
{
  const zh = I18N.zh, en = I18N.en;
  for (const w of [222, 420]) {
    const m = await measure(w, harnessHtml(zh, fiveStats(zh)), { textSize: "large" });
    assertLayout(m, 3, `zh 大字号 常规五值 @${w}`);
    const men = await measure(w, harnessHtml(en, fiveStats(en)), { textSize: "large" });
    assertLayout(men, 3, `en 大字号 常规五值 @${w}`);
  }
}

// ── 独立退让①：大额费用 + 费率徽标——pair1 拆行（4 行），pair2 仍并排 ──────
{
  const zh = I18N.zh;
  const big = fiveStats(zh, { cost: "≈¥1,234,567,890.12", badge: zh.peak });
  const m222 = await measure(222, harnessHtml(zh, big));
  assertLayout(m222, 4, `zh 大额费用 @222（命中/费用各占一行，时间+请求数仍并排）`);
  ok(m222.values[1] === "≈¥1,234,567,890.12", `大额费用逐字完整（got ${m222.values[1]}）`);
  for (const w of [286, 319, 320, 420]) {
    const m = await measure(w, harnessHtml(zh, big));
    assertLayout(m, 3, `zh 大额费用 @${w}`);
  }
}

// ── 独立退让②：普通费用 + 超长时长/长请求数——pair2 拆行，pair1 仍并排 ────
{
  const zh = I18N.zh;
  const longPair = fiveStats(zh, { time: "196分5秒", requests: "123456789012" });
  const m222 = await measure(222, harnessHtml(zh, longPair));
  assertLayout(m222, 4, `zh 超长时长+长请求数 @222（pair2 拆行）`);
  ok(m222.values[2] === "196分5秒" && m222.values[3] === "123456789012", `长读数逐字完整（got ${m222.values[2]} / ${m222.values[3]}）`);
  const m420 = await measure(420, harnessHtml(zh, longPair));
  assertLayout(m420, 3, `zh 超长时长+长请求数 @420`);
}

// ── 双对齐退让：大额费用 + 超长时长/长请求数 @222 → 5 行 ───────────────────
{
  const zh = I18N.zh;
  const worst = fiveStats(zh, { cost: "≈¥1,234,567,890.12", time: "196分5秒", requests: "123456789012", badge: zh.mixed });
  const m222 = await measure(222, harnessHtml(zh, worst));
  assertLayout(m222, 5, `zh 双对齐退让 @222（两对各自拆行，退到五行）`);
  const m420 = await measure(420, harnessHtml(zh, worst));
  assertLayout(m420, 3, `zh 双对齐退让 @420（宽栏仍三行）`);
}

// ── 数值边界：小数尾随/未知费用/十亿累计，全部逐字完整、无裁切无溢出 ───────
{
  const zh = I18N.zh;
  const edge = [
    statHtml(zh.hit, "—"),
    statHtml(zh.cost, "≈¥0.0148", { interactive: true }),
    statHtml(zh.time, "费用不可估算"),
    statHtml(zh.requests, "-"),
    statHtml(zh.tokens, "≈917,000,176", { wide: true }),
  ];
  for (const w of [222, 319, 420]) {
    const m = await measure(w, harnessHtml(zh, edge));
    assertLayout(m, 3, `zh 数值边界（≈¥0.0148/未知费用/—） @${w}`);
    ok(m.values[1] === "≈¥0.0148" && m.values[2] === "费用不可估算" && m.values[4] === "≈917,000,176",
      `边界读数逐字完整 @${w}（got ${JSON.stringify(m.values)}）`);
  }
  const bigTen = fiveStats(zh, { cost: "≈¥1,234,567,890.12" });
  const m190 = await measure(190, harnessHtml(zh, bigTen));
  ok(!m190.strongClipped && !m190.rowsOverflow && m190.values[1] === "≈¥1,234,567,890.12",
    `极窄 @190：十亿级费用退内部断行仍逐字完整（got ${m190.values[1]}，${m190.rowCount} 行）`);
}

await browser.close();
console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
process.exit(failed === 0 ? 0 : 1);
