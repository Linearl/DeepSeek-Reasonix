// tl1922 (Cost-A / Cost-B): single projection source of truth for all desktop
// cost readouts (StatusBar, ContextPanel, ContextWindowRing, TabHoverCard).
//
// Contract summary (docs/superpowers/specs/2026-12-02-cost-dual-caliber-contract.md):
//   - Official real-time balances (BalanceInfo) never carry ≈ (handled outside).
//   - Local price-book estimates (CostQuote / scalar cost / turn cost / per-source
//     cost) always carry ≈ when positive, unless explicitly marked actual
//     (`quote.estimated === false`).
//   - Authoritative zeros (post-reset / partial_priced zero total) render as a
//     bare 2-decimal zero (¥0.00 / $0.00) without ≈.
//   - Precision is uniform across all surfaces: 4 decimals for 0 < amount < 1,
//     2 decimals for amount >= 1, always passing `locale`.
//   - Mixed-currency totals never sum floats across currencies; they format per
//     ISO bucket (`≈$0.0123 + ¥0.8500` in compact slots, prefixed with the
//     bucketed label in detail slots).

import type { Translator } from "./i18n";
import { appendRateBand, normalizeRateBand, rateBandLabel, type AggregatedRateBand } from "./costRateBand";
import { formatMoneyBuckets, formatMoneyLocalized } from "./money";
import type { ContextInfo, CostQuote, Money, WireUsage } from "./types";

export type CostReadoutKind =
  | "estimated"
  | "actual"
  | "zero"
  | "payg_equivalent"
  | "fallback"
  | "partial_priced"
  | "bucketed"
  | "unavailable"
  | "empty";

export type CostReadoutSlot = "compact" | "detail";

export interface SessionCostReadoutInput {
  context?: Pick<
    ContextInfo,
    | "sessionCost"
    | "sessionCurrency"
    | "sessionCostComplete"
    | "sessionCostQuote"
    | "estimated"
  > | null;
  sessionCost?: number;
  sessionCurrency?: string;
  sessionCostUsd?: number;
  sessionBillingMode?: string;
  slot?: CostReadoutSlot;
  appendRateBandText?: boolean;
  appendFallbackSuffix?: boolean;
}

export interface SessionCostReadout {
  text: string;
  baseText: string;
  kind: CostReadoutKind;
  estimated: boolean;
  tokensEstimated: boolean;
  authoritativeZero: boolean;
  isEmpty: boolean;
  amount: number;
  currency?: string;
  billingMode?: string;
  partialPricedCount?: number;
  rateBand?: AggregatedRateBand;
  quote?: CostQuote;
  buckets?: Money[];
  tooltip: string;
}

export interface TurnCostReadoutInput {
  turnCost?: number;
  turnCostByCurrency?: Record<string, number>;
  currency?: string;
  turnRateBand?: string;
  usage?: Pick<WireUsage, "estimated" | "costQuote"> | null;
  slot?: CostReadoutSlot;
  appendRateBandText?: boolean;
}

export interface TurnCostReadout {
  text: string;
  baseText: string;
  kind: "estimated" | "actual" | "bucketed" | "empty";
  estimated: boolean;
  tokensEstimated: boolean;
  isEmpty: boolean;
  rateBand?: AggregatedRateBand;
  buckets?: Money[];
  tooltip: string;
}

export interface SourceCostReadoutInput {
  cost?: number;
  currency?: string;
  costQuote?: CostQuote;
}

export interface SourceCostReadout {
  text: string;
  hasCost: boolean;
  estimated: boolean;
  bucketed: boolean;
}

/** Normalize a currency symbol or code into an ISO 4217 code for bucketing. */
export function normalizeTurnCurrencyCode(currency?: string, fallback = "CNY"): string {
  const raw = (currency ?? "").trim();
  if (!raw) return fallback;
  const lower = raw.toLowerCase();
  if (raw === "\u00A5" || raw === "\uFFE5" || /^(cny|rmb|yuan|renminbi|cnh)$/.test(lower)) return "CNY";
  if (raw === "$" || /^(usd|dollar|dollars|us dollar|us dollars|us\$)$/.test(lower)) return "USD";
  if (raw === "\u20AC" || /^(eur|euro|euros)$/.test(lower)) return "EUR";
  if (raw === "\u00A3" || /^(gbp|pound|pounds|sterling)$/.test(lower)) return "GBP";
  if (/^[a-z]{3}$/i.test(raw)) return raw.toUpperCase();
  return raw.toUpperCase();
}

/**
 * Accumulate per-request usage cost into currency-isolated buckets so mixed
 * currencies within a single turn (e.g. USD executor + CNY subagent) never
 * add raw float64 values together.
 */
export function accumulateTurnCost(
  buckets: Record<string, number>,
  usage?: Pick<WireUsage, "cost" | "costUsd" | "currency" | "currencyCode" | "costQuote"> | null,
  fallbackCurrency?: string,
): Record<string, number> {
  if (!usage) return buckets;
  const quote = usage.costQuote;
  const isBucketed =
    quote?.displayStatus === "bucketed" || quote?.aggregateMode === "currency_buckets";
  if (isBucketed && quote?.originalTotals && quote.originalTotals.length > 0) {
    let next: Record<string, number> | null = null;
    for (const item of quote.originalTotals) {
      const n = Number(item?.amount);
      if (!Number.isFinite(n) || n <= 0) continue;
      const code = normalizeTurnCurrencyCode(item.currency || fallbackCurrency);
      if (!next) next = { ...buckets };
      next[code] = (next[code] ?? 0) + n;
    }
    return next ?? buckets;
  }

  let amount = 0;
  let currency: string | undefined;
  if (quote?.selected?.amount !== undefined) {
    const n = Number(quote.selected.amount);
    if (Number.isFinite(n) && n > 0) {
      amount = n;
      currency = quote.selected.currency || usage.currencyCode || usage.currency || fallbackCurrency;
    }
  }
  if (amount <= 0) {
    const scalar = usage.cost ?? usage.costUsd ?? 0;
    if (typeof scalar === "number" && Number.isFinite(scalar) && scalar > 0) {
      amount = scalar;
      currency = usage.currencyCode || usage.currency || quote?.original?.currency || fallbackCurrency;
    }
  }
  if (amount <= 0) return buckets;
  const code = normalizeTurnCurrencyCode(currency, normalizeTurnCurrencyCode(fallbackCurrency));
  return {
    ...buckets,
    [code]: (buckets[code] ?? 0) + amount,
  };
}

/** Scalar convenience sum for compatibility checks (e.g. > 0 presence). */
export function sumTurnCostBuckets(buckets: Record<string, number>): number {
  let sum = 0;
  for (const value of Object.values(buckets)) {
    if (typeof value === "number" && Number.isFinite(value) && value > 0) {
      sum += value;
    }
  }
  return sum;
}

function prefixApprox(formatted: string, estimated: boolean): string {
  if (!estimated || !formatted || formatted === "-") return formatted;
  return formatted.startsWith("≈") ? formatted : `≈${formatted}`;
}

function buildTooltip(parts: Array<string | undefined | null | false>): string {
  return parts.filter((part): part is string => Boolean(part && part.trim())).join(" ");
}

function formatBucketedReadout(
  totals: Money[] | undefined,
  slot: CostReadoutSlot,
  t: Translator,
  locale?: string,
): string {
  const bucketsLabel = formatMoneyBuckets(totals, { locale });
  if (bucketsLabel === "-") {
    return t("context.sessionCostBucketed");
  }
  return slot === "compact"
    ? `≈${bucketsLabel}`
    : `${t("context.sessionCostBucketed")} ≈${bucketsLabel}`;
}

export function resolveSessionCostReadout(
  input: SessionCostReadoutInput,
  t: Translator,
  locale?: string,
): SessionCostReadout {
  const slot: CostReadoutSlot = input.slot ?? "detail";
  const ctx = input.context;
  const quote = ctx?.sessionCostQuote;
  const tokensEstimated = ctx?.estimated === true;
  const rateBand = normalizeRateBand(quote?.rateBand);
  const rateBandTip = rateBandLabel(rateBand, t) ? t("billing.rateBand.tooltip") : undefined;
  const bothEstimatedTip = tokensEstimated ? t("billing.estimateBothHint") : undefined;

  const finalize = (
    partial: Omit<SessionCostReadout, "text" | "tokensEstimated" | "rateBand" | "tooltip"> & {
      fallbackTip?: string;
    },
  ): SessionCostReadout => {
    const text = input.appendRateBandText && !partial.isEmpty
      ? appendRateBand(partial.baseText, rateBand, t)
      : partial.baseText;
    const tooltip = buildTooltip([
      t("status.spendTitle"),
      partial.fallbackTip,
      rateBandTip,
      bothEstimatedTip,
    ]);
    return {
      text,
      baseText: partial.baseText,
      kind: partial.kind,
      estimated: partial.estimated,
      tokensEstimated,
      authoritativeZero: partial.authoritativeZero,
      isEmpty: partial.isEmpty,
      amount: partial.amount,
      currency: partial.currency,
      billingMode: partial.billingMode,
      partialPricedCount: partial.partialPricedCount,
      rateBand,
      quote: partial.quote,
      buckets: partial.buckets,
      tooltip,
    };
  };

  if (quote?.displayStatus === "bucketed" || quote?.aggregateMode === "currency_buckets") {
    const baseText = formatBucketedReadout(quote.originalTotals, slot, t, locale);
    return finalize({
      baseText,
      kind: "bucketed",
      estimated: true,
      authoritativeZero: false,
      isEmpty: false,
      amount: 0,
      currency: undefined,
      quote,
      buckets: quote.originalTotals,
    });
  }

  const fallbackOriginal = quote?.displayStatus === "fallback_original";
  if (
    !fallbackOriginal &&
    (ctx?.sessionCostComplete === false ||
      quote?.displayStatus === "unavailable" ||
      quote?.costComplete === false)
  ) {
    return finalize({
      baseText: slot === "compact" ? "-" : t("context.sessionCostUnavailable"),
      kind: "unavailable",
      estimated: true,
      authoritativeZero: false,
      isEmpty: true,
      amount: 0,
      currency: ctx?.sessionCurrency || input.sessionCurrency,
      quote,
    });
  }

  const selected = quote?.selected;
  if (selected?.amount !== undefined && quote?.costComplete !== false) {
    const n = Number(selected.amount);
    const currency = selected.currency || ctx?.sessionCurrency || input.sessionCurrency;
    const mode = quote.billingMode || input.sessionBillingMode;
    const partialCount = quote.partialPricedCount ?? 0;
    const isPartial = quote.displayStatus === "partial_priced" || partialCount > 0;

    if (fallbackOriginal && Number.isFinite(n) && n > 0) {
      const isEstimated = quote.estimated !== false;
      const formatted = formatMoneyLocalized(n, currency, { locale, empty: "dash" });
      const core = prefixApprox(formatted, isEstimated);
      const baseText = input.appendFallbackSuffix
        ? `${core} (${t("context.sessionCostFallback")})`
        : core;
      return finalize({
        baseText,
        kind: "fallback",
        estimated: isEstimated,
        authoritativeZero: false,
        isEmpty: false,
        amount: n,
        currency,
        billingMode: mode,
        partialPricedCount: quote.partialPricedCount,
        quote,
        fallbackTip: t("context.sessionCostFallback"),
      });
    }

    if (quote.displayComplete !== false && Number.isFinite(n) && (n > 0 || quote.complete === true)) {
      if (n === 0) {
        // Authoritative zero (post-reset or all-unpriced partial_priced):
        // always render bare 2-decimal zero without ≈.
        const baseText = formatMoneyLocalized(0, currency, { locale, fractionDigits: 2 });
        return finalize({
          baseText,
          kind: isPartial ? "partial_priced" : "zero",
          estimated: false,
          authoritativeZero: true,
          isEmpty: false,
          amount: 0,
          currency,
          billingMode: mode,
          partialPricedCount: quote.partialPricedCount,
          quote,
        });
      }
      const isEstimated = quote.estimated !== false;
      const formatted = formatMoneyLocalized(n, currency, { locale, empty: "dash" });
      const baseText = prefixApprox(formatted, isEstimated);
      const kind: CostReadoutKind = isPartial
        ? "partial_priced"
        : mode === "subscription_equivalent"
          ? "payg_equivalent"
          : isEstimated
            ? "estimated"
            : "actual";
      return finalize({
        baseText,
        kind,
        estimated: isEstimated,
        authoritativeZero: false,
        isEmpty: false,
        amount: n,
        currency,
        billingMode: mode,
        partialPricedCount: quote.partialPricedCount,
        quote,
      });
    }
  }

  // Legacy scalar fallbacks (sessions without structured CostQuote).
  const scalarCandidates: Array<{ amount?: number; currency?: string }> = [
    { amount: ctx?.sessionCost, currency: ctx?.sessionCurrency || input.sessionCurrency },
    { amount: input.sessionCost, currency: input.sessionCurrency || ctx?.sessionCurrency },
    { amount: input.sessionCostUsd, currency: ctx?.sessionCurrency || input.sessionCurrency },
  ];
  for (const candidate of scalarCandidates) {
    if (typeof candidate.amount === "number" && Number.isFinite(candidate.amount) && candidate.amount > 0) {
      const formatted = formatMoneyLocalized(candidate.amount, candidate.currency, { locale, empty: "dash" });
      return finalize({
        baseText: prefixApprox(formatted, true),
        kind: "estimated",
        estimated: true,
        authoritativeZero: false,
        isEmpty: false,
        amount: candidate.amount,
        currency: candidate.currency,
      });
    }
  }

  return finalize({
    baseText: slot === "compact" ? "-" : t("context.sessionCostUnavailable"),
    kind: "empty",
    estimated: false,
    authoritativeZero: false,
    isEmpty: true,
    amount: 0,
    currency: ctx?.sessionCurrency || input.sessionCurrency,
  });
}

export function resolveTurnCostReadout(
  input: TurnCostReadoutInput,
  t: Translator,
  locale?: string,
): TurnCostReadout {
  const slot: CostReadoutSlot = input.slot ?? "compact";
  const tokensEstimated = input.usage?.estimated === true;
  const rateBand = normalizeRateBand(input.turnRateBand);
  const rateBandTip = rateBandLabel(rateBand, t) ? t("billing.rateBand.tooltip") : undefined;
  const bothEstimatedTip = tokensEstimated ? t("billing.estimateBothHint") : undefined;
  const tooltip = buildTooltip([t("status.turnCostTitle"), rateBandTip, bothEstimatedTip]);

  const bucketEntries = Object.entries(input.turnCostByCurrency ?? {})
    .filter(([, amount]) => typeof amount === "number" && Number.isFinite(amount) && amount > 0)
    .sort(([a], [b]) => a.localeCompare(b));

  if (bucketEntries.length === 0 && typeof input.turnCost === "number" && Number.isFinite(input.turnCost) && input.turnCost > 0) {
    bucketEntries.push([normalizeTurnCurrencyCode(input.currency), input.turnCost]);
  }

  if (bucketEntries.length === 0) {
    return {
      text: "-",
      baseText: "-",
      kind: "empty",
      estimated: false,
      tokensEstimated,
      isEmpty: true,
      rateBand,
      tooltip,
    };
  }

  if (bucketEntries.length > 1) {
    const buckets: Money[] = bucketEntries.map(([currency, amount]) => ({
      currency,
      amount: String(amount),
    }));
    const baseText = formatBucketedReadout(buckets, slot, t, locale);
    const text = input.appendRateBandText ? appendRateBand(baseText, rateBand, t) : baseText;
    return {
      text,
      baseText,
      kind: "bucketed",
      estimated: true,
      tokensEstimated,
      isEmpty: false,
      rateBand,
      buckets,
      tooltip,
    };
  }

  const [currency, amount] = bucketEntries[0];
  const isEstimated = input.usage?.costQuote ? input.usage.costQuote.estimated !== false : true;
  const formatted = formatMoneyLocalized(amount, currency, { locale, empty: "dash" });
  const baseText = prefixApprox(formatted, isEstimated);
  const text = input.appendRateBandText ? appendRateBand(baseText, rateBand, t) : baseText;
  return {
    text,
    baseText,
    kind: isEstimated ? "estimated" : "actual",
    estimated: isEstimated,
    tokensEstimated,
    isEmpty: false,
    rateBand,
    tooltip,
  };
}

export function resolveSourceCostReadout(
  input: SourceCostReadoutInput,
  t: Translator,
  locale?: string,
): SourceCostReadout {
  const quote = input.costQuote;
  if (quote) {
    if (quote.displayStatus === "bucketed" || quote.aggregateMode === "currency_buckets") {
      const bucketsLabel = formatMoneyBuckets(quote.originalTotals, { locale });
      return {
        text: bucketsLabel === "-" ? t("context.sessionCostBucketed") : `≈${bucketsLabel}`,
        hasCost: true,
        estimated: true,
        bucketed: true,
      };
    }
    if (quote.displayStatus === "unavailable" || quote.costComplete === false) {
      return { text: "-", hasCost: false, estimated: false, bucketed: false };
    }
    if (quote.selected?.amount !== undefined) {
      const n = Number(quote.selected.amount);
      if (Number.isFinite(n) && n > 0) {
        const isEstimated = quote.estimated !== false;
        const formatted = formatMoneyLocalized(n, quote.selected.currency || input.currency, { locale, empty: "dash" });
        return {
          text: prefixApprox(formatted, isEstimated),
          hasCost: true,
          estimated: isEstimated,
          bucketed: false,
        };
      }
      return { text: "-", hasCost: false, estimated: false, bucketed: false };
    }
  }

  if (typeof input.cost === "number" && Number.isFinite(input.cost) && input.cost > 0) {
    const formatted = formatMoneyLocalized(input.cost, input.currency, { locale, empty: "dash" });
    return {
      text: prefixApprox(formatted, true),
      hasCost: true,
      estimated: true,
      bucketed: false,
    };
  }
  return { text: "-", hasCost: false, estimated: false, bucketed: false };
}
