// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/task979-capability-groups-switch.test.ts
// tl2179 retirement harness（原任务 979 开关验收随开关退役整体反转）：
// 能力组披露 + session_hub 聚合（953/954/955 三件共用一键）经用户 20261211
// 拍板按实验室开关退役判据一转正——开关本体（config 键/setter/UI 行/灯键/
// yaml 成员行/三语标签）全撤，能力常开；九件协作工具撤出模型暴露面（模型
// 唯一入口 = session_hub 的九个 action），实现保留为委托底层。
// 每个原链路点断言「已消失」+ 常开锚点断言「仍在」——破坏即红对偶。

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

// 45381165f(任务1134)后 capabilityGroups 卡行在 ExperimentalLabSection(拼接读源)。
const panel = read("components/SettingsPanel.tsx") + read("components/ExperimentalLabSection.tsx");
const bridge = read("lib/bridge.ts");
const bridgeMock = read("lib/bridgeBrowserMock.ts");
const viewTypes = read("lib/settingsViewTypes.ts");
const types = read("lib/types.ts");
const lightKeys = read("lab/labLightKeys.ts");
const yaml = read("lab/lab-layout.yaml");
const labDefault = read("lab/labLayoutDefault.ts");
const tiers = read("lib/experimentTiers.ts");
const goEdit = readFileSync(`${repoRoot}/internal/config/edit.go`, "utf8");
const goConfig = readFileSync(`${repoRoot}/internal/config/config.go`, "utf8");
const goSettingsApp = readFileSync(`${repoRoot}/desktop/settings_app.go`, "utf8");
const goBinds = readFileSync(`${repoRoot}/desktop/binds_settings.go`, "utf8");
const goRender = readFileSync(`${repoRoot}/internal/config/render.go`, "utf8");
const goBoot = readFileSync(`${repoRoot}/internal/boot/boot.go`, "utf8");
const goPreset = readFileSync(`${repoRoot}/internal/boot/agent_preset.go`, "utf8");
const goKeyWarn = readFileSync(`${repoRoot}/internal/config/config_key_warn.go`, "utf8");
const goCapGroups = readFileSync(`${repoRoot}/internal/capability/groups.go`, "utf8");

console.log("\ntl2179 capability-groups switch retirement: switch gone, capability always on");

// ── ① UI 写入链路整体消失 ──
{
  const gone = [
    ["pane switch row retired", !panel.includes("SetExperimentalCapabilityGroups") && !panel.includes("experimentalCapabilityGroups") && !panel.includes('labLabel("capabilityGroups"')],
    ["bridge interface method retired", !bridge.includes("SetExperimentalCapabilityGroups")],
    ["bridge mock method retired", !bridgeMock.includes("SetExperimentalCapabilityGroups")],
    ["view-types field retired", !viewTypes.includes("experimentalCapabilityGroups")],
    ["types field retired", !types.includes("experimentalCapabilityGroups")],
    ["Go config setter retired", !goEdit.includes("SetExperimentalCapabilityGroups")],
    ["Go App setter retired", !goBinds.includes("SetExperimentalCapabilityGroups")],
    ["Go config field retired", !goConfig.includes("ExperimentalCapabilityGroups bool")],
    ["Go settings readback retired", !goSettingsApp.includes("ExperimentalCapabilityGroups")],
  ] as const;
  for (const [label, hit] of gone) ok(Boolean(hit), `retire: ${label}`);
}

// ── ② 常开锚点（原门控链路反转）──
{
  const pins = [
    ["session_hub registers unconditionally", goBoot.includes("reg.Add(agent.NewSessionHubTool(sessionHubTargetsFromRegistry(reg)))")],
    ["providerSurfaceExtras no longer carries session_hub", !goBoot.includes('extras = append(extras, "session_hub")')],
    ["session_hub joins the unified provider surface", goPreset.includes('"session_hub"')],
    ["nine collab tools hub-fronted in the capability catalog", goCapGroups.includes("sessionHubFrontedTools") && goCapGroups.includes('"talk_to_session"') && goCapGroups.includes('"extend_research_budget"')],
    ["Go boot test pins the always-on contract", readFileSync(`${repoRoot}/internal/boot/session_hub_boot_test.go`, "utf8").includes("TestSessionHubAlwaysOnRegistrationAndVisibility")],
    ["Go boot test pins the panel-gate red test", readFileSync(`${repoRoot}/internal/boot/session_hub_boot_test.go`, "utf8").includes("TestSessionHubPanelGateNarrowsActions")],
    ["config_key_warn carries the legacy-key entry", goKeyWarn.includes('"agent.experimental_capability_groups"') && goKeyWarn.includes("tl2179")],
  ] as const;
  for (const [label, hit] of pins) ok(Boolean(hit), `always-on: ${label}`);
}

// ── ③ lab 登记清账（档位/灯/yaml/渲染表全撤）──
{
  ok(!tiers.includes('"capabilityGroups"') && !tiers.includes("capabilityGroups:"),
    "tier register drops the capabilityGroups id");
  ok(!lightKeys.includes("experimentalCapabilityGroups"), "light predicate retired");
  ok(!yaml.includes("- id: capabilityGroups") && !yaml.includes("labelKey: settings.capabilityGroups"),
    "lab-layout.yaml member row retired (tombstone comments aside)");
  ok(!labDefault.includes('id: "capabilityGroups"'), "built-in default row retired");
  ok(yaml.includes("onKeys: [experimentalToolOptimizations, experimentalMultiEditInjection]") &&
     labDefault.includes('onKeys: ["experimentalToolOptimizations", "experimentalMultiEditInjection"]'),
    "hub card light narrows to the two surviving keys in both layout sources");
  ok(!goRender.includes('"experimental_capability_groups"') && !goRender.includes('id == "capabilityGroups"'),
    "Go render table drops the entry (表A 清账)");
  ok(goRender.includes("tl2179"), "Go render table leaves the retirement tombstone");
}

// ── ④ 三语标签退役 ──
{
  const keys = [
    "settings.capabilityGroups",
    "settings.capabilityGroupsHint",
    "settings.capabilityGroups.on",
    "settings.capabilityGroups.off",
    "settings.capabilityGroups.risk",
  ];
  for (const locale of ["zh", "zh-TW", "en"]) {
    const src = read(`locales/${locale}.ts`);
    const leaked = keys.filter((k) => src.includes(`"${k}"`));
    ok(leaked.length === 0, `${locale} drops all capabilityGroups keys${leaked.length ? ` (leaked ${leaked.join(", ")})` : ""}`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
