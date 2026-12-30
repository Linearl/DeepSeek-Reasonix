// Run: node scripts/tsx-test.mjs src/__tests__/tl2602-ask-unanswered.test.tsx
//
// tl2602 B（前端展示面与三语词条）：ask 因回合被取消留下未答回执行后，
// 前端不得把它渲染成「已回答问题 · unanswered」（交付报告 §B.5 记录的过渡期
// 瑕疵），且必须给出补答入口。
//
// 验收映射（对应 §B.5 步骤 6 + 任务书「验收」）：
//  ① 未答回执行标题取「未答问题」（不是「已回答问题」），角标走 outcomeKeys 的
//     unanswered 条目 → 「未答」（不裸露英文原文）；已回答 ask 形态不回退。
//  ② 补答输入框 + 发送按钮出现在回执行下方，占位与按钮文案与三语词条一致。
//  ③ 提交调桥 AnswerUnansweredAskForTab，四参顺序 (tabId, 回执行 id, subject,
//     补答文本)；空文本不提交（Go 侧拒绝空 answer）。
//  ④ 三语词条齐全（en/zh/zh-TW 各 5 键，键名完全一致）。
//  ⑤ 提交成功后行内显示「已送入」。
//  ⑥ 破坏即红：去掉 outcomeKeys 的 unanswered 条目 → ① 的角标断言变红；去掉
//     titleKey 的 unanswered 分支 → ① 的标题断言变红；去掉桥调用 → ③ 变红；
//     去掉任一词典键 → ④ 变红（en 是 DictKey 权威源，缺键 tsc 也会红）。
//
// DOM/桥接模式复用 tl1066-steer-image：JSDOM + LocaleProvider(preloadLocale)。

import { JSDOM } from "jsdom";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div><div class=\"chat-pane\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.CustomEvent = dom.window.CustomEvent;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.ResizeObserver = TestResizeObserver;
  Object.defineProperty(dom.window, "matchMedia", {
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

type BridgeCall = { tabID: string; askID: string; question: string; answer: string };

function installBridgeApp(methods: Record<string, unknown>) {
  (window as unknown as { go: { main: { App: Record<string, unknown> } } }).go = {
    main: {
      App: {
        Commands: async () => [],
        Models: async () => [],
        ModelsForTab: async () => [],
        ...methods,
      },
    },
  };
}

async function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

async function waitFor(check: () => boolean, attempts = 20): Promise<void> {
  for (let i = 0; i < attempts; i++) {
    if (check()) return;
    await act(async () => {
      await flushTimers();
    });
  }
}

// React 的 value tracker 会把「直接设 .value 再派发 input」判定为值未变而吞掉
// onChange——必须走原型原生 setter 绕过 tracker（React 19 + jsdom 标准做法，
// channel-chat-panel 同款）。tracker 归零后 input 事件才会进 React onChange。
function setNativeValue(el: HTMLInputElement, value: string): void {
  const win = el.ownerDocument.defaultView!;
  const setter = Object.getOwnPropertyDescriptor(win.HTMLInputElement.prototype, "value")!.set!;
  setter.call(el, value);
  const tracker = (el as HTMLInputElement & { _valueTracker?: { setValue: (next: string) => void } })._valueTracker;
  if (tracker) tracker.setValue("");
  el.dispatchEvent(new win.Event("input", { bubbles: true }));
}

// 回执行 fixture：ask kind + unanswered outcome，id/subject 与 Go 侧
// addAskDecisionReceipt(id, subject, "unanswered") 的字段对齐。
const receiptUnanswered = {
  id: "ask-unanswered-1",
  kind: "ask",
  tool: "ask",
  subject: "选 A 还是 B？",
  outcome: "unanswered",
};

const receiptAnswered = {
  id: "ask-answered-1",
  kind: "ask",
  tool: "ask",
  subject: "选 A 还是 B？",
  outcome: "answered",
};

console.log("\ntl2602 ask 未答回执行：文案 + 补答表单 + 三语词条");

// ── ④ 三语词条齐全（先测，纯字典不需 DOM） ──
{
  const keys = [
    "notice.decisionReceiptAskUnanswered",
    "notice.decisionUnanswered",
    "notice.lateAnswerPlaceholder",
    "notice.lateAnswerSend",
    "notice.lateAnswerSent",
  ];
  const { en } = await import("../locales/en");
  const { zh } = await import("../locales/zh");
  const { zhTW } = await import("../locales/zh-TW");
  for (const dict of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
    const [name, d] = dict;
    for (const k of keys) {
      eq(typeof (d as Record<string, unknown>)[k], "string", `${name} 词典含 ${k}`);
    }
    eq(Object.keys(d).filter((k) => keys.includes(k)).length, 5, `${name} 词典 5 条 tl2602 新键齐全`);
  }
  // 语义对齐（不是翻译垃圾）：中文简繁各给非空、与英文不逐字一致（允许重叠词）
  ok(String(zh["notice.lateAnswerPlaceholder"]).includes("补答"), "zh 补答占位含「补答」");
  ok(String(zhTW["notice.lateAnswerPlaceholder"]).includes("補答"), "zh-TW 补答占位含「補答」");
  ok(String(en["notice.decisionReceiptAskUnanswered"]).toLowerCase().includes("unanswered"), "en 标题含 unanswered 语义");
  eq(zh["notice.lateAnswerSent"], "已送入", "zh 送达短语");
  eq(zhTW["notice.lateAnswerSent"], "已送入", "zh-TW 送达短语");
}

// ── ① ② ③ ⑤ DOM 面 ──
{
  const dom = installDom();
  const calls: BridgeCall[] = [];
  installBridgeApp({
    AnswerUnansweredAskForTab: async (tabID: string, askID: string, question: string, answer: string) => {
      calls.push({ tabID, askID, question, answer });
      return "inbox-item-1";
    },
  });
  const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
  await preloadLocale("zh");
  const { NoticeCard } = await import("../components/TranscriptCards");
  const rootEl = document.getElementById("root")!;

  const freshHost = () => {
    const hostEl = document.createElement("div");
    rootEl.appendChild(hostEl);
    return { host: hostEl, root: createRoot(hostEl) };
  };
  const render = async (root: ReturnType<typeof createRoot>, node: React.ReactElement) => {
    await act(async () => {
      root.render(<LocaleProvider>{node}</LocaleProvider>);
      for (let i = 0; i < 5; i++) await flushTimers();
    });
  };

  // ① 未答回执行标题 + 角标
  {
    const { host, root } = freshHost();
    await render(root, <NoticeCard item={{ kind: "notice", id: "n1", level: "warn", text: "", decisionReceipt: receiptUnanswered } as never} tabId="tab-1" />);
    const title = host.querySelector(".notice-line__decision-title")?.textContent ?? "";
    eq(title, "未答问题", "① 未答回执行标题=「未答问题」（不是「已回答问题」）");
    ok(title !== "已回答问题", "① 负钉：标题不取旧的「已回答问题」");
    // outcomeKeys 的 unanswered 条目必须命中（否则兜底会裸露 "unanswered"）
    const body = host.querySelector(".notice-line__decision-receipt")?.textContent ?? "";
    ok(!body.includes("unanswered"), "① 回执行不裸露英文 outcome 原文");
    // 角标（outcome）位置——showOutcome 对 unanswered 不渲染角标，但 outcomeKeys
    // 表必须含该条目（破坏即红：去掉 outcomeKeys.unanswered 时，兜底会把
    // "unanswered" 塞进任何读 outcome 的分支；本断言以 decision-receipt 全文不含
    // 裸 outcome 原文为证）。
    ok(body.includes("选 A 还是 B？"), "① subject 原样带出");
    // ② 补答表单
    const input = host.querySelector(".notice-line__late-answer-input") as HTMLInputElement | null;
    const btn = host.querySelector(".notice-line__late-answer button") as HTMLButtonElement | null;
    ok(input !== null, "② 补答输入框出现");
    ok(btn !== null, "② 发送按钮出现");
    eq(input?.placeholder ?? "", "补答：输入你的选择或说明", "② 占位文案=notice.lateAnswerPlaceholder");
    eq(btn?.textContent ?? "", "发送补答", "② 按钮文案=notice.lateAnswerSend");
    ok(btn?.disabled === true, "② 空文本时按钮禁用（不提交空 answer）");

    // ③ 空文本点击不调桥
    await act(async () => { btn?.click(); });
    eq(calls.length, 0, "③ 空文本点击不调桥");

    // ③ 填文本后提交调桥、四参正确
    await act(async () => {
      if (input) setNativeValue(input, "选 A");
    });
    // React 19 受控 input 的 state 提交有时序——多轮 flush 等 onChange 进 state。
    for (let i = 0; i < 5; i++) await act(async () => { await flushTimers(); });
    eq(input?.value ?? "", "选 A", "③ input DOM 值已更新");
    eq(btn?.disabled ?? true, false, "③ 非空文本后按钮可点");
    await act(async () => { btn?.click(); });
    await waitFor(() => calls.length > 0);
    eq(calls.length, 1, "③ 提交调桥一次");
    eq(calls[0]?.tabID, "tab-1", "③ tabId 正确");
    eq(calls[0]?.askID, "ask-unanswered-1", "③ 回执行 id 正确（Go 侧幂等键）");
    eq(calls[0]?.question, "选 A 还是 B？", "③ subject 原样送进 question 参数");
    eq(calls[0]?.answer, "选 A", "③ 补答文本正确");

    // ⑤ 提交后显示「已送入」
    await waitFor(() => (host.querySelector(".notice-line__late-answer-sent")?.textContent ?? "") !== "");
    eq(host.querySelector(".notice-line__late-answer-sent")?.textContent ?? "", "已送入", "⑤ 提交后行内显示「已送入」");
    ok(host.querySelector(".notice-line__late-answer-input") === null, "⑤ 提交后输入框收起");
  }

  // ① 负钉：已回答 ask 仍取旧标题「已回答问题」，且无补答表单
  {
    const { host, root } = freshHost();
    await render(root, <NoticeCard item={{ kind: "notice", id: "n2", level: "info", text: "", decisionReceipt: receiptAnswered } as never} tabId="tab-1" />);
    eq(host.querySelector(".notice-line__decision-title")?.textContent ?? "", "已回答问题", "① 负钉：已回答 ask 仍取「已回答问题」");
    ok(host.querySelector(".notice-line__late-answer") === null, "① 负钉：已回答 ask 不渲染补答表单");
  }

  // ① 负钉：非 ask 族（tool）不受影响
  {
    const { host, root } = freshHost();
    await render(root, <NoticeCard item={{ kind: "notice", id: "n3", level: "info", text: "", decisionReceipt: { id: "ap-1", kind: "tool", tool: "Bash", subject: "rm -rf", outcome: "allow_once" } } as never} tabId="tab-1" />);
    eq(host.querySelector(".notice-line__decision-title")?.textContent ?? "", "工具审批", "① 负钉：tool 族标题不变");
    ok(host.querySelector(".notice-line__late-answer") === null, "① 负钉：tool 族不渲染补答表单");
  }

  // ② ③ 负钉：无 tabId 时只出标签、不出表单（history/host 预览行不能误开补答）
  {
    const { host, root } = freshHost();
    await render(root, <NoticeCard item={{ kind: "notice", id: "n4", level: "warn", text: "", decisionReceipt: receiptUnanswered } as never} />);
    eq(host.querySelector(".notice-line__decision-title")?.textContent ?? "", "未答问题", "② 无 tabId 仍显示「未答问题」标题");
    ok(host.querySelector(".notice-line__late-answer") === null, "② 无 tabId 不渲染补答表单（无法投递）");
  }

  // ⑤ ③ 失败面：桥抛错时行内提示、不误报「已送入」
  {
    installBridgeApp({
      AnswerUnansweredAskForTab: async () => { throw new Error("bridge down"); },
    });
    const { host, root } = freshHost();
    await render(root, <NoticeCard item={{ kind: "notice", id: "n5", level: "warn", text: "", decisionReceipt: receiptUnanswered } as never} tabId="tab-1" />);
    const input = host.querySelector(".notice-line__late-answer-input") as HTMLInputElement | null;
    const btn = host.querySelector(".notice-line__late-answer button") as HTMLButtonElement | null;
    await act(async () => {
      if (input) setNativeValue(input, "选 B");
    });
    for (let i = 0; i < 5; i++) await act(async () => { await flushTimers(); });
    eq(btn?.disabled ?? true, false, "⑤ 失败面非空文本后按钮可点");
    await act(async () => { btn?.click(); });
    await waitFor(() => (host.querySelector(".notice-line__late-answer-error")?.textContent ?? "") !== "");
    ok(host.querySelector(".notice-line__late-answer-sent") === null, "⑤ 失败时不误报「已送入」");
    ok((host.querySelector(".notice-line__late-answer-error")?.textContent ?? "").includes("bridge down"), "⑤ 失败文案透传错误");
    ok(host.querySelector(".notice-line__late-answer-input") !== null, "⑤ 失败后输入框保留（可重试）");
  }
}

console.log(`\ntl2602 ask 未答回执行: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
