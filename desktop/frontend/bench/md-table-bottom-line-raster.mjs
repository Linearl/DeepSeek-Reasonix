#!/usr/bin/env node
// tl2350 bench：Markdown 表格末行底线（外框底边）断言——computed-style 全主题
// 档扫描 + 光栅（像素剖面）回归网。
//
// 背景（现场定谳）：用户截图像素扫描实锤折叠边框外框段真缺失（底边横线两表
// 全缺、左竖线一表中途截断；内部横线 dip 36-44 与文字正常）——修法=外框底线
// 改走 .md-table-scroll 包装器元素边框（块绘制路径）+ 末行单元格让位。
// 红通道：本 bench 在修前即红（computed borderBottomWidth=0 ≠ 1px）；光栅段
// 为回归网（本地 headless/GPU 四种构造均未复现原始偶发缺失，见交付报告）。
//
// 断言：
//   A. 24 主题档（6 风格 × forced-light/forced-dark/auto-light/auto-dark，
//      tl2249 全档对照先例同矩阵）computed-style：
//      ① 包装器 border-bottom=1px solid 且色=浅 var(--border)/深 var(--border-2)
//      ② 末行 td border-bottom-style=none（让位规则）
//      ③ 非末行 td border-bottom-style=solid（内部线不回归）
//   B. 光栅（light+dark forced，dpr=1.25，相位 0/0.5，同路径 ×3）：
//      底缘存在线级特征且与末行底缘贴合（≤2 设备行）。
//
// 用法：node bench/md-table-bottom-line-raster.mjs

import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const styles = fs.readFileSync(path.join(frontendDir, "src", "styles.css"), "utf8");

const { chromium } = await import("playwright");

function assert(condition, message) {
  if (!condition) throw new Error(`FAIL  ${message}`);
  process.stdout.write(`  PASS  ${message}\n`);
}

const themeStyles = ["graphite", "aurora", "slate", "carbon", "nocturne", "amber"];
const modes = [
  { name: "forced light", attribute: "light", media: "light" },
  { name: "forced dark", attribute: "dark", media: "dark" },
  { name: "auto light", attribute: null, media: "light" },
  { name: "auto dark", attribute: null, media: "dark" },
];

function fixtureHtml() {
  const rowHtml = (label) => `<tr><td>${label}-甲</td><td>${label}-乙说明内容</td><td>${label}-丙</td></tr>`;
  const rows = Array.from({ length: 5 }, (_, i) => rowHtml(`行${i + 1}`)).join("");
  return `
    <div class="transcript" id="scroller" style="height:520px;position:relative;overflow:hidden">
      <div class="transcript__block transcript__window-item" style="position:absolute;top:8px;left:0;width:100%">
        <div class="transcript__row" data-row-kind="assistant">
          <div class="msg msg--assistant"><div class="msg__body" data-transcript-selectable="message">
            <div class="md">
              <div id="spacer" style="height:40px"></div>
              <div class="md-table-scroll"><table><thead><tr><th>列一</th><th>列二</th><th>列三</th></tr></thead><tbody>${rows}</tbody></table></div>
              <p>后置段落。</p>
            </div>
          </div></div>
        </div>
      </div>
    </div>`;
}

async function SCAN_FN({ b64, dpr, geo }) {
  const blob = await (await fetch("data:image/png;base64," + b64)).blob();
  const bmp = await createImageBitmap(blob);
  const canvas = new OffscreenCanvas(bmp.width, bmp.height);
  const ctx = canvas.getContext("2d");
  ctx.drawImage(bmp, 0, 0);
  const x0 = Math.max(0, Math.round((geo.leftCss + 6) * dpr));
  const x1 = Math.min(bmp.width - 1, Math.round((geo.rightCss - 6) * dpr));
  function rowData(y) {
    const data = ctx.getImageData(x0, y, x1 - x0, 1).data;
    const lums = [];
    for (let x = 0; x < data.length; x += 4) {
      lums.push(0.2126 * data[x] + 0.7152 * data[x + 1] + 0.0722 * data[x + 2]);
    }
    const sum = lums.reduce((a, b) => a + b, 0);
    const sorted = [...lums].sort((a, b) => a - b);
    const median = sorted[sorted.length >> 1];
    let cov = 0;
    for (const l of lums) if (Math.abs(l - median) > 18) cov++;
    return { mean: sum / lums.length, coverage: cov / lums.length };
  }
  const center = Math.round(geo.bottomCss * dpr);
  const rows = [];
  for (let dy = -10; dy <= 10; dy++) {
    const y = center + dy;
    if (y < 0 || y >= bmp.height) continue;
    const d = rowData(y);
    rows.push({ dy, ...d });
  }
  const base = [...rows.slice(0, 4), ...rows.slice(-4)].map((r) => r.mean);
  const baseline = base.reduce((a, b) => a + b, 0) / base.length;
  const valleys = [];
  let cur = null;
  for (const r of rows) {
    if (Math.abs(r.mean - baseline) > 6) {
      const sign = r.mean > baseline ? 1 : -1;
      if (cur && cur.sign === sign) { cur.end = r.dy; cur.cov = Math.max(cur.cov, r.coverage); }
      else { if (cur) valleys.push(cur); cur = { start: r.dy, end: r.dy, sign, cov: r.coverage }; }
    } else if (cur) { valleys.push(cur); cur = null; }
  }
  if (cur) valleys.push(cur);
  const edge = valleys
    .filter((v) => v.start <= 2 && v.end >= -2)
    .sort((a, b) => Math.abs((a.start + a.end) / 2) - Math.abs((b.start + b.end) / 2))[0];
  const inner = Math.max(
    baseline - Math.min(...rows.map((r) => r.mean)),
    Math.max(...rows.map((r) => r.mean)) - baseline,
  );
  return {
    edgeFound: Boolean(edge),
    edgeCenter: edge ? (edge.start + edge.end) / 2 : -99,
    edgeCoverage: edge ? edge.cov : 0,
    deviation: Math.max(
      baseline - Math.min(...rows.map((r) => r.mean)),
      Math.max(...rows.map((r) => r.mean)) - baseline,
    ),
    inner,
  };
}

// 浏览器三级回退：pinned chromium（版本可能随主仓 node_modules 漂移）→ msedge → chrome
async function launchBrowser() {
  try {
    return await chromium.launch({ headless: true });
  } catch {
    try {
      return await chromium.launch({ headless: true, channel: "msedge" });
    } catch {
      return await chromium.launch({ headless: true, channel: "chrome" });
    }
  }
}

let browser;
try {
  browser = await launchBrowser();

  // ---- A. 24 主题档 computed-style 扫描 ----
  {
    const page = await browser.newPage({ viewport: { width: 1000, height: 560 } });
    await page.setContent(`<!doctype html><html><head><style>${styles}</style></head><body>${fixtureHtml()}</body></html>`);
    let checked = 0;
    for (const style of themeStyles) {
      for (const mode of modes) {
        await page.emulateMedia({ colorScheme: mode.media });
        await page.evaluate(({ style, attribute }) => {
          const root = document.documentElement;
          root.setAttribute("data-theme-style", style);
          if (attribute) root.setAttribute("data-theme", attribute);
          else root.removeAttribute("data-theme");
        }, { style, attribute: mode.attribute });
        const expectDark = mode.attribute === "dark" || (mode.attribute === null && mode.media === "dark");
        const result = await page.evaluate((dark) => {
          const wrap = document.querySelector(".md-table-scroll");
          const rows = document.querySelectorAll(".md-table-scroll > table tbody tr");
          const lastTd = rows[rows.length - 1].querySelector("td");
          const midTd = rows[0].querySelector("td");
          const probeBorder = document.createElement("span");
          probeBorder.style.color = "var(--border)";
          const probeBorder2 = document.createElement("span");
          probeBorder2.style.color = "var(--border-2)";
          document.body.append(probeBorder, probeBorder2);
          const tokens = {
            border: getComputedStyle(probeBorder).color,
            border2: getComputedStyle(probeBorder2).color,
          };
          probeBorder.remove();
          probeBorder2.remove();
          const cs = getComputedStyle(wrap);
          return {
            width: cs.borderBottomWidth,
            style: cs.borderBottomStyle,
            color: cs.borderBottomColor,
            expectedColor: dark ? tokens.border2 : tokens.border,
            lastTdStyle: getComputedStyle(lastTd).borderBottomStyle,
            midTdStyle: getComputedStyle(midTd).borderBottomStyle,
          };
        }, expectDark);
        assert(result.width === "1px" && result.style === "solid",
          `${style} ${mode.name} ① wrapper border-bottom=1px solid（${result.width}/${result.style}）`);
        assert(result.color === result.expectedColor,
          `${style} ${mode.name} ① 底线色=${isDarkName(mode)} token（${result.color}）`);
        assert(result.lastTdStyle === "none",
          `${style} ${mode.name} ② 末行 td border-bottom=none`);
        assert(result.midTdStyle === "solid",
          `${style} ${mode.name} ③ 非末行 td border-bottom=solid（内部线不回归）`);
        checked += 1;
      }
    }
    assert(checked === 24, `A. 全主题档扫描 6×4=24 档全过（≥14 达标）`);
    await page.close();
  }

  // ---- B. 光栅回归网（light+dark forced，dpr=1.25，相位 0/0.5，同路径 ×3） ----
  {
    const rounds = 3;
    const phases = [0, 0.5];
    const dpr = 1.25;
    for (const theme of ["light", "dark"]) {
      for (let round = 1; round <= rounds; round++) {
        for (const phase of phases) {
          const page = await browser.newPage({ viewport: { width: 1000, height: 560 }, deviceScaleFactor: dpr });
          await page.emulateMedia({ colorScheme: theme });
          await page.setContent(`<!doctype html><html data-theme="${theme}"><head><style>${styles}</style></head><body>${fixtureHtml()}</body></html>`);
          await page.evaluate(() => {
            document.documentElement.removeAttribute("data-theme-style");
            return new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
          });
          const geo = await page.evaluate((p) => {
            document.getElementById("spacer").style.height = `${40 + p}px`;
            return new Promise((resolveGeo) => requestAnimationFrame(() => requestAnimationFrame(() => {
              const table = document.querySelector(".md-table-scroll > table");
              const rows = table.querySelectorAll("tbody tr");
              const rect = table.getBoundingClientRect();
              resolveGeo({
                bottomCss: rows[rows.length - 1].getBoundingClientRect().bottom,
                leftCss: rect.left,
                rightCss: rect.right,
              });
            })));
          }, phase);
          const shot = await page.screenshot();
          const scan = await page.evaluate(SCAN_FN, { b64: shot.toString("base64"), dpr, geo });
          assert(scan.edgeFound && scan.edgeCoverage >= 0.5,
            `B. ${theme} round${round} phase${phase} 底缘线特征在（coverage=${scan.edgeCoverage.toFixed(2)}）`);
          assert(scan.deviation >= 8,
            `B. ${theme} round${round} phase${phase} 线偏差=${Math.round(scan.deviation)} ≥8`);
          assert(Math.abs(scan.edgeCenter) <= 2,
            `B. ${theme} round${round} phase${phase} 线贴合末行底缘（中心 dy=${scan.edgeCenter.toFixed(1)}）`);
          assert(scan.inner >= 8,
            `B. ${theme} round${round} phase${phase} 内部线偏差=${Math.round(scan.inner)} ≥8（不回归）`);
          await page.close();
        }
      }
    }
  }

  console.log("\ntl2350 bench: ALL PASS");
  await browser.close();
  process.exit(0);
} catch (error) {
  console.error(String(error && error.message ? error.message : error));
  if (browser) await browser.close();
  process.exit(1);
}

function isDarkName(mode) {
  return mode.name.includes("dark") ? "--border-2" : "--border";
}
