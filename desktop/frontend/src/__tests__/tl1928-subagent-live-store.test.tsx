// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1928-subagent-live-store.test.tsx
//
// tl1928 r5 验收钉（真实 useController 驱动）：跨 tab 共享的子代理 live store。
//
// 修前形态：wire delta 生产侧写父 tab 的 State.subagentLiveProgress，消费面只读
// 活跃 tab 的 State——切 tab / 父轮结束后三键落空，三面（工具卡 / 任务面板 /
// 主区 replay）一起跳出流式，只剩 2s 盘轮询（SubagentReplaySurface）。
// 修后契约：
//   ① 父 tab 不活跃，store 仍按 ref/callId 持有最新增量（lookup 解析得到）；
//   ② 父轮结束后（turn_done 已落）后台子代理继续流的增量照常进 store；
//   ③ TPS 与文本同源：tokensPerSec 就在同一 store 条目上（验收③证据）；
//   ④ 终态即删（store 只承载 live 期，终态真相在盘/转录）；
//   ⑤ 合并视图逐键按 lastActivityAt 取新（两份物化互不整体压制）。

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import {
  useController,
  observeSubagentLiveStoreFromWire,
  mergeSubagentLiveProgressMaps,
  subagentLiveStoreSnapshot,
  type Item,
} from "../lib/useController";
import { lookupSubagentLiveProgress, resolveSubagentTps } from "../lib/subagentLiveStream";
import type { AppBindings, WireTool } from "../lib/bridge";
import type { ContextInfo, EffortInfo, HistoryEntry, HistorySlice, HistorySliceRequest, Meta, TabMeta, WireEvent } from "../lib/types";

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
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

// ---- 可变舞台：双 tab，activeByStage 决定 ListTabs 的 active 位 ----
let activeTabInStage = "tab-a";
const eventHandlers: Array<(e: WireEvent) => void> = [];

const QUESTION = "父问题：子代理在后台跑什么？";
const SESSION_REVISION = 3;
const SESSION_DIGEST = "digest-1928";

function metaForTab(tabId: string): Meta {
  return {
    label: tabId,
    ready: true,
    runtime: { phase: "ready", epoch: "epoch-1" },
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
    sessionPath: `/repo/sessions/${tabId}.jsonl`,
    sessionRevision: SESSION_REVISION,
    sessionDigest: SESSION_DIGEST,
  } as Meta;
}

function tabMeta(tabId: string): TabMeta {
  return {
    id: tabId,
    scope: "project",
    workspaceRoot: "/repo",
    workspaceName: "repo",
    workspacePath: "/repo",
    topicId: `topic-${tabId}`,
    topicTitle: tabId,
    sessionPath: `/repo/sessions/${tabId}.jsonl`,
    sessionRevision: SESSION_REVISION,
    sessionDigest: SESSION_DIGEST,
    label: tabId,
    ready: true,
    runtime: { phase: "ready", epoch: "epoch-1" },
    running: false,
    cancellable: false,
    mode: "normal",
    toolApprovalMode: "ask",
    tokenMode: "full",
    active: activeTabInStage === tabId,
    cwd: "/repo",
  } as TabMeta;
}

const context: ContextInfo = { used: 0, window: 100, sessionTokens: 0 };
const effortInfo: EffortInfo = { supported: true, current: "auto", default: "auto", levels: ["auto"] };

function persistedUserEntry(tabId: string): HistoryEntry {
  return {
    entryId: `s/${tabId}:r${SESSION_REVISION}:m0:o0`,
    turn: 1,
    order: 0,
    message: { role: "user", content: QUESTION },
    refs: [],
  };
}

window.runtime = {
  EventsOn: (name: string, cb: (payload: unknown) => void) => {
    if (name === "agent:event") eventHandlers.push(cb as (e: WireEvent) => void);
    return () => {};
  },
  BrowserOpenURL: () => {},
};

window.go = {
  main: {
    App: {
      ListTabs: async () => [tabMeta("tab-a"), tabMeta("tab-b")],
      MetaForTab: async (tabId: string) => metaForTab(tabId),
      ContextUsageForTab: async () => context,
      EffortForTab: async () => effortInfo,
      BalanceForTab: async () => ({ available: false, display: "" }),
      JobsForTab: async () => [],
      CheckpointsForTab: async () => [],
      HistoryForTab: async (tabId: string) => [persistedUserEntry(tabId).message],
      HistoryPageForTab: async (tabId: string) => ({
        messages: [persistedUserEntry(tabId).message],
        startTurn: 1,
        endTurn: 1,
        totalTurns: 1,
        hasOlder: false,
      }),
      HistorySliceForTab: async (tabId: string, _req: HistorySliceRequest): Promise<HistorySlice> => ({
        entries: [persistedUserEntry(tabId)],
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
  return null;
}

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");
const root = createRoot(rootEl);

function feed(e: WireEvent) {
  for (const handler of eventHandlers) handler(e);
}

async function settleFrames(frames = 4): Promise<void> {
  await act(async () => {
    for (let attempt = 0; attempt < frames; attempt += 1) {
      await new Promise((resolvePromise) => setTimeout(resolvePromise, 20));
    }
  });
}

function subagentTextDelta(seq: number, callId: string, ref: string, chunk: string, tokensPerSec?: number): WireEvent {
  return {
    kind: "tool_progress",
    tabId: "tab-a",
    seq,
    tool: { id: callId, name: "reasonix.subagent.text", output: chunk, readOnly: false, subagentRef: ref, tokensPerSec } as WireTool,
  } as WireEvent;
}

function lookupByRef(ref: string): ReturnType<typeof lookupSubagentLiveProgress> {
  const stateMap = controller?.state.subagentLiveProgress;
  return lookupSubagentLiveProgress(
    mergeSubagentLiveProgressMaps(stateMap, subagentLiveStoreSnapshot()),
    { ref },
    undefined,
  );
}

await act(async () => {
  root.render(<Probe />);
  await flushPromises();
});
await waitFor("active tab", () => controller?.activeTabId === "tab-a");
await act(async () => {
  for (let attempt = 0; attempt < 10; attempt += 1) {
    await new Promise((resolvePromise) => setTimeout(resolvePromise, 20));
  }
});
assert.ok(controller, "controller mounted");

// ① dispatch + status 心跳 + 前两段 delta：父 tab 活跃，per-tab map 与 store 双写同值。
// （tokensPerSec 只由 status 通道心跳设置，text delta 沿袭——与 reducer 同语义。）
await act(async () => {
  feed({ kind: "tool_dispatch", tabId: "tab-a", seq: 1, tool: { id: "call-1", name: "task", args: JSON.stringify({ prompt: "调研" }), readOnly: false } as WireTool } as WireEvent);
  feed({ kind: "tool_progress", tabId: "tab-a", seq: 2, tool: { id: "call-1", name: "reasonix.subagent.status", output: "responding", readOnly: false, subagentRef: "sa-1", tokensPerSec: 52.5 } as WireTool } as WireEvent);
  feed(subagentTextDelta(3, "call-1", "sa-1", "第一段"));
  feed(subagentTextDelta(4, "call-1", "sa-1", "第二段"));
  await flushPromises();
});
await settleFrames();
const stateSideEntry = controller?.state.subagentLiveProgress?.["ref:sa-1"];
assert.ok(stateSideEntry, "①：父 tab 的 per-tab map 有 ref 条目（reducer 语义未动）");
assert.equal(stateSideEntry?.liveText, "第一段第二段", "①：per-tab map 累计文本正确（8KiB 预算语义不变）");
const storeEntry = subagentLiveStoreSnapshot()?.["ref:sa-1"];
assert.ok(storeEntry, "①：跨 tab store 有 ref 条目");
assert.equal(storeEntry?.liveText, "第一段第二段", "①：store 与 per-tab 同源同值");
assert.ok(resolveSubagentTps(storeEntry, undefined, true) === 52.5, "③：TPS 与文本同源（同一 store 条目的 tokensPerSec）");

// ② 核心：切到 tab-b（父 tab 不活跃）——active tab 的 map 没有 sa-1，合并视图
// 仍从 store 解析出最新增量（修前三键落空的形态）。
activeTabInStage = "tab-b";
await act(async () => {
  await controller?.syncActiveTab();
  await flushPromises();
});
await waitFor("switched to tab-b", () => controller?.activeTabId === "tab-b");
await act(async () => {
  feed(subagentTextDelta(5, "call-1", "sa-1", "第三段"));
  feed({ kind: "tool_progress", tabId: "tab-a", seq: 6, tool: { id: "call-1", name: "reasonix.subagent.status", output: "responding", readOnly: false, subagentRef: "sa-1", tokensPerSec: 53.5 } as WireTool } as WireEvent);
  await flushPromises();
});
await settleFrames();
assert.equal(controller?.state.subagentLiveProgress?.["ref:sa-1"], undefined, "②前置：活跃 tab（tab-b）自己的 map 无 sa-1（修前消费落空的形态复现）");
const resolved = lookupByRef("sa-1");
assert.ok(resolved, "②：合并视图解析到子代理");
assert.equal(resolved?.liveText, "第一段第二段第三段", "②：切 tab 后增量不丢（store 侧继续累计）");
assert.ok(resolveSubagentTps(resolved, undefined, true) === 53.5, "②：切 tab 后 TPS 仍新鲜（同一条目）");

// ③ 父轮结束后子代理还在跑：turn_done 落 tab-a，后续 delta 照常进 store。
await act(async () => {
  feed({ kind: "turn_started", tabId: "tab-a", seq: 5, turnId: "t-1", status: "in_progress" } as WireEvent);
  feed({ kind: "turn_done", tabId: "tab-a", seq: 6, turnId: "t-1", status: "completed" } as WireEvent);
  feed(subagentTextDelta(7, "call-1", "sa-1", "第四段"));
  await flushPromises();
});
await settleFrames();
const afterTurnDone = lookupByRef("sa-1");
assert.equal(afterTurnDone?.liveText, "第一段第二段第三段第四段", "③：父轮结束后增量照常进 store（跨轮运行）");

// ④ 终态即删：terminal status 事件后 store 不再持有（真相归盘/转录），lookup
// 回落 per-tab map / undefined，不复活 stale running。
await act(async () => {
  feed({ kind: "tool_progress", tabId: "tab-a", seq: 8, tool: { id: "call-1", name: "reasonix.subagent.status", output: "completed", readOnly: false, subagentRef: "sa-1", durationMs: 900 } as WireTool } as WireEvent);
  await flushPromises();
});
await settleFrames();
assert.equal(subagentLiveStoreSnapshot()?.["ref:sa-1"], undefined, "④：终态后 store 即删（不复活 stale running）");
assert.equal(lookupByRef("sa-1"), undefined, "④：终态后合并视图不再解析出 running 条目（回落干净，终态真相归盘/转录）");

// ⑤ 合并视图逐键取新：store 侧更新的条目胜出，旧侧不整体压制。
const older: Record<string, { phase: "running"; reasoning: string; text: string; notice: string; lastActivityAt: number; truncated: boolean; startedAt: number }> = {
  "ref:sa-1": { phase: "running", reasoning: "", text: "旧", notice: "", lastActivityAt: 1, truncated: false, startedAt: 1 },
  "ref:other": { phase: "running", reasoning: "", text: "另一条", notice: "", lastActivityAt: 2, truncated: false, startedAt: 2 },
};
const fresher: Record<string, { phase: "running"; reasoning: string; text: string; notice: string; lastActivityAt: number; truncated: boolean; startedAt: number }> = {
  "ref:sa-1": { phase: "running", reasoning: "", text: "新", notice: "", lastActivityAt: 9, truncated: false, startedAt: 1 },
};
const merged = mergeSubagentLiveProgressMaps(older, fresher);
assert.equal(merged?.["ref:sa-1"]?.text, "新", "⑤：逐键取新——store 侧新鲜条目胜出");
assert.equal(merged?.["ref:other"]?.text, "另一条", "⑤：另一键的 base 条目保留（互不整体压制）");
const mergedReverse = mergeSubagentLiveProgressMaps(fresher, older);
assert.equal(mergedReverse?.["ref:sa-1"]?.text, "新", "⑤：方向对称——旧侧不覆盖新鲜条目");

await act(async () => {
  root.unmount();
  await flushPromises();
});
process.stdout.write("tl1928 subagent live store passed\n");
// 运行中轮的巡检定时器与 JSDOM rAF 会挂住事件循环，断言全绿后显式退出。
process.exit(0);
