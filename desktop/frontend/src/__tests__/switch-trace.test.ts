// Run: npx tsx src/__tests__/switch-trace.test.ts
//
// tl2310: 会话切换分层关联计时——前端采集侧契约。三态口径映射、append-only
// 前缀判定（实测数③）、回访间隔（实测数②）与 collector 闭环回传（实测数①
// 载荷字段）逐条断言；采样关闭 = 零回传；同 tab 新 hydrate 自动取消旧观察。

import assert from "node:assert/strict";
import { prefixAppendOnly, switchTraceState, beginSwitchTrace, lastRevisitGapMs, resetSwitchTrace } from "../lib/switchTrace";
import { noteStageTiming, resetSessionMonitor } from "../lib/sessionMonitor";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

// ── 三态口径（验收 2）───────────────────────────────────────────────
ok(switchTraceState("preserveCachedHistory") === "resident-hit", "preserveCachedHistory → resident-hit");
ok(switchTraceState("caller") === "resident-hit", "caller-contract skip → resident-hit");
ok(switchTraceState("local-snapshot") === "resident-hit", "local-snapshot → resident-hit");
ok(switchTraceState("resident-stale") === "resident-stale", "resident-stale → resident-stale");
ok(switchTraceState("resident-stale-tail-first") === "resident-stale", "tail-first 形态 → resident-stale");
ok(switchTraceState("cache-vetoed") === "resident-stale", "cache-vetoed（指纹拒绝重载）→ resident-stale");
ok(switchTraceState("backend-fetch") === "cold", "backend-fetch（冷开）→ cold");
ok(switchTraceState("reset") === "cold", "reset（主动重建）→ cold");

// ── 实测数③：append-only 前缀判定 ──────────────────────────────────
const ids = (n: number, suffix = ""): { id: string }[] =>
  Array.from({ length: n }, (_, i) => ({ id: `msg-${i}${suffix}` }));

ok(prefixAppendOnly(ids(5), ids(9)).appendOnly === true, "新=旧+追加 → 只追加成立");
ok(prefixAppendOnly(ids(5), ids(9), ).compared === 5, "只追加比较条数=旧序列长");
const mutated = ids(9);
mutated[2].id = "msg-2-rewritten";
ok(prefixAppendOnly(ids(5), mutated).appendOnly === false, "中段改写 → 只追加不成立");
ok(prefixAppendOnly(ids(9), ids(5)).appendOnly === false, "新序列更短（改写/收缩）→ 不成立");
const bigOld = ids(5000);
ok(prefixAppendOnly(bigOld, ids(6000)).appendOnly === true, "超护栏旧序列仍按前缀证明（截断成立）");
ok(prefixAppendOnly(ids(3), ids(4, "-x")).appendOnly === false, "首条 id 即漂移 → 不成立");

// ── 实测数②：回访间隔 ──────────────────────────────────────────────
resetSwitchTrace();
ok(lastRevisitGapMs("tab-r", 1000) === undefined, "首访无回访间隔");
ok(lastRevisitGapMs("tab-r", 17000) === 16000, "二访间隔=now-上次");
ok(lastRevisitGapMs("tab-r", 15000) === 0, "时钟回拨钳到 0");

// ── collector 闭环回传 ──────────────────────────────────────────────
type Captured = { tab: string; payload: Record<string, unknown> };
function installReportSwitchTrace(): Captured[] {
  const captured: Captured[] = [];
  (globalThis as Record<string, unknown>).window = {
    go: {
      main: {
        App: {
          ReportSwitchTrace: (tabID: string, payload: string) => {
            captured.push({ tab: tabID, payload: JSON.parse(payload) as Record<string, unknown> });
            return Promise.resolve();
          },
        },
      },
    },
  };
  return captured;
}

async function main() {
  resetSessionMonitor();
  const captured = installReportSwitchTrace();

  // ① 采样开：五段 + 实测数齐上。
  const collector = beginSwitchTrace("tab-open", 41, true);
  collector.noteState("resident-stale");
  collector.noteValidity(7);
  collector.noteRead(120);
  collector.noteApply(45);
  collector.noteStaleReload(ids(6), ids(10), 1200, 2600);
  collector.observeSendReady({
    getMeta: () => ({ ready: true, runtime: { phase: "ready" } }),
    residency: { top1Bytes: 900, top2Bytes: 700, idleBytes: 450 },
  });
  // 视口段素材：观察开窗后落定的一段 first-frame 埋点（模拟 hydrate apply
  // 之后 transcript 首帧完成——at 必须晚于观察窗起点才计入）。
  noteStageTiming("tab-open", "transcript:first-frame", 18);
  await sleep(300); // 一轮 200ms 轮询足够闭环。
  ok(captured.length === 1, `采样开：一次回传（实际 ${captured.length}）`);
  const p = captured[0]?.payload ?? {};
  ok(p.seq === 41, "seq=noteBeginSwitch 序号");
  ok(p.state === "resident-stale", "三态进载荷");
  ok(p.validMs === 7 && p.assembleMs === 165, `五段：valid/assemble（${p.validMs}/${p.assembleMs}）`);
  ok(p.viewportMs === 18, `五段：viewport 取首帧埋点值（${p.viewportMs}）`);
  ok(p.appendOnly === "true" && p.staleOldBytes === 1200 && p.staleNewBytes === 2600, "实测数③进载荷");
  ok(p.staleOldItems === 6 && p.staleNewItems === 10, "实测数③条数进载荷");
  ok(p.top1Bytes === 900 && p.top2Bytes === 700 && p.idleBytes === 450, "实测数②字节进载荷");
  ok(p.revisitKnown === undefined, "tab 首访：无回访间隔，不带 revisit 键");
  ok(typeof p.sendReadyLagMs === "number", `实测数①时差进载荷（${p.sendReadyLagMs}）`);

  // ①b 二次 hydrate：回访间隔进载荷（实测数②的回访人次口径）。
  const second = beginSwitchTrace("tab-open", 45, true);
  second.noteState("resident-hit");
  second.observeSendReady({ getMeta: () => ({ ready: true, runtime: { phase: "ready" } }) });
  await sleep(300);
  const secondPayload = captured.filter((c) => c.payload.seq === 45)[0]?.payload ?? {};
  ok(secondPayload.revisitKnown === true && typeof secondPayload.revisitMs === "number",
    `二次回访间隔进载荷（${secondPayload.revisitMs}ms）`);

  // ② 采样关：零回传零轮询。
  const offCollector = beginSwitchTrace("tab-off", 42, false);
  offCollector.noteState("cold");
  offCollector.observeSendReady({ getMeta: () => ({ ready: true }) });
  await sleep(300);
  ok(captured.every((c) => c.tab !== "tab-off"), `采样关：不回传（回传 ${captured.length} 条均非 tab-off）`);

  // ③ 同 tab 新 collector 自动取消旧观察：旧 collector 永不回传。
  const stale = beginSwitchTrace("tab-supersede", 43, true);
  stale.noteState("cold");
  stale.observeSendReady({ getMeta: () => ({ ready: false }) }); // runtime 未就绪→旧 poll 一直等
  const fresh = beginSwitchTrace("tab-supersede", 44, true); // 新 hydrate 开始
  fresh.noteState("cold");
  fresh.observeSendReady({ getMeta: () => ({ ready: true, runtime: { phase: "ready" } }) });
  noteStageTiming("tab-supersede", "transcript:first-frame", 5);
  await sleep(300);
  const supTab = captured.filter((c) => c.tab === "tab-supersede");
  ok(supTab.length === 1, `同 tab 旧观察被取消（只回传新样本，实际 ${supTab.length}）`);
  ok(supTab[0]?.payload.seq === 44, "回传的是新 collector 的 seq");

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

main().catch((err) => {
  process.stdout.write(`FAIL: ${err}\n`);
  process.exit(1);
});
