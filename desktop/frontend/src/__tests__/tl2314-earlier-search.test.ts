import assert from "node:assert/strict";
import { mergeEarlierHits, scanEarlier, locateEarlier, type EarlierPage, type EarlierPosition } from "../lib/earlierHistorySearch";
import { TranscriptStore } from "../lib/transcriptStore";

const hit = (turn: number) => ({ turn, entryId: "m" + turn, snippet: "same question" });
const page = (start: number, end: number, nextCursor = ""): EarlierPage => ({
  hits: Array.from({ length: end - start + 1 }, (_, i) => hit(start + i)),
  startTurn: start, endTurn: end, nextCursor, hasOlder: !!nextCursor, stale: false, partial: false,
});
let reads = 0;
const store = new TranscriptStore({
  async HistorySliceForTab(_, { cursor }) {
    reads++;
    const end = Number(cursor ?? "80") || 80;
    const start = end - 9;
    return { entries: page(start, end).hits.map(({ entryId, turn, snippet }) => ({
      entryId, order: turn, turn, refs: [], message: { role: "user" as const, content: snippet },
    })), nextCursor: start > 1 ? String(start - 1) : "", hasOlder: start > 1,
      totalTurns: 80, startTurn: start, endTurn: end, stale: false, revision: 1, revisionKnown: true, digest: "x" };
  },
  async HistoryContentForTab() { throw Error("no hydration during search"); },
});
const latest = await store.loadLatest("t", "/s");
assert.equal(latest?.items.length, 10);
const pos = (id?: string) => store.earlierPosition("t", "/s", id);
const initial = pos()!;
const scan = (fetch: (cursor: string) => Promise<EarlierPage>, valid = () => true) =>
  scanEarlier(initial.cursor, fetch, valid, () => {});
const found = await scan(async cursor => cursor === "70" ? page(11, 70, "10") : page(1, 11));
assert.equal(found.status, "ready");
assert.equal(found.hits.length, 70);
assert.equal(found.hits[0].turn, 70);
assert.equal(reads, 1, "search must not hydrate older pages");
assert.deepEqual(pos(), initial);
assert.equal((await scan(async () => page(1, 3, "70"))).status, "partial");
assert.equal((await scan(async () => ({ ...page(1, 0), partial: true }))).status, "partial");
assert.equal((await scan(async () => ({ ...page(1, 0), stale: true }))).status, "stale");
assert.equal((await scan(async () => { throw Error("offline"); })).status, "error");
assert.equal((await scan(async () => page(1, 620))).hits.length, 500);
let current = true;
assert.equal((await scan(async () => { current = false; return page(1, 10); }, () => current)).status, "cancelled");
let jumped = 0;
const locate = (check: () => EarlierPosition | undefined, older: () => Promise<boolean>, valid = () => true) =>
  locateEarlier(hit(2), initial, check, older, valid, async () => {}, ids => {
    assert.deepEqual(ids, ["he:m2"]); jumped++; return true;
  });
assert.equal(await locate(() => pos("m2"), async () => true), "stale", "non-advancing cursor");
assert.equal(await locate(() => ({ ...initial, identity: {} }), async () => true), "stale");
assert.equal(await locate(() => ({ ...initial, turn: 9 }), async () => true), "stale");
assert.equal(await locate(() => pos("m2"), async () => false), "error");
current = true;
assert.equal(await locate(() => pos("m2"), async () => {current = false; return true;}, () => current), "cancelled");
assert.equal(jumped, 0);
assert.equal(await locate(() => pos("m2"), async () => !!(await store.loadOlder("t", "/s"))), "located");
assert.equal(jumped, 1);
assert.equal(reads, 8);
assert.equal(pos()?.cursor, "");
assert.equal(await locate(() => pos("m2"), async () => {throw Error("already resident");}), "located");
assert.equal(jumped, 2);
// tl2412: partial 成因分报——达上限（hitLimit+续扫游标）与真截断（原因短语）。
{
  const capped = await scan(async () => ({ ...page(1, 620, "rest"), hasOlder: true }));
  assert.equal(capped.status, "partial");
  assert.equal(capped.hitLimit, 500, "cap-stop reports the hit limit");
  assert.equal(capped.nextCursor, "rest", "cap-stop reports the resume cursor");
  assert.equal(capped.partialReason, undefined, "cap-stop is not a truncation");
  const cursorLoop = await scan(async () => page(1, 3, "70"));
  assert.equal(cursorLoop.status, "partial");
  assert.equal(cursorLoop.partialReason, "cursor", "cursor anomaly reports its reason");
  assert.equal(cursorLoop.hitLimit, undefined, "cursor anomaly offers no cap resume");
  const pageTruncated = await scan(async () => ({ ...page(1, 0), partial: true }));
  assert.equal(pageTruncated.status, "partial");
  assert.equal(pageTruncated.partialReason, "page", "page truncation reports its reason");
  const merged = mergeEarlierHits(
    [{ entryId: "a", turn: 2, snippet: "x" }, { entryId: "b", turn: 1, snippet: "y" }],
    [{ entryId: "b", turn: 1, snippet: "y" }, { entryId: "c", turn: 0, snippet: "z" }],
  );
  assert.deepEqual(merged.map(hit => hit.entryId), ["a", "b", "c"], "merge appends unseen hits in order");
}
console.log("tl2314 search and navigation passed");
