// Run: tsx src/__tests__/tl2441-visual-rules.test.ts
//
// tl2441: 统一视觉规则——静态守护件（jsdom 无布局引擎；与 tl2437 守护件同
// 构：源码级钉住规则层的结构与消费点，DOM/主题矩阵人工对照与 bench 兜底）。
//
// 守护面（对齐任务书交付范围与验收矩阵）：
//   ① 增量变量层：记录卡配方 token 唯一定义在基础 :root，值全派生自既有
//      语义变量（无裸色值）——主题风格/主题包/自定义覆盖自动跟随，截图
//      固定色混入即检出（反例钉）。
//   ② 落点一（本轮结果摘要）：.completion-report 与同族 .collab-card 消费
//      记录卡配方 token，块内零裸色（同族卡片共用一套配方）。
//   ③ 落点三（信箱动作区）选中态非颜色通道：bucket/state 选中态除 accent
//      色相外必须有字重通道——主题主色接近错误色时选中与失败不得混淆
//      （反例钉：只靠色相区分即红）。
//   ④ 焦点契约：键盘焦点一律可见且走既有 token——.btn / 记录卡 summary /
//      信箱 bucket/state 用 var(--focus-ring)；dock tab 保持 outline accent
//      （tl2437 契约面，两件守护互不破坏）。
//   ⑤ 字重三档纪律（落点面）：规则落点的字重全部走 var(--font-weight-*)，
//      不新增阶梯外散值（560 类树内既有遗留不在此列、不在落点面扩散）。
//   ⑥ 反例混入通道封死：规则 token 禁带 fallback 载荷（var(--record-card-*,
//      #hex) 会绕过 ① 的派生断言走私固定色）。
//   ⑦ 规则文档契约：DESIGN.md「统一视觉规则」章节在案（状态语义表/正反例/
//      检查清单/真实样例），样式入口与文档同源。
import { readFileSync } from "node:fs";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const cssRaw = read("../styles.css");
const design = read("../../DESIGN.md");
const stripComments = (s: string) => s.replace(/\/\*[\s\S]*?\*\//g, "");
const css = stripComments(cssRaw);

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

// 按选择器提取整条规则块（这些落点均为无嵌套的平铺块；selector 需含 `{`
// 以避免前缀歧义，如 `.completion-report {` vs `.completion-report__summary {`）。
function ruleBlock(source: string, selector: string): string {
  const start = source.indexOf(selector);
  if (start < 0) return "";
  const open = source.indexOf("{", start);
  const close = source.indexOf("}", open);
  if (open < 0 || close < 0) return "";
  return source.slice(start, close + 1);
}

console.log("\ntl2441 visual rules: 统一视觉规则静态守护");

// ── ① 增量变量层：记录卡配方唯一定义、全派生 ────────────────────────────
eq((css.match(/--record-card-bg:/g) ?? []).length, 1, "--record-card-bg 全文唯一定义（双真相源钉）");
eq((css.match(/--record-card-border:/g) ?? []).length, 1, "--record-card-border 全文唯一定义");
eq((css.match(/--record-card-fg:/g) ?? []).length, 1, "--record-card-fg 全文唯一定义");
ok(/--record-card-bg:\s*color-mix\(in srgb, var\(--bg-soft\) 72%, var\(--bg-elev\)\);/.test(css),
  "--record-card-bg = bg-soft/bg-elev 派生（值锚定，主题包跟随）");
ok(/--record-card-border:\s*var\(--border-soft\);/.test(css), "--record-card-border = border-soft 派生");
ok(/--record-card-fg:\s*var\(--fg-dim\);/.test(css), "--record-card-fg = fg-dim 派生");
// 出处在案（断点锚同款纪律：无出处注释的 token 不得存在）。
ok(/tl2441 统一视觉规则/.test(cssRaw) && /记录卡配方/.test(cssRaw),
  "规则层出处注释在案（tl2441 + 记录卡配方标记）");
// 值必须是既有语义变量的派生——token 定义值里出现裸色字面量即红（反例钉：
// 截图固定色不得经规则层固化）。
const tokenDefBlock = css.slice(css.indexOf("--record-card-bg:"), css.indexOf("--record-card-fg:") + 60);
ok(!/#[0-9a-fA-F]{3,8}\b|rgba?\(/.test(tokenDefBlock), "规则层 token 定义零裸色（截图固定色禁入）");

// ── ② 落点一：本轮结果摘要 + 同族记录卡消费配方 ──────────────────────────
const report = ruleBlock(css, ".completion-report {");
const collabCard = ruleBlock(css, ".collab-card {");
ok(report.length > 0, "提取 .completion-report 规则块");
ok(collabCard.length > 0, "提取 .collab-card 规则块");
ok(/border: 1px solid var\(--record-card-border\);/.test(report), "completion-report 边框走配方 token");
ok(/background: var\(--record-card-bg\);/.test(report), "completion-report 底色走配方 token");
ok(/color: var\(--record-card-fg\);/.test(report), "completion-report 前景走配方 token");
ok(/border: 1px solid var\(--record-card-border\);/.test(collabCard), "collab-card 边框走配方 token（同族同配方）");
ok(/background: var\(--record-card-bg\);/.test(collabCard), "collab-card 底色走配方 token");
ok(/color: var\(--record-card-fg\);/.test(collabCard), "collab-card 前景走配方 token");
ok(!/#[0-9a-fA-F]{3,8}\b|rgba?\(/.test(report), "completion-report 块零裸色");
ok(!/#[0-9a-fA-F]{3,8}\b|rgba?\(/.test(collabCard), "collab-card 块零裸色");
// 层级样例钉（任务书真实样例：标题=字重强档+正文前景，次要=fg-faint，
// 正文随 --text 阶梯）：
const reportSummary = ruleBlock(css, ".completion-report__summary {");
ok(/font-weight: var\(--font-weight-strong\);/.test(reportSummary), "记录卡标题=字重强档（token）");
ok(/font-size: var\(--text-md\);/.test(reportSummary), "记录卡标题随 --text 阶梯（无散值）");
const reportDt = ruleBlock(css, ".completion-report__row dt {");
ok(/color: var\(--fg-faint\);/.test(reportDt), "记录卡字段标签=次要信息第三级（fg-faint）");

// ── ③ 落点三：信箱选中态非颜色通道 ─────────────────────────────────────────
const onShared = ruleBlock(css, ".collab-inbox-panel__bucket--on,");
ok(onShared.includes(".collab-inbox-panel__state--on"), "提取 bucket/state 选中态共享规则");
ok(/font-weight: var\(--font-weight-medium\);/.test(onShared),
  "选中态字重通道在案（主题主色≈错误色时选中仍可辨——反例钉）");
const onToggle = ruleBlock(css, ".collab-inbox-panel__ordertoggle .collab-inbox-panel__state--on,");
ok(/font-weight: var\(--font-weight-strong\);/.test(onToggle),
  "视图/排序切换选中态字重强档保留（既有先例）");
ok(!/font-weight:\s*\d/.test(onShared), "共享选中态规则无字重散值");

// ── ④ 焦点契约：键盘焦点一律可见、走既有 token ────────────────────────────
const bucketFocus = ruleBlock(css, ".collab-inbox-panel__bucket:focus-visible,");
ok(bucketFocus.includes(".collab-inbox-panel__state:focus-visible"), "信箱筛选/状态钮共享焦点规则");
ok(/outline: none;/.test(bucketFocus) && /box-shadow: var\(--focus-ring\);/.test(bucketFocus),
  "信箱 bucket/state 焦点走 --focus-ring 契约（原仅剩浏览器默认 outline）");
const btnFocus = ruleBlock(css, ".btn:focus-visible {");
ok(/box-shadow: var\(--focus-ring\);/.test(btnFocus), ".btn 焦点环契约保留（回归钉）");
const reportFocus = ruleBlock(css, ".completion-report__summary:focus-visible {");
ok(/box-shadow: var\(--focus-ring\);/.test(reportFocus), "记录卡 summary 焦点环契约保留");
const tabFocus = ruleBlock(css, ".workbench-dock__tab:focus-visible {");
ok(/outline: 2px solid var\(--accent\);/.test(tabFocus) && /outline-offset: -2px;/.test(tabFocus),
  "dock tab 焦点 outline accent 契约保留（tl2437 共存面）");

// ── ⑤ 字重三档纪律（落点面）：不新增阶梯外散值 ────────────────────────────
const tab = ruleBlock(css, ".workbench-dock__tab {");
ok(/font-weight: var\(--font-weight-strong\);/.test(tab),
  "右栏导航 tab 字重走强档 token（原 560 散值归档，不动树内其余 560 遗留）");
ok(!/font-weight:\s*\d/.test(reportSummary + reportDt), "落点一规则块无字重散值");
const cardHead = ruleBlock(css, ".collab-card__head {");
ok(/font-weight: var\(--font-weight-strong\);/.test(cardHead), "协作卡标题字重走 token");

// ── ⑥ 反例混入通道封死：规则 token 禁带 fallback 载荷 ─────────────────────
ok(!/var\(--record-card-[a-z]+,/.test(css), "规则 token 消费零 fallback 载荷（防 #hex 走私）");

// ── ⑦ 规则文档契约：DESIGN.md 与样式入口同源 ──────────────────────────────
ok(/统一视觉规则/.test(design), "DESIGN.md 统一视觉规则章节在案");
ok(/tl2441/.test(design), "章节出处（tl2441）在案");
const statusTable = design.slice(design.indexOf("### 状态语义"));
ok(/选中/.test(statusTable) && /主动作/.test(statusTable) && /待核实/.test(statusTable)
  && /失败/.test(statusTable) && /危险/.test(statusTable),
  "状态语义表五行齐全（选中/主动作/待核实/失败/危险）");
ok(/检查清单/.test(design), "检查清单在案");
ok(/正例|反例/.test(design), "正反例在案");

console.log(`\ntl2441 static guard: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
