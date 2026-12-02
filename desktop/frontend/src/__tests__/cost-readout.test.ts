// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/cost-readout.test.ts
//
// tl1922 (Cost-A / Cost-B) pure-function contract tests for lib/costReadout.ts:
//   - Production quote (estimated: true, context.estimated: false) prefixes ≈ on all slots.
//   - Precision: < 1 -> 4 decimals, >= 1 -> 2 decimals, across session/turn/source readouts.
//   - Authoritative zero (post-reset / partial_priced zero) renders bare 2-decimal zero without ≈.
//   - Mixed currencies (bucketed / turnCostByCurrency) never sum floats across currencies.
//   - Unavailable / empty never leaks stale scalar sessionCost.
//   - Three-language keys exist for billing.estimateBothHint & context.sessionCostDetailDisclosure.

import {
  accumulateTurnCost,
  normalizeTurnCurrencyCode,
  resolveSessionCostReadout,
  resolveSourceCostReadout,
  resolveTurnCostReadout,
  sumTurnCostBuckets,
} from "../lib/costReadout";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import type { Translator } from "../lib/i18n";
import type { CostQuote } from "../lib/types";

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

function eq(actual: unknown, expected: unknown, label: string) {
  const same = JSON.stringify(actual) === JSON.stringify(expected);
  if (same) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

const tEn: Translator = (key, vars) => {
  let raw: string = (en as Record<string, string>)[key] ?? key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      raw = raw.replace(`{${k}}`, String(v));
    }
  }
  return raw;
};

const tZh: Translator = (key, vars) => {
  let raw: string = (zh as Record<string, string>)[key] ?? (en as Record<string, string>)[key] ?? key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      raw = raw.replace(`{${k}}`, String(v));
    }
  }
  return raw;
};

console.log("\ncostReadout pure-function contract (tl1922)");

// 1. Production quote: estimated=true, context.estimated=false -> both slots render ≈ with uniform precision.
const prodSmallQuote: CostQuote = {
  original: { amount: "0.0042", currency: "CNY" },
  selected: { amount: "0.0042", currency: "CNY" },
  estimated: true,
  costComplete: true,
  displayComplete: true,
  complete: true,
  displayStatus: "matched",
  aggregateMode: "single_currency",
};
const smallCompact = resolveSessionCostReadout(
  { context: { sessionCostQuote: prodSmallQuote, sessionCostComplete: true, estimated: false }, slot: "compact" },
  tZh,
  "zh-CN",
);
const smallDetail = resolveSessionCostReadout(
  { context: { sessionCostQuote: prodSmallQuote, sessionCostComplete: true, estimated: false }, slot: "detail" },
  tZh,
  "zh-CN",
);
eq(smallCompact.text, "≈¥0.0042", "small production quote renders 4 decimals with ≈ in compact slot");
eq(smallDetail.text, "≈¥0.0042", "small production quote renders identically in detail slot");
ok(!smallCompact.tooltip.includes(zh["billing.estimateBothHint"]), "non-estimated tokens omit both-estimated tooltip hint");

const prodLargeQuote: CostQuote = {
  ...prodSmallQuote,
  original: { amount: "1.25", currency: "USD" },
  selected: { amount: "1.25", currency: "USD" },
};
const largeDetail = resolveSessionCostReadout(
  { context: { sessionCostQuote: prodLargeQuote, sessionCostComplete: true, estimated: true }, slot: "detail" },
  tEn,
  "en-US",
);
eq(largeDetail.text, "≈$1.25", ">= 1 quote renders 2 decimals with single ≈ even when tokens are also estimated");
ok(!largeDetail.text.startsWith("≈≈"), "never doubles the ≈ prefix");
ok(largeDetail.tooltip.includes(en["billing.estimateBothHint"]), "estimated tokens append both-estimated hint to tooltip");

// 2. Authoritative zero (post-reset CNY & USD + partial_priced zero): bare 2-decimal zero without ≈.
const resetZeroCny: CostQuote = {
  original: { amount: "0", currency: "CNY" },
  selected: { amount: "0", currency: "CNY" },
  estimated: true,
  costComplete: true,
  displayComplete: true,
  complete: true,
  displayStatus: "matched",
  aggregateMode: "single_currency",
};
const resetZeroCnyCompact = resolveSessionCostReadout(
  { context: { sessionCost: 0, sessionCostComplete: true, sessionCostQuote: resetZeroCny }, sessionCost: 9.99, slot: "compact" },
  tZh,
  "zh-CN",
);
const resetZeroCnyDetail = resolveSessionCostReadout(
  { context: { sessionCost: 0, sessionCostComplete: true, sessionCostQuote: resetZeroCny }, sessionCost: 9.99, slot: "detail" },
  tZh,
  "zh-CN",
);
eq(resetZeroCnyCompact.text, "¥0.00", "reset zero CNY renders bare ¥0.00 in compact slot");
eq(resetZeroCnyDetail.text, "¥0.00", "reset zero CNY renders bare ¥0.00 in detail slot");
eq(resetZeroCnyCompact.authoritativeZero, true, "reset zero sets authoritativeZero=true");

const resetZeroUsd: CostQuote = {
  ...resetZeroCny,
  original: { amount: "0", currency: "USD" },
  selected: { amount: "0", currency: "USD" },
};
const resetZeroUsdReadout = resolveSessionCostReadout(
  { context: { sessionCost: 0, sessionCostComplete: true, sessionCostQuote: resetZeroUsd }, slot: "compact" },
  tEn,
  "en-US",
);
eq(resetZeroUsdReadout.text, "$0.00", "reset zero USD renders bare $0.00 without ≈");

const partialZero: CostQuote = {
  ...resetZeroCny,
  displayStatus: "partial_priced",
  partialPricedCount: 5,
};
const partialZeroReadout = resolveSessionCostReadout(
  { context: { sessionCost: 0, sessionCostComplete: true, sessionCostQuote: partialZero }, slot: "detail" },
  tZh,
  "zh-CN",
);
eq(partialZeroReadout.text, "¥0.00", "partial_priced zero renders bare ¥0.00 without ≈");
eq(partialZeroReadout.kind, "partial_priced", "partial_priced zero preserves partial_priced kind");

// 3. Bucketed mixed-currency: compact vs detail formatting & no stale scalar leak.
const mixedQuote: CostQuote = {
  original: { amount: "0", currency: "" },
  originalTotals: [
    { amount: "0.0123", currency: "USD" },
    { amount: "0.85", currency: "CNY" },
  ],
  estimated: true,
  costComplete: true,
  displayComplete: false,
  complete: false,
  displayStatus: "bucketed",
  aggregateMode: "currency_buckets",
};
const mixedCompact = resolveSessionCostReadout(
  { context: { sessionCost: 99, sessionCostComplete: false, sessionCostQuote: mixedQuote }, sessionCost: 99, slot: "compact" },
  tZh,
  "en-US",
);
const mixedDetail = resolveSessionCostReadout(
  { context: { sessionCost: 99, sessionCostComplete: false, sessionCostQuote: mixedQuote }, sessionCost: 99, slot: "detail" },
  tZh,
  "en-US",
);
ok(mixedCompact.text.startsWith("≈") && mixedCompact.text.includes("0.0123") && mixedCompact.text.includes("0.8500"), `compact bucketed renders ≈buckets (${mixedCompact.text})`);
ok(!mixedCompact.text.includes("多币种"), `compact bucketed omits prefix label (${mixedCompact.text})`);
ok(mixedDetail.text.startsWith("多币种 ≈") && mixedDetail.text.includes("0.0123") && mixedDetail.text.includes("0.8500"), `detail bucketed includes 多币种 prefix (${mixedDetail.text})`);

// 4. Unavailable never leaks stale scalar sessionCost.
const unavailCompact = resolveSessionCostReadout(
  { context: { sessionCost: 12.34, sessionCurrency: "USD", sessionCostComplete: false }, sessionCost: 12.34, slot: "compact" },
  tZh,
  "zh-CN",
);
const unavailDetail = resolveSessionCostReadout(
  { context: { sessionCost: 12.34, sessionCurrency: "USD", sessionCostComplete: false }, sessionCost: 12.34, slot: "detail" },
  tZh,
  "zh-CN",
);
eq(unavailCompact.text, "-", "unavailable compact slot renders - and never leaks stale scalar");
eq(unavailDetail.text, "费用不可估算", "unavailable detail slot renders 费用不可估算 and never leaks stale scalar");
eq(unavailCompact.isEmpty, true, "unavailable marks isEmpty=true");

// 5. Turn cost bucketing: never sums USD and CNY floats; <1 uses 4 decimals; empty renders -.
eq(normalizeTurnCurrencyCode("¥"), "CNY", "¥ normalizes to CNY");
eq(normalizeTurnCurrencyCode("$"), "USD", "$ normalizes to USD");

let buckets: Record<string, number> = {};
buckets = accumulateTurnCost(buckets, { cost: 0.0042, currency: "CNY" });
const singleTurn = resolveTurnCostReadout({ turnCostByCurrency: buckets, slot: "compact" }, tZh, "zh-CN");
eq(singleTurn.text, "≈¥0.0042", "small turn cost preserves 4 decimals with ≈ (no 2-decimal truncation)");

buckets = accumulateTurnCost(buckets, { cost: 0.015, currency: "USD" });
eq(Object.keys(buckets).sort(), ["CNY", "USD"], "mixed turn costs stay in separate currency buckets");
ok(Math.abs(buckets.CNY - 0.0042) < 1e-12 && Math.abs(buckets.USD - 0.015) < 1e-12, "USD and CNY amounts are never added together");
ok(sumTurnCostBuckets(buckets) > 0, "sumTurnCostBuckets reports positive presence");

const mixedTurnCompact = resolveTurnCostReadout({ turnCostByCurrency: buckets, slot: "compact" }, tZh, "en-US");
const mixedTurnDetail = resolveTurnCostReadout({ turnCostByCurrency: buckets, slot: "detail" }, tZh, "en-US");
ok(mixedTurnCompact.kind === "bucketed" && mixedTurnCompact.text.startsWith("≈") && mixedTurnCompact.text.includes("0.0042") && mixedTurnCompact.text.includes("0.0150"), `mixed turn cost compact formats both buckets (${mixedTurnCompact.text})`);
ok(mixedTurnDetail.text.startsWith("多币种 ≈"), `mixed turn cost detail carries 多币种 prefix (${mixedTurnDetail.text})`);

const emptyTurn = resolveTurnCostReadout({ turnCost: 0, turnCostByCurrency: {}, currency: "CNY", slot: "compact" }, tZh, "zh-CN");
eq(emptyTurn.text, "-", "empty turn cost renders - instead of fake ¥0.00");
eq(emptyTurn.isEmpty, true, "empty turn cost marks isEmpty=true");

// 6. Per-source cost readout: unified ≈ & bucketed support.
const srcSingle = resolveSourceCostReadout({ cost: 0.0085, currency: "CNY" }, tZh, "zh-CN");
eq(srcSingle.text, "≈¥0.0085", "per-source single currency carries ≈ with 4 decimals");
const srcBucketed = resolveSourceCostReadout({ cost: 0, costQuote: mixedQuote }, tZh, "en-US");
ok(srcBucketed.hasCost && srcBucketed.bucketed && srcBucketed.text.startsWith("≈") && srcBucketed.text.includes("0.0123"), `per-source bucketed renders ≈buckets (${srcBucketed.text})`);
const srcZero = resolveSourceCostReadout({ cost: 0, currency: "CNY" }, tZh, "zh-CN");
eq(srcZero.text, "-", "per-source zero renders -");

// 7. i18n tri-lingual keys check.
ok(Boolean(en["billing.estimateBothHint"] && zh["billing.estimateBothHint"] && zhTW["billing.estimateBothHint"]), "billing.estimateBothHint exists in en/zh/zh-TW");
ok(Boolean(en["context.sessionCostDetailDisclosure"] && zh["context.sessionCostDetailDisclosure"] && zhTW["context.sessionCostDetailDisclosure"]), "context.sessionCostDetailDisclosure exists in en/zh/zh-TW");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
