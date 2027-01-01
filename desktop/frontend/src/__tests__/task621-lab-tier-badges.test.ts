// Run: npx tsx src/__tests__/task621-lab-tier-badges.test.ts
// 任务 621 acceptance harness (badge placement + 「（实验）」suffix cleanup):
//  ① pane side shows EXACTLY ONE badge per 表A feature — on the master switch
//     row only; sibling switches / dials never carry one (用户口径
//     2026-10-08：单特性多设置项时徽章只挂主控开关行);
//  ② the acceptance sample rows are pinned verbatim: autopilot secondaries
//     (ask 超时/自动续跑/守护自建/守护间隔) and the multi-switch siblings
//     (perfMonitor / researchBudget / collabGuidanceMerge) render bare labels,
//     while their master switch rows keep the badge (tl1487：coldCacheCompact
//     自附属裸行升独立表A 条目后移入 badged 清单——用户 20261107 八组清单)。
//  ③ the 「（实验）/（實驗）/(experimental)」 marker is GONE from all three
//     locales — the tier badge replaces it;
//  ④ the badge tooltip (任务 621 ①): TierBadge renders a `title` from
//     LAB_TIER_DESC_KEYS and all four desc keys exist in all three dialects;
//  ⑤ the stripped labels keep their keys in all three dialects (no key loss).

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  EXPERIMENT_FEATURE_TIERS,
  LAB_TIER_DESC_KEYS,
  LAB_TIER_ORDER,
  type TierFeatureId,
} from "../lib/experimentTiers";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

// tl1741r2 打回返修（20261122 用户裁定）：stable 8 项卡体回归后 labLabel 包装
// 全部恢复（tl1741 期间的豁免集合收回）——每 id 恰一枚行级徽章口径不变。
const LAB1741_RETIRED = new Set<string>([]);

console.log("' + chr(92) + 'ntask 621 badge placement + suffix cleanup (tl1741r2 card bodies restored)");

const panel = readFileSync(fileURLToPath(new URL("../components/SettingsPanel.tsx", import.meta.url)), "utf8") + "\n" + readFileSync(fileURLToPath(new URL("../components/ExperimentalLabSection.tsx", import.meta.url)), "utf8") + "\n" + readFileSync(fileURLToPath(new URL("../lab/labPaneRegistry.ts", import.meta.url)), "utf8");
// tl2465：SettingsOpenCodeGoUsageCard.tsx 随「用量监测」卡壳移除删除——
// 旧「usage card covers opencodeGoUsage」豁免随件退役（id 出注册表，
// 遍历集不再含它）。
const badge = readFileSync(fileURLToPath(new URL("../components/TierBadge.tsx", import.meta.url)), "utf8");

// ① exactly one pane badge per 表A feature (tl2465: the usage-card exemption is retired with the shell).
{
  const counts = new Map<string, number>();
  for (const m of panel.matchAll(/labLabel\("([a-zA-Z]+)"/g)) {
    counts.set(m[1], (counts.get(m[1]) ?? 0) + 1);
  }
  const dupes: string[] = [];
  const missing: string[] = [];
  for (const id of Object.keys(EXPERIMENT_FEATURE_TIERS) as TierFeatureId[]) {
    const n = counts.get(id) ?? 0;
    if (id === "logManagement") {
      // tl1309 预存红修正：日志管理参数卡（tl 1097）的 pane 由专用
      // LogManagementLabPane 承接，徽章在组件内直接渲染——562⑤ 同款豁免，
      // 本测试漏跟（基线上「missing logManagement」假红）。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "tasklistPanel") {
      // tl1746：任务面板卡 pane 由专用 TasklistPanelLabPane 承接（开关行 +
      // 路径子项 + 测试连接/打开所在位置），徽章组件内直接渲染
      // （TierBadge + EXPERIMENT_FEATURE_TIERS）——logManagement 豁免口径。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "modelCapabilityFilter") {
      // 任务 722 点2：「已退役」徽章移除（rail 成员表 + 卡内只读行都不挂）。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "safetyCostControl") {
      // tl1816：总开关行（原 labLabel 宿主行）随方案A 退役——卡徽章改由
      // rail 聚合面承载（labEntryBadgeTier），pane 内不再挂行级徽章。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "acpListen" || id === "resourceGovernance") {
      // tl1855：acpListen 移组「本地服务」页（LocalServerPage 自带徽章）；
      // resourceGovernance 聚合说明行下架（卡徽章改由 rail 聚合面承载）。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "sessionStorage") {
      // tl1741r2：档位成员行随卡体回归（稳定展示行）+ sessionStore 卡内
      // 「存储版本」行（916 面板锁迁移工具面）——恰好 1 允许。
      if (n !== 1) dupes.push(`${id}×${n}`);
    } else if (id === "acpListen" || id === "resourceGovernance") {
      // tl1855（随件收口，tl1901 顺手修 tip 预存红）：acpListen 行移组
      // 「本地服务」页（LocalServerPage 承接）、resourceGovernance 卡头聚合
      // 说明行随件③①下架（卡徽章由 rail 聚合面承载）——562 ⑤ 同款豁免，
      // 徽章由 562 ⑤ LocalServerPage/rail 专属断言把守。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "cdpDebugPort") {
      // tl1901：开关恢复，CDP 行随开关移组「本地服务」页（ACP 行下方，
      // TierBadge=stable）——acpListen 同口径，562 ⑤ 专属断言把守徽章。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "modelRangesCompact") {
      // tl1992（三改拍板）：modelRangesCompact 工具开关控件移出组卡 UI
      // （配置键与注册代码保留、toml 可开不回 UI——labLayoutDefault/
      // lab-layout.yaml 成员与 labLightKeys 白名单不动，rail 聚合面不再
      // 渲染该行）。562 ⑤ 同款豁免（tl2039 预存红收口随件对齐）。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (id === "sessionWall") {
      // tl2206 P9 断言换代（tl2053 B3 预存红收口，调研基线双侧静态实锤）：
      // 会话图墙恒开退役 pane 后 ExperimentalLabSection 已无
      // labLabel("sessionWall")（tl2159 §6.1 申报 + tl2201 复查 labLabel 全前端
      // 零命中双证）——pane 内 0 命中是正确现状而非漏挂；徽章/入口由图墙 pick
      // 面（LAB_WALL_PICKS 首位）+「会话与任务面板」卡承载
      // （LAB_SETTINGS_LOCATION sessionWall → sessionTaskPanels）。
      // 562⑤/modelRangesCompact 同款豁免口径。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (LAB1741_RETIRED.has(id)) {
      // tl1741r2：豁免集合清空——全部恢复 labLabel 包装，走通用恰一枚校验。
      if (n !== 0) dupes.push(`${id}×${n}`);
    } else if (n === 0) missing.push(id);
    else if (n > 1) dupes.push(`${id}×${n}`);
  }
  ok(missing.length === 0, `every non-card 表A feature keeps its pane badge (missing: ${JSON.stringify(missing)})`);
  ok(dupes.length === 0, `no feature carries more than one pane badge (duplicates: ${JSON.stringify(dupes)})`);
}

// ② acceptance sample: badge on the master switch row, bare sibling rows.
{
  const badged = [
    // tl1741r2：autopilot 卡头行（无主开关卡）回归——stable 主行钉回 1005 前
    // 口径（fullAccess 仍是唯一带开关的 stable 主行）。
    'labLabel("fullAccess", t("settings.fullAccess"))',
    'labLabel("autopilot", t("settings.autopilot"))',
    'labLabel("monitoring", t("settings.sessionMonitor"))',
    'labLabel("budgetControl", t("settings.contextBudget"))',
    'labLabel("compressOpt", t("settings.proactiveCompact"))',
    'labLabel("messageMerge", t("settings.collabInboxMerge"))',
    // tl1487 一组④：冷缓存压缩升独立表A 条目（可选档）——主行自此挂徽章，
    // 三行卡片化合并后两个参数行（下限/闲置时长）仍为裸行（621 单徽章口径）。
    'labLabel("coldCacheCompact", t("settings.coldCacheCompact"))',
  ];
  const bare = [
    // tl1741r2：autopilot 附属行抽查（ask 族/preapprove 子块行随卡体回归，
    // 各行裸标签不挂徽章；maxRuntime/approvalGrace 护栏行不回归——三键
    // setter 随主键退役，键 config 手写可调）。
    'label={t("settings.perfMonitor")}',
    'label={t("settings.researchBudget")}',
    'label={t("settings.collabGuidanceMerge")}',
    // 非表A/域内附属块
    'label={t("settings.perfMonitor.heapHigh")}',
    // tl2432 件④预存红顺手收口（tl2465 随件申报）：驻流行改行级状态徽章
    // 形态（label={<>…{tuningBadge("resident",…)}），裸样本串换现形态——
    // 断言语义不变（该行仍不挂 labLabel 成员徽章）。
    'label={<>{t("settings.activeTabResident")}{tuningBadge("resident"',
  ];
  const missingBadge = badged.filter((s) => !panel.includes(s));
  const badBare = bare.filter((s) => !panel.includes(s));
  ok(missingBadge.length === 0, `master switch rows keep their badges (missing: ${JSON.stringify(missingBadge)})`);
  ok(badBare.length === 0, `sibling/dial rows render bare labels (violations: ${JSON.stringify(badBare)})`);
  // tl 1134：rail 行 memo 化后 TierBadge 落在 LabRailItem 子组件里，
  // translator prop 名随上下文改为 translator——断言按「单枚聚合徽章」形态
  // 匹配（774 契约不变，同 task562 ⑤ 修法）。
  ok(panel.includes("{feature.badgeTier ? <TierBadge tier={feature.badgeTier}"),
    "rail rows keep exactly ONE aggregated tier badge (non-regression; 任务774 徽章聚合：卡头单枚最高档，任务724 布局数据驱动)");
}

// ③ the 「（实验）」 marker is gone from all three locales.
for (const locale of ["zh", "en", "zh-TW"]) {
  const dict = readFileSync(fileURLToPath(new URL(`../locales/${locale}.ts`, import.meta.url)), "utf8");
  const hits = ["（实验）", "（實驗）", "(experimental)"].filter((s) => dict.includes(s));
  ok(hits.length === 0, `${locale} carries no experimental text marker (found: ${JSON.stringify(hits)})`);
}

// ④ badge tooltip: TierBadge renders the tier description; keys exist ×3.
{
  ok(badge.includes("title={t(LAB_TIER_DESC_KEYS[tier])}"), "TierBadge renders a tooltip from LAB_TIER_DESC_KEYS");
  ok(LAB_TIER_ORDER.every((tier) => LAB_TIER_DESC_KEYS[tier] === `settings.labTier.${tier}.desc`),
    "desc key register covers every tier with the uniform suffix");
  for (const locale of ["zh", "en", "zh-TW"]) {
    const dict = readFileSync(fileURLToPath(new URL(`../locales/${locale}.ts`, import.meta.url)), "utf8");
    const missing = LAB_TIER_ORDER.map((tier) => `"settings.labTier.${tier}.desc"`).filter((k) => !dict.includes(k));
    ok(missing.length === 0, `${locale} carries all four tier desc keys (missing: ${JSON.stringify(missing)})`);
  }
}

// ⑤ stripped labels keep their keys in all three dialects (no key loss).
{
  const stripped = [
    "settings.autopilotAskTimeout",
    "settings.autopilotAskAutoContinue",
    "settings.perfMonitor.heapHigh",
    "settings.sessionStorage.mode.v4_only",
    "settings.preapproveManagedPaths",
    "settings.activeTabResident",
    "settings.opencodeGoUsage",
    "settings.cdpDebugPort",
    "settings.outputStyle",
    "settings.coldCacheCompact",
  ];
  for (const locale of ["zh", "en", "zh-TW"]) {
    const dict = readFileSync(fileURLToPath(new URL(`../locales/${locale}.ts`, import.meta.url)), "utf8");
    const missing = stripped.filter((k) => !dict.includes(`"${k}"`));
    ok(missing.length === 0, `${locale} keeps every stripped label key (missing: ${JSON.stringify(missing)})`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
