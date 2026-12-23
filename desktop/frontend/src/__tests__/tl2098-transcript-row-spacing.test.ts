// Run: node scripts/tsx-test.mjs src/__tests__/tl2098-transcript-row-spacing.test.ts
//
// tl2098 — 消息流相邻组件留白整改（全量组合计算值枚举 + 破坏即红对偶 + 全主题档契约）。
//
// 机制：
//   .transcript__row 为 display:flow-root（虚拟化测高所需，跨行不发生 margin
//   collapse），相邻两行视觉间距 = 上行底外距 + 下行顶外距（折叠体内行则保持
//   .turn-collapse__body 自身 margin-bottom:0 以连贯左竖线，由内部子项承载紧凑
//   下距）。此前垂直间距散落各组件，0-margin 块与单侧 margin 块产生 0px 贴合
//   或视觉粘连。
//
// 本测试用真实 JSDOM（Element.matches）+ W3C Specificity 级联求值 + var()/calc()
// 解析，对 styles.css / mode-classic.css / mode-workbench.css 做可证伪像素验证：
//   1. 验收①：截图①（im-source 跨会话卡 + steer 气泡/物化气泡）全形态 ≥ 24px
//   2. 验收②：截图②（completion-report + steer-line）> 0 且 ≥ 24px
//   3. 验收③：0-margin 块全量清单（含 body 6 块与全量扫描补发现块）× 任意邻居
//      全组合枚举零贴合（卡片↔卡片 ≥ 24px、紧凑↔紧凑 8–12px、全局 ≥ 8px）
//   4. 验收④：破坏即红对偶（useTranscriptRowRenderer 源码分支完备性对偶 + 未知新块
//      兜底移除即红 + 退化注入 margin:0 即红）
//   5. 验收⑤：10 种主题上下文（基础/6 套 data-theme-style/mode-classic/mode-workbench/
//      theme-pack）间距完全一致不回退

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const srcDir = resolve(testDir, "..");
const stylesCss = readFileSync(resolve(srcDir, "styles.css"), "utf8");
const classicCss = readFileSync(resolve(srcDir, "styles/mode-classic.css"), "utf8");
const workbenchCss = readFileSync(resolve(srcDir, "styles/mode-workbench.css"), "utf8");
const rowRendererSource = readFileSync(resolve(srcDir, "components/useTranscriptRowRenderer.tsx"), "utf8");

let passed = 0;
let failed = 0;

function ok(condition: boolean, label: string): void {
  if (condition) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

// ── CSS 解析与 W3C 级联求值引擎（只解析顶层无条件规则，精确计算 specificity）────

type CssRule = {
  selector: string;
  specificity: [number, number, number];
  order: number;
  decls: Array<{ prop: string; value: string; important: boolean }>;
};

function stripComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

function splitTopLevelCommas(input: string): string[] {
  const parts: string[] = [];
  let depthParen = 0;
  let depthBracket = 0;
  let start = 0;
  for (let i = 0; i < input.length; i += 1) {
    const ch = input[i];
    if (ch === "(") depthParen += 1;
    else if (ch === ")") depthParen = Math.max(0, depthParen - 1);
    else if (ch === "[") depthBracket += 1;
    else if (ch === "]") depthBracket = Math.max(0, depthBracket - 1);
    else if (ch === "," && depthParen === 0 && depthBracket === 0) {
      const piece = input.slice(start, i).trim();
      if (piece) parts.push(piece);
      start = i + 1;
    }
  }
  const tail = input.slice(start).trim();
  if (tail) parts.push(tail);
  return parts;
}

function parseTopLevelRules(css: string, startOrder = 0): { rules: CssRule[]; nextOrder: number } {
  const clean = stripComments(css);
  const rules: CssRule[] = [];
  let order = startOrder;
  let i = 0;
  const len = clean.length;

  while (i < len) {
    while (i < len && /\s/.test(clean[i])) i += 1;
    if (i >= len) break;

    // 跳过 @import / @charset / @layer 语句以及 @media / @keyframes / @font-face 等块
    if (clean[i] === "@") {
      while (i < len && clean[i] !== "{" && clean[i] !== ";") i += 1;
      if (i >= len) break;
      if (clean[i] === ";") {
        i += 1;
        continue;
      }
      let depth = 0;
      while (i < len) {
        if (clean[i] === "{") depth += 1;
        else if (clean[i] === "}") {
          depth -= 1;
          if (depth === 0) {
            i += 1;
            break;
          }
        }
        i += 1;
      }
      continue;
    }

    const selStart = i;
    while (i < len && clean[i] !== "{") i += 1;
    if (i >= len) break;
    const rawSelector = clean.slice(selStart, i).trim();
    i += 1; // skip '{'

    const bodyStart = i;
    let depth = 1;
    while (i < len && depth > 0) {
      if (clean[i] === "{") depth += 1;
      else if (clean[i] === "}") depth -= 1;
      i += 1;
    }
    const rawBody = clean.slice(bodyStart, i - 1);
    const decls: Array<{ prop: string; value: string; important: boolean }> = [];
    for (const part of rawBody.split(";")) {
      const trimmed = part.trim();
      if (!trimmed) continue;
      const colon = trimmed.indexOf(":");
      if (colon <= 0) continue;
      const prop = trimmed.slice(0, colon).trim().toLowerCase();
      let value = trimmed.slice(colon + 1).trim();
      let important = false;
      if (/\s*!important$/i.test(value)) {
        important = true;
        value = value.replace(/\s*!important$/i, "").trim();
      }
      decls.push({ prop, value, important });
    }
    if (decls.length === 0) continue;

    for (const selector of splitTopLevelCommas(rawSelector)) {
      // 伪元素（::before / ::after 等）不作用于元素本身盒模型
      if (selector.includes("::")) continue;
      rules.push({
        selector,
        specificity: computeSpecificity(selector),
        order: order++,
        decls,
      });
    }
  }
  return { rules, nextOrder: order };
}

function computeSpecificity(selector: string): [number, number, number] {
  let a = 0;
  let b = 0;
  let c = 0;
  let work = selector;

  // 处理 :where(...)（恒 0）与 :not(...) / :is(...)（取内部最高 specificity）
  work = work.replace(/:where\(([^()]*)\)/g, "");
  work = work.replace(/:(?:not|is)\(([^()]*)\)/g, (_, inner: string) => {
    let best: [number, number, number] = [0, 0, 0];
    for (const sub of splitTopLevelCommas(inner)) {
      const spec = computeSpecificity(sub);
      if (compareSpecificity(spec, best) > 0) best = spec;
    }
    a += best[0];
    b += best[1];
    c += best[2];
    return "";
  });

  // 移除属性选择器并每个计 b+1
  work = work.replace(/\[[^\]]*\]/g, () => {
    b += 1;
    return "";
  });
  // 移除 ID 选择器并每个计 a+1
  work = work.replace(/#[a-zA-Z0-9_-]+/g, () => {
    a += 1;
    return "";
  });
  // 移除类选择器并每个计 b+1
  work = work.replace(/\.[a-zA-Z0-9_-]+/g, () => {
    b += 1;
    return "";
  });
  // 移除带括号伪类（如 :nth-child(...)）并每个计 b+1
  work = work.replace(/:[a-zA-Z0-9_-]+\([^()]*\)/g, () => {
    b += 1;
    return "";
  });
  // 移除无括号伪类（如 :root / :first-child / :last-child / :hover）并每个计 b+1
  work = work.replace(/:[a-zA-Z0-9_-]+/g, () => {
    b += 1;
    return "";
  });
  // 移除组合符与通配符 *
  work = work.replace(/[>+~*]/g, " ");
  // 剩余合法标识符为类型选择器，计 c+1
  for (const token of work.trim().split(/\s+/)) {
    if (token && /^[a-zA-Z][a-zA-Z0-9_-]*$/.test(token)) c += 1;
  }
  return [a, b, c];
}

function compareSpecificity(x: [number, number, number], y: [number, number, number]): number {
  if (x[0] !== y[0]) return x[0] - y[0];
  if (x[1] !== y[1]) return x[1] - y[1];
  return x[2] - y[2];
}

function expandMarginShorthand(value: string): { top: string; bottom: string } | null {
  // 简单切分空白（保护 calc(...) / var(...) 内部空格）
  const tokens: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i <= value.length; i += 1) {
    const ch = value[i] ?? " ";
    if (ch === "(") depth += 1;
    else if (ch === ")") depth = Math.max(0, depth - 1);
    else if (/\s/.test(ch) && depth === 0) {
      const part = value.slice(start, i).trim();
      if (part) tokens.push(part);
      start = i + 1;
    }
  }
  if (tokens.length === 1) return { top: tokens[0], bottom: tokens[0] };
  if (tokens.length === 2) return { top: tokens[0], bottom: tokens[0] };
  if (tokens.length === 3) return { top: tokens[0], bottom: tokens[2] };
  if (tokens.length === 4) return { top: tokens[0], bottom: tokens[2] };
  return null;
}

function resolveCssTokens(expr: string, tokens: ReadonlyMap<string, string>, depth = 0): string {
  if (depth > 10) return expr;
  let out = expr;
  let guard = 0;
  while (out.includes("var(") && guard < 20) {
    guard += 1;
    const idx = out.indexOf("var(");
    let paren = 1;
    let end = idx + 4;
    while (end < out.length && paren > 0) {
      if (out[end] === "(") paren += 1;
      else if (out[end] === ")") paren -= 1;
      end += 1;
    }
    const inner = out.slice(idx + 4, end - 1).trim();
    const comma = inner.indexOf(",");
    const name = (comma >= 0 ? inner.slice(0, comma) : inner).trim();
    const fallback = comma >= 0 ? inner.slice(comma + 1).trim() : "";
    const resolved = tokens.get(name) ?? fallback;
    out = out.slice(0, idx) + resolveCssTokens(resolved, tokens, depth + 1) + out.slice(end);
  }
  return out.trim();
}

function evalPx(raw: string | undefined, tokens: ReadonlyMap<string, string>): number {
  if (!raw) return 0;
  const resolved = resolveCssTokens(raw, tokens).trim();
  if (resolved === "0" || resolved === "0px" || resolved === "auto") return 0;
  const simple = resolved.match(/^(-?[\d.]+)px$/);
  if (simple) return Number.parseFloat(simple[1]);
  const calc = resolved.match(/^calc\((.+)\)$/);
  if (calc) {
    // 支持两项/多项 px 加减表达式（如 calc(24px - 8px)）
    const expr = calc[1].trim();
    const terms = expr.match(/[+-]?\s*[\d.]+(?:px)?/g);
    if (terms && terms.length > 0) {
      let sum = 0;
      for (const term of terms) {
        const cleaned = term.replace(/\s+/g, "").replace(/px$/, "");
        sum += Number.parseFloat(cleaned);
      }
      return sum;
    }
  }
  throw new Error(`Unable to evaluate px expression: ${raw} -> ${resolved}`);
}

type EvaluatedStyle = {
  marginTop: number;
  marginBottom: number;
  display: string;
  paddingLeft: string;
  paddingRight: string;
};

type StyleEngine = {
  rules: CssRule[];
  tokens: Map<string, string>;
};

const RELEVANT_PROPS = new Set([
  "margin",
  "margin-top",
  "margin-bottom",
  "display",
  "padding-left",
  "padding-right",
]);

const parsedCssStringCache = new Map<string, CssRule[]>();

function parseTopLevelRulesCached(css: string): CssRule[] {
  const cached = parsedCssStringCache.get(css);
  if (cached) return cached;
  const { rules } = parseTopLevelRules(css, 0);
  // 仅保留声明了间距/布局相关属性或 CSS 变量的规则，保持完整级联语义同时将匹配数压缩 10×+
  const relevant = rules.filter((r) => r.decls.some((d) => d.prop.startsWith("--") || RELEVANT_PROPS.has(d.prop)));
  parsedCssStringCache.set(css, relevant);
  return relevant;
}

function buildStyleEngine(cssSources: readonly string[], rootEl: Element): StyleEngine {
  const allRules: CssRule[] = [];
  let order = 0;
  for (const css of cssSources) {
    for (const rule of parseTopLevelRulesCached(css)) {
      allRules.push({ ...rule, order: order++ });
    }
  }
  // 收集当前文档根元素命中的所有自定义属性 token（按级联终值）
  const matchedRoot: CssRule[] = [];
  for (const rule of allRules) {
    if (!rule.decls.some((d) => d.prop.startsWith("--"))) continue;
    try {
      if (rootEl.matches(rule.selector)) matchedRoot.push(rule);
    } catch {
      // 忽略 JSDOM 不支持的伪类（如 :has）
    }
  }
  matchedRoot.sort((x, y) => compareSpecificity(x.specificity, y.specificity) || x.order - y.order);
  const tokens = new Map<string, string>();
  for (const rule of matchedRoot) {
    for (const d of rule.decls) {
      if (d.prop.startsWith("--")) tokens.set(d.prop, d.value);
    }
  }
  const layoutRules = allRules.filter((r) => r.decls.some((d) => RELEVANT_PROPS.has(d.prop)));
  return { rules: layoutRules, tokens };
}

function evaluateElementStyle(el: Element, engine: StyleEngine): EvaluatedStyle {
  type Winner = { value: string; spec: [number, number, number]; order: number; important: boolean };
  const winners = new Map<string, Winner>();

  const setProp = (prop: string, value: string, spec: [number, number, number], order: number, important: boolean) => {
    const prev = winners.get(prop);
    if (!prev) {
      winners.set(prop, { value, spec, order, important });
      return;
    }
    if (important !== prev.important) {
      if (important) winners.set(prop, { value, spec, order, important });
      return;
    }
    const cmp = compareSpecificity(spec, prev.spec);
    if (cmp > 0 || (cmp === 0 && order >= prev.order)) {
      winners.set(prop, { value, spec, order, important });
    }
  };

  for (const rule of engine.rules) {
    // 跳过动态交互伪类（:hover / :focus / :active）与 JSDOM 不支持的 :has()，避免异常开销
    if (rule.selector.includes(":has(") || /:(?:hover|focus|focus-visible|focus-within|active)\b/.test(rule.selector)) continue;
    let matched = false;
    try {
      matched = el.matches(rule.selector);
    } catch {
      continue;
    }
    if (!matched) continue;
    for (const d of rule.decls) {
      if (d.prop === "margin") {
        const expanded = expandMarginShorthand(d.value);
        if (expanded) {
          setProp("margin-top", expanded.top, rule.specificity, rule.order, d.important);
          setProp("margin-bottom", expanded.bottom, rule.specificity, rule.order, d.important);
        }
      } else if (
        d.prop === "margin-top"
        || d.prop === "margin-bottom"
        || d.prop === "display"
        || d.prop === "padding-left"
        || d.prop === "padding-right"
      ) {
        setProp(d.prop, d.value, rule.specificity, rule.order, d.important);
      }
    }
  }

  return {
    marginTop: evalPx(winners.get("margin-top")?.value, engine.tokens),
    marginBottom: evalPx(winners.get("margin-bottom")?.value, engine.tokens),
    display: winners.get("display")?.value ?? "block",
    paddingLeft: winners.get("padding-left")?.value ?? "0px",
    paddingRight: winners.get("padding-right")?.value ?? "0px",
  };
}

// ── 块规格清单（覆盖全量 .transcript__row 直接子块 + 折叠体内全部子块）────────

type RowTier = "card" | "message" | "turn-actions" | "compact" | "fold-body" | "fold-open" | "fallback";

type RowSpec = {
  id: string;
  rowKind: string;
  tier: RowTier;
  fromZeroMarginAudit?: boolean;
  html: string;
};

const ROW_SPECS: readonly RowSpec[] = [
  // ── 卡片/气泡类（目标：两两相邻 >= 24px） ──
  {
    id: "user-bubble",
    rowKind: "user",
    tier: "card",
    html: `<div class="msg msg--user"><div class="msg__body"><div class="msg__text">hello</div></div><div class="msg-meta"><time class="msg-meta__time">10:38</time></div></div>`,
  },
  {
    id: "user-im-source-card",
    rowKind: "user",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="msg msg--user msg--im-source"><div class="msg__body"><div class="im-source-card"><div class="im-source-card__text">跨会话消息</div></div></div><div class="msg-meta"><time class="msg-meta__time">10:34</time></div></div>`,
  },
  {
    id: "steer-bubble",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="steer-line"><div class="steer-line__bubble"><span class="steer-line__text">〔自动续轮〕后台任务已完成</span></div><div class="steer-meta steer-meta--time"><time class="msg-meta__time">10:38</time></div></div>`,
  },
  {
    id: "steer-im-source-card",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="steer-line"><div class="im-source-card im-source-card--steer"><div class="im-source-card__text">跨会话 steer</div><div class="im-source-card__time-row"><time class="msg-meta__time">10:34</time></div></div></div>`,
  },
  {
    id: "bare-im-source-card",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="im-source-card"><div class="im-source-card__text">direct im card</div></div>`,
  },
  {
    id: "answer-with-completion-report",
    rowKind: "answer",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="msg msg--assistant"><div class="msg__body"><div class="md"><p>body</p></div></div></div><div class="completion-report" role="note"><div class="completion-report__head">完成汇报</div></div>`,
  },
  {
    id: "bare-completion-report",
    rowKind: "answer",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="completion-report" role="note"><div class="completion-report__head">完成汇报</div></div>`,
  },
  {
    id: "notice-completion",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="notice-line notice-line--info notice-line--completion"><div class="notice-line__text">本轮结果</div></div>`,
  },
  {
    id: "notice-warn",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="notice-line notice-line--warn"><div class="notice-line__text">告警</div></div>`,
  },
  {
    id: "extension-card",
    rowKind: "extension",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="extension-card"><div class="extension-card__header">ext</div></div>`,
  },
  {
    id: "ask-card",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="ask-card">ask</div>`,
  },
  {
    id: "clear-context",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="clear-context">clear</div>`,
  },
  {
    id: "clear-context-shelf",
    rowKind: "notice",
    tier: "card",
    fromZeroMarginAudit: true,
    html: `<div class="prompt-shelf--clear-context">clear</div>`,
  },

  // ── 消息正文与回合操作行 ──
  {
    id: "answer-plain",
    rowKind: "answer",
    tier: "message",
    html: `<div class="msg msg--assistant"><div class="msg__body"><div class="md"><p>assistant reply</p></div></div></div>`,
  },
  {
    id: "turn-actions",
    rowKind: "turn-actions",
    tier: "turn-actions",
    fromZeroMarginAudit: true,
    html: `<div class="turn-actions"><button type="button" class="turn-actions__btn">copy</button></div>`,
  },

  // ── 紧凑过程类（目标：8–12px） ──
  {
    // tl2436 交付途中补登记：date-separator 行（TranscriptCards.DateSeparatorCard，
    // `.date-sep` 居中分隔条，margin-bottom=--transcript-row-gap-compact）此前
    // 滚合进主线未登记本契约表，4A 完备性门预存红。tier=compact 档。
    id: "date-separator",
    rowKind: "date-separator",
    tier: "compact",
    fromZeroMarginAudit: true,
    html: `<div class="date-sep"><span class="date-sep__label">今天</span></div>`,
  },
  {
    id: "host-protocol-notice",
    rowKind: "notice",
    tier: "compact",
    fromZeroMarginAudit: true,
    html: `<div class="notice-line notice-line--host-protocol"><button type="button" class="host-protocol-bar">host context</button></div>`,
  },
  {
    id: "bare-host-protocol-bar",
    rowKind: "notice",
    tier: "compact",
    fromZeroMarginAudit: true,
    html: `<button type="button" class="host-protocol-bar">host context</button>`,
  },
  {
    id: "process-header-closed",
    rowKind: "process-header",
    tier: "compact",
    html: `<div class="turn-collapse"><button type="button" class="reasoning__head">worked 3s</button></div>`,
  },
  {
    id: "bare-tool-group",
    rowKind: "tool-group",
    tier: "compact",
    fromZeroMarginAudit: true,
    html: `<div class="tool-group tool-group--shell">shell group</div>`,
  },
  {
    id: "bare-readonly-batch",
    rowKind: "tool-batch",
    tier: "compact",
    html: `<div class="readonly-batch">read batch</div>`,
  },
  {
    id: "bare-tool",
    rowKind: "tool",
    tier: "compact",
    html: `<div class="tool">tool card</div>`,
  },
  {
    id: "bare-skill-activation",
    rowKind: "tool",
    tier: "compact",
    html: `<div class="skill-activation">skill</div>`,
  },
  {
    id: "bare-process-card",
    rowKind: "tool",
    tier: "compact",
    html: `<div class="process-card">process</div>`,
  },
  {
    id: "bare-phase",
    rowKind: "phase",
    tier: "compact",
    fromZeroMarginAudit: true,
    html: `<div class="phase">phase</div>`,
  },
  {
    id: "bare-compaction",
    rowKind: "compaction",
    tier: "compact",
    fromZeroMarginAudit: true,
    html: `<div class="compaction compaction--episode">compaction</div>`,
  },

  // ── 折叠体内行（容器自身 0px 底距保左竖线连续，子项承载 8px 紧凑下距） ──
  {
    id: "fold-reasoning",
    rowKind: "reasoning",
    tier: "fold-body",
    fromZeroMarginAudit: true,
    html: `<div class="turn-collapse__body"><div class="turn-collapse__reasoning-phase">thinking</div></div>`,
  },
  {
    id: "fold-tool",
    rowKind: "tool",
    tier: "fold-body",
    html: `<div class="turn-collapse__body"><div class="tool">tool</div></div>`,
  },
  {
    id: "fold-skill-activation",
    rowKind: "tool",
    tier: "fold-body",
    html: `<div class="turn-collapse__body"><div class="skill-activation">skill</div></div>`,
  },
  {
    id: "fold-tool-batch",
    rowKind: "tool-batch",
    tier: "fold-body",
    html: `<div class="turn-collapse__body"><div class="readonly-batch">batch</div></div>`,
  },
  {
    id: "fold-tool-group",
    rowKind: "tool-group",
    tier: "fold-body",
    fromZeroMarginAudit: true,
    html: `<div class="turn-collapse__body"><div class="tool-group tool-group--shell">group</div></div>`,
  },
  {
    id: "fold-phase",
    rowKind: "phase",
    tier: "fold-body",
    fromZeroMarginAudit: true,
    html: `<div class="turn-collapse__body"><div class="phase">phase</div></div>`,
  },
  {
    id: "fold-process-notice",
    rowKind: "process-notice",
    tier: "fold-body",
    fromZeroMarginAudit: true,
    html: `<div class="turn-collapse__body"><div class="notice-line notice-line--info">info</div></div>`,
  },
  {
    id: "fold-process-host-protocol",
    rowKind: "process-notice",
    tier: "fold-body",
    fromZeroMarginAudit: true,
    html: `<div class="turn-collapse__body"><div class="notice-line notice-line--host-protocol"><button type="button" class="host-protocol-bar">host</button></div></div>`,
  },
  {
    id: "fold-compaction",
    rowKind: "compaction",
    tier: "fold-body",
    fromZeroMarginAudit: true,
    html: `<div class="turn-collapse__body"><div class="compaction compaction--episode">compaction</div></div>`,
  },

  // ── 未知/未来新增块（验证兜底机制） ──
  {
    id: "hypothetical-new-block",
    rowKind: "future",
    tier: "fallback",
    html: `<div class="hypothetical-new-block">new widget</div>`,
  },
];

type RowMetrics = {
  id: string;
  tier: RowTier;
  topGap: number;
  bottomGap: number;
  foldBodyOuterBottom?: number;
  innerReportCollapseGap?: number;
};

type ThemeContext = {
  name: string;
  htmlAttrs: Record<string, string>;
  appClass: string;
  cssSources: readonly string[];
};

type ThemeHarness = {
  document: Document;
  block: HTMLDivElement;
  engine: StyleEngine;
};

function createThemeHarness(theme: ThemeContext): ThemeHarness {
  const dom = new JSDOM("<!doctype html><html><body></body></html>");
  const { document } = dom.window;
  for (const [k, v] of Object.entries(theme.htmlAttrs)) {
    document.documentElement.setAttribute(k, v);
  }
  const app = document.createElement("div");
  app.className = theme.appClass;
  const transcript = document.createElement("div");
  transcript.className = "transcript";
  const block = document.createElement("div");
  block.className = "transcript__block";
  transcript.appendChild(block);
  app.appendChild(transcript);
  document.body.appendChild(app);
  const engine = buildStyleEngine(theme.cssSources, document.documentElement);
  return { document, block, engine };
}

function measureRowSpecInHarness(spec: RowSpec, harness: ThemeHarness): RowMetrics {
  const { document, block, engine } = harness;
  block.innerHTML = "";
  const row = document.createElement("div");
  row.className = "transcript__row";
  row.setAttribute("data-row-kind", spec.rowKind);
  row.innerHTML = spec.html;
  block.appendChild(row);

  const children = Array.from(row.children);
  if (children.length === 0) {
    throw new Error(`Row spec ${spec.id} rendered zero children`);
  }
  const firstStyle = evaluateElementStyle(children[0], engine);
  const lastChild = children[children.length - 1];
  const lastStyle = evaluateElementStyle(lastChild, engine);

  let bottomGap = lastStyle.marginBottom;
  let foldBodyOuterBottom: number | undefined;
  if (spec.tier === "fold-body") {
    foldBodyOuterBottom = lastStyle.marginBottom;
    const inner = lastChild.firstElementChild;
    if (!inner) throw new Error(`Fold-body spec ${spec.id} missing inner child`);
    const innerStyle = evaluateElementStyle(inner, engine);
    // .turn-collapse__body 为 overflow:hidden BFC，左竖线包住子项底距
    bottomGap = lastStyle.marginBottom + innerStyle.marginBottom;
  }

  let innerReportCollapseGap: number | undefined;
  if (children.length === 2) {
    innerReportCollapseGap = Math.max(firstStyle.marginBottom, lastStyle.marginTop);
  }

  return {
    id: spec.id,
    tier: spec.tier,
    topGap: firstStyle.marginTop,
    bottomGap,
    foldBodyOuterBottom,
    innerReportCollapseGap,
  };
}

function measureRowSpec(spec: RowSpec, theme: ThemeContext): RowMetrics {
  return measureRowSpecInHarness(spec, createThemeHarness(theme));
}

function auditAllRowSpecs(theme: ThemeContext, specs: readonly RowSpec[] = ROW_SPECS): {
  metricsById: Map<string, RowMetrics>;
  violations: string[];
} {
  const harness = createThemeHarness(theme);
  const metricsById = new Map<string, RowMetrics>();
  const violations: string[] = [];

  for (const spec of specs) {
    const m = measureRowSpecInHarness(spec, harness);
    metricsById.set(spec.id, m);
    if (spec.tier === "fold-body" && m.foldBodyOuterBottom !== 0) {
      violations.push(`[${theme.name}] ${spec.id}: .turn-collapse__body margin-bottom=${m.foldBodyOuterBottom}px (must be 0 to keep border-left continuous)`);
    }
    if (m.bottomGap < 8) {
      violations.push(`[${theme.name}] ${spec.id}: bottomGap=${m.bottomGap}px < 8px floor`);
    }
  }

  // 全量 N × N 相邻对枚举（跨块/同块同公式：gap(A -> B) = A.bottomGap + B.topGap）
  const list = Array.from(metricsById.values());
  for (const upper of list) {
    for (const lower of list) {
      const gap = upper.bottomGap + lower.topGap;
      if (gap < 8) {
        violations.push(`[${theme.name}] ${upper.id} -> ${lower.id}: gap=${gap}px < 8px (0/贴合违规)`);
      }
      if (upper.tier === "card" && lower.tier === "card" && gap < 24) {
        violations.push(`[${theme.name}] card pair ${upper.id} -> ${lower.id}: gap=${gap}px < 24px`);
      }
      if (
        (upper.tier === "compact" || upper.tier === "fold-body")
        && (lower.tier === "compact" || lower.tier === "fold-body")
        && (gap < 8 || gap > 12)
      ) {
        violations.push(`[${theme.name}] compact pair ${upper.id} -> ${lower.id}: gap=${gap}px not in 8-12px`);
      }
    }
  }

  return { metricsById, violations };
}

function extractRenderedRowKinds(source: string): string[] {
  const switchStart = source.indexOf("switch (row.kind)");
  if (switchStart < 0) throw new Error("Cannot locate switch (row.kind) in useTranscriptRowRenderer.tsx");
  const slice = source.slice(switchStart);
  const kinds: string[] = [];
  for (const match of slice.matchAll(/case\s+"([a-z0-9-]+)"\s*:/g)) {
    const kind = match[1];
    if (kind === "older-history") continue; // 返回 null，不产可见块
    kinds.push(kind);
  }
  return kinds;
}

function findUnregisteredRowKinds(source: string, specs: readonly RowSpec[]): string[] {
  const registered = new Set(specs.map((s) => s.rowKind));
  return extractRenderedRowKinds(source).filter((kind) => !registered.has(kind));
}

// ── 10 种主题上下文 ──────────────────────────────────────────────────────────

const BASE_THEME: ThemeContext = {
  name: "base(no-theme-style)",
  htmlAttrs: {},
  appClass: "app",
  cssSources: [stylesCss],
};

const GRAPHITE_WORKBENCH_THEME: ThemeContext = {
  name: "workbench+graphite",
  htmlAttrs: { "data-theme-style": "graphite" },
  appClass: "app app--workbench",
  cssSources: [stylesCss, workbenchCss],
};

const ALL_THEMES: readonly ThemeContext[] = [
  BASE_THEME,
  ...(["graphite", "aurora", "slate", "carbon", "nocturne", "amber"] as const).map((style) => ({
    name: `theme-style:${style}`,
    htmlAttrs: { "data-theme-style": style },
    appClass: "app",
    cssSources: [stylesCss],
  })),
  {
    name: "mode-classic+graphite",
    htmlAttrs: { "data-theme-style": "graphite" },
    appClass: "app app--classic",
    cssSources: [stylesCss, classicCss],
  },
  GRAPHITE_WORKBENCH_THEME,
  {
    name: "theme-pack+workbench",
    htmlAttrs: {
      "data-theme-style": "graphite",
      "data-theme-pack": "official-rose-dawn",
      "data-theme-has-bg": "true",
      "data-theme-scene": "task",
    },
    appClass: "app app--workbench",
    cssSources: [stylesCss, workbenchCss],
  },
];

// ── Suite 1: 验收① 截图① 组合留白 ≥ 24px ────────────────────────────────────

process.stdout.write("\ntl2098 transcript row spacing — 消息流相邻组件留白契约\n");

const mainAudit = auditAllRowSpecs(GRAPHITE_WORKBENCH_THEME);
const gapOf = (a: string, b: string): number => {
  const ma = mainAudit.metricsById.get(a);
  const mb = mainAudit.metricsById.get(b);
  if (!ma || !mb) throw new Error(`Unknown spec: ${a} / ${b}`);
  return ma.bottomGap + mb.topGap;
};

ok(gapOf("user-im-source-card", "steer-bubble") >= 24,
  `1A 截图①(A) msg--im-source -> steer-line = ${gapOf("user-im-source-card", "steer-bubble")}px (>= 24px)`);
ok(gapOf("steer-im-source-card", "steer-bubble") >= 24,
  `1B 截图①(B) steer im-source-card -> steer-line = ${gapOf("steer-im-source-card", "steer-bubble")}px (>= 24px)`);
ok(gapOf("steer-im-source-card", "user-bubble") >= 24,
  `1C 截图①(C) steer im-source-card -> steer 物化气泡 = ${gapOf("steer-im-source-card", "user-bubble")}px (>= 24px)`);
ok(gapOf("user-im-source-card", "user-bubble") >= 24,
  `1D 截图①(D) msg--im-source -> steer 物化气泡 = ${gapOf("user-im-source-card", "user-bubble")}px (>= 24px)`);
ok(gapOf("bare-im-source-card", "steer-bubble") >= 24,
  `1E 截图①(E) 裸 im-source-card -> steer-line = ${gapOf("bare-im-source-card", "steer-bubble")}px (>= 24px)`);

// ── Suite 2: 验收② 截图② 组合 > 0 且达标 ───────────────────────────────────

const reportMetrics = mainAudit.metricsById.get("answer-with-completion-report")!;
ok(gapOf("answer-with-completion-report", "steer-bubble") >= 24,
  `2A 截图② answer(completion-report) -> steer-line = ${gapOf("answer-with-completion-report", "steer-bubble")}px (> 0 且 >= 24px)`);
ok(gapOf("bare-completion-report", "steer-bubble") >= 24,
  `2B 独立 completion-report -> steer-line = ${gapOf("bare-completion-report", "steer-bubble")}px (>= 24px)`);
ok(gapOf("answer-with-completion-report", "turn-actions") === 16,
  `2C answer(completion-report) -> turn-actions = ${gapOf("answer-with-completion-report", "turn-actions")}px (消除原 0px 贴合)`);
ok(reportMetrics.innerReportCollapseGap === 16,
  `2D answer 行内 .msg--assistant <-> .completion-report = ${reportMetrics.innerReportCollapseGap}px (行内视觉不变)`);
ok(gapOf("turn-actions", "user-bubble") === 24,
  `2E 回合尾 turn-actions -> 下一轮 user 气泡 = ${gapOf("turn-actions", "user-bubble")}px (清晰回合分隔)`);

// ── Suite 3: 验收③ 0-margin 块全量清单与任意邻居 N×N 全组合零贴合 ──────────

const totalPairs = ROW_SPECS.length * ROW_SPECS.length;
ok(mainAudit.violations.length === 0,
  `3A 全量 ${ROW_SPECS.length}×${ROW_SPECS.length}=${totalPairs} 组相邻对零违规（违规数=${mainAudit.violations.length}${mainAudit.violations.length ? `: ${mainAudit.violations.slice(0, 3).join(" | ")}` : ""}）`);

const zeroMarginSpecs = ROW_SPECS.filter((s) => s.fromZeroMarginAudit);
ok(zeroMarginSpecs.length >= 13,
  `3B 0-margin/单侧 margin 块清单覆盖完整（共 ${zeroMarginSpecs.length} 类，含 body 6 类 + 全量扫描补发现）`);

// 展开态折叠头专项校验：4px 紧贴下方左竖线
const openFoldHeader = measureRowSpec({
  id: "process-header-open",
  rowKind: "process-header",
  tier: "fold-open",
  html: `<div class="turn-collapse turn-collapse--open"><button type="button" class="reasoning__head">worked</button></div>`,
}, GRAPHITE_WORKBENCH_THEME);
ok(openFoldHeader.topGap === 0 && openFoldHeader.bottomGap === 4,
  `3C 展开态 .turn-collapse--open 保持 top=0px/bottom=4px 紧贴下方左竖线（实测=${openFoldHeader.topGap}/${openFoldHeader.bottomGap}px）`);

// 紧凑块相邻均落在 8-12px，且折叠体左竖线不断
ok(gapOf("fold-tool", "fold-tool-group") === 8 && gapOf("fold-tool-group", "fold-phase") === 8,
  `3D 折叠体内同类紧凑块相邻 = ${gapOf("fold-tool", "fold-tool-group")}px（8–12px 紧凑档且左竖线连续）`);
ok(gapOf("host-protocol-notice", "bare-host-protocol-bar") === 8 && gapOf("host-protocol-notice", "steer-bubble") === 16,
  `3E host-protocol-bar 同类=${gapOf("host-protocol-notice", "bare-host-protocol-bar")}px，邻卡片=${gapOf("host-protocol-notice", "steer-bubble")}px`);

// ── Suite 4: 验收④ 破坏即红对偶（双向防线） ─────────────────────────────────

// 4A 源码 row.kind 完备性 + 注入未登记分支即红
const actualUnregistered = findUnregisteredRowKinds(rowRendererSource, ROW_SPECS);
ok(actualUnregistered.length === 0,
  `4A useTranscriptRowRenderer.tsx 全部 row.kind 已登记在间距契约表（遗漏=${actualUnregistered.join(",") || "无"}）`);

const injectedRendererSource = rowRendererSource.replace(
  'case "extension":',
  'case "unregistered-future-block": return null;\n      case "extension":',
);
const injectedUnregistered = findUnregisteredRowKinds(injectedRendererSource, ROW_SPECS);
ok(injectedUnregistered.includes("unregistered-future-block"),
  `4B 破坏即红对偶①：useTranscriptRowRenderer 新增未登记 row.kind 立即检出（检出=${injectedUnregistered.join(",")}）`);

// 4C 未知新块兜底正常生效 + 破坏兜底规则即红
const unknownMetrics = mainAudit.metricsById.get("hypothetical-new-block")!;
ok(unknownMetrics.bottomGap === 12,
  `4C 未知新增块受 .transcript__row > *:last-child 兜底保护（bottom=${unknownMetrics.bottomGap}px >= 8px）`);

const brokenFallbackCss = stylesCss.replace(
  /\.transcript__row\s*>\s*\*:last-child\s*\{[^}]*\}/,
  "/* tl2098 dual test: fallback removed */",
);
const brokenFallbackAudit = auditAllRowSpecs({
  ...GRAPHITE_WORKBENCH_THEME,
  name: "dual:fallback-removed",
  cssSources: [brokenFallbackCss, workbenchCss],
});
ok(
  brokenFallbackAudit.violations.some((v) => v.includes("hypothetical-new-block") && v.includes("0px")),
  `4D 破坏即红对偶②：移除兜底规则后未知新增块立即报红（命中违规数=${brokenFallbackAudit.violations.length}）`,
);

// 4E 退化注入 margin:0 即红（已有块与新增块双验证）
const brokenSteerCss = `${stylesCss}\n.transcript__row > .steer-line { margin: 0; }\n`;
const brokenSteerAudit = auditAllRowSpecs({
  ...GRAPHITE_WORKBENCH_THEME,
  name: "dual:steer-zero",
  cssSources: [brokenSteerCss, workbenchCss],
});
ok(
  brokenSteerAudit.violations.some((v) => v.includes("steer-bubble") && v.includes("gap=0px")),
  `4E 破坏即红对偶③：.steer-line 退化为 margin:0 立即报红（命中违规数=${brokenSteerAudit.violations.length}）`,
);

const brokenNewBlockCss = `${stylesCss}\n.transcript__row > .hypothetical-new-block { margin: 0; }\n`;
const brokenNewBlockAudit = auditAllRowSpecs({
  ...GRAPHITE_WORKBENCH_THEME,
  name: "dual:new-block-zero",
  cssSources: [brokenNewBlockCss, workbenchCss],
});
ok(
  brokenNewBlockAudit.violations.some((v) => v.includes("hypothetical-new-block") && v.includes("0px")),
  `4F 破坏即红对偶④：新增块显式写 margin:0 压掉兜底立即报红（命中违规数=${brokenNewBlockAudit.violations.length}）`,
);

// ── Suite 5: 验收⑤ 10 种主题档全量不回退 ────────────────────────────────────

let themeMismatch: string[] = [];
for (const theme of ALL_THEMES) {
  const audit = auditAllRowSpecs(theme);
  if (audit.violations.length > 0) {
    themeMismatch.push(`${theme.name}: ${audit.violations[0]}`);
    continue;
  }
  for (const spec of ROW_SPECS) {
    const baseM = mainAudit.metricsById.get(spec.id)!;
    const curM = audit.metricsById.get(spec.id)!;
    if (curM.topGap !== baseM.topGap || curM.bottomGap !== baseM.bottomGap) {
      themeMismatch.push(`${theme.name}/${spec.id}: ${curM.topGap}/${curM.bottomGap} !== ${baseM.topGap}/${baseM.bottomGap}`);
    }
  }
}
ok(themeMismatch.length === 0,
  `5A 全部 ${ALL_THEMES.length} 种主题上下文（基础/6 套 theme-style/mode-classic/mode-workbench/theme-pack）间距零回退（差异数=${themeMismatch.length}${themeMismatch.length ? `: ${themeMismatch.slice(0, 2).join(" | ")}` : ""}）`);

// ── Suite 6: Non-goals 与虚拟化几何安全核验 ──────────────────────────────────

{
  const dom = new JSDOM("<!doctype html><html><body class=\"app app--workbench\"><div class=\"transcript\"><div class=\"transcript__block\"><div class=\"transcript__row\"></div></div></div></body></html>");
  dom.window.document.documentElement.setAttribute("data-theme-style", "graphite");
  const engine = buildStyleEngine([stylesCss, workbenchCss], dom.window.document.documentElement);
  const blockStyle = evaluateElementStyle(dom.window.document.querySelector(".transcript__block")!, engine);
  const rowStyle = evaluateElementStyle(dom.window.document.querySelector(".transcript__row")!, engine);
  ok(blockStyle.display === "flow-root" && rowStyle.display === "flow-root",
    `6A 虚拟化几何安全：.transcript__block 与 .transcript__row 维持 display:flow-root（实测=${blockStyle.display}/${rowStyle.display}）`);
  ok(
    rowStyle.paddingLeft === "var(--transcript-inline-pad, 32px)"
    && rowStyle.paddingRight === "var(--transcript-inline-pad, 32px)",
    `6B .transcript__row 左右内边距保持原契约不变（实测=${rowStyle.paddingLeft} / ${rowStyle.paddingRight}）`,
  );
  ok(
    /\.channel-chat__stream\s*\{[^}]*gap:\s*8px;/s.test(stylesCss)
    && /\.collab-chat-view__stream\s*\{[^}]*gap:\s*10px;/s.test(stylesCss),
    "6C non-goals 守界：ChannelMessageStream(.channel-chat__stream) 与协作对话链(.collab-chat-view__stream) 未改动",
  );
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
