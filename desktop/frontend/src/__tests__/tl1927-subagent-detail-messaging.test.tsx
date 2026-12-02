// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1927-subagent-detail-messaging.test.tsx
// tl1927 任务面板子代理详情补输入框 + 过时文案退役 contract under test:
// 1. 运行中子代理（带 ref + sessionPath + onSendMessage）：
//    - 详情面渲染与左侧胶囊同款的 SubagentMailComposer（摘要可选 + 消息输入 + 发消息按钮）；
//    - 不渲染已结束只读脚注；
//    - 点击发消息经同一 onSendMessage(sessionPath, ref, summary, text) 桥发送，
//      展示回执（steered / queued / parked / disabled），非 disabled 时清空正文，
//      失败时展示行内错误；
//    - 发送成功后立即触发转录重拉（onReadSubagent），新注入消息立即反映到转录，
//      且不回闪 loading 态。
// 2. 语义守卫（只读态）：
//    - 已结束子代理（done / error / stopped）即使带 ref + onSendMessage，也绝不渲染
//      输入框（0 input/textarea），且展示准确的「已结束」只读脚注；
//    - 运行中 → 已结束状态翻转时，输入框立刻卸载并切换为已结束脚注。
// 3. 破坏即红对偶用例：
//    - 无 ref 的运行中子代理不渲染输入框，也不误报「已结束」；
//    - 未接 onSendMessage 桥（备用视图形态）不渲染输入框；
//    - 三语（zh / zh-TW / en）过时文案彻底退役；
//    - App.tsx 接线静态断言：SubagentsDockPanel 复用左侧胶囊同一 capsuleSendSubagentMessage。

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}
function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

const { buildSubagentDirectory } = await import("../lib/subagentDirectory");
const { SubagentsDockPanel, setDockLivePollMsForTests } = await import("../components/SubagentsDockPanel");
const { LocaleProvider } = await import("../lib/i18n");
const { zh } = await import("../locales/zh");
const { zhTW } = await import("../locales/zh-TW");
const { en } = await import("../locales/en");
await import("react");
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");

import type { Item } from "../lib/useController";
import type { HistoryMessage, SubagentSendReceiptView } from "../lib/types";

type ToolItem = Extract<Item, { kind: "tool" }>;

let seq = 0;
function subagentTool(overrides: Partial<ToolItem> = {}): ToolItem {
  seq += 1;
  return {
    kind: "tool",
    id: `call-1927-${seq}`,
    name: "task",
    args: '{"prompt":"检查任务面板"}',
    readOnly: false,
    status: "running",
    startedAt: 10_000,
    ...overrides,
  };
}

function setNativeValue(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el instanceof dom.window.HTMLTextAreaElement
    ? dom.window.HTMLTextAreaElement.prototype
    : dom.window.HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
  assert.ok(setter, "native value setter missing");
  setter.call(el, value);
  el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}

const flush = async (ms = 20) => {
  await act(async () => {
    await new Promise((resolveFn) => setTimeout(resolveFn, ms));
  });
};

console.log("\ntl1927 right-dock subagent detail messaging & read-only guard");

// 1. Running entry with ref + bridge: renders composer, sends via shared bridge,
//    immediately refreshes transcript without loading flicker, handles all dispositions & error.
{
  // Park poll far away so any post-send read is strictly proved to come from onSent.
  setDockLivePollMsForTests(600_000);
  const sendCalls: Array<[string, string, string, string]> = [];
  const readCalls: Array<[string, string]> = [];
  let transcript: HistoryMessage[] = [
    { role: "user", content: "初始任务" } as HistoryMessage,
    { role: "assistant", content: "正在分析" } as HistoryMessage,
  ];
  let nextReceipt: SubagentSendReceiptView | Error = { messageId: "m-1", disposition: "steered" };

  const onReadSubagent = async (sessionPath: string, ref: string): Promise<HistoryMessage[]> => {
    readCalls.push([sessionPath, ref]);
    return transcript;
  };
  const onSendMessage = async (
    sessionPath: string,
    ref: string,
    summary: string,
    text: string,
  ): Promise<SubagentSendReceiptView> => {
    sendCalls.push([sessionPath, ref, summary, text]);
    if (nextReceipt instanceof Error) throw nextReceipt;
    if (nextReceipt.disposition !== "disabled") {
      transcript = [...transcript, { role: "user", content: text } as HistoryMessage];
    }
    return nextReceipt;
  };

  const runningItem = subagentTool({
    id: "s-run-1",
    status: "running",
    subagentProgress: {
      phase: "responding",
      reasoning: "",
      text: "",
      notice: "",
      lastActivityAt: 11_000,
      truncated: false,
      startedAt: 10_000,
      ref: "sa_run_1927",
    },
  });

  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
      directory: buildSubagentDirectory([runningItem]),
      detailEnabled: true,
      sessionPath: "C:/sessions/parent.jsonl",
      onReadSubagent,
      onSendMessage,
    })));
  });

  await act(async () => {
    (container.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
  });
  await flush();

  const mailBox = container.querySelector('[data-capsule-mail-target="sa_run_1927"]');
  ok(mailBox !== null, "running: detail view mounts shared SubagentMailComposer with target ref");
  eq(container.querySelector(".subagents-panel__readonly"), null, "running: ended read-only notice is absent");
  eq(readCalls.length, 1, "running: initial transcript read fires once");

  const summaryInput = container.querySelector(".capsule-panel__mail-summary") as HTMLInputElement;
  const textArea = container.querySelector(".capsule-panel__mail-text") as HTMLTextAreaElement;
  const sendBtn = container.querySelector(".capsule-panel__mail-send") as HTMLButtonElement;
  ok(summaryInput !== null && textArea !== null && sendBtn !== null, "running: summary input, message textarea, and send button all present");
  eq(sendBtn.disabled, true, "running: send button starts disabled when message is empty");

  // Type summary + message and send -> steered + immediate transcript refresh.
  await act(async () => {
    setNativeValue(summaryInput, "  补充约束  ");
    setNativeValue(textArea, "  请顺带检查边界用例  ");
  });
  eq(sendBtn.disabled, false, "running: send button enables once message text is entered");

  await act(async () => {
    sendBtn.click();
  });
  await flush();

  eq(sendCalls.length, 1, "send: invokes shared onSendMessage bridge once");
  eq(sendCalls[0]?.[0], "C:/sessions/parent.jsonl", "send: passes sessionPath");
  eq(sendCalls[0]?.[1], "sa_run_1927", "send: passes child ref");
  eq(sendCalls[0]?.[2], "补充约束", "send: passes trimmed summary");
  eq(sendCalls[0]?.[3], "请顺带检查边界用例", "send: passes trimmed text");
  eq(
    container.querySelector("[data-capsule-mail-disposition]")?.getAttribute("data-capsule-mail-disposition"),
    "steered",
    "send: renders steered receipt inline",
  );
  eq(textArea.value, "", "send: clears message textarea after non-disabled receipt");
  eq(summaryInput.value, "", "send: clears summary input after send");
  eq(readCalls.length, 2, "send: triggers immediate transcript refresh via onReadSubagent");
  eq(
    container.querySelector(".subagents-panel__live")?.getAttribute("data-subagents-live-state"),
    "ready",
    "send: refreshed transcript stays ready without flickering to empty/loading",
  );

  // Disabled disposition: keeps draft text intact and does not trigger unnecessary re-read.
  nextReceipt = { messageId: "", disposition: "disabled" };
  await act(async () => {
    setNativeValue(textArea, "保留的草稿");
  });
  await act(async () => {
    sendBtn.click();
  });
  await flush();
  eq(
    container.querySelector("[data-capsule-mail-disposition]")?.getAttribute("data-capsule-mail-disposition"),
    "disabled",
    "send(disabled): renders disabled receipt",
  );
  eq(textArea.value, "保留的草稿", "send(disabled): preserves user draft text");
  eq(readCalls.length, 2, "send(disabled): skips transcript refresh when messaging switch is off");

  // Bridge rejection: renders inline error alert.
  nextReceipt = new Error("mailbox write failed");
  await act(async () => {
    sendBtn.click();
  });
  await flush();
  const alertEl = container.querySelector('.capsule-panel__mail-receipt--error[role="alert"]');
  ok(alertEl !== null && (alertEl.textContent ?? "").includes("mailbox write failed"), "send(error): renders inline error with backend message");

  // Running -> ended transition: composer unmounts immediately and ended notice takes over.
  const endedItem: ToolItem = {
    ...runningItem,
    status: "done",
    subagentProgress: { ...runningItem.subagentProgress!, phase: "completed" },
  };
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
      directory: buildSubagentDirectory([endedItem]),
      detailEnabled: true,
      sessionPath: "C:/sessions/parent.jsonl",
      onReadSubagent,
      onSendMessage,
    })));
  });
  await flush();
  eq(container.querySelector("[data-capsule-mail-target]"), null, "transition(running->ended): composer unmounts immediately");
  eq(container.querySelectorAll("input, textarea").length, 0, "transition(running->ended): zero input/textarea elements remain");
  ok(container.querySelector(".subagents-panel__readonly") !== null, "transition(running->ended): ended read-only notice renders");

  await act(async () => { root.unmount(); });
  container.remove();
  setDockLivePollMsForTests(2000);
}

// 2. Semantic guard across all terminal statuses (done / error / stopped): never render inputs.
{
  const terminalStatuses: Array<ToolItem["status"]> = ["done", "error", "stopped"];
  for (const status of terminalStatuses) {
    const item = subagentTool({
      status,
      subagentProgress: {
        phase: status === "done" ? "completed" : status === "error" ? "failed" : "cancelled",
        reasoning: "",
        text: "",
        notice: "",
        lastActivityAt: 12_000,
        truncated: false,
        startedAt: 10_000,
        ref: `sa_ended_${status}`,
      },
    });
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
        directory: buildSubagentDirectory([item]),
        detailEnabled: true,
        sessionPath: "C:/sessions/parent.jsonl",
        onReadSubagent: async () => [],
        onSendMessage: async () => ({ messageId: "never", disposition: "parked" as const }),
      })));
    });
    await act(async () => {
      (container.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
    });
    await flush();
    eq(container.querySelectorAll("input, textarea").length, 0, `guard(${status}): zero inputs on ended subagent even when ref & bridge exist`);
    ok(container.querySelector(".subagents-panel__readonly") !== null, `guard(${status}): ended read-only notice is displayed`);
    await act(async () => { root.unmount(); });
    container.remove();
  }
}

// 3. Adversarial / dual cases: ref-less running child & missing bridge.
{
  const reflessRunning = subagentTool({ status: "running", subagentProgress: undefined });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
      directory: buildSubagentDirectory([reflessRunning]),
      detailEnabled: true,
      sessionPath: "C:/sessions/parent.jsonl",
      onSendMessage: async () => ({ messageId: "never", disposition: "steered" as const }),
    })));
  });
  await act(async () => {
    (container.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
  });
  await flush();
  eq(container.querySelectorAll("input, textarea").length, 0, "dual(ref-less running): renders zero inputs (cannot address mailbox without ref)");
  eq(container.querySelector(".subagents-panel__readonly"), null, "dual(ref-less running): never falsely says the running subagent has ended");
  await act(async () => { root.unmount(); });
  container.remove();

  // Running with ref, but no onSendMessage prop (fallback view contract).
  const runningWithRef = subagentTool({
    status: "running",
    subagentProgress: {
      phase: "responding",
      reasoning: "",
      text: "",
      notice: "",
      lastActivityAt: 11_000,
      truncated: false,
      startedAt: 10_000,
      ref: "sa_no_bridge",
    },
  });
  const container2 = document.createElement("div");
  document.body.appendChild(container2);
  const root2 = createRoot(container2);
  await act(async () => {
    root2.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
      directory: buildSubagentDirectory([runningWithRef]),
      detailEnabled: true,
      sessionPath: "C:/sessions/parent.jsonl",
    })));
  });
  await act(async () => {
    (container2.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
  });
  await flush();
  eq(container2.querySelectorAll("input, textarea").length, 0, "dual(no bridge): fallback view without onSendMessage renders zero inputs");
  await act(async () => { root2.unmount(); });
  container2.remove();
}

// 4. Three-locale obsolete-copy retirement audit (zh / zh-TW / en).
{
  const obsoletePatterns = [
    "不提供输入",
    "不提供輸入",
    "there is no input",
    "尚未提供",
    "not available yet",
    "不提供任何输入框",
    "不提供任何輸入框",
    "offers no input",
  ];
  const checkedKeys = [
    "subagentPanel.detailReadOnly",
    "subagentPanel.replayReadOnly",
    "settings.subagentDetailHint",
  ] as const;
  const dicts = [
    ["zh", zh],
    ["zh-TW", zhTW],
    ["en", en],
  ] as const;
  for (const [lang, dict] of dicts) {
    for (const key of checkedKeys) {
      const value = dict[key];
      ok(typeof value === "string" && value.length > 0, `locale(${lang}): ${key} is non-empty`);
      for (const bad of obsoletePatterns) {
        ok(!value.includes(bad), `locale(${lang}): ${key} retired obsolete phrase "${bad}"`);
      }
    }
  }
  ok(zh["subagentPanel.detailReadOnly"].includes("已结束"), "locale(zh): detailReadOnly states subagent has ended");
  ok(zhTW["subagentPanel.detailReadOnly"].includes("已結束"), "locale(zh-TW): detailReadOnly states subagent has ended");
  ok(en["subagentPanel.detailReadOnly"].toLowerCase().includes("ended"), "locale(en): detailReadOnly states subagent has ended");
}

// 5. Static wiring check: App.tsx reuses the exact same capsuleSendSubagentMessage bridge.
{
  const here = dirname(fileURLToPath(import.meta.url));
  const appSrc = readFileSync(resolve(here, "../App.tsx"), "utf-8");
  ok(
    appSrc.includes("onCapsuleSendSubagentMessage={capsuleSendSubagentMessage}") &&
      appSrc.includes("onSendMessage={capsuleSendSubagentMessage}"),
    "wiring: App.tsx passes the exact same capsuleSendSubagentMessage bridge to both CapsuleIndicator and SubagentsDockPanel",
  );
}

console.log(`\n  tl1927: ${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
