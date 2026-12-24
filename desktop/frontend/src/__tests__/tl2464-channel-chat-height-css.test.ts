// Run: tsx src/__tests__/tl2464-channel-chat-height-css.test.ts
//
// Contract (tl2464): 高分辨率屏幕下协作中心-聊天-群聊视图输入区下方大片空白
// ——.channel-chat 原 height: min(540px, calc(100vh - 240px)) 的 540px 硬上限
// 在 Hub 壳（.collab-hub-panel，height: min(78vh, 860px)）里把容器钉死，视口
// 高 >780px 时容器不随 modal 伸展，540px 以下全部留白。修复=height: 100% 撑
// 满父级 .collab-chat-view__body（三层 flex 全有界），min-height: 320px 兜底
// 保留。JSDOM 无布局引擎，按 tl2248-dialog-height-css.test.ts 模具做静态样式
// 表断言：锁声明，不锁像素。几何形态由装机验证（rx 环节）兜底。
//
// 破坏即红对偶（任务书 B1/B2）：
//   - B1（对 A1 高视口贴底）：height 改回 min(540px, …) 或任何视口封顶 →
//     height 声明断言红。
//   - B2（对 A2 小视口不塌陷）：删 min-height: 320px 兜底 → min-height 断言红。
//   - 附加：父链给界基座（.collab-hub-panel__body / .collab-chat-view__body
//     flex:1+min-height:0、_body .channel-chat flex:1）被改坏 → 父链断言红
//     （height:100% 失去给界来源即退化回留白/塌陷）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
function loadStyles(path: string): string {
  return readFileSync(resolve(testDir, path), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
}
const shellStyles = loadStyles("../styles.css");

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

console.log("\ntl2464 channel-chat height contract css");

// ── 1. .channel-chat 高度由父级给界（B1 对偶） ────────────────────────────
const height = finalDeclaration(shellStyles, ".channel-chat", "height");
ok(
  height === "100%",
  ".channel-chat fills its bounded parent (height: 100%) — no 540px cap left",
);
ok(
  (height ?? "").length > 0 && !/\bmin\(/.test(height ?? "") && !height!.includes("vh"),
  "B1: reverting to min(540px, calc(100vh - 240px)) or any viewport cap turns this red",
);

// ── 2. min-height 兜底保留（B2 对偶） ─────────────────────────────────────
ok(
  finalDeclaration(shellStyles, ".channel-chat", "min-height") === "320px",
  "B2: min-height: 320px floor survives (unbounded hosts / small viewports do not collapse)",
);

// ── 3. 父链给界基座（height:100% 的解析来源） ──────────────────────────────
ok(
  finalDeclaration(shellStyles, ".collab-hub-panel__body", "flex") === "1"
    && finalDeclaration(shellStyles, ".collab-hub-panel__body", "min-height") === "0",
  "hub body is a bounded flex lane (flex: 1, min-height: 0)",
);
ok(
  finalDeclaration(shellStyles, ".collab-chat-view__body", "flex") === "1"
    && finalDeclaration(shellStyles, ".collab-chat-view__body", "min-height") === "0",
  "chat-view body is a bounded flex lane (flex: 1, min-height: 0)",
);
ok(
  finalDeclaration(shellStyles, ".collab-chat-view__body .channel-chat", "flex") === "1",
  "embedded override keeps .channel-chat stretching across the body lane (flex: 1)",
);

// ── 4. 内部滚动体系（A3：消息流内滚、输入区贴底不被内容推出） ──────────────
ok(
  finalDeclaration(shellStyles, ".channel-chat__stream", "flex") === "1"
    && finalDeclaration(shellStyles, ".channel-chat__stream", "overflow-y") === "auto",
  "message stream scrolls internally (flex: 1, overflow-y: auto) so the composer stays pinned",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
