// Run: tsx src/__tests__/context-metrics-narrow-css.test.ts
//
// tl1129: 246px 窄态 rail 下概览指标静默截断回归钉。会话指标「费用不可估算」
// 「196分5秒」与用量分析「总计 107,164,532」曾被 nowrap+ellipsis × 多列 grid
// 硬裁（mini-stat/source-metric 数值列），且多数读数无悬浮 title —— 静默截断。
// 修复两层：数值列允许换行（overflow-wrap:anywhere）；面板体挂容器查询，
// ≤319px 时会话指标、来源图例和明细网格单列展开（每项拿全行宽，完整可读）。
// 来源摘要由 tl2343 单独改为 flex 自适应。JSDOM 无布局引擎，
// 沿 context-capacity-badge-css.test.ts（任务 665 同族问题）的静态样式断言。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
// Strip comments so declaration parsing never matches prose inside them.
// tl1191: mode-scoped rules live in src/styles/mode-*.css now.
const styles = [
  readFileSync(resolve(testDir, "../styles.css"), "utf8"),
  readFileSync(resolve(testDir, "../styles/mode-classic.css"), "utf8"),
  readFileSync(resolve(testDir, "../styles/mode-workbench.css"), "utf8"),,
].join("\n").replace(/\/\*[\s\S]*?\*\//g, "");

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

function eq(actual: unknown, expected: unknown, label: string) {
  ok(Object.is(actual, expected), `${label} (actual=${String(actual)}, expected=${String(expected)})`);
}

function matchingBlocks(selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(styles)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

console.log("\ncontext metrics narrow container css (tl1129 截断消除)");

// tl2343: 分析来源摘要单独使用自适应 flex 布局。对偶断言会在旧的等分三列
// 或 ≤319px 强制单列规则恢复时失败；会话指标、图例和展开明细仍保留旧窄栏规则。
const sourceSummaryBlocks = matchingBlocks(".context-panel__source-summary").join("\n");
ok(/display:\s*flex/.test(sourceSummaryBlocks), "来源摘要使用可换行 flex 布局");
ok(/flex-wrap:\s*wrap/.test(sourceSummaryBlocks), "来源摘要空间不足时允许整项换行");
ok(!/grid-template-columns\s*:/.test(sourceSummaryBlocks), "来源摘要不再使用等分网格");
const sourceSummaryContainer = styles.match(/@container context-panel-body \(max-width:\s*319px\)\s*\{[\s\S]*?\n\}/)?.[0] ?? "";
ok(!/\.context-panel__source-summary/.test(sourceSummaryContainer), "窄栏不再强制来源摘要整体单列");
const sourceMetricLabel = matchingBlocks(".context-panel__source-metric > span").join("\n");
ok(/color:\s*var\(--fg-faint\)/.test(sourceMetricLabel), "标签样式只匹配直接子标签");
eq(matchingBlocks(".context-panel__source-metric span").length, 0, "不再把标签省略样式扩散到数值内部 span");
const summaryMetric = matchingBlocks(".context-panel__source-summary .context-panel__source-metric").join("\n");
ok(/flex-wrap:\s*wrap/.test(summaryMetric), "极窄时总计或费用值可整体移到标签下方");
const summaryStrong = matchingBlocks(".context-panel__source-summary .context-panel__source-metric > strong").join("\n");
ok(/margin-inline-start:\s*auto/.test(summaryStrong), "缓存等普通摘要值换行后仍靠右");
ok(/text-align:\s*right/.test(summaryStrong), "来源摘要值右对齐");
const metricValue = matchingBlocks(".context-panel__source-summary .context-panel__metric-value").join("\n");
ok(/overflow-wrap:\s*normal/.test(metricValue), "费用数值不在任意字符间断开");
const metricUnit = matchingBlocks(".context-panel__source-summary .context-panel__metric-unit").join("\n");
ok(/flex:\s*0\s+1\s+auto/.test(metricUnit), "各币种金额作为整组优先换行");
ok(/max-width:\s*100%/.test(metricUnit), "单个币种超出卡宽时可在千分位断行");
const metricGroup = matchingBlocks(".context-panel__source-summary .context-panel__metric-group").join("\n");
ok(/white-space:\s*pre/.test(metricGroup), "币种前置空格保留且千分位片段不拆分");

// ── 数值列允许换行（基础段 + creation 覆写段 + 用量分析数值列） ──────────
const miniStrong = matchingBlocks(".context-panel__mini-stat strong").join("\n");
ok(/overflow-wrap:\s*anywhere/.test(miniStrong), "mini-stat 数值列允许任意断行（overflow-wrap:anywhere）");
ok(!/white-space:\s*nowrap/.test(miniStrong), "mini-stat 数值列不再 nowrap（「费用不可估算」「196分5秒」不硬裁）");
ok(!/text-overflow:\s*ellipsis/.test(miniStrong), "mini-stat 数值列不再省略号截断");


const sourceStrong = matchingBlocks(".context-panel__source-metric strong").join("\n");
ok(/overflow-wrap:\s*anywhere/.test(sourceStrong), "用量分析数值列（总计/输入/输出）允许断行");
ok(!/white-space:\s*nowrap/.test(sourceStrong), "用量分析数值列不再 nowrap（「总计 107,16…」不硬裁）");

// nowrap 组选择器不得再卷入数值列（旧行为：source-metric strong 挂在
// head/span 的 ellipsis 组里）。
const sourceStrongEllipsisBlocks = matchingBlocks(".context-panel__source-metric strong").filter((block) => /text-overflow:\s*ellipsis/.test(block));
eq(sourceStrongEllipsisBlocks.length, 0, "数值列不再出现在任何 ellipsis 规则中（组选择器已拆分）");
const labelBlocks = matchingBlocks(".context-panel__mini-stat-label");
ok(
  labelBlocks.length > 0 && labelBlocks.every((block) => /white-space:\s*nowrap/.test(block)),
  "label 列保持 ellipsis 语义不变（截断回归只限数值列）",
);

// ── 容器查询：窄容器单列展开 ─────────────────────────────────────────────
const bodyBlocks = matchingBlocks(".context-panel__body").join("\n");
ok(/container-type:\s*inline-size/.test(bodyBlocks), "面板体挂 container-type:inline-size（面板宽度不随视口，媒体查询不可用）");
ok(/container-name:\s*context-panel-body/.test(bodyBlocks), "容器具名 context-panel-body");

const containerQuery = styles.match(/@container context-panel-body \(max-width:\s*319px\)\s*\{[\s\S]*?\n\}/);
ok(containerQuery !== null, "@container ≤319px 单列规则块存在");
const containerBody = containerQuery ? containerQuery[0] : "";
// tl2344: 会话指标改两两配对自适应，窄栏容器查询不再管理 summary-rows——
// 旧版强制单列若恢复（容器块重新覆盖 summary-rows / mini-stat 奇偶重置），
// 本组断言在常规样本布局上失败。
ok(!/\.context-panel__summary-rows/.test(containerBody), "容器查询不再覆盖会话指标（pair 自适应接管）");
ok(!/\.context-panel__mini-stat/.test(containerBody), "容器查询不再重置 mini-stat 奇偶缩进/竖线");
ok(!/\.context-panel__source-summary/.test(containerBody), "容器查询不覆盖用量分析摘要（source-summary）");
ok(/\.context-panel__source-metrics/.test(containerBody), "容器查询覆盖明细展开四列（source-metrics）");
ok(/\.context-panel__source-legend/.test(containerBody), "容器查询覆盖来源图例（source-legend）");

// ── tl2302③：真实列数级联断言（升级自「规则块存在」检查）────────────────
// tl2304 根因：容器查询不增特异性，容器块若排在基础段/媒体段之前，会被后文
// 同特异性 repeat(2/3) 常规规则按来源顺序整体覆盖——规则存在但窄栏单列失效。
// 此段模拟 CSS 级联：对每个断言面收集全文 grid-template-columns 声明（区分
// 容器块内/外 + 记录源序），按容器命中与否取实际生效值并解析真实列数。
// 破坏即红：把容器块挪回基础段之前（恢复旧位置）→ 窄栏读出 repeat(2/3)，
// 下面的「实际单列」断言即失败。
interface ColDecl { order: number; inContainer: boolean; inMedia430: boolean; value: string; }

function containerRange(): [number, number] {
  const start = styles.indexOf("@container context-panel-body (max-width: 319px)");
  if (start < 0) return [-1, -1];
  // 外层闭合=容器块起点后第一个顶格 `\n}`（内层规则闭合带缩进，不误配）。
  const end = styles.indexOf("\n}", start) + 2;
  return [start, end];
}

function declaredColumns(selector: string): ColDecl[] {
  const [cStart, cEnd] = containerRange();
  // 视口媒体块（@media max-width:430px）是独立维度：容器断点看面板宽、媒体
  // 断点看视口宽，两者独立命中——级联模拟分维记位。
  const mStart = styles.indexOf("@media (max-width: 430px)");
  const mEnd = mStart >= 0 ? styles.indexOf("\n}", mStart) + 2 : -1;
  const out: ColDecl[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let m: RegExpExecArray | null;
  while ((m = rule.exec(styles)) !== null) {
    const selectors = m[1].split(",").map((part) => part.trim());
    if (!selectors.includes(selector)) continue;
    const decl = m[2].match(/grid-template-columns:\s*([^;]+);?/);
    if (!decl) continue;
    out.push({
      order: m.index,
      inContainer: m.index >= cStart && m.index < cEnd,
      inMedia430: m.index >= mStart && m.index < mEnd,
      value: decl[1].trim(),
    });
  }
  return out;
}

function columnCount(value: string): number {
  const repeat = value.match(/repeat\(\s*(\d+)/);
  if (repeat) return Number(repeat[1]);
  // 顶层轨道数：按不在括号内的空白切分（minmax(0, 1fr) 内部空格不切）。
  return value.split(/\s+(?![^()]*\))/).filter(Boolean).length;
}

function effectiveColumns(selector: string, containerHit: boolean, viewportNarrow = false): number | null {
  let decls = declaredColumns(selector);
  if (!containerHit) decls = decls.filter((d) => !d.inContainer);
  if (!viewportNarrow) decls = decls.filter((d) => !d.inMedia430);
  const last = decls[decls.length - 1];
  return last ? columnCount(last.value) : null;
}

// 容器块必须位于所有同语义常规规则之后（调序兑现的静态形态断言）。
const [cStart] = containerRange();
ok(cStart > 0, "容器块存在可定位");
for (const sel of [".context-panel__source-metrics", ".context-panel__source-legend"]) {
  const lastWide = declaredColumns(sel).filter((d) => !d.inContainer).at(-1);
  ok(lastWide !== undefined && lastWide.order < cStart,
    `容器块排在 ${sel.replace(".context-panel__", "")} 常规规则之后（同特异性来源顺序获胜）`);
}

// 真实列数：≤319px（容器命中）→ 容器查询管理的网格单列。
eq(effectiveColumns(".context-panel__source-metrics", true), 1, "≤319px source-metrics 实际单列");
eq(effectiveColumns(".context-panel__source-legend", true), 1, "≤319px source-legend 实际单列");
eq(effectiveColumns(".context-panel__source-details .context-panel__source-metrics", true), 1, "≤319px 明细展开 metrics 实际单列（明细选择器同特异性对位）");

// 320/608px（容器不命中）→ 保持原列数（图例 2 / 明细 2）。
eq(effectiveColumns(".context-panel__source-metrics", false), 3, "320/608px source-metrics 保持三列（视口≥430）");

eq(effectiveColumns(".context-panel__source-legend", false), 2, "320/608px source-legend 保持两列");
eq(effectiveColumns(".context-panel__source-details .context-panel__source-metrics", false), 2, "320/608px 明细展开 metrics 保持两列");

// ── tl2344: 会话指标两两配对自适应（替代固定两列 + ≤319 强制单列）─────────
// 「同一对容不下才拆行」由 flex-wrap 换行判定承载：换行判定宽度=整项完整
// 读数宽（min-width:min(max-content,100%)），大额费用/长读数不压缩不省略，
// 超过整行宽才退为数值内部断行（anywhere 兜底，与旧版极窄行为一致）；
// 容器宽度充裕时两项等分（flex:1 1 0，沿用旧两等列视觉）。破坏即红：
// 回滚旧 grid repeat(2)（强制双列）→ pair/rows 断言红（长值样本失败）；
// 回滚旧 ≤319 强制单列 → 上方容器块断言红（常规样本失败）。
const pairBlocks = matchingBlocks(".context-panel__summary-pair").join("\n");
ok(/display:\s*flex/.test(pairBlocks), "会话指标 pair 使用 flex 布局");
ok(/flex-wrap:\s*wrap/.test(pairBlocks), "pair 空间不足时整项换行（同一对容不下才拆行）");
const pairItem = matchingBlocks(".context-panel__summary-pair > .context-panel__mini-stat").join("\n");
ok(/flex:\s*1\s+1\s+max-content/.test(pairItem), "换行判定用整项完整读数宽（flex-basis:max-content，大额费用/长读数完整显示）");
ok(/min-width:\s*0/.test(pairItem), "超宽退让保留收缩兜底（极窄时数值内部断行而非溢出）");
const rowsBlocks = matchingBlocks(".context-panel__summary-rows").join("\n");
ok(!/grid-template-columns/.test(rowsBlocks), "会话指标不再使用固定单列/双列网格");
// 换行态不留悬空竖线/缩进：竖线改第二项伪元素定位缝中央，换行后越界被裁。
const pairLast = matchingBlocks(".context-panel__summary-pair > .context-panel__mini-stat:last-child").join("\n");
ok(/border-left:\s*0/.test(pairLast), "pair 第二项不再挂结构性 border-left 竖线");
ok(/position:\s*relative/.test(pairLast), "pair 第二项改伪元素承载中缝竖线");
const pairDivider = matchingBlocks(".context-panel__summary-pair > .context-panel__mini-stat:last-child::before").join("\n");
ok(/left:\s*-10px/.test(pairDivider), "中缝竖线定位在缝中央（同行可见，旧 border-left 同位）");
ok(/overflow:\s*hidden/.test(pairBlocks), "pair 裁切越界竖线（换行后无悬空竖线；弹层 portal 不受影响）");
const rowsDirect = matchingBlocks(".context-panel__summary-rows > .context-panel__mini-stat").join("\n");
ok(/padding-right:\s*0/.test(rowsDirect) && /padding-left:\s*0/.test(rowsDirect), "通栏/可选行不吃奇偶缩进（对称行）");
// pair 顶横线跨缝补全（A::after 延伸 20px 中缝），换行后同样越界被裁。
const pairBridge = matchingBlocks(".context-panel__summary-pair > .context-panel__mini-stat:first-child::after").join("\n");
ok(/left:\s*100%/.test(pairBridge) && /width:\s*20px/.test(pairBridge), "中缝处顶横线由第一项伪元素补全（无断线）");

// 607/608 页签断点（tl2090 截断策略）不属本断言面，单验不混入本文件——
// 页签断点用例由其自有测试承载，此处仅登记不测（tl2304 验收④）。

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
