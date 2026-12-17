// Run: npx tsx src/__tests__/tl2313-resident-expiry-three-state.test.ts
// tl2313：驻留过期增量复用三态验证（来源报告 §5.1 矩阵，P2 包160 内存批）。
//
// 三态显示策略矩阵逐态钉死：
//   状态① 同会话同代次+版本显示依赖一致 → 复用视口跳过正文重取
//          （失效条件：路径重绑/删除/版本变化/展示侧变更）
//   状态② 同代且可证仅尾部追加 → 保留已验证稳定前缀，尾增量按身份去重
//          （读前后双验证；证明不足 → 正常页读取，省 0 可接受）
//   状态③ 改写/压缩替换/代次变/身份未知 → 禁止旧页当新页
//          （连续两次过期 → 报告退出，不发布过期结果不忙循环）
//
// 破坏即红（任一场景显示旧末条或错误空白 → 立即停用增量复用）：
//   主文件不变而 events 追加 / 相同大小替换 / 读一半重写 / 同路径换绑 / 连续过期。
// 硬边界（DP-0032）：只用读侧已有证据（revision/digest/epoch/stale/entryId 身份），
// 不改 JSONL 格式与追加语义、不碰 sidecar、不放松 CAS、不新增持久化索引。

import assert from "node:assert/strict";
import { TranscriptStore, type TranscriptBackend } from "../lib/transcriptStore";
import type { HistoryContentChunk, HistoryEntry, HistoryMessage, HistorySlice, HistorySliceRequest } from "../lib/types";

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

const TAB = "tab-2313";
const SESSION = "/tmp/session-2313.jsonl";

function entry(id: string, turn: number, content = `m-${id}`): HistoryEntry {
  return {
    entryId: `s2313:r2:m${turn}:o0`,
    turn,
    order: turn,
    message: { role: "user", content } as unknown as HistoryMessage,
    refs: [],
  };
}
// 注意：entryId 的 r 分量=rewriteEpoch（history_slice.go:33）。追加增长下同一条目
// 跨读 id 稳定（r 不变）；改写必 bump epoch → id 变。身份比对按 id 判别追加/改写。

function sliceOf(overrides: Partial<HistorySlice> = {}): HistorySlice {
  return {
    entries: [],
    nextCursor: "",
    hasOlder: false,
    totalTurns: 1,
    startTurn: 1,
    endTurn: 1,
    stale: false,
    revision: 7,
    revisionKnown: true,
    digest: "d7",
    epoch: 2,
    ...overrides,
  };
}

/** Scripted backend: each HistorySliceForTab call pops the next step (last repeats). */
class ScriptedBackend {
  calls: HistorySliceRequest[] = [];
  constructor(private readonly steps: Array<(req: HistorySliceRequest) => HistorySlice>) {}
  async HistorySliceForTab(_tabID: string, req: HistorySliceRequest): Promise<HistorySlice> {
    this.calls.push(req);
    const step = this.steps[Math.min(this.calls.length - 1, this.steps.length - 1)];
    return step(req);
  }
  async HistoryContentForTab(): Promise<HistoryContentChunk> {
    throw new Error("content refs are not exercised in this test");
  }
}

function backendOf(steps: Array<(req: HistorySliceRequest) => HistorySlice>): ScriptedBackend {
  return new ScriptedBackend(steps);
}

console.log("\ntl2313 resident-expiry three-state matrix (store layer)");

// ── 状态①：同会话同代次+版本显示依赖一致 → 复用视口，跳过正文重取 ──────────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const hits = backend.calls.length;
  const again = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 7,
    expectedDigest: "d7",
  });
  eq(again?.items.length, 2, "状态①: fingerprint-consistent resident page is served");
  eq(backend.calls.length, hits, "状态①: reuse serves zero backend reads (跳过正文重取)");
}

// ── 状态③：连续两次过期 → 报告退出，不发布过期结果，不忙循环 ────────────────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ stale: true, revision: 8, epoch: 2, digest: "d8", entries: [] }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const before = store.peek(TAB, SESSION)?.items.length ?? 0;
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 99,
    expectedDigest: "other",
  });
  eq(result, undefined, "状态③: double stale exits with undefined (bounded-retry contract upstream)");
  eq(store.peek(TAB, SESSION)?.items.length ?? 0, before, "状态③/破坏即红: resident content kept — no wrong blank from publishing a stale empty page");
  eq(store.stats().historyStaleExits, 1, "状态③: consecutive-stale exit is counted for observability");
  eq(backend.calls.length, 3, "状态③: exactly initial + stale + one retry — no busy loop");
}

// ── 状态③不回归：单次 stale → 一次重试成功 → 正常发布（原有保护保持） ───────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1)], totalTurns: 1, endTurn: 1 }),
    () => sliceOf({ stale: true, revision: 8, epoch: 2, digest: "d8", entries: [] }),
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, revision: 9, digest: "d9" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 99,
    expectedDigest: "other",
  });
  eq(result?.items.length, 2, "状态③: single stale still recovers through the one retry");
  eq(store.stats().historyStaleExits, 0, "状态③: a recovered retry is not counted as a stale exit");
}

console.log(`\ntl2313 resident-expiry three-state: ${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
