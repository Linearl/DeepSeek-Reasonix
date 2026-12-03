// Run: tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1953-subagent-replay-tab.test.tsx
// tl1953 r2（用户 20261203 16:0x 定调：类似 zcode，子代理显示在独立标签页显然
// 更好；子代理也是对话，输入有利无害）contract under test：
//   ① tab 注册表（lib/subagentReplayTabs，tl1441 channel 伪实体同型）：开/关/
//      激活/激活回退/localStorage 持久化；身份键 = sessionPath@ref，同一子代理
//      重复点开 = 聚焦已有 tab + 快照刷新，不重开一串；
//   ② TabMeta 投影合并：追加在会话/群聊 tab 之后（scope=subagent-replay、
//      topicTitle=行标题、running 快照、active 与激活态同步）；
//   ③ 取数薄适配（lib/subagentReplayLive）：委托 lookupSubagentLiveProgress，
//      回放面不散落直读 subagentLiveProgress；
//   ④ 回放 tab 内容面（SubagentReplayTab = Surface + SubagentMailComposer）：
//      运行中与已结束两种状态各一条——输入框可见可发，消息经同一
//      onSendMessage（App.SendSubagentMessage 通道）到达该子代理；发送成功
//      立即重拉转录（refreshSignal bump），disabled 回执不清草稿不重拉；
//      未接桥不出输入框；关闭回放 tab 回调 onClose；
//   ⑤ 破坏即红（源码级）：「主对话被替换成只读回放」旧走样必须钉死——
//      App.tsx 主 pane 链不再含回放面、Composer readOnly 不再挂回放态。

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

const {
  SUBAGENT_REPLAY_TAB_ID_PREFIX,
  subagentReplayTabId,
  isSubagentReplayTabId,
  subagentReplayTargetFromTabId,
  openSubagentReplayTab,
  closeSubagentReplayTabs,
  activateSubagentReplayTab,
  loadOpenSubagentReplayTabs,
  loadActiveSubagentReplayTabId,
  mergeSubagentReplayTabMetas,
  subagentReplayTabMeta,
} = await import("../lib/subagentReplayTabs");
const { resolveSubagentReplayLiveProgress } = await import("../lib/subagentReplayLive");
const { SubagentReplayTab } = await import("../components/SubagentReplayTab");
const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
await import("react");
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");

import type { SubagentProgress } from "../lib/useController";
import type { HistoryMessage, SubagentSendReceiptView, TabMeta } from "../lib/types";

function resetStore(): void {
  closeSubagentReplayTabs(loadOpenSubagentReplayTabs().map((e) => subagentReplayTabId(e.sessionPath, e.ref)));
  activateSubagentReplayTab(null);
}

const flush = async (ms = 20) => {
  await act(async () => {
    await new Promise((resolveFn) => setTimeout(resolveFn, ms));
  });
};

function setNativeValue(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el instanceof dom.window.HTMLTextAreaElement
    ? dom.window.HTMLTextAreaElement.prototype
    : dom.window.HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
  assert.ok(setter, "native value setter missing");
  setter.call(el, value);
  el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}

console.log("\ntl1953 r2 subagent replay: independent tab + composer in the replay tab");

// 1. Store contract: identity key, dedupe-on-reopen, activation, persistence.
{
  resetStore();
  ok(SUBAGENT_REPLAY_TAB_ID_PREFIX === "subagent-replay:", "the replay id prefix is the single routing anchor");
  ok(isSubagentReplayTabId("subagent-replay:sa_x@C:/s.jsonl") && !isSubagentReplayTabId("tab_1") && !isSubagentReplayTabId("channel:ch_x"), "isSubagentReplayTabId discriminates by prefix only");

  // sessionPath 含 @ 也可逆（ref 在前、切首个 @）。
  const tricky = subagentReplayTargetFromTabId(subagentReplayTabId("C:/a@b/s.jsonl", "sa_r9"));
  ok(tricky !== null && tricky.ref === "sa_r9" && tricky.sessionPath === "C:/a@b/s.jsonl", "target round-trips even when sessionPath contains @");
  eq(subagentReplayTargetFromTabId("tab_1"), null, "session ids yield null target");

  openSubagentReplayTab({ sessionPath: "C:/sessions/a.jsonl", ref: "sa_r1", title: "调研任务", running: true });
  ok(loadOpenSubagentReplayTabs().length === 1 && loadOpenSubagentReplayTabs()[0].title === "调研任务", "open registers the entry with its title");
  ok(loadActiveSubagentReplayTabId() === subagentReplayTabId("C:/sessions/a.jsonl", "sa_r1"), "open activates by default (点开即看到回放)");

  // 同一子代理重复点开：聚焦已有 tab（不重开）+ 快照刷新（标题/运行态）。
  openSubagentReplayTab({ sessionPath: "C:/sessions/a.jsonl", ref: "sa_r1", title: "调研任务（更新）", running: false });
  eq(loadOpenSubagentReplayTabs().length, 1, "re-opening the same (sessionPath, ref) does not duplicate the tab");
  ok(loadOpenSubagentReplayTabs()[0].title === "调研任务（更新）" && loadOpenSubagentReplayTabs()[0].running === false, "reopen refreshes the snapshot (title/running)");

  // 另一子代理 / 另一会话各成一 tab（身份键含 sessionPath，跨会话不串台）。
  openSubagentReplayTab({ sessionPath: "C:/sessions/a.jsonl", ref: "sa_r2", title: "s2", running: false }, { activate: false });
  openSubagentReplayTab({ sessionPath: "C:/sessions/b.jsonl", ref: "sa_r1", title: "b 会话同名 ref", running: false }, { activate: false });
  eq(loadOpenSubagentReplayTabs().length, 3, "a second ref and a cross-session same-ref each register their own tab");
  ok(loadActiveSubagentReplayTabId() === subagentReplayTabId("C:/sessions/a.jsonl", "sa_r1"), "activate:false keeps the current activation");

  activateSubagentReplayTab(null);
  ok(loadActiveSubagentReplayTabId() === null, "activate(null) returns the surface to the session workspace (tab stays on the strip)");
  eq(loadOpenSubagentReplayTabs().length, 3, "activate(null) keeps the open list");

  closeSubagentReplayTabs([subagentReplayTabId("C:/sessions/a.jsonl", "sa_r1")]);
  eq(loadOpenSubagentReplayTabs().length, 2, "close removes the entry");
  ok(JSON.parse(window.localStorage.getItem("reasonix.subagentReplayTabs.open") || "[]").length === 2, "the open list persists to localStorage");

  // 激活态持久化 + 关闭激活 tab 回退会话工作区。
  openSubagentReplayTab({ sessionPath: "C:/sessions/a.jsonl", ref: "sa_r2", title: "s2", running: false });
  ok(window.localStorage.getItem("reasonix.subagentReplayTabs.active") === subagentReplayTabId("C:/sessions/a.jsonl", "sa_r2"), "the active id persists");
  closeSubagentReplayTabs(loadOpenSubagentReplayTabs().map((e) => subagentReplayTabId(e.sessionPath, e.ref)));
  ok(loadActiveSubagentReplayTabId() === null, "closing the active tab falls back to the session surface");
  resetStore();
}

// 2. TabMeta projection merge: appended after session/channel tabs, stable ids.
{
  resetStore();
  const sessionTab = { id: "tab_1", scope: "project", workspaceRoot: "", workspaceName: "", topicId: "t1", topicTitle: "主对话", label: "", ready: true, running: true, mode: "normal", active: true } as TabMeta;
  const channelTab = { id: "channel:ch_a", scope: "channel", workspaceRoot: "", workspaceName: "", topicId: "", topicTitle: "群聊", label: "", ready: true, running: false, mode: "normal", active: false } as TabMeta;
  const entries = [
    { sessionPath: "C:/sessions/a.jsonl", ref: "sa_r1", title: "调研任务", running: true },
    { sessionPath: "C:/sessions/a.jsonl", ref: "sa_r2", title: "s2", running: false },
  ];
  eq(mergeSubagentReplayTabMetas([sessionTab], [], null).length, 1, "empty replay registry = passthrough unchanged");
  const merged = mergeSubagentReplayTabMetas([sessionTab, channelTab], entries, subagentReplayTabId("C:/sessions/a.jsonl", "sa_r1"));
  eq(merged.length, 4, "replay metas append after session and channel tabs");
  ok(merged[0].id === "tab_1" && merged[1].id === "channel:ch_a", "session and channel tabs keep their order");
  const meta = merged[2];
  ok(meta.scope === "subagent-replay" && meta.topicTitle === "调研任务" && meta.running === true, "projection carries scope/title/running snapshot");
  ok(meta.active === true && merged[3].active === false, "active flag follows the active replay id only");
  eq(meta.id, subagentReplayTabId("C:/sessions/a.jsonl", "sa_r1"), "id = subagent-replay:<sessionPath>@<ref> (stable identity key)");
  eq(subagentReplayTabMeta(entries[1], false).id, subagentReplayTabId("C:/sessions/a.jsonl", "sa_r2"), "per-entry ids stay stable");
  // 会话专属机器对伪实体 no-op：sessionPath/topicId 必须为空（预取/租约守卫）。
  ok((meta.sessionPath ?? "") === "" && meta.topicId === "" && !meta.runtime, "projection omits session machinery fields (prefetch/lease no-op)");
  resetStore();
}

// 3. Thin adapter: pure delegation to lookupSubagentLiveProgress (ref-keyed).
{
  const progress = (overrides: Partial<SubagentProgress>): SubagentProgress => ({
    phase: "responding",
    reasoning: "",
    text: "",
    notice: "",
    lastActivityAt: 1_000,
    truncated: false,
    startedAt: 0,
    ref: "sa_r1",
    ...overrides,
  });
  const fresh = progress({ lastActivityAt: 2_000 });
  const map = { "ref:sa_r1": fresh };
  eq(resolveSubagentReplayLiveProgress(map, { ref: "sa_r1" }), fresh, "adapter resolves the ref-keyed live entry (delegation to lookup)");
  eq(resolveSubagentReplayLiveProgress(undefined, { ref: "sa_r1" }, undefined), undefined, "no map and no fallback = no live stream");
  const fallback = progress({ lastActivityAt: 500 });
  eq(resolveSubagentReplayLiveProgress({}, { ref: "sa_r1" }, fallback), fallback, "no map hit = directory fallback passes through");
  eq(resolveSubagentReplayLiveProgress(map, { ref: "sa_r1" }, fallback), fresh, "fresher wire delta wins over the fallback (same rule as lookup)");
}

// 4. SubagentReplayTab: composer visible & sending for RUNNING and ENDED children.
{
  const mount = async (props: {
    target: { sessionPath: string; ref: string; title: string; running: boolean };
    transcript: HistoryMessage[];
    initialDisposition?: SubagentSendReceiptView;
  }) => {
    const sendCalls: Array<[string, string, string, string]> = [];
    const readCalls: Array<[string, string]> = [];
    let transcript = props.transcript;
    let nextDisposition: SubagentSendReceiptView = props.initialDisposition ?? { messageId: "m-1", disposition: "steered" };
    const onReadSubagent = async (sessionPath: string, ref: string): Promise<HistoryMessage[]> => {
      readCalls.push([sessionPath, ref]);
      return transcript;
    };
    const onSendMessage = async (sessionPath: string, ref: string, summary: string, text: string): Promise<SubagentSendReceiptView> => {
      sendCalls.push([sessionPath, ref, summary, text]);
      if (nextDisposition.disposition !== "disabled") {
        transcript = [...transcript, { role: "user", content: text } as HistoryMessage];
      }
      return nextDisposition;
    };
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentReplayTab, {
        target: props.target,
        onReadSubagent,
        onSendMessage,
        onClose: () => {},
      })));
    });
    await flush();
    return {
      container, root,
      sendCalls, readCalls,
      setDisposition(next: SubagentSendReceiptView) { nextDisposition = next; },
      async unmount() { await act(async () => { root.unmount(); }); container.remove(); },
    };
  };

  // 4a. RUNNING child: composer visible, send reaches the child through the shared bridge,
  //     receipt renders, transcript re-pull fires immediately (refreshSignal bump).
  {
    const h = await mount({
      target: { sessionPath: "C:/sessions/a.jsonl", ref: "sa_run", title: "运行中子代理", running: true },
      transcript: [
        { role: "user", content: "初始任务" } as HistoryMessage,
        { role: "assistant", content: "正在分析" } as HistoryMessage,
      ],
    });
    ok(h.container.querySelector('[data-subagent-replay-tab="true"]') !== null, "running: the replay tab surface mounts");
    ok(h.container.querySelector('[data-subagent-replay-badge="true"]') !== null, "running: the replay badge renders (copy no longer claims read-only)");
    const composerBox = h.container.querySelector('[data-subagent-replay-composer="true"]');
    ok(composerBox !== null, "running: the composer section renders in the tab layout (not inside the Surface)");
    const summaryInput = h.container.querySelector(".capsule-panel__mail-summary") as HTMLInputElement;
    const textArea = h.container.querySelector(".capsule-panel__mail-text") as HTMLTextAreaElement;
    const sendBtn = h.container.querySelector(".capsule-panel__mail-send") as HTMLButtonElement;
    ok(summaryInput !== null && textArea !== null && sendBtn !== null, "running: summary input, message textarea, and send button all visible");
    eq(sendBtn.disabled, true, "running: send starts disabled while the message is empty");
    eq(h.readCalls.length, 1, "running: the transcript initial read fires once");

    await act(async () => {
      setNativeValue(summaryInput, "补充约束");
      setNativeValue(textArea, "请顺带检查边界用例");
    });
    eq(sendBtn.disabled, false, "running: send enables once text is entered");
    await act(async () => { sendBtn.click(); });
    await flush();

    eq(h.sendCalls.length, 1, "running: send invokes the shared onSendMessage bridge once");
    eq(h.sendCalls[0]?.[0], "C:/sessions/a.jsonl", "running: passes sessionPath");
    eq(h.sendCalls[0]?.[1], "sa_run", "running: passes the child ref");
    eq(h.sendCalls[0]?.[2], "补充约束", "running: passes trimmed summary");
    eq(h.sendCalls[0]?.[3], "请顺带检查边界用例", "running: passes trimmed text");
    eq(
      h.container.querySelector("[data-capsule-mail-disposition]")?.getAttribute("data-capsule-mail-disposition"),
      "steered",
      "running: steered receipt renders inline",
    );
    const textAreaAfter = h.container.querySelector(".capsule-panel__mail-text") as HTMLTextAreaElement;
    eq(textAreaAfter.value, "", "running: textarea clears after a non-disabled receipt");
    eq(h.readCalls.length, 2, "running: a successful send immediately re-pulls the transcript (refreshSignal bump)");
    eq(
      h.container.querySelector(".subagent-replay__body")?.getAttribute("data-subagent-replay-state"),
      "ready",
      "running: the re-pull keeps the replay in the ready state (no loading flicker)",
    );
    await h.unmount();
  }

  // 4b. ENDED child: composer still present (tl1950 wake/resume contract), send works.
  {
    const h = await mount({
      target: { sessionPath: "C:/sessions/a.jsonl", ref: "sa_end", title: "已结束子代理", running: false },
      transcript: [
        { role: "user", content: "历史任务" } as HistoryMessage,
        { role: "assistant", content: "已完成" } as HistoryMessage,
      ],
    });
    const textArea = h.container.querySelector(".capsule-panel__mail-text") as HTMLTextAreaElement;
    const sendBtn = h.container.querySelector(".capsule-panel__mail-send") as HTMLButtonElement;
    ok(textArea !== null && sendBtn !== null, "ended: the composer is present (子代理也是对话，输入有利无害)");
    eq(h.readCalls.length, 1, "ended: the transcript reads exactly once (final transcript, no poll)");
    await act(async () => {
      setNativeValue(textArea, "唤醒续跑：补一个收尾总结");
    });
    await act(async () => { sendBtn.click(); });
    await flush();
    eq(h.sendCalls.length, 1, "ended: send invokes the same bridge once");
    ok(h.sendCalls[0]?.[1] === "sa_end" && h.sendCalls[0]?.[3] === "唤醒续跑：补一个收尾总结", "ended: the message reaches the ended child (same sessionPath/ref)");
    await h.unmount();
  }

  // 4c. disabled receipt: draft preserved, no re-pull.
  {
    const h = await mount({
      target: { sessionPath: "C:/sessions/a.jsonl", ref: "sa_dis", title: "s", running: true },
      transcript: [],
      initialDisposition: { messageId: "", disposition: "disabled" },
    });
    const textArea = h.container.querySelector(".capsule-panel__mail-text") as HTMLTextAreaElement;
    const sendBtn = h.container.querySelector(".capsule-panel__mail-send") as HTMLButtonElement;
    await act(async () => { setNativeValue(textArea, "保留的草稿"); });
    await act(async () => { sendBtn.click(); });
    await flush();
    eq(
      h.container.querySelector("[data-capsule-mail-disposition]")?.getAttribute("data-capsule-mail-disposition"),
      "disabled",
      "disabled: the receipt renders",
    );
    eq(textArea.value, "保留的草稿", "disabled: the draft is preserved");
    eq(h.readCalls.length, 1, "disabled: no transcript re-pull (nothing was written)");
    await h.unmount();
  }

  // 4d. Without the bridge: no composer, replay stays viewable; close routes to the tab.
  {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    let closed = 0;
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentReplayTab, {
        target: { sessionPath: "C:/sessions/a.jsonl", ref: "sa_nobridge", title: "s", running: false },
        onReadSubagent: async () => [{ role: "assistant", content: "done" } as HistoryMessage],
        onClose: () => { closed += 1; },
      })));
    });
    await flush();
    eq(container.querySelectorAll("input, textarea").length, 0, "dual(no bridge): the composer does not render without the send bridge");
    ok(container.querySelector(".subagent-replay__body") !== null, "dual(no bridge): the replay view still renders");
    await act(async () => {
      (container.querySelector(".subagents-panel__back") as HTMLButtonElement)?.click();
    });
    eq(closed, 1, "the Surface close button routes to the tab onClose (关闭该 tab 还原主对话)");
    await act(async () => { root.unmount(); });
    container.remove();
  }
}

// 5. 破坏即红（源码级）：「主对话被替换成只读回放」旧走样钉死。
{
  const here = dirname(fileURLToPath(import.meta.url));
  const appSrc = readFileSync(resolve(here, "../App.tsx"), "utf-8");
  ok(
    appSrc.includes("{primaryTrajectory ?? (<Transcript"),
    "break-red: the primary pane chain renders trajectory/Transcript without a replay splice",
  );
  ok(
    !appSrc.includes("primarySubagentReplay"),
    "break-red: primarySubagentReplay (the tl1664 main-pane swap) never reappears",
  );
  ok(
    appSrc.includes("readOnly={Boolean(activeTab?.readOnly)}") && !appSrc.includes("|| Boolean(subagentReplay)"),
    "break-red: the composer readOnly channel is never keyed on the replay surface again",
  );
  ok(
    appSrc.includes("subagentReplaySurfaceActive && activeReplayTab"),
    "wiring: the replay tab renders as a chat-pane overlay (channel-surface precedent)",
  );
  ok(
    appSrc.includes("resolveSubagentReplayLiveProgress("),
    "wiring: replay live progress resolves only through the thin adapter",
  );
  ok(
    appSrc.includes("isSubagentReplayTabId(id)") || appSrc.includes("isSubagentReplayTabId(tabId)"),
    "wiring: tab change/close routing intercepts replay ids",
  );
}

console.log(`\n  tl1953: ${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
