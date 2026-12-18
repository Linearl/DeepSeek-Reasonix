// Run: tsx src/__tests__/project-tree-contrast-tl2249.test.ts
//
// tl2249 项目树对比度分层——破坏即红契约钉。
// 设计口径（用户 20261215 拍板，zcode 侧栏同款）：
//   低对比层 = 项目分组名（pgroup-main）+ 项目名（folder/folder-label）；
//   高对比层 = 对话名（topic-label，含 --session 行）+ 会话分组名（group-main/group-title）。
// ①档位断言：低对比层 color 恰为 --fg-dim 档（含 color-mix 既有形态），高对比层
//   恰为 --fg——任一层回弹（如 pgroup 回弹 inherit/fg、topic 回落 fg-dim）即红；
// ②weight 断言（tl2345 更新：用户 20261218 拍板 A，字重统一 600；tl2249 原
//   钉 560 档退役）：项目分组头=600（与项目名/会话分组标题同质感），会话分组头
//   600 保持；字重单调——大档（项目分组名）≥ 中档（项目名，双皮肤）不得倒挂；
// ③负钉：group-main 不再引用未定义 token --color-text-muted（曾致两分组头恒 inherit=fg
//   粗黑、全树最抢眼的根因）；
// ④WCAG 数值钉：dark 默认（:root）、light 默认、graphite（style 档代表）三档下
//   fg-dim 与 fg 对各自 --bg 均 ≥ 4.5:1（全 14 档实测最低 fg-dim 6.30 / fg 15.26，
//   此处钉三档代表值防回弹，全量档位由 token 体系同源保证）；
// ⑤mode-workbench.css：wb 模式对话名 var(--fg)（原 currentColor→fg-dim 低对比）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8");
const workbench = readFileSync(resolve(testDir, "../styles/mode-workbench.css"), "utf8");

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

function eq(a: unknown, b: unknown, label: string) {
  if (a === b) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}\n`);
    failed += 1;
  }
}

/**
 * 行首出现的选择器的全部规则体（花括号配对提取，@media 嵌套安全；与
 * theme-light-contrast-wcag.test.ts 的 blockAfter 同形态，循环取全部出现）。
 * styles.css 大量规则带前导注释/嵌套在 @media 内，朴素 "selector{body}" 正则
 * 会错位，故要求选择器顶格出现且其后直接跟 `{`（排除子串命中与选择器列表中段）。
 */
function allBlocks(source: string, selector: string): string[] {
  const blocks: string[] = [];
  let from = 0;
  for (;;) {
    const at = source.indexOf(selector, from);
    if (at < 0) break;
    from = at + selector.length;
    // 前边界：选择器顶格（前一字符为换行）
    if (at > 0 && source[at - 1] !== "\n") continue;
    // 后边界：选择器后（跳过空白）紧跟 `{`
    let cursor = from;
    while (cursor < source.length && /\s/.test(source[cursor])) cursor += 1;
    if (source[cursor] !== "{") continue;
    let depth = 0;
    let end = -1;
    for (let index = cursor; index < source.length; index += 1) {
      if (source[index] === "{") depth += 1;
      else if (source[index] === "}") {
        depth -= 1;
        if (depth === 0) { end = index; break; }
      }
    }
    if (end > 0) blocks.push(source.slice(cursor + 1, end));
  }
  return blocks;
}

/**
 * 该选择器（跨全部同名规则）某属性的最后一条声明值。
 * 声明前可能隔有注释（tl2249 修法即如此），`(?:^|;)` 直配会失配——先剥注释
 * （替换为 `;` 充当声明分隔防粘连），再在活性代码上匹配。
 */
function finalDeclaration(source: string, selector: string, property: string): string | undefined {
  let value: string | undefined;
  for (const rawBlock of allBlocks(source, selector)) {
    const block = rawBlock.replace(/\/\*[\s\S]*?\*\//g, ";");
    const declaration = new RegExp(`(?:^|;)\\s*${property}\\s*:\\s*([^;]+)`, "g");
    let match: RegExpExecArray | null;
    while ((match = declaration.exec(block)) !== null) {
      value = match[1].trim();
    }
  }
  return value;
}

/** blockAfter + 主题 token 提取（与 theme-light-contrast-wcag.test.ts 同形态）。 */
function blockAfter(source: string, needle: string): string {
  const selectorIndex = source.indexOf(needle);
  if (selectorIndex < 0) return "";
  const open = source.indexOf("{", selectorIndex);
  let depth = 0;
  for (let index = open; index < source.length; index += 1) {
    if (source[index] === "{") depth += 1;
    else if (source[index] === "}") {
      depth -= 1;
      if (depth === 0) return source.slice(open + 1, index);
    }
  }
  return "";
}

function themeToken(block: string, name: string): string | undefined {
  const stripped = block.replace(/\/\*[\s\S]*?\*\//g, ";");
  const match = stripped.match(new RegExp(`(?:^|;)\\s*${name}\\s*:\\s*(#[0-9a-fA-F]{6})`));
  return match?.[1];
}

function srgbChannel(channel: number): number {
  return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
}

function wcagContrast(a: string, b: string): number {
  const lum = (hex: string) => {
    const h = hex.replace("#", "");
    const [r, g, bl] = [0, 2, 4].map((i) => srgbChannel(parseInt(h.slice(i, i + 2), 16) / 255));
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
  };
  const [la, lb] = [lum(a), lum(b)];
  const [hi, lo] = la >= lb ? [la, lb] : [lb, la];
  return (hi + 0.05) / (lo + 0.05);
}

console.log("\nproject tree contrast layers (tl2249)");

// ---- ① 低对比层：项目分组名 + 项目名 ----
eq(
  finalDeclaration(styles, ".project-tree__pgroup-main", "color"),
  "var(--fg-dim)",
  "project group header stays on the fg-dim (low-contrast) tier",
);
eq(
  finalDeclaration(styles, ".project-tree__pgroup-main", "font-weight"),
  "600",
  "project group header weight unified to 600 (tl2345, matches project/session-group titles)",
);
// tl2345 字重单调断言（破坏即红）：大档分组名字重 ≥ 中档项目名字重（双皮肤）。
// 回落 560/400 即红；主题作用域若新开分组名字重规则块（同机制漂移）同样即红。
{
  const pgWeight = Number.parseInt(finalDeclaration(styles, ".project-tree__pgroup-main", "font-weight") ?? "", 10);
  const folderWeight = Number.parseInt(finalDeclaration(styles, ".project-tree__folder-main", "font-weight") ?? "", 10);
  const styleFolderWeight = Number.parseInt(
    finalDeclaration(styles, ":root[data-theme-style] .project-tree__folder-main", "font-weight") ?? "",
    10,
  );
  const styleRowWeight = Number.parseInt(
    finalDeclaration(styles, ":root[data-theme-style] .project-tree__folder", "font-weight") ?? "",
    10,
  );
  ok(
    Number.isFinite(pgWeight) && pgWeight >= folderWeight,
    `group header weight >= project name weight (base skin: ${pgWeight} >= ${folderWeight})`,
  );
  ok(
    Number.isFinite(pgWeight) && pgWeight >= styleFolderWeight,
    `group header weight >= style-skin project name weight (${pgWeight} >= ${styleFolderWeight})`,
  );
  ok(
    Number.isFinite(pgWeight) && pgWeight >= styleRowWeight,
    `group header weight >= style-skin project row weight (${pgWeight} >= ${styleRowWeight})`,
  );
  eq(
    allBlocks(styles, ":root[data-theme-style] .project-tree__pgroup-main").length,
    0,
    "no theme-style-scoped group-header rule block may fork the unified weight (single source)",
  );
}
eq(
  finalDeclaration(styles, ".project-tree__folder", "color"),
  "var(--fg-dim)",
  "project row keeps the fg-dim tier (baseline, no rebound)",
);
const styleLabelColor = finalDeclaration(
  styles,
  ":root[data-theme-style] .project-tree__folder-label:not(.project-tree__folder-label--empty)",
  "color",
);
ok(
  styleLabelColor !== undefined && styleLabelColor.startsWith("color-mix") && styleLabelColor.includes("var(--fg-dim)") && !styleLabelColor.includes("var(--fg)"),
  "style-skin project label stays below fg-dim (existing color-mix(fg-dim, fg-faint) form)",
);

// ---- ① 高对比层：对话名 + 会话分组名 ----
eq(
  finalDeclaration(styles, ".project-tree__topic-label", "color"),
  "var(--fg)",
  "topic label sits on the fg (high-contrast) tier",
);
eq(
  finalDeclaration(styles, ".project-tree__topic--session .project-tree__topic-label", "color"),
  "var(--fg)",
  "session-row topic label sits on the fg tier (no fg-dim residue)",
);
eq(
  finalDeclaration(styles, ".project-tree__group-main", "color"),
  "var(--fg)",
  "session group header sits on the fg tier",
);
eq(
  finalDeclaration(styles, ".project-tree__group-main", "font-weight"),
  "600",
  "session group header keeps its 600 weight (high-contrast layer unchanged)",
);
eq(
  finalDeclaration(workbench, ".sidebar--workbench .project-tree__topic-label", "color"),
  "var(--fg)",
  "workbench topic label sits on the fg tier (no currentColor inheritance)",
);

// ---- ③ 负钉：未定义 token 不得回弹（查剥注释后的活性代码，注释里的提及不算） ----
ok(
  allBlocks(styles, ".project-tree__group-main").every(
    (block) => !block.replace(/\/\*[\s\S]*?\*\//g, "").includes("--color-text-muted"),
  ),
  "no group-main rule references the undefined --color-text-muted fallback",
);

// ---- ④ WCAG 数值钉：三档代表主题 ----
const themeProbes: Array<[string, string]> = [
  ["\n:root {", "dark default"],
  ['\n:root[data-theme="light"] {', "light default"],
  ['\n:root[data-theme-style="graphite"] {', "graphite (style tier representative)"],
];
for (const [needle, label] of themeProbes) {
  const block = blockAfter(styles, needle);
  const bg = themeToken(block, "--bg");
  const dim = themeToken(block, "--fg-dim");
  const fg = themeToken(block, "--fg");
  ok(bg !== undefined && dim !== undefined && fg !== undefined && wcagContrast(dim, bg) >= 4.5,
    `${label}: fg-dim vs bg >= 4.5:1 (${bg && dim ? wcagContrast(dim, bg).toFixed(2) : "?"})`);
  ok(bg !== undefined && fg !== undefined && wcagContrast(fg, bg) >= 4.5,
    `${label}: fg vs bg >= 4.5:1 (${bg && fg ? wcagContrast(fg, bg).toFixed(2) : "?"})`);
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
