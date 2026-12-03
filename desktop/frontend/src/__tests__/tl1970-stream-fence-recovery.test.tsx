// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1970-stream-fence-recovery.test.tsx
//
// tl1970 第一步实证 + 验收钉（真实 useController 驱动，tl1739r2 同族 harness）：
//
// 派单书第一步：构造「steer 注入 + 中断恢复 + 后台子代理跨轮运行」同一条链路，
// 在 fence 判定处（stream-fence 日志 ring 即 spy）与 live 状态处读数，回答：
//   1970「running 期不流式」是否全部由 fence 丢弃造成；1928 是否同断点。
//
// 实证结论（修前读数，见交付报告 §1）：
//   - Variant A（前台恢复：快照 running=true turnId=t-1）：backend_status 每 1s
//     以后端权威恢复 activeTurnId → fence 以「activeTurnId 相等」放行 → 恢复增量
//     正常渲染，修前即绿。fence 在这条路上无恙。
//   - Variant B（后台/空闲恢复：快照 cancellable=false running=false，前台雷达
//     看不到恢复轮）：activeTurnId 被 turn_done(interrupted) 清空后无人重设，
//     observeRuntime 翻代重播种（replayAfter=turnStartSeq-1）整轮重灌——重放通道
//     上 fence 把 seq 大于水位线（= 恢复轮真实新增）的 text/turn_status 一并当
//     双写丢弃 = 「工作中不流式」。修前红，修后绿。
//   - 1928 与 1970 非同一断点：1928 = 消费侧只读活跃 tab 的 subagentLiveProgress
//     （App.tsx visibleRuntimeState），事件生产侧完整——见
//     tl1928-subagent-live-store.test.tsx。分修。
//
// tl1739r2 要堵的东西同步钉死：真正的重放（已上屏内容随重启/重灌重投递）仍
// 去重——Variant B 中旧增量（seq ≤ 水位线）恰渲染一次、行 id 不重复。

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act } from "react";
import { useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { useController } from "../lib/useController";
import { drainFrontendLogRing } from "../lib/frontendLog";
import type { AppBindings } from "../lib/bridge";
import type { ContextInfo, EffortInfo, HistoryEntry, HistorySlice, HistorySliceRequest, Meta, TabMeta, TurnEventEnvelope, TurnEventReplayView, WireEvent, WireTool } from "../lib/types";

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div><div id=\"probe\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.localStorage = dom.window.localStorage;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

function flushPromises(): Promise<void> {
  return new Promise((resolvePromise) => setTimeout(resolvePromise, 0));
}

async function waitFor(label: string, predicate: () => boolean) {
  for (let attempt = 0; attempt < 80; attempt += 1) {
    await act(async () => {
      await flushPromises();
    });
    if (predicate()) return;
  }
  throw new Error(`timed out waiting for ${label}`);
}

// ---- 可变舞台 ----
let currentEpoch = "epoch-1";
let snapshotEpoch = "epoch-1";
let snapshotSeq = 0;
let snapshotRunning = false;
let snapshotCancellable: boolean | undefined = undefined;
let snapshotTurnId: string | undefined = undefined;
let snapshotReplayAfter: number | undefined = undefined;
// 账本读取相位：pre=挂载窗口（空页）；recovery=恢复后的连续账本（seq 1..7）。
let ledgerPhase: "pre" | "recovery" = "pre";
let recoveryPourSeen = 0;
// 事件处理器按挂载换代：旧控制器卸载后其 handler 一并退场（EventsOn 的
// unsubscribe 是空实现，靠换代数组隔离块与块之间的事件串扰）。
let eventHandlers: Array<(e: WireEvent) => void> = [];
let rebuiltHandlers: Array<(tabId?: unknown, runtimeEpoch?: unknown) => void> = [];

const QUESTION = "中断恢复链路问题：恢复后的增量还能流式吗？";
const ANSWER_PREFIX = "已上屏前半。";
const ANSWER_SUFFIX = "已上屏后半。";
const ANSWER = `${ANSWER_PREFIX}${ANSWER_SUFFIX}`;
const RECOVERY_DELTA_1 = "恢复增量一。";
const RECOVERY_DELTA_2 = "恢复增量二。";
const STEER_TEXT = "转向指令：补充数据来源说明。";
const SESSION_REVISION = 11;
const SESSION_DIGEST = "digest-1970";

function metaForTab(): Meta {
  return {
    label: "model",
    ready: true,
    runtime: { phase: "ready", epoch: currentEpoch },
    eventChannel: "agent:event",
    cwd: "/repo",
    workspaceRoot: "/repo",
    workspaceName: "repo",
    workspacePath: "/repo",
    autoApproveTools: false,
    bypass: false,
    collaborationMode: "normal",
    toolApprovalMode: "ask",
    tokenMode: "full",
    goal: "",
    goalStatus: "stopped",
    sessionPath: "/repo/sessions/tab-a.jsonl",
    sessionRevision: SESSION_REVISION,
    sessionDigest: SESSION_DIGEST,
  } as Meta;
}

function tabMeta(): TabMeta {
  return {
    id: "tab-a",
    scope: "project",
    workspaceRoot: "/repo",
    workspaceName: "repo",
    workspacePath: "/repo",
    topicId: "topic-a",
    topicTitle: "General",
    sessionPath: "/repo/sessions/tab-a.jsonl",
    sessionRevision: SESSION_REVISION,
    sessionDigest: SESSION_DIGEST,
    label: "model",
    ready: true,
    runtime: { phase: "ready", epoch: snapshotEpoch },
    running: snapshotRunning,
    cancellable: snapshotCancellable,
    turnId: snapshotTurnId,
    turnEventSeq: snapshotSeq,
    turnReplayAfterSeq: snapshotReplayAfter,
    mode: "normal",
    toolApprovalMode: "ask",
    tokenMode: "full",
    active: true,
    cwd: "/repo",
  } as TabMeta;
}

const context: ContextInfo = { used: 0, window: 100, sessionTokens: 0 };
const effortInfo: EffortInfo = { supported: true, current: "auto", default: "auto", levels: ["auto"] };

function persistedUserEntry(): HistoryEntry {
  return {
    entryId: `s/tab-a:r${SESSION_REVISION}:m0:o0`,
    turn: 1,
    order: 0,
    message: { role: "user", content: QUESTION },
    refs: [],
  };
}

window.runtime = {
  EventsOn: (name: string, cb: (payload: unknown) => void) => {
    if (name === "agent:event") eventHandlers.push(cb as (e: WireEvent) => void);
    if (name === "runtime:rebuilt") rebuiltHandlers.push(cb as (tabId?: unknown, runtimeEpoch?: unknown) => void);
    return () => {};
  },
  BrowserOpenURL: () => {},
};

// 恢复后的连续账本：seq1-4 = 被中断那一轮的原有事件（已上屏），seq5-7 = 恢复轮
// 真实新增（重放通道送达）。编号连续（同账本 rebind，tl1739 判定不重启 →
// 水位线不被归零）。
function recoveryLedgerPage(afterSeq: number): { events: TurnEventEnvelope[]; latestSeq: number } {
  const defs: Array<{ seq: number; envelope: TurnEventEnvelope }> = [
    {
      seq: 1,
      envelope: {
        turnId: "t-1", seq: 1, status: "in_progress", runtimeEpoch: currentEpoch,
        event: { kind: "turn_started", turnId: "t-1", seq: 1, status: "in_progress", runtimeEpoch: currentEpoch } as WireEvent,
      },
    },
    {
      seq: 2,
      envelope: {
        turnId: "t-1", seq: 2, status: "in_progress", runtimeEpoch: currentEpoch,
        event: { kind: "text", turnId: "t-1", seq: 2, text: ANSWER_PREFIX, runtimeEpoch: currentEpoch } as WireEvent,
      },
    },
    {
      seq: 3,
      envelope: {
        turnId: "t-1", seq: 3, status: "in_progress", runtimeEpoch: currentEpoch,
        event: { kind: "text", turnId: "t-1", seq: 3, text: ANSWER_SUFFIX, runtimeEpoch: currentEpoch } as WireEvent,
      },
    },
    {
      seq: 4,
      envelope: {
        turnId: "t-1", seq: 4, status: "interrupted", runtimeEpoch: currentEpoch,
        event: { kind: "turn_done", turnId: "t-1", seq: 4, status: "interrupted", runtimeEpoch: currentEpoch } as WireEvent,
      },
    },
    {
      seq: 5,
      envelope: {
        turnId: "t-1", seq: 5, status: "in_progress", runtimeEpoch: currentEpoch,
        event: { kind: "turn_status", turnId: "t-1", seq: 5, status: "in_progress", runtimeEpoch: currentEpoch } as WireEvent,
      },
    },
    {
      seq: 6,
      envelope: {
        turnId: "t-1", seq: 6, status: "in_progress", runtimeEpoch: currentEpoch,
        event: { kind: "text", turnId: "t-1", seq: 6, text: RECOVERY_DELTA_1, runtimeEpoch: currentEpoch } as WireEvent,
      },
    },
    {
      seq: 7,
      envelope: {
        turnId: "t-1", seq: 7, status: "in_progress", runtimeEpoch: currentEpoch,
        event: { kind: "text", turnId: "t-1", seq: 7, text: RECOVERY_DELTA_2, runtimeEpoch: currentEpoch } as WireEvent,
      },
    },
  ];
  const events = defs.filter((def) => def.seq > afterSeq).map((def) => def.envelope);
  return { events, latestSeq: 7 };
}

window.go = {
  main: {
    App: {
      ListTabs: async () => [tabMeta()],
      MetaForTab: async () => metaForTab(),
      ContextUsageForTab: async () => context,
      EffortForTab: async () => effortInfo,
      BalanceForTab: async () => ({ available: false, display: "" }),
      JobsForTab: async () => [],
      CheckpointsForTab: async () => [],
      HistoryForTab: async () => [persistedUserEntry().message],
      HistoryPageForTab: async () => ({
        messages: [persistedUserEntry().message],
        startTurn: 1,
        endTurn: 1,
        totalTurns: 1,
        hasOlder: false,
      }),
      HistorySliceForTab: async (_tabId: string, _req: HistorySliceRequest): Promise<HistorySlice> => ({
        entries: [persistedUserEntry()],
        nextCursor: "",
        hasOlder: false,
        totalTurns: 1,
        startTurn: 1,
        endTurn: 1,
        stale: false,
        revision: SESSION_REVISION,
        revisionKnown: true,
        digest: SESSION_DIGEST,
      }),
      HistoryCheckpointTurnsForTab: async () => [],
      TurnEventsForTab: async (_tabId: string, afterSeq: number): Promise<TurnEventReplayView> => {
        if (ledgerPhase === "pre") {
          return { events: [], floorSeq: 0, latestSeq: 0, nextAfterSeq: 0, hasMore: false, resetRequired: false, runtimeEpoch: currentEpoch };
        }
        recoveryPourSeen += 1;
        const { events, latestSeq } = recoveryLedgerPage(afterSeq);
        return { events, floorSeq: 1, latestSeq, nextAfterSeq: latestSeq, hasMore: false, resetRequired: false, runtimeEpoch: currentEpoch };
      },
      ReplayPendingPrompts: async () => {},
      ReplayPendingPromptsForTab: async () => {},
      SetActiveTab: async () => {},
    } as Partial<AppBindings> as AppBindings,
  },
};

type Controller = ReturnType<typeof useController>;
let controller: Controller | undefined;

function Probe() {
  controller = useController();
  // 渲染面探针：与 Transcript 同路——live 流经 liveStore 订阅上 DOM（stream_delta
  // 不 bump 主树，订阅是渲染刺激源，与真实转录面一致）。
  const live = useSyncExternalStore(
    (cb) => controller?.liveStore.subscribe(controller.activeTabId, cb) ?? (() => {}),
    () => controller?.liveStore.getSnapshot(controller.activeTabId) ?? undefined,
    () => undefined,
  );
  const liveText = live?.text ?? controller.state?.live?.text ?? "";
  const assistantTexts = (controller.state?.items ?? [])
    .filter((it) => it.kind === "assistant")
    .map((it) => (it as { text?: string }).text ?? "")
    .join("|");
  return (
    <div id="probe-root" data-live={liveText} data-assistants={assistantTexts}>
      <span data-probe-live>{liveText}</span>
      <span data-probe-assistants>{assistantTexts}</span>
    </div>
  );
}

let rootEl: HTMLElement | undefined;
let root: ReturnType<typeof createRoot> | undefined;

function freshRoot(): void {
  rootEl = document.createElement("div");
  document.body.appendChild(rootEl);
  root = createRoot(rootEl);
}

// fence 判定处的 spy：stream-fence「replay skipped」日志 ring（reportFrontendLog
// 的内存环形缓冲，gateway 无关）。
function fenceSkipKinds(): string[] {
  return drainFrontendLogRing()
    .filter((line) => line.includes("[frontend:stream-fence]") && line.includes("replay skipped"))
    .map((line) => /kind=([a-z_]+)/.exec(line)?.[1] ?? "?");
}

function textOccurrences(needle: string): number {
  const state = controller?.state;
  if (!state) return 0;
  let count = 0;
  for (const item of state.items) {
    if (item.kind !== "assistant") continue;
    count += ((item as { text?: string }).text ?? "").split(needle).length - 1;
  }
  count += (state.live?.text ?? "").split(needle).length - 1;
  return count;
}

// 渲染面探针读数：live 文本在 DOM 上的字符数（「delta → 渲染表面」通道的
// 直接增长断言，验收①「逐字流式可见」的组件级等价物）。
function probeLiveChars(): number {
  return (document.querySelector("[data-probe-live]")?.textContent ?? "").length;
}

function userRowCount(text: string): number {
  return controller?.state.items.filter((item) => item.kind === "user" && (item as { text?: string }).text === text).length ?? 0;
}

async function mount(): Promise<Controller> {
  freshRoot();
  eventHandlers = [];
  rebuiltHandlers = [];
  await act(async () => {
    root!.render(<Probe />);
    await flushPromises();
  });
  await waitFor("active tab", () => controller?.activeTabId === "tab-a");
  await act(async () => {
    for (let attempt = 0; attempt < 10; attempt += 1) {
      await new Promise((resolvePromise) => setTimeout(resolvePromise, 20));
    }
  });
  assert.ok(controller, "controller mounted");
  return controller;
}

function feed(e: WireEvent) {
  for (const handler of eventHandlers) handler(e);
}

async function settleFrames(frames = 5): Promise<void> {
  await act(async () => {
    for (let attempt = 0; attempt < frames; attempt += 1) {
      await new Promise((resolvePromise) => setTimeout(resolvePromise, 20));
    }
  });
}

// ══════════════════════ Variant A：前台恢复（快照看得见恢复轮）══════════════════════
{
  await mount();
  drainFrontendLogRing();

  // 1) 直播 paint 被中断的一轮：上屏、结算（interrupted）→ activeTurnId 清空。
  await act(async () => {
    feed({ kind: "turn_started", tabId: "tab-a", seq: 1, turnId: "t-1", status: "in_progress", runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "text", tabId: "tab-a", seq: 2, turnId: "t-1", text: ANSWER_PREFIX, runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "text", tabId: "tab-a", seq: 3, turnId: "t-1", text: ANSWER_SUFFIX, runtimeEpoch: "epoch-1" } as WireEvent);
  });
  await settleFrames();
  await act(async () => {
    feed({ kind: "turn_done", tabId: "tab-a", seq: 4, turnId: "t-1", status: "interrupted", runtimeEpoch: "epoch-1" } as WireEvent);
    await flushPromises();
    await flushPromises();
  });
  await settleFrames();
  assert.equal(textOccurrences(ANSWER), 1, "A·baseline：被中断轮的答案恰渲染一次");
  assert.equal(controller?.state.activeTurnId, undefined, "A·baseline：interrupted turn_done 清空 activeTurnId");

  // 2) 前台恢复：runtime 重建翻代 + 快照 running=true turnId=t-1（后端权威），
  //    连续账本 seq 1..7（seq5-7 为恢复新增）。
  currentEpoch = "epoch-2";
  snapshotEpoch = "epoch-2";
  snapshotSeq = 7;
  snapshotRunning = true;
  snapshotCancellable = true;
  snapshotTurnId = "t-1";
  snapshotReplayAfter = 0;
  ledgerPhase = "recovery";
  await act(async () => {
    for (const handler of rebuiltHandlers) handler("tab-a", undefined);
    feed({ kind: "session_changed", tabId: "tab-a", sessionReset: true, sessionPath: "/repo/sessions/tab-a.jsonl", runtimeEpoch: "epoch-2" } as WireEvent);
    await flushPromises();
  });
  await waitFor("A·recovery pour", () => recoveryPourSeen > 0);
  await act(async () => {
    for (let attempt = 0; attempt < 10; attempt += 1) {
      await new Promise((resolvePromise) => setTimeout(resolvePromise, 30));
    }
    await flushPromises();
    await flushPromises();
  });

  // 3) 判定（修前即绿）：快照的后端权威恢复了 activeTurnId → fence 放行，
  //    恢复增量正常渲染；旧内容不重灌。
  assert.ok(recoveryPourSeen >= 1, "A：恢复账本重放已触达（排除未触发假绿）");
  assert.equal(textOccurrences(ANSWER), 1, "A：旧答案恰渲染一次（重放不重复 append，tl1739r2 保持）");
  assert.ok(textOccurrences(RECOVERY_DELTA_2) >= 1, "A：恢复增量经重放通道渲染（快照权威恢复 activeTurnId 的放行路径）");
  drainFrontendLogRing();
  await act(async () => {
    root!.unmount();
    await flushPromises();
  });
}

// ══════════════════════ Variant B：后台/空闲恢复（前台雷达看不见）══════════════════════
// 独立 controller 实例（重置舞台 + 重挂载），投影器/状态全 fresh。
{
  currentEpoch = "epoch-1";
  snapshotEpoch = "epoch-1";
  snapshotSeq = 0;
  snapshotRunning = false;
  snapshotCancellable = undefined;
  snapshotTurnId = undefined;
  snapshotReplayAfter = undefined;
  ledgerPhase = "pre";
  recoveryPourSeen = 0;
  await mount();
  drainFrontendLogRing();

  await act(async () => {
    feed({ kind: "turn_started", tabId: "tab-a", seq: 1, turnId: "t-1", status: "in_progress", runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "text", tabId: "tab-a", seq: 2, turnId: "t-1", text: ANSWER_PREFIX, runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "text", tabId: "tab-a", seq: 3, turnId: "t-1", text: ANSWER_SUFFIX, runtimeEpoch: "epoch-1" } as WireEvent);
  });
  await settleFrames();
  await act(async () => {
    feed({ kind: "turn_done", tabId: "tab-a", seq: 4, turnId: "t-1", status: "interrupted", runtimeEpoch: "epoch-1" } as WireEvent);
    await flushPromises();
    await flushPromises();
  });
  await settleFrames();
  assert.equal(textOccurrences(ANSWER), 1, "B·baseline：被中断轮的答案恰渲染一次");
  assert.equal(controller?.state.activeTurnId, undefined, "B·baseline：activeTurnId 已清空");

  // 后台恢复：快照 cancellable=false / running=false / turnId=undefined——前台
  // 雷达看不见恢复轮，activeTurnId 无人重设；连续账本经翻代重播种整轮重灌。
  currentEpoch = "epoch-2";
  snapshotEpoch = "epoch-2";
  snapshotSeq = 7;
  snapshotRunning = false;
  snapshotCancellable = false;
  snapshotTurnId = undefined;
  snapshotReplayAfter = 0;
  ledgerPhase = "recovery";
  await act(async () => {
    for (const handler of rebuiltHandlers) handler("tab-a", undefined);
    feed({ kind: "session_changed", tabId: "tab-a", sessionReset: true, sessionPath: "/repo/sessions/tab-a.jsonl", runtimeEpoch: "epoch-2" } as WireEvent);
    await flushPromises();
  });
  await waitFor("B·recovery pour", () => recoveryPourSeen > 0);
  await act(async () => {
    for (let attempt = 0; attempt < 10; attempt += 1) {
      await new Promise((resolvePromise) => setTimeout(resolvePromise, 30));
    }
    await flushPromises();
    await flushPromises();
  });
  assert.ok(recoveryPourSeen >= 1, "B：恢复账本重放已触达（排除未触发假绿）");

  // 修前（红）：恢复增量被 fence 当双写丢弃——不流式；turn_status 也被丢，
  // turnActive 无法恢复。修后（绿）：连续账本窗口内 seq > 水位线的恢复增量放行，
  // spy（stream-fence ring）里不再出现 seq>水位线的 text skip。
  assert.equal(textOccurrences(ANSWER), 1, "B：旧答案恰渲染一次（tl1739r2 保持——重灌不重复 append）");
  assert.ok(textOccurrences(RECOVERY_DELTA_2) >= 1, "B：恢复增量不因 fence 误伤而丢流（tl1970 验收①）");
  assert.equal(controller?.state.turnActive, true, "B：replayed turn_status 放行后轮活跃态恢复（验收①的运行态面）");
  const skipTextCount = fenceSkipKinds().filter((kind) => kind === "text").length;
  assert.ok(skipTextCount <= 2, `B·spy：fence 对 text 的丢弃只剩水位线以下的旧增量（实测 ${skipTextCount}，≤2；恢复增量不得入列）`);
  // 渲染面 DOM 增长：恢复增量的字符出现在探针 DOM 上（delta → 表面通道）。
  assert.ok(probeLiveChars() >= RECOVERY_DELTA_1.length + RECOVERY_DELTA_2.length, "B·DOM：恢复增量已上渲染面（DOM 随 delta 增长）");

  // 破坏即红对偶：真正的重放（已上屏内容重投递）在连续窗口内由水位线去重——
  // 手工重灌同一页，旧增量不得再渲染一遍。
  const before = textOccurrences(ANSWER);
  await act(async () => {
    feed({ kind: "text", tabId: "tab-a", seq: 2, turnId: "t-1", text: ANSWER, runtimeEpoch: "epoch-2" } as WireEvent);
  });
  await settleFrames();
  assert.equal(textOccurrences(ANSWER), before, "B·对偶：同 seq 重复投递不重复渲染（水位线裁决）");

  await act(async () => {
    root!.unmount();
    await flushPromises();
  });
}

// ══════════════════════ 超长会话（≥70 工具卡）running 中 delta 上渲染面 ══════════════════════
// 任务书点名的破坏即红用例：超长会话 running 中 live delta 断言渲染面增长。
// （steer 注入 turn 边界不重复气泡在上面 steer 块覆盖。）
{
  currentEpoch = "epoch-1";
  snapshotEpoch = "epoch-1";
  snapshotSeq = 0;
  snapshotRunning = false;
  snapshotCancellable = undefined;
  snapshotTurnId = undefined;
  snapshotReplayAfter = undefined;
  ledgerPhase = "pre";
  recoveryPourSeen = 0;
  await mount();
  drainFrontendLogRing();

  await act(async () => {
    feed({ kind: "turn_started", tabId: "tab-a", seq: 1, turnId: "t-1", status: "in_progress", runtimeEpoch: "epoch-1" } as WireEvent);
    for (let i = 0; i < 70; i += 1) {
      feed({ kind: "tool_dispatch", tabId: "tab-a", seq: 2 + i, tool: { id: `call-${i}`, name: "bash", args: JSON.stringify({ command: `echo ${i}` }), readOnly: false } as WireTool } as WireEvent);
    }
  });
  await settleFrames();
  const toolCards = controller?.state.items.filter((item) => item.kind === "tool").length ?? 0;
  assert.ok(toolCards >= 70, `超长·前置：70 张工具卡在屏（实测 ${toolCards}）`);

  drainFrontendLogRing().forEach((l) => process.stdout.write("PRE70 " + l + "\n"));
  const lengths: number[] = [];
  for (let chunkIndex = 0; chunkIndex < 4; chunkIndex += 1) {
    await act(async () => {
      feed({ kind: "text", tabId: "tab-a", seq: 72 + chunkIndex, turnId: "t-1", text: `超长会话增量${chunkIndex}。`, runtimeEpoch: "epoch-1" } as WireEvent);
    });
    await settleFrames(3);
    lengths.push(probeLiveChars());
  }
  let growthSteps = 0;
  let prev = 0;
  for (const len of lengths) {
    if (len > prev) growthSteps += 1;
    prev = Math.max(prev, len);
  }
  assert.ok(growthSteps >= 3, `超长·验收①：running 中 live delta 逐拍上渲染面（增长拍数 ${growthSteps}， lengths=${lengths.join(",")}）`);

  drainFrontendLogRing();
  await act(async () => {
    root!.unmount();
    await flushPromises();
  });
}


// ══════════════════════ steer 注入 + turn 边界：用户消息只渲染一次 ══════════════════════
{
  currentEpoch = "epoch-1";
  snapshotEpoch = "epoch-1";
  snapshotSeq = 0;
  snapshotRunning = false;
  snapshotCancellable = undefined;
  snapshotTurnId = undefined;
  snapshotReplayAfter = undefined;
  ledgerPhase = "pre";
  recoveryPourSeen = 0;
  await mount();
  drainFrontendLogRing();

  await act(async () => {
    feed({ kind: "turn_started", tabId: "tab-a", seq: 1, turnId: "t-1", status: "in_progress", runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "text", tabId: "tab-a", seq: 2, turnId: "t-1", text: ANSWER_PREFIX, runtimeEpoch: "epoch-1" } as WireEvent);
  });
  await settleFrames();
  // steer：回执先行（wire steer notice，itemId1）→ 中断 → 新轮 t-2 消费该
  // steer（user_input 携同一 itemId）→ 通知降级 + 用户气泡恰一条（验收②）。
  await act(async () => {
    feed({ kind: "steer", tabId: "tab-a", seq: 3, turnId: "t-1", itemId: "inbox-1", text: STEER_TEXT, runtimeEpoch: "epoch-1" } as WireEvent);
    await flushPromises();
  });
  await settleFrames(2);
  await act(async () => {
    feed({ kind: "turn_done", tabId: "tab-a", seq: 4, turnId: "t-1", status: "interrupted", runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "turn_started", tabId: "tab-a", seq: 5, turnId: "t-2", status: "in_progress", runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "user_input", tabId: "tab-a", seq: 6, turnId: "t-2", itemId: "inbox-1", text: STEER_TEXT, runtimeEpoch: "epoch-1" } as WireEvent);
    feed({ kind: "text", tabId: "tab-a", seq: 7, turnId: "t-2", text: "转向后的回答。", runtimeEpoch: "epoch-1" } as WireEvent);
  });
  await settleFrames();
  assert.equal(userRowCount(STEER_TEXT), 1, "steer·验收②：同一条 steer 消息只渲染一条用户气泡");
  const downgraded = controller?.state.items.some((item) => item.kind === "notice" && item.inboxItemId === "inbox-1" && (item as { steerDeferred?: boolean }).steerDeferred);
  assert.ok(downgraded, "steer：guidance 通知已降级为已处理占位（不与用户气泡同文并立）");
  assert.equal(userRowCount(QUESTION), 1, "steer：hydrate 的用户行恰一条（不因 turn 边界切换重复）");
  drainFrontendLogRing();
  await act(async () => {
    root!.unmount();
    await flushPromises();
  });
}

process.stdout.write("tl1970 stream-fence recovery repro passed\n");
process.exit(0);
