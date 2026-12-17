import type { ScrollBounceTracer } from "./scrollBounceTrace";

export type ViewportIntent = "tail" | "reader";

export type LogicalAnchor =
  | { kind: "tail" }
  | { kind: "block"; blockKey: string; offsetPx: number };

export type ScrollTransactionKind =
  | "jump"
  | "restore"
  | "prepend"
  | "display-change"
  | "selection"
  | "composer-resize"
  | "tail-sync";

export type ScrollTransaction = {
  id: number;
  generation: number;
  geometryRevision: number;
  kind: ScrollTransactionKind;
  status: "active" | "committed" | "cancelled" | "expired";
};

export type TranscriptScrollOwner =
  | "tail-follow"
  | "question-jump"
  | "restore"
  | "history-prepend"
  | "display-change"
  | "selection-edge-scroll"
  | "composer-resize"
  | "custom-scrollbar"
  | "nested-scroll"
  | "block-window-prepend";

export type TranscriptScrollMode = "tail-follow" | "manual" | "selection" | "restoring";

export type TranscriptViewportGeometry = {
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
};

export type TranscriptVisibleBlock = {
  key: string;
  top: number;
  bottom: number;
};

export type TranscriptViewportSnapshot = TranscriptViewportGeometry & {
  visibleBlocks: readonly TranscriptVisibleBlock[];
};

export type TranscriptWriteRequest = {
  session: string;
  generation: number;
  transactionId: number;
  geometryRevision: number;
  owner: TranscriptScrollOwner;
  intent: ViewportIntent;
  offset: number;
  /** tl2287: this tail-class write is a surface-restore landing (the tab
   * switch-back bottom positioning of the tl1187/tl1204 restore protocol) and
   * must position INSTANTLY. The smooth follow layer (tl1165) exists for the
   * streaming follow steady state; animating a restore landing is the visible
   * "scrolls from mid-transcript down to the bottom" artifact of
   * desktop.log 20261216 seq=334 (moved=4401 anim=1). The kernel arms this
   * flag for exactly one write (tailLandingPending) so the streaming follow
   * semantics are untouched from the second write on. Everything else
   * (anchors, prepends, jumps, reader edges — and any pre-tl2287 request
   * shape) leaves the field absent. */
  landing?: boolean;
};

export type TranscriptWriteResult = {
  accepted: boolean;
  offset: number;
  reason?: string;
  changed?: boolean;
};

export type TranscriptKernelClock = {
  now: () => number;
  requestAnimationFrame: (callback: FrameRequestCallback) => number;
  cancelAnimationFrame: (handle: number) => void;
  setTimeout: (callback: () => void, delay: number) => ReturnType<typeof setTimeout>;
  clearTimeout: (handle: ReturnType<typeof setTimeout>) => void;
};

export type TranscriptKernelEvent = {
  session: string;
  generation: number;
  transaction: number;
  owner?: TranscriptScrollOwner;
  intent: ViewportIntent;
  geometryRevision: number;
  requestedOffset?: number;
  acceptedOffset?: number;
  outcome: string;
};

type ActiveTransaction = {
  settleFrame?: number;
  listeners?: Set<() => void>;
  transaction: ScrollTransaction;
  anchor: LogicalAnchor;
  /** Task 931: passive corrections (the streaming anchor-restore path) face
   * the drift gate on their FIRST alignment too; explicit intents do not. */
  passive: boolean;
  /** tl 1699r2: the compensation target was rebuilt from a FRESH line-level
   * capture of the reader's pre-rewrap first line (a DOM Range over the exact
   * text the viewport top was cutting). Such a target can never name content
   * the reader left long ago — it is the line they are looking at — so the
   * 753 drift gate's "stale restore" verdict does not apply to it and the
   * first-line keep-alive write goes through even when the rewrap's content
   * shift exceeds the gate threshold. A block-level fallback target (Range
   * unavailable / node detached) does NOT carry the flag and stays gated
   * (tl 1255 leg E semantics byte-for-byte). */
  freshFirstLine: boolean;
  correctionRevision: number;
  retryUsed: boolean;
  timeout: ReturnType<typeof setTimeout>;
};

type DeferredStructuralTransaction = {
  generation: number;
  kind: "restore" | "prepend" | "display-change" | "composer-resize";
  passive: boolean;
  /** tl 1699r2: carried through a gesture deferral so the resumed width
   * compensation keeps the fresh-line gate exemption it was opened with. */
  freshFirstLine: boolean;
};

const TRANSACTION_TTL_MS = 1_000;
// tl 1204: exported as the single source of truth for "counts as at the
// bottom". Every reader (kernel verdict, hook isAtBottom, diagnostics panels)
// must derive from this constant - a second copy of the formula is exactly the
// "anchor semantics set in the render layer" failure mode this ticket removes.
export const TRANSCRIPT_BOTTOM_THRESHOLD_PX = 4;
const BOTTOM_THRESHOLD_PX = TRANSCRIPT_BOTTOM_THRESHOLD_PX;
// tl 1740: how long a real upward wheel input stays usable as reader-intent
// evidence inside a width-reflow window. The wheel's smooth momentum keeps
// producing scroll events for roughly the same span the native gesture lease
// covers (the hook's NATIVE_GESTURE_IDLE_MS), so the evidence window rides the
// same lifetime — one span, one semantic ("the wheel input is still the live
// stream").
const WHEEL_INTENT_WINDOW_MS = 320;
// Task 753 (root cause 2): an anchored restore that would move the viewport
// further than this (or one viewport height, whichever is larger) is a yank,
// not a correction - the reader's anchored block drifted (large collapse or
// expansion above/at the anchor) and re-applying the stale anchor teleports
// the view back to e.g. the last user message.
const ANCHOR_DRIFT_MIN_PX = 320;
// tl 2131 (20261216 wave): how far off the measured floor still counts as
// "parked at the streaming edge" for the restore-entry bottom-park guard.
// The reader reaches the floor by their own wheel, then streaming growth
// drifts the measured gap past BOTTOM_THRESHOLD_PX (20261216 desktop.log:
// arrival gap=0 at 18:00:01, correction-time gap≈50 by 18:00:09; the chunk
// deltas in the same log are +49/+50/+78/+90px) — the strict pinned verdict
// and the writer witnesses (tailFloor/tailDeliveryTop are from a follow era
// that ended when the reader took over) all read "not at the bottom", and a
// passive restore then re-applies a stale anchor over their parked position
// (the -396.5px pull of seq=298). This tolerance bounds that band: above the
// observed per-chunk drift with headroom, far below a genuine reading
// standstill (≥ half a viewport) and below ANCHOR_DRIFT_MIN_PX. An absolute
// constant on purpose: the drift is content growth (text lines), not
// viewport-relative, so a viewport fraction would vary the band with window
// size while the phenomenon does not.
export const TRANSCRIPT_BOTTOM_PARK_TOLERANCE_PX = 96;
const BOTTOM_PARK_TOLERANCE_PX = TRANSCRIPT_BOTTOM_PARK_TOLERANCE_PX;

/** Task 753: current viewport facts for the anchor-drift guard in
 * correctAnchor. Absent - the correction keeps its pre-753 behavior. */
export type AnchorCorrectionViewport = {
  scrollTop: number;
  clientHeight: number;
  visibleBlocks: readonly TranscriptVisibleBlock[];
  /** tl2017 (A leg): the scroller's scrollHeight at correction time. Present
   * whenever the caller holds a full geometry sample (the settle pass does);
   * enables the measured sticky-bottom verdict below. */
  scrollHeight?: number;
  /** tl2017 (A leg): the writer's most recent tail-follow floor (tl1776
   * witness input). A viewport still sitting on it while the measured verdict
   * is not-at-bottom is follow-lag, not reader travel — the sticky-bottom
   * predicate's second leg. */
  tailFloor?: number | null;
  /** tl 1776c: the smooth follow layer's outstanding-target verdict (the
   * second witness leg of atBottomForFacts). Present whenever the caller
   * holds the writer's live state (the settle pass does). */
  smoothFollowPending?: boolean;
  /** tl 2131: the scrollTop the writer's tail-class motion last delivered
   * (TranscriptViewportWriter.lastTailDeliveryTop). A viewport still sitting
   * where the writer put it is writer-owned position even when the floor has
   * grown past it — the streaming reader-gap guard's extra leg. */
  tailDeliveryTop?: number | null;
};

function defaultClock(): TranscriptKernelClock {
  return {
    now: () => Date.now(),
    requestAnimationFrame: (callback) => requestAnimationFrame(callback),
    cancelAnimationFrame: (handle) => cancelAnimationFrame(handle),
    setTimeout: (callback, delay) => setTimeout(callback, delay),
    clearTimeout: (handle) => clearTimeout(handle),
  };
}

function transactionPriority(kind: ScrollTransactionKind): number {
  switch (kind) {
    case "selection": return 5;
    case "jump": return 4;
    case "restore":
    case "prepend":
    case "display-change":
    case "composer-resize": return 3;
    case "tail-sync": return 1;
  }
}

/** tl 2131: the block anchor naming the first visible line of `snapshot`
 * (the reader-anchor formula capture() has always used for a reader intent).
 * Extracted so the streaming reader-gap guard can demote a stale tail belief
 * with the SAME anchor semantics instead of a second copy drifting apart.
 * Null when no visible block crosses the viewport top (the caller decides
 * whether that case may demote at all). */
function blockAnchorOf(snapshot: { scrollTop: number; visibleBlocks: readonly TranscriptVisibleBlock[] }): LogicalAnchor | null {
  const first = snapshot.visibleBlocks.find((block) => block.bottom > snapshot.scrollTop + 0.5);
  if (!first) return null;
  return { kind: "block", blockKey: first.key, offsetPx: snapshot.scrollTop - first.top };
}

export class TranscriptKernel {
  private readonly clock: TranscriptKernelClock;
  private readonly emit: (event: TranscriptKernelEvent) => void;
  private readonly trace?: ScrollBounceTracer;
  private write: ((request: TranscriptWriteRequest) => TranscriptWriteResult) | null = null;
  private session = "";
  private generationValue = 0;
  private geometryVersion = 0;
  private transactionSequence = 0;
  private interactionVersion = 0;
  private active: ActiveTransaction | null = null;
  private deferredStructural: DeferredStructuralTransaction | null = null;
  private intentValue: ViewportIntent = "tail";
  private anchorValue: LogicalAnchor = { kind: "tail" };
  private anchors = new Map<string, LogicalAnchor>();
  // tl 1184: the last measured "is the viewport at the bottom" verdict.
  private atBottomValue = true;
  // tl 1184: the scrollTop seen at the previous observation. Intent only ever
  // changes on a REAL displacement; content growth leaves scrollTop untouched
  // and therefore must not touch the verdict.
  private lastScrollTop = -1;
  // tl 1184: per-session snapshot of atBottomValue, written when a surface is
  // switched away from. Why a plain boolean rather than re-deriving it from the
  // stored anchor: while output streams the content keeps growing, so a scroll
  // event landing after the user reached the bottom compares an OLD scrollTop
  // against a NEW scrollHeight and concludes atBottom=false. That demotes the
  // intent to "reader" and stores a block anchor, so switching back parks the
  // view mid-transcript instead of at the bottom. A boolean captured at
  // switch-away time cannot be corrupted by growth that happens afterwards.
  private bottomBySession = new Map<string, boolean>();
  private userGesture = false;
  private tailFrame: number | null = null;
  private anomalyCount = 0;
  private safeModeValue = false;
  private writeTop: number | null = null;
  // tl 1740: the clock timestamp of the last real upward wheel input (see
  // noteWheelScrollUp). Consumed by observeNativeScroll's reflow-scoped branch.
  private wheelScrollUpAt: number | null = null;
  private nativeGestureTimer: ReturnType<typeof setTimeout> | null = null;
  // Task 753: the block this kernel last aligned the viewport to, and the
  // top it had at that moment. Same key + a large top delta at correction
  // time = the anchored block drifted and the stale restore must be refused.
  private alignedAnchor: { key: string; top: number } | null = null;
  // Task 931 (AC8 corner): the block anchor restored by replaceSurface. Its
  // FIRST correction stays exempt from the drift gate even when a later
  // passive restore carries it (the explicit restore may have expired while
  // the block was still unmeasurable). Consumed by the first viewport-present
  // correction for that key, or superseded by real user displacement.
  private surfaceRestoreKey: string | null = null;
  // tl2287: the tail-restore landing is still undelivered. Armed by
  // replaceSurface when the restored anchor is the tail (and by
  // restoreLanding's measured demotion, which reaches the same tail landing
  // from a block snapshot); consumed by exactly ONE accepted tail-class write
  // — that write carries `landing: true` and the writer positions instantly
  // (no smooth follow animation on a tab switch-back). Released by a real
  // reader displacement (the reader owns the viewport now) and by scrollToTail
  // (an explicit bottom request keeps its tl1165 animation). Without this
  // state the switch-back landing rode the streaming follow's smooth path and
  // every tab switch played a visible top-to-bottom animation
  // (desktop.log 20261216: seq=334 moved=4401 anim=1, seq=338 moved=661
  // anim=1 — both on inactive, not-streaming tabs whose content was already
  // at the bottom).
  private tailLandingPendingValue = false;

  constructor(options: { clock?: TranscriptKernelClock; emit?: (event: TranscriptKernelEvent) => void; trace?: ScrollBounceTracer } = {}) {
    this.clock = options.clock ?? defaultClock();
    this.emit = options.emit ?? (() => {});
    this.trace = options.trace;
  }

  get generation(): number { return this.generationValue; }
  get interactionRevision(): number { return this.interactionVersion; }
  get geometryRevision(): number { return this.geometryVersion; }
  get intent(): ViewportIntent { return this.intentValue; }
  get anchor(): LogicalAnchor { return this.anchorValue; }
  // tl 1241: read-only diagnostic access to the conditional snapshot itself.
  // It is deliberately NOT the measured verdict (that is isViewportAtBottom) —
  // the gap between the two is exactly the stale-snapshot family this ticket
  // instruments and fixes.
  get atBottom(): boolean { return this.atBottomValue; }
  get surface(): string { return this.session; }
  /** tl 1241: the bottom verdict captured when `session` was switched away
   * from (the replaceSurface restore input), or undefined if it never was. */
  peekBottomSnapshot(session: string): boolean | undefined { return this.bottomBySession.get(session); }
  /** tl2287: read-only visibility into the one-shot instant-landing arming —
   * true between a tail restore (replaceSurface / measured demotion) and its
   * first accepted tail write (or a reader displacement / scrollToTail).
   * Diagnostics and tests use it to tell a still-pending switch-back landing
   * from the ordinary streaming follow state. */
  get tailLandingPending(): boolean { return this.tailLandingPendingValue; }
  get safeMode(): boolean { return this.safeModeValue; }
  get userGestureActive(): boolean { return this.userGesture; }
  get nativeGestureLeaseActive(): boolean { return this.nativeGestureTimer !== null; }
  get activeTransaction(): ScrollTransaction | null { return this.active?.transaction ?? null; }

  connectWriter(writer: (request: TranscriptWriteRequest) => TranscriptWriteResult): () => void {
    this.write = writer;
    return () => {
      if (this.write === writer) this.write = null;
    };
  }

  detachSurface(): void {
    this.clearNativeGestureLease();
    this.cancelActive("surface-detached");
    this.deferredStructural = null;
    this.alignedAnchor = null;
    this.surfaceRestoreKey = null;
    this.tailLandingPendingValue = false;
    if (this.tailFrame !== null) this.clock.cancelAnimationFrame(this.tailFrame);
    this.tailFrame = null;
    this.generationValue += 1;
    this.userGesture = false;
    this.writeTop = null;
  }

  replaceSurface(session: string): { generation: number; anchor: LogicalAnchor } {
    if (this.session) {
      this.anchors.set(this.session, this.anchorValue);
      // tl 1184: capture the bottom verdict alongside the anchor (the anchor
      // alone can be a growth artifact - see bottomBySession).
      this.bottomBySession.set(this.session, this.atBottomValue);
    }
    this.clearNativeGestureLease();
    this.cancelActive("surface-replaced");
    this.deferredStructural = null;
    if (this.tailFrame !== null) this.clock.cancelAnimationFrame(this.tailFrame);
    this.tailFrame = null;
    this.session = session;
    this.generationValue += 1;
    this.geometryVersion = 0;
    this.userGesture = false;
    this.writeTop = null;
    this.anomalyCount = 0;
    this.safeModeValue = false;
    // A restored anchor has never been aligned against THIS surface's
    // geometry - its first correction is a legitimate restore, not a drift.
    this.alignedAnchor = null;
    // tl 1184: if the surface was parked at the bottom when it was switched
    // away from, restore "follow the tail" unconditionally. A block anchor in
    // that case is an artifact of streaming growth, not a deliberate reader
    // position, so honouring it would drop the user mid-transcript on every
    // tab switch made while output streams.
    const storedAnchor = this.anchors.get(session) ?? { kind: "tail" };
    if (this.bottomBySession.get(session) === true) {
      this.anchorValue = { kind: "tail" };
      this.intentValue = "tail";
      this.atBottomValue = true;
    } else {
      this.anchorValue = storedAnchor;
      this.intentValue = storedAnchor.kind === "tail" ? "tail" : "reader";
      // tl 1184b: derive the bottom verdict from the restored anchor. Without
      // this the field keeps the PREVIOUS surface's value (lastScrollTop is a
      // single global, so a neighbouring session's bottom state leaks in), and
      // the second tab switch back wrongly believes the reader is parked at the
      // tail -> the view gets yanked to the bottom.
      this.atBottomValue = storedAnchor.kind === "tail";
    }
    // Task 931 (AC8): record the restored block key so its first correction
    // keeps the pre-931 exemption even when it rides a passive restore (the
    // explicit restore transaction may have expired while the block was still
    // unmeasurable). Real displacement supersedes it.
    this.surfaceRestoreKey = this.anchorValue.kind === "block" ? this.anchorValue.blockKey : null;
    // tl2287: a tail restore owes the viewport ONE instant landing write. The
    // tl1187 template positions a restored tail synchronously, but since
    // tl1165 the write itself can be hijacked into a smooth follow animation
    // (writer sees an ordinary tail-class floor request) — the switch-back
    // plays "scroll from mid-transcript to the bottom" instead of being there.
    // Arming here covers both landing routes (the tl1341 deferred discharge
    // and the settleGeometry tail-sync subsidy) with one flag; a block anchor
    // restore (the reader's own position) never arms — its writes were always
    // instant and pulling it to the bottom is exactly what tl1196 forbids.
    this.tailLandingPendingValue = this.anchorValue.kind === "tail";
    return { generation: this.generationValue, anchor: this.anchorValue };
  }

  advanceGeometry(generation = this.generationValue): number {
    if (generation !== this.generationValue) return this.geometryVersion;
    this.geometryVersion += 1;
    return this.geometryVersion;
  }

  capture(snapshot: TranscriptViewportSnapshot): LogicalAnchor {
    if (this.intentValue === "tail") return { kind: "tail" };
    return blockAnchorOf(snapshot) ?? this.anchorValue;
  }

  /** tl 1740: record a real upward wheel input (deltaY < 0) as reader-intent
   * evidence. Called from the hook's native wheel listener. Inside a
   * width-reflow window the scroll observation's scrollTop is polluted by the
   * browser's scroll anchoring (tl 1699 hole 2), so the observation cannot
   * carry intent on its own — but the wheel event itself can: a deltaY < 0 is
   * the reader's own "leave the bottom" signal, produced by the input device,
   * never by the rewrap. The evidence never derives from the polluted
   * scrollTop. */
  noteWheelScrollUp(): void {
    this.wheelScrollUpAt = this.clock.now();
  }

  observeNativeScroll(snapshot: TranscriptViewportSnapshot, options?: { reflowed?: boolean }): boolean {
    const writerTop = this.writeTop;
    if (writerTop !== null && Math.abs(snapshot.scrollTop - writerTop) <= BOTTOM_THRESHOLD_PX) {
      this.writeTop = null;
      return false;
    }
    // Scroll also fires for layout/clamping and delayed writer delivery. Only
    // an input owner can turn that geometry observation into a new intent.
    if (!this.userGesture) return false;
    this.writeTop = null;
    const atBottom = this.isViewportAtBottom(snapshot);
    // tl 1699 (hole 1): a width rewrap moves scrollTop on its own — the
    // browser's scroll anchoring keeps the content under the viewport in place
    // while the lines above it rewrap. A scroll event that lands inside such
    // a rewrap says NOTHING about the reader's intent: the post-rewrap
    // measurement reads "not at the bottom" only because the content above
    // grew. Re-deriving the intent here demotes a tail view to a reader view,
    // and the tail re-pin that follows the rewrap then never runs — the view
    // drifts off the bottom and stops following the output.
    // A reflow-scoped observation therefore keeps the PRE-reflow intent; the
    // width compensation re-applies it (tail → unconditional bottom write).
    // tl 1740: that argument covers only scroll events the reflow ITSELF
    // produced. A real upward wheel input inside the reflow window is the
    // reader's own intent — with every in-reflow observation suppressed, the
    // intent stayed "tail" while the width compensation re-pinned the bottom
    // every frame, so the user could not leave the bottom for the whole
    // transition (the forced-restart report). An unexpired upward-wheel
    // timestamp (see noteWheelScrollUp) passes the observation through to the
    // ordinary derivation below.
    let wheelIntentFresh: boolean | undefined;
    if (options?.reflowed === true) {
      this.lastScrollTop = snapshot.scrollTop;
      // tl 1740: record WHY the reflow-scoped branch took (or waived) the
      // suppression, so a field report can tell a real reader gesture from an
      // anchoring shift without a reproduction session.
      wheelIntentFresh = this.wheelScrollUpAt !== null
        && this.clock.now() - this.wheelScrollUpAt <= WHEEL_INTENT_WINDOW_MS;
      const reflowSuppressed = !wheelIntentFresh;
      this.emit({
        session: this.session,
        generation: this.generationValue,
        transaction: this.active?.transaction.id ?? 0,
        intent: this.intentValue,
        geometryRevision: this.geometryVersion,
        outcome: reflowSuppressed ? "reflow-suppressed" : "reflow-wheel-intent",
      });
      if (reflowSuppressed) return false;
    }
    // tl 1184: a reader who stays put while output streams keeps the SAME
    // scrollTop while scrollHeight grows - the naive atBottom above then flips
    // to false even though the user never moved. Only a real scrollTop change
    // expresses user intent, so gate the verdict on displacement; otherwise
    // streaming silently corrupts "was at the bottom" and the next tab switch
    // restores a stale block anchor instead of the tail.
    const prevIntent = this.intentValue;
    const prevAtBottom = this.atBottomValue;
    const displaced = snapshot.scrollTop !== this.lastScrollTop;
    if (displaced) {
      this.lastScrollTop = snapshot.scrollTop;
      this.atBottomValue = atBottom;
      // tl2287: a real reader displacement supersedes the pending landing —
      // the reader took the viewport before the restore write landed, so the
      // next tail write belongs to the ordinary follow semantics (and a
      // reader intent issues no tail write at all). Programmatic writes never
      // reach this branch: writeTop absorbs their scroll echoes above.
      this.tailLandingPendingValue = false;
    }
    this.intentValue = atBottom ? "tail" : "reader";
    this.anchorValue = this.intentValue === "tail" ? { kind: "tail" } : this.capture(snapshot);
    this.anchors.set(this.session, this.anchorValue);
    // Task 931: real displacement supersedes any pending surface-restore
    // exemption — the reader has moved, the restored key is no longer special.
    this.surfaceRestoreKey = null;
    if (prevIntent !== this.intentValue || prevAtBottom !== this.atBottomValue) {
      this.trace?.recordAtBottomFlip({
        source: "kernel.observe-scroll",
        generation: this.generationValue,
        geometry: snapshot,
        prevIntent,
        nextIntent: this.intentValue,
        prevAtBottom,
        nextAtBottom: this.atBottomValue,
        measuredAtBottom: atBottom,
        displaced,
        reflowed: options?.reflowed === true,
        wheelIntentFresh,
        userGesture: this.userGesture,
      });
    }
    return true;
  }

  /** tl 1204: the authoritative "is this viewport at the bottom" verdict.
   * The same formula used to live in the hook's render-time isAtBottom and in
   * two diagnostics sites — four places that could (and did) disagree with the
   * kernel's own verdict. This method is the one copy. */
  isViewportAtBottom(snapshot: { scrollTop: number; scrollHeight: number; clientHeight: number }): boolean {
    return snapshot.scrollHeight - snapshot.clientHeight - snapshot.scrollTop <= BOTTOM_THRESHOLD_PX;
  }

  /** tl 1776: the bottom verdict for the width-compensation pre-reflow facts
   * sampler — the measured verdict above, OR the tail-floor witness. While
   * output streams, the follow engine pins the floor once per chunk and the
   * scroll events those writes emit can be delivered after the next chunk
   * already grew scrollHeight: an observation taken there measures a bottom
   * gap that is pure follow-lag, not reader intent (under fast streaming this
   * is the steady state). If such a sample feeds preReflowFacts, the next
   * width compensation reads facts.atBottom=false while this kernel's intent
   * is tail, picks the line/block target, and begin() demotes the tail view
   * to a reader — the viewport snaps back to a captured old position and
   * streaming follow stays dead until the user scrolls by hand (the tl 1776
   * bounce report). The witness: a tail-intent viewport still sitting on the
   * floor the writer last aimed at (within this same tolerance) is IN
   * follow-lag by construction — real reader travel leaves that floor, so
   * tl 1740's momentum semantics are untouched.
   *
   * `lastTailFloor` is the writer's record of the most recent tail-class
   * write (null before the first one / after a surface re-attach); the kernel
   * never writes scroll offsets, so the floor travels in as a parameter and
   * the writer stays the single owner of what was written.
   *
   * tl 1776c: `smoothFollowPending` is the writer's SECOND witness leg — the
   * smooth follow layer (tl 1165) holds an outstanding animation target. The
   * tail-class write path records `tailFloor` for the latest floor BEFORE the
   * outstanding-target gate defers the motion, so under fast streaming the
   * viewport's distance from `lastTailFloor` is the follow-lag itself and the
   * floor witness above can never fire (the transit steady state). An
   * outstanding target while the intent is tail means the writer owns the
   * motion toward the floor: a mid-transit sample is follow-lag, not reader
   * intent. The leg cannot misfire for a reader — every gesture entry
   * interrupts the animation before any reader displacement exists, and a
   * reader intent (this.intentValue === "reader") never reaches the witness.
   * Absent/false keeps the pre-1776c semantics byte-for-byte (the switch-off
   * instant-write path never animates).
   *
   * `witnessed` is true only when the witness CHANGED the verdict (measured
   * not-at-bottom, rescued to at-bottom) — the hook uses it for the
   * tail-floor-witness diagnostic, so a field report can tell a rescued
   * follow-lag sample from a plain measured one. The hook must not re-derive
   * any part of this (tl 1204: one authority, one formula). */
  atBottomForFacts(
    snapshot: { scrollTop: number; scrollHeight: number; clientHeight: number },
    lastTailFloor: number | null,
    smoothFollowPending?: boolean,
  ): { atBottom: boolean; witnessed: boolean } {
    const measured = this.isViewportAtBottom(snapshot);
    if (measured) return { atBottom: true, witnessed: false };
    const witnessed = this.intentValue === "tail"
      && (smoothFollowPending === true
        || (lastTailFloor != null
          && Math.abs(snapshot.scrollTop - lastTailFloor) <= BOTTOM_THRESHOLD_PX));
    return { atBottom: witnessed, witnessed };
  }

  /** tl 1204: the authoritative restore-landing entry — the ONE place that
   * decides how a freshly restored surface is positioned, derived from the
   * authoritative anchor alone. A tail anchor lands on the bottom synchronously
   * (the 1187 template) with scheduleTailSync as the single rAF fallback; a
   * block anchor opens the restore transaction and lands it in the same tick
   * when the caller can supply block geometry (the hydrate-complete frame can,
   * the DOM is mounted by then). Callers — the replaceSurface effect and the
   * hydrate-complete frame — must not re-derive tail/block semantics; asking
   * this method IS the protocol. Returns whether the position was applied
   * synchronously.
   *
   * tl2287 R2: the former tl 1241 `measuredViewport` demotion is REMOVED. It
   * demoted a restored block anchor to the tail whenever the viewport
   * measured at-bottom ("current evidence beats the anchor snapshot"). On the
   * switch-back path that measurement is polluted: the reused scroller still
   * carries the OUTGOING surface's scrollTop, and the browser clamp parks it
   * at the incoming surface's floor whenever the leftover scrollTop exceeds
   * the incoming extent — so "measured at the bottom" described the switch
   * artifact, not the reader's intent for this tab. Demoting on it discarded
   * the stored reading position AND overwrote the per-session anchor with
   * tail, so every later switch-back pulled to the bottom too (tl2287 R2,
   * 包158 返修1053: 未贴底 tab 切过去也自动贴底). R2 semantics: the per-tab
   * memory IS the authority — a bottom-verdict tab restores the tail (its
   * reading position IS the bottom), a reader tab restores its block
   * position, and no post-switch measurement overrides either. The stale
   * verdicts tl1241 covered self-heal through the anchor: a programmatic
   * jump writes anchorValue=tail (scrollToTail), and a content shrink clamps
   * the restored position to the floor naturally. The viewport-artifact
   * forms are pinned red by tl2287-tab-switch-instant-landing.test.tsx P8
   * (hook layer). */
  restoreLanding(blockTop?: (blockKey: string) => number | undefined): boolean {
    if (this.anchorValue.kind === "block") {
      const transaction = this.begin("restore", this.anchorValue);
      if (!transaction) return false;
      return blockTop ? this.correctAnchor(transaction, blockTop) : true;
    }
    const transaction = this.begin("tail-sync", this.anchorValue);
    const landed = transaction ? this.correctAnchor(transaction, () => undefined) : false;
    if (!landed) this.scheduleTailSync();
    return landed;
  }

  beginUserGesture(snapshot: TranscriptViewportSnapshot, owner: "selection" | "native" = "native"): void {
    this.interactionVersion += 1;
    this.clearNativeGestureLease();
    this.cancelTailFrame();
    this.userGesture = true;
    // Task 267 (R1b): a gesture no longer demotes intent/anchor by itself.
    // Every gesture-time write is already gated on this.userGesture alone,
    // and observeNativeScroll re-derives the intent from a REAL displacement —
    // so a non-displacing tap (copy button, expand reasoning, text select)
    // keeps the tail follow alive instead of parking the view on the captured
    // block forever ("point at the bottom, click once, the view stops
    // following and bounces back to the last user message").
    if (owner === "selection") {
      // Selection scrolling still needs a concrete edge anchor. Capture under
      // the CURRENT intent: a tail view stays a tail anchor, a reader keeps
      // its block — either way the gesture itself changes nothing.
      this.anchorValue = this.capture(snapshot);
      this.begin("selection", this.anchorValue);
    } else {
      this.cancelActive("user-gesture");
    }
    this.trace?.recordUserInterrupt({
      source: `kernel.gesture-begin:${owner}`,
      generation: this.generationValue,
      geometry: snapshot,
      userGesture: true,
      intent: this.intentValue,
      outcome: "gesture-started",
    });
  }

  endUserGesture(): ScrollTransaction | null {
    const wasActive = this.userGesture;
    this.clearNativeGestureLease();
    this.userGesture = false;
    if (this.active?.transaction.kind === "selection") this.finish(this.active.transaction.id, "committed", "selection-ended");
    const deferred = this.deferredStructural;
    this.deferredStructural = null;
    let resumed: ScrollTransaction | null = null;
    // Task 931: resume with the CURRENT anchor, not the one frozen at defer
    // time. The user may have kept scrolling through this gesture
    // (observeNativeScroll already advanced anchorValue past the defer point);
    // re-applying the frozen anchor here used to revert the logical anchor and
    // hand the next correction a stale target — a teleport back to where the
    // gesture started instead of where the reader actually is.
    if (deferred && deferred.generation === this.generationValue) {
      resumed = this.begin(deferred.kind, this.anchorValue, { passive: deferred.passive, freshFirstLine: deferred.freshFirstLine });
    }
    // Task 267: tail-sync requests arriving during the gesture were dropped
    // outright (only structural kinds defer), and nothing ever retried them.
    // With the gate open and the view still owning the tail, re-arm the
    // subsidy so streaming growth the gesture swallowed catches up next frame.
    // A reader intent (real upward displacement) is never touched here.
    if (this.intentValue === "tail") this.scheduleTailSync();
    if (wasActive) {
      this.trace?.recordUserInterrupt({
        source: "kernel.gesture-end",
        generation: this.generationValue,
        userGesture: false,
        intent: this.intentValue,
        outcome: resumed ? `resumed:${resumed.kind}` : "gesture-ended",
      });
    }
    return resumed;
  }

  renewNativeGesture(
    snapshot: TranscriptViewportSnapshot,
    idleMs: number,
    onEnd: (resumed: ScrollTransaction | null) => void,
  ): void {
    this.clearNativeGestureLease();
    if (!this.userGesture) this.beginUserGesture(snapshot, "native");
    const generation = this.generationValue;
    const timer = this.clock.setTimeout(() => {
      if (generation !== this.generationValue || this.nativeGestureTimer !== timer) return;
      this.nativeGestureTimer = null;
      onEnd(this.endUserGesture());
    }, Math.max(0, idleMs));
    this.nativeGestureTimer = timer;
  }

  afterCurrentGenerationPaint(callback: () => void): () => void {
    const generation = this.generationValue;
    let cancelled = false;
    const handle = this.clock.requestAnimationFrame(() => {
      if (!cancelled && generation === this.generationValue) callback();
    });
    return () => { cancelled = true; this.clock.cancelAnimationFrame(handle); };
  }

  begin(kind: ScrollTransactionKind, anchor = this.anchorValue, options?: { passive?: boolean; freshFirstLine?: boolean }): ScrollTransaction | null {
    if (this.userGesture && kind !== "selection") {
      if (kind === "restore" || kind === "prepend" || kind === "display-change" || kind === "composer-resize") {
        this.deferredStructural = {
          generation: this.generationValue,
          kind,
          passive: options?.passive === true,
          freshFirstLine: options?.freshFirstLine === true,
        };
      }
      return null;
    }
    if (this.active && transactionPriority(this.active.transaction.kind) > transactionPriority(kind)) return null;
    if (kind !== "tail-sync") this.cancelTailFrame();
    this.cancelActive("superseded");
    const transaction: ScrollTransaction = {
      id: ++this.transactionSequence,
      generation: this.generationValue,
      geometryRevision: this.geometryVersion,
      kind,
      status: "active",
    };
    const timeout = this.clock.setTimeout(() => this.finish(transaction.id, "expired", "deadline"), TRANSACTION_TTL_MS);
    this.active = {
      transaction,
      anchor,
      passive: options?.passive === true,
      freshFirstLine: options?.freshFirstLine === true,
      correctionRevision: -1,
      retryUsed: false,
      timeout,
    };
    const prevIntent = this.intentValue;
    this.anchorValue = anchor;
    this.intentValue = anchor.kind === "tail" ? "tail" : "reader";
    this.anchors.set(this.session, anchor);
    if (prevIntent !== this.intentValue) {
      this.trace?.recordAtBottomFlip({
        source: `kernel.begin:${kind}`,
        generation: this.generationValue,
        prevIntent,
        nextIntent: this.intentValue,
        prevAtBottom: this.atBottomValue,
        nextAtBottom: this.atBottomValue,
        userGesture: this.userGesture,
        outcome: kind,
      });
    }
    this.emitEvent(transaction, undefined, undefined, undefined, "active");
    return transaction;
  }

  /** tl 1699: open the width-reflow compensation transaction.
   *
   * The TARGET is decided by the caller from the PRE-rewrap state (the frozen
   * intent and the pre-rewrap first visible line), never from a post-rewrap
   * measurement: after the rewrap the browser's own scroll anchoring has
   * already moved scrollTop, so "am I at the bottom" is no longer evidence
   * about what the reader wanted.
   *
   * The transaction kind stays "composer-resize" so the owner label and the
   * diagnostic stream stay byte-compatible with the tl 1255 width path. The
   * 753 anchor-drift gate still applies to it (tl 1255 leg E pins it: a
   * genuinely over-threshold shift on the width path must be refused and
   * re-anchored, not teleported) — tl 1699 does not weaken that invariant.
   *
   * tl 1699r2: `freshFirstLine` marks a target rebuilt from the pre-rewrap
   * LINE-level capture (a Range over the exact text under the viewport top).
   * The gate stays open for such a target — it names the line the reader is
   * looking at right now, so re-applying it across the rewrap is the
   * first-line keep-alive the width path exists for, never the "teleport to
   * a message left long ago" the gate refuses. Block-level fallback targets
   * omit the flag and remain gated (tl 1255 leg E unchanged). */
  beginWidthCompensation(anchor: LogicalAnchor, options?: { freshFirstLine?: boolean }): ScrollTransaction | null {
    return this.begin("composer-resize", anchor, { freshFirstLine: options?.freshFirstLine === true });
  }

  cancelActive(outcome = "cancelled"): void {
    if (this.active) this.finish(this.active.transaction.id, "cancelled", outcome);
  }

  onTransactionEnd(transaction: ScrollTransaction, listener: () => void): void {
    if (this.active?.transaction !== transaction) { listener(); return; }
    (this.active.listeners ??= new Set()).add(listener);
  }

  finish(id: number, status: Exclude<ScrollTransaction["status"], "active">, outcome: string = status): boolean {
    const active = this.active;
    if (!active || active.transaction.id !== id) return false;
    this.clock.clearTimeout(active.timeout);
    if (active.settleFrame != null) this.clock.cancelAnimationFrame(active.settleFrame);
    active.transaction.status = status;
    this.emitEvent(active.transaction, undefined, undefined, undefined, outcome);
    this.active = null;
    active.listeners?.forEach((listener) => listener());
    return true;
  }

  correctAnchor(
    transaction: ScrollTransaction,
    blockTop: (blockKey: string) => number | undefined,
    viewport?: AnchorCorrectionViewport,
  ): boolean {
    const active = this.active;
    if (!active || active.transaction.id !== transaction.id || transaction.generation !== this.generationValue) return false;
    if (this.userGesture || active.transaction.kind === "selection") return false;
    if (active.correctionRevision === this.geometryVersion) return false;
    active.correctionRevision = this.geometryVersion;
    if (active.anchor.kind === "tail") {
      // tl 2131: the streaming tail subsidy must not fire for a READER. The
      // tail belief can outlive the reader's departure: a lease-expired
      // momentum tail (or a scroll echo absorbed by writeTop/reflow
      // suppression) leaves the viewport off the floor while intentValue is
      // still "tail" — the next streaming height growth then re-pinned the
      // floor and dragged the reading position down with it (the bounce the
      // user reads as the content jumping up by ≈the growth amount; the
      // desktop.log `tail-demoted-after-growth` family, gap 6.7~90px at write
      // time). The gate consults the SAME witnesses the facts sampler uses —
      // measured at-bottom, the tl 1776 floor witness, the tl 1776c smooth
      // transit witness — plus one write-path leg: the viewport still sitting
      // where this writer last DELIVERED it (the smooth-transit arrival
      // window between delivery and the next grown-floor write). Unpinned on
      // every leg = the reader has genuinely traveled: demote the stale tail
      // belief (block anchor from the visible content, atBottom=false) and
      // refuse the write — intent flip recorded, ZERO viewport displacement.
      // Scoped to kind "tail-sync" on purpose: the width-reflow family
      // (composer-resize/display-change) re-pins from FROZEN pre-rewrap facts
      // where a post-rewrap measurement is not evidence of reader intent
      // (tl 1699 hole 2), and restoreLanding's tail landing is an explicit
      // positioning protocol with no viewport facts — both keep their
      // semantics byte-for-byte. Writing nothing here also converges the
      // `smooth-pending-stall` bounce: the backlog drag it warned about was
      // this same stale-tail write finally re-aiming after the reader had
      // left; the gate now ends that cascade at its first write decision.
      if (
        active.transaction.kind === "tail-sync"
        && viewport != null
        && viewport.scrollHeight !== undefined
        && this.intentValue === "tail"
        && !this.atBottomForFacts(
          { scrollTop: viewport.scrollTop, scrollHeight: viewport.scrollHeight, clientHeight: viewport.clientHeight },
          viewport.tailFloor ?? null,
          viewport.smoothFollowPending === true,
        ).atBottom
        && !(
          viewport.tailDeliveryTop != null
          && Math.abs(viewport.scrollTop - viewport.tailDeliveryTop) <= BOTTOM_THRESHOLD_PX
        )
      ) {
        const readerAnchor = viewport.visibleBlocks ? blockAnchorOf(viewport) : null;
        this.finish(transaction.id, "cancelled", "reader-gap-guard");
        if (readerAnchor) {
          const prevIntent = this.intentValue;
          const prevAtBottom = this.atBottomValue;
          this.anchorValue = readerAnchor;
          this.intentValue = "reader";
          this.atBottomValue = false;
          this.anchors.set(this.session, this.anchorValue);
          this.trace?.recordAtBottomFlip({
            source: "kernel.reader-gap-guard",
            generation: this.generationValue,
            geometry: {
              scrollTop: viewport.scrollTop,
              scrollHeight: viewport.scrollHeight,
              clientHeight: viewport.clientHeight,
            },
            prevIntent,
            nextIntent: "reader",
            prevAtBottom,
            nextAtBottom: false,
            measuredAtBottom: false,
            wheelIntentFresh: this.wheelScrollUpAt !== null
              && this.clock.now() - this.wheelScrollUpAt <= WHEEL_INTENT_WINDOW_MS,
            userGesture: this.userGesture,
            outcome: "reader-gap-guard",
          });
        }
        return false;
      }
      return this.writeAndFinish(active, "tail-follow", Number.POSITIVE_INFINITY);
    }
    const top = blockTop(active.anchor.blockKey);
    if (top == null || !Number.isFinite(top)) {
      if (!active.retryUsed) {
        active.retryUsed = true;
        return false;
      }
      this.reportAnomaly("missing-anchor");
      this.finish(transaction.id, "cancelled", "anchor-missing");
      return false;
    }
    // tl2017 (A leg): sticky-bottom protection — the 4th sticky-bottom family
    // recurrence (20261204 desktop.log: five bounces pinned to one fold anchor
    // 13051.3, gap 777.7px, winner=writer:restore outcome=accepted while the
    // wheel sat dead at the bottom, gap=-0.7). A passive block-anchor restore
    // riding a mid-stream non-tail write (the tl1992 fold-install family:
    // compaction card resolution, projection refresh, turn_actions re-render)
    // used to be accepted over the reader's pinned-at-bottom state: the 753
    // drift gate only refuses moves past max(ANCHOR_DRIFT_MIN_PX,
    // clientHeight), so a 777px pullback under a 1045px viewport passed. The
    // guard: when the PRE-correction viewport shows the user pinned at the
    // bottom — the measured verdict, OR the tl1776 tail-floor witness (a
    // tail-class write pinned that scrollTop moments ago; writes only land
    // gesture-free, so a pinned viewport is the reader, never a transient
    // gesture) — an UPWARD restore must not win over the bottom. The
    // transaction is cancelled and the tail re-pin lands in the same tick
    // ("restore 后立即恢复贴底"). Scoped to owner=restore on purpose:
    // composer-resize re-pins via resolveWidthTarget's tail leg and
    // display-change keeps its structural input-owned anchor (a tail view
    // re-pins through the tail-sync subsidy), so the sibling structural
    // owners already carry their own bottom protection. Escape
    // hatches stay intact: a fresh upward wheel (tl1740 window) keeps its
    // exit, downward/within-tolerance corrections pass untouched, and a
    // reader parked away from the bottom never satisfies the pinned
    // predicate (双向保护：上滚停驻不受影响).
    // tl2287 R2: the switch-back surface restore's FIRST correction is owned
    // by the per-tab memory (tl1184 anchor + verdict), not by viewport facts:
    // at this instant the viewport shows the OUTGOING surface's leftover
    // scrollTop (browser-clamped to the incoming floor whenever the leftover
    // is deeper), so "pinned at the bottom" here is the switch artifact, not
    // a reader verdict — letting the sticky-bottom/park guards act on it
    // cancelled the reader's restore and pulled/parked the view at the
    // artifact (tl2287 R2, 包158 返修1053). surfaceRestoreKey is consumed
    // below exactly as before, so every LATER correction on this surface is
    // guarded as before — streaming passive restores keep tl2017/tl2131
    // byte-for-byte.
    const surfaceRestoreFirst = active.anchor.kind === "block" && this.surfaceRestoreKey === active.anchor.blockKey;
    const stickyBottomPinned =
      viewport != null
      && ((viewport.scrollHeight !== undefined
        && this.isViewportAtBottom({
          scrollTop: viewport.scrollTop,
          scrollHeight: viewport.scrollHeight,
          clientHeight: viewport.clientHeight,
        }))
        || (viewport.tailFloor != null
          && Math.abs(viewport.scrollTop - viewport.tailFloor) <= BOTTOM_THRESHOLD_PX));
    // tl 2131 (20261216 wave): the near-floor parked leg. The 2017 predicate
    // above needs the reader to be measurably ON the floor (gap<=4) or on a
    // writer witness — but the 1216 incident reader reached the floor by their
    // own wheel (no writer delivery to witness), streaming growth then drifted
    // the gap to ≈50-90px before the next passive restore fired, every leg
    // read "not at the bottom", and the restore pulled them 396.5px off the
    // edge to a stale pre-wheel anchor (writer.restore seq=298; seq=299-301
    // repeat-yanked a parked reader at gap≈80-210 back to one anchor). This
    // leg is the same sticky-bottom predicate widened by the streaming-drift
    // tolerance: a reader this close to the floor is parked AT the edge in
    // reader terms, and an upward pull to a disagreeing anchor is the bounce,
    // not a correction. Action differs from the pinned leg on purpose: the
    // pinned reader wants the bottom (re-pin), the near-floor parked reader
    // wants THEIR position held (refuse the pull, re-anchor to the view they
    // are actually looking at, zero displacement — the tl2131 阅读态验收
    // "视口零位移"). The fresh-up-wheel escape and the downward/within-
    // tolerance exemptions are shared with the pinned leg unchanged.
    const bottomParkGap = viewport != null && viewport.scrollHeight !== undefined
      ? viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop
      : null;
    const parkedNearFloor = bottomParkGap != null && bottomParkGap <= BOTTOM_PARK_TOLERANCE_PX;
    const wheelIntentFresh = this.wheelScrollUpAt !== null
      && this.clock.now() - this.wheelScrollUpAt <= WHEEL_INTENT_WINDOW_MS;
    const restorePullGuard =
      viewport != null
      && !wheelIntentFresh
      && !surfaceRestoreFirst
      && active.transaction.kind === "restore"
      && active.anchor.kind === "block"
      && this.intentValue === "reader"
      && top + active.anchor.offsetPx < viewport.scrollTop - BOTTOM_THRESHOLD_PX;
    if (
      stickyBottomPinned
      && restorePullGuard
    ) {
      this.finish(transaction.id, "cancelled", "at-bottom-guard");
      const prevIntent = this.intentValue;
      const prevAtBottom = this.atBottomValue;
      this.anchorValue = { kind: "tail" };
      this.intentValue = "tail";
      this.atBottomValue = true;
      this.anchors.set(this.session, this.anchorValue);
      this.alignedAnchor = null;
      this.surfaceRestoreKey = null;
      this.trace?.recordAtBottomFlip({
        source: "kernel.at-bottom-guard",
        generation: this.generationValue,
        geometry: viewport.scrollHeight !== undefined
          ? { scrollTop: viewport.scrollTop, scrollHeight: viewport.scrollHeight, clientHeight: viewport.clientHeight }
          : null,
        prevIntent,
        nextIntent: "tail",
        prevAtBottom,
        nextAtBottom: true,
        measuredAtBottom: true,
        wheelIntentFresh,
        userGesture: this.userGesture,
        outcome: "at-bottom-guard",
      });
      // Immediate re-stick: a synchronous tail write (the restoreLanding
      // landing shape), with the kernel's rAF fallback when the write cannot
      // land this tick. The tail-class write keeps tl1165/tl1984 semantics —
      // the smooth follow layer sees an ordinary floor request.
      const tailTransaction = this.begin("tail-sync", { kind: "tail" });
      if (!tailTransaction || !this.active || !this.writeAndFinish(this.active, "tail-follow", Number.POSITIVE_INFINITY)) {
        this.scheduleTailSync();
      }
      return false;
    }
    // tl 2131 near-floor branch: refuse the pull WITHOUT moving the viewport.
    // The re-anchor mirrors the 753 stale branch's semantics — the block the
    // reader is actually looking at becomes the anchor — so the next
    // streaming restore names their real position and converges to a no-op
    // instead of re-yanking every chunk (the 299→300→301 repeat pattern).
    // Intent/atBottom stay truthful (reader, not pinned): no flip happened,
    // only a stale anchor was retired. The flip record carries the outcome id
    // so the bounce stream can count refusals (非静默); intent fields hold
    // prev==next for the same reason.
    if (parkedNearFloor && restorePullGuard) {
      this.finish(transaction.id, "cancelled", "bottom-park-guard");
      const parkedAnchor = viewport.visibleBlocks ? blockAnchorOf(viewport) : null;
      if (parkedAnchor) {
        this.anchorValue = parkedAnchor;
        this.anchors.set(this.session, parkedAnchor);
        this.alignedAnchor = null;
        this.surfaceRestoreKey = null;
        this.trace?.recordAtBottomFlip({
          source: "kernel.bottom-park-guard",
          generation: this.generationValue,
          geometry: viewport.scrollHeight !== undefined
            ? {
              scrollTop: viewport.scrollTop,
              scrollHeight: viewport.scrollHeight,
              clientHeight: viewport.clientHeight,
            }
            : null,
          prevIntent: this.intentValue,
          nextIntent: this.intentValue,
          prevAtBottom: this.atBottomValue,
          nextAtBottom: this.atBottomValue,
          measuredAtBottom: false,
          wheelIntentFresh,
          userGesture: this.userGesture,
          outcome: "bottom-park-guard",
        });
      }
      return false;
    }
    // Task 753 (root cause 2): the anchored block is allowed to move between
    // alignments, but if it moved further than a viewport from where this
    // kernel last aligned it, re-applying the anchor is a teleport back to a
    // message the reader left long ago ("jumps to my message, never follows
    // the bottom"). Refuse the restore, re-anchor to the block the reader is
    // actually looking at, and keep the current pixels.
    //
    // Task 931: the same teleport rides the FIRST alignment when the anchor is
    // stale — 753's exemption covered fresh captures / explicit jumps / surface
    // restores, but a passive streaming restore can carry an anchor that was
    // never aligned against this viewport (native momentum walked the viewport
    // past the gesture lease, or a gesture-deferred structural resume reverted
    // the logical anchor). The gate now also covers passive corrections on
    // their first alignment; explicit intents keep the exemption unchanged:
    // jump (user navigation), prepend (position compensation may legitimately
    // move far), and non-passive restores (explicit jump/surface restore keep
    // pre-931 first-alignment semantics byte-for-byte). The surface-restore
    // key (AC8) additionally exempts the restored block's first correction.
    const sameAnchorAligned = this.alignedAnchor?.key === active.anchor.blockKey;
    if (surfaceRestoreFirst && viewport) this.surfaceRestoreKey = null;
    const passiveFirstAlignment = active.passive
      && !surfaceRestoreFirst
      && active.transaction.kind !== "jump"
      && active.transaction.kind !== "prepend";
    // tl 1699: a width-reflow compensation is NOT exempt from this gate. The
    // gate compares the correction target against the CURRENT scrollTop; when
    // the browser's scroll anchoring followed the rewrap, the target and the
    // scrollTop agree and the gate lets the correction through (the reader's
    // first line is preserved). When the anchoring was defeated (a virtualized
    // transcript rebuilt its DOM nodes) the gap IS the content's movement, and
    // the fork's 753 invariant says: do not teleport — keep the pixels and
    // re-anchor to the block the reader is actually looking at (tl 1255 leg E
    // pins exactly this on the width path). tl 1699 does not weaken it.
    //
    // tl 1699r2: ONE bounded exemption. A target rebuilt from the fresh
    // line-level capture (active.freshFirstLine) names the exact text the
    // viewport top was cutting BEFORE the rewrap — by construction it cannot
    // be a stale restore to content the reader left long ago. Re-applying it
    // across the rewrap is the first-line keep-alive itself, so the gate's
    // "stale anchor" verdict does not apply. The exemption is per-flag, not
    // per-path: a block-level fallback target on the same width path stays
    // gated exactly as tl 1255 leg E pinned it, and the gate's numbers
    // (ANCHOR_DRIFT_MIN_PX / max(..., clientHeight)) are untouched.
    const freshLineCompensation = active.freshFirstLine === true;
    if (viewport && (sameAnchorAligned || passiveFirstAlignment) && !freshLineCompensation) {
      const target = top + active.anchor.offsetPx;
      if (Math.abs(target - viewport.scrollTop) > Math.max(ANCHOR_DRIFT_MIN_PX, viewport.clientHeight)) {
        const first = viewport.visibleBlocks.find((block) => block.bottom > viewport.scrollTop + 0.5);
        this.alignedAnchor = null;
        if (first) {
          const replacement: LogicalAnchor = { kind: "block", blockKey: first.key, offsetPx: viewport.scrollTop - first.top };
          this.anchorValue = replacement;
          this.anchors.set(this.session, replacement);
        }
        this.finish(transaction.id, "cancelled", sameAnchorAligned ? "anchor-drift" : "anchor-stale");
        return false;
      }
    }
    const owner: TranscriptScrollOwner = active.transaction.kind === "jump" ? "question-jump"
      : active.transaction.kind === "prepend" ? "history-prepend"
        : active.transaction.kind === "display-change" ? "display-change"
          : active.transaction.kind === "composer-resize" ? "composer-resize"
            : "restore";
    const written = this.writeAndFinish(active, owner, top + active.anchor.offsetPx);
    if (written) this.alignedAnchor = { key: active.anchor.blockKey, top };
    return written;
  }

  // offsetPx (task 399): row-level find jumps land mid-block; the default 0
  // keeps every existing block-top caller's behavior byte-identical.
  jumpToBlock(blockKey: string, blockTop: (blockKey: string) => number | undefined, offsetPx = 0): boolean {
    const transaction = this.begin("jump", { kind: "block", blockKey, offsetPx });
    return transaction ? this.correctAnchor(transaction, blockTop) : false;
  }

  stageJumpToBlock(blockKey: string, offsetPx = 0): ScrollTransaction | null {
    return this.begin("jump", { kind: "block", blockKey, offsetPx });
  }

  scrollToTail(): boolean {
    this.interactionVersion += 1;
    // tl2287: an explicit bottom request is a user navigation, not a restore
    // landing — it keeps the tl1165 smooth follow animation. Release the
    // one-shot arming so this write is not forced instant.
    this.tailLandingPendingValue = false;
    const prevIntent = this.intentValue;
    this.intentValue = "tail";
    this.anchorValue = { kind: "tail" };
    this.anchors.set(this.session, this.anchorValue);
    if (prevIntent !== "tail") {
      this.trace?.recordAtBottomFlip({
        source: "kernel.scroll-to-tail",
        generation: this.generationValue,
        prevIntent,
        nextIntent: "tail",
        prevAtBottom: this.atBottomValue,
        nextAtBottom: this.atBottomValue,
        userGesture: this.userGesture,
      });
    }
    // tl 1241: the sticky bottom verdict (`atBottomValue`) is a CONDITIONAL
    // snapshot — only a real user displacement rewrites it (tl 1219 §1). A
    // programmatic bottom write must NOT rewrite it here (that is leak A,
    // unchanged by design); the width compensation therefore reads the
    // PRE-rewrap measurement from the hook, not from this verdict.
    const transaction = this.begin("tail-sync", this.anchorValue);
    return Boolean(transaction && this.active && this.writeAndFinish(this.active, "tail-follow", Number.POSITIVE_INFINITY));
  }

  scheduleTailSync(): void {
    if (this.intentValue !== "tail" || this.userGesture || this.tailFrame !== null) {
      if (this.intentValue === "tail" && this.userGesture) {
        this.trace?.recordAutoFollow({
          source: "kernel.schedule-tail-sync",
          outcome: "deferred-user-gesture",
          owner: "tail-follow",
          generation: this.generationValue,
          intent: this.intentValue,
          userGesture: true,
        });
      }
      return;
    }
    const generation = this.generationValue;
    this.tailFrame = this.clock.requestAnimationFrame(() => {
      this.tailFrame = null;
      if (generation !== this.generationValue || this.intentValue !== "tail" || this.userGesture) return;
      const transaction = this.begin("tail-sync", { kind: "tail" });
      if (!transaction || !this.active) return;
      const written = this.writeAndFinish(this.active, "tail-follow", Number.POSITIVE_INFINITY);
      if (!written) {
        // tl 1204: this rAF pass is THE async fallback of the restore protocol
        // (chain b). When even it cannot land the write the recovery is
        // exhausted — say so on the diagnostic stream instead of failing
        // silently, so a "stopped mid-way" report has a traceable outcome.
        // A refused write may already have finished the transaction
        // (native-clamp), so the id rides the same optional chain as
        // reportAnomaly.
        this.emit({
          session: this.session,
          generation: this.generationValue,
          transaction: this.active?.transaction.id ?? 0,
          owner: "tail-follow",
          intent: this.intentValue,
          geometryRevision: this.geometryVersion,
          outcome: "tail-sync-fallback-exhausted",
        });
      }
    });
  }

  writeUserControlled(owner: "selection-edge-scroll" | "custom-scrollbar" | "nested-scroll", offset: number): boolean {
    if (!this.write) return false;
    let active = this.active;
    if (!active || active.transaction.kind !== "selection") {
      const transaction = this.begin("selection", this.anchorValue);
      active = transaction ? this.active : null;
    }
    if (!active) return false;
    const result = this.write({
      session: this.session,
      generation: this.generationValue,
      transactionId: active.transaction.id,
      geometryRevision: this.geometryVersion,
      owner,
      intent: "reader",
      offset,
    });
    this.emitEvent(active.transaction, owner, offset, result.offset, result.accepted ? "accepted" : result.reason ?? "rejected");
    return result.accepted;
  }

  writeStructuralOffset(owner: "block-window-prepend", offset: number): boolean {
    if (!this.write || this.userGesture) return false;
    const transaction = this.begin("prepend", this.anchorValue);
    if (!transaction || !this.active) return false;
    const result = this.write({
      session: this.session,
      generation: this.generationValue,
      transactionId: transaction.id,
      geometryRevision: this.geometryVersion,
      owner,
      intent: this.intentValue,
      offset,
    });
    this.emitEvent(transaction, owner, offset, result.offset, result.accepted ? "accepted" : result.reason ?? "rejected");
    if (result.accepted) {
      if (result.changed) this.writeTop = result.offset;
      this.finish(transaction.id, "committed", "committed");
    }
    return result.accepted;
  }

  reportAnomaly(outcome: "blank-viewport" | "invalid-geometry" | "missing-anchor"): void {
    this.anomalyCount += 1;
    this.emit({
      session: this.session,
      generation: this.generationValue,
      transaction: this.active?.transaction.id ?? 0,
      intent: this.intentValue,
      geometryRevision: this.geometryVersion,
      outcome,
    });
    if (this.anomalyCount >= 2) {
      this.safeModeValue = true;
      this.cancelActive("safe-mode");
    }
  }

  reportHealthyGeometry(): void {
    this.anomalyCount = 0;
  }

  private writeAndFinish(active: ActiveTransaction, owner: TranscriptScrollOwner, requested: number): boolean {
    if (!this.write || active.transaction.generation !== this.generationValue || this.userGesture) return false;
    // tl2287: the pending restore landing marks every tail-class write until
    // it is truly delivered — the marked write positions instantly (writer
    // skips the tl1165 smooth follow for it). CONSUMPTION is deliberately
    // stricter than acceptance: the switch tick's synchronous chain-a write
    // runs against the OUTGOING surface's geometry (tl1341 — the incoming
    // block window has not mounted, geometryVersion is still 0), so even an
    // accepted write there has not delivered THIS surface's landing; a no-op
    // on a grown floor has not moved anything either. The arming is consumed
    // only by a write past the first geometry observation of this surface
    // (geometryVersion > 0 — the settle pass has measured the incoming
    // extent), where accepted/landed/native-clamped all mean the viewport is
    // where the writer could put it. From the next write on, streaming follow
    // keeps its smooth semantics unchanged.
    const landingWrite = !Number.isFinite(requested) && this.tailLandingPendingValue;
    const result = this.write({
      session: this.session,
      generation: this.generationValue,
      transactionId: active.transaction.id,
      geometryRevision: this.geometryVersion,
      owner,
      intent: this.intentValue,
      offset: requested,
      landing: landingWrite || undefined,
    });
    this.emitEvent(active.transaction, owner, requested, result.offset, result.accepted ? "accepted" : result.reason ?? "rejected");
    if (result.accepted) {
      if (result.changed) this.writeTop = result.offset;
      if (landingWrite && this.geometryVersion > 0) this.tailLandingPendingValue = false;
      if (active.transaction.kind === "prepend") {
        if (active.settleFrame != null) this.clock.cancelAnimationFrame(active.settleFrame);
        active.settleFrame = this.clock.requestAnimationFrame(() => {
          if (this.active === active) this.finish(active.transaction.id, "committed", "committed");
        });
      } else this.finish(active.transaction.id, "committed", "committed");
    } else if (result.reason === "native-clamp") {
      // Task 753 (root cause 2): the native scroller clamped this frame (the
      // viewport physically cannot reach the requested offset right now).
      // Holding the transaction for the full TTL blocked every follow-up
      // correction - tail follow visibly detached for up to a second during
      // collapse animations. Finish immediately so the next geometry pass can
      // retry with fresh geometry.
      // tl2287: same consumption gate — a clamp against the switch tick's
      // stale extent says nothing about THIS surface's floor.
      if (landingWrite && this.geometryVersion > 0) this.tailLandingPendingValue = false;
      this.finish(active.transaction.id, "cancelled", "native-clamp");
    }
    return result.accepted;
  }

  private cancelTailFrame(): void {
    if (this.tailFrame === null) return;
    this.clock.cancelAnimationFrame(this.tailFrame);
    this.tailFrame = null;
  }

  private clearNativeGestureLease(): void {
    if (this.nativeGestureTimer !== null) this.clock.clearTimeout(this.nativeGestureTimer);
    this.nativeGestureTimer = null;
  }

  private emitEvent(
    transaction: ScrollTransaction,
    owner?: TranscriptScrollOwner,
    requestedOffset?: number,
    acceptedOffset?: number,
    outcome: string = transaction.status,
  ): void {
    this.emit({
      session: this.session,
      generation: transaction.generation,
      transaction: transaction.id,
      owner,
      intent: this.intentValue,
      geometryRevision: this.geometryVersion,
      requestedOffset,
      acceptedOffset,
      outcome,
    });
  }
}
