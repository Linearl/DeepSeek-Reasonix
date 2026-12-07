import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// tl2068: 右侧面板收起时 classic 布局的 topicbar ⋯ 未右移贴边。
// 根因：shared 表 base 规则把窗口控件 safe 预留（--windows-window-controls-safe
// = 138+18 = 156px）无差别套在所有 frameless topicbar 上，但 classic 的
// topicbar 位于 app-chrome 行之下，窗口控件条（fixed，只到首行高度）压不到
// 它；只有 workspace-open/maximized 两个态有 18px 覆盖，收起态漏掉 → ⋯ 距
// 窗口右缘恒差 156px 死区（装机 DOM 实测 padding-right: 156px）。
// 修复：mode-classic.css 补收起态覆盖（18px，排除 overlay）。
// 本件是「破坏即红」静态半边：修复规则被删 / base safe 被误删 / 既有覆盖被
// 吞，任一形态立即红。DOM 级半边见 bench/tl2068-topicbar-collapse.mjs。
const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const classicCss = read("../styles/mode-classic.css");
const sharedCss = read("../styles.css");

// ① 修复体存在：classic 收起态覆盖（classic 签名 + 三 :not 门 + 18px）。
assert.match(
  classicCss,
  /\.app--windows-frameless\.app--classic \.layout:not\(\.layout--workspace-open\):not\(\.layout--workspace-maximized\):not\(\.layout--workspace-overlay\) \.topicbar \{\s*padding-right: 18px;/,
  "tl2068 fix: classic collapsed-state topicbar padding override (18px, overlay excluded) must exist in mode-classic.css",
);

// ② 对偶守护：base safe 规则必须存活——workbench（chrome 隐藏，topicbar 即
//    窗口首行）收起态真的需要 156px 预留，误删会把 workbench ⋯ 推进窗口控件。
assert.match(
  sharedCss,
  /\.app--windows-frameless \.topicbar,\s*\n\s*:root\[data-theme-style\] \.app--windows-frameless \.topicbar \{\s*\n\s*padding-right: var\(--windows-window-controls-safe\);/,
  "tl2068 dual: base window-controls safe padding must survive (workbench collapsed topicbar IS the top row)",
);

// ③ 回归护栏：既有 open/maximized 18px 覆盖不被本次改动吞掉。
assert.match(
  sharedCss,
  /\.app--windows-frameless \.layout--workspace-open \.topicbar,/,
  "tl2068 guard: workspace-open 18px override intact",
);
assert.match(
  sharedCss,
  /\.app--windows-frameless \.layout--workspace-maximized \.topicbar,/,
  "tl2068 guard: workspace-maximized 18px override intact",
);
assert.match(
  sharedCss,
  /\.app--windows-frameless \.layout--workspace-open \.topicbar,\s*\n\s*\.app--windows-frameless \.layout--workspace-maximized \.topicbar,\s*\n\s*:root\[data-theme-style\] \.app--windows-frameless \.layout--workspace-open \.topicbar,\s*\n\s*:root\[data-theme-style\] \.app--windows-frameless \.layout--workspace-maximized \.topicbar \{\s*\n\s*padding-right: 18px;/,
  "tl2068 guard: open/maximized override block resolves to 18px",
);

console.log("PASS tl2068 classic collapsed topicbar padding: fix rule present, base safe + open/maximized overrides intact");
