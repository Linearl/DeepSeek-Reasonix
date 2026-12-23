import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// tl2090b: dock tab 「特别宽一行 8 个全文字」档补差（tl2090 body 规格三档表
// ·特别宽，原则②③）+ 5 反例形态静态钉。
//
// tl2090 已交付较好/更好两档（quarter cell 4+4 主干 ≤607px，其守护件
// tl2090-dock-tab-quarters-restore.test.ts 继续生效：双层 quarter cell、
// icon-only 反向钉、tooltip/min()/文案/钩子保留项）；本件只守新增面：
//   ① 608px 断点双层存在（12.5% 等分，base 2.625px/theme 3.5px gap share）
//   ② 阈值锚：608 为 bench 实测校准值（一行 8 个全图文需求 cell 68px：内衬
//      22+svg 14+gap 6+两字 26；528-540 带实测「一行 8 个截断」=原则③反例，
//      见 bench/tl2090b-dock-tab-3tiers.mjs T0 段），无实测依据不得漂移
//   ③ 反例形态静态钉（tl2090 body 原则①·5 反例的 CSS 源排除）：wrap tab
//      等分只允许 25%（4 列）与 12.5%（8 列）——20%（5 列=5+3 源）、
//      16.666%（6 列=6+2 源）、14.28%（7 列=7+1 源）等不对称分数不得出现
// DOM 级三档可复现+跨宽度均衡排他扫描见 bench/tl2090b-dock-tab-3tiers.mjs。
const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const sharedCss = read("../styles.css");

// ① 608px 断点双层存在（base + theme 复述——缺主题层会在 themed 构建下停
//    在 4+4，双层契约同 tl2085 教训）。
assert.match(
  sharedCss,
  /@container \(min-width: 608px\) \{\s*\n\s*\.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 0 0 calc\(12\.5% - 2\.625px\);\s*\n\s*min-width: 0;\s*\n\s*max-width: calc\(12\.5% - 2\.625px\);/,
  "tl2090b fix: base 608px wide-tier breakpoint (12.5% equal eighth) must exist",
);
assert.match(
  sharedCss,
  /@container \(min-width: 608px\) \{\s*\n\s*:root\[data-theme-style\] \.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 0 0 calc\(12\.5% - 3\.5px\);\s*\n\s*min-width: 0;\s*\n\s*max-width: calc\(12\.5% - 3\.5px\);/,
  "tl2090b fix: theme 608px wide-tier restatement must exist (0-3-1 beats base 0-2-0)",
);

// ② 阈值锚：608 = bench 实测校准（防无实测漂移；调阈值必须先跑 bench T0 段）。
assert.match(
  sharedCss,
  /tl2090b[^\n]*特别宽[^\n]*\n[\s\S]*?608px 为 bench 实测校准/,
  "tl2090b anchor: 608px threshold documented as bench-calibrated in CSS comment",
);

// ③ 反例形态静态钉：wrap tab 的 flex-basis 等分只允许 25%（4 列）与 12.5%
//    （8 列）两种——5 列 20%（5+3 源）、6 列 16.66%（6+2 源）、7 列 14.28%
//    （7+1 源）等不对称中间态的 CSS 源一律禁止（原则①）。
//    tl2437 语义精确化：只有显式声明 flex-basis 的块受等分约束——不带 flex
//    声明的 wrap tab 块（如 tl2437 全域段的高度随开块）不触碰格子契约，不在
//    本钉约束范围；显式声明处若漂移到 25%/12.5% 之外仍然即红。
const wrapTabBlocks = sharedCss.match(/\.workbench-dock__tabs--wrap \.workbench-dock__tab \{[^}]*\}/g) ?? [];
assert.ok(wrapTabBlocks.length >= 4, `tl2090b anchor: wrap tab rules discoverable (found ${wrapTabBlocks.length}, want >=4: base+theme × quarter+eighth)`);
let checkedShares = 0;
for (const block of wrapTabBlocks) {
  const basis = block.match(/flex: 0 0 calc\(([^)]+)\)/);
  if (!basis) continue;
  checkedShares += 1;
  const share = basis![1];
  assert.ok(
    share.startsWith("25%") || share.startsWith("12.5%"),
    `tl2090b dual: wrap tab share must be 25% (4-col) or 12.5% (8-col), got calc(${share}) — 5/6/7-col asymmetry forbidden (原则①)`,
  );
}
assert.ok(
  checkedShares >= 4,
  `tl2090b anchor: equal-split flex-basis still declared in >=4 blocks (quarter+eighth × base+theme, found ${checkedShares}) — 全域块不得蚕食既有等分声明`,
);

// ④ 4+4 主干不破坏：25% 双层仍在（≤527px 带的合法形态源，tl2090 形态）。
assert.match(
  sharedCss,
  /\.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 0 0 calc\(25% - 2\.5px\)/,
  "tl2090b guard: base quarter cell (4+4 trunk <=527px) intact",
);
assert.match(
  sharedCss,
  /:root\[data-theme-style\] \.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 0 0 calc\(25% - 3\.5px\)/,
  "tl2090b guard: theme quarter cell intact",
);

console.log("PASS tl2090b wide-tier breakpoint in both layers + 608 bench-calibrated anchor + equal-split shares locked to 25%/12.5% (5 反例 CSS 源排除)");
