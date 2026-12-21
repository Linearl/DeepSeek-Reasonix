// Task 399: transcript find bar — a single-row search strip pinned to the top
// center of the transcript shell (same anchor family as QuestionSearchPanel,
// above the right-edge jump bar). Owns only the query string; match indexing,
// highlighting and jumps live in Transcript so the bar stays testable alone.
//
// tl2412: 输入即搜保留，但全量匹配经 300ms 防抖兜底（大会话逐键全量扫描是
// 卡顿主因）；「搜索」按钮与 Enter 显式提交跳过防抖立即匹配——防抖+按钮双轨。

import { useEffect, useRef, useState, type ChangeEvent as ReactChangeEvent,
  type CompositionEvent as ReactCompositionEvent,
  type KeyboardEvent as ReactKeyboardEvent } from "react";
import { ChevronDown, ChevronUp, Search, X } from "lucide-react";

import { useT } from "../lib/i18n";

const COMMIT_DEBOUNCE_MS = 300;

export interface TranscriptFindBarProps {
  earlier?: {
    status: "idle" | "searching" | "ready" | "partial" | "error" | "locating" | "stale";
    hits: readonly import("../lib/earlierHistorySearch").EarlierHit[];
    onSearch: () => void;
    onCancel: () => void;
    onSelect: (entryId: string) => void;
    locatingId?: string;
    /** Set on cap-stop partial (显示「已达上限」文案 + 继续搜完按钮). */
    hitLimit?: number;
    /** Set on true truncation (保留「查找不完整」+ 原因短语). */
    partialReason?: "cursor" | "page";
    /** Present only when a resume cursor exists (cap-stop). */
    onContinue?: () => void;
  };
  open: boolean;
  query: string;
  onQueryChange: (query: string) => void;
  /** 1-based index of the active hit, 0 when there is none. */
  activeIndex: number;
  /** Row-level match count (already capped by the searcher). */
  matchCount: number;
  /** True when more rows matched than `matchCount` (show "N+"). */
  capped: boolean;
  /** Query trimmed non-empty but zero matches — the explicit empty state. */
  noMatches: boolean;
  onPrev: () => void;
  onNext: () => void;
  onClose: () => void;
  /** Bumped by every Ctrl+F while open: re-focus + select the query text
   *  (browser-find behavior on a repeated chord). */
  focusSignal?: number;
}

export function TranscriptFindBar({
  open,
  query,
  onQueryChange,
  activeIndex,
  matchCount,
  capped,
  noMatches,
  onPrev,
  onNext,
  onClose,
  focusSignal = 0,
  earlier,
}: TranscriptFindBarProps) {
  const t = useT();
  const inputRef = useRef<HTMLInputElement>(null);
  const barRef = useRef<HTMLDivElement>(null);
  // tl2412 要点1：输入框即时回显（draft），全量匹配值（query）防抖提交。
  const [draft, setDraft] = useState(query);
  const commitTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const composingRef = useRef(false);
  const clearCommitTimer = () => {
    if (commitTimer.current !== undefined) {
      clearTimeout(commitTimer.current);
      commitTimer.current = undefined;
    }
  };
  // 外部落 query（重开、父层重置）时同步回显值。
  useEffect(() => { setDraft(query); }, [query]);
  useEffect(() => clearCommitTimer, []);

  const scheduleCommit = (value: string) => {
    clearCommitTimer();
    commitTimer.current = setTimeout(() => {
      commitTimer.current = undefined;
      onQueryChange(value);
    }, COMMIT_DEBOUNCE_MS);
  };
  // tl2412 要点2：显式提交——清掉防抖等待立即触发全量匹配。
  const flushCommit = () => {
    clearCommitTimer();
    if (draft !== query) onQueryChange(draft);
  };

  // Focus the input when the bar opens so Ctrl+F → type works with no extra
  // click. One frame of delay lets the panel lay out first. Repeated Ctrl+F
  // while open (focusSignal bump) re-selects the query, like browser find.
  useEffect(() => {
    if (!open) return;
    const frame = requestAnimationFrame(() => {
      inputRef.current?.focus();
      inputRef.current?.select();
    });
    return () => cancelAnimationFrame(frame);
  }, [open, focusSignal]);

  // Escape closes — bubble-phase document listener, the same shape
  // QuestionSearchPanel uses, so a code block's Escape (capture-phase
  // stopPropagation inside .code-block__wrap) still wins when it is the one
  // handling the key.
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  const handleInputKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter") {
      event.preventDefault();
      if (draft !== query) {
        // 显式提交优先：第一次 Enter=立即搜索，提交后再按才是步进。
        flushCommit();
        return;
      }
      if (event.shiftKey) onPrev();
      else onNext();
    } else if (event.key === "ArrowDown" && !event.altKey) {
      event.preventDefault();
      onNext();
    } else if (event.key === "ArrowUp" && !event.altKey) {
      event.preventDefault();
      onPrev();
    }
  };

  const onInputChange = (event: ReactChangeEvent<HTMLInputElement>) => {
    const value = event.target.value;
    setDraft(value);
    // IME 组合期间不提交（避免打断中文输入），组合结束再进入防抖。
    if (!composingRef.current) scheduleCommit(value);
  };
  const onCompositionStart = () => { composingRef.current = true; };
  const onCompositionEnd = (event: ReactCompositionEvent<HTMLInputElement>) => {
    composingRef.current = false;
    scheduleCommit(event.currentTarget.value);
  };

  const counter = noMatches
    ? earlier ? "0" : t("transcriptFind.noMatches")
    : matchCount > 0
      ? `${activeIndex}/${matchCount}${capped ? "+" : ""}`
      : "";

  const showEarlier = Boolean(earlier && query.trim());
  const earlierMessage = earlier && ({
    partial: earlier.hitLimit !== undefined
      ? t("transcriptFind.earlierHitLimit", { limit: earlier.hitLimit })
      : t(earlier.partialReason === "cursor" ? "transcriptFind.earlierPartialCursor" : "transcriptFind.earlierPartialPage"),
    error: t("transcriptFind.earlierError"), stale: t("transcriptFind.earlierStale"),
    ready: earlier.hits.length ? "" : t("transcriptFind.earlierNoMatches"),
  } as Record<string, string>)[earlier.status];
  const showContinue = earlier?.status === "partial" && earlier.hitLimit !== undefined && Boolean(earlier.onContinue);
  return (
    <>
    <div className="transcript-find" ref={barRef} role="search" aria-label={t("transcriptFind.label")}>
      <Search size={14} className="transcript-find__icon" aria-hidden="true" />
      <input
        ref={inputRef}
        type="text"
        className="transcript-find__input"
        value={draft}
        placeholder={t("transcriptFind.placeholder")}
        aria-label={t("transcriptFind.placeholder")}
        onChange={onInputChange}
        onCompositionStart={onCompositionStart}
        onCompositionEnd={onCompositionEnd}
        onKeyDown={handleInputKeyDown}
      />
      <span className="transcript-find__count" aria-live="polite">{counter}</span>
      {/* tl2412 要点2：显式「搜索」按钮——有待提交差异时可用，跳过防抖立即匹配。 */}
      <button type="button" className="transcript-find__btn transcript-find__search-now"
        disabled={draft === query}
        aria-label={t("transcriptFind.searchNow")}
        title={t("transcriptFind.searchNow")}
        onClick={flushCommit}>
        {t("transcriptFind.searchNow")}
      </button>
      {showEarlier && earlier && earlier.status !== "locating" && (
        <button type="button" className="transcript-find__btn transcript-find__search-older"
          onClick={earlier.status === "searching" ? earlier.onCancel : earlier.onSearch}>
          {earlier.status === "searching" ? t("transcriptFind.earlierCancel") : t("transcriptFind.earlierSearch")}
        </button>
      )}
      <button
        type="button"
        className="transcript-find__btn"
        aria-label={t("transcriptFind.prev")}
        title={t("transcriptFind.prev")}
        disabled={matchCount === 0}
        onClick={onPrev}
      >
        <ChevronUp size={14} aria-hidden="true" />
      </button>
      <button
        type="button"
        className="transcript-find__btn"
        aria-label={t("transcriptFind.next")}
        title={t("transcriptFind.next")}
        disabled={matchCount === 0}
        onClick={onNext}
      >
        <ChevronDown size={14} aria-hidden="true" />
      </button>
      <button
        type="button"
        className="transcript-find__btn"
        aria-label={t("common.close")}
        title={t("common.close")}
        onClick={onClose}
      >
        <X size={14} aria-hidden="true" />
      </button>
    </div>
    {showEarlier && earlier && earlier.status !== "idle" && <section className="transcript-find__earlier" aria-live="polite">
      {earlier.status === "searching" && <span>{t("transcriptFind.earlierSearching")}</span>}
      {earlier.status === "locating" && <button type="button" onClick={earlier.onCancel}>{t("transcriptFind.earlierCancelLocate")}</button>}
      {earlierMessage && <span>{earlierMessage}</span>}
      {showContinue && <button type="button" onClick={earlier.onContinue}>{t("transcriptFind.earlierContinue")}</button>}
      {earlier.hits.map(hit => (
        <button type="button" key={hit.entryId} disabled={hit.entryId === earlier.locatingId}
          onClick={() => earlier.onSelect(hit.entryId)}>
          <span>{t("transcriptFind.earlierTurn", { turn: hit.turn })}</span> {hit.snippet}
        </button>
      ))}
    </section>}
    </>
  );
}

export default TranscriptFindBar;
