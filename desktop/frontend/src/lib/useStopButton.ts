import { useEffect, useRef, useState } from "react";
import { useI18n } from "./i18n";
import { useToast } from "./toast";
import { STOP_ARMED_ESCALATION_ENVELOPE_MS, STOP_SETTLE_LINGER_MS, stopButtonView } from "./stopButton";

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
  stopArmedEnvelopeMs?: number;
};

export function useStopButton({
  target: stopTarget, turnId, running, lastTurnDoneAt, turnDoneAt, stopLevel, stopDeadlineUnix, stopArmedEnvelopeMs,
}: StopOptions) {
  const { showToast } = useToast();
  const { t } = useI18n();
  // 任务461-P7 三级终止: the stop button mirrors the escalation level. The
  // first click goes through handleCancel (guidance cleanup + L1); the mirror
  // arms into 强制停止 after 1s of no response, and grace renders the
  // countdown. Clicks past L1 route to the backend escalation entry.
  const [stopInitiatedAt, setStopInitiatedAt] = useState<number | null>(null);
  const [stopTickNow, setStopTickNow] = useState(() => Date.now());
  // tl1420 档位显形: track whether a stop was ever engaged this turn so the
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
  // tl1931 档②: one visible receipt per engagement when the local arming
  // outlives the backend's whole auto-escalation envelope (mirror pushes
  // wedged with the very turn being stopped). The tier itself flips to force
  // via stopButtonView; this toast names WHY, once per stop engagement.
  // stopTickNow (500ms tick while stopRunning) re-runs the check as the
  // envelope elapses; the ref keeps it a one-shot per engagement.
  const stopEnvelopeNotifiedRef = useRef(false);
  useEffect(() => {
    if (!stopRunning) {
      stopEnvelopeNotifiedRef.current = false;
      return;
    }
    if (stopEnvelopeNotifiedRef.current) return;
    const envelope = stopArmedEnvelopeMs ?? STOP_ARMED_ESCALATION_ENVELOPE_MS;
    if (
      stopInitiatedAt != null &&
      (stopLevel ?? 0) < 2 &&
      stopTickNow - stopInitiatedAt >= envelope
    ) {
      stopEnvelopeNotifiedRef.current = true;
      showToast(t("composer.stopEscalatedLocally"), "warn", { durationMs: 8000 });
    }
  }, [stopRunning, stopInitiatedAt, stopLevel, stopTickNow, stopArmedEnvelopeMs, showToast, t]);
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
    armAfterMs: 1000,
    stopEverEngaged,
    stopSettledAt,
    ...(stopArmedEnvelopeMs !== undefined ? { armedEscalationEnvelopeMs: stopArmedEnvelopeMs } : {}),
  });
  const stopKey = JSON.stringify([stopTarget, stopTurn, previousDone]);
  const settlingStops = useRef(new Map<string, StopTurn>());
  const isStopSettling = () => {
    const pending = settlingStops.current.get(stopTarget);
    return pending != null && !stopTurnChanged(pending, stopContext);
  };
  const [, setCancelSettlingRevision] = useState(0);
  function beginStop() {
    // The draft can span turns. Only the original request may release its gate.
    const request = { turnId: stopTurn, lastTurnDoneAt: previousDone };
    settlingStops.current.set(stopTarget, request);
    // 任务461-P7: record this surface's L1 fire time — the button arms into
    // 强制停止 once the turn outlives the graceful-exit window.
    setStopInitiatedAt(Date.now());
    setCancelSettlingRevision((value) => value + 1);
    return () => {
      if (settlingStops.current.get(stopTarget) === request) settlingStops.current.delete(stopTarget);
      setCancelSettlingRevision((value) => value + 1);
    };
  }
  return { stopTurn, stopView, stopRunning, stopKey, isStopSettling, beginStop };
}
