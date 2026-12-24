// Run: tsx src/__tests__/settings-rotation-panel.test.ts

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const panel = readFileSync(resolve(testDir, "../components/SessionEventsPanel.tsx"), "utf8");
const panelCss = readFileSync(resolve(testDir, "../components/SessionEventsPanel.css"), "utf8");
const settings = readFileSync(resolve(testDir, "../components/SettingsPanel.tsx"), "utf8");
const bridge = readFileSync(resolve(testDir, "../lib/bridge.ts"), "utf8");
const viewTypes = readFileSync(resolve(testDir, "../lib/settingsViewTypes.ts"), "utf8");
// tl2065 大收拢：session events App 方法迁 binds_session.go（rot154 批2）；
// repair 轮次内核迁 internal/desktop/session/session_events_wire.go——并集读。
// tl2465 随件预存红收口：tl2011 D批拆分（772d8c18c0，20261219）把
// binds_session.go 拆九卷同包纯移动（逐字节搬运），单文件读自该日起 ENOENT
// 崩（基线 f414d5681f 探证无此文件；本件零 Go 改动，非本件引入）——读面换代
// 九卷并集拼接，needle 逐字节命中语义不变。
const backend = [
  "binding", "catalog", "listing", "openpath", "recovery", "resume", "runtime", "takeover", "transition",
].map((vol) => readFileSync(resolve(testDir, `../../../binds_session_${vol}.go`), "utf8")).join("\n") +
  readFileSync(resolve(testDir, "../../../internal/desktop/session/session_events_wire.go"), "utf8");
const prefs = readFileSync(resolve(testDir, "../../../binds_settings.go"), "utf8");
const appGo = readFileSync(resolve(testDir, "../../../app_lifecycle.go"), "utf8");
const gateEvents = readFileSync(resolve(testDir, "../../../../internal/agent/session_events.go"), "utf8");
const rotationConfig = readFileSync(resolve(testDir, "../../../../internal/config/events_rotation.go"), "utf8");
const locales = ["zh.ts", "zh-TW.ts", "en.ts"].map((name) => readFileSync(resolve(testDir, `../locales/${name}`), "utf8"));

let passed = 0;
let failed = 0;

function ok(condition: boolean, label: string) {
  if (condition) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

console.log("\ntask 333 rotation gate contract");

// Render table (81/123 lesson: a missing entry silently drops the save).
// Task 561 M7: the entry folds into the sessionStore family card (storage).
// tl1309 预存红修正：tl1134 chunk 拆分后 render table 在懒加载
// ExperimentalLabSection、union/白名单在 labPaneRegistry——读面补齐两文件
// （基线读 SettingsPanel 时这些 pin 假红）。724 起 render table 数据驱动，
// 字面量形态 pin 随机制迁移为布局数据断言。
const labSection = readFileSync(resolve(testDir, "../components/ExperimentalLabSection.tsx"), "utf8");
const labRegistry = readFileSync(resolve(testDir, "../lab/labPaneRegistry.ts"), "utf8");
const labDefault = readFileSync(resolve(testDir, "../lab/labLayoutDefault.ts"), "utf8");
const panelSources = settings + "\n" + labSection + "\n" + labRegistry;
{
  const { LAB_LAYOUT_DEFAULT_DATA } = await import("../lab/labLayoutDefault");
  const storage = LAB_LAYOUT_DEFAULT_DATA.groups.find((g) => g.key === "storage");
  ok(Boolean(storage?.entries.some((e) => e.id === "sessionStore")),
    "Render table (layout data) carries the sessionStore family entry in the storage group");
}
ok(panelSources.includes('| "sessionStore"'), "ExperimentFeatureId union exposes sessionStore");
ok(!panelSources.includes('| "eventsRotation"'), "union drops the standalone eventsRotation id (folded member since 561 M7)");
// Task 345: the repair list must answer "which session, is it safe" before the
// click — display name with the path demoted to the hover title, a status
// badge, and a disabled repair on busy rows.
ok(panel.includes("title={entry.path}"), "Row demotes the raw path to the hover title");
ok(panel.includes("events-rotation-panel__status"), "Row renders a status badge");
ok(panel.includes("entry.busy ? \"settings.eventsRotation.card.statusBusy\" : \"settings.eventsRotation.card.statusIdle\""), "Status badge picks idle/busy copy by entry.busy");
// Task 356: manual mode is a deliberate action — busy rows stay clickable
// behind a confirm, while auto/off keep the pre-disable from task 345.
ok(
  panel.includes('mode === "manual" ? busy : busy || entry.busy'),
  "repair disabled splits by mode: manual drops the entry-busy gate, auto/off keep it",
);
ok(panel.includes("settings.eventsRotation.card.busyHint"), "auto/off busy rows keep the actionable hint");
ok(
  panel.includes("settings.eventsRotation.card.busyHintManual"),
  "manual busy rows carry their own risk hint",
);
ok(
  panel.includes('window.confirm(t("settings.eventsRotation.card.busyConfirm"))'),
  "manual clicks on an in-use session confirm the collision risk first",
);
// tl1309 卡②：SessionEventsPanel 随 eventsRotation 成员行迁入可观测性组
// 「运行可观测」卡（runtimeObservability）——挂载面 needle 随迁。
ok(labSection.includes('selected === "runtimeObservability"') && labSection.includes("<SessionEventsPanel"), "runtimeObservability detail card mounts the rotation panel (tl1309 move)");
ok(panelSources.includes('import { SessionEventsPanel, type RotationMode }'), "the lab panel imports the panel with its literal mode type");

// Bridge contract: three views + two setters, declared and mocked.
const bridgeMethods = [
  "SetEventsAutoRotation(mode: string): Promise<void>;",
  "SetEventsRotation(factor: number, capMB: number): Promise<void>;",
  "SessionEventsInventory(): Promise<SessionEventsInventoryView>;",
  "CompactSessionEvents(path: string): Promise<SessionEventsCompactResult>;",
  "CompactAllSessionEvents(maxRounds: number): Promise<SessionEventsCompactResult[]>;",
];
ok(bridgeMethods.every((m) => bridge.includes(m)), "AppBindings declares all five task-333 methods");
ok(bridge.includes("export interface SessionEventsInventoryView") && bridge.includes("export interface SessionEventsCompactResult"), "Inventory/result views are exported for the panel");
ok(
  // tl2116 mock 拆分：mock 实现断言改读 bridgeBrowserMock.ts（rot154 批1）。
  readFileSync(resolve(testDir, "../lib/bridgeBrowserMock.ts"), "utf8").includes("async SetEventsAutoRotation(mode: string) { settings.eventsAutoRotation = mode; }"),
  "Mock writes the mode back to the shared settings view",
);

// Settings view plumbing (startup + main view + default view).
ok(viewTypes.includes("eventsAutoRotation?: string;") && viewTypes.includes("eventsRotationFactor?: number;") && viewTypes.includes("eventsRotationCapMB?: number;"), "SettingsView exposes all three fields");
ok(prefs.includes("func (a *App) SetEventsAutoRotation(mode string) error") && prefs.includes("func (a *App) SetEventsRotation(factor float64, capMB int64) error"), "Desktop setters exist for mode and thresholds");
ok(prefs.includes("a.pushEventsRotationSettings()"), "Both setters push into the agent save path immediately");
ok(appGo.includes("agent.SetEventsAutoRotation(") && appGo.includes("Task 333: forward the event-log rotation gate"), "Boot forwards the gate settings once");

// Backend actions.
ok(backend.includes("agent.CompactSessionFile("), "Compact API wraps the production engine entry");
ok(backend.includes("func (a *App) CompactAllSessionEvents(maxRounds int)") && backend.includes("maxRounds > 3"), "Batch repair runs a bounded multi-round loop (max 3)");
ok(backend.includes("agent.EventsLogAboveThreshold("), "Inventory over-limit marks share the gate's judgment source");
// Review round (2026-09-28) contracts:
ok(backend.includes("isSessionNotIdle(err)") && backend.includes("agent.SessionLeaseError"), "Busy skip uses the typed lease error, not a string match");
ok(backend.includes("return res, nil") && !backend.includes("return res, err"), "Per-row compact resolves with the result so Wails cannot discard skipped/error state");
ok(gateEvents.includes(`"path", path`) && gateEvents.includes("sessionEventLogOversized(path string"), "Off-mode WARN attributes the session path");
ok(rotationConfig.includes("EventsRotationCapMBMax") && rotationConfig.includes("capMB > EventsRotationCapMBMax"), "Cap is upper-bounded in config (capMB<<20 must not overflow)");
ok(panel.includes("max={1073741824}"), "Cap input mirrors the backend bound");
ok(prefs.includes("events rotation settings push skipped") && appGo.includes("events rotation gate not push"), "Failed gate pushes are logged, not silent");

// Panel behavior markers.
ok(panel.includes('const ROTATION_MODES = ["off", "manual", "auto"] as const'), "Panel offers the three-way gate");
ok(panel.includes("await app.SetEventsAutoRotation(candidate)"), "Seg buttons save the selected mode");
ok(panel.includes("await app.SetEventsRotation(Number(factor), Number(capMB))"), "Auto mode saves both thresholds");
ok(panel.includes("app.CompactAllSessionEvents(3)"), "Repair-all runs the bounded multi-round batch");
ok(panel.includes("overCount") && panel.includes("overLimit"), "Statistic card reads over-count + top offenders");
ok(panel.includes("settings.eventsRotation.desc.${mode}") && panel.includes("settings.eventsRotation.mode.${candidate}"), "Mode copy resolves through the typed locale keys");

// tl 1076: the settings inline card is a summary (over-count + summary line +
// open-panel button); the full list moved into a second-level dialog with its
// own ≥760px modal width and its own threshold controls + per-row repair.
ok(panel.includes("settings.eventsRotation.card.openPanel"), "Settings card exposes the open-repair-panel button");
ok(panel.includes("settings.eventsRotation.card.summary"), "Settings card shows a session-count summary line");
ok(panel.includes("settings.eventsRotation.card.dialogTitle"), "Repair dialog has its own aria-label title");
ok(panel.includes("SessionEventsRepairDialog"), "Full repair list lives in a dedicated dialog component");
ok(panel.includes("className=\"modal events-repair-dialog\"") && panel.includes("aria-modal=\"true\""), "Dialog is a modal dialog with aria-modal");
ok(panel.includes("events-repair-dialog__list") && panel.includes("overEntries.map"), "Dialog renders the full over-limit list (not just top three)");
ok(/\.events-repair-dialog \{[^}]*max-width: 860px/.test(panelCss), "Dialog overrides the shared 440px modal cap with ≥760px width");
ok(panel.includes("onClose") && panel.includes("setDialogOpen(false)"), "Dialog closes back to the settings summary card");

// Task 362: the LEFT-MENU entry mirrors the switch state itself (the 356
// card-button split is about busy, the menu must not gray out on
// manual/auto). The old gate treated "manual" as off AND let "off" light up —
// both wrong against the three-state mode.
// tl1309 预存红修正+卡②：灯面自 724 起数据驱动（labLightKeys 谓词 + 布局
// onKeys 引用），旧字面量形态 pin 迁移为双断言——sessionStorageNonDefault/
// eventsRotationNonDefault 两谓词在表，前者仍挂 sessionStore 卡、后者随
// eventsRotation 迁挂「运行可观测」卡。
ok(
  /sessionStorageNonDefault: \(s: SettingsView\) => \(s\.sessionStorage \?\? "v3_only"\) !== "v3_only"/.test(readFileSync(resolve(testDir, "../lab/labLightKeys.ts"), "utf8")) &&
    /eventsRotationNonDefault: \(s: SettingsView\) => \(s\.eventsAutoRotation \?\? "manual"\) !== "off"/.test(readFileSync(resolve(testDir, "../lab/labLightKeys.ts"), "utf8")) &&
    labDefault.includes('onKeys: ["sessionStorageNonDefault"]') &&
    labDefault.includes('"eventsRotationNonDefault"'),
  "sessionStore/runtimeObservability lights read the rotation mode via registry predicates (manual/auto lit, off gray, task 362 shape)",
);
ok(
  !settings.includes('on: (s.eventsAutoRotation ?? "manual") !== "manual"'),
  "the old manual-as-off gate is gone",
);

// Locales: every key present in all three languages.
const requiredKeys = [
  "settings.eventsRotation",
  "settings.eventsRotationHint",
  "settings.eventsRotation.mode.off",
  "settings.eventsRotation.mode.manual",
  "settings.eventsRotation.mode.auto",
  "settings.eventsRotation.desc.off",
  "settings.eventsRotation.desc.manual",
  "settings.eventsRotation.desc.auto",
  "settings.eventsRotation.factor",
  "settings.eventsRotation.cap",
  "settings.eventsRotation.apply",
  "settings.eventsRotation.card.overCount",
  "settings.eventsRotation.card.refresh",
  "settings.eventsRotation.card.repairAll",
  "settings.eventsRotation.card.repair",
  "settings.eventsRotation.card.empty",
  "settings.eventsRotation.card.failed",
  "settings.eventsRotation.card.skipped",
  "settings.eventsRotation.card.failedRow",
  "settings.eventsRotation.card.doneRow",
  // Task 345: idle/busy badge + hint (repair-list state).
  "settings.eventsRotation.card.statusIdle",
  "settings.eventsRotation.card.statusBusy",
  "settings.eventsRotation.card.busyHint",
  // Task 356: manual-mode risk copy split off the shared hint.
  "settings.eventsRotation.card.busyHintManual",
  "settings.eventsRotation.card.busyConfirm",
  // tl 1076: open-panel button + dialog title + summary line.
  "settings.eventsRotation.card.openPanel",
  "settings.eventsRotation.card.dialogTitle",
  "settings.eventsRotation.card.summary",
];
ok(
  locales.every((locale) => requiredKeys.every((key) => locale.includes(`"${key}"`))),
  "zh, zh-TW and en each define all task-333/345/356/1076 keys",
);

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
