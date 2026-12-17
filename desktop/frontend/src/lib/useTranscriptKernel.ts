import { createContext, useContext, useCallback, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type RefObject } from "react";
import { recordTranscriptScrollDiagnostic } from "./transcriptScrollProbe";
import { olderHistoryTriggerPx } from "./historyOlderGates";
import {
  TranscriptKernel,
  type TranscriptKernelClock,
  type ScrollTransactionKind,
  type LogicalAnchor,
  type TranscriptScrollMode,
  type TranscriptScrollOwner,
  type TranscriptViewportSnapshot,
} from "./transcriptKernel";
import { TranscriptViewportWriter } from "./transcriptViewportWriter";
import { observeTranscriptGeometry } from "./transcriptGeometryObserver";
import { createScrollBounceTracer, type ScrollBounceTracer } from "./scrollBounceTrace";
import { createTranscriptPositionTracer, type TranscriptPositionTracer } from "./transcriptPositionTrace";

const SCROLL_KEYS = new Set(["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "]);
/** tl 1699: the viewport facts captured BEFORE a width rewrap — the width
 * epoch they belong to, the measured "at the bottom" verdict of that epoch,
 * and the first visible line (the screen's first line, as the reader saw it
 * before the content under the viewport moved). */
type PreReflowFacts = {
  width: number;
  atBottom: boolean;
  firstVisible: LogicalAnchor | null;
  /** tl 1699r2: the LINE-level first-line anchor (see LineAnchor). Null when
   * unavailable (no caret API, empty rects, block gap, at the bottom) — the
   * block-level `firstVisible` above stays the fallback in that case. */
  line: LineAnchor | null;
};

/**
 * tl 1699r2: a line-level anchor on the reader's first visible line.
 *
 * A width rewrap changes how text wraps, so a BLOCK-level anchor
 * ({blockKey, offsetPx}) cannot keep the first line: the same pixel offset
 * into the block points at different text after every line above it
 * rewraps. That granularity gap is exactly the residual drift the first
 * round left behind. This anchor instead holds a DOM Range over the exact
 * character the viewport top was cutting. Rewrapping changes line breaks —
 * not text content or node identity — so re-measuring the same range in the
 * rewrapped layout yields the SAME line's new position, and writing the
 * scroll top that restores the captured viewport offset keeps the first
 * line on screen (the platform's scroll-anchoring idea, done explicitly,
 * because `.transcript` runs `overflow-anchor: none` and the kernel owns
 * anchoring semantics).
 */
type LineAnchor = {
  /** The transcript block containing the anchored line (recovery target
   * conversion + diagnostics). */
  blockKey: string;
  /** The anchored text position (a one-character DOM Range). Dead when its
   * start container leaves the document (virtualization / re-render) — the
   * consumer checks `isConnected` and falls back to the block anchor. */
  range: Range;
  /** The line box top relative to the scroller's viewport top at capture
   * time (within one line height; ≤ 0 when the box straddles the viewport
   * top edge). The keep-alive write restores this visual offset. */
  lineOffsetFromViewportTop: number;
};
// Native WebViews can leave a short gap between coalesced wheel batches while
// the platform compositor is still the authoritative scroll owner. Keep the
// lease beyond that boundary so deferred geometry is committed only after the
// native stream has actually gone idle.
const NATIVE_GESTURE_IDLE_MS = 320;
export const TranscriptKernelClockContext = createContext<TranscriptKernelClock | undefined>(undefined);
function blockTop(element: HTMLElement, key: string): number | undefined {
  const node = Array.from(element.querySelectorAll<HTMLElement>("[data-transcript-block-key]"))
    .find((candidate) => candidate.dataset.transcriptBlockKey === key);
  if (!node) return undefined;
  return node.getBoundingClientRect().top - element.getBoundingClientRect().top + element.scrollTop;
}

// Geometry is read at most once per animation frame per element.
//
// readSnapshot walks every block and calls getBoundingClientRect on each, which is
// the expensive part. During streaming the viewport is asked for geometry several
// times between paints - a profile of this machine counted 3156ms of it per 60s -
// and those repeated reads cannot disagree: nothing repaints in between, so the
// layout they would force is the same one. Returning the frame's first answer
// collapses them into the single read the browser had to perform anyway.
//
// The frame counter is advanced by the browser's own callback rather than derived
// from performance.now(), so "same frame" means what it says.
let transcriptFrame = 0;
if (typeof requestAnimationFrame === "function") {
  const tick = () => {
    transcriptFrame += 1;
    requestAnimationFrame(tick);
  };
  requestAnimationFrame(tick);
}

let frameSnapshot: { element: HTMLElement; frame: number; snapshot: TranscriptViewportSnapshot } | null = null;

// Task 861 (fork #50): block content coordinates survive a native scroll
// (rect.top and scrollTop move together, and transcript blocks never position
// themselves against the scroller), so the full-scan answers can outlive the
// frame that measured them. The cache is trusted only behind synchronous
// gates — a layout signature over the scroller's own dimensions, and
// sentinel/reference re-reads described below — plus an asynchronous
// MutationObserver dirty set that widens invalidation to same-task DOM churn
// the signature cannot see. Any gate failure falls back to the full scan the
// previous behavior always did.
//
// tl1416 (issue #82): #50's single global epoch invalidated the WHOLE cache on
// any subtree mutation, so a tab-switch commit storm (every commit writes DOM,
// every commit's MutationObserver delivery landed between reads) forced an
// O(N) full scan per commit — the 16.6s single-task freeze. The epoch is
// replaced by per-key invalidation: a mutation marks only the key of the block
// that contains it; a read re-measures exactly the dirty/new keys and keeps
// the rest. Cross-block side effects per-key cannot see — a height change (or
// a spacer-height write) shifting the flow-laid suffix — are still caught by
// reference re-reads: the first block, plus the last NON-dirty cached key
// scanning backwards (any suffix shift must move it; dirty keys are re-measured
// fresh anyway, so a fresh tail never masks a shifted clean prefix).
let blockRectCache: {
  element: HTMLElement;
  rects: Map<string, { top: number; bottom: number }>;
  signature: string;
} | null = null;
// Block keys whose subtree mutated since the last cache (re)build. Filled by
// the MutationObserver between reads (microtask delivery: reads inside the
// mutating task still answer through the synchronous gates, exactly as in
// #50), consumed by the next cache-validating read, cleared by fullScan
// (which re-measures everything anyway).
const blockCacheDirtyKeys = new Set<string>();
let cacheObserverElement: HTMLElement | null = null;
let cacheObserver: MutationObserver | null = null;

/** Read counters for tests and handoff evidence (task 861 acceptance ②). */
export const transcriptGeometryReadStats = {
  snapshotCalls: 0,
  frameMerges: 0,
  cacheHits: 0,
  fullScans: 0,
  blockRectReads: 0,
  viewportRectReads: 0,
};

export function resetTranscriptGeometryReadStats(): void {
  transcriptGeometryReadStats.snapshotCalls = 0;
  transcriptGeometryReadStats.frameMerges = 0;
  transcriptGeometryReadStats.cacheHits = 0;
  transcriptGeometryReadStats.fullScans = 0;
  transcriptGeometryReadStats.blockRectReads = 0;
  transcriptGeometryReadStats.viewportRectReads = 0;
}

function markMutatedBlockKey(node: Node | null | undefined): void {
  if (!node) return;
  const element = node.nodeType === 1 ? (node as Element) : node.parentElement;
  const key = element?.closest?.("[data-transcript-block-key]")?.getAttribute("data-transcript-block-key");
  if (key) blockCacheDirtyKeys.add(key);
}

function ensureCacheObserver(element: HTMLElement): void {
  if (cacheObserverElement === element) return;
  cacheObserver?.disconnect();
  cacheObserver = null;
  cacheObserverElement = element;
  blockRectCache = null;
  blockCacheDirtyKeys.clear();
  if (typeof MutationObserver !== "function") return;
  // Per-key invalidation (tl1416): each mutation record marks only the block
  // that contains it. Records are delivered as one microtask batch, so reads
  // inside the mutating task still answer through the synchronous gates —
  // the same same-task semantics #50 relied on, at a per-block cost instead
  // of a whole-cache reset.
  cacheObserver = new MutationObserver((mutations) => {
    for (const mutation of mutations) {
      if (mutation.type === "childList") {
        markMutatedBlockKey(mutation.target);
        mutation.addedNodes.forEach(markMutatedBlockKey);
        mutation.removedNodes.forEach(markMutatedBlockKey);
      } else {
        markMutatedBlockKey(mutation.target);
      }
    }
  });
  cacheObserver.observe(element, { subtree: true, childList: true, characterData: true, attributes: true });
}

function visibleFromRects(
  rects: Map<string, { top: number; bottom: number }>,
  scrollTop: number,
  clientHeight: number,
): TranscriptViewportSnapshot["visibleBlocks"] {
  const visible: { key: string; top: number; bottom: number }[] = [];
  for (const [key, rect] of rects) {
    if (rect.bottom >= scrollTop && rect.top <= scrollTop + clientHeight) visible.push({ key, top: rect.top, bottom: rect.bottom });
  }
  return visible.sort((left, right) => left.top - right.top);
}

function fullScan(element: HTMLElement, entries: { node: HTMLElement; key: string }[], top: number): Map<string, { top: number; bottom: number }> {
  transcriptGeometryReadStats.fullScans += 1;
  transcriptGeometryReadStats.viewportRectReads += 1;
  const viewport = element.getBoundingClientRect();
  const rects = new Map<string, { top: number; bottom: number }>();
  for (const { node, key } of entries) {
    transcriptGeometryReadStats.blockRectReads += 1;
    const rect = node.getBoundingClientRect();
    const contentTop = rect.top - viewport.top + top;
    rects.set(key, { top: contentTop, bottom: contentTop + rect.height });
  }
  blockRectCache = { element, rects, signature: layoutSignature(element) };
  blockCacheDirtyKeys.clear();
  return rects;
}

function layoutSignature(element: HTMLElement): string {
  return `${element.scrollHeight}|${element.clientHeight}|${element.clientWidth}`;
}

const SENTINEL_TOLERANCE_PX = 0.5;

// tl1416: surgical cache revalidation. Measure exactly the dirty/new keys,
// keep every other cached rect, and guard the keep-set with two clean
// references — the first block and the last non-dirty cached key scanning
// backwards. A mismatch on either reference means layout shifted under the
// cache in a way per-key marking cannot attribute (in-flow height change,
// spacer growth pushing the resident tail); the caller then falls back to a
// full scan so stale mid-list coordinates never reach anchor correction
// (#50 invariant). Dirty keys are re-measured fresh, so they can never mask
// the reference: a fully-dirty suffix simply leaves an earlier clean key as
// the reference, and a fully-dirty cache is rejected by the caller's
// dirty-size gate anyway.
function revalidateRects(
  element: HTMLElement,
  cache: { rects: Map<string, { top: number; bottom: number }> },
  entries: { node: HTMLElement; key: string }[],
  top: number,
  signature: string,
): Map<string, { top: number; bottom: number }> | null {
  transcriptGeometryReadStats.viewportRectReads += 1;
  const viewport = element.getBoundingClientRect();
  const measure = (node: HTMLElement) => {
    transcriptGeometryReadStats.blockRectReads += 1;
    const rect = node.getBoundingClientRect();
    const contentTop = rect.top - viewport.top + top;
    return { top: contentTop, bottom: contentTop + rect.height };
  };
  const rects = new Map<string, { top: number; bottom: number }>();
  for (let index = 0; index < entries.length; index += 1) {
    const { node, key } = entries[index];
    const cached = cache.rects.get(key);
    const stale = blockCacheDirtyKeys.has(key) || !cached;
    const reference = index === 0;
    if (!stale && !reference) {
      rects.set(key, cached);
      continue;
    }
    const fresh = measure(node);
    if (!stale && reference && cached
      && (Math.abs(cached.top - fresh.top) > SENTINEL_TOLERANCE_PX || Math.abs(cached.bottom - fresh.bottom) > SENTINEL_TOLERANCE_PX)) {
      return null;
    }
    rects.set(key, fresh);
  }
  // Tail reference: the last non-dirty cached key. Fresh tail keys measure
  // clean by construction; a shifted clean key further back is what must
  // trip the gate.
  for (let index = entries.length - 1; index >= 1; index -= 1) {
    const { node, key } = entries[index];
    const cached = cache.rects.get(key);
    if (cached === undefined || blockCacheDirtyKeys.has(key)) continue;
    const fresh = measure(node);
    if (Math.abs(cached.top - fresh.top) > SENTINEL_TOLERANCE_PX || Math.abs(cached.bottom - fresh.bottom) > SENTINEL_TOLERANCE_PX) {
      return null;
    }
    break;
  }
  blockRectCache = { element, rects, signature };
  blockCacheDirtyKeys.clear();
  return rects;
}

function readSnapshot(element: HTMLElement): TranscriptViewportSnapshot {
  transcriptGeometryReadStats.snapshotCalls += 1;
  if (frameSnapshot && frameSnapshot.element === element && frameSnapshot.frame === transcriptFrame) {
    transcriptGeometryReadStats.frameMerges += 1;
    return frameSnapshot.snapshot;
  }
  const top = element.scrollTop;
  const scrollHeight = element.scrollHeight;
  const clientHeight = element.clientHeight;
  ensureCacheObserver(element);
  const entries: { node: HTMLElement; key: string }[] = [];
  for (const node of element.querySelectorAll<HTMLElement>("[data-transcript-block-key]")) {
    const key = node.dataset.transcriptBlockKey;
    if (key) entries.push({ node, key });
  }
  const signature = layoutSignature(element);
  let rects: Map<string, { top: number; bottom: number }> | null = null;
  const cache = blockRectCache;
  if (cache && cache.element === element && cache.signature === signature
    && entries.length > 0 && blockCacheDirtyKeys.size < entries.length) {
    rects = revalidateRects(element, cache, entries, top, signature);
  }
  if (!rects) rects = fullScan(element, entries, top);
  else transcriptGeometryReadStats.cacheHits += 1;
  const snapshot: TranscriptViewportSnapshot = {
    scrollTop: top,
    scrollHeight,
    clientHeight,
    visibleBlocks: visibleFromRects(rects, top, clientHeight),
  };
  frameSnapshot = { element, frame: transcriptFrame, snapshot };
  return snapshot;
}

// Fork (task 160): the transcript's scroll path and this input-driven trigger
// share one preload radius so both entries agree on "the reader is near the top" —
// task 448 (B1) widened it from a flat 64px to `max(64, 2 × viewport)` (zcode's
// two-viewport prefetch), so the next earlier page is already local by the time
// the reader arrives at the boundary. `olderHistoryTriggerPx` is the single copy.
// Keys that mean "read further back" once the viewport is already at the top.
const HISTORY_UP_KEYS = new Set(["ArrowUp", "PageUp", "Home"]);

export function useTranscriptKernel({
  sessionKey,
  geometryRevision,
  autoLoadOlderAtTop,
}: {
  sessionKey: string;
  geometryRevision: string | number;
  /**
   * Fork (task 160): called when an upward wheel/key gesture arrives while the
   * viewport is already parked at the top — the one case the scrollTop delta
   * cannot carry. Absent (the default) keeps this trigger disabled.
   */
  autoLoadOlderAtTop?: () => void;
}) {
  const clock = useContext(TranscriptKernelClockContext);
  const scrollRef = useRef<HTMLDivElement>(null);
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(null);
  const kernelRef = useRef<TranscriptKernel | null>(null);
  const writerRef = useRef<TranscriptViewportWriter | null>(null);
  const tracerRef = useRef<ScrollBounceTracer | null>(null);
  const positionTraceRef = useRef<TranscriptPositionTracer | null>(null);
  const [, setRevision] = useState(0);
  if (!kernelRef.current) {
    const trace = createScrollBounceTracer({ now: clock?.now });
    tracerRef.current = trace;
    // tl2174: the panorama position-change tracer (pure observation, zero
    // behavior change) rides the same injected clock; the hook notifies it of
    // user-initiated jumps so the button path stays log-free per the 判定口径.
    const positionTrace = createTranscriptPositionTracer({ now: clock?.now });
    positionTraceRef.current = positionTrace;
    kernelRef.current = new TranscriptKernel({
      clock,
      emit: (event) => recordTranscriptScrollDiagnostic("kernel", event),
      trace,
    });
    // tl1984: the smooth follower's liveness watchdog rides the same injected
    // clock as the kernel, so the transcript test clock can drive the
    // dead-animation recovery deterministically (production default stays the
    // follower's own performance.now).
    writerRef.current = new TranscriptViewportWriter({ trace, positionTrace, now: clock?.now });
  }
  const kernel = kernelRef.current;
  const writer = writerRef.current!;
  const tracer = tracerRef.current!;
  const positionTrace = positionTraceRef.current!;
  // 0 = idle, 1 = content pointer, 2 = native scrollbar thumb. The shared
  // state deduplicates PointerEvent + compatibility MouseEvent delivery.
  const pointerGestureRef = useRef(0);
  const observedTopRef = useRef(0);
  const inputRevisionRef = useRef(0);
  const prependAwaitingGeometryRef = useRef(false);
  const geometryWork = useRef<{ generation: number; cancel: () => void } | null>(null);
  const coverageRef = useRef(true);
  // tl 1341: last geometry triple observed through this hook's own readers.
  // The switch-back commit tick reads the OUTGOING surface's geometry (the
  // reused scroller still reports the previous session's scrollHeight while
  // the new surface's block window mounts one commit later), so a measurement
  // taken there demotes a fresh tail restore onto the stale floor — the first
  // painted frame lands mid-transcript and the second positioning pass
  // (settleGeometry / scheduleTailSync) drags it to the bottom afterwards.
  // Landing defers until a geometry observation differs from the switch tick,
  // which is exactly the frame where the incoming surface's real extent is
  // measurable and the write can cover the first paint.
  const lastGeometryRef = useRef<{ scrollTop: number; scrollHeight: number; clientHeight: number } | null>(null);
  const pendingTailLandingRef = useRef<{ generation: number } | null>(null);
  // settleGeometry discharges the pending landing through the SAME wrapper the
  // hydrate-complete frame uses (single authority delegation, tl 1204); a ref
  // breaks the declaration-order cycle (settleGeometry is defined first).
  const restoreLandingRef = useRef<(() => boolean) | null>(null);
  // tl 1699: the scroller's width at the last compensation — the reflow
  // witness. A width rewrap moves scrollTop on its own (the browser's scroll
  // anchoring keeps the content under the viewport in place), and the scroll
  // event that follows is NOT the reader's intent: the post-rewrap measurement
  // reads "not at the bottom" only because the content above grew. A scroll
  // observation whose live width differs from this one belongs to a rewrap,
  // and the kernel keeps its PRE-rewrap intent for it (the width compensation
  // then re-applies that intent: tail → unconditional bottom write, reader →
  // the first line re-anchored).
  const compensatedWidthRef = useRef<number | null>(null);
  // tl 1699: the pre-rewrap viewport facts (see PreReflowFacts).
  const preReflowRef = useRef<PreReflowFacts | null>(null);

  const refresh = useCallback(() => setRevision((value) => value + 1), []);
  const snapshot = useCallback(() => {
    const element = scrollRef.current;
    if (!element || ![element.scrollTop, element.scrollHeight, element.clientHeight].every(Number.isFinite)) return null;
    return readSnapshot(element);
  }, []);
  // tl 1341: the switch tick and the deferred landing share this comparison.
  // "Fresh" means the CURRENT observation no longer matches what the reused
  // scroller reported when the surface swapped — the incoming surface's own
  // extent is what the reader will actually see painted.
  const geometryFreshSinceSwap = useCallback((current: { scrollTop: number; scrollHeight: number; clientHeight: number } | null): boolean => {
    const baseline = lastGeometryRef.current;
    if (!baseline) return true;
    if (!current) return false;
    return current.scrollTop !== baseline.scrollTop
      || current.scrollHeight !== baseline.scrollHeight
      || current.clientHeight !== baseline.clientHeight;
  }, []);

  useLayoutEffect(() => {
    const disconnect = kernel.connectWriter(writer.write);
    return () => {
      kernel.detachSurface();
      geometryWork.current?.cancel();
      writer.attach(null, kernel.generation);
      disconnect();
    };
  }, [kernel, writer]);

  useLayoutEffect(() => {
    prependAwaitingGeometryRef.current = false;
    inputRevisionRef.current += 1;
    coverageRef.current = true;
    pointerGestureRef.current = 0;
    writer.freeze(false);
    // tl 1241: capture the switch-away side of the verdict BEFORE replaceSurface
    // consumes it — kernel state still belongs to the outgoing surface here, so
    // atBottom/intent are exactly what bottomBySession is about to record.
    const swapFrom = { surface: kernel.surface, atBottom: kernel.atBottom, intent: kernel.intent };
    const restored = kernel.replaceSurface(sessionKey);
    tracer.resetSurface(restored.generation);
    // tl 1241: one surface-swap event per switch carrying the verdict triplet
    // the restore consumes — the stale-snapshot family (tl 1219 §1) becomes
    // reproducible from the exported trace instead of static inference.
    recordTranscriptScrollDiagnostic("surface-swap", {
      surface: sessionKey,
      surfaceFrom: swapFrom.surface || undefined,
      atBottomFrom: swapFrom.surface ? swapFrom.atBottom : undefined,
      intentFrom: swapFrom.surface ? swapFrom.intent : undefined,
      bottomBySession: kernel.peekBottomSnapshot(sessionKey),
      restoredAnchorKind: restored.anchor.kind,
    });
    writer.attach(scrollRef.current, restored.generation);
    // tl 1204: the restore protocol has ONE synchronous landing site and it is
    // the kernel's own authority (chain a of two). The 1187 inline tail-sync
    // moved into kernel.restoreLanding so the hydrate-complete frame asks the
    // exact same authority instead of re-deriving tail/block semantics here.
    //
    // tl 1341: the switch tick's geometry still describes the OUTGOING surface
    // (the reused scroller reports the previous session's scrollHeight until
    // the incoming block window mounts). Landing a restored tail there writes
    // the stale floor — the first painted frame sits mid-transcript and the
    // second positioning pass drags it to the bottom afterwards (the two-stage
    // "scrolls from the middle" report). Defer a TAIL landing until a geometry
    // observation differs from this switch tick, i.e. the incoming surface's
    // real extent is measurable; block restores keep the synchronous path —
    // their target is a mounted block's measured top, not the scroller floor.
    lastGeometryRef.current = (() => {
      const element = scrollRef.current;
      if (!element || ![element.scrollTop, element.scrollHeight, element.clientHeight].every(Number.isFinite)) return null;
      return { scrollTop: element.scrollTop, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight };
    })();
    pendingTailLandingRef.current = restored.anchor.kind === "tail" ? { generation: restored.generation } : null;
    // tl 1204 chain a stays byte-for-byte here — the authority lands (or
    // refuses on the switch tick's geometry and arms its single rAF fallback).
    kernel.restoreLanding();
    refresh();
  }, [kernel, refresh, sessionKey, tracer, writer]);

  const setScroller = useCallback((element: HTMLDivElement | null) => {
    scrollRef.current = element;
    observedTopRef.current = element?.scrollTop ?? 0;
    setScrollElement(element);
    writer.attach(element, kernel.generation);
  }, [kernel, writer]);

  const settleGeometry = useCallback(function settleGeometry(beforePaint = false) {
    if (!beforePaint && geometryWork.current?.generation === kernel.generation) return;
    geometryWork.current?.cancel();
    geometryWork.current = null;
    const commit = () => {
      geometryWork.current = null;
      const element = scrollRef.current;
      if (!element) return;
      const geometry = snapshot();
      const invalid = !geometry;
      const blank = !coverageRef.current || (element.getBoundingClientRect().height > 0
        && Number(element.dataset.transcriptBlockCount) > 0 && geometry?.visibleBlocks.length === 0);
      if (invalid || blank) {
        kernel.reportAnomaly(invalid ? "invalid-geometry" : "blank-viewport");
        // One clock-owned re-observation, not a scroll retry loop. The second
        // consecutive fault latches safety until replaceSurface resets it.
        if (!kernel.safeMode) kernel.afterCurrentGenerationPaint(settleGeometry);
        refresh();
        return;
      }
      kernel.reportHealthyGeometry();
      kernel.advanceGeometry();
      tracer.observeHeight(geometry, "hook.settle", {
        generation: kernel.generation,
        intent: kernel.intent,
        userGesture: kernel.userGestureActive,
        smoothEnabled: writer.smoothFollowEnabled,
        smoothAnimating: writer.smoothFollowPending,
        smoothTarget: writer.smoothFollowTarget,
        lastTailFloor: writer.lastTailFloor,
      });
      // tl 1341: a switch-back tail landing whose synchronous pass read the
      // outgoing surface's geometry is still pending. Discharge it only once
      // a LATER observation differs from the switch tick (the incoming
      // surface's own extent is measurable now) and land through the
      // authority before this frame paints; while the measurement still
      // matches the switch tick the ordinary follow-up keeps running — it
      // writes a no-op floor on the stale extent (see the probe record) and
      // the deferred landing corrects it the moment the extent refreshes.
      if (pendingTailLandingRef.current) {
        if (pendingTailLandingRef.current.generation !== kernel.generation) {
          pendingTailLandingRef.current = null;
        } else if (geometryFreshSinceSwap(geometry)) {
          pendingTailLandingRef.current = null;
          restoreLandingRef.current?.();
          refresh();
          return;
        }
      }
      const transaction = kernel.activeTransaction ?? (kernel.intent === "tail" ? kernel.begin("tail-sync", { kind: "tail" }) : null);
      let synced = false;
      if (transaction && element && (transaction.kind !== "prepend" || !prependAwaitingGeometryRef.current)) {
        // Task 753 (root cause 2): hand the correction the current viewport
        // facts so the kernel can refuse a drifted-anchor restore instead of
        // teleporting the reader back to a block they left long ago.
        // tl2017 (A leg): the full geometry triple + the writer's tail floor
        // feed the sticky-bottom protection — a pinned-at-bottom viewport must
        // not lose the bottom to a mid-stream restore pullback.
        synced = kernel.correctAnchor(transaction, (key) => blockTop(element, key), geometry ? {
          scrollTop: geometry.scrollTop,
          scrollHeight: geometry.scrollHeight,
          clientHeight: geometry.clientHeight,
          visibleBlocks: geometry.visibleBlocks,
          tailFloor: writer.lastTailFloor,
          // tl 2131: the streaming reader-gap guard's witness inputs — the
          // smooth transit verdict and the writer's last delivered position
          // ride beside the tl 1776 floor witness.
          smoothFollowPending: writer.smoothFollowPending,
          tailDeliveryTop: writer.lastTailDeliveryTop,
        } : undefined);
      }
      // Task 267 (R2): tail-sync is the guarded subsidy for streaming growth,
      // but when the gate above rejects it (gesture held, priority loss,
      // same-revision dedupe) nothing ever retried — the view detached from
      // the bottom for good. Re-arm it through the kernel's own rAF guard: a
      // live gesture defers it to endUserGesture, tailFrame dedupes per frame,
      // and a higher-priority active transaction declines it — so this fires
      // only when the subsidy is genuinely missing.
      if (!synced && kernel.intent === "tail") kernel.scheduleTailSync();
    };
    if (beforePaint) commit();
    else {
      const cancel = kernel.afterCurrentGenerationPaint(commit);
      geometryWork.current = { generation: kernel.generation, cancel };
    }
  }, [geometryFreshSinceSwap, kernel, refresh, restoreLandingRef, snapshot, tracer, writer]);

  const commitViewportGeometry = useCallback((covered?: boolean, beforePaint = false) => {
    if (covered !== undefined) coverageRef.current = covered;
    prependAwaitingGeometryRef.current = false;
    settleGeometry(beforePaint);
  }, [settleGeometry]);

  // tl 1204: the hydrate-complete frame's entry into the restore protocol.
  // When a full reload (resident-stale) swaps placeholder content for the real
  // history, the DOM of that commit is mounted by layout-effect time but the
  // paint has not happened yet — landing HERE is what turns "visible scroll
  // from the top" (1196 form 2) into "first frame already at the target".
  // Pure authority delegation: tail → synchronous bottom write, block →
  // synchronous restore via the measured block geometry, fallback → the
  // kernel's single rAF retry with a visible diagnostic when it exhausts.
  const restoreLanding = useCallback(() => {
    const element = scrollRef.current;
    // tl 1241: the wrapper used to hand the authority the CURRENT geometry so
    // a measured-at-bottom viewport could demote a stale block snapshot to
    // the tail (leak A).
    // tl2287 R2: that demotion is gone — the per-tab anchor IS the authority
    // (a switch-back measurement describes the OUTGOING surface's leftover
    // scrollTop, not this tab's reading position), so the wrapper passes only
    // the block resolver. `geometry` stays for the tl1341 deferral gate below.
    const geometry = snapshot();
    // tl 1341: a deferred switch-back tail landing is discharged by THIS
    // authority entry once the observation is fresh (hydrate-complete frame,
    // surface-commit chain); a stale observation keeps the deferral armed so
    // the next fresh geometry pass lands instead of writing the old floor.
    // The switch tick itself runs this entry BEFORE the deferral is armed
    // (see the replaceSurface effect), so its synchronous landing keeps the
    // tl 1204 byte-for-byte semantics.
    if (pendingTailLandingRef.current) {
      if (pendingTailLandingRef.current.generation !== kernel.generation) pendingTailLandingRef.current = null;
      else if (geometryFreshSinceSwap(geometry)) pendingTailLandingRef.current = null;
      else return false;
    }
    const landed = kernel.restoreLanding(element ? (key) => blockTop(element, key) : undefined);
    refresh();
    return landed;
  }, [geometryFreshSinceSwap, kernel, refresh, snapshot]);
  restoreLandingRef.current = restoreLanding;

  // tl 1699: the fallback anchor for a view whose logical anchor cannot name
  // a block (a tail intent over a viewport parked mid-transcript, or a reader
  // whose block anchor is gone). The screen's FIRST visible line is what the
  // reader is looking at, so it is what a reflow must preserve — the fallback
  // keeps the current pixels instead of yanking the view somewhere else.
  const visibleAnchorOf = useCallback((geometry: TranscriptViewportSnapshot | null): LogicalAnchor | null => {
    if (!geometry) return null;
    const first = geometry.visibleBlocks.find((block) => block.bottom > geometry.scrollTop + 0.5);
    if (!first) return null;
    return { kind: "block", blockKey: first.key, offsetPx: geometry.scrollTop - first.top };
  }, []);

  const firstVisibleAnchor = useCallback((): LogicalAnchor | null => visibleAnchorOf(snapshot()), [snapshot, visibleAnchorOf]);

  // tl 1699r2: capture the LINE under the viewport's top edge (see LineAnchor).
  // Uses caretRangeFromPoint — the platform primitive for "what text sits at
  // this point" — one O(1) measurement per observation, only while NOT at the
  // bottom (a bottom-pinned view re-pins via the tail leg and never needs a
  // line anchor). Any degradation path (no caret API in the engine/test DOM,
  // caret on a non-text node i.e. a block gap or image, unmeasurable line
  // box, caret drifting more than a line from the top edge) returns null and
  // the block-level anchor of the same facts stays in charge.
  // tl 1204 (predating tl 1776): the internal gate used to ask
  // kernel.isViewportAtBottom directly, which made this file hold FOUR literal
  // asks of the authority against the SSOT gate's exactly-one. The verdict now
  // travels in from the callers (both facts samplers hand the kernel's
  // witness-fused verdict — tl 1776 atBottomForFacts — so a follow-lag sample
  // also skips the line capture: at the tail there is no first line to keep).
  const captureLineAnchor = useCallback((atBottom: boolean): LineAnchor | null => {
    const element = scrollRef.current;
    if (!element) return null;
    if (atBottom) return null;
    const doc = element.ownerDocument;
    const caretAt = typeof doc.caretRangeFromPoint === "function" ? doc.caretRangeFromPoint.bind(doc) : null;
    if (!caretAt) return null;
    const scrollerRect = element.getBoundingClientRect();
    if (scrollerRect.height <= 0) return null;
    const caret = caretAt(scrollerRect.left + scrollerRect.width / 2, scrollerRect.top + 1);
    const node = caret?.startContainer;
    if (!node || node.nodeType !== 3) return null;
    const text = node.textContent ?? "";
    if (text.length === 0) return null;
    const blockElement = node.parentElement?.closest("[data-transcript-block-key]") ?? null;
    const blockKey = blockElement?.getAttribute("data-transcript-block-key") ?? null;
    if (!blockKey) return null;
    // Measure the line box through a one-character range around the caret
    // (a collapsed range has no client rects). Clamp both ends into the node:
    // caretRangeFromPoint may return the node's end offset, where (end, end)
    // would be collapsed and unmeasurable — step one character back instead,
    // which still sits on the same (last) line.
    const caretOffset = caret!.startOffset;
    const end = Math.min(caretOffset + 1, text.length);
    const start = Math.max(0, Math.min(caretOffset, end - 1));
    const probe = doc.createRange();
    probe.setStart(node, start);
    probe.setEnd(node, end);
    const rects = probe.getClientRects();
    const lineRect = rects.length > 0 ? rects[0] : probe.getBoundingClientRect();
    if (!lineRect || lineRect.height <= 0) return null;
    const lineOffsetFromViewportTop = lineRect.top - scrollerRect.top;
    // The caret point hugs the viewport's top edge, so its line box must be
    // within one line height of it. Anything farther (a caret snapped into a
    // block gap / padding) would keep the wrong line — fall back to the
    // block anchor rather than anchor the wrong text.
    if (lineOffsetFromViewportTop > lineRect.height) return null;
    return { blockKey, range: probe, lineOffsetFromViewportTop };
  }, []);

  // tl 1776: the streaming tail-follow race witness lives in the kernel
  // authority (atBottomForFacts) — tl 1204 keeps the formula in one place and
  // this hook must not re-derive any part of it. The sampler passes the
  // writer's floor record; see TranscriptKernel.atBottomForFacts for the
  // mechanism.

  // tl 1699: the viewport facts captured BEFORE a rewrap. A rewrap changes the
  // scroller's width, and everything measured after that change describes the
  // NEW layout — the browser's scroll anchoring has already moved scrollTop,
  // the content above grew, so "am I at the bottom" and "which block is at the
  // top of the screen" are no longer answers about what the reader wanted.
  // These facts are therefore captured at the last observation of the current
  // width epoch (the user-driven scroll observations) and are what the width
  // compensation aims at.
  const capturePreReflowFacts = useCallback((): PreReflowFacts | null => {
    const element = scrollRef.current;
    if (!element) return null;
    const width = element.clientWidth;
    const facts = preReflowRef.current;
    // A different width means a rewrap just happened: the recorded facts are
    // still the PRE-rewrap ones — keep them, do not overwrite.
    if (facts && Math.abs(facts.width - width) > 0.5) return facts;
    const geometry = snapshot();
    if (!geometry) return facts;
    // tl 1776: the measured verdict alone misreads a tail view in follow-lag
    // as a reader; the kernel's witness-corrected verdict feeds the facts,
    // and a bottom verdict skips the line capture — the reader is at the
    // tail, there is no first line to keep.
    // tl 1776c: the smooth follow layer's outstanding target is the second
    // witness leg — under fast streaming with the tl 1165 switch on, the
    // transit steady state keeps the viewport off `lastTailFloor` itself, so
    // the floor leg alone cannot rescue the sample.
    const verdict = kernel.atBottomForFacts(geometry, writer.lastTailFloor, writer.smoothFollowPending);
    if (verdict.witnessed) {
      recordTranscriptScrollDiagnostic("tail-floor-witness", {
        width,
        scrollTop: geometry.scrollTop,
        floor: writer.lastTailFloor,
        intent: kernel.intent,
        smoothFollowPending: writer.smoothFollowPending,
      });
    }
    if (facts && facts.atBottom !== verdict.atBottom) {
      tracer.recordAtBottomFlip({
        source: "hook.pre-reflow",
        generation: kernel.generation,
        geometry,
        prevIntent: kernel.intent,
        nextIntent: kernel.intent,
        prevAtBottom: facts.atBottom,
        nextAtBottom: verdict.atBottom,
        measuredAtBottom: verdict.atBottom && !verdict.witnessed,
        witnessed: verdict.witnessed,
        userGesture: kernel.userGestureActive,
        smoothEnabled: writer.smoothFollowEnabled,
        smoothAnimating: writer.smoothFollowPending,
        smoothTarget: writer.smoothFollowTarget,
        lastTailFloor: writer.lastTailFloor,
      });
    }
    const next: PreReflowFacts = {
      width,
      atBottom: verdict.atBottom,
      firstVisible: visibleAnchorOf(geometry),
      line: captureLineAnchor(verdict.atBottom),
    };
    preReflowRef.current = next;
    return next;
  }, [captureLineAnchor, kernel, snapshot, tracer, visibleAnchorOf, writer]);

  // The width epoch advanced (a rewrap was compensated): the next rewrap's
  // pre-state must be measured in the new width.
  const refreshPreReflowFacts = useCallback(() => {
    const element = scrollRef.current;
    if (!element) return;
    // The compensation just wrote the scroll position: the frame's merged
    // snapshot still holds the PRE-write scrollTop, and a "at the bottom"
    // verdict read from it would be stale (tl 1699 — the facts must describe
    // the position the reader is actually looking at now).
    frameSnapshot = null;
    const geometry = snapshot();
    if (!geometry) return;
    // tl 1776: same witness fusion as capturePreReflowFacts (the kernel's
    // single verdict) — the refreshed epoch must not seed the next rewrap
    // with a follow-lag misread either.
    // tl 1776c: second witness leg rides along (smooth follow outstanding
    // target), same reasoning as the capture sampler above.
    const atBottom = kernel.atBottomForFacts(geometry, writer.lastTailFloor, writer.smoothFollowPending).atBottom;
    preReflowRef.current = {
      width: element.clientWidth,
      atBottom,
      firstVisible: visibleAnchorOf(geometry),
      // Measured in the NEW width epoch: the next rewrap's pre-state. The
      // line anchor re-captures here too, so a multi-frame transition keeps
      // a fresh line anchor every frame (each frame's keep-alive aims at the
      // line the reader is looking at as of that frame).
      line: captureLineAnchor(atBottom),
    };
  }, [captureLineAnchor, kernel, snapshot, visibleAnchorOf, writer]);

  // tl 1699: the width-reflow compensation target.
  //   tail  → the reader was at the bottom BEFORE the rewrap (the pre-rewrap
  //            measurement, not a post-rewrap one) → pin the bottom
  //            unconditionally after it.
  //   reader → keep the screen's first line. tl 1699r2 rebuilds the target
  //            from the LINE-level capture when it is alive: re-measure the
  //            anchored range in the rewrapped layout, convert the line's new
  //            position into a block anchor expressing "this line back at the
  //            captured viewport offset", and mark the target fresh so the
  //            753 drift gate lets the keep-alive write through (the target
  //            names the line the reader is looking at — never a stale
  //            restore). When the line anchor is unavailable or dead (caret
  //            API missing, node detached by virtualization), the pre-1699r2
  //            block-level chain (logical anchor → pre-rewrap first visible
  //            block) takes over UNMARKED, keeping tl 1255 leg E's gated
  //            semantics byte-for-byte.
  const resolveWidthTarget = useCallback((): { anchor: LogicalAnchor; freshFirstLine: boolean } => {
    const facts = preReflowRef.current;
    const logical = kernel.anchor;
    // tl 1740: a reader intent established INSIDE the reflow window (a real
    // upward wheel passed through observeNativeScroll) supersedes the frozen
    // pre-rewrap tail verdict — without this check the width compensation
    // below would re-pin the bottom every frame and drag the reader who just
    // scrolled up straight back down (the tl 1740 forced-restart report).
    // Every other combination keeps the tl 1699 semantics byte-for-byte:
    // a tail intent still trusts the frozen facts (hole 2), and a reader
    // intent with fresh facts reads the same verdict from either source.
    const wasAtBottom = kernel.intent === "reader" ? false : (facts ? facts.atBottom : kernel.atBottom);
    if (wasAtBottom) return { anchor: { kind: "tail" }, freshFirstLine: false };
    const line = facts?.line;
    if (line && line.range.startContainer.isConnected) {
      const element = scrollRef.current;
      if (element) {
        const rects = line.range.getClientRects();
        const lineRect = rects.length > 0 ? rects[0] : line.range.getBoundingClientRect();
        if (lineRect && lineRect.height > 0) {
          const top = blockTop(element, line.blockKey);
          if (top != null) {
            // The anchored line's content coordinate in the rewrapped layout,
            // then back off by the captured viewport offset: writing this
            // scroll top puts the SAME line back where the reader saw it.
            const scrollerTop = element.getBoundingClientRect().top;
            const lineContentTop = lineRect.top - scrollerTop + element.scrollTop;
            const target = lineContentTop - line.lineOffsetFromViewportTop;
            return { anchor: { kind: "block", blockKey: line.blockKey, offsetPx: target - top }, freshFirstLine: true };
          }
        }
      }
    }
    if (logical.kind === "block") return { anchor: logical, freshFirstLine: false };
    if (facts?.firstVisible) return { anchor: facts.firstVisible, freshFirstLine: false };
    return { anchor: logical, freshFirstLine: false };
  }, [kernel]);

  const beginAnchorRestore = useCallback((anchor?: LogicalAnchor) => {
    if (kernel.userGestureActive) return null;
    // tl 1699: the intent picks the compensation TARGET; it no longer decides
    // whether there is one at all. A tail view used to return null here, and
    // the geometry change that follows (the virtualizer's origin release after
    // a rewrap) moved the content under the viewport with nothing to hold it
    // — the tail drifted off the bottom and stopped following the output.
    // The tail leg re-pins the bottom unconditionally.
    if (kernel.intent === "tail") {
      const transaction = kernel.activeTransaction ?? kernel.beginWidthCompensation({ kind: "tail" });
      if (transaction) refresh();
      return transaction;
    }
    // A reader view without a usable block anchor falls back to the first
    // visible line (tl 1699): the screen's first line is what the reader is
    // looking at, so it is what a reflow must preserve. The caller may hand
    // in a block anchor of its own; otherwise the kernel's logical anchor
    // names the block — and when neither names one, the first visible line
    // is the fallback.
    const restoreAnchor: LogicalAnchor | null = anchor !== undefined
      ? (anchor.kind === "block" ? anchor : firstVisibleAnchor())
      : (kernel.anchor.kind === "block" ? kernel.anchor : firstVisibleAnchor());
    if (!restoreAnchor) return null;
    // Task 931: this is the passive streaming-restore path — measurement
    // publishes re-apply kernel.anchor to hold the reader's position. When the
    // anchor is stale (unobserved native momentum / a gesture-deferred revert),
    // that re-application is a teleport; mark it passive so correctAnchor's
    // drift gate also covers its first alignment.
    const transaction = kernel.activeTransaction ?? kernel.begin("restore", restoreAnchor, { passive: true });
    if (transaction) refresh();
    return transaction;
  }, [firstVisibleAnchor, kernel, refresh]);

  useLayoutEffect(() => {
    settleGeometry();
  }, [geometryRevision, settleGeometry]);

  const beginStructural = useCallback((kind: Exclude<ScrollTransactionKind, "jump" | "selection" | "tail-sync">) => {
    // Structural geometry preserves the input-owned logical anchor; a new
    // bottom gap after layout cannot turn tail follow into reader intent.
    const anchor = kernel.anchor;
    if (kind === "prepend") prependAwaitingGeometryRef.current = true;
    const transaction = kernel.begin(kind, anchor);
    refresh();
    return transaction;
  }, [kernel, refresh]);

  // Task 267 (R3) + tl 1243 + tl 1255: watch the scroll container itself. Two
  // reaction classes, branched on WHAT changed (tl 1243 classifies the
  // ResizeObserver delivery):
  //   height-only (footer drift, split-pane drags, terminal open/close,
  //   decision-footer internal scroll) — the guarded tail subsidy only;
  //   scheduleTailSync declines unless the view still owns the tail, so a
  //   reader is never yanked downward.
  //   WIDTH change (sidebar hover expand/collapse, dock toggle, window
  //   resize) — every line rewraps, so the content under BOTH intents moves:
  //   a tail view must re-pin the bottom and a reader must have its block
  //   anchor re-applied, or the viewport shows different content after the
  //   reflow ("sidebar toggle scrolls the page"). This is the exact
  //   structural compensation the footerHeight path already runs
  //   (beginStructural("composer-resize") + commitViewportGeometry), not a
  //   new mechanism; the kernel's anchor-drift gate still bounds it.
  //
  //   tl 1255: the real-world width trigger is a TRANSITION — the sidebar
  //   rides `.layout { transition: grid-template-columns 0.16s ease }`, so
  //   the scroller rewraps EVERY frame for ~10 frames and a delivery arrives
  //   per frame. The 1243 wiring deferred the commit twice (observer rAF +
  //   settleGeometry's geometryWork rAF), so the correction landed 1-2 paints
  //   after the reflow it compensates — every animation frame painted the
  //   shifted position first, which is the jump users still saw with 1243's
  //   green suite (its harness flushed all frames before asserting). A
  //   ResizeObserver delivery runs after layout and BEFORE paint, so the
  //   width branch now commits synchronously (commitViewportGeometry's
  //   existing beforePaint path) and the write lands in the same frame's
  //   paint — zero uncompensated frames, final position exact. Height-only
  //   deliveries keep the deferred 267 R3 semantics byte-for-byte.
  useLayoutEffect(() => {
    const element = scrollElement;
    if (!element || typeof ResizeObserver !== "function") return;
    return observeTranscriptGeometry(kernel, element, () => undefined, (change) => {
      if (change?.widthChanged === true) {
        // The delivery itself proves this frame's layout moved; an earlier
        // same-frame read (a settle committed at the rAF phase, or the
        // previous delivery in this transition) is stale, and the browser's
        // scroll anchoring/clamping can drive its cached scrollTop and the
        // delivery-time truth far enough apart to poison the 753 drift gate.
        // Drop the per-frame merge cache so the commit reads live facts.
        frameSnapshot = null;
        tracer.observeHeight(element, "hook.resize-width", {
          generation: kernel.generation,
          intent: kernel.intent,
          userGesture: kernel.userGestureActive,
          smoothEnabled: writer.smoothFollowEnabled,
          smoothAnimating: writer.smoothFollowPending,
          smoothTarget: writer.smoothFollowTarget,
          lastTailFloor: writer.lastTailFloor,
        });
        // tl 1699: the compensation TARGET comes from the PRE-rewrap facts
        // (the frozen intent, the pre-rewrap first visible line), never from
        // a post-rewrap measurement: after the rewrap the browser's own scroll
        // anchoring has already moved scrollTop, so "am I at the bottom" is no
        // longer evidence about what the reader wanted.
        // tl 1699r2: a line-anchored target rides the freshFirstLine flag —
        // the one bounded exemption from the 753 drift gate (a fresh line
        // target cannot be a stale restore); block-level fallbacks stay gated.
        const widthTarget = resolveWidthTarget();
        kernel.beginWidthCompensation(widthTarget.anchor, { freshFirstLine: widthTarget.freshFirstLine });
        commitViewportGeometry(undefined, true);
        refresh();
        // The width epoch advanced — the next rewrap's pre-state is measured
        // in the new width, and a scroll observation that still sees the old
        // width belongs to THIS rewrap (tl 1699's reflow-scoped observation).
        compensatedWidthRef.current = element.clientWidth;
        refreshPreReflowFacts();
        return;
      }
      // Height-only (and unclassified) deliveries keep the 267 R3 semantics.
      tracer.observeHeight(element, "hook.resize-height", {
        generation: kernel.generation,
        intent: kernel.intent,
        userGesture: kernel.userGestureActive,
        smoothEnabled: writer.smoothFollowEnabled,
        smoothAnimating: writer.smoothFollowPending,
        smoothTarget: writer.smoothFollowTarget,
        lastTailFloor: writer.lastTailFloor,
      });
      kernel.scheduleTailSync();
      compensatedWidthRef.current = element.clientWidth;
    }, undefined, { deliverSync: (change) => change?.widthChanged === true });
  }, [kernel, scrollElement, commitViewportGeometry, refresh, refreshPreReflowFacts, resolveWidthTarget, tracer, writer]);

  const beginGesture = useCallback((owner: "selection" | "native" = "native") => {
    const current = snapshot();
    if (!current) return;
    inputRevisionRef.current += 1;
    // tl 1165: cancel an outstanding smooth follow before reader motion owns
    // the viewport (DSH interrupt) — inert while the lab switch is off.
    writer.interruptViewport("gesture-begin");
    kernel.beginUserGesture(current, owner);
    refresh();
  }, [kernel, refresh, snapshot, writer]);

  const finishGesture = useCallback((resumed: ReturnType<TranscriptKernel["endUserGesture"]>) => {
    inputRevisionRef.current += 1;
    writer.freeze(false);
    pointerGestureRef.current = 0;
    if (resumed) kernel.afterCurrentGenerationPaint(settleGeometry);
    refresh();
  }, [kernel, refresh, settleGeometry, writer]);

  const endGesture = useCallback(() => {
    finishGesture(kernel.endUserGesture());
  }, [finishGesture, kernel]);

  const renewGestureLease = useCallback(() => {
    const current = snapshot();
    if (!current) return;
    kernel.renewNativeGesture(current, NATIVE_GESTURE_IDLE_MS, finishGesture);
    refresh();
  }, [finishGesture, kernel, refresh, snapshot]);

  const claimNativeInput = useCallback(() => {
    inputRevisionRef.current += 1;
    // tl 1165: keyboard and React-capture wheel entries cancel an outstanding
    // smooth follow too (inert with the switch off or while idle).
    writer.interruptViewport("native-input");
    renewGestureLease();
  }, [renewGestureLease, writer]);

  const releaseNativeInput = useCallback(() => {
    writer.freeze(false);
    pointerGestureRef.current = 0;
    claimNativeInput();
  }, [claimNativeInput, writer]);

  const onScroll = useCallback(() => {
    const current = snapshot();
    if (!current) return null;
    tracer.observeHeight(current, "hook.scroll", {
      generation: kernel.generation,
      intent: kernel.intent,
      userGesture: kernel.userGestureActive,
      smoothEnabled: writer.smoothFollowEnabled,
      smoothAnimating: writer.smoothFollowPending,
      smoothTarget: writer.smoothFollowTarget,
      lastTailFloor: writer.lastTailFloor,
    });
    // tl 1699: a scroll observation that belongs to a width rewrap must not
    // re-derive the reader's intent (see compensatedWidthRef), and it must
    // refresh the pre-rewrap facts of the CURRENT width epoch.
    const element = scrollRef.current;
    const reflowed = element != null && compensatedWidthRef.current != null
      && Math.abs(element.clientWidth - compensatedWidthRef.current) > 0.5;
    capturePreReflowFacts();
    const towardHistory = current.scrollTop < observedTopRef.current;
    observedTopRef.current = current.scrollTop;
    const nativeOwned = kernel.observeNativeScroll(current, { reflowed });
    if (!nativeOwned) return null;
    // Wheel delivery and native scrolling are not synchronous on every Wails
    // engine. Renew the same lease until the final native scroll event so the
    // browser's final position remains authoritative.
    if (kernel.nativeGestureLeaseActive) renewGestureLease();
    refresh();
    return towardHistory && kernel.userGestureActive;
  }, [capturePreReflowFacts, kernel, refresh, renewGestureLease, snapshot, tracer, writer]);

  // Fork (task 160): while the viewport is parked at the top it stops emitting
  // scroll events, so `current.scrollTop < observedTopRef.current` can never be
  // true again and the older-history trigger loses its signal. The direction is
  // read straight from the input instead. Only real user input produces it — a
  // programmatic scroll (anchor restore, auto-fill, jump) emits neither wheel nor
  // key events — which is what keeps the widened trigger off our own writes.
  // The wheel half is a native listener: the kernel already owns native scroll
  // input, and the xterm/WebView channel is the same one the gesture lease uses.
  // With no callback from the caller (the `experimental_auto_load_older` switch is
  // off) `requestOlderAtTop` is inert, so the trigger cannot fire at all.
  const autoLoadOlderAtTopRef = useRef(autoLoadOlderAtTop);
  autoLoadOlderAtTopRef.current = autoLoadOlderAtTop;
  const requestOlderAtTop = useCallback(() => {
    const request = autoLoadOlderAtTopRef.current;
    if (!request) return;
    const element = scrollRef.current;
    if (!element || element.scrollTop > olderHistoryTriggerPx(element.clientHeight)) return;
    request();
  }, []);
  useLayoutEffect(() => {
    const element = scrollElement;
    if (!element) return;
    const onWheel = (event: WheelEvent) => {
      // Task 753 (root cause 2): the NATIVE wheel channel is also a gesture
      // lease entry. Some WebView engines never deliver the React
      // onWheelCapture delegate (the jsdom mirror of the same gap), so wheel
      // scrolling stayed gesture-less and observeNativeScroll ignored the
      // real displacement - the reader could not leave the bottom, or lost
      // the lease mid-scroll and the next geometry commit yanked the view.
      // Renew-only: intent is still derived from the actual displacement in
      // observeNativeScroll, never from the wheel event itself.
      if (event.deltaY !== 0) {
        const wasAnimating = writer.smoothFollowPending;
        const cancelledTarget = writer.smoothFollowTarget;
        // tl 1165: a reader wheel also cancels an outstanding smooth follow
        // before the browser delivers the displaced scroll events (DSH
        // interrupt) — inert with the lab switch off or while idle.
        writer.interruptViewport("hook.wheel", true);
        tracer.recordUserInterrupt({
          source: "hook.wheel",
          generation: kernel.generation,
          geometry: { scrollTop: element.scrollTop, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
          deltaY: event.deltaY,
          wasAnimating,
          cancelledTarget,
          smoothEnabled: writer.smoothFollowEnabled,
          userGesture: true,
          intent: kernel.intent,
          lastTailFloor: writer.lastTailFloor,
          outcome: wasAnimating ? "smooth-interrupted" : "wheel-lease-renew",
        });
        renewGestureLease();
      }
      if (event.deltaY < 0) {
        // tl 1740: a real upward wheel input is reader-intent evidence for the
        // width-reflow window (see kernel.noteWheelScrollUp) — without it the
        // reflow-scoped observation suppression swallowed the reader's escape
        // from the bottom for the whole sidebar transition.
        kernel.noteWheelScrollUp();
        requestOlderAtTop();
      }
    };
    element.addEventListener("wheel", onWheel, { passive: true });
    return () => element.removeEventListener("wheel", onWheel);
  }, [kernel, renewGestureLease, requestOlderAtTop, scrollElement, tracer, writer]);

  const onPointerDownCapture = useCallback((event: { clientX: number; pointerType?: string }) => {
    // Touch has its own start/end stream. Its compatibility pointerup must
    // not schedule a mouse release that later cancels touch momentum.
    if (event.pointerType === "touch") return;
    if (pointerGestureRef.current) return;
    const element = scrollRef.current;
    if (!element) return;
    const rect = element.getBoundingClientRect();
    const nativeThumb = event.clientX >= rect.right - 18;
    pointerGestureRef.current = nativeThumb ? 2 : 1;
    writer.freeze(nativeThumb);
    beginGesture();
    const inputRevision = inputRevisionRef.current;
    const terminalEvents = ["pointerup", "pointercancel", "mouseup"] as const;
    const generation = kernel.generation;
    const finish = () => {
      terminalEvents.forEach((type) => window.removeEventListener(type, finish, true));
      if (generation === kernel.generation && inputRevision === inputRevisionRef.current) {
        pointerGestureRef.current = 0;
        writer.freeze(false);
      }
      if (generation === kernel.generation) kernel.afterCurrentGenerationPaint(() => {
        if (inputRevision !== inputRevisionRef.current) return;
        if (nativeThumb) {
          releaseNativeInput();
        } else {
          const current = snapshot();
          if (current && current.scrollTop !== observedTopRef.current) onScroll();
          endGesture();
        }
      });
    };
    terminalEvents.forEach((type) => window.addEventListener(type, finish, true));
  }, [beginGesture, endGesture, kernel, onScroll, releaseNativeInput, snapshot, writer]);

  const onKeyDownCapture = useCallback((event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!SCROLL_KEYS.has(event.key)) return;
    claimNativeInput();
    if (HISTORY_UP_KEYS.has(event.key)) requestOlderAtTop();
  }, [claimNativeInput, requestOlderAtTop]);


  const scrollToBottom = useCallback(() => {
    // tl2174: the jump-to-bottom button is USER-initiated — open the position
    // tracer's suppression window so the tail write it issues stays log-free
    // (判定口径：用户操作零日志). Pure tracer state, zero behavior change.
    positionTrace.noteUserInitiatedJump();
    endGesture();
    // tl 1165: an outstanding smooth follow would gate the explicit jump's
    // write, so cancel it first — the button then issues a fresh target (or
    // an instant near-bottom landing) through the normal tail write.
    writer.interruptViewport("jump-to-bottom");
    kernel.cancelActive("jump-to-bottom");
    kernel.scrollToTail();
    refresh();
  }, [endGesture, kernel, positionTrace, refresh, writer]);

  // scheduleTailSync is the guarded counterpart of scrollToBottom: the kernel declines
  // it while the reader owns the viewport (intentValue !== "tail") or a finger is down.
  // scrollToBottom ends the user's gesture first, which is right for the down-arrow
  // button and wrong for anything automatic.
  const scheduleTailSync = useCallback(() => {
    kernel.scheduleTailSync();
    refresh();
  }, [kernel, refresh]);

  const jumpToBlock = useCallback((key: string, offsetPx = 0) => {
    const element = scrollRef.current;
    if (!element) return false;
    const mountedTop = blockTop(element, key);
    const accepted = mountedTop == null
      ? Boolean(kernel.stageJumpToBlock(key, offsetPx))
      : kernel.jumpToBlock(key, (blockKey) => blockTop(element, blockKey), offsetPx);
    refresh();
    return accepted;
  }, [kernel, refresh]);

  const setScrollMode = useCallback((mode: TranscriptScrollMode) => {
    if (mode === "selection") beginGesture("selection");
    else if (mode === "manual") endGesture();
    else if (mode === "tail-follow") scrollToBottom();
    else beginStructural("restore");
  }, [beginGesture, beginStructural, endGesture, scrollToBottom]);

  const writeOffset = useCallback((owner: TranscriptScrollOwner, top: number) => {
    if (owner === "block-window-prepend") {
      const accepted = kernel.writeStructuralOffset(owner, top);
      refresh();
      return accepted;
    }
    if (owner !== "selection-edge-scroll" && owner !== "custom-scrollbar" && owner !== "nested-scroll") return false;
    const accepted = kernel.writeUserControlled(owner, top);
    refresh();
    return accepted;
  }, [kernel, refresh]);

  const geometry = snapshot();
  // tl 1204: the bottom verdict asks the kernel's single authority (same
  // threshold, same formula the kernel's own intent transitions use) instead
  // of a render-layer copy that could disagree with it.
  const isAtBottom = geometry
    ? kernel.isViewportAtBottom(geometry)
    : kernel.intent === "tail";

  return {
    scrollRef: scrollRef as RefObject<HTMLDivElement | null>,
    scrollElement,
    setScroller,
    kernel,
    writer,
    intent: kernel.intent,
    isAtBottom,
    safeMode: kernel.safeMode,
    nativeScrollbarDragging: pointerGestureRef.current === 2,
    snapshot,
    beginStructural,
    beginAnchorRestore,
    commitViewportGeometry,
    restoreLanding,
    beginGesture,
    endGesture,
    settleGeometry,
    scrollToBottom,
    scheduleTailSync,
    jumpToBlock,
    setScrollMode,
    writeOffset,
    onScroll,
    onPointerDownCapture,
    onWheelCapture: claimNativeInput,
    onTouchStartCapture: beginGesture,
    onTouchEndCapture: releaseNativeInput,
    onKeyDownCapture,
  };
}
