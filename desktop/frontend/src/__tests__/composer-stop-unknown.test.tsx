// Run: tsx src/__tests__/composer-stop-unknown.test.tsx
//
// 任务510（用户反馈：运行中无终止按钮）：runtime 投影处于 unknown 降级态
// （远端 freshness 抖动 / 全局同步失败）时，停止按钮曾被整体隐藏 +
// handleCancel 硬早退——turn 在远端继续跑而用户无从停止。钉住修复契约：
// ① unknown 态停止入口仍可见可用（aria 明示状态未知），点击确实发出取消；
// ② 全局同步失败（store.fail）不再波及本 tab 的停止入口（b 面隔离）；
// ③ 快照明确不可取消 / finishing 的防误操作语义不回归。

import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { readFileSync } from "node:fs";
import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { Composer } from "../components/Composer";
import { LocaleProvider } from "../lib/i18n";
import { en } from "../locales/en";
import { runtimeStateStore, type RuntimeProjection, type RuntimeState } from "../lib/runtimeStateStore";
import { ToastProvider } from "../lib/toast";
import type { CollaborationMode, ToolApprovalMode } from "../lib/types";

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
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

async function dispose(root: ReturnType<typeof createRoot>, dom: JSDOM) {
  await act(async () => root.unmount());
  dom.window.close();
}

function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function installDom() {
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
  globalThis.HTMLTextAreaElement = dom.window.HTMLTextAreaElement;
  globalThis.Event = dom.window.Event;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.File = dom.window.File;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.ResizeObserver = TestResizeObserver;
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

const stopState = (over: Partial<RuntimeState> = {}): RuntimeState => ({
  schemaVersion: 1, runtimeEpoch: "e510", revision: 1, phase: "executing", running: true,
  turnId: "turn-510", turnStatus: "in_progress", turnEventSeq: 1, pendingPrompt: false,
  cancelRequested: false, cancellable: true, backgroundJobs: 0, activity: "thinking", ...over,
});
const projection = (freshness: "synced" | "unknown", over: Partial<RuntimeState> = {}): RuntimeProjection => ({
  epoch: "app-510", revision: 2, topics: [],
  sessions: [{ tabId: "t510-stop", scope: "project", workspaceRoot: "/fixture", topicId: "topic", sessionPath: "/fixture/s.jsonl",
    sessionGeneration: 1, open: true, remote: false, freshness, state: stopState(over) }],
});

async function renderComposer(props: Partial<Parameters<typeof Composer>[0]> = {}) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const calls = { cancel: 0 };
  let currentProps: Parameters<typeof Composer>[0] = {
    running: false,
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    modelLabel: "DeepSeek-R1",
    onSend: () => {},
    onCancel: () => {
      calls.cancel += 1;
      return undefined;
    },
    onCycleMode: () => {},
    onSetMode: () => {},
    onSetCollaborationMode: () => {},
    onSetToolApprovalMode: () => {},
    onToggleYoloApprovalMode: () => {},
    onClearGoal: () => {},
    onSwitchModel: () => {},
    onSetEffort: () => {},
    ready: true,
    ...props,
  };
  const paint = async (nextProps: Partial<Parameters<typeof Composer>[0]> = {}) => {
    currentProps = { ...currentProps, ...nextProps };
    await act(async () => {
      root.render(
        <LocaleProvider>
          <ToastProvider>
            <Composer {...currentProps} />
          </ToastProvider>
        </LocaleProvider>,
      );
      await flushTimers();
    });
  };
  await paint();
  return { root, calls, rerender: paint };
}

const stopButton = () => document.querySelector<HTMLButtonElement>(".composer__btn--stop");
// tl1847 去文字: the button renders the Square icon only — no text child
// nodes at all (the Square svg paths carry no text, so textContent === ""
// is the authoritative check; a stray label span would light this up).
const stopButtonIsTextFree = () => (stopButton()?.textContent ?? "x") === "";

console.log("\ncomposer stop entry under unknown runtime state (task 510)");

// ① synced 基线：运行中可见可点（防回归锚）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush(); // 981 二轮：单例 commit 已合批，测试同步断言前显式落地
  const { root, calls } = await renderComposer({ running: true, tabId: "t510-stop" });
  ok(stopButton() !== null, "synced running composer renders the stop button");
  eq(stopButton()?.disabled, false, "synced stop button is enabled");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(calls.cancel, 1, "synced stop click fires onCancel");
  await dispose(root, dom);
}

// tl2566: keep the actual pressed DOM node across a running → running render.
// A saved callback alone would miss React dispatching a click to B's new handler.
for (const [label, before, after] of [
  ["next turn", { tabId: "same", turnId: "A" }, { tabId: "same", turnId: "B" }],
  ["next tab", { tabId: "left", turnId: "B" }, { tabId: "right", turnId: "B" }],
  ["resumed ID", { tabId: "same", turnId: "B", lastTurnDoneAt: 1 }, { tabId: "same", turnId: "B", lastTurnDoneAt: 2 }],
  ["recovery", { tabId: "left", turnId: undefined }, { tabId: "right", turnId: undefined }],
] as const) {
  const dom = installDom();
  const requests: string[] = [];
  const recovery = label === "recovery";
  const target = recovery ? "session" : "B";
  const button = recovery ? () => document.querySelector<HTMLButtonElement>(".recovery-wait-banner__stop") : stopButton;
  const { root, rerender } = await renderComposer({
    ...before, running: true,
    retry: recovery ? { attempt: 4, max: 3, recovery: { waiting: true } } : undefined,
    onCancel: async (_, id) => { requests.push(`stop:${id ?? "session"}`); return { discardedItemIds: [] }; },
  });
  if (recovery) await act(async () => { await import("../components/RecoveryWaitBanner"); });
  const pressed = button();
  if (!pressed || pressed.disabled) throw new Error("missing enabled stop button");
  await act(async () => { pressed.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, buttons: 1 })); });
  await rerender(after);
  await act(async () => {
    pressed.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
    pressed.click(); // jsdom does not synthesize click from down/up.
  });
  eq(requests.length, 0, `tl2566 ${label}: releasing A cannot stop B`);
  const current = button();
  await act(async () => { current?.click(); });
  eq(requests.join(), `stop:${target}`, `tl2566 ${label}: B's own press stops B once`);
  const repeat = stopButton();
  // tl2567: a repeat press on a stop already in flight (legacy mirror shows
  // level 2) rides the SAME idempotent entry — the same targeted stop, no
  // escalation route, no second kind of request.
  await rerender({ stopLevel: 2 });
  await act(async () => { repeat?.click(); });
  eq(requests.join(), `stop:${target},stop:${target}`, `tl2566 ${label}: B keeps its button; a repeat press rides the same stop entry (no escalate route)`);
  await dispose(root, dom);
}

// ② unknown 降级态：按钮仍在、aria 明示状态未知、点击发出取消（修复本体）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("unknown"));
  runtimeStateStore.flush();
  const { root, calls } = await renderComposer({ running: true, tabId: "t510-stop" });
  ok(stopButton() !== null, "unknown state keeps the stop button visible");
  eq(stopButton()?.disabled, false, "unknown stop button is not disabled by a stale projection");
  eq(document.querySelector(".composer-run-strip[data-warning] .composer-run-strip__text")?.textContent,
    en["runtime.unknown"], "unknown runtime is a warning and names the sync problem");
  eq(document.querySelector(".composer-run-strip__dot"), null, "unknown runtime must not impersonate active work");
  eq(stopButton()?.getAttribute("aria-label"), en["composer.stopUnknownState"], "unknown stop aria-label discloses the degraded state");
  eq(stopButton()?.getAttribute("title"), en["composer.stopUnknownState"], "tl1847 unknown stop hover title matches the degraded-state hint (no tier hints while unknown)");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(calls.cancel, 1, "unknown stop click still fires onCancel (no hard early-return)");
  await dispose(root, dom);
}

// ③ unknown + 过期快照 cancellable=false：过期数据不锁死出口。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("unknown", { cancellable: false }));
  runtimeStateStore.flush();
  const { root, calls } = await renderComposer({ running: true, tabId: "t510-stop" });
  eq(stopButton()?.disabled, false, "stale cancellable=false does not disable the stop exit while unknown");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(calls.cancel, 1, "stale cancellable=false still lets the stop request through");
  await dispose(root, dom);
}

// ④ tl1765 语义换代：synced 投影 cancellable=false + 本地 running=true 正是
// turn_done 断链的分叉现场（20261122 GC专员截图：按钮渲染但点击无声吞掉，
// 三档 tooltip 正常却整体不可达）。投影否决只在「本地同样不在跑」的静止
// 场景保留防误操作语义——而按钮的渲染条件（running && !finishing / settled
// 定格）已把静止场景挡在外面（settled 另有独立禁用）。分叉态放行：Cancel
// 对无活轮 controller 幂等无害（cancelTurnLocked 快进快出），停止三档
// （点1 L1 / 点2 15s 强制 / 点3 立即）保持可达。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced", { cancellable: false }));
  runtimeStateStore.flush();
  const { root, calls } = await renderComposer({ running: true, tabId: "t510-stop" });
  ok(stopButton() !== null, "diverged state (local running, projection idle) still renders the stop button");
  eq(stopButton()?.disabled, false, "diverged cancellable=false no longer disables the stop exit (tl1765)");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(calls.cancel, 1, "diverged stop click fires onCancel (three-tier ladder stays reachable)");
  await dispose(root, dom);
}

// ⑤ finishing：不出按钮（P7 阶梯语义未动）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced", { phase: "finishing" }));
  runtimeStateStore.flush();
  const { root } = await renderComposer({ running: true, tabId: "t510-stop" });
  eq(stopButton(), null, "finishing composer renders no stop button");
  await dispose(root, dom);
}

// ⑤b tl1304 ①（根治取消链）：cancelRequested=true（停止已受理但未生效）不再
// 锁死停止按钮——这正是升级阶梯（461-P7 L2/L3）必须可达的现场；此前 cancellable
// 被否决成 false，按钮禁用 + handleCancel 早退，用户后续每一次按停止都被无声吞掉。
// 受理 ≠ 不可取消；连点风暴由 cancelSettling 在途禁用兜底（不入此断言面）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced", { cancelRequested: true }));
  runtimeStateStore.flush();
  const { root, calls } = await renderComposer({ running: true, tabId: "t510-stop" });
  ok(stopButton() !== null, "cancelling state keeps the stop button visible");
  eq(stopButton()?.disabled, false, "cancelRequested=true no longer disables the stop button (tl1304 ①)");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(calls.cancel, 1, "cancelRequested=true click still fires onCancel (escalation stays reachable)");
  await dispose(root, dom);
}

// ⑥ 全局 failed 不波及本 tab（b 面隔离，UI 级）：任一其他 tab 的同步异常曾经让
// 全部 composer 一起丢按钮；现在全局失败只留在 store.getFailed 供树图降级。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush(); // 981 二轮：单例 commit 已合批，测试同步断言前显式落地
  runtimeStateStore.fail();
  const { root, calls } = await renderComposer({ running: true, tabId: "t510-stop" });
  ok(stopButton() !== null, "global sync failure no longer hides this tab's stop button");
  eq(stopButton()?.disabled, false, "global sync failure leaves the stop exit enabled");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(calls.cancel, 1, "global sync failure still lets the stop request through");
  await dispose(root, dom);
}

// ── 任务1015：五态 queued_followup（输入区排队态）与长工具链可见性 ──
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced", { phase: "executing" }));
  runtimeStateStore.flush();
  const { root, calls } = await renderComposer({
    running: true,
    tabId: "t1015-queued",
    turnRuntimeState: "queued_followup",
    currentToolLabel: "bash",
    lastTurnEventAt: Date.now() - 5000,
  });
  // 排队态与 running 可区分：run strip + placeholder 呈现排队文案。
  ok(Boolean(document.querySelector(".composer-run-strip")?.textContent?.includes(en["composer.queuedStrip"])),
    "queued_followup run strip announces the queued state");
  const input = document.querySelector("textarea.composer__input:not([aria-hidden=true])") as HTMLTextAreaElement;
  eq(input?.getAttribute("placeholder"), en["composer.queuedPlaceholder"], "queued_followup placeholder announces the queued state");
  // 四信号一致（验收1）：turn 真在跑 → 停止按钮在场 + steer 形态。
  ok(stopButton() !== null, "queued_followup keeps the stop button visible (turn is genuinely running)");
  ok(Boolean(document.querySelector(".composer__btn--send.composer__btn--steer")), "queued_followup keeps the steer send form");
  eq(stopButton()?.disabled, false, "queued_followup stop button is enabled");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(calls.cancel, 1, "queued_followup stop click fires onCancel");
  await dispose(root, dom);
}

// ── 任务1015：长工具链「正在执行 <工具>」+ 心跳（无输出期不呈现为静止）──
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced", { phase: "executing" }));
  runtimeStateStore.flush();
  const { root } = await renderComposer({
    running: true,
    tabId: "t1015-tool",
    turnRuntimeState: "running",
    currentToolLabel: "bash",
    lastTurnEventAt: Date.now() - 5000,
  });
  const stripText = document.querySelector(".composer-run-strip")?.textContent ?? "";
  ok(stripText.includes(en["composer.executingTool"].replace("{tool}", "bash")),
    "running strip names the executing tool");
  ok(stripText.includes("last event") && /[0-9]/.test(stripText),
    "running strip shows the last-event heartbeat");
  await dispose(root, dom);
}

// ── 任务1020：心跳单位回归兜底——秒/毫秒混用或超 24h 不得呈现荒谬大数 ──
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced", { phase: "executing" }));
  runtimeStateStore.flush();
  const { root } = await renderComposer({
    running: true,
    tabId: "t1020-epoch-seconds",
    turnRuntimeState: "running",
    currentToolLabel: "bash",
    lastTurnEventAt: Math.floor(Date.now() / 1000), // 模拟 epoch 秒被当毫秒混入（1020 回归形态）
  });
  const stripText = document.querySelector(".composer-run-strip")?.textContent ?? "";
  ok(!/[0-9]{6,}/.test(stripText), "epoch-seconds heartbeat renders no 10^9-scale number");
  ok(stripText.includes("—"), "epoch-seconds heartbeat falls back to the em-dash guard");
  await dispose(root, dom);
}
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced", { phase: "executing" }));
  runtimeStateStore.flush();
  const { root } = await renderComposer({
    running: true,
    tabId: "t1020-stale-day",
    turnRuntimeState: "running",
    currentToolLabel: "bash",
    lastTurnEventAt: Date.now() - 25 * 60 * 60 * 1000, // 超 24h 的陈旧心跳
  });
  const stripText = document.querySelector(".composer-run-strip")?.textContent ?? "";
  ok(!/[0-9]{6,}/.test(stripText), "stale (>24h) heartbeat renders no huge number");
  ok(stripText.includes("—"), "stale (>24h) heartbeat falls back to the em-dash guard");
  await dispose(root, dom);
}

// ── tl1420 档位显形 → tl2567 停止简化：主反馈在按钮本体的状态色阶
// （停止中琥珀 / 状态待确认虚线 / 已终止定格），按钮零文字，hover title/
// 卡片接管全部文案，aria 保留完整状态语义；点击阶梯不再产生任何档位 ──
// ⑦ 停止已受理：首击后按钮零文字（tl1847），stopping 档 class（琥珀，即带
// 停止在途脉冲——不再有「再点一次升级」的 armed 面）+ aria 全文案 + title
// 无阶梯说明（脉冲本体 CSS 动画 jsdom 不可验，这里钉 class 配对）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush(); // 981 二轮：单例 commit 已合批，测试同步断言前显式落地
  const { root } = await renderComposer({ running: true, tabId: "tl1420-l1", stopLevel: 0, stopDeadlineUnix: 0 });
  eq(stopButton()?.classList.contains("composer__btn--stop-stopping"), false, "tl2567 idle keeps the resting look (no tier class)");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(stopButton()?.textContent, "", "tl1847 stopping button is text-free (no 停止中 copy, no compact tag)");
  eq(stopButton()?.querySelector("span"), null, "tl1847 stopping button carries no label span child");
  eq(stopButton()?.getAttribute("aria-label"), en["composer.stopStopping"], "tl2567 stopping aria-label still reads the full state text 停止中… (tl1847: SR unaffected by the de-texting)");
  eq(stopButton()?.getAttribute("title"), en["composer.stopStoppingHint"], "tl2567 stopping hover title reads the no-ladder note (the single-press note lives on idle)");
  eq(stopButton()?.classList.contains("composer__btn--stop-stopping"), true, "tl2567 the click carries the stopping tier class right away");
  eq(stopButton()?.classList.contains("composer__btn--stop-armed"), false, "tl2567 no armed face exists to graduate into (ladder retired)");
  await act(async () => { await new Promise((r) => setTimeout(r, 1100)); });
  eq(stopButton()?.classList.contains("composer__btn--stop-stopping"), true, "tl2567 1.1s after the click the button still reads stopping — no escalation face");
  ok(stopButtonIsTextFree(), "tl1847 stopping button stays text-free");
  await dispose(root, dom);
}

// ⑧ 旧客户端宽限镜像兼容：旧后端的 level-2 宽限（带倒计时截止）在新视图里
// 呈现为普通「停止中」——字段兼容，倒计时面退役，绝不显示 强制停止 · Ns。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const deadline = Math.floor(Date.now() / 1000) + 9;
  const { root } = await renderComposer({ running: true, tabId: "tl1420-l2", stopLevel: 2, stopDeadlineUnix: deadline });
  const btn = stopButton();
  ok(Boolean(btn?.classList.contains("composer__btn--stop-stopping")), "tl2567 a legacy grace mirror renders the amber stopping tier (no grace face)");
  ok(!btn?.classList.contains("composer__btn--stop-grace"), "tl2567 the grace tier class is no longer produced");
  ok(stopButtonIsTextFree(), "tl1847 legacy-mirror button stays text-free");
  eq(btn?.getAttribute("aria-label"), en["composer.stopStopping"], "tl2567 legacy-mirror aria reads 停止中… — no countdown text");
  eq(btn?.getAttribute("title"), en["composer.stopStoppingHint"], "tl2567 legacy-mirror title reads the no-ladder note");
  await act(async () => { await new Promise((r) => setTimeout(r, 1100)); });
  eq(stopButton()?.classList.contains("composer__btn--stop-stopping"), true, "tl2567 the legacy mirror keeps rendering stopping (no per-second aria countdown)");
  await dispose(root, dom);
}

// ⑨ 状态待确认：后端自动收尾已触发（level 3 兼容镜像）而回合未结束——
// 不显示虚假成功（已终止），虚线待确认档 + aria/title 接管待确认语义。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const { root } = await renderComposer({ running: true, tabId: "tl1420-l3", stopLevel: 3, stopDeadlineUnix: 0 });
  const btn = stopButton();
  ok(Boolean(btn?.classList.contains("composer__btn--stop-unconfirmed")), "tl2567 the auto-finalized mirror carries the unconfirmed tier class");
  ok(!btn?.classList.contains("composer__btn--stop-force"), "tl2567 the force tier class is no longer produced (no premature 已终止)");
  eq(btn?.textContent, "", "tl1847 unconfirmed button is text-free (待确认 lives in aria + the hover card)");
  eq(btn?.getAttribute("aria-label"), en["composer.stopUnconfirmed"], "tl2567 unconfirmed aria-label reads 状态待确认 (no fake success)");
  eq(btn?.getAttribute("title"), en["composer.stopUnconfirmedHint"], "tl2567 unconfirmed hover title reads the auto-finalization note");
  await dispose(root, dom);
}

// ⑩ 已终止定格回 idle：turn 终局后按钮短暂定格「已终止」（settle linger），
// 到时回 idle 并卸载；定格期内按钮 inert（没有可停的东西了）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const { root, rerender } = await renderComposer({ running: true, tabId: "tl1420-settle", stopLevel: 1, stopDeadlineUnix: 0 });
  eq(stopButton()?.classList.contains("composer__btn--stop-stopping"), true, "tl2567 settle pre: stop engaged (stopping visible)");
  await act(async () => {
    runtimeStateStore.commit(projection("synced", { running: false, phase: "idle", turnStatus: "completed" }));
    runtimeStateStore.flush();
    await rerender({ running: false });
  });
  const btn = stopButton();
  ok(btn !== null, "tl1420 settled keeps the button mounted during the hold");
  ok(Boolean(btn?.classList.contains("composer__btn--stop-settled")), "tl1420 settled carries the settled tier class");
  eq(btn?.textContent, "", "tl1847 settled button is text-free during the hold");
  eq(btn?.getAttribute("title"), en["composer.stopNormal"], "tl2567 settled hover title carries no click guidance during the hold");
  eq(btn?.disabled, true, "tl1420 settled button is inert (nothing left to stop)");
  await act(async () => { await new Promise((r) => setTimeout(r, 1900)); });
  eq(stopButton(), null, "tl1420 after the linger the button is back to idle and unmounts");
  await dispose(root, dom);
}

// ── tl1582 hover 卡片（tl1847 起为文案唯一完整载体之一）→ tl2567：完整状态
// 文案上既有 Tooltip 载体 ──
// 验收②：hover 悬浮卡片完整显示状态文案+可读性（三行结构、当前态高亮、
// note 说明齐备）；验收③：载体与 hover 体系一致（还是任务1033 的 .tooltip，
// 不新造弹层）。tl1847：按钮本体零文字，卡片 + 原生 title 双通道接管文案。
// tl2567：卡片三行 = 停止中 / 状态待确认 / 已终止，无点击阶梯、无倒计时。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const { root } = await renderComposer({ running: true, tabId: "tl1582-l1-card", stopLevel: 0, stopDeadlineUnix: 0 });
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  const btn = stopButton();
  eq(btn?.textContent, "", "tl1847 stopping button carries no text at all (compact tag gone with tl1847)");
  const trigger = btn?.closest(".tooltip-trigger");
  ok(trigger !== null, "tl1582 stop button sits in the tooltip trigger (carrier unchanged)");
  await act(async () => {
    trigger?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: null }));
    await new Promise((r) => setTimeout(r, 250)); // tooltip show delay is 180ms
    await flushTimers();
  });
  const card = document.querySelector<HTMLElement>(".tooltip");
  ok(card !== null, "tl1582 hovering pops the hover card");
  const cardText = card?.textContent ?? "";
  ok(cardText.includes(en["composer.stopStopping"]), "tl1582 card lists state 1 停止中…");
  ok(cardText.includes(en["composer.stopUnconfirmed"]), "tl2567 card lists state 2 状态待确认");
  ok(cardText.includes(en["composer.stopTerminated"]), "tl1582 card lists state 3 已终止");
  ok(cardText.includes(en["composer.stopNormal"]), "tl2567 card carries the single-press note (no ladder copy)");
  ok(cardText.includes(en["composer.stopUnconfirmedHint"]), "tl2567 card carries the auto-finalization note");
  ok(cardText.includes(en["composer.stopTerminatedNote"]), "tl2567 card carries the settle note");
  const rows = card?.querySelectorAll(".tooltip__stopcard-row");
  eq(rows?.length, 3, "tl1582 card renders exactly three state rows");
  ok(rows?.[0]?.classList.contains("tooltip__stopcard-row--current") === true, "tl1582 stopping hover marks row 1 as current");
  ok(rows?.[1]?.classList.contains("tooltip__stopcard-row--current") === false, "tl1582 stopping hover does not mark the unconfirmed row");
  await dispose(root, dom);
}

// tl2567 待确认态：当前态 = 待确认行，卡片主文案带自动收尾说明（tl1847：
// 按钮零文字，完整语义走卡片与 aria）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const { root } = await renderComposer({ running: true, tabId: "tl1582-unconfirmed-card", stopLevel: 3, stopDeadlineUnix: 0 });
  await act(async () => {
    stopButton()?.closest(".tooltip-trigger")?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: null }));
    await new Promise((r) => setTimeout(r, 250));
    await flushTimers();
  });
  const card = document.querySelector<HTMLElement>(".tooltip");
  ok(card !== null, "tl2567 unconfirmed hover pops the card");
  const rows = card?.querySelectorAll(".tooltip__stopcard-row");
  ok(rows?.[1]?.classList.contains("tooltip__stopcard-row--current") === true, "tl2567 unconfirmed hover marks the pending row as current");
  ok(rows?.[0]?.classList.contains("tooltip__stopcard-row--current") === false, "tl2567 unconfirmed hover does not mark row 1");
  ok((card?.textContent ?? "").includes(en["composer.stopUnconfirmedHint"]), "tl2567 the card shows the auto-finalization note in the pending row");
  ok((card?.textContent ?? "").includes(en["composer.stopUnconfirmed"]), "tl2567 the card names the pending state");
  await dispose(root, dom);
}

// tl1582 unknown 态不回归（任务510 契约）：tooltip 仍是「状态未知」提示，
// 不出三段档位卡片。tabId 必须用 projection 工厂写死的 "t510-stop"，
// session 对上号 unknown 才会生效（与块②同键）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("unknown"));
  runtimeStateStore.flush();
  const { root } = await renderComposer({ running: true, tabId: "t510-stop" });
  eq(stopButton()?.getAttribute("aria-label"), en["composer.stopUnknownState"], "tl1582 unknown pre: aria already reads the degraded state");
  await act(async () => {
    stopButton()?.closest(".tooltip-trigger")?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: null }));
    await new Promise((r) => setTimeout(r, 250));
    await flushTimers();
  });
  const card = document.querySelector<HTMLElement>(".tooltip");
  eq(card?.textContent, en["composer.stopUnknownState"], "tl1582 unknown tooltip stays the state-unknown hint (no tier card)");
  await dispose(root, dom);
}

// tl1847 CSS 防线 → tl2567（上限+新增即红）：按钮零文字后，状态可区分性完
// 全压在色阶/动画上——这里把守 ① 72px 物理上限（残留回归守卫）② 状态色值
// （--stop-tier-pct 阶梯；退役档位的规则保留防回滚，值不动）③ 停止在途脉冲
// 动画 ④ 待确认虚线面 ⑤ 主题包守卫规则 ⑥ 去文字死规则不复活
// （.composer__stop-label / .composer__stop-countdown 一旦回来即红）。
// compact 文案预算仍由 stop-button.test.ts 的字符断言把守（键保留防回滚）。
{
  const css = readFileSync(
    resolve(dirname(fileURLToPath(import.meta.url)), "..", "styles.css"),
    "utf8",
  );
  const stopBlock = /\.composer__btn--stop \{[^}]*\}/.exec(css);
  ok(stopBlock !== null, "tl1582 the .composer__btn--stop block exists in styles.css");
  ok(stopBlock?.[0].includes("max-width: 72px") === true, "tl1847 stop button keeps the 72px physical cap (regression guard)");
  // 状态色阶（tl1420 色阶 → tl2567 状态阶，动一档即红）：
  // 停止中琥珀 16% → 待确认 24%（定格 26%）；退役档位（grace 34% / force
  // 48%）的规则保留防回滚，值不变。
  const tierPct = (cls: string): string | null =>
    new RegExp(`\\.composer__btn--stop-${cls} \\{[^}]*--stop-tier-pct: ([^;]+);`).exec(css)?.[1] ?? null;
  eq(tierPct("stopping"), "16%", "tl2567 stopping keeps the amber 16% step");
  eq(tierPct("unconfirmed"), "24%", "tl2567 the unconfirmed tier keeps its 24% pending tone");
  eq(tierPct("grace"), "34%", "tl2567 the retired grace tier rule stays unchanged (rollback guard)");
  eq(tierPct("force"), "48%", "tl2567 the retired force tier rule stays unchanged (rollback guard)");
  eq(tierPct("settled"), "26%", "tl2567 settled keeps its 26% hold tone");
  // 待确认虚线面（tl2567 的「状态待确认」视觉本体，撤掉即红）。
  ok(/\.composer__btn--stop-unconfirmed \{[^}]*border-style: dashed;/.test(css), "tl2567 the unconfirmed tier is dashed (状态待确认 affordance)");
  // 停止在途脉冲动画（无文字后的「停止中」信号本体；armed 规则保留防回滚）。
  ok(/@keyframes composer-stop-pulse \{/.test(css), "tl1847 the stop pulse keyframes exist (engaged signal without text)");
  ok(/\.composer__btn--stop-armed,\s*\.composer__btn--stop-stopping \{\s*animation: composer-stop-pulse/.test(css), "tl2567 the stopping class drives the pulse animation (armed stays for rollback)");
  // 主题包场景下三档色阶不被压平（守卫规则仍引用档位变量）。
  ok(css.includes('.composer__btn--stop[class*="composer__btn--stop-"]') && css.includes("var(--stop-tier-color"), "tl1847 the theme-pack guard still re-applies the tier hue");
  // 死规则不复活：去文字后标签 span 的 CSS 一旦回来即红（防静默回滚）。
  ok(!css.includes(".composer__stop-label"), "tl1847 the dead .composer__stop-label rule stays removed");
  ok(!css.includes(".composer__stop-countdown"), "tl1847 the dead .composer__stop-countdown rule stays removed");
}

// ── tl1931 档①：停止请求送达失败可见化（warn toast + 结算门释放）──
// 契约：onCancel 拒绝或永不落定（桥随被停回合一起楔死）时，此前
// cancelSettling 永不清、停止出口永久禁用且零反馈；现在一次 warn toast +
// 门释放（重试仍走同一条幂等停止入口，tl2567：无升级阶梯）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  let cancelCalls = 0;
  const { root } = await renderComposer({
    running: true,
    tabId: "tl1931-delivery-reject",
    onCancel: async () => {
      cancelCalls += 1;
      throw new Error("bridge wedged");
    },
  });
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(cancelCalls, 1, "tl1931 t1 reject pre: the first stop press went out");
  const deliveryToast = [...document.querySelectorAll(".toast--warn .toast__text")]
    .map((node) => node.textContent ?? "")
    .find((text) => text === en["composer.stopDeliveryFailed"]);
  ok(deliveryToast !== undefined, "tl1931 t1 a rejected stop delivery surfaces the warn toast");
  eq(stopButton()?.disabled, false, "tl1931 t1 the settling gate releases after a failed delivery (exit stays usable)");
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(cancelCalls, 2, "tl1931 t1 the stop exit accepts a retry press after the failure");
  await dispose(root, dom);
}
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const { root } = await renderComposer({
    running: true,
    tabId: "tl1931-delivery-hang",
    stopDeliveryTimeoutMs: 50,
    onCancel: () => new Promise(() => {}), // never settles — the wedged-bridge shape
  });
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  const hangToast = [...document.querySelectorAll(".toast--warn .toast__text")]
    .map((node) => node.textContent ?? "")
    .find((text) => text === en["composer.stopDeliveryFailed"]);
  ok(hangToast === undefined, "tl1931 t1 hang pre: no toast before the bound elapses");
  await act(async () => { await new Promise((r) => setTimeout(r, 90)); });
  const hangToastAfter = [...document.querySelectorAll(".toast--warn .toast__text")]
    .map((node) => node.textContent ?? "")
    .find((text) => text === en["composer.stopDeliveryFailed"]);
  ok(hangToastAfter !== undefined, "tl1931 t1 an unsettled delivery reports the failure at the bound (无界等待禁止)");
  eq(stopButton()?.disabled, false, "tl1931 t1 the stop exit releases even though the promise never settles");
  await dispose(root, dom);
}

// tl1931 档①b：useController.cancelTab 内部 catch 并返回 { failed: true, error }
// （而非 reject）时，Composer 同样弹出可见 toast（不会因 Promise resolve 而静默）。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const { root } = await renderComposer({
    running: true,
    tabId: "tl1931-delivery-outcome-failed",
    onCancel: async () => ({
      discardedItemIds: [],
      failed: true,
      error: "Cancel failed: another process owns the turn",
    }),
  });
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  const outcomeToast = [...document.querySelectorAll(".toast--warn .toast__text")]
    .map((node) => node.textContent ?? "")
    .find((text) => text.includes("another process owns the turn"));
  ok(outcomeToast !== undefined, "tl1931 t1 outcome.failed surfaces the localized controller error via warn toast");
  eq(stopButton()?.disabled, false, "tl1931 t1 outcome.failed releases the settling gate");
  await dispose(root, dom);
}

// tl1931 档①c → tl2567：升级停止路由已退役。停止在途时重复点击走同一条
// 幂等入口（handleCancel → onCancel），无第二类请求、无升级 toast。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const requests: string[] = [];
  const { root } = await renderComposer({
    running: true,
    tabId: "tl2567-repeat-stop",
    turnId: "turn-repeat-target",
    stopLevel: 2,
    stopDeadlineUnix: Math.floor(Date.now() / 1000) + 12,
    onCancel: async (_, id) => { requests.push(`stop:${id ?? "session"}`); return { discardedItemIds: [] }; },
  });
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  await act(async () => {
    stopButton()?.click();
    await flushTimers();
  });
  eq(requests.join(), "stop:turn-repeat-target,stop:turn-repeat-target",
    "tl2567 repeat presses ride the same idempotent stop entry (escalate route retired)");
  eq(stopButton()?.disabled, false, "tl2567 the button stays clickable through the stop window");
  await dispose(root, dom);
}

// ── tl2567：本地确认上限（镜像推送被楔死时按钮不得永远「停止中」，也不得
// 假装成功）── 契约：停止超过 unconfirmedEnvelopeMs（测试收缩；生产 31s =
// 后端 30s 自动收尾期限+1s 余量）且真实状态未确认 → 视图读「状态待确认」
// （虚线待确认档）+ 一次性 warn toast；文案不引导连点。
{
  const dom = installDom();
  runtimeStateStore.commit(projection("synced"));
  runtimeStateStore.flush();
  const { root } = await renderComposer({
    running: true,
    tabId: "tl2567-unconfirmed-bound",
    stopLevel: 0,
    stopDeadlineUnix: 0,
    unconfirmedEnvelopeMs: 1400,
  });
  // Drive the interval installed by the press. A real 1150ms sleep can resume
  // past 1400ms on a busy machine and skip the state entirely.
  const realNow = Date.now;
  const realInterval = window.setInterval;
  const start = realNow();
  let elapsed = 0;
  let tick: (() => void) | undefined;
  Date.now = () => start + elapsed;
  window.setInterval = ((handler: TimerHandler, ms?: number) => {
    if (ms === 500 && typeof handler === "function") tick = handler as () => void;
    return realInterval(handler, ms);
  }) as typeof window.setInterval;
  const at = async (ms: number) => {
    if (!tick) throw new Error("missing stop interval");
    elapsed = ms;
    await act(async () => { tick?.(); });
  };
  const toastCount = () => [...document.querySelectorAll(".toast--warn .toast__text")]
    .filter((node) => node.textContent === en["composer.stopUnconfirmedNotice"]).length;
  try {
    await act(async () => { stopButton()?.click(); });
    await at(1150);
    ok(Boolean(stopButton()?.classList.contains("composer__btn--stop-stopping")), "tl2567 pre: stopping 1.15s after the press (still within the 1.4s bound)");
    eq(toastCount(), 0, "tl2567 no unconfirmed toast within the bound");
    await at(1399);
    ok(Boolean(stopButton()?.classList.contains("composer__btn--stop-stopping")), "tl2567 still stopping 1ms before the bound");
    eq(toastCount(), 0, "tl2567 no premature unconfirmed at 1399ms");
    await at(1400);
    ok(Boolean(stopButton()?.classList.contains("composer__btn--stop-unconfirmed")), "tl2567 状态待确认 at the exact bound");
    eq(toastCount(), 1, "tl2567 warns at the exact bound");
    await at(2100);
    ok(Boolean(stopButton()?.classList.contains("composer__btn--stop-unconfirmed")), "tl2567 past the bound with a silent mirror the view reads 状态待确认 (无界「停止中」与虚假成功都禁止)");
    eq(toastCount(), 1, "tl2567 the confirmation bound announces itself exactly once per engagement");
    eq(stopButton()?.getAttribute("aria-label"), en["composer.stopUnconfirmed"], "tl2567 the unconfirmed aria names the pending state");
  } finally {
    Date.now = realNow;
    window.setInterval = realInterval;
    await dispose(root, dom);
  }
}

process.stdout.write(`\ncomposer stop unknown: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
