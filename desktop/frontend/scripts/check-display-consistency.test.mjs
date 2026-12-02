import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { auditDisplayConsistency } from "./check-display-consistency.mjs";

const REAL_SRC = fileURLToPath(new URL("../src", import.meta.url));

function withTempSrc(files, fn) {
  const dir = mkdtempSync(join(tmpdir(), "tl1925-gate-"));
  try {
    for (const [rel, content] of Object.entries(files)) {
      const full = join(dir, rel);
      mkdirSync(dirname(full), { recursive: true });
      writeFileSync(full, content, "utf8");
    }
    return fn(dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("real frontend src passes display consistency gate cleanly", () => {
  const violations = auditDisplayConsistency(REAL_SRC);
  assert.deepEqual(violations, []);
});

test("B-1 catches IEC MiB/KiB regression in locales and crash.ts while ignoring comments", () => {
  const violations = withTempSrc({
    "locales/zh.ts": '// comment mentioning MiB is fine\nexport const zh = { "a": "超过 4 MiB" };\n',
    "lib/crash.ts": "export const line = `${x} KiB inline`;\n",
  }, auditDisplayConsistency);
  const rules = violations.filter((v) => v.rule === "B-1");
  assert.equal(rules.length, 2);
});

test("B-2 catches ad-hoc MB division formatting outside lib/format.ts", () => {
  const violations = withTempSrc({
    "components/FakeBanner.tsx": "const mb = (n: number) => (n / (1024 * 1024)).toFixed(1);\n",
    "components/FakeChart.tsx": "export const label = `${wsMax.toFixed(1)} MB`;\n",
  }, auditDisplayConsistency);
  const rules = violations.filter((v) => v.rule === "B-2");
  assert.equal(rules.length, 2);
});

test("P-1 catches context occupancy bypassing resolveContextDisplayMetrics or hard-capping 100%", () => {
  const violations = withTempSrc({
    "lib/tabHoverCard.ts": "export const pct = Math.min(100, Math.round((ctx.used / ctx.window) * 100));\n",
  }, auditDisplayConsistency);
  const rules = violations.filter((v) => v.rule === "P-1");
  assert.equal(rules.length, 2);
});

test("P-2 catches null-as-0% coercion and inverted remaining-% quota regression", () => {
  const violations = withTempSrc({
    "components/OpenCodeGoUsageSidebarCard.tsx": "export const v = `${Math.round(tier.percent ?? 0)}%`;\n",
    "components/ContextWindowRing.tsx": "import { resolveContextDisplayMetrics } from '../lib/contextPanelUtils';\nexport const left = Math.round(100 - used);\n",
  }, auditDisplayConsistency);
  const rules = violations.filter((v) => v.rule === "P-2");
  assert.equal(rules.length, 2);
});

test("P-3 catches 2-decimal cache hit rate or 80/50 threshold regression", () => {
  const violations = withTempSrc({
    "lib/contextPanelUtils.ts": "export function formatCacheHitRate(h: number, m: number) { return `${((h/(h+m))*100).toFixed(2)}%`; }\nexport function cacheHitPercentTone(p: number) { if (p >= 80) return 'good'; if (p >= 50) return 'notice'; return 'warn'; }\n",
  }, auditDisplayConsistency);
  const rules = violations.filter((v) => v.rule === "P-3");
  assert.equal(rules.length, 2);
});

test("P-4 catches bytes-divided-by-windowTokens dimensional bug", () => {
  const violations = withTempSrc({
    "components/ContextWindowRing.tsx": "import { resolveContextDisplayMetrics } from '../lib/contextPanelUtils';\nexport const injectPct = (DIRECTORY_WARN_BYTES / windowTokens) * 100;\n",
  }, auditDisplayConsistency);
  assert.equal(violations.filter((v) => v.rule === "P-4").length, 1);
});

test("M-1/M-2/M-3 catch model split-pop, raw 'default' provider slug, and dead StatusBar.modelLabel", () => {
  const violations = withTempSrc({
    "components/SubagentsPanel.tsx": "export const s = (modelRef: string) => modelRef.split('/').pop();\n",
    "components/UsageStatsPanel.tsx": "export const p = (m: string) => m.includes('/') ? m.split('/')[0] : 'default';\n",
    "components/StatusBar.tsx": "import { resolveContextDisplayMetrics } from '../lib/contextPanelUtils';\nexport interface Props { modelLabel?: string; }\n",
  }, auditDisplayConsistency);
  assert.equal(violations.filter((v) => v.rule === "M-1").length, 1);
  assert.equal(violations.filter((v) => v.rule === "M-2").length, 1);
  assert.equal(violations.filter((v) => v.rule === "M-3").length, 1);
});

test("E-1/E-2/E-3 catch hardcoded English effort, resurrected EffortSwitcher, and unsorted effort editors", () => {
  const violations = withTempSrc({
    "components/ToolCard.tsx": "export const s = `effort ${level}`;\n",
    "components/EffortSwitcher.tsx": "export function EffortSwitcher() { return null; }\n",
    "components/ProviderModelDialog.tsx": "export function ProviderModelDialog() { return null; }\n",
  }, auditDisplayConsistency);
  assert.equal(violations.filter((v) => v.rule === "E-1").length, 1);
  assert.equal(violations.filter((v) => v.rule === "E-2").length, 1);
  assert.equal(violations.filter((v) => v.rule === "E-3").length, 1);
});
