import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useReducer, useRef, useState, useSyncExternalStore } from "react";
import type { PointerEvent as ReactPointerEvent } from "react";
import { createPortal } from "react-dom";
import { ExternalLink, FolderOpen, MessageSquare, Languages, Pin, Sparkles, Volume2, X } from "lucide-react";
import { app } from "../lib/bridge";
import { selectionPathCandidate } from "../lib/selectionPathCandidate";
import { uniqueLocalLinkTargetFromRange } from "../lib/localLinkSelection";
import { ContextMenu, type ContextMenuPoint } from "./ContextMenu";
import { Markdown } from "./Markdown";
import { MarkdownImageTabContext } from "./MarkdownImageContext";
import { TranscriptPresentationProvider } from "./TranscriptPresentationContext";
import { messageSelectionContextText, TRANSCRIPT_COPY_FAILED_EVENT } from "../lib/messageSelectionCopy";
import { writeClipboardText } from "../lib/clipboard";
import {
  cancelSpeech,
  findVoiceFor,
  primeSpeechVoices,
  segmentSpeakText,
  speakLangDisplayName,
  speakSegments,
  speechAvailability,
  MAX_SPEAK_CHARS,
  type SpeakLang,
} from "../lib/speech";
// tl1817: MiMo TTS transport (lab-gated). The tl1815 system chain above is
// untouched and stays the standing fallback for every MiMo failure.
import { cancelMimoTts, speakViaMimo } from "../lib/mimoTts";
import { useMimoTtsEnabled } from "../lib/mimoTtsPreference";
import {
  detectShortcutPlatform,
  formatShortcutCombo,
  onShortcutsChanged,
  resolvedShortcutCombo,
  useGlobalShortcut,
} from "../lib/keyboardShortcuts";
import { useT } from "../lib/i18n";
import type { DictKey } from "../lib/i18n";
import { transcriptSelectionStore } from "../lib/transcriptSelectionStore";
import {
  domRangeForTranscriptOffsets,
  projectTranscriptSelectableDom,
  resolveSelectionRangeAnchor,
  resolveSelectionRangeAnchorRect,
  rowKeyForNode,
  selectionAnchorFromRect,
  transcriptSelectionPointClientRect,
  TRANSCRIPT_ROW_SELECTOR,
  TRANSCRIPT_SELECTABLE_SELECTOR,
  type SelectionAnchorPoint,
} from "../lib/transcriptSelectionDom";
import { useToast } from "../lib/toast";

// tl1709: the result card title/aria-label used to be a two-way ternary over
// translate/explain; the speak action joins the card family (visible failure
// notices + speaking indicator), so the titles move to one authoritative map.
type QuickActionKind = "translate" | "explain" | "speak";
const QUICK_ACTION_TITLES: Record<QuickActionKind, DictKey> = {
  translate: "selection.quickAction.translate",
  explain: "selection.quickAction.explain",
  speak: "selection.quickAction.speak",
};

// Vite loads this beside the already-lazy selection menu chunk. The direct
// tsx unit-test runner has no CSS loader, so it deliberately leaves MODE unset.
if (import.meta.env?.MODE) void import("./TranscriptSelectionMenu.css");

type SelectionAction =
  // tl2573: linkTarget is the real target of the ONE local link the selection
  // lies inside (null when ambiguous / not in a link). The open/reveal actions
  // use it instead of recognising a path from the selected words, so selecting
  // a title like "主报告" still opens its file and a title that merely looks
  // like another path can never redirect the action.
  | { kind: "native"; text: string; point: SelectionAnchorPoint; linkTarget?: string | null }
  | { kind: "logical"; snapshotId: number; sourceTabId: string; point: SelectionAnchorPoint };

const ACTION_EDGE_GAP = 8;
const QUICK_CARD_FLIP_OFFSET = 8;
export const QUICK_CARD_LONG_PRESS_MS = 220;
// tl1929 (tl1898 打回真机复盘): pointer slop is per-input-type. A mouse never
// drifts 6px between down and the timer, but a real finger on a scaled
// WebView2 touchscreen routinely does — the shared 6px slop used to cancel the
// pending session before the long-press timer ever fired (synthetic tests
// dispatch exact coordinates and never tremor, so they could not catch it).
const QUICK_CARD_LONG_PRESS_TOLERANCE_PX = 6;
const QUICK_CARD_LONG_PRESS_TOLERANCE_PX_TOUCH = 12;
// tl1898r2: Mouse drag on the non-body chrome (head / card padding) activates
// immediately once pointer movement crosses this small slop — desktop users
// see `cursor: grab` and drag straight away without holding stationary for
// 220ms. Body text still requires stationary hold so normal mouse text
// selection inside the card is never hijacked.
const QUICK_CARD_MOUSE_DRAG_THRESHOLD_PX = 4;
const QUICK_CARD_INTERACTIVE_SELECTOR = "button, a, input, textarea, select, [role='button']";
const QUICK_CARD_BODY_SELECTOR = ".transcript-selection-result-card__body";
// tl2022 D: a speaking session with no engine progress for this long is dead
// (hung WebView2 synth / hung mimo synthesis) — the toggle would forever read
// "stop" while nothing sounds, and only an app restart used to recover it.
// The next toggle click hard-resets such a session into a fresh start.
export const SPEAKING_STALE_MS = 10_000;

function clampCoord(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max);
}

/**
 * tl1898: Clamp a floating card coordinate inside the current viewport using
 * the same EDGE_GAP = 8 contract as AnchoredPopover.
 */
export function clampQuickCardPoint(
  point: ContextMenuPoint,
  cardSize: { width: number; height: number },
  viewport: { width: number; height: number },
  edgeGap = ACTION_EDGE_GAP,
): ContextMenuPoint {
  const maxLeft = Math.max(edgeGap, viewport.width - cardSize.width - edgeGap);
  const maxTop = Math.max(edgeGap, viewport.height - cardSize.height - edgeGap);
  return {
    left: clampCoord(point.left, edgeGap, maxLeft),
    top: clampCoord(point.top, edgeGap, maxTop),
  };
}

/**
 * tl1898 / tl1949: Flip-then-clamp positioning shared by both the floating
 * selection toolbar and the quick-action result card (mirrors AnchoredPopover's
 * "flip" placement): prefer below the anchor, flip cleanly above the last
 * selected line (`flipAboveTop`) when the bottom edge would overflow and above
 * has room, otherwise clamp inside the viewport so low-resolution screens never
 * clip the overlay.
 */
export function computeSelectionOverlayPosition(
  anchor: SelectionAnchorPoint,
  overlaySize: { width: number; height: number },
  viewport: { width: number; height: number },
  edgeGap = ACTION_EDGE_GAP,
  flipOffset = QUICK_CARD_FLIP_OFFSET,
): ContextMenuPoint {
  const maxLeft = Math.max(edgeGap, viewport.width - overlaySize.width - edgeGap);
  const maxTop = Math.max(edgeGap, viewport.height - overlaySize.height - edgeGap);
  const left = clampCoord(anchor.left, edgeGap, maxLeft);
  const fitsBelow = anchor.top + overlaySize.height <= viewport.height - edgeGap;
  const flipReferenceTop = anchor.flipAboveTop ?? anchor.top;
  const aboveTop = flipReferenceTop - overlaySize.height - flipOffset;
  const rawTop = fitsBelow
    ? anchor.top
    : aboveTop >= edgeGap
    ? aboveTop
    : maxTop;
  return {
    left,
    top: clampCoord(rawTop, edgeGap, maxTop),
  };
}

/**
 * tl1898: Flip-then-clamp positioning for the quick-action result card.
 * Delegates to the shared `computeSelectionOverlayPosition` SSOT.
 */
export function computeQuickCardPosition(
  anchor: SelectionAnchorPoint,
  cardSize: { width: number; height: number },
  viewport: { width: number; height: number },
  edgeGap = ACTION_EDGE_GAP,
  flipOffset = QUICK_CARD_FLIP_OFFSET,
): ContextMenuPoint {
  return computeSelectionOverlayPosition(anchor, cardSize, viewport, edgeGap, flipOffset);
}

type SelectionActionOverlayState = {
  phase: "closed" | "positioning" | "open";
  action: SelectionAction | null;
  point: ContextMenuPoint;
  revision: number;
};

type SelectionActionOverlayEvent =
  | { type: "show"; action: SelectionAction }
  | { type: "positioned"; point: ContextMenuPoint; revision: number }
  | { type: "close" }
  | { type: "reset" };

const INITIAL_ACTION_OVERLAY_STATE: SelectionActionOverlayState = {
  phase: "closed",
  action: null,
  point: { left: -10_000, top: -10_000 },
  revision: 0,
};

function selectionActionOverlayReducer(
  state: SelectionActionOverlayState,
  event: SelectionActionOverlayEvent,
): SelectionActionOverlayState {
  switch (event.type) {
    case "show":
      return {
        ...state,
        phase: "positioning",
        action: event.action,
        revision: state.revision + 1,
      };
    case "positioned":
      if (state.phase !== "positioning" || state.revision !== event.revision || !state.action) return state;
      return { ...state, phase: "open", point: event.point };
    case "close":
    case "reset":
      if (!state.action) return state;
      // Keep the last painted coordinates while hidden. Moving a detached or
      // transparent fixed layer during native selection churn is one of the
      // WebView2 stale-pixel triggers this stable host avoids.
      return { ...state, phase: "closed", action: null };
  }
}

export function TranscriptSelectionMenu({
  enabled = true,
  resetKey,
  tabId,
  onAddToChat,
  onQuickAction,
}: {
  enabled?: boolean;
  resetKey?: string | number;
  /** 任务 1060：探针的目标会话（相对路径按该会话的项目根解析）。缺省回落 resetKey（两处挂载点里它就是 activeTabId）。 */
  tabId?: string;
  onAddToChat?: (text: string) => void;
  /** Task 369: runs the one-shot side query; result renders in the floating card.
   *  tl2053 B2：原 quickActionsEnabled prop（store-fed; prop overrides for tests）
   *  随 experimental_selection_actions 撤开关退役删除——悬浮卡恒渲染。 */
  onQuickAction?: (action: string, text: string, contextText: string) => Promise<string>;
}) {
  const t = useT();
  const { showToast } = useToast();
  const logicalSnapshot = useSyncExternalStore(
    transcriptSelectionStore.subscribe,
    transcriptSelectionStore.getSnapshot,
    transcriptSelectionStore.getSnapshot,
  );
  const [menu, setMenu] = useState<SelectionAction | null>(null);
  const [actionOverlay, dispatchActionOverlay] = useReducer(
    selectionActionOverlayReducer,
    INITIAL_ACTION_OVERLAY_STATE,
  );
  const action = actionOverlay.action;
  const actionOverlayStateRef = useRef(actionOverlay);
  actionOverlayStateRef.current = actionOverlay;
  const actionRef = useRef<HTMLDivElement>(null);
  const dismissedRef = useRef<string | number | null>(null);
  const previousResetKeyRef = useRef(resetKey);
  const activeResetKeyRef = useRef(resetKey);
  activeResetKeyRef.current = resetKey;
  const shortcutPlatform = useMemo(() => detectShortcutPlatform(), []);
  const [shortcutRevision, setShortcutRevision] = useState(0);
  useEffect(() => onShortcutsChanged(() => setShortcutRevision((value) => value + 1)), []);

  const closeAction = useCallback(() => {
    dispatchActionOverlay({ type: "close" });
  }, []);

  const showAction = useCallback((nextAction: SelectionAction) => {
    dispatchActionOverlay({ type: "show", action: nextAction });
  }, []);

  const resetAction = useCallback(() => {
    dispatchActionOverlay({ type: "reset" });
  }, []);

  const reportCopyFailure = useCallback(() => {
    showToast(t("diag.copyFailed"), "error");
  }, [showToast, t]);

  useEffect(() => {
    const onFailure = () => reportCopyFailure();
    document.addEventListener(TRANSCRIPT_COPY_FAILED_EVENT, onFailure);
    return () => document.removeEventListener(TRANSCRIPT_COPY_FAILED_EVENT, onFailure);
  }, [reportCopyFailure]);

  useEffect(() => {
    if (previousResetKeyRef.current === resetKey) return;
    previousResetKeyRef.current = resetKey;
    dismissedRef.current = null;
    setMenu(null);
    resetAction();
    document.getSelection()?.removeAllRanges();
    transcriptSelectionStore.clear("tab-switch");
  }, [resetAction, resetKey]);

  const resolveLogical = useCallback(async (selection: Extract<SelectionAction, { kind: "logical" }>) => {
    const text = await transcriptSelectionStore.resolveText(selection.snapshotId);
    if (
      !text
      || !transcriptSelectionStore.isCurrent(selection.snapshotId, selection.sourceTabId)
      || String(activeResetKeyRef.current ?? "") !== selection.sourceTabId
    ) return null;
    return text;
  }, []);
  // Task 369 → tl2053 B2（用户图6）：选区快捷操作撤开关恒开——原
  // experimental_selection_actions 门与 selectionActionsPreference store 随
  // 「输入与选区」页整页移除退役（悬浮卡恒渲染）。
  const quickActionsEnabled = true;
  const [quickAction, setQuickAction] = useState<QuickActionKind | null>(null);
  const [quickResult, setQuickResult] = useState("");
  const [quickError, setQuickError] = useState(false);
  const [quickPinned, setQuickPinned] = useState(false);
  // tl1898: independent viewport-clamped position for the result card so it
  // never overflows low-resolution screens, plus manual drag override state.
  const quickCardRef = useRef<HTMLDivElement>(null);
  const [quickCardAnchor, setQuickCardAnchor] = useState<SelectionAnchorPoint | null>(null);
  const [quickCardPos, setQuickCardPos] = useState<ContextMenuPoint | null>(null);
  const quickCardPosRef = useRef<ContextMenuPoint | null>(null);
  quickCardPosRef.current = quickCardPos;
  const quickCardDraggedRef = useRef(false);
  const [quickCardDragging, setQuickCardDragging] = useState(false);
  const quickCardDragSessionRef = useRef<{
    pointerId: number;
    pointerType: string;
    startX: number;
    startY: number;
    originLeft: number;
    originTop: number;
    active: boolean;
    timerId: number | null;
    cleanupListeners: (() => void) | null;
  } | null>(null);

  const stopQuickCardDragSession = useCallback(() => {
    const session = quickCardDragSessionRef.current;
    if (!session) return;
    if (session.timerId !== null) window.clearTimeout(session.timerId);
    session.cleanupListeners?.();
    if (session.active) {
      try {
        if (quickCardRef.current?.hasPointerCapture?.(session.pointerId)) {
          quickCardRef.current.releasePointerCapture(session.pointerId);
        }
      } catch { /* pointer capture is best-effort */ }
    }
    quickCardDragSessionRef.current = null;
    setQuickCardDragging(false);
  }, []);
  // tl1709: read-aloud toggle state. Ref mirrors the state so the click
  // handler never acts on a stale closure while an utterance is playing.
  const [speaking, setSpeaking] = useState(false);
  const speakingRef = useRef(false);
  // tl2022 B/D: settle ownership + engine-progress freshness. The generation
  // counter pins each speak session so a late settle from a superseded or
  // cancelled request can never clobber a newer session's toggle state; the
  // progress stamp (refreshed by engine heartbeats) feeds the stale-toggle
  // self-heal below.
  const speakGenerationRef = useRef(0);
  const speakingProgressRef = useRef(0);
  const setSpeakingState = useCallback((value: boolean) => {
    speakingRef.current = value;
    if (value) speakingProgressRef.current = Date.now();
    setSpeaking(value);
  }, []);
  // tl1817: the MiMo TTS lab gate mirrors into a ref so the click handler
  // never acts on a stale closure while a read is in flight (speakingRef
  // pattern above).
  const mimoTtsEnabled = useMimoTtsEnabled();
  const mimoTtsRef = useRef(mimoTtsEnabled);
  mimoTtsRef.current = mimoTtsEnabled;
  const quickActionRef = useRef<((action: string, text: string, contextText: string) => Promise<string>) | null>(null);
  const addShortcut = useMemo(
    () => formatShortcutCombo(resolvedShortcutCombo("selection.addToChat", shortcutPlatform), shortcutPlatform),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [shortcutPlatform, shortcutRevision],
  );

  const QUICK_TEXT_CAP = 9000; // ~3k tokens CJK-heavy; longer selections truncate
  const QUICK_CONTEXT_CAP = 3000; // ~3k CJK tokens (task 369 spec)

  const runQuickAction = useCallback(async (kind: "translate" | "explain", selection: SelectionAction) => {
    quickCardDraggedRef.current = false;
    setQuickCardAnchor(selection.point);
    const text = selection.kind === "native"
      ? selection.text
      : await resolveLogical(selection);
    if (!text) {
      // Task 514: a selection that no longer resolves (logical snapshot
      // cleared or superseded between toolbar-open and the click) used to
      // end here silently — the click did nothing at all ("clicked, no
      // floating window", the last silent path of the 369 chain). Every
      // quick-action click must land in a visible card; fail visibly.
      setQuickAction(kind);
      setQuickError(true);
      setQuickResult(t("selection.quickAction.unavailable"));
      return;
    }
    const truncated = text.length > QUICK_TEXT_CAP;
    const body = truncated ? text.slice(0, QUICK_TEXT_CAP) : text;
    // Neighbor context: the selection's own row text already rides in `body`;
    // the surrounding-window scrape is DOM-local and stays within the cap.
    let contextText = "";
    try {
      const container = actionRef.current?.closest(".transcript") ?? document.querySelector("[data-surface=\"transcript\"]");
      contextText = truncated ? "" : (container?.textContent ?? "").slice(0, QUICK_CONTEXT_CAP);
    } catch { /* context scrape is best-effort */ }
    setQuickAction(kind);
    setQuickResult("");
    setQuickError(false);
    try {
      const runner = onQuickAction ?? quickActionRef.current ?? (async () => "");
      const result = await runner(kind, body, contextText);
      let next = result || t("selection.quickAction.empty");
      if (truncated) next = next + "\n\n" + t("selection.quickAction.truncated");
      setQuickResult(next);
      if (quickError) setQuickError(false);
    } catch {
      setQuickError(true);
      setQuickResult(t("selection.quickAction.failed"));
    }
  }, [onQuickAction, resolveLogical, t]);

  const closeQuickCard = useCallback(() => {
    // tl1709: closing the card always stops the read-aloud — the speaking
    // card is the read-aloud surface, so Escape / click-away / a new action
    // all double as "stop" without hunting for the toolbar button.
    // tl1817: the MiMo playback element cancels with the same close.
    // tl2022 B: the close must also land the speaking toggle. The MiMo
    // "cancelled" outcome never settles on its own (its resolve arrives after
    // this close), so the card going away IS the settle — leaving
    // speaking=true here re-created the toggle deadlock (every later click
    // read as "stop"; sound only returned after an app restart).
    cancelSpeech();
    cancelMimoTts();
    setSpeakingState(false);
    stopQuickCardDragSession();
    quickCardDraggedRef.current = false;
    setQuickCardAnchor(null);
    setQuickCardPos(null);
    setQuickAction(null);
    setQuickResult("");
    setQuickError(false);
    setQuickPinned(false);
  }, [setSpeakingState]);

  // tl1709: read-aloud runs entirely in the frontend (Web Speech API) — no
  // onQuickAction bridge, no LLM. Toggle first (stopping must work even when
  // the selection has since gone stale), then the visible-failure ladder, then
  // the actual utterance. Every failure lands in the result card like the
  // translate/explain paths do; nothing fails silently.
  // tl1815: the ladder is availability-first, not language-first — a missing
  // pack for one language degrades to engine best-effort plus a visible
  // install-guidance line instead of refusing to read at all. Only an
  // unsupported environment or zero voices remains a hard stop.
  const runSpeak = useCallback((selection: SelectionAction | null) => {
    if (speakingRef.current) {
      // tl2022 D: stale-toggle self-heal. A session whose engine has gone
      // silent past SPEAKING_STALE_MS is a dead session (hung WebView2 synth,
      // hung mimo synthesis) — "stop" would stop nothing. Hard-reset the dead
      // session (closeQuickCard cancels both engines and lands the toggle)
      // and fall through to a fresh start instead.
      if (Date.now() - speakingProgressRef.current > SPEAKING_STALE_MS) {
        speakGenerationRef.current += 1;
        closeQuickCard();
      } else {
        setSpeakingState(false);
        closeQuickCard();
        return;
      }
    }
    if (!selection) return;
    quickCardDraggedRef.current = false;
    setQuickCardAnchor(selection.point);
    void (async () => {
      // tl2022 B: pin this session's generation — a late settle from a
      // superseded or cancelled request must never kill a newer session's
      // toggle state.
      const generation = ++speakGenerationRef.current;
      const text = selection.kind === "native"
        ? selection.text
        : await resolveLogical(selection);
      if (!text) {
        setQuickAction("speak");
        setQuickError(true);
        setQuickResult(t("selection.quickAction.unavailable"));
        return;
      }
      const truncated = text.length > MAX_SPEAK_CHARS;
      const body = truncated ? text.slice(0, MAX_SPEAK_CHARS) : text;
      const segments = segmentSpeakText(body);
      // Degradation guidance: every segment language without an installed
      // pack still reads (engine lang-hint best effort) but must say so in
      // the card — the user learns how to get the proper voice.
      const missingLangs = [...new Set<SpeakLang>(segments.map((segment) => segment.lang))]
        .filter((lang) => !findVoiceFor(lang));
      const settleSpeaking = () => {
        // Natural end or error: settle the toggle and drop the speaking card.
        // tl2022 B: only the owning generation settles — a superseded
        // request's late "cancelled"/"played" resolve arriving after a newer
        // speak started must not reset the newer session.
        if (speakingRef.current && speakGenerationRef.current === generation) {
          setSpeakingState(false);
          closeQuickCard();
        }
      };
      // tl2022 D: engine-progress heartbeat — live playback keeps the toggle
      // stoppable; silence past SPEAKING_STALE_MS marks the session stale.
      const markProgress = () => {
        speakingProgressRef.current = Date.now();
      };
      // tl1817: MiMo transport rides AHEAD of the system availability ladder
      // — a machine with zero system voices can still read via MiMo. The
      // whole (capped) selection rides ONE chat/completions request: a single
      // bilingual voice makes the tl1815 per-language runs moot on this path,
      // while the segment queue below stays untouched as the standing
      // fallback (same segments, same voice ladder, gate-off path unchanged).
      if (mimoTtsRef.current) {
        setQuickAction("speak");
        setQuickError(false);
        setQuickResult([
          t("selection.quickAction.speaking"),
          truncated ? t("selection.quickAction.truncated") : "",
        ].filter(Boolean).join("\n"));
        setSpeakingState(true);
        const outcome = await speakViaMimo(body, markProgress);
        if (outcome === "played") {
          settleSpeaking();
          return;
        }
        if (outcome === "cancelled") {
          // tl2022 B: the cancelled outcome never settled — a stop that
          // bypassed closeQuickCard (or raced its setState) left speaking
          // stuck true, deadlocking the toggle behind the dead session.
          settleSpeaking();
          return;
        }
        // failed (no key / 401 / network / malformed): visible degrade line,
        // then the pre-existing system ladder — never a silent drop.
        const degradedAvailability = speechAvailability();
        if (degradedAvailability !== "ready") {
          setQuickError(true);
          setQuickResult(t(
            degradedAvailability === "unsupported"
              ? "selection.quickAction.speechUnsupported"
              : "selection.quickAction.speechNoVoices",
          ));
          setSpeakingState(false);
          return;
        }
        setSpeakingState(true);
        setQuickError(false);
        setQuickResult([
          t("selection.quickAction.speaking"),
          t("selection.quickAction.mimoDegraded"),
          truncated ? t("selection.quickAction.truncated") : "",
          ...missingLangs.map((lang) => t(
            "selection.quickAction.speechVoiceMissingHint",
            { lang: speakLangDisplayName(lang) },
          )),
        ].filter(Boolean).join("\n"));
        speakSegments(segments, settleSpeaking, markProgress);
        return;
      }
      const availability = speechAvailability();
      if (availability !== "ready") {
        setQuickAction("speak");
        setQuickError(true);
        setQuickResult(t(
          availability === "unsupported"
            ? "selection.quickAction.speechUnsupported"
            : "selection.quickAction.speechNoVoices",
        ));
        return;
      }
      setQuickAction("speak");
      setQuickError(false);
      // Same notice contract as the translate/explain paths: a capped payload
      // is always visible in the card, never silently clipped; the guidance
      // joins the speaking notice instead of replacing it.
      const notices = [
        t("selection.quickAction.speaking"),
        truncated ? t("selection.quickAction.truncated") : "",
        ...missingLangs.map((lang) => t(
          "selection.quickAction.speechVoiceMissingHint",
          { lang: speakLangDisplayName(lang) },
        )),
      ].filter(Boolean);
      setQuickResult(notices.join("\n"));
      setSpeakingState(true);
      speakSegments(segments, settleSpeaking, markProgress);
    })();
  }, [closeQuickCard, resolveLogical, setSpeakingState, t]);

  // tl1709: prime the (async-loading) voice list on mount so the click-time
  // support check rarely races Chromium's voice enumeration, and stop any
  // playback when the menu unmounts (tab switch, session close).
  useEffect(() => {
    primeSpeechVoices();
    // tl1817: the MiMo playback element stops with the menu surface too.
    return () => {
      stopQuickCardDragSession();
      cancelSpeech();
      cancelMimoTts();
    };
  }, [stopQuickCardDragSession]);

  const repositionQuickCard = useCallback(() => {
    if (quickAction == null) return;
    const card = quickCardRef.current;
    const rect = card?.getBoundingClientRect();
    const cardSize = {
      width: rect?.width ?? 0,
      height: rect?.height ?? 0,
    };
    const viewport = {
      width: window.innerWidth,
      height: window.innerHeight,
    };
    if (quickCardDraggedRef.current && quickCardPosRef.current) {
      const clamped = clampQuickCardPoint(quickCardPosRef.current, cardSize, viewport);
      if (clamped.left !== quickCardPosRef.current.left || clamped.top !== quickCardPosRef.current.top) {
        setQuickCardPos(clamped);
      }
      return;
    }
    const anchor = quickCardAnchor ?? actionOverlayStateRef.current.point;
    const next = computeQuickCardPosition(anchor, cardSize, viewport);
    setQuickCardPos((prev) => (prev && prev.left === next.left && prev.top === next.top ? prev : next));
  }, [quickAction, quickCardAnchor]);

  useLayoutEffect(() => {
    if (quickAction == null) return;
    repositionQuickCard();
  }, [quickAction, quickResult, quickError, repositionQuickCard]);

  // tl1958 (补做 tl1930③): reuse the main-conversation Markdown pipeline for
  // translate/explain result cards; geometryChanged re-runs repositionQuickCard
  // in the same pre-paint commit if async block hydration changes card height.
  const quickCardPresentation = useMemo(
    () => ({
      gestureActive: false,
      windowed: true,
      geometryChanged: repositionQuickCard,
    }),
    [repositionQuickCard],
  );

  const handleQuickCardPointerDown = useCallback((event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.pointerType === "mouse" && event.button !== 0) return;
    const target = event.target instanceof Element ? event.target : null;
    if (target?.closest(QUICK_CARD_INTERACTIVE_SELECTOR)) return;
    stopQuickCardDragSession();
    const card = quickCardRef.current;
    const rect = card?.getBoundingClientRect();
    const origin = quickCardPosRef.current ?? {
      left: rect?.left ?? 0,
      top: rect?.top ?? 0,
    };
    const pointerId = event.pointerId;
    const pointerType = event.pointerType;
    const isBodyTarget = Boolean(target?.closest(QUICK_CARD_BODY_SELECTOR));
    const immediateMouseDrag = pointerType === "mouse" && !isBodyTarget;
    const startX = event.clientX;
    const startY = event.clientY;
    const session = {
      pointerId,
      pointerType,
      startX,
      startY,
      originLeft: origin.left,
      originTop: origin.top,
      active: false,
      timerId: null as number | null,
      cleanupListeners: null as (() => void) | null,
    };

    const activateSession = () => {
      if (quickCardDragSessionRef.current !== session || session.active) return;
      if (session.timerId !== null) {
        window.clearTimeout(session.timerId);
        session.timerId = null;
      }
      session.active = true;
      quickCardDraggedRef.current = true;
      setQuickCardDragging(true);
      try {
        quickCardRef.current?.setPointerCapture?.(pointerId);
      } catch { /* pointer capture is best-effort; window listeners stay active */ }
      try {
        document.getSelection()?.removeAllRanges();
      } catch { /* ignore */ }
    };

    const onMove = (moveEvent: PointerEvent) => {
      if (moveEvent.pointerId !== pointerId) return;
      const dx = moveEvent.clientX - session.startX;
      const dy = moveEvent.clientY - session.startY;
      if (!session.active) {
        const dist = Math.hypot(dx, dy);
        if (immediateMouseDrag) {
          if (dist < QUICK_CARD_MOUSE_DRAG_THRESHOLD_PX) return;
          activateSession();
        } else {
          const tolerance = session.pointerType === "touch"
            ? QUICK_CARD_LONG_PRESS_TOLERANCE_PX_TOUCH
            : QUICK_CARD_LONG_PRESS_TOLERANCE_PX;
          if (dist > tolerance) {
            stopQuickCardDragSession();
          }
          return;
        }
      }
      moveEvent.preventDefault();
      const cardRect = quickCardRef.current?.getBoundingClientRect();
      const next = clampQuickCardPoint(
        { left: session.originLeft + dx, top: session.originTop + dy },
        { width: cardRect?.width ?? 0, height: cardRect?.height ?? 0 },
        { width: window.innerWidth, height: window.innerHeight },
      );
      setQuickCardPos(next);
    };

    const onEnd = (endEvent: PointerEvent) => {
      if (endEvent.pointerId !== pointerId) return;
      stopQuickCardDragSession();
    };

    const onBlur = () => {
      stopQuickCardDragSession();
    };

    window.addEventListener("pointermove", onMove, { passive: false });
    window.addEventListener("pointerup", onEnd);
    window.addEventListener("pointercancel", onEnd);
    window.addEventListener("blur", onBlur);
    session.cleanupListeners = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onEnd);
      window.removeEventListener("pointercancel", onEnd);
      window.removeEventListener("blur", onBlur);
    };

    session.timerId = window.setTimeout(() => {
      activateSession();
    }, QUICK_CARD_LONG_PRESS_MS);

    quickCardDragSessionRef.current = session;
  }, [stopQuickCardDragSession]);

  useEffect(() => {
    if (quickAction == null) return;
    window.addEventListener("resize", repositionQuickCard);
    return () => window.removeEventListener("resize", repositionQuickCard);
  }, [quickAction, repositionQuickCard]);

  useEffect(() => {
    if (quickAction == null) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") { closeQuickCard(); closeAction(); }
    };
    const onDown = (event: MouseEvent) => {
      if (quickPinned) return;
      if (actionRef.current?.contains(event.target as Node)) return;
      if ((event.target as HTMLElement)?.closest?.(".transcript-selection-result-card")) return;
      closeQuickCard();
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("mousedown", onDown);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("mousedown", onDown);
    };
  }, [quickAction, quickPinned, closeQuickCard, closeAction]);

  const copySelection = useCallback(async (selection: SelectionAction) => {
    if (selection.kind === "native") {
      const native = document.getSelection();
      const rangeSnapshot = native && !native.isCollapsed ? {
        anchorNode: native.anchorNode,
        anchorOffset: native.anchorOffset,
        focusNode: native.focusNode,
        focusOffset: native.focusOffset,
      } : null;
      const copied = await writeClipboardText(selection.text);
      const current = document.getSelection();
      if (!copied) {
        reportCopyFailure();
        return;
      }
      if (
        rangeSnapshot
        && current
        && !current.isCollapsed
        && current.anchorNode === rangeSnapshot.anchorNode
        && current.anchorOffset === rangeSnapshot.anchorOffset
        && current.focusNode === rangeSnapshot.focusNode
        && current.focusOffset === rangeSnapshot.focusOffset
      ) current.removeAllRanges();
      return;
    }
    const text = await resolveLogical(selection);
    if (!text) return;
    const copied = await writeClipboardText(text);
    if (!transcriptSelectionStore.isCurrent(selection.snapshotId, selection.sourceTabId)) return;
    if (!copied) {
      reportCopyFailure();
      return;
    }
    transcriptSelectionStore.clear("copy");
    closeAction();
  }, [closeAction, reportCopyFailure, resolveLogical]);

  const addSelectionToChat = useCallback(async () => {
    if (!action || !onAddToChat) return;
    if (action.kind === "native") {
      document.getSelection()?.removeAllRanges();
      closeAction();
      onAddToChat(action.text);
      return;
    }
    const text = await resolveLogical(action);
    if (!text) return;
    transcriptSelectionStore.clear("add-to-chat");
    closeAction();
    onAddToChat(text);
  }, [action, closeAction, onAddToChat, resolveLogical]);

  useGlobalShortcut(
    "selection.addToChat",
    () => { void addSelectionToChat(); },
    [],
    Boolean(action) && enabled && Boolean(onAddToChat),
  );

  // ── 任务 1060：选中文字是路径时增「用默认应用打开 / 打开所在目录」两项 ──
  // 前端形态预筛（selectionPathCandidate）只过滤明显不像路径的文字；
  // 存在性与可开性由后端探针权威判定（与 opener 家族同款门禁）：
  // 探针返回空串 = 不显示（不存在的路径、Global 会话的相对路径、可执行目标…）。
  // 异步竞态用修订号收口：菜单关/换选区后，迟到的一律作废。
  // tl2573：选区落在唯一一个本地链接内时，候选改取该链接自身的目标
  // （data-local-path），不按选中文字反查；跨链接/混入正文 → 无候选。
  const probeTabId = tabId ?? String(resetKey ?? "");
  const outerMarkdownTabId = useContext(MarkdownImageTabContext);
  const markdownTabId = probeTabId || outerMarkdownTabId;
  const [openablePath, setOpenablePath] = useState<string | null>(null);
  const pathProbeRevisionRef = useRef(0);
  useEffect(() => {
    if (!action) {
      setOpenablePath(null);
      return;
    }
    const revision = ++pathProbeRevisionRef.current;
    let cancelled = false;
    void (async () => {
      let text = "";
      let linkTarget: string | null = null;
      if (action.kind === "native") {
        text = action.text;
        linkTarget = action.linkTarget ?? null;
      } else {
        text = (await transcriptSelectionStore.resolveText(action.snapshotId)) ?? "";
        if (cancelled || revision !== pathProbeRevisionRef.current) return;
        linkTarget = logicalSelectionLinkTarget(action.snapshotId);
      }
      if (cancelled || revision !== pathProbeRevisionRef.current) return;
      const candidate = linkTarget ? { path: linkTarget } : selectionPathCandidate(text);
      if (!candidate) {
        setOpenablePath(null);
        return;
      }
      try {
        const resolved = await app.ResolveOpenablePathForTab(probeTabId, candidate.path);
        if (cancelled || revision !== pathProbeRevisionRef.current) return;
        setOpenablePath(resolved || null);
      } catch {
        if (!cancelled) setOpenablePath(null);
      }
    })();
    return () => { cancelled = true; };
  }, [action, probeTabId]);

  const dismissAfterPathAction = useCallback((selection: SelectionAction) => {
    if (selection.kind === "native") {
      document.getSelection()?.removeAllRanges();
    } else {
      transcriptSelectionStore.clear("open-path");
    }
    closeAction();
  }, [closeAction]);

  const openPathWithDefaultApp = useCallback(() => {
    if (!openablePath || !action) return;
    void app.OpenLocalPath(openablePath).catch((error) => {
      showToast(t("externalOpener.failed", { name: t("externalOpener.openDefault"), error: localPathErrorText(error) }), "error");
    });
    dismissAfterPathAction(action);
  }, [openablePath, action, dismissAfterPathAction, showToast, t]);

  const revealOpenablePath = useCallback(() => {
    if (!openablePath || !action) return;
    void app.RevealPath(openablePath).catch((error) => {
      showToast(t("externalOpener.failed", { name: t("externalOpener.reveal"), error: localPathErrorText(error) }), "error");
    });
    dismissAfterPathAction(action);
  }, [openablePath, action, dismissAfterPathAction, showToast, t]);

  useLayoutEffect(() => {
    if (actionOverlay.phase !== "positioning" || !action) return;
    const revision = actionOverlay.revision;
    const rect = actionRef.current?.getBoundingClientRect();
    if (!rect) {
      dispatchActionOverlay({ type: "positioned", point: action.point, revision });
      return;
    }
    dispatchActionOverlay({
      type: "positioned",
      revision,
      point: computeSelectionOverlayPosition(
        action.point,
        { width: rect.width, height: rect.height },
        { width: window.innerWidth, height: window.innerHeight },
      ),
    });
  }, [action, actionOverlay.phase, actionOverlay.revision]);

  useEffect(() => {
    if (!enabled || !onAddToChat || logicalSnapshot.mode !== "logical-settled") {
      if (action?.kind === "logical") closeAction();
      return;
    }
    if (logicalSnapshot.tabId !== String(resetKey ?? "") || !logicalSnapshot.focus) return;
    if (dismissedRef.current === logicalSnapshot.id) return;
    const rect = transcriptSelectionPointClientRect(logicalSnapshot.focus);
    showAction({
      kind: "logical",
      snapshotId: logicalSnapshot.id,
      sourceTabId: logicalSnapshot.tabId,
      point: selectionAnchorFromRect(rect),
    });
  }, [action?.kind, closeAction, enabled, logicalSnapshot, onAddToChat, resetKey, showAction]);

  useEffect(() => {
    const onContextMenu = (event: MouseEvent) => {
      if (!enabled || typeof window === "undefined" || !window.runtime) return;
      // tl1929: while a long-press drag session is live, the Windows touch
      // long-press context menu (~500ms stationary) must not pop over the
      // card mid-drag — the drag owns the gesture from 220ms onward.
      if (quickCardDragSessionRef.current?.active) {
        event.preventDefault();
        return;
      }
      const snapshot = transcriptSelectionStore.getSnapshot();
      const rowKey = rowKeyForNode(event.target instanceof Node ? event.target : null);
      if (
        rowKey
        && (snapshot.mode === "logical-dragging" || snapshot.mode === "logical-settled")
        && transcriptSelectionStore.isRowSelected(snapshot.id, rowKey)
      ) {
        event.preventDefault();
        setMenu({
          kind: "logical",
          snapshotId: snapshot.id,
          sourceTabId: snapshot.tabId,
          point: menuPointFromEvent(event),
        });
        return;
      }
      const selected = messageSelectionContextText(document, event.target);
      if (selected == null) return;
      event.preventDefault();
      setMenu({ kind: "native", text: selected, point: menuPointFromEvent(event) });
    };
    document.addEventListener("contextmenu", onContextMenu);
    return () => document.removeEventListener("contextmenu", onContextMenu);
  }, [enabled]);

  useEffect(() => {
    // tl2144 r3：清场语义只属于「完全禁用」。复制-only 模式（协作面：
    // enabled 且无 onAddToChat，见 lib/selectionMenuGate.ts 门拆分）不清
    // 选区——选区是复制的前提，清掉等于砍掉该面唯一通道。
    if (enabled) return;
    setMenu(null);
    resetAction();
    document.getSelection()?.removeAllRanges();
    transcriptSelectionStore.clear("selection-actions-disabled");
  }, [enabled, onAddToChat, resetAction]);

  useEffect(() => {
    // tl2144 r3：划选工具条监听链只看 enabled——复制项不依赖 onAddToChat
    // （复制-only 模式，协作面两面弹出本体的前提）。
    if (!enabled) return;
    let frame: number | null = null;
    const showForTarget = (target: EventTarget | null) => {
      if (transcriptSelectionStore.isLogical()) return;
      const selected = messageSelectionContextText(document, target);
      const selection = document.getSelection();
      const range = selection?.rangeCount ? selection.getRangeAt(selection.rangeCount - 1) : null;
      if (selected == null || !range) {
        dismissedRef.current = null;
        if (actionOverlayStateRef.current.action?.kind === "native") closeAction();
        return;
      }
      if (dismissedRef.current === selected) return;
      dismissedRef.current = null;
      showAction({
        kind: "native",
        text: selected,
        point: resolveSelectionRangeAnchor(range),
        // tl2573: the real target of the single local link this range lies
        // inside (null when it spans links or carries prose outside them).
        linkTarget: uniqueLocalLinkTargetFromRange(range),
      });
    };
    const scheduleShow = (target: EventTarget | null) => {
      if (frame !== null) cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        frame = null;
        showForTarget(target);
      });
    };
    const onPointerUp = (event: PointerEvent) => {
      if (event.button !== 0) return;
      dismissedRef.current = null;
      scheduleShow(event.target);
    };
    const onPointerDown = (event: PointerEvent) => {
      if (event.button !== 0) return;
      const target = event.target instanceof Element ? event.target : null;
      if (target?.closest(".transcript-selection-action")) return;
      if (target?.closest(".transcript-selection-result-card")) return;
      const snapshot = transcriptSelectionStore.getSnapshot();
      if (snapshot.mode === "logical-dragging" || snapshot.mode === "logical-settled") {
        transcriptSelectionStore.clear("new-pointer");
      }
      const selection = document.getSelection();
      if (selection && !selection.isCollapsed) selection.removeAllRanges();
      dismissedRef.current = null;
      closeAction();
    };
    const onKeyUp = (event: KeyboardEvent) => {
      const selection = document.getSelection();
      const target = selection?.focusNode instanceof Element
        ? selection.focusNode
        : selection?.focusNode?.parentElement ?? event.target;
      scheduleShow(target);
    };
    const onSelectionChange = () => {
      if (transcriptSelectionStore.isLogical()) return;
      const selection = document.getSelection();
      if (!selection || selection.isCollapsed || selection.toString().trim() === "") {
        dismissedRef.current = null;
        if (actionOverlayStateRef.current.action?.kind === "native") closeAction();
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      const currentAction = actionOverlayStateRef.current.action;
      if (event.key !== "Escape" || !currentAction) return;
      dismissedRef.current = currentAction.kind === "native" ? currentAction.text : currentAction.snapshotId;
      if (currentAction.kind === "logical") transcriptSelectionStore.clear("escape");
      closeAction();
    };
    const closeNative = () => {
      if (actionOverlayStateRef.current.action?.kind === "native") closeAction();
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("pointerup", onPointerUp);
    document.addEventListener("keyup", onKeyUp);
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("selectionchange", onSelectionChange);
    window.addEventListener("resize", closeNative);
    window.addEventListener("scroll", closeNative, true);
    return () => {
      if (frame !== null) cancelAnimationFrame(frame);
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("pointerup", onPointerUp);
      document.removeEventListener("keyup", onKeyUp);
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("selectionchange", onSelectionChange);
      window.removeEventListener("resize", closeNative);
      window.removeEventListener("scroll", closeNative, true);
    };
  }, [closeAction, enabled, onAddToChat, showAction]);

  return <>
    <ContextMenu
      open={menu != null}
      point={menu?.point ?? null}
      minWidth={140}
      ariaLabel={t("common.copy")}
      items={[{
        key: "copy",
        label: t("common.copy"),
        shortcut: formatShortcutCombo(
          shortcutPlatform === "darwin" ? { key: "c", meta: true } : { key: "c", ctrl: true },
          shortcutPlatform,
        ),
        onSelect: () => {
          if (menu) void copySelection(menu);
          setMenu(null);
        },
      },
      ...(quickActionsEnabled && onQuickAction ? [
        {
          key: "quick-translate",
          label: t("selection.quickAction.translate"),
          onSelect: () => {
            if (menu) void runQuickAction("translate", menu);
            setMenu(null);
          },
        },
        {
          key: "quick-explain",
          label: t("selection.quickAction.explain"),
          onSelect: () => {
            if (menu) void runQuickAction("explain", menu);
            setMenu(null);
          },
        },
      ] : []),
      {
        // tl1709：朗读第三项——不挂实验开关（零配置面），toggle 文案随
        // speaking 状态（与工具条按钮同语义）。
        key: "quick-speak",
        label: speaking ? t("selection.quickAction.stop") : t("selection.quickAction.speak"),
        onSelect: () => {
          if (menu) runSpeak(menu);
          setMenu(null);
        },
      }]}
      onClose={() => setMenu(null)}
    />
    {typeof document !== "undefined" && createPortal(
      <div
        ref={actionRef}
        className="transcript-selection-action"
        data-surface="transcript"
        data-state={actionOverlay.phase}
        role="toolbar"
        aria-hidden={actionOverlay.phase !== "open"}
        aria-label={t("selection.actions")}
        style={{
          left: actionOverlay.point.left,
          top: actionOverlay.point.top,
          visibility: actionOverlay.phase === "open" ? "visible" : "hidden",
          opacity: actionOverlay.phase === "open" ? 1 : 0,
          pointerEvents: actionOverlay.phase === "open" ? "auto" : "none",
          animation: actionOverlay.phase === "open" ? undefined : "none",
        }}
        onMouseDown={(event) => event.preventDefault()}
      >
        {/* tl2144 r3：复制-only 模式（协作面，无 onAddToChat）不渲染「加入
            会话」钮——渲染一个点击即 no-op 的死钮（addSelectionToChat 空守卫
            早退）比不渲染更差；快捷键同款门控见 useGlobalShortcut enabled。 */}
        {onAddToChat && (
          <button
            type="button"
            disabled={actionOverlay.phase !== "open"}
            tabIndex={actionOverlay.phase === "open" ? 0 : -1}
            onClick={() => void addSelectionToChat()}
          >
            <MessageSquare size={14} aria-hidden="true" />
            <span>{t("selection.addToChat")}</span>
            <kbd>{addShortcut}</kbd>
          </button>
        )}
        {quickActionsEnabled && onQuickAction && (
          <>
            <button
              type="button"
              disabled={actionOverlay.phase !== "open"}
              tabIndex={actionOverlay.phase === "open" ? 0 : -1}
              onClick={() => {
                if (actionOverlay.action) void runQuickAction("translate", actionOverlay.action);
              }}
            >
              <Languages size={14} aria-hidden="true" />
              <span>{t("selection.quickAction.translate")}</span>
            </button>
            <button
              type="button"
              disabled={actionOverlay.phase !== "open"}
              tabIndex={actionOverlay.phase === "open" ? 0 : -1}
              onClick={() => {
                if (actionOverlay.action) void runQuickAction("explain", actionOverlay.action);
              }}
            >
              <Sparkles size={14} aria-hidden="true" />
              <span>{t("selection.quickAction.explain")}</span>
            </button>
          </>
        )}
        {/*
         * tl1709：朗读——第三项 quick action（列于翻译/解释之后）。纯前端
         * Web Speech API（零后端零网络），不走 onQuickAction 桥，也不挂
         * experimental_selection_actions 实验开关（零配置面：该开关默认关，
         * 挂上去 = 用户开不出本功能）。toggle 语义：朗读中再点 = 停止。
         */}
        <button
          type="button"
          data-selection-speak-action="toggle"
          disabled={actionOverlay.phase !== "open"}
          tabIndex={actionOverlay.phase === "open" ? 0 : -1}
          onClick={() => {
            runSpeak(actionOverlay.action);
          }}
        >
          <Volume2 size={14} aria-hidden="true" />
          <span>{speaking ? t("selection.quickAction.stop") : t("selection.quickAction.speak")}</span>
        </button>
        {/*
         * 任务 1060：选中文字是已存在的路径时追加两项，文案/图标语义与产物卡片、
         * 右侧边栏同源（OpenLocalPath / RevealPath）。openablePath 为 null 时
         * 整组不渲染——不存在/Global 相对路径/可执行目标零误报。
         */}
        {openablePath && (
          <>
            <button
              type="button"
              data-selection-path-action="open"
              disabled={actionOverlay.phase !== "open"}
              tabIndex={actionOverlay.phase === "open" ? 0 : -1}
              onClick={openPathWithDefaultApp}
            >
              <ExternalLink size={14} aria-hidden="true" />
              <span>{t("externalOpener.openDefault")}</span>
            </button>
            <button
              type="button"
              data-selection-path-action="reveal"
              disabled={actionOverlay.phase !== "open"}
              tabIndex={actionOverlay.phase === "open" ? 0 : -1}
              onClick={revealOpenablePath}
            >
              <FolderOpen size={14} aria-hidden="true" />
              <span>{t("externalOpener.reveal")}</span>
            </button>
          </>
        )}
      </div>,
      document.body,
    )}
    {/*
     * Task 369: the floating result card — action title, pin, close, streamed
     * content region. Dismisses on click-away / new selection / Escape; the
     * pin only keeps the card on screen, it never changes the discard
     * semantics (close = drop; reopening re-requests).
     */}
    {quickAction != null && createPortal(
      <div
        ref={quickCardRef}
        className="transcript-selection-result-card"
        data-pinned={quickPinned ? "true" : undefined}
        data-dragging={quickCardDragging ? "true" : undefined}
        role="dialog"
        aria-label={t(QUICK_ACTION_TITLES[quickAction])}
        onPointerDown={handleQuickCardPointerDown}
        style={{
          left: quickCardPos?.left ?? quickCardAnchor?.left ?? actionOverlay.point.left,
          top: quickCardPos?.top ?? quickCardAnchor?.top ?? actionOverlay.point.top,
        }}
      >
        <div className="transcript-selection-result-card__head">
          <span className="transcript-selection-result-card__title">
            {t(QUICK_ACTION_TITLES[quickAction])}
          </span>
          <button
            type="button"
            className="transcript-selection-result-card__pin"
            aria-pressed={quickPinned}
            aria-label={t("selection.quickAction.pin")}
            onClick={() => setQuickPinned((value) => !value)}
          >
            <Pin size={13} aria-hidden="true" />
          </button>
          <button
            type="button"
            className="transcript-selection-result-card__close"
            aria-label={t("common.close")}
            onClick={closeQuickCard}
          >
            <X size={13} aria-hidden="true" />
          </button>
        </div>
        <div className="transcript-selection-result-card__body" data-state={quickError ? "error" : quickResult ? "done" : "loading"}>
          {quickError
            ? quickResult
            : !quickResult
              ? t("selection.quickAction.thinking")
              : quickAction === "speak" || quickResult.trim() === ""
                ? quickResult
                : (
                  <MarkdownImageTabContext.Provider value={markdownTabId}>
                    <TranscriptPresentationProvider value={quickCardPresentation}>
                      <Markdown text={quickResult} />
                    </TranscriptPresentationProvider>
                  </MarkdownImageTabContext.Provider>
                )}
        </div>
      </div>,
      document.body,
    )}
  </>;
}

// tl2573：虚拟化（逻辑）选区落在唯一一个本地链接内时，取该链接的目标。
// 逻辑选区只存 (rowKey, 偏移)，这里把同一行内的范围映射回 DOM Range 再判定；
// 跨行、行未挂载或范围歧义一律返回 null（回退到按选中文字识别，不挑文件）。
function logicalSelectionLinkTarget(snapshotId: number): string | null {
  const snapshot = transcriptSelectionStore.getSnapshot();
  if (snapshot.id !== snapshotId || !snapshot.anchor || !snapshot.focus) return null;
  if (snapshot.anchor.rowKey !== snapshot.focus.rowKey) return null;
  const row = Array.from(document.querySelectorAll<HTMLElement>(TRANSCRIPT_ROW_SELECTOR))
    .find((candidate) => candidate.dataset.rowKey === snapshot.anchor?.rowKey);
  const root = row?.querySelector<HTMLElement>(TRANSCRIPT_SELECTABLE_SELECTOR);
  if (!root) return null;
  const projection = projectTranscriptSelectableDom(root);
  const bounds = transcriptSelectionStore.rowBounds(snapshotId, snapshot.anchor.rowKey, projection.text.length);
  if (!bounds || bounds.end <= bounds.start) return null;
  const range = domRangeForTranscriptOffsets(root, bounds.start, bounds.end);
  return range ? uniqueLocalLinkTargetFromRange(range) : null;
}

function menuPointFromEvent(event: MouseEvent): ContextMenuPoint {
  if (event.clientX > 0 || event.clientY > 0) return { left: event.clientX, top: event.clientY };
  const range = document.getSelection()?.rangeCount ? document.getSelection()?.getRangeAt(0) : null;
  const rect = resolveSelectionRangeAnchorRect(range);
  if (rect) return { left: rect.left, top: rect.bottom + 4 };
  return { left: 12, top: 12 };
}

// 任务 1060：打开/定位失败的 toast 附原因（错误文案就地提取）。
function localPathErrorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
