// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2350-md-table-bottom-line-contract.test.ts
//
// tl2350：浅色主题 Markdown 表格末行底线偶发缺失（复发族·tl2135 深色面同形态
// 但根因面不同）。现场定谳（用户截图 clipboard-20261219 像素扫描）：折叠边框
// 外框段真缺失——底边横线两表全缺、左竖线一表中途截断，而内部横线（dip 36-44
// 灰阶）与文字全部正常绘制；CSS 规则无条件存在（非选择器缺口）；滚动/重绘后
// 恢复=外框段随整盒重绘即恢复。根因面=折叠边框（border-collapse）外框段的
// 绘制/失效路径偶发丢失（WebView2 GPU 栅格 × 用户界面缩放 0.05 步进×分数
// DPR 的非整数有效缩放为常态化触发环境）；本地 headless 四种构造（静态相位
// 384 + 分数缩放相位 200 + 重排增长 + 有头 GPU 真实缩放组合 30）均未复现，
// 按截图证据链修向。
// 修法=外框底线改走包装器元素边框（块绘制路径，与文本同层、随盒子失效重绘，
// 不再依赖折叠段绘制器）+ 末行单元格 border-bottom:none 让位（避免双线，
// CSS 2.2 冲突规则 none 最弱，视觉零变化）。dark 上下文并入 tl2135 强边框组
// （--border-2），保 tl2135 深色末行底线感知补偿不回退。
// 钉四通道（任一回退即红）：
//   ① .md-table-scroll 外框底线规则在位（删规则=红）；
//   ② 末行让位规则在位（td/th border-bottom:none，回退=双线叠加=红）；
//   ③ tl2135 两分支（forced dark + auto dark 媒体）覆盖 .md-table-scroll
//      （删选择器=dark 底线回弱 --border=感知回退=红）；
//   ④ 负钉：浅色路径用 var(--border)、规则不含裸色值、tl2135 原三面
//      （.md th/.md td/.md-table-virtual）不被移除。
// 光栅层证据（像素级）由 bench/md-table-bottom-line-raster.mjs 承载（同红
// 通道：修前 computed border-bottom=0 红）。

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

// ---- ① 外框底线规则在位 ----

const tlMarker = "tl2350";
ok(stylesSource.includes(tlMarker), "① styles.css 存在 tl2350 标记注释（删块=红）");

const markerIndex = stylesSource.indexOf(tlMarker);
// 行首锚："\n.md-table-scroll {" 避开 tl2135 组内复合选择器（:root… .md-table-scroll）
const frameNeedle = "\n.md-table-scroll {";
const frameIdx = markerIndex >= 0 ? stylesSource.indexOf(frameNeedle, markerIndex) : -1;
ok(frameIdx > 0, "① tl2350 规则块命中 .md-table-scroll（删规则=红）");
const frameBlock = frameIdx > 0 ? blockAfter(stylesSource, frameNeedle, frameIdx) : "";
ok(
  frameBlock.includes("border-bottom") && frameBlock.includes("1px solid var(--border)"),
  "① 外框底线声明 border-bottom: 1px solid var(--border)（回退 token=红）",
);

// ---- ② 末行让位规则在位（防双线叠加） ----

const yieldNeedle = "tbody tr:last-child";
const yieldIdx = markerIndex >= 0 ? stylesSource.indexOf(yieldNeedle, markerIndex) : -1;
ok(yieldIdx > 0, "② 末行让位规则命中 tbody tr:last-child（删规则=红）");
const yieldBlock = yieldIdx > 0 ? blockAfter(stylesSource, yieldNeedle, yieldIdx) : "";
ok(
  yieldBlock.includes("border-bottom: none"),
  "② 末行 td/th border-bottom:none（回退=折叠段与包装器线叠加双线=红）",
);
const yieldSelectorText = yieldIdx > 0 ? stylesSource.slice(yieldIdx, yieldIdx + 160) : "";
ok(
  yieldSelectorText.includes(".md-table-scroll > table"),
  "② 让位规则作用域限 .md-table-scroll > table（不外溢虚拟表/面板表格）",
);

// ---- ③ tl2135 两分支覆盖 .md-table-scroll ----

const tl2135Index = stylesSource.indexOf("tl2135");
const forcedNeedle = ':root[data-theme="dark"] .md th';
const forcedIdx = tl2135Index >= 0 ? stylesSource.indexOf(forcedNeedle, tl2135Index) : -1;
const forcedText = forcedIdx >= 0 ? stylesSource.slice(forcedIdx, forcedIdx + 200) : "";
ok(
  forcedText.includes(".md-table-scroll"),
  "③ forced-dark 分支选择器含 .md-table-scroll（删=dark 底线回弱=红）",
);
const mediaIdx = tl2135Index >= 0
  ? stylesSource.indexOf("@media (prefers-color-scheme: dark)", tl2135Index)
  : -1;
const mediaText = mediaIdx >= 0 ? stylesSource.slice(mediaIdx, mediaIdx + 400) : "";
ok(
  mediaText.includes(".md-table-scroll") && mediaText.includes("var(--border-2)"),
  "③ auto-dark 媒体分支含 .md-table-scroll 且声明 var(--border-2)（theme.ts:108 auto 移除 data-theme 形态）",
);

// ---- ④ 负钉：浅色零变化 + tl2135 原三面保全 ----

ok(
  frameBlock.includes("var(--border)") && !frameBlock.includes("--border-2"),
  "④ 负钉：tl2350 基础规则用 var(--border)（浅色路径零变化）",
);
ok(
  !/border-bottom:\s*1px solid #/i.test(frameBlock + yieldBlock),
  "④ 负钉：tl2350 两规则块零新增裸色值",
);
const forcedBlock = forcedIdx >= 0 ? blockAfter(stylesSource, forcedNeedle, forcedIdx) : "";
ok(
  forcedText.includes(".md td") && forcedText.includes(".md-table-virtual"),
  "④ 负钉：tl2135 原 .md th/.md td/.md-table-virtual 三面仍在（深色面成果不回退）",
);
const baseTdBlock = blockAfter(stylesSource, ".md th,\n.md td");
ok(
  baseTdBlock.includes("border: 1px solid var(--border)"),
  "④ 负钉：基础 .md th/.md td 仍为 var(--border)（tl2135 浅色零变化口径保全）",
);

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
