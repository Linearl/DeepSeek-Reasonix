// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2679-guidance-queue.test.tsx
//
// tl2679：RX 引导队列语义与可见性——方案 A 恢复排队显示（用户 20270102 17:35
// 拍板，含两条语义补充）。
//
// 根因：busy 中「加入队列」实际走 enqueueInboxGuidanceForActiveTurn（steer
// fence → EnqueueInboxSteerForTurn），条目即刻被当轮消费注入——队列 shelf
// 恒空，文案（「加入队列」）与行为（立即注入）错位。
//
// 方案 A 改动：
//   ① busy 提交默认走 durable followup 真排队（enqueueInboxGuidance 无
//      steer）→ 条目留在 ComposerGuidanceShelf（带时间戳行，行内编辑/丢弃/
//      排序/多选批量可用），正文不立即出现；
//   ② 轮空闲后由既有轮末泵派发（internal/control/inbox_dispatch.go 的
//      dispatchInboxOnce → maybeMergeInboxDispatchGroup，task 221 合并组/
//      tl2413 机制复用，多条排队合并注入）→ 注入后快照出队；
//   ③ 「插入当前轮」独立控件（.composer__btn--steer-now）= tl2485 r2 当轮
//      steer 即时注入（onSteer 既有路径，语义不动），不进队列；
//   ④ 三语文案 composer.steerNow 新增，composer.steer 死 key（旧「Enter=
//      追加当前任务」错位语义）清除。
//
// 验收对照（任务书验收 1-5）：
//   A1 → 验收1 busy 排队：shelf 条目出现 + 正文不立即出现（无 transcript
//        气泡、onSend 未调、EnqueueInboxSteerForTurn 未调）
//   A2 → 验收2 连续 N 条：shelf N 条全在（逐条可见/可编辑/可丢弃/带时间戳）
//   A3 → 验收3（前端面）轮空闲出队：快照清空后 shelf 同步清空。合并注入的
//        「注入次数 ≤ 条目数、内容全覆盖、顺序可断言」由后端泵定向测试钉
//        （internal/control drain merge / durable FIFO 套件，本任务实跑
//        见实施报告），前端只断言出队可见性——泵本体语义本任务不动
//        （任务书 non-goals）。
//   A4 → 验收4 「插入当前轮」：onSteer 恰一次、不进队列（followup 零调用、
//        shelf 零条目）、输入框清空
//   A5 → 验收5 不丢不重：失败保稿（草稿原样保留可重试）+ 短窗 dedup（同文
//        双提交恰好入队一次、shelf 不重复）
//   A6 → 源码形态钉：busy 分支不再绑定当轮 steer；tl2485 r2 逃生门分支保留
//        （remote-project-tree 正则依赖的字面形态不动）
//   A7 → 验收6 文案：三语 steerNow 在、旧死 key composer.steer 清除

import { installDom, installBridgeApp, renderComposer } from "./composerInboxHarness";
import { act } from "react";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { resetInboxDedup } from "../lib/inboxDedup";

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

const flushTimers = () => new Promise<void>((resolve) => setTimeout(resolve, 0));
const settle = async () => {
  for (let i = 0; i < 2; i += 1) await new Promise<void>((resolve) => setTimeout(resolve, 20));
};
// 运行中 durable 链经动态 import（tsx 首编译有延迟），回执落地需轮询等待。
async function waitFor(condition: () => boolean, label: string, timeoutMs = 4000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (!condition()) {
    if (Date.now() > deadline) throw new Error(`waitFor timeout: ${label}`);
    await new Promise<void>((resolve) => setTimeout(resolve, 20));
  }
}

function setNativeValue(ta: HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, "value")?.set;
  if (!setter) throw new Error("native textarea value setter unavailable");
  setter.call(ta, value);
}

async function typeText(ta: HTMLTextAreaElement, value: string) {
  await act(async () => {
    ta.focus();
    setNativeValue(ta, value);
    ta.setSelectionRange(value.length, value.length);
    ta.dispatchEvent(new window.InputEvent("input", { bubbles: true, data: value, inputType: "insertText", isComposing: false }));
    ta.dispatchEvent(new window.Event("change", { bubbles: true }));
    ta.dispatchEvent(new window.KeyboardEvent("keyup", { key: "x", bubbles: true }));
    await flushTimers();
    await settle();
  });
}

function composerInput(): HTMLTextAreaElement {
  const ta = document.querySelector("textarea.composer__input:not([aria-hidden=true])");
  if (!(ta instanceof HTMLTextAreaElement)) throw new Error("composer textarea missing");
  return ta;
}

async function clickSend() {
  await act(async () => {
    (document.querySelector(".composer__btn--send") as HTMLButtonElement).click();
    await flushTimers();
    await settle();
  });
}

async function clickSteerNow() {
  await act(async () => {
    const btn = document.querySelector(".composer__btn--steer-now") as HTMLButtonElement | null;
    if (!btn) throw new Error("steer-now button missing");
    btn.click();
    await flushTimers();
    await settle();
  });
}

function guidanceRows(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>(".composer-guidance-item"));
}

function rowTexts(): string[] {
  return guidanceRows().map((row) => row.querySelector<HTMLElement>(".composer-guidance-item__text")?.textContent ?? "");
}

// 模拟后端 durable 队列：EnqueueInboxFollowup 累积条目，InboxSnapshot 返回
// 当前快照（含 RFC3339 createdAt——任务998 时间戳行的真实形态）。
type DurableItem = { id: string; preview: string; state: string; createdAt: string };
function installQueueBridge(opts?: { followupError?: string }) {
  const calls: Record<string, number> = {
    EnqueueInboxFollowup: 0,
    EnqueueInboxFollowupWithInvocations: 0,
    EnqueueInboxSteer: 0,
    EnqueueInboxSteerForTurn: 0,
    ListTabs: 0,
  };
  const items: DurableItem[] = [];
  let revision = 0;
  installBridgeApp({
    ListTabs: async () => {
      calls.ListTabs += 1;
      return [{ id: "tab-a", turnId: "turn-1" }];
    },
    EnqueueInboxFollowup: async (_tabId: string, display: string) => {
      calls.EnqueueInboxFollowup += 1;
      if (opts?.followupError) return { error: opts.followupError };
      const id = `item-${items.length + 1}`;
      items.push({ id, preview: display.slice(0, 80), state: "queued", createdAt: new Date().toISOString() });
      revision += 1;
      return { itemId: id };
    },
    EnqueueInboxFollowupWithInvocations: async (_tabId: string, display: string) => {
      calls.EnqueueInboxFollowupWithInvocations += 1;
      const id = `item-${items.length + 1}`;
      items.push({ id, preview: display.slice(0, 80), state: "queued", createdAt: new Date().toISOString() });
      revision += 1;
      return { itemId: id };
    },
    EnqueueInboxSteer: async () => {
      calls.EnqueueInboxSteer += 1;
      return { itemId: "item-steer" };
    },
    EnqueueInboxSteerForTurn: async () => {
      calls.EnqueueInboxSteerForTurn += 1;
      return { itemId: "item-steer-turn" };
    },
    InboxSnapshot: async () => ({
      revision,
      paused: false,
      recovered: false,
      items: items.map((it) => ({ ...it })),
      itemsCount: items.length,
      bytes: 0,
      maxItems: 0,
      maxBytes: 0,
    }),
  });
  return { calls, items };
}

async function main() {
  const here = dirname(fileURLToPath(import.meta.url));

  // ---------- A1：busy「加入队列」= 真排队（验收1）----------
  console.log("\ntl2679 A1 busy 排队：shelf 条目出现，正文不立即出现");
  {
    resetInboxDedup();
    const dom = installDom();
    const { calls } = installQueueBridge();
    let sends = 0;
    let bubbles = 0;
    const view = await renderComposer({
      running: true,
      onSend: () => { sends += 1; return Promise.resolve(); },
      onQueueGuidanceBubble: () => { bubbles += 1; },
    });
    const ta = composerInput();
    await typeText(ta, "第一条排队引导：先补一个回归清单");
    // 前置：busy 面主按钮语义=「加入队列」、插入当前轮控件在场。
    const sendBtn = document.querySelector(".composer__btn--send") as HTMLButtonElement;
    ok(sendBtn.getAttribute("aria-label") === "Add to queue", "A1: busy 主按钮 aria-label=「Add to queue」（加入队列名副其实）");
    ok(document.querySelector(".composer__btn--steer-now") !== null, "A1: 「插入当前轮」独立控件在场（busy 面）");
    await clickSend();
    await waitFor(() => guidanceRows().length === 1, "shelf row appears");
    ok(guidanceRows().length === 1, "A1: shelf 恰 1 条可管理条目");
    ok(rowTexts()[0]?.includes("第一条排队引导"), `A1: 条目文本可见（${rowTexts()[0]?.slice(0, 20)}…）`);
    ok(document.querySelector(".composer-guidance-item__time") !== null, "A1: 条目带时间戳行（任务998 入队时刻）");
    ok(calls.EnqueueInboxFollowup === 1, `A1: durable followup 恰一次入队（${calls.EnqueueInboxFollowup}）`);
    ok(calls.EnqueueInboxSteerForTurn === 0 && calls.EnqueueInboxSteer === 0, "A1: 零 steer 调用（不绑定当轮注入）");
    ok(bubbles === 0, "A1: 无 transcript 队列气泡（正文不立即出现）");
    ok(sends === 0, "A1: 未走普通发送（正文未投递）");
    ok(ta.value === "", "A1: 受理后输入框清空（可连发下一条）");
    ok(guidanceRows()[0]?.querySelector("button[aria-label='Edit this queued guidance']") !== null, "A1: 行内编辑按钮可用");
    ok(guidanceRows()[0]?.querySelector("button[aria-label='Dismiss queued guidance']") !== null, "A1: 行内丢弃按钮可用");
    await act(async () => { view.root.unmount(); });
    await flushTimers();
    dom.window.close();
  }

  // ---------- A2：连续 N 条 → shelf N 条全在（验收2）----------
  console.log("\ntl2679 A2 连续三条：逐条可见/可编辑/可丢弃，不被吞并隐藏");
  {
    resetInboxDedup();
    const dom = installDom();
    const { calls } = installQueueBridge();
    const view = await renderComposer({ running: true });
    const ta = composerInput();
    await typeText(ta, "排队消息一");
    await clickSend();
    await typeText(ta, "排队消息二");
    await clickSend();
    await typeText(ta, "排队消息三");
    await clickSend();
    await waitFor(() => calls.EnqueueInboxFollowup === 3, "three durable enqueues");
    ok(calls.EnqueueInboxFollowup === 3, `A2: 三条各自入队（followup=${calls.EnqueueInboxFollowup}，不合并丢弃）`);
    // 折叠形态只渲染前 2 行——点 footer「更多」展开（用户管理动作）。
    const moreBtn = document.querySelector(".composer-guidance-more") as HTMLButtonElement | null;
    ok(moreBtn !== null, "A2: 折叠形态有「更多」展开入口（条目不丢失）");
    if (moreBtn) {
      await act(async () => { moreBtn.click(); await flushTimers(); await settle(); });
    }
    await waitFor(() => guidanceRows().length === 3, "expanded rows");
    ok(guidanceRows().length === 3, `A2: 展开后 shelf 3 条全在（${guidanceRows().length}）`);
    const texts = rowTexts();
    ok(texts.filter((t) => t.includes("排队消息")).length === 3, "A2: 三条文本逐条可见");
    ok(document.querySelectorAll(".composer-guidance-item__time").length === 3, "A2: 三条均带时间戳行");
    const editButtons = document.querySelectorAll("button[aria-label='Edit this queued guidance']");
    const dismissButtons = document.querySelectorAll("button[aria-label='Dismiss queued guidance']");
    ok(editButtons.length === 3, `A2: 三条均可编辑（${editButtons.length}）`);
    ok(dismissButtons.length === 3, `A2: 三条均可丢弃（${dismissButtons.length}）`);
    await act(async () => { view.root.unmount(); });
    await flushTimers();
    dom.window.close();
  }

  // ---------- A3：轮空闲出队（验收3 前端面）----------
  console.log("\ntl2679 A3 轮空闲：泵派发注入正文，shelf 同步出队清空");
  {
    resetInboxDedup();
    const dom = installDom();
    const { calls, items } = installQueueBridge();
    const view = await renderComposer({ running: true });
    const ta = composerInput();
    await typeText(ta, "排队甲");
    await clickSend();
    await typeText(ta, "排队乙");
    await clickSend();
    await waitFor(() => calls.EnqueueInboxFollowup === 2, "two enqueues");
    await settle();
    await waitFor(() => guidanceRows().length === 2, "two rows queued");
    ok(guidanceRows().length === 2, "A3 前置: 两条排队在 shelf");
    // 轮空闲（泵派发完成=条目消费+快照清空）：后端 dispatchInboxOnce →
    // maybeMergeInboxDispatchGroup 合并注入（次数≤条目数、内容全覆盖、顺序
    // 可断言由 internal/control 泵套件钉，前端面只断言出队可见性）。
    items.length = 0;
    await act(async () => { await view.rerender({ running: false }); });
    await waitFor(() => guidanceRows().length === 0, "shelf drained");
    ok(guidanceRows().length === 0, "A3: 派发后 shelf 出队清空（不残留已注入条目）");
    await act(async () => { view.root.unmount(); });
    await flushTimers();
    dom.window.close();
  }

  // ---------- A4：「插入当前轮」即时注入不进队列（验收4）----------
  console.log("\ntl2679 A4 插入当前轮：onSteer 恰一次，不混入队列");
  {
    resetInboxDedup();
    const dom = installDom();
    const { calls } = installQueueBridge();
    const steers: string[] = [];
    const view = await renderComposer({
      running: true,
      onSteer: async (submitText: string) => { steers.push(submitText); },
    });
    const ta = composerInput();
    await typeText(ta, "紧急插话：先停下当前步骤");
    await clickSteerNow();
    await waitFor(() => steers.length === 1, "steer delivered");
    ok(steers.length === 1, `A4: onSteer 恰一次递交（${steers.length}）`);
    ok(steers[0]?.includes("紧急插话"), "A4: 递交文本完整");
    ok(calls.EnqueueInboxFollowup === 0 && calls.EnqueueInboxSteerForTurn === 0, "A4: 零队列调用（不进队列）");
    ok(guidanceRows().length === 0, "A4: shelf 零条目（不混入队列）");
    ok(ta.value === "", "A4: 输入框清空");
    await act(async () => { view.root.unmount(); });
    await flushTimers();
    dom.window.close();
  }
  // 反例对偶：非 running 面「插入当前轮」控件退场（当轮 steer 无对象）。
  {
    resetInboxDedup();
    const dom = installDom();
    installQueueBridge();
    const view = await renderComposer({ running: false });
    ok(document.querySelector(".composer__btn--steer-now") === null, "A4 反例: 空闲面控件退场");
    await act(async () => { view.root.unmount(); });
    await flushTimers();
    dom.window.close();
  }

  // ---------- A5：不丢不重（验收5）----------
  console.log("\ntl2679 A5 失败保稿 + 短窗去重");
  {
    resetInboxDedup();
    const dom = installDom();
    const { calls } = installQueueBridge({ followupError: "inbox unavailable" });
    const view = await renderComposer({ running: true });
    const ta = composerInput();
    await typeText(ta, "失败场景：这条不能丢");
    await clickSend();
    await waitFor(() => calls.EnqueueInboxFollowup === 1, "enqueue attempted");
    ok(calls.EnqueueInboxFollowup === 1, "A5 失败: 入队尝试恰一次");
    ok(guidanceRows().length === 0, "A5 失败: 无收据不挂 shelf 行（不虚报已排队）");
    ok(ta.value === "失败场景：这条不能丢", `A5 失败: 草稿保留可重试（value=${JSON.stringify(ta.value)}）`);
    await act(async () => { view.root.unmount(); });
    await flushTimers();
    dom.window.close();
  }
  {
    resetInboxDedup();
    const dom = installDom();
    const { calls } = installQueueBridge();
    const view = await renderComposer({ running: true });
    const ta = composerInput();
    await typeText(ta, "去重场景：同文双提交");
    await clickSend();
    await waitFor(() => calls.EnqueueInboxFollowup === 1 && guidanceRows().length === 1, "first enqueue");
    await typeText(ta, "去重场景：同文双提交");
    await clickSend();
    await settle();
    ok(calls.EnqueueInboxFollowup === 1, `A5 去重: 短窗同文第二次提交不再入队（followup=${calls.EnqueueInboxFollowup}）`);
    ok(guidanceRows().length === 1, `A5 去重: shelf 不重复挂行（${guidanceRows().length}）`);
    await act(async () => { view.root.unmount(); });
    await flushTimers();
    dom.window.close();
  }

  // ---------- A6：源码形态钉 ----------
  console.log("\ntl2679 A6 源码形态钉");
  {
    const composerSource = readFileSync(join(here, "..", "components", "Composer.tsx"), "utf8");
    ok(
      /: await enqueueInboxGuidance\(app, submitTabId \|\| "", guidanceText, guidanceSubmitText, structured, \{ turnKey: stopKey \}\)/.test(composerSource),
      "A6: busy 排队走 enqueueInboxGuidance（无 steer fence，durable followup）",
    );
    ok(
      !/enqueueInboxGuidanceForActiveTurn\(app, submitTabId/.test(composerSource),
      "A6: busy 提交不再经当轮绑定入口（EnqueueInboxSteerForTurn 即刻消费的根因已拔）",
    );
    ok(
      /if \(mode === "steer-now" && !finishing && onSteer\) \{[\s\S]*?await onSteer\(guidanceSubmitText, submitTabId, structured\);/.test(composerSource),
      "A6: 「插入当前轮」显式入口走 tl2485 r2 onSteer 路径",
    );
    ok(
      /if \(!finishing && !localDurableGuidance && onSteer\) \{[\s\S]*?await onSteer\(guidanceSubmitText, submitTabId, structured\);/.test(composerSource),
      "A6: !localDurableGuidance 逃生门分支保留（remote surface 的 Serve inbox 路径不动）",
    );
    ok(
      /createdAt: Date\.now\(\)/.test(composerSource) && /state: "queued"/.test(composerSource),
      "A6: 排队条目乐观挂行带时间戳（任务998）",
    );
  }

  // ---------- A7：三语文案（验收6）----------
  console.log("\ntl2679 A7 三语文案同步");
  {
    const zh = readFileSync(join(here, "..", "locales", "zh.ts"), "utf8");
    const en = readFileSync(join(here, "..", "locales", "en.ts"), "utf8");
    const tw = readFileSync(join(here, "..", "locales", "zh-TW.ts"), "utf8");
    ok(zh.includes('"composer.steerNow": "插入当前轮"'), "A7: zh steerNow=插入当前轮");
    ok(en.includes('"composer.steerNow": "Steer current turn"'), "A7: en steerNow=Steer current turn");
    ok(tw.includes('"composer.steerNow": "插入當前輪"'), "A7: zh-TW steerNow=插入當前輪");
    ok(!zh.includes('"composer.steer":') && !en.includes('"composer.steer":') && !tw.includes('"composer.steer":'),
      "A7: 旧死 key composer.steer（Enter=追加当前任务的错位文案）三语已清除");
    ok(zh.includes('"composer.queueGuidance": "加入队列"') && zh.includes('{combo} 加入队列'),
      "A7: zh placeholder「{combo} 加入队列」语义保留（名副其实）");
    ok(en.includes('"composer.queueGuidance": "Add to queue"') && en.includes("adds it to the queue"),
      "A7: en placeholder 队列语义保留");
    ok(tw.includes('"composer.queueGuidance": "加入佇列"') && tw.includes("{combo} 加入佇列"),
      "A7: zh-TW placeholder 队列语义保留");
  }

  process.stdout.write(`\ntl2679 guidance queue: ${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
  process.exit(0);
}

await main();
