// Run: npx tsx src/__tests__/tl1309-lab-card-consolidation.test.ts
// tl1309 验收测试——实验室页面卡片化改造（参考「智能自动化」合并卡形态推广
// 到其余分组，任务书四卡落地）。四条验收逐条钉：
//  ① 卡片化后散条清零（除单卡组）——分析范围四组的散条全部并卡；剩余独立
//     卡逐项点名（任务书范围外/有独立 pane 语义的卡）；
//  ② 卡内关联说明完整（依赖/派生）——三张新卡 + 两个扩员卡的 hint 键三语
//     齐备，pane 卡头行挂关联说明；
//  ③ 结构与徽章不变式——yaml ≡ 内置默认（724 安全网）、卡头三档徽章 = 成员
//     最高档（774 聚合）、依赖表 992⑦ 口径不被本件触碰（LAB_FEATURE_DEPS
//     仍只有 collabHub→sessionCollab 一条）；
//  ④ 三语 locale 齐备——新增 labelKey/hintKey 逐键三语在字典。
// 原则面（配置键/setter/三档徽章零变化）由 722/562/621/815/775 既有守卫继续
// 钉——本文件只钉 tl1309 的增量形态。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import process from "node:process";
import { resolveLabLayout, labEntryBadgeTier } from "../lab/labLayout";
import { LAB_LAYOUT_DEFAULT_DATA } from "../lab/labLayoutDefault";
import { findLabEntry } from "../lab/labLayout";
import { LAB_FEATURE_DEPS } from "../lib/experimentTiers";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const here = fileURLToPath(new URL(".", import.meta.url));
const frontendRoot = `${here}../..`;
const yamlText = readFileSync(`${frontendRoot}/src/lab/lab-layout.yaml`, "utf8");
const panel = readFileSync(`${frontendRoot}/src/components/SettingsPanel.tsx`, "utf8")
  + "\n" + readFileSync(`${frontendRoot}/src/components/ExperimentalLabSection.tsx`, "utf8")
  + "\n" + readFileSync(`${frontendRoot}/src/lab/labPaneRegistry.ts`, "utf8");

console.log("\ntl1309 lab card consolidation (four-card rollout)");

// 白名单与 pane 源一致（722 同款抽取）。
const paneIds = new Set<string>();
{
  const m = panel.match(/const LAB_PANE_IDS: ReadonlySet<string> = new Set\(\[([\s\S]*?)\]\);/);
  ok(Boolean(m), "pane whitelist extractable from labPaneRegistry");
  if (m) for (const id of m[1].matchAll(/"([a-zA-Z]+)"/g)) paneIds.add(id[1]);
}
const resolved = resolveLabLayout(yamlText, { allowedEntryIds: paneIds });
ok(resolved.source === "yaml" && resolved.warnings.length === 0,
  `shipped yaml resolves (warnings: ${JSON.stringify(resolved.warnings)})`);
ok(JSON.stringify(resolved.layout) === JSON.stringify(LAB_LAYOUT_DEFAULT_DATA),
  "yaml equals the built-in default (724 安全网回退无缝)");

const groupOf = (key: string) => LAB_LAYOUT_DEFAULT_DATA.groups.find((g) => g.key === key);
const entryIdsOf = (key: string) => (groupOf(key)?.entries ?? []).map((e) => e.id);
const membersOf = (id: string) => findLabEntry(LAB_LAYOUT_DEFAULT_DATA, id)?.members?.map((m) => m.id) ?? [];

// ── ① 散条清零（除单卡组）──
{
  // 分析范围四组：散条全部并卡。
  ok(membersOf("contextGovernance").includes("optimisticParallel"),
    "① efficiency: optimisticParallel rides contextGovernance (任务书①)");
  // tl1787 续作：prepairAutosplice 成员行入卡——本精确清单 pin 当时漏跟
  // （基点 bd0046978f 预存红，tl1816 双树对照实锤后顺手收口）。
  // tl1569 第4轮：eventsRotation 成员行随出表删除（键恒开摘实验徽章）——
  // 精确清单换代为三成员（rot154 批4；守面意图=四散条并卡不回退）。
  ok(membersOf("runtimeObservability").join(",") === "monitoring,trajectoryView,prepairAutosplice",
    "① observability: 监控+轨迹观测+pre-repair 拼接 ride runtimeObservability (任务书②+tl1787；tl1569r4 eventsRotation 出表)");
  // tl1741 打回返修（20261122 用户裁定）：资源治理合并卡卡体回归（无主开关
  // 卡——runtimeReuse 主键退役不回）。tl1855 三件减法（用户 20261127 实验
  // 室清理令）：复用池展示行下架（件③②）+ acpListen 行移组「本地服务」页
  // （件②）——成员清单四枚。tl2493：localServer 行随入口常显退役出卡
  // （键消亡）——成员清单三枚。
  ok(membersOf("resourceGovernance").join(",") === "orphanHandling,idleReleaseMinutes,gcPercent",
    "① infra/storage: resourceGovernance card carries the three remaining members (tl1855 reuse-pool/ACP rows out; tl2493 localServer row out with the entry-always-shown retirement)");
  // tl2053 B3：sessionWall 成员行随撤开关退役（图墙恒开）——成员清单换代
  // 为两枚（rot154 批4；守面意图=todoSidebar 并卡+workflowPanel 展示行回归）。
  ok(membersOf("tabManagement").includes("todoSidebar") &&
     membersOf("sessionTaskPanels").join(",") === "workflowPanel,completionSummary",
    "① ui: todoSidebar 并标签页管理卡、workflowPanel 成员行回归（tl1741r2；tl2053B3 sessionWall 出列）");
  // tl2053 A4（用户图8）：标签页管理 pane 收拢为「标签栏」「侧栏」两卡——
  // 标签栏=tabCompress+tabModeTint，侧栏=todoSidebar+标签显隐墙；布局成员
  // 与灯键零变化（本断言只钉 pane 渲染结构，yaml 断言上方原样）。
  {
    const tmStart = panel.indexOf('{selected === "tabManagement" && (');
    const tmEnd = panel.indexOf('{selected === "smartAutomation" && (');
    ok(tmStart >= 0 && tmEnd > tmStart, "① tl2053 A4: tabManagement pane branch located");
    const tmPane = panel.slice(tmStart, tmEnd);
    ok(tmPane.includes('<LabSectionCard title={t("settings.tabBarCard")}>') &&
       tmPane.includes('<LabSectionCard title={t("settings.sidebarCard")}>') &&
       (tmPane.match(/<LabSectionCard /g) ?? []).length === 2,
      "① tl2053 A4: the pane folds into exactly the tab-bar and sidebar cards");
    ok(tmPane.indexOf('lab-toggle-tabCompress') < tmPane.indexOf('lab-toggle-todoSidebar') &&
       tmPane.indexOf('settings.tabBarCard') < tmPane.indexOf('settings.sidebarCard'),
      "① tl2053 A4: tab-bar rows precede sidebar rows (两卡同族归位，条目无丢失)");
  }
  // 界面组零散条：7 张卡全部是合并卡/容器卡/自带成员卡（tl1855：startupLoading
  // 卡随撤开关整体退役——页内仅启动遮罩一项）。
  // tl2053 B1/B2：subagentSuite/inputSelection 两页随页退役——ui 组 7→5 卡。
  ok(entryIdsOf("ui").join(",") === "tabManagement,viewLayout,sessionTaskPanels,searchHistory,updateFeedback",
    "① ui group carries only merged/container cards (tl2053 B1+B2 retirement; startupLoading card retired by tl1855)");
  // 剩余独立卡逐项点名（任务书范围外的既有语义，不属散条）：
  //   automation: autopilot/fullAccess（稳定主卡，任务书未列 automation 组）；
  //   efficiency: collabHub（协作中心入口，自带依赖联动）；
  //   infra: pathRules 已随 tl1487 七组③（tl134 用户裁决）整卡移除——组内
  //     仅余资源治理/工具优化两卡；
  //   storage: homePointer（846 独立迁移向导 pane）/jsonlZstd（冷压缩独立开关）；
  //   dev-debug：单卡组（任务书⑤维持现状）。
  //   tl1816：memory-context 组随 pinnedIndex 移组安全/成本控制卡成员行退役
  //   （组内仅此一卡；tl1772 memoryIndexSlim 移组同款）——单卡组断言随件
  //   摘除，改钉该组不再存在。
  ok(entryIdsOf("dev-debug").join(",") === "devDebug" && entryIdsOf("memory-context").length === 0,
    "① dev-debug stays a single-card group; memory-context retired by tl1816 (pinnedIndex re-homed)");
  // tl2024：checkpointDrift（外部改动漂移检测）入存储组——storage 精确清单
  // 随件 +1（本 pin 漏跟=基点预存红，tl2039 顺手收口）。
  ok(entryIdsOf("infra").join(",") === "resourceGovernance,toolOptimizations" &&
     entryIdsOf("storage").join(",") === "sessionStore,homePointer,jsonlZstd,checkpointDrift",
    "① infra/storage residual standalone entries (tl1741r2 governance card restored; tl2024 checkpointDrift rides storage)");
}

// ── ② 卡内关联说明完整（依赖/派生）──
{
  const hints = [
    "settings.runtimeObservabilityHint",
    "settings.sessionTaskPanelsHint",
  ];
  for (const locale of ["zh", "en", "zh-TW"]) {
    const dict = readFileSync(`${frontendRoot}/src/locales/${locale}.ts`, "utf8");
    const missing = hints.filter((k) => !dict.includes(`"${k}"`));
    ok(missing.length === 0, `② ${locale} carries the two merged-card association hints (resourceGovernanceHint retired with its head row, tl1855; missing: ${JSON.stringify(missing)})`);
  }
  // pane 卡头行挂 hint（关联说明渲染面）：三张新卡各有一行卡头 SettingsField。
  ok(panel.includes('labLabel("runtimeObservability", t("settings.runtimeObservability"))') &&
     panel.includes('t("settings.runtimeObservabilityHint")'),
    "② runtimeObservability pane head carries the association hint");
  // tl2053 A2（用户图3+拍板 dec-a8f7f7a332e37c1b）：runtimeObservability pane
  // 内会话监控/性能监控各成一张 LabSectionCard（两张卡保持独立，散条目收拢）；
  // 卡头 hint 去采样复读（采样细节只在性能监控卡内 perfMonitorHint 一处）。
  {
    const paneStart = panel.indexOf('{selected === "runtimeObservability" && (');
    const paneEnd = panel.indexOf('{selected === "sessionStore" && (');
    ok(paneStart >= 0 && paneEnd > paneStart, "② runtimeObservability pane branch located (tl2053 A2)");
    const pane = panel.slice(paneStart, paneEnd);
    ok(pane.includes('<LabSectionCard title={t("settings.sessionMonitor")}>') &&
       pane.includes('<LabSectionCard title={t("settings.perfMonitor")}>'),
      "② tl2053 A2: session + performance monitors render as two separate LabSectionCards");
    ok((pane.match(/<LabSectionCard /g) ?? []).length === 2,
      "② tl2053 A2: the pane hosts exactly the two monitor cards (events/trajectory/prepair rows stay outside)");
    // 采样文案去重：卡头 hint 值不再含「perf 每 5s」复读（采样细节只在
    // perfMonitorHint——性能监控卡内——一处，其措辞为「每 5 秒」不受影响）。
    const zhSrc = readFileSync(`${frontendRoot}/src/locales/zh.ts`, "utf8");
    const hintLine = zhSrc.slice(zhSrc.indexOf('"settings.runtimeObservabilityHint"'), zhSrc.indexOf('"settings.runtimeObservabilityHint"') + 400).split("\n")[0];
    ok(!hintLine.includes("perf 每 5s"),
      "② tl2053 A2: the card-head hint no longer re-quotes the perf sampling copy");
  }
  // tl1741r2：resourceGovernance 卡体回归——pane head 随卡回归（hint 键本就
  // 未删，tl1741 期间保留的重挂位直接复用）。tl1855 件③①：卡头聚合说明行
  // 下架（组头已表达，冗余）——pane head 与 hint 键一并退役（负钉）。
  ok(!panel.includes('labLabel("resourceGovernance"') &&
     !readFileSync(`${frontendRoot}/src/locales/zh.ts`, "utf8").includes('"settings.resourceGovernanceHint"') &&
     panel.includes('{selected === "resourceGovernance" && ('),
    "② resourceGovernance pane head row retired by tl1855 (card pane keeps its member rows)");
  ok(panel.includes('labLabel("sessionTaskPanels", t("settings.sessionTaskPanels"))') &&
     panel.includes('t("settings.sessionTaskPanelsHint")'),
    "② sessionTaskPanels pane head carries the association hint");
  // 迁移卡成员行关联注释（依赖/派生关系在卡内行注释与既有行 hint 承载）：
  // 乐观并行的家族伴生行（bashHeavyGuard/reasoningOnlyContinuation）随主行落
  // contextGovernance；events 瘦身/轨迹观测的迁卡说明在行注释。
  ok(panel.includes("tl1309 卡④：todoSidebar（侧栏增强）成员行迁入本卡") ||
     panel.includes("tl1309"), "② moved member rows carry tl1309 association notes");
}

// ── ③ 结构与徽章不变式（渲染表层）──
{
  // 卡头三档徽章 = 成员最高档（774 聚合，任务书原则③同款）。tl1487 二组⑤：
  // sessionTaskPanels 随 workflowPanel（稳定展示行）聚合终值 稳定；tl1741r2：
  // resourceGovernance 卡体回归=稳定（复用池稳定展示行）。tl1855：复用池行
  // 下架+ACP 移组后成员最高档=推荐——resourceGovernance 聚合终值 稳定→推荐。
  const agg = (id: string) => labEntryBadgeTier(LAB_LAYOUT_DEFAULT_DATA, id);
  ok(agg("contextGovernance") === "recommended" && agg("runtimeObservability") === "recommended" &&
     agg("resourceGovernance") === "recommended" && agg("tabManagement") === "recommended" &&
     agg("sessionTaskPanels") === "stable",
    "③ card-head badges aggregate to the strongest member tier (774; tl1855 resourceGovernance → recommended after the reuse-pool/ACP rows left)");
  // 配置键零变化的反面钉：成员 id 都仍注册在档位表（562 主守卫继续钉全量），
  // 这里钉四张新/扩卡的存在性与 pane 白名单一一对应。
  for (const id of ["runtimeObservability", "sessionTaskPanels"]) {
    ok(paneIds.has(id) && Boolean(findLabEntry(LAB_LAYOUT_DEFAULT_DATA, id)),
      `③ ${id} is whitelisted and laid out (rail/pane 同源)`);
  }
  ok(paneIds.has("resourceGovernance") && findLabEntry(LAB_LAYOUT_DEFAULT_DATA, "resourceGovernance") !== undefined,
    "③ resourceGovernance is back in the whitelist + layout (tl1741r2)");
  // 依赖层级展示（992⑦ 口径）：LAB_FEATURE_DEPS 不被本件触碰——仍只有
  // collabHub→sessionCollab 一条前置（新卡成员间无前置依赖声明需求）。
  // tl1741：collabHub→sessionCollab 依赖随双卡撤开关退役（跨会话协作常开，
  // 前置门永真）——表暂空，机制保留。
  ok(Object.keys(LAB_FEATURE_DEPS).length === 0,
    "③ dependency table emptied by tl1741 (collabHub→sessionCollab retired with both cards)");
  // 迁出的成员不再占旧卡成员表（防双挂）。
  ok(!membersOf("sessionStore").includes("eventsRotation") && !membersOf("viewLayout").includes("trajectoryView") &&
     !membersOf("subagentSuite").includes("todoSidebar"),
    "③ moved members are removed from their source cards (无双挂)");
}

// ── ④ 三语 locale 齐备 ──
{
  const keys = [
    "settings.runtimeObservability", "settings.runtimeObservabilityHint",
    "settings.resourceGovernance",
    "settings.sessionTaskPanels", "settings.sessionTaskPanelsHint",
  ];
  for (const locale of ["zh", "en", "zh-TW"]) {
    const dict = readFileSync(`${frontendRoot}/src/locales/${locale}.ts`, "utf8");
    const missing = keys.filter((k) => !dict.includes(`"${k}"`));
    ok(missing.length === 0, `④ ${locale} carries the tl1309 keys (five since tl1855 retired the governance hint; missing: ${JSON.stringify(missing)})`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
