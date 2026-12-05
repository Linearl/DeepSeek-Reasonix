// Run: npx tsx src/__tests__/task971-tool-opt-hub.test.ts
// 任务 971 acceptance harness (实验室-提效-工具优化聚合页):
//  ① 聚合页渲染：顶部警告定稿原文逐字断言（tl1251 修订稿：生效点=新会话/重启，
//     压缩不是生效点）+ 两生效点机制说明 + 四配套
//     + 开关全集在页（readBack / 证据门 / multi_edit 直注 /
//     能力组披露真开关——任务 979 替换 971 的 session_hub 预留占位；
//     restart_update 已随 992 裁定 + tl1805 渲染面补同步归位回 updateFeedback）；
//  ② 迁移零回归：restartUpdate 归位零回归——键/setter/档位不变，仅 UI 落点
//     （971 曾迁入聚合页；992 裁定归位 updateFeedback 卡、tl1805 补齐渲染面，
//     updateFeedback 重新承载该行、聚合页不再含）；multiEditInjection
//     独立卡退役为成员行，键/setter/回落链不变（943 两开关独立语义保持）；
//  ③ session_hub 真开关（任务 979）：experimental_capability_groups 读写
//     app.SetExperimentalCapabilityGroups，占位 span 退役；
//  ④ 三语：toolOptHub 全键在 zh / zh-TW / en 齐备；布局 yaml 与内置默认同构；
//     tl1251 文案对齐后端——三语均不再承诺 /compact 即可生效。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const frontendSrc = fileURLToPath(new URL("../", import.meta.url));
const read = (p: string) => readFileSync(`${frontendSrc}${p}`, "utf8");
// 任务 1134：ExperimentalSection 搬独立模块 ExperimentalLabSection.tsx（lazy
// 挂载），源级断言改读 SettingsPanel+ExperimentalLabSection 拼接源——1134
// 漏改本文件的 repoint 由 tl1251 顺带补上（修复前基点 18 失败的预存红）。
const panel = read("components/SettingsPanel.tsx") + "\n" + read("components/ExperimentalLabSection.tsx");

console.log("\ntask 971 tool-optimization hub: aggregated page + rev2 warning + migration");

// ① 聚合页渲染 + 警告原文（tl2053 A1 合并版逐字——五条横幅并为一条）。
{
  const zh = read("locales/zh.ts");
  // tl2053 A1 合并稿全文——两生效点 + 压缩不是生效点 + 双向语义 + 换装通知
  // + 适用范围，全部落在唯一横幅键 toolOptHub.warning 内。
  const warningZh = "⚠️ 本页开关影响模型可用的工具列表：改动有两个生效点——新会话立即生效，当前对话在会话恢复重启后按新工具表运行（压缩 /compact 只重建对话前缀、不重建工具表，不是生效点）。";
  ok(zh.includes(warningZh), "zh locale carries the tl2053 merged banner verbatim");
  ok(panel.includes('data-testid="tool-opt-hub-warning"'), "pane renders the persistent top warning banner");
  ok(panel.includes('t("settings.toolOptHub.warning")'), "banner pulls the warning text from the locale key");
  // tl2053 A1：effect/pending/notice/scope 四条说明行随合并退役——pane 不再
  // 渲染四个 <p> 行，locale 四键退场（只断 zh：三语齐备由 ④ 统一断）。
  ok(!panel.includes('t("settings.toolOptHub.effect")')
    && !panel.includes('t("settings.toolOptHub.pending")')
    && !panel.includes('t("settings.toolOptHub.notice")')
    && !panel.includes('t("settings.toolOptHub.scope")'),
    "pane renders ONE banner (the four explanation rows are merged away)");
  ok(!read("locales/zh.ts").includes('"settings.toolOptHub.effect"')
    && !read("locales/zh.ts").includes('"settings.toolOptHub.pending"')
    && !read("locales/zh.ts").includes('"settings.toolOptHub.notice"')
    && !read("locales/zh.ts").includes('"settings.toolOptHub.scope"'),
    "retired toolOptHub explanation keys are gone from zh");
  // 换装通知 / 适用范围短句保留在合并横幅内（信息不丢失）。
  ok(zh.includes("换装通知：") && zh.includes("适用范围："),
    "merged banner keeps the swap notice and scope sentences");
  // 开关全集在页。
  ok(panel.includes('app.SetExperimentalToolOptimizations(on)'), "hub hosts the readBack switch");
  ok(panel.includes('app.SetExperimentalEditEvidenceRelaxed(on)'), "hub hosts the edit-evidence-relaxed switch");
  ok(panel.includes('app.SetExperimentalMultiEditInjection(on)'), "hub hosts the multi_edit injection switch");
  // tl1805（20261125）：restart_update 行已归位回 updateFeedback pane（992
  // 裁定的渲染面补同步）——聚合页不再承载；setter 全链路仍经 panel 拼接源。
  ok(panel.includes('app.SetExperimentalRestartUpdate(on)'), "restart_update switch stays wired through its unchanged setter (tl1805: pane = updateFeedback)");
  // 任务 979：971 的 session_hub 预留占位已替换为真开关（954/955 已合入）。
  ok(panel.includes('app.SetExperimentalCapabilityGroups(on)'), "hub hosts the real capability-groups switch (979 replaced the placeholder)");
  ok(!panel.includes('data-testid="session-hub-slot"'), "the 971 placeholder span is gone (replaced by the real switch)");
}

// ② 迁移零回归（tl1805 归位后口径：行宿主=updateFeedback pane）。
{
  // 任务 971 曾迁 restartUpdate 入聚合页；任务 992（用户 1018 21:34）裁定
  // 归位回 updateFeedback 卡，tl1805（20261125）补齐渲染面——该 pane 重新
  // 承载 restartUpdate 行（971 迁出前原位），聚合页不再含该行。
  const ufStart = panel.indexOf('{selected === "updateFeedback" && (');
  // tl1309 卡②：monitoring pane 退役改名 runtimeObservability——endMarker
  // needle 随迁（needle 消失=indexOf -1=slice 退化=断言假绿/假红）。
  const ufEnd = panel.indexOf('{selected === "runtimeObservability" && (');
  ok(ufStart >= 0 && ufEnd > ufStart, "updateFeedback pane branch located");
  const ufSlice = panel.slice(ufStart, ufEnd);
  ok(ufSlice.includes('lab-toggle-restartUpdate') && ufSlice.includes("app.SetExperimentalRestartUpdate(on)"),
    "updateFeedback pane hosts the restartUpdate switch again (992 ruling, render face by tl1805)");
  ok(ufSlice.includes('Boolean(s.experimentalRestartUpdate)'),
    "restartUpdate switch still reads its own key");
  // tl2053 A3（用户图5）：更新五项一卡分组——「更新」LabSectionCard + 三组
  // 小标（提示/调试/自主更新）；键/setter 零变化（上方断言照旧全绿=同证）。
  ok(ufSlice.includes('<LabSectionCard title={t("settings.updateCard")}') &&
     ufSlice.includes('t("settings.updateCard.groupNotices")') &&
     ufSlice.includes('t("settings.updateCard.groupDebug")') &&
     ufSlice.includes('t("settings.updateCard.groupAutonomous")'),
    "tl2053 A3: the five update items fold into ONE card with notices/debug/autonomous groups");
  // 反馈类项不进卡（卡外三行原样）。
  ok(ufSlice.includes('lab-toggle-feedback') && ufSlice.indexOf('lab-toggle-feedback') > ufSlice.indexOf('</LabSectionCard>'),
    "tl2053 A3: feedback rows stay OUTSIDE the updates card");
  // 聚合页不再承载 restartUpdate（键/setter 语义不变，仅 UI 落点归位）。
  const hubStart = panel.indexOf('{selected === "toolOptimizations" && (');
  ok(hubStart >= 0, "toolOptimizations hub pane branch located");
  const hubSlice = panel.slice(hubStart);
  ok(!hubSlice.includes("app.SetExperimentalRestartUpdate(on)") && !hubSlice.includes('labLabel("restartUpdate"'),
    "hub no longer renders the restartUpdate switch (tl1805 move-back)");
  // multiEditInjection 语义不变：独立 pane 退役、回落链/档位保持。
  ok(!panel.includes('{selected === "multiEditInjection" && ('),
    "multiEditInjection standalone pane retired (943 split preserved as independent switch)");
  ok(panel.includes("(s.experimentalMultiEditInjection ?? (s.experimentalToolOptimizations ?? true)) === on"),
    "multi_edit injection keeps the SAME fallback chain (independent semantics)");
  // 任务 992（用户 1018 21:34）：restartUpdate 归位回 updateFeedback 卡——
  // updateFeedback 重新含 restartUpdate 成员与灯键，工具优化卡不再承载
  // （本 pin 2026-10-19 随 1005 窗口补同步，992 归位时漏跟）。
  // 剥行注释再断言——避免迁移注释里的关键字造成假红。
  const layoutDefault = read("lab/labLayoutDefault.ts").split("\n").map((l) => l.replace(/\/\/.*$/, "")).join("\n");
  const ufIdx = layoutDefault.indexOf('id: "updateFeedback"');
  // 窗口放宽到 400：992 归位后条目含三键灯 + 两成员行，220 截不住成员表。
  const ufEntry = layoutDefault.slice(ufIdx, ufIdx + 400);
  ok(ufEntry.includes("experimentalRestartUpdate") && ufEntry.includes('id: "restartUpdate"'),
    "updateFeedback layout entry hosts the restartUpdate member and light key again (992 move-back)");
  const toolOptEntry = layoutDefault.slice(layoutDefault.indexOf('id: "toolOptimizations"'));
  ok(!toolOptEntry.includes('id: "restartUpdate"') && toolOptEntry.includes('id: "multiEditInjection"'),
    "toolOptimizations hub hosts multiEditInjection (restartUpdate moved back to updateFeedback at 992)");
}

// ③ session_hub 真开关（任务 979：954/955 已合入，占位替换为真开关——
//    键 experimental_capability_groups，UI 读写 app.SetExperimentalCapabilityGroups）。
{
  ok(panel.includes("Boolean(s.experimentalCapabilityGroups) === on"),
    "pane switch reads the experimental_capability_groups view field");
  ok(panel.includes('"settings.capabilityGroups.on"') && panel.includes('"settings.capabilityGroups.off"'),
    "pane switch renders the on/off labels from locale keys");
  const zh = read("locales/zh.ts");
  ok(zh.includes('"settings.capabilityGroups"') && zh.includes("session_hub"),
    "zh locale labels the real switch with the session_hub coverage note");
}

// ④ 三语 + 布局同构。
{
  const keys = [
    "settings.toolOptHub",
    // tl2053 A1：五条横幅并为一条——唯一保留的横幅键=warning（合并文案）；
    // effect/pending/notice/scope 四键退役（退役断言在下方）。
    "settings.toolOptHub.warning",
    // 任务 979：占位键（sessionHubSlot/SlotHint）退役，替换为真开关键。
    "settings.capabilityGroups",
    "settings.capabilityGroupsHint",
    "settings.capabilityGroups.on",
    "settings.capabilityGroups.off",
  ];
  for (const locale of ["zh", "zh-TW", "en"]) {
    const src = read(`locales/${locale}.ts`);
    const missing = keys.filter((k) => !src.includes(`"${k}"`));
    ok(missing.length === 0, `${locale} carries all toolOptHub keys${missing.length ? ` (missing ${missing.join(", ")})` : ""}`);
    ok(!src.includes('"settings.toolOptHub.sessionHubSlot"'), `${locale} drops the retired placeholder keys`);
  }
  // 布局 yaml 与内置默认同构（724 硬约束）。
  const layoutDefault = read("lab/labLayoutDefault.ts");
  const yaml = read("lab/lab-layout.yaml");
  ok(layoutDefault.includes('labelKey: "settings.toolOptHub"') && yaml.includes("labelKey: settings.toolOptHub"),
    "both layout sources label the hub with toolOptHub");
  // 任务 992：restartUpdate 归位——卡灯回落三键（本 pin 2026-10-19 随 1005
  // 窗口补同步）。
  ok(yaml.includes("onKeys: [experimentalToolOptimizations, experimentalMultiEditInjection, experimentalCapabilityGroups]"),
    "yaml hub entry lights on the three switch keys (992 move-back dropped restart_update)");
  // 聚合页不回并：readBack 与 multi_edit 仍是两个独立 setter（992 后
  // restartUpdate 的独立开关归位回 updateFeedback 卡）。
  ok(layoutDefault.includes('id: "multiEditInjection"') && layoutDefault.includes('id: "restartUpdate"'),
    "default layout keeps the switches as distinct member rows (not re-merged)");
}

// ⑤ tl1251 文案对齐后端（tl2053 A1 合并后口径）：生效点=新会话/重启，压缩
//    不是生效点——三语的合并横幅键（toolOptHub.warning）不得再承诺
//    「执行 /compact 即可生效」，且旧承诺句逐字退场；四条配套信息（两生效点/
//    压缩澄清/换装通知/适用范围）在合并键内逐项在场，退役四键零残留。
{
  // 旧承诺句（tl1251 修订前的原文片段）——三语逐字退场。
  const retired = [
    "下次压缩或重启后生效",
    "执行一次压缩（/compact）或重启会话",
    "（/compact）即可在当前对话免费生效",
    "可執行一次壓縮（/compact）",
    "下次壓縮或重啟後生效",
    "壓縮邊界",
    "the next compaction or restart",
    "run one compaction (/compact)",
    "the compaction boundary",
    "no restart needed",
  ];
  for (const locale of ["zh", "zh-TW", "en"]) {
    const src = read(`locales/${locale}.ts`);
    const warnIdx = src.indexOf('"settings.toolOptHub.warning": "');
    ok(warnIdx >= 0, `tl1251 ${locale}: merged banner key located`);
    // tl2053 A1：取合并键到下一键之间的 span 核对（单键，span 截到行尾即可）。
    const span = src.slice(warnIdx, warnIdx + 2000);
    const leaked = retired.filter((s) => span.includes(s));
    ok(leaked.length === 0, `tl1251 ${locale}: retired compaction promises are gone${leaked.length ? ` (leaked: ${leaked.join(" | ")})` : ""}`);
    // 合并横幅四要素逐项在场（信息不丢失）。
    ok(/两个生效点|兩個生效點|two effective points/.test(span),
      `tl2053 A1 ${locale}: banner explains the two effective points`);
    ok(/只重建对话前缀、不重建工具表|只重建對話前綴、不重建工具表|only rebuilds the dialogue prefix, not the tool list/.test(span),
      `tl1251 ${locale}: banner clarifies compaction does not rebuild the tool list`);
    ok(/换装通知：|換裝通知：|Swap notice:/.test(span),
      `tl2053 A1 ${locale}: banner keeps the swap notice sentence`);
    ok(/适用范围：|適用範圍：|Scope: /.test(span),
      `tl2053 A1 ${locale}: banner keeps the scope sentence`);
    // 退役四键零残留（三语一致）。
    const retiredKeys = ["effect", "pending", "notice", "scope"]
      .map((k) => `"settings.toolOptHub.${k}"`);
    const leftover = retiredKeys.filter((k) => src.includes(k));
    ok(leftover.length === 0, `tl2053 A1 ${locale}: retired explanation keys are gone${leftover.length ? ` (left: ${leftover.join(", ")})` : ""}`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
