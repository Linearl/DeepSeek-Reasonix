// tl2566: the last ListTabs read can precede completion by many seconds.
// Exercise the actual stop button, bridge, reducer, projection and rendered run strip.
import assert from "node:assert/strict";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { installBridgeApp, installDom, renderComposer } from "./composerInboxHarness";
import { installTranscriptRaceClock } from "./helpers/transcriptRaceClock";
import { historySliceFromMessages } from "./mockHistorySlice";
import { en } from "../locales/en";
import { app } from "../lib/bridge";
import { STOP_SETTLE_LINGER_MS } from "../lib/stopButton";
import { runtimeStateStore, type RuntimeState } from "../lib/runtimeStateStore";
import type { HistorySliceRequest, TabMeta, WireEvent } from "../lib/types";
import { useController, TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE } from "../lib/useController";

const tabId = "stop-171";
const sessionPath = "/synthetic/stop.jsonl";
const turnId = "turn-A";
const started = Date.now() - 218_000;
let revision = 0;
let calls = 0;
let reads = 0;
let running = false;
let blockNextRead = false;
let releaseRead!: () => void;
let stopTarget = turnId;
let stopReceipt: Promise<void> | undefined;
let tabOverride: Partial<TabMeta> | undefined;
const capturedTabs: TabMeta[] = [];
let delayJobs = false;
let finishJobs: (() => void) | undefined;
const handlers = new Set<(e: WireEvent) => void>();
const sends: string[] = [];
const dom = installDom();

function project(active: boolean, cancelling: boolean, current = turnId) {
  const state: RuntimeState = {
    schemaVersion: 1, runtimeEpoch: "control", revision: ++revision,
    phase: active ? "executing" : "idle", running: active, turnId: active ? current : "",
    turnStatus: active ? "in_progress" : "", turnEventSeq: 0, pendingPrompt: false,
    cancelRequested: cancelling, cancellable: active, backgroundJobs: 0, activity: "",
  };
  runtimeStateStore.commit({ epoch: "host", revision, topics: [], sessions: [{
    tabId, scope: "project", workspaceRoot: "/synthetic", topicId: "topic", sessionPath,
    sessionGeneration: 1, open: true, remote: false, freshness: "synced", state,
  }] });
  runtimeStateStore.flush();
}

const shared = {
  sessionPath, sessionRevision: 1, sessionDigest: "v1", cwd: "/synthetic",
  workspaceRoot: "/synthetic", workspaceName: "synthetic", workspacePath: "/synthetic",
  label: "test", toolApprovalMode: "ask", tokenMode: "full", ready: true,
} as const;
window.runtime = {
  EventsOn: (name, cb) => {
    if (name === "agent:event") handlers.add(cb);
    return () => { handlers.delete(cb); };
  },
  BrowserOpenURL: () => {},
};
const bridge = {
  ListTabs: async (): Promise<TabMeta[]> => {
    const cancelling = running && calls > 0;
    if (cancelling) reads++;
    const snapshot: TabMeta = { ...shared, id: tabId, scope: "project", topicId: "topic", topicTitle: "test",
      running, cancellable: running, active: true, mode: "normal", cancelRequested: cancelling,
      turnId: running ? turnId : undefined, turnStartedAt: running ? started : undefined,
      stopLevel: cancelling ? 1 : 0, ...tabOverride };
    if (tabOverride) capturedTabs.push(snapshot);
    if (blockNextRead) {
      blockNextRead = false;
      await new Promise<void>(resolve => { releaseRead = resolve; });
    }
    return [snapshot];
  },
  MetaForTab: async () => ({ ...shared, eventChannel: "agent:event", autoApproveTools: false,
    bypass: false, collaborationMode: "normal", goal: "", goalStatus: "stopped" }),
  ContextUsageForTab: async () => ({ used: 0, window: 1000, sessionTokens: 0 }),
  EffortForTab: async () => ({ supported: true, current: "auto", default: "auto", levels: ["auto"] }),
  BalanceForTab: async () => ({ available: false, display: "" }),
  JobsForTab: async () => {
    if (delayJobs) {
      delayJobs = false;
      await new Promise<void>(resolve => { finishJobs = resolve; });
    }
    return [];
  },
  CheckpointsForTab: async () => [],
  HistorySliceForTab: async (id: string, request: HistorySliceRequest) =>
    historySliceFromMessages(id, [], request, { revision: 1, digest: "v1" }),
  HistoryCheckpointTurnsForTab: async () => [],
  ReplayPendingPrompts: async () => {},
  StartTurnForTab: async (id: string, input: string, submissionId: string) => {
    assert.equal(id, tabId);
    assert(submissionId);
    sends.push(input);
    return { turnId: "turn-old" };
  },
  InterruptTurnForTab: async (id: string, turn: string) => {
    assert.deepEqual([id, turn], [tabId, stopTarget]);
    calls++;
    if (stopReceipt) await stopReceipt;
  },
};
installBridgeApp(bridge);

let controller!: ReturnType<typeof useController>;
function Probe() {
  controller = useController();
  return null;
}
const tick = () => new Promise<void>((resolve) => setTimeout(resolve, 0));
async function emit(e: WireEvent) {
  await act(async () => {
    assert.equal(handlers.size, 1);
    for (const cb of handlers) cb({ tabId, turnId, ...e });
    await tick();
  });
}
function props() {
  const { state, cancel, turnRuntimeState } = controller;
  return { tabId, sessionKey: sessionPath, inboxSessionPath: sessionPath,
    onSend: async (value: string, submit?: string) => { await controller.send(value, submit); },
    running: state.running, turnId: state.activeTurnId, turnRuntimeState, onCancel: cancel,
    stopLevel: state.stopLevel, stopDeadlineUnix: state.stopDeadlineUnix,
    turnDoneAt: state.turnDoneAt, turnStartAt: state.turnStartAt, lastTurnDoneAt: state.lastTurnDoneAt };
}
const text = () => document.querySelector(".composer-run-strip__text")?.textContent ?? "";
const button = () => document.querySelector<HTMLButtonElement>(".composer__btn--stop");
const root = createRoot(document.createElement("div"));
let view: Awaited<ReturnType<typeof renderComposer>> | undefined;
try {
  await act(async () => { root.render(<Probe />); await tick(); });
  assert.equal(controller.activeTabId, tabId);
  running = true;
  await act(async () => project(true, false));
  await emit({ kind: "turn_started", turnStartedAt: started });
  await emit({ kind: "tool_dispatch", tool: { id: "unsettled", name: "read_file", readOnly: true, args: "{}" } });
  assert(controller.state.items.some(i => i.kind === "tool" && i.status === "running"));
  view = await renderComposer(props());
  const input = document.querySelector<HTMLTextAreaElement>("textarea.composer__input:not(.composer__input--measure)");
  const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, "value")?.set;
  assert(input && setter && !input.disabled);
  await act(async () => {
    input.focus();
    setter.call(input, "continue");
    input.dispatchEvent(new window.InputEvent("input", { bubbles: true, data: "continue", inputType: "insertText" }));
    input.dispatchEvent(new window.KeyboardEvent("keyup", { bubbles: true, key: "e" }));
    await tick();
  });
  assert.equal(input.value, "continue");
  const stop = button();
  assert(stop && !stop.disabled);
  await act(async () => { stop.click(); await tick(); });
  assert.equal(calls, 1);
  await act(async () => project(true, true));
  // Wait for all four real cancel reconciles. No completion is delivered until then.
  const limit = performance.now() + 10_000;
  while (reads < 4 && performance.now() < limit) {
    await act(async () => { await new Promise(resolve => setTimeout(resolve, 25)); });
  }
  assert.equal(reads, 4);
  assert.equal(controller.state.stopLevel, 1);
  await view.rerender(props());
  assert(text().includes(en["status.jobStopping"]));
  assert.equal(controller.turnRuntimeState, "stopping");

  // A read started just before completion must remain shareable within that
  // burst, but must not be reused by a new reconcile after the terminal event.
  blockNextRead = true;
  await act(async () => {
    const before = app.ListTabs();
    const sameBurst = app.ListTabs();
    assert.equal(reads, 5);
    running = false;
    for (const cb of handlers) cb({ tabId, turnId, kind: "turn_done", status: "interrupted" });
    const after = app.ListTabs();
    releaseRead();
    const levels = (await Promise.all([before, sameBurst, after])).map(tabs => tabs[0]?.stopLevel);
    console.log({ levels });
    assert.deepEqual(levels, [1, 1, 0]);
    await tick();
  });
  assert(controller.state.running, "a still-active runtime projection must not be hidden");
  const done = controller.state.turnDoneAt;
  assert(done >= started + 218_000);
  assert.equal(controller.state.cancelRequested, false);
  assert(controller.state.items.some(i => i.kind === "tool" && i.status === "stopped"));
  await view.rerender(props());
  console.log("Rendered the still-busy projection after the terminal event");
  await act(async () => project(false, false));
  await view.rerender(props());
  // tl1420 intentionally keeps a disabled receipt visible for 1.5 seconds.
  assert.equal(button()?.disabled && button()?.classList.contains("composer__btn--stop-settled"), true,
    "the drained turn should briefly show a disabled stopped button");
  assert(!text().includes(en["status.jobStopping"]));
  await act(async () => { await new Promise(resolve => setTimeout(resolve, STOP_SETTLE_LINGER_MS + 100)); });
  const snapshot = () => ({
    running: controller.state.running, stopLevel: controller.state.stopLevel,
    deadline: controller.state.stopDeadlineUnix, runtime: controller.turnRuntimeState,
    stopping: text().includes(en["status.jobStopping"]), stopButton: Boolean(button()),
    clockFrozen: controller.state.turnDoneAt === done,
  });
  const settled = snapshot();
  await emit({ kind: "notice", code: TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE, text: "released" });
  await view.rerender(props());
  console.log({ reads, calls, settled, afterRelease: snapshot() });
  assert.deepEqual(settled, { running: false, stopLevel: 0, deadline: 0, runtime: "idle",
    stopping: false, stopButton: false, clockFrozen: true });
  assert.deepEqual(snapshot(), settled);
  assert(input.isConnected && !input.disabled);
  assert.equal(input.value, "continue", "stop must preserve the draft in the same editor");
  assert.deepEqual(sends, [], "no implicit resubmission");
  const send = document.querySelector<HTMLButtonElement>(".composer__btn--send");
  assert(send && !send.disabled && !send.classList.contains("composer__btn--steer"));
  await act(async () => { send.click(); await tick(); });
  assert.deepEqual(sends, ["continue"]);
  assert.equal(controller.state.items.filter(i => i.kind === "user" && i.text === "continue").length, 1);
  assert.equal(calls, 1);
  console.log("PASS stop settlement with unfinished tool and late recovery notice");

  // A no-op stop has already read idle, then blocks on its ancillary queries.
  // The next turn may start while the previous receipt is still in flight.
  stopTarget = "turn-old";
  await emit({ kind: "turn_started", turnId: stopTarget });
  delayJobs = true;
  await act(async () => { await controller.cancel(); await tick(); });
  assert.equal(calls, 2);
  assert(finishJobs, "cancel reconcile reached the delayed jobs query");
  assert(!controller.state.running, "the old turn is already idle");
  const notices = () => controller.state.items.filter(i => i.kind === "notice").length;
  const prior = notices();
  await emit({ kind: "turn_started", turnId: "turn-new" });
  await emit({ kind: "tool_dispatch", turnId: "turn-new",
    tool: { id: "next", name: "read_file", args: "{}", readOnly: true } });
  const releaseJobs = finishJobs;
  await act(async () => { releaseJobs(); await tick(); });
  assert.equal(notices(), prior, "no old-turn ended notice on a new turn");
  assert.equal(controller.state.activeTurnId, "turn-new");
  assert(controller.state.running && controller.state.turnActive);
  assert(controller.state.items.some(i => i.kind === "tool" && i.status === "running"));
  console.log("PASS delayed idle receipt leaves the new turn and its tool alone");

  // React can paint consecutive turns without rendering the intermediate idle frame.
  await act(async () => project(true, false, "turn-new"));
  let pressed = 0;
  const cancel = async () => { pressed++; return { discardedItemIds: [] }; };
  await view.rerender({ ...props(), onCancel: cancel });
  await act(async () => { button()?.click(); await tick(); });
  assert.equal(pressed, 1);
  assert(text().includes(en["status.jobStopping"]));
  await view.rerender({ ...props(), turnId: undefined, onCancel: cancel });
  assert(text().includes(en["status.jobStopping"]), "an absent ID alone cannot end a stop");
  await view.rerender({ ...props(), onCancel: cancel });
  assert(text().includes(en["status.jobStopping"]), "same-turn refresh retains the press");
  await act(async () => {
    for (const cb of handlers) {
      cb({ tabId, turnId: "turn-new", kind: "turn_done", status: "interrupted" });
      cb({ tabId, turnId: "turn-next", kind: "turn_started" });
    }
    project(true, false, "turn-next");
    await tick();
  });
  assert.equal(controller.state.activeTurnId, "turn-next");
  assert.equal(controller.turnRuntimeState, "running");
  await view.rerender({ ...props(), onCancel: cancel });
  assert(!text().includes(en["status.jobStopping"]), "a new turn cannot inherit the local stop press");
  assert.equal(pressed, 1);
  assert(button() && !button()?.disabled);
  await emit({ kind: "turn_done", turnId: "turn-next", status: "completed" });
  await act(async () => project(false, false, "turn-next"));
  await view.rerender({ ...props(), onCancel: cancel });
  assert(!button(), "a naturally completed turn cannot inherit the stopped receipt either");
  console.log("PASS back-to-back turns do not inherit the previous stop button");

  // A resumed run may legitimately reuse a turn ID. The completed turn, not
  // the draft, owns both its local click and its still-unsettled promise.
  const reused = "same-id";
  await emit({ kind: "turn_started", turnId: reused });
  await act(async () => project(true, false, reused));
  const release: Array<() => void> = [];
  const hold = () => new Promise<{ discardedItemIds: string[] }>(resolve => {
    release.push(() => resolve({ discardedItemIds: [] }));
  });
  const escape = () => input.dispatchEvent(new window.KeyboardEvent("keydown", {
    key: "Escape", code: "Escape", bubbles: true, cancelable: true,
  }));
  await view.rerender({ ...props(), onCancel: hold });
  await act(async () => { button()?.click(); await tick(); });
  assert.equal(release.length, 1);
  assert(button()?.disabled);
  const priorDone = controller.state.lastTurnDoneAt;
  await emit({ kind: "turn_done", turnId: reused, status: "interrupted" });
  assert(controller.state.running && controller.state.turnDoneAt > 0);
  await view.rerender({ ...props(), onCancel: hold });
  assert(button()?.disabled, "a busy projection after terminal still belongs to the old request");
  await act(async () => { escape(); await tick(); });
  assert.equal(release.length, 1, "no repeat while the previous projection is draining");
  await emit({ kind: "turn_started", turnId: reused });
  await act(async () => project(true, false, reused));
  assert.equal(controller.state.activeTurnId, reused);
  assert.notEqual(controller.state.lastTurnDoneAt, priorDone);
  await view.rerender({ ...props(), onCancel: hold });
  const resumed = { stopping: text().includes(en["status.jobStopping"]), disabled: button()?.disabled };
  await act(async () => { escape(); await tick(); });
  await act(async () => { release[0](); await tick(); });
  assert.deepEqual({ ...resumed, presses: release.length, blockedAgain: button()?.disabled },
    { stopping: false, disabled: false, presses: 2, blockedAgain: true },
    "the first completion cannot block the resumed turn or release its in-flight stop");
  await act(async () => { escape(); button()?.click(); await tick(); });
  assert.equal(release.length, 2, "duplicate keyboard and pointer stop must be coalesced");
  await act(async () => { release[1](); await tick(); });
  assert.equal(button()?.disabled, false);
  assert.deepEqual(sends, ["continue"]);
  console.log("PASS a reused ID with an observed terminal has its own stop and in-flight guard");

  // No turn_done for A. An unrelated list read is already in flight when B
  // starts, but the stop receipt initiates its reconcile AFTER B's approval.
  // Keep the two reads inside 200 ms with strictly ordered lifecycle clocks.
  await emit({ kind: "turn_done", turnId: reused, status: "interrupted" });
  await act(async () => project(false, false));
  const originalNow = Object.getOwnPropertyDescriptor(performance, "now");
  const origin = performance.now();
  const start = Date.now();
  const clock = installTranscriptRaceClock(window);
  const observed = [];
  try {
    await clock.advanceClock(start - Date.now());
    Object.defineProperty(performance, "now", { configurable: true, value: () => origin + (Date.now() - start) });
    for (const level of [0, 2] as const) {
      stopTarget = `missed-A-${level}`;
      const next = `external-B-${level}`;
      const tool = `tool-${next}`;
      const prompt = `approval-${next}`;
      const priorCalls: number = calls;
      let releaseStop!: () => void;
      stopReceipt = new Promise<void>(resolve => { releaseStop = resolve; });
      try {
        await emit({ kind: "turn_started", turnId: stopTarget });
        await act(async () => project(true, false, stopTarget));
        let stopping!: ReturnType<typeof controller.cancel>;
        await act(async () => { stopping = controller.cancel(); });
        assert.equal(calls, priorCalls + 1);
        assert(controller.state.cancelRequested);

        capturedTabs.length = 0;
        tabOverride = { running: level === 2, cancellable: level === 2, cancelRequested: level === 2,
          turnId: level === 2 ? stopTarget : undefined, stopLevel: level };
        blockNextRead = true;
        const old = app.ListTabs();
        const same = app.ListTabs();
        assert.equal(capturedTabs.length, 1, "two same-turn callers must share A's in-flight read");
        await clock.advanceClock(10);
        tabOverride = { running: true, cancellable: true, turnId: next, pendingPrompt: true,
          cancelRequested: false, stopLevel: 0 };
        await emit({ kind: "turn_started", turnId: next });
        await act(async () => project(true, false, next));
        await emit({ kind: "tool_dispatch", turnId: next,
          tool: { id: tool, name: "read_file", readOnly: true, args: "{}" } });
        await emit({ kind: "approval_request", turnId: next,
          approval: { id: prompt, tool: "bash", subject: "B only" } });
        assert.equal(controller.state.approval?.id, prompt);
        assert(controller.state.items.some(i => i.kind === "tool" && i.id === tool && i.status === "running"));
        assert.equal(capturedTabs.length, 1, "no intervening read before A's stop receipt");
        await clock.advanceClock(10);
        await act(async () => { releaseStop(); assert(!(await stopping).failed); });
        await clock.advanceClock(0);
        const sampled = capturedTabs.map(tab => tab.turnId ?? "idle");
        await act(async () => {
          releaseRead();
          const stale = await Promise.all([old, same]);
          assert.deepEqual(stale.map(tabs => tabs[0]?.stopLevel), [level, level]);
          await tick();
        });
        const s = controller.state;
        observed.push({ level, sampled, turn: s.activeTurnId, running: s.running && s.turnActive,
          toolRunning: s.items.some(i => i.kind === "tool" && i.id === tool && i.status === "running"),
          pending: s.pendingPrompt && s.approval?.id === prompt && s.approval.turnId === next,
          cancelRequested: s.cancelRequested, stopLevel: s.stopLevel, calls: calls - priorCalls });
        await emit({ kind: "turn_done", turnId: next, status: "completed" });
      } finally {
        releaseStop();
        releaseRead?.();
        stopReceipt = undefined;
        tabOverride = undefined;
      }
    }
  } finally {
    clock.restore();
    if (originalNow) Object.defineProperty(performance, "now", originalNow);
    else Reflect.deleteProperty(performance, "now");
  }
  assert.deepEqual(observed, [0, 2].map(level => ({
    level, sampled: [level === 2 ? "missed-A-2" : "idle", `external-B-${level}`],
    turn: `external-B-${level}`, running: true, toolRunning: true, pending: true,
    cancelRequested: false, stopLevel: 0, calls: 1,
  })), "after a missed terminal, neither idle nor L2 from A may settle or retarget B");

  // Here even the invocation is late: the button rendered for A has not
  // reached the bridge when B takes over the same tab and session.
  const requests: Array<[string, string, string[]]> = [];
  let completeVoid!: () => void;
  let waitingId = "";
  const deferAck = (...args: string[]) => new Promise<void>(resolve => {
    waitingId = args[args.length - 1];
    completeVoid = resolve;
  });
  const admissions: Array<{ id: string; input: string; submissionId: string; admit: (turnId: string) => void }> = [];
  installBridgeApp({
    ...bridge,
    SubmitDisplayToTabWithID: deferAck,
    SubmitEditedDisplayToTabWithID: deferAck,
    SubmitDeliveryRecoveryToTabWithID: deferAck,
    SubmitInitialGoalToTabWithID: async (...args: string[]) => { await deferAck(...args); return []; },
    SubmitInvocationsToTabWithID: deferAck,
    StartTurnForTab: (id: string, input: string, submissionId: string) =>
      new Promise<{ turnId: string }>(resolve => {
        admissions.push({ id, input, submissionId, admit: turnId => resolve({ turnId }) });
      }),
    InterruptTurnForTab: async (id: string, turn: string) => {
      requests.push([id, turn, []]);
      if (stopReceipt) await stopReceipt;
    },
    InterruptTurnWithInboxItemsForTab: async (id: string, turn: string, items: string[]) => {
      requests.push([id, turn, [...items]]);
      return { discardedItemIds: [...items] };
    },
    CancelTab: async (id: string) => { requests.push([id, "legacy", []]); },
    CancelTabWithInboxItems: async (id: string, items: string[]) => { requests.push([id, "legacy", [...items]]); },
    CancelTabWithResult: async (id: string) => {
      requests.push([id, "unbound", []]);
      return { tabId: id, cancelled: true, ownerElsewhere: false, noRunningTurn: false };
    },
    CancelTabWithInboxItemsResult: async (id: string, items: string[]) => {
      requests.push([id, "unbound", [...items]]);
      return { discardedItemIds: [...items] };
    },
  });
  await emit({ kind: "turn_started", turnId: "intent-A" });
  await act(async () => project(true, false, "intent-A"));
  await view.rerender(props());
  assert.equal(controller.state.activeTurnId, "intent-A");
  assert(button() && !button()?.disabled);
  const cancelFromA = controller.cancel;
  await emit({ kind: "turn_done", turnId: "intent-A", status: "completed" });
  await emit({ kind: "turn_started", turnId: "intent-B" });
  await act(async () => project(true, false, "intent-B"));
  await emit({ kind: "tool_dispatch", turnId: "intent-B",
    tool: { id: "intent-tool-B", name: "read_file", readOnly: true, args: "{}" } });
  await emit({ kind: "approval_request", turnId: "intent-B",
    approval: { id: "intent-approval-B", tool: "bash", subject: "B only" } });
  await view.rerender(props());
  assert.equal(controller.state.approval?.id, "intent-approval-B");
  tabOverride = { running: true, cancellable: true, turnId: "intent-B", pendingPrompt: true };
  const staleReceipts: Array<Awaited<ReturnType<typeof cancelFromA>>> = [];
  await act(async () => {
    staleReceipts.push(await cancelFromA(), await cancelFromA(["queued-A"]));
    await tick();
  });
  assert.deepEqual(requests, [], "neither old click may stop B or withdraw queued items");
  for (const receipt of staleReceipts) {
    assert.deepEqual(receipt.discardedItemIds, []);
    assert.equal(receipt.restoredText, undefined);
    assert(!receipt.failed);
  }
  assert.equal(controller.state.activeTurnId, "intent-B");
  assert(controller.state.running && controller.state.turnActive && !controller.state.cancelRequested);
  assert.equal(controller.state.stopLevel, 0);
  assert(controller.state.items.some(i => i.kind === "tool" && i.id === "intent-tool-B" && i.status === "running"));
  assert(controller.state.pendingPrompt && controller.state.approval?.id === "intent-approval-B");
  assert.equal(controller.state.approval?.turnId, "intent-B");

  tabOverride = { ...tabOverride, pendingPrompt: false, cancelRequested: true, stopLevel: 1 };
  await act(async () => { assert(!(await controller.cancel()).failed); await tick(); });
  assert.deepEqual(requests, [[tabId, "intent-B", []]], "B's own stop still targets B exactly once");
  assert(controller.state.cancelRequested);

  // An optimistic send already owns a submission before it has a turn ID.
  // Neither a numbered stop nor a previous unnumbered stop owns that gap.
  tabOverride = undefined;
  await emit({ kind: "turn_done", turnId: "intent-B", status: "interrupted" });
  await act(async () => project(false, false));
  requests.length = 0;
  let oldCancel = cancelFromA;
  const draft = "same text, different submission";
  for (const next of ["pending-B", "pending-C"]) {
    await act(async () => { await controller.send(draft); });
    const pending = admissions[admissions.length - 1];
    assert(pending && pending.id === tabId && pending.input === draft && pending.submissionId);
    assert.equal(controller.state.activeTurnId, undefined);
    assert.equal(controller.state.pendingSubmissionId, pending.submissionId);
    assert.equal(controller.state.pendingUser, draft);
    assert(controller.state.running && !controller.state.discardTurn);
    const ownCancel = controller.cancel;
    await act(async () => {
      for (const receipt of [await oldCancel(), await oldCancel(["old-queued"])]) {
        assert.deepEqual(receipt.discardedItemIds, []);
        assert.equal(receipt.restoredText, undefined);
        assert(!receipt.failed);
      }
    });
    assert.deepEqual(requests, [], "stale clicks cannot cancel or withdraw before admission");
    assert.equal(controller.state.pendingSubmissionId, pending.submissionId);
    assert.equal(controller.state.pendingUser, draft);
    assert(controller.state.running && !controller.state.cancelRequested && !controller.state.discardTurn);
    tabOverride = { running: true, turnId: next, pendingPrompt: false, cancellable: true, cancelRequested: false };
    await act(async () => { pending.admit(next); await tick(); });
    assert.equal(controller.state.activeTurnId, next);
    assert.equal(controller.state.pendingSubmissionId, undefined);
    await emit({ kind: "turn_started", turnId: next });
    await act(async () => project(true, false, next));
    await emit({ kind: "tool_dispatch", turnId: next,
      tool: { id: next, name: "read_file", readOnly: true, args: "{}" } });
    await act(async () => { await oldCancel(); });
    assert.deepEqual(requests, [], "the previous click cannot retarget the admitted turn either");
    assert(controller.state.running && controller.state.turnActive && !controller.state.cancelRequested, "the admitted turn must remain live");
    assert(controller.state.items.some(i => i.kind === "tool" && i.id === next && i.status === "running"), "the admitted tool must stay live");
    tabOverride = undefined;
    await emit({ kind: "turn_done", turnId: next, status: "completed" });
    await act(async () => project(false, false));
    oldCancel = ownCancel;
  }
  assert.equal(admissions.length, 2);
  assert.notEqual(admissions[0].submissionId, admissions[1].submissionId);

  // A current click must still be able to withdraw its own unnumbered send.
  await act(async () => { await controller.send(draft); });
  assert.equal(controller.state.activeTurnId, undefined);
  assert.equal(controller.state.pendingSubmissionId, admissions[2].submissionId);
  let waiting!: ReturnType<typeof controller.cancel>;
  await act(async () => { waiting = controller.cancel(); await tick(); });
  assert.deepEqual(requests, [], "an empty lookup must not cancel an unknown successor without a turn ID");
  assert.equal(controller.state.pendingUser, undefined);
  assert.equal(controller.state.pendingSubmissionId, undefined);
  assert.equal(controller.state.activeTurnId, undefined);
  assert(controller.state.discardTurn);
  await act(async () => {
    admissions[2].admit("withdrawn");
    const receipt = await waiting;
    assert.equal(receipt.restoredText, draft);
    assert(!receipt.failed);
  });
  assert.deepEqual(requests, [[tabId, "withdrawn", []]]);
  await emit({ kind: "turn_done", turnId: "withdrawn", status: "interrupted" });
  requests.length = 0;

  // Withdrawal is valid at click time. Its lookup can return a successor
  // that started automatically, without another local send to invalidate it.
  const withdrawals: Array<{ items: string[]; requests: typeof requests; discarded: string[] }> = [];
  for (const items of [[], ["queued-for-B"]]) {
    const previous = `withdraw-B-${items.length}`;
    const next = `automatic-C-${items.length}`;
    await act(async () => { await controller.send(previous); });
    const pending: (typeof admissions)[number] = admissions[admissions.length - 1];
    assert.equal(controller.state.pendingSubmissionId, pending.submissionId);
    assert.equal(controller.state.pendingUser, previous);
    assert.equal(controller.state.activeTurnId, undefined);
    capturedTabs.length = 0;
    tabOverride = { running: true, cancellable: true, turnId: next };
    blockNextRead = true;
    let withdrawing!: ReturnType<typeof controller.cancel>;
    let sharedRead!: Promise<TabMeta[]>;
    try {
      await act(async () => {
        const lookupAt = performance.now();
        withdrawing = controller.cancel(items);
        assert.equal(capturedTabs.length, 1, "withdrawal started the blocked lookup");
        sharedRead = app.ListTabs();
        assert(performance.now() - lookupAt < 200, "the witness read must be inside the coalescing window");
        assert.equal(capturedTabs.length, 1, "the witness shared the pending withdrawal lookup");
      });
      assert(controller.state.discardTurn && !controller.state.pendingSubmissionId);
      assert.deepEqual(requests, []);
      await emit({ kind: "turn_done", turnId: previous, submissionId: pending.submissionId, status: "interrupted" });
      assert(!controller.state.discardTurn);
      await emit({ kind: "turn_started", turnId: next });
      await act(async () => project(true, false, next));
      await emit({ kind: "tool_dispatch", turnId: next,
        tool: { id: next, name: "read_file", readOnly: true, args: "{}" } });
      assert.equal(controller.state.activeTurnId, next);
      assert(controller.state.items.some(i => i.kind === "tool" && i.id === next && i.status === "running"));
      assert.deepEqual(requests, [], "the lookup has not returned yet");
      await act(async () => {
        releaseRead();
        assert.equal((await sharedRead)[0]?.turnId, next);
        const receipt = await withdrawing;
        withdrawals.push({ items, requests: requests.splice(0), discarded: receipt.discardedItemIds });
        pending.admit(previous);
        await tick();
      });
      assert.equal(controller.state.activeTurnId, next);
      assert(controller.state.running && controller.state.turnActive && !controller.state.cancelRequested);
      assert(controller.state.items.some(i => i.kind === "tool" && i.id === next && i.status === "running"));
      tabOverride = undefined; // The background probe after the terminal must also see idle.
      await emit({ kind: "turn_done", turnId: next, status: "completed" });
      await act(async () => project(false, false));
    } finally {
      releaseRead();
      tabOverride = undefined;
    }
  }

  // Composer sees A running and then B pending, with no idle props in between.
  tabOverride = { running: true, turnId: "painted-A", pendingPrompt: false, cancellable: true, cancelRequested: false };
  await emit({ kind: "turn_started", turnId: "painted-A" });
  await act(async () => project(true, false, "painted-A"));
  await view.rerender(props());
  assert.equal(controller.state.activeTurnId, "painted-A");
  assert(button() && !button()?.disabled);
  const paintedDone = controller.state.lastTurnDoneAt;
  tabOverride = undefined;
  await emit({ kind: "turn_done", turnId: "painted-A", status: "completed" });
  await act(async () => project(false, false));
  const newDraft = "withdraw this new draft";
  await act(async () => { await controller.send(newDraft); });
  const current = admissions[admissions.length - 1];
  assert(controller.state.running && controller.state.lastTurnDoneAt > paintedDone);
  assert.equal(controller.state.activeTurnId, undefined);
  assert.equal(controller.state.pendingSubmissionId, current.submissionId);
  const targets: Array<string | undefined> = [];
  const cancelCurrent = controller.cancel;
  await view.rerender({ ...props(), onCancel: (items, target) => {
    targets.push(target);
    return cancelCurrent(items, target);
  } });
  const firstPress = button();
  assert(firstPress && !firstPress.disabled);
  await act(async () => { firstPress.click(); await tick(); });
  assert(controller.state.discardTurn && !controller.state.pendingSubmissionId);
  assert.equal(controller.state.activeTurnId, undefined);
  await act(async () => { current.admit("painted-B"); await tick(); });
  assert.deepEqual({ withdrawals, targets, requests }, {
    withdrawals: [[], ["queued-for-B"]].map(items => ({ items, requests: [], discarded: [] })),
    targets: [undefined], requests: [[tabId, "painted-B", []]],
  }, "a late lookup must spare C, and B's first click must not inherit A's turn ID");
  assert(input.isConnected);
  assert.equal(input.value, newDraft);
  await emit({ kind: "turn_done", turnId: "painted-B", status: "interrupted" });
  requests.length = 0;

  // The host already runs C, but neither B's terminal nor C's start has
  // reached the frontend. The lookup alone cannot identify B's submission.
  const beforeEvents: typeof withdrawals = [];
  for (const items of [[], ["queued-for-B"]]) {
    const previous = `unseen-B-${items.length}`;
    const next = `unseen-C-${items.length}`;
    await act(async () => { await controller.send(previous); });
    const pending: (typeof admissions)[number] = admissions[admissions.length - 1];
    assert.equal(controller.state.pendingSubmissionId, pending.submissionId);
    assert.equal(controller.state.activeTurnId, undefined);
    capturedTabs.length = 0;
    tabOverride = { running: true, cancellable: true, turnId: next, turnSubmissionId: items.length ? "other" : undefined };
    blockNextRead = true;
    let withdrawing!: ReturnType<typeof controller.cancel>;
    try {
      await act(async () => { withdrawing = controller.cancel(items); });
      assert(controller.state.discardTurn && !controller.state.pendingSubmissionId);
      assert.deepEqual(capturedTabs.map(tab => tab.turnId), [next]);
      assert.deepEqual(requests, []);
      await act(async () => {
        releaseRead();
        const receipt = await withdrawing;
        beforeEvents.push({ items, requests: requests.splice(0), discarded: receipt.discardedItemIds });
        pending.admit(previous);
      });
      await emit({ kind: "turn_done", turnId: previous, submissionId: pending.submissionId, status: "interrupted" });
      await emit({ kind: "turn_started", turnId: next });
      await act(async () => project(true, false, next));
      assert.equal(controller.state.activeTurnId, next);
      assert(controller.state.running && !controller.state.cancelRequested && !controller.state.discardTurn);
      tabOverride = undefined;
      await emit({ kind: "turn_done", turnId: next, status: "completed" });
      await act(async () => project(false, false));
    } finally {
      releaseRead();
      tabOverride = undefined;
    }
  }

  for (const items of [[], ["own-guidance"]]) {
    await act(async () => { await controller.send("matched submission"); });
    const own: (typeof admissions)[number] = admissions[admissions.length - 1];
    const owner = "matched-" + items.length;
    tabOverride = { running: true, cancellable: true, turnId: owner, turnSubmissionId: own.submissionId };
    await act(async () => {
      const receipt = await controller.cancel(items);
      assert.deepEqual(requests.splice(0), [[tabId, owner, items]]);
      assert.deepEqual(receipt.discardedItemIds, items);
      own.admit(owner);
    });
    tabOverride = undefined;
    await emit({ kind: "turn_done", turnId: owner, submissionId: own.submissionId, status: "interrupted" });
    await act(async () => project(false, false));
  }

  // B is admitted, but has not emitted turn_started. A's delayed stop
  // receipt must reconcile against a post-admission read even within 200 ms.
  // Display, structured and goal submissions acknowledge admission without a turn ID.
  // An early idle poll must not hide an operation which later starts successfully.
  for (const method of ["display", "edited", "structured", "recovery", "goal"]) {
    for (const same of [true, false]) {
      const id = method + (same ? "-owner" : "-other");
      const display = "summary";
      const submit = display + "\nselection";
      let sent!: Promise<unknown>;
      waitingId = "";
      await act(async () => {
        sent = method === "recovery" ? controller.recoverDeliveryToTab(tabId, display, submit)
          : method === "display" ? controller.send(display, submit)
          : controller.sendToTab(tabId, display, submit, method === "edited" ? "original" : undefined,
            method === "structured" ? { display, input: submit, invocations: [] } : undefined,
            method === "goal" ? { goal: "verify", collaborationMode: "goal", toolApprovalMode: "ask" } : undefined);
      });
      const expected = waitingId;
      assert(expected && controller.state.pendingSubmissionId === expected, method);
      tabOverride = { running: false, turnId: undefined, cancellable: false };
      let withdrawing!: ReturnType<typeof controller.cancel>;
      const items = method === "display" ? [] : ["queue-entry"];
      await act(async () => { withdrawing = controller.cancel(items); await tick(); });
      assert.deepEqual(requests, []);
      tabOverride = { running: true, turnId: id, cancellable: true, turnSubmissionId: same ? expected : "next" };
      await act(async () => {
        completeVoid();
        await sent;
        const reply = await withdrawing;
        assert.deepEqual(requests.splice(0), same ? [[tabId, id, items]] : [], id);
        assert.deepEqual(reply.discardedItemIds, same ? items : []);
      });
      tabOverride = undefined;
      await emit({ kind: "turn_done", turnId: id, submissionId: expected, status: "interrupted" });
      await act(async () => project(false, false));
    }
  }

  // A void receipt may settle before the user presses Stop. A stale in-flight
  // idle read must not be mistaken for proof that the acknowledged submission
  // is absent. Check the actual calls, whether the implementation waits for the
  // old read before refreshing or bypasses it immediately.
  const afterAck: { method: string; same: boolean; calls: typeof requests }[] = [];
  for (const method of ["display", "recovery"]) {
    for (const same of [true, false]) {
      const display = `${method} acknowledged before withdrawal`;
      const submit = `${display} with distinct submit text`;
      let sent!: Promise<unknown>;
      waitingId = "";
      await act(async () => {
        sent = method === "recovery"
          ? controller.recoverDeliveryToTab(tabId, display, submit)
          : controller.send(display, submit);
      });
      const expected = waitingId;
      assert(expected && controller.state.pendingSubmissionId === expected, method);

      // This idle snapshot starts after submission but before its void receipt;
      // release it before judging the completed stop request.
      tabOverride = { running: false, turnId: undefined, cancellable: false };
      blockNextRead = true;
      capturedTabs.length = 0;
      const staleIdle = app.ListTabs();
      assert.equal(capturedTabs.length, 1);
      await act(async () => { completeVoid(); await sent; await tick(); });
      assert.equal(controller.state.pendingSubmissionId, undefined, "the void receipt has cleared the admission promise");
      assert.equal(controller.state.activeTurnId, undefined, "the receipt did not provide a frontend turn ID");
      const target = `${method}-${same ? "still-owner" : "replaced"}`;
      tabOverride = { running: true, turnId: target, cancellable: true,
        turnSubmissionId: same ? expected : "someone-else" };
      let staleWithdrawal!: ReturnType<typeof controller.cancel>;
      await act(async () => { staleWithdrawal = controller.cancel(); });
      await act(async () => {
        releaseRead();
        await staleIdle;
        const receipt = await staleWithdrawal;
        assert.deepEqual(receipt.discardedItemIds, []);
        afterAck.push({ method, same, calls: requests.splice(0) });
      });
      tabOverride = undefined;
      await emit({ kind: "turn_done", turnId: target, submissionId: expected, status: "interrupted" });
      await act(async () => project(false, false));
    }
  }

  assert.deepEqual(afterAck, ["display", "recovery"].flatMap(method => [
    { method, same: true, calls: [[tabId, `${method}-still-owner`, []]] },
    { method, same: false, calls: [] },
  ]), "the old read has settled; stop only the exact submitted turn, never another or an unbound turn");

  const admissionStart = Date.now();
  const admissionOrigin = performance.now();
  const admissionClock = installTranscriptRaceClock(window);
  let admissionResult!: { sampled: string[]; turn?: string; running: boolean; cancelled: boolean };
  let releaseOldStop!: () => void;
  stopReceipt = new Promise<void>(resolve => { releaseOldStop = resolve; });
  try {
    await admissionClock.advanceClock(admissionStart - Date.now());
    Object.defineProperty(performance, "now", { configurable: true,
      value: () => admissionOrigin + (Date.now() - admissionStart) });
    await emit({ kind: "turn_started", turnId: "stopping-A" });
    await act(async () => project(true, false, "stopping-A"));
    let stopping!: ReturnType<typeof controller.cancel>;
    await act(async () => { stopping = controller.cancel(); });
    assert.deepEqual(requests, [[tabId, "stopping-A", []]]);
    await emit({ kind: "turn_done", turnId: "stopping-A", status: "interrupted" });
    await act(async () => project(false, false));
    await act(async () => { await controller.send("waiting for B start"); });
    const pending: (typeof admissions)[number] = admissions[admissions.length - 1];
    assert.equal(controller.state.pendingSubmissionId, pending.submissionId);
    assert.equal(controller.state.activeTurnId, undefined);
    capturedTabs.length = 0;
    tabOverride = { running: false, cancellable: false, turnId: undefined };
    blockNextRead = true;
    const readAt = performance.now();
    const idle = app.ListTabs();
    const sameIdle = app.ListTabs();
    assert.equal(capturedTabs.length, 1);
    await admissionClock.advanceClock(10);
    tabOverride = { running: true, cancellable: true, turnId: "admitted-B" };
    await act(async () => { pending.admit("admitted-B"); await tick(); });
    assert.equal(controller.state.activeTurnId, "admitted-B");
    assert.equal(controller.state.pendingSubmissionId, undefined);
    assert.equal(capturedTabs.length, 1, "no new read before A's receipt");
    await admissionClock.advanceClock(10);
    await act(async () => { releaseOldStop(); assert(!(await stopping).failed); });
    await admissionClock.advanceClock(0);
    assert.equal(Math.round(performance.now() - readAt), 20);
    const sampled = capturedTabs.map(tab => tab.turnId ?? "idle");
    await act(async () => {
      releaseRead();
      const old = await Promise.all([idle, sameIdle]);
      assert.deepEqual(old.map(tabs => tabs[0]?.running), [false, false]);
      await tick();
    });
    admissionResult = { sampled, turn: controller.state.activeTurnId,
      running: controller.state.running, cancelled: Boolean(controller.state.cancelRequested) };
  } finally {
    releaseOldStop();
    releaseRead();
    stopReceipt = undefined;
    tabOverride = undefined;
    admissionClock.restore();
    if (originalNow) Object.defineProperty(performance, "now", originalNow);
    else Reflect.deleteProperty(performance, "now");
  }
  await emit({ kind: "turn_done", turnId: "admitted-B", status: "completed" });
  await act(async () => project(false, false));
  await view.rerender(props());
  requests.length = 0;

  // B's real button still has an outstanding lookup. C must not inherit
  // that in-flight press, even though B never had a turn ID on screen.
  await act(async () => { await controller.send("button-B"); });
  const buttonPending: (typeof admissions)[number] = admissions[admissions.length - 1];
  assert.equal(controller.state.pendingSubmissionId, buttonPending.submissionId);
  assert.equal(controller.state.activeTurnId, undefined);
  const withdrawButton = controller.cancel;
  let buttonLookup!: ReturnType<typeof controller.cancel>;
  await view.rerender({ ...props(), onCancel: (items, target) => {
    buttonLookup = withdrawButton(items, target);
    return buttonLookup;
  } });
  const pendingButton = button();
  assert(pendingButton && !pendingButton.disabled);
  capturedTabs.length = 0;
  tabOverride = { running: true, cancellable: true, turnId: "button-C" };
  blockNextRead = true;
  try {
    await act(async () => { pendingButton.click(); await tick(); });
    assert.deepEqual(capturedTabs.map(tab => tab.turnId), ["button-C"]);
    assert(controller.state.discardTurn && button()?.disabled);
    await emit({ kind: "turn_done", turnId: "button-B", submissionId: buttonPending.submissionId, status: "interrupted" });
    await emit({ kind: "turn_started", turnId: "button-C" });
    await act(async () => project(true, false, "button-C"));
    await view.rerender(props());
    assert.equal(controller.state.activeTurnId, "button-C");
    assert.deepEqual(requests, []);
    const nextButton = button();
    assert(nextButton);
    const enabled = !nextButton.disabled && !text().includes(en["status.jobStopping"]);
    tabOverride = { ...tabOverride, cancelRequested: true, stopLevel: 1 };
    await act(async () => { nextButton.click(); await tick(); });
    const beforeRelease = [...requests];
    await act(async () => {
      releaseRead();
      await buttonLookup;
      buttonPending.admit("button-B");
      await tick();
    });
    assert.deepEqual({ beforeEvents, admissionResult, enabled, beforeRelease, requests }, {
      beforeEvents: [[], ["queued-for-B"]].map(items => ({ items, requests: [], discarded: [] })),
      admissionResult: { sampled: ["idle", "admitted-B"], turn: "admitted-B", running: true, cancelled: false },
      enabled: true, beforeRelease: [[tabId, "button-C", []]], requests: [[tabId, "button-C", []]],
    }, "only C's own button may stop C, and a stale idle read must not settle an admitted B");
  } finally {
    releaseRead();
    tabOverride = undefined;
  }
} finally {
  await act(async () => { view?.root.unmount(); root.unmount(); });
  dom.window.close();
}
