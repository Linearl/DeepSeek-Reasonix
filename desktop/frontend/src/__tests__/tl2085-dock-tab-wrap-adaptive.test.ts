import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// tl2085: 右侧边栏 dock tab 等分改自适应 + 窄态 icon-only + tooltip +
// detailview 分屏下限 + widen 文案修正。
// 根因（截图+CSS 双实锤）：`.workbench-dock__tabs--wrap .workbench-dock__tab`
// 硬编码 `flex: 0 0 calc(25% - 2.5px)` 四等分且未扣 tab 自身 34px 固定开销
// （图标+内边距），280px dock 下 8 个两字标签的文字位只剩 32px，全部截断成
// 单字；详情视图（.subagents-panel__detailview）在分屏 grid 里无宽度下限，
// 窄宽度下中文逐字竖排；widen 文案「加宽预览」与实际语义（加宽整个面板）不符。
// 本件是「破坏即红」静态半边：修复规则被删 / 回退成 quarter cell / 文案回退，
// 任一形态立即红。DOM 级半边见 bench/tl2085-dock-tab-wrap.mjs。
const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const sharedCss = read("../styles.css");
const appTsx = read("../App.tsx");
const zh = read("../locales/zh.ts");
const en = read("../locales/en.ts");
const zhTw = read("../locales/zh-TW.ts");

// ① 修复体存在：wrap tab 自适应（两层各一份——theme 层 (0-3-1) 特异性更高，
//    只改基础层会被主题层的 quarter cell 在 themed 构建下赢回特异性平手）。
assert.match(
  sharedCss,
  /\.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 1 1 auto;\s*\n\s*min-width: fit-content;\s*\n\s*max-width: 118px;/,
  "tl2085 fix: base wrap tab rule must be content-sized (flex: 1 1 auto + min-width: fit-content + 118px cap)",
);
assert.match(
  sharedCss,
  /:root\[data-theme-style\] \.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 1 1 auto;\s*\n\s*min-width: fit-content;\s*\n\s*max-width: 118px;/,
  "tl2085 fix: theme-layer wrap tab rule must restate the adaptive contract",
);

// ② 对偶（去规则复红锚）：quarter cell 若被恢复（任一层），立即红。
assert.doesNotMatch(
  sharedCss,
  /\.workbench-dock__tabs--wrap \.workbench-dock__tab \{[^}]*flex: 0 0 calc\(25% - 2\.5px\)/,
  "tl2085 dual: base quarter cell (flex: 0 0 calc(25% - 2.5px)) must stay dead",
);
assert.doesNotMatch(
  sharedCss,
  /\.workbench-dock__tabs--wrap \.workbench-dock__tab \{[^}]*flex: 0 0 calc\(25% - 3\.5px\)/,
  "tl2085 dual: theme quarter cell (flex: 0 0 calc(25% - 3.5px)) must stay dead",
);

// ③ 修复体存在：≤340px dock 窄态 icon-only（wrap 限定，不碰 tl1129 的非 wrap
//    形态）；340 断点保留（两行完整标签 zh≥287 / en≥~324，340 给 en 留余量）。
//    必须双选择器：主题层 36574 的 display:inline（0-2-0 靠后）会压掉仅 base
//    的隐藏规则——缺 :root[data-theme-style] 复述，主题构建下 icon-only 失效
//    （实证：首版 bench B1 在 themed mock 下 0/8 隐藏、4 行 120px）。
assert.match(
  sharedCss,
  /@container \(max-width: 340px\) \{\s*\n\s*\.workbench-dock__tabs--wrap \.workbench-dock__tab-label,\s*\n\s*\/\*[\s\S]*?\*\/\s*\n\s*:root\[data-theme-style\] \.workbench-dock__tabs--wrap \.workbench-dock__tab-label \{\s*\n\s*display: none;/,
  "tl2085 fix: <=340px dock icon-only tier must exist in BOTH layers (base + theme restatement)",
);

// ④ 回归护栏：非 wrap 形态不受本次改动影响——520px 均分查询与 tl1129 删除
//    注记原样存活（tl1129 拍板：246 窄态 rail 下两字标签完整显示）。
assert.match(
  sharedCss,
  /@container \(max-width: 520px\) \{\s*\n\s*\.workbench-dock__tabs \{/,
  "tl2085 guard: non-wrap 520px equal-split container query intact",
);
assert.match(
  sharedCss,
  /tl1129 返修（用户 20261025 拍板：最小宽度基线保 2 字 tab 可读）/,
  "tl2085 guard: tl1129 rationale comment (non-wrap icon-only removal) intact",
);

// ⑤ 修复体存在：分屏详情列宽度下限——列表列上限 min(用户设定, 容器-180px)，
//    分隔条用同一把尺子钉在真实边界（两处不同步 = 拖拽命中带错位，必须同红）。
assert.match(
  sharedCss,
  /\.subagents-panel--split \{\s*\n\s*display: grid;\s*\n\s*\/\*[^]*?grid-template-columns: minmax\(0, min\(var\(--subagents-list-width, 200px\), calc\(100% - 180px\)\)\) minmax\(0, 1fr\);/,
  "tl2085 fix: split detail column keeps a 180px floor (list column capped by min(200px, 100% - 180px))",
);
assert.match(
  sharedCss,
  /\.subagents-panel__splitter \{[^]*?left: calc\(min\(var\(--subagents-list-width, 200px\), calc\(100% - 180px\)\) - 4px\);/,
  "tl2085 fix: splitter pin uses the same min() ruler as the list column cap",
);

// ⑥ 修复体存在：wrap 态 tab hover tooltip（8 个 tab 挂 title，非 wrap 态不挂
//    ——非目标纪律：本次只动 wrap 形态）。
const titleCount = (appTsx.match(/title=\{todoSidebarEnabled \? /g) ?? []).length;
assert.equal(
  titleCount,
  8,
  `tl2085 fix: all 8 dock tabs carry a wrap-mode tooltip title (found ${titleCount}, want 8)`,
);

// ⑦ 修复体存在：widen 文案三语同步（加宽的是整个面板，不是「预览」）。
assert.match(zh, /"subagentPanel\.widen": "加宽面板"/, "tl2085 fix: zh widen copy");
assert.match(en, /"subagentPanel\.widen": "Widen panel"/, "tl2085 fix: en widen copy");
assert.match(zhTw, /"subagentPanel\.widen": "加寬面板"/, "tl2085 fix: zh-TW widen copy");
// 对偶：旧文案回退即红。
assert.doesNotMatch(zh, /加宽预览/, "tl2085 dual: stale zh widen copy must not return");
assert.doesNotMatch(en, /Widen preview/, "tl2085 dual: stale en widen copy must not return");
assert.doesNotMatch(zhTw, /加寬預覽/, "tl2085 dual: stale zh-TW widen copy must not return");
// narrow 文案零回归（还原宽度语义本来就准确）。
assert.match(zh, /"subagentPanel\.narrow": "还原宽度"/, "tl2085 guard: zh narrow copy intact");
assert.match(en, /"subagentPanel\.narrow": "Restore width"/, "tl2085 guard: en narrow copy intact");
assert.match(zhTw, /"subagentPanel\.narrow": "還原寬度"/, "tl2085 guard: zh-TW narrow copy intact");

// ⑧ 不变式：base tab 的 118px 上限与 30px 下限存活（wrap 修复依赖它们兜底
//    单 tab 拉伸与极值宽度），label ellipsis 兜底存活。
assert.match(
  sharedCss,
  /\.workbench-dock__tab \{\s*\n\s*--wails-draggable: no-drag;\s*\n\s*display: inline-flex;\s*\n\s*align-items: center;\s*\n\s*justify-content: center;\s*\n\s*gap: 5px;\s*\n\s*flex: 0 1 auto;\s*\n\s*min-width: 30px;\s*\n\s*max-width: 118px;/,
  "tl2085 guard: base tab min 30px / max 118px caps intact",
);
assert.match(
  sharedCss,
  /\.workbench-dock__tab-label \{\s*\n\s*min-width: 0;\s*\n\s*overflow: hidden;\s*\n\s*white-space: nowrap;\s*\n\s*text-overflow: ellipsis;/,
  "tl2085 guard: base label ellipsis fallback intact",
);

console.log("PASS tl2085 dock tab wrap adaptive: two-layer adaptive rules + 340px icon-only tier + split detail floor + 8 tooltips + trilingual widen copy present; quarter cells and stale copy stay dead");
