// QuestionJumpBar: the question navigator rail along the transcript edge.
//
// tl2657: the rail moved to the transcript's LEFT edge and became an
// independently scrolling catalog of every question in the session (no more
// 60-marker sampling): each question is a fixed-height row inside a virtual
// window, so a 10,000-question session browses to its first question without
// rendering (or loading) the rest. Wheel scrolling stops at the catalog's
// edges (overscroll-behavior: contain) and never moves the transcript; the
// transcript keeps its own scrollbar on the right.

import { useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent as ReactMouseEvent } from "react";
import { useT } from "../lib/i18n";
import type { QuestionAnchor } from "../lib/transcriptGrouping";
import { buildJumpPreviewContent, jumpPreviewPlacement, JUMP_PREVIEW_ESTIMATED_HEIGHT } from "../lib/jumpPreview";
import type { QuestionTurnPreview } from "../lib/transcriptStore";

// tl2657 旧抽样模型保留为纯函数导出（tl1698 回归钉在用）；组件渲染与命中
// 已切换为逐问行模型。
export const QUESTION_JUMP_MAX_MARKERS = 60;

/** tl2657: catalog row height (px) — the virtualization unit. */
export const QUESTION_JUMP_ROW_PX = 12;
/** tl2657: rows rendered beyond the visible window on either side. */
export const QUESTION_JUMP_OVERSCAN_ROWS = 12;

export function sampledQuestionTurns(totalQuestions: number, activeTurn: number | null, limit = QUESTION_JUMP_MAX_MARKERS): number[] {
  const total = Math.max(0, Math.floor(totalQuestions));
  const maxMarkers = Math.max(2, Math.floor(limit));
  if (total <= maxMarkers) return Array.from({ length: total }, (_, turn) => turn);

  const turns = Array.from({ length: maxMarkers }, (_, index) => (
    Math.round(index * (total - 1) / (maxMarkers - 1))
  ));
  if (maxMarkers <= 2 || activeTurn == null || activeTurn <= 0 || activeTurn >= total - 1 || turns.includes(activeTurn)) return turns;

  let replaceIndex = 1;
  let closestDistance = Number.POSITIVE_INFINITY;
  for (let index = 1; index < turns.length - 1; index += 1) {
    const distance = Math.abs(turns[index] - activeTurn);
    if (distance < closestDistance) {
      closestDistance = distance;
      replaceIndex = index;
    }
  }
  turns[replaceIndex] = activeTurn;
  turns.sort((left, right) => left - right);
  return turns;
}

/**
 * tl1698：rail 末段（最后提问刻度之下）= 转录底部锚。
 *
 * 旧行为：rail 的 Y→提问映射按 ratio×totalQuestions 铺满整条轨道，末刻度
 * 落在**最后一条用户提问**，而转录底部是提问之后的回复/工具流——结构上够不到
 * 底部（用户 20261118 20:05 实测）。现在把「最后提问刻度之下」这段显式划给
 * 底部锚：点到即落转录末行；中间刻度仍按提问跳。
 */
export function isBottomRailBand(clientY: number, top: number, height: number, totalQuestions: number, lastMarkerTurn: number): boolean {
  if (!Number.isFinite(height) || height <= 0) return false;
  const ratio = (clientY - top) / height;
  if (!Number.isFinite(ratio)) return false;
  const total = Math.max(0, Math.floor(totalQuestions));
  if (total === 0) return true;
  const lastRatio = (Math.max(0, lastMarkerTurn) + 0.5) / total;
  return ratio > lastRatio;
}

export function questionTurnFromRailY(clientY: number, top: number, height: number, totalQuestions: number): number | null {
  const total = Math.max(0, Math.floor(totalQuestions));
  if (total === 0 || !Number.isFinite(height) || height <= 0) return null;
  const ratio = Math.max(0, Math.min(1, (clientY - top) / height));
  return Math.min(total - 1, Math.floor(ratio * total));
}

/** tl2657: row-model hit test — catalog offset (clientY relative to the
 *  catalog top, plus scrollTop) to the question turn it points at. */
export function questionTurnFromRailOffset(offsetY: number, totalQuestions: number, rowPx = QUESTION_JUMP_ROW_PX): number | null {
  const total = Math.max(0, Math.floor(totalQuestions));
  if (total === 0 || !Number.isFinite(offsetY) || rowPx <= 0) return null;
  return Math.max(0, Math.min(total - 1, Math.floor(offsetY / rowPx)));
}

/** tl2657: the virtual row window for the current catalog scroll position.
 *  A non-positive viewport renders everything (jsdom harnesses with no real
 *  layout keep full-render semantics). */
export function virtualQuestionRows(totalQuestions: number, scrollTop: number, viewportPx: number, rowPx = QUESTION_JUMP_ROW_PX, overscan = QUESTION_JUMP_OVERSCAN_ROWS): { first: number; lastExclusive: number } {
  const total = Math.max(0, Math.floor(totalQuestions));
  const top = Number.isFinite(scrollTop) && scrollTop > 0 ? Math.floor(scrollTop) : 0;
  if (total === 0 || !Number.isFinite(viewportPx) || viewportPx <= 0 || rowPx <= 0) return { first: 0, lastExclusive: total };
  const first = Math.max(0, Math.min(total - 1, Math.floor(top / rowPx) - Math.max(0, Math.floor(overscan))));
  const lastExclusive = Math.min(total, Math.ceil((top + viewportPx) / rowPx) + Math.max(0, Math.floor(overscan)));
  return { first, lastExclusive: Math.max(first, Math.min(total, lastExclusive)) };
}

export function QuestionJumpBar({
  loadedQuestions,
  totalQuestions,
  activeTurn,
  onJump,
  onJumpBottom,
  // tl2657: scope of the catalog vs. the resident window + on-demand excerpts.
  hasOlderHistory = false,
  remotePreviews,
  onPreviewTurn,
}: {
  loadedQuestions: QuestionAnchor[];
  totalQuestions: number;
  activeTurn: number | null;
  onJump: (question: QuestionAnchor) => void;
  /** tl1698：跳到转录底部（末刻度）。窗口停在中段页时由 Transcript 包装成
   *  「载入末页 + 回底」（question-jump-latest），否则是内核 scrollToBottom。 */
  onJumpBottom?: () => void;
  /** tl2657: 会话仍有未载入的更近内容（目录范围标签用）。 */
  hasOlderHistory?: boolean;
  /** tl2657: 按需拉到的窗口外问摘录（提问+回复），键为 turn。 */
  remotePreviews?: ReadonlyMap<number, QuestionTurnPreview>;
  /** tl2657: hover 未加载行时按需读一小段摘录（有界缓存+单飞由调用方管）。 */
  onPreviewTurn?: (turn: number) => void;
}) {
  const t = useT();
  const total = Math.max(0, Math.floor(totalQuestions));
  const [hovered, setHovered] = useState<number | null>(null);
  const barRef = useRef<HTMLElement>(null);
  const railRef = useRef<HTMLDivElement>(null);
  const previewTop = useRef(0);
  const previewRef = useRef<HTMLDivElement>(null);
  const [showPreview, setShowPreview] = useState(false);
  // The card is measured after paint-free layout so the edge-flip placement
  // works with the real card height, not a guess. The estimate only covers the
  // very first frame; useLayoutEffect corrects it before the browser paints.
  const [cardHeight, setCardHeight] = useState(JUMP_PREVIEW_ESTIMATED_HEIGHT);
  // tl2657: virtual window state — scroll position and measured viewport.
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportPx, setViewportPx] = useState(0);

  useLayoutEffect(() => {
    if (!showPreview) return;
    const element = previewRef.current;
    if (!element) return;
    const measured = Math.round(element.getBoundingClientRect().height);
    if (measured > 0 && measured !== cardHeight) setCardHeight(measured);
  }, [showPreview, hovered, cardHeight]);

  // Measure the catalog viewport after layout so the virtual window covers the
  // visible rows plus overscan (a 0 viewport — jsdom with no layout — keeps
  // the full-render fallback via virtualQuestionRows).
  useLayoutEffect(() => {
    const rail = railRef.current;
    if (!rail) return;
    const measure = () => {
      setViewportPx(rail.getBoundingClientRect().height);
      setScrollTop(rail.scrollTop);
    };
    measure();
    return () => { /* noop: listeners attach via onScroll */ };
  }, []);

  const loadedByTurn = useMemo(() => {
    const loaded = new Map<number, QuestionAnchor>();
    for (const question of loadedQuestions) loaded.set(question.turn, question);
    return loaded;
  }, [loadedQuestions]);
  const active = activeTurn != null && activeTurn >= 0 && activeTurn < total
    ? activeTurn
    : total > 0 ? total - 1 : null;

  // tl2657: the catalog lists EVERY question of the session; the virtual
  // window bounds what gets rendered per frame.
  const rows = useMemo(
    () => virtualQuestionRows(total, scrollTop, viewportPx),
    [scrollTop, total, viewportPx],
  );
  const markerTurns = useMemo(() => {
    const turns: number[] = [];
    for (let turn = rows.first; turn < rows.lastExclusive; turn += 1) turns.push(turn);
    return turns;
  }, [rows]);

  const hoverIdx = hovered === null
    ? -1
    : markerTurns.reduce((closest, turn, index) => (
        closest < 0 || Math.abs(turn - hovered) < Math.abs(markerTurns[closest] - hovered) ? index : closest
      ), -1);

  const questionAt = (turn: number): QuestionAnchor => {
    const remote = remotePreviews?.get(turn);
    const loadedAnchor = loadedByTurn.get(turn);
    if (loadedAnchor) return loadedAnchor;
    if (remote) {
      // On-demand excerpt fetched for a question outside the resident window:
      // the preview shows real content without changing the reading position.
      return {
        id: `history-question-${turn + 1}`,
        text: remote.text,
        turn,
        response: remote.response || undefined,
        loaded: true,
        status: remote.response ? "answered" : "unanswered",
      };
    }
    return {
      id: `history-question-${turn + 1}`,
      text: t("questionNav.notLoaded", { n: turn + 1 }),
      turn,
      loaded: false,
      status: "index-pending",
    };
  };
  const hoveredQuestion = hovered === null ? undefined : questionAt(hovered);

  const questionFromY = (clientY: number): { question: QuestionAnchor; previewY: number } | { bottom: true } | null => {
    const rail = railRef.current;
    const bar = barRef.current;
    if (!rail || !bar) return null;
    const railRect = rail.getBoundingClientRect();
    // 目录内偏移（含滚动）：命中映射按行模型逐问对齐。
    const offsetY = clientY - railRect.top + rail.scrollTop;
    // tl1698 语义在行模型下由显式底部锚行承担：内容末端的锚行落在
    // offsetY >= total*ROW_PX 的带内，点它落转录末行。
    if (onJumpBottom && total > 0 && offsetY >= total * QUESTION_JUMP_ROW_PX) return { bottom: true };
    const turn = questionTurnFromRailOffset(offsetY, total);
    if (turn === null) return null;
    const barRect = bar.getBoundingClientRect();
    return {
      question: questionAt(turn),
      previewY: Math.max(0, Math.min(barRect.height, clientY - barRect.top)),
    };
  };

  const scrollTo = (question: QuestionAnchor) => {
    onJump(question);
  };

  // tl2657: keep the keyboard-targeted row inside the catalog viewport
  // without scrolling the transcript (the catalog scrolls, nothing else).
  const revealRow = (turn: number) => {
    const rail = railRef.current;
    if (!rail) return;
    const rowTop = turn * QUESTION_JUMP_ROW_PX;
    const rowBottom = rowTop + QUESTION_JUMP_ROW_PX;
    if (rowTop < rail.scrollTop) rail.scrollTop = rowTop;
    else if (rowBottom > rail.scrollTop + rail.clientHeight) rail.scrollTop = rowBottom - rail.clientHeight;
  };

  const onMove = (event: ReactMouseEvent<HTMLDivElement>) => {
    const target = questionFromY(event.clientY);
    if (!target) return;
    if ("bottom" in target) {
      // 底部锚没有提问可预览——清掉 hover，避免沿用上一个提问的预览卡。
      setHovered(null);
      setShowPreview(false);
      return;
    }
    previewTop.current = target.previewY;
    setHovered(target.question.turn);
    setShowPreview(true);
    // tl2657: a question outside the resident window reads a small excerpt on
    // demand (bounded cache + single flight live in the caller).
    if (target.question.loaded === false) onPreviewTurn?.(target.question.turn);
  };

  const onRailMouseDown = (event: ReactMouseEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    const target = questionFromY(event.clientY);
    if (!target) return;
    event.preventDefault();
    if ("bottom" in target) {
      // tl1698：末刻度 → 转录底部（窗口不在末页时由 Transcript 包装为载入末
      // 页 + 回底；用户主动移动，结束手势是对的）。
      onJumpBottom?.();
      setHovered(null);
      setShowPreview(false);
      return;
    }
    previewTop.current = target.previewY;
    setHovered(target.question.turn);
    setShowPreview(true);
    scrollTo(target.question);
  };

  const onRailKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (total === 0) return;
    const current = active ?? Math.max(0, total - 1);
    const page = Math.max(1, Math.round(total / 10));
    let next: number | null = null;
    switch (event.key) {
      case "ArrowUp":
      case "ArrowLeft": next = current - 1; break;
      case "ArrowDown":
      case "ArrowRight": next = current + 1; break;
      case "PageUp": next = current - page; break;
      case "PageDown": next = current + page; break;
      case "Home": next = 0; break;
      case "End":
        // tl1698：End 与底部锚同义 = 转录底部（不再停在最后一条提问）。
        if (onJumpBottom) {
          event.preventDefault();
          onJumpBottom();
          return;
        }
        next = total - 1;
        break;
      case "Enter":
      case " ": next = current; break;
      default: return;
    }
    event.preventDefault();
    const clamped = Math.max(0, Math.min(total - 1, next));
    revealRow(clamped);
    scrollTo(questionAt(clamped));
  };

  const dotProps = (idx: number, turn: number): { style: CSSProperties; "data-d"?: string } => {
    const isActive = active === turn;
    if (hoverIdx < 0) {
      return { style: { width: isActive ? 18 : 12, background: isActive ? "var(--accent)" : undefined } };
    }
    const d = Math.abs(idx - hoverIdx);
    const width = d === 0 ? 32 : d === 1 ? 20 : d === 2 ? 14 : isActive ? 18 : 12;
    const background = d <= 2 ? undefined : isActive ? "var(--accent)" : undefined;
    return {
      style: { width, transitionDelay: `${Math.min(d, 3) * 20}ms`, background },
      "data-d": d <= 2 ? String(d) : undefined,
    };
  };

  const density = markerTurns.length > 40 ? "packed" : markerTurns.length > 20 ? "compact" : "normal";
  const activeValue = active ?? Math.max(0, total - 1);

  // tl2657: scope label — the catalog always knows which slice of the session
  // it can browse (index pending while the backend display index is missing).
  const firstLoaded = loadedQuestions.length > 0 ? loadedQuestions[0].turn + 1 : 0;
  const lastLoaded = loadedQuestions.length > 0 ? loadedQuestions[loadedQuestions.length - 1].turn + 1 : 0;
  const scopeLabel = total === 0
    ? (hasOlderHistory ? t("questionNav.indexPending") : "")
    : hasOlderHistory && (firstLoaded > 1 || lastLoaded < total)
      ? t("questionNav.scopePartial", { from: firstLoaded, to: lastLoaded, total })
      : t("questionNav.scopeAll", { total });

  // Rich hover card content (task 149 + tl2251): bold lead + body lines +
  // response segment + tool tags + tl2657 state badge. The anchor is forwarded
  // as-is — the pure builder reads `text`/`loaded`/`status` and picks up the
  // anchor's optional fields automatically.
  const preview = hoveredQuestion ? buildJumpPreviewContent(hoveredQuestion) : null;
  const placement = preview
    ? jumpPreviewPlacement(previewTop.current, cardHeight, barRef.current?.clientHeight ?? 0)
    : null;

  // The catalog fills the transcript shell's height (minus the tl1244 inset);
  // rows live inside an inner spacer sized by the row model, so the catalog
  // scrolls independently of the transcript.
  return (
    <nav
      className="jump-bar"
      ref={barRef}
      data-side="left"
      aria-label={t("questionNav.label")}
      onMouseLeave={() => {
        setHovered(null);
        setShowPreview(false);
      }}
    >
      {scopeLabel ? <span className="jump-scope" data-partial={hasOlderHistory && total > 0 ? "true" : undefined}>{scopeLabel}</span> : null}
      <div
        className="jump-scroll"
        ref={railRef}
        role="slider"
        tabIndex={0}
        aria-label={t("questionNav.label")}
        aria-orientation="vertical"
        aria-valuemin={1}
        aria-valuemax={Math.max(1, total)}
        aria-valuenow={activeValue + 1}
        aria-valuetext={t("questionNav.progress", { current: activeValue + 1, total })}
        data-density={density}
        onScroll={() => {
          const rail = railRef.current;
          setScrollTop(rail?.scrollTop ?? 0);
          // 视口高度随窗口/布局变化同步重算（ResizeObserver 不可用时的轻量路径）。
          const height = rail ? rail.getBoundingClientRect().height : 0;
          setViewportPx((previous) => (Math.round(height) === Math.round(previous) ? previous : height));
        }}
        onMouseMove={onMove}
        onMouseDown={onRailMouseDown}
        onKeyDown={onRailKeyDown}
      >
        <div className="jump-rail" style={{ height: `${total * QUESTION_JUMP_ROW_PX}px` }}>
          {markerTurns.map((turn, index) => (
            <span
              className="jump-item"
              key={turn}
              data-turn={turn}
              data-loaded={loadedByTurn.has(turn) || remotePreviews?.has(turn) ? "true" : "false"}
              aria-hidden="true"
              style={{ top: `${turn * QUESTION_JUMP_ROW_PX}px`, height: `${QUESTION_JUMP_ROW_PX}px` }}
            >
              <span className="jump-dot" {...dotProps(index, turn)} />
            </span>
          ))}
        </div>
        {/* tl1698：底部锚——目录末端的显式标记，点它落转录末行（窗口停在中
            段页时由 Transcript 包装为载入末页）。sticky 使它始终贴住目录视口
            下缘，再长的会话也一击可达。 */}
        {onJumpBottom && total > 0 ? (
          <span
            className="jump-item jump-item--bottom"
            data-bottom="true"
            aria-hidden="true"
          >
            <span className="jump-dot jump-dot--bottom" />
          </span>
        ) : null}
      </div>
      {showPreview && preview && placement && (
        <div
          className="jump-preview"
          ref={previewRef}
          style={{ top: placement.top }}
          role="tooltip"
          data-flip={placement.flip}
          data-placeholder={preview.placeholder || undefined}
        >
          <span className="jump-preview-title">{preview.title}</span>
          {/* tl2657: state badge — generating / unanswered / attachments-only /
              index-pending. "answered" and undefined render no badge. */}
          {preview.status && preview.status !== "answered" && (
            <span className="jump-preview-badge" data-status={preview.status}>
              {t(`questionNav.status.${preview.status}`)}
            </span>
          )}
          {preview.bodyLines.length > 0 && (
            <span className="jump-preview-body">
              {preview.bodyLines.map((line, index) => (
                <span className="jump-preview-line" key={index}>{line}</span>
              ))}
            </span>
          )}
          {/* tl2251: agent side of the turn — rendered whenever the reply is
              non-empty so the preview is complete every time, not only when
              the builder happened to fill the question-side fields. */}
          {preview.response !== "" && (
            <span className="jump-preview-response">{preview.response}</span>
          )}
          {preview.tools.length > 0 && (
            <span className="jump-preview-tools">
              {preview.tools.map((tool) => (
                <span className="jump-preview-tool" key={tool}>{tool}</span>
              ))}
            </span>
          )}
        </div>
      )}
    </nav>
  );
}

export default QuestionJumpBar;
