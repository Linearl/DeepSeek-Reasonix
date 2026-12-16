import { noteTranscriptScrollWrite, recordTranscriptScrollDiagnostic } from "./transcriptScrollProbe";
import { labFlagEnabled } from "./labFlags";
import { SmoothTailFollower } from "./smoothTailFollow";
import type { ScrollBounceTracer } from "./scrollBounceTrace";
import type { TranscriptPositionTracer } from "./transcriptPositionTrace";
import type { TranscriptWriteRequest, TranscriptWriteResult } from "./transcriptKernel";

/** The only production owner allowed to mutate the native Transcript scroll
 * position. Every adapter, gesture, and transaction routes through this class.
 *
 * tl 1165: tail-class writes (the `tail-follow` owner positioning at the
 * measured floor, requested as a non-finite offset) may ride the smooth
 * scroll follow when the lab switch is on — native smooth scrollTo behind
 * the DSH ScrollFollow guards. Every other write (anchor restores, prepends,
 * question jumps, reader edges) keeps the exact pre-1165 instant assignment;
 * with the switch off even tail writes do (byte-for-byte).
 * tl2287: one tail-class exception — a `landing` write (the kernel-armed
 * surface-restore bottom positioning after a tab switch-back) positions
 * instantly even with the switch on: the restore template (tl1187) lands
 * synchronously, and the smooth follow animation belongs to the streaming
 * follow steady state, not to switch-back restore. */
export class TranscriptViewportWriter {
  private element: HTMLElement | null = null;
  private generation = 0;
  private frozen = false;
  private readonly follower: SmoothTailFollower;
  private readonly smoothFollow: () => boolean;
  private readonly trace?: ScrollBounceTracer;
  // tl2174: panorama position-change tracer (pure observation, feeds
  // tl2131/tl2017). Consulted ONLY after a displacement already happened or a
  // smooth animation was queued — it never alters the write path.
  private readonly positionTrace?: TranscriptPositionTracer;
  // tl 1776: the floor this writer last aimed a tail-class write at (the
  // measured maximum at that moment). This is the streaming tail-follow race
  // witness: while output streams, the follow engine pins the floor once per
  // chunk, and the scroll events those writes emit can land in the window
  // where scrollHeight has already grown past it — an observation taken there
  // reads "not at the bottom" purely because of that growth, not because the
  // reader moved. The facts sampler (capturePreReflowFacts) consults this
  // floor: a viewport still sitting on it (within the bottom tolerance) while
  // the kernel intent is tail is a tail view in follow-lag, so the sample must
  // record at-bottom. Cleared on attach: another surface's floor says nothing
  // about this one.
  private tailFloor: number | null = null;
  // tl 2131: the scrollTop the writer's tail-class motion last DELIVERED the
  // viewport to (instant tail write → the landed offset; smooth animation →
  // the observed top at settle / the target an internal instant jump reached).
  // The streaming reader-gap guard (TranscriptKernel.correctAnchor tail leg)
  // consults it beside tl 1776's floor witness: a viewport still sitting where
  // the writer itself put it is writer-owned position even when the floor has
  // grown past it (the smooth-transit arrival window) — it is NOT reader
  // travel. Stale by construction after a reader gesture: every gesture entry
  // interrupts the follower and the next delivery re-arms it.
  private tailDeliveryTop: number | null = null;

  constructor(options: { smoothFollow?: () => boolean; trace?: ScrollBounceTracer; positionTrace?: TranscriptPositionTracer; now?: () => number } = {}) {
    this.smoothFollow = options.smoothFollow ?? (() => labFlagEnabled("smoothScrollFollow"));
    this.trace = options.trace;
    this.positionTrace = options.positionTrace;
    this.follower = new SmoothTailFollower({
      now: options.now,
      onTrace: (event) => {
        if (event.action === "smooth-settled") {
          // tl 2131: the animation delivered the viewport here — the writer
          // owns this position until the reader (or the next delivery) moves it.
          this.tailDeliveryTop = event.scrollTop;
          this.trace?.recordAutoFollow({
            source: "follower.note-scroll",
            outcome: "smooth-settled",
            owner: "tail-follow",
            generation: this.generation,
            geometry: {
              scrollTop: event.scrollTop,
              scrollHeight: event.scrollHeight,
              clientHeight: event.clientHeight,
            },
            smoothEnabled: true,
            smoothAnimating: false,
            smoothTarget: event.target,
            lastTailFloor: this.tailFloor,
            intent: "tail",
          });
        } else if (event.action === "stale-cleared") {
          // tl1984: the engine canceled/suspended the animation and the
          // liveness window expired with zero movement — the gate is released.
          this.trace?.recordAutoFollow({
            source: "follower.reconcile",
            outcome: "smooth-stale-cleared",
            owner: "tail-follow",
            generation: this.generation,
            geometry: {
              scrollTop: event.scrollTop,
              scrollHeight: event.scrollHeight,
              clientHeight: event.clientHeight,
            },
            smoothEnabled: true,
            smoothAnimating: false,
            smoothTarget: null,
            lastTailFloor: this.tailFloor,
            intent: "tail",
          });
        } else if (event.action === "near-bottom-instant" || event.action === "reduced-motion-instant") {
          // tl 2131: follow()'s internal instant positioning delivered the
          // floor in the same tick it was requested.
          this.tailDeliveryTop = event.target;
        }
      },
    });
  }

  /** tl 1776: the floor of the most recent tail-follow-class write (null
   * before the first one / after a surface re-attach). Read only by the
   * pre-reflow facts sampler; the write path stays the single owner. */
  get lastTailFloor(): number | null { return this.tailFloor; }

  /** tl 2131: the scrollTop the writer's tail-class motion last delivered
   * (null before the first delivery / after a surface re-attach). Read only by
   * the streaming reader-gap guard; the write path stays the single owner. */
  get lastTailDeliveryTop(): number | null { return this.tailDeliveryTop; }

  /** tl 1776c: whether the smooth follow layer (tl 1165, lab switch on) holds
   * an outstanding animation target. A tail-intent viewport while this is
   * true is in WRITER-OWNED TRANSIT toward the floor: the tail-class write
   * path records `tailFloor` for the LATEST floor before the outstanding-
   * target gate defers the motion, so under fast streaming the viewport
   * lags `lastTailFloor` by the follow-lag gap as a STEADY STATE — the floor
   * witness alone cannot cover it. This leg can never masquerade a reader
   * displacement: every gesture entry (wheel/key/pointer/touch) runs
   * `interruptViewport` first, which clears the outstanding target before
   * any reader motion exists. Read only by the pre-reflow facts sampler
   * (second witness leg); the write path stays the single owner. */
  get smoothFollowPending(): boolean { return this.follower.animating; }

  /** tl1939: read-only visibility into the active smooth follow target and flag
   * state for bounce diagnostics. */
  get smoothFollowTarget(): number | null { return this.follower.outstandingTarget; }
  get smoothFollowEnabled(): boolean { return this.smoothFollow(); }

  attach(element: HTMLElement | null, generation: number): void {
    // tl 2131: a same-generation re-attach is the React ref cycle (inline ref
    // closures re-run null→node on every re-render), not a surface change —
    // the witnesses describe THIS surface and must survive it. Only a
    // generation bump (replaceSurface / post-detach cleanup) is a real
    // switch: another surface's floor and delivery say nothing about this
    // one, and the smooth follower's outstanding target belongs to the old
    // viewport.
    if (generation === this.generation && element === this.element) return;
    const sameSurface = generation === this.generation;
    this.element = element;
    this.generation = generation;
    if (!sameSurface) {
      this.tailFloor = null;
      this.tailDeliveryTop = null;
      if (!element) this.follower.reset();
    }
  }

  freeze(value: boolean): void {
    this.frozen = value;
  }

  /** Cancel an outstanding smooth follow before reader motion owns the
   * viewport (gesture entries). Inert with the switch off or while idle. */
  interruptViewport = (trigger = "viewport-interrupt", skipTrace = false): void => {
    const element = this.element;
    if (!element || this.frozen || !this.smoothFollow()) return;
    const wasAnimating = this.follower.animating;
    const cancelledTarget = this.follower.outstandingTarget;
    this.follower.interrupt(element);
    if (!skipTrace && wasAnimating) {
      this.trace?.recordUserInterrupt({
        source: `writer.interrupt:${trigger}`,
        generation: this.generation,
        geometry: {
          scrollTop: element.scrollTop,
          scrollHeight: element.scrollHeight,
          clientHeight: element.clientHeight,
        },
        wasAnimating,
        cancelledTarget,
        smoothEnabled: true,
        lastTailFloor: this.tailFloor,
        outcome: "smooth-interrupted",
      });
    }
  };

  write = (request: TranscriptWriteRequest): TranscriptWriteResult => {
    const element = this.element;
    if (!element) return this.reject(request, "no-viewport");
    if (request.generation !== this.generation) return this.reject(request, "stale-generation");
    if (this.frozen) return this.reject(request, "user-gesture");
    if (!Number.isFinite(element.scrollHeight) || !Number.isFinite(element.clientHeight)) {
      return this.reject(request, "invalid-geometry");
    }
    const maximum = Math.max(0, element.scrollHeight - element.clientHeight);
    const accepted = Number.isFinite(request.offset)
      ? Math.max(0, Math.min(maximum, request.offset))
      : maximum;
    const before = element.scrollTop;
    const smoothOn = this.smoothFollow();
    const isTailClass = !Number.isFinite(request.offset);
    this.trace?.observeHeight(
      { scrollTop: before, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
      "writer.write",
      {
        generation: request.generation,
        intent: request.intent,
        smoothEnabled: smoothOn,
        smoothAnimating: this.follower.animating,
        smoothTarget: this.follower.outstandingTarget,
        lastTailFloor: this.tailFloor,
      },
    );
    // tl 1776: a non-finite request IS the tail class — every one of them aims
    // at the current floor, instant or smooth, accepted or no-op alike. Record
    // it after the reject gates so a refused write (frozen/stale) never claims
    // a floor the viewport never received.
    if (isTailClass) this.tailFloor = maximum;
    // tl 1165: smooth tail follow. Only the tail-class write (the non-finite
    // floor request behind the `tail-follow` owner) is eligible; everything
    // else keeps the pre-1165 instant write below.
    // tl2287: a `landing` write (the surface-restore bottom positioning the
    // kernel arms for exactly one write after a tail restore) is exempt — the
    // tl1187 restore template positions a switched-back surface
    // synchronously; animating it is the visible top-to-bottom scroll the
    // switch-back reports describe. Landing writes fall through to the
    // instant write below (same telemetry shape as every other instant tail
    // write), and every NON-landing tail write keeps the smooth path
    // byte-for-byte.
    if (isTailClass && smoothOn && request.landing !== true) {
      // Lazy settle first: a delivery that already reached the earlier target
      // frees the gate even without scroll events between two writes.
      this.follower.noteScroll(element);
      if (this.follower.animating) {
        // An outstanding smooth target finishes before another is issued
        // (DSH gate 2); the kernel's follow-up stream re-requests next frame.
        this.trace?.recordAutoFollow({
          source: "writer.smooth-pending",
          outcome: "smooth-follow-pending",
          owner: request.owner,
          generation: request.generation,
          geometry: { scrollTop: before, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
          smoothEnabled: true,
          smoothAnimating: true,
          smoothTarget: this.follower.outstandingTarget,
          lastTailFloor: this.tailFloor,
          intent: request.intent,
        });
        noteTranscriptScrollWrite({
          session: request.session,
          transaction: request.transactionId,
          owner: request.owner,
          intent: request.intent,
          requestedOffset: request.offset,
          acceptedOffset: before,
          outcome: "smooth-follow-pending",
          kind: "pinTail",
          top: request.offset,
          scrollTop: before,
          scrollHeight: element.scrollHeight,
          clientHeight: element.clientHeight,
          bottomDistance: maximum - before,
          mode: request.intent,
          generation: request.generation,
          geometryRevision: request.geometryRevision,
          transactionId: request.transactionId,
        });
        return { accepted: true, offset: before, changed: false };
      }
      const floorGap = maximum - before;
      if (floorGap > 4) {
        this.follower.follow(element);
        this.trace?.recordAutoFollow({
          source: "writer.smooth-follow",
          outcome: "smooth-follow",
          owner: request.owner,
          generation: request.generation,
          geometry: { scrollTop: before, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
          smoothEnabled: true,
          smoothAnimating: this.follower.animating,
          smoothTarget: this.follower.outstandingTarget,
          lastTailFloor: this.tailFloor,
          intent: request.intent,
        });
        // tl2174: the follow animation is queued toward the floor — a
        // programmatic displacement in flight (贴底补偿族). Pure observation
        // after the follow() call: zero write-path influence. (The
        // smooth-follow-pending branch above stays silent by design: no NEW
        // displacement is issued there; the outstanding animation was logged
        // when IT started.)
        this.positionTrace?.recordWrite({
          source: `writer.${request.owner}`,
          owner: request.owner,
          session: request.session,
          generation: request.generation,
          intent: request.intent,
          beforeTop: before,
          afterTop: maximum,
          scrollTop: before,
          scrollHeight: element.scrollHeight,
          clientHeight: element.clientHeight,
          smoothEnabled: true,
          smoothAnimating: this.follower.animating,
          smoothTarget: this.follower.outstandingTarget,
          outcome: "smooth-follow",
        });
        noteTranscriptScrollWrite({
          session: request.session,
          transaction: request.transactionId,
          owner: request.owner,
          intent: request.intent,
          requestedOffset: request.offset,
          acceptedOffset: before,
          outcome: "smooth-follow",
          kind: "pinTail",
          top: request.offset,
          scrollTop: before,
          scrollHeight: element.scrollHeight,
          clientHeight: element.clientHeight,
          bottomDistance: floorGap,
          mode: request.intent,
          generation: request.generation,
          geometryRevision: request.geometryRevision,
          transactionId: request.transactionId,
        });
        return { accepted: true, offset: before, changed: false };
      }
      // Within the near-bottom tolerance: fall through to the instant write,
      // identical to the pre-1165 path (DSH positions near arrivals directly).
    }
    const noOp = Math.abs(before - accepted) <= 0.5;
    if (!noOp) element.scrollTop = accepted;
    const landed = element.scrollTop;
    const acceptedByNative = Math.abs(landed - accepted) <= 4;
    const outcome = noOp ? "no-op" : acceptedByNative ? "accepted" : "native-clamp";
    // tl2174: an actual instant displacement just landed (no-op writes move
    // nothing and stay silent; rejected writes never reach here). Pure
    // observation after the assignment — restore/display-change/prepend/
    // composer-resize/question-jump owners all surface here with their owner
    // id as the call source (writer:restore = tl2017 winner path必覆盖).
    if (!noOp) {
      this.positionTrace?.recordWrite({
        source: `writer.${request.owner}`,
        owner: request.owner,
        session: request.session,
        generation: request.generation,
        intent: request.intent,
        beforeTop: before,
        afterTop: landed,
        scrollTop: landed,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        smoothEnabled: smoothOn,
        smoothAnimating: this.follower.animating,
        smoothTarget: this.follower.outstandingTarget,
        outcome,
      });
    }
    // tl 2131: an instant tail-class write delivers the viewport here (no-op
    // included: the viewport already sits at the aimed floor). A native clamp
    // delivers what physics allowed — the writer-owned position is the landed
    // offset either way.
    if (isTailClass) this.tailDeliveryTop = landed;
    if (isTailClass || request.owner === "tail-follow") {
      this.trace?.recordAutoFollow({
        // tl2287: a landing instant write gets its own source name so the
        // diagnostic stream tells "switch-back positioned instantly" apart
        // from the smooth follow's near-bottom instant arrivals.
        source: smoothOn
          ? (request.landing === true ? "writer.landing-instant" : "writer.smooth-near-instant")
          : "writer.instant-tail",
        outcome,
        owner: request.owner,
        generation: request.generation,
        geometry: { scrollTop: landed, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
        smoothEnabled: smoothOn,
        smoothAnimating: this.follower.animating,
        smoothTarget: this.follower.outstandingTarget,
        lastTailFloor: this.tailFloor,
        intent: request.intent,
      });
    } else if (!noOp) {
      this.trace?.recordNonTailWrite({
        source: "writer.non-tail-write",
        owner: request.owner,
        outcome,
        beforeTop: before,
        acceptedTop: landed,
        geometry: { scrollTop: landed, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
        intent: request.intent,
        generation: request.generation,
        smoothAnimating: this.follower.animating,
        smoothTarget: this.follower.outstandingTarget,
        lastTailFloor: this.tailFloor,
      });
    }
    noteTranscriptScrollWrite({
      session: request.session,
      transaction: request.transactionId,
      owner: request.owner,
      intent: request.intent,
      requestedOffset: request.offset,
      acceptedOffset: landed,
      outcome,
      kind: request.owner === "tail-follow" ? "pinTail" : "scrollTo",
      top: request.offset,
      scrollTop: landed,
      scrollHeight: element.scrollHeight,
      clientHeight: element.clientHeight,
      bottomDistance: maximum - landed,
      mode: request.intent,
      generation: request.generation,
      geometryRevision: request.geometryRevision,
      transactionId: request.transactionId,
    });
    return { accepted: acceptedByNative, offset: landed, changed: Math.abs(landed - before) > 0.5, reason: acceptedByNative ? undefined : "native-clamp" };
  };

  private reject(request: TranscriptWriteRequest, reason: string): TranscriptWriteResult {
    const offset = this.element?.scrollTop ?? 0;
    if (!Number.isFinite(request.offset) || request.owner === "tail-follow") {
      const el = this.element;
      this.trace?.recordAutoFollow({
        source: "writer.rejected",
        outcome: reason,
        owner: request.owner,
        generation: request.generation,
        geometry: el && Number.isFinite(el.scrollHeight) && Number.isFinite(el.clientHeight)
          ? { scrollTop: offset, scrollHeight: el.scrollHeight, clientHeight: el.clientHeight }
          : null,
        smoothEnabled: this.smoothFollow(),
        smoothAnimating: this.follower.animating,
        smoothTarget: this.follower.outstandingTarget,
        lastTailFloor: this.tailFloor,
        intent: request.intent,
      });
    }
    recordTranscriptScrollDiagnostic("scroll-write-rejected", {
      session: request.session,
      generation: request.generation,
      transaction: request.transactionId,
      owner: request.owner,
      intent: request.intent,
      geometryRevision: request.geometryRevision,
      requestedOffset: request.offset,
      acceptedOffset: offset,
      outcome: reason,
    });
    noteTranscriptScrollWrite({
      session: request.session,
      transaction: request.transactionId,
      owner: request.owner,
      intent: request.intent,
      requestedOffset: request.offset,
      acceptedOffset: offset,
      outcome: reason,
      kind: "scrollTo",
      top: request.offset,
      scrollTop: offset,
      mode: request.intent,
      generation: request.generation,
      geometryRevision: request.geometryRevision,
      transactionId: request.transactionId,
      rejectedReason: reason,
    });
    return { accepted: false, offset, reason };
  }
}
