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
//
// tl2464 返修（B组验收「四边太贴边」）：高视口（>780px）下撑满父级的
// .channel-chat 在 Hub 壳内补 padding: 10px 12px（对齐独立面板
// .collab-group-panel 与壳头/工具行既有节奏），规则限定在 @media
// (min-height: 781px) 且只命中 .collab-chat-view__body > .channel-chat：
//   - B3（对 A1' 高视口贴边）：删 padding 或改成 0 → 留白断言红。
//   - B4（对 A2' 正常视口零回归）：把 padding 移到基础 .channel-chat 或移出
//     媒体查询 → 「基础规则零新增 padding」「仅媒体内生效」断言红。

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

// 按花括号配平取块体（支持 @media 嵌套规则；源码已去注释）。
function blockAt(source: string, openIndex: number): string {
  let depth = 0;
  for (let i = openIndex; i < source.length; i += 1) {
    if (source[i] === "{") depth += 1;
    else if (source[i] === "}") {
      depth -= 1;
      if (depth === 0) return source.slice(openIndex + 1, i);
    }
  }
  return "";
}

// 抽取指定媒体查询的全部块体（如 "(min-height: 781px)"）；精确匹配前缀避免
// 误吃其它 height 查询。
function mediaBodies(source: string, query: string): string[] {
  const bodies: string[] = [];
  const needle = `@media ${query}`;
  let cursor = 0;
  while (true) {
    const at = source.indexOf(needle, cursor);
    if (at < 0) break;
    const open = source.indexOf("{", at);
    if (open < 0) break;
    bodies.push(blockAt(source, open));
    cursor = open + 1;
  }
  return bodies;
}

// 去掉所有 @media 块，剩余=无条件（所有视口）生效的规则面。
function stripMedia(source: string): string {
  let out = "";
  let cursor = 0;
  while (true) {
    const at = source.indexOf("@media", cursor);
    if (at < 0) {
      out += source.slice(cursor);
      break;
    }
    out += source.slice(cursor, at);
    const open = source.indexOf("{", at);
    if (open < 0) break;
    let depth = 0;
    let end = -1;
    for (let i = open; i < source.length; i += 1) {
      if (source[i] === "{") depth += 1;
      else if (source[i] === "}") {
        depth -= 1;
        if (depth === 0) {
          end = i;
          break;
        }
      }
    }
    if (end < 0) break;
    cursor = end + 1;
  }
  return out;
}

// 扫出命中 .channel-chat 本体（不含 __ 子件/-- 修饰符）且声明了 padding
// 或 padding-* 的规则选择器清单。
const CHAT_BASE_SELECTOR = /\.channel-chat(?![A-Za-z0-9_-])/;
function chatPaddingRules(source: string): string[] {
  const hits: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(source)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (
      selectors.some((selector) => CHAT_BASE_SELECTOR.test(selector))
      && /(?:^|;)\s*padding(?:-[a-z-]+)?\s*:/.test(match[2])
    ) {
      hits.push(selectors.join(","));
    }
  }
  return hits;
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

// ── 5. tl2464 返修：高视口留白（A1' 不贴边 / A2' 正常视口零回归） ────────────
const hubChatSelector = ".collab-chat-view__body > .channel-chat";
const highViewportBodies = mediaBodies(shellStyles, "(min-height: 781px)");
const unconditionalStyles = stripMedia(shellStyles);

const highPaddingDeclarations: string[] = [];
for (const body of highViewportBodies) {
  const declaration = finalDeclaration(body, hubChatSelector, "padding");
  if (declaration !== undefined) highPaddingDeclarations.push(declaration);
}
const highPadding = highPaddingDeclarations[highPaddingDeclarations.length - 1];

ok(
  highViewportBodies.length > 0,
  "高视口断点 @media (min-height: 781px) 在案（原 540px 上限显形阈值 100vh>780px）",
);
ok(
  highPadding === "10px 12px",
  "A1' 高视口 Hub 聊天容器补内边距 10px 12px（对齐 .collab-group-panel/壳头/工具行节奏，四边不贴壳边）",
);
const paddingTokens = (highPadding ?? "").split(/\s+/).filter(Boolean);
const padY = Number.parseFloat(paddingTokens[0] ?? "");
const padX = Number.parseFloat(
  paddingTokens.length === 1 ? paddingTokens[0] : paddingTokens[1] ?? paddingTokens[0] ?? "",
);
ok(
  Number.isFinite(padY) && Number.isFinite(padX)
    && padY >= 8 && padY <= 12 && padX >= 8 && padX <= 16,
  `留白取值合理（垂直 ${padY}px∈[8,12] 水平 ${padX}px∈[8,16]，与既有 6-16px 节奏同量级）`,
);
const unconditionalChatPadding = chatPaddingRules(unconditionalStyles);
ok(
  unconditionalChatPadding.length === 0,
  `A2' 正常视口零回归：无条件规则面未给 .channel-chat 本体加 padding（≤780px 与修前一致；实测=${unconditionalChatPadding.join(" | ") || "无"}）`,
);
const highChatPadding = highViewportBodies.flatMap((body) => chatPaddingRules(body));
ok(
  highChatPadding.length === 1 && highChatPadding[0] === hubChatSelector,
  `留白规则仅一条且只命中 Hub 壳内 ${hubChatSelector}（独立面板 .collab-group-panel 零影响；实测=${highChatPadding.join(" | ") || "无"}）`,
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
