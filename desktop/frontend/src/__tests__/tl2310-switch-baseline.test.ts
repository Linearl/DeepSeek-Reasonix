// Run: npx tsx src/__tests__/tl2310-switch-baseline.test.ts
//
// tl2310 阶段①新基线：三组实测数（大/中/小会话各一组）——经真实
// TranscriptStore 链路（loadLatest 灌数据 → switchResidencySnapshot 读数）
// 与 prefixAppendOnly 判定产出。口径与判据：
//   实测数②（§8.3）：最近两个视口 + 一个空闲会话各占的记录字节；
//   实测数③（§8.3）：过期重载中可证只追加的判定 + 只读尾部可省的读字节；
//   开销红线（验收 5）：append-only 判定在最大样本上 <1ms。
// 实测数①（视口→允许发送时差）由 GUI 采样（聚合行 send_ready_lag_ms 键），
// 无头环境不含渲染与 runtime 启动时钟，不在本文件产出。
// 实测汇总块（MEASURED OUTPUT）为报告引用源；机制断言失败即测试红。

import assert from "node:assert/strict";
import { performance } from "node:perf_hooks";
import { TranscriptStore, type TranscriptBackend } from "../lib/transcriptStore";
import { prefixAppendOnly, lastRevisitGapMs, resetSwitchTrace } from "../lib/switchTrace";
import type { HistoryEntry, HistorySlice } from "../lib/types";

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

// ── 会话数据构造：真实 HistoryEntry 形态（user/assistant 交替，正文按样本
// 规模给定字符量；recordBytes 按正文 UTF-16 长度近似留存字节）。
function entry(id: string, turn: number, bodyChars: number): HistoryEntry {
  const role = turn % 2 === 0 ? "user" : "assistant";
  const filler = "x".repeat(bodyChars);
  return {
    entryId: id,
    turn,
    order: turn,
    message: { role, content: `${id}:${filler}` } as unknown as HistoryEntry["message"],
    refs: [],
  };
}

function sliceOf(entries: HistoryEntry[], revision: number): HistorySlice {
  return {
    entries,
    nextCursor: "",
    hasOlder: false,
    totalTurns: entries.length,
    startTurn: 1,
    endTurn: entries.length,
    stale: false,
    revision,
    revisionKnown: true,
    digest: `d${revision}`,
    epoch: 2,
  };
}

// 三组样本（大/中/小）：条数 × 每条正文 ≈ 会话字节量级。
const SAMPLES = [
  { name: "large", tab: "tab-large", items: 5000, bodyChars: 250 },
  { name: "medium", tab: "tab-medium", items: 600, bodyChars: 200 },
  { name: "small", tab: "tab-small", items: 12, bodyChars: 150 },
];

async function main() {
  resetSwitchTrace();
  console.log("\ntl2310 三组实测数（store 层真实链路）\n================");
  console.log("MEASURED OUTPUT BEGIN（报告引用源）");

  // 可变当前页：三会话依次灌进同一 store（数②的全景要求三会话共存），
  // backend 每次返回「当前样本页」。
  let currentPage: HistorySlice = sliceOf([], 1);
  const store = new TranscriptStore({
    HistorySliceForTab: async () => currentPage,
    HistoryContentForTab: async () => {
      throw new Error("content refs are not exercised in this test");
    },
  } as unknown as TranscriptBackend);
  const projections = new Map<string, { items: { id: string }[]; bodyBytes: number }>();

  // A. 实测数②：三会话依次灌进同一 store（一次会话窗内的 resident 全景），
  //    snapshot 按 recency 读 top1（最新=large）/ top2（次新=medium）/
  //    idle（最老=small）。
  for (const s of SAMPLES) {
    const entries = Array.from({ length: s.items }, (_, i) => entry(`e-${s.name}-${i}`, i, s.bodyChars));
    currentPage = sliceOf(entries, 1);
    const projection = await store.loadLatest(s.tab, `/tmp/session-${s.name}.jsonl`);
    assert.ok(projection, `${s.name} loadLatest must return a projection`);
    const stats = store.sessionStats(s.tab, `/tmp/session-${s.name}.jsonl`);
    assert.ok(stats, `${s.name} must be resident`);
    projections.set(s.name, { items: projection.items as { id: string }[], bodyBytes: stats.bodyBytes });
    console.log(`  [${s.name}] records=${stats.records} items=${stats.bodyBytes ? stats.items : 0} bodyBytes=${stats.bodyBytes} (${(stats.bodyBytes / 1024).toFixed(1)} KiB)`);
  }
  const snap = store.switchResidencySnapshot();
  console.log(`  [②-residency] top1Bytes=${snap.top1Bytes} top2Bytes=${snap.top2Bytes} idleBytes=${snap.idleBytes}`);
  // recency 口径：loadLatest 顺序 large→medium→small，touch 把最新用移尾
  // —— top1=最新（small，刚切回的视口）、top2=次新（medium，刚切走的视口）、
  // idle=最老（large，更早空闲的会话）。
  ok(snap.top1Bytes === projections.get("small")!.bodyBytes, "② top1=最新视口（small）独占字节");
  ok(snap.top2Bytes === projections.get("medium")!.bodyBytes, "② top2=次新视口（medium）独占字节");
  ok(snap.idleBytes === projections.get("large")!.bodyBytes, "② idle=最久空闲会话（large）独占字节");
  ok(snap.idleBytes > snap.top2Bytes && snap.top2Bytes > snap.top1Bytes, "② 字节序 idle(large)>top2(medium)>top1(small)");

  // B. 实测数②-回访：离开 17s 回来的间隔读数（10–30s 区间样本）。
  resetSwitchTrace();
  const gap = lastRevisitGapMs("tab-large", 1_000_000);
  lastRevisitGapMs("tab-large", 1_017_000);
  const revisit = lastRevisitGapMs("tab-large", 1_034_500);
  ok(gap === undefined, "② 首访无回访间隔");
  ok(revisit === 17_500, "② 回访间隔 10-30s 区间可读出");

  // C. 实测数③：过期重载 append-only 判定（旧驻留 vs 新版本前缀）+ 开销红线。
  //    大会话：旧 5000 条 + 尾部追加 500 条（真实增长形态：同 id 前缀）。
  const oldItems = projections.get("large")!.items;
  const appendedTail = Array.from({ length: 500 }, (_, i) => ({ id: `e-large-live-${i}` }));
  const newItems = [...oldItems, ...appendedTail];
  const t0 = performance.now();
  const verdict = prefixAppendOnly(oldItems, newItems);
  const judgeMs = performance.now() - t0;
  const oldBytes = projections.get("large")!.bodyBytes;
  const perRecord = oldBytes / oldItems.length;
  const newBytes = Math.round(newItems.length * perRecord);
  console.log(`  [③-appendonly-large] appendOnly=${verdict.appendOnly} oldItems=${oldItems.length} newItems=${newItems.length} oldBytes=${oldBytes} tailOnlyBytes≈${newBytes - oldBytes} judgeMs=${judgeMs.toFixed(3)} truncated=${verdict.truncated}`);
  ok(verdict.appendOnly === true, "③ 大会话追加增长 → 可证只追加");
  ok(judgeMs < 1, `③ 判定开销 <1ms 红线（实测 ${judgeMs.toFixed(3)}ms）`);

  //    中会话（600 条）+ 小会话（12 条）同形态判定与开销。
  for (const name of ["medium", "small"] as const) {
    const o = projections.get(name)!.items;
    const n = [...o, ...Array.from({ length: 10 }, (_, i) => ({ id: `${name}-live-${i}` }))];
    const t = performance.now();
    const v = prefixAppendOnly(o, n);
    const ms = performance.now() - t;
    const ob = projections.get(name)!.bodyBytes;
    const nb = Math.round(n.length * (ob / o.length));
    console.log(`  [③-appendonly-${name}] appendOnly=${v.appendOnly} oldItems=${o.length} newItems=${n.length} oldBytes=${ob} tailOnlyBytes≈${nb - ob} judgeMs=${ms.toFixed(3)}`);
    ok(v.appendOnly === true, `③ ${name} 追加增长 → 可证只追加`);
    ok(ms < 1, `③ ${name} 判定 <1ms（${ms.toFixed(3)}ms）`);
  }

  //    对照组：中段改写（真实改写形态：compaction/rewind 落盘）→ 必判否。
  const rewritten = [...newItems];
  rewritten[100] = { id: "e-large-0-REWRITTEN" };
  const tRewrite = performance.now();
  const rewriteVerdict = prefixAppendOnly(oldItems, rewritten);
  const rewriteMs = performance.now() - tRewrite;
  console.log(`  [③-rewrite-control] appendOnly=${rewriteVerdict.appendOnly} divergedAt=${rewriteVerdict.compared} judgeMs=${rewriteMs.toFixed(3)}`);
  ok(rewriteVerdict.appendOnly === false, "③ 中段改写 → 不可证只追加（对照组）");
  ok(rewriteVerdict.compared === 100, "③ 分歧位置=首个漂移 id 下标");

  //    比例口径说明：比例本身由聚合日志统计（append_only=true 行数 / 
  //    resident-stale 行数）；本测试钉单次判定的两形态正确性。
  console.log("  [③-ratio] append_only 比例=desktop.log 聚合行统计：grep 'session switch trace' | append_only=true 计数 / state=resident-stale 计数");

  console.log("MEASURED OUTPUT END");

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

main().catch((err) => {
  process.stdout.write(`FAIL: ${err}\n`);
  process.exit(1);
});
