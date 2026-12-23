// Run: tsx src/__tests__/tl2437-rail-labels-css.test.ts
//
// tl2437: 右侧栏窄宽度下保留八个入口完整标签——静态守护件（jsdom 无布局引擎，
// DOM 级宽度矩阵/三语/反例复现见 bench/tl2437-rail-labels.mjs）。
//
// 守护面（对齐任务书验收矩阵）：
//   ① 窄档双层存在（base + theme @container ≤304px）：svg 折叠、衬距 11→6、
//      图文 gap 归零、高度随开、label 允许换行、count 徽标隐藏
//   ② 断点锚：304 = 两层全图文下限 min(base 305, theme 308) - 1，无中间截断带
//   ③ 窄档内反例形态静态排除：label 不得 display:none（tl2090 icon-only 死灰
//      复燃钉）、不得缩字号辨认、格子契约仍 25%（tl2090b 等分钉延续）
//   ④ App.tsx 结构钉：subagents tab aria-label/title 恒全名、可视 label 纯功
//      能名、数量走独立 __tab-count 徽标（aria-hidden）
//   ⑤ 数量可查性：SubagentsDockPanel 面板标题「已结束 · N」源码钉 + subagent
//      sTabLabel 格式化 SSOT 保留
//   ⑥ 键盘焦点可见：workbench-dock__tab:focus-visible outline 钉
//   ⑦ 三语互等：八个入口键 zh/zh-TW/en 键集合一致（文案差异合法、键不得缺）
import { readFileSync } from "node:fs";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const css = read("../styles.css");
const app = read("../App.tsx");
const subagentsPanel = read("../components/SubagentsDockPanel.tsx");
const subagentDirectory = read("../lib/subagentDirectory.ts");
const stripComments = (s: string) => s.replace(/\/\*[\s\S]*?\*\//g, "");
const cssRules = stripComments(css);

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  ok  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(Object.is(actual, expected), `${label} (actual=${String(actual)}, expected=${String(expected)})`);
}

console.log("\ntl2437 rail labels: 窄栏完整标签静态守护");

// ── ① 窄档双层存在 ──────────────────────────────────────────────────────────
// 容器内块按 @container (max-width: 304px) {...} 整段提取。
const narrowBlocks = [...cssRules.matchAll(/@container \(max-width: 304px\) \{([\s\S]*?)\n\}/g)].map((m) => m[0]);
eq(narrowBlocks.length, 2, "窄档 @container ≤304px 恰好两段（base + theme 复述）");

const narrowBody = narrowBlocks.join("\n");
ok(/\.workbench-dock__tabs--wrap \.workbench-dock__tab svg \{\s*\n\s*display: none;/.test(narrowBody),
  "base 窄档: svg 装饰图标折叠（display:none）");
ok(/:root\[data-theme-style\] \.workbench-dock__tabs--wrap \.workbench-dock__tab svg \{\s*\n\s*display: none;/.test(narrowBody),
  "theme 窄档: svg 折叠复述（缺这层 themed 构建下 0-3-0 压过 base，窄档不生效）");
eq((narrowBody.match(/padding-left: 6px/g) ?? []).length, 2, "窄档衬距 11→6 双层各一处");
eq((narrowBody.match(/^\s+gap: 0;$/gm) ?? []).length, 2, "窄档图文 gap 归零双层各一处");
eq((narrowBody.match(/\.workbench-dock__tab-count \{\s*\n\s*display: none;/g) ?? []).length, 2,
  "窄档 count 徽标隐藏双层各一处（数量移面板标题+可访问名）");

// ── ①b wrap 全域换行降级域（三档共用，tl2437 补） ─────────────────────────
// zh 两字各档单行放得下（26 ≤ 40.5/29/27.5）换行永不触发；EN 长词各档从
// ellipsis 截断升级为完整换行。必须在 label 恢复块之后（theme label 规则与
// 恢复块同选择器同特异性，源序取胜——放前面会被 nowrap 压回，EN@320 实测
// 根因）。
const globalBody = cssRules.slice(cssRules.indexOf(":root[data-theme-style] .workbench-dock__tabs--wrap .workbench-dock__tab-label {"));
const globalSegment = globalBody.slice(0, globalBody.indexOf(".app--classic .workbench-dock__tab + .workbench-dock__tab"));
ok((globalSegment.match(/white-space: normal/g) ?? []).length === 2, "全域换行段 label normal 双层各一处");
ok((globalSegment.match(/overflow-wrap: anywhere/g) ?? []).length === 2, "全域换行段 anywhere 双层（换行稳定、行数不设限）");
ok((globalSegment.match(/align-items: stretch/g) ?? []).length === 2, "全域换行段 stretch 双层（换行参差防错落）");
ok(/height: auto;\s*\n\s*min-height: 24px;/.test(globalSegment) && /height: auto;\s*\n\s*min-height: 27px;/.test(globalSegment),
  "全域换行段 tab 高度随开双层（min-height 各保原值 24/27）");
// theme 窄档必须在 label 恢复块之后（同特异性源序取胜 nowrap→normal）。
const themeLabelRestore = cssRules.indexOf(":root[data-theme-style] .workbench-dock__tabs--wrap .workbench-dock__tab-label {");
const globalLabel = cssRules.indexOf(":root[data-theme-style] .workbench-dock__tabs--wrap .workbench-dock__tab-label {", themeLabelRestore + 1);
ok(themeLabelRestore >= 0 && globalLabel > themeLabelRestore,
  "全域换行段 theme label 规则源序在恢复块之后（white-space normal 压过 nowrap）");

// ── ② 断点锚 ────────────────────────────────────────────────────────────────
ok(/断点 304=两层全图文/.test(css) && /min\(base 305, theme 308\)-1/.test(css),
  "断点 304 锚注释在案（两层全图文下限推导，无实测依据不得漂移）");

// ── ③ 反例形态静态排除 ──────────────────────────────────────────────────────
ok(!/display: none/.test(narrowBody.split(".workbench-dock__tab-label")[0].split(".workbench-dock__tab-count")[0].replace(/svg \{\s*\n\s*display: none;/g, "")) ||
  !narrowBlocks.some((b) => /tab-label[^{]*\{[^}]*display:\s*none/.test(b)),
  "窄档 label 永不 display:none（tl2090 icon-only 死灰复燃钉）");
// 缩字号辨认禁令：窄档段内 label/tab 规则不得声明 font-size。
ok(!narrowBlocks.some((b) => /font-size/.test(b)), "窄档不缩字号辨认（font-size 声明禁止）");
// 格子契约：窄档块 flex-basis 仍是 25% 等（tl2090b 等分钉延续到窄档块）。
const narrowTabBlocks = narrowBody.match(/\.(?:workbench-dock__tabs--wrap )+\.workbench-dock__tab \{[^}]*\}/g) ?? [];
const narrowTabBases = narrowTabBlocks.map((b) => b.match(/flex: 0 0 calc\(([^)]+)\)/)?.[1] ?? "").filter(Boolean);
eq(narrowTabBases.length, 2, "窄档 tab 块双层均声明 flex-basis（tl2090b 等分守护形式延续）");
ok(narrowTabBases.every((b) => b.startsWith("25%")), `窄档格子仍 25%（4+4 契约不动；got ${JSON.stringify(narrowTabBases)}）`);
// 窄档规则全部在 max-304 容器内——305-607 全图文带与 ≥608 单行档不得被污染
// （全文件唯一两处 max-304 容器，608 容器原样）。
eq((cssRules.match(/@container \(max-width: 304px\)/g) ?? []).length, 2, "max-304 容器查询全文件恰好两处（无裸规则泄漏）");
ok(/@container \(min-width: 608px\)/.test(cssRules), "608 单行档断点原样保留");
ok(/flex: 0 0 calc\(25% - 2\.5px\)/.test(cssRules) && /flex: 0 0 calc\(25% - 3\.5px\)/.test(cssRules),
  "305-607 全图文 4+4 双层 quarter 原样保留");

// 305-607 与 ≥608 的长译文换行由全域段统一承载（无容器分段）——mid 段不再
// 存在，防「分段漂移」（608 校准锚档也被全域覆盖，EN 换行降级、zh 永不触发）。
eq((cssRules.match(/@container \(min-width: 305px\)/g) ?? []).length, 0, "无 mid 分段容器（换行降级全域化，无分段漂移面）");
// 反例基线（破坏即红）：窄档 svg 折叠/换行规则任一被还原时上面 ① 的断言即红；
// icon-only（label 隐藏）或缩字号新形态出现时 ③ 的禁令即红——断言对象就是
// 任务书反例本体。

// ── ④ App.tsx 结构钉 ────────────────────────────────────────────────────────
const tabRegion = app.slice(app.indexOf("Task 495: subagent directory tab"), app.indexOf("workbench-dock__body"));
ok(/aria-label=\{subagentsTabLabel\(t\("workspace\.subagentsTab"\), subagentDirectory\.ended\.length\)\}/.test(tabRegion),
  "subagents tab aria-label 恒全名（含已结束数量，不随 todoSidebarEnabled 缺省）");
ok(/title=\{todoSidebarEnabled \? subagentsTabLabel\(t\("workspace\.subagentsTab"\), subagentDirectory\.ended\.length\) : undefined\}/.test(tabRegion),
  "subagents tab title 悬浮提示全名保留");
ok(/<span className="workbench-dock__tab-label">\{t\("workspace\.subagentsTab"\)\}<\/span>/.test(tabRegion),
  "可视 label 收敛为纯功能名（数量不再并串——246 下整串连文字一起截）");
ok(/<span className="workbench-dock__tab-count" aria-hidden="true">\{subagentDirectory\.ended\.length\}<\/span>/.test(tabRegion),
  "数量走独立 __tab-count 徽标（aria-hidden 防读屏重复）");

// ── ⑤ 数量可查性 ────────────────────────────────────────────────────────────
ok(subagentsPanel.includes('{t("subagentPanel.ended")} · {ended.length}'),
  "面板标题「已结束 · N」源码钉（窄档数量的可见承载）");
ok(/export function subagentsTabLabel\(base: string, endedCount: number\): string \{\s*\n\s*return endedCount > 0 \? `\$\{base\} · \$\{endedCount\}` : base;/.test(subagentDirectory),
  "subagentsTabLabel 格式化 SSOT 保留（aria-label/title 全名的唯一来源）");

// ── ⑥ 键盘焦点可见 ─────────────────────────────────────────────────────────
ok(/\.workbench-dock__tab:focus-visible \{\s*\n\s*outline: 2px solid var\(--accent\);\s*\n\s*outline-offset: -2px;/.test(cssRules),
  "dock tab 键盘焦点环（accent token，随主题）");

// ── ⑦ 三语互等（八入口键集合一致） ─────────────────────────────────────────
const ENTRY_KEYS = [
  "rightDock.overview",
  "workspace.filesTab",
  "workspace.changedTab",
  "rightDock.remote",
  "workspace.todosTab",
  "workspace.artifactsTab",
  "workspace.referencesTab",
  "workspace.subagentsTab",
] as const;
const localeSources: Array<[string, string]> = [
  ["zh", read("../locales/zh.ts")],
  ["zh-TW", read("../locales/zh-TW.ts")],
  ["en", read("../locales/en.ts")],
];
for (const [name, source] of localeSources) {
  const missing = ENTRY_KEYS.filter((key) => !new RegExp(`"${key}":`).test(source));
  eq(missing.length, 0, `${name}: 八入口键零缺失（${missing.length ? missing.join(",") : "全部在案"}）`);
}
// 重点区分待办与任务（验收矩阵第一行）：zh/zh-TW 两键文案不得相同。
const zhTodos = zhEntry(read("../locales/zh.ts"), "workspace.todosTab");
const zhSubagents = zhEntry(read("../locales/zh.ts"), "workspace.subagentsTab");
ok(zhTodos.length === 2 && zhSubagents.length === 2 && zhTodos !== zhSubagents,
  `zh「待办」vs「任务」两字可辨（got ${zhTodos}/${zhSubagents}）`);
const twTodos = zhEntry(read("../locales/zh-TW.ts"), "workspace.todosTab");
const twSubagents = zhEntry(read("../locales/zh-TW.ts"), "workspace.subagentsTab");
ok(twTodos !== twSubagents, `zh-TW 待办/任務可辨（got ${twTodos}/${twSubagents}）`);

function zhEntry(source: string, key: string): string {
  return source.match(new RegExp(`"${key}": "([^"]+)"`))?.[1] ?? "";
}

console.log(`\ntl2437 static guard: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
