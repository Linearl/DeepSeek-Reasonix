import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// tl2090: dock tab 形态回归返修——回滚 tl2085 的「两层 fit-content 自适应 +
// ≤340px icon-only」，恢复 Task 452 四等分格（每行 4 个、文字位不足截单字）。
//
// 用户 20261208 实测拍板（07:37 steer + 截图）：tl2085 在真机 dock 宽度下把
// tab 条推成纯图标两行（6+2、零文字），观感不行——判定反转：截单字可接受、
// 纯图标不行。本件是 tl2090 的「破坏即红」静态半边：
//   ① 回滚体存在（双层 quarter cell）——删任一层即红（两层不同步会 mixed-wrap）
//   ② icon-only 反向钉（用户拍板守护）——谁重新引入 ≤340px dock tab-label
//      隐藏即红
//   ③④⑤⑥ tl2085 保留项复核：tooltip / detailview min() 分屏下限 / widen
//      三语文案 / bench mock 钩子——返修不得误伤这些无回归改进
// DOM 级半边见 bench/tl2090-dock-tab-quarters.mjs。
const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const sharedCss = read("../styles.css");
const appTsx = read("../App.tsx");
// tl2116 mock 拆分：mock 实现断言（bench hook 等）改读 bridgeBrowserMock.ts——
// 并集读保留 bridge.ts 侧断言（rot154 批4）。
const bridgeTs = read("../lib/bridge.ts") + read("../lib/bridgeBrowserMock.ts");
const zh = read("../locales/zh.ts");
const en = read("../locales/en.ts");
const zhTw = read("../locales/zh-TW.ts");

// ① 回滚体存在：双层 quarter cell（base 2.5px / theme 3.5px，gap share 不同）。
assert.match(
  sharedCss,
  /\.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 0 0 calc\(25% - 2\.5px\);\s*\n\s*min-width: 0;\s*\n\s*max-width: calc\(25% - 2\.5px\);/,
  "tl2090 revert: base quarter cell (25% - 2.5px, fixed 4-per-row) must be restored",
);
assert.match(
  sharedCss,
  /:root\[data-theme-style\] \.workbench-dock__tabs--wrap \.workbench-dock__tab \{\s*\n\s*flex: 0 0 calc\(25% - 3\.5px\);\s*\n\s*min-width: 0;\s*\n\s*max-width: calc\(25% - 3\.5px\);/,
  "tl2090 revert: theme quarter cell (25% - 3.5px) must be restored in lockstep",
);

// ② 对偶反向钉：≤340px dock 的 tab-label 隐藏（icon-only）不得回来——用户
//    20261208 拍板「纯图标不行」；fit-content 自适应（min-width: fit-content
//    出现在 wrap tab 规则里）同样不得回来。
assert.doesNotMatch(
  sharedCss,
  /@container \(max-width: 340px\) \{[^@]*?workbench-dock__tab-label/,
  "tl2090 dual: the <=340px icon-only tier (user-rejected form) must stay dead",
);
assert.doesNotMatch(
  sharedCss,
  /\.workbench-dock__tabs--wrap \.workbench-dock__tab \{[^}]*min-width: fit-content/,
  "tl2090 dual: tl2085 fit-content adaptive sizing must stay dead on wrap tabs",
);

// ③ 保留项复核：wrap 态 8 tab title tooltip（tl2085 交付项，截单字的补救手段）。
const titleCount = (appTsx.match(/title=\{todoSidebarEnabled \? /g) ?? []).length;
assert.equal(
  titleCount,
  8,
  `tl2090 keep: all 8 dock tabs keep the wrap-mode tooltip title (found ${titleCount}, want 8)`,
);

// ④ 保留项复核：分屏详情列 180px 下限（grid min() + 分隔条同尺，tl1426 亦守）。
assert.match(
  sharedCss,
  /grid-template-columns: minmax\(0, min\(var\(--subagents-list-width, 200px\), calc\(100% - 180px\)\)\) minmax\(0, 1fr\);/,
  "tl2090 keep: split detail column 180px floor (min() cap) retained",
);
assert.match(
  sharedCss,
  /left: calc\(min\(var\(--subagents-list-width, 200px\), calc\(100% - 180px\)\) - 4px\);/,
  "tl2090 keep: splitter pinned with the same min() ruler retained",
);

// ⑤ 保留项复核：widen 三语文案（旧文案不得回流）。
assert.match(zh, /"subagentPanel\.widen": "加宽面板"/, "tl2090 keep: zh widen copy");
assert.match(en, /"subagentPanel\.widen": "Widen panel"/, "tl2090 keep: en widen copy");
assert.match(zhTw, /"subagentPanel\.widen": "加寬面板"/, "tl2090 keep: zh-TW widen copy");
assert.doesNotMatch(zh, /加宽预览/, "tl2090 keep: stale zh widen copy must not return");
assert.doesNotMatch(en, /Widen preview/, "tl2090 keep: stale en widen copy must not return");
assert.doesNotMatch(zhTw, /加寬預覽/, "tl2090 keep: stale zh-TW widen copy must not return");
assert.match(zh, /"subagentPanel\.narrow": "还原宽度"/, "tl2090 keep: zh narrow copy intact");

// ⑥ 保留项复核：bridge mock bench-tabs 钩子（8-tab wrap 场景构造面）。
assert.match(
  bridgeTs,
  /function browserBenchTodoSidebarTabs\(\): boolean \{\s*\n\s*if \(typeof window === "undefined" \|\| window\.go\?\.main\?\.App\) return false;/,
  "tl2090 keep: bridge mock ?bench-tabs=1 hook retained (real builds short-circuit)",
);

// ⑦ 回归护栏：非 wrap 形态与 tl1129 注记原样（本件不触非 wrap 面）。
assert.match(
  sharedCss,
  /@container \(max-width: 520px\) \{\s*\n\s*\.workbench-dock__tabs \{/,
  "tl2090 guard: non-wrap 520px equal-split container query intact",
);
assert.match(
  sharedCss,
  /tl1129 返修（用户 20261025 拍板：最小宽度基线保 2 字 tab 可读）/,
  "tl2090 guard: tl1129 rationale comment (non-wrap icon-only removal) intact",
);

// ⑧ 不变式：base tab 30px 下限/118px 上限与 label ellipsis 兜底存活（quarter
//    cell 文字位不足时靠它截单字而非溢出）。
assert.match(
  sharedCss,
  /\.workbench-dock__tab \{\s*\n\s*--wails-draggable: no-drag;\s*\n\s*display: inline-flex;\s*\n\s*align-items: center;\s*\n\s*justify-content: center;\s*\n\s*gap: 5px;\s*\n\s*flex: 0 1 auto;\s*\n\s*min-width: 30px;\s*\n\s*max-width: 118px;/,
  "tl2090 guard: base tab min 30px / max 118px caps intact",
);
assert.match(
  sharedCss,
  /\.workbench-dock__tab-label \{\s*\n\s*min-width: 0;\s*\n\s*overflow: hidden;\s*\n\s*white-space: nowrap;\s*\n\s*text-overflow: ellipsis;/,
  "tl2090 guard: base label ellipsis fallback intact",
);

console.log("PASS tl2090 quarter cells restored in both layers, icon-only tier stays dead, tl2085 keeps intact (tooltips + detail floor + trilingual copy + bench hook)");
