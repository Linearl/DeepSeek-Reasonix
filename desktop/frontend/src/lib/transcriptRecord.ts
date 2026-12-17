// transcriptRecord is the record-cut/fold primitive layer of the transcript
// store: the record shape, how a wire HistoryEntry cuts into a record, and how
// a lazily fetched full-content value folds back into it. Pure functions and
// one shape — no backend calls, no state (tl2313 拆分随件：主 store 文件回
// repolint 行预算，原语在此独立成件）。
import { asArray } from "./array";
import { recordBytes } from "./transcriptRecordBytes";
import type { HistoryContentRef, HistoryEntry, HistoryMessage } from "./types";

export interface TranscriptRecord {
  entryId: string;
  turn: number;
  order: number;
  message: HistoryMessage;
  refs: HistoryContentRef[];
  /** field -> full content once fetched; also applied into message. */
  resolved?: Record<string, string>;
  /** field -> true when the backend reported the ref stale; preview is kept. */
  staleRefs?: Record<string, true>;
  bytes: number;
  /**
   * tl2313 状态②：本条目落页时刻的字节量（截断预览形态）。bytes 会随 ref 全文
   * 折入而变化（applyResolvedField 改写 message 后重算），不能作跨读身份比对；
   * cutBytes 冻结落页形态，供「仅尾部追加」证明的重叠锚逐字节核对。
   */
  cutBytes: number;
}

export function entryToRecord(entry: HistoryEntry): TranscriptRecord {
  const bytes = recordBytes(entry.message);
  return {
    entryId: entry.entryId,
    turn: entry.turn,
    order: entry.order,
    message: entry.message,
    refs: asArray<HistoryContentRef>(entry.refs),
    bytes,
    cutBytes: bytes,
  };
}

/** Fold one fetched full-content value back into the record. False = unknown field. */
export function applyResolvedField(rec: TranscriptRecord, ref: HistoryContentRef, data: string): boolean {
  const m = rec.message;
  switch (ref.field) {
    case "content": rec.message = { ...m, content: data }; return true;
    case "reasoning": rec.message = { ...m, reasoning: data }; return true;
    case "submitText": rec.message = { ...m, submitText: data }; return true;
    case "detail": rec.message = { ...m, detail: data }; return true;
    case "code": rec.message = { ...m, code: data }; return true;
    case "summary": rec.message = { ...m, summary: data }; return true;
    case "archive": rec.message = { ...m, archive: data }; return true;
    case "toolResultError": rec.message = { ...m, toolResultError: data }; return true;
    case "toolArguments":
    case "toolSubject":
    case "toolSummary":
    case "toolDiff": {
      const toolCalls = (m.toolCalls ?? []).map((tc) => {
        if (tc.id !== ref.toolCallId) return tc;
        if (ref.field === "toolArguments") return { ...tc, arguments: data };
        if (ref.field === "toolSubject") return { ...tc, subject: data };
        if (ref.field === "toolSummary") return { ...tc, summary: data };
        return { ...tc, diff: data };
      });
      rec.message = { ...m, toolCalls };
      return true;
    }
    default:
      return false;
  }
}
