// transcriptLineage is the read-side lineage/fingerprint layer of the
// transcript store (tl2313): slice identity compat, the 任务 523 append-only
// fingerprint tolerance, and the tl2313 "provably tail-append-only" proof that
// gates incremental reuse of a resident prefix. Pure functions over slice +
// record evidence only — no backend calls, no persistence (DP-0032).
import { asArray } from "./array";
import { recordBytes } from "./transcriptRecordBytes";
import type { HistoryEntry, HistorySlice } from "./types";

/**
 * tl2313 状态②「仅尾部追加」证明的尾窗试读预算：最后未闭合回合重取 + 1 个
 * 重叠锚回合。证明成立时这次轻读替代整页重取（读字节下降的对证口径）；证明
 * 不成立即弃用试读结果、走正常页读取（省 0 可接受）。turns 计可见用户回合，
 * 后端 normalize 只对 <=0 设默认下限，2 原样生效。
 */
export const TAIL_APPEND_PROBE_TURNS = 2;

export function sliceRevisionKnown(slice: Pick<HistorySlice, "revision" | "revisionKnown">): boolean {
  // Compatibility with the first HistorySlice contract: positive revisions
  // were already canonical, but revisionKnown was not exposed yet.
  return slice.revisionKnown ?? (slice.revision ?? 0) > 0;
}

/** Record order identity: (order, entryId) — the cut order the proof anchors on. */
export function compareRecords(a: Pick<{ order: number; entryId: string }, "order" | "entryId">, b: Pick<{ order: number; entryId: string }, "order" | "entryId">): number {
  if (a.order !== b.order) return a.order - b.order;
  return a.entryId < b.entryId ? -1 : a.entryId > b.entryId ? 1 : 0;
}

/** The lineage evidence a resident session carries (SessionTranscript structurally satisfies this). */
export interface LineageBearer {
  revision: number;
  revisionKnown: boolean;
  digest: string;
  epoch: number;
}

export function sameFingerprint(session: LineageBearer, slice: HistorySlice): boolean {
  // 任务 523: history is append-only at the tail. A same-epoch slice whose
  // ledger revision moved forward is tail growth over an unchanged prefix —
  // the backend already re-validated the cursor against it (v2 epoch check;
  // a rewrite bumps the epoch and comes back stale or reloaded) — so it
  // prepends instead of collapsing into a latest-page reload. That collapse
  // is what made every mid-turn "load earlier" request fail. Equal
  // revisions fall through to the strict check below, which still compares
  // the digest: same revision + different digest stays a rewrite.
  const sliceEpoch = slice.epoch ?? 0;
  if (session.epoch === sliceEpoch && (slice.revision ?? 0) > session.revision) return true;
  return session.revision === (slice.revision ?? 0) &&
    session.revisionKnown === sliceRevisionKnown(slice) &&
    session.digest === (slice.digest ?? "");
}

/** Per-record identity anchor used by the append-only proof. */
export interface AppendProofAnchor {
  turn: number;
  order: number;
  cutBytes: number;
}

/** Resident-base evidence for the proof (SessionTranscript structurally satisfies this). */
export interface AppendProofBase extends LineageBearer {
  records: AppendProofAnchor[];
  byId: Map<string, AppendProofAnchor>;
}

/**
 * tl2313 状态②「仅尾部追加」证明——增量复用的前提断言（读前后双验证的读后
 * 半；读前半=residentBase 的指纹与 cutBytes 身份锚）。全部成立才允许把试读
 * 页并入驻留前缀，任何一条不成立=证明不足→调用方走正常页读取（省 0 可接
 * 受）。只用读侧已有证据，单凭页变大/mtime 不算证明（DP-0032：不新增持久
 * 化索引，不放松既有身份校验）：
 *
 *  ① 试读页未标 stale（后端身份校验的显式否决）；
 *  ② 双侧身份已知——revision 不可知的会话给不出证明，走矩阵第三态；
 *  ③ rewrite epoch 相同：改写/压缩替换必 bump epoch（entryId 的 r 分量同源，
 *     同 epoch=无改写落盘；与 Go cursorMatchesPrefix 的 lineage 论证同源）；
 *  ④ ledger revision 单调不回退；等 revision 必等 digest（同 revision 异
 *     digest=改写，即「相同大小替换」类伪装的读侧判据）；
 *  ⑤ 重叠锚：试读页与驻留记录按 entryId 相交 ≥1，且相交条目 turn/order 一致、
 *     cutBytes 逐字节相等——同 id 异内容（同路径换绑/旧记录被改/跨页工具结果
 *     改内容）在这里现形；零重叠=前缀证明不足。
 */
export function tailAppendProven(base: AppendProofBase, slice: HistorySlice): boolean {
  if (!base || base.records.length === 0) return false;
  if (slice.stale) return false;
  if (!base.revisionKnown || !sliceRevisionKnown(slice)) return false;
  if ((slice.epoch ?? 0) !== base.epoch) return false;
  const sliceRevision = slice.revision ?? 0;
  if (sliceRevision < base.revision) return false;
  if (sliceRevision === base.revision && (slice.digest ?? "") !== base.digest) return false;
  const entries = asArray<HistoryEntry>(slice.entries);
  if (entries.length === 0) return false;
  let overlap = 0;
  for (const entry of entries) {
    const rec = base.byId.get(entry.entryId);
    if (!rec) continue;
    if (rec.turn !== entry.turn || rec.order !== entry.order) return false;
    if (rec.cutBytes !== recordBytes(entry.message)) return false;
    overlap += 1;
  }
  return overlap > 0;
}
