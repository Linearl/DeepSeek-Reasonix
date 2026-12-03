import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { labFlagEnabled, onLabFlagsChange } from "./labFlags";
import { createScrollBounceTracer, type ScrollBounceTracer } from "./scrollBounceTrace";
import { SmoothTailFollower } from "./smoothTailFollow";

/** Keeps a running reasoning pane at its own tail until the reader scrolls up.
 *
 * tl 1165: with the smooth-scroll-follow lab switch off (default) the follow
 * stays the exact pre-1165 instant `scrollTop = scrollHeight` assignment with
 * no extra listeners (byte-for-byte); on, tail writes ride the DSH ScrollFollow
 * guards — native smooth motion, an outstanding target finishes before another
 * is issued, reader gestures cancel the animation, reduced motion jumps. */
export function useReasoningScrollFollow<T extends HTMLElement = HTMLDivElement>(
  content: string,
  active: boolean,
) {
  const elementRef = useRef<T>(null);
  const followRef = useRef(true);
  const tracerRef = useRef<ScrollBounceTracer | null>(null);
  if (!tracerRef.current) tracerRef.current = createScrollBounceTracer();
  const followerRef = useRef<SmoothTailFollower | null>(null);
  if (!followerRef.current) {
    const tracer = tracerRef.current;
    followerRef.current = new SmoothTailFollower({
      onTrace: (event) => {
        if (event.action === "interrupted") return;
        tracer.recordAutoFollow({
          source: "reasoning.follower",
          outcome: event.action === "skipped-animating" ? "smooth-follow-pending" : event.action,
          owner: "reasoning-follow",
          geometry: {
            scrollTop: event.scrollTop,
            scrollHeight: event.scrollHeight,
            clientHeight: event.clientHeight,
          },
          smoothEnabled: true,
          smoothAnimating: event.action === "smooth-start" || event.action === "skipped-animating" || event.action === "stale-retarget",
          smoothTarget: event.target,
          intent: followRef.current ? "tail" : "reader",
        });
      },
    });
  }
  const [smoothEnabled, setSmoothEnabled] = useState(() => labFlagEnabled("smoothScrollFollow"));

  useEffect(() => onLabFlagsChange(() => setSmoothEnabled(labFlagEnabled("smoothScrollFollow"))), []);

  const onScroll = () => {
    const element = elementRef.current!;
    const tracer = tracerRef.current!;
    const geometry = {
      scrollTop: element.scrollTop,
      scrollHeight: element.scrollHeight,
      clientHeight: element.clientHeight,
    };
    tracer.observeHeight(geometry, "reasoning.scroll", {
      intent: followRef.current ? "tail" : "reader",
      smoothEnabled,
      smoothAnimating: followerRef.current!.animating,
      smoothTarget: followerRef.current!.outstandingTarget,
    });
    // Native follow motion is not reader movement: only settle the animation
    // on arrival and leave the follow intent alone until the gesture entries
    // below have cancelled it (DSH sample semantics).
    if (smoothEnabled && followerRef.current!.animating) {
      followerRef.current!.noteScroll(element);
      return;
    }
    const prevFollow = followRef.current;
    const nextFollow = element.scrollHeight - element.scrollTop - element.clientHeight <= 8;
    followRef.current = nextFollow;
    if (prevFollow !== nextFollow) {
      tracer.recordAtBottomFlip({
        source: "reasoning.scroll",
        geometry,
        prevIntent: prevFollow ? "tail" : "reader",
        nextIntent: nextFollow ? "tail" : "reader",
        prevAtBottom: prevFollow,
        nextAtBottom: nextFollow,
        measuredAtBottom: nextFollow,
        smoothEnabled,
        smoothAnimating: followerRef.current!.animating,
        smoothTarget: followerRef.current!.outstandingTarget,
      });
    }
  };

  useLayoutEffect(() => {
    if (!active || !followRef.current) return;
    const element = elementRef.current;
    if (!element) return;
    const tracer = tracerRef.current!;
    tracer.observeHeight(
      { scrollTop: element.scrollTop, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
      "reasoning.layout",
      {
        intent: "tail",
        smoothEnabled,
        smoothAnimating: followerRef.current!.animating,
        smoothTarget: followerRef.current!.outstandingTarget,
      },
    );
    // This is the reasoning pane's own nested scroller, not the transcript.
    if (!smoothEnabled) {
      element.scrollTop = element.scrollHeight;
      tracer.recordAutoFollow({
        source: "reasoning.instant",
        outcome: "accepted",
        owner: "reasoning-follow",
        geometry: { scrollTop: element.scrollTop, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
        smoothEnabled: false,
        smoothAnimating: false,
        intent: "tail",
      });
      return;
    }
    followerRef.current!.follow(element);
  }, [active, content, smoothEnabled]);

  // Reader-gesture cancel (DSH interrupt): only armed while the smooth follow
  // is on — the off state arms no listeners at all (铁律 2). Wheel/touch/
  // pointer all predate the scroll events the animation itself produces, so a
  // genuine upward gesture always wins the race.
  useEffect(() => {
    if (!smoothEnabled || !active) return;
    const element = elementRef.current;
    if (!element) return;
    const cancel = (event: Event) => {
      const wasAnimating = followerRef.current!.animating;
      const cancelledTarget = followerRef.current!.outstandingTarget;
      const deltaY = "deltaY" in event && typeof (event as WheelEvent).deltaY === "number"
        ? (event as WheelEvent).deltaY
        : undefined;
      followerRef.current!.interrupt(element);
      if (wasAnimating || (deltaY !== undefined && deltaY !== 0)) {
        tracerRef.current!.recordUserInterrupt({
          source: `reasoning.${event.type}`,
          geometry: { scrollTop: element.scrollTop, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight },
          deltaY,
          wasAnimating,
          cancelledTarget,
          smoothEnabled: true,
          intent: followRef.current ? "tail" : "reader",
          outcome: wasAnimating ? "smooth-interrupted" : "gesture-input",
        });
      }
    };
    const options = { passive: true, capture: true } as const;
    element.addEventListener("wheel", cancel, options);
    element.addEventListener("touchstart", cancel, options);
    element.addEventListener("pointerdown", cancel, options);
    return () => {
      element.removeEventListener("wheel", cancel, options);
      element.removeEventListener("touchstart", cancel, options);
      element.removeEventListener("pointerdown", cancel, options);
    };
  }, [smoothEnabled, active]);

  return [elementRef, onScroll] as const;
}
