#!/usr/bin/env node
// tl2189 破坏即红契约：接管让渡通知必须保持「chat-pane 顶 in-flow」形态。
//
// 断言：
//   1. DOM 层级序：App.tsx 中挂载点位于 chat-pane 开、topicbar 闭之后、App 根级
//      地标（SessionMonitorHost）之前——横幅在会话区内正常文档流，结构性遮不到
//      tab 标签条（tab 条在 AppChrome 层）。
//   2. 展开态禁止 fixed：组件源码无内联 position fixed；styles.css 的
//      .takeover-yield-banner 规则无 position: fixed；折叠 chip 保留 floating。
//   3. 旧硬编码中文串不得回流 App.tsx（三语缺口回归防线）。
//   4. 三语键齐全：en/zh/zh-TW 均含 takeover.yield.* 七键。
//
// 用法（desktop/frontend 下）：node scripts/check-takeover-yield-banner.mjs

import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
const frontendRoot = path.resolve(scriptDir, "..");
const appSource = fs.readFileSync(path.join(frontendRoot, "src/App.tsx"), "utf8");
const compSource = fs.readFileSync(path.join(frontendRoot, "src/components/TakeoverYieldBanner.tsx"), "utf8");
const styles = fs.readFileSync(path.join(frontendRoot, "src/styles.css"), "utf8");

let passed = 0;
let failed = 0;
function ok(cond, label) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

const idx = (needle) => appSource.indexOf(needle);

// 1. 挂载点层级序
const chatPaneOpen = idx('<section className="chat-pane">');
const topicbarOpen = idx('<header className="topicbar">');
const topicbarClose = topicbarOpen === -1 ? -1 : appSource.indexOf("</header>", topicbarOpen);
const mount = idx("<TakeoverYieldBanner");
const rootLandmark = idx("<SessionMonitorHost />");
ok(mount !== -1, "App mounts TakeoverYieldBanner");
ok(chatPaneOpen !== -1 && chatPaneOpen < mount, "mount is after chat-pane open (inside session area)");
ok(topicbarClose !== -1 && topicbarClose < mount, "mount is after topicbar close (below tab strip / topicbar)");
ok(rootLandmark !== -1 && mount < rootLandmark, "mount is before App-root landmark (not re-floated to root)");
ok(appSource.includes("notice={takeoverYieldNotice}"), "banner is fed by takeoverYieldNotice (live data flow)");
ok(appSource.includes("onExpand={bumpTakeoverYieldLifetime}"), "user expansion re-arms App lifetime timer");

// 2. 展开态禁止 fixed（浮层回归即红）
const compNoFixed = !compSource.includes('position: "fixed"') && !compSource.includes("position: fixed");
ok(compNoFixed, "component carries no inline fixed positioning (expanded banner stays in-flow)");

function ruleBlock(css, selector) {
  const at = css.indexOf(`${selector} {`);
  if (at === -1) return null;
  const end = css.indexOf("}", at);
  return css.slice(at, end);
}
const bannerRule = ruleBlock(styles, ".takeover-yield-banner");
ok(bannerRule !== null, "styles.css defines .takeover-yield-banner");
ok(Boolean(bannerRule) && !/position\s*:\s*fixed/.test(bannerRule), ".takeover-yield-banner stays in-flow (no position: fixed)");
const chipRule = ruleBlock(styles, ".takeover-yield-chip");
ok(chipRule !== null && /position\s*:\s*fixed/.test(chipRule), "folded chip keeps its floating form (draggable)");

// 3. 旧硬编码中文串不得回流
for (const phrase of ["远程接管已接受", "会话已移交给远程设备接管", "接管让渡已取消（", "远程设备已强制接管"]) {
  ok(!appSource.includes(phrase), `hardcoded string absent from App.tsx: ${phrase}`);
}

// 4. 三语键齐全（类型门之外的文本级防线）
const yieldKeys = [
  "takeover.yield.yielding",
  "takeover.yield.yielded",
  "takeover.yield.rollbackPlain",
  "takeover.yield.rollbackDetail",
  "takeover.yield.forcedPlain",
  "takeover.yield.forcedDetail",
  "takeover.yield.expandHint",
];
for (const file of ["en.ts", "zh.ts", "zh-TW.ts"]) {
  const src = fs.readFileSync(path.join(frontendRoot, "src/locales", file), "utf8");
  for (const key of yieldKeys) ok(src.includes(`"${key}"`), `${file} has ${key}`);
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
