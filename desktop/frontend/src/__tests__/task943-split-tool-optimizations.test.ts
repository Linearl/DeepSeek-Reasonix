// Run: npx tsx src/__tests__/task943-split-tool-optimizations.test.ts
// 任务 943 acceptance harness (实验开关拆分：编辑读回 readBack × multi_edit 直注直注):
//  ① Go config: the new key experimental_multi_edit_injection is a *bool with
//     the migration fallback (absent key falls back to the legacy family key
//     so legacy family-on configs keep the injection face), the setter
//     materializes a non-nil value, the render line is conditional, and the
//     tier register carries the new entry (optional) while the family entry
//     stays recommended;
//  ② Go boot: providerSurfaceExtras reads MultiEditInjectionEnabled; the
//     readBack face (addBuiltins / Workspace) still resolves through the
//     family key; the forward/reverse real-build captures exist;
//  ③ desktop bridge: both settings views carry the *bool field, the App
//     setter exists, and bridge.ts declares + mocks it;
//  ④ frontend panel: the pane union + whitelist carry the new card id, the
//     card renders the SAME fallback chain as the Go side
//     (injection ?? family ?? true) and writes through its own setter, the
//     lab light predicate matches, and the lab layout (default + yaml)
//     carries the standalone rail entry at the optional tier;
//  ⑤ locale: all three dialects carry the new card keys (label/hint/on/off/
//     risk) and the family hint no longer claims the injection effect.

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { EXPERIMENT_FEATURE_TIERS, isTierFeatureId } from "../lib/experimentTiers";
import { railTiersForDefault } from "../lab/labLayout";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const frontendSrc = fileURLToPath(new URL("../", import.meta.url));
const repoRoot = fileURLToPath(new URL("../../../..", import.meta.url));
const read = (p: string) => readFileSync(`${frontendSrc}${p}`, "utf8");
const readRepo = (p: string) => readFileSync(`${repoRoot}${p}`, "utf8");

console.log("\ntask 943 split: readBack × multi_edit injection as independent switches");

// ① Go config: field + fallback + setter + conditional render + tier entry.
{
  const cfg = readRepo("internal/config/config.go");
  ok(cfg.includes("ExperimentalMultiEditInjection *bool `toml:\"experimental_multi_edit_injection\"`"),
    "config carries the new *bool field");
  ok(cfg.includes("func (c *Config) MultiEditInjectionEnabled() bool"),
    "MultiEditInjectionEnabled helper exists");
  ok(cfg.includes("return c.ToolOptimizationsEnabled()"),
    "absent injection key falls back to the family key (migration)");
  // 族键注释收窄为 readBack 面（迁移注释存在）。
  ok(cfg.includes("943（迁移收窄）"), "family key carries the task-943 migration note");
  const edit = readRepo("internal/config/edit.go");
  ok(edit.includes("c.Agent.ExperimentalMultiEditInjection = &enabled"),
    "setter materializes a non-nil value");
  const render = readRepo("internal/config/render.go");
  ok(render.includes("if c.Agent.ExperimentalMultiEditInjection != nil {"),
    "render is conditional (absent key never bakes the fallback)");
  ok(render.includes("experimental_multi_edit_injection = %v"),
    "render table emits the new key (81/123 lost-save rule)");
  // tl2041 D 段给 labFeatureTiers 条目加 owner/组列——needle 随件跟齐（rot154 批2）。
  ok(render.includes(`{"multiEditInjection", LabTierRecommended, []string{"experimental_multi_edit_injection"}, "tool-opt"}`),
    "Go tier register carries multiEditInjection at the optional tier");
  ok(render.includes(`{"toolOptimizations", LabTierRecommended, []string{"experimental_tool_optimizations"}, "tool-opt"}`),
    "family tier entry stays recommended (783④ 转正不变)");
}

// ② Go boot: extras gate + readBack face + real-build captures.
{
  const boot = readRepo("internal/boot/boot.go");
  ok(boot.includes(`if cfg.MultiEditInjectionEnabled() {
		extras = append(extras, "multi_edit")`), "extras gate reads the split injection helper");
  // 1ec3f5af3(tl1218,2026-10-28)给 readBack 调用追加第三参 multiEditSkipFailed;
  // 保证不变:readBack 仍经族键 ToolOptimizationsEnabled() 解析。
  ok(boot.includes(`fileWriteReceipt, cfg.ToolOptimizationsEnabled(), cfg.MultiEditSkipFailedEnabled())`),
    "readBack face still resolves through the family key");
  const ws = readRepo("internal/tool/builtin/workspace.go");
  ok(ws.includes("readBack: w.ToolOptimizations}"),
    "Workspace edit tools still light readBack from the family field");
  const extrasTest = readRepo("internal/boot/provider_surface_extras_test.go");
  ok(extrasTest.includes("TestBootRequestReadBackOnInjectionExplicitlyOff"),
    "forward-split real-build capture exists (readBack on, injection off)");
  ok(extrasTest.includes("TestBootRequestInjectionOnFamilyExplicitlyOff"),
    "reverse-split real-build capture exists (injection on, readBack off)");
  ok(extrasTest.includes("task-943 migration fallback"),
    "extras matrix re-pins the migration fallback");
  const cfgTest = readRepo("internal/config/multi_edit_injection_943_test.go");
  ok(cfgTest.includes("TestMultiEditInjectionFallbackSemantics"),
    "config-layer fallback matrix test exists");
  ok(cfgTest.includes("TestRenderEmitsSplitKeysConditionally"),
    "config-layer conditional render test exists");
}

// ③ desktop views + bridge.
{
  // tl2058/tl2065：双 settings 视图结构迁 internal/desktop/settingsview/views.go，
  // App setter 迁 binds_settings.go——并集读（rot154 批2）。
  const app = readRepo("desktop/settings_app.go") + readRepo("desktop/internal/desktop/settingsview/views.go");
  const occurrences = app.split("ExperimentalMultiEditInjection *bool `json:\"experimentalMultiEditInjection\"`").length - 1;
  ok(occurrences === 2, `both settings views carry the new *bool field (found ${occurrences})`);
  ok(app.includes("view.ExperimentalMultiEditInjection = cfg.Agent.ExperimentalMultiEditInjection"),
    "Settings() readback passes the pointer through");
  ok(app.includes("ExperimentalMultiEditInjection: cfg.Agent.ExperimentalMultiEditInjection"),
    "startup view readback passes the pointer through");
  const prefs = readRepo("desktop/binds_settings.go");
  ok(prefs.includes("func (a *App) SetExperimentalMultiEditInjection(enabled bool) error"),
    "App setter exists");
  const bridge = read("lib/bridge.ts");
  ok(bridge.includes("SetExperimentalMultiEditInjection(enabled: boolean): Promise<void>;"),
    "bridge interface declares the setter");
  // tl2116 mock 拆分：mock 实现断言改读 bridgeBrowserMock.ts（rot154 批1）。
  ok(read("lib/bridgeBrowserMock.ts").includes("async SetExperimentalMultiEditInjection() {}"),
    "browser mock implements the setter");
  for (const file of ["lib/settingsViewTypes.ts", "lib/types.ts"]) {
    const src = read(file);
    ok(src.includes("experimentalMultiEditInjection?: boolean | null;"), `${file} declares the nullable field`);
  }
  const desktopTest = readRepo("desktop/settings_multi_edit_injection_943_test.go");
  ok(desktopTest.includes("TestSettingsViewMultiEditInjectionThreeStates"),
    "desktop three-state view test exists");
  ok(desktopTest.includes("TestMultiEditInjectionFallsBackToLegacyFamilyKey"),
    "desktop migration fallback test exists");
}

// ④ frontend panel wiring: union + whitelist + card + light + layout + tiers.
// 任务 971：multiEditInjection 独立卡退役为 toolOptimizations 聚合页成员行——
// 语义断言（独立键/setter/回落链/档位/灯）逐条保持，结构断言（独立 pane/
// rail 入口）随聚合更新。
{
  // 45381165f(任务1134)后 multiEditInjection/toolOptimizations 卡行迁
// ExperimentalLabSection(拼接读源);971 退役面的三个「不再含」负钉在拼接源上
// 仍成立(labSection 亦不含 union/白名单/独立卡分支字面)。
const panel = read("components/SettingsPanel.tsx") + read("components/ExperimentalLabSection.tsx");
  // 971：独立 pane 退役——union 与 whitelist 均不再含 multiEditInjection。
  ok(!panel.includes(`  | "multiEditInjection"`), "pane id union retired multiEditInjection (971 aggregation)");
  ok(!panel.includes(`  "multiEditInjection",`), "pane whitelist retired multiEditInjection (971 aggregation)");
  ok(!panel.includes('{selected === "multiEditInjection" && ('), "standalone card branch retired (971 aggregation)");
  // 语义保持：卡片显示与 Go 侧同一条回落链。
  ok(panel.includes("(s.experimentalMultiEditInjection ?? (s.experimentalToolOptimizations ?? true)) === on"),
    "card renders the SAME fallback chain as the Go side");
  ok(panel.includes('app.SetExperimentalMultiEditInjection(on)'),
    "card writes through its own setter");
  ok(panel.includes('labLabel("multiEditInjection"'), "card label carries the tier badge");
  ok(panel.includes('t("settings.multiEditInjection.risk")'), "card carries its own risk line");
  ok(panel.includes("setRestartNeeded(true)"), "card marks restart-needed on save");
  // A 卡不再提注入面（收窄为 readBack）——971 聚合后注入 hint 仍在 toolOptimizations
  // pane 内（晚于 readBack 行），回落链独立语义不变。
  ok(panel.indexOf('labLabel("toolOptimizations"') < panel.indexOf("settings.multiEditInjectionHint"),
    "the injection hint lives inside the hub pane, after the readBack row");
  const lightKeys = read("lab/labLightKeys.ts");
  ok(lightKeys.includes("s.experimentalMultiEditInjection ?? (s.experimentalToolOptimizations ?? true)"),
    "lab light predicate matches the fallback chain");
  const layoutDefault = read("lab/labLayoutDefault.ts");
  // 971：multiEditInjection 转为 toolOptimizations 聚合页成员行（optional 档）。
  ok(layoutDefault.includes('{ id: "multiEditInjection", labelKey: "settings.multiEditInjection", tier: "recommended" }') &&
     layoutDefault.indexOf('{ id: "multiEditInjection"') > layoutDefault.indexOf('{ id: "toolOptimizations"'),
    "built-in default layout hosts multiEditInjection as a member row of the hub");
  const yaml = read("lab/lab-layout.yaml");
  ok(yaml.includes("id: multiEditInjection") && yaml.includes("tier: optional"),
    "lab-layout.yaml carries multiEditInjection as a member row");
  // 徽章注册表（前端镜像）——语义不变。
  ok(isTierFeatureId("multiEditInjection"), "multiEditInjection is a registered TierFeatureId");
  // tl1487 七组②：multiEditInjection 可选→推荐（聚合页全体成员升推荐）。
  ok(EXPERIMENT_FEATURE_TIERS.multiEditInjection === "recommended", "multiEditInjection badges as RECOMMENDED (tl1487 七组②)");
  ok(EXPERIMENT_FEATURE_TIERS.toolOptimizations === "recommended", "toolOptimizations keeps the RECOMMENDED badge");
  // 971：multiEditInjection 不再是独立 rail 入口，其推荐档并入聚合页
  // 卡头聚合输入（toolOptimizations tiers 收敛为单枚 recommended）。
  const tiers = railTiersForDefault("toolOptimizations");
  ok(!tiers.includes("optional") && tiers[0] === "recommended",
    `hub badge aggregates the all-recommended input to 推荐 (tl1487, got ${JSON.stringify(tiers)})`);
}

// ⑤ locale keys in all three dialects + family hint narrowed.
{
  const keys = [
    "settings.multiEditInjection",
    "settings.multiEditInjectionHint",
    "settings.multiEditInjection.on",
    "settings.multiEditInjection.off",
    "settings.multiEditInjection.risk",
  ];
  for (const locale of ["zh", "zh-TW", "en"]) {
    const src = read(`locales/${locale}.ts`);
    const missing = keys.filter((key) => !src.includes(`"${key}"`));
    ok(missing.length === 0, `${locale} carries all 5 new keys (missing: ${JSON.stringify(missing)})`);
  }
  // 族卡 hint 不再宣称「族开启时 multi_edit 进入模型可见列表」的旧双效果口径。
  const zh = read("locales/zh.ts");
  ok(!zh.includes("「工具优化」族（两项效果）"), "zh family hint no longer claims the two-effect family");
  ok(zh.includes("本卡不再控制模型可见工具列表"), "zh family hint states the split");
  const en = read("locales/en.ts");
  ok(!en.includes("Tool-optimization family (two effects)"), "en family hint no longer claims the two-effect family");
  const tw = read("locales/zh-TW.ts");
  ok(!tw.includes("「工具最佳化」族（兩項效果）"), "zh-TW family hint no longer claims the two-effect family");
}

console.log(`\n  ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
