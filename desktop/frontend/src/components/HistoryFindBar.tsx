import { useLayoutEffect, useRef, useState } from "react";
import { app } from "../lib/bridge";
import { type FoldSegmentRowLike, findFirstFoldSegmentRowHit } from "../lib/compactionFoldMap";
import { locateEarlier, mergeEarlierHits, sameHistory, scanEarlier, type EarlierPosition } from "../lib/earlierHistorySearch";
import { recordFrontendDiagnostic } from "../lib/frontendDiagnosticBridge";
import type { TranscriptFindHit } from "../lib/transcriptFind";
import type { TranscriptKernel } from "../lib/transcriptKernel";
import { getTranscriptStore } from "../lib/transcriptStore";
import { useTranscriptCommand } from "../lib/useTranscriptCommand";
import { TranscriptFindBar, type TranscriptFindBarProps } from "./TranscriptFindBar";

type Results = Pick<NonNullable<TranscriptFindBarProps["earlier"]>,
  "status" | "hits" | "locatingId" | "hitLimit" | "partialReason">;
const idle: Results = { status: "idle", hits: [] };
interface Props extends TranscriptFindBarProps {
  tabId?: string;
  path: string;
  enabled: boolean;
  surface: string;
  kernel: Pick<TranscriptKernel, "generation" | "interactionRevision">;
  requestOlder: (turn: number, trigger: "question-jump") => Promise<boolean>;
  blocks: readonly { key: string; rows: readonly FoldSegmentRowLike[] }[];
  localHits: TranscriptFindHit[];
  selectIndex: (index: number) => void;
  jump: (hit: TranscriptFindHit, current?: () => boolean) => boolean;
  jumpTurn: (turn: number) => boolean;
}

const paint = () => new Promise<void>(resolve => requestAnimationFrame(() => resolve()));

// Mounted only while Ctrl+F is open. Search owns snippets, never a second
// transcript. The normal transcript controller owns every actual prepend.
export default function HistoryFindBar({
  tabId = "", path, enabled, surface, kernel, requestOlder, blocks, localHits,
  selectIndex, jump, jumpTurn, ...bar
}: Props) {
  const [result, setResult] = useState<Results>(idle);
  const serial = useRef(0);
  const origin = useRef<EarlierPosition | undefined>(undefined);
  // tl2412: 续扫断点——达上限停扫时记录续扫游标，「继续搜完剩余」从这里接着扫。
  const resume = useRef<{ cursor: string } | null>(null);
  const query = bar.query.trim();
  useLayoutEffect(() => {
    setResult(idle);
    origin.current = undefined;
    resume.current = null;
    return () => { serial.current++; };
  }, [tabId, path, query, surface, kernel]);

  function cancel() {
    serial.current++;
    resume.current = null;
    setResult(idle);
  }

  const currentGuard = (id: number, source: EarlierPosition) => () =>
    id === serial.current && sameHistory(source, getTranscriptStore().earlierPosition(tabId, path));

  // 终态落盘守卫：cancelled/stale 状态或守卫已失效（会话已换）一律落 stale，
  // 迟到的 ready 不得写入旧视口（tl2314 原验收）。
  const applyOutcome = (outcome: import("../lib/earlierHistorySearch").EarlierScanOutcome, current: () => boolean) => {
    if (outcome.status === "cancelled" || outcome.status === "stale" || !current()) {
      setResult({ status: "stale", hits: [] });
      resume.current = null;
      return;
    }
    setResult({
      status: outcome.status, hits: outcome.hits,
      hitLimit: outcome.hitLimit, partialReason: outcome.partialReason,
    });
    resume.current = outcome.status === "partial" && outcome.hitLimit !== undefined && outcome.nextCursor
      ? { cursor: outcome.nextCursor } : null;
  };

  function start() {
    const id = ++serial.current;
    const source = getTranscriptStore().earlierPosition(tabId, path);
    origin.current = source;
    if (!source?.cursor) {
      setResult({ status: "stale", hits: [] });
      return;
    }
    const current = currentGuard(id, source);
    const started = performance.now();
    let first = true;
    setResult({ status: "searching", hits: [] });
    void scanEarlier(source.cursor, cursor => app.FindHistoryPageForTab(tabId, cursor, query), current, hits => {
      if (first) {
        first = false;
        recordFrontendDiagnostic("history", "history.find-first-snippet", { ms: Math.round(performance.now() - started) });
      }
      setResult({ status: "searching", hits });
    }).then(outcome => {
      if (serial.current !== id) return;
      applyOutcome(outcome, current);
    });
  }

  // tl2412 要点4：从上限停扫处的游标续扫，命中追加显示直至 ready；中途取消
  // 走 cancel（面板清空，按钮随之消失）。
  function continueSearch() {
    const from = resume.current;
    const source = origin.current;
    if (!from || !source) return;
    const id = ++serial.current;
    const current = currentGuard(id, source);
    setResult(prev => ({ status: "searching", hits: prev.hits }));
    void scanEarlier(from.cursor, cursor => app.FindHistoryPageForTab(tabId, cursor, query), current,
      incoming => setResult(prev => ({ status: "searching", hits: mergeEarlierHits(prev.hits, incoming) })),
    ).then(outcome => {
      if (serial.current !== id) return;
      if (outcome.status === "ready" || outcome.status === "partial") {
        const mergedHits = mergeEarlierHits(resultHits.current, outcome.hits);
        applyOutcome({ ...outcome, hits: mergedHits }, current);
      } else {
        applyOutcome(outcome, current);
      }
    });
  }
  // publish 回调与终态合并都拿不到彼此的累积值，用 ref 持有当前展示集。
  const resultHits = useRef<readonly import("../lib/earlierHistorySearch").EarlierHit[]>([]);
  resultHits.current = result.hits;

  const land = useTranscriptCommand((ids: string[], turn: number, current: () => boolean) => {
    const targets = new Set(ids);
    let fallback: TranscriptFindHit | undefined;
    for (const block of blocks) {
      for (const row of block.rows) {
        if (!row.key || !findFirstFoldSegmentRowHit([row], targets)) continue;
        const index = localHits.findIndex(hit => hit.blockKey === block.key && hit.rowKey === row.key);
        if (index >= 0) {
          selectIndex(index);
          return jump(localHits[index], current);
        }
        fallback ??= { blockKey: block.key, rowKey: row.key, occurrences: 1 };
      }
    }
    return fallback ? jump(fallback, current) : jumpTurn(turn);
  });

  function select(entryId: string) {
    const target = result.hits.find(hit => hit.entryId === entryId);
    const source = origin.current;
    if (!target || !source) return;
    const id = ++serial.current;
    const kept = result.hits;
    const { generation, interactionRevision } = kernel;
    const current = () => id === serial.current && generation === kernel.generation
      && interactionRevision === kernel.interactionRevision;
    const read = () => getTranscriptStore().earlierPosition(tabId, path, entryId);
    const started = performance.now();
    setResult({ status: "locating", locatingId: entryId, hits: [target] });
    void locateEarlier(target, source, read, () => requestOlder(target.turn, "question-jump"),
      current, paint, ids => land(ids, target.turn, () => current() && sameHistory(source, read()))).then(status => {
      if (id !== serial.current) return;
      recordFrontendDiagnostic("history", "history.find-locate", { status, ms: Math.round(performance.now() - started) });
      if (status === "located" || status === "cancelled") {
        setResult(idle);
      } else {
        // tl2314 返修：定位失败不再清空命中列表——保留列表让用户可直接换一个
        // 命中重试（此前失败连列表一起消失，加重「跳转不过去」的体感）。
        setResult({ status, hits: kept.length ? kept : [target] });
      }
    });
  }

  return <TranscriptFindBar {...bar}
    onPrev={() => { cancel(); bar.onPrev(); }}
    onNext={() => { cancel(); bar.onNext(); }}
    onClose={() => { cancel(); bar.onClose(); }}
    earlier={(enabled && tabId || result.status !== "idle") ? {
      ...result, onSearch: start, onCancel: cancel, onSelect: select,
      onContinue: resume.current ? continueSearch : undefined,
    } : undefined}
  />;
}
