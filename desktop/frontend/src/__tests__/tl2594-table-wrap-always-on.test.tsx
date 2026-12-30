// Run: node scripts/tsx-test.mjs src/__tests__/tl2594-table-wrap-always-on.test.tsx
//
// tl2594（宪法 D13 判据一·稳定功能强制常开）：实验室「表格按栏宽换行」开关
// 退役——对话表格恒按栏宽换行，关闭分支、开关订阅、专用条件类、配置键、
// 桥接、视图字段、实验室行、档位登记、三语文案一并清账。
//
// 规矩：「强制常开必须留护栏，光删分支不算完成」。本文件是常驻护栏，分七段：
//  [1] 样式作用域：换行三规则挂在正文外壳 .transcript-shell 作用域下（不再是
//      条件类），短表头保底、数据格不撑宽、兜底横滚容器保留、非对话 .md 不外溢。
//  [2] 关闭分支清零：Transcript.tsx 不再读 labFlags、不再拼条件类。
//  [3] DOM 级恒开（真实 Transcript 挂载）：无论 labFlags 快照怎么写（缺省 /
//      残留旧值 false / true），外壳类名恒为 transcript-shell。
//  [4] 退役清账：前端各面（桥接/模拟/类型/布局双源/灯键/档位/labFlags/App/
//      实验室卡）代码面零引用。
//  [5] 三语负钉：文案键三语同删（zh / en / zh-TW）。
//  [6] 相邻项保持原样：「发送目标下拉框」「平滑跟随」「对话权限下拉框」等
//      同卡成员与三语键原样在册；视图布局卡灯键 10 → 9。
//  [7] 实验室无旧入口 / 搜索无结果 / 计数不虚高。
//  [8] 守门自证：扫描器确实读到了目标文件，且能在阳性样本上命中（防假阴性）。
//
// 真实布局（宽度、溢出、折行）由 tl2594-table-wrap-layout-browser.test.ts 在
// 真实浏览器里验收；jsdom 无表格布局引擎，本文件不假装测宽度。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { createTranscriptHarness, type TranscriptHarness } from "./transcript-dom-harness";
import { LAB_LAYOUT_DEFAULT_DATA } from "../lab/labLayoutDefault";
import { findLabEntry, findLabEntryIdByQuery, resolveLabLayout } from "../lab/labLayout";
import { LAB_LAYOUT_FOR_SEARCH, LAB_PANE_IDS } from "../lab/labPaneRegistry";
import { preloadLocale, tFor } from "../lib/i18n";
import type { Item } from "../lib/useController";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const match = Object.is(actual, expected);
  if (!match) process.stdout.write(`        expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
  ok(match, label);
}

const here = fileURLToPath(new URL(".", import.meta.url));
const srcRoot = `${here}../`;
const read = (rel: string) => readFileSync(`${srcRoot}${rel}`, "utf8");

/** 剥块注释（CSS 的 /*…*\/ 与 TS 的同形）。 */
const stripBlockComments = (text: string) => text.replace(/\/\*[\s\S]*?\*\//g, "");
/** 剥行注释：只认「行首（可缩进）//」，不会误伤字符串里的 https://。 */
const stripLineComments = (text: string) => text.replace(/^[ \t]*\/\/.*$/gm, "");
/** 代码面：TS/TSX 剥块注释与行注释。 */
const tsCode = (text: string) => stripLineComments(stripBlockComments(text));
/** 代码面：YAML 剥行首 # 注释。 */
const yamlCode = (text: string) => text.replace(/^[ \t]*#.*$/gm, "");

/** CSS 规则块：选择器按逗号拆分后精确等于 selector 的所有声明块。 */
function blocksWithSelector(styles: string, selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(styles)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

const RETIRED_MARKERS = ["tableWrap", "TableWrap", "table_wrap", "table-wrap"];

type LabLayoutLike = { groups: Array<{ entries: Array<{ id: string; members?: Array<{ id: string }> }> }> };
const viewLayoutMemberIds = (data: LabLayoutLike) =>
  data.groups.flatMap((g) => g.entries).find((e) => e.id === "viewLayout")?.members?.map((m) => m.id) ?? [];

console.log("\ntl2594 表格按栏宽换行恒开（开关退役护栏）");

// ── [1] 样式作用域 ────────────────────────────────────────────────────────
{
  console.log("\n[1] 样式作用域：换行规则挂在正文外壳作用域");
  const stylesRaw = read("styles.css");
  const styles = stripBlockComments(stylesRaw);

  const wrapTable = blocksWithSelector(styles, ".transcript-shell .md-table-scroll > table")
    .filter((b) => /(?:^|;)\s*width:\s*100%/.test(b));
  ok(wrapTable.length === 1, "换行态表格占满栏宽：`.transcript-shell .md-table-scroll > table { width: 100% }` 恰一处");

  const wrapTh = blocksWithSelector(styles, ".transcript-shell .md th").filter((b) => /overflow-wrap:\s*anywhere/.test(b));
  const wrapTd = blocksWithSelector(styles, ".transcript-shell .md td").filter((b) => /overflow-wrap:\s*anywhere/.test(b));
  ok(wrapTh.length === 1 && wrapTd.length === 1, "表头与数据格都可断行：`.transcript-shell .md th, .transcript-shell .md td { overflow-wrap: anywhere }`");

  const thMinWidth = blocksWithSelector(styles, ".transcript-shell .md th")
    .filter((b) => /min-width:\s*calc\(\s*2em\s*\+\s*22px\s*\)/.test(b));
  eq(thMinWidth.length, 1, "短表头保底两字宽：`.transcript-shell .md th { min-width: calc(2em + 22px) }` 恰一处");

  const tdMinWidth = blocksWithSelector(styles, ".transcript-shell .md td").filter((b) => /min-width:\s*calc/.test(b));
  eq(tdMinWidth.length, 0, "数据格不带 min-width 保底（长链接/多列不因数据格被撑宽）");

  ok(!/transcript-shell--table-wrap/.test(styles), "专用条件类 `transcript-shell--table-wrap` 自样式表代码面消失（不再是条件类）");

  const plainTh = blocksWithSelector(styles, ".md th").filter((b) => /min-width/.test(b));
  const plainTd = blocksWithSelector(styles, ".md td").filter((b) => /overflow-wrap/.test(b));
  ok(plainTh.length === 0 && plainTd.length === 0, "作用域不外溢：无外壳前缀的 `.md th` / `.md td` 不带保底与断行（非对话 .md 原样）");

  const scrollBox = blocksWithSelector(styles, ".md-table-scroll").join("\n");
  ok(/overflow-x:\s*auto/.test(scrollBox), "共享横滚容器 `.md-table-scroll` 保留（极宽表列最小宽之和超栏宽时表格内部兜底滚动）");

  const virtualTh = blocksWithSelector(styles, ".md-table-virtual th").join("\n");
  ok(/min-width:\s*0/.test(virtualTh), "虚拟化大表（.md-table-virtual）保持原 flex 压缩布局（min-width: 0，本就不随开关）");
}

// ── [2] 关闭分支清零 ──────────────────────────────────────────────────────
{
  console.log("\n[2] 关闭分支清零：Transcript 不再读开关");
  const transcript = tsCode(read("components/Transcript.tsx"));
  ok(!/transcript-shell--table-wrap/.test(transcript), "Transcript.tsx 代码面不再拼条件类 `transcript-shell--table-wrap`");
  ok(!/tableWrapOn/.test(transcript), "Transcript.tsx 代码面不再有 `tableWrapOn` 状态");
  ok(!/labFlagEnabled\(/.test(transcript) && !/onLabFlagsChange\(/.test(transcript), "Transcript.tsx 不再订阅 / 读取任何 lab flag");
  ok(!/from\s+"\.\.\/lib\/labFlags"/.test(transcript), "Transcript.tsx 不再 import labFlags");
  ok(/className="transcript-shell"/.test(transcript), "外壳类名是常量 `transcript-shell`（无插值、无恒真判断）");
}

// ── [3] DOM 级恒开 ────────────────────────────────────────────────────────
{
  console.log("\n[3] DOM 级恒开：无论 labFlags 快照怎么写，外壳类名恒定");
  const harness: TranscriptHarness = await createTranscriptHarness();
  try {
    const labFlags = await harness.loadModule<{ applyLabFlags: (next: Record<string, boolean>) => void }>("/src/lib/labFlags.ts");
    const tableMarkdown = [
      "| 代价 | 说明 |",
      "| --- | --- |",
      "| 极低 | 对话表格随当前栏宽换行重排，不再横向溢出。 |",
    ].join("\n");
    const items = [{ kind: "assistant", id: "a-1", text: tableMarkdown, reasoning: "", streaming: false, reasoningComplete: true }] as unknown as Item[];
    const shell = () => harness.container.querySelector<HTMLElement>(".transcript-shell");

    await harness.render(items);
    await harness.waitFor(() => harness.container.querySelector(".md-table-scroll table") !== null, "markdown 表格挂载");
    eq(shell()?.className, "transcript-shell", "缺省快照（未调用 applyLabFlags）：外壳类名恰为 transcript-shell，且真实表格路径已挂载");

    // 残留旧配置：历史配置里该开关为 false 的用户升级后，哪怕前端还收到这个
    // 字段，读取路径也不再敏感——外壳类名不变。
    await harness.flush();
    labFlags.applyLabFlags({ tableWrap: false } as Record<string, boolean>);
    await harness.flush();
    await harness.flush();
    eq(shell()?.className, "transcript-shell", "残留旧值 false 快照：外壳类名仍恰为 transcript-shell");

    labFlags.applyLabFlags({ tableWrap: true } as Record<string, boolean>);
    await harness.flush();
    await harness.flush();
    eq(shell()?.className, "transcript-shell", "旧值 true 快照：外壳类名仍恰为 transcript-shell（专用条件类不复现）");

    ok(harness.container.querySelector(".md-table-scroll table") !== null, "三种快照下表格都经 .md-table-scroll 路径渲染（共享横滚容器仍在）");
  } finally {
    await harness.unmount();
    await harness.close();
  }
}

// ── [4] 退役清账 ──────────────────────────────────────────────────────────
{
  console.log("\n[4] 退役清账：前端各面代码面零引用");
  const faces: Array<[string, string, string, string[]]> = [
    ["bridge.ts", "lib/bridge.ts", tsCode(read("lib/bridge.ts")), RETIRED_MARKERS],
    ["bridgeBrowserMock.ts", "lib/bridgeBrowserMock.ts", tsCode(read("lib/bridgeBrowserMock.ts")), RETIRED_MARKERS],
    ["settingsViewTypes.ts", "lib/settingsViewTypes.ts", tsCode(read("lib/settingsViewTypes.ts")), RETIRED_MARKERS],
    ["types.ts", "lib/types.ts", tsCode(read("lib/types.ts")), RETIRED_MARKERS],
    ["lab-layout.yaml", "lab/lab-layout.yaml", yamlCode(read("lab/lab-layout.yaml")), RETIRED_MARKERS],
    ["labLayoutDefault.ts", "lab/labLayoutDefault.ts", tsCode(read("lab/labLayoutDefault.ts")), RETIRED_MARKERS],
    ["labLightKeys.ts", "lab/labLightKeys.ts", tsCode(read("lab/labLightKeys.ts")), RETIRED_MARKERS],
    ["experimentTiers.ts", "lib/experimentTiers.ts", tsCode(read("lib/experimentTiers.ts")), RETIRED_MARKERS],
    ["labFlags.ts", "lib/labFlags.ts", tsCode(read("lib/labFlags.ts")), RETIRED_MARKERS],
    ["App.tsx", "App.tsx", tsCode(read("App.tsx")), RETIRED_MARKERS],
    ["ExperimentalLabSection.tsx", "components/ExperimentalLabSection.tsx", tsCode(read("components/ExperimentalLabSection.tsx")), RETIRED_MARKERS],
    ["Transcript.tsx", "components/Transcript.tsx", tsCode(read("components/Transcript.tsx")), RETIRED_MARKERS],
    // 样式表只钉专用条件类名：`table-wrap` 子串会误伤任务面板的无关类 .tlpanel__table-wrap。
    ["styles.css", "styles.css", stripBlockComments(read("styles.css")), ["transcript-shell--table-wrap"]],
  ];
  for (const [name, rel, code, markers] of faces) {
    ok(code.length > 0, `${name}：读到非空代码面（${rel}）`);
    const hits = markers.filter((m) => code.includes(m));
    eq(hits.length, 0, `${name} 代码面零引用退役键（命中：${JSON.stringify(hits)}）`);
  }
  ok(!/"settings\.tableWrap/.test(read("lab/lab-layout.yaml")) && !/"settings\.tableWrap/.test(read("lab/labLayoutDefault.ts")), "布局双源不再引用退役文案键");
}

// ── [5] 三语负钉 ──────────────────────────────────────────────────────────
{
  console.log("\n[5] 三语负钉：文案键三语同删");
  const retiredKeys = ["settings.tableWrap", "settings.tableWrapHint", "settings.tableWrap.on", "settings.tableWrap.off"];
  for (const [locale, file] of [["zh", "locales/zh.ts"], ["en", "locales/en.ts"], ["zh-TW", "locales/zh-TW.ts"]] as const) {
    const src = read(file);
    for (const key of retiredKeys) {
      ok(!src.includes(`"${key}"`), `${locale} 不含退役键 ${key}`);
    }
  }
}

// ── [6] 相邻项保持原样 ────────────────────────────────────────────────────
{
  console.log("\n[6] 相邻项保持原样：同卡其余成员与文案原样在册");
  const yamlText = read("lab/lab-layout.yaml");
  const labDefault = read("lab/labLayoutDefault.ts");
  // 10 → 9：tl2594 摘 tableWrap。tl2595（运行中编辑重发）随其退役减 editResend → 8。
  // tl2596：改写风格成员行入卡，派生灯键 draftRewriteStyleNonDefault 同笔 → 9。
  const viewLayoutKeys = [
    "experimentalSplitView", "experimentalSidebarHoverLeft", "experimentalSidebarHoverRight", "experimentalApprovalSelect",
    "experimentalSendTargetSelect", "experimentalSmoothScrollFollow", "experimentalDraftRewrite", "draftRewriteStyleNonDefault",
    "experimentalComposerToolsFold",
  ];
  eq(viewLayoutKeys.length, 9, "视图布局卡灯键 8 → 9（tl2596 加 draftRewriteStyleNonDefault）");
  ok(yamlText.includes("onKeys: [" + viewLayoutKeys.join(", ") + "]"), "yaml 侧视图布局卡 onKeys 恰为九键（顺序固定）");
  ok(labDefault.includes("onKeys: [" + viewLayoutKeys.map((k) => `"${k}"`).join(", ") + "]"), "内置默认侧视图布局卡 onKeys 恰为九键（与 yaml 同构同值）");

  const resolved = resolveLabLayout(yamlText, { allowedEntryIds: LAB_PANE_IDS });
  ok(resolved.source === "yaml" && resolved.warnings.length === 0, `shipped lab-layout.yaml 通过全部校验（source=${resolved.source}，warnings=${JSON.stringify(resolved.warnings)}）`);
  const viewLayout = findLabEntry(resolved.layout, "viewLayout");
  ok(viewLayout !== undefined, "视图布局卡仍在布局里");
  const memberIds = viewLayoutMemberIds(resolved.layout);
  const defaultMemberIds = viewLayoutMemberIds(LAB_LAYOUT_DEFAULT_DATA);
  eq(memberIds.includes("tableWrap"), false, "视图布局卡成员表不含 tableWrap");
  eq(memberIds.includes("editResend"), false, "视图布局卡成员表不含 editResend（tl2595 退役）");
  eq(memberIds.length, defaultMemberIds.length, "yaml 与内置默认的视图布局卡成员数一致");
  for (const id of ["splitView", "sidebarHoverLeft", "sidebarHoverRight", "approvalSelect", "sendTargetSelect", "smoothScrollFollow", "draftRewrite", "draftRewriteStyle", "composerToolsFold"]) {
    ok(memberIds.includes(id) && defaultMemberIds.includes(id), `同卡成员 ${id} 原样在册（yaml 与内置默认两侧）`);
  }

  const tiers = tsCode(read("lib/experimentTiers.ts"));
  for (const id of ["approvalSelect", "sendTargetSelect", "smoothScrollFollow", "draftRewrite", "composerToolsFold"]) {
    ok(tiers.includes(`${id}: "`), `档位注册表仍登记相邻项 ${id}`);
  }
  ok(!tiers.includes("editResend:"), "档位注册表不再登记 editResend（tl2595 退役）");

  const labSection = tsCode(read("components/ExperimentalLabSection.tsx"));
  for (const testId of ["lab-toggle-sendTargetSelect", "lab-toggle-smoothScrollFollow", "lab-toggle-approvalSelect", "lab-toggle-sidebarHoverLeft", "lab-toggle-sidebarHoverRight"]) {
    ok(labSection.includes(`testId="${testId}"`), `实验室「发送目标」「滚动」等相邻行保持原样（${testId}）`);
  }
  ok(!labSection.includes("lab-toggle-tableWrap"), "实验室不再有 tableWrap 行");

  for (const [locale, file] of [["zh", "locales/zh.ts"], ["en", "locales/en.ts"], ["zh-TW", "locales/zh-TW.ts"]] as const) {
    const src = read(file);
    for (const key of ["settings.sendTargetSelect", "settings.sendTargetSelectHint", "settings.sendTargetSelect.on", "settings.sendTargetSelect.off", "settings.smoothScrollFollow", "settings.smoothScrollFollowHint", "settings.smoothScrollFollow.on", "settings.smoothScrollFollow.off", "settings.viewLayout"]) {
      ok(src.includes(`"${key}"`), `${locale} 相邻文案键 ${key} 原样在册`);
    }
  }
}

// ── [7] 实验室无旧入口 / 搜索无结果 / 计数不虚高 ──────────────────────────
{
  console.log("\n[7] 实验室无旧入口、搜索无结果、计数不虚高");
  for (const locale of ["en", "zh", "zh-TW"] as const) await preloadLocale(locale);
  const yamlText = read("lab/lab-layout.yaml");
  const resolved = resolveLabLayout(yamlText, { allowedEntryIds: LAB_PANE_IDS });
  eq(viewLayoutMemberIds(LAB_LAYOUT_DEFAULT_DATA).length, 9, "内置默认视图布局卡成员数 9（不虚高；tl2596 加 draftRewriteStyle 8→9）");

  // 设置搜索实际消费的布局（labPaneRegistry 导出的同一份）也在核对范围内。
  for (const [layoutName, layout] of [["yaml", resolved.layout], ["内置默认", LAB_LAYOUT_DEFAULT_DATA], ["搜索实际布局", LAB_LAYOUT_FOR_SEARCH]] as const) {
    // 三语各自的退役行标题 + 成员 id：搜什么都不该再命中（行已不在布局里）。
    const queries: Array<["zh" | "en" | "zh-TW", string]> = [
      ["zh", "tableWrap"], ["zh", "表格按栏宽换行"], ["zh", "栏宽换行"],
      ["en", "tableWrap"], ["en", "Wrap tables to pane width"], ["en", "pane width"],
      ["zh-TW", "tableWrap"], ["zh-TW", "表格按欄寬換行"],
    ];
    for (const [locale, query] of queries) {
      eq(findLabEntryIdByQuery(layout, query, tFor(locale)), null, `${layoutName}：设置搜索「${query}」（${locale}）不再命中实验室条目`);
    }
    // 对照：相邻项仍可搜到（证明搜索函数在工作，不是一律返回 null）。
    eq(findLabEntryIdByQuery(layout, "sendTargetSelect", tFor("zh")), "viewLayout", `${layoutName}：对照——搜索「sendTargetSelect」仍命中视图布局卡`);
  }
}

// ── [8] 守门自证 ──────────────────────────────────────────────────────────
{
  console.log("\n[8] 守门自证：扫描器能读到目标文件并命中阳性样本");
  ok(tsCode('const a = "tableWrap"; // tableWrap\n/* tableWrap */').includes("tableWrap"), "TS 剥注释后仍保留代码里的字面量");
  ok(!tsCode('// tableWrap\n/* tableWrap */').includes("tableWrap"), "TS 剥注释后纯注释不残留");
  ok(!yamlCode('# - id: tableWrap\nother: 1').includes("tableWrap"), "YAML 剥注释后纯注释不残留");
  ok(RETIRED_MARKERS.some((m) => "experimental_table_wrap".includes(m)), "退役标记清单能命中 experimental_table_wrap");
  ok(RETIRED_MARKERS.some((m) => "SetExperimentalTableWrap".includes(m)), "退役标记清单能命中 SetExperimentalTableWrap");
  ok(RETIRED_MARKERS.some((m) => "transcript-shell--table-wrap".includes(m)), "退役标记清单能命中条件类名");
  ok(blocksWithSelector(".a .b th, .a .b td { overflow-wrap: anywhere }", ".a .b td").length === 1, "CSS 块解析器能按逗号拆分选择器精确命中");
}

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
