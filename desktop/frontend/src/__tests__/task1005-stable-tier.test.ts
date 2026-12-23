// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/task1005-stable-tier.test.ts
// 任务 1005 acceptance harness → tl1741 换代（用户 20261121 三拍：稳定档不再
// 提供开关，1005 C1/C4 口径对 autopilot/sessionCollab/runtimeReuse 废止；
// fullAccess 保留）→ tl1855 再换代（用户 20261127 实验室清理令件③：复用池
// 展示行下架，runtimeReuse 出注册表/布局——稳定 rail 卡体剩三）：
//  ① 注册表标注保留（拍板②「注册表不动」——图墙/徽章展示面仍用）：三项在
//     前端注册表同为 stable；LAB_TIER_ORDER 稳定居首；稳定档永不 nag；
//     Go 表条目退役（feOnly 承接，562 对账）。
//  ② C4（Go 面）：三键退役（struct 无字段=读取层不存在），fullAccess 默认开
//     + 手写 false 生效语义保留（internal/config/lab_stable_tier_1005_test.go
//     已换代为 tl1741 语义）。
//  ③ 禁用态两分支文案：仅 fullAccess pane 保留（锁定形态不变）。
//  ④ 开发者模式：单项 toggle 保留；N 计数退化为 fullAccess 单项。
//  ⑤ 三语 locale 全量在位。

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { createRoot } from "react-dom/client";
import { JSDOM } from "jsdom";
import { EXPERIMENT_FEATURE_TIERS, LAB_TIER_COUNTS, LAB_TIER_ORDER, suggestEnable, LAB_TIER_LABEL_KEYS, type TierFeatureId } from "../lib/experimentTiers";
import { LAB_LAYOUT_DEFAULT_DATA } from "../lab/labLayoutDefault";
import { labEntryBadgeTier, resolveLabLayout } from "../lab/labLayout";
import { en } from "../locales/en";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const here = fileURLToPath(new URL(".", import.meta.url));
const frontendRoot = `${here}../..`;
const repoRoot = `${frontendRoot}/../..`;
const read = (p: string) => readFileSync(`${frontendRoot}/${p}`, "utf8");
const readRepo = (p: string) => readFileSync(`${repoRoot}/${p}`, "utf8");

console.log("\ntask 1005 lab stable tier (batch-1 transfer + locked display + developer-mode unlock)");

// ── ① 档位与徽章（C1/C5 数据面）─────────────────────────────────
{
  const four: TierFeatureId[] = ["autopilot", "sessionCollab", "fullAccess"];
  ok(four.every((id) => EXPERIMENT_FEATURE_TIERS[id] === "stable"),
    "register: the batch-1 four carry the stable tier (runtimeReuse out since tl1855, three remain)");
  ok(LAB_TIER_ORDER[0] === "stable" && LAB_TIER_ORDER.length === 5,
    "LAB_TIER_ORDER puts stable first (strongest tier, 5 tiers)");
  // 任务 959：① tableWrap + ② sendTargetSelect 入表——可选 34→36（计数
  // pin 随表A 步进，562 同步；1024→37 后 1072 renderArtifact 移除回 36；
  // 1069 stalledIntentNudge 叠加入表→37；1070 standardContinuation → 38；
  // 1097 logManagement 叠加入表→39，主线漏跟本 pin；tl 1125 tabManagement +
  // viewLayout 两容器「可选 → 推荐」——推荐 18→20、可选 39→37、总数不变
  // 75，合并态实测真值一并收口）。tl 1132：startupSplash（可选）+
  // startupLoading（纯前端容器，同 tabManagement 豁免）叠加入表——
  // 可选 37→39、总数 75→77。
  // tl1309 卡③：resourceGovernance（稳定容器）+ gcPercent（可选）+
  // idleReleaseMinutes（推荐）三 id 入表——稳定 4→5、推荐 22→23、可选 44→45。
  // tl1338：sessionStorage（会话存储档位面）未稳定→稳定——稳定 5→6、
  // 未稳定 12→11、总数不变 87。
  // tl1453：dream（可选档）随实验退役（宪法 Q1）——可选 45→44、总数 87→86。
  // tl1487 一组（20261107 八组清单）：collabHub 未稳定→稳定（稳定 +1、未稳定
  // -1）、outputStyle 可选→推荐（推荐 +1、可选 -1）、coldCacheCompact 入表
  // 可选（+1）、modelCapabilityFilter retired 独苗出表（退役 1→0）。
  // tl1487 二组：workflowPanel 未稳定→稳定（稳定 +1）、workflowTemplates
  // 推荐入表（+1）；tabModeTint 未稳定→可选；八项可选→推荐。
  // tl1487 三组：subagentPanel/subagentDetail/draftPersistence/selectionActions
  // 可选→推荐。
  // tl1487 五/六/八组：cdpDebugPort 未稳定→稳定、jsonlZstd 可选→推荐、
  // pinnedIndex 未稳定→可选（全八组步进收口）。
  // tl1487 七组：gcPercent + 工具优化六键可选→推荐；pathRules 随 tl134
  // 整卡移除出表（全八组步进收口）。
  // tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：localServer/
  // subagentPolicy 未稳定→可选、splitView/heartbeatBackground/feedback
  // 可选→推荐（推荐 47→50、未稳定 5→3，总数不变 87）。
  // tl1733：memoryIndexSlim（可选）入表——可选 25→26、总数 87→88。
  // tl1718：composerToolsFold（composer 工具组默认折叠，推荐档）入表——
  // 推荐 50→51、总数 89→90（562 同步）。tl1772：decisionPatternsLayered
  // （决策模式注入分层伴生开关，可选档）入表——可选 26→27、总数 90→91。
  // tl1817：mimoTts（可选档）入表——可选 27→28、总数 94→95。
  // tl1816：fallbackModel（可选档）入表——可选 28→29、总数 95→96。
  // 案C（tl1265 级单键升档，2026-11-27 用户拍板 A1 同意、A2 highSpeedModel
  // 不升）：sessionCollabAutoFold 可选→推荐——推荐 51→52、可选 29→28，
  // 总数不变 96。
  // tl1844 换代（d2 报告候选 A，task704-switch⑦ tl1309 自洽钉同款）：原快照钉
  // 9/52/28/7/0 每次升档/登记窗口必人肉跟（案C 前此钉读常量字面，注册表单点
  // 突变时常量未跟即假绿——tl1844 突变实测）→ 改「LAB_TIER_COUNTS ≡ 活注册
  // 表实分布」自洽断言，升档/登记窗口不再需要跟本文件，快照史由 git 承载。
  {
    const live: Record<string, number> = { stable: 0, recommended: 0, optional: 0, unstable: 0, retired: 0 };
    for (const id of Object.keys(EXPERIMENT_FEATURE_TIERS) as TierFeatureId[]) live[EXPERIMENT_FEATURE_TIERS[id]] += 1;
    ok(LAB_TIER_COUNTS.stable === live.stable && LAB_TIER_COUNTS.recommended === live.recommended &&
       LAB_TIER_COUNTS.optional === live.optional && LAB_TIER_COUNTS.unstable === live.unstable &&
       LAB_TIER_COUNTS.retired === live.retired,
      `LAB_TIER_COUNTS matches the live register distribution (${JSON.stringify(live)})`);
  }
  // 稳定档永不 nag（「建议开启」只归推荐档——稳定项默认开，无需劝开）。
  ok(four.every((id) => !suggestEnable(EXPERIMENT_FEATURE_TIERS[id], false) && !suggestEnable(EXPERIMENT_FEATURE_TIERS[id], true)),
    "stable never suggests (off and on both constructed)");
  // tl1741：Go 表条目退役——autopilot/sessionCollab/runtimeReuse 三条 stable
  // 行出表（撤开关），fullAccess 行保留；tl1901（用户 20261130 四拍 / 宪法
  // 判据 D13）：cdpDebugPort 开关恢复并回归 Go 表 stable 行（归「本地服务」
  // 页，不进实验室）；LabTierStable 枚举保留。
  const goRender = readRepo("internal/config/render.go");
  // tl2448 段3（2026-12-23 拍板家族子键层）：sessionCollab 档位登记随家族子
  // 键徽章面回归——条目正钉换代（renderKeys 恰收 session_collab_background/
  // reply_nudge 两活键，owner=automation），主键 experimental_session_collab
  // 退役不变（无开关、无批量面——labBulkExcluded 显式登记承接 tl1741 拍板）。
  ok(!goRender.includes('{"autopilot", LabTierStable,') &&
     goRender.includes('{"sessionCollab", LabTierStable, []string{"session_collab_background", "session_collab_reply_nudge"}, "automation"}') &&
     !goRender.includes('"experimental_session_collab"') &&
     goRender.includes('{"fullAccess", LabTierStable,') &&
     goRender.includes('{"cdpDebugPort", LabTierStable,') &&
     !goRender.includes('{"runtimeReuse", LabTierStable,') &&
     goRender.includes('LabTierStable      LabTier = "stable"'),
    "Go labFeatureTiers retires autopilot/runtimeReuse, keeps fullAccess + restored cdpDebugPort + tl2448 sessionCollab family-keys-only registration (tl1741 + tl1901 + tl2448)");
  // tl1741 打回返修（20261122 用户裁定「stable 清主选项、子选项保留配置」）：
  // 布局数据（yaml+默认）重新承载四项卡体（无主开关形态），Go 表退役面不回
  // （三键出表维持）——卡片展示面与撤开关语义并存。
  const yamlText = read("src/lab/lab-layout.yaml");
  const paneIds = new Set(LAB_LAYOUT_DEFAULT_DATA.groups.flatMap((g) => g.entries.map((e) => e.id)));
  const resolved = resolveLabLayout(yamlText, { allowedEntryIds: paneIds });
  const layoutIds = new Set(resolved.layout.groups.flatMap((g) => g.entries.flatMap((e) => [
    e.id,
    ...(e.members ?? []).map((m) => m.id),
  ])));
  ok(layoutIds.has("autopilot") && layoutIds.has("sessionCollab") && layoutIds.has("fullAccess") && !layoutIds.has("runtimeReuse"),
    "layout data carries the three stable card bodies (tl1741r2, no master switches); runtimeReuse display row out since tl1855");
  // tl1855：runtimeReuse 展示行随件③下架（注册表/布局双出）——资源治理卡
  // 容器档随成员最高档聚合规则 稳定→推荐；复用池实现与键保留（仅撤展示）。
  const govEntry = LAB_LAYOUT_DEFAULT_DATA.groups.flatMap((g) => g.entries).find((e) => e.id === "resourceGovernance");
  ok(labEntryBadgeTier(LAB_LAYOUT_DEFAULT_DATA, "fullAccess") === "stable" &&
     labEntryBadgeTier(LAB_LAYOUT_DEFAULT_DATA, "autopilot") === "stable" &&
     labEntryBadgeTier(LAB_LAYOUT_DEFAULT_DATA, "sessionCollab") === "stable" &&
     !govEntry?.members?.some((m) => m.id === "runtimeReuse") &&
     labEntryBadgeTier(LAB_LAYOUT_DEFAULT_DATA, "resourceGovernance") === "recommended",
    "rail aggregation: the three stable rail cards surface; the governance card drops the reuse-pool row and aggregates to 推荐 (tl1855; fullAccess remains the only one with a switch)");
  // TierBadge 渲染 stable（轻渲染：类名 + 文案 + tooltip 键）。
  const dom = new JSDOM("<div id='root'></div>");
  Object.assign(globalThis, { window: dom.window, document: dom.window.document, IS_REACT_ACT_ENVIRONMENT: true });
  const { TierBadge } = await import("../components/TierBadge");
  const root = createRoot(document.getElementById("root")!);
  const { act } = await import("react");
  const translator = (key: keyof typeof en) => en[key];
  await act(async () => {
    root.render(createElement(TierBadge, { tier: "stable", translator: translator as never }));
  });
  const badge = document.querySelector(".lab-tier-badge--stable");
  ok(badge !== null && badge.getAttribute("data-lab-tier") === "stable" && badge.textContent === en["settings.labTier.stable"],
    "TierBadge renders the stable pill with label + data tier");
  // CSS：stable 徽章配色在案（562 徽章域）。
  ok(read("src/styles.css").includes(".lab-tier-badge--stable"),
    "styles.css carries the stable badge pill");
}

// ── ② C4 → tl1741（Go 面，源码锚）──────────────────────────────
{
  const configGo = readRepo("internal/config/config.go");
  // 三键退役：Default() 无三键赋值（struct 无字段=读取层不存在=「手写 false
  // 启动仍为开」的机制级保证）；fullAccess 默认开保留。
  ok(!configGo.includes("Autopilot:               true") &&
     !configGo.includes("ExperimentalSessionCollab: true") &&
     !configGo.includes("ExperimentalRuntimeReuse:  true") &&
     configGo.includes("ExperimentalFullAccess: true"),
    "config.Default() retires the three keys and keeps fullAccess on (tl1741)");
  // tl1741 验收测试在案：手写 false 残留无害（加载不阻断+渲染面清行）+
  // fullAccess 显式 false 仍生效。
  const goTest = readRepo("internal/config/lab_stable_tier_1005_test.go");
  ok(["TestLabStableTierDefaultsOnAfterRetire", "TestRetiredLabKeysHandwrittenFalseHarmless", "TestRetiredLabKeysHandwrittenTrueHarmless", "TestRetiredLabKeysAbsentFromRender"]
      .every((name) => goTest.includes(`func ${name}(t *testing.T)`)),
    "the tl1741 acceptance tests exist in internal/config");
}

// ── ③ 禁用态两分支文案（tl1741r2：唯一带开关的 stable pane=fullAccess）──
// 1134（45381165f）实验室二级 chunk 拆分：ExperimentalSection 整体搬入
// ExperimentalLabSection.tsx，本段与 ④ 的源码锚随迁（1005 漏跟同步，
// wt-reds-cleanup 件5c 补）。tl1741r2：stable 8 项卡体回归但主开关不回归
// ——锁定形态只剩 fullAccess 一个消费方。
{
  const panel = read("src/components/ExperimentalLabSection.tsx");
  const panes = ["fullAccess"] as const;
  for (const id of panes) {
    ok(panel.includes(`disabled={busy || labStableLocked("${id}")}`),
      `${id} pane: the switch disables while stable-locked`);
    ok(panel.includes(`labStableLocked("${id}") ? (\n                <p className="settings-field__hint-line">{t(Boolean(s.${id === "autopilot" ? "autopilot" : `experimental${id[0].toUpperCase()}${id.slice(1)}`}) ? "settings.lab.stable.lockedOn" : "settings.lab.stable.lockedOff")}</p>`),
      `${id} pane: the locked line branches on the stored value (lockedOn / lockedOff)`);
    ok(panel.includes(`labStableUnlocked("${id}") ? (\n                <p className="settings-field__hint-line experimental-lab__stable-warning">{t("settings.lab.stable.devWarning")}</p>`),
      `${id} pane: the unlocked state shows the no-guarantee warning`);
  }
}

// ── ④ 开发者模式（单项 toggle + N 计数小字）─────────────────────
{
  const panel = read("src/components/ExperimentalLabSection.tsx");
  ok(panel.includes('globalThis.localStorage?.getItem("reasonix.lab.devMode") === "1"') &&
     panel.includes('globalThis.localStorage?.setItem("reasonix.lab.devMode"'),
    "developer-mode preference persists in localStorage (reasonix.lab.devMode)");
  ok(panel.includes('aria-checked={labDevMode}') && panel.includes("settings.lab.devMode.on") && panel.includes("settings.lab.devMode.off"),
    "the toggle is a labeled switch whose label states the current state");
  // N 计数小字：仅开发者模式开且 N>0 时渲染（定稿 ⑥：普通用户零打扰）。
  ok(panel.includes('{labDevMode && labStableOffCount > 0 ? (') && panel.includes('t("settings.lab.devMode.disabledCount", { n: labStableOffCount })'),
    "the disabled-count notice renders only while developer mode is on and n > 0");
  // N 从 settings 状态直接算（tl1741 后唯一稳定档=fullAccess）。
  ok(panel.includes('["fullAccess", Boolean(s.experimentalFullAccess)]') && !panel.includes('["autopilot", Boolean(s.autopilot)]'),
    "the count derives from the live settings state of fullAccess only");
}

// ── ⑤ 三语 locale ───────────────────────────────────────────────
{
  const keys = [
    "settings.labTier.stable",
    "settings.labTier.stable.desc",
    "settings.lab.devMode.on",
    "settings.lab.devMode.off",
    "settings.lab.devMode.disabledCount",
    "settings.lab.stable.lockedOn",
    "settings.lab.stable.lockedOff",
    "settings.lab.stable.devWarning",
  ];
  for (const locale of ["zh", "en", "zh-TW"]) {
    const dict = read(`src/locales/${locale}.ts`);
    const missing = keys.filter((k) => !dict.includes(`"${k}"`));
    ok(missing.length === 0, `${locale} carries all 1005 keys (missing: ${JSON.stringify(missing)})`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
