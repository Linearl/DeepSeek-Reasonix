// Run: node scripts/tsx-test.mjs src/__tests__/tl2123-tab-timing-float.test.ts
//
// tl2123 验收测试（前端上报侧毫秒取整 + 同域 beaconusage 浮点时间戳防线）：
//  ① TranscriptStore.loadLatest 的 performance.now() 浮点耗时在源头即规整为整数毫秒
//     （覆盖 bridge / bridge-retry / convert 三个 onPhase 阶段，回退取整即红）；
//  ② useController.ts 的 normalizeStageTimingMs 与 reportStageTiming 出口守卫：
//     构造 699 条真实浮点耗时（含 2154.7000000178814 / 579.5 / 4.0999999940395355 /
//     0.699999988079071 及 NaN/Inf/负值），全部经整数规整后发往 ReportTabSwitchTiming，
//     线缆 JSON 第 3 参数 0/699 含小数点（回退取整即红）；
//  ③ tl2122 同域 beaconUsageTelemetry（panel_open / dock_tab）：注入浮点时钟时
//     RecordBeaconUsage 收到的 tsUnixMs 恒为整数毫秒，非有限/负值安全钳 0。

import { TranscriptStore } from "../lib/transcriptStore";
import { normalizeStageTimingMs, reportStageTiming } from "../lib/useController";
import {
  __resetBeaconUsageForTest,
  noteDockTab,
  notePanelOpen,
} from "../lib/beaconUsageTelemetry";
import type {
  HistoryContentChunk,
  HistoryContentRef,
  HistoryEntry,
  HistorySlice,
  HistorySliceRequest,
} from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  ok(
    actual === expected,
    `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`,
  );
}

const g = globalThis as unknown as {
  window?: { go?: { main?: { App?: Record<string, unknown> } } };
};
const prevWindow = g.window;

async function main() {
  process.stdout.write("tl2123 ReportTabSwitchTiming & beaconusage float-to-int frontend guards\n");

  // ① TranscriptStore.loadLatest: fractional performance.now() -> integer onPhase ms
  {
    const origPerfNow = performance.now.bind(performance);
    let clock = 1000.1;
    let bridgeExtraMs = 579.5;
    let staleOnce = false;
    (performance as { now: () => number }).now = () => {
      clock += 1.35;
      return clock;
    };

    const makeSlice = (stale: boolean): HistorySlice => {
      const entries: HistoryEntry[] = [
        {
          entryId: "e-1",
          order: 1,
          turn: 1,
          refs: [],
          message: { role: "user", content: "hello" },
        },
        {
          entryId: "e-2",
          order: 2,
          turn: 1,
          refs: [],
          message: { role: "assistant", content: "world" },
        },
      ];
      return {
        entries,
        nextCursor: "",
        hasOlder: false,
        startTurn: 1,
        endTurn: 1,
        totalTurns: 1,
        revision: 1,
        digest: "d1",
        stale,
      };
    };

    const fakeBackend = {
      async HistorySliceForTab(_tabID: string, _req: HistorySliceRequest): Promise<HistorySlice> {
        clock += bridgeExtraMs;
        if (staleOnce) {
          staleOnce = false;
          bridgeExtraMs = 2154.7;
          return makeSlice(true);
        }
        return makeSlice(false);
      },
      async HistoryContentForTab(_tabID: string, _ref: HistoryContentRef, _chunk: number): Promise<HistoryContentChunk> {
        return { entryId: "e-1", field: "content", chunk: 0, chunks: 1, data: "", done: true, stale: false };
      },
    };

    try {
      const store = new TranscriptStore(fakeBackend);
      const phases: Array<[string, number]> = [];
      await store.loadLatest("tab-cold", "/s/cold.jsonl", {
        turns: 12,
        onPhase: (phase, ms) => phases.push([phase, ms]),
      });
      eq(phases.map(([p]) => p).join(","), "bridge,convert", "cold load emits bridge and convert phases");
      for (const [phase, ms] of phases) {
        ok(
          Number.isInteger(ms) && ms >= 0,
          `cold load onPhase(${phase}) emits non-negative integer ms (got ${ms})`,
        );
      }

      // Stale retry path covers bridge + bridge-retry + convert
      staleOnce = true;
      bridgeExtraMs = 283.5;
      const retryPhases: Array<[string, number]> = [];
      await store.loadLatest("tab-retry", "/s/retry.jsonl", {
        turns: 12,
        onPhase: (phase, ms) => retryPhases.push([phase, ms]),
      });
      eq(
        retryPhases.map(([p]) => p).join(","),
        "bridge,bridge-retry,convert",
        "stale retry emits bridge, bridge-retry, and convert phases",
      );
      for (const [phase, ms] of retryPhases) {
        ok(
          Number.isInteger(ms) && ms >= 0,
          `stale retry onPhase(${phase}) emits non-negative integer ms (got ${ms})`,
        );
      }
    } finally {
      (performance as { now: () => number }).now = origPerfNow;
    }
  }

  // ② useController.ts: normalizeStageTimingMs + reportStageTiming 699-sample float replay
  {
    eq(normalizeStageTimingMs(579.5), 580, "normalizeStageTimingMs rounds 579.5 -> 580");
    eq(normalizeStageTimingMs(2154.7000000178814), 2155, "normalizeStageTimingMs rounds 2154.7000000178814 -> 2155");
    eq(normalizeStageTimingMs(4.0999999940395355), 4, "normalizeStageTimingMs rounds 4.0999999940395355 -> 4");
    eq(normalizeStageTimingMs(0.699999988079071), 1, "normalizeStageTimingMs rounds 0.699999988079071 -> 1");
    eq(normalizeStageTimingMs(-12.3), 0, "normalizeStageTimingMs clamps negative -> 0");
    eq(normalizeStageTimingMs(Number.NaN), 0, "normalizeStageTimingMs clamps NaN -> 0");
    eq(normalizeStageTimingMs(Number.POSITIVE_INFINITY), 0, "normalizeStageTimingMs clamps +Inf -> 0");

    const dispatched: Array<{ tabID: string; stage: string; ms: number }> = [];
    g.window = {
      go: {
        main: {
          App: {
            ReportTabSwitchTiming: (tabID: string, stage: string, ms: number) => {
              dispatched.push({ tabID, stage, ms });
              return Promise.resolve();
            },
          },
        },
      },
    };

    const floatSamples = [
      ["startup:history/bridge", 2154.7000000178814],
      ["startup:history/convert", 4.0999999940395355],
      ["switch-tab:history/bridge", 283.5],
      ["switch-tab:history/convert", 0.699999988079071],
      ["session-changed:history/bridge", 579.5],
      ["open-topic:history/bridge", 262.60000002384186],
      ["switch-out:teardown", 75.4],
    ] as const;

    const total = 699;
    for (let i = 0; i < total; i += 1) {
      const [stage, ms] = floatSamples[i % floatSamples.length];
      reportStageTiming(`tab-${i % 5}`, stage, ms);
    }

    eq(dispatched.length, total, "all 699 reportStageTiming calls reached ReportTabSwitchTiming");
    let nonIntCount = 0;
    for (const call of dispatched) {
      if (!Number.isInteger(call.ms) || call.ms < 0) {
        nonIntCount += 1;
      }
      // Wire-format check: serialized JSON number for Go int/float64 has no decimal point.
      const serializedArg = JSON.stringify(call.ms);
      if (serializedArg.includes(".")) {
        nonIntCount += 1;
      }
    }
    eq(nonIntCount, 0, "0/699 ReportTabSwitchTiming calls carry fractional ms on the wire");
    eq(dispatched[0]?.ms, 2155, "sample[0] startup:history/bridge sent 2155ms");
    eq(dispatched[1]?.ms, 4, "sample[1] startup:history/convert sent 4ms");
    eq(dispatched[2]?.ms, 284, "sample[2] switch-tab:history/bridge sent 284ms");
    eq(dispatched[4]?.ms, 580, "sample[4] session-changed:history/bridge sent 580ms");
  }

  // ③ tl2122 beaconUsageTelemetry: fractional clock -> integer tsUnixMs
  {
    const beaconCalls: Array<{ signal: string; bucket: string; ts: number }> = [];
    g.window = {
      go: {
        main: {
          App: {
            RecordBeaconUsage: (signal: string, bucket: string, ts: number) => {
              beaconCalls.push({ signal, bucket, ts });
              return Promise.resolve();
            },
          },
        },
      },
    };

    let fakeNow = 1_796_750_000_123.7;
    __resetBeaconUsageForTest(() => fakeNow);

    ok(notePanelOpen("tasklist"), "panel_open accepted with fractional clock");
    ok(noteDockTab("files"), "dock_tab accepted with fractional clock");
    eq(beaconCalls.length, 2, "both beacon usage signals dispatched");
    for (const c of beaconCalls) {
      ok(
        Number.isInteger(c.ts) && c.ts === 1_796_750_000_124,
        `${c.signal}/${c.bucket} rounded fractional clock to integer 1796750000124 (got ${c.ts})`,
      );
    }

    // Non-finite clock clamps safely to 0 without emitting NaN/null over JSON.
    fakeNow = Number.NaN;
    __resetBeaconUsageForTest(() => fakeNow);
    ok(notePanelOpen("workspace"), "panel_open with NaN clock still dispatches safely");
    eq(beaconCalls[2]?.ts, 0, "NaN clock clamped to 0 integer ms");
  }

  g.window = prevWindow;
  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

main().catch((err) => {
  process.stderr.write(`${String(err)}\n`);
  process.exit(1);
});
