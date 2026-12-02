// tl1922 (Cost-A / Cost-B): single projection source of truth for desktop cost readouts.
// Contract: docs/superpowers/specs/2026-12-02-cost-dual-caliber-contract.md

import type { Translator } from "./i18n";
import { appendRateBand, normalizeRateBand, rateBandLabel, type DisplayRateBand } from "./costRateBand";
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
    "sessionCost" | "sessionCurrency" | "sessionCostComplete" | "sessionCostQuote" | "estimated"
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
  rateBand?: DisplayRateBand;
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
  rateBand?: DisplayRateBand;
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

const isBucketedQuote = (q?: CostQuote) =>
  q?.displayStatus === "bucketed" || q?.aggregateMode === "currency_buckets";

const approx = (v: string, est: boolean) => (!est || !v || v === "-" || v.startsWith("≈") ? v : `≈${v}`);

const joinTip = (parts: Array<string | undefined | false>) => parts.filter(Boolean).join(" ");

const fmtBuckets = (totals: Money[] | undefined, slot: CostReadoutSlot, t: Translator, locale?: string) => {
  const b = formatMoneyBuckets(totals, { locale });
  return b === "-" ? t("context.sessionCostBucketed") : slot === "compact" ? `≈${b}` : `${t("context.sessionCostBucketed")} ≈${b}`;
};

export function normalizeTurnCurrencyCode(currency?: string, fallback = "CNY"): string {
  const raw = (currency ?? "").trim();
  if (!raw) return fallback;
  const lo = raw.toLowerCase();
  if (raw === "\u00A5" || raw === "\uFFE5" || /^(cny|rmb|yuan|renminbi|cnh)$/.test(lo)) return "CNY";
  if (raw === "$" || /^(usd|dollars?|us dollars?|us\$)$/.test(lo)) return "USD";
  if (raw === "\u20AC" || /^euros?$/.test(lo)) return "EUR";
  if (raw === "\u00A3" || /^(gbp|pounds?|sterling)$/.test(lo)) return "GBP";
  return raw.toUpperCase();
}

export function accumulateTurnCost(
  buckets: Record<string, number>,
  usage?: Pick<WireUsage, "cost" | "costUsd" | "currency" | "currencyCode" | "costQuote"> | null,
  fallbackCurrency?: string,
): Record<string, number> {
  if (!usage) return buckets;
  const q = usage.costQuote;
  if (isBucketedQuote(q) && q?.originalTotals?.length) {
    let next: Record<string, number> | null = null;
    for (const item of q.originalTotals) {
      const n = Number(item?.amount);
      if (!Number.isFinite(n) || n <= 0) continue;
      const code = normalizeTurnCurrencyCode(item.currency || fallbackCurrency);
      next ??= { ...buckets };
      next[code] = (next[code] ?? 0) + n;
    }
    return next ?? buckets;
  }
  const sel = q?.selected?.amount !== undefined ? Number(q.selected.amount) : NaN;
  const useSel = Number.isFinite(sel) && sel > 0;
  const amount = useSel ? sel : (usage.cost ?? usage.costUsd ?? 0);
  if (typeof amount !== "number" || !Number.isFinite(amount) || amount <= 0) return buckets;
  const cur = useSel
    ? q!.selected!.currency || usage.currencyCode || usage.currency || fallbackCurrency
    : usage.currencyCode || usage.currency || q?.original?.currency || fallbackCurrency;
  const code = normalizeTurnCurrencyCode(cur, normalizeTurnCurrencyCode(fallbackCurrency));
  return { ...buckets, [code]: (buckets[code] ?? 0) + amount };
}

export function sumTurnCostBuckets(buckets: Record<string, number>): number {
  let sum = 0;
  for (const v of Object.values(buckets)) if (typeof v === "number" && Number.isFinite(v) && v > 0) sum += v;
  return sum;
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
  const rbTip = rateBandLabel(rateBand, t) ? t("billing.rateBand.tooltip") : undefined;
  const bothTip = tokensEstimated ? t("billing.estimateBothHint") : undefined;

  const make = (
    baseText: string,
    kind: CostReadoutKind,
    extra: Partial<SessionCostReadout> & { fallbackTip?: string } = {},
  ): SessionCostReadout => {
    const isEmpty = extra.isEmpty ?? false;
    return {
      text: input.appendRateBandText && !isEmpty ? appendRateBand(baseText, rateBand, t) : baseText,
      baseText,
      kind,
      estimated: extra.estimated ?? false,
      tokensEstimated,
      authoritativeZero: extra.authoritativeZero ?? false,
      isEmpty,
      amount: extra.amount ?? 0,
      currency: extra.currency,
      billingMode: extra.billingMode,
      partialPricedCount: extra.partialPricedCount,
      rateBand,
      quote: extra.quote,
      buckets: extra.buckets,
      tooltip: joinTip([t("status.spendTitle"), extra.fallbackTip, rbTip, bothTip]),
    };
  };

  if (isBucketedQuote(quote)) {
    return make(fmtBuckets(quote!.originalTotals, slot, t, locale), "bucketed", {
      estimated: true,
      quote,
      buckets: quote!.originalTotals,
    });
  }

  const fallback = quote?.displayStatus === "fallback_original";
  if (!fallback && (ctx?.sessionCostComplete === false || quote?.displayStatus === "unavailable" || quote?.costComplete === false)) {
    return make(slot === "compact" ? "-" : t("context.sessionCostUnavailable"), "unavailable", {
      estimated: true,
      isEmpty: true,
      currency: ctx?.sessionCurrency || input.sessionCurrency,
      quote,
    });
  }

  const sel = quote?.selected;
  if (quote && sel?.amount !== undefined && quote.costComplete !== false) {
    const n = Number(sel.amount);
    const currency = sel.currency || ctx?.sessionCurrency || input.sessionCurrency;
    const billingMode = quote.billingMode || input.sessionBillingMode;
    const isPartial = quote.displayStatus === "partial_priced" || (quote.partialPricedCount ?? 0) > 0;
    const isEstimated = quote.estimated !== false;

    if (fallback && Number.isFinite(n) && n > 0) {
      const core = approx(formatMoneyLocalized(n, currency, { locale, empty: "dash" }), isEstimated);
      const base = input.appendFallbackSuffix ? `${core} (${t("context.sessionCostFallback")})` : core;
      return make(base, "fallback", {
        estimated: isEstimated,
        amount: n,
        currency,
        billingMode,
        partialPricedCount: quote.partialPricedCount,
        quote,
        fallbackTip: t("context.sessionCostFallback"),
      });
    }

    if (quote.displayComplete !== false && Number.isFinite(n) && (n > 0 || quote.complete === true)) {
      if (n === 0) {
        return make(formatMoneyLocalized(0, currency, { locale, fractionDigits: 2 }), isPartial ? "partial_priced" : "zero", {
          authoritativeZero: true,
          currency,
          billingMode,
          partialPricedCount: quote.partialPricedCount,
          quote,
        });
      }
      const base = approx(formatMoneyLocalized(n, currency, { locale, empty: "dash" }), isEstimated);
      const kind: CostReadoutKind = isPartial
        ? "partial_priced"
        : billingMode === "subscription_equivalent"
          ? "payg_equivalent"
          : isEstimated ? "estimated" : "actual";
      return make(base, kind, {
        estimated: isEstimated,
        amount: n,
        currency,
        billingMode,
        partialPricedCount: quote.partialPricedCount,
        quote,
      });
    }
  }

  const scalars: Array<[number | undefined, string | undefined]> = [
    [ctx?.sessionCost, ctx?.sessionCurrency || input.sessionCurrency],
    [input.sessionCost, input.sessionCurrency || ctx?.sessionCurrency],
    [input.sessionCostUsd, ctx?.sessionCurrency || input.sessionCurrency],
  ];
  for (const [n, currency] of scalars) {
    if (typeof n === "number" && Number.isFinite(n) && n > 0) {
      return make(approx(formatMoneyLocalized(n, currency, { locale, empty: "dash" }), true), "estimated", {
        estimated: true,
        amount: n,
        currency,
      });
    }
  }

  return make(slot === "compact" ? "-" : t("context.sessionCostUnavailable"), "empty", {
    isEmpty: true,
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
  const tooltip = joinTip([
    t("status.turnCostTitle"),
    rateBandLabel(rateBand, t) ? t("billing.rateBand.tooltip") : undefined,
    tokensEstimated ? t("billing.estimateBothHint") : undefined,
  ]);

  const entries = Object.entries(input.turnCostByCurrency ?? {})
    .filter(([, n]) => typeof n === "number" && Number.isFinite(n) && n > 0)
    .sort(([a], [b]) => a.localeCompare(b));
  if (!entries.length && typeof input.turnCost === "number" && Number.isFinite(input.turnCost) && input.turnCost > 0) {
    entries.push([normalizeTurnCurrencyCode(input.currency), input.turnCost]);
  }
  if (!entries.length) {
    return { text: "-", baseText: "-", kind: "empty", estimated: false, tokensEstimated, isEmpty: true, rateBand, tooltip };
  }
  if (entries.length > 1) {
    const buckets: Money[] = entries.map(([currency, amount]) => ({ currency, amount: String(amount) }));
    const baseText = fmtBuckets(buckets, slot, t, locale);
    return {
      text: input.appendRateBandText ? appendRateBand(baseText, rateBand, t) : baseText,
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
  const [currency, amount] = entries[0];
  const isEstimated = input.usage?.costQuote ? input.usage.costQuote.estimated !== false : true;
  const baseText = approx(formatMoneyLocalized(amount, currency, { locale, empty: "dash" }), isEstimated);
  return {
    text: input.appendRateBandText ? appendRateBand(baseText, rateBand, t) : baseText,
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
  const q = input.costQuote;
  if (q) {
    if (isBucketedQuote(q)) {
      const b = formatMoneyBuckets(q.originalTotals, { locale });
      return { text: b === "-" ? t("context.sessionCostBucketed") : `≈${b}`, hasCost: true, estimated: true, bucketed: true };
    }
    if (q.displayStatus === "unavailable" || q.costComplete === false) {
      return { text: "-", hasCost: false, estimated: false, bucketed: false };
    }
    const n = q.selected?.amount !== undefined ? Number(q.selected.amount) : NaN;
    if (Number.isFinite(n) && n > 0) {
      const est = q.estimated !== false;
      return {
        text: approx(formatMoneyLocalized(n, q.selected!.currency || input.currency, { locale, empty: "dash" }), est),
        hasCost: true,
        estimated: est,
        bucketed: false,
      };
    }
    return { text: "-", hasCost: false, estimated: false, bucketed: false };
  }
  if (typeof input.cost === "number" && Number.isFinite(input.cost) && input.cost > 0) {
    return {
      text: approx(formatMoneyLocalized(input.cost, input.currency, { locale, empty: "dash" }), true),
      hasCost: true,
      estimated: true,
      bucketed: false,
    };
  }
  return { text: "-", hasCost: false, estimated: false, bucketed: false };
}
