import { JSDOM } from "jsdom";
import React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { DiagnosticsSettingsPage } from "../components/DiagnosticsSettingsPage";
import type { AppBindings } from "../lib/bridge";
import { LocaleProvider } from "../lib/i18n";
import type { CapabilityDiagnosticsReport, SettingsTab } from "../lib/types";

// tl2423 r2: the three locale dictionaries are read directly so the
// neutral-queue-copy assertions stay in lockstep with the actual dictionary
// values instead of restating them.
const { en } = await import("../locales/en");
const { zh } = await import("../locales/zh");
const { zhTW } = await import("../locales/zh-TW");

function ok(value: unknown, message: string) {
  if (!value) throw new Error(message);
}

function flush(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

async function waitFor(label: string, predicate: () => boolean) {
  for (let attempt = 0; attempt < 40; attempt += 1) {
    await act(async () => {
      await flush();
    });
    if (predicate()) return;
  }
  throw new Error(`timed out waiting for ${label}: ${document.body?.textContent?.slice(0, 400) ?? ""}`);
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.HTMLInputElement = dom.window.HTMLInputElement;
  globalThis.Event = dom.window.Event;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

function baseReport(runtime: boolean): CapabilityDiagnosticsReport {
  return {
    schema_version: 1,
    root: "<workspace>",
    live: false,
    summary: {
      errors: 1,
      warnings: 1,
      infos: runtime ? 1 : 0,
      instructions: 1,
      skills: 1,
      commands: 0,
      hooks: 0,
      plugins: 0,
      mcp_servers: 1,
    },
    instructions: { docs: [{ path: "<workspace>/AGENTS.md", scope: "project", directory: "<workspace>", depth: 0, order: 1 }] },
    skills: {
      roots: [{ path: "<workspace>/.reasonix/skills", scope: "project", status: "ok" }],
      entries: [{ name: "demo", path: "<workspace>/.reasonix/skills/demo/SKILL.md", status: "winner" }],
      winners: 1,
      shadowed: 0,
    },
    commands: { roots: [], entries: [], winners: 0, shadowed: 0 },
    hooks: { trusted_project: false, project_defines_hooks: true, sources: [], entries: [] },
    plugins: { packages: [] },
    mcp: {
      servers: [{
        name: "demo-mcp",
        transport: "stdio",
        start_intent: "automatic",
        source: "toml",
        runtime_status: runtime ? "connected" : undefined,
        tool_count: runtime ? 2 : undefined,
      }],
    },
    issues: [
      {
        severity: "error",
        code: "mcp.command_not_found",
        subsystem: "mcp",
        name: "demo-mcp",
        message: "command missing",
        remediation: "install binary",
        settings_tab: "mcp",
      },
      {
        severity: "warning",
        code: "skill.missing_description",
        subsystem: "skills",
        name: "nodesc",
        message: "no description",
        settings_tab: "skills",
      },
    ],
  };
}

console.log("diagnostics settings page");

{
  const calls: boolean[] = [];
  const navigations: SettingsTab[] = [];
  installDom();
  // Prefer English labels for stable button text assertions.
  window.localStorage.setItem("reasonix-lang", "en");

  window.go = {
    main: {
      App: {
        CapabilityDiagnostics: async (includeSessionRuntime: boolean) => {
          calls.push(includeSessionRuntime);
          return baseReport(includeSessionRuntime);
        },
      } as Partial<AppBindings> as AppBindings,
    },
  };

  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);

  await act(async () => {
    root.render(
      React.createElement(
        LocaleProvider,
        null,
        React.createElement(DiagnosticsSettingsPage, {
          onNavigate: (tab: SettingsTab) => {
            navigations.push(tab);
          },
        }),
      ),
    );
    await flush();
  });

  await waitFor("static report", () => (rootEl.textContent || "").includes("mcp.command_not_found"));
  ok(calls[0] === false, "initial load must request static report (includeSessionRuntime=false)");
  ok((rootEl.textContent || "").includes("skill.missing_description"), "warnings must render");
  ok(rootEl.querySelector(".diag-summary"), "health summary must render");
  const frontendToggle = rootEl.querySelector('[data-testid="frontend-diagnostics-settings"] [role="switch"]');
  ok(frontendToggle, "frontend diagnostics switch must be visible in the production diagnostics settings page");
  ok(frontendToggle?.getAttribute("aria-checked") === "false", "frontend diagnostics switch starts off");

  const runtimeToggle = rootEl.querySelector('input[type="checkbox"]') as HTMLInputElement | null;
  ok(runtimeToggle, "runtime toggle must exist");
  ok(runtimeToggle!.checked === false, "runtime toggle starts unchecked");
  await act(async () => {
    // Use click so React's controlled onChange sees the flipped checked state.
    runtimeToggle!.click();
    await flush();
  });
  await waitFor("runtime reload", () => calls.length >= 2 && calls[calls.length - 1] === true);

  const gotoBtn = Array.from(rootEl.querySelectorAll("button")).find((b) =>
    (b.textContent || "").includes("Open settings"),
  );
  ok(gotoBtn, "goto settings button must exist on issue with settings_tab");
  await act(async () => {
    gotoBtn!.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    await flush();
  });
  ok(navigations.includes("mcp"), `goto settings must navigate to mcp, got ${JSON.stringify(navigations)}`);

  const paths = rootEl.querySelectorAll(".diag-path");
  ok(paths.length > 0, "redacted paths must render");

  await act(async () => {
    root.unmount();
  });
}

{
  installDom();
  window.localStorage.setItem("reasonix-lang", "en");

  const nullArrays = baseReport(false) as unknown as Record<string, unknown>;
  nullArrays.summary = {
    errors: 0,
    warnings: 0,
    infos: 0,
    instructions: 0,
    skills: 0,
    commands: 0,
    hooks: 0,
    plugins: 0,
    mcp_servers: 0,
  };
  nullArrays.issues = null;
  nullArrays.instructions = { docs: null };
  nullArrays.skills = { roots: null, entries: null, winners: 0, shadowed: 0 };
  nullArrays.commands = { roots: null, entries: null, winners: 0, shadowed: 0 };
  nullArrays.hooks = { trusted_project: false, project_defines_hooks: false, sources: null, entries: null };
  nullArrays.plugins = { packages: null };
  nullArrays.mcp = { servers: null };

  window.go = {
    main: {
      App: {
        CapabilityDiagnostics: async () => nullArrays as unknown as CapabilityDiagnosticsReport,
      } as Partial<AppBindings> as AppBindings,
    },
  };

  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);

  await act(async () => {
    root.render(
      React.createElement(
        LocaleProvider,
        null,
        React.createElement(DiagnosticsSettingsPage),
      ),
    );
    await flush();
  });

  await waitFor("null arrays to render as empty", () => (rootEl.textContent || "").includes("No issues found"));
  ok(rootEl.querySelector(".diag-summary"), "null arrays must not crash the diagnostics page");

  await act(async () => {
    root.unmount();
  });
}

{
  installDom();
  window.localStorage.setItem("reasonix-lang", "en");

  window.go = {
    main: {
      App: {
        CapabilityDiagnostics: async () => baseReport(false),
        CrashPendingDiagnostics: async () => ({
          count: 10,
          capacity: 10,
          retentionDays: 14,
          oldestAt: "2026-10-07T01:25:00Z",
          newestAt: "2026-10-08T01:32:00Z",
          atCapacity: true,
        }),
      } as Partial<AppBindings> as AppBindings,
    },
  };

  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);

  await act(async () => {
    root.render(
      React.createElement(
        LocaleProvider,
        null,
        React.createElement(DiagnosticsSettingsPage),
      ),
    );
    await flush();
  });

  // Task 618: the crash-pending queue must be visible in the diagnostics page,
  // with the cap warning when uploads stay failing. tl2423 r2 renamed the
  // queue copy to the type-neutral "diagnostic report" wording.
  await waitFor("crash pending section", () => (rootEl.textContent || "").includes("Diagnostic report local queue"));
  const text = rootEl.textContent || "";
  ok(text.includes("10 pending"), "pending count renders with capacity context");
  ok(text.includes("queue is full"), "at-capacity warning renders");
  const queueSection = rootEl.querySelector('[data-testid="crash-pending-diagnostics"]');
  ok(Boolean(queueSection), "crash pending section is testable");
  ok(!/crash/i.test(queueSection?.textContent || ""), "queue section must not use crash wording (tl2423 r2)");

  await act(async () => {
    root.unmount();
  });
}

// Task 624: zh locale renders localized issue sentences while the issue code
// stays English, and the runtime-doctor section labels localize while the raw
// backend dump is kept verbatim as an annotated technical value.
{
  installDom();
  // Pref persistence lives in desktop config; detectLocale falls back to
  // navigator.language, so emulate a Chinese UI environment here.
  Object.defineProperty(window.navigator, "language", { configurable: true, value: "zh-CN" });

  const zhReport = baseReport(false);
  zhReport.issues = [
    {
      severity: "warning",
      code: "skill.missing_description",
      subsystem: "skills",
      name: "nodesc",
      message: "skill has no description frontmatter; index quality is reduced",
      remediation: "Add a one-line description: field to the skill frontmatter",
      settings_tab: "skills",
    },
  ];

  const doctorReport = {
    text: "runtime status: unavailable\n",
    publishedGeneration: 7,
    allowResume: true,
    cleanRollback: false,
    hasIrreversible: false,
    noOpRebuilds: 1,
    fullRebuilds: 2,
    subgraphRebuilds: 3,
    staleDrops: 4,
    admissionRejected: 5,
    runtimeOwnerFallbacks: 6,
  };

  window.go = {
    main: {
      App: {
        CapabilityDiagnostics: async () => zhReport,
        RuntimeDoctor: async () => doctorReport,
        CrashPendingDiagnostics: async () => ({ count: 0, capacity: 50, retentionDays: 14, atCapacity: false }),
      } as Partial<AppBindings> as AppBindings,
    },
  };

  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);

  await act(async () => {
    root.render(
      React.createElement(
        LocaleProvider,
        null,
        React.createElement(DiagnosticsSettingsPage),
      ),
    );
    await flush();
  });

  // Localized message + remediation under zh, with the English issue code intact.
  // Task 625 grouped same-code issues into collapsed clusters — expand the
  // cluster first so the nested localized copy is rendered before asserting.
  await waitFor("zh cluster row", () => (rootEl.textContent || "").includes("skill.missing_description"));
  {
    const toggleBtn = rootEl.querySelector<HTMLButtonElement>(".diag-issue-cluster__toggle");
    if (!toggleBtn) throw new Error("cluster toggle not found");
    await act(async () => {
      toggleBtn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
      await flush();
    });
  }
  await waitFor("zh issue copy", () => (rootEl.textContent || "").includes("技能缺少 description frontmatter"));
  const zhText = rootEl.textContent || "";
  ok(zhText.includes("skill.missing_description"), "issue code must stay English and copyable under zh");
  ok(zhText.includes("在技能 frontmatter 中补一行"), "remediation must localize under zh");
  ok(!zhText.includes("index quality is reduced"), "unlocalized backend sentence must not render under zh");

  // Runtime doctor section: localized labels, verbatim raw dump below the caption.
  await waitFor("zh runtime section", () => zhText.includes("扩展运行时（v2）"));
  ok(zhText.includes("允许恢复"), "allow-resume label must localize under zh");
  ok(zhText.includes("属主回退=6"), "runtime metric labels must localize under zh");
  ok(zhText.includes("技术值，保留英文"), "raw dump caption must render under zh");
  ok(zhText.includes("runtime status: unavailable"), "raw backend dump must stay verbatim (technical value)");

  await act(async () => {
    root.unmount();
  });
}

console.log("diagnostics-settings: ok");
// Task 625: same-code issues must cluster into one expandable row with an
// inline goto-settings action on both the cluster row and each detail row.
{
  installDom();
  window.localStorage.setItem("reasonix-lang", "en");

  const clusterNavigations: SettingsTab[] = [];
  const clusterReport = baseReport(false);
  clusterReport.summary.warnings = 3;
  clusterReport.summary.infos = 2;
  clusterReport.issues = [
    {
      severity: "error",
      code: "mcp.command_not_found",
      subsystem: "mcp",
      name: "demo-mcp",
      message: "command missing",
      settings_tab: "mcp",
    },
    {
      severity: "warning",
      code: "skill.missing_description",
      subsystem: "skills",
      name: "nodesc-a",
      source: "<workspace>/.reasonix/skills/nodesc-a/SKILL.md",
      message: "no description",
      settings_tab: "skills",
    },
    {
      severity: "warning",
      code: "skill.missing_description",
      subsystem: "skills",
      name: "nodesc-b",
      source: "<workspace>/.reasonix/skills/nodesc-b/SKILL.md",
      message: "no description",
      settings_tab: "skills",
    },
    {
      severity: "warning",
      code: "instruction.orphan",
      subsystem: "instructions",
      name: "orphan",
      message: "orphan import",
      settings_tab: "memory",
    },
    {
      severity: "info",
      code: "skill.shadowed",
      subsystem: "skills",
      name: "shadow-a",
      message: "shadowed",
      settings_tab: "skills",
    },
    {
      severity: "info",
      code: "mcp.runtime_unavailable",
      subsystem: "mcp",
      name: "runtime",
      message: "runtime unavailable",
    },
  ];

  window.go = {
    main: {
      App: {
        CapabilityDiagnostics: async () => clusterReport,
      } as Partial<AppBindings> as AppBindings,
    },
  };

  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);

  await act(async () => {
    root.render(
      React.createElement(
        LocaleProvider,
        null,
        React.createElement(DiagnosticsSettingsPage, {
          onNavigate: (tab: SettingsTab) => {
            clusterNavigations.push(tab);
          },
        }),
      ),
    );
    await flush();
  });

  await waitFor("cluster report", () => (rootEl.textContent || "").includes("skill.missing_description"));

  // Acceptance 1+5: header shows total items AND issue-type count, plus the
  // info-level scope note (6 items over 5 codes, 2 of them info).
  const headerText = rootEl.textContent || "";
  ok(headerText.includes("Issues (6"), `issues header must show total count, got: ${headerText.slice(0, 200)}`);
  ok(headerText.includes("5 types"), "issues header must show issue-type count");
  ok(headerText.includes("incl. 2 info-level"), "issues header must clarify the info-level scope");
  ok(
    headerText.includes("Warnings (3 · 2 types)"),
    "severity group header must show item count and cluster count",
  );

  // Acceptance 3: explicit sort — severity groups, then count desc, then code asc.
  const codeOrder = Array.from(rootEl.querySelectorAll(".diag-issue-cluster__toggle code")).map(
    (el) => el.textContent || "",
  );
  ok(
    JSON.stringify(codeOrder) ===
      JSON.stringify([
        "mcp.command_not_found",
        "skill.missing_description",
        "instruction.orphan",
        "mcp.runtime_unavailable",
        "skill.shadowed",
      ]),
    `cluster rows must sort by count desc then code asc, got ${JSON.stringify(codeOrder)}`,
  );

  // Collapsed: 25-to-1 style cluster row shows the multiplier, details hidden.
  ok((rootEl.textContent || "").includes("× 2"), "cluster row must show the ×N multiplier");
  const nodescPathVisibleCollapsed = (rootEl.textContent || "").includes("nodesc-a/SKILL.md");
  ok(!nodescPathVisibleCollapsed, "detail paths must stay hidden while the cluster is collapsed");

  // Acceptance 4: goto-settings reachable on the collapsed cluster row.
  const clusterGoto = Array.from(rootEl.querySelectorAll(".diag-issue-cluster__row button")).find((b) =>
    (b.textContent || "").includes("Open settings"),
  );
  ok(clusterGoto, "cluster row must expose a goto-settings action");
  const gotoButtonsCollapsed = rootEl.querySelectorAll(".diag-issue-cluster__row .diag-issue__goto").length;
  ok(gotoButtonsCollapsed === 4, `exactly 4 cluster goto buttons (no settings_tab on one cluster), got ${gotoButtonsCollapsed}`);
  ok(
    rootEl.querySelectorAll(".diag-issue .diag-issue__goto").length === 0,
    "detail goto buttons must not render while collapsed",
  );

  // Expand the skill.missing_description cluster.
  const clusterToggle = Array.from(rootEl.querySelectorAll(".diag-issue-cluster__toggle")).find((b) =>
    (b.textContent || "").includes("skill.missing_description"),
  );
  ok(clusterToggle, "cluster toggle must exist");
  await act(async () => {
    clusterToggle!.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    await flush();
  });
  const expandedText = rootEl.textContent || "";
  ok(expandedText.includes("nodesc-a/SKILL.md"), "expanded cluster must show each detail path (nodesc-a)");
  ok(expandedText.includes("nodesc-b/SKILL.md"), "expanded cluster must show each detail path (nodesc-b)");
  ok(
    rootEl.querySelectorAll(".diag-issue .diag-issue__goto").length === 2,
    "each detail row must expose an inline goto-settings button",
  );
  ok(
    clusterToggle!.getAttribute("aria-expanded") === "true",
    "cluster toggle must report expanded state after click",
  );

  // Acceptance 2+4: cluster goto navigates once to the shared settings tab.
  const warningClusterGoto = Array.from(rootEl.querySelectorAll(".diag-issue-cluster__row .diag-issue__goto")).find(
    (b) => (b.closest(".diag-issue-cluster")?.textContent || "").includes("skill.missing_description"),
  );
  ok(warningClusterGoto, "warning cluster goto button must exist");
  await act(async () => {
    warningClusterGoto!.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    await flush();
  });
  ok(clusterNavigations.includes("skills"), `cluster goto must navigate to skills, got ${JSON.stringify(clusterNavigations)}`);

  // Detail-row goto (small inline button, not full width) also navigates.
  const detailGoto = rootEl.querySelector(".diag-issue .diag-issue__goto") as HTMLButtonElement | null;
  ok(detailGoto, "detail goto button must exist");
  await act(async () => {
    detailGoto!.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    await flush();
  });
  ok(
    clusterNavigations.filter((tab) => tab === "skills").length >= 2,
    `detail goto must navigate to skills too, got ${JSON.stringify(clusterNavigations)}`,
  );

  await act(async () => {
    root.unmount();
  });
}

// tl2423 r2 (A11/B7): the diagnostics-settings local queue copy must stay
// type-neutral — the queue also holds performance (card-style) reports, so
// "crash" wording misnames them. Dictionary-level assertions stay in lockstep
// with the actual three-locale values; summary/range carry no type reference
// and must stay verbatim.
{
  const neutralKeys = [
    "diag.crashPending.title",
    "diag.crashPending.empty",
    "diag.crashPending.atCapacity",
  ] as const;
  type Dict = Record<string, string>;

  for (const [name, dict] of [["zh", zh], ["zh-TW", zhTW], ["en", en]] as Array<[string, Dict]>) {
    for (const key of neutralKeys) {
      const value = dict[key];
      ok(typeof value === "string" && value.length > 0, `${name} ${key} exists (no missing-key fallback)`);
    }
  }

  // Neutral wording present, crash wording gone (B7: reverting any locale's
  // key to crash copy flips these to red).
  for (const [name, dict] of [["zh", zh], ["zh-TW", zhTW]] as Array<[string, Dict]>) {
    const neutralRoot = name === "zh" ? "诊断报告" : "診斷報告";
    for (const key of neutralKeys) {
      const value = dict[key];
      ok(value.includes(neutralRoot), `${name} ${key} uses the diagnostic-report wording`);
      ok(!value.includes("崩溃") && !value.includes("當機"), `${name} ${key} drops the crash wording`);
    }
  }
  for (const key of neutralKeys) {
    const value = en[key];
    ok(/diagnostic report/i.test(value), `en ${key} uses the diagnostic-report wording`);
    ok(!/crash/i.test(value), `en ${key} drops the crash wording`);
  }

  // summary/range carry no type reference and must stay verbatim (B7: touching
  // either flips these to red).
  ok(
    zh["diag.crashPending.summary"] === "{count} 条待发送（队列上限 {capacity} 条，本地保留 {retention} 天后自动清理）",
    "zh summary stays verbatim",
  );
  ok(zh["diag.crashPending.range"] === "最早 {oldest} · 最新 {newest}", "zh range stays verbatim");
  ok(
    zhTW["diag.crashPending.summary"] === "{count} 筆待傳送（佇列上限 {capacity} 筆，本機保留 {retention} 天後自動清理）",
    "zh-TW summary stays verbatim",
  );
  ok(zhTW["diag.crashPending.range"] === "最早 {oldest} · 最新 {newest}", "zh-TW range stays verbatim");
  ok(
    en["diag.crashPending.summary"] === "{count} pending (queue cap {capacity}, locally kept {retention} days before auto-cleanup)",
    "en summary stays verbatim",
  );
  ok(en["diag.crashPending.range"] === "oldest {oldest} · newest {newest}", "en range stays verbatim");
}

// tl2423 r2 (A12, component-level): under zh the queue section renders the
// neutral title, and a locale switch re-renders it in lockstep. The on-device
// step (真机) rides the A9 install-acceptance run per the task brief.
{
  installDom();
  // Locale detection falls back to navigator.language when no explicit pref is
  // set (same mechanism as the zh block above).
  Object.defineProperty(window.navigator, "language", { configurable: true, value: "zh" });

  window.go = {
    main: {
      App: {
        CapabilityDiagnostics: async () => baseReport(false),
        CrashPendingDiagnostics: async () => ({
          count: 2,
          capacity: 50,
          retentionDays: 14,
          oldestAt: "2026-12-20T01:25:00Z",
          newestAt: "2026-12-21T01:32:00Z",
          atCapacity: false,
        }),
      } as Partial<AppBindings> as AppBindings,
    },
  };

  let currentRoot: ReturnType<typeof createRoot> | null = null;
  const mount = async (): Promise<HTMLElement> => {
    const rootEl = document.getElementById("root");
    if (!rootEl) throw new Error("missing root");
    const root = createRoot(rootEl);
    currentRoot = root;
    await act(async () => {
      root.render(
        React.createElement(
          LocaleProvider,
          null,
          React.createElement(DiagnosticsSettingsPage),
        ),
      );
      await flush();
    });
    return rootEl;
  };
  const unmount = async () => {
    await act(async () => {
      currentRoot?.unmount();
    });
  };

  // zh: neutral title + untouched summary/range wording with live interpolation.
  const zhEl = await mount();
  await waitFor("zh queue section", () => (zhEl.textContent || "").includes("诊断报告本地队列"));
  {
    const zhQueue = zhEl.querySelector('[data-testid="crash-pending-diagnostics"]');
    ok(Boolean(zhQueue), "zh queue section renders");
    const zhQueueText = zhQueue?.textContent || "";
    ok(zhQueueText.includes("2 条待发送"), "zh summary interpolation still works (count)");
    ok(zhQueueText.includes("队列上限 50 条"), "zh summary interpolation still works (capacity)");
    ok(zhQueueText.includes("最早"), "zh range still renders");
    ok(!zhQueueText.includes("崩溃"), "zh queue section shows no crash wording");
  }
  await unmount();

  // Locale switch (zh → zh-TW): the same three keys re-render in Traditional
  // Chinese with the neutral wording.
  Object.defineProperty(window.navigator, "language", { configurable: true, value: "zh-TW" });
  const twEl = await mount();
  await waitFor("zh-TW queue section", () => (twEl.textContent || "").includes("診斷報告本佇列"));
  {
    const twQueue = twEl.querySelector('[data-testid="crash-pending-diagnostics"]');
    const twQueueText = twQueue?.textContent || "";
    ok(twQueueText.includes("2 筆待傳送"), "zh-TW summary interpolation still works (count)");
    ok(!twQueueText.includes("當機"), "zh-TW queue section shows no crash wording");
  }
  await unmount();
}

