// Run: tsx src/__tests__/task707-compact-model.test.ts
// 任务 707 + tl2002: the cold-compaction target (「冷压缩模型」= the
// miss-scenario serving model) must survive a settings save and reach the
// runtime. This harness pins the frontend half of the tl2002 contract —
// lab switch retired (no card, no setter, no toml key render), model-preference
// row ALWAYS visible (常驻化), bridge shape, types, the three-locale key set,
// and the Go-side hot/cold dispatch seams.
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { LAB_TIER_COUNTS } from "../lib/experimentTiers";

let passed = 0;
function ok(cond: boolean, label: string) {
  if (!cond) {
    process.stderr.write(`FAIL ${label}\n`);
    process.exitCode = 1;
    return;
  }
  passed += 1;
  process.stdout.write(`  PASS  ${label}\n`);
}

const here = path.dirname(fileURLToPath(import.meta.url));
const frontendRoot = path.resolve(here, "..", "..");
const repoRoot = path.resolve(frontendRoot, "..", "..");
// 任务724/1134:卡行/选择器/提示迁 ExperimentalLabSection(拼接读源,1134 判例)。
const panel = fs.readFileSync(path.join(frontendRoot, "src/components/SettingsPanel.tsx"), "utf8")
  + fs.readFileSync(path.join(frontendRoot, "src/components/ExperimentalLabSection.tsx"), "utf8");
const layoutDefault = fs.readFileSync(path.join(frontendRoot, "src/lab/labLayoutDefault.ts"), "utf8");
const yaml = fs.readFileSync(path.join(frontendRoot, "src/lab/lab-layout.yaml"), "utf8");
const view = fs.readFileSync(path.join(frontendRoot, "src/lib/settingsViewTypes.ts"), "utf8");
const types = fs.readFileSync(path.join(frontendRoot, "src/lib/types.ts"), "utf8");
const bridge = fs.readFileSync(path.join(frontendRoot, "src/lib/bridge.ts"), "utf8");
const tiers = fs.readFileSync(path.join(frontendRoot, "src/lib/experimentTiers.ts"), "utf8");
const zh = fs.readFileSync(path.join(frontendRoot, "src/locales/zh.ts"), "utf8");
const en = fs.readFileSync(path.join(frontendRoot, "src/locales/en.ts"), "utf8");
const zhTw = fs.readFileSync(path.join(frontendRoot, "src/locales/zh-TW.ts"), "utf8");
const settingsApp = fs.readFileSync(path.join(repoRoot, "desktop/settings_app.go"), "utf8");
const settingsPrefs = fs.readFileSync(path.join(repoRoot, "desktop/binds_settings.go"), "utf8");
const goConfig = fs.readFileSync(path.join(repoRoot, "internal/config/config.go"), "utf8");
const goEdit = fs.readFileSync(path.join(repoRoot, "internal/config/edit.go"), "utf8");
const goRender = fs.readFileSync(path.join(repoRoot, "internal/config/render.go"), "utf8");
const goSnapshot = fs.readFileSync(path.join(repoRoot, "internal/config/model_runtime_snapshot.go"), "utf8");
const goBoot = fs.readFileSync(path.join(repoRoot, "internal/boot/boot.go"), "utf8");
const goAgentModel = fs.readFileSync(path.join(repoRoot, "internal/agent/compact_model.go"), "utf8");
const goAgentCompact = fs.readFileSync(path.join(repoRoot, "internal/agent/compact.go"), "utf8");

console.log("\ntask 707 + tl2002 cold compaction model: persistence + render + dispatch contract");

// 1. Lab surface retired (tl2002 常驻化): no card, no member row, no light key.
{
  const safety = layoutDefault.slice(layoutDefault.indexOf('id: "safetyCostControl"'), layoutDefault.indexOf('id: "modelStrategy"'));
  ok(!safety.includes('"compactModel"'), "layout default no longer hosts the compactModel lab member");
  const yamlSafety = yaml.slice(yaml.indexOf("id: safetyCostControl"), yaml.indexOf("id: modelStrategy"));
  ok(!/onKeys:\s*\[[^\]]*\bexperimentalCompactModel\b[^\]]*\]/.test(yamlSafety),
    "safetyCostControl light no longer covers the retired switch key");
  ok(!yamlSafety.includes("id: compactModel"), "lab yaml no longer carries the compactModel member");
  ok(!panel.includes('labLabel("compactModel"') && !panel.includes("app.SetExperimentalCompactModel("),
    "no lab card renders the retired switch through its setter");
}

// 2. Model-preference row: ALWAYS visible (恒显, no switch dependency), persists
//    through SetCompactModel. An empty pick keeps compaction on the conversation
//    model.
ok(
  !panel.includes("Boolean(s.experimentalCompactModel) && (") &&
    panel.includes("await app.SetCompactModel(ref)") &&
    panel.includes('t("settings.compactModelPreference.none")') &&
    panel.indexOf('t("settings.compactModelPreference")') > -1,
  "model preferences host the cold-compaction row unconditionally (tl2002 常驻化)",
);

// 3. Bridge contract: only the target setter remains (the retired switch's
//    setter is gone from the declaration and the dev mock).
ok(
  !bridge.includes("SetExperimentalCompactModel") &&
    bridge.includes("SetCompactModel(model: string): Promise<void>;") &&
    // tl2116 mock 拆分：mock 实现断言改读 bridgeBrowserMock.ts（rot154 批1）。
    fs.readFileSync(path.join(repoRoot, "desktop/frontend/src/lib/bridgeBrowserMock.ts"), "utf8").includes("async SetCompactModel() {}"),
  "bridge declares and stubs only the target setter",
);

// 4. Go chain: retired switch = struct field fully retired (tl2041: the decode-only
//    tombstone is gone; leftover lines warn via the deprecated-key list; only the
//    historical comment may still name it), target
//    setter, gateless CompactModelLive, render lines, both settings views, App setter.
ok(!goConfig.includes("ExperimentalCompactModel bool") && !goConfig.includes('toml:"experimental_compact_model"'), "config carries no retired-switch field (tl2041: tombstone deleted; comment mentions allowed)");
ok(goConfig.includes('CompactModel string `toml:"compact_model"`'), "config key compact_model");
ok(!goEdit.includes("func (c *Config) SetExperimentalCompactModel(enabled bool) error") && goEdit.includes("func (c *Config) SetCompactModel(model string) error") && goEdit.includes("func (c *Config) CompactModelLive() string"), "config keeps the target setter + CompactModelLive, switch setter retired");
ok(!goRender.includes("experimental_compact_model = %v") && goRender.includes(`compact_model = %q`), "render.go emits only the target key (fixed-key-set rule)");
ok(
  !(settingsApp.match(/ExperimentalCompactModel bool\s+`json:"experimentalCompactModel"`/g) ?? []).length,
  "retired switch gone from both settings views",
);
ok(
  // tl2058/tl2065：双 settings 视图结构迁 internal/desktop/settingsview/views.go
  // ——正钉改读新家；retired-switch 负钉仍读 settings_app.go（rot154 批2）。
  (fs.readFileSync(path.join(repoRoot, "desktop/internal/desktop/settingsview/views.go"), "utf8").match(/CompactModel\s+string `json:"compactModel"`/g) ?? []).length === 2,
  "both settings views carry compactModel (81/123 both-views lesson)",
);
ok(!settingsPrefs.includes("func (a *App) SetExperimentalCompactModel(") && settingsPrefs.includes("func (a *App) SetCompactModel(model string) error"), "App keeps only the target setter");

// 5. Runtime reach: the boot assembly arms the cold destination (gateless), the
//    fingerprint carries the target (the tombstone no longer participates), and
//    the agent dispatches by lane.
ok(/CompactModel:\s+compactModelDestinationFromConfig\(cfg\)/.test(goBoot) && goBoot.includes("CompactModelPricing: compactModelPricingFromConfig(cfg)"), "boot arms CompactModel + pricing");
ok(goSnapshot.includes("c.Agent.CompactModel") && !goSnapshot.includes("c.Agent.ExperimentalCompactModel"), "model runtime fingerprint covers the target only (tombstone retired)");
ok(goAgentModel.includes("func (a *Agent) compactionDestinationFor(hot bool)") && goAgentModel.includes("func summaryLaneHot("), "agent resolves the destination per lane (tl2002 shape dispatch)");
ok(goAgentCompact.includes("summaryDest := a.compactionDestinationFor(hot)"), "runSummaryRequest routes the lane destination + usage attribution");

// 6. Tier registration: compactModel is gone from the registry (the counts
//    ratchet stays consistent with the live registry).
ok(!tiers.includes('| "compactModel"') && !tiers.includes('compactModel: "optional"'), "frontend tier registry no longer carries compactModel");
ok(!goRender.includes('{"compactModel", LabTierOptional'), "Go labFeatureTiers: compactModel card retired; compact_model rides compressOpt renderKeys");
ok(goRender.includes('"experimental_proactive_compact", "experimental_cold_cache_compact", "compact_model"'), "compressOpt renderKeys carry the compact_model family key (477 家族子键先例)");
{
  const optionalCount = (tiers.match(/: "optional",/g) ?? []).length;
  // tl1569 第4轮档位整治把多键 optional→recommended（14 optional 实测）——
  // 棘轮下限随整治换代，自洽断言（LAB_TIER_COUNTS ≡ 活注册表）语义不变（rot154 批2）。
  ok(optionalCount >= 14 && LAB_TIER_COUNTS.optional === optionalCount,
    "LAB_TIER_COUNTS optional matches the live register distribution (tl1569 round-4 floor)");
}

// 7. Locales: all three languages carry the renamed key set (「冷压缩模型」)
//    and no longer carry the retired switch-only keys.
for (const [name, dict] of [["zh", zh], ["en", en], ["zh-TW", zhTw]] as const) {
  const keys = [
    '"settings.compactModelPreference"',
    '"settings.compactModelPreferenceHelp"',
    '"settings.compactModelPreference.none"',
  ];
  const missing = keys.filter((k) => !dict.includes(k));
  ok(missing.length === 0, `${name} locale carries the cold-model keys (missing: ${JSON.stringify(missing)})`);
  const retired = ['"settings.compactModel"', '"settings.compactModelHint"', '"settings.compactModel.on"'];
  const leftover = retired.filter((k) => dict.includes(k));
  ok(leftover.length === 0, `${name} locale drops the retired switch keys (leftover: ${JSON.stringify(leftover)})`);
}
ok(zh.includes('"settings.compactModelPreference": "冷压缩模型"'), "zh renames the item 冷压缩模型");
ok(zhTw.includes('"settings.compactModelPreference": "冷壓縮模型"'), "zh-TW renames the item 冷壓縮模型");
ok(en.includes('"settings.compactModelPreference": "Cold compaction model"'), "en renames the item Cold compaction model");
ok(zh.includes("仅用于无法命中缓存的压缩请求") && zh.includes("热压缩自动走对话模型"), "zh tooltip pins the miss-scenario semantics");
ok(en.includes("cannot hit the prompt cache") && en.includes("hot compaction automatically serves on the conversation model"), "en tooltip pins the miss-scenario semantics");
ok(zhTw.includes("無法命中快取的壓縮請求") && zhTw.includes("熱壓縮自動走對話模型"), "zh-TW tooltip pins the miss-scenario semantics");

// 8. Frontend types mirror the settings view (target only).
ok(
  !types.includes("experimentalCompactModel?: boolean") && types.includes("compactModel?: string") &&
    !view.includes("experimentalCompactModel?: boolean") && view.includes("compactModel?: string"),
  "SettingsView types expose the target only (switch retired)",
);

process.stdout.write(`\n${passed}/${passed} passed\n`);
if (process.exitCode) {
  process.exit(1);
}
process.stdout.write("task 707 + tl2002 contract complete\n");
