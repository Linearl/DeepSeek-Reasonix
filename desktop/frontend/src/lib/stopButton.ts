// tl2567 停止简化: the stop button's view-state machine (pure, testable).
// 一次点击只停止当前回合——按钮在整个停止窗口只反馈「正在停止」；后端在
// 单一有界期限（stopFinalizeAfter，回归上限=旧 45s 自动收尾包络）到点自动
// 强制收尾；期限已过而回合未结束时读「状态待确认」并主动重读真实状态。
// 点击次数不再驱动任何档位（461-P7 三级升级已退役），旧 mirror 字段
// （stopLevel/stopDeadlineUnix）保留兼容：level 1=停止已受理，3=自动收尾已
// 触发，2=旧后端宽限（仍按停止中呈现，不倒计时）。
// tl1420 档位显形 → tl2567: the button carries the state feedback (main
// signal, hover/tooltip stays auxiliary). Two engaged states read directly off
// the button —
//   stopping:    停止已受理，等待回合收尾（琥珀，armed 加 pulse）。
//   unconfirmed: 自动收尾期限已过而真实状态未确认（不显示虚假成功，
//                不引导连点；由停止对账链主动重读）。
//   settled:     「已终止」 hold briefly after the turn ends, then idle.
// tl1847 去文字 (tl1420-r2, user 2026-11-27) keeps holding: the button
// carries NO text at all — states separate by color/animation alone; the copy
// moved to the hover title + the hover card, and aria-label keeps the full
// state text for screen readers.
// All state helpers are pure so the harness can pin label/class pairing.

export type StopButtonPhase =
  | "idle"
  | "stopping"
  | /** tl2567: the auto-finalization window elapsed without a confirmed outcome */ "unconfirmed"
  | /** tl1420: stop settled — 「已终止」 hold before returning to idle */ "settled";

export type StopButtonView = {
  phase: StopButtonPhase;
  /** tl2567: the countdown face is retired with the click ladder; always null. */
  countdownSeconds: number | null;
};

/** tl1420: how long 「已终止」 stays on the button after the turn ends. */
export const STOP_SETTLE_LINGER_MS = 1500;

/** tl2567: the local confirmation bound. The backend auto-finalizes a stop at
 * stopFinalizeAfter (30s, regression cap = the retired 461-P7 30s+15s=45s
 * envelope) and refreshes the mirror when it fires. An engaged stop older than
 * that bound + 1s delivery margin with the mirror still showing a running turn
 * means the mirror pushes are wedged (the tl1514 publish-lane shape), so the
 * view reads 「状态待确认」 locally instead of pulsing 「停止中」 forever.
 * Mirrors internal/control stopFinalizeAfter + 1s delivery margin. */
export const STOP_UNCONFIRMED_ENVELOPE_MS = 31_000;

export function stopButtonView(input: {
  stopLevel: number;
  stopDeadlineUnix: number;
  /** When THIS surface fired the stop; null before any local click. */
  stopInitiatedAt: number | null;
  running: boolean;
  now: number;
  /** tl1420: a stop had been engaged on this turn at some point. */
  stopEverEngaged?: boolean;
  /** tl1420: when the turn ended after an engaged stop; null before. */
  stopSettledAt?: number | null;
  /** How long 「已终止」 holds after settle (default STOP_SETTLE_LINGER_MS). */
  settleLingerMs?: number;
  /** tl2567: the local confirmation bound (default
   * STOP_UNCONFIRMED_ENVELOPE_MS). Tests shrink it. */
  unconfirmedAfterMs?: number;
}): StopButtonView {
  const settleLingerMs = input.settleLingerMs ?? STOP_SETTLE_LINGER_MS;
  const unconfirmedAfterMs = input.unconfirmedAfterMs ?? STOP_UNCONFIRMED_ENVELOPE_MS;
  if (!input.running) {
    // tl1420 定格: after an engaged stop settles the turn, hold 「已终止」
    // for a beat so the outcome is legible, then fall back to idle (button
    // unmounts). A turn that ended without any stop engagement skips the hold.
    if (
      input.stopEverEngaged &&
      input.stopSettledAt != null &&
      input.now - input.stopSettledAt < settleLingerMs
    ) {
      return { phase: "settled", countdownSeconds: null };
    }
    return { phase: "idle", countdownSeconds: null };
  }
  const engaged = input.stopLevel >= 1 || input.stopInitiatedAt != null;
  if (!engaged) return { phase: "idle", countdownSeconds: null };
  // tl2567 状态待确认: the auto-finalization window is over without a
  // confirmed outcome — either the backend fired force (level 3, old-client
  // mirror value kept for compatibility) while the turn has not ended yet, or
  // the backend deadline passed, or the local bound elapsed with the mirror
  // still showing an unescalated stop (wedged publish lane). The view must
  // not fake success and must not instruct more clicking; the stop reconcile
  // chain re-reads the real state.
  const forceFired = input.stopLevel >= 3;
  const deadlinePassed = input.stopDeadlineUnix > 0 && input.stopDeadlineUnix <= input.now / 1000;
  const localBoundPassed =
    input.stopInitiatedAt != null && input.now - input.stopInitiatedAt >= unconfirmedAfterMs;
  if (forceFired || deadlinePassed || localBoundPassed) {
    return { phase: "unconfirmed", countdownSeconds: null };
  }
  return { phase: "stopping", countdownSeconds: null };
}

/** tl1420: visual state → CSS modifier on .composer__btn--stop; null on idle
 * keeps the resting look untouched. The retired grace/force CSS classes stay
 * in styles.css (tl2567 rollback = one-line revert). */
export type StopButtonTier = "stopping" | "unconfirmed" | "settled";

export function stopButtonTier(phase: StopButtonPhase): StopButtonTier | null {
  if (phase === "stopping") return "stopping";
  if (phase === "unconfirmed") return "unconfirmed";
  if (phase === "settled") return "settled";
  return null;
}

/** tl1420: the full state label (i18n key). tl1847: no longer rendered on the
 * button — it now feeds the aria-label only, so screen readers keep the full
 * state text after the visual de-texting. The retired grace/force keys stay
 * in the locales (防回滚); the spec no longer maps to them. */
export type StopButtonLabelSpec = {
  key: "composer.stopStopping" | "composer.stopUnconfirmed" | "composer.stopTerminated";
};

export function stopButtonLabelSpec(phase: StopButtonPhase): StopButtonLabelSpec {
  if (phase === "unconfirmed") return { key: "composer.stopUnconfirmed" };
  if (phase === "settled") return { key: "composer.stopTerminated" };
  return { key: "composer.stopStopping" };
}

// tl1582 按钮紧凑化 → tl1847 superseded on the button: the compact tag no
// longer renders anywhere (tl1847 removes ALL text from the button). The spec
// stays pure-and-exported on purpose — it pins the composer.stopCompact*
// i18n keys that remain live (the retired stopCompactGrace key stays in the
// locales, unused, so a rollback is a one-line revert) and keeps the width
// budget contract testable without a layout engine.
export type StopButtonCompactLabelSpec = {
  key: "composer.stopCompactStopping" | "composer.stopCompactTerminated";
};

/** tl1582 width budget in half-width units (CJK counts as 2) across every
 *  locale's compact tag: 6 units ≈ 3 CJK chars ≈ 33px at the 11px label size,
 *  which the button max-width (72px) covers with icon+padding. The harness
 *  asserts all three locales stay within this — a longer tag fails tests, it
 *  does not silently overflow. */
export const STOP_COMPACT_LABEL_MAX_CHARS = 6;

export function stopButtonCompactLabelSpec(
  phase: StopButtonPhase,
): StopButtonCompactLabelSpec | null {
  if (phase === "idle") return null;
  if (phase === "settled") return { key: "composer.stopCompactTerminated" };
  return { key: "composer.stopCompactStopping" };
}

/** tl1847 去文字: the hover title (native tooltip) copy — the on-button text
 * moved here. State-matched: idle reads the single-press semantics, stopping
 * the no-ladder note, unconfirmed the auto-finalization note. Pure like the
 * other state helpers so the harness can pin phase→hint-key pairing. (The
 * unknown degraded state overrides this in the component with
 * composer.stopUnknownState — same override the aria-label and the tooltip
 * carrier already apply.) The retired stopForceHint/stopImmediate keys stay
 * in the locales (防回滚). */
export type StopButtonTitleSpec = {
  key: "composer.stopNormal" | "composer.stopStoppingHint" | "composer.stopUnconfirmedHint";
};

export function stopButtonTitleSpec(phase: StopButtonPhase): StopButtonTitleSpec {
  if (phase === "unconfirmed") return { key: "composer.stopUnconfirmedHint" };
  if (phase === "stopping") return { key: "composer.stopStoppingHint" };
  return { key: "composer.stopNormal" };
}
