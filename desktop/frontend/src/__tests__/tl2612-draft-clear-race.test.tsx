// Run: node scripts/tsx-test.mjs src/__tests__/tl2612-draft-clear-race.test.tsx
//
// tl2612：RX 已发送消息重启后仍回草稿——受理清空与草稿落盘竞态。
//
// 根因：clearSubmittedDraft 只清内存（active key 走 setState，background key
// 改 draftsBySessionRef），持久层删除依赖 active key 下一轮 effect + 150ms
// 防抖或 pagehide/隐藏 flush；background key 完全没有删除路径（切会话的
// layout effect 反而把旧快照立即落盘固化）。受理后 150ms 内强退（更新重启/
// 进程终止，不触发 pagehide）或受理窗口切会话后台回执，localStorage 旧稿
// 存活，冷启动恢复回输入框。
//
// 修复：受理成功即同步失效持久层（invalidatePersistedComposerDraftForSubmitted
// ——取消挂起防抖 timer、从 pendingWrites 摘除、同步写盘），并按提交时持久化
// 形态指纹登记守卫：其后到达的同指纹写（迟到防抖写、切走旧快照写、退出
// flush）整体丢弃；异指纹写（受理后空写、用户新输入）解除守卫正常落盘。
//
// 验收矩阵（对照任务书「复现与验收」1-8；全部破坏即红）：
//   S1/S2 验收1 普通文本·受理后立即重启/延时重启   → 破坏A 红
//   S3    验收2 短前缀+43 行长粘贴（占位+粘贴卡）   → 破坏A 红
//   S4    验收3 运行中入队（durable/steer）回执后重启 → 破坏A 红
//   S5    验收3 受理窗口切会话再重启（后台回执）    → 破坏A 红
//   S6    验收4 失败/未受理反例：原稿保留           → 反向对偶（误清即红）
//   S7    验收5 发送后新草稿只保留新稿              → 守卫不解除即红
//   S8    验收4/8 tl1162 慢受理改写保留（含持久层面）→ tl1162 既有钉
//   S9    验收7 其他会话草稿不受影响                → 破坏B 红
//   R1    验收6 清空后迟到防抖写不复活；他 key 挂起写不丢 → 破坏B 红
//   R2    验收6 清空后同内容旧写被弃；新内容解除守卫 → 破坏C 红
//   R3    验收6 flush 双序（受理前/后到达）均不复活 → 破坏B 红
//   边界  非受理 delete 不设守卫；受理空稿守卫不阻后续输入。
//
// 破坏即红 mutation（本轮实测，见实施报告）：
//   破坏A：Composer.clearSubmittedDraft 去掉受理时持久层失效（回退只清内存）
//          → S1/S3/S4/S5 红（S2 延时点由 active 会话 effect+防抖自然收敛，
//          不承担红对偶；S1/S3/S4/S5 均有发送前落盘前置，立即点诚实判红）；
//   破坏B：invalidate 退化为裸表删除（不取消挂起 timer、不清 pendingWrites）
//          → R1/R3 红；
//   破坏C：persistComposerDraft 去掉受理指纹守卫 → R2 红。
//
// 「重启」模拟口径：冷启动恢复就读 loadPersistedComposerDraft——持久层表
 // 即重启后看到的世界。「立即重启」= 受理返回后同 tick/数 ms 内读（<150ms
 // 防抖窗）；「延时重启」= 真实等待 >防抖窗后读。测试不依赖 pagehide/
 // visibilitychange 事件（强退路径本来就不可依赖它们）。竞态用例均为竞态类。

import { installDom, installBridgeApp, renderComposer } from "./composerInboxHarness";
import { act } from "react";
import assert from "node:assert/strict";
import {
  deletePersistedComposerDraft,
  invalidatePersistedComposerDraftForSubmitted,
  loadPersistedComposerDraft,
  persistComposerDraft,
  type PersistedComposerDraft,
} from "../lib/composerDraftPersistence";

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

const flushTimers = () => new Promise<void>((resolve) => setTimeout(resolve, 0));
// 防抖窗 150ms——等待超过防抖窗再断言（等价「延时重启」；并保证块尾不留
// 跨 dom 的挂起防抖写）。
const flushDebounce = () => new Promise<void>((resolve) => setTimeout(resolve, 260));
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

function sample(overrides?: Partial<PersistedComposerDraft>): PersistedComposerDraft {
  return {
    text: "",
    pastedBlocks: [],
    attachments: [],
    attachmentDedupKeys: {},
    workspaceRefs: [],
    referenceEntries: [],
    ...overrides,
  };
}

const LINES_43 = Array.from({ length: 43 }, (_, i) => `L${i + 1}-tl2612-marker`).join("\n");
const BLOCKS_43 = [{ label: "[Pasted text #1 · 43 lines]", text: LINES_43 }];

function persistedTable(): Record<string, { text?: string; pastedBlocks?: { label: string; text: string }[] }> {
  const raw = localStorage.getItem("composer:drafts:v1");
  return raw ? JSON.parse(raw) : {};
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

async function pasteText(ta: HTMLTextAreaElement, value: string) {
  await act(async () => {
    ta.focus();
    ta.setSelectionRange(ta.value.length, ta.value.length);
    const paste = new window.Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(paste, "clipboardData", {
      configurable: true,
      value: {
        files: [],
        items: [],
        types: ["text/plain"],
        getData: (kind: string) => (kind === "text" || kind === "text/plain" ? value : ""),
      },
    });
    ta.dispatchEvent(paste);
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

async function main() {
  // ---------- 竞态类 ×3（持久层单元面）----------
  console.log("\ntl2612 持久层竞态（R1-R3 + 边界）");

  // R1 竞态：受理失效必须压制挂起的迟到防抖写；他 key 挂起写不得丢失。
  {
    installDom();
    persistComposerDraft("r1-a", sample({ text: "r1 accepted 43-line body", pastedBlocks: BLOCKS_43 }));
    persistComposerDraft("r1-other", sample({ text: "r1 other session draft" }));
    invalidatePersistedComposerDraftForSubmitted("r1-a", sample({ text: "r1 accepted 43-line body", pastedBlocks: BLOCKS_43 }));
    await flushDebounce();
    ok(loadPersistedComposerDraft("r1-a") === null, "R1: 受理失效后挂起的迟到防抖写不复活已受理草稿");
    const other = loadPersistedComposerDraft("r1-other");
    ok(other !== null && other.text === "r1 other session draft", "R1: 他 key 挂起写不丢失（清 A 不误伤 B）");
    await flushDebounce();
  }

  // R2 竞态：受理守卫拦同内容旧写（立即与防抖两种形态）；异内容解除守卫。
  {
    installDom();
    const submitted = sample({ text: "r2 submitted body", pastedBlocks: BLOCKS_43 });
    persistComposerDraft("r2", submitted, true);
    invalidatePersistedComposerDraftForSubmitted("r2", submitted);
    persistComposerDraft("r2", submitted, true);
    ok(loadPersistedComposerDraft("r2") === null, "R2: 受理后同内容旧快照立即写被弃");
    persistComposerDraft("r2", submitted);
    await flushDebounce();
    ok(loadPersistedComposerDraft("r2") === null, "R2: 受理后同内容迟到防抖写被弃");
    persistComposerDraft("r2", sample({ text: "r2 new input" }), true);
    ok(loadPersistedComposerDraft("r2")?.text === "r2 new input", "R2: 异内容新输入解除守卫并落盘");
    persistComposerDraft("r2", sample({ text: "r2 newer input" }), true);
    ok(loadPersistedComposerDraft("r2")?.text === "r2 newer input", "R2: 守卫解除后写入恢复正常");
  }

  // R3 竞态：退出 flush 与受理失效的先后双序，均已受理旧稿不得存活。
  {
    installDom();
    // 序1：flush（防抖到点）先于受理失效——flush 写回的旧值随即被失效删除。
    persistComposerDraft("r3-order1", sample({ text: "r3 flushed before invalidate" }));
    await flushDebounce();
    invalidatePersistedComposerDraftForSubmitted("r3-order1", sample({ text: "r3 flushed before invalidate" }));
    await flushDebounce();
    ok(loadPersistedComposerDraft("r3-order1") === null, "R3: flush 先于受理失效的顺序不复活旧稿");
    // 序2：受理失效先于 flush——失效从挂起表中摘除该 key，随后的 flush 无旧稿可写。
    persistComposerDraft("r3-order2", sample({ text: "r3 flushed after invalidate" }));
    invalidatePersistedComposerDraftForSubmitted("r3-order2", sample({ text: "r3 flushed after invalidate" }));
    await flushDebounce();
    ok(loadPersistedComposerDraft("r3-order2") === null, "R3: 受理失效先于 flush 的顺序不复活旧稿");
  }

  // 边界：非受理 deletePersistedComposerDraft 不设守卫——tl839 找回槽等既有
  // 语义（删后可重写同内容）不变。
  {
    installDom();
    const draft = sample({ text: "boundary non-submit delete" });
    persistComposerDraft("b-delete", draft, true);
    deletePersistedComposerDraft("b-delete");
    persistComposerDraft("b-delete", draft, true);
    ok(loadPersistedComposerDraft("b-delete") !== null, "边界: 非受理删除不设守卫，同内容重写照常");
  }

  // 边界：受理空稿（守卫=空指纹）不得阻塞其后的真实输入。
  {
    installDom();
    invalidatePersistedComposerDraftForSubmitted("b-empty", sample());
    persistComposerDraft("b-empty", sample({ text: "typed after empty submit" }), true);
    ok(loadPersistedComposerDraft("b-empty")?.text === "typed after empty submit", "边界: 受理空稿守卫不阻后续输入");
    await flushDebounce();
  }

  // ---------- 四场景 + 边界（Composer 集成面）----------
  console.log("\ntl2612 集成场景（S1-S9）");

  // S1+S2：空闲普通文本——受理后立即重启与延时重启两读点。
  {
    const dom = installDom();
    installBridgeApp({});
    let sends = 0;
    const view = await renderComposer({
      sessionKey: "s1-a",
      onSend: () => { sends += 1; return Promise.resolve(); },
    });
    const ta = composerInput();
    await typeText(ta, "s1 plain draft");
    // 真实时序：输入先经防抖落盘，再发送（否则发送前草稿从未写盘，立即点
    // 断言空真）。
    await flushDebounce();
    ok(persistedTable()["s1-a"]?.text === "s1 plain draft", "S1: 前置——发送前草稿已落盘");
    await clickSend();
    const tableNow = persistedTable();
    ok(sends === 1, "S1: 消息恰好投递一次");
    ok(!("s1-a" in tableNow), "S1: 受理返回后立即重启点（<防抖窗）持久层已无该草稿");
    await flushDebounce();
    ok(!("s1-a" in persistedTable()), "S2: 延时重启点（>防抖窗）持久层仍无该草稿");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  // S3：短前缀 + 43 行长粘贴——折叠为占位与粘贴卡；受理后持久层不回流，
  // submitText 恰好一次展开 43 行。
  {
    const dom = installDom();
    installBridgeApp({});
    let submitText = "";
    const view = await renderComposer({
      sessionKey: "s3-a",
      onSend: (_display: string, submit?: string) => { submitText = submit ?? ""; return Promise.resolve(); },
    });
    const ta = composerInput();
    await typeText(ta, "s3 prefix ");
    await pasteText(ta, LINES_43);
    ok(!ta.value.includes("L43-tl2612-marker"), "S3: 43 行粘贴已折叠（正文不出现原始行）");
    // 前置：正文占位与粘贴块先经防抖落盘，再发送（真实时序）。
    await flushDebounce();
    const preflight = persistedTable()["s3-a"];
    ok(preflight !== undefined && (preflight.pastedBlocks?.length ?? 0) === 1, "S3: 前置——粘贴块已随草稿落盘");
    await clickSend();
    const expansions = submitText.split("L43-tl2612-marker").length - 1;
    ok(expansions === 1, `S3: submitText 中 43 行恰好展开一次（计数=${expansions}）`);
    const tableNow = persistedTable();
    ok(!("s3-a" in tableNow), "S3: 受理后立即重启点持久层无该草稿（正文占位与粘贴块一并清除）");
    await flushDebounce();
    const settled = persistedTable();
    ok(!("s3-a" in settled), "S3: 延时重启点持久层无该草稿");
    ok(!JSON.stringify(settled).includes("L43-tl2612-marker"), "S3: 全表无粘贴块内容回流");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  // S4：运行中入队（tl2679 方案A=durable follow-up 真排队）——回执后清空，
  // 入队恰一次；条目留在 shelf（不再折 transcript 气泡）。
  {
    const dom = installDom();
    let followups = 0;
    installBridgeApp({
      ListTabs: async () => [{ id: "tab-a", turnId: "turn-s4" }],
      EnqueueInboxFollowup: async () => { followups += 1; return { itemId: "item-s4" }; },
      InboxSnapshot: async () => ({ revision: 0, paused: false, recovered: false, items: [], itemsCount: 0, bytes: 0, maxItems: 0, maxBytes: 0 }),
    });
    const bubbles: string[] = [];
    const view = await renderComposer({
      sessionKey: "s4-a",
      running: true,
      onQueueGuidanceBubble: (text: string) => bubbles.push(text),
    });
    const ta = composerInput();
    await typeText(ta, "s4 durable queued message");
    await flushDebounce();
    ok(persistedTable()["s4-a"]?.text === "s4 durable queued message", "S4: 前置——发送前草稿已落盘");
    await clickSend();
    await waitFor(() => followups === 1, "durable enqueue");
    ok(followups === 1, "S4: durable 入队恰一次（不重复入队）");
    ok(bubbles.length === 0, "S4-tl2679: busy 排队不折 transcript 气泡（条目留 shelf）");
    ok(!("s4-a" in persistedTable()), "S4: durable 受理后持久层已无该草稿（立即重启点）");
    await flushDebounce();
    ok(!("s4-a" in persistedTable()), "S4: durable 延时重启点持久层无该草稿");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }
  {
    const dom = installDom();
    installBridgeApp({});
    let steers = 0;
    const view = await renderComposer({
      sessionKey: "s4-b",
      running: true,
      localDurableGuidance: false,
      onSteer: async () => { steers += 1; },
    });
    const ta = composerInput();
    await typeText(ta, "s4 steer message");
    await flushDebounce();
    ok(persistedTable()["s4-b"]?.text === "s4 steer message", "S4-steer: 前置——发送前草稿已落盘");
    await clickSend();
    ok(steers === 1, "S4-steer: steer 恰好递交一次");
    ok(!("s4-b" in persistedTable()), "S4-steer: 受理后持久层已无该草稿");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  // S5：受理窗口内切会话再重启（后台回执反例）——切走快照已落盘的前提下，
  // 回执在后台到达仍必须删除 A 旧稿；B 草稿不受影响；切回 A 空且新输入保留。
  {
    const dom = installDom();
    installBridgeApp({});
    let resolveSend: () => void = () => {};
    const view = await renderComposer({
      sessionKey: "s5-a",
      onSend: () => new Promise<void>((resolve) => { resolveSend = resolve; }),
    });
    const ta = composerInput();
    await typeText(ta, "s5 old draft");
    await clickSend();
    await view.rerender({ sessionKey: "s5-b" });
    ok("s5-a" in persistedTable(), "S5: 切走时 A 旧快照已立即落盘（竞态前提成立）");
    await typeText(ta, "s5 B draft");
    await act(async () => { resolveSend(); await flushTimers(); await settle(); });
    ok(!("s5-a" in persistedTable()), "S5: 后台回执到达即删 A 旧稿（立即重启点）");
    await flushDebounce();
    const settled = persistedTable();
    ok(!("s5-a" in settled), "S5: 延时重启点 A 仍缺席");
    ok(settled["s5-b"]?.text === "s5 B draft", "S5: B 自己的草稿不受影响");
    await view.rerender({ sessionKey: "s5-a" });
    ok(composerInput().value === "", "S5: 切回 A 不恢复旧稿");
    await typeText(ta, "s5 new A input");
    await view.rerender({ sessionKey: "s5-b" });
    await flushDebounce();
    const after = persistedTable();
    ok(after["s5-a"]?.text === "s5 new A input", "S5: 切回后的新输入保留");
    ok(!JSON.stringify(after).includes("s5 old draft"), "S5: 旧稿文本全表不回流");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  // S6：失败/未受理反例——桥接拒绝保留原稿（持久层与输入框），不假成功。
  {
    const dom = installDom();
    installBridgeApp({});
    const view = await renderComposer({
      sessionKey: "s6-a",
      onSend: () => Promise.reject(new Error("bridge rejected")),
    });
    const ta = composerInput();
    await typeText(ta, "s6 keep me");
    await clickSend();
    await flushDebounce();
    ok(persistedTable()["s6-a"]?.text === "s6 keep me", "S6: 受理失败保留持久层草稿");
    ok(composerInput().value === "s6 keep me", "S6: 受理失败输入框保留原稿");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  // S7：发送后新草稿——受理返回后的新输入是持久层唯一内容。
  {
    const dom = installDom();
    installBridgeApp({});
    const view = await renderComposer({
      sessionKey: "s7-a",
      onSend: () => Promise.resolve(),
    });
    const ta = composerInput();
    await typeText(ta, "s7 submitted");
    await clickSend();
    await typeText(ta, "s7 fresh input after admission");
    await flushDebounce();
    const table = persistedTable();
    ok(table["s7-a"]?.text === "s7 fresh input after admission", "S7: 受理后新输入为持久层唯一内容");
    ok(!JSON.stringify(table).includes("s7 submitted"), "S7: 不混入已受理旧稿");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  // S8：tl1162 慢受理改写（含持久层面）——迟到受理不清改写稿。
  {
    const dom = installDom();
    installBridgeApp({});
    let resolveSend: () => void = () => {};
    const view = await renderComposer({
      sessionKey: "s8-a",
      onSend: () => new Promise<void>((resolve) => { resolveSend = resolve; }),
    });
    const ta = composerInput();
    await typeText(ta, "s8 original");
    await clickSend();
    await typeText(ta, "s8 rewritten during admission");
    await act(async () => { resolveSend(); await flushTimers(); await settle(); });
    ok(composerInput().value === "s8 rewritten during admission", "S8: 改写稿内存保留（tl1162 不回退）");
    await flushDebounce();
    ok(persistedTable()["s8-a"]?.text === "s8 rewritten during admission", "S8: 改写稿持久层保留");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  // S9：其他会话隔离——A 受理清空不误清预置的他 key 草稿。
  {
    const dom = installDom();
    installBridgeApp({});
    localStorage.setItem("composer:drafts:v1", JSON.stringify({
      "s9-other": { text: "s9 untouched draft", pastedBlocks: [], attachments: [], attachmentDedupKeys: {}, workspaceRefs: [], referenceEntries: [] },
    }));
    const view = await renderComposer({
      sessionKey: "s9-a",
      onSend: () => Promise.resolve(),
    });
    const ta = composerInput();
    await typeText(ta, "s9 mine");
    await clickSend();
    await flushDebounce();
    const table = persistedTable();
    ok(!("s9-a" in table), "S9: A 受理清空后缺席");
    ok(table["s9-other"]?.text === "s9 untouched draft", "S9: 他会话草稿原样保留");
    await act(async () => { view.root.unmount(); });
    await flushDebounce();
    dom.window.close();
  }

  assert.equal(failed, 0, "tl2612 acceptance pins must all pass");
  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
}

main().catch((error) => {
  process.stdout.write(`\nsuite error: ${error?.stack ?? error}\n${passed} passed, ${failed + 1} failed\n`);
  process.exit(1);
});
