/**
 * tl1939: pure-logging diagnostic tracer for streaming scroll-follow vs
 * content-height-growth / user-scroll bounce races.
 *
 * Zero behavior change: this module NEVER mutates scrollTop, kernel intent,
 * anchor, or animation state. It observes events emitted by TranscriptKernel,
 * TranscriptViewportWriter, SmoothTailFollower, useTranscriptKernel, and
 * useReasoningScrollFollow, maintains a bounded O(1) ring buffer of recent
 * race events, emits structured events to the existing transcript diagnostic
 * probe (`recordTranscriptScrollDiagnostic`), and flushes throttled state
 * transitions + full bounce timelines to `desktop.log` via the existing
 * `reportFrontendLog("scroll-follow", ...)` channel.
 *
 * Frequency & performance discipline (4MB rolling desktop.log):
 *  - High-frequency streaming events (`auto-follow-trigger`,
 *    `stream-height-change`) stay in the 24-entry in-memory ring + zero-cost
 *    diagnostic bridge; they do NOT cross IPC to desktop.log per frame.
 *  - State-transition events (`user-scroll-interrupt`, `at-bottom-flip`) log
 *    to desktop.log at `info` under a per-(kind,source) throttle window
 *    (default 250ms, carrying `suppressed=N` on the next flush).
 *  - `bounce-detected` flushes at `warn` (desktop.log + desktop-alerts.log)
 *    with the compact recent race timeline (+Δms offsets and `winner=...`)
 *    under a 500ms cooldown per bounce kind.
 */

import { reportFrontendLog } from "./frontendLog";
import { recordTranscriptScrollDiagnostic } from "./transcriptScrollProbe";

export type ScrollTraceEventKind =
  | "auto-follow-trigger"
  | "user-scroll-interrupt"
  | "at-bottom-flip"
  | "stream-height-change"
  | "bounce-detected";

export type ScrollBounceKind =
  | "tail-demoted-after-growth"
  | "non-tail-write-pullback"
  | "smooth-pending-stall"
  | "downward-wheel-interrupt-stall"
  | "at-bottom-lost-after-follow";

export type ScrollGeometrySample = {
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
};

export type ScrollTraceEvent = {
  seq: number;
  t: number;
  kind: ScrollTraceEventKind;
  source: string;
  generation?: number;
  scrollTop?: number;
  scrollHeight?: number;
  clientHeight?: number;
  bottomDistance?: number;
  prevScrollHeight?: number;
  heightDelta?: number;
  smoothEnabled?: boolean;
  smoothAnimating?: boolean;
  smoothTarget?: number | null;
  lastTailFloor?: number | null;
  outcome?: string;
  owner?: string;
  deltaY?: number;
  direction?: "up" | "down" | "none";
  wasAnimating?: boolean;
  cancelledTarget?: number | null;
  userGesture?: boolean;
  prevIntent?: "tail" | "reader";
  nextIntent?: "tail" | "reader";
  prevAtBottom?: boolean;
  nextAtBottom?: boolean;
  measuredAtBottom?: boolean;
  displaced?: boolean;
  reflowed?: boolean;
  wheelIntentFresh?: boolean;
  witnessed?: boolean;
  bounceKind?: ScrollBounceKind;
  winner?: string;
  timelineSummary?: string;
};

export type ScrollBounceTracerOptions = {
  now?: () => number;
  ringCapacity?: number;
  transitionThrottleMs?: number;
  bounceCooldownMs?: number;
  recentRaceWindowMs?: number;
  reportLog?: (feature: string, message: string, detail?: string, level?: "info" | "warn" | "error") => void;
  recordDiagnostic?: (type: string, fields: Record<string, unknown>) => void;
};

const DEFAULT_RING_CAPACITY = 24;
const DEFAULT_TRANSITION_THROTTLE_MS = 250;
const DEFAULT_BOUNCE_COOLDOWN_MS = 500;
const DEFAULT_RECENT_RACE_WINDOW_MS = 1_500;
const BOTTOM_TOLERANCE_PX = 4;
const SMOOTH_PENDING_STALL_COUNT = 3;
const SMOOTH_PENDING_STALL_GROWTH_PX = 16;
const PULLBACK_MIN_PX = 4;
const TIMELINE_DUMP_LIMIT = 10;

function roundPx(value: number | undefined | null): number | undefined {
  if (typeof value !== "number" || !Number.isFinite(value)) return undefined;
  return Math.round(value * 10) / 10;
}

function bottomGapOf(geometry?: ScrollGeometrySample | null): number | undefined {
  if (!geometry) return undefined;
  if (![geometry.scrollTop, geometry.scrollHeight, geometry.clientHeight].every(Number.isFinite)) return undefined;
  return Math.max(0, geometry.scrollHeight - geometry.clientHeight) - geometry.scrollTop;
}

export function formatScrollTraceTimeline(events: readonly ScrollTraceEvent[], limit = TIMELINE_DUMP_LIMIT): string {
  if (events.length === 0) return "";
  const slice = events.slice(-Math.max(1, limit));
  const baseT = slice[0]!.t;
  return slice.map((ev) => {
    const dt = Math.max(0, Math.round(ev.t - baseT));
    const parts: string[] = [`+${dt}ms`, `${ev.kind}@${ev.source}`];
    if (ev.heightDelta !== undefined && ev.heightDelta !== 0) {
      parts.push(`h=${roundPx(ev.prevScrollHeight)}->${roundPx(ev.scrollHeight)}(${ev.heightDelta > 0 ? "+" : ""}${roundPx(ev.heightDelta)})`);
    } else if (ev.scrollHeight !== undefined) {
      parts.push(`h=${roundPx(ev.scrollHeight)}`);
    }
    if (ev.scrollTop !== undefined) parts.push(`top=${roundPx(ev.scrollTop)}`);
    if (ev.bottomDistance !== undefined) parts.push(`gap=${roundPx(ev.bottomDistance)}`);
    if (ev.outcome) parts.push(`out=${ev.outcome}`);
    if (ev.deltaY !== undefined) parts.push(`dy=${roundPx(ev.deltaY)}`);
    if (ev.wasAnimating !== undefined) parts.push(`wasAnim=${ev.wasAnimating ? 1 : 0}`);
    if (ev.cancelledTarget != null) parts.push(`cancelTgt=${roundPx(ev.cancelledTarget)}`);
    if (ev.smoothTarget != null) parts.push(`tgt=${roundPx(ev.smoothTarget)}`);
    if (ev.prevIntent && ev.nextIntent && ev.prevIntent !== ev.nextIntent) {
      parts.push(`intent=${ev.prevIntent}->${ev.nextIntent}`);
    } else if (ev.nextIntent) {
      parts.push(`intent=${ev.nextIntent}`);
    }
    if (ev.prevAtBottom !== undefined && ev.nextAtBottom !== undefined && ev.prevAtBottom !== ev.nextAtBottom) {
      parts.push(`atBtm=${ev.prevAtBottom ? 1 : 0}->${ev.nextAtBottom ? 1 : 0}`);
    }
    if (ev.userGesture !== undefined) parts.push(`gest=${ev.userGesture ? 1 : 0}`);
    if (ev.displaced !== undefined) parts.push(`disp=${ev.displaced ? 1 : 0}`);
    if (ev.witnessed !== undefined) parts.push(`wit=${ev.witnessed ? 1 : 0}`);
    if (ev.winner) parts.push(`winner=${ev.winner}`);
    return parts.join(" ");
  }).join(" | ");
}

function formatDetailFields(event: ScrollTraceEvent, suppressed = 0): string {
  const fields: string[] = [`seq=${event.seq}`, `src=${event.source}`];
  if (event.generation !== undefined) fields.push(`gen=${event.generation}`);
  if (event.bounceKind) fields.push(`bounce=${event.bounceKind}`);
  if (event.winner) fields.push(`winner=${event.winner}`);
  if (event.outcome) fields.push(`outcome=${event.outcome}`);
  if (event.owner) fields.push(`owner=${event.owner}`);
  if (event.scrollTop !== undefined) fields.push(`top=${roundPx(event.scrollTop)}`);
  if (event.scrollHeight !== undefined) fields.push(`h=${roundPx(event.scrollHeight)}`);
  if (event.clientHeight !== undefined) fields.push(`ch=${roundPx(event.clientHeight)}`);
  if (event.bottomDistance !== undefined) fields.push(`gap=${roundPx(event.bottomDistance)}`);
  if (event.heightDelta !== undefined) fields.push(`dh=${roundPx(event.heightDelta)}`);
  if (event.deltaY !== undefined) fields.push(`dy=${roundPx(event.deltaY)}`);
  if (event.direction) fields.push(`dir=${event.direction}`);
  if (event.smoothEnabled !== undefined) fields.push(`smooth=${event.smoothEnabled ? 1 : 0}`);
  if (event.smoothAnimating !== undefined) fields.push(`anim=${event.smoothAnimating ? 1 : 0}`);
  if (event.smoothTarget != null) fields.push(`tgt=${roundPx(event.smoothTarget)}`);
  if (event.lastTailFloor != null) fields.push(`floor=${roundPx(event.lastTailFloor)}`);
  if (event.wasAnimating !== undefined) fields.push(`wasAnim=${event.wasAnimating ? 1 : 0}`);
  if (event.cancelledTarget != null) fields.push(`cancelTgt=${roundPx(event.cancelledTarget)}`);
  if (event.userGesture !== undefined) fields.push(`gest=${event.userGesture ? 1 : 0}`);
  if (event.prevIntent && event.nextIntent) fields.push(`intent=${event.prevIntent}->${event.nextIntent}`);
  else if (event.nextIntent) fields.push(`intent=${event.nextIntent}`);
  if (event.prevAtBottom !== undefined && event.nextAtBottom !== undefined) {
    fields.push(`atBottom=${event.prevAtBottom ? 1 : 0}->${event.nextAtBottom ? 1 : 0}`);
  }
  if (event.measuredAtBottom !== undefined) fields.push(`measured=${event.measuredAtBottom ? 1 : 0}`);
  if (event.displaced !== undefined) fields.push(`displaced=${event.displaced ? 1 : 0}`);
  if (event.reflowed !== undefined) fields.push(`reflowed=${event.reflowed ? 1 : 0}`);
  if (event.wheelIntentFresh !== undefined) fields.push(`wheelUpFresh=${event.wheelIntentFresh ? 1 : 0}`);
  if (event.witnessed !== undefined) fields.push(`witnessed=${event.witnessed ? 1 : 0}`);
  if (suppressed > 0) fields.push(`suppressed=${suppressed}`);
  if (event.timelineSummary) fields.push(`timeline=[${event.timelineSummary}]`);
  return fields.join(" ");
}

function toDiagnosticFields(event: ScrollTraceEvent): Record<string, unknown> {
  const fields: Record<string, unknown> = {
    seq: event.seq,
    t: event.t,
    kind: event.kind,
    source: event.source,
  };
  if (event.generation !== undefined) fields.generation = event.generation;
  if (event.scrollTop !== undefined) fields["scrollTop"] = roundPx(event.scrollTop);
  if (event.scrollHeight !== undefined) fields.scrollHeight = roundPx(event.scrollHeight);
  if (event.clientHeight !== undefined) fields.clientHeight = roundPx(event.clientHeight);
  if (event.bottomDistance !== undefined) fields.bottomDistance = roundPx(event.bottomDistance);
  if (event.prevScrollHeight !== undefined) fields.prevScrollHeight = roundPx(event.prevScrollHeight);
  if (event.heightDelta !== undefined) fields.heightDelta = roundPx(event.heightDelta);
  if (event.smoothEnabled !== undefined) fields.smoothEnabled = event.smoothEnabled;
  if (event.smoothAnimating !== undefined) fields.smoothAnimating = event.smoothAnimating;
  if (event.smoothTarget !== undefined) fields.smoothTarget = event.smoothTarget == null ? null : roundPx(event.smoothTarget);
  if (event.lastTailFloor !== undefined) fields.lastTailFloor = event.lastTailFloor == null ? null : roundPx(event.lastTailFloor);
  if (event.outcome !== undefined) fields.outcome = event.outcome;
  if (event.owner !== undefined) fields.owner = event.owner;
  if (event.deltaY !== undefined) fields.deltaY = roundPx(event.deltaY);
  if (event.direction !== undefined) fields.direction = event.direction;
  if (event.wasAnimating !== undefined) fields.wasAnimating = event.wasAnimating;
  if (event.cancelledTarget !== undefined) fields.cancelledTarget = event.cancelledTarget == null ? null : roundPx(event.cancelledTarget);
  if (event.userGesture !== undefined) fields.userGesture = event.userGesture;
  if (event.prevIntent !== undefined) fields.prevIntent = event.prevIntent;
  if (event.nextIntent !== undefined) fields.nextIntent = event.nextIntent;
  if (event.prevAtBottom !== undefined) fields.prevAtBottom = event.prevAtBottom;
  if (event.nextAtBottom !== undefined) fields.nextAtBottom = event.nextAtBottom;
  if (event.measuredAtBottom !== undefined) fields.measuredAtBottom = event.measuredAtBottom;
  if (event.displaced !== undefined) fields.displaced = event.displaced;
  if (event.reflowed !== undefined) fields.reflowed = event.reflowed;
  if (event.wheelIntentFresh !== undefined) fields.wheelIntentFresh = event.wheelIntentFresh;
  if (event.witnessed !== undefined) fields.witnessed = event.witnessed;
  if (event.bounceKind !== undefined) fields.bounceKind = event.bounceKind;
  if (event.winner !== undefined) fields.winner = event.winner;
  if (event.timelineSummary !== undefined) fields.timelineSummary = event.timelineSummary;
  return fields;
}

export class ScrollBounceTracer {
  private readonly now: () => number;
  private readonly ringCapacity: number;
  private readonly transitionThrottleMs: number;
  private readonly bounceCooldownMs: number;
  private readonly recentRaceWindowMs: number;
  private readonly reportLog: (feature: string, message: string, detail?: string, level?: "info" | "warn" | "error") => void;
  private readonly recordDiagnostic: (type: string, fields: Record<string, unknown>) => void;

  private seq = 0;
  private generation = 0;
  private ring: ScrollTraceEvent[] = [];

  // Pure observation state for detecting height deltas & bounce races (never alters scroll behavior).
  private lastScrollHeight: number | null = null;
  private lastTailReachedAt: number | null = null;
  private lastHeightGrowthAt: number | null = null;
  private lastDownwardWheelAt: number | null = null;
  private lastUpwardWheelAt: number | null = null;
  private consecutiveSmoothPending = 0;
  private smoothPendingStartGap: number | null = null;
  private smoothPendingStartTop: number | null = null;

  // Throttle buckets for desktop.log IPC protection.
  private readonly throttleState = new Map<string, { lastLoggedAt: number; suppressed: number }>();

  constructor(options: ScrollBounceTracerOptions = {}) {
    this.now = options.now ?? (() => Date.now());
    this.ringCapacity = Math.max(4, options.ringCapacity ?? DEFAULT_RING_CAPACITY);
    this.transitionThrottleMs = Math.max(0, options.transitionThrottleMs ?? DEFAULT_TRANSITION_THROTTLE_MS);
    this.bounceCooldownMs = Math.max(0, options.bounceCooldownMs ?? DEFAULT_BOUNCE_COOLDOWN_MS);
    this.recentRaceWindowMs = Math.max(100, options.recentRaceWindowMs ?? DEFAULT_RECENT_RACE_WINDOW_MS);
    this.reportLog = options.reportLog ?? reportFrontendLog;
    this.recordDiagnostic = options.recordDiagnostic ?? recordTranscriptScrollDiagnostic;
  }

  resetSurface(generation: number): void {
    this.generation = generation;
    this.ring = [];
    this.lastScrollHeight = null;
    this.lastTailReachedAt = null;
    this.lastHeightGrowthAt = null;
    this.lastDownwardWheelAt = null;
    this.lastUpwardWheelAt = null;
    this.consecutiveSmoothPending = 0;
    this.smoothPendingStartGap = null;
    this.smoothPendingStartTop = null;
  }

  peekEvents(): readonly ScrollTraceEvent[] {
    return this.ring;
  }

  private push(input: Omit<ScrollTraceEvent, "seq" | "t">): ScrollTraceEvent {
    const event: ScrollTraceEvent = {
      ...input,
      seq: ++this.seq,
      t: this.now(),
      generation: input.generation ?? this.generation,
    };
    this.ring.push(event);
    if (this.ring.length > this.ringCapacity) {
      this.ring.splice(0, this.ring.length - this.ringCapacity);
    }
    this.recordDiagnostic(event.kind, toDiagnosticFields(event));
    return event;
  }

  private logThrottled(
    bucketKey: string,
    cooldownMs: number,
    message: string,
    event: ScrollTraceEvent,
    level: "info" | "warn",
  ): void {
    const now = event.t;
    const state = this.throttleState.get(bucketKey);
    if (state && now - state.lastLoggedAt < cooldownMs) {
      state.suppressed += 1;
      return;
    }
    const suppressed = state?.suppressed ?? 0;
    this.throttleState.set(bucketKey, { lastLoggedAt: now, suppressed: 0 });
    this.reportLog("scroll-follow", message, formatDetailFields(event, suppressed), level);
  }

  private isRecent(timestamp: number | null, now: number): boolean {
    return timestamp !== null && now - timestamp <= this.recentRaceWindowMs;
  }

  /**
   * Observe scroller geometry and emit `stream-height-change` whenever
   * `scrollHeight` changes. Pure scalar compare, zero layout reads.
   */
  observeHeight(
    geometry: ScrollGeometrySample | null | undefined,
    source: string,
    context: {
      generation?: number;
      intent?: "tail" | "reader";
      userGesture?: boolean;
      smoothEnabled?: boolean;
      smoothAnimating?: boolean;
      smoothTarget?: number | null;
      lastTailFloor?: number | null;
    } = {},
  ): boolean {
    if (!geometry) return false;
    if (![geometry.scrollTop, geometry.scrollHeight, geometry.clientHeight].every(Number.isFinite)) return false;
    const gap = bottomGapOf(geometry);
    const now = this.now();
    if (gap !== undefined && gap <= BOTTOM_TOLERANCE_PX) {
      this.lastTailReachedAt = now;
    }
    const prev = this.lastScrollHeight;
    if (prev === null) {
      this.lastScrollHeight = geometry.scrollHeight;
      return false;
    }
    const delta = geometry.scrollHeight - prev;
    if (Math.abs(delta) <= 0.5) return false;
    this.lastScrollHeight = geometry.scrollHeight;
    if (delta > 0) this.lastHeightGrowthAt = now;
    this.push({
      kind: "stream-height-change",
      source,
      generation: context.generation,
      prevScrollHeight: prev,
      scrollHeight: geometry.scrollHeight,
      heightDelta: delta,
      scrollTop: geometry.scrollTop,
      clientHeight: geometry.clientHeight,
      bottomDistance: gap,
      nextIntent: context.intent,
      userGesture: context.userGesture,
      smoothEnabled: context.smoothEnabled,
      smoothAnimating: context.smoothAnimating,
      smoothTarget: context.smoothTarget,
      lastTailFloor: context.lastTailFloor,
    });
    return true;
  }

  /** Record an automatic tail-follow trigger, settlement, or skip/rejection. */
  recordAutoFollow(input: {
    source: string;
    outcome: string;
    owner?: string;
    generation?: number;
    geometry?: ScrollGeometrySample | null;
    smoothEnabled?: boolean;
    smoothAnimating?: boolean;
    smoothTarget?: number | null;
    lastTailFloor?: number | null;
    intent?: "tail" | "reader";
    userGesture?: boolean;
  }): void {
    const gap = bottomGapOf(input.geometry);
    const now = this.now();
    if (
      input.outcome === "accepted"
      || input.outcome === "no-op"
      || input.outcome === "smooth-follow"
      || input.outcome === "smooth-settled"
      || input.outcome === "near-bottom-instant"
      || input.outcome === "reduced-motion-instant"
    ) {
      this.lastTailReachedAt = now;
      if (input.outcome !== "smooth-follow") {
        this.consecutiveSmoothPending = 0;
        this.smoothPendingStartGap = null;
        this.smoothPendingStartTop = null;
      }
    }
    const ev = this.push({
      kind: "auto-follow-trigger",
      source: input.source,
      outcome: input.outcome,
      owner: input.owner,
      generation: input.generation,
      scrollTop: input.geometry?.scrollTop,
      scrollHeight: input.geometry?.scrollHeight,
      clientHeight: input.geometry?.clientHeight,
      bottomDistance: gap,
      smoothEnabled: input.smoothEnabled,
      smoothAnimating: input.smoothAnimating,
      smoothTarget: input.smoothTarget,
      lastTailFloor: input.lastTailFloor,
      nextIntent: input.intent,
      userGesture: input.userGesture,
    });

    // Detect smooth-pending stall: outstanding target gate keeps deferring while
    // scrollTop fails to advance and bottomDistance keeps growing.
    if (input.outcome === "smooth-follow-pending" && gap !== undefined && input.geometry) {
      if (this.consecutiveSmoothPending === 0) {
        this.smoothPendingStartGap = gap;
        this.smoothPendingStartTop = input.geometry.scrollTop;
      }
      this.consecutiveSmoothPending += 1;
      const gapGrowth = this.smoothPendingStartGap !== null ? gap - this.smoothPendingStartGap : 0;
      const topAdvance = this.smoothPendingStartTop !== null ? input.geometry.scrollTop - this.smoothPendingStartTop : 0;
      if (
        this.consecutiveSmoothPending >= SMOOTH_PENDING_STALL_COUNT
        && gapGrowth >= SMOOTH_PENDING_STALL_GROWTH_PX
        && topAdvance <= BOTTOM_TOLERANCE_PX
      ) {
        this.emitBounce({
          bounceKind: "smooth-pending-stall",
          source: input.source,
          winner: "smooth-outstanding-gate",
          generation: ev.generation,
          geometry: input.geometry,
          smoothEnabled: input.smoothEnabled,
          smoothAnimating: input.smoothAnimating,
          smoothTarget: input.smoothTarget,
          lastTailFloor: input.lastTailFloor,
          nextIntent: input.intent,
          userGesture: input.userGesture,
          outcome: `pending-x${this.consecutiveSmoothPending}`,
        });
      }
    } else if (input.outcome === "smooth-settled" || input.outcome === "accepted") {
      this.consecutiveSmoothPending = 0;
      this.smoothPendingStartGap = null;
      this.smoothPendingStartTop = null;
    }
  }

  /** Record a non-tail imperative write and detect unexpected upward pullback. */
  recordNonTailWrite(input: {
    source: string;
    owner: string;
    outcome: string;
    beforeTop: number;
    acceptedTop: number;
    geometry: ScrollGeometrySample;
    intent?: "tail" | "reader";
    generation?: number;
    smoothAnimating?: boolean;
    smoothTarget?: number | null;
    lastTailFloor?: number | null;
  }): void {
    const now = this.now();
    const pullback = input.beforeTop - input.acceptedTop;
    const gap = bottomGapOf(input.geometry) ?? 0;
    const isStructuralPullbackOwner =
      input.owner === "restore"
      || input.owner === "composer-resize"
      || input.owner === "display-change";
    if (!isStructuralPullbackOwner) return;
    const upwardRecent = this.isRecent(this.lastUpwardWheelAt, now);
    const tailRecent = this.isRecent(this.lastTailReachedAt, now);
    if (!upwardRecent && tailRecent && (pullback > PULLBACK_MIN_PX || gap > BOTTOM_TOLERANCE_PX)) {
      this.emitBounce({
        bounceKind: "non-tail-write-pullback",
        source: input.source,
        winner: `writer:${input.owner}`,
        owner: input.owner,
        outcome: input.outcome,
        generation: input.generation,
        geometry: input.geometry,
        nextIntent: input.intent,
        smoothAnimating: input.smoothAnimating,
        smoothTarget: input.smoothTarget,
        lastTailFloor: input.lastTailFloor,
      });
    }
  }

  /** Record a user scroll/gesture interrupt (wheel, gesture-begin/end, smooth cancel). */
  recordUserInterrupt(input: {
    source: string;
    generation?: number;
    geometry?: ScrollGeometrySample | null;
    deltaY?: number;
    wasAnimating?: boolean;
    cancelledTarget?: number | null;
    smoothEnabled?: boolean;
    userGesture?: boolean;
    intent?: "tail" | "reader";
    outcome?: string;
    lastTailFloor?: number | null;
  }): void {
    const now = this.now();
    const direction: "up" | "down" | "none" =
      input.deltaY === undefined || input.deltaY === 0
        ? "none"
        : input.deltaY < 0 ? "up" : "down";
    if (direction === "up") this.lastUpwardWheelAt = now;
    else if (direction === "down") this.lastDownwardWheelAt = now;
    if (input.wasAnimating) {
      this.consecutiveSmoothPending = 0;
      this.smoothPendingStartGap = null;
      this.smoothPendingStartTop = null;
    }
    const gap = bottomGapOf(input.geometry);
    const ev = this.push({
      kind: "user-scroll-interrupt",
      source: input.source,
      generation: input.generation,
      scrollTop: input.geometry?.scrollTop,
      scrollHeight: input.geometry?.scrollHeight,
      clientHeight: input.geometry?.clientHeight,
      bottomDistance: gap,
      deltaY: input.deltaY,
      direction,
      wasAnimating: input.wasAnimating,
      cancelledTarget: input.cancelledTarget,
      smoothEnabled: input.smoothEnabled,
      userGesture: input.userGesture,
      nextIntent: input.intent,
      outcome: input.outcome,
      lastTailFloor: input.lastTailFloor,
    });
    this.logThrottled(
      `interrupt:${input.source}:${direction}:${input.wasAnimating ? 1 : 0}`,
      this.transitionThrottleMs,
      "user scroll interrupt",
      ev,
      "info",
    );

    // Downward wheel cancelling an in-flight smooth tail-follow animation pins
    // the viewport mid-flight away from the floor.
    if (
      direction === "down"
      && input.wasAnimating === true
      && gap !== undefined
      && gap > BOTTOM_TOLERANCE_PX
    ) {
      this.emitBounce({
        bounceKind: "downward-wheel-interrupt-stall",
        source: input.source,
        winner: "downward-wheel-interrupt",
        generation: ev.generation,
        geometry: input.geometry,
        deltaY: input.deltaY,
        direction,
        wasAnimating: true,
        cancelledTarget: input.cancelledTarget,
        smoothEnabled: input.smoothEnabled,
        userGesture: input.userGesture,
        nextIntent: input.intent,
        lastTailFloor: input.lastTailFloor,
      });
    }
  }

  /** Record a flip in kernel intent (`tail` <-> `reader`) or `atBottom` verdict. */
  recordAtBottomFlip(input: {
    source: string;
    generation?: number;
    geometry?: ScrollGeometrySample | null;
    prevIntent?: "tail" | "reader";
    nextIntent?: "tail" | "reader";
    prevAtBottom?: boolean;
    nextAtBottom?: boolean;
    measuredAtBottom?: boolean;
    displaced?: boolean;
    reflowed?: boolean;
    wheelIntentFresh?: boolean;
    witnessed?: boolean;
    userGesture?: boolean;
    smoothEnabled?: boolean;
    smoothAnimating?: boolean;
    smoothTarget?: number | null;
    lastTailFloor?: number | null;
    outcome?: string;
  }): void {
    const now = this.now();
    const gap = bottomGapOf(input.geometry);
    if (input.nextAtBottom === true || input.nextIntent === "tail") {
      if (gap === undefined || gap <= BOTTOM_TOLERANCE_PX) this.lastTailReachedAt = now;
    }
    const ev = this.push({
      kind: "at-bottom-flip",
      source: input.source,
      generation: input.generation,
      scrollTop: input.geometry?.scrollTop,
      scrollHeight: input.geometry?.scrollHeight,
      clientHeight: input.geometry?.clientHeight,
      bottomDistance: gap,
      prevIntent: input.prevIntent,
      nextIntent: input.nextIntent,
      prevAtBottom: input.prevAtBottom,
      nextAtBottom: input.nextAtBottom,
      measuredAtBottom: input.measuredAtBottom,
      displaced: input.displaced,
      reflowed: input.reflowed,
      wheelIntentFresh: input.wheelIntentFresh,
      witnessed: input.witnessed,
      userGesture: input.userGesture,
      smoothEnabled: input.smoothEnabled,
      smoothAnimating: input.smoothAnimating,
      smoothTarget: input.smoothTarget,
      lastTailFloor: input.lastTailFloor,
      outcome: input.outcome,
    });
    this.logThrottled(
      `flip:${input.source}:${input.prevIntent ?? ""}->${input.nextIntent ?? ""}:${input.prevAtBottom ?? ""}->${input.nextAtBottom ?? ""}`,
      this.transitionThrottleMs,
      "at-bottom verdict flipped",
      ev,
      "info",
    );

    const upwardRecent = this.isRecent(this.lastUpwardWheelAt, now);
    const downwardRecent = this.isRecent(this.lastDownwardWheelAt, now);
    const growthRecent = this.isRecent(this.lastHeightGrowthAt, now);
    const tailRecent = this.isRecent(this.lastTailReachedAt, now);

    // Case 1: tail -> reader demotion while streaming grew height without a fresh upward wheel.
    if (input.prevIntent === "tail" && input.nextIntent === "reader") {
      if ((growthRecent || tailRecent) && (!upwardRecent || downwardRecent || input.displaced === false)) {
        const winner =
          input.source.startsWith("kernel.begin:")
            ? `transaction:${input.source.slice("kernel.begin:".length)}`
            : input.displaced === false
              ? "stream-height-growth-no-displacement"
              : input.userGesture && downwardRecent
                ? "stream-height-growth+downward-gesture-lease"
                : input.userGesture
                  ? "stream-height-growth+gesture-lease"
                  : "stream-height-growth+scroll-observation";
        this.emitBounce({
          bounceKind: "tail-demoted-after-growth",
          source: input.source,
          winner,
          generation: ev.generation,
          geometry: input.geometry,
          prevIntent: input.prevIntent,
          nextIntent: input.nextIntent,
          prevAtBottom: input.prevAtBottom,
          nextAtBottom: input.nextAtBottom,
          measuredAtBottom: input.measuredAtBottom,
          displaced: input.displaced,
          reflowed: input.reflowed,
          userGesture: input.userGesture,
          smoothEnabled: input.smoothEnabled,
          smoothAnimating: input.smoothAnimating,
          smoothTarget: input.smoothTarget,
          lastTailFloor: input.lastTailFloor,
        });
        return;
      }
    }

    // Case 2: pre-reflow facts or reasoning follow lost atBottom right after tail/growth without upward wheel.
    if (
      input.prevAtBottom === true
      && input.nextAtBottom === false
      && input.witnessed !== true
      && (growthRecent || tailRecent)
      && !upwardRecent
    ) {
      const winner = input.source.startsWith("reasoning.")
        ? "reasoning-height-growth"
        : input.source === "hook.pre-reflow"
          ? "follow-lag-unwitnessed"
          : "stream-height-growth";
      this.emitBounce({
        bounceKind: "at-bottom-lost-after-follow",
        source: input.source,
        winner,
        generation: ev.generation,
        geometry: input.geometry,
        prevIntent: input.prevIntent,
        nextIntent: input.nextIntent,
        prevAtBottom: input.prevAtBottom,
        nextAtBottom: input.nextAtBottom,
        measuredAtBottom: input.measuredAtBottom,
        witnessed: input.witnessed,
        userGesture: input.userGesture,
        smoothEnabled: input.smoothEnabled,
        smoothAnimating: input.smoothAnimating,
        smoothTarget: input.smoothTarget,
        lastTailFloor: input.lastTailFloor,
      });
    }
  }

  private emitBounce(input: {
    bounceKind: ScrollBounceKind;
    source: string;
    winner: string;
    generation?: number;
    geometry?: ScrollGeometrySample | null;
    owner?: string;
    outcome?: string;
    deltaY?: number;
    direction?: "up" | "down" | "none";
    wasAnimating?: boolean;
    cancelledTarget?: number | null;
    prevIntent?: "tail" | "reader";
    nextIntent?: "tail" | "reader";
    prevAtBottom?: boolean;
    nextAtBottom?: boolean;
    measuredAtBottom?: boolean;
    displaced?: boolean;
    reflowed?: boolean;
    witnessed?: boolean;
    userGesture?: boolean;
    smoothEnabled?: boolean;
    smoothAnimating?: boolean;
    smoothTarget?: number | null;
    lastTailFloor?: number | null;
  }): void {
    const timelineSummary = formatScrollTraceTimeline(this.ring, TIMELINE_DUMP_LIMIT);
    const ev = this.push({
      kind: "bounce-detected",
      source: input.source,
      bounceKind: input.bounceKind,
      winner: input.winner,
      generation: input.generation,
      scrollTop: input.geometry?.scrollTop,
      scrollHeight: input.geometry?.scrollHeight,
      clientHeight: input.geometry?.clientHeight,
      bottomDistance: bottomGapOf(input.geometry),
      owner: input.owner,
      outcome: input.outcome,
      deltaY: input.deltaY,
      direction: input.direction,
      wasAnimating: input.wasAnimating,
      cancelledTarget: input.cancelledTarget,
      prevIntent: input.prevIntent,
      nextIntent: input.nextIntent,
      prevAtBottom: input.prevAtBottom,
      nextAtBottom: input.nextAtBottom,
      measuredAtBottom: input.measuredAtBottom,
      displaced: input.displaced,
      reflowed: input.reflowed,
      witnessed: input.witnessed,
      userGesture: input.userGesture,
      smoothEnabled: input.smoothEnabled,
      smoothAnimating: input.smoothAnimating,
      smoothTarget: input.smoothTarget,
      lastTailFloor: input.lastTailFloor,
      timelineSummary,
    });
    this.logThrottled(
      `bounce:${input.bounceKind}`,
      this.bounceCooldownMs,
      "scroll bounce detected",
      ev,
      "warn",
    );
  }
}

export function createScrollBounceTracer(options?: ScrollBounceTracerOptions): ScrollBounceTracer {
  return new ScrollBounceTracer(options);
}
