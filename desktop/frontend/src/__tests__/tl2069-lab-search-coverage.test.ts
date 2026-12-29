// Run: node scripts/tsx-test.mjs src/__tests__/tl2069-lab-search-coverage.test.ts
// tl2069 — 设置搜索全量实验室条目可搜断言（破坏即红）。
//
// 现象（20261207 用户报障）：设置搜索「级联审批」无结果——该行是
// sessionCollab 卡 pane 内的硬编码 SettingsField 行（其 labelKey 不在
// lab-layout.yaml 布局数据里），而设置搜索词表（SettingsPanel labSearchTerms）
// 与命中器（findLabEntryIdByQuery）只消费布局条目+成员。对照「回答风格」
// 可搜=它是 interactionPresentation 卡成员（布局内），索引部分收录成立。
//
// 修复 = 布局 schema 增 searchKeys（搜索别名：逐键验字典的 labelKey 列表，
// 只喂索引不渲染任何行）——pane 硬编码行借别名入索引，卡标题/成员机制不变。
//
//  ① 全量条目：LAB_LAYOUT_DEFAULT_DATA 每张卡 zh 标题命中自己（验收2）
//  ② 全量成员：每个成员行 zh 标题命中所属卡（回归面）
//  ③ 全量别名：每条 searchKeys zh 文本命中所属卡（tl2069 机制面）
//  ④ 事故锚点：「级联审批」命中 sessionCollab 卡（修复前 FAIL=破坏即红）
//  ⑤ 回归锚点：「回答风格」→ interactionPresentation；「局部压缩」仍可搜（验收3）
//  ⑥ 事故类防线：sessionCollab 卡 pane 全部行键（label=/set-gates__label 两
//     形态，滤 Hint/.on/.off/.open 后缀）都可搜——卡内新增行不登记别名即红
//  ⑦ 安全网：searchKeys 引用字典外键 ⇒ 整份回退默认（724 同款）
//  ⑧ 索引接线：labSearchTerms 词表与 findLabEntryIdByQuery 命中器都消费
//     searchKeys（去接线=红，验收2「去掉修复该用例必红」的接线半边）

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import process from "node:process";
import { LAB_LAYOUT_DEFAULT_DATA } from "../lab/labLayoutDefault";
import { findLabEntryIdByQuery, labEntries, resolveLabLayout } from "../lab/labLayout";
import type { DictKey } from "../locales/en";
import { zh } from "../locales/zh";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const here = fileURLToPath(new URL(".", import.meta.url));
const frontendRoot = `${here}../..`;
const yamlText = readFileSync(`${frontendRoot}/src/lab/lab-layout.yaml`, "utf8");
// LAB_PANE_IDS 自 tl1134 下沉到 labPaneRegistry.ts——白名单正则要对准现役
// 声明位（只读 SettingsPanel 会扑空，白名单变空集 ⇒ ⑦ 全量回退假绿）。
const panel = readFileSync(`${frontendRoot}/src/components/SettingsPanel.tsx`, "utf8")
  + "\n" + readFileSync(`${frontendRoot}/src/lab/labPaneRegistry.ts`, "utf8");
const labSection = readFileSync(`${frontendRoot}/src/components/ExperimentalLabSection.tsx`, "utf8");

// pane 白名单与 SettingsPanel 同源（task722 同款推导）。
const paneIds = new Set<string>();
{
  const m = panel.match(/const LAB_PANE_IDS: ReadonlySet<string> = new Set\(\[([\s\S]*?)\]\);/);
  ok(Boolean(m), "SettingsPanel declares the LAB_PANE_IDS whitelist");
  if (m) for (const id of m[1].matchAll(/"([a-zA-Z]+)"/g)) paneIds.add(id[1]);
}

const zhT = (key: DictKey) => zh[key];
const layout = LAB_LAYOUT_DEFAULT_DATA;

console.log("\ntl2069 lab search coverage (full-entry searchable assertion)");

// ── ① 全量条目标题可搜 ──
for (const { entry } of labEntries(layout)) {
  ok(findLabEntryIdByQuery(layout, zh[entry.labelKey], zhT) === entry.id,
    `entry "${entry.id}" zh title resolves to itself`);
}

// ── ② 全量成员标题可搜（命中所属卡）──
for (const { entry } of labEntries(layout)) {
  for (const member of entry.members ?? []) {
    ok(findLabEntryIdByQuery(layout, zh[member.labelKey], zhT) === entry.id,
      `member "${member.id}" zh title resolves to its card "${entry.id}"`);
  }
}

// ── ③ 全量别名可搜（tl2069 searchKeys 机制面）──
for (const { entry } of labEntries(layout)) {
  for (const key of entry.searchKeys ?? []) {
    ok(findLabEntryIdByQuery(layout, zh[key], zhT) === entry.id,
      `searchKey "${key}" resolves to its card "${entry.id}"`);
  }
}

// tl2069 原始 39 项逐键核对。tl2556 取消普通协作链长限制，该键单独守护为零。
const retiredHopLimit = "settings.sessionCollab.hopLimit";
const TL2069_KEYS: Array<[DictKey, string]> = [
  ["settings.autopilotAskTimeout", "autopilot"],
  ["settings.autopilotAskWaitSeconds", "autopilot"],
  ["settings.autopilotAskAutoContinue", "autopilot"],
  ["settings.highRiskAuthorize", "autopilot"],
  ["settings.authorizeOutboundSend", "autopilot"],
  ["settings.authorizeDataMigrationDelete", "autopilot"],
  ["settings.authorizeDestructiveChange", "autopilot"],
  ["settings.authorizeNewTechRoute", "autopilot"],
  ["settings.authorizePaidQuotaAlloc", "autopilot"],
  ["settings.experimentalAskRoundLimit", "autopilot"],
  ["settings.askRoundLimit", "autopilot"],
  ["settings.preapproveManagedPaths", "autopilot"],
  ["settings.preapproveManagedPaths.skills", "autopilot"],
  ["settings.preapproveManagedPaths.hooks", "autopilot"],
  ["settings.preapproveManagedPaths.sessionStores", "autopilot"],
  ["settings.preapproveManagedPaths.bashEscape", "autopilot"],
  ["settings.sessionCollabBackground", "sessionCollab"],
  ["settings.sessionCollabGates", "sessionCollab"],
  ["settings.sessionCollabGates.allowDelete", "sessionCollab"],
  ["settings.sessionCollabGates.allowRequireReply", "sessionCollab"],
  ["settings.sessionCollabGates.allowReadTail", "sessionCollab"],
  ["settings.sessionCollabGates.allowCreate", "sessionCollab"],
  ["settings.sessionCollabGates.allowSteer", "sessionCollab"],
  ["settings.sessionCollabReplyNudge", "sessionCollab"],
  ["settings.sessionCollabDailySendLimit", "sessionCollab"],
  ["settings.sessionCollabMailDefaults", "sessionCollab"],
  ["settings.sessionCollabMailIdempotent", "sessionCollab"],
  ["settings.sessionCollabMailReceipt", "sessionCollab"],
  ["settings.sessionCollabDefaultDelivery", "sessionCollab"],
  ["settings.collabInbox", "sessionCollab"],
  ["settings.cascadeApproval", "sessionCollab"],
  ["settings.sessionCollabRoster", "sessionCollab"],
  ["settings.sessionCollabRosterRows", "sessionCollab"],
  ["settings.researchBudget", "contextGovernance"],
  ["settings.curateContext", "contextGovernance"],
  ["settings.reviewHint", "contextGovernance"],
  ["settings.activeTabResident", "contextGovernance"],
  ["settings.bashHeavyGuard", "contextGovernance"],
];

// ── ③b tl2069b 扩登记 42 键逐键断言（键 → 期望卡；清单=调研报告
//    tl2069别名扩登记清单-20261208 §2，0 碰撞审计已过）──
const TL2069B_KEYS: Array<[keyof typeof zh, string]> = [
  ["settings.forkNotice", "updateFeedback"],
  ["settings.stagingDir", "updateFeedback"],
  ["settings.autonomousUpdate", "updateFeedback"],
  ["settings.autonomousUpdateResume", "updateFeedback"],
  ["settings.updateChime", "updateFeedback"],
  ["settings.updateChimeTune", "updateFeedback"],
  ["settings.feedbackNudge", "updateFeedback"],
  ["settings.alertLogRetention.label", "logManagement"],
  ["settings.alertLogMaxTotal.label", "logManagement"],
  ["settings.logManagement.openDirLabel", "logManagement"],
  ["settings.tasklistPanel.dbPath", "tasklistPanel"],
  ["settings.perfMonitor", "runtimeObservability"],
  ["settings.perfMonitor.interval", "runtimeObservability"],
  ["settings.perfMonitor.heap", "runtimeObservability"],
  ["settings.perfMonitor.heapHigh", "runtimeObservability"],
  ["settings.perfMonitor.heapHighThreshold", "runtimeObservability"],
  ["settings.sessionStorage.migrationGroup", "sessionStore"],
  ["settings.sessionStorage.backupGroup", "sessionStore"],
  ["settings.workflowTemplates", "sessionTaskPanels"],
  ["settings.tabCompress", "tabManagement"],
  ["settings.tabModeTint", "tabManagement"],
  ["settings.dockTabVisibility", "tabManagement"],
  ["settings.backgroundJobWakeIdleSession", "smartAutomation"],
  ["settings.decisionPatternsCreateTask", "smartAutomation"],
  ["settings.decisionPatternsThreshold", "smartAutomation"],
  ["settings.decisionPatternsFilePath", "smartAutomation"],
  ["settings.decisionPatternsAutoApprove", "smartAutomation"],
  ["settings.collabGuidanceMerge", "safetyCostControl"],
  ["settings.sentinelPenetrationGuard", "safetyCostControl"],
  ["settings.fallbackModelSwitch", "modelStrategy"],
  ["settings.proactiveCompact.cooldown", "contextGovernance"],
  ["settings.rangesVetoCooldown", "contextGovernance"],
  ["settings.rangesFoldThreshold", "contextGovernance"],
  ["settings.coldCacheCompact", "contextGovernance"],
  ["settings.coldCacheCompact.minBytes", "contextGovernance"],
  ["settings.coldCacheCompact.idleHours", "contextGovernance"],
  ["settings.cacheTuning.tabs", "contextGovernance"],
  ["settings.cacheTuning.body", "contextGovernance"],
  ["settings.cacheTuning.markdown", "contextGovernance"],
  ["settings.cacheTuning.dagCache", "contextGovernance"],
  ["settings.mockCrash", "devDebug"],
  ["settings.lab.family.multiEdit", "toolOptimizations"],
];
ok(TL2069B_KEYS.length === 42, `tl2069b manifest carries exactly 42 keys (got ${TL2069B_KEYS.length})`);
for (const [key, expectedCard] of TL2069B_KEYS) {
  ok(findLabEntryIdByQuery(layout, zh[key], zhT) === expectedCard,
    `tl2069b "${key}" resolves to its card "${expectedCard}"`);
}

// 总数会掩盖重复、串卡和漏登记。允许后续新增别名，但两份布局都必须保留原键的归属。
type Alias = readonly [string, string];
const required = [...TL2069_KEYS, ...TL2069B_KEYS];
ok(TL2069_KEYS.length + 1 === 39 && new Set([...required.map(([key]) => key), retiredHopLimit]).size === 81,
  "all 81 original keys are accounted for, including the retired hop limit");
const shipped = resolveLabLayout(yamlText, { allowedEntryIds: paneIds });
ok(shipped.source === "yaml" && shipped.warnings.length === 0, `shipped search layout loads without fallback: ${shipped.warnings.join(", ")}`);
function aliasErrors(aliases: readonly Alias[]) {
  const errors: string[] = [];
  for (const [key, card] of required) {
    const matches = aliases.filter(([name]) => name === key);
    if (matches.length !== 1 || matches[0][1] !== card) errors.push(key);
  }
  if (aliases.some(([key]) => key === retiredHopLimit)) errors.push(retiredHopLimit);
  return errors;
}
for (const [source, data] of [["built-in", layout], ["yaml", shipped.layout]] as const) {
  const aliases = labEntries(data).flatMap(({ entry }) =>
    (entry.searchKeys ?? []).map((key) => [key, entry.id] as const));
  const errors = aliasErrors(aliases);
  ok(errors.length === 0, `${source}: active aliases registered once on their own cards, retired key absent. Errors: ${errors.join(", ")}`);
}
const [first, second, ...rest] = required;
const duplicate = aliasErrors([second, second, ...rest]);
ok(duplicate.includes(first[0]) && duplicate.includes(second[0]), "same total cannot hide a missing and a duplicate alias");
ok(aliasErrors([[first[0], "sessionCollab"], second, ...rest]).includes(first[0]), "wrong alias owner is rejected");
ok(aliasErrors([...required, [retiredHopLimit, "sessionCollab"]]).includes(retiredHopLimit), "retired hop limit cannot reappear");

// ── ④ 事故锚点：「级联审批」命中 sessionCollab（20261207 用户报障实证）──
ok(findLabEntryIdByQuery(layout, "级联审批", zhT) === "sessionCollab",
  "级联审批 (the incident query) resolves to the sessionCollab card");

// ── ⑤ 回归锚点：已有可搜条目仍可搜 ──
ok(findLabEntryIdByQuery(layout, "回答风格", zhT) === "interactionPresentation",
  "回答风格 still resolves to interactionPresentation (outputStyle member)");
ok(findLabEntryIdByQuery(layout, "局部压缩", zhT) !== null,
  "局部压缩 still resolves (rangesCompact member family)");

// ── ⑥ 事故类防线：sessionCollab 卡 pane 行键全量闭包 ──
{
  const scStart = labSection.indexOf('{selected === "sessionCollab" && (');
  const scEnd = labSection.indexOf('{selected === "autopilot" && (', scStart);
  ok(scStart >= 0 && scEnd > scStart, "sessionCollab pane branch located (needles must exist — no degenerate slice)");
  const slice = labSection.slice(scStart, scEnd);
  const keys = new Set<string>();
  for (const m of slice.matchAll(/label=\{t\("(settings\.[A-Za-z0-9.]+)"\)\}/g)) keys.add(m[1]);
  // tl2448 段3：家族子键行级徽章化（labLabel 包装）——闭包正则补该形态，
  // sessionCollabBackground/ReplyNudge 两键不因徽章包装跌出 needle 闭包。
  for (const m of slice.matchAll(/label=\{labLabel\("[A-Za-z0-9]+", t\("(settings\.[A-Za-z0-9.]+)"\)\)/g)) keys.add(m[1]);
  for (const m of slice.matchAll(/set-gates__label">\{t\("(settings\.[A-Za-z0-9.]+)"\)\}/g)) keys.add(m[1]);
  // 过滤非行键后缀：提示文案 / 开关态子标签 / 入口按钮子标签。
  // 形态注：门闸五子键经 t(labelKey) 变量渲染不被正则捕获——已作为别名
  // 显式登记，由上面的逐键清单另验，不能只看正则捕获到的行数。
  const rowKeys = [...keys].filter((k) => !k.endsWith("Hint") && !/\.(on|off|open)$/.test(k));
  ok(rowKeys.length >= 12, `sessionCollab pane exposes ${rowKeys.length} row-label keys (floor guard against needle rot)`);
  for (const key of rowKeys) {
    ok(findLabEntryIdByQuery(layout, zh[key as DictKey], zhT) !== null,
      `sessionCollab row "${key}" is searchable (register it as a searchKey if new)`);
  }
}

// ── ⑦ 安全网：searchKeys 字典外引用 ⇒ 整份回退默认 ──
{
  ok(yamlText.includes("settings.cascadeApproval"),
    "needle present in shipped yaml (replace must not be a no-op — 742 假绿教训)");
  const r = resolveLabLayout(yamlText.replace("settings.cascadeApproval", "settings.cascadeApprovalTypo"), { allowedEntryIds: paneIds });
  ok(r.source === "default", "unknown searchKey reference falls back to the built-in default");
}

// ── ⑧ 索引接线：词表与命中器都消费 searchKeys ──
ok(panel.includes("entry.searchKeys"), "labSearchTerms feeds searchKeys into the nav index");
ok(readFileSync(`${frontendRoot}/src/lab/labLayout.ts`, "utf8").includes("entry.searchKeys"),
  "findLabEntryIdByQuery matches searchKeys (click-jump half)");

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
