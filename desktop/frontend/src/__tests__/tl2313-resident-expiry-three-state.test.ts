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

function ok(value: boolean, label: string) {
  eq(value, true, label);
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
  // 4 次 = 初始 + 试读（stale，证明拒绝）+ 正常页读（stale）+ 重试（stale）→ 退出。
  // 有界、可数、无循环——重试预算归调用方的 runBoundedAutoRetry。
  eq(backend.calls.length, 4, "状态③: bounded reads then report-exit — no busy loop");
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

// ── 状态②：同代且可证仅尾部追加 → 保留已验证稳定前缀，尾增量按身份去重 ──────
{
  // 驻留过期刷新：调用方指纹 9/d9，驻留页 7/d7，同 epoch=2，试读页带重叠锚 b
  // + 尾增量 c → 证明成立，一次轻读替代整页重取，前缀不重解析。
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [entry("b", 2), entry("c", 3)], totalTurns: 3, endTurn: 3, revision: 9, digest: "d9", nextCursor: "c2", hasOlder: true }),
    () => sliceOf({ entries: [entry("x", 0)], totalTurns: 3, endTurn: 0, revision: 9, digest: "d9", nextCursor: "", hasOlder: false }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const merged = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 9,
    expectedDigest: "d9",
  });
  eq(merged?.items.length, 3, "状态②: merged projection carries prefix + appended tail");
  const texts = (merged?.items ?? []).map((item) => (item.kind === "user" ? item.text : "")).join(",");
  eq(texts, "m-a,m-b,m-c", "状态②: order preserved, tail appended by entry identity");
  eq(store.stats().historyIncrementalMerges, 1, "状态②: incremental hit is counted");
  eq(store.stats().historyIncrementalFallbacks, 0, "状态②: hit does not count as a fallback");
  eq(backend.calls.length, 2, "状态②/读量对证: hit = initial + probe only, the full 60-turn page is never fetched");
  eq(backend.calls[1].turns, 2, "状态②/读量对证: probe reads the 2-turn tail window, not the caller's full budget");
  // 驻留窗口翻页态保留：loadOlder 仍从原驻留窗口底续页（不因尾并入而错位）。
  const older = await store.loadOlder(TAB, SESSION);
  eq(older?.kind, "prepend", "状态②: resident paging cursor survives the merge (loadOlder still prepends)");
}

// ── 状态②失效条件：前缀证明不足（零重叠锚）→ 弃试读、走正常页读取 ───────────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [entry("c", 3), entry("d", 4)], totalTurns: 4, endTurn: 4, revision: 9, digest: "d9" }),
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2), entry("c", 3), entry("d", 4)], totalTurns: 4, endTurn: 4, revision: 9, digest: "d9" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    turns: 60,
    preferResident: true,
    expectedRevision: 9,
    expectedDigest: "d9",
  });
  eq(result?.items.length, 4, "状态②: insufficient proof still lands the full page through the normal read");
  eq(store.stats().historyIncrementalMerges, 0, "状态②: no merge without an overlap anchor");
  eq(store.stats().historyIncrementalFallbacks, 1, "状态②: fallback is counted (省 0 的诚实口径)");
  eq(backend.calls.length, 3, "状态②: fallback = initial + probe + full read");
  eq(backend.calls[2].turns, 60, "状态②: the fallback read carries the caller's original budget");
}

// ── 状态②失效条件：身份未知（revision 不可知）→ 连试读都不花，直接正常页读取 ──
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1)], totalTurns: 1, revision: 0, revisionKnown: false, digest: "" }),
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, revision: 0, revisionKnown: false, digest: "" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 99,
    expectedDigest: "other",
  });
  eq(result?.items.length, 2, "状态②: unknown identity takes the normal page read");
  eq(backend.calls.length, 2, "状态②: no probe read is spent on an identity-less resident page");
  eq(store.stats().historyIncrementalMerges, 0, "状态②: unknown identity never merges");
}

// ── 状态②失效条件：旧记录被改（同 id 异内容=同路径换绑/跨页工具结果改内容伪装）─
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [entry("b", 2, "REWRITTEN"), entry("c", 3)], totalTurns: 3, endTurn: 3, revision: 9, digest: "d9" }),
    () => sliceOf({ entries: [entry("b", 2, "REWRITTEN"), entry("c", 3)], totalTurns: 3, endTurn: 3, revision: 9, digest: "d9" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 9,
    expectedDigest: "d9",
  });
  const texts = (result?.items ?? []).map((item) => (item.kind === "user" ? item.text : "")).join(",");
  eq(texts, "REWRITTEN,m-c", "状态②: a mutated resident record falls back to the authoritative page (no hybrid)");
  eq(store.stats().historyIncrementalMerges, 0, "状态②: byte-different overlap anchor refuses the merge");
}

// ── 状态③失效条件×读侧判据：等 revision 异 digest（相同大小替换伪装）─────────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [entry("b", 2), entry("c", 3)], totalTurns: 3, endTurn: 3, digest: "SAME-SIZE-OTHER-CONTENT" }),
    () => sliceOf({ entries: [entry("b", 2), entry("c", 3)], totalTurns: 3, endTurn: 3, digest: "SAME-SIZE-OTHER-CONTENT" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 7,
    expectedDigest: "SAME-SIZE-OTHER-CONTENT",
  });
  eq(store.stats().historyIncrementalMerges, 0, "状态③: same revision + different digest stays a rewrite — no merge");
  eq(store.stats().historyIncrementalFallbacks, 1, "状态③: same-size replacement falls back to the full read");
}

// ── 状态③失效条件：改写/压缩替换（epoch 前进）→ 禁止旧页当新页 ─────────────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [entry("k", 1)], totalTurns: 1, endTurn: 1, revision: 8, digest: "d8", epoch: 3 }),
    () => sliceOf({ entries: [entry("k", 1)], totalTurns: 1, endTurn: 1, revision: 8, digest: "d8", epoch: 3 }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 8,
    expectedDigest: "d8",
  });
  const texts = (result?.items ?? []).map((item) => (item.kind === "user" ? item.text : "")).join(",");
  eq(texts, "m-k", "状态③: a rewrite (epoch advanced) replaces the page — old prefix never carried over");
  eq(store.stats().historyIncrementalMerges, 0, "状态③: epoch advance refuses the incremental merge");
}

// ── 破坏即红·读一半重写：试读页被后端标 stale → 弃试读，重读发布改写后内容 ────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ stale: true, entries: [], revision: 8, epoch: 3, digest: "d8" }),
    () => sliceOf({ entries: [entry("k", 1)], totalTurns: 1, endTurn: 1, revision: 8, digest: "d8", epoch: 3 }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 8,
    expectedDigest: "d8",
  });
  const texts = (result?.items ?? []).map((item) => (item.kind === "user" ? item.text : "")).join(",");
  eq(texts, "m-k", "破坏即红: a stale probe is discarded; the post-rewrite page is what gets published");
  eq(store.stats().historyIncrementalMerges, 0, "破坏即红: a stale probe never merges");
}

// ── 破坏即红·主文件不变而 events 追加：同身份下尾部长出 → 新内容可见 ──────────
// 注意：身份完全一致时状态①的复用捷径先答（零读）；指纹前进才进证明路径。
// 本用例钉：指纹前进（外部写入推进 meta）+ 同 epoch → 试读把追加行并进来，
// 不丢新尾、不重排、不重复。
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [entry("b", 2), entry("c", 3), entry("d", 4)], totalTurns: 4, endTurn: 4, revision: 9, digest: "d9" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 9,
    expectedDigest: "d9",
  });
  const texts = (result?.items ?? []).map((item) => (item.kind === "user" ? item.text : "")).join(",");
  eq(texts, "m-a,m-b,m-c,m-d", "破坏即红: externally appended tail lands without losing the old prefix or duplicating rows");
  eq(new Set(result?.items.map((item) => item.id) ?? []).size, result?.items.length, "破坏即红: merged ids stay unique");
}

// ── 状态①失效条件：版本变化 → 复用捷径让位，读发生且新版本落地 ─────────────
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1)], totalTurns: 1, endTurn: 1 }),
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, revision: 8, digest: "d8" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 8,
    expectedDigest: "d8",
  });
  eq(result?.items.length, 2, "状态①/版本变化: mismatched fingerprint never serves the resident shortcut");
  ok(backend.calls.length >= 2, "状态①/版本变化: a backend read happened (复用被失效条件打断)");
}

// ── 状态①失效条件：同路径换绑（新世系同路径）→ 旧页不当新页，重读落新世系 ────
{
  // 新世系 rewrite epoch=0（entryId r 分量同源）+ 内容全异。试读页身份（epoch 0
  // 异 digest）被证明五判据拒绝 → 正常页读取 replaceRecords，旧世系内容清场。
  const rebound = (id: string, turn: number): HistoryEntry => ({
    entryId: `s2313:r0:m${turn}:o0`,
    turn,
    order: turn,
    message: { role: "user", content: `new-lineage-${id}` } as unknown as HistoryMessage,
    refs: [],
  });
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [rebound("k", 1)], totalTurns: 1, endTurn: 1, revision: 3, digest: "d-rebind", epoch: 0 }),
    () => sliceOf({ entries: [rebound("k", 1), rebound("j", 2)], totalTurns: 2, endTurn: 2, revision: 3, digest: "d-rebind", epoch: 0 }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const result = await store.loadLatest(TAB, SESSION, {
    preferResident: true,
    expectedRevision: 3,
    expectedDigest: "d-rebind",
  });
  const texts = (result?.items ?? []).map((item) => (item.kind === "user" ? item.text : "")).join(",");
  eq(texts, "new-lineage-k,new-lineage-j", "状态①/路径重绑: the rebound lineage replaces the page, old content gone");
  eq(store.stats().historyIncrementalMerges, 0, "状态①/路径重绑: cross-lineage never merges");
}

// ── 状态①失效条件：删除/读失败（slice.error）→ 明确抛错，驻留内容不被空页抹掉 ──
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
    () => sliceOf({ entries: [], error: "session file no longer exists" }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  const before = store.peek(TAB, SESSION)?.items.length ?? 0;
  let threw: unknown;
  try {
    await store.loadLatest(TAB, SESSION, {
      preferResident: true,
      expectedRevision: 99,
      expectedDigest: "other",
    });
  } catch (err) {
    threw = err;
  }
  ok(threw instanceof Error && /no longer exists/.test((threw as Error).message),
    "状态①/删除: an error slice throws (错误不吞成空历史——暂不可读≠历史为空)");
  eq(store.peek(TAB, SESSION)?.items.length ?? 0, before, "状态①/删除: resident content survives the failed read (保留草稿)");
}

// ── 展示侧变更口径钉：store 层的展示依赖=调用方指纹（expectedRevision/Digest）。
// 视图规则（fold/markdown 缓存）无读侧版本证据，按「现有接口给不出证明就不造新
// 机制」不新增视图版本索引；其失效由调用方指纹与 convertRecord 现算投影承载。 ──
{
  const backend = backendOf([
    () => sliceOf({ entries: [entry("a", 1), entry("b", 2)], totalTurns: 2, endTurn: 2, nextCursor: "c1", hasOlder: true }),
  ]);
  const store = new TranscriptStore(backend as unknown as TranscriptBackend);
  await store.loadLatest(TAB, SESSION);
  // 无指纹意见（expected* 缺省）→ 复用捷径生效；指纹一到即让位——展示侧变更
  // 走调用方指纹通道表达，store 不自造第二真相源。
  const reused = await store.loadLatest(TAB, SESSION, { preferResident: true });
  eq(reused?.items.length, 2, "展示侧口径: absent expectation still means no opinion (复用捷径按现契约生效)");
}

console.log(`\ntl2313 resident-expiry three-state: ${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
