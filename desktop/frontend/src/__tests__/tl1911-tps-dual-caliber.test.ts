// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1911-tps-dual-caliber.test.ts
//
// tl1911 (TPS-A) acceptance & drift-guard suite:
//   1. ÷4 single source of truth + cross-language mirror guard (Go compact_live.go
//      compactionLiveCharsPerToken === frontend CHARS_PER_TOKEN) + anti-regression
//      scan ensuring Composer/useController no longer inline bare `/ 4`.
//   2. C3 estimate-vs-actual reconciliation math (positive/negative/zero delta and
//      honest null degradation when actual or estimate is absent).
//   3. All 7 TPS display surfaces honor C1 (estimates carry `~`, actuals do not),
//      including compaction liveReadout (both full and sub-500ms tokens-only legs),
//      compaction hover metrics templates, StatusBar formatTps, Composer runMetrics,
//      provider probe actuals, and sub-agent readouts.
//   4. Three-locale copy alignment around "估算 vs 实际" (estimate vs actual) with
//      `~` semantics explicitly stated and no stale "精确值/精確值" mix-ups.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  CHARS_PER_TOKEN,
  computeEstimateReconciliation,
  estimateTokensFromChars,
} from "../lib/tokenEstimate";
import { compactionLiveReadout } from "../lib/compactionLive";
import type { Translator } from "../lib/i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(here, "../../../..");

let passed = 0;
let failed = 0;

function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq<T>(actual: T, expected: T, label: string) {
  if (actual === expected) {
    ok(true, label);
  } else {
    ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
}

function makeTranslator(dict: Record<string, string>): Translator {
  return ((key: string, vars?: Record<string, string | number>) => {
    let out = dict[key] ?? key;
    if (vars) {
      for (const [k, v] of Object.entries(vars)) {
        out = out.replaceAll(`{${k}}`, String(v));
      }
    }
    return out;
  }) as Translator;
}

function parseGoCompactionCharsPerToken(src: string): number | null {
  const m = src.match(/compactionLiveCharsPerToken\s*=\s*(\d+)\b/);
  return m ? Number(m[1]) : null;
}

// ── 1. ÷4 single source of truth & Go/TS mirror drift guard ──────────────────
{
  process.stdout.write("SSOT: CHARS_PER_TOKEN + Go/TS mirror guard\n");
  eq(CHARS_PER_TOKEN, 4, "frontend CHARS_PER_TOKEN equals 4");
  eq(estimateTokensFromChars(-4), 0, "negative chars clamp to 0");
  eq(estimateTokensFromChars(0), 0, "zero chars return 0");
  eq(estimateTokensFromChars(Number.NaN), 0, "NaN chars clamp to 0");
  eq(estimateTokensFromChars(Number.POSITIVE_INFINITY), 0, "Infinity chars clamp to 0");
  eq(estimateTokensFromChars(1), 0, "1 char rounds to 0 tokens");
  eq(estimateTokensFromChars(2), 1, "2 chars round up to 1 token (Math.round)");
  eq(estimateTokensFromChars(4), 1, "4 chars equal 1 token");
  eq(estimateTokensFromChars(40), 10, "40 chars equal 10 tokens");

  // Dual-fail self-check: parser must catch drifted or missing Go constants.
  ok(parseGoCompactionCharsPerToken("compactionLiveCharsPerToken = 99") !== CHARS_PER_TOKEN, "dual-fail: drifted Go literal is detected");
  eq(parseGoCompactionCharsPerToken("const unrelated = 4"), null, "dual-fail: missing Go literal returns null");

  const goCompactLive = readFileSync(resolve(repoRoot, "internal/agent/compact_live.go"), "utf8");
  const goRatio = parseGoCompactionCharsPerToken(goCompactLive);
  eq(goRatio, CHARS_PER_TOKEN, "Go compactionLiveCharsPerToken matches frontend CHARS_PER_TOKEN");
  ok(goCompactLive.includes("estimateLiveTokensFromRunes("), "Go compact_live.go routes conversion through estimateLiveTokensFromRunes");

  const composerSrc = readFileSync(resolve(here, "../components/Composer.tsx"), "utf8");
  const controllerSrc = readFileSync(resolve(here, "../lib/useController.ts"), "utf8");
  ok(composerSrc.includes("estimateTokensFromChars("), "Composer.tsx consumes estimateTokensFromChars SSOT");
  ok(!/Math\.round\([^)]*\/\s*4\s*\)/.test(composerSrc), "Composer.tsx has no bare inline `/ 4` estimate");
  ok(controllerSrc.includes("estimateTokensFromChars("), "useController.ts consumes estimateTokensFromChars SSOT");
  ok(!/Math\.round\([^)]*\/\s*4\s*\)/.test(controllerSrc), "useController.ts has no bare inline `/ 4` estimate");
}

// ── 2. C3 reconciliation calculation (aligned with dsh-live-token-stats) ─────
{
  process.stdout.write("C3: computeEstimateReconciliation math & degradation\n");
  const over = computeEstimateReconciliation(2123, 1966);
  ok(over !== null && over.deltaPercent === 8 && over.deltaPercentText === "+8%", "overestimate 2123 vs 1966 yields +8%");
  const under = computeEstimateReconciliation(500, 1000);
  ok(under !== null && under.deltaPercent === -50 && under.deltaPercentText === "-50%", "underestimate 500 vs 1000 yields -50%");
  const exact = computeEstimateReconciliation(1000, 1000);
  ok(exact !== null && exact.deltaPercent === 0 && exact.deltaPercentText === "0%", "exact match yields 0%");
  eq(computeEstimateReconciliation(0, 1000), null, "zero estimate degrades honestly to null");
  eq(computeEstimateReconciliation(1000, 0), null, "zero actual degrades honestly to null");
  eq(computeEstimateReconciliation(null, 1000), null, "missing estimate degrades to null");
  eq(computeEstimateReconciliation(1000, undefined), null, "missing actual degrades to null");
  eq(computeEstimateReconciliation(-10, 100), null, "negative estimate degrades to null");
  eq(computeEstimateReconciliation(Number.NaN, 100), null, "NaN estimate degrades to null");
}

// ── 3. Compaction live readout carries ~ across all three locales ────────────
{
  process.stdout.write("C1: compactionLiveReadout carries ~ on both legs in all 3 locales\n");
  const now = 1_000_000;
  const locales: Array<[string, Record<string, string>]> = [
    ["en", en as unknown as Record<string, string>],
    ["zh", zh as unknown as Record<string, string>],
    ["zh-TW", zhTW as unknown as Record<string, string>],
  ];
  for (const [name, dict] of locales) {
    const t = makeTranslator(dict);
    const full = compactionLiveReadout({ pending: true, startedAt: now - 40_000, tokens: 12300, tokensPerSec: 45 }, now, t);
    ok(full.includes("~12.3K tokens · ~45 tokens/s"), `${name}: full compaction live readout marks both tokens and tps with ~`);
    const subFloor = compactionLiveReadout({ pending: true, startedAt: now - 5_000, tokens: 800, tokensPerSec: 0 }, now, t);
    ok(subFloor.includes("~800 tokens"), `${name}: sub-500ms tokens-only compaction leg still carries ~`);
    eq(compactionLiveReadout({ pending: false, startedAt: now - 40_000, tokens: 12300, tokensPerSec: 45 }, now, t), "", `${name}: resolved card emits empty live readout`);
  }
}

// ── 4. 7-surface contract audit (estimates carry ~, actuals do not) ──────────
{
  process.stdout.write("C1: 7-surface precision marker audit\n");
  const statusBarSrc = readFileSync(resolve(here, "../components/StatusBar.tsx"), "utf8");
  const toolCardSrc = readFileSync(resolve(here, "../components/ToolCard.tsx"), "utf8");
  const appSrc = readFileSync(resolve(here, "../App.tsx"), "utf8");
  const projSrc = readFileSync(resolve(here, "../app-runtime/conversationProjection.ts"), "utf8");
  const probeLocaleSrc = readFileSync(resolve(here, "../lib/providerSettingsLocale.ts"), "utf8");

  // ① StatusBar turn_tps
  ok(/function formatTps[\s\S]*?const prefix = estimated \? "~" : "";/.test(statusBarSrc), "surface ① StatusBar formatTps uses ~ for estimated fallback");
  ok(statusBarSrc.includes("formatTps(lastRequestTps, Boolean(usage?.estimated))"), "surface ① StatusBar passes usage.estimated into lastRequestTps");

  // ②③ Composer run-strip + ContextWindowRing settlement wiring
  ok(appSrc.includes("turnDoneAt={state.turnDoneAt}") && appSrc.includes("lastTurnOutputEstimated={state.lastTurnOutputEstimated}"), "surface ②③ App.tsx wires turnDoneAt and lastTurnOutputEstimated to Composer");
  ok(projSrc.includes("lastTurnOutputEstimated: runtime.lastTurnOutputEstimated"), "surface ②③ conversationProjection wires lastTurnOutputEstimated");

  // ④ Compaction templates (estimates carry ~, actual rows do not)
  const dicts: Array<[string, Record<string, string>]> = [
    ["en", en as unknown as Record<string, string>],
    ["zh", zh as unknown as Record<string, string>],
    ["zh-TW", zhTW as unknown as Record<string, string>],
  ];
  for (const [name, dict] of dicts) {
    ok(dict["compaction.liveReadout"].includes("~{tokens}") && dict["compaction.liveReadout"].includes("~{tps}"), `${name}: surface ④ compaction.liveReadout marks both legs with ~`);
    ok(dict["compaction.metricsTpsValue"].startsWith("~"), `${name}: surface ④ compaction.metricsTpsValue starts with ~`);
    ok(dict["compaction.metricsTokensValue"].startsWith("~"), `${name}: surface ④ compaction.metricsTokensValue starts with ~`);
    ok(!dict["compaction.metricsInputValue"].includes("~"), `${name}: surface ④ compaction.metricsInputValue (provider actual) has no ~`);
    ok(!dict["compaction.metricsReleasedValue"].includes("~"), `${name}: surface ④ compaction.metricsReleasedValue has no ~`);
  }

  // ⑤ Provider probe actuals must NOT carry ~
  const probeTimingLines = probeLocaleSrc.split(/\r?\n/).filter((l) => l.includes("providerUI.testTiming"));
  ok(probeTimingLines.length >= 6 && probeTimingLines.every((l) => !l.includes("~")), "surface ⑤ provider probe actuals carry no ~ prefix");

  // ⑥⑦ Sub-agent readouts already follow ~N tok/s contract
  ok(toolCardSrc.includes("` · ~${sp.tokensPerSec} tok/s`"), "surface ⑥ ToolCard sub-agent readout carries ~ prefix");
  ok(statusBarSrc.includes("` · ~${job.tps} tok/s`"), "surface ⑦ StatusBar job-table sub-agent readout carries ~ prefix");
}

// ── 5. Three-locale copy alignment ("估算 vs 实际") ──────────────────────────
{
  process.stdout.write("i18n: unified estimate-vs-actual copy across en / zh / zh-TW\n");
  ok(en["composer.runStripEstimateHint"].includes("~") && /estimate/i.test(en["composer.runStripEstimateHint"]) && /actual/i.test(en["composer.runStripEstimateHint"]), "en runStripEstimateHint states ~ estimate vs actual");
  ok(zh["composer.runStripEstimateHint"].includes("~") && zh["composer.runStripEstimateHint"].includes("估算") && zh["composer.runStripEstimateHint"].includes("实际") && !zh["composer.runStripEstimateHint"].includes("精确值"), "zh runStripEstimateHint uses 估算 vs 实际 (no 精确值 mix-up)");
  ok(zhTW["composer.runStripEstimateHint"].includes("~") && zhTW["composer.runStripEstimateHint"].includes("估算") && zhTW["composer.runStripEstimateHint"].includes("實際") && !zhTW["composer.runStripEstimateHint"].includes("精確值"), "zh-TW runStripEstimateHint uses 估算 vs 實際 (no 精確值 mix-up)");

  ok(en["status.tpsTitle"].includes("~") && /actual/i.test(en["status.tpsTitle"]) && /estimated/i.test(en["status.tpsTitle"]), "en status.tpsTitle explains actual vs ~ estimated");
  ok(zh["status.tpsTitle"].includes("~") && zh["status.tpsTitle"].includes("实际") && zh["status.tpsTitle"].includes("估算"), "zh status.tpsTitle explains 实际 vs ~ 估算");
  ok(zhTW["status.tpsTitle"].includes("~") && zhTW["status.tpsTitle"].includes("實際") && zhTW["status.tpsTitle"].includes("估算"), "zh-TW status.tpsTitle explains 實際 vs ~ 估算");

  ok(en["settings.subagentTpsHint"].includes("~N tok/s") && /estimated/i.test(en["settings.subagentTpsHint"]), "en subagentTpsHint marks ~N tok/s as estimated");
  ok(zh["settings.subagentTpsHint"].includes("~N tok/s") && zh["settings.subagentTpsHint"].includes("估算"), "zh subagentTpsHint marks ~N tok/s as 估算");
  ok(zhTW["settings.subagentTpsHint"].includes("~N tok/s") && zhTW["settings.subagentTpsHint"].includes("估算"), "zh-TW subagentTpsHint marks ~N tok/s as 估算");

  eq(new Set([en["composer.runStripEstimateHint"], zh["composer.runStripEstimateHint"], zhTW["composer.runStripEstimateHint"]]).size, 3, "three locales have distinct runStripEstimateHint copy");
  eq(new Set([en["status.tpsTitle"], zh["status.tpsTitle"], zhTW["status.tpsTitle"]]).size, 3, "three locales have distinct status.tpsTitle copy");
}

process.stdout.write(`\ntl1911 TPS dual-caliber: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
