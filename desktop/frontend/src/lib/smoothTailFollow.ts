/** tl 1165 — DSH ScrollFollow 式的流式平滑尾部跟随（四条防线缺一不可）。
 *
 * 参考实现：deepseek-harness packages/client/ui-chat/src/client/chat/use-scroll-follow.ts
 * （ScrollFollow 类）。只加 smooth 不配齐后三条会比现状更糟：连续高频 delta
 * 的 smooth 请求互相打断（比瞬移还卡），动画与读者手势抢滚动条（拽回用户），
 * 减少动效偏好被无视。四条映射：
 *  1. 跟随 = `element.scrollTo({ top, behavior: "smooth" })` 原生平滑动画；
 *  2. 上一个动画未完成不发新目标（outstanding-target gate）——结算靠 scroll
 *     事件到达检测 + 每次请求前的惰性检测，不依赖 scrollend 兼容性；
 *  3. 用户手势一滚立即取消动画并钉住当前位置（interrupt，不拽用户）；
 *  4. `prefers-reduced-motion: reduce` 退化为瞬间定位。
 *
 * tl 1984 — 门 2 的活性补丁（停跟复发件，desktop.log 20261203 实锤）：
 * 门 2 原样假设「未结动画总会送达或被手势打断」。流式输出的 DOM 变更
 * （WebView2/Chromium 会在布局变化时中止进行中的程序化 smooth scroll，
 * 上游 crbug 434495 族）与窗口遮挡节流都会**静默取消**原生动画——无异常、
 * 无事件、JS 侧 `target` 原封不动。此后门 2 把每一次 tail 写入压成 no-op，
 * 视口停在原地而 floor 每 chunk 上移，gap 无界拉大（用户可见=「回弹到某条
 * 历史用户消息附近，落点不固定」），直到用户手动滚动或点滚底按钮才恢复。
 * 补两条自愈腿（`reconcile`，noteScroll/follow 入口统一走）：
 *  2b. 过期目标重靶（stale-retarget）：floor 已长过未结目标一个贴底容差——
 *      把旧动画跑完也到不了底，直接以新 floor 重发 smooth 动画；
 *  2c. 死动画看门狗（stale-cleared）：目标未结且视口在活性窗口内（600ms，
 *      原生平滑动画首个位移远早于此）零位移——引擎已静默取消动画，释放门，
 *      下一次 follow 请求重发新动画。
 * 健康路径逐字节不变：送达照旧结算（2 的原语义）、在途照旧跳过新目标
 * （门 2 原语义，见 2c 的位移豁免）、手势打断照旧让位（3）。
 *
 * 开关关闭时消费方根本不调用本类（既有瞬移语句原样保留，逐字节一致）。
 */

/** Near-bottom arrivals position immediately instead of animating (DSH
 * toBottom's own tolerance). */
export const SMOOTH_FOLLOW_NEAR_BOTTOM_PX = 4;

/** A scroll this close to the outstanding target settles the animation. */
export const SMOOTH_FOLLOW_SETTLE_PX = 4;

/** tl1984: a native programmatic smooth scroll shows its first movement well
 * inside this window; an outstanding target with zero viewport movement across
 * it means the engine canceled/suspended the animation without any JS-visible
 * signal. Generous enough for congested frames (a live animation's progress is
 * compositor-applied and visible at the next JS observation anyway). */
export const SMOOTH_FOLLOW_LIVENESS_MS = 600;

export type SmoothFollowTraceEvent = {
  action:
    | "smooth-start"
    | "smooth-settled"
    | "skipped-animating"
    | "near-bottom-instant"
    | "reduced-motion-instant"
    | "interrupted"
    | "stale-retarget"
    | "stale-cleared";
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
  floor: number;
  target: number | null;
};

function defaultNow(): number {
  return typeof performance !== "undefined" && typeof performance.now === "function"
    ? performance.now()
    : Date.now();
}

export class SmoothTailFollower {
  private target: number | null = null;
  private readonly now: () => number;
  private readonly onTrace?: (event: SmoothFollowTraceEvent) => void;
  // tl1984: liveness bookkeeping for the outstanding target — the scrollTop
  // observed at issue and the last observation where the viewport had moved.
  // A target that produces no movement across the liveness window is a dead
  // animation (see the header note).
  private lastSeenTop = 0;
  private lastMovedAt = 0;

  constructor(options: { onTrace?: (event: SmoothFollowTraceEvent) => void; now?: () => number } = {}) {
    this.onTrace = options.onTrace;
    this.now = options.now ?? defaultNow;
  }

  /** Whether a native smooth follow animation has an outstanding target. */
  get animating(): boolean {
    return this.target !== null;
  }

  /** tl1939: read-only visibility into the outstanding smooth target for tracing. */
  get outstandingTarget(): number | null {
    return this.target;
  }

  private static reducedMotion(): boolean {
    return typeof matchMedia === "function"
      && matchMedia("(prefers-reduced-motion: reduce)").matches;
  }

  private static floorOf(element: HTMLElement): number {
    return Math.max(0, element.scrollHeight - element.clientHeight);
  }

  /** tl1984: arm the liveness bookkeeping for a freshly issued target. */
  private armTarget(target: number, top: number): void {
    this.target = target;
    const now = this.now();
    this.lastSeenTop = top;
    this.lastMovedAt = now;
  }

  /** tl1984: reconcile the outstanding target against reality before any gate
   * consult (delivery settle → movement tracking → stale-goal retarget →
   * dead-animation release). Runs at every noteScroll/follow entry so both
   * consumers (transcript writer, reasoning pane) self-heal without wiring
   * changes. Never runs for a reader: every gesture entry clears the target
   * via interrupt() before reader motion exists (tl 1165 invariant). */
  private reconcile(element: HTMLElement): void {
    const target = this.target;
    if (target === null) return;
    const now = this.now();
    const top = element.scrollTop;
    const floor = SmoothTailFollower.floorOf(element);
    // Delivery (tl 1165 semantics, byte-identical): the viewport reached the
    // goal — the gate frees for the next follow request.
    if (top >= Math.min(target, floor) - SMOOTH_FOLLOW_SETTLE_PX) {
      this.target = null;
      this.onTrace?.({
        action: "smooth-settled",
        scrollTop: top,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        floor,
        target,
      });
      return;
    }
    // Track movement toward the goal (any movement = the animation is alive).
    if (Math.abs(top - this.lastSeenTop) > 0.5) {
      this.lastSeenTop = top;
      this.lastMovedAt = now;
    }
    // 2b — stale goal: streaming growth left the outstanding target short of
    // the floor. Finishing that animation cannot reach the bottom, so instead
    // of deferring every follow request behind it, replace it with a fresh
    // floor-aimed animation (Chromium replaces an in-flight smooth scroll on
    // a new smooth request — continuous motion, no jump).
    if (floor > target + SMOOTH_FOLLOW_NEAR_BOTTOM_PX) {
      this.armTarget(floor, top);
      element.scrollTo({ top: floor, behavior: "smooth" });
      this.onTrace?.({
        action: "stale-retarget",
        scrollTop: top,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        floor,
        target: floor,
      });
      return;
    }
    // 2c — dead animation: the engine canceled/suspended the native motion
    // without any JS-visible signal and the viewport has not moved toward the
    // goal within the liveness window. Release the gate so the next follow
    // request issues a fresh animation.
    if (now - this.lastMovedAt > SMOOTH_FOLLOW_LIVENESS_MS) {
      this.target = null;
      this.onTrace?.({
        action: "stale-cleared",
        scrollTop: top,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        floor,
        target,
      });
    }
  }

  /** Scroll events during native motion: a delivery at (or past) the target
   * settles it so the next follow request may issue a fresh goal. Reader
   * gestures never come through here — gesture entries call interrupt first.
   * tl1984: also reconciles a stale/dead outstanding target (see the class
   * header) — the writer's per-write lazy consult rides this same entry. */
  noteScroll(element: HTMLElement): void {
    this.reconcile(element);
  }

  /** Cancel native motion before a reader gesture, pinning the current
   * position instantly (DSH interrupt semantics). No-op while idle, so
   * unconditional gesture-entry calls stay byte-for-byte inert with the
   * switch off. */
  interrupt(element: HTMLElement): void {
    const cancelledTarget = this.target;
    if (cancelledTarget === null) return;
    this.target = null;
    const top = element.scrollTop;
    element.scrollTo({ top, behavior: "instant" });
    this.onTrace?.({
      action: "interrupted",
      scrollTop: top,
      scrollHeight: element.scrollHeight,
      clientHeight: element.clientHeight,
      floor: SmoothTailFollower.floorOf(element),
      target: cancelledTarget,
    });
  }

  /** Drop all state (surface generation change / unmount). */
  reset(): void {
    this.target = null;
  }

  /** Follow the measured tail (DSH toBottom semantics): immediate when
   * already near the floor or under reduced motion, smooth otherwise, and
   * skipped entirely while an earlier smooth target is still outstanding.
   * tl1984: the outstanding target is reconciled first — a delivered target
   * settles (as before), a stale/dead one retargets or releases the gate so
   * the skip below only fires for a genuinely in-flight animation. */
  follow(element: HTMLElement): void {
    this.reconcile(element);
    const floor = SmoothTailFollower.floorOf(element);
    const top = element.scrollTop;
    if (top >= floor || (!this.animating && floor - top <= SMOOTH_FOLLOW_NEAR_BOTTOM_PX)) {
      this.jump(element, floor);
      this.onTrace?.({
        action: "near-bottom-instant",
        scrollTop: top,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        floor,
        target: floor,
      });
      return;
    }
    if (SmoothTailFollower.reducedMotion()) {
      this.jump(element, floor);
      this.onTrace?.({
        action: "reduced-motion-instant",
        scrollTop: top,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        floor,
        target: floor,
      });
      return;
    }
    if (this.animating) {
      this.onTrace?.({
        action: "skipped-animating",
        scrollTop: top,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        floor,
        target: this.target,
      });
      return;
    }
    this.armTarget(floor, top);
    element.scrollTo({ top: floor, behavior: "smooth" });
    this.onTrace?.({
      action: "smooth-start",
      scrollTop: top,
      scrollHeight: element.scrollHeight,
      clientHeight: element.clientHeight,
      floor,
      target: floor,
    });
  }

  /** Position immediately; an in-flight animation is cancelled with a native
   * instant scroll so the browser does not keep animating past this write. */
  private jump(element: HTMLElement, floor: number): void {
    const animated = this.animating;
    this.target = null;
    if (animated) element.scrollTo({ top: floor, behavior: "instant" });
    else element.scrollTop = floor;
  }
}
