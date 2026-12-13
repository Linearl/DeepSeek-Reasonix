// Run: tsx src/__tests__/task705-collab-autofold.test.ts
// 任务 705: the cross-session message auto-fold switch must survive a settings
// save — the lab render table is a fixed key set and a missing entry silently
// drops the save (81/123 lost-save lesson). This harness pins the frontend
// half of the contract: render table entry, detail pane wiring, bridge shape,
// tier registration (optional), the store feed, the Message render hook, and
// the fold gate itself (threshold + first-line preview).
import assert from "node:assert";
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
// tl1844：LAB_TIER_COUNTS 改活注册表归并导出（无常量字面可 grep），下界钉的
// 文本正则取值换代为常量导入取值（语义不变，见下方钉注）。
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
// 任务724/1134:卡行/setter 迁 ExperimentalLabSection(1134 判例拼接读源)。
const panel = fs.readFileSync(path.join(frontendRoot, "src/components/SettingsPanel.tsx"), "utf8")
  + fs.readFileSync(path.join(frontendRoot, "src/components/ExperimentalLabSection.tsx"), "utf8");
const view = fs.readFileSync(path.join(frontendRoot, "src/lib/settingsViewTypes.ts"), "utf8");
const types = fs.readFileSync(path.join(frontendRoot, "src/lib/types.ts"), "utf8");
const bridge = fs.readFileSync(path.join(frontendRoot, "src/lib/bridge.ts"), "utf8");
// tl2206 P1 断言换代（task705-A 预存红收口）：stub 实体随 mock 面迁
// bridgeBrowserMock.ts（bridge.ts 仅剩接口声明）——bridge stub 断言双侧各钉各面。
const bridgeMock = fs.readFileSync(path.join(frontendRoot, "src/lib/bridgeBrowserMock.ts"), "utf8");
const tiers = fs.readFileSync(path.join(frontendRoot, "src/lib/experimentTiers.ts"), "utf8");
const appTsx = fs.readFileSync(path.join(frontendRoot, "src/App.tsx"), "utf8");
const store = fs.readFileSync(path.join(frontendRoot, "src/store/collabDisplay.ts"), "utf8");
const message = fs.readFileSync(path.join(frontendRoot, "src/components/Message.tsx"), "utf8");
const fold = fs.readFileSync(path.join(frontendRoot, "src/lib/messageFold.ts"), "utf8");
const styles = fs.readFileSync(path.join(frontendRoot, "src/styles.css"), "utf8");
const zh = fs.readFileSync(path.join(frontendRoot, "src/locales/zh.ts"), "utf8");
const en = fs.readFileSync(path.join(frontendRoot, "src/locales/en.ts"), "utf8");
const zhTw = fs.readFileSync(path.join(frontendRoot, "src/locales/zh-TW.ts"), "utf8");
const settingsApp = fs.readFileSync(path.join(repoRoot, "desktop/settings_app.go"), "utf8");
// tl2125 随件修预存红：settings_preferences.go 已退役——App setter 搬到
// binds_settings.go，双视图 json 结构搬到 internal/desktop/settingsview/
// views.go（读路径对齐现状，钉的契约本身不变）。
const settingsPrefs = fs.readFileSync(path.join(repoRoot, "desktop/binds_settings.go"), "utf8");
const settingsViews = fs.readFileSync(path.join(repoRoot, "desktop/internal/desktop/settingsview/views.go"), "utf8");
const goConfig = fs.readFileSync(path.join(repoRoot, "internal/config/desktop_preferences.go"), "utf8");
const goEdit = fs.readFileSync(path.join(repoRoot, "internal/config/edit.go"), "utf8");
const goRender = fs.readFileSync(path.join(repoRoot, "internal/config/render.go"), "utf8");

console.log("\n任务 705 cross-session auto-fold: persistence + render contract");

// 1. Lab render table（任务 722 点3 修订）：不再有独立 rail 入口/独立 pane——
//    折叠开关并入「跨会话协作」卡作为子项（布局默认数据的成员登记），配置键
//    与 setter 不变（纯 UI 归位，同 650 模式）。
ok(
  !panel.includes('{ id: "sessionCollabAutoFold", group:') && !panel.includes('selected === "sessionCollabAutoFold" && ('),
  "no standalone rail entry / pane branch after the 722 fold",
);
{
  const layoutDefault = fs.readFileSync(path.join(frontendRoot, "src/lab/labLayoutDefault.ts"), "utf8");
  const yaml = fs.readFileSync(path.join(frontendRoot, "src/lab/lab-layout.yaml"), "utf8");
  const collabBlock = layoutDefault.slice(layoutDefault.indexOf('id: "sessionCollab"'), layoutDefault.indexOf('id: "fullAccess"'));
  // 案C（2026-11-27 拍板 A1）：sessionCollabAutoFold 可选→推荐（tl1265 级升档，
  // 布局双源+双侧注册表四处同翻；默认关语义不变）。
  ok(collabBlock.includes('id: "sessionCollabAutoFold"') && collabBlock.includes('tier: "recommended"'),
    "layout default hosts sessionCollabAutoFold as a sessionCollab card member");
  const yamlCollab = yaml.slice(yaml.indexOf("id: sessionCollab"), yaml.indexOf("id: fullAccess"));
  ok(yamlCollab.includes("id: sessionCollabAutoFold") && yamlCollab.includes("tier: recommended"),
    "lab-layout.yaml hosts sessionCollabAutoFold as a sessionCollab card member");
}

// 2. Detail pane wires the toggle to the backend setter (round-trip write path;
//    the row now lives inside the sessionCollab card).
ok(
  panel.includes("app.SetExperimentalSessionCollabAutoFold(on)") &&
    panel.indexOf('labLabel("sessionCollabAutoFold"') > panel.indexOf('selected === "sessionCollab" && ('),
  "sessionCollab card hosts the auto-fold row persisting through SetExperimentalSessionCollabAutoFold",
);

// 3. Bridge contract: declared in the AppBindings interface and stubbed in the
//    dev mock. tl2206 P1 断言换代（task705-A 预存红，调研基线双侧静态实锤）：
//    原断言钉 bridge.ts 同时含声明与 `async … {}` stub——stub 实体已随 mock 面
//    迁 bridgeBrowserMock.ts（bridge.ts:2158 只剩接口声明），includes 永假=预存红。
//    换代=声明/stub 各钉各面，契约语义不变（接口在、dev mock 可跑）。
ok(
  bridge.includes("SetExperimentalSessionCollabAutoFold(enabled: boolean): Promise<void>;") &&
    bridgeMock.includes("async SetExperimentalSessionCollabAutoFold() {}"),
  "bridge declares (bridge.ts) and stubs (bridgeBrowserMock.ts) SetExperimentalSessionCollabAutoFold",
);

// 4. Go chain: config key (default false), setter, render line, both settings
//    views, view mapping, and the App-level setter.
ok(goConfig.includes('ExperimentalSessionCollabAutoFold bool `toml:"experimental_session_collab_auto_fold"`'), "config key experimental_session_collab_auto_fold (desktop_preferences, default false)");
ok(goEdit.includes("func (c *Config) SetExperimentalSessionCollabAutoFold(enabled bool) error"), "config setter SetExperimentalSessionCollabAutoFold");
ok(goRender.includes("experimental_session_collab_auto_fold = %v"), "render.go emits the key (fixed-key-set rule)");
ok(
  (settingsViews.match(/ExperimentalSessionCollabAutoFold bool `json:"experimentalSessionCollabAutoFold"`/g) ?? []).length === 2,
  "both settings views carry experimentalSessionCollabAutoFold (81/123 both-views lesson; views now in settingsview/views.go)",
);
ok(settingsApp.includes("view.ExperimentalSessionCollabAutoFold = cfg.Desktop.ExperimentalSessionCollabAutoFold"), "settings view maps the config value");
ok(settingsPrefs.includes("func (a *App) SetExperimentalSessionCollabAutoFold(enabled bool) error"), "App setter persists the switch");

// 5. Tier registration: recommended (原 550 口径可选；案C 2026-11-27 拍板 A1
//    可选→推荐，tl1265 级升档), mirrored on both sides, counts moved 18→19 / 47→48.
ok(tiers.includes('| "sessionCollabAutoFold"') && tiers.includes('sessionCollabAutoFold: "recommended"'), "frontend tier registry: sessionCollabAutoFold = recommended");
// tl2206 P2 断言换代（task705-B 预存红，调研基线双侧静态实锤）：原断言钉三元
// 字面量，labFeatureTiers 已升级四元（组归属字段，internal/config/render.go:178
// 现状末位 `"efficiency"`），三元 includes 永假=预存红；换代=对齐四元现状，
// 档位钉语义不变（recommended+键表）。
ok(goRender.includes('{"sessionCollabAutoFold", LabTierRecommended, []string{"experimental_session_collab_auto_fold"}, "efficiency"}'), "Go labFeatureTiers: sessionCollabAutoFold = recommended (efficiency group)");
// 811 修预存红：这里曾写死 "optional: 22,"，后续每加一个 optional 实验特性
// 就红一次。705 真正要守的是「计数不倒退」——22 是 727 推进后的下界，跌破
// 即说明有人删了登记。tl1844 换代：原文本正则取值（/optional:\s*(\d+),/）
// 随 LAB_TIER_COUNTS 改活注册表归并导出失效 → 常量导入取值，下界语义不变。
// tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：4 键出表 + 4 项升
// 推荐 + 2 项挂已退役档——24→14，有意变更随件下调下界 22→14（棘轮口径
// 不变，跌破即有人删登记）。
ok(LAB_TIER_COUNTS.optional >= 14, `LAB_TIER_COUNTS optional 计数不低于 tl1569 第4轮下界 14（当前 ${LAB_TIER_COUNTS.optional}）`);

// 6. Settings feed: App writes the store once per settings load (and on save).
ok(
  appTsx.includes("setCollabAutoFold(settings.experimentalSessionCollabAutoFold)") &&
    appTsx.includes("experimentalSessionCollabAutoFold?: boolean"),
  "applyDesktopPreferences feeds the collabDisplay store",
);
ok(store.includes("autoFold: false"), "store default off (铁律 2: off = render in full)");

// 7. Render hook: Message folds only collab im-source cards past the threshold,
//    with a summary bar (sender + first line + expand) and a collapse toggle.
ok(
  message.includes("isCollabSource && collabAutoFold && estimateUserMessageLines(displayText) >= COLLAB_MSG_FOLD_LINE_THRESHOLD"),
  "Message folds only collab sources past the threshold",
);
ok(
  message.includes('im-source-card__text--folded') && message.includes("im-source-card__fold-sender") && message.includes("setCollabFoldExpanded(true)"),
  "summary bar renders sender + first line + expand toggle",
);
ok(message.includes('t("msg.collabFoldExpand")') && message.includes('t("msg.collabFoldCollapse")'), "expand/collapse labels are locale-driven");
ok(
  styles.includes(".im-source-card__text--folded") && !/im-source-card__fold-toggle\s*{[^}]*#[0-9a-fA-F]{3}/.test(styles),
  "fold bar styles exist and carry no hardcoded colour",
);

// 8. Threshold helper: exported with the 436 fold constants.
ok(fold.includes("export const COLLAB_MSG_FOLD_LINE_THRESHOLD = 8;"), "fold threshold exported (8 estimated lines)");
ok(fold.includes("export function firstDisplayLine"), "first-line preview helper exported");

// 9. Locales: all three languages carry the full key set.
for (const [name, dict] of [["zh", zh], ["en", en], ["zh-TW", zhTw]] as const) {
  ok(
    dict.includes('"settings.sessionCollabAutoFold"') &&
      dict.includes('"settings.sessionCollabAutoFoldHint"') &&
      dict.includes('"settings.sessionCollabAutoFold.on"') &&
      dict.includes('"settings.sessionCollabAutoFold.off"') &&
      dict.includes('"msg.collabFoldExpand"') &&
      dict.includes('"msg.collabFoldCollapse"'),
    `${name} locale carries all six keys`,
  );
}

// 10. Frontend types mirror the settings view.
ok(
  types.includes("experimentalSessionCollabAutoFold?: boolean") && view.includes("experimentalSessionCollabAutoFold?: boolean"),
  "SettingsView types expose experimentalSessionCollabAutoFold",
);

// 11. Behaviour: the store round-trips the setting, and the fold gate only
//     triggers past the threshold. Long collab bodies fold; short ones and
//     the default-off store never do.
const { useCollabDisplayStore, setCollabAutoFold } = await import("../store/collabDisplay");
const { COLLAB_MSG_FOLD_LINE_THRESHOLD, estimateUserMessageLines, firstDisplayLine } = await import("../lib/messageFold");

ok(useCollabDisplayStore.getState().autoFold === false, "store boots off");
setCollabAutoFold(true);
ok(useCollabDisplayStore.getState().autoFold === true, "store round-trips on");
setCollabAutoFold(undefined);
ok(useCollabDisplayStore.getState().autoFold === false, "store round-trips off (undefined = default off)");
setCollabAutoFold(true);

const longBody = Array.from({ length: 10 }, (_, i) => `第 ${i + 1} 行——跨会话消息里很长的一行内容，用于撑高估算行数。`).join("\n");
const shortBody = "短消息：一句话就完了。";
ok(estimateUserMessageLines(longBody) >= COLLAB_MSG_FOLD_LINE_THRESHOLD, "10-line body clears the fold threshold");
ok(estimateUserMessageLines(shortBody) < COLLAB_MSG_FOLD_LINE_THRESHOLD, "one-line body stays unfolded");
const gateOn = (body: string) => useCollabDisplayStore.getState().autoFold && estimateUserMessageLines(body) >= COLLAB_MSG_FOLD_LINE_THRESHOLD;
ok(gateOn(longBody) === true && gateOn(shortBody) === false, "fold gate matches threshold × store");
setCollabAutoFold(undefined);
ok(gateOn(longBody) === false, "default-off store never folds (关=现状全量展示)");
ok(firstDisplayLine("首行摘要\n\n第二行") === "首行摘要", "firstDisplayLine keeps the first non-empty head only");
ok(firstDisplayLine("  很长很长的一行会被截断吗 不会，只做首行裁剪   ") === "很长很长的一行会被截断吗 不会，只做首行裁剪", "firstDisplayLine trims edges and collapses runs");

process.stdout.write(`\n${passed}/${passed} passed\n`);
if (process.exitCode) {
  process.exit(1);
}
assert.ok(passed > 0);
