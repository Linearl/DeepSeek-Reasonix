import { useLayoutEffect, useRef, useState } from "react";
import { app } from "../lib/bridge";
import { type FoldSegmentRowLike, findFirstFoldSegmentRowHit } from "../lib/compactionFoldMap";
import { locateEarlier, sameHistory, scanEarlier, type EarlierPosition } from "../lib/earlierHistorySearch";
import { recordFrontendDiagnostic } from "../lib/frontendDiagnosticBridge";
import type { TranscriptFindHit } from "../lib/transcriptFind";
import type { TranscriptKernel } from "../lib/transcriptKernel";
import { getTranscriptStore } from "../lib/transcriptStore";
import { useTranscriptCommand } from "../lib/useTranscriptCommand";
import { TranscriptFindBar, type TranscriptFindBarProps } from "./TranscriptFindBar";

type Results = Pick<NonNullable<TranscriptFindBarProps["earlier"]>, "status" | "hits" | "locatingId">;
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
  const query = bar.query.trim();
  useLayoutEffect(() => {
    setResult(idle);
    origin.current = undefined;
    return () => { serial.current++; };
  }, [tabId, path, query, surface, kernel]);

  function cancel() {
    serial.current++;
    setResult(idle);
  }

  function start() {
    const id = ++serial.current;
    const source = getTranscriptStore().earlierPosition(tabId, path);
    origin.current = source;
    if (!source?.cursor) {
      setResult({ status: "stale", hits: [] });
      return;
    }
    const current = () => id === serial.current && sameHistory(source, getTranscriptStore().earlierPosition(tabId, path));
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
      if (outcome.status === "cancelled" || outcome.status === "stale" || !current()) {
        setResult({ status: "stale", hits: [] });
      } else {
        setResult({ status: outcome.status, hits: outcome.hits });
      }
    });
  }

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
      setResult(status === "located" || status === "cancelled" ? idle : { status, hits: [] });
    });
  }

  return <TranscriptFindBar {...bar}
    onPrev={() => { cancel(); bar.onPrev(); }}
    onNext={() => { cancel(); bar.onNext(); }}
    onClose={() => { cancel(); bar.onClose(); }}
    earlier={(enabled && tabId || result.status !== "idle") ? {
      ...result, onSearch: start, onCancel: cancel, onSelect: select,
    } : undefined}
  />;
}
