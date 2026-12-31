// Run: node scripts/tsx-test.mjs src/__tests__/tl2595-edit-resend-retired.test.tsx
//
// tl2595（宪法 D13 退役）：实验室「运行中编辑重发」（tl1544）开关退役——回合
// 运行中不允许从历史用户消息中止并回溯重发，开关、桥接、控制器面、布局双源、
// 灯键、档位登记、labFlags、三语文案一并清账。本文件是前端退役护栏
// （tl2594 同款先例），任务书验收 3 的反例断言逐条落钉，任一回潮即红：
//  [1] 退役清账：前端各面代码零引用（旧开关回潮即红——反例①）。
//  [2] 桥接面负钉：bridge 声明与浏览器 mock 都不再有 EditAndResendForTab /
//      SetExperimentalEditResend（旧桥接仍可调用即红——反例②；Go 半的负钉见
//      desktop settings_retired_edit_resend_tl2595_test.go）。
//  [3] 布局双源与搜索：yaml + 内置默认双源无旧键，实验室搜索/分组/计数无残留。
//  [4] 普通编辑链存活：回合后编辑（handleEditPrompt → rewindForTabDetailed →
//      sendToTab）与运行中拒绝门（state.running）原样在册——普通编辑被一并
//      移除即红（反例③④）；Message 编辑链 canEdit/onEdit 原样在册。
//  [5] 三语负钉：文案键三语同删（zh / en / zh-TW）。
//  [6] 守门自证：扫描器确实读到了目标文件，且能在阳性样本上命中（防假阴性）。
//
// 运行中行为（编辑不会中止当前轮）的 Go 半行为钉在
// internal/control/edit_resend_retired_tl2595_test.go。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { LAB_LAYOUT_DEFAULT_DATA } from "../lab/labLayoutDefault";
import { findLabEntryIdByQuery, resolveLabLayout } from "../lab/labLayout";
import { LAB_LAYOUT_FOR_SEARCH, LAB_PANE_IDS } from "../lab/labPaneRegistry";
import { EXPERIMENT_FEATURE_TIERS } from "../lib/experimentTiers";
import { preloadLocale, tFor } from "../lib/i18n";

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

// tl1544 家族全名集：任何变体在代码面出现即视为回潮。
const RETIRED_MARKERS = ["editResend", "EditResend", "edit_resend", "editAndResend", "EditAndResend"];
const hasRetiredMarker = (text: string) => RETIRED_MARKERS.some((m) => text.includes(m));

type LabLayoutLike = { groups: Array<{ entries: Array<{ id: string; members?: Array<{ id: string }> }> }> };
const viewLayoutMemberIds = (data: LabLayoutLike) =>
  data.groups.flatMap((g) => g.entries).find((e) => e.id === "viewLayout")?.members?.map((m) => m.id) ?? [];

console.log("\ntl2595 运行中编辑重发退役（开关退役护栏）");

// ── [1] 退役清账：前端各面代码零引用 ─────────────────────────────────────
{
  console.log("\n[1] 退役清账：代码面零引用");
  const faces: Array<[string, string, (t: string) => string]> = [
    ["App.tsx（applyDesktopPreferences 快照面）", "App.tsx", tsCode],
    ["labFlags（flag 类型/默认/日志）", "lib/labFlags.ts", tsCode],
    ["experimentTiers（档位类型与表）", "lib/experimentTiers.ts", tsCode],
    ["labLightKeys（卡灯谓词白名单）", "lab/labLightKeys.ts", tsCode],
    ["labLayoutDefault（内置默认布局）", "lab/labLayoutDefault.ts", tsCode],
    ["ExperimentalLabSection（实验室卡行）", "components/ExperimentalLabSection.tsx", tsCode],
    ["settingsViewTypes（设置快照类型）", "lib/settingsViewTypes.ts", tsCode],
    ["types（镜像字段类型）", "lib/types.ts", tsCode],
    ["useAppRuntimeAdapter（运行时端口）", "app-runtime/useAppRuntimeAdapter.ts", tsCode],
    ["useController（桥接调用与导出）", "lib/useController.ts", tsCode],
  ];
  for (const [label, rel, strip] of faces) {
    const code = strip(read(rel));
    ok(!hasRetiredMarker(code), `${label} 无 ${RETIRED_MARKERS.join("/")} 残留`);
  }
  const yaml = yamlCode(read("lab/lab-layout.yaml"));
  ok(!hasRetiredMarker(yaml), "lab-layout.yaml（布局 yaml 源）无退役标记残留");
  ok(!("editResend" in EXPERIMENT_FEATURE_TIERS), "档位注册表不再登记 editResend");
  ok(!viewLayoutMemberIds(LAB_LAYOUT_DEFAULT_DATA).includes("editResend"), "内置默认视图布局卡成员表不含 editResend");
}

// ── [2] 桥接面负钉 ───────────────────────────────────────────────────────
{
  console.log("\n[2] 桥接面负钉：声明与 mock 同撤");
  const bridge = tsCode(read("lib/bridge.ts"));
  const mock = tsCode(read("lib/bridgeBrowserMock.ts"));
  for (const method of ["EditAndResendForTab", "SetExperimentalEditResend"]) {
    ok(!bridge.includes(method), `bridge.ts AppBindings 不再声明 ${method}（旧桥接仍可调用即红）`);
    ok(!mock.includes(method), `bridgeBrowserMock 不再提供 ${method} mock`);
  }
  // 对照：桥接面在册证据（证明读到的是真文件，不是空串假绿）。
  ok(bridge.includes("CommitRewindForTab"), "对照：bridge.ts 仍声明 CommitRewindForTab（回合后回溯链原样）");
  ok(mock.includes("CommitRewindForTab"), "对照：mock 仍提供 CommitRewindForTab");
}

// ── [3] 布局双源与实验室搜索/计数 ────────────────────────────────────────
{
  console.log("\n[3] 布局双源、搜索无结果、计数不虚高");
  for (const locale of ["en", "zh", "zh-TW"] as const) await preloadLocale(locale);
  const yamlText = read("lab/lab-layout.yaml");
  const resolved = resolveLabLayout(yamlText, { allowedEntryIds: LAB_PANE_IDS });
  eq(resolved.source, "yaml", "shipped lab-layout.yaml 通过全部校验（source=yaml）");
  eq(resolved.warnings.length, 0, `布局校验零警告（got ${JSON.stringify(resolved.warnings)}）`);
  // tl2596 在卡内新增「改写风格」成员行：8→9（tl2595 的本钉只防退役后虚高，
  // 新增成员归 tl2596 自钉管）。
  eq(viewLayoutMemberIds(LAB_LAYOUT_DEFAULT_DATA).length, 9, "内置默认视图布局卡成员数 9（tl2595 后不虚高，tl2596 加入改写风格）");

  // 设置搜索实际消费的布局（labPaneRegistry 导出的同一份）也在核对范围内。
  for (const [layoutName, layout] of [["yaml", resolved.layout], ["内置默认", LAB_LAYOUT_DEFAULT_DATA], ["搜索实际布局", LAB_LAYOUT_FOR_SEARCH]] as const) {
    // 三语各自的退役行标题 + 成员 id：搜什么都不该再命中（行已不在布局里）。
    const queries: Array<["zh" | "en" | "zh-TW", string]> = [
      ["zh", "editResend"], ["zh", "运行中编辑重发"],
      ["en", "editResend"], ["en", "Edit & resend (running)"],
      ["zh-TW", "editResend"], ["zh-TW", "執行中編輯重發"],
    ];
    for (const [locale, query] of queries) {
      eq(findLabEntryIdByQuery(layout, query, tFor(locale)), null, `${layoutName}：设置搜索「${query}」（${locale}）不再命中实验室条目`);
    }
    // 对照：相邻项仍可搜到（证明搜索函数在工作，不是一律返回 null）。
    eq(findLabEntryIdByQuery(layout, "draftRewrite", tFor("zh")), "viewLayout", `${layoutName}：对照——搜索「draftRewrite」仍命中视图布局卡`);
  }
}

// ── [4] 普通编辑链存活 + 运行中拒绝门 ────────────────────────────────────
{
  console.log("\n[4] 普通编辑链存活：回合后编辑原样、运行中恒拒绝");
  const app = tsCode(read("App.tsx"));
  // 回合后编辑链：handleEditPrompt 的回溯+重发原样在册（验收 2 的承载面）。
  ok(app.includes("handleEditPrompt"), "App: handleEditPrompt（回合后编辑入口）原样在册");
  ok(app.includes('rewindForTabDetailed(sourceTabId, turn, "conversation")'), "App: 回合后编辑的回溯链原样在册");
  // 运行中拒绝门：state.running 在编辑入口守卫清单里（运行中编辑恒拒绝）。
  ok(/handleEditPrompt = useCallback\(async[\s\S]{0,400}?state\.running/.test(app), "App: handleEditPrompt 仍带 state.running 拒绝门（运行中编辑不会中止当前轮）");
  // 桥面：普通编辑提交入口仍在（运行中的提交走既有排队面，不自动停轮）。
  const bridge = tsCode(read("lib/bridge.ts"));
  ok(bridge.includes("SubmitEditedDisplayToTab"), "bridge.ts: SubmitEditedDisplayToTab（普通编辑提交）仍在桥面");
  const message = tsCode(read("components/Message.tsx"));
  ok(message.includes("const canEdit = turn !== undefined && onEdit !== undefined && !editDisabled;"), "Message: canEdit 编辑门原样在册（铅笔链未随退役被一并移除）");
}

// ── [5] 三语负钉 ─────────────────────────────────────────────────────────
{
  console.log("\n[5] 三语负钉：文案键三语同删");
  const retiredKeys = ["settings.editResend", "settings.editResendHint", "settings.editResend.on", "settings.editResend.off"];
  for (const [locale, file] of [["zh", "locales/zh.ts"], ["en", "locales/en.ts"], ["zh-TW", "locales/zh-TW.ts"]] as const) {
    const src = read(file);
    for (const key of retiredKeys) {
      ok(!src.includes(`"${key}"`), `${locale} 不含退役键 ${key}`);
    }
    // 对照：相邻键原样在册。
    ok(src.includes('"settings.draftRewrite"'), `${locale} 相邻键 settings.draftRewrite 原样在册`);
  }
}

// ── [6] 守门自证 ─────────────────────────────────────────────────────────
{
  console.log("\n[6] 守门自证：扫描器能读到目标文件并命中阳性样本");
  ok(tsCode('const a = "editResend"; // editResend\n/* editResend */').includes("editResend"), "TS 剥注释后仍保留代码里的字面量");
  ok(!tsCode('// editResend\n/* editResend */').includes("editResend"), "TS 剥注释后纯注释不残留");
  ok(!yamlCode('# id: editResend\nother: 1').includes("editResend"), "YAML 剥注释后纯注释不残留");
  ok(hasRetiredMarker("experimental_edit_resend") && hasRetiredMarker("SetExperimentalEditResend") && hasRetiredMarker("editAndResendForTab"), "退役标记清单能命中全部变体");
}

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
