// Run: tsx src/__tests__/theme-md-table-border-contrast.test.ts
//
// tl2135：深色主题 Markdown 表格边框感知补偿钉（破即红）。
// 现场定谳：深色各风格档 --border 为 7-10% 白 alpha，格线与背景亮度差 ~24
// 灰阶（8-bit sRGB），处于感知阈值边缘——末行底线因无相邻内容对照被读成
// 「缺失」（浅色 12% 深 alpha 差 31 灰阶清晰可见；像素扫描证实深色底线实际
// 已渲染、非结构性缺失）。修法=dark 上下文（forced + auto 媒体分支）表格边
// 框升用主题强边框 token --border-2（各档 14-20% 白）；浅色两态不命中规则，
// 渲染零变化。
// 钉四通道（任一回退即红）：
//   ① tl2135 规则块在位（forced-dark + auto-dark 媒体分支，删块=红）；
//   ② 两分支声明 border-color 均为 var(--border-2)（回退 var(--border)=红）；
//   ③ 感知下限：每风格档 dark --border-2 混入各自 bg 后最小通道灰阶差 ≥ 30
//      （浅色基准=31；回退变量值到旧 --border 档 0.07-0.10 → 差 15-24=红）；
//   ④ 增益/不削弱双语义：基线不达标（差<30）面须严格增益；基线已达标面
//      （根默认 #343945 固体色、amber 继承）不得实质削弱（≥ 基线-8 灰阶）。
// 负钉：基础 .md th/.md td 仍用 var(--border)（浅色路径零变化）；规则选择器
// 不含 light 命中面。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const stylesSource = readFileSync(resolve(testDir, "../styles.css"), "utf8");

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

// ---- CSS 块提取（同 theme-light-contrast-wcag.test.ts 的 blockAfter 形态） ----

function blockAfter(source: string, needle: string, after = 0): string {
  const selectorIndex = source.indexOf(needle, after);
  if (selectorIndex < 0) return "";
  const open = source.indexOf("{", selectorIndex);
  if (open < 0) return "";
  let depth = 0;
  for (let index = open; index < source.length; index += 1) {
    const char = source[index];
    if (char === "{") depth += 1;
    else if (char === "}") {
      depth -= 1;
      if (depth === 0) return source.slice(open + 1, index);
    }
  }
  return "";
}

function declarations(block: string): Map<string, string> {
  const map = new Map<string, string>();
  for (const m of block.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/gi)) {
    map.set(m[1], m[2].trim());
  }
  return map;
}

/** rgba()/#hex 与 color-mix(in srgb, <color> N%, transparent) 解析为 rgb 三元组。 */
function parseColor(value: string, fgFallback: [number, number, number]): [number, number, number] | null {
  const hex = value.match(/^#([0-9a-f]{6})$/i);
  if (hex) {
    const h = hex[1];
    return [parseInt(h.slice(0, 2), 16), parseInt(h.slice(2, 4), 16), parseInt(h.slice(4, 6), 16)];
  }
  const rgba = value.match(/^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)/i);
  if (rgba) return [Number(rgba[1]), Number(rgba[2]), Number(rgba[3])];
  const mix = value.match(/^color-mix\(in srgb,\s*var\(--fg\)\s+([\d.]+)%,\s*transparent\)/i);
  if (mix) {
    const p = Number(mix[1]) / 100;
    return fgFallback.map((c) => c * p) as [number, number, number];
  }
  return null;
}

/** alpha 前景混入不透明底色。 */
function blendOver(fg: [number, number, number], alpha: number, backdrop: [number, number, number]): [number, number, number] {
  return fg.map((c, i) => c * alpha + backdrop[i] * (1 - alpha)) as [number, number, number];
}

// ---- ① tl2135 规则块在位 ----

const tlMarker = "tl2135";
const markerIndex = stylesSource.indexOf(tlMarker);
ok(markerIndex >= 0, "① styles.css 存在 tl2135 标记注释（删块=红）");

const forcedNeedle = ':root[data-theme="dark"] .md th';
const forcedStart = markerIndex >= 0 ? stylesSource.indexOf(forcedNeedle, markerIndex) : -1;
const forcedOpen = forcedStart >= 0 ? stylesSource.indexOf("{", forcedStart) : -1;
const forcedClose = forcedOpen >= 0 ? stylesSource.indexOf("}", forcedOpen) : -1;
const forcedRuleText = forcedStart >= 0 && forcedClose >= 0 ? stylesSource.slice(forcedStart, forcedClose + 1) : "";
const forcedBlock = forcedOpen >= 0 ? stylesSource.slice(forcedOpen + 1, forcedClose) : "";
ok(
  forcedBlock.includes("border-color") && forcedBlock.includes("var(--border-2)"),
  "① forced-dark 分支声明 border-color: var(--border-2)（回退 var(--border)=红）",
);
ok(
  forcedRuleText.includes(".md td") && forcedRuleText.includes(".md-table-virtual"),
  "① forced-dark 分支覆盖 .md th/.md td/.md-table-virtual 三个边框面",
);

const mediaIndex = markerIndex >= 0 ? stylesSource.indexOf("@media (prefers-color-scheme: dark)", markerIndex) : -1;
const mediaInner = mediaIndex >= 0 ? blockAfter(stylesSource, "@media (prefers-color-scheme: dark)", mediaIndex) : "";
ok(
  mediaInner.includes(":root[data-theme-style]:not([data-theme]) .md th") &&
    mediaInner.includes("var(--border-2)"),
  "① auto-dark 媒体分支在位且声明 var(--border-2)（theme.ts:108 auto 移除 data-theme，删分支=红）",
);

// ---- 负钉：浅色路径零变化 ----

const baseTdBlock = blockAfter(stylesSource, ".md th,\n.md td");
ok(
  baseTdBlock.includes("border: 1px solid var(--border)"),
  "负钉：基础 .md th/.md td 仍为 var(--border)（浅色两态与非 dark 回退零变化）",
);
ok(
  !forcedBlock.includes('data-theme="light"') && !mediaInner.includes('[data-theme="light"]'),
  "负钉：tl2135 规则不含 light 命中面",
);

// ---- ③④ 感知下限与严格增益（值驱动，回退变量值即红） ----

// 各风格档 dark 基块 = :root[data-theme-style="X"]（dark 为默认值态；amber
// 无 dark 覆盖继承根默认）。混底统一取各档 dark --bg。
const styleBlocks: Array<{ style: string; needle: string }> = [
  { style: "graphite", needle: ':root[data-theme-style="graphite"]' },
  { style: "aurora", needle: ':root[data-theme-style="aurora"]' },
  { style: "slate", needle: ':root[data-theme-style="slate"]' },
  { style: "carbon", needle: ':root[data-theme-style="carbon"]' },
  { style: "nocturne", needle: ':root[data-theme-style="nocturne"]' },
  { style: "amber(root)", needle: "__no_block__" },
];

const rootDark = declarations(blockAfter(stylesSource, "\n:root {"));
const rootFg = parseColor(rootDark.get("--fg") ?? "", [244, 245, 247]) ?? [244, 245, 247];
const rootBg = parseColor(rootDark.get("--bg") ?? "", [9, 10, 12]) ?? [9, 10, 12];

const GRAY_FLOOR = 30; // 浅色基准=31（212 vs 243），深色下限钉 30

for (const { style, needle } of styleBlocks) {
  const block = needle === "__no_block__" ? null : declarations(blockAfter(stylesSource, needle));
  const fg = (block && parseColor(block.get("--fg") ?? "", rootFg)) || rootFg;
  const bg = (block && parseColor(block.get("--bg") ?? "", rootBg)) || rootBg;
  const borderRaw = (block && block.get("--border")) || rootDark.get("--border") || "";
  const border2Raw = (block && block.get("--border-2")) || rootDark.get("--border-2") || "";

  const border = parseColor(borderRaw, fg);
  const border2 = parseColor(border2Raw, fg);
  if (!border || !border2) {
    ok(false, `${style}: --border/--border-2 解析失败（${borderRaw} / ${border2Raw}）`);
    continue;
  }

  // 纯色边框按 alpha=1 处理；rgba 形态取其 alpha 混入 bg。
  const alphaOf = (raw: string) => {
    const m = raw.match(/rgba\(\s*[\d.\s,]+,\s*([\d.]+)\s*\)/i);
    return m ? Number(m[1]) : 1;
  };
  const borderBlended = blendOver(border, alphaOf(borderRaw), bg);
  const border2Blended = blendOver(border2, alphaOf(border2Raw), bg);

  const minDelta = (c: [number, number, number]) => Math.min(...c.map((v, i) => Math.abs(v - bg[i])));

  const dBorder = minDelta(borderBlended);
  const dBorder2 = minDelta(border2Blended);
  ok(
    dBorder2 >= GRAY_FLOOR,
    `③ ${style}: --border-2 混入 dark bg 最小通道灰阶差 = ${dBorder2.toFixed(1)} ≥ ${GRAY_FLOOR}（浅色基准 31；回退旧值即红）`,
  );
  if (dBorder < GRAY_FLOOR) {
    ok(
      dBorder2 > dBorder,
      `④ ${style}: 基线不达标（差 ${dBorder.toFixed(1)} < ${GRAY_FLOOR}）→ 补偿须严格增益（--border-2 差 ${dBorder2.toFixed(1)}）`,
    );
  } else {
    ok(
      dBorder2 >= dBorder - 8,
      `④ ${style}: 基线已达标（差 ${dBorder.toFixed(1)} ≥ ${GRAY_FLOOR}）→ 补偿不得实质削弱（现 ${dBorder2.toFixed(1)} ≥ 基线-8）`,
    );
  }
}

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
