// Run: tsx src/__tests__/tl2150-imsource-edit-pencil.test.tsx
// tl2150 #9（tl2129 盘点）：imSource/merged 卡编辑铅笔的**用户路径实测**。
// 报告存疑点：msg-meta 铅笔对所有 UserMessage 分支出（Message.tsx），但
// imSource 投递文本的 submit 侧结构（[[reasonix-im]] 信封 / [跨会话消息]
// 路由头）无专门分支——编辑后重发的是剥壳正文还是原始信封未验证。
//
// 本测试走完整用户路径（渲染→点铅笔→改文本→发送→捕获 onEdit payload）：
//   ① collab 卡（[跨会话消息] 路由头 + 正文 + --- 元数据尾）→ 重发=剥壳正文
//     （路由头不随行），元数据尾与卡体显示/复制同一 payload（758 一致性）；
//   ② [[reasonix-im]] 信封卡 → 重发=剥壳正文（信封不随行）；
//   ③ merged 卡（[合并消息 ×N]）→ 重发=编辑后合并全文（再渲染仍走合并卡）；
//   ④ 无 turn（checkpoint 未落）时铅笔诚实禁用（editDisabled 门）。
//
// harness 注记（task181 同款教训的根因补全）：react-dom 的
// isInputEventSupported 在模块加载时按当时的 window 判定——静态 import 时
// jsdom window 尚未安装，恒走需要 focus 追踪的 polyfill，合成 input 事件到
// 不了 onChange。故本文件先 installDom() 再**动态 import** react-dom/react
// （channel-chat-panel.test.tsx 同款次序），textarea 打字才真正进 React 状态。

import { JSDOM } from "jsdom";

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

function flushTimers(ms = 0): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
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
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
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

// DOM 先装、react-dom 后载（isInputEventSupported 判定依赖，见文件头注记）。
installDom();
// jsx=react-jsx（自动 runtime，tsconfig.json）——无需绑定 React 命名空间；
// 动态 import 仅为取 act 与按序加载 react-dom。
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { UserMessage } = await import("../components/Message");
const { LocaleProvider } = await import("../lib/i18n");

type EditCall = { turn: number; displayText: string; submitText?: string };

// 铅笔 = msg-meta 行里非复制的那颗 msg-meta__btn（CopyButton 带 msg-meta__copy）。
function pencil(): HTMLButtonElement | null {
  return document.querySelector(".msg-meta__btn:not(.msg-meta__copy)");
}
function editInput(): HTMLTextAreaElement | null {
  return document.querySelector(".msg-edit__input");
}

// React 19 + jsdom：受控 textarea 必须走原型原生 setter 绕过 value tracker。
function setNativeValue(el: HTMLTextAreaElement, value: string): void {
  const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, "value")!.set!;
  setter.call(el, value);
  el.dispatchEvent(new window.Event("input", { bubbles: true }));
}

async function main() {
  // 三个真实投递形态的 fixture（与 Go 侧 stamping / 前端解析器对齐）。
  const collabDeliveryText = [
    "[跨会话消息] 来自 contact_id=sc_alice → 发至 contact_id=sc_bob，发送于 2026-12-09T10:00:00+08:00 周三",
    "",
    "帮忙核对 644 的验收矩阵",
    "",
    "---",
    "会话线程：threadId=th_1",
    "回复方式：完成后用 talk_to_session 回信到 contact_id=sc_alice，hop 传 2。",
  ].join("\n");
  const imEnvelopeText = [
    "[[reasonix-im]]",
    "provider=lark",
    "sender=u_bob",
    "chat=ocs_dev",
    "[[/reasonix-im]]",
    "部署已完成，请验收",
  ].join("\n");
  const mergedDeliveryText = [
    "[合并消息 ×2]",
    "",
    "── 合并自 inbox 条目 1 ──",
    "第一条正文",
    "",
    "── 合并自 inbox 条目 2 ──",
    "第二条正文",
  ].join("\n");

  const dom = (globalThis.window as unknown as JSDOM["window"] & { close(): void });

  /** 单案渲染：新 root（React 19 unmount 后容器不可复用 root）+ 捕获 onEdit。 */
  function renderCase(text: string, turn?: number): { calls: EditCall[]; root: ReturnType<typeof createRoot> } {
    const rootEl = document.getElementById("root")!;
    rootEl.innerHTML = "";
    const calls: EditCall[] = [];
    const onEdit = async (turnNum: number, displayText: string, submitText?: string) => {
      calls.push({ turn: turnNum, displayText, submitText });
      return true;
    };
    const root = createRoot(rootEl);
    act(() => {
      root.render(<LocaleProvider><UserMessage text={text} turn={turn} onEdit={onEdit} /></LocaleProvider>);
    });
    return { calls, root };
  }

  /** 用户路径：点铅笔 → 读种子 → 打字 → 点发送 → flush。 */
  async function walkEdit(nextText: string): Promise<string | undefined> {
    const pencilBtn = pencil();
    ok(Boolean(pencilBtn), "pencil renders for this face");
    if (!pencilBtn) return undefined;
    await act(async () => {
      pencilBtn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
      await flushTimers();
    });
    const input = editInput();
    ok(Boolean(input), "edit form opens with the textarea");
    const seed = input?.value;
    if (!input) return seed;
    setNativeValue(input, nextText);
    await act(async () => { await flushTimers(); });
    const sendBtn = document.querySelector<HTMLButtonElement>(".msg-edit__btn--primary");
    ok(Boolean(sendBtn), "send button renders");
    await act(async () => {
      sendBtn?.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
      await flushTimers();
    });
    return seed;
  }

  // ① collab 卡：铅笔可见 → 种子=卡体（路由头已剥）→ 重发=编辑后正文（头不随行）。
  {
    const collabCardBody = collabDeliveryText.slice(collabDeliveryText.indexOf("\n") + 1).replace(/^\n/, "");
    const edited = collabCardBody.replace("帮忙核对", "请重点核对");
    const { calls, root } = renderCase(collabDeliveryText, 4);
    const seed = await walkEdit(edited);
    eq(seed, collabCardBody, "collab card edit seed = card body (routing header stripped)");
    ok(!editInput(), "edit form closes after a successful submit");
    eq(calls.length, 1, "one edit submission");
    eq(calls[0]?.turn, 4, "edit carries the row turn");
    eq(calls[0]?.displayText, edited, "replayed display = edited card body");
    eq(calls[0]?.submitText, edited, "replayed submit = edited body — routing header never rides");
    ok(!String(calls[0]?.submitText).includes("[跨会话消息]"), "replayed submit contains no [跨会话消息] header");
    await act(async () => { root.unmount(); await flushTimers(); });
  }

  // ② [[reasonix-im]] 信封卡：种子=信封外正文；重发=剥壳正文（信封不随行）。
  {
    const imBody = "部署已完成，请验收";
    const edited = "部署已完成，验收矩阵见 644 文档";
    const { calls, root } = renderCase(imEnvelopeText, 2);
    const seed = await walkEdit(edited);
    eq(seed, imBody, "envelope card edit seed = bare body (envelope stripped)");
    eq(calls.length, 1, "one edit submission");
    eq(calls[0]?.submitText, edited, "replayed submit = bare edited body — envelope never rides");
    ok(!String(calls[0]?.submitText).includes("[[reasonix-im]]"), "replayed submit contains no envelope");
    await act(async () => { root.unmount(); await flushTimers(); });
  }

  // ③ merged 卡：种子=合并全文；重发=编辑后全文（再渲染仍走合并卡形态）。
  {
    const edited = mergedDeliveryText.replace("第二条正文", "第二条正文（已修正）");
    const { calls, root } = renderCase(mergedDeliveryText, 6);
    const seed = await walkEdit(edited);
    eq(seed, mergedDeliveryText, "merged card edit seed = full merged text (no imSource parse)");
    eq(calls.length, 1, "one edit submission");
    eq(calls[0]?.submitText, edited, "replayed submit = edited merged text");
    ok(String(calls[0]?.submitText).startsWith("[合并消息 ×2]"), "replayed submit stays merged-shaped (re-renders as merged card)");
    await act(async () => { root.unmount(); await flushTimers(); });
  }

  // ④ 诚实门：无 turn（checkpoint 未落）时铅笔禁用——imSource 行到达首刻的真实形态。
  {
    const { root } = renderCase(imEnvelopeText);
    ok(Boolean(pencil()), "pencil still renders without a turn");
    eq(pencil()?.disabled, true, "pencil is honestly disabled without a turn (no rewind target)");
    await act(async () => { root.unmount(); await flushTimers(); });
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
  dom.close();
}

void main();
