// Task 447 capsule: composer-side floating panel (悬浮窗) with three
// sections following the task-440 panel form — running agents, running
// terminal commands, and the ended sub-agents directory. Running data is the
// controller jobs snapshot (desktop JobsForTab) the status-bar chip already
// uses; the ended directory is the new read-only ListSubagentsByParent
// surface over persisted sub-agent transcripts. Clicking an ended entry
// loads its transcript through ReadSubagentSession — the same preview
// pipeline the history drawer uses — and renders it read-only with the
// shared Transcript component.
//
// Task 558: the ended directory defaults to collapsed (failed/interrupted
// count as ended; running sections stay expanded), the list is height-capped
// with internal scrolling (styles.css), and records can be deleted singly or
// cleared when ended — DeleteSubagentRecord / ClearEndedSubagents remove the
// persisted transcript, sidecars, and metadata, not just the row. The panel
// height cap and the collapse state keep the panel from wallpapering the
// screen as the ended directory grows.
//
// The two bridge calls are injected as props (onListSubagents /
// onReadSubagent) instead of importing lib/bridge here — the same pattern as
// onCancelJob — so the panel stays a pure component and the tsx test harness
// can stub them without loading the bridge module graph.
//
// This file is intentionally independent of task 440's unmerged
// RunningTasksPanel: same design language, separate component/CSS names. The
// main conversation ruled (2026-10-02, option a) that this capsule absorbs
// task 440 — it is a verified superset — so that panel stays retired instead
// of merging.

import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { Activity, ArrowLeft, Bot, ChevronDown, GitBranch, Sparkles, Square, TerminalSquare } from "lucide-react";
import { AnchoredPopover } from "./AnchoredPopover";
import { InlineConfirmButton } from "./InlineConfirmButton";
import { Tooltip } from "./Tooltip";
import { BashJobOutputDetail } from "./BashJobOutputDetail";
import { SubagentMailComposer } from "./SubagentMailComposer";
import { t as defaultT, useT, type DictKey, type Translator } from "../lib/i18n";
import { formatDurationLabel } from "../lib/durationFormat";
import { formatModelRefFull } from "../lib/modelRefLabel";
import { labFlagEnabled } from "../lib/labFlags";
import { historyMessagesToItems, isTerminalSubagentPhase } from "../lib/useController";
import {
  appendSubagentLiveItem,
  findMatchingJobTps,
  formatSubagentTps,
  lookupSubagentLiveProgress,
  resolveSubagentLiveStream,
  resolveSubagentTps,
  subagentLivePreviewTail,
  type SubagentLiveProgressMap,
} from "../lib/subagentLiveStream";
import { hasJobTwin } from "../lib/subagentDirectory";
import {
  attributeWorkflowChildren,
  endedWorkflowRunStateKey,
  runningWorkflowRuns,
  workflowRunRowView,
  type WorkflowRunRowView,
} from "../lib/workflowRunRows";
import type { WireWorkflowRun } from "../lib/workflowTypes";
import type { BackgroundRuntimeView, ForegroundSubagentView, HistoryMessage, JobOutputView, JobView, SubagentArtifactView, SubagentSendReceiptView } from "../lib/types";

// Transcript loads lazily: the capsule only mounts it once a transcript is
// actually opened, and the static import would drag the full transcript
// module graph (SVG assets included) into every consumer of this file. In
// the desktop app the chunk is already in the bundle (main transcript).
const LazyTranscript = lazy(async () => ({ default: (await import("./Transcript")).Transcript }));

// formatCapsuleElapsed renders a live elapsed label from the job's StartedAt
// (unix ms). Negative deltas (clock skew) clamp to zero so the label never
// ticks backwards. tl1924: unified through formatDurationLabel (three-locale).
export function formatCapsuleElapsed(
  startedAtMs: number,
  nowMs: number,
  translator: Translator = defaultT,
): string {
  const total = Math.max(0, Math.floor((nowMs - startedAtMs) / 1000));
  return formatDurationLabel(total, translator);
}

// groupCapsuleJobs splits jobs into the two running sections. "bash" jobs
// are terminal commands; every other kind ("task", "fleet", unknown) is an
// agent-style job. Snapshot order is preserved within each group.
export function groupCapsuleJobs(jobs: readonly JobView[]): { agents: JobView[]; commands: JobView[] } {
  const agents: JobView[] = [];
  const commands: JobView[] = [];
  for (const job of jobs) {
    if (job.kind === "bash") commands.push(job);
    else agents.push(job);
  }
  return { agents, commands };
}

// CapsuleWorkEntry is one flattened running row: the job plus the runtime it
// came from. A tabId of "" marks the active controller's own snapshot (the
// legacy source) — those rows stop through onCancelJob; rows with a tabId stop
// through onCancelRuntimeJob (App.CancelJobForTab), which reaches detached and
// background tabs the active controller knows nothing about (task 440).
export interface CapsuleWorkEntry {
  job: JobView;
  tabId: string;
  origin: string;
  detached: boolean;
}

// mergeCapsuleWork flattens the active controller's jobs plus every
// process-local runtime's jobs (visible and detached tabs, from
// App.BackgroundRuntimes) into one deduplicated running list. The active
// snapshot leads (current session first); runtime rows keep their snapshot
// order. Job ids seen in any runtime group are skipped in the active
// snapshot — the same controller surfaces in both sources, and a duplicate
// row would double-count the badge and render twice.
//
// Task 557: a third source rides the same dedupe — running foreground
// (synchronous) sub-agents (App.RunningSubagents). Foreground children never
// register as jobs, so the sources are disjoint by construction; entries are
// projected as kind "subagent" rows (agents section, no stop affordance — a
// foreground child ends with its parent turn, not on its own). Own-tab rows
// arrive with tabId "" (App normalizes before the panel sees them); foreign
// rows keep their tab and show the tab title as origin.
export function mergeCapsuleWork(
  jobs: readonly JobView[],
  runtimes: readonly BackgroundRuntimeView[],
  unknownOriginLabel: string,
  subagents: readonly ForegroundSubagentView[] = [],
): CapsuleWorkEntry[] {
  const entries: CapsuleWorkEntry[] = [];
  const seen = new Set<string>();
  for (const job of jobs) {
    if (seen.has(job.id)) continue;
    seen.add(job.id);
    entries.push({ job, tabId: "", origin: "", detached: false });
  }
  for (const runtime of runtimes) {
    for (const job of runtime.jobs) {
      if (seen.has(job.id)) continue;
      seen.add(job.id);
      entries.push({ job, tabId: runtime.tabId, origin: runtime.title || unknownOriginLabel, detached: runtime.detached });
    }
  }
  for (const subagent of subagents) {
    // Defensive dedupe on the ref: the backend never reports a background
    // child here, so a collision with a job id cannot happen today — the
    // shared seen-set keeps that invariant load-bearing instead of assumed.
    if (seen.has(subagent.ref)) continue;
    seen.add(subagent.ref);
    entries.push({
      job: {
        id: subagent.ref,
        kind: "subagent",
        // tl1209: prefer the dispatch description over the profile/skill name
        // — a session's ten "ask" children must read as ten different rows.
        label: subagent.description || subagent.name || subagent.ref,
        status: "running",
        startedAt: subagent.startedAt,
        parentToolCallId: subagent.parentToolCallId,
      },
      tabId: subagent.tabId,
      origin: subagent.tabId ? (subagent.title || unknownOriginLabel) : "",
      detached: false,
    });
  }
  return entries;
}

// splitCapsuleEntries groups flattened running rows into the two sections,
// same bash/agent rule as groupCapsuleJobs.
export function splitCapsuleEntries(entries: readonly CapsuleWorkEntry[]): { agents: CapsuleWorkEntry[]; commands: CapsuleWorkEntry[] } {
  const agents: CapsuleWorkEntry[] = [];
  const commands: CapsuleWorkEntry[] = [];
  for (const entry of entries) {
    if (entry.job.kind === "bash") commands.push(entry);
    else agents.push(entry);
  }
  return { agents, commands };
}

// endedCapsuleStatusKey maps a persisted status to its locale key. Entries
// still marked "running" never reach the ended directory (filtered by the
// caller), but unknown statuses fall back to the raw text instead of a
// missing translation.
function endedCapsuleStatusKey(status: string): DictKey | null {
  switch (status) {
    case "completed":
      return "composer.capsuleStatusCompleted";
    case "failed":
      return "composer.capsuleStatusFailed";
    case "interrupted":
      return "composer.capsuleStatusInterrupted";
    default:
      return null;
  }
}

function capsuleTimeLabel(unixMs: number): string {
  if (!unixMs) return "";
  const date = new Date(unixMs);
  const now = new Date();
  const sameDay = date.toDateString() === now.toDateString();
  const clock = `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
  return sameDay ? clock : `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")} ${clock}`;
}

interface CapsuleDetailState {
  loading: boolean;
  failed: boolean;
  messages: HistoryMessage[];
}

const EMPTY_DETAIL: CapsuleDetailState = { loading: false, failed: false, messages: [] };

// tl1928 live3: running-detail follow cadence mirrors SubagentsDockPanel
// (2000ms for the 1.5s autosave interval with headroom) and degrades the
// backend's pre-first-snapshot sentinel to pending instead of red failed.
export let CAPSULE_LIVE_POLL_MS = 2000;
export function setCapsuleLivePollMsForTests(ms: number): void {
  CAPSULE_LIVE_POLL_MS = ms;
}
const CAPSULE_TRANSCRIPT_PENDING_MARKER = "has not been saved yet";
function isCapsuleTranscriptPending(err: unknown): boolean {
  return String(err).includes(CAPSULE_TRANSCRIPT_PENDING_MARKER);
}

export function CapsuleIndicator({
  jobs = [],
  runtimes = [],
  subagents = [],
  subagentProgress,
  onCancelJob,
  onCancelRuntimeJob,
  onCancelSubagent,
  sessionPath,
  onListSubagents,
  onReadSubagent,
  onDeleteSubagent,
  onClearEndedSubagents,
  onSendMessage,
  workflowRuns,
  workflowRecentRuns,
  onOpenWorkflowRun,
  onJobOutput,
}: {
  jobs?: readonly JobView[];
  // Task 440: every process-local runtime's running jobs (visible and
  // detached tabs), from App.BackgroundRuntimes — the same source the
  // status-bar jobs chip uses. The panel lists ALL running sub-agents and
  // background commands, not just the active tab's.
  runtimes?: readonly BackgroundRuntimeView[];
  // Task 557: running foreground (synchronous) sub-agents (App.RunningSubagents)
  // — they block inside the parent turn and never register as jobs, so the two
  // job-based sources above cannot see them. Own-tab rows arrive with tabId "";
  // foreign rows carry their tab and render the tab title as origin. Since
  // tl1209 they are stoppable through the per-child cancel bridge (below);
  // before that they had no stop chain and ended only with the parent turn.
  subagents?: readonly ForegroundSubagentView[];
  // tl1928 live3: active tab's in-memory wire SubagentProgress map (keyed by
  // callId and `ref:<ref>`) — reused directly from useController/subagentLiveStream
  // so running rows and the capsule detail surface stream incrementally with
  // live TPS without creating a second streaming channel.
  subagentProgress?: SubagentLiveProgressMap;
  // Existing stop chain (App.CancelJobForTab -> Controller.CancelJob ->
  // jobs.KillForSession); shared with the status-bar jobs chip. Stops rows
  // from the active snapshot (tabId "").
  onCancelJob?: (jobID: string) => Promise<boolean>;
  // Per-tab stop chain (App.CancelJobForTab(tabId, jobId)) for rows that
  // belong to another visible or detached runtime (task 440 stop wiring).
  onCancelRuntimeJob?: (tabId: string, jobID: string) => Promise<boolean>;
  // tl1209: per-child terminate chain (App.CancelSubagentForTab(tabId, ref) ->
  // Controller.CancelSubagent -> TaskTool run-level ctx cancel) for the
  // foreground sub-agent rows. The child unwinds with a cancelled outcome
  // while the turn keeps running; without the bridge the rows render without
  // a stop button, byte-for-byte the pre-1209 behavior.
  onCancelSubagent?: (tabId: string, ref: string) => Promise<boolean>;
  // Active tab's session path; owner filter for the ended sub-agents
  // directory. Empty (no bound session) simply yields an empty directory.
  sessionPath?: string;
  // Read-only Wails surface (desktop/subagents_app.go), injected by App.
  onListSubagents?: (sessionPath: string) => Promise<SubagentArtifactView[]>;
  onReadSubagent?: (sessionPath: string, ref: string) => Promise<HistoryMessage[]>;
  // Task 558 delete surface. onDeleteSubagent removes one ended record
  // (transcript + sidecars + meta); onClearEndedSubagents removes every ended
  // record and resolves how many went. Both re-list through onListSubagents
  // afterwards — the directory reload is the source of truth, not a local
  // optimistic splice.
  onDeleteSubagent?: (sessionPath: string, ref: string) => Promise<void>;
  onClearEndedSubagents?: (sessionPath: string) => Promise<number>;
  // 任务616: persist-first message send into one sub-agent's mailbox. The
  // receipt carries the disposition the composer renders inline.
  onSendMessage?: (sessionPath: string, ref: string, summary: string, text: string) => Promise<SubagentSendReceiptView>;
  // tl1433 四缺口①: running workflow runs — the same feed the right-dock task
  // panel reads (App subscribes the workflowRunFeed singleton once and hands
  // both surfaces the running subset). Rendered as a 「工作流」 group; a click
  // opens the workflow panel with that run selected (onOpenWorkflowRun). Data
  // and exit are injected together: without the exit nothing renders and
  // nothing is counted (no dead rows). Absent props = byte-for-byte pre-1433.
  workflowRuns?: readonly WireWorkflowRun[];
  // tl1433 四缺口④: just-finished runs (recentEndedWorkflowRuns over the same
  // feed) — a 「最近工作流」 group so a run no longer vanishes when it ends.
  workflowRecentRuns?: readonly WireWorkflowRun[];
  onOpenWorkflowRun?: (runId: string) => void;
  // tl1479: the bash output detail's data exit (App.JobOutputForTab — the
  // non-consuming snapshot read). Injected like the other bridge calls so the
  // panel stays a pure component. Absent = the bash rows render without the
  // output affordance, byte-for-byte the pre-1479 capsule.
  onJobOutput?: (tabId: string, jobID: string) => Promise<JobOutputView>;
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [stopping, setStopping] = useState<Set<string>>(() => new Set());
  const [now, setNow] = useState(() => Date.now());
  const [ended, setEnded] = useState<SubagentArtifactView[]>([]);
  // 任务616: running artifact views (ref-bearing) so a live sub-agent is
  // messageable from the same directory the ended ones live in.
  const [runningArtifacts, setRunningArtifacts] = useState<SubagentArtifactView[]>([]);
  const [endedLoaded, setEndedLoaded] = useState(false);
  const [selected, setSelected] = useState<SubagentArtifactView | null>(null);
  const [detail, setDetail] = useState<CapsuleDetailState>(EMPTY_DETAIL);
  // tl1479: the open bash output detail (one running command row). Mutually
  // exclusive with `selected` (the subagent transcript detail) — opening one
  // closes the other, and both live in the same popover surface.
  const [bashDetail, setBashDetail] = useState<CapsuleWorkEntry | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const detailSeq = useRef(0);
  // Task 558 default collapse rule: ended sub-agents start collapsed (a
  // finished directory must not wallpaper the panel — the screenshot that
  // motivated this task showed 12 flat rows filling the screen), running
  // sections stay expanded. A manual toggle is remembered for the app session
  // via this state — the CapsuleIndicator stays mounted across panel
  // open/close, so re-opening keeps the user's choice — and deliberately NOT
  // persisted: a restart returns to the default. failed/interrupted count as
  // ended: a failed run does not deserve a permanently expanded row either.
  const [endedExpanded, setEndedExpanded] = useState(false);
  // Bumped after a successful delete/clear so the directory reload effect
  // re-pulls without re-opening the panel.
  const [listNonce, setListNonce] = useState(0);
  const [deletingRef, setDeletingRef] = useState<string | null>(null);
  const [clearing, setClearing] = useState(false);
  const [recordError, setRecordError] = useState<string | null>(null);
  // Task 440 empty state: a panel the user explicitly opened while idle stays
  // open showing the empty state instead of snapping shut. The 447 anti-noise
  // auto-close only applies to panels that HAD content and drained to empty.
  const hadContentRef = useRef(false);
  const runningEntries = useMemo(
    () => mergeCapsuleWork(jobs, runtimes, t("runtime.unknownTask"), subagents),
    [jobs, runtimes, subagents, t],
  );
  const groups = useMemo(() => splitCapsuleEntries(runningEntries), [runningEntries]);
  // tl1433 四缺口①: workflow run rows (same feed as the task panel). The exit
  // gates the data: no onOpenWorkflowRun → no rows and no count.
  const workflowViews = useMemo(
    () => (onOpenWorkflowRun ? runningWorkflowRuns(workflowRuns ?? []).map(workflowRunRowView) : []),
    [workflowRuns, onOpenWorkflowRun],
  );
  // tl1433 四缺口④: just-finished runs; a running run slipping in would read
  // as a lying terminal badge, so it is filtered here too.
  const recentWorkflowViews = useMemo(
    () => (onOpenWorkflowRun ? (workflowRecentRuns ?? []).filter((run) => run.state !== "running").map(workflowRunRowView) : []),
    [workflowRecentRuns, onOpenWorkflowRun],
  );
  // tl1433 四缺口② (557 同族): workflow-dispatched sub-agents never register as
  // jobs nor in the foreground registry (tl1435), so the three sources above
  // cannot see them and the capsule read idle (greyed, no badge) while a
  // workflow was visibly working. Each running run counts once plus each of
  // its running sub-agent-kind nodes — counted from the feed's live node
  // states, so a closed capsule needs no background poll (447c2 rule kept).
  // Disjoint from runningEntries by construction (no job / registry twin).
  const workflowRunningCount = useMemo(
    () => workflowViews.reduce((sum, view) => sum + 1 + view.runningSubagents, 0),
    [workflowViews],
  );
  const runningCount = runningEntries.length + workflowRunningCount;
  const hasRunning = runningCount > 0;
  // Task 447c2 event-driven refresh: the controller pushes a fresh jobs
  // snapshot on notice/turn_done events, so the value-keyed running identity
  // below changes exactly when a job enters or leaves the snapshot. Keying
  // the directory reload on it (instead of the boolean "anything running")
  // lets a single sub-agent that finishes move into the ended directory
  // immediately while the panel stays open — previously it stayed invisible
  // until every job drained or the panel was reopened. Value keying (joined
  // ids, not array identity) keeps same-set re-renders from re-pulling.
  // Task 440: the identity spans every runtime's jobs, so a detached tab's
  // job finishing also refreshes the directory while the panel is open.
  // tl1433 四缺口③: a workflow's progress (a node finishing, a child starting
  // or ending) joins the identity, so an open panel re-lists the sidecar and
  // the nested workflow children follow along. Without workflow rows the
  // joined string is byte-for-byte the pre-1433 key.
  const runningKey = useMemo(
    () => [
      ...runningEntries.map((entry) => `${entry.tabId}:${entry.job.id}`),
      ...workflowViews.map((view) => `wf:${view.runId}:${view.doneCount}:${view.runningSubagents}`),
    ].join("\n"),
    [runningEntries, workflowViews],
  );

  // Load the ended directory every time the panel opens and whenever the
  // running set changes while open (a just-finished batch writes its sidecars
  // at completion). Read-only and cheap; a failure renders an empty directory.
  // Task 558: listNonce also re-pulls after a delete/clear resolves — the
  // fresh listing is the source of truth for what remains.
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    onListSubagents?.(sessionPath ?? "").then((views) => {
        if (cancelled) return;
        // Still-running invocations belong to the live sections above, not
        // the ended directory; their transcripts are unfinished anyway.
        setEnded(views.filter((view) => view.status !== "running"));
        setRunningArtifacts(views.filter((view) => view.status === "running"));
        setEndedLoaded(true);
      })
      .catch(() => {
        if (cancelled) return;
        setEnded([]);
        setRunningArtifacts([]);
        setEndedLoaded(true);
      });
    return () => {
      cancelled = true;
    };
    // onListSubagents is a stable useCallback in App; re-listing keys on the
    // open state, the running-set identity, and the post-delete nonce — not
    // on callback identity.
  }, [open, runningKey, sessionPath, onListSubagents, listNonce]);

  // Live elapsed clock only while the panel is open and something is still
  // running (same rule as the task-440 panel).
  useEffect(() => {
    if (!open || !hasRunning) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [open, hasRunning]);

  // Track "this open session had content" for the drain auto-close: an
  // explicitly opened idle panel keeps its empty state (task 440 ③); a panel
  // whose running sections and directory drained closes itself (447 anti-noise).
  // tl1433 四缺口④: the 「最近工作流」 group is content too — a workflow that
  // just finished moves there, and the panel must not snap shut on it.
  const hasRecentWorkflows = recentWorkflowViews.length > 0;
  useEffect(() => {
    if (open && (hasRunning || ended.length > 0 || hasRecentWorkflows)) hadContentRef.current = true;
  }, [open, hasRunning, ended.length, hasRecentWorkflows]);
  useEffect(() => {
    if (!open || !endedLoaded) return;
    if (hadContentRef.current && !hasRunning && ended.length === 0 && !hasRecentWorkflows) {
      setOpen(false);
      setSelected(null);
      setDetail(EMPTY_DETAIL);
      setBashDetail(null);
    }
  }, [open, endedLoaded, hasRunning, ended.length, hasRecentWorkflows]);

  const close = () => {
    setOpen(false);
    hadContentRef.current = false;
    setSelected(null);
    setDetail(EMPTY_DETAIL);
    setBashDetail(null);
    setRecordError(null);
  };

  const stop = async (entry: CapsuleWorkEntry) => {
    const key = `${entry.tabId}:${entry.job.id}`;
    // tl1209: foreground sub-agent rows route through the per-child terminate
    // chain — cancelling the job id would hit the jobs manager and stop
    // nothing, so the subagent kind never falls through to the job chains.
    if (entry.job.kind === "subagent") {
      if (!onCancelSubagent || stopping.has(key)) return;
      setStopping((current) => new Set(current).add(key));
      try {
        await onCancelSubagent(entry.tabId, entry.job.id);
      } finally {
        setStopping((current) => {
          const next = new Set(current);
          next.delete(key);
          return next;
        });
      }
      return;
    }
    // Route by origin: active-snapshot rows go through the shared cancel
    // chain; foreign-runtime rows must go through the per-tab chain —
    // cancelling a foreign job id on the active controller would silently
    // hit the wrong job manager and stop nothing.
    const handler = entry.tabId ? onCancelRuntimeJob : onCancelJob;
    if (!handler || stopping.has(key)) return;
    setStopping((current) => new Set(current).add(key));
    try {
      if (entry.tabId && onCancelRuntimeJob) await onCancelRuntimeJob(entry.tabId, entry.job.id);
      else if (onCancelJob) await onCancelJob(entry.job.id);
    } finally {
      setStopping((current) => {
        const next = new Set(current);
        next.delete(key);
        return next;
      });
    }
  };

  const selectedLiveProgress = useMemo(() => {
    if (!selected) return undefined;
    return lookupSubagentLiveProgress(subagentProgress, {
      ref: selected.ref,
      callId: selected.parentToolCallId,
    });
  }, [selected, subagentProgress]);
  const selectedRunning = Boolean(
    selected
    && (selected.status === "running" || runningArtifacts.some((view) => view.ref === selected.ref))
    && !ended.some((view) => view.ref === selected.ref)
    && !(selectedLiveProgress && isTerminalSubagentPhase(selectedLiveProgress.phase)),
  );
  const runningJobs = useMemo(() => runningEntries.map((entry) => entry.job), [runningEntries]);
  const selectedJobTps = selected
    ? findMatchingJobTps(runningJobs, { callId: selected.parentToolCallId })
    : undefined;
  const selectedTpsValue = resolveSubagentTps(selectedLiveProgress, selectedJobTps, selectedRunning);
  const selectedTpsLabel = selectedRunning ? formatSubagentTps(selectedTpsValue, labFlagEnabled("subagentTps")) : "";

  const openEnded = (view: SubagentArtifactView, allowLive = false) => {
    if (!view.hasTranscript && !allowLive) return;
    setSelected(view);
    setBashDetail(null);
    setDetail({ loading: Boolean(onReadSubagent), failed: false, messages: [] });
  };

  // tl1928 live3: unified transcript reader for ended (single read) and running
  // (initial read + 2s autosave follow poll while open). Pre-first-snapshot
  // errors degrade to pending instead of red failed so live deltas stream
  // immediately through Transcript's native `live` channel.
  useEffect(() => {
    if (!open || !selected || !onReadSubagent) return;
    const seq = ++detailSeq.current;
    let cancelled = false;
    let busy = false;
    let firstPull = true;
    const pull = () => {
      if (busy) return;
      busy = true;
      if (firstPull) {
        firstPull = false;
        setDetail((prev) => (prev.messages.length > 0 && !prev.failed ? prev : { loading: true, failed: false, messages: [] }));
      }
      onReadSubagent(sessionPath ?? "", selected.ref)
        .then((messages) => {
          if (cancelled || seq !== detailSeq.current) return;
          setDetail((prev) => {
            if (selectedRunning && messages.length === 0 && prev.messages.length > 0) return prev;
            return { loading: false, failed: false, messages };
          });
        })
        .catch((err) => {
          if (cancelled || seq !== detailSeq.current) return;
          if (selectedRunning && isCapsuleTranscriptPending(err)) {
            setDetail((prev) => (prev.messages.length > 0 ? prev : { loading: false, failed: false, messages: [] }));
            return;
          }
          setDetail({ loading: false, failed: true, messages: [] });
        })
        .finally(() => {
          busy = false;
        });
    };
    pull();
    if (!selectedRunning) {
      return () => {
        cancelled = true;
      };
    }
    const timer = window.setInterval(pull, CAPSULE_LIVE_POLL_MS);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [open, selected, selectedRunning, sessionPath, onReadSubagent]);

  // Task 558: remove one ended record (files included) or every ended record
  // at once. Success re-lists through the nonce; failure surfaces inline —
  // the row stays, so nothing silently vanishes on an error. (The detail view
  // replaces the list, so a delete always originates from the list view.)
  const deleteRecord = async (view: SubagentArtifactView) => {
    if (!onDeleteSubagent || deletingRef !== null || clearing) return;
    setDeletingRef(view.ref);
    setRecordError(null);
    try {
      await onDeleteSubagent(sessionPath ?? "", view.ref);
      setListNonce((n) => n + 1);
    } catch (e) {
      setRecordError(String((e as Error)?.message ?? e));
    } finally {
      setDeletingRef(null);
    }
  };

  const clearEnded = async () => {
    if (!onClearEndedSubagents || clearing || deletingRef !== null) return;
    setClearing(true);
    setRecordError(null);
    try {
      await onClearEndedSubagents(sessionPath ?? "");
      setListNonce((n) => n + 1);
    } catch (e) {
      setRecordError(String((e as Error)?.message ?? e));
    } finally {
      setClearing(false);
    }
  };

  const renderRunningGroup = (title: string, rows: readonly CapsuleWorkEntry[], icon: "agent" | "terminal") => {
    if (rows.length === 0) return null;
    return (
      <div className="capsule-panel__group" data-capsule-group={icon}>
        <div className="capsule-panel__group-title">{title}</div>
        {rows.map((entry) => {
          const pending = stopping.has(`${entry.tabId}:${entry.job.id}`);
          // A foreign-runtime row can only stop through the per-tab chain; if
          // App didn't wire it, the button renders disabled rather than lying
          // (cancelling a foreign id on the active controller stops nothing).
          // tl1209: foreground sub-agent rows stop through the per-child
          // cancel bridge — the same terminate semantics a background job's
          // stop button has, so the no-longer-true 557 "never stoppable"
          // rule is retired. Without the bridge the button stays hidden
          // (byte-for-byte the pre-1209 rows).
          const isSubagent = entry.job.kind === "subagent";
          const canStop = isSubagent
            ? Boolean(onCancelSubagent)
            : (entry.tabId ? Boolean(onCancelRuntimeJob) : Boolean(onCancelJob));
          const liveProg = icon === "agent"
            ? lookupSubagentLiveProgress(subagentProgress, {
                ref: isSubagent ? entry.job.id : undefined,
                callId: entry.job.parentToolCallId,
                itemId: entry.job.id,
              })
            : undefined;
          const tpsValue = icon === "agent" ? resolveSubagentTps(liveProg, entry.job.tps, true) : undefined;
          const tpsLabel = icon === "agent" ? formatSubagentTps(tpsValue, labFlagEnabled("subagentTps")) : "";
          const livePreview = icon === "agent" ? subagentLivePreviewTail(liveProg, true, 160) : "";
          return (
            <div className="capsule-panel__row" key={`${entry.tabId}:${entry.job.id}`} data-capsule-job-id={entry.job.id} data-capsule-job-kind={entry.job.kind} data-capsule-job-tab={entry.tabId}>
              <span className="capsule-panel__row-icon" aria-hidden="true">
                {icon === "agent" ? <Bot size={14} /> : <TerminalSquare size={14} />}
              </span>
              <span className="capsule-panel__copy">
                {/* 任务1033: the native title attr clipped long command labels to
                    one ellipsized line — the wrap-mode Tooltip shows the full
                    text (72ch wrap, 30-line cap, copy when truncated). The
                    hover source is job.detail (the untruncated command the Go
                    side now ships alongside the display-sized label); jobs
                    without one (task kind, recovered pre-tl1033 metas) fall
                    back to the label. The row text stays the short label. */}
                <Tooltip label={entry.job.detail || entry.job.label || entry.job.kind} wrap fill>
                  <strong>{entry.job.label || entry.job.kind}</strong>
                </Tooltip>
                <small className="capsule-panel__elapsed" data-elapsed={formatCapsuleElapsed(entry.job.startedAt, now, t)} data-capsule-tps={tpsLabel ? String(Math.round(tpsValue ?? 0)) : undefined}>
                  {entry.origin && <span className="capsule-panel__origin">{entry.origin} · </span>}
                  {formatCapsuleElapsed(entry.job.startedAt, now, t)}
                  {tpsLabel ? ` · ${tpsLabel}` : ""}
                </small>
                {livePreview && (
                  <small className="capsule-panel__elapsed" data-capsule-live-preview={entry.job.id}>
                    {livePreview}
                  </small>
                )}
              </span>
              {canStop && (
                <button
                  type="button"
                  className="capsule-panel__stop"
                  disabled={pending}
                  aria-label={`${t("status.jobStop")} ${entry.job.label || entry.job.kind}`}
                  onClick={() => void stop(entry)}
                >
                  <Square size={10} fill="currentColor" aria-hidden="true" />
                  {pending ? t("status.jobStopping") : t("status.jobStop")}
                </button>
              )}
              {/* tl1479: 后台 bash 行的「输出」入口——打开输出详情（实时/历史
                  输出，非消费快照读）。无数据出口（onJobOutput 未注入）时不
                  渲染，行保持 pre-1479 形态。task/subagent 行不在此列：它们
                  各有轨迹/转录视图。 */}
              {entry.job.kind === "bash" && onJobOutput && (
                <button
                  type="button"
                  className="capsule-panel__output"
                  aria-label={`${t("composer.bashOutputOpen")} ${entry.job.label || entry.job.id}`}
                  data-capsule-bash-open={entry.job.id}
                  data-capsule-bash-open-tab={entry.tabId}
                  onClick={() => {
                    setSelected(null);
                    setDetail(EMPTY_DETAIL);
                    setBashDetail(entry);
                  }}
                >
                  {t("composer.bashOutputOpen")}
                </button>
              )}
            </div>
          );
        })}
      </div>
    );
  };

  // Task 558: an ended row is a div holding the open button (transcript
  // preview) plus its own delete button — a button inside a button is invalid
  // HTML, so the open affordance moved to `.capsule-panel__row-main`. A record
  // without a transcript keeps its open button disabled but can still be
  // deleted: removing a junk meta-only entry is exactly what the user wants.
  const endedRows = ended.map((view) => {
    const statusKey = endedCapsuleStatusKey(view.status);
    const statusLabel = statusKey ? t(statusKey) : view.status;
    const metaBits = [statusLabel, view.model ? formatModelRefFull(view.model) : "", capsuleTimeLabel(view.createdAt)].filter(Boolean);
    return (
      <div
        className="capsule-panel__row capsule-panel__row--ended"
        key={view.ref}
        data-capsule-ended-id={view.ref}
        data-capsule-ended-status={view.status}
        data-capsule-ended-openable={view.hasTranscript}
      >
        <button
          type="button"
          className="capsule-panel__row-main"
          disabled={!view.hasTranscript}
          title={view.hasTranscript ? view.description || view.name || view.ref : t("composer.capsuleNotOpenable")}
          onClick={() => openEnded(view)}
        >
          <span className="capsule-panel__row-icon" aria-hidden="true">
            {view.kind === "skill" ? <Sparkles size={14} /> : <Bot size={14} />}
          </span>
          <span className="capsule-panel__copy">
            {/* tl1209: description-first so ten ended "ask" records read as
                ten distinct dispatches. */}
            <strong>{view.description || view.name || view.kind || view.ref}</strong>
            <small>{metaBits.join(" · ")}</small>
          </span>
          {view.outcome && <span className="capsule-panel__outcome">{view.outcome}</span>}
          {view.pendingMail > 0 && (
            <span className="capsule-panel__mail-badge" title={t("composer.capsuleMailPending", { n: view.pendingMail })}>
              {t("composer.capsuleMailPending", { n: view.pendingMail })}
            </span>
          )}
        </button>
        {onDeleteSubagent && (
          <InlineConfirmButton
            label={t("composer.capsuleDelete")}
            confirmLabel={t("composer.capsuleDeleteConfirm")}
            cancelLabel={t("common.cancel")}
            disabled={deletingRef !== null || clearing}
            danger
            onConfirm={() => void deleteRecord(view)}
          />
        )}
      </div>
    );
  });

  // 任务616: ref-bearing rows for this session's RUNNING sub-agents — the
  // only targets a mid-turn message can reach. Same open affordance as the
  // ended rows; the detail composer does the sending.
  // tl1433 四缺口③: a workflow-dispatched child (a running sidecar record with
  // no job / registry twin — tl1435's class) nests under its workflow run row
  // with a 「子代理」 badge instead of sitting flat in this group. Same row,
  // same open/mail affordance; attribution is the shared conservative rule
  // (attributeWorkflowChildren): exact ref, else the one run dispatching
  // sub-agents right now — anything ambiguous stays flat.
  const workflowChildren = useMemo(() => {
    const byRun = new Map<string, SubagentArtifactView[]>();
    const nested = new Set<string>();
    if (workflowViews.length === 0 || runningArtifacts.length === 0) return { byRun, nested };
    const representedRefs = new Set<string>();
    const jobStarts: number[] = [];
    for (const entry of runningEntries) {
      if (entry.job.kind === "subagent") representedRefs.add(entry.job.id);
      else if (entry.job.kind !== "bash") jobStarts.push(entry.job.startedAt);
    }
    const candidates = runningArtifacts.filter((view) => !representedRefs.has(view.ref) && !hasJobTwin(view.createdAt, jobStarts));
    const attributed = attributeWorkflowChildren(candidates, workflowRuns ?? [], (view) => ({ ref: view.ref, startedAt: view.createdAt }));
    for (const list of attributed.byRun.values()) for (const view of list) nested.add(view.ref);
    return { byRun: attributed.byRun, nested };
  }, [workflowViews.length, runningArtifacts, runningEntries, workflowRuns]);

  const renderRunningArtifactRow = (view: SubagentArtifactView, nested: boolean) => {
    const liveProg = lookupSubagentLiveProgress(subagentProgress, {
      ref: view.ref,
      callId: view.parentToolCallId,
    });
    const liveRunning = !liveProg || !isTerminalSubagentPhase(liveProg.phase);
    const openable = Boolean(view.hasTranscript || (liveProg && liveRunning));
    const phaseLabel = liveRunning && liveProg?.phase
      ? t(`subagent.phase.${liveProg.phase}` as DictKey)
      : t("subagent.phase.running");
    const matchedJobTps = findMatchingJobTps(runningJobs, { callId: view.parentToolCallId });
    const tpsValue = resolveSubagentTps(liveProg, matchedJobTps, liveRunning);
    const tpsLabel = liveRunning ? formatSubagentTps(tpsValue, labFlagEnabled("subagentTps")) : "";
    const livePreview = subagentLivePreviewTail(liveProg, liveRunning, 160);
    return (
    <div className="capsule-panel__row capsule-panel__row--ended" key={view.ref} data-capsule-running-id={view.ref} data-capsule-wf-child={nested ? view.ref : undefined}>
        <button
          type="button"
          className="capsule-panel__row-main"
          disabled={!openable}
          title={openable ? view.description || view.name || view.ref : t("composer.capsuleNotOpenable")}
          onClick={() => openEnded(view, Boolean(liveProg && liveRunning))}
        >
          <span className="capsule-panel__row-icon" aria-hidden="true">
            {view.kind === "skill" ? <Sparkles size={14} /> : <Bot size={14} />}
          </span>
          {nested && <span className="capsule-panel__sub-badge">{t("workflowPanel.kind.subagent")}</span>}
          <span className="capsule-panel__copy">
            <strong>{view.description || view.name || view.kind || view.ref}</strong>
            <small data-capsule-tps={tpsLabel ? String(Math.round(tpsValue ?? 0)) : undefined}>
              {[phaseLabel, tpsLabel, view.model ? formatModelRefFull(view.model) : "", capsuleTimeLabel(view.createdAt)].filter(Boolean).join(" · ")}
            </small>
            {livePreview && (
              <small className="capsule-panel__elapsed" data-capsule-live-preview={view.ref}>
                {livePreview}
              </small>
            )}
          </span>
        {view.pendingMail > 0 && (
          <span className="capsule-panel__mail-badge" title={t("composer.capsuleMailPending", { n: view.pendingMail })}>
            {t("composer.capsuleMailPending", { n: view.pendingMail })}
          </span>
        )}
      </button>
    </div>
    );
  };
  const runningArtifactRows = runningArtifacts
    .filter((view) => !workflowChildren.nested.has(view.ref))
    .map((view) => renderRunningArtifactRow(view, false));

  // tl1433 四缺口①/④: one workflow run row — running (live elapsed, current
  // node, nested children) or just-finished (fixed duration, terminal badge).
  // The whole row opens the workflow panel with this run selected — the same
  // exit the right-dock task panel uses. Elapsed uses the capsule's own clock
  // format so the row reads like its neighbours.
  const renderWorkflowRow = (view: WorkflowRunRowView, ended: boolean) => {
    const until = ended ? view.endedAt : now;
    const elapsed = view.startedAt !== undefined && until !== undefined ? formatCapsuleElapsed(view.startedAt, until, t) : "";
    const meta = [
      ended ? "" : view.currentNode,
      t("workflowPanel.progress", { done: String(view.doneCount), total: String(view.totalCount) }),
      elapsed,
    ].filter(Boolean).join(" · ");
    const children = ended ? undefined : workflowChildren.byRun.get(view.runId);
    return (
      <div className="capsule-panel__wf" key={`${ended ? "wf-recent" : "wf"}:${view.runId}`} data-capsule-workflow-run={view.runId} data-capsule-workflow-state={view.state}>
        <div className="capsule-panel__row capsule-panel__row--ended capsule-panel__row--workflow">
          <button
            type="button"
            className="capsule-panel__row-main"
            aria-label={`${t("workflowPanel.title")} ${view.workflow}`}
            onClick={() => onOpenWorkflowRun?.(view.runId)}
          >
            <span className="capsule-panel__row-icon" aria-hidden="true">
              <GitBranch size={14} />
            </span>
            <span className="capsule-panel__copy">
              <Tooltip label={view.workflow} wrap fill>
                <strong>{view.workflow}</strong>
              </Tooltip>
              <small data-capsule-wf-meta={view.runId}>{meta}</small>
            </span>
            <span className="capsule-panel__outcome">{ended ? t(endedWorkflowRunStateKey(view.state)) : t("workflowPanel.run.running")}</span>
          </button>
        </div>
        {children && children.length > 0 && (
          <div className="capsule-panel__wf-children" data-capsule-wf-children={view.runId}>
            {children.map((child) => renderRunningArtifactRow(child, true))}
          </div>
        )}
      </div>
    );
  };

  const detailItems = useMemo(() => historyMessagesToItems(detail.messages, "capsule").items, [detail.messages]);
  const detailLiveStream = useMemo(
    () => resolveSubagentLiveStream(detailItems, selectedLiveProgress, selectedRunning, "capsule"),
    [detailItems, selectedLiveProgress, selectedRunning],
  );
  const detailLiveStreamId = detailLiveStream?.id;
  const detailLiveReasoningComplete = detailLiveStream?.reasoningComplete ?? false;
  const displayDetailItems = useMemo(
    () => appendSubagentLiveItem(detailItems, detailLiveStreamId, detailLiveReasoningComplete),
    [detailItems, detailLiveStreamId, detailLiveReasoningComplete],
  );
  const hasDetailContent = displayDetailItems.length > 0;
  // tl1928 live4: aggregate active sub-agent TPS onto the composer capsule
  // trigger button itself using the same wire SubagentProgress + 1s JobView.tps
  // SSOT, deduplicated across runningEntries, runningArtifacts, and
  // subagentProgress so one streaming sub-agent is never double-counted.
  const triggerTpsValue = useMemo(() => {
    if (!hasRunning) return 0;
    let total = 0;
    const seenProgress = new Set<object>();
    const seenKeys = new Set<string>();
    const noteKey = (k: string | undefined) => {
      if (k) seenKeys.add(k);
    };
    for (const entry of groups.agents) {
      const isSub = entry.job.kind === "subagent";
      const liveProg = lookupSubagentLiveProgress(subagentProgress, {
        ref: isSub ? entry.job.id : undefined,
        callId: entry.job.parentToolCallId,
        itemId: entry.job.id,
      });
      if (liveProg) {
        if (seenProgress.has(liveProg)) continue;
        seenProgress.add(liveProg);
        noteKey(liveProg.ref);
      }
      noteKey(entry.job.id);
      noteKey(entry.job.parentToolCallId);
      const tps = resolveSubagentTps(liveProg, entry.job.tps, true);
      if (tps) total += tps;
    }
    for (const view of runningArtifacts) {
      if (seenKeys.has(view.ref) || (view.parentToolCallId && seenKeys.has(view.parentToolCallId))) continue;
      const liveProg = lookupSubagentLiveProgress(subagentProgress, {
        ref: view.ref,
        callId: view.parentToolCallId,
      });
      if (liveProg) {
        if (seenProgress.has(liveProg)) continue;
        seenProgress.add(liveProg);
      }
      noteKey(view.ref);
      noteKey(view.parentToolCallId);
      const liveRunning = !liveProg || !isTerminalSubagentPhase(liveProg.phase);
      const tps = resolveSubagentTps(liveProg, undefined, liveRunning);
      if (tps) total += tps;
    }
    if (total === 0 && subagentProgress) {
      for (const prog of Object.values(subagentProgress)) {
        if (!prog || seenProgress.has(prog)) continue;
        seenProgress.add(prog);
        const tps = resolveSubagentTps(prog, undefined, true);
        if (tps) total += tps;
      }
    }
    return total;
  }, [hasRunning, groups.agents, runningArtifacts, subagentProgress]);
  const triggerTpsLabel = hasRunning ? formatSubagentTps(triggerTpsValue, labFlagEnabled("subagentTps")) : "";

  return (
    <span className="capsule" data-capsule-count={runningCount} data-capsule-ended-count={ended.length}>
      <button
        ref={triggerRef}
        type="button"
        className={`capsule__trigger${hasRunning ? " capsule__trigger--active" : " capsule__trigger--idle"}`}
        aria-label={t("composer.capsuleTitle")}
        aria-expanded={open}
        aria-haspopup="dialog"
        title={t("composer.capsuleTitle")}
        onClick={() => (open ? close() : setOpen(true))}
      >
        <Activity size={15} aria-hidden="true" />
        {/* 任务 497：徽标只计运行中。已结束子代理数只出现在面板内的
            「已结束子代理（n）」节标题里（自带口径），不再回填到这个无标注
            的入口徽标——否则空闲时徽标显示已结束数，会被误读成仍在运行。 */}
        {hasRunning && (
          <span className="capsule__badge" data-capsule-badge="running">
            {runningCount}
          </span>
        )}
        {hasRunning && triggerTpsLabel && (
          <span className="capsule__tps" data-capsule-trigger-tps={String(Math.round(triggerTpsValue))}>
            {triggerTpsLabel}
          </span>
        )}
      </button>
      <AnchoredPopover open={open} anchorRef={triggerRef} onClose={close} className={`capsule-panel${selected || bashDetail ? " capsule-panel--detail" : ""}`} align="start">
        <section role="dialog" aria-label={t("composer.capsuleTitle")}>
          {bashDetail ? (
            <BashJobOutputDetail
              job={bashDetail.job}
              tabId={bashDetail.tabId}
              onJobOutput={onJobOutput}
              onBack={() => setBashDetail(null)}
            />
          ) : selected ? (
            <>
              <header className="capsule-panel__header capsule-panel__header--detail">
                <button type="button" className="capsule-panel__back" aria-label={t("composer.capsuleBack")} onClick={() => { setSelected(null); setDetail(EMPTY_DETAIL); }}>
                  <ArrowLeft size={13} aria-hidden="true" />
                  {t("composer.capsuleBack")}
                </button>
                <strong className="capsule-panel__detail-title">
                  {selected.description || selected.name || selected.ref}
                  {selectedTpsLabel ? <span data-capsule-detail-tps={String(Math.round(selectedTpsValue ?? 0))}>{` · ${selectedTpsLabel}`}</span> : null}
                </strong>
              </header>
              {onSendMessage && sessionPath && (
                <SubagentMailComposer key={selected.ref} sessionPath={sessionPath} targetRef={selected.ref} onSendMessage={onSendMessage} />
              )}
              <div
                className="capsule-panel__history"
                data-capsule-history={selected.ref}
                data-capsule-history-state={detail.loading && !hasDetailContent ? "loading" : detail.failed && !hasDetailContent ? "failed" : !hasDetailContent ? "empty" : "ready"}
              >
                {detail.loading && !hasDetailContent ? (
                  <div className="capsule-panel__history-empty">{t("composer.capsuleHistoryLoading")}</div>
                ) : detail.failed && !hasDetailContent ? (
                  <div className="capsule-panel__history-empty">{t("composer.capsuleHistoryFailed")}</div>
                ) : !hasDetailContent ? (
                  <div className="capsule-panel__history-empty">{selectedRunning ? t("composer.capsuleHistoryPending") : t("composer.capsuleHistoryEmpty")}</div>
                ) : (
                  <Suspense fallback={<div className="capsule-panel__history-empty">{t("composer.capsuleHistoryLoading")}</div>}>
                    <LazyTranscript
                      items={displayDetailItems}
                      live={detailLiveStream}
                      running={selectedRunning}
                      onPrompt={() => {}}
                      questionNavigator={false}
                      rewindDisabled
                    />
                  </Suspense>
                )}
              </div>
            </>
          ) : (
            <>
              <header className="capsule-panel__header">{t("composer.capsuleTitle")}</header>
              {hasRunning || ended.length > 0 || runningArtifactRows.length > 0 || hasRecentWorkflows ? (
                <div className="capsule-panel__list">
                  {/* Task 440 ③: an open panel with nothing running states it
                      explicitly instead of silently shrinking to the ended
                      directory (or closing). */}
                  {!hasRunning && (
                    <div className="capsule-panel__running-empty" data-capsule-running-empty="true">
                      {t("composer.capsuleNoRunning")}
                    </div>
                  )}
                  {/* tl1433 四缺口①: running workflow runs lead (orchestration
                      before its children — the task panel's order); 四缺口③:
                      each run carries its nested workflow children. */}
                  {workflowViews.length > 0 && (
                    <div className="capsule-panel__group" data-capsule-group="workflow">
                      <div className="capsule-panel__group-title">{t("workflowPanel.title")}</div>
                      {workflowViews.map((view) => renderWorkflowRow(view, false))}
                    </div>
                  )}
                  {renderRunningGroup(t("composer.capsuleAgents"), groups.agents, "agent")}
                  {renderRunningGroup(t("composer.capsuleCommands"), groups.commands, "terminal")}
                  {runningArtifactRows.length > 0 && (
                    <div className="capsule-panel__group" data-capsule-group="running-subagents">
                      <div className="capsule-panel__group-title">{t("composer.capsuleMailRunning")}</div>
                      {runningArtifactRows}
                    </div>
                  )}
                  {/* tl1433 四缺口④: a finished run stays reachable for a while
                      (history entry → workflow panel on that run). */}
                  {hasRecentWorkflows && (
                    <div className="capsule-panel__group" data-capsule-group="workflow-recent">
                      <div className="capsule-panel__group-title">{t("workspace.workflowRecent")}</div>
                      {recentWorkflowViews.map((view) => renderWorkflowRow(view, true))}
                    </div>
                  )}
                  {ended.length > 0 && (
                    <div className="capsule-panel__group" data-capsule-group="ended" data-capsule-ended-expanded={endedExpanded}>
                      {/* 任务 558 折叠规则：已结束目录默认折叠（failed/interrupted 也算已结束），
                          运行区不受影响永远展开；手动展开会话内记住、不持久化。 */}
                      <div className="capsule-panel__group-title capsule-panel__ended-head">
                        <button
                          type="button"
                          className="capsule-panel__ended-toggle"
                          aria-expanded={endedExpanded}
                          title={endedExpanded ? t("composer.capsuleEndedCollapse") : t("composer.capsuleEndedExpand")}
                          onClick={() => setEndedExpanded((v) => !v)}
                        >
                          <ChevronDown size={11} aria-hidden="true" className="capsule-panel__ended-chevron" />
                          {t("composer.capsuleEnded", { n: ended.length })}
                        </button>
                        {onClearEndedSubagents && (
                          <InlineConfirmButton
                            label={t("composer.capsuleClear")}
                            confirmLabel={t("composer.capsuleClearConfirm")}
                            cancelLabel={t("common.cancel")}
                            disabled={clearing || deletingRef !== null}
                            danger
                            primary
                            onConfirm={() => void clearEnded()}
                          />
                        )}
                      </div>
                      {recordError && (
                        <div className="capsule-panel__record-error" role="alert" data-capsule-record-error="true">
                          {t("composer.capsuleRecordError")}
                          {recordError}
                        </div>
                      )}
                      {endedExpanded && endedRows}
                    </div>
                  )}
                </div>
              ) : (
                <div className="capsule-panel__empty" data-capsule-empty="true">
                  {endedLoaded ? t("composer.capsuleEmpty") : t("composer.capsuleHistoryLoading")}
                </div>
              )}
            </>
          )}
        </section>
      </AnchoredPopover>
    </span>
  );
}
