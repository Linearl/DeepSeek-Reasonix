// Run: tsx src/__tests__/tl2485-steer-invocations.test.tsx
//
// tl2485 r2: steer 消息构造复用正常消息的 invocation 注入路径（单一入口）。
// useController.steerForTab 接 structured（composer 一次构造的 display/input/
// invocations）后必须把实体送进 WithInvocations 绑定——与 follow-up 同一个
// EnqueueInbox 注入点；纯文本 steer 旧面逐字节不变（对偶负例）；旧宿主缺新
// 绑定时优雅降级（文本不丢）；exact-turn fence 拒收时降级 follow-up 也带实体。
// 修前实证（红）：steerForTab 无 structured 入参，WithInvocations 永不被调，
// 本文件正例断言即红（desktop 侧同构红读数 = envelope invocations=0）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { useController } from "../lib/useController";
import type { StructuredInvocationSubmit } from "../lib/invocationDisplay";
import type { BalanceInfo, CheckpointMeta, ContextInfo, EffortInfo, JobView, Meta, TabMeta } from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

function flushPromises(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

async function waitFor(label: string, predicate: () => boolean) {
  for (let attempt = 0; attempt < 30; attempt += 1) {
    await act(async () => {
      await flushPromises();
    });
    if (predicate()) return;
  }
  throw new Error(`timed out waiting for ${label}`);
}

function tabMeta(id: string, overrides: Partial<TabMeta> = {}): TabMeta {
  const workspaceRoot = `/repo/${id}`;
  return {
    id,
    scope: "project",
    workspaceRoot,
    workspaceName: id,
    workspacePath: workspaceRoot,
    gitBranch: "main",
    topicId: `topic-${id}`,
    topicTitle: id,
    sessionPath: `${workspaceRoot}/sessions/${id}.jsonl`,
    label: `model-${id}`,
    ready: true,
    running: false,
    mode: "normal",
    toolApprovalMode: "ask",
    tokenMode: "full",
    active: false,
    cwd: workspaceRoot,
    ...overrides,
  };
}

function metaFor(tab: TabMeta): Meta {
  return {
    label: tab.label,
    ready: tab.ready,
    startupErr: tab.startupErr,
    eventChannel: "agent:event",
    cwd: tab.cwd || tab.workspaceRoot,
    workspaceRoot: tab.workspaceRoot,
    workspaceName: tab.workspaceName,
    workspacePath: tab.workspacePath,
    gitBranch: tab.gitBranch,
    autoApproveTools: false,
    bypass: false,
    collaborationMode: tab.collaborationMode ?? "normal",
    toolApprovalMode: tab.toolApprovalMode ?? "ask",
    tokenMode: tab.tokenMode ?? "full",
    goal: "",
    goalStatus: "stopped",
  };
}

console.log("\ntl2485 r2 steer invocation injection");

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
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.localStorage = dom.window.localStorage;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const context: ContextInfo = { used: 12, window: 100, sessionTokens: 12 };
const effort: EffortInfo = { supported: true, current: "auto", default: "auto", levels: ["auto"] };
const balance: BalanceInfo = { available: false, display: "" };
const jobs: JobView[] = [];
const checkpoints: CheckpointMeta[] = [];
const tabA = tabMeta("tab-a", { active: true });

type SteerCall = { name: string; args: unknown[] };
let calls: SteerCall[] = [];
// exact-turn fence 拒收开关：置真后 ForTurn 绑定按 Go 同款文案抛错。
let exactTurnRejects = false;

function record(name: string) {
  return async (...args: unknown[]) => {
    calls.push({ name, args });
    if (exactTurnRejects && name.includes("ForTurn")) {
      throw new Error(`turn ${String(args[1])} is not the active turn for tab ${String(args[0])}`);
    }
    return { itemId: `item-${calls.length}`, disposition: "steer_accepted", position: 1, paused: false };
  };
}

// 桥单例在 import 时捕获（bridge.ts 的 app 导出），所以四个面共用同一个
// app 对象：面 3 用 delete 模拟旧宿主（缺失方法=undefined，与真实 wails
// 运行时同形，typeof 特性检测才成立），面 4 再装回。
const appStub: Record<string, unknown> = {
  RegisterNavigationIntent: async () => {},
  ListTabs: async () => [{ ...tabA, turnId: "turn-2485" }],
  MetaForTab: async () => metaFor(tabA),
  ContextUsageForTab: async () => context,
  EffortForTab: async () => effort,
  BalanceForTab: async () => balance,
  JobsForTab: async () => jobs,
  CheckpointsForTab: async () => checkpoints,
  EnqueueInboxSteer: record("EnqueueInboxSteer"),
  EnqueueInboxSteerForTurn: record("EnqueueInboxSteerForTurn"),
  EnqueueInboxFollowup: record("EnqueueInboxFollowup"),
  EnqueueInboxSteerWithInvocations: record("EnqueueInboxSteerWithInvocations"),
  EnqueueInboxSteerForTurnWithInvocations: record("EnqueueInboxSteerForTurnWithInvocations"),
  EnqueueInboxFollowupWithInvocations: record("EnqueueInboxFollowupWithInvocations"),
  ReplayPendingPrompts: async () => {},
  ReplayPendingPromptsForTab: async () => {},
};

(window as unknown as { go: unknown }).go = { main: { App: appStub } };
(window as unknown as { runtime: unknown }).runtime = {
  EventsOn: () => () => {},
  BrowserOpenURL: () => {},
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

const slashBody = "/shuorenhua 检查一下这段话";
const structured: StructuredInvocationSubmit = {
  display: slashBody,
  input: "检查一下这段话",
  invocations: [{ name: "shuorenhua", kind: "skill", offset: 0 }],
};

try {
  await act(async () => {
    root.render(<Probe />);
    await flushPromises();
  });
  await waitFor("initial active tab", () => controller?.activeTabId === "tab-a");

  // ── 面1：structured steer 走 WithInvocations（同一注入点） ─────────────────
  calls = [];
  await act(async () => {
    await controller!.steerForTab("tab-a", slashBody, structured);
    await flushPromises();
  });
  eq(calls.length, 1, "structured steer issues exactly one durable enqueue");
  eq(calls[0]?.name, "EnqueueInboxSteerForTurnWithInvocations", "structured steer rides the WithInvocations entry");
  eq(calls[0]?.args[0], "tab-a", "structured steer targets the tab");
  eq(calls[0]?.args[1], "turn-2485", "structured steer is fenced to the active turn id");
  eq(calls[0]?.args[2], slashBody, "structured steer display keeps the serialized slash form");
  eq(calls[0]?.args[3], slashBody, "structured steer submit keeps the slash-form body (mid-turn inject text unchanged)");
  eq(JSON.stringify((calls[0]?.args[4] as unknown[]) ?? []), JSON.stringify([{ name: "shuorenhua", kind: "skill", offset: 0 }]),
    "structured steer freezes the invocation entities for the envelope");

  // ── 面2（对偶负例）：纯文本 steer 旧面逐字节不变 ──────────────────────────
  calls = [];
  await act(async () => {
    await controller!.steerForTab("tab-a", "plain guidance text");
    await flushPromises();
  });
  eq(calls.length, 1, "plain steer issues exactly one durable enqueue");
  eq(calls[0]?.name, "EnqueueInboxSteerForTurn", "plain steer keeps the legacy exact-turn entry");
  eq(calls[0]?.args[2], "plain guidance text", "plain steer display verbatim");
  eq(calls[0]?.args[3], "plain guidance text", "plain steer submit verbatim");

  // ── 面3：旧宿主（无 WithInvocations 绑定）优雅降级，文本不丢 ─────────────
  delete appStub.EnqueueInboxSteerForTurnWithInvocations;
  delete appStub.EnqueueInboxSteerWithInvocations;
  calls = [];
  await act(async () => {
    await controller!.steerForTab("tab-a", slashBody, structured);
    await flushPromises();
  });
  eq(calls.length, 1, "legacy host still enqueues exactly once");
  eq(calls[0]?.name, "EnqueueInboxSteerForTurn", "legacy host degrades to the plain exact-turn steer");
  eq(calls[0]?.args[3], slashBody, "legacy degrade keeps the full slash-form body");

  // ── 面4：exact-turn fence 拒收 → follow-up 降级仍带实体 ───────────────────
  appStub.EnqueueInboxSteerForTurnWithInvocations = record("EnqueueInboxSteerForTurnWithInvocations");
  appStub.EnqueueInboxSteerWithInvocations = record("EnqueueInboxSteerWithInvocations");
  appStub.EnqueueInboxFollowupWithInvocations = record("EnqueueInboxFollowupWithInvocations");
  exactTurnRejects = true;
  calls = [];
  await act(async () => {
    await controller!.steerForTab("tab-a", slashBody, structured);
    await flushPromises();
  });
  eq(calls.some((c) => c.name === "EnqueueInboxFollowupWithInvocations"), true,
    "fence-refused structured steer degrades to a follow-up WITH entities");
  eq((calls.find((c) => c.name === "EnqueueInboxFollowupWithInvocations")?.args[3] as unknown[])?.length, 1,
    "degraded follow-up freezes the invocation entities");
} finally {
  await act(async () => { root.unmount(); });
  dom.window.close();
}

process.stdout.write(`\ntl2485-steer-invocations: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
