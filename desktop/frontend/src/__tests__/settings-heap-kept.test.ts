// Run: tsx src/__tests__/settings-heap-kept.test.ts
// tl2164: the 60s heap-pool rolling size gets a settings-panel input.
// Contract test over the full chain (config setter dual-write → render mirror
// row → view readback → App method → bridge → panel input → three locales).

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const settings = readFileSync(resolve(testDir, "../components/ExperimentalLabSection.tsx"), "utf8");
const settingsViewTypes = readFileSync(resolve(testDir, "../lib/settingsViewTypes.ts"), "utf8");
const bridge = readFileSync(resolve(testDir, "../lib/bridge.ts"), "utf8");
const configEdit = readFileSync(resolve(testDir, "../../../../internal/config/edit.go"), "utf8");
const configRender = readFileSync(resolve(testDir, "../../../../internal/config/render.go"), "utf8");
const settingsPrefs = readFileSync(resolve(testDir, "../../../binds_settings.go"), "utf8");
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

console.log("\ntl2164 heap-pool rolling size UI contract");

// Config chain: the setter dual-writes [agent] + [desktop] mirror, and the
// render table lists the mirror (a mirror the renderer drops is a silent
// save-loss — the task 81/123 lesson).
ok(configEdit.includes("c.Desktop.PerfMonitorHeapKept = kept") && configEdit.includes("c.Agent.PerfMonitorHeapKept = kept"), "config setter dual-writes agent + desktop mirror");
ok(configRender.includes("perf_monitor_heap_kept = %d   # desktop: settings-view mirror"), "render table lists the desktop mirror row");

// Desktop chain: view readback helper + Wails App method exist.
ok(readFileSync(resolve(testDir, "../../../internal/desktop/settingsview/projection.go"), "utf8").includes("func PerfMonitorHeapKeptForView"), "view readback helper exists (mirror wins, [agent] fallback)");
ok(settingsPrefs.includes("func (a *App) SetPerfMonitorHeapKept(kept int) error"), "Wails App setter exists");

// Frontend chain: bridge declaration + mock, view type, panel input.
ok(bridge.includes("SetPerfMonitorHeapKept(kept: number): Promise<void>;"), "AppBindings declares the tl2164 method");
ok(readFileSync(resolve(testDir, "../lib/bridgeBrowserMock.ts"), "utf8").includes("async SetPerfMonitorHeapKept() {}"), "Mock exists for the dev shell");
ok(settingsViewTypes.includes("perfMonitorHeapKept?: number;"), "Settings view type carries the readback field");
ok(settings.includes("const [perfHeapKept, setPerfHeapKept] = useState<number>(s.perfMonitorHeapKept ?? 15)"), "Panel state starts at the built-in 15 default");
ok(settings.includes("await app.SetPerfMonitorHeapKept(perfHeapKept)"), "Panel input saves through the App setter");
ok(settings.includes("min={1}") && settings.includes("max={180}"), "Input carries the clamped range 1..180");

// Locales: both new keys in all three languages, and the hardcoded "3 kept"
// phrasing (double source of truth with the configurable pool) is gone from
// the perf-monitor hints.
ok(
  locales.every((locale) => locale.includes('"settings.perfMonitor.heapKept"') && locale.includes('"settings.perfMonitor.heapKeptHint"')),
  "zh, zh-TW and en each define the kept label + hint",
);
ok(
  locales.every((locale) => !locale.includes("3 份") && !locale.includes("3-file") && !locale.includes("newest 3 kept")),
  "No locale hint still hardcodes the old 3-file pool",
);

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
