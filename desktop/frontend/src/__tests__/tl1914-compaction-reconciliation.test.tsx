// tl1914 (TPS-D): 压缩卡估算精度对账端到端测试。
// 覆盖：
// 1. reducer: compaction_done 继承 summaryOutputTokens（有值与缺省/0 降级）；
// 2. CompactionMetricsCard: 估算 > 0 且实际 > 0 时渲染契约 C3 三字段（估算 ~N / 实际 M / 偏差 ±P%）；
// 3. 降级对偶: usage 不可得（summaryOutputTokens 缺省或 0）时仅渲染 ~N tokens 估算态，不渲染实际/偏差腿；
// 4. 水合/无流式估算但有实际 usage 时渲染裸实际值（无 ~）且 compactionHasMetrics 为 true；
// 5. 三语键（zh / zh-TW / en）齐备且遵循「估算 vs 实际」统一术语。

import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { initialState, reducer, type State } from "../lib/useController";
import type { CompactionItem } from "../lib/transcriptRows";
import { CompactionMetricsCard, compactionHasMetrics } from "../components/CompactionMetricsCard";
import { LocaleProvider } from "../lib/i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

let passed = 0;
let failed = 0;
const ok = (cond: boolean, msg: string) => {
  if (!cond) {
    console.error(`FAIL: ${msg}`);
    failed += 1;
    process.exitCode = 1;
  } else {
    passed += 1;
  }
};

type Action = Parameters<typeof reducer>[1];
const ev = (e: unknown) => ({ type: "event", e } as unknown as Action);
const started = () => ev({ kind: "compaction_started", compaction: { trigger: "auto", pass: 1 } });
const progress = (tokens: number, tps: number) =>
  ev({ kind: "compaction_progress", compaction: { trigger: "auto", pass: 1, tokens, tokensPerSec: tps } });
const done = (summaryOutputTokens?: number) =>
  ev({
    kind: "compaction_done",
    compaction: {
      trigger: "auto",
      pass: 1,
      outcome: "ok",
      messages: 7,
      summary: "- final",
      sourceTokens: 100_000,
      projectionTokens: 20_000,
      summaryHitTokens: 90_000,
      summaryMissTokens: 10_000,
      ...(summaryOutputTokens !== undefined ? { summaryOutputTokens } : {}),
      durationMs: 12_000,
    },
  });

const lastCompaction = (s: State) =>
  [...s.items].reverse().find((it): it is CompactionItem => it.kind === "compaction");

const renderCard = (item: CompactionItem) =>
  renderToStaticMarkup(
    React.createElement(
      LocaleProvider,
      null,
      React.createElement(CompactionMetricsCard, { item }),
    ),
  );

// 1. reducer: inherits summaryOutputTokens when present, defaults to 0 when absent
{
  let s = initialState;
  s = reducer(s, started());
  s = reducer(s, progress(950, 32));
  s = reducer(s, done(1000));
  const card = lastCompaction(s);
  ok(card !== undefined, "reducer: terminal compaction card created");
  ok(card?.tokens === 950, `reducer: estimated tokens inherited (${card?.tokens})`);
  ok(card?.summaryOutputTokens === 1000, `reducer: summaryOutputTokens inherited (${card?.summaryOutputTokens})`);

  let s2 = initialState;
  s2 = reducer(s2, started());
  s2 = reducer(s2, progress(950, 32));
  s2 = reducer(s2, done(undefined));
  const card2 = lastCompaction(s2);
  ok(card2?.summaryOutputTokens === 0, `reducer: absent summaryOutputTokens defaults to 0 (${card2?.summaryOutputTokens})`);
}

// 2. CompactionMetricsCard: reconciled readout (est ~N / actual M / delta ±P%)
{
  const base: CompactionItem = {
    kind: "compaction",
    id: "c1",
    pending: false,
    trigger: "auto",
    messages: 7,
    summary: "",
    archive: "",
    tokens: 1080,
    tokensPerSec: 32,
    summaryOutputTokens: 1000,
    durationMs: 12_000,
  };
  const overHtml = renderCard(base);
  ok(overHtml.includes("est. ~1.1K / actual 1K / delta +8%"), `reconciled positive delta: ${overHtml}`);
  ok(overHtml.includes("~32 tokens/s"), `tps still marked with ~: ${overHtml}`);

  const underHtml = renderCard({ ...base, tokens: 880, summaryOutputTokens: 1000 });
  ok(underHtml.includes("est. ~880 / actual 1K / delta -12%"), `reconciled negative delta: ${underHtml}`);

  const exactHtml = renderCard({ ...base, tokens: 500, summaryOutputTokens: 500 });
  ok(exactHtml.includes("est. ~500 / actual 500 / delta 0%"), `reconciled zero delta: ${exactHtml}`);
}

// 3. Honest degradation: no usage -> estimate-only (~N tokens), no actual/delta legs
{
  const noUsage: CompactionItem = {
    kind: "compaction",
    id: "c2",
    pending: false,
    trigger: "auto",
    messages: 5,
    summary: "",
    archive: "",
    tokens: 850,
    tokensPerSec: 25,
    summaryOutputTokens: 0,
  };
  const zeroHtml = renderCard(noUsage);
  ok(zeroHtml.includes("~850 tokens"), `degraded (0) shows ~850 tokens: ${zeroHtml}`);
  ok(!zeroHtml.includes("actual") && !zeroHtml.includes("delta"), `degraded (0) omits actual/delta legs: ${zeroHtml}`);

  const undefHtml = renderCard({ ...noUsage, summaryOutputTokens: undefined });
  ok(undefHtml.includes("~850 tokens"), `degraded (undefined) shows ~850 tokens: ${undefHtml}`);
  ok(!undefHtml.includes("actual") && !undefHtml.includes("delta"), `degraded (undefined) omits actual/delta legs: ${undefHtml}`);
}

// 4. Actual-only (e.g. hydrated card without in-memory live estimate): bare actual, no ~
{
  const actualOnly: CompactionItem = {
    kind: "compaction",
    id: "c3",
    pending: false,
    trigger: "auto",
    messages: 5,
    summary: "",
    archive: "",
    tokens: 0,
    tokensPerSec: 0,
    summaryOutputTokens: 640,
  };
  ok(compactionHasMetrics(actualOnly), "compactionHasMetrics is true when only summaryOutputTokens > 0");
  const actualHtml = renderCard(actualOnly);
  ok(actualHtml.includes("640 tokens") && !actualHtml.includes("~640"), `actual-only renders bare 640 tokens without ~: ${actualHtml}`);
  ok(!actualHtml.includes("delta"), `actual-only omits delta leg: ${actualHtml}`);
}

// 5. i18n: all 3 locales carry the new keys with required placeholders
for (const [name, dict] of [
  ["zh", zh],
  ["zh-TW", zhTW],
  ["en", en],
] as const) {
  const rec = dict["compaction.metricsTokensReconciledValue"];
  const act = dict["compaction.metricsTokensActualValue"];
  ok(
    typeof rec === "string" && rec.includes("~{est}") && rec.includes("{actual}") && rec.includes("{delta}"),
    `${name}: metricsTokensReconciledValue carries ~{est}, {actual}, {delta}`,
  );
  ok(
    typeof act === "string" && act.includes("{n}") && !act.includes("~"),
    `${name}: metricsTokensActualValue carries bare {n} without ~`,
  );
}

console.log(`tl1914 compaction reconciliation: ${passed} passed, ${failed} failed`);
