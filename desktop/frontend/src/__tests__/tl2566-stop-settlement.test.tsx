// tl2566: the last ListTabs read can precede completion by many seconds.
// Exercise the actual stop button, bridge, reducer, projection and rendered run strip.
import assert from "node:assert/strict";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { installBridgeApp, installDom, renderComposer } from "./composerInboxHarness";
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
installBridgeApp({
  ListTabs: async (): Promise<TabMeta[]> => {
    const cancelling = running && calls > 0;
    if (cancelling) reads++;
    const snapshot: TabMeta = { ...shared, id: tabId, scope: "project", topicId: "topic", topicTitle: "test",
      running, cancellable: running, active: true, mode: "normal", cancelRequested: cancelling,
      turnId: running ? turnId : undefined, turnStartedAt: running ? started : undefined,
      stopLevel: cancelling ? 1 : 0 };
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
  },
});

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
} finally {
  await act(async () => { view?.root.unmount(); root.unmount(); });
  dom.window.close();
}
