// Run: npx tsx src/__tests__/tl2108-steer-merged-fold.test.tsx
//
// tl2108: 合并消息不自动折叠 —— 定谳=渲染旁路。合并载体被 mid-turn steer
// 消费后只存在 ↪ notice 面（live Steer 事件气泡 / queued preview 气泡 /
// reload notice 行三态同走 SteerCard），任务258 的折叠只接了 UserMessage，
// SteerCard 非 collab 分支全文直出零折叠（styles.css .steer-line__text 无
// clamp）→ 20261208 15:21 现场「单条卡片正常、合并满屏裸文本」。
//
// 修法：SteerCard 接入共享的 parseMergedMessage + MergedMessageBody
// （components/MergedMessageCard.tsx），合并体默认折叠为标题行，点击展开分段。
//
// 本文件钉四件事：
//  A. SteerCard 合并体 → 折叠标题行（满屏根治），点击展开分段可见；
//  B. 单条 collab 卡轨不回归（758 卡片化照旧，验收 5 第一轨）；
//  C. 普通文本 steer 气泡照旧全文直出（非合并形态零回退）；
//  D. UserMessage 两轨守护（验收 5）：普通长文 → 14 行 clamp；合并体 →
//     msg-merged 折叠（258 原轨经共享组件后不回归）。

import { JSDOM } from "jsdom";
import { registerHooks } from "node:module";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// TranscriptCards 拉了传递性 CSS import；tsx 无 asset loader，按 Vite 方式
// 重定向到共享 stub（758/1611 同款）。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css") || specifier.endsWith(".svg")) {
      return nextResolve("./asset-stub-for-tests.ts", { ...context, parentURL: import.meta.url });
    }
    return nextResolve(specifier, context);
  },
});

import { STEER_NOTICE_PREFIX } from "../lib/useController";
import {
  rememberCollabContactNames,
  resetCollabContactNamesForTest,
  setCollabContactDirectory,
} from "../lib/collabContactNames";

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

// 现场同构合并体（Go mergeInboxEnvelope 字节形态，见 internal/control/
// testdata/merged-message-stamp-golden.json——契约字节以 golden 为准）。
const MERGED_BODY = [
  "[合并消息 ×2]",
  "",
  "── 合并自 inbox 条目 4fc4930b（来源 collab:sc_aaa111） ──",
  "哨兵回执：转线通知收到，唤醒对象改为 fork开发-新18。",
  "",
  "── 合并自 inbox 条目 8822a861（来源 collab:sc_bbb222） ──",
  "确认无误，三点对齐：① 崩溃线归本线。",
].join("\n");

// 单条跨会话投递文本（Go sessionCollabDeliveryText stamping 形态）。
const FROM_ID = "sc_aaaa1111bbbb2222cccc3333";
const TO_ID = "sc_dddd4444eeee5555ffff6666";
const COLLAB_BODY = [
  "[跨会话消息] 来自 contact_id=" + FROM_ID + " → 发至 contact_id=" + TO_ID + " (hop=1)",
  "",
  "帮我看下单条卡片是否折叠",
  "",
  "---",
  "会话线程：threadId=msg_01",
  "回复方式：完成后用 talk_to_session 回信到 contact_id=" + FROM_ID + "，hop 传 2。",
].join("\n");

console.log("\ntl2108 steer merged fold（合并注入 ↪ 面折叠 + 两轨守护）");

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { pretendToBeVisual: true, url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
// 断言按 zh 文案写：强制 locale。
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
const { SteerCard } = await import("../components/TranscriptCards");

const rootEl = document.getElementById("root")!;
let liveRoot: Root | null = null;
const render = async (node: React.ReactElement) => {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
  liveRoot = createRoot(rootEl);
  await act(async () => {
    liveRoot!.render(<LocaleProvider>{node}</LocaleProvider>);
    await new Promise((r) => setTimeout(r, 0));
  });
};
const click = async (el: Element) => {
  await act(async () => {
    el.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 0));
  });
};

try {
  // ── A. 合并体 → 折叠标题行（现场满屏根治）────────────────────────────────
  resetCollabContactNamesForTest();
  await render(<SteerCard id="tl2108" text={`${STEER_NOTICE_PREFIX}${MERGED_BODY}`} />);
  ok(document.querySelector(".steer-line__bubble") !== null, "merged body keeps the ↪ bubble shell");
  ok(document.querySelector(".steer-line__icon") !== null, "the ↪ icon stays inline with the folded title");
  const head = document.querySelector<HTMLElement>(".msg-merged__head");
  ok(head !== null, "a merged body renders the MergedMessageBody title bar (NOT the raw text)");
  ok((head?.textContent ?? "").includes("[合并消息 ×2]"), "the folded title carries the 合并消息 ×N header");
  ok(document.querySelector(".msg-merged__body") === null, "collapsed by default — segment bodies stay hidden (满屏根治)");
  ok(!(document.querySelector(".steer-line__bubble")?.textContent ?? "").includes("哨兵回执"),
    "no segment text leaks into the collapsed notice (the 20261208 wall is gone)");
  const expandHint = head?.querySelector<HTMLElement>(".msg-merged__hint");
  ok((expandHint?.textContent ?? "").includes("2"), "the expand hint names the segment count");

  // 点击展开 → 分段可见。
  await click(head!);
  const bodyEl = document.querySelector<HTMLElement>(".msg-merged__body");
  ok(bodyEl !== null, "click expands the per-original segments");
  // tl2143 随件更新: 分段头来源走 462 解析——本节目录为空（无名单），断言
  // 钉「有来源 + 降级短 id 不回退」形态；裸 `collab:sc_` 前缀永不透出。
  ok((bodyEl?.textContent ?? "").includes("── 合并自 inbox 条目 4fc4930b（来源 sc_aaa111） ──"),
    "segment header renders with the resolved source (empty directory → 462 degraded short id)");
  ok(!(bodyEl?.textContent ?? "").includes("collab:sc_aaa111"),
    "segment header never leaks the bare collab:sc_ id (tl2143 三面补接)");
  ok((bodyEl?.textContent ?? "").includes("哨兵回执"), "segment body renders verbatim on expand");
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  ok(document.querySelector(".msg-merged__body") === null, "second click re-folds (toggle)");

  // ── B. 单条 collab 卡轨不回归（验收 5 第一轨）────────────────────────────
  resetCollabContactNamesForTest();
  setCollabContactDirectory({ async ListAddressableSessions() { return [{ contactId: FROM_ID, title: "fork-合并线" }, { contactId: TO_ID, title: "fork开发-新18" }]; } });
  act(() => { rememberCollabContactNames([{ contactId: FROM_ID, title: "fork-合并线" }, { contactId: TO_ID, title: "fork开发-新18" }]); });
  await render(<SteerCard id="tl2108c" text={`${STEER_NOTICE_PREFIX}${COLLAB_BODY}`} />);
  ok(document.querySelector(".im-source-card--steer") !== null, "a collab body still cardifies (758 rail intact)");
  ok(document.querySelector(".msg-merged") === null, "a collab body never takes the merged fold (no double rail)");
  ok((document.querySelector(".steer-line__bubble") ?? null) === null, "collab body keeps hiding the raw bubble");

  // ── C. 普通文本零回退 ────────────────────────────────────────────────────
  resetCollabContactNamesForTest();
  await render(<SteerCard id="tl2108p" text={`${STEER_NOTICE_PREFIX}记得补一份对照表再汇报`} />);
  ok(document.querySelector<HTMLElement>(".steer-line__text")?.textContent === "记得补一份对照表再汇报",
    "an ordinary steer keeps the plain full-text bubble (zero regression)");
  ok(document.querySelector(".msg-merged") === null, "ordinary text never takes the merged fold");

  // ── D. UserMessage 两轨守护（验收 5 第二轨：普通 clamp + 合并折叠）────────
  const { UserMessage } = await import("../components/Message");
  const longOrdinary = Array.from({ length: 20 }, (_, i) => `第${i + 1}行普通内容，够长触发 clamp。`).join("\n");
  await render(<UserMessage id="u2108a" text={longOrdinary} />);
  ok(document.querySelector(".msg-fold--clamped") !== null, "UserMessage ordinary 14-line clamp rail alive (Task 436)");
  ok(document.querySelector(".msg-merged") === null, "UserMessage ordinary text takes the clamp, not the merged fold");

  await render(<UserMessage id="u2108b" text={MERGED_BODY} />);
  ok(document.querySelector(".msg-merged__head") !== null, "UserMessage merged rail alive through the shared component (Task 258)");
  ok(document.querySelector(".msg-fold--clamped") === null, "UserMessage merged body skips the ordinary clamp (dedicated surface)");
} finally {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
}

console.log(`\n${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
