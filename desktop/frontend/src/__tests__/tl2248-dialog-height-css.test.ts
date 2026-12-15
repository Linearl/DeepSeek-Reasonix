// Run: tsx src/__tests__/tl2248-dialog-height-css.test.ts
//
// Contract (tl2248): 全弹窗面限高统一契约——弹窗内容再多也不得突破视口、
// 底部操作条/确认按钮全程可达。用户 20261215 截图实证（37 会话批量合并
// 确认弹窗标题截顶、按钮出屏）。JSDOM 无布局引擎，这里按
// tool-recovery-panel-width-css.test.ts 模具做静态样式表断言：锁声明，
// 不锁像素。几何形态由装机验证（rx 环节）兜底。
//
// 破坏即红对偶：以下任一声明被删/改值，本测试即红——
//   - .modal 基类 max-height/overflow-y（12+ 弹窗的限高基座）
//   - .reasonix-confirm-dialog 三段式（message 内滚 + actions 钉底）
//   - .rc-modal__foot flex-shrink:0（版本管理弹窗操作条沉底）
//   - .rc-more__popover 限高（「更多▾」浮层无上限超长）
//   - .provider-model-dialog 滚动兜底

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
function loadStyles(path: string): string {
  return readFileSync(resolve(testDir, path), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
}
const shellStyles = loadStyles("../styles.css");
const providerStyles = loadStyles("../components/ProviderConnections.css");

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

function matchingBlocks(source: string, selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(source)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

function finalDeclaration(source: string, selector: string, property: string): string | undefined {
  let value: string | undefined;
  for (const block of matchingBlocks(source, selector)) {
    const declaration = new RegExp(`(?:^|;)\\s*${property}\\s*:\\s*([^;]+)`, "g");
    let match: RegExpExecArray | null;
    while ((match = declaration.exec(block)) !== null) {
      value = match[1].trim();
    }
  }
  return value;
}

console.log("\ntl2248 dialog height contract css");

// ── 1. .modal 基类：全弹窗限高基座 ────────────────────────────────────────
ok(
  (finalDeclaration(shellStyles, ".modal", "max-height") ?? "").includes("vh"),
  ".modal base is viewport-capped (max-height in vh)",
);
ok(
  finalDeclaration(shellStyles, ".modal", "overflow-y") === "auto",
  ".modal base scrolls vertically when content exceeds the cap",
);

// ── 2. ConfirmDialog 三段式：message 内滚、actions 钉底 ──────────────────
ok(
  finalDeclaration(shellStyles, ".reasonix-confirm-dialog", "display") === "flex"
    && finalDeclaration(shellStyles, ".reasonix-confirm-dialog", "flex-direction") === "column",
  "confirm dialog is a flex column (title/message/actions stack)",
);
ok(
  finalDeclaration(shellStyles, ".reasonix-confirm-dialog__message", "min-height") === "0",
  "confirm message can shrink (min-height: 0) inside the capped dialog",
);
ok(
  finalDeclaration(shellStyles, ".reasonix-confirm-dialog__message", "overflow-y") === "auto",
  "confirm message scrolls internally instead of growing the dialog",
);
ok(
  finalDeclaration(shellStyles, ".reasonix-confirm-dialog__actions", "flex-shrink") === "0",
  "confirm actions never shrink: buttons stay reachable at the dialog bottom",
);

// ── 3. wide 变体（链预览契约）保持 ────────────────────────────────────────
const wideMessage = matchingBlocks(
  shellStyles,
  ".reasonix-confirm-dialog--wide .reasonix-confirm-dialog__message",
).join("\n");
ok(
  /max-height:\s*82vh/.test(wideMessage) && /overflow-y:\s*auto/.test(wideMessage),
  "wide variant keeps its 82vh message cap (pre-existing verified contract)",
);

// ── 4. 版本管理弹窗（rc-modal）：88vh + 操作条沉底 ────────────────────────
ok(
  (finalDeclaration(shellStyles, ".rc-modal", "max-height") ?? "").includes("vh"),
  "rc-modal keeps a viewport cap",
);
ok(
  finalDeclaration(shellStyles, ".rc-modal__foot", "flex-shrink") === "0",
  "rc-modal foot (已选 N/合并回主线/检查健康/修复 操作条) never shrinks",
);
ok(
  finalDeclaration(shellStyles, ".rc-modal__body", "overflow") === "auto",
  "rc-modal body scrolls internally",
);

// ── 5. 「更多▾」浮层限高 ──────────────────────────────────────────────────
const morePopoverMax = finalDeclaration(shellStyles, ".rc-more__popover", "max-height") ?? "";
ok(
  morePopoverMax.includes("vh") || /\d+px/.test(morePopoverMax),
  "rc-more__popover (更多▾ 修复记录浮层) is height-capped",
);
ok(
  finalDeclaration(shellStyles, ".rc-more__popover", "overflow-y") === "auto",
  "rc-more__popover scrolls internally instead of covering the viewport",
);

// ── 6. provider-model-dialog：上限+滚动兜底 ──────────────────────────────
ok(
  finalDeclaration(providerStyles, ".provider-model-dialog", "overflow-y") === "auto",
  "provider-model-dialog scrolls inside its existing max-height cap",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
