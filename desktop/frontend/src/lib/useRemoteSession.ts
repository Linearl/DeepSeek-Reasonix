import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "./i18n";
import { useRuntimeSession } from "./useRuntimeState";
import { app, onRemoteTabEvent, onRemoteTabState } from "./bridge";
import type { CancelOutcome } from "./inboxCancel";
import { createRafBatch, type BatchHandle } from "./rafBatch";
import { coalesceStreamDeltas, type StreamDeltaEntry } from "./streamDeltaBatch";
import { initialState, promptEventClock, reducer, type ControllerLiveStore, type State } from "./useController";
import type { CheckpointMeta, CollaborationMode, CommandInfo, EffortInfo, GoalRuntime, GoalStatus, HistoryMessage, QualityFloor, RemoteTabStateValue, TabMeta, ToolApprovalMode, WireEvent } from "./types";
import type { RemoteAskAnswer } from "./remoteTypes";

const loadRemoteTelemetry = () => import("./remoteTelemetry");

// The remote session reuses the local transcript pipeline end to end: serve
// frames share the agent event wire form, so they run through the same
// reducer that drives local tabs, and /history hydrates through the same
// history action. The surface and composer therefore consume exactly the
// shapes the local UI consumes.

// remoteStatusToAction maps the serve's raw /status payload onto the shared
// backend_status action so the remote surface reuses the local tab's running
// reconciliation (including its staleness guards). The serve reports the
// fields it knows; the rest stay undefined and the reducer keeps prior values.
function remoteStatusToAction(status: unknown, snapshotAt: number, previousRunning = false) {
  const raw = (status ?? null) as { running?: unknown; pendingPrompt?: unknown; backgroundJobs?: unknown; cancelRequested?: unknown; cancellable?: unknown } | null;
  return {
    type: "backend_status" as const,
    running: typeof raw?.running === "boolean" ? raw.running : previousRunning,
    pendingPrompt: raw?.pendingPrompt === undefined ? undefined : raw.pendingPrompt === true,
    backgroundJobs: typeof raw?.backgroundJobs === "number" ? raw.backgroundJobs : undefined,
    cancelRequested: raw?.cancelRequested === undefined ? undefined : raw.cancelRequested === true,
    cancellable: raw?.cancellable === undefined ? undefined : raw.cancellable === true,
    snapshotAt,
  };
}

// RemoteSessionApi is the surface-facing contract of useRemoteSession.
export interface RemoteSessionApi {
  state: RemoteTabStateValue;
  error: string;
  transcript: State;
  liveStore: ControllerLiveStore;
  hydrated: boolean;
  running: boolean;
  /** The serve's label for the active model, for the composer capsule. */
  modelLabel: string;
  commands: CommandInfo[];
  composerProfile?: {
    collaborationMode: CollaborationMode;
    toolApprovalMode: ToolApprovalMode;
    goal: string;
    goalStatus?: GoalStatus;
    qualityFloor: QualityFloor;
  };
  goalRuntime?: GoalRuntime;
  effort?: EffortInfo;
  /** Changes whenever the tab adopts a new/reconnected Serve session snapshot. */
  surfaceGeneration: number;
  promptError: string;
  submit: (text: string) => Promise<void>;
  runManagementCommand: (text: string, rehydrate?: boolean) => Promise<void>;
  compact: (instructions: string) => Promise<void>;
  cancelTurn: () => Promise<void>;
  approve: (callId: string, decision: string) => Promise<void>;
  resolvePlanDecision: (callId: string, action: "start_execution" | "revise_plan" | "exit_plan", feedback?: string) => Promise<void>;
  answer: (callId: string, answers: RemoteAskAnswer[]) => Promise<void>;
  clearExtensionForm: (pluginId: string, surfaceId: string) => void;
  rewind: (turn: number, scope: string) => Promise<void>;
  setModel: (ref: string) => Promise<void>;
  setEffort: (level: string) => Promise<void>;
  setQualityFloor: (floor: QualityFloor) => Promise<void>;
  pauseGoal: () => Promise<void>;
  resumeGoal: () => Promise<void>;
  steer: (input: string) => Promise<void>;
  cancelJob: (jobId: string) => Promise<boolean>;
  drainApprovals: (ids: string[]) => void;
  retryHydration: () => Promise<void>;
}

type RemoteStatus = {
  running?: unknown;
  pendingPrompt?: unknown;
  label?: unknown;
  plan?: unknown;
  toolApprovalMode?: unknown;
  goal?: unknown;
  goalStatus?: unknown;
  effort?: unknown;
  used?: unknown;
  window?: unknown;
  cacheHit?: unknown;
  cacheMiss?: unknown;
  lastUsage?: unknown;
  balance?: unknown;
  sessionCostQuote?: unknown;
  jobs?: unknown;
  qualityFloor?: unknown;
  sessionName?: unknown;
  goalRuntime?: unknown;
};

function isAuthoritativeRemoteStatus(status: unknown): status is RemoteStatus {
  if (!status || typeof status !== "object" || Array.isArray(status)) return false;
  const raw = status as RemoteStatus;
  return typeof raw.plan === "boolean"
    && (raw.toolApprovalMode === "ask" || raw.toolApprovalMode === "auto" || raw.toolApprovalMode === "yolo")
    && typeof raw.goal === "string";
}

function remoteComposerState(status: unknown) {
  const raw = (status ?? null) as RemoteStatus | null;
  const goal = typeof raw?.goal === "string" ? raw.goal.trim() : "";
  const toolApprovalMode: ToolApprovalMode = raw?.toolApprovalMode === "auto" || raw?.toolApprovalMode === "yolo"
    ? raw.toolApprovalMode
    : "ask";
  const rawGoalStatus = raw?.goalStatus;
  const goalStatus: GoalStatus | undefined = rawGoalStatus === "running" || rawGoalStatus === "complete"
    || rawGoalStatus === "blocked" || rawGoalStatus === "stopped" ? rawGoalStatus : undefined;
  const effort = raw?.effort as Partial<EffortInfo> | undefined;
  const qualityFloor: QualityFloor = raw?.qualityFloor === "delivery" ? "delivery" : "standard";
  return {
    modelLabel: typeof raw?.label === "string" ? raw.label : "",
    composerProfile: {
      collaborationMode: goal ? "goal" as const : raw?.plan === true ? "plan" as const : "normal" as const,
      toolApprovalMode,
      goal,
      goalStatus,
      qualityFloor,
    },
    effort: effort && typeof effort.supported === "boolean"
      ? {
          supported: effort.supported,
          current: typeof effort.current === "string" ? effort.current : "auto",
          default: typeof effort.default === "string" ? effort.default : "",
          levels: Array.isArray(effort.levels) ? effort.levels.filter((level): level is string => typeof level === "string") : [],
          ...(Array.isArray(effort.options)
            ? {
                options: effort.options.flatMap((opt) => {
                  const candidate = opt as { id?: unknown; name?: unknown; description?: unknown } | null | undefined;
                  if (!candidate || typeof candidate.id !== "string" || !candidate.id) return [];
                  return [{
                    id: candidate.id,
                    name: typeof candidate.name === "string" && candidate.name ? candidate.name : candidate.id,
                    ...(typeof candidate.description === "string" ? { description: candidate.description } : {}),
                  }];
                }),
              }
            : {}),
          ...(typeof effort.aliasFold === "boolean" ? { aliasFold: effort.aliasFold } : {}),
        }
      : undefined,
  };
}

function remoteGoalRuntime(status: unknown): GoalRuntime | undefined {
  const value = (status as RemoteStatus | null)?.goalRuntime;
  if (!value || typeof value !== "object") return undefined;
  const runtime = value as GoalRuntime;
  return typeof runtime.turnsUsed === "number" && typeof runtime.tokensUsed === "number" ? runtime : undefined;
}

function remoteCheckpoints(value: unknown): CheckpointMeta[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((entry) => {
    const raw = (entry ?? null) as Record<string, unknown> | null;
    if (!raw || typeof raw.turn !== "number" || !Number.isFinite(raw.turn)) return [];
    const files = Array.isArray(raw.files)
      ? raw.files.filter((path): path is string => typeof path === "string")
      : [];
    const numericFileCount = typeof raw.files === "number" ? raw.files : raw.fileCount;
    const fileCount = typeof numericFileCount === "number" && Number.isFinite(numericFileCount)
      ? Math.max(0, numericFileCount)
      : files.length;
    return [{
      turn: raw.turn,
      prompt: typeof raw.prompt === "string" ? raw.prompt : "",
      files,
      fileCount,
      filesTruncated: raw.filesTruncated === true,
      turnFileCount: typeof raw.turnFileCount === "number" ? raw.turnFileCount : undefined,
      time: typeof raw.time === "number" ? raw.time : 0,
      canCode: raw.canCode === true,
      canConversation: raw.canConversation === true,
      coverage: typeof raw.coverage === "string" ? raw.coverage : undefined,
      coverageGaps: Array.isArray(raw.coverageGaps)
        ? raw.coverageGaps.filter((gap): gap is string => typeof gap === "string")
        : undefined,
      expiredFilePayload: raw.expiredFilePayload === true,
      activeWriters: typeof raw.activeWriters === "number" ? raw.activeWriters : undefined,
      legacy: raw.legacy === true,
      canUndoFiles: raw.canUndoFiles === true,
      disabledReason: typeof raw.disabledReason === "string" ? raw.disabledReason : undefined,
    }];
  });
}

export function useRemoteComposer(
  session: RemoteSessionApi,
  showToast: (message: string, level: "error") => void,
) {
  const onSend = useCallback(async (displayText: string, submitText = displayText) => {
    const text = (submitText || displayText).trim();
    if (!text) return;
    try {
      await session.submit(text);
    } catch (error) {
      showToast(error instanceof Error ? error.message : String(error), "error");
    }
  }, [session, showToast]);
  const onCancel = useCallback(async (_queuedItemIDs?: string[]): Promise<CancelOutcome> => {
    // tl1931 档①②: await the remote cancel instead of fire-and-forget so
    // Composer's bounded delivery timeout and failure feedback cover hung or
    // rejected remote stop requests as well.
    try {
      await session.cancelTurn();
      return { discardedItemIds: [] };
    } catch (error) {
      const text = error instanceof Error ? error.message : String(error);
      showToast(text, "error");
      return { discardedItemIds: [], failed: false };
    }
  }, [session, showToast]);
  return { onSend, onCancel };
}

export function useActiveRemoteSession(
  activeTab: TabMeta | undefined,
  showToast: (message: string, level: "error") => void,
) {
  const active = Boolean(activeTab?.remote);
  const session = useRemoteSession(active && activeTab ? activeTab.id : undefined, activeTab?.remoteState, activeTab?.sessionPath);
  const composer = useRemoteComposer(session, showToast);
  return { active, session, ready: active && session.state === "ready" && session.hydrated && Boolean(session.composerProfile), ...composer };
}

export function useRemoteSession(tabId: string | undefined, initial?: RemoteTabStateValue, sessionPath?: string): RemoteSessionApi {
  const runtimeState = useRuntimeSession(tabId, sessionPath);
  const [state, setState] = useState<RemoteTabStateValue>(initial === "disconnected" ? "connecting" : (initial ?? "connecting"));
  const [error, setError] = useState("");
  const [, setTranscriptVersion] = useState(0);
  const [modelLabel, setModelLabel] = useState("");
  const [commands, setCommands] = useState<CommandInfo[]>([]);
  const [composerProfile, setComposerProfile] = useState<RemoteSessionApi["composerProfile"]>();
  const [goalRuntime, setGoalRuntime] = useState<GoalRuntime>();
  const [effort, setEffortInfo] = useState<EffortInfo>();
  const [surfaceGeneration, setSurfaceGeneration] = useState(0);
  const [promptError, setPromptError] = useState("");
  const [snapshotReady, setHydrated] = useState(false);
  // tl2118（同构于本地 useController.ts + tl2100 settle-paced）：
  // 权威 transcript 驻留 ref，与流式 liveStore 直连；宿主渲染走 settle-paced
  // version bump（首事件立即渲染，渲染在途期只标脏由 post-commit effect 排干，
  // 保证每次 commit 尾 root 干净、#185 机制上不可达）。
  const transcriptRef = useRef<State>(initialState);
  const transcriptCycleOpenRef = useRef(false);
  const transcriptDirtyRef = useRef(false);
  const liveListenersRef = useRef(new Set<() => void>());
  const streamBatchRef = useRef<BatchHandle<StreamDeltaEntry> | null>(null);
  const hydratedRef = useRef(false);
  const hydratingRef = useRef(false);
  const bufferedEventsRef = useRef<WireEvent[]>([]);
  const hydrateRef = useRef<{ tabId: string; run: (force?: boolean) => Promise<void> } | null>(null);
  const refreshStatusRef = useRef<{ tabId: string; run: () => Promise<void> } | null>(null);
  const reconcileHistoryRef = useRef<(() => Promise<void>) | null>(null);
  const activityRevisionRef = useRef(0);
  const eventTurnIdRef = useRef<string | undefined>(undefined);
  const runtimeAtActivityRef = useRef(runtimeState.state);
  const pendingTurnRef = useRef<{ previousTurnId?: string } | null>(null);

  const bumpTranscript = useCallback(() => {
    if (!transcriptCycleOpenRef.current) {
      transcriptCycleOpenRef.current = true;
      setTranscriptVersion((v) => v + 1);
      return;
    }
    transcriptDirtyRef.current = true;
  }, []);

  // Post-commit 排干：与 tl2100 useController.ts 同款三态，渲染在途不 enqueue。
  useEffect(() => {
    if (!transcriptCycleOpenRef.current) return;
    if (transcriptDirtyRef.current) {
      transcriptDirtyRef.current = false;
      setTranscriptVersion((v) => v + 1);
      return;
    }
    transcriptCycleOpenRef.current = false;
  });

  const notifyLiveListeners = useCallback(() => {
    for (const listener of liveListenersRef.current) listener();
  }, []);

  const updateTranscript = useCallback((updater: (current: State) => State, streamDeltaOnly = false) => {
    const prev = transcriptRef.current;
    const next = updater(prev);
    if (next === prev) return;
    transcriptRef.current = next;
    notifyLiveListeners();
    // 纯流式 delta 仅更新 liveStore（驱动 Transcript 气泡与 Composer 局部重绘），
    // 不 bump 宿主整树——对齐 useController.ts:4401-4413。首次出现可见 live 内容时
    // 仍 bump 一次，确保 RemoteSessionSurface 的 hasContent 及时挂载 Transcript。
    const hadLiveVisible = Boolean(prev.live?.text || prev.live?.reasoning);
    const hasLiveVisible = Boolean(next.live?.text || next.live?.reasoning);
    const bypassHostRender =
      streamDeltaOnly &&
      hadLiveVisible === hasLiveVisible &&
      prev.items === next.items &&
      prev.currentAssistant === next.currentAssistant &&
      prev.pendingUser === next.pendingUser &&
      prev.retry === next.retry &&
      prev.connecting === next.connecting &&
      prev.running === next.running;
    if (!bypassHostRender) bumpTranscript();
  }, [bumpTranscript, notifyLiveListeners]);

  const setTranscript = useCallback((nextOrUpdater: State | ((current: State) => State)) => {
    updateTranscript(
      typeof nextOrUpdater === "function"
        ? nextOrUpdater
        : () => nextOrUpdater,
      false,
    );
  }, [updateTranscript]);

  // The first render of a switch precedes the old subscription's cleanup.
  const ownsTab = !!tabId && hydrateRef.current?.tabId === tabId;
  const transcript = ownsTab ? transcriptRef.current : initialState;
  const hydrated = ownsTab && snapshotReady;

  const liveStore = useMemo<ControllerLiveStore>(() => ({
    subscribe(requestedTabId, listener) {
      if (!tabId || requestedTabId !== tabId) return () => undefined;
      liveListenersRef.current.add(listener);
      return () => liveListenersRef.current.delete(listener);
    },
    getSnapshot(requestedTabId) {
      return tabId && requestedTabId === tabId && hydrateRef.current?.tabId === tabId ? transcriptRef.current.live : undefined;
    },
    getModelActiveAt(requestedTabId) {
      return tabId && requestedTabId === tabId && hydrateRef.current?.tabId === tabId ? transcriptRef.current.turnModelActiveAt : undefined;
    },
  }), [tabId]);

  const applyRemoteStatus = useCallback((status: unknown) => {
    if (!isAuthoritativeRemoteStatus(status)) return;
    const next = remoteComposerState(status);
    // tl2645: a status payload without a label (the serve omits it on some
    // fields-only polls) describes the same session — it must not blank the
    // composer capsule the snapshot already named.
    setModelLabel((current) => next.modelLabel === "" ? current : next.modelLabel);
    setComposerProfile(next.composerProfile);
    setGoalRuntime(remoteGoalRuntime(status));
    setEffortInfo(next.effort);
  }, []);

  useEffect(() => {
    if (!tabId) return;
    // Restored shells arrive as disconnected shells. Activation must kick the
    // backend revive (SetActiveTab → bootstrap) and never park the UI on a
    // reconnect placeholder — treat them as connecting until ready/error.
    const revivedFromShell = initial === "disconnected";
    const mountedState = revivedFromShell ? "connecting" : (initial ?? "connecting");
    setState(mountedState);
    setError("");
    setPromptError("");
    streamBatchRef.current?.cancel();
    setTranscript(initialState);
    pendingTurnRef.current = null;
    eventTurnIdRef.current = undefined;
    setModelLabel("");
    setCommands([]);
    setComposerProfile(undefined);
    setGoalRuntime(undefined);
    setEffortInfo(undefined);
    hydratedRef.current = false;
    hydratingRef.current = false;
    bufferedEventsRef.current = [];
    setHydrated(false);
    let cancelled = false;
    const textBatch = createRafBatch<StreamDeltaEntry>((batch) => {
      if (cancelled) return;
      for (const b of coalesceStreamDeltas(batch)) {
        updateTranscript((current) => reducer(current, { type: "stream_batch", segments: b.segments }), true);
      }
    });
    streamBatchRef.current = textBatch;
    let hydratePromise: Promise<void> | null = null;
    let hydrateAfterCurrent = false;
    let historyReconcilePromise: Promise<void> | null = null;
    let historyReconcileAfterCurrent = false;
    let connectionGeneration = 0;
    // Reconcile durable history after a turn settles without advancing
    // surfaceGeneration. Serve's broadcaster is intentionally bounded, so a
    // slow subscriber can miss intermediate tool/text frames even when it
    // receives turn_done (or when the watchdog observes the settled status).
    const reconcileHistory = async () => {
      const requestedGeneration = connectionGeneration;
      if (historyReconcilePromise) {
        historyReconcileAfterCurrent = true;
        return historyReconcilePromise;
      }
      historyReconcilePromise = (async () => {
        const requestedActivity = activityRevisionRef.current;
        const snap = await app.RemoteTabSnapshot(tabId);
        // Ready-to-ready state publications represent /new, /clear, or
        // saved-session adoption just as surely as reconnect publications do.
        // A durable-history read started for the previous session must never
        // replace the newly hydrated transcript.
        if (cancelled || connectionGeneration !== requestedGeneration || activityRevisionRef.current !== requestedActivity) return;
        const messages = Array.isArray(snap.history) ? (snap.history as HistoryMessage[]) : [];
        const checkpoints = remoteCheckpoints(snap.checkpoints);
        setCommands(Array.isArray(snap.commands) ? snap.commands as CommandInfo[] : []);
        textBatch.drain();
        setTranscript((current) => {
          let next = reducer(current, { type: "history", messages, remote: true });
          next = reducer(next, { type: "checkpoints", checkpoints });
          return next;
        });
      })();
      try {
        await historyReconcilePromise;
      } finally {
        const rerun = historyReconcileAfterCurrent;
        historyReconcileAfterCurrent = false;
        historyReconcilePromise = null;
        if (rerun && !cancelled) void reconcileHistory().catch(() => undefined);
      }
    };
    reconcileHistoryRef.current = reconcileHistory;

    const replayMissingPrompt = async (status: unknown, promptPresent: boolean, expectedGeneration: number) => {
      if ((status as RemoteStatus | null)?.pendingPrompt !== true || promptPresent) return;
      try {
        const replay = await app.ReplayRemoteTabPrompts(tabId);
        if (cancelled || connectionGeneration !== expectedGeneration || !Array.isArray(replay)) return;
        setTranscript((current) => current.approval || current.ask ? current : replay.reduce(
          (next, event) => reducer(next, { type: "event", e: event as WireEvent, remote: true }),
          current,
        ));
      } catch {
        // A transient tunnel failure is retried by the running-state watchdog.
      }
    };

    // Metadata-only commands and turn completion refresh /status without
    // replacing history or advancing surfaceGeneration. That signal is
    // reserved for actual session adoption/reconnects because Transcript uses
    // it as a reveal/remount boundary.
    const refreshStatus = async () => {
      const expectedConnectionGeneration = connectionGeneration;
      // Compare the start of the poll with prompt and turn arrivals on the same clock.
      const snapshotAt = promptEventClock();
      const status = await app.RemoteTabStatus(tabId);
      if (cancelled || connectionGeneration !== expectedConnectionGeneration) return;
      const { hydrateRemoteTelemetry } = await loadRemoteTelemetry();
      if (cancelled || connectionGeneration !== expectedConnectionGeneration) return;
      applyRemoteStatus(status);
      textBatch.drain();
      const current = transcriptRef.current;
      const next = reducer(current, remoteStatusToAction(status, snapshotAt, current.running));
      setTranscript(hydrateRemoteTelemetry(next, status));
      // A rejected stale idle snapshot must not trigger a history replacement.
      if (current.running && !next.running) void reconcileHistory().catch(() => undefined);
      await replayMissingPrompt(status, Boolean(next.approval || next.ask), expectedConnectionGeneration);
    };
    refreshStatusRef.current = { tabId, run: refreshStatus };

    // Explicit retries and session commands can precede the ready event.
    // Fence earlier status and history reads as soon as adoption starts.
    const hydrate = (force = false) => {
      if (force) {
        connectionGeneration += 1;
        // tl2645: buffered events belong to the connection generation they
        // arrived under. A forced handoff (reconnect, ready->ready adoption,
        // /switch retry) supersedes that generation — only events buffered
        // after the handoff survive to the snapshot replay, exactly once.
        bufferedEventsRef.current = [];
        hydratedRef.current = false;
        setHydrated(false);
        // Hand off to the new generation once the superseded read settles.
        if (hydratePromise) hydrateAfterCurrent = true;
      }
      return hydrateLoop();
    };
    const hydrateLoop = async () => {
      if (hydratePromise) return hydratePromise;
      hydratingRef.current = true;
      hydratePromise = (async () => {
        const expectedConnectionGeneration = connectionGeneration;
        // Only connecting tabs need the longer install and tunnel retry window.
        try {
          const { hydrateRemoteTelemetry, loadRemoteStatusSnapshot } = await loadRemoteTelemetry();
          // /status is optional in the aggregate snapshot for non-composer
          // consumers, but the remote composer must not submit with guessed
          // plan/approval/goal settings. Fetch it explicitly if the optional
          // member missed; a failure keeps hydration in the retry loop.
          const loaded = await loadRemoteStatusSnapshot(
            tabId,
            mountedState === "ready" ? 3 : 60,
            () => cancelled || connectionGeneration !== expectedConnectionGeneration || hydratedRef.current,
            isAuthoritativeRemoteStatus,
          );
          if (cancelled) return;
          if (!loaded || connectionGeneration !== expectedConnectionGeneration) {
            hydratingRef.current = false;
            return;
          }
          const [snap, status] = loaded;
          const messages = Array.isArray(snap.history) ? (snap.history as HistoryMessage[]) : [];
          hydratedRef.current = true;
          setState("ready");
          setHydrated(true);
          setError("");
          setSurfaceGeneration((generation) => generation + 1);
          applyRemoteStatus(status);
          const checkpoints = remoteCheckpoints(snap.checkpoints);
          setCommands(Array.isArray(snap.commands) ? snap.commands as CommandInfo[] : []);
          const replay = [
            ...(Array.isArray(snap.pendingEvents) ? snap.pendingEvents : []),
            ...bufferedEventsRef.current,
          ] as WireEvent[];
          bufferedEventsRef.current = [];
          hydratingRef.current = false;
          textBatch.cancel();
          setTranscript((s) => {
            let next = reducer(s, { type: "history", messages, remote: true });
            next = reducer(next, { type: "checkpoints", checkpoints });
            // Hydrate doubles as the post-reconnect running reconciliation:
            // whatever the serve reports about its current state lands now,
            // not only after the next watchdog tick.
            next = reducer(next, remoteStatusToAction(status, promptEventClock(), next.running));
            next = hydrateRemoteTelemetry(next, status);
            const seenPrompts = new Set<string>();
            for (const event of replay) {
              const promptId = event.kind === "approval_request"
                ? event.approval?.id
                : event.kind === "ask_request" ? event.ask?.id : undefined;
              const promptKey = promptId ? `${event.kind}:${promptId}` : "";
              if (promptKey && seenPrompts.has(promptKey)) continue;
              if (promptKey) seenPrompts.add(promptKey);
              next = reducer(next, { type: "event", e: event, remote: true });
            }
            return next;
          });
          await replayMissingPrompt(status, replay.some((event) => event.kind === "approval_request" || event.kind === "ask_request"), expectedConnectionGeneration);
          if (replay.some((event) => event.kind === "turn_done")) {
            // A status poll losing the revision race is benign; the SSE feed
            // and the running-state watchdog converge the surface anyway.
            void refreshStatus().catch(() => undefined);
            void reconcileHistory().catch(() => undefined);
          }
          return;
        } catch (error) {
          if (cancelled || connectionGeneration !== expectedConnectionGeneration) return;
          setError(String(error));
        }
        hydratingRef.current = false;
        if (bufferedEventsRef.current.length > 0) {
          const buffered = bufferedEventsRef.current;
          bufferedEventsRef.current = [];
          setTranscript((current) => buffered.reduce(
            (next, event) => reducer(next, { type: "event", e: event, remote: true }),
            current,
          ));
        }
      })();
      try {
        await hydratePromise;
      } finally {
        const rerun = hydrateAfterCurrent;
        hydrateAfterCurrent = false;
        hydratePromise = null;
        if (rerun && !cancelled) void hydrateLoop();
      }
    };
    hydrateRef.current = { tabId, run: hydrate };
    void hydrateLoop();

    const offState = onRemoteTabState(tabId, (s) => {
      if (cancelled) return;
      // Ready (including ready -> ready) advances the generation in hydrate.
      if (s.state !== "ready") {
        connectionGeneration += 1;
        // tl2645: the connection died — events buffered for its in-flight
        // hydration die with that generation. Only events buffered after the
        // next ready handoff replay onto the fresh snapshot.
        bufferedEventsRef.current = [];
      }
      setState(s.state === "disconnected" ? "connecting" : s.state);
      setError(s.error ?? "");
      if (s.state === "disconnected") {
        hydratedRef.current = false;
        setHydrated(false);
        void app.SetActiveTab(tabId).catch(() => undefined);
      }
      if (s.state === "ready") {
        void hydrate(true);
      }
      // Disconnection preserves the observed transcript and runtime; it does
      // not imply a terminal outcome for the model turn.
    });
    // Subscribe before activating a restored shell. SetActiveTab republishes
    // terminal bootstrap states, while the snapshot loop covers a ready event
    // that completed before this surface mounted.
    if (revivedFromShell) {
      void app.SetActiveTab(tabId).catch(() => undefined);
    }
    const offEvent = onRemoteTabEvent(tabId, (raw) => {
      if (cancelled) return;
      const event = (raw ?? {}) as WireEvent;
      if (event.kind === "turn_started" || (event.turnId && event.turnId !== eventTurnIdRef.current)) {
        activityRevisionRef.current += 1;
        eventTurnIdRef.current = event.turnId;
      }
      if (event.kind === "turn_started") pendingTurnRef.current = null;
      if (hydratingRef.current) {
        bufferedEventsRef.current.push(event);
        return;
      }
      // tl2118: 与本地 useController.ts:6239-6255 同构——
      // text/reasoning 流式增量入 rAF 帧合流批 + liveStore 局部更新（宿主零重渲）；
      // 非流式事件先 drain 保证严格因果序，再经 settle-paced bump 渲染（消除远端 #185）。
      if (event.kind === "text" || event.kind === "reasoning") {
        if (event.submissionId) {
          setTranscript((s) => reducer(s, { type: "send_confirmed", submissionId: event.submissionId! }));
        }
        textBatch.push({ tabId, e: event });
        return;
      }
      textBatch.drain();
      setTranscript((s) => reducer(s, { type: "event", e: event, remote: true }));
      if (event.kind === "turn_done") {
        void refreshStatus().catch(() => undefined);
        void reconcileHistory().catch(() => undefined);
      }
    });
    return () => {
      cancelled = true;
      textBatch.cancel();
      if (streamBatchRef.current === textBatch) streamBatchRef.current = null;
      hydratingRef.current = false;
      bufferedEventsRef.current = [];
      if (hydrateRef.current?.run === hydrate) hydrateRef.current = null;
      if (refreshStatusRef.current?.run === refreshStatus) refreshStatusRef.current = null;
      if (reconcileHistoryRef.current === reconcileHistory) reconcileHistoryRef.current = null;
      offState();
      offEvent();
    };
  }, [applyRemoteStatus, setTranscript, tabId, updateTranscript]);

  // The runtime projection owns liveness. Feed a confirmed completion through
  // the shared reducer so the transcript and live store settle together. A
  // finishing/unknown snapshot is not completion, and an earlier turn cannot
  // settle a newer stream or an optimistic submission.
  useEffect(() => {
    const observed = runtimeState.state;
    const current = transcriptRef.current;
    if (!hydrated || state !== "ready" || runtimeState.unknown || !runtimeState.known
      || !observed || observed.phase !== "idle" || observed.running
      || observed === runtimeAtActivityRef.current || !current.running
      || (pendingTurnRef.current && (!observed.turnId || observed.turnId === pendingTurnRef.current.previousTurnId))
      || (current.activeTurnId && observed.turnId !== current.activeTurnId)) return;
    streamBatchRef.current?.drain();
    const currentAfterDrain = transcriptRef.current;
    const next = reducer(currentAfterDrain, remoteStatusToAction(observed, promptEventClock(), currentAfterDrain.running));
    if (next.running) return;
    setTranscript(next);
    void reconcileHistoryRef.current?.().catch(() => undefined);
  }, [hydrated, state, runtimeState.state, runtimeState.unknown, runtimeState.known, setTranscript]);

  // Running-state watchdog: while the pill claims a turn is running, poll the
  // serve's /status and feed it through the shared backend_status reducer.
  // This is the remote twin of the local tab's reconcile loop — a lost
  // turn_done frame (dropped SSE, slow-consumer drop, half-dead tunnel) then
  // clears within one tick instead of spinning forever.
  useEffect(() => {
    if (runtimeState.known || !tabId || !hydrated || state !== "ready" || !transcript.running) return;
    const reconcile = () => {
      const current = refreshStatusRef.current;
      if (!current || current.tabId !== tabId) return;
      void current.run().catch(() => {
        // Transient; the next tick retries.
      });
    };
    const timer = window.setInterval(reconcile, 30_000);
    return () => {
      window.clearInterval(timer);
    };
  }, [tabId, hydrated, state, transcript.running, runtimeState.known]);

  const submit = useCallback(async (text: string) => {
    if (!tabId) return;
    const trimmed = text.trim();
    if (!trimmed) return;
    // Optimistic user bubble, exactly like the local send path. seq rides
    // the reducer's counter; the submission id only needs uniqueness.
    const submissionId = `remote-${Date.now()}`;
    activityRevisionRef.current += 1;
    runtimeAtActivityRef.current = runtimeState.state;
    pendingTurnRef.current = { previousTurnId: runtimeState.state?.turnId };
    setTranscript((s) => reducer(s, { type: "user", text: trimmed, seq: s.seq, submissionId }));
    try {
      await app.SubmitRemoteTab(tabId, trimmed);
    } catch (e) {
      // Roll the optimistic running flag back — a refused/failed submit must
      // never leave the pill spinning (same contract as the local send path).
      // tl1446-4: M1 folded form — localized human line, raw error in detail.
      const error = t("notice.sendFailedMessage");
      setTranscript((s) => reducer(s, { type: "send_failed", submissionId, error, detail: e instanceof Error ? e.message : String(e) }));
      throw e;
    }
  }, [tabId, runtimeState.state, setTranscript]);

  const runManagementCommand = useCallback(async (text: string, rehydrate = false) => {
    if (!tabId) return;
    const trimmed = text.trim();
    if (!trimmed) return;
    // Management verbs produce notices/state changes rather than a model
    // turn, so do not create the optimistic conversational bubble used by
    // submit(). Refresh the authoritative profile after the command settles.
    await app.SubmitRemoteTab(tabId, trimmed);
    if (rehydrate) {
      const hydration = hydrateRef.current;
      if (hydration?.tabId === tabId) await hydration.run(true);
      return;
    }
    const current = refreshStatusRef.current;
    if (current?.tabId === tabId) await current.run();
  }, [tabId]);

  const cancelTurn = useCallback(async () => {
    if (!tabId) return;
    await app.CancelRemoteTab(tabId);
  }, [tabId]);

  const approve = useCallback(async (callId: string, decision: string) => {
    if (!tabId) return;
    setPromptError("");
    // tl2645: prompt ids are per-controller counters — a new connection (or a
    // new controller) can reissue the same id while an older reply is still in
    // flight. Bind the reply to the card that was current when it was issued:
    // the old reply's settlement never clears or errors a newer same-id prompt
    // (its rejection still reaches the original caller), and the current
    // card's own failure stays retryable on the surface.
    const target = transcriptRef.current.approval;
    try {
      await app.ApproveRemoteTab(tabId, callId, decision);
      setTranscript((s) => s.approval !== undefined && s.approval === target && s.approval.id === callId
        ? { ...s, approval: undefined } : s);
    } catch (error) {
      if (transcriptRef.current.approval === target) {
        setPromptError(error instanceof Error ? error.message : String(error));
      }
      throw error;
    }
  }, [setTranscript, tabId]);

  const resolvePlanDecision = useCallback(async (
    callId: string,
    action: "start_execution" | "revise_plan" | "exit_plan",
    feedback = "",
  ) => {
    if (!tabId) return;
    setPromptError("");
    // tl2645: same-id rebinding guard — see approve.
    const target = transcriptRef.current.approval;
    try {
      await app.ResolveRemoteTabPlanDecision(tabId, callId, action, feedback);
      setTranscript((s) => s.approval !== undefined && s.approval === target && s.approval.id === callId
        ? { ...s, approval: undefined } : s);
    } catch (error) {
      if (transcriptRef.current.approval === target) {
        setPromptError(error instanceof Error ? error.message : String(error));
      }
      throw error;
    }
  }, [setTranscript, tabId]);

  const answer = useCallback(async (callId: string, answers: RemoteAskAnswer[]) => {
    if (!tabId) return;
    setPromptError("");
    // tl2645: same-id rebinding guard — see approve.
    const target = transcriptRef.current.ask;
    try {
      await app.AnswerRemoteTab(tabId, callId, answers);
      setTranscript((s) => s.ask !== undefined && s.ask === target && s.ask.id === callId
        ? { ...s, ask: undefined } : s);
    } catch (error) {
      if (transcriptRef.current.ask === target) {
        setPromptError(error instanceof Error ? error.message : String(error));
      }
      throw error;
    }
  }, [setTranscript, tabId]);

  const clearExtensionForm = useCallback((pluginId: string, surfaceId: string) => {
    setTranscript((s) => s.extensionForm?.pluginId === pluginId && s.extensionForm.surfaceId === surfaceId
      ? reducer(s, { type: "clearExtensionForm" }) : s);
  }, [setTranscript]);

  const retryHydration = useCallback((): Promise<void> => {
    setError("");
    const current = hydrateRef.current;
    if (!current || current.tabId !== tabId) return Promise.resolve();
    return current.run(true);
  }, [tabId]);

  const compact = useCallback(async (instructions: string) => {
    if (!tabId) return;
    await app.CompactRemoteTab(tabId, instructions);
    await retryHydration();
  }, [retryHydration, tabId]);

  const refreshStatus = useCallback((): Promise<void> => {
    const current = refreshStatusRef.current;
    if (!current || current.tabId !== tabId) return Promise.resolve();
    return current.run();
  }, [tabId]);

  const cancelJob = useCallback(async (jobId: string) => {
    if (!tabId) return false;
    try {
      await app.CancelRemoteTabJobs(tabId, [jobId]);
      await refreshStatus();
      return true;
    } catch (error) {
      setPromptError(String(error));
      return false;
    }
  }, [refreshStatus, tabId]);

  const rewind = useCallback(async (turn: number, scope: string) => {
    if (!tabId) return;
    setPromptError("");
    try {
      switch (scope) {
        case "fork":
          await app.ForkRemoteTab(tabId, turn, "");
          break;
        case "summ-from":
          await app.SummarizeRemoteTab(tabId, turn, "from");
          break;
        case "summ-upto":
          await app.SummarizeRemoteTab(tabId, turn, "upto");
          break;
        case "code":
        case "conversation":
        case "both":
          await app.RewindRemoteTab(tabId, String(turn), scope);
          break;
        default:
          throw new Error(`Unsupported remote rewind scope: ${scope}`);
      }
      await retryHydration();
    } catch (error) {
      setPromptError(error instanceof Error ? error.message : String(error));
      throw error;
    }
  }, [retryHydration, tabId]);

  const setEffort = useCallback(async (level: string) => {
    if (!tabId) return;
    await app.SetRemoteTabEffort(tabId, level);
    await refreshStatus();
  }, [refreshStatus, tabId]);

  const setModel = useCallback(async (ref: string) => {
    if (!tabId) return;
    await app.SetRemoteTabModel(tabId, ref);
    await refreshStatus();
  }, [refreshStatus, tabId]);

  const setQualityFloor = useCallback(async (floor: QualityFloor) => {
    if (!tabId) return;
    await app.SetRemoteTabQualityFloor(tabId, floor);
    await refreshStatus();
  }, [refreshStatus, tabId]);

  const pauseGoal = useCallback(async () => {
    if (!tabId) return;
    await app.PauseRemoteTabGoal(tabId);
    await refreshStatus();
  }, [refreshStatus, tabId]);

  const resumeGoal = useCallback(async () => {
    if (!tabId) return;
    await app.ResumeRemoteTabGoal(tabId);
    await refreshStatus();
  }, [refreshStatus, tabId]);

  const steer = useCallback(async (input: string) => {
    if (!tabId) return;
    await app.SteerRemoteTab(tabId, input);
  }, [tabId]);

  const drainApprovals = useCallback((ids: string[]) => {
    setTranscript((current) => reducer(current, { type: "approval_drained", ids, epoch: current.promptEpoch }));
  }, [setTranscript]);

  return {
    state: ownsTab ? state : "connecting", error: ownsTab ? error : "", transcript, liveStore, hydrated,
    running: transcript.running, modelLabel: ownsTab ? modelLabel : "", commands: ownsTab ? commands : [],
    composerProfile: ownsTab ? composerProfile : undefined, goalRuntime: ownsTab ? goalRuntime : undefined,
    effort: ownsTab ? effort : undefined, surfaceGeneration, promptError: ownsTab ? promptError : "",
    submit, runManagementCommand, compact, cancelTurn,
    approve, resolvePlanDecision, answer, clearExtensionForm, rewind, setModel, setEffort, setQualityFloor, pauseGoal, resumeGoal, steer, cancelJob,
    drainApprovals, retryHydration,
  };
}
