// Run: NODE_OPTIONS=--expose-gc npx tsx src/__tests__/tl2312-store-reference-release.test.ts
//
// tl2312 面①（引用释放）+ 面③（切断推测全文）的破坏即红测试。
//
// 验收口径（tl2312 任务书）：
//   破坏即红①：记账释放而旧代对象仍被长期持有（WeakRef 引用链对证）→ 红。
//   破坏即红②（面③部分）：后台加载未展示全文 → 红。
//   25+ 标签反复切换，相同静置时间引用链可回收、驻留收敛。
//   Markdown 重解析不使同路径滚动变慢（超大条目不入缓存，不挤掉工作集）。
//
// WeakRef 对证要求 --expose-gc：缺 gc 直接失败（禁止静默跳过）。

import { TranscriptStore } from "../lib/transcriptStore";
import { TranscriptMarkdownCache, type ParsedMarkdownValue } from "../lib/transcriptMarkdownCache";
import type {
  HistoryContentChunk,
  HistoryContentRef,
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

async function settle(turns = 6): Promise<void> {
  for (let i = 0; i < turns; i += 1) await new Promise((resolve) => setTimeout(resolve, 0));
}

function requireGC(): void {
  ok(typeof (globalThis as { gc?: unknown }).gc === "function", "--expose-gc is available (WeakRef evidence requires it)");
}

// ── probe backend：每次请求现造消息对象（不在 backend 留强引用），
//    首条消息挂 WeakRef 作为旧代对象回收对证。─────────────────────────────

type ProbeTabSpec = { tabId: string; messages: number; refEntryIndex?: number; refFull?: string; probeIndex?: number };

class ProbeBackend {
  readonly sliceCalls: HistorySliceRequest[] = [];
  readonly contentCalls: Array<{ ref: HistoryContentRef; chunk: number }> = [];
  private readonly probes = new Map<string, WeakRef<HistoryMessage>[]>();
  private readonly entryIds = new Map<string, string[]>();
  private readonly specs: ProbeTabSpec[];
  contentGate: ReturnType<typeof deferred<HistoryContentChunk>> | undefined;

  constructor(specs: ProbeTabSpec[]) {
    this.specs = specs;
  }

  /** 返回弱引用表（测试结束时逐个 deref 对证）。 */
  probeRefs(): WeakRef<HistoryMessage>[] {
    return [...this.probes.values()].flat();
  }

  /** 指定 tab 的第 index 条消息的 entryId（水合请求用）。 */
  entryIdAt(tabId: string, index: number): string {
    return this.entryIds.get(tabId)?.[index] ?? "";
  }

  private build(tabId: string, lo: number, hi: number): HistoryEntry[] {
    const spec = this.specs.find((candidate) => candidate.tabId === tabId)!;
    const total = spec.messages;
    const ids: string[] = [];
    const entries: HistoryEntry[] = [];
    for (let i = lo; i < Math.min(hi, total); i += 1) {
      // 现造对象：store 持有的 message 与本 backend 无共享强引用。
      const message: HistoryMessage = { role: i % 2 === 0 ? "user" : "assistant", content: `tab=${tabId} msg=${i} ${"payload ".repeat(4)}` };
      let bucket = this.probes.get(tabId);
      if (!bucket) { bucket = []; this.probes.set(tabId, bucket); }
      if (!ids.includes(`p:${tabId}:m${i}`)) {
        ids.push(`p:${tabId}:m${i}`);
        // probeIndex 缺省 0；在途全文请求会经闭包直接持有其目标记录，
        // 对证探针必须放在「只经容器（records/索引）可达」的行上。
        if (i === (spec.probeIndex ?? 0)) bucket.push(new WeakRef(message));
      }
      const refs: HistoryContentRef[] = [];
      let msg = message;
      if (spec.refEntryIndex === i && spec.refFull) {
        msg = { ...message, content: spec.refFull.slice(0, 16) };
        refs.push({ entryId: `p:${tabId}:m${i}`, field: "content", size: spec.refFull.length, chunks: 2, revision: 1, digest: "d" });
      }
      entries.push({ entryId: `p:${tabId}:m${i}`, turn: Math.floor(i / 2) + 1, order: i, message: msg, refs });
    }
    this.entryIds.set(tabId, ids);
    return entries;
  }

  async HistorySliceForTab(tabID: string, req: HistorySliceRequest): Promise<HistorySlice> {
    this.sliceCalls.push(req);
    const spec = this.specs.find((candidate) => candidate.tabId === tabID);
    const total = spec?.messages ?? 0;
    let before = total;
    if (req.cursor) {
      const decoded = JSON.parse(Buffer.from(req.cursor, "base64").toString("utf8")) as { before?: number };
      before = Math.min(before, decoded.before ?? before);
    }
    const entries = this.build(tabID, Math.max(0, before - Math.max(1, req.turns || 12)), before);
    return {
      entries,
      nextCursor: before > 0 ? Buffer.from(JSON.stringify({ v: 1, before: Math.max(0, before - Math.max(1, req.turns || 12)) })).toString("base64") : "",
      hasOlder: before > Math.max(1, req.turns || 12),
      totalTurns: Math.ceil(total / 2),
      startTurn: 1,
      endTurn: Math.ceil(total / 2),
      stale: false,
      revision: 1,
      revisionKnown: true,
      digest: "digest-tl2312",
    };
  }

  async HistoryContentForTab(_tabID: string, ref: HistoryContentRef, chunkIndex: number): Promise<HistoryContentChunk> {
    this.contentCalls.push({ ref, chunk: chunkIndex });
    if (this.contentGate) {
      const gate = this.contentGate;
      this.contentGate = undefined;
      return gate.promise;
    }
    const spec = this.specs.find((candidate) => candidate.tabId === _tabID);
    const full = spec?.refFull ?? "";
    const half = Math.ceil(full.length / 2);
    const data = chunkIndex === 0 ? full.slice(0, half) : full.slice(half);
    return { entryId: ref.entryId, field: ref.field, chunk: chunkIndex, chunks: 2, data, done: chunkIndex >= 1, stale: false };
  }
}

// ── 破坏即红①：记账释放而旧代对象仍被长期持有 ─────────────────────────────
{
  requireGC();
  const backend = new ProbeBackend([
    { tabId: "tab-a", messages: 6, refEntryIndex: 0, refFull: "FULL-CONTENT-".repeat(10), probeIndex: 3 },
    { tabId: "tab-b", messages: 6, probeIndex: 3 },
  ]);
  const store = new TranscriptStore(backend, { maxResidentSessions: 1, evictCooldownMs: 0, recentActiveExemptMs: 0 });

  // 先挂 chunk 门再加载：全文请求（推测或挂载路径）保证在逐出时在途。
  const gate = deferred<HistoryContentChunk>();
  backend.contentGate = gate;
  await store.loadLatest("tab-a", "/s/a.jsonl", { turns: 12 });
  store.requestEntryFullContent("tab-a", backend.entryIdAt("tab-a", 0));
  eq(backend.contentCalls.length, 1, "full-content request is in flight across eviction");

  // 预算记账释放：tab-a 逐出（计数上限 1）。
  await store.loadLatest("tab-b", "/s/b.jsonl", { turns: 12 });
  eq(store.isResident("tab-a", "/s/a.jsonl"), false, "accounting released: tab-a evicted");
  eq(store.totalBodyBytes() > 0, true, "byte ledger keeps serving the surviving session");

  // 放行挂起请求并让其按代次守卫退出，再对证引用链。
  gate.resolve({ entryId: backend.entryIdAt("tab-a", 0), field: "content", chunk: 0, chunks: 2, data: "x", done: false, stale: false });
  await settle();
  (globalThis as { gc?: () => void }).gc?.();
  (globalThis as { gc?: () => void }).gc?.();
  const refs = backend.probeRefs();
  eq(refs.length, 2, "both tabs produced one probe each");
  eq(refs[0].deref() === undefined, true, "evicted tab-a records are collectable (no old-generation pin)");
  eq(refs[1].deref() !== undefined, true, "resident tab-b records stay alive");
}

// ── evictTab（prune/关闭路径）同一对证 ────────────────────────────────────
{
  requireGC();
  const backend = new ProbeBackend([
    { tabId: "tab-c", messages: 6, refEntryIndex: 0, refFull: "FULL-CONTENT-".repeat(10), probeIndex: 3 },
  ]);
  const store = new TranscriptStore(backend, { evictCooldownMs: 0, recentActiveExemptMs: 0 });
  const gateC = deferred<HistoryContentChunk>();
  backend.contentGate = gateC;
  await store.loadLatest("tab-c", "/s/c.jsonl", { turns: 12 });
  store.requestEntryFullContent("tab-c", backend.entryIdAt("tab-c", 0));
  eq(backend.contentCalls.length, 1, "tab-c full-content request in flight before evictTab");
  store.evictTab("tab-c");
  gateC.resolve({ entryId: backend.entryIdAt("tab-c", 0), field: "content", chunk: 0, chunks: 2, data: "x", done: false, stale: false });
  await settle();
  (globalThis as { gc?: () => void }).gc?.();
  (globalThis as { gc?: () => void }).gc?.();
  const refs = backend.probeRefs();
  eq(refs.length, 1, "tab-c produced one probe");
  eq(refs[0].deref() === undefined, true, "evictTab releases the old-generation records for collection");
  eq(store.isResident("tab-c", "/s/c.jsonl"), false, "evicted records never land");
}

// ── 验收3（单元面）：25+ 标签反复切换，驻留收敛且旧代可回收 ────────────────
{
  requireGC();
  const specs: ProbeTabSpec[] = [];
  for (let i = 0; i < 26; i += 1) specs.push({ tabId: `tab-${i}`, messages: 4 });
  const backend = new ProbeBackend(specs);
  const store = new TranscriptStore(backend, { maxResidentSessions: 3, evictCooldownMs: 0, recentActiveExemptMs: 0 });
  for (let i = 0; i < 26; i += 1) await store.loadLatest(`tab-${i}`, `/s/tab-${i}.jsonl`, { turns: 12 });
  await settle();
  (globalThis as { gc?: () => void }).gc?.();
  (globalThis as { gc?: () => void }).gc?.();
  eq(store.residentSessionCount() <= 3, true, "resident count converges to the ceiling");
  const dead = backend.probeRefs().filter((ref) => ref.deref() === undefined).length;
  ok(dead >= 23, `evicted old-generation records are collectable (dead=${dead}/26)`);
}

// ── 面①：单个超大解析结果当次展示不入缓存 ─────────────────────────────────
{
  const cache = new TranscriptMarkdownCache(8 << 20);
  const giant: ParsedMarkdownValue = { source: "giant", blocks: [], selectionText: "", selectionRevision: 0, bytes: 6 << 20 };
  cache.set("entry", 1, giant);
  eq(cache.size(), 0, "oversized parse result is not cached (display-only)");
  eq(cache.bytes, 0, "oversized entry adds no cache weight");
  const small: ParsedMarkdownValue = { source: "small", blocks: [], selectionText: "", selectionRevision: 0, bytes: 4096 };
  cache.set("entry", 2, small);
  eq(cache.size(), 1, "regular parse results still cache");
  eq(cache.get("entry", 2)?.source, "small", "regular entry reads back");
}
{
  // 病理对证（验收4：Markdown 重解析不使同路径滚动变慢）——先铺满工作集，
  // 再来一条超大解析：超大条目不得把工作集挤掉（否则每次滚动全量重解析）。
  const cache = new TranscriptMarkdownCache(8 << 20);
  const working: ParsedMarkdownValue = { source: "row", blocks: [], selectionText: "", selectionRevision: 0, bytes: 4096 };
  for (let revision = 1; revision <= 5; revision += 1) cache.set(`row-${revision}`, revision, working);
  eq(cache.size(), 5, "working set is resident before the oversized row");
  const giant: ParsedMarkdownValue = { source: "giant", blocks: [], selectionText: "", selectionRevision: 0, bytes: 10 << 20 };
  cache.set("giant-row", 99, giant);
  for (let revision = 1; revision <= 5; revision += 1) {
    eq(cache.get(`row-${revision}`, revision)?.source, "row", `working set row ${revision} survives the oversized row (no scroll re-parse storm)`);
  }
  eq(cache.get("giant-row", 99), undefined, "oversized row itself is not cached");
}

// ── 面③：后台/推测加载未展示全文；用户看见（挂载）才取 ────────────────────
{
  const backend = new ProbeBackend([
    { tabId: "tab-r", messages: 4, refEntryIndex: 1, refFull: "REAL-BODY-".repeat(8) },
  ]);
  const store = new TranscriptStore(backend, { evictCooldownMs: 0, recentActiveExemptMs: 0 });
  await store.loadLatest("tab-r", "/s/r.jsonl", { turns: 12 });
  await settle();
  eq(backend.contentCalls.length, 0, "speculative latest-page load fetches no full content");
  // 挂载驱动（用户看见）：按原契约取全文，旧代拒收契约不变。
  store.requestEntryFullContent("tab-r", backend.entryIdAt("tab-r", 1));
  await settle();
  ok(backend.contentCalls.length >= 1, "mount-driven entry still fetches on the original contract");
  const assistant = (store.peek("tab-r", "/s/r.jsonl")?.items ?? []).find((item) => item.kind === "assistant");
  eq(assistant?.kind === "assistant" && assistant.text, "REAL-BODY-".repeat(8), "resolved full content replaces the inline preview");
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
