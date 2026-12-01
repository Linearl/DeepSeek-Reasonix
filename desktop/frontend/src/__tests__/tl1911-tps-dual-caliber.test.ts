// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1911-tps-dual-caliber.test.ts
//
// tl1911 (TPS-A) + tl1913 (TPS-B Level 1) acceptance & drift-guard suite:
//   1. Dual-density SSOT (ASCII 0.3 / CJK 0.6) + cross-language mirror guard
//      (Go compact_live.go weights + CJK Unicode ranges === frontend
//      tokenEstimate.ts) + anti-regression scan ensuring Composer/useController
//      no longer inline bare `/ 4`.
//   2. Quantitative dual-density accuracy checks (Chinese improvement over ÷4,
//      English non-regression, incremental chunk sum === one-shot full text).
//   3. C3 estimate-vs-actual reconciliation math (positive/negative/zero delta and
//      honest null degradation when actual or estimate is absent).
//   4. All 7 TPS display surfaces honor C1 (estimates carry `~`, actuals do not),
//      including compaction liveReadout (both full and sub-500ms tokens-only legs),
//      compaction hover metrics templates, StatusBar formatTps, Composer runMetrics,
//      provider probe actuals, and sub-agent readouts.
//   5. Three-locale copy alignment around "估算 vs 实际" (estimate vs actual) with
//      `~` semantics & tool-call template deviation explicitly stated and no
//      stale "精确值/精確值" mix-ups.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  ASCII_TOKENS_PER_CHAR,
  CJK_TOKENS_PER_CHAR,
  computeEstimateReconciliation,
  countDualDensityChars,
  estimateRawTokensFromText,
  estimateTokensFromChars,
  estimateTokensFromText,
  roundEstimatedTokens,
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

function parseGoFloatConst(src: string, name: string): number | null {
  const m = src.match(new RegExp(`${name}\\s*=\\s*([0-9]+(?:\\.[0-9]+)?)\\b`));
  return m ? Number(m[1]) : null;
}

function extractCJKRangeHexLiterals(src: string, fnHeader: string): string {
  const idx = src.indexOf(fnHeader);
  if (idx < 0) return "";
  const rest = src.slice(idx);
  const end = rest.indexOf("}");
  if (end < 0) return "";
  const matches = rest.slice(0, end).match(/0x[0-9a-fA-F]+\b/g) ?? [];
  return matches.map((s) => s.toLowerCase()).join(",");
}

// ── 1. Dual-density SSOT & Go/TS mirror drift guard ──────────────────────────
{
  process.stdout.write("SSOT: dual-density weights + Go/TS mirror guard (tl1911/tl1913)\n");
  eq(ASCII_TOKENS_PER_CHAR, 0.3, "frontend ASCII_TOKENS_PER_CHAR equals 0.3");
  eq(CJK_TOKENS_PER_CHAR, 0.6, "frontend CJK_TOKENS_PER_CHAR equals 0.6");
  eq(estimateTokensFromChars(-4), 0, "negative chars clamp to 0");
  eq(estimateTokensFromChars(0), 0, "zero chars return 0");
  eq(estimateTokensFromChars(Number.NaN), 0, "NaN chars clamp to 0");
  eq(estimateTokensFromChars(Number.POSITIVE_INFINITY), 0, "Infinity chars clamp to 0");
  eq(estimateTokensFromChars(1), 0, "1 ASCII char (0.3) rounds to 0 tokens");
  eq(estimateTokensFromChars(2), 1, "2 ASCII chars (0.6) round up to 1 token");
  eq(estimateTokensFromChars(4), 1, "4 ASCII chars (1.2) round to 1 token");
  eq(estimateTokensFromChars(40), 12, "40 ASCII chars equal 12 tokens (0.3 tok/char)");

  // Dual-density text estimation: Chinese vs old ÷4 and English non-regression.
  eq(estimateTokensFromText(""), 0, "empty text returns 0");
  eq(estimateTokensFromText("你好"), 1, "2 CJK chars (1.2) round to 1 token");
  eq(estimateTokensFromText("你好，世界！"), 4, "6 CJK chars + fullwidth punct (3.6) round to 4 tokens (vs 2 under ÷4)");
  const cn100 = "中".repeat(100);
  const cn100Est = estimateTokensFromText(cn100);
  const cn100Legacy = Math.round(cn100.length / 4);
  eq(cn100Est, 60, "100 Chinese chars estimate 60 tokens (0.6 tok/char)");
  ok(cn100Est > cn100Legacy * 2, `100 Chinese chars dual-density (${cn100Est}) is >2x legacy ÷4 (${cn100Legacy})`);

  // Quantitative reconciliation against typical BPE ground truth:
  // Chinese prose (~27 chars, real DeepSeek/o200k BPE ~17 tokens):
  //   legacy ÷4 = 7 (-59% error), dual-density = 16 (-6% error).
  const cnSample = "请帮我重构这个模块，确保前端和后端的估算口径完全一致。";
  const cnDual = estimateTokensFromText(cnSample);
  const cnLegacy = Math.round(cnSample.length / 4);
  const cnActual = 17;
  const cnDualRec = computeEstimateReconciliation(cnDual, cnActual)!;
  const cnLegacyRec = computeEstimateReconciliation(cnLegacy, cnActual)!;
  ok(
    Math.abs(cnDualRec.deltaPercent) < Math.abs(cnLegacyRec.deltaPercent),
    `Chinese prose error shrinks dramatically: dual-density ${cnDual} (${cnDualRec.deltaPercentText}) vs legacy ÷4 ${cnLegacy} (${cnLegacyRec.deltaPercentText}) against BPE ~${cnActual}`,
  );

  // Mixed Chinese + code (~52 chars, real BPE ~24 tokens):
  const mixedSample = "修改 Composer.tsx 的 runMetrics 函数，把估算偏差降到最低。";
  const mixedDual = estimateTokensFromText(mixedSample);
  const mixedLegacy = Math.round(mixedSample.length / 4);
  ok(mixedDual > mixedLegacy, `mixed CN+code estimate improves (${mixedDual} vs legacy ${mixedLegacy})`);

  // Pure English prose / code non-regression: 0.3 tok/char stays close to real BPE (~0.25-0.32).
  const enCode = 'export function estimateTokensFromText(text: string): number { return 0; }';
  const enDual = estimateTokensFromText(enCode);
  const enLegacy = Math.round(enCode.length / 4);
  ok(enDual >= enLegacy && enDual <= Math.round(enCode.length * 0.35), `English code does not regress (${enDual} vs legacy ${enLegacy})`);

  // Unrounded incremental chunk accumulation === one-shot estimation (zero per-chunk drift).
  const streamText = "第一段中文输出，配合 TypeScript code snippet 与 JSON {\"key\":\"value\"}。";
  let rawSum = 0;
  for (const ch of streamText) {
    rawSum += estimateRawTokensFromText(ch);
  }
  eq(roundEstimatedTokens(rawSum), estimateTokensFromText(streamText), "per-char unrounded accumulation matches one-shot full-text estimate");

  // Surrogate pair (Extension B Han character U+20000) counted as 1 CJK code point, not 2 UTF-16 units.
  const extB = "\u{20000}\u{20001}";
  const extBCounts = countDualDensityChars(extB);
  eq(extBCounts.cjkChars, 2, "CJK Extension B surrogate pairs count as 2 CJK code points");
  eq(extBCounts.asciiChars, 0, "CJK Extension B surrogate pairs have 0 ASCII count");

  // Dual-fail self-check: parsers must catch drifted or missing Go constants.
  ok(parseGoFloatConst("compactionLiveASCIITokensPerChar = 0.99", "compactionLiveASCIITokensPerChar") !== ASCII_TOKENS_PER_CHAR, "dual-fail: drifted Go ASCII literal is detected");
  eq(parseGoFloatConst("const unrelated = 0.3", "compactionLiveASCIITokensPerChar"), null, "dual-fail: missing Go ASCII literal returns null");
  ok(parseGoFloatConst("compactionLiveCJKTokensPerChar = 0.99", "compactionLiveCJKTokensPerChar") !== CJK_TOKENS_PER_CHAR, "dual-fail: drifted Go CJK literal is detected");
  eq(parseGoFloatConst("const unrelated = 0.6", "compactionLiveCJKTokensPerChar"), null, "dual-fail: missing Go CJK literal returns null");

  const goCompactLive = readFileSync(resolve(repoRoot, "internal/agent/compact_live.go"), "utf8");
  const tsTokenEstimate = readFileSync(resolve(here, "../lib/tokenEstimate.ts"), "utf8");
  const goASCII = parseGoFloatConst(goCompactLive, "compactionLiveASCIITokensPerChar");
  const goCJK = parseGoFloatConst(goCompactLive, "compactionLiveCJKTokensPerChar");
  eq(goASCII, ASCII_TOKENS_PER_CHAR, "Go compactionLiveASCIITokensPerChar matches frontend ASCII_TOKENS_PER_CHAR");
  eq(goCJK, CJK_TOKENS_PER_CHAR, "Go compactionLiveCJKTokensPerChar matches frontend CJK_TOKENS_PER_CHAR");
  ok(goCompactLive.includes("estimateLiveTokensFromCounts("), "Go compact_live.go routes conversion through estimateLiveTokensFromCounts");

  const tsRanges = extractCJKRangeHexLiterals(tsTokenEstimate, "export function isCJKCodePoint(");
  const goRanges = extractCJKRangeHexLiterals(goCompactLive, "func isCJKCodePoint(");
  ok(tsRanges.length > 0 && tsRanges === goRanges, `Go and TS isCJKCodePoint Unicode ranges match (${tsRanges})`);

  const composerSrc = readFileSync(resolve(here, "../components/Composer.tsx"), "utf8");
  const controllerSrc = readFileSync(resolve(here, "../lib/useController.ts"), "utf8");
  ok(composerSrc.includes("estimateRawTokensFromText("), "Composer.tsx consumes dual-density estimateRawTokensFromText SSOT");
  ok(composerSrc.includes('title={t("composer.runStripEstimateHint")}'), "Composer.tsx surfaces runStripEstimateHint tooltip on run-strip metrics");
  ok(!/Math\.round\([^)]*\/\s*4\s*\)/.test(composerSrc), "Composer.tsx has no bare inline `/ 4` estimate");
  ok(controllerSrc.includes("estimateRawTokensFromText("), "useController.ts consumes dual-density estimateRawTokensFromText SSOT");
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
  const probeLocaleSrc = readFileSync(resolve(here, "../lib/providerSettingsLocale.ts"), "utf8");

  // ① StatusBar turn_tps
  ok(/function formatTps[\s\S]*?const prefix = estimated \? "~" : "";/.test(statusBarSrc), "surface ① StatusBar formatTps uses ~ for estimated fallback");
  ok(statusBarSrc.includes("formatTps(lastRequestTps, Boolean(usage?.estimated))"), "surface ① StatusBar passes usage.estimated into lastRequestTps");

  // ②③ Composer run-strip + ContextWindowRing settlement wiring
  ok(appSrc.includes("turnDoneAt={state.turnDoneAt}") && appSrc.includes("lastTurnOutputEstimated={state.lastTurnOutputEstimated}"), "surface ②③ App.tsx wires turnDoneAt and lastTurnOutputEstimated to Composer");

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
  ok(en["composer.runStripEstimateHint"].includes("~") && /estimate/i.test(en["composer.runStripEstimateHint"]) && /actual/i.test(en["composer.runStripEstimateHint"]) && /tool/i.test(en["composer.runStripEstimateHint"]), "en runStripEstimateHint states ~ estimate, tool-call deviation, and actual calibration");
  ok(zh["composer.runStripEstimateHint"].includes("~") && zh["composer.runStripEstimateHint"].includes("估算") && zh["composer.runStripEstimateHint"].includes("实际") && zh["composer.runStripEstimateHint"].includes("工具") && !zh["composer.runStripEstimateHint"].includes("精确值"), "zh runStripEstimateHint uses 估算 vs 实际 and notes tool-call template deviation (no 精确值 mix-up)");
  ok(zhTW["composer.runStripEstimateHint"].includes("~") && zhTW["composer.runStripEstimateHint"].includes("估算") && zhTW["composer.runStripEstimateHint"].includes("實際") && zhTW["composer.runStripEstimateHint"].includes("工具") && !zhTW["composer.runStripEstimateHint"].includes("精確值"), "zh-TW runStripEstimateHint uses 估算 vs 實際 and notes tool-call template deviation (no 精確值 mix-up)");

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
