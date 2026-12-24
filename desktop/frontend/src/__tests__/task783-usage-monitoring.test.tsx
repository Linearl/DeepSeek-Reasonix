// Run: tsx src/__tests__/task783-usage-monitoring.test.tsx
//
// 任务 783 验收套 → tl2465 换代（2026-12-24 用户拍板「用量监测直接干掉吧，
// 我们本身也不提供开关的」）：原「用量监测」合并卡（任务 783 壳）整体移除。
// 本套改为「壳退役负钉 + 功能本体保留」双面：
//  ① 壳退役负钉（破坏即红=卡壳回潮）：布局（yaml+内置默认）/pane 分支/
//     白名单与 union id/档位注册表/三语壳键，任一处重新出现即红；
//  ② 功能本体保留（防连坐）：右栏侧栏卡挂载点（PlanUsageCard 之后）、
//     恒开查询、plan-usage 视觉、799 family 门、三语功能键——全数照常；
//  ③ readBack 转正（783 同任务④的史面）：前端注册表 toolOptimizations=
//     recommended 与 Go 渲染表同步——与本件无关但顺带守护。
//
// 史面（783→tl1487→tl2465）：783 落卡（GLM Plan 用量 + OpenCode Go 用量
// 并「用量监测」合并卡）→ tl1487 四组 OpenCode Go 用量撤开关常开（卡内三块
// 全为无开关展示行）→ tl2465 恒开功能配不能拨的卡=纯展示死重，整卡移除。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";
import React from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { JSDOM } from "jsdom";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}

console.log("\ntl2465 usage monitoring card shell retired (783 壳) + sidebar functionality intact");

// ── ① 壳退役负钉：布局双源（yaml + 内置默认）──
{
  const { LAB_LAYOUT_DEFAULT_DATA } = await import("../lab/labLayoutDefault");
  const obs = LAB_LAYOUT_DEFAULT_DATA.groups.find((g: { key: string }) => g.key === "observability");
  ok(!(obs!.entries.some((e: { id: string }) => e.id === "usageMonitoring")),
    "NEGATIVE: no usageMonitoring entry in the observability group (default layout)");
  ok(obs!.entries.length === 3, `observability group settles at 3 entries (runtimeObservability/logManagement/tasklistPanel; got ${obs!.entries.length})`);
  const memberIds = LAB_LAYOUT_DEFAULT_DATA.groups.flatMap((g: { entries: Array<{ members?: Array<{ id: string }> }> }) =>
    g.entries.flatMap((e) => e.members?.map((m: { id: string }) => m.id) ?? []));
  for (const id of ["usageMonitoring", "glmPlanUsage", "opencodeGoUsage"]) {
    ok(!memberIds.includes(id), `NEGATIVE: no ${id} member row anywhere in the default layout`);
  }

  const yamlText = readFileSync(fileURLToPath(new URL("../lab/lab-layout.yaml", import.meta.url)), "utf8");
  for (const id of ["usageMonitoring", "glmPlanUsage", "opencodeGoUsage"]) {
    ok(!yamlText.includes(`id: ${id}`), `NEGATIVE: lab-layout.yaml carries no ${id} entry (回潮即红)`);
  }
  ok(yamlText.includes("tl2465"), "yaml carries the tl2465 tombstone note");

  // 白名单与 union id 同步摘除（重加 id 而无 pane 即红，tl2053 同款）。
  const { LAB_PANE_IDS } = await import("../lab/labPaneRegistry");
  ok(!LAB_PANE_IDS.has("usageMonitoring"), "NEGATIVE: usageMonitoring is gone from LAB_PANE_IDS");
  const registrySrc = readFileSync(fileURLToPath(new URL("../lab/labPaneRegistry.ts", import.meta.url)), "utf8");
  ok(!registrySrc.includes('| "usageMonitoring"'), "NEGATIVE: usageMonitoring is gone from the pane union type");
  ok(!registrySrc.includes('"usageMonitoring",'), "NEGATIVE: usageMonitoring is gone from the LAB_PANE_IDS Set literal");

  // 档位注册表出表出类型（LAB_TIER_COUNTS 活推导自动跟随）。
  const { EXPERIMENT_FEATURE_TIERS, isTierFeatureId } = await import("../lib/experimentTiers");
  for (const id of ["usageMonitoring", "glmPlanUsage", "opencodeGoUsage"]) {
    ok(!(id in EXPERIMENT_FEATURE_TIERS), `NEGATIVE: ${id} is gone from EXPERIMENT_FEATURE_TIERS`);
    ok(!isTierFeatureId(id), `NEGATIVE: ${id} is gone from the TierFeatureId union`);
  }
}

// ── ③ readBack 转正（783 同任务④史面，两侧注册表同步）──
{
  const { EXPERIMENT_FEATURE_TIERS } = await import("../lib/experimentTiers");
  ok(EXPERIMENT_FEATURE_TIERS.toolOptimizations === "recommended",
    "frontend register: toolOptimizations (readBack) = recommended");
  const goSrc = readFileSync(fileURLToPath(new URL("../../../../internal/config/render.go", import.meta.url)), "utf8");
  ok(/\{"toolOptimizations", LabTierRecommended, \[\]/.test(goSrc),
    "Go render.go: toolOptimizations promotes to LabTierRecommended");
}

// ── ② 壳退役负钉（pane 面）+ 功能本体保留（侧栏卡）──
{
  const panel = readFileSync(fileURLToPath(new URL("../components/SettingsPanel.tsx", import.meta.url)), "utf8") + "\n" + readFileSync(fileURLToPath(new URL("../components/ExperimentalLabSection.tsx", import.meta.url)), "utf8");
  const contextPanel = readFileSync(fileURLToPath(new URL("../components/ContextPanel.tsx", import.meta.url)), "utf8");
  // 壳退役负钉：pane 分支与独立卡组件不得回潮。
  ok(!panel.includes('{selected === "usageMonitoring" && ('), "NEGATIVE: the usageMonitoring pane branch is retired (回潮即红)");
  ok(!panel.includes('{selected === "opencodeGoUsage" && ('), "NEGATIVE: the standalone opencodeGoUsage pane branch stays retired");
  ok(!panel.includes("SettingsOpenCodeGoUsageCard"), "NEGATIVE: SettingsOpenCodeGoUsageCard is deleted from the pane (display-shell card)");
  ok(!panel.includes("SetExperimentalOpenCodeGoUsage"), "NEGATIVE: the retired switch setter stays gone");
  ok(!panel.includes("settings.usageMonitoring") && !panel.includes("settings.glmPlanUsage") && !panel.includes("settings.opencodeGoUsageHint"),
    "NEGATIVE: the three shell-only locale keys are no longer consumed by any pane row");

  // 功能本体保留：右栏挂载点原样（PlanUsageCard 之后挂侧栏卡，tab-following）。
  const planIdx = contextPanel.indexOf("<PlanUsageCard tabId={tabId} />");
  const goIdx = contextPanel.indexOf("<OpenCodeGoUsageSidebarCard tabId={tabId} />");
  ok(planIdx >= 0 && goIdx > planIdx, "ContextPanel still mounts the sidebar card right after PlanUsageCard (tab-following, task 799)");

  // 渲染面三态：JSDOM + 桩桥。
  const dom = new JSDOM("<div id='root'></div>", { url: "http://localhost" });
  Object.assign(globalThis, {
    window: dom.window,
    document: dom.window.document,
    localStorage: dom.window.localStorage,
    CustomEvent: dom.window.CustomEvent,
    IS_REACT_ACT_ENVIRONMENT: true,
  });
  let payload: unknown = { tiers: [], note: "" };
  let queries = 0;
  Object.assign(window, {
    go: {
      main: {
        App: {
          GetOpenCodeGoUsage: async () => {
            queries += 1;
            if (payload instanceof Error) throw payload;
            return payload;
          },
          // 任务 799 桩：783 的渲染面场景假定活跃 provider 就是 opencode-go
          // （provider 匹配门本身的分支覆盖在 task799 套里）。
          GetActivePlanFamily: async () => "opencode-go",
        },
      },
    },
  });
  const { OpenCodeGoUsageSidebarCard } = await import("../components/OpenCodeGoUsageSidebarCard");
  const { LocaleProvider } = await import("../lib/i18n");

  // tl1487 四组：用量查询「始终打开」——开关门退役，卡常显（仅剩 799 的
  // provider family 门，本场景桩返回 opencode-go）。挂载即查询一次、按
  // plan-usage 视觉渲染三窗口（与 GLM 卡同类名）。
  payload = {
    tiers: [
      { window: "rolling", percent: 42.4, resetsAt: new Date(Date.now() + 3600_000).toISOString() },
      { window: "weekly", percent: 10, resetsAt: "" },
      { window: "monthly", percent: 3.2, resetsAt: "" },
    ],
    note: "",
  };
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root: Root = createRoot(container);
  await act(async () => {
    root.render(<LocaleProvider><OpenCodeGoUsageSidebarCard /></LocaleProvider>);
  });
  await act(async () => { await Promise.resolve(); });
  ok(queries === 1, "functionality intact: queries once on mount (no lab switch gate)");
  const section = container.querySelector('[data-testid="opencode-go-usage-sidebar"]');
  ok(section !== null, "functionality intact: the sidebar card renders without any lab switch");
  ok(section!.classList.contains("plan-usage"), "functionality intact: same plan-usage visual system as the GLM card");
  ok(container.querySelectorAll("[data-window]").length === 3, "functionality intact: three usage windows render");
  ok(container.querySelector('[data-window="rolling"] strong')?.textContent === "42%", "functionality intact: percent rounds like the GLM card");

  // family 门（799）仍在：family 不对时不渲染、不发用量请求。
  {
    const before = queries;
    const hidden = document.createElement("div");
    document.body.appendChild(hidden);
    const hiddenRoot: Root = createRoot(hidden);
    const stub = (window as unknown as { go: { main: { App: { GetActivePlanFamily: () => Promise<string> } } } }).go.main.App;
    stub.GetActivePlanFamily = async () => "glm";
    await act(async () => {
      hiddenRoot.render(<LocaleProvider><OpenCodeGoUsageSidebarCard /></LocaleProvider>);
    });
    await act(async () => { await Promise.resolve(); });
    ok(hidden.querySelector('[data-testid="opencode-go-usage-sidebar"]') === null,
      "family gate (799) survives tl2465: non-opencode-go family renders nothing");
    ok(queries === before, "family gate (799): no usage query for a foreign family");
    await act(async () => { await hiddenRoot.unmount(); });
    hidden.remove();
    stub.GetActivePlanFamily = async () => "opencode-go";
  }

  // 线格式畸形（Go nil slice → tiers: null）不崩、走空态分支。
  payload = { tiers: null, note: "" };
  await act(async () => { await Promise.resolve(); });
  ok(container.querySelector('[data-testid="opencode-go-usage-sidebar"]') !== null,
    "null tiers payload renders the empty branch without throwing");

  // 网络错误降级为 network note（不抛出）。
  payload = new Error("boom");
  await act(async () => {
    root.render(<LocaleProvider><OpenCodeGoUsageSidebarCard /></LocaleProvider>);
  });
  await act(async () => { await Promise.resolve(); });
  ok(container.querySelector('[data-testid="opencode-go-usage-sidebar"]') !== null,
    "network failure degrades to the note branch without throwing");

  await act(async () => { await root.unmount(); });
  container.remove();
}

// ── ④ 三语：壳键已删（防回潮）+ 功能键仍在（防连坐）──
{
  const frontendRoot = fileURLToPath(new URL("../../", import.meta.url));
  const shellKeys = ["settings.usageMonitoring", "settings.usageMonitoringHint", "settings.glmPlanUsage", "settings.glmPlanUsageHint", "settings.opencodeGoUsageHint"];
  const liveKeys = ["settings.opencodeGoUsage", "settings.opencodeGoUsage.window.rolling", "settings.opencodeGoUsage.window.weekly", "settings.opencodeGoUsage.window.monthly", "settings.opencodeGoUsage.resetsIn", "settings.opencodeGoUsage.refresh", "settings.opencodeGoUsage.note.noKey", "settings.opencodeGoUsage.note.noSubscription", "settings.opencodeGoUsage.note.authFailed", "settings.opencodeGoUsage.note.unsupported", "settings.opencodeGoUsage.note.failed", "settings.opencodeGoUsage.note.empty"];
  for (const locale of ["zh", "en", "zh-TW"]) {
    const dict = readFileSync(`${frontendRoot}/src/locales/${locale}.ts`, "utf8");
    const resurged = shellKeys.filter((k) => dict.includes(`"${k}"`));
    ok(resurged.length === 0, `${locale} carries none of the retired shell keys (回潮: ${JSON.stringify(resurged)})`);
    const missing = liveKeys.filter((k) => !dict.includes(`"${k}"`));
    ok(missing.length === 0, `${locale} keeps every live usage key (功能连坐防钉; missing: ${JSON.stringify(missing)})`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
