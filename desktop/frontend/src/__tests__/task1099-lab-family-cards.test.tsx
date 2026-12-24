// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/task1099-lab-family-cards.test.tsx
// 任务 1099 acceptance harness（实验室 pane 子项按功能族聚合成卡片容器，首期
// smartAutomation 试点）：
//  ① 分组呈现：smartAutomation pane 恰好出现 2 个 LabSectionCard（任务书验收
//     原划「梦境」「决策模式」两族 + 「后台与续跑」第三块；tl1453 梦境族卡随
//     experimental_dream 实验退役摘除，余「决策模式」「后台与续跑」两卡，
//     收纳 961 心跳后台化 + 1069 续轮提醒 + 1070 续跑总闸等条目），
//     标题分别来自三语 locale 键；
//  ② 成员归属逐项断言：每个成员行落在指定族卡体内（不只看卡片数量）；
//     tl2448 段2（2026-12-23 拍板徽章层 a 案）：stalledIntentNudge/
//     standardContinuation 两行自「后台与续跑」族卡摘除——行正钉改负钉
//     防回潮；tl2462（2026-12-24 拍板）：两键常开收口全链退役，负钉扩到
//     bridge/mock/readback/灯键/onKeys/三语键（见 ⑨）；
//  ③ 徽章语义不变：成员徽章（labLabel）仍留在各自成员行（tl1453 后余
//     decisionPatterns/heartbeatBackground 各恰好一次）、卡头 smartAutomation
//     徽章恰好一次（621 + 774 非回归）；
//  ④ 键/setter 接线不变：各成员行仍读自己的配置键、写自己的 setter
//     （561 结构性合同的 1099 面复核）；
//  ⑤ 非试点零回归：fullAccess / contextGovernance / tabManagement 三张未改造
//     卡的 pane 分支内不含任何 LabSectionCard；
//  ⑥ 组件/样式合同：LabSectionCard 在 SettingsForm 定义并被 SettingsPanel
//     导入；样式只用 theme token（无裸色值），窄屏媒体查询存在（响应式）；
//  ⑦ 三语 locale：六个新键在 zh/en/zh-TW 均存在。
// tl1772r2（20261124 用户验收返修）：tl1772 注入分层行自「决策模式」族卡
// 移组 safetyCostControl 卡（键/setter 零变化）——②③④ 相关断言随迁：
// 族卡负钉防回潮，落位正钉+徽章恰一次+setter 接线改在安全/成本控制切片。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const panel = readFileSync(fileURLToPath(new URL("../components/SettingsPanel.tsx", import.meta.url)), "utf8") + "\n" + readFileSync(fileURLToPath(new URL("../components/ExperimentalLabSection.tsx", import.meta.url)), "utf8") + "\n" + readFileSync(fileURLToPath(new URL("../lab/labPaneRegistry.ts", import.meta.url)), "utf8");
const form = readFileSync(fileURLToPath(new URL("../components/SettingsForm.tsx", import.meta.url)), "utf8");
const css = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");
const zh = readFileSync(fileURLToPath(new URL("../locales/zh.ts", import.meta.url)), "utf8");
const en = readFileSync(fileURLToPath(new URL("../locales/en.ts", import.meta.url)), "utf8");
const zhTW = readFileSync(fileURLToPath(new URL("../locales/zh-TW.ts", import.meta.url)), "utf8");

function cardSlice(startMarker: string, endMarker: string): string {
  const start = panel.indexOf(startMarker);
  const end = panel.indexOf(endMarker);
  return start >= 0 && end > start ? panel.slice(start, end) : "";
}

console.log("\ntask 1099 lab family section cards");

const smartCard = cardSlice('{selected === "smartAutomation" && (', '{selected === "searchHistory" && (');
ok(smartCard.length > 0, "smartAutomation pane branch located");
// tl1772r2：注入分层行落位面——安全/成本控制卡 pane 分支切片（561 ⑤ 同款
// marker；marker 不存在会让切片为空、断言假红/假绿，先钉 located）。
const safetyCard = cardSlice('{selected === "safetyCostControl" && (', '{selected === "sessionCollab" && (');
ok(safetyCard.length > 0, "safetyCostControl pane branch located");

// ① 两个分组卡（tl1453 后）+ 标题键各出现一次。
{
  const opens = smartCard.match(/<LabSectionCard\b/g) ?? [];
  const closes = smartCard.match(/<\/LabSectionCard>/g) ?? [];
  ok(opens.length === 2 && closes.length === 2, `smartAutomation pane renders exactly 2 LabSectionCard containers (open ${opens.length}, close ${closes.length})`);
  for (const key of ["settings.lab.family.decisionPatterns", "settings.lab.family.backgroundContinuation"]) {
    ok(smartCard.includes(`title={t("${key}")}`), `family card titled from locale key ${key}`);
  }
}

// ② 成员归属逐项断言：用「族卡开启 → 下一个族卡/分支结尾」切片，断言成员行
//    label 键落在指定族内。
function familySlice(titleKey: string): string {
  const start = smartCard.indexOf(`title={t("${titleKey}")}`);
  if (start < 0) return "";
  const next = smartCard.indexOf("<LabSectionCard", start + 1);
  const end = next > start ? next : smartCard.length;
  return smartCard.slice(start, end);
}
{
  // tl1453：梦境族卡（整理开关 + 创建自动任务两行）随实验退役，切片断言摘除。
  const dp = familySlice("settings.lab.family.decisionPatterns");
  ok(dp.includes('label={labLabel("decisionPatterns", t("settings.decisionPatterns"))}'), "decision family card hosts the 决策模式提取 row");
  // tl1569 第4轮出表两 id：徽章零残留（负钉防回潮；行本体仍由上面的裸 label 钉守护）。
  for (const id of ["stalledIntentNudge", "standardContinuation"]) {
    const n = (smartCard.match(new RegExp(`labLabel\\("${id}"`, "g")) ?? []).length;
    ok(n === 0, `retired member badge stays off after tl1569r4 (${id} x ${n})`);
  }
  // tl1772r2：注入分层行移组本卡——族卡负钉防回潮，落位正钉在安全/成本控制切片。
  ok(!dp.includes('label={labLabel("decisionPatternsLayered"'), "tl1772r2: the decision family card no longer hosts the 注入分层 row (re-homed)");
  ok(safetyCard.includes('label={labLabel("decisionPatternsLayered", t("settings.decisionPatternsLayered"))}'), "tl1772r2: the safetyCostControl card hosts the 注入分层 row");
  ok(dp.includes('label={t("settings.decisionPatternsCreateTask")}'), "decision family card hosts the 创建自动任务 row");
  ok(dp.includes('label={t("settings.decisionPatternsThreshold")}'), "decision family card hosts the 聚合阈值 row");
  ok(dp.includes('label={t("settings.decisionPatternsFilePath")}'), "decision family card hosts the 决策模式文件位置 row");
  ok(dp.includes('label={t("settings.decisionPatternsAutoApprove")}'), "decision family card hosts the 跳过人工批准 row");

  const bg = familySlice("settings.lab.family.backgroundContinuation");
  ok(bg.includes('label={labLabel("heartbeatBackground",'), "background family card hosts the 心跳后台化 row");
  // tl2448 段2（2026-12-23 拍板徽章层 a 案）：两行自卡摘除——正钉换代为负钉
  // 防回潮（tl1569 拍板语义=正式键恒开不再当实验特性，摘徽章不摘行缺口收口；
  // labLabel/裸 label 两种形态都不得回潮。正则锚定行尾引号——settings.*Hint
  // 兄弟键不误伤）。
  for (const id of ["stalledIntentNudge", "standardContinuation"]) {
    const bare = (bg.match(new RegExp(`label=\\{t\\("settings\\.${id}"\\)`, "g")) ?? []).length;
    const badged = (bg.match(new RegExp(`label=\\{labLabel\\("${id}"`, "g")) ?? []).length;
    ok(bare === 0 && badged === 0, `retired row stays off the family card (${id} bare x ${bare}, badged x ${badged})`);
  }
  const settersGone = ["app.SetStalledIntentNudge(", "app.SetStandardContinuation("].filter((s) => smartCard.includes(s));
  ok(settersGone.length === 0, `retired rows keep no setter wiring in the card (${JSON.stringify(settersGone)})`);
}

// ③ 徽章语义不变（源码计数，621 口径：成员徽章各恰一次；卡头恰一次）。
{
  for (const id of ["decisionPatterns", "heartbeatBackground", "smartAutomation"]) {
    const n = (smartCard.match(new RegExp(`labLabel\\("${id}"`, "g")) ?? []).length;
    ok(n === 1, `member badge stays exactly once on its own row (${id} × ${n})`);
  }
  // tl1772r2：注入分层徽章随行迁安全/成本控制卡（恰一次）。
  const dpl = (safetyCard.match(/labLabel\("decisionPatternsLayered"/g) ?? []).length;
  ok(dpl === 1, `re-homed badge stays exactly once in safetyCostControl (decisionPatternsLayered × ${dpl})`);
}

// ④ 键/setter 接线不变（561 合同的 1099 面复核——聚合容器不得改写读写路径）。
{
  const wirings: Array<[string, string]> = [
    ["decisionPatterns", "app.SetExperimentalDecisionPatterns(on)"],
    ["heartbeatBackground", "app.SetExperimentalHeartbeatBackground(on)"],
    // tl2448 段2：stalledIntentNudge/standardContinuation 两行随摘行出接线
    // 清单（Go API 与配置键保留，卡内不再有 setter 接线——负钉见 ②）。
  ];
  for (const [id, setter] of wirings) {
    ok(smartCard.includes(setter), `member keeps its own setter (${setter})`);
  }
  // tl1772r2：移组行 setter 接线随迁安全/成本控制卡（聚合容器不得改写读写路径）。
  ok(safetyCard.includes("app.SetExperimentalDecisionPatternsLayered(on)"), "tl1772r2: re-homed row keeps its own setter in safetyCostControl (app.SetExperimentalDecisionPatternsLayered(on))");
  ok(smartCard.includes("s.decisionPatternThreshold") && smartCard.includes("s.decisionPatternFilePath") && smartCard.includes("s.decisionPatternAutoApprove"),
    "decision dials keep reading their own config keys");
}

// ⑤ 非试点卡零回归：未改造卡的 pane 分支不含 LabSectionCard。
// tl1816：toolOptimizations 加入族卡试点（multi_edit 族）——负钉清单不含它。
{
  // 用各卡在源码中的后继分支做切片终点（marker 不存在会让 cardSlice 返回空、
  // 测试假红/假绿——561 同款纪律）。
  const fullAccessSlice = cardSlice('{selected === "fullAccess" && (', '{selected === "updateFeedback" && (');
  ok(fullAccessSlice.length > 0 && !fullAccessSlice.includes("<LabSectionCard"), "fullAccess pane has no family card (zero regression)");
  const ctxSlice = cardSlice('{selected === "contextGovernance" && (', '{selected === "devDebug" && (');
  ok(ctxSlice.length > 0 && !ctxSlice.includes("<LabSectionCard"), "contextGovernance pane has no family card (zero regression)");
  const tabSlice = cardSlice('{selected === "tabManagement" && (', '{selected === "smartAutomation" && (');
  // tl2053 A4（用户图8）：tabManagement pane 收拢为「标签栏」「侧栏」两张
  // LabSectionCard——原「无族卡」零回归钉换代为「恰好两卡」结构钉。
  ok(tabSlice.length > 0, "tabManagement pane branch located");
  ok((tabSlice.match(/<LabSectionCard /g) ?? []).length === 2 &&
     tabSlice.includes('title={t("settings.tabBarCard")}') &&
     tabSlice.includes('title={t("settings.sidebarCard")}'),
    "tabManagement pane hosts exactly the tab-bar and sidebar family cards (tl2053 A4)");
}

// ⑧ tl1816：工具优化 multi_edit 族卡——同一工具（multi_edit）的多项优化
//    聚合为单张 LabSectionCard（任务书④；1099 决策模式族卡同款形态）。
{
  // toolOptimizations 是源码中最后一个 pane 分支——无后继 marker，切片直取
  // 分支起点到 panel 尾（再往后的 QuickCommandsManager 函数不含 pane 行）。
  const toolAt = panel.indexOf('{selected === "toolOptimizations" && (');
  const toolSlice = toolAt >= 0 ? panel.slice(toolAt) : "";
  ok(toolSlice.length > 0, "toolOptimizations pane branch located");
  const opens = toolSlice.match(/<LabSectionCard\b/g) ?? [];
  const closes = toolSlice.match(/<\/LabSectionCard>/g) ?? [];
  ok(opens.length === 1 && closes.length === 1, `toolOptimizations pane renders exactly 1 LabSectionCard container (tl1816 multi_edit family; open ${opens.length}, close ${closes.length})`);
  ok(toolSlice.includes('title={t("settings.lab.family.multiEdit")}'), "multi_edit family card titled from locale key settings.lab.family.multiEdit");
  const meStart = toolSlice.indexOf('title={t("settings.lab.family.multiEdit")}');
  const meEnd = toolSlice.indexOf("</LabSectionCard>", meStart);
  const me = meEnd > meStart ? toolSlice.slice(meStart, meEnd) : "";
  for (const [label, setter] of [
    ['labLabel("multiEditInjection"', "app.SetExperimentalMultiEditInjection(on)"],
    ['labLabel("multiEditErrorDetail"', "app.SetExperimentalMultiEditErrorDetail(on)"],
    ['labLabel("multiEditEvidenceNarrow"', "app.SetExperimentalMultiEditEvidenceNarrow(on)"],
    ['labLabel("multiEditSkipFailed"', "app.SetExperimentalMultiEditSkipFailed(on)"],
  ] as const) {
    ok(me.includes(label), `tl1816: multi_edit family card hosts the row (${label})`);
    ok(me.includes(setter), `tl1816: family member keeps its own setter (${setter})`);
  }
  // 族外行负钉：能力组披露/证据门宽松/主开关不在族卡体内。
  ok(!me.includes('labLabel("capabilityGroups"') && !me.includes('labLabel("editEvidenceRelaxed"') && !me.includes('labLabel("toolOptimizations"'),
    "tl1816: non-multi_edit rows stay outside the family card");
}

// ⑥ 组件/样式合同。
{
  ok(form.includes("export function LabSectionCard"), "LabSectionCard is defined in SettingsForm");
  // tl 1134：实验室主体拆进 ExperimentalLabSection.tsx 后，SettingsForm 的
  // import 集按 TS6133 裁剪（SettingsSection 留在主面板侧），断言改按
  // 「LabSectionCard 确从 SettingsForm 导入」的形态匹配（语义不变）。
  ok(/import \{[^}]*LabSectionCard[^}]*\} from "\.\/SettingsForm"/.test(panel), "SettingsPanel imports LabSectionCard");
  const block = css.slice(css.indexOf(".lab-section-card {"), css.indexOf("@media (max-width: 800px) {\n  /* 窄屏下 settings-field 栈化"));
  const bareColors = block.match(/#[0-9a-fA-F]{3,8}\b|rgba?\(/g) ?? [];
  ok(bareColors.length === 0, `family-card CSS carries no token-bypassing colors (found ${bareColors.length})`);
  ok(css.includes("var(--border-soft)") && css.includes("var(--radius-md)") && css.includes("var(--bg-soft)"), "family card styles go through theme tokens");
  ok(css.includes("@media (max-width: 800px)") && block !== "", "narrow-screen media query keeps the card responsive");
  ok(css.includes(".lab-section-card__body > .settings-field:first-child"), "in-card first row restores the borderless top (divider = in-card only)");
}

// ⑦ 三语 locale。
{
  // tl1453：family.dream / family.dreamHint 两键随梦境族卡退役同删。
  const keys = ["settings.lab.family.decisionPatterns", "settings.lab.family.decisionPatternsHint", "settings.lab.family.backgroundContinuation"];
  for (const [dialect, text] of [["zh", zh], ["en", en], ["zh-TW", zhTW]] as const) {
    const missing = keys.filter((k) => !text.includes(`"${k}"`));
    ok(missing.length === 0, `${dialect} carries all family-card keys (missing: ${JSON.stringify(missing)})`);
  }
}

// ⑨ tl2462 常开收口（2026-12-24 用户拍板「不用显示，保持常开，清分支」）：
//    stalledIntentNudge/standardContinuation 两键全链退役——破坏即红护栏③
//    的前端半：bridge 声明/mock/readback 类型/灯键/onKeys/三语键，任一回潮
//    即红（Go 侧 setter 负钉见 internal 侧护栏测试）。
{
  const bridge = readFileSync(fileURLToPath(new URL("../lib/bridge.ts", import.meta.url)), "utf8");
  const mock = readFileSync(fileURLToPath(new URL("../lib/bridgeBrowserMock.ts", import.meta.url)), "utf8");
  const types = readFileSync(fileURLToPath(new URL("../lib/settingsViewTypes.ts", import.meta.url)), "utf8");
  const lightKeys = readFileSync(fileURLToPath(new URL("../lab/labLightKeys.ts", import.meta.url)), "utf8");
  const layout = readFileSync(fileURLToPath(new URL("../lab/labLayoutDefault.ts", import.meta.url)), "utf8");
  for (const [file, text] of [["bridge.ts", bridge], ["bridgeBrowserMock.ts", mock]] as const) {
    const setters = ["SetStalledIntentNudge(", "SetStandardContinuation("].filter((s) => text.includes(s));
    ok(setters.length === 0, `tl2462: retired bridge methods stay gone (${file}: ${JSON.stringify(setters)})`);
  }
  const readbacks = ["stalledIntentNudge", "standardContinuation"].filter((k) => types.includes(`${k}?:`) || types.includes(`${k}: boolean`));
  ok(readbacks.length === 0, `tl2462: retired readback fields stay gone (settingsViewTypes.ts: ${JSON.stringify(readbacks)})`);
  const lights = ["stalledIntentNudge", "standardContinuation"].filter((k) => lightKeys.includes(`${k}: (s: SettingsView)`));
  ok(lights.length === 0, `tl2462: retired light keys stay gone (labLightKeys.ts: ${JSON.stringify(lights)})`);
  const layoutHits = ["\"stalledIntentNudge\"", "\"standardContinuation\""].filter((k) => layout.includes(k));
  ok(layoutHits.length === 0, `tl2462: retired onKeys stay gone (labLayoutDefault.ts: ${JSON.stringify(layoutHits)})`);
  // 三语退役键负钉（值面+hint+smartAutomation brief 一并退役）。
  const retiredLocaleKeys = [
    "settings.stalledIntentNudge",
    "settings.standardContinuation",
    "settings.smartAutomation.brief.stalledIntentNudge",
    "settings.smartAutomation.brief.standardContinuation",
  ];
  for (const [dialect, text] of [["zh", zh], ["en", en], ["zh-TW", zhTW]] as const) {
    const hits = retiredLocaleKeys.filter((k) => text.includes(`"${k}"`));
    ok(hits.length === 0, `tl2462: retired locale keys stay gone (${dialect}: ${JSON.stringify(hits)})`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
