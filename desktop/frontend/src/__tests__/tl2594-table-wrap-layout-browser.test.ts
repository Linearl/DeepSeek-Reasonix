// Run: node scripts/tsx-test.mjs src/__tests__/tl2594-table-wrap-layout-browser.test.ts
//
// tl2594 验收 2 的真实布局面：对话表格固定按栏宽换行（开关退役后恒开），在
// 真实浏览器 + 真实 styles.css 里量 DOM 宽度并截图。jsdom 没有表格布局引擎，
// 静态钉（tl2594-table-wrap-always-on / tl2302）证明「规则在」，本文件证明
// 「规则真的生效」。
//
// 结构复刻 Transcript 的真实嵌套：.chat-pane > .main > .transcript-navigation-surface
// > .transcript-split（分栏容器，拖动靠真实变量 --split-preview-ratio）>
// .transcript-split__pane > .transcript-shell > .transcript > .transcript__row
// > .msg.msg--assistant > .msg__body > .md > .md-table-scroll > table。
//
// 五段：
//  [A] 四张表 × 五种栏宽（单栏宽窗 / 单栏窄窗 / 左右分栏 / 拖窄 / 拉宽）：
//      可容纳的表格无横向溢出且占满栏宽；两字表头恒一行；长 URL 在格内折行；
//      正文不横移（.transcript 无横向滚动、行左缘不偏移）。
//  [B] 极宽表（24 列，列最小宽之和恒超栏宽）：表格内部兜底横滚，正文不横移，
//      滚到底最后一格可见，数据零裁剪。
//  [C] 不受影响面：代码块仍横向滚动；外壳之外的 .md（导出/独立渲染器）保持
//      原宽表横滚；任务面板 / diff / 资源面板表格的计算样式「外壳内外相同」。
//  [D] 开态等价：本件只是把规则从专用条件类挪到正文外壳作用域——把基线的
//      三条规则原文 + 旧条件类加回去同页渲染，全部量度与现行样式逐项相等。
//  [E] 检测器有效性（破坏即红形态）：注入「关闭态」样式必须测出横滚；去掉
//      表头保底必须测出两字表头折成两行。
// 截图落 TL2594_SCREEN_DIR（未设则系统临时目录），路径逐张打印。

import { mkdirSync, readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { tmpdir } from "node:os";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const stylesCss = readFileSync(resolve(testDir, "../styles.css"), "utf8");
const screenDir = process.env.TL2594_SCREEN_DIR || resolve(tmpdir(), "tl2594-screens");
mkdirSync(screenDir, { recursive: true });

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

// playwright 在 PLAYWRIGHT_BROWSERS_PATH 环境变量求值时读取，先归一再 import。
const frontendDir = resolve(testDir, "../..");
process.env.PLAYWRIGHT_BROWSERS_PATH = !process.env.PLAYWRIGHT_BROWSERS_PATH || process.env.PLAYWRIGHT_BROWSERS_PATH === ".pw-browsers"
  ? resolve(frontendDir, ".pw-browsers")
  : process.env.PLAYWRIGHT_BROWSERS_PATH;
const { chromium } = await import("playwright");

// 启动链（refcard-inline-overlap 同款）：显式可执行 > 系统 Edge > 系统 Chrome >
// playwright 自带 chromium。工作机/CI 都不必额外下载浏览器即可跑。
async function launchBrowser() {
  if (process.env.PLAYWRIGHT_EXECUTABLE_PATH) {
    return chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH });
  }
  for (const channel of ["msedge", "chrome"]) {
    try {
      return await chromium.launch({ headless: true, channel });
    } catch {
      // 本机无该 channel，继续尝试下一个。
    }
  }
  return chromium.launch({ headless: true });
}

// ── 量度类型 ───────────────────────────────────────────────────────────────
interface CellMetrics {
  text: string;
  w: number;
  lines: number;
  overflowWrap: string;
  minWidth: string;
  scrollW: number;
  clientW: number;
}
interface TableMetrics {
  wrapClient: number;
  wrapScroll: number;
  wrapLeft: number;
  wrapRight: number;
  tableWidth: number;
  cols: number;
  minCellPx: number;
  th: CellMetrics[];
  td: CellMetrics[];
  text: string;
}
interface PaneMetrics {
  paneWidth: number;
  paneLeft: number;
  paneRight: number;
  scrollerClient: number;
  scrollerScroll: number;
  shellClass: string;
  tables: TableMetrics[];
}
interface BareMetrics {
  wrapClient: number;
  wrapScroll: number;
  tableWidth: number;
  tdOverflowWrap: string;
  thMinWidth: string;
}
interface StyleProbe {
  overflowWrap: string;
  wordBreak: string;
  minWidth: string;
  whiteSpace: string;
}

// 采样器以页面内联脚本形式进浏览器，避免 tsx/esbuild 转换 evaluate 回调。
const SAMPLER = String.raw`
window.__tl2594 = {
  linesOf: function (el) {
    var r = document.createRange(); r.selectNodeContents(el);
    var tops = [];
    Array.from(r.getClientRects()).forEach(function (x) {
      if (x.width <= 0 || x.height <= 0) return;
      var t = Math.round(x.top);
      if (tops.indexOf(t) < 0) tops.push(t);
    });
    return tops.length;
  },
  pane: function (paneSel) {
    var pane = document.querySelector(paneSel);
    var shell = pane.querySelector('.transcript-shell');
    var scroller = pane.querySelector('.transcript');
    var row = pane.querySelector('.transcript__row');
    // 分栏闭合时 .transcript-split__pane 是 display: contents（无盒），栏的盒子取外壳。
    var pr = shell.getBoundingClientRect();
    function cell(el) {
      var cs = getComputedStyle(el);
      return { text: el.textContent, w: el.getBoundingClientRect().width, lines: window.__tl2594.linesOf(el),
        overflowWrap: cs.overflowWrap, minWidth: cs.minWidth, scrollW: el.scrollWidth, clientW: el.clientWidth };
    }
    var tables = Array.from(pane.querySelectorAll('.md-table-scroll')).map(function (w) {
      var table = w.querySelector('table');
      var wr = w.getBoundingClientRect(), tr = table.getBoundingClientRect();
      var th = Array.from(table.querySelectorAll('th'));
      return { wrapClient: w.clientWidth, wrapScroll: w.scrollWidth, wrapLeft: wr.left, wrapRight: wr.right,
        tableWidth: tr.width, cols: th.length, minCellPx: th.length ? parseFloat(getComputedStyle(th[0]).minWidth) || 0 : 0,
        th: th.map(cell), td: Array.from(table.querySelectorAll('td')).map(cell), text: table.textContent };
    });
    return { paneWidth: shell.clientWidth, paneLeft: pr.left, paneRight: pr.right,
      scrollerClient: scroller.clientWidth, scrollerScroll: scroller.scrollWidth,
      shellClass: shell.className, tables: tables };
  },
  bare: function (sel) {
    var w = document.querySelector(sel + ' .md-table-scroll');
    var table = w.querySelector('table');
    var td = table.querySelector('td'), th = table.querySelector('th');
    return { wrapClient: w.clientWidth, wrapScroll: w.scrollWidth, tableWidth: table.getBoundingClientRect().width,
      tdOverflowWrap: getComputedStyle(td).overflowWrap, thMinWidth: getComputedStyle(th).minWidth };
  },
  code: function (sel) {
    var el = document.querySelector(sel);
    var r = el.getBoundingClientRect();
    return { scrollW: el.scrollWidth, clientW: el.clientWidth, right: r.right, whiteSpace: getComputedStyle(el).whiteSpace };
  },
  probe: function (sel) {
    var el = document.querySelector(sel);
    if (!el) return null;
    var cs = getComputedStyle(el);
    return { overflowWrap: cs.overflowWrap, wordBreak: cs.wordBreak, minWidth: cs.minWidth, whiteSpace: cs.whiteSpace };
  },
  scrollEnd: function (paneSel, tableIdx) {
    var w = document.querySelectorAll(paneSel + ' .md-table-scroll')[tableIdx];
    w.scrollLeft = w.scrollWidth;
    var last = w.querySelector('table').querySelector('tbody tr:last-child td:last-child');
    var lr = last.getBoundingClientRect(), wr = w.getBoundingClientRect();
    return { scrollLeft: w.scrollLeft, lastRight: lr.right, lastLeft: lr.left, wrapLeft: wr.left, wrapRight: wr.right, lastText: last.textContent };
  },
};
`;

// ── 表格素材 ───────────────────────────────────────────────────────────────
const tableHtml = (headers: string[], rows: string[][]): string =>
  `<div class="md-table-export"></div><div class="md-table-scroll"><table><thead><tr>${headers.map((h) => `<th>${h}</th>`).join("")}</tr></thead><tbody>${rows
    .map((r) => `<tr>${r.map((c) => `<td>${c}</td>`).join("")}</tr>`)
    .join("")}</tbody></table></div>`;
const LONG_URL = `https://example.com/path/to/resource/${"a1b2c3d4e5f6".repeat(16)}?signature=ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789`;
const LONG_DESC = "对话表格随当前栏宽自动换行重排，分栏拖窄后按新宽度重新布局，超长链接在单元格内折行而不再横向溢出。";
const NORMAL = tableHtml(
  ["项目", "状态", "负责人", "备注"],
  [["表格换行", "已完成", "张三", "按栏宽换行"], ["长链接", "已完成", "李四", "格内折行"], ["两字表头", "已完成", "王五", "保底两字宽"]],
);
const SHORT_HEADER = tableHtml(["代价", "极低", "说明"], [["低", "高", LONG_DESC.repeat(3)], ["中", "中", LONG_DESC.repeat(2)]]);
const LONG_URL_TABLE = tableHtml(["名称", "链接"], [["文档地址", LONG_URL], ["镜像地址", LONG_URL]]);
const MANY_COLS = tableHtml(
  Array.from({ length: 24 }, (_, i) => ["姓名", "年龄", "城市", "职业"][i % 4] + String(i + 1).padStart(2, "0")),
  [Array.from({ length: 24 }, (_, i) => `数据${i + 1}`), Array.from({ length: 24 }, (_, i) => `项目${i + 1}`)],
);
const CODE_LINE = `const payload = "${"0123456789abcdef".repeat(28)}"; // 一行很长的代码，必须保持横向滚动而不是折行`;
const TABLE_COUNT = 4;

const rowOf = (inner: string): string =>
  `<div class="transcript__block"><div class="transcript__row"><div class="msg msg--assistant"><div class="msg__body" data-transcript-selectable="message"><div class="md">${inner}</div></div></div></div></div>`;
const paneHtml = (id: string, extraClass: string): string =>
  `<div class="transcript-split__pane transcript-split__pane--primary" id="${id}"><div class="transcript-shell${extraClass}"><div class="transcript">${rowOf(NORMAL)}${rowOf(SHORT_HEADER)}${rowOf(LONG_URL_TABLE)}${rowOf(MANY_COLS)}${rowOf(`<pre class="code">${CODE_LINE}</pre>`)}</div></div></div>`;

const PANEL_TABLE = `<div class="tlpanel__table-wrap" style="width:260px"><table class="tlpanel__table"><thead><tr><th>代价</th><th>说明</th></tr></thead><tbody><tr><td>低</td><td>${LONG_DESC}</td></tr></tbody></table></div>`;

const pageHtml = (appWidth: number, split: boolean, ratio: number, extraStyle: string, shellExtraClass: string): string => `<!doctype html><html><head><meta charset="utf-8"><style>${stylesCss}${extraStyle}</style></head>
<body><script>${SAMPLER}</script>
<div id="app" style="width:${appWidth}px;height:760px;display:flex;flex-direction:column;--split-preview-ratio:${ratio}">
  <div class="chat-pane" style="flex:1 1 auto;min-height:0">
    <div class="main">
      <div class="transcript-navigation-surface">
        <div class="transcript-split${split ? "" : " transcript-split--closed"}">
          ${paneHtml("pane-primary", shellExtraClass)}
          ${split ? `<div class="transcript-split__divider"></div><div class="transcript-split__pane transcript-split__pane--secondary" id="pane-secondary"><div class="transcript-shell${shellExtraClass}"><div class="transcript">${rowOf(NORMAL)}${rowOf(SHORT_HEADER)}${rowOf(LONG_URL_TABLE)}${rowOf(MANY_COLS)}</div></div></div>` : ""}
        </div>
      </div>
    </div>
  </div>
</div>
<div style="width:300px;margin-top:12px" id="bare-host"><div class="md" id="bare-md">${tableHtml(["名称", "链接"], [["文档地址", LONG_URL]])}</div></div>
<div style="width:300px;margin-top:12px" id="panel-host"><div class="transcript-shell"><div class="transcript__row">${PANEL_TABLE}</div></div></div>
<div style="width:300px;margin-top:12px" id="panel-host-out"><div class="transcript__row">${PANEL_TABLE}</div></div>
</body></html>`;

// 基线 84b0681da8 的三条规则原文（专用条件类作用域）——[D] 开态等价的对照臂。
const LEGACY_ON_CSS = String.raw`
.transcript-shell--table-wrap .md-table-scroll > table { width: 100%; }
.transcript-shell--table-wrap .md th, .transcript-shell--table-wrap .md td { overflow-wrap: anywhere; word-break: break-word; }
.transcript-shell--table-wrap .md th { min-width: calc(2em + 22px); }
`;
// 「关闭态」注入：把换行三规则压回引入前的宽表横滚布局（[E] 检测器有效性）。
const OFF_CSS = String.raw`
.transcript-shell .md-table-scroll > table { width: max-content; }
.transcript-shell .md th, .transcript-shell .md td { overflow-wrap: normal; word-break: normal; }
`;
const NO_MIN_CSS = String.raw`.transcript-shell .md th { min-width: 0 !important; }`;

interface Scenario { name: string; file: string; appWidth: number; split: boolean; ratio: number }
const SCENARIOS: Scenario[] = [
  { name: "单栏·宽窗 1180px", file: "01-single-wide", appWidth: 1180, split: false, ratio: 0.5 },
  { name: "单栏·窄窗 360px", file: "02-single-narrow", appWidth: 360, split: false, ratio: 0.5 },
  { name: "左右分栏（各半）", file: "03-split-half", appWidth: 1180, split: true, ratio: 0.5 },
  { name: "分屏拖窄（主栏约三成，--split-preview-ratio 0.72）", file: "04-split-dragged-narrow", appWidth: 1180, split: true, ratio: 0.72 },
  { name: "再拉宽（回到各半）", file: "05-split-widened", appWidth: 1180, split: true, ratio: 0.5 },
];
const TABLE_NAMES = ["普通表", "两字表头表", "长 URL 表", "极多列表"];

const sample = async (page: import("playwright").Page, sel: string): Promise<PaneMetrics> =>
  (await page.evaluate(`window.__tl2594.pane(${JSON.stringify(sel)})`)) as unknown as PaneMetrics;

/** 一张表的全部量度压成一行可比较的签名（[D] 等价对照用）。 */
function signature(m: PaneMetrics): unknown {
  return {
    paneWidth: m.paneWidth, scrollerClient: m.scrollerClient, scrollerScroll: m.scrollerScroll,
    tables: m.tables.map((t) => ({
      wrapClient: t.wrapClient, wrapScroll: t.wrapScroll, tableWidth: Math.round(t.tableWidth * 100) / 100, minCellPx: t.minCellPx,
      th: t.th.map((c) => [Math.round(c.w * 100) / 100, c.lines, c.overflowWrap, c.minWidth]),
      td: t.td.map((c) => [Math.round(c.w * 100) / 100, c.lines, c.overflowWrap, c.scrollW, c.clientW]),
    })),
  };
}
const sameSignature = (a: unknown, b: unknown): boolean => JSON.stringify(a) === JSON.stringify(b);

/** [A]/[B] 逐表断言。可容纳 = 各列表头保底宽之和 ≤ 横滚容器实宽（容器实宽已扣除
 *  行内边距与滚动条槽，比按栏宽推算更贴近真实布局）。 */
function assertPane(m: PaneMetrics, label: string, expected: string[]): void {
  const bodyNoHScroll = m.scrollerScroll <= m.scrollerClient + 1;
  ok(bodyNoHScroll, `${label}：正文不横移（.transcript scrollWidth ${m.scrollerScroll} ≤ clientWidth ${m.scrollerClient}）`);
  eq(m.shellClass, "transcript-shell", `${label}：外壳类名恰为 transcript-shell（无专用条件类）`);
  eq(m.tables.length, TABLE_COUNT, `${label}：四张表都经 .md-table-scroll 路径渲染`);
  m.tables.forEach((t, i) => {
    const name = `${label} / ${TABLE_NAMES[i]}`;
    const want = expected[i];
    if (want !== undefined) ok(t.text === want, `${name}：表格文本零裁剪（与素材逐字相同）`);
    const minSum = t.cols * t.minCellPx;
    const fits = minSum <= t.wrapClient + 0.5;
    const overflow = t.wrapScroll - t.wrapClient;
    const wrapInPane = t.wrapLeft >= m.paneLeft - 0.5 && t.wrapRight <= m.paneRight + 0.5;
    ok(wrapInPane, `${name}：横滚容器在栏内（左 ${t.wrapLeft.toFixed(1)} ≥ ${m.paneLeft.toFixed(1)}，右 ${t.wrapRight.toFixed(1)} ≤ ${m.paneRight.toFixed(1)}）`);
    process.stdout.write(`        量度 栏宽 ${m.paneWidth} · 容器 ${t.wrapClient}/${t.wrapScroll} · 表宽 ${t.tableWidth.toFixed(1)} · 列最小宽 ${t.minCellPx} × ${t.cols} = ${minSum} · ${fits ? "可容纳" : "超栏宽（兜底横滚）"}\n`);
    if (fits) {
      ok(overflow <= 1, `${name}：可容纳 → 无横向溢出（scrollWidth−clientWidth = ${overflow}）`);
      ok(Math.abs(t.tableWidth - t.wrapClient) <= 1, `${name}：可容纳 → 表格占满栏宽（表宽 ${t.tableWidth.toFixed(1)} ≈ 容器 ${t.wrapClient}）`);
    } else {
      ok(overflow > 1, `${name}：列最小宽之和超栏宽 → 表格内部兜底横滚存在（${overflow}px）`);
      ok(t.tableWidth >= minSum - 1, `${name}：兜底横滚时表格不窄于列最小宽之和（表宽 ${t.tableWidth.toFixed(1)} ≥ ${minSum}），数据不被压缩裁剪`);
    }
  });
  // 两字表头恒一行（短表头被挤成单字 = 红）。
  const shortTh = m.tables[1]?.th ?? [];
  ok(shortTh.length === 3 && shortTh.every((c) => c.lines === 1), `${label} / 两字表头表：三个两字表头各恒一行（行数 ${shortTh.map((c) => c.lines).join("/")}）`);
  // 长 URL 在格内折行，不溢出单元格。
  const urlCells = (m.tables[2]?.td ?? []).filter((c) => c.text === LONG_URL);
  ok(urlCells.length === 2 && urlCells.every((c) => c.scrollW <= c.clientW + 1 && c.overflowWrap === "anywhere"),
    `${label} / 长 URL 表：两个长链接格都在格内折行（overflow-wrap anywhere，格内无横向溢出；行数 ${urlCells.map((c) => c.lines).join("/")}）`);
  if (m.paneWidth < 600) {
    ok(urlCells.every((c) => c.lines > 1), `${label} / 长 URL 表：窄栏下长链接确实折成多行`);
  }
  // 所有表头都是 anywhere + 保底两字宽（开关无关，恒定）。
  const allTh = m.tables.flatMap((t) => t.th);
  ok(allTh.length > 0 && allTh.every((c) => c.overflowWrap === "anywhere"), `${label}：全部 ${allTh.length} 个表头 overflow-wrap 均为 anywhere`);
}
function eq(actual: unknown, expected: unknown, label: string): void {
  const match = Object.is(actual, expected);
  if (!match) process.stdout.write(`        expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
  ok(match, label);
}
/** 四张表各自的完整文本期望（素材去标签后的逐字拼接 = table.textContent）。 */
const expectedTexts = (): string[] => {
  const strip = (html: string): string => html.replace(/<[^>]*>/g, "").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
  return [NORMAL, SHORT_HEADER, LONG_URL_TABLE, MANY_COLS].map(strip);
};

console.log("\ntl2594 表格换行恒开 · 真实浏览器布局验收");
console.log(`浏览器启动链：${process.env.PLAYWRIGHT_EXECUTABLE_PATH ? "显式可执行" : "系统 Edge → 系统 Chrome → 自带 chromium"}；截图目录 ${screenDir}`);

const browser = await launchBrowser();
try {
  const page = await browser.newPage({ viewport: { width: 1400, height: 1200 } });
  const currentSignatures: unknown[] = [];

  for (const sc of SCENARIOS) {
    console.log(`\n[A/B] ${sc.name}`);
    await page.setContent(pageHtml(sc.appWidth, sc.split, sc.ratio, "", ""), { waitUntil: "load" });
    const targets: Array<[string, string]> = sc.split ? [["主栏", "#pane-primary"], ["副栏", "#pane-secondary"]] : [["单栏", "#pane-primary"]];
    for (const [paneName, sel] of targets) {
      const m = await sample(page, sel);
      assertPane(m, `${sc.name} · ${paneName}`, expectedTexts());
      currentSignatures.push(signature(m));
    }
    // [B] 极宽表兜底：滚到底，最后一格可见、文本完整（主栏）。
    const end = (await page.evaluate(`window.__tl2594.scrollEnd('#pane-primary', 3)`)) as unknown as { scrollLeft: number; lastRight: number; lastLeft: number; wrapLeft: number; wrapRight: number; lastText: string };
    ok(end.scrollLeft > 0 && end.lastRight <= end.wrapRight + 1 && end.lastRight >= end.wrapLeft,
      `${sc.name} · 极宽表滚到底：最后一格可见（scrollLeft ${end.scrollLeft}，格右缘 ${end.lastRight.toFixed(1)} ∈ 容器 [${end.wrapLeft.toFixed(1)}, ${end.wrapRight.toFixed(1)}]）`);
    eq(end.lastText, "项目24", `${sc.name} · 极宽表最后一格文本完整`);
    const shot = resolve(screenDir, `${sc.file}.png`);
    await page.locator("#app").screenshot({ path: shot });
    process.stdout.write(`        截图 ${shot}\n`);
  }

  // ── [C] 不受影响面 ───────────────────────────────────────────────────────
  console.log("\n[C] 不受影响面（单栏窄窗 360px）");
  await page.setContent(pageHtml(360, false, 0.5, "", ""), { waitUntil: "load" });
  const code = (await page.evaluate(`window.__tl2594.code('#pane-primary .code')`)) as unknown as { scrollW: number; clientW: number; right: number; whiteSpace: string };
  ok(code.whiteSpace === "pre" && code.scrollW > code.clientW + 1, `代码块保持原样：white-space pre、横向滚动（scrollWidth ${code.scrollW} > clientWidth ${code.clientW}），不折行`);
  const paneRight = ((await sample(page, "#pane-primary")).paneRight);
  ok(code.right <= paneRight + 1, `代码块不撑破栏宽（右缘 ${code.right.toFixed(1)} ≤ 栏右缘 ${paneRight.toFixed(1)}）`);

  const bare = (await page.evaluate(`window.__tl2594.bare('#bare-host')`)) as unknown as BareMetrics;
  ok(bare.tdOverflowWrap === "normal" && (bare.thMinWidth === "auto" || bare.thMinWidth === "0px") && bare.wrapScroll > bare.wrapClient + 1 && bare.tableWidth > bare.wrapClient + 1,
    `外壳之外的 .md（导出/独立渲染器）保持原宽表横滚：表头 min-width ${bare.thMinWidth}、格 overflow-wrap ${bare.tdOverflowWrap}、表宽 ${bare.tableWidth.toFixed(1)} > 容器 ${bare.wrapClient}（容器内横滚 ${bare.wrapScroll - bare.wrapClient}px）`);

  // 面板表格（任务面板形态）：外壳内、.md 外 vs 外壳外——换行规则的选择器要求
  // 「外壳下的 .md 里的 th/td」，面板表格不在对话正文里，计算样式必须相同。
  for (const [name, sel] of [["任务面板表格 th", ".tlpanel__table th"], ["任务面板表格 td", ".tlpanel__table td"]] as const) {
    const inside = (await page.evaluate(`window.__tl2594.probe(${JSON.stringify(`#panel-host ${sel}`)})`)) as unknown as StyleProbe | null;
    const outside = (await page.evaluate(`window.__tl2594.probe(${JSON.stringify(`#panel-host-out ${sel}`)})`)) as unknown as StyleProbe | null;
    ok(inside !== null && outside !== null && JSON.stringify(inside) === JSON.stringify(outside),
      `${name}：正文外壳内（.md 外）与外壳外的计算样式相同（${JSON.stringify(inside)}）——换行规则不外溢到非对话表格`);
  }
  const shotCode = resolve(screenDir, "06-narrow-code-and-fallback.png");
  await page.screenshot({ path: shotCode, fullPage: true });
  process.stdout.write(`        截图 ${shotCode}\n`);

  // ── [D] 开态等价 ─────────────────────────────────────────────────────────
  console.log("\n[D] 开态等价：基线三条规则原文 + 旧条件类 vs 现行样式");
  let compared = 0;
  let mismatched = 0;
  let legacyIndex = 0;
  for (const sc of SCENARIOS) {
    await page.setContent(pageHtml(sc.appWidth, sc.split, sc.ratio, LEGACY_ON_CSS, " transcript-shell--table-wrap"), { waitUntil: "load" });
    const targets: string[] = sc.split ? ["#pane-primary", "#pane-secondary"] : ["#pane-primary"];
    for (const sel of targets) {
      const legacy = signature(await sample(page, sel));
      const current = currentSignatures[legacyIndex];
      legacyIndex += 1;
      compared += 1;
      if (!sameSignature(legacy, current)) {
        mismatched += 1;
        process.stdout.write(`        不等：${sc.name} ${sel}\n          基线开态 ${JSON.stringify(legacy)}\n          现行样式 ${JSON.stringify(current)}\n`);
      }
    }
  }
  eq(compared, currentSignatures.length, "[D] 对照臂数量与现行采样数量一致");
  eq(mismatched, 0, "[D] 全部量度逐项相等：恒开后的布局 = 原开态布局（五场景 × 各栏，宽度/行数/滚动量全等）");

  // ── [E] 检测器有效性 ─────────────────────────────────────────────────────
  console.log("\n[E] 检测器有效性：注入关闭态样式 / 去掉表头保底");
  await page.setContent(pageHtml(360, false, 0.5, OFF_CSS, ""), { waitUntil: "load" });
  const off = await sample(page, "#pane-primary");
  const urlOverflowOff = off.tables[2].wrapScroll - off.tables[2].wrapClient;
  ok(urlOverflowOff > 1, `关闭态样式下长 URL 表重新横向溢出（${urlOverflowOff}px）——[A] 的无溢出断言能抓到「旧 false / 批量关闭恢复横排」`);
  ok(off.tables[2].td.every((c) => c.overflowWrap === "normal"), "关闭态样式下单元格 overflow-wrap 回到 normal");
  const shotOff = resolve(screenDir, "07-break-off-css-contrast.png");
  await page.locator("#app").screenshot({ path: shotOff });
  process.stdout.write(`        截图 ${shotOff}\n`);

  await page.setContent(pageHtml(360, false, 0.5, NO_MIN_CSS, ""), { waitUntil: "load" });
  const noMin = await sample(page, "#pane-primary");
  const squeezed = noMin.tables[1].th.filter((c) => c.lines > 1);
  ok(squeezed.length > 0, `去掉表头保底后两字表头被挤成多行（${squeezed.map((c) => `${c.text}×${c.lines}行/宽${c.w.toFixed(1)}px`).join("，")}）——[A] 的恒一行断言能抓到「短表头被挤成单字」`);
  eq(noMin.tables[1].minCellPx, 0, "去掉表头保底后计算样式 min-width 为 0px（注入生效）");
} finally {
  await browser.close();
}

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed > 0 ? 1 : 0);
