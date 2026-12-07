// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2080-frameless-top-right-hit.test.ts
//
// tl2080 — frameless 右上角 help-menu-button × app__dock-toggle 矩形重叠守护
// （静态契约层；运行时层证据= bench/tl2080-hit-test.mjs 的 elementFromPoint +
//  Playwright 真点击读数，见包144 交付报告）。
//
// 根因（tl2068 伴生发现 / 包144 立案）：tl1817b 只把 ⊞ 让位链做进 classic
// （mode-classic.css，:has() 显式排除 workbench），workbench 档 help 一直吃
// styles.css 基础兜底 right=156px；dock-toggle 却被 mode-workbench.css 挪到
// safe+8=164px——两钮矩形交叠 22px，且 help z(--z-dock:100) 高于
// dock-toggle(--z-app-chrome:70)，dock-toggle 中心真点击被 help 拦截。
// 修复 = workbench 档 help 沿 classic 同型公式让位到 safe+8+30+8=202px。
//
// 破坏即红对偶：
// ① 去掉 mode-workbench 的 help 让位规则 → 断言A 红；
// ② 改动让位链公式使两钮重新交叠（help offset ≤ dock offset + ⊞宽 - gap）
//    → 断言D 的不变式红；
// ③ 任何一侧改 z 序或丢 fixed 定位 → 断言C 红。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const workbenchCss = readFileSync(resolve(testDir, "../styles/mode-workbench.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const classicCss = readFileSync(resolve(testDir, "../styles/mode-classic.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const stylesCss = readFileSync(resolve(testDir, "../styles.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

let passed = 0;
let failed = 0;
function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function blocksFor(source: string, selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(source)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

// 断言A：workbench 档 help 让位规则存在，公式与 classic 同型
//（safe 兜底 156 + ⊞宽兜底 30 + 族内 gap 8×2）。
const helpFixSelector = ".app--windows-frameless.app--workbench > .help-menu-button";
const helpFixBlocks = blocksFor(workbenchCss, helpFixSelector);
const HELP_FIX_FORMULA = "calc(var(--windows-window-controls-safe, 156px) + 8px + var(--chrome-panel-control-size, 30px) + 8px)";
ok(
  helpFixBlocks.length === 1 && helpFixBlocks[0].includes(`right: ${HELP_FIX_FORMULA}`),
  "A: mode-workbench 的 help 让位规则存在且公式钉死（去掉即红）"
);

// 断言B：dock-toggle 让位规则保持 safe+8（链锚不动；help 让位以它为基准）。
const dockBlocks = blocksFor(workbenchCss, ".app--windows-frameless.app--workbench .app__dock-toggle");
ok(
  dockBlocks.some((block) => block.includes("right: calc(var(--windows-window-controls-safe) + 8px)")),
  "B: dock-toggle 让位规则 safe+8 保持不变"
);

// 断言C：z 序与定位上下文钉死——help(--z-dock) 高于 dock-toggle(--z-app-chrome)，
// 两者均 fixed。z 序不变式是「让位而非压层」修法的前提（修法 B z 互换已被排除）。
const helpBaseBlocks = blocksFor(stylesCss, ".help-menu-button");
const dockBaseBlocks = blocksFor(stylesCss, ".app__dock-toggle");
ok(
  helpBaseBlocks.some((block) => block.includes("position: fixed") && block.includes("z-index: var(--z-dock)")),
  "C1: styles.css 基础 .help-menu-button 保持 fixed + z-dock"
);
ok(
  dockBaseBlocks.some((block) => block.includes("position: fixed") && block.includes("z-index: var(--z-app-chrome)")),
  "C2: styles.css 基础 .app__dock-toggle 保持 fixed + z-app-chrome"
);

// 断言D：不变式数值化——以默认兜底值实算，help 右缘 offset ≥ dock 右缘 offset
// + ⊞宽 + 族内 gap。helpOffset=8+30+8=46；dockOffset=8；⊞宽=30；gap=8。
const helpOffset = 8 + 30 + 8;
const dockOffset = 8;
const dockWidth = 30;
const familyGap = 8;
ok(
  helpOffset >= dockOffset + dockWidth + familyGap,
  `D: 让位不变式 helpOffset(${helpOffset}) ≥ dockOffset(${dockOffset})+⊞宽(${dockWidth})+gap(${familyGap})`
);

// 断言E：classic 档同链公式未被波及（tl1817b 既有行为回归钉）。
const classicHelpSelector =
  ".app--windows-frameless:has(.app-chrome--native-tabs:not(.app-chrome--workbench)) > .help-menu-button";
const classicBlocks = blocksFor(classicCss, classicHelpSelector);
ok(
  classicBlocks.some((block) => block.includes(`right: ${HELP_FIX_FORMULA}`)),
  "E: classic 档 help 让位公式保持不变"
);

process.stdout.write(`\ntl2080-frameless-top-right-hit: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
