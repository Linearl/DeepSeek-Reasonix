// tl2566: a ticketed return to a running tab has already consumed the dispatch.
// The persisted assistant call alone does not say whether its tool is still live.
import assert from "node:assert/strict";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { useController } from "../lib/useController";
import type { HistoryMessage, HistorySliceRequest, TabMeta, TopicActivationRequest, WireEvent } from "../lib/types";
import { installBridgeApp, installDom } from "./composerInboxHarness";
import { historySliceFromMessages } from "./mockHistorySlice";

const dom = installDom();
const cases = ["same", "legacy", "other-path", "other-turn", "other-epoch", "new-generation", "different-history", "settled",
  "late-page-done", "late-page-error"] as const;

async function checkReturn(shape: typeof cases[number]) {
  const tabId = `A-${shape}`;
  const epoch = "control-tl2566";
  const turnId = "turn-tl2566-A";
  const started = Date.now() - 218_000;
  const tool = { id: "tl2566-open-tool", name: "read_file", args: '{"path":"/synthetic/tl2566.txt"}', readOnly: true };
  const call = { id: tool.id, name: tool.name, arguments: tool.args, resolvedReadOnly: true };
  const a: TabMeta = {
    id: tabId, scope: "project", workspaceRoot: "/synthetic", workspaceName: "synthetic",
    sessionGeneration: 7, cwd: "/synthetic", topicId: tabId, topicTitle: tabId, sessionPath: `/synthetic/${tabId}.jsonl`,
    label: "test", mode: "normal", ready: true, active: true, running: false,
    runtime: { phase: "ready", epoch }, turnEventSeq: 0, turnReplayAfterSeq: 0,
  };
  const b: TabMeta = { ...a, id: "blank-" + shape, topicId: "blank", sessionPath: `/synthetic/B-${shape}.jsonl` };
  let active = a;
  const history: HistoryMessage[] = [
    { role: "user", content: "older turn" },
    { role: "assistant", content: "", toolCalls: [{ ...call, id: "older-unfinished" }] },
  ];
  const events = new Map<string, (...data: unknown[]) => void>();
  window.runtime = {
    EventsOn: (name, cb) => {
      events.set(name, cb);
      return () => { events.delete(name); };
    },
    BrowserOpenURL: () => {},
  };
  const replays: string[] = [];
  let requestId: string | undefined;
  let returnReads = 0;
  const lateResult = shape === "late-page-done" ? "done" : shape === "late-page-error" ? "error" : undefined;
  let releasePage!: () => void;
  installBridgeApp({
    RegisterNavigationIntent: async () => {},
    ListTabs: async () => [{ ...active }],
    MetaForTab: async (id: string) => ({ ...(id === tabId ? a : b), eventChannel: "agent:event", autoApproveTools: false,
      bypass: false, collaborationMode: "normal", goal: "", goalStatus: "stopped" }),
    ContextUsageForTab: async () => ({ used: 0, window: 1000, sessionTokens: 0 }),
    EffortForTab: async () => ({ supported: true, current: "auto", default: "auto", levels: ["auto"] }),
    BalanceForTab: async () => ({ available: false, display: "" }),
    JobsForTab: async () => [],
    CheckpointsForTab: async () => [],
    HistoryCheckpointTurnsForTab: async () => [],
    ReplayPendingPrompts: async () => {},
    HistorySliceForTab: async (id: string, req: HistorySliceRequest) => {
      const page = historySliceFromMessages(id, id === tabId ? history : [], req);
      if (id === tabId && requestId) {
        returnReads++;
        if (lateResult && returnReads === 1) await new Promise<void>(resolve => { releasePage = resolve; });
      }
      return page;
    },
    TurnEventsForTab: async (id: string) => {
      replays.push(id);
      return { events: [], latestSeq: 0, nextAfterSeq: 0, hasMore: false, resetRequired: false };
    },
    EnsureBlankSurface: async () => {
      active = b;
      return { ...b };
    },
    StartTopicActivation: async (req: TopicActivationRequest) => {
      requestId = req.requestId;
      active = a;
      return { requestId, tabId, meta: { ...a } };
    },
  });

  let controller!: ReturnType<typeof useController>;
  function Probe() {
    controller = useController();
    return null;
  }
  const root = createRoot(document.createElement("div"));
  const tools = () => controller.state.items.flatMap(item => item.kind === "tool" ? [[item.id, item.status]] : []);
  async function hydrated(id: string) {
    const ready = () => controller.activeTabId === id && !controller.state.hydrating &&
      controller.state.meta?.sessionPath === active.sessionPath && (id !== tabId || controller.state.historyTotalTurns > 0);
    for (let i = 0; i < 60 && !ready(); i++) {
      await act(async () => { await new Promise(resolve => window.requestAnimationFrame(resolve)); });
    }
    assert(ready(), `${shape}: hydration failed for ${id}: ${controller.state.hydrateError}`);
  }
  async function emit(event: WireEvent) {
    const dispatch = events.get("agent:event");
    assert(dispatch);
    await act(async () => { dispatch({ tabId, turnId, runtimeEpoch: epoch, status: "in_progress", ...event }); });
  }

  try {
    await act(async () => { root.render(<Probe />); });
    await hydrated(tabId);
    const older = ["older-unfinished", "stopped"];
    assert.deepEqual(tools(), [older]);
    Object.assign(a, { running: true, cancellable: true, turnId, turnStartedAt: started, turnEventSeq: 2 });
    await emit({ seq: 1, kind: "turn_started", turnStartedAt: started });
    await emit({ seq: 2, kind: "tool_dispatch", tool });
    assert.deepEqual(tools(), [older, [tool.id, "running"]]);
    const identity = shape === "legacy" ? {} : { turnId: shape === "different-history" ? "previous" : turnId };
    history.push({ role: "user", content: "read the file", ...identity },
      { role: "assistant", content: "", toolCalls: [call], ...identity });

    await act(async () => { await controller.ensureBlankSurface(a.scope, a.workspaceRoot); });
    await hydrated(b.id);
    assert.deepEqual(tools(), []);
    if (shape === "other-path") a.sessionPath = "/synthetic/rebound.jsonl";
    if (shape === "other-turn") a.turnId = "turn-next";
    if (shape === "new-generation") a.sessionGeneration = 8;
    if (shape === "other-epoch") {
      a.runtime = { phase: "ready", epoch: "rebuilt" };
      a.turnEventSeq = 0;
    }
    if (shape === "settled") history.push({ role: "tool", toolCallId: tool.id, content: "completed", turnId });
    await act(async () => { await controller.activateTopic(a.scope, a.workspaceRoot, a.topicId); });
    const activate = events.get("topic:activation");
    assert(activate && requestId);
    await act(async () => { activate({ requestId, tabId, phase: "ready" }); });
    if (lateResult) {
      // The page already contains the dispatch but no result. Settle over the
      // live event channel before allowing that old page to reach the reducer.
      assert.equal(returnReads, 1);
      assert(controller.state.hydrating);
      const current = () => tools().filter(([id]) => id === tool.id);
      try {
        assert.deepEqual(current(), [[tool.id, "running"]]);
        a.turnEventSeq = 3;
        const result = lateResult === "error" ? { err: "synthetic read error" } : { output: "read complete" };
        await emit({ seq: 3, kind: "tool_result", tool: { ...tool, ...result } });
        assert.deepEqual(current(), [[tool.id, lateResult]]);
        Object.assign(a, { running: false, cancellable: false, turnId: undefined, turnEventSeq: 4, turnReplayAfterSeq: 4 });
        await emit({ seq: 4, kind: "turn_done", status: "completed" });
        assert.equal(controller.state.running, false);
        assert.deepEqual(current(), [[tool.id, lateResult]]);
      } finally {
        await act(async () => { releasePage(); });
      }
    }
    await hydrated(tabId);
    assert(returnReads > 0, "the return must read the durable page");
    assert.equal(controller.state.historyTotalTurns, 2, "the new persisted turn must be on screen");
    if (lateResult) {
      assert.deepEqual(tools(), [older, [tool.id, lateResult]], `${shape}: stale history must not undo the result`);
      assert.equal(controller.state.running, false);
      assert.deepEqual(replays, []);
      return;
    }
    assert.equal(controller.state.activeTurnId, a.turnId);
    assert(controller.state.running);
    const live = shape === "same" || shape === "legacy";
    if (live) assert.deepEqual(replays, [], "the contiguous projector cannot supply a second dispatch");
    const expected = live ? "running" : shape === "settled" ? "done" : "stopped";
    assert.deepEqual(tools(), [older, [tool.id, expected]], `${shape}: one card, owned by its dispatch`);
    if (live) {
      Object.assign(a, { running: false, cancellable: false, turnId: undefined, turnEventSeq: 3 });
      await emit({ seq: 3, kind: "turn_done", status: "interrupted" });
      assert.deepEqual(tools(), [older, [tool.id, "stopped"]]);
      assert.equal(controller.state.running, false);
    }
  } finally {
    await act(async () => { root.unmount(); });
  }
}

try {
  for (const shape of cases) await checkReturn(shape);
} finally {
  dom.window.close();
}
