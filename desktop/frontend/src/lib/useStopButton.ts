import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useI18n } from "./i18n";
import { useToast } from "./toast";
import { STOP_SETTLE_LINGER_MS, STOP_UNCONFIRMED_ENVELOPE_MS, stopButtonView } from "./stopButton";

type StopTurn = { turnId?: string; lastTurnDoneAt?: number };

function stopTurnChanged(previous: StopTurn, current: StopTurn): boolean {
  // A resumed turn may reuse its ID. Missing or newly hydrated IDs alone
  // do not prove a switch, but an observed terminal between runs does.
  return Boolean(previous.turnId && current.turnId && previous.turnId !== current.turnId)
    || (previous.lastTurnDoneAt != null && (current.lastTurnDoneAt ?? 0) > previous.lastTurnDoneAt);
}

type StopOptions = StopTurn & {
  target: string;
  running: boolean;
  turnDoneAt?: number;
  stopLevel?: number;
  stopDeadlineUnix?: number;
  unconfirmedAfterMs?: number;
};

export function useStopButton({
  target: stopTarget, turnId, running, lastTurnDoneAt, turnDoneAt, stopLevel, stopDeadlineUnix, unconfirmedAfterMs,
}: StopOptions) {
  const { showToast } = useToast();
  const { t } = useI18n();
  // tl2567 停止简化: the stop button mirrors the single-stop state. The first
  // click goes through handleCancel (guidance cleanup + one cancel); every
  // later press is idempotent on the backend (same handling status, no
  // escalation) and locally guarded by the settle gate. The button reads
  // 「正在停止」 for the whole bounded window and flips to 「状态待确认」
  // once the auto-finalization bound passes without a confirmed outcome.
  const [stopInitiatedAt, setStopInitiatedAt] = useState<number | null>(null);
  const [stopTickNow, setStopTickNow] = useState(() => Date.now());
  // tl1420: track whether a stop was ever engaged this turn so the
  // 「已终止」 settle hold only appears on stop-driven endings (a turn that
  // finishes on its own keeps today's behavior — button just unmounts).
  const [stopEverEngaged, setStopEverEngaged] = useState(false);
  const [stopSettledAt, setStopSettledAt] = useState<number | null>(null);
  // A queued turn may start in the same render as the previous turn ends.
  // Keep a missing ID during an active turn, but never arm another turn's button.
  const [stopOwner, setStopOwner] = useState({ target: stopTarget, turnId, running, lastTurnDoneAt });
  const sameTarget = stopOwner.target === stopTarget;
  // turn_done can precede the matching idle projection. While this turn
  // still has a completion timestamp its lastTurnDoneAt is its own receipt.
  const previousDone = sameTarget && running && turnDoneAt ? stopOwner.lastTurnDoneAt : lastTurnDoneAt;
  const sameRun = sameTarget && running && stopOwner.running && previousDone === stopOwner.lastTurnDoneAt;
  const stopTurn = turnId || (sameRun ? stopOwner.turnId : undefined);
  const stopContext = { target: stopTarget, turnId: stopTurn, running, lastTurnDoneAt: previousDone };
  if (!sameTarget || stopTurn !== stopOwner.turnId || running !== stopOwner.running || previousDone !== stopOwner.lastTurnDoneAt) {
    setStopOwner(stopContext);
    if (!sameTarget || (running && (!stopOwner.running || stopTurnChanged(stopOwner, stopContext)))) {
      setStopInitiatedAt(null);
      setStopEverEngaged(false);
      setStopSettledAt(null);
    }
  }
  const stopRunning = running && (stopInitiatedAt != null || (stopLevel ?? 0) >= 1);
  useEffect(() => {
    if (!stopRunning) {
      setStopInitiatedAt(null);
      return;
    }
    setStopEverEngaged(true);
    const timer = window.setInterval(() => setStopTickNow(Date.now()), 500);
    return () => window.clearInterval(timer);
  }, [stopRunning, stopTarget, stopTurn, previousDone]);
  // tl2567: one visible receipt per engagement when the confirmation bound
  // elapses without a confirmed outcome (mirror pushes wedged with the very
  // turn being stopped, or the backend auto-finalization still unwinding).
  // The state itself flips via stopButtonView; this toast names WHY, once per
  // stop engagement. stopTickNow (500ms tick while stopRunning) re-runs the
  // check as the bound elapses; the ref keeps it a one-shot per engagement.
  // The copy never instructs more clicking — the stop reconcile chain
  // re-reads the real state on its own (useController scheduleCancelReconcile).
  const stopUnconfirmedNotifiedRef = useRef<(StopTurn & { target: string }) | null>(null);
  useEffect(() => {
    if (!stopRunning) {
      stopUnconfirmedNotifiedRef.current = null;
      return;
    }
    const notified = stopUnconfirmedNotifiedRef.current;
    if (notified?.target === stopTarget && !stopTurnChanged(notified, stopContext)) return;
    const bound = unconfirmedAfterMs ?? STOP_UNCONFIRMED_ENVELOPE_MS;
    const unconfirmed =
      (stopLevel ?? 0) >= 3 ||
      (stopDeadlineUnix ?? 0) > 0 && (stopDeadlineUnix ?? 0) * 1000 <= stopTickNow ||
      (stopInitiatedAt != null && stopTickNow - stopInitiatedAt >= bound);
    if (unconfirmed) {
      stopUnconfirmedNotifiedRef.current = stopContext;
      showToast(t("composer.stopUnconfirmedNotice"), "warn", { durationMs: 8000 });
    }
  }, [stopRunning, stopInitiatedAt, stopLevel, stopDeadlineUnix, stopTickNow, unconfirmedAfterMs, stopTarget, stopTurn, previousDone, showToast, t]);
  useEffect(() => {
    if (!running) setStopInitiatedAt(null);
  }, [running]);
  // tl1420: the turn ended while a stop had been engaged → stamp the settle
  // moment; the view machine holds 「已终止」 until the linger expires.
  useEffect(() => {
    if (!running && stopEverEngaged && stopSettledAt == null) setStopSettledAt(Date.now());
  }, [running, stopEverEngaged, stopSettledAt]);
  // tl1420: linger expiry (or a fresh turn) clears the hold — button returns
  // to idle and unmounts like before.
  useEffect(() => {
    if (running || stopSettledAt == null || !stopEverEngaged) return;
    const remain = STOP_SETTLE_LINGER_MS - (Date.now() - stopSettledAt);
    const timer = window.setTimeout(() => {
      setStopEverEngaged(false);
      setStopSettledAt(null);
    }, Math.max(0, remain));
    return () => window.clearTimeout(timer);
  }, [running, stopEverEngaged, stopSettledAt]);
  const stopView = stopButtonView({
    stopLevel: stopLevel ?? 0,
    stopDeadlineUnix: stopDeadlineUnix ?? 0,
    stopInitiatedAt,
    running,
    now: stopTickNow,
    stopEverEngaged,
    stopSettledAt,
    ...(unconfirmedAfterMs !== undefined ? { unconfirmedAfterMs } : {}),
  });
  const stopKey = JSON.stringify([stopTarget, stopTurn, previousDone]);
  const settlingStops = useRef(new Map<string, StopTurn & { ended?: boolean }>());
  // An idle transition still accepts its own withdrawal receipt. A subsequent
  // run invalidates it, even when the turn ID is reused and nobody presses Stop.
  useLayoutEffect(() => {
    const request = settlingStops.current.get(stopTarget);
    if (!request) return;
    if (!running) request.ended = true;
    else if (request.ended || stopTurnChanged(request, stopContext)) settlingStops.current.delete(stopTarget);
    else request.turnId ??= stopTurn;
  }, [stopTarget, running, stopTurn, previousDone]);
  const isStopSettling = () => {
    const pending = settlingStops.current.get(stopTarget);
    return pending != null && !pending.ended && !stopTurnChanged(pending, stopContext);
  };
  const [, setCancelSettlingRevision] = useState(0);
  function beginStop() {
    // The draft can span turns. Only the original request may release its gate.
    const request = { turnId: stopTurn, lastTurnDoneAt: previousDone };
    settlingStops.current.set(stopTarget, request);
    // tl2567: record this surface's stop fire time — the button reads
    // 「正在停止」 and, past the confirmation bound, 「状态待确认」.
    setStopInitiatedAt(start => start ?? Date.now());
    setCancelSettlingRevision((value) => value + 1);
    const isCurrent = () => settlingStops.current.get(stopTarget) === request;
    return {
      isCurrent,
      finish() {
        if (isCurrent()) settlingStops.current.delete(stopTarget);
        setCancelSettlingRevision((value) => value + 1);
      },
    };
  }
  return { stopTurn, stopView, stopRunning, stopKey, isStopSettling, beginStop };
}
