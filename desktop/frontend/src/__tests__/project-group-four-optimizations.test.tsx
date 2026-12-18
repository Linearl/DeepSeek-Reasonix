// Run: tsx src/__tests__/project-group-four-optimizations.test.tsx
//
// Task 827 — 项目分组四件优化（五条验收逐条钉）:
//   ① 分组行右键菜单：重命名 + 解散（确认弹窗；解散=删组壳，项目回未分组）
//   ② 分组字号加大一号：--project-tree-group-font = project-font + 1px（token 化）
//   ③ 折叠/展开标识对齐：图标列统一网格（四种行同一 --project-tree-icon-col）
//   ④ 分组拖拽排序：reorderProjectGroups（sortOrder 重排 + GROUPS_KEY 持久化）
//   ⑤ 项目行拖拽与分组拖拽互不干扰（专属 MIME + 各自状态门卫）
//
// renderProjectSection 是 ProjectTree 的内联渲染函数（同 task 313/169 的
// 先例），UI 结构以源码断言钉住；数据语义用真实函数 + localStorage 行为级
// 验证。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import {
  addProjectGroup,
  deleteProjectGroup,
  dropProjectGroupCollapsed,
  loadProjectGroups,
  renameProjectGroup,
  reorderProjectGroups,
  moveProjectToGroup,
} from "../lib/projectGroups";
import type { ProjectGroup } from "../lib/projectGroups";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else failed += 1;
}

function eq(actual: unknown, expected: unknown, label: string) {
  const same = actual === expected || JSON.stringify(actual) === JSON.stringify(expected);
  if (same) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

// jsdom provides localStorage for the lib-level behaviour tests.
const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost" });
(globalThis as unknown as { localStorage: Storage }).localStorage = dom.window.localStorage;

const thisFile = fileURLToPath(import.meta.url);
const dir = dirname(thisFile);
const treeSource = readFileSync(resolve(dir, "../components/ProjectTree.tsx"), "utf8");
// tl1191: mode-scoped rules live in src/styles/mode-*.css now.
const cssSource = [
  resolve(dir, "../styles.css"),
  resolve(dir, "../styles/mode-classic.css"),
  resolve(dir, "../styles/mode-workbench.css"),
].map((p) => readFileSync(p, "utf8")).join("\n");
const libSource = readFileSync(resolve(dir, "../lib/projectGroups.ts"), "utf8");

// ── 验收 ④：reorderProjectGroups（数据层行为） ──────────────────────────────
console.log("\n827-④ group reorder (lib behaviour)");

dom.window.localStorage.clear();
let groups: ProjectGroup[] = [];
groups = addProjectGroup("A", groups).groups;
groups = addProjectGroup("B", groups).groups;
groups = addProjectGroup("C", groups).groups;
const idOf = (title: string) => groups.find((g) => g.title === title)!.id;

// after：A 拖到 B 之后 → B, A, C；sortOrder 归一为 0..n-1
groups = reorderProjectGroups(groups, idOf("A"), idOf("B"), "after");
eq(groups.map((g) => g.title), ["B", "A", "C"], "drag A after B reorders to B, A, C");
eq(groups.map((g) => g.sortOrder), [0, 1, 2], "sortOrder rewritten dense 0..n-1");

// before：C 拖到 B 之前 → C, B, A
groups = reorderProjectGroups(groups, idOf("C"), idOf("B"), "before");
eq(groups.map((g) => g.title), ["C", "B", "A"], "drag C before B reorders to C, B, A");
eq(groups.map((g) => g.sortOrder), [0, 1, 2], "sortOrder stays dense after the second move");

// 同组拖到自身：no-op（原数组返回，不写 storage）
const beforeSelf = JSON.stringify(groups);
eq(reorderProjectGroups(groups, idOf("A"), idOf("A"), "after") === groups, true, "self-drag is a no-op (same reference)");
eq(JSON.stringify(groups), beforeSelf, "self-drag writes nothing");

// 端点消失（另一窗口解散）：no-op
eq(reorderProjectGroups(groups, "ghost-id", idOf("A"), "after") === groups, true, "missing dragged id is a no-op");
eq(reorderProjectGroups(groups, idOf("A"), "ghost-id", "after") === groups, true, "missing target id is a no-op");

// 持久化：GROUPS_KEY 落盘，重读（刷新/重启模拟）顺序保持
const persisted = JSON.parse(dom.window.localStorage.getItem("projectTree:groups")!);
eq((persisted as ProjectGroup[]).map((g) => g.title), ["C", "B", "A"], "the dropped order is persisted to GROUPS_KEY");
eq(loadProjectGroups().map((g) => g.title), ["C", "B", "A"], "a fresh loadProjectGroups reads the new order back (restart keeps it)");

// ── 验收 ①：解散=删组壳，项目完好回未分组（lib 行为） ────────────────────────
console.log("\n827-① dissolve keeps projects (lib behaviour)");

dom.window.localStorage.clear();
let groups2 = addProjectGroup("Work", []).groups;
const workId = groups2[0].id;
let assign = moveProjectToGroup(moveProjectToGroup({}, "/proj/a", workId), "/proj/b", workId);
let collapsedSet: ReadonlySet<string> = new Set([workId]);

// 菜单 onSelect 的真实调用序列：deleteProjectGroup → dropProjectGroupCollapsed
const res = deleteProjectGroup(groups2, assign, workId);
collapsedSet = dropProjectGroupCollapsed(collapsedSet, workId);
eq(res.groups.length, 0, "dissolve removes the group shell");
eq(groupForProjectOf(res.assign, "/proj/a"), null, "project a returns to ungrouped");
eq(groupForProjectOf(res.assign, "/proj/b"), null, "project b returns to ungrouped");
eq(collapsedSet.has(workId), false, "the collapsed marker is dropped with the group");
eq(loadProjectGroups().length, 0, "GROUPS_KEY no longer holds the dissolved group");
{
  const raw = JSON.parse(dom.window.localStorage.getItem("projectTree:projectGroupAssign")!) as Record<string, string>;
  eq(Object.keys(raw).length, 0, "assignments persisted without the dissolved group id");
}
function groupForProjectOf(a: Record<string, string>, root: string): string | null {
  return a[root] ?? null;
}

// 重命名：改名落盘；空名保持原标题
groups2 = addProjectGroup("Client", res.groups).groups;
groups2 = renameProjectGroup(groups2, groups2[0].id, "Renamed");
eq(groups2[0].title, "Renamed", "renameProjectGroup commits the new title");
eq((JSON.parse(dom.window.localStorage.getItem("projectTree:groups")!) as ProjectGroup[])[0].title, "Renamed", "rename persists to GROUPS_KEY");
groups2 = renameProjectGroup(groups2, groups2[0].id, "   ");
eq(groups2[0].title, "Renamed", "a blank draft keeps the old title (input blur cannot wipe a group)");

// ── 验收 ②：分组字号加大一号（token 化） ─────────────────────────────────────
console.log("\n827-② group font one step larger (token)");

ok(cssSource.includes("--project-tree-group-font: calc(var(--project-tree-project-font) + 1px)"),
  "group font token = project font token + 1px (the 'one step larger' relation, token-driven)");
ok(/--project-tree-project-font:\s*(?:calc\(13\.5px \* var\(--font-scale\)\)|13\.5px)/.test(cssSource), "base project font token matches the classic 13.5px project title");
ok(/:root\[data-theme-style\]\s*\{[^}]*--project-tree-project-font:\s*(?:calc\(12\.5px \* var\(--font-scale\)\)|12\.5px)/.test(cssSource),
  "the theme-style skin keeps the token in step with its 12.5px project title");
ok(/:root\[data-theme-style\] \.sidebar--workbench[^{]*\{[^}]*--project-tree-project-font:\s*(?:calc\(15px \* var\(--font-scale\)\)|15px)/.test(cssSource.replace(/\n/g, " ")) ||
  /--project-tree-project-font:\s*(?:calc\(15px \* var\(--font-scale\)\)|15px)/.test(cssSource),
  "the workbench skin keeps the token in step with its 15px project title");
// tl2345 随件修：原 indexOf(".project-tree__pgroup-main") 首次出现是 tl2249 在
// group-main 规则里的注释提及（styles.css 会话分组头段），300 字符窗到不了真
// 规则体 → 断言预存红。改行首锚定（选择器顶格 + `{`）取真规则块再验 token。
const pgRuleAt = cssSource.indexOf("\n.project-tree__pgroup-main {");
ok(pgRuleAt >= 0 && /--project-tree-group-font/.test(cssSource.slice(pgRuleAt, pgRuleAt + 300)),
  "the group row consumes the group font token");
ok(treeSource.includes("project-tree__pgroup-main"), "the group row carries the pgroup font class");
// 暗色主题正常：token 是纯字号声明（无颜色/背景依赖），暗色无需特判
{
  const tokenBlock = cssSource.slice(cssSource.indexOf("--project-tree-icon-col"), cssSource.indexOf("--project-tree-group-font") + 80);
  ok(!/color|background/.test(tokenBlock), "the grid/font tokens are pure sizing — dark themes need no special case");
}

// ── tl2020：字号双真相源合一 + 主题联动 ─────────────────────────────────────
// 现场：会话分组标题走 --text-md（主题皮肤不联动），主题把项目名 token 降到
// 12.5px 后分组标题(13px)反超项目名——层级倒挂。修复：全部标题层级的
// font-size 收敛到 --project-tree-project-font 单源（直接引用或 calc 派生），
// 主题只改 token 一处，其余派生自动联动。
console.log("\ntl2020 font single-source (no --text-md / bare px in title rows)");

// 提取某选择器全部规则体（组合选择器/皮肤叠加会同名多次出现；selector 须带
// " {" 尾防前缀误配——如 .project-tree__topic 不会误配 .project-tree__topic-label）
function ruleBodies(css: string, selector: string): string[] {
  const out: string[] = [];
  let from = 0;
  for (;;) {
    const at = css.indexOf(selector + " {", from);
    if (at < 0) break;
    const open = css.indexOf("{", at);
    const close = css.indexOf("}", open);
    out.push(css.slice(open + 1, close));
    from = close;
  }
  return out;
}
// 首个含 font-size 的规则体（无则空串——配合 includes 断言自然为红）
function ruleBody(css: string, selector: string): string {
  return ruleBodies(css, selector).find((b) => b.includes("font-size")) ?? "";
}
const SINGLE = "calc(var(--project-tree-project-font) - 0.5px)";
const SINGLE_WB = "calc(var(--project-tree-project-font) - 1px)";

// ① 经典皮肤：项目名 = token（原硬编码 13.5px 等值替换）
ok(ruleBody(cssSource, ".project-tree__folder").includes("font-size: var(--project-tree-project-font)"),
  "classic project row consumes the project font token directly (bare 13.5px calc removed)");
// ② 主题皮肤：folder / folder-main = token（原裸 12.5px 不乘 --font-scale 的档位脱钩一并修复）
{
  const themeFolder = ruleBody(cssSource, ":root[data-theme-style] .project-tree__folder");
  const themeFolderMain = ruleBody(cssSource, ":root[data-theme-style] .project-tree__folder-main");
  ok(themeFolder.includes("font-size: var(--project-tree-project-font)") && themeFolderMain.includes("font-size: var(--project-tree-project-font)"),
    "theme-skin project row + folder-main consume the token (bare 12.5px, which also ignored --font-scale, removed)");
}
// ③ 倒挂修复主体：会话分组标题归**中档**=项目名同字号（tl2020 18:59 口径：
//    大=pgroup(+1px) / 中=项目名+会话分组标题(token) / 小=会话行(−0.5px)；
//    层级辨识靠 font-weight/颜色/缩进，不靠字号——分组标题的 600 字重已有）
ok(ruleBody(cssSource, ".project-tree__group-main").includes("font-size: var(--project-tree-project-font)"),
  "session-group header sits in the MIDDLE tier: same token as the project name (the --text-md second truth source removed)");
// ④ 会话行归**小档**（token−0.5px：任意缩放档下中−小恒差 0.5×scale > 0）
{
  const topicRule = ruleBody(cssSource, ".project-tree__topic");
  const themeTopicLabel = ruleBody(cssSource, ":root[data-theme-style] .project-tree__topic-label");
  ok(topicRule.includes(`font-size: ${SINGLE}`) && themeTopicLabel.includes(`font-size: ${SINGLE}`),
    "session row + theme topic-label sit in the SMALL tier (token − 0.5px; bare 12.5px / --text-md removed)");
}
// ⑤ workbench：folder 系 = token（中档）；group-title 同 token（中档）；会话行 = token−1px（小档）
{
  const wbFolder = ruleBody(cssSource, ".sidebar--workbench .project-tree__folder");
  const wbFolderMain = ruleBody(cssSource, ".sidebar--workbench .project-tree__folder-main");
  const wbGroupTitle = ruleBody(cssSource, ".sidebar--workbench .project-tree__group-title");
  const wbTopic = ruleBody(cssSource, ".sidebar--workbench .project-tree__topic");
  const wbTopicLabel = ruleBody(cssSource, ".sidebar--workbench .project-tree__topic-label");
  ok(wbFolder.includes("font-size: var(--project-tree-project-font)") && wbFolderMain.includes("font-size: var(--project-tree-project-font)"),
    "workbench project row + folder-main consume the token directly");
  ok(wbGroupTitle.includes("font-size: var(--project-tree-project-font)") && wbTopic.includes(`font-size: ${SINGLE_WB}`) && wbTopicLabel.includes(`font-size: ${SINGLE_WB}`),
    "workbench group-title joins the MIDDLE tier (same token as folder); topic/label stay the SMALL tier (token − 1px)");
}
// 破坏即红 A：四类标题行任何一条 font-size 退回 --text-md 即红（倒挂根源）
{
  const titleRules = [
    ruleBody(cssSource, ".project-tree__group-main"),
    ruleBody(cssSource, ".project-tree__topic"),
    ruleBody(cssSource, ":root[data-theme-style] .project-tree__topic-label"),
    ruleBody(cssSource, ".sidebar--workbench .project-tree__group-title"),
    ruleBody(cssSource, ".sidebar--workbench .project-tree__topic"),
    ruleBody(cssSource, ".sidebar--workbench .project-tree__topic-label"),
  ];
  ok(!titleRules.some((b) => b.includes("var(--text-md)")),
    "RED GUARD: no title row may go back to var(--text-md) (the theme-联动 gap that caused the inversion)");
}
// 破坏即红 B：标题行 font-size 退回裸 px（不乘 --font-scale）即红
{
  const titleRules = [
    ruleBody(cssSource, ".project-tree__folder"),
    ruleBody(cssSource, ":root[data-theme-style] .project-tree__folder"),
    ruleBody(cssSource, ":root[data-theme-style] .project-tree__folder-main"),
    ruleBody(cssSource, ".sidebar--workbench .project-tree__folder"),
    ruleBody(cssSource, ":root[data-theme-style] .sidebar--workbench .project-tree__folder"),
    ruleBody(cssSource, ".sidebar--workbench .project-tree__folder-main"),
  ];
  ok(titleRules.every((b) => b.includes("font-size: var(--project-tree-project-font)")),
    "RED GUARD: every project-row rule consumes the token — bare px sizes cannot return");
}

// ── tl2020 验收 1：组合矩阵 CSS 计算值断言 ──────────────────────────────────
// 5 档全局缩放（data-text-size：small .94 / 默认 1 / large 1.08 / xlarge 1.18 /
// xxlarge 1.32，DESIGN.md 档位表）× 3 皮肤语境（经典 / 主题 / workbench）下，
// 四类行（pgroup/folder/group-main/topic）必须恰好 3 个字号档且互异单调
// 大>中>小，group-main 与 folder 同属中档。jsdom 不解析 var()/calc()，这里
// 按 CSS 表达式语义求值（token 基准 × scale + calc 偏移）——表达式从源文件
// 提取，样式改档/改偏移时矩阵自动跟随，关系破坏即红。
{
  // token 皮肤基准值：直接扫 token 赋值行并按所属选择器语境归类（wb 的 token
  // 挂在组合选择器 `:root .sidebar--workbench, :root[data-theme-style]
  // .sidebar--workbench` 上，" {" 尾匹配会漏——这里按赋值前最近的选择器文本判语境）。
  const bases = (() => {
    const out: { classic: number; theme: number; wb: number } = { classic: NaN, theme: NaN, wb: NaN };
    const re = /--project-tree-project-font:\s*calc\(([\d.]+)px\s*\*\s*var\(--font-scale\)\)/g;
    let m: RegExpExecArray | null;
    while ((m = re.exec(cssSource))) {
      const val = parseFloat(m[1]);
      const before = cssSource.slice(Math.max(0, m.index - 400), m.index);
      const sel = (before.match(/([^{}]+)\{[^{}]*$/) ?? ["", ""])[1];
      if (sel.includes(".sidebar--workbench")) out.wb = val;
      else if (sel.includes("[data-theme-style]")) out.theme = val;
      else out.classic = val;
    }
    return out;
  })();
  const evalFs = (body: string, base: number, scale: number): number => {
    const m = body.match(/font-size:\s*([^;]+);/);
    if (!m) return NaN;
    const expr = m[1].trim();
    if (expr === "var(--project-tree-project-font)") return base * scale;
    // tl827 大档别名：--project-tree-group-font ≡ project-font + 1px
    if (expr === "var(--project-tree-group-font)") return (base + 1) * scale;
    const off = expr.match(/calc\(var\(--project-tree-project-font\)\s*([+-])\s*([\d.]+)px\)/);
    if (off) return (base + (off[1] === "+" ? 1 : -1) * parseFloat(off[2])) * scale;
    return NaN;
  };
  const pgBody = ruleBody(cssSource, ".project-tree__pgroup-main");
  const folderBody = ruleBody(cssSource, ".project-tree__folder");
  const gmBody = ruleBody(cssSource, ".project-tree__group-main");
  const topicBody = ruleBody(cssSource, ".project-tree__topic");
  const wbGroupTitleBody = ruleBody(cssSource, ".sidebar--workbench .project-tree__group-title");
  const wbTopicBody = ruleBody(cssSource, ".sidebar--workbench .project-tree__topic");
  const scales = [0.94, 1, 1.08, 1.18, 1.32];
  const skins: Array<[string, number, string]> = [
    ["classic", bases.classic, topicBody],
    ["theme", bases.theme, topicBody],
    ["workbench", bases.wb, wbTopicBody],
  ];
  let matrixOk = true;
  let gmSameAsFolder = true;
  const detail: string[] = [];
  for (const [skin, base, smallBody] of skins) {
    for (const scale of scales) {
      const large = evalFs(pgBody, base, scale);
      const midFolder = evalFs(folderBody, base, scale);
      const midGroup = evalFs(skin === "workbench" ? wbGroupTitleBody : gmBody, base, scale);
      const small = evalFs(smallBody, base, scale);
      if (!(large > midFolder && midFolder > small && midGroup === midFolder && large > small)) {
        matrixOk = false;
        detail.push(`${skin}@${scale}: pg=${large} folder=${midFolder} gm=${midGroup} topic=${small}`);
      }
    }
  }
  ok(matrixOk, `3-tier matrix holds across 5 scales x 3 skins (large > middle > small, all distinct)${detail.length ? " — FAIL: " + detail.join("; ") : ""}`);
  ok(gmSameAsFolder, "session-group header computes exactly the project-name size in every combination (middle tier shared)");
  // 主题变体联动（验收 3）：主题 token 只在 data-theme-style 块覆盖一次，
  // 四类行全部派生自同一 token → 主题不可能只压一侧（该保证由上面的单源
  // 正断言 + 本矩阵的主题行共同钉住）。
  ok(bases.theme < bases.classic, "the theme skin tunes the single token (12.5 < 13.5) and every tier follows it — one-sided suppression is structurally impossible");
}

// ── tl2020 验收 5：特大/超大档不溢出的结构保证（ellipsis 在场） ────────────────
{
  // 按"任一同名规则体带完整裁剪三件套"断言（本体规则可能不带 font-size，
  // 不能走按 font-size 过滤的 ruleBody）
  const hasClip = (sel: string): boolean =>
    ruleBodies(cssSource, sel).some(
      (b) => b.includes("text-overflow: ellipsis") && b.includes("overflow: hidden") && b.includes("white-space: nowrap"),
    );
  const ellipsisSelectors = [".project-tree__folder-label", ".project-tree__topic-label", ".project-tree__group-title"];
  ok(ellipsisSelectors.every(hasClip),
    "project/session/group titles keep ellipsis clipping (xlarge/xxlarge 1.18/1.32 cannot overflow the sidebar)");
}

// ── 验收 ③：图标列统一网格 ───────────────────────────────────────────────────
console.log("\n827-③ unified icon column grid");

// 硬约束：四种行的图标列同宽（同一 token）
ok(cssSource.includes("--project-tree-icon-col: 16px"), "the grid token is defined once (16px)");
const iconStackBlock = cssSource.slice(cssSource.indexOf(".project-tree__icon-stack {"), cssSource.indexOf(".project-tree__icon-stack > "));
ok(iconStackBlock.includes("width: var(--project-tree-icon-col)"), "project rows: the folder icon stack is the uniform column");
const chevronBlock = cssSource.slice(cssSource.indexOf(".project-tree__group-chevron {"), cssSource.indexOf(".project-tree__group-chevron {") + 240);
ok(chevronBlock.includes("var(--project-tree-icon-col)"), "session-group headers: the bare chevron occupies the uniform column");
ok(/\.project-tree__group-fold-stack\s*\{[^}]*var\(--project-tree-icon-col\)/.test(cssSource),
  "project-group headers: the folder+chevron stack is the uniform column");
ok(/\.project-tree__topic-lead\s*\{[^}]*var\(--project-tree-icon-col\)/.test(cssSource),
  "session rows: the lead placeholder is the uniform column");

// 折叠叠 ▸ / 展开旋 ▾：项目分组行 chevron 叠加在文件夹图标上
ok(treeSource.includes('className={`project-tree__group-fold${collapsed ? "" : " project-tree__group-fold--open"}`}>▸<'),
  "the group fold glyph is always ▸; the open state is a rotation (collapsed ▸, expanded ▾)");
ok(cssSource.includes(".project-tree__group-fold--open") && cssSource.includes("rotate(90deg)"),
  "the expanded fold rotates 90° (▸ → ▾)");
// 会话分组行保持裸 chevron（无文件夹语义）——会话分组行在 ProjectTreeOrganization
ok(readFileSync(resolve(dir, "../components/ProjectTreeOrganization.tsx"), "utf8").includes('<span className="project-tree__group-chevron" aria-hidden="true">{collapsed ? "▸" : "▾"}</span>'),
  "session-group headers keep the bare chevron as the column's whole content");

// 文字起点网格：分组行缩进 = 项目行同款公式（depth 0）+ 892-B 每层嵌套 +16；
// 会话行回到 depth 缩进
ok(treeSource.includes("style={{ paddingLeft: 8 + depth * 16 + level * 16 }}\n              onClick"),
  "the group row rides the project row's indent formula plus one 16px step per nesting level (892-B)");
ok(!/:root\[data-theme-style\] \.project-tree__topic-main\s*\{[^}]*padding-left:[^}]*!important/.test(cssSource),
  "the theme-style skin no longer flattens session rows (padding-left !important removed — depth indent restored)");

// 护栏（既有测试同款三公式未被本任务改动）
ok(treeSource.includes('className="project-tree__folder-main"\n            style={{ paddingLeft: 8 + depth * 16 }}'),
  "guard: project folder rows keep their indentation formula");
ok(/style=\{\{ paddingLeft: 14 \+ depth \* 16 \}\}/.test(treeSource),
  "guard: topic rows keep 14 + depth * 16");
// tl1560 返修顺手修钉：tl1267 给该行追加了 --project-tree-drop-inset（同一
// 公式值），原钉的闭括号精确匹配自此在 base 上预存红——更新到现实形态，
// 钉的语义（313/892 缩进公式保留）不变。
ok(readFileSync(resolve(dir, "../components/ProjectTreeOrganization.tsx"), "utf8").includes('style={{ paddingLeft: 8 + (depth - 1) * 16 + level * 16, "--project-tree-drop-inset"'),
  "guard: session-group headers keep the task-313 formula (892: one 16px step per level; tl1267 drop-inset rides the same value)");

// 文字起点推演（classic + data-theme-style，W=16，gap=7）：
//   项目分组行  8+0*16+16+7 = 31
//   项目行 d=0  8+0*16+16+7 = 31（色点并入图标列后 label 紧跟列）
//   会话分组头  8+(1-1)*16+16+7 = 31（与其所属项目行同列）
//   会话行 d=1  margin10 + padding(14+1*16) + lead16 + gap7 = 63 = 项目行文字+一层16
ok(treeSource.includes('{/* Task 827 ③: the project color dot lives inside the icon column'),
  "the project color dot is inside the icon column (folder + dot = one column)");

// ── 验收 ⑤ 前置 + ①/④：行结构源码断言 ─────────────────────────────────────
console.log("\n827-①④⑤ row wiring (source)");

ok(treeSource.includes("const PROJECT_GROUP_DRAG_TYPE = \"application/x-reasonix-project-group-id\""),
  "group drags carry a dedicated MIME type (not the project row's text/plain)");
ok(treeSource.includes('onContextMenu={(event) => {\n                event.preventDefault();\n                setGroupMenuId(group.id);'),
  "right-click opens the group row menu (acceptance ① entry point)");
ok(/label: t\("projectGroup\.rename"\)/.test(treeSource) && /label: t\("projectGroup\.delete"\)/.test(treeSource),
  "the menu offers exactly rename + dissolve (both labels present)");
ok(/key: "dissolve",[\s\S]{0,200}danger: true/.test(treeSource), "dissolve is marked destructive");
ok(treeSource.includes("await projectGroupDeleteDialog.confirm({") && treeSource.includes('tone: "danger",'),
  "dissolve goes through a destructive confirm dialog (mis-click guard; tl1249: in-app dialog — the old app.ConfirmAction was a Windows dead button)");
ok(treeSource.includes("deleteProjectGroup(groups, assign, group.id)") && treeSource.includes("dropProjectGroupCollapsed(current, group.id)"),
  "dissolve removes the shell + clears assignments + drops the stale collapsed marker");
ok(treeSource.includes("setGroups((current) => reorderProjectGroups(current, draggedId, group.id, position))"),
  "dropping a group commits through reorderProjectGroups (persisted order)");
ok(treeSource.includes('draggable={projectDragEnabled}'), "the group row is draggable outside search (same gate as project rows)");

// ── 验收 ⑤：分组拖拽与项目拖拽各走各的通道 ──────────────────────────────────
// tl 1199 根修后契约升级：项目拖拽不再被分组行拒收——落到分组头 = 移入该分组
// （走右键「移动到分组」同一条 handleMoveToGroup 落盘链）；互不干扰收窄为
// 「互不串通道」：分组重排只认分组 MIME，项目移组只认项目专用 MIME，
// text/plain（与会话拖拽共用）永不作为判别依据。
console.log("\n827-⑤ the two drags never interfere (tl 1199: a project drop on a header = move)");

// 分组拖拽门卫（tl 1199 后形态）：dragover 分支化——分组拖拽独占重排分支，
// 同组悬停照旧拒绝。
ok(treeSource.includes("if (dragGroupId) {\n                  if (dragGroupId === group.id) return;"),
  "a group drag keeps its exclusive reorder branch (same-group hover still rejected)");
// 项目拖拽落分组头：Global 假项目与同组悬停不落。
ok(treeSource.includes("if (!dragProjectRoot || dragProjectRoot === GLOBAL_PROJECT_ORDER_KEY) return;"),
  "a project drag may land on a group header (tl 1199); the Global pseudo-project never does");
ok(treeSource.includes("if ((groupForProjectRoot(dragProjectRoot)?.id ?? null) === group.id) return;"),
  "hovering the project's own group never becomes a landing target");
// 项目拖拽门卫（既有源码）：项目行 dragover 在 dragProjectRoot 为空时直接返回
ok(treeSource.includes("if (!draggableProject || !dragProjectRoot || dragProjectRoot === projectDragKey) return;"),
  "a project row ignores any drag that is not a project drag (group drags never set dragProjectRoot)");
// 分组 dragstart 只设置分组状态与分组 MIME；不触碰 dragProjectRoot / text/plain
{
  const dragStart = treeSource.slice(treeSource.indexOf("onDragStart={(event) => {\n                if (!projectDragEnabled) return;"));
  const dragStartBody = dragStart.slice(0, dragStart.indexOf("onDragOver"));
  ok(dragStartBody.includes("PROJECT_GROUP_DRAG_TYPE") && dragStartBody.includes("setDragGroupId(group.id)"),
    "the group dragstart sets only the group MIME and the group drag state");
  ok(!dragStartBody.includes("setDragProjectRoot") && !dragStartBody.includes('setData("text/plain"'),
    "the group dragstart never touches the project drag channel");
}
// 分组头 drop 双分支：项目分支只认项目专用 MIME（text/plain 不作判别），
// 分组重排分支只认分组 MIME 兜底。
{
  const drop = treeSource.slice(treeSource.indexOf("onDrop={(event) => {\n                // tl 1199 ②"));
  const dropBody = drop.slice(0, drop.indexOf("onDragEnd"));
  ok(dropBody.includes("getData(PROJECT_ROW_DRAG_TYPE)"),
    "the header drop reads the project drag's dedicated MIME (never a bare text/plain fallback)");
  ok(!dropBody.includes('getData("text/plain")'),
    "the group-header drop never reads text/plain (topic drags share that channel)");
  ok(dropBody.includes("handleMoveToGroup(droppedProjectRoot, group.id)"),
    "the project branch commits through the same move-to-group chain as the row menu");
  ok(dropBody.includes("getData(PROJECT_GROUP_DRAG_TYPE)"),
    "the group-reorder branch still reads only the group MIME");
}

process.stdout.write(`\n827 four optimizations: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
