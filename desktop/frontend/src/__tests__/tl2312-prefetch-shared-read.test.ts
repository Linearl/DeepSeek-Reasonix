// Run: npx tsx src/__tests__/tl2312-prefetch-shared-read.test.ts
//
// tl2312 面②（两套预取共用一次读取）前端面破坏即红：
//   - 同一身份同一页并发两次 loadLatest → 只发生一次底层读（红：旧世界两次读
//     且先发请求被自己的重入取代成 undefined）；
//   - 点击加入在途预取（指纹不同但形状相同）→ 仍一次底层读（红：旧世界双读）；
//   - 形状不同不合并，重入取代语义逐字节保留；
//   - 在途读完成后回归普通读（join 表清理）；
//   - MRU 预取每轮只留意图最强 1 候选（红：旧世界 2）。

import { TranscriptStore } from "../lib/transcriptStore";
import { prefetchMruTabs, resetPrefetchState } from "../lib/transcriptPrefetch";
import type {
  HistoryContentChunk,
  HistoryEntry,
  HistoryMessage,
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
    process.exitCode = 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${expected}, got ${actual}`}`);
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => { resolve = res; });
  return { promise, resolve };
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

class GatedBackend {
  sliceCalls: HistorySliceRequest[] = [];
  private gate: ReturnType<typeof deferred<void>> | undefined;

  constructor(private readonly messages: HistoryMessage[]) {}

  /** 挂起下一次 slice 读（模拟在途后端往返）。 */
  gateNextSlice(): ReturnType<typeof deferred<void>> {
    this.gate = deferred<void>();
    return this.gate;
  }

  private slice(req: HistorySliceRequest): HistorySlice {
    const total = this.messages.length;
    const limitTurns = Math.max(1, req.turns ?? 12);
    const keep = Math.min(total, limitTurns * 2);
    const entries: HistoryEntry[] = this.messages.slice(total - keep).map((message, offset) => {
      const index = total - keep + offset;
      return {
        entryId: `e${index}`,
        turn: Math.floor(index / 2) + 1,
        order: index,
        message,
        refs: [],
      };
    });
    return {
      entries,
      nextCursor: "",
      hasOlder: total > keep,
      totalTurns: Math.ceil(total / 2),
      startTurn: entries[0]?.turn ?? 0,
      endTurn: entries[entries.length - 1]?.turn ?? 0,
      stale: false,
      revision: 7,
      revisionKnown: true,
      digest: "digest-j",
    };
  }

  async HistorySliceForTab(_tabID: string, req: HistorySliceRequest): Promise<HistorySlice> {
    this.sliceCalls.push(req);
    const gate = this.gate;
    if (gate) {
      this.gate = undefined;
      await gate.promise;
    }
    return this.slice(req);
  }

  async HistoryContentForTab(): Promise<HistoryContentChunk> {
    return { data: "", done: true, stale: false } as HistoryContentChunk;
  }
}

function messages(turns: number): HistoryMessage[] {
  const out: HistoryMessage[] = [];
  for (let i = 0; i < turns; i += 1) {
    out.push({ role: "user", content: `p${i}` });
    out.push({ role: "assistant", content: `a${i}` });
  }
  return out;
}

// ── 破坏即红②：同一身份同一页并发两次请求 → 一次底层读 ────────────────────
{
  const backend = new GatedBackend(messages(20));
  const store = new TranscriptStore(backend, { evictCooldownMs: 0, recentActiveExemptMs: 0 });
  const gate = backend.gateNextSlice();
  const p1 = store.loadLatest("tab-j", "/s/j.jsonl", { turns: 12 });
  const p2 = store.loadLatest("tab-j", "/s/j.jsonl", { turns: 12 });
  gate.resolve();
  const [r1, r2] = await Promise.all([p1, p2]);
  eq(backend.sliceCalls.length, 1, "concurrent same-shape loads share one underlying read");
  ok(r1 !== undefined && r1 === r2, "both callers receive the same fresh projection");
  eq(store.isResident("tab-j", "/s/j.jsonl"), true, "the shared read lands in the store");
}

// ── 点击加入在途预取（指纹不同、形状相同）→ 仍一次底层读 ───────────────────
{
  const backend = new GatedBackend(messages(20));
  const store = new TranscriptStore(backend, { evictCooldownMs: 0, recentActiveExemptMs: 0 });
  const gate = backend.gateNextSlice();
  // 预取：形状 turns=60、无指纹。
  const prefetch = store.loadLatest("tab-k", "/s/k.jsonl", { turns: 60 });
  // 点击：形状 turns=60、带 meta 指纹（指纹只管 resident 快捷道，不影响抓取结果）。
  const click = store.loadLatest("tab-k", "/s/k.jsonl", { turns: 60, expectedRevision: 7, expectedDigest: "digest-j" });
  gate.resolve();
  const [rp, rc] = await Promise.all([prefetch, click]);
  eq(backend.sliceCalls.length, 1, "click joins the in-flight speculative read (no double read)");
  ok(rc !== undefined && rc === rp, "click consumes the shared fresh projection");
  eq(rc?.revision, 7, "shared projection carries the authoritative revision");
}

// ── 形状不同不合并：重入取代语义保留 ──────────────────────────────────────
{
  const backend = new GatedBackend(messages(40));
  const store = new TranscriptStore(backend, { evictCooldownMs: 0, recentActiveExemptMs: 0 });
  const p1 = store.loadLatest("tab-s", "/s/s.jsonl", { turns: 12 });
  const p2 = store.loadLatest("tab-s", "/s/s.jsonl", { turns: 60 });
  const [r1, r2] = await Promise.all([p1, p2]);
  eq(backend.sliceCalls.length, 2, "shape mismatch starts its own read (no join)");
  eq(r1, undefined, "the superseded first load still discards its late response");
  ok(r2 !== undefined && r2.items.length === 80, "the winning shape lands");
}

// ── 在途读完成后 join 表清理：再来一次是普通读 ────────────────────────────
{
  const backend = new GatedBackend(messages(20));
  const store = new TranscriptStore(backend, { evictCooldownMs: 0, recentActiveExemptMs: 0 });
  await store.loadLatest("tab-d", "/s/d.jsonl", { turns: 12 });
  eq(backend.sliceCalls.length, 1, "first load reads once");
  await store.loadLatest("tab-d", "/s/d.jsonl", { turns: 12 });
  eq(backend.sliceCalls.length, 2, "a settled join entry never serves a later load");
}

// ── MRU 预取：每轮只留意图最强 1 候选 ─────────────────────────────────────
{
  resetPrefetchState();
  const backend = new GatedBackend(messages(12));
  const store = new TranscriptStore(backend, { maxResidentSessions: 8, historyBodyBudgetBytes: 64 << 20, evictCooldownMs: 0, recentActiveExemptMs: 0 });
  prefetchMruTabs(
    [
      { tabId: "tab-m1", sessionPath: "C:/sessions/m1.jsonl" },
      { tabId: "tab-m2", sessionPath: "C:/sessions/m2.jsonl" },
      { tabId: "tab-m3", sessionPath: "C:/sessions/m3.jsonl" },
    ],
    undefined,
    { store, force: true },
  );
  await flush();
  eq(backend.sliceCalls.length, 1, "MRU warming keeps only the strongest-intent candidate");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
