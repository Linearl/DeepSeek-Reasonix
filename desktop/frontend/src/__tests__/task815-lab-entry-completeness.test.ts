// Run: npx tsx src/__tests__/task815-lab-entry-completeness.test.ts
// 任务 815 acceptance harness (实验室 UI 完整性补全——「config 键有渲染表
// 但无 lab 卡片」检查条目的锚测试)：
//  ① bash_heavy_guard（575 本尊）全链路：Go setter/视图/readback、bridge
//     接口+mock、pane 行、灯谓词、yaml+default onKeys、Go renderKeys 家族
//     登记（自豁免表迁入 optimisticParallel）、三语 locale；
//  ② editEvidenceRelaxed（789 预留登记窗口）：同上全链路 + Go 侧转正入表
//     （editEvidenceRelaxed 条目，未稳定档）；
//  ③ 补灯四键（半缺口收口——pane 行早已交付、卡灯漏接）：cascade_approval /
//     active_tab_resident / fallback_model 三键的 yaml onKeys + labLightKeys
//     谓词；collab_background_delivery 定档不建卡（boot-resolved 豁免理由）；
//  ④ REASONIX.md 交付检查条目在位（config 键有渲染表必须有实验室入口）。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const frontendSrc = fileURLToPath(new URL("../", import.meta.url));
const repoRoot = fileURLToPath(new URL("../../../..", import.meta.url));
const read = (p: string) => readFileSync(`${frontendSrc}${p}`, "utf8");

// tl1309 预存红修正：tl1134 实验室 chunk 拆分后 bashHeavyGuard /
// editEvidenceRelaxed / active_tab_resident 的 pane 行都落在懒加载的
// ExperimentalLabSection.tsx（SettingsPanel 只挂 rail 与分派）——本测试的
// panel 读面漏跟拆分，基线上四个 pin 假红。对齐 722/562/621 同款三文件拼接。
const panel = read("components/SettingsPanel.tsx") + "\n" + read("components/ExperimentalLabSection.tsx") + "\n" + read("lab/labPaneRegistry.ts");
const bridge = read("lib/bridge.ts");
// tl2116 mock 拆分：mock 实现断言改读 bridgeBrowserMock.ts（rot154 批1）。
const bridgeMock = read("lib/bridgeBrowserMock.ts");
const viewTypes = read("lib/settingsViewTypes.ts");
const types = read("lib/types.ts");
const lightKeys = read("lab/labLightKeys.ts");
const yaml = read("lab/lab-layout.yaml");
const labDefault = read("lab/labLayoutDefault.ts");
const goRender = readFileSync(`${repoRoot}/internal/config/render.go`, "utf8");
const goEdit = readFileSync(`${repoRoot}/internal/config/edit.go`, "utf8");
const goPrefs = readFileSync(`${repoRoot}/desktop/binds_settings.go`, "utf8");
// tl2058/tl2065：双 settings 视图结构迁 internal/desktop/settingsview/views.go——并集读（rot154 批2）。
const goSettingsApp = readFileSync(`${repoRoot}/desktop/settings_app.go`, "utf8") +
  readFileSync(`${repoRoot}/desktop/internal/desktop/settingsview/views.go`, "utf8");
const reasonix = readFileSync(`${repoRoot}REASONIX.md`, "utf8");

console.log("\ntask 815 lab entry completeness (config key ↔ lab entry)");

// ── ① bash_heavy_guard 全链路 ──
{
  const steps = [
    ["Go config setter", goEdit.includes("func (c *Config) SetExperimentalBashHeavyGuard(enabled bool) error")],
    ["Go App setter", goPrefs.includes("func (a *App) SetExperimentalBashHeavyGuard(enabled bool) error")],
    ["Go settings-view field + readback", goSettingsApp.includes("ExperimentalBashHeavyGuard bool `json:\"experimentalBashHeavyGuard\"`") && goSettingsApp.includes("view.ExperimentalBashHeavyGuard = cfg.Sandbox.ExperimentalBashHeavyGuard")],
    ["bridge interface", bridge.includes("SetExperimentalBashHeavyGuard(enabled: boolean): Promise<void>;")],
    ["bridge mock", bridgeMock.includes("async SetExperimentalBashHeavyGuard() {},")],
    ["view-types field", viewTypes.includes("experimentalBashHeavyGuard?: boolean;")],
    ["types field", types.includes("experimentalBashHeavyGuard?: boolean;")],
    ["pane row wires the setter", panel.includes("app.SetExperimentalBashHeavyGuard(on)")],
    ["pane row reads the view field", panel.includes("Boolean(s.experimentalBashHeavyGuard) === on")],
    ["light predicate", lightKeys.includes("experimentalBashHeavyGuard: (s: SettingsView) => Boolean(s.experimentalBashHeavyGuard)")],
    // tl1309：optimisticParallel 散条并入 contextGovernance 卡——两键随迁为
    // 该卡 onKeys 尾段（灯语义不变：任一非默认即亮，卡=成员灯并集）。
    ["yaml light ref (contextGovernance onKeys tail)", yaml.includes("optimisticWrite, experimentalBashHeavyGuard]")],
    ["default light ref (contextGovernance onKeys tail)", /"experimentalActiveTabResident",\s*"optimisticWrite",\s*"experimentalBashHeavyGuard",/.test(labDefault)],
    ["Go renderKeys family (exemption dropped)", goRender.includes('"optimistic_write", "experimental_bash_heavy_guard"') && !goRender.includes('"experimental_bash_heavy_guard":')],
    ["locale zh/en/zh-TW", ["locales/zh.ts", "locales/en.ts", "locales/zh-TW.ts"].every((f) => read(f).includes('"settings.bashHeavyGuardHint"'))],
  ] as const;
  for (const [label, hit] of steps) ok(Boolean(hit), `bash_heavy_guard: ${label}`);
}

// ── ② editEvidenceRelaxed（789 登记窗口收口）──
{
  const steps = [
    ["Go config setter", goEdit.includes("func (c *Config) SetExperimentalEditEvidenceRelaxed(enabled bool) error")],
    ["Go App setter", goPrefs.includes("func (a *App) SetExperimentalEditEvidenceRelaxed(enabled bool) error")],
    ["Go settings-view field + readback", goSettingsApp.includes("ExperimentalEditEvidenceRelaxed bool `json:\"experimentalEditEvidenceRelaxed\"`") && goSettingsApp.includes("view.ExperimentalEditEvidenceRelaxed = cfg.Agent.ExperimentalEditEvidenceRelaxed")],
    ["bridge interface + mock", bridge.includes("SetExperimentalEditEvidenceRelaxed(enabled: boolean): Promise<void>;") && bridgeMock.includes("async SetExperimentalEditEvidenceRelaxed() {},")],
    ["view-types + types fields", viewTypes.includes("experimentalEditEvidenceRelaxed?: boolean;") && types.includes("experimentalEditEvidenceRelaxed?: boolean;")],
    ["pane row wrapped in labLabel (badge face)", panel.includes('labLabel("editEvidenceRelaxed"')],
    ["pane row wires the setter", panel.includes("app.SetExperimentalEditEvidenceRelaxed(on)")],
    // 任务 992：用户 1018 升可选——本 pin 2026-10-19 随 1005 窗口补同步
    // （992 升档时漏跟，815 交付时点为未稳定）。
    // tl2053 预存红顺手收口：needle 补 tl2041 D 段归属组列（base stash 对照实锤非本件引入）。
    ["Go register entry (exemption dropped)", goRender.includes('{"editEvidenceRelaxed", LabTierRecommended, []string{"experimental_edit_evidence_relaxed"}, "tool-opt"}') && !goRender.includes('"experimental_edit_evidence_relaxed":')],
    ["locale on/off in all three", ["locales/zh.ts", "locales/en.ts", "locales/zh-TW.ts"].every((f) => read(f).includes('"settings.editEvidenceRelaxed.on"'))],
  ] as const;
  for (const [label, hit] of steps) ok(Boolean(hit), `editEvidenceRelaxed: ${label}`);
}

// ── ③ 补灯四键与定档 ──
{
  // tl1741 打回返修（20261122 用户裁定）：cascade_approval 补灯随 sessionCollab
  // 卡体回归 815 原口径——Task 225 键与功能保留，yaml onKeys 与 labLightKeys
  // 谓词在位（宿主卡无主开关，灯=审批回投开即亮）；retired 主键
  // experimental_session_collab 不回灯。
  ok(yaml.includes("onKeys: [experimentalCascadeApproval]") && lightKeys.includes("experimentalCascadeApproval: (s: SettingsView) => Boolean(s.experimentalCascadeApproval)"),
    "cascade_approval light wired on the sessionCollab card (tl1741r2, Task 225 key lives on)");
  ok(!yaml.includes("experimentalSessionCollab,") && !lightKeys.includes("experimentalSessionCollab: (s: SettingsView)"),
    "retired sessionCollab master key stays out of the light registry (tl1741 removal stands)");
  // tl1309：contextGovernance onKeys 尾段扩为乐观并行两键——本 pin 的
  // 「数组以 active_tab_resident 收尾」needle 随迁（灯键本身仍在数组中）。
  ok(yaml.includes("experimentalCacheTuning, experimentalActiveTabResident, optimisticWrite") && lightKeys.includes("experimentalActiveTabResident: (s: SettingsView) => Boolean(s.experimentalActiveTabResident)"),
    "active_tab_resident light wired (contextGovernance card, Task 347 row)");
  ok(yaml.includes("onKeys: [experimentalHighSpeedModel, experimentalFallbackModel]") && lightKeys.includes("experimentalFallbackModel: (s: SettingsView) => Boolean(s.experimentalFallbackModel)"),
    "fallback_model light wired (modelStrategy card, 722 点1 row)");
  // collab_background_delivery：定档不建卡——boot-resolved（collab_drain_gate
  // 快照，翻转重启才生效），config-only 是合理形态（B 档口径）。
  ok(goRender.includes("experimental_collab_background_delivery") && goRender.includes("boot-resolved"),
    "collab_background_delivery stays config-only with the boot-resolved reason");
  // homePointer 卡文案不再带「（实验）」标记（621 徽章口径：档位只走 TierBadge）。
  ok(!["locales/zh.ts", "locales/en.ts", "locales/zh-TW.ts"].some((f) => /（实验）|\(experimental\)|（實驗）/.test(read(f))),
    "no experimental-text marker in any locale (621 badge discipline)");
}

// ── ④ REASONIX.md 交付检查条目 ──
{
  // tl2025 REASONIX.md 精简重写：原「must have a lab (task 815)」表述收拢为
  // 「needs a lab entry + Gates 门禁指针」（语义等价；tl2039 预存红收口随件换锚）。
  ok(reasonix.includes("needs a lab entry") && reasonix.includes("experimental_ledger_gate_test.go"),
    "REASONIX.md carries the render-table→lab-entry delivery check (tl2025 wording)");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
