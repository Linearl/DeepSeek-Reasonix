// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2125-universal-longtext-fold.test.tsx
//
// tl2125: 长消息统一折叠通用底门（用户 20261209 06:43 拍板「不管是用户消息
// 还是协作消息或者别的，长消息都应该能够折叠」）。
//
// 定谳的缺口面 + 到达态契约，本文件全轨枚举钉死：
//  A. messageFold 单元：shouldFoldLongMessage 阈值边界（13 行不折 / 14 行折）
//     与 CJK 双权估算。
//  B. 用户行普通长文：到达首帧即 clamp（Task 436 轨守护 + 首帧断言补强）。
//  C. 用户行 imSource 卡（20261209 06:37 现场）：collab 长文开关关=摘要条折叠
//     （通用底门）；lark 形长文=摘要条（此前永不折叠的第三面）；短文零回退；
//     合并形投递正文=卡内 MergedMessageBody（到达首帧 body 未渲染，摘要条不
//     叠加）。705 开关残余语义（10 行样本仅开关开折叠）由 task811 B6 钉。
//  D. ↪ steer 面：纯文本长引导=clamp 首帧；collab 长文开关关=摘要条；collab
//     合并形正文=卡内合并折叠卡；普通合并体=tl2108 轨回归。
//  E. unapplied_steer notice 体：长文=clamp 首帧+展开钮；短文 DOM 保形。
//  F. 到达时序（rx 装机 Q4 补充验收）：合并体 append→mount 首帧断言——
//     MutationObserver 逐 mutation 批观测，body/分段哨兵文本任何一帧都不出现
//     （无全文帧），collab 回信×2 特定形态（06:37 现场）单列钉死；破坏即红
//     对偶=R5（MergedMessageBody 默认改展开）红本组。
//
// F. 破坏即红映射（哪个轨被移除 → 哪组断言红）：
//    - imSource 摘要条底门（!imMerged && shouldFoldLongMessage）被拆 → C1/C2/D3 红；
//    - imMerged 解析（合并形正文卡内接 MergedMessageBody）被拆 → C4/D4 红；
//    - MergedMessageBody 默认折叠（useState(false)）被拆 → C4/D4 的
//      「__body === null」首帧断言红（到达态全文直出复现）；
//    - steer 纯文本 clamp（bodyFoldCandidate）被拆 → D1 红；
//    - notice clamp（noticeFoldCandidate）被拆 → E1 红；
//    - 「开关关=永不折叠」回潮（底门误读 autoFold）→ C1/D3 红。

import { JSDOM } from "jsdom";
import { registerHooks } from "node:module";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// TranscriptCards 拉了传递性 CSS import；tsx 无 asset loader，按 Vite 方式
// 重定向到共享 stub（758/811/2108 同款）。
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
  resetCollabContactNamesForTest,
  setCollabContactDirectory,
} from "../lib/collabContactNames";
import { setCollabAutoFold } from "../store/collabDisplay";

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

// ── 边界样本：每行 ~30 ASCII 单位（<110 → 恰 1 估算行），13/14 行精确卡阈值 ──
const boundaryLines = (n: number): string =>
  Array.from({ length: n }, (_, i) => `boundary line ${String(i + 1).padStart(2, "0")} plain ascii filler`).join("\n");
const BODY13 = boundaryLines(13);
const BODY14 = boundaryLines(14);

// 真实投递文本形态（sessionCollabDeliveryText stamping；正文进 fold 估算）。
const FROM_ID = "sc_aaaa1111bbbb2222cccc3333";
const TO_ID = "sc_dddd4444eeee5555ffff6666";
const deliveryText = (body: string): string =>
  [
    `[跨会话消息] 来自 contact_id=${FROM_ID} → 发至 contact_id=${TO_ID} (hop=1)`,
    "",
    body,
  ].join("\n");

// lark 形信封（[[reasonix-im]] 元数据块 + 正文）——第三来源面。
const larkText = (body: string): string =>
  [
    "[[reasonix-im]]",
    "provider=lark",
    "sender=u_lark_123",
    "chat=c_lark_456",
    "[[/reasonix-im]]",
    body,
  ].join("\n");

// 现场同构合并体（Go mergeInboxEnvelope 字节形态，golden 契约见 tl2108）。
const MERGED_BODY = [
  "[合并消息 ×2]",
  "",
  "── 合并自 inbox 条目 4fc4930b（来源 collab:sc_aaa111） ──",
  "哨兵回执：转线通知收到，唤醒对象改为 fork开发-新18。",
  "",
  "── 合并自 inbox 条目 8822a861（来源 collab:sc_bbb222） ──",
  "确认无误，三点对齐：① 崩溃线归本线。",
].join("\n");

const SHORT_COLLAB_BODY = "短回执：一句话就完了。";

console.log("\ntl2125 universal long-text fold（全轨枚举 + 阈值边界 + 到达态）");

// ── A. messageFold 单元 ────────────────────────────────────────────────────
{
  const { shouldFoldLongMessage, estimateUserMessageLines, USER_MSG_FOLD_LINE_THRESHOLD } = await import("../lib/messageFold");
  ok(shouldFoldLongMessage(BODY13) === false, "A1 13 估算行不折叠（阈值下界对偶）");
  ok(shouldFoldLongMessage(BODY14) === true, "A2 14 估算行折叠（USER_MSG_FOLD_LINE_THRESHOLD）");
  ok(shouldFoldLongMessage("") === false, "A3 空文本不折叠");
  ok(estimateUserMessageLines("好".repeat(60)) === 2, "A4 CJK 双权：60 个全角字=120 单位=2 估算行");
  ok(shouldFoldLongMessage(Array.from({ length: 7 }, () => "好".repeat(60)).join("\n")) === true, "A5 7 行全角长文（14 估算行）折叠");
  ok(USER_MSG_FOLD_LINE_THRESHOLD === 14, "A6 通用底门阈值=14（分档说明锚）");
}

// ── DOM 装置（tl2108 同款）────────────────────────────────────────────────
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
const { SteerCard, NoticeCard } = await import("../components/TranscriptCards");
const { UserMessage } = await import("../components/Message");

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

resetCollabContactNamesForTest();
setCollabContactDirectory({ async ListAddressableSessions() { return []; } });
// 705 开关回默认关：底门与开关的交互由「关」态钉（早折叠语义在 task811 B6）。
setCollabAutoFold(undefined);

try {
  // ── B. 用户行普通长文（Task 436 clamp 轨守护 + 首帧补强）─────────────────
  await render(<UserMessage id="tl2125b1" text={BODY14} />);
  const b1Fold = document.querySelector<HTMLElement>(".msg--user .msg-fold");
  ok(b1Fold?.getAttribute("data-msg-fold") === "clamped", "B1 用户行长文到达首帧即 clamp（data-msg-fold=clamped）");
  const b1Toggle = document.querySelector<HTMLButtonElement>(".msg--user .msg-fold__toggle");
  ok(b1Toggle !== null && b1Toggle.getAttribute("aria-expanded") === "false", "B1 折叠钮存在且初始收起");
  await click(b1Toggle!);
  ok(document.querySelector<HTMLElement>(".msg--user .msg-fold")?.getAttribute("data-msg-fold") === "open", "B1 点击展开（clamp 移除，内容本就在 DOM）");
  ok(b1Toggle?.getAttribute("aria-expanded") === "true", "B1 展开后 aria-expanded=true");
  await click(b1Toggle!);
  ok(document.querySelector<HTMLElement>(".msg--user .msg-fold")?.getAttribute("data-msg-fold") === "clamped", "B1 二次点击重新折叠");

  await render(<UserMessage id="tl2125b2" text={BODY13} />);
  ok(document.querySelector(".msg--user .msg-fold__toggle") === null, "B2 用户行 13 行不折叠（阈值下界，零回退）");

  // ── C. 用户行 imSource 卡（06:37 现场三面）───────────────────────────────
  // C1: collab 长回执，开关关 → 摘要条底门（tl2125 前该形态永不折叠）。
  await render(<UserMessage id="tl2125c1" text={deliveryText(BODY14)} />);
  ok(document.querySelector(".msg--user[data-im-source='collab']") !== null, "C1 collab 投递卡片化（758 轨不回归）");
  const c1Bar = document.querySelector<HTMLElement>(".msg--user .im-source-card__text--folded");
  ok(c1Bar !== null, "C1 开关关: collab 长回执到达首帧即摘要条折叠（通用底门）");
  ok(!(c1Bar?.textContent ?? "").includes("boundary line 07"), "C1 折叠态正文不可见（只露首行预览）");
  const c1Toggle = document.querySelector<HTMLButtonElement>(".msg--user .im-source-card__fold-toggle");
  ok(c1Toggle !== null && c1Toggle.getAttribute("aria-expanded") === "false", "C1 展开钮初始收起");
  await click(c1Toggle!);
  ok((document.querySelector(".msg--user .im-source-card__text")?.textContent ?? "").includes("boundary line 07"), "C1 展开后全文可达（折叠态不丢内容）");
  await click(document.querySelector<HTMLButtonElement>(".msg--user .im-source-card__fold-toggle")!);
  ok(document.querySelector(".msg--user .im-source-card__text--folded") !== null, "C1 再次收起回摘要条");

  // C2: lark 形长文 → 摘要条（第三来源面，此前零折叠轨）。
  await render(<UserMessage id="tl2125c2" text={larkText(BODY14)} />);
  ok(document.querySelector(".msg--user[data-im-source='lark']") !== null, "C2 lark 信封卡片化");
  ok(document.querySelector(".msg--user .im-source-card__text--folded") !== null, "C2 lark 长文到达首帧即摘要条（任意来源口径）");
  const c2Toggle = document.querySelector<HTMLButtonElement>(".msg--user .im-source-card__fold-toggle");
  await click(c2Toggle!);
  ok((document.querySelector(".msg--user .im-source-card__text")?.textContent ?? "").includes("boundary line 14"), "C2 lark 展开全文可达");

  // C3: collab 短回执零回退。
  await render(<UserMessage id="tl2125c3" text={deliveryText(SHORT_COLLAB_BODY)} />);
  ok(document.querySelector(".msg--user .im-source-card__text--folded") === null, "C3 collab 短文不折叠（底门阈值下零回退）");
  ok((document.querySelector(".msg--user .im-source-card__text")?.textContent ?? "").includes("短回执"), "C3 短文全文直渲");
  ok(document.querySelector(".msg--user .im-source-card__fold-toggle") === null, "C3 短文无折叠控件");

  // C4: 合并形投递正文 → 卡内 MergedMessageBody（到达首帧 body 未渲染）。
  await render(<UserMessage id="tl2125c4" text={deliveryText(MERGED_BODY)} />);
  const c4Head = document.querySelector<HTMLElement>(".msg--user .im-source-card .msg-merged__head");
  ok(c4Head !== null, "C4 合并形正文卡内接 tl2108 合并折叠卡");
  ok(document.querySelector(".msg--user .msg-merged__body") === null, "C4 到达首帧 body 未渲染（无全文直出帧）");
  ok(document.querySelector(".msg--user .im-source-card__text--folded") === null, "C4 摘要条不叠加（一体不穿两件折叠）");
  ok(!(document.querySelector(".msg--user .im-source-card")?.textContent ?? "").includes("哨兵回执"), "C4 折叠态分段正文不泄漏");
  await click(c4Head!);
  ok((document.querySelector(".msg--user .msg-merged__body")?.textContent ?? "").includes("哨兵回执"), "C4 展开分段可达");

  // C5: 13 估算行 collab 正文开关关不折叠（底门下界对偶；10 行开关开早折叠
  // 由 task811 B6 钉）。
  await render(<UserMessage id="tl2125c5" text={deliveryText(BODY13)} />);
  ok(document.querySelector(".msg--user .im-source-card__text--folded") === null, "C5 collab 13 行开关关不折叠（底门 14 下界）");

  // ── D. ↪ steer 面 ────────────────────────────────────────────────────────
  // D1: 纯文本长引导 → clamp 首帧（此前全文直出）。
  await render(<SteerCard id="tl2125d1" text={`${STEER_NOTICE_PREFIX}${BODY14}`} />);
  const d1Fold = document.querySelector<HTMLElement>(".steer-line__bubble .msg-fold");
  ok(d1Fold?.getAttribute("data-msg-fold") === "clamped", "D1 steer 长引导到达首帧即 clamp");
  const d1Toggle = document.querySelector<HTMLButtonElement>(".steer-line__bubble .msg-fold__toggle");
  ok(d1Toggle !== null && d1Toggle.getAttribute("aria-expanded") === "false", "D1 折叠钮存在且初始收起");
  await click(d1Toggle!);
  ok(d1Fold?.getAttribute("data-msg-fold") === "open", "D1 点击展开");
  await click(document.querySelector<HTMLButtonElement>(".steer-line__bubble .msg-fold__toggle")!);
  ok(d1Fold?.getAttribute("data-msg-fold") === "clamped", "D1 二次点击重新折叠");

  // D2: 纯文本短引导零回退（tl2108 pin C + tl1235 DOM 钉同款：零包装）。
  await render(<SteerCard id="tl2125d2" text={`${STEER_NOTICE_PREFIX}${BODY13}`} />);
  ok(document.querySelector(".steer-line__bubble .msg-fold__toggle") === null, "D2 steer 13 行不折叠（零回退）");
  ok(document.querySelector(".steer-line__bubble .msg-fold") === null, "D2 短引导零包装（text 仍是气泡直接子元素，DOM 逐字节不变）");

  // D3: collab 长回执（↪ 面）开关关 → 摘要条底门。
  await render(<SteerCard id="tl2125d3" text={`${STEER_NOTICE_PREFIX}${deliveryText(BODY14)}`} />);
  ok(document.querySelector(".im-source-card--steer .im-source-card__text--folded") !== null, "D3 ↪ 面 collab 长回执开关关到达即摘要条（底门）");
  const d3Toggle = document.querySelector<HTMLButtonElement>(".im-source-card--steer .im-source-card__fold-toggle");
  await click(d3Toggle!);
  ok((document.querySelector(".im-source-card--steer .im-source-card__text")?.textContent ?? "").includes("boundary line 07"), "D3 ↪ 面展开全文可达");

  // D4: ↪ 面的 collab 卡携合并形正文 → 卡内合并折叠卡（到达态）。
  await render(<SteerCard id="tl2125d4" text={`${STEER_NOTICE_PREFIX}${deliveryText(MERGED_BODY)}`} />);
  ok(document.querySelector(".im-source-card--steer .msg-merged__head") !== null, "D4 ↪ 面 collab 卡合并形正文接合并折叠卡");
  ok(document.querySelector(".im-source-card--steer .msg-merged__body") === null, "D4 到达首帧 body 未渲染");
  ok(document.querySelector(".im-source-card--steer .im-source-card__text--folded") === null, "D4 摘要条不叠加");

  // D5: 普通合并体（非 collab 非 imSource）→ tl2108 轨回归。
  await render(<SteerCard id="tl2125d5" text={`${STEER_NOTICE_PREFIX}${MERGED_BODY}`} />);
  ok(document.querySelector(".steer-line__bubble .msg-merged__head") !== null, "D5 普通合并体走 tl2108 轨（气泡内标题栏）");

  // ── E. unapplied_steer notice 体 ─────────────────────────────────────────
  const noticeItem = (text: string) => ({
    kind: "notice",
    id: "n-tl2125",
    level: "warn",
    code: "unapplied_steer",
    text,
    createdAt: Date.now(),
  });
  await render(<NoticeCard item={noticeItem(BODY14) as never} />);
  const e1Fold = document.querySelector<HTMLElement>(".notice-line__body--unapplied-steer .msg-fold");
  ok(e1Fold?.getAttribute("data-msg-fold") === "clamped", "E1 未应用引导长文到达首帧即 clamp");
  const e1Toggle = document.querySelector<HTMLButtonElement>(".notice-line__body--unapplied-steer .msg-fold__toggle");
  ok(e1Toggle !== null, "E1 折叠钮存在");
  await click(e1Toggle!);
  ok(e1Toggle?.getAttribute("aria-expanded") === "true", "E1 点击展开");

  await render(<NoticeCard item={noticeItem(BODY13) as never} />);
  ok(document.querySelector(".notice-line__body--unapplied-steer .msg-fold__toggle") === null, "E2 未应用引导 13 行不折叠（零回退）");
  ok(document.querySelector(".notice-line__body--unapplied-steer .msg-fold") === null, "E2 短文零包装（notice DOM 逐字节不变）");

  // ── F. 到达时序（rx 装机 Q4 补充验收：06:37 到达瞬间首帧展开复发）────────
  // 「消息 append→组件挂载→首帧」全程 MutationObserver 观测：每一个 mutation
  // 批快照里折叠卡 body 都必须不存在（无任何一帧全文直出），append act 结束
  // 即折叠标题栏。R5 变异（MergedMessageBody useState(true)）会红本组断言
  // （破坏即红对偶，tl2108 golden 字节形态同源）。
  const observer = new dom.window.MutationObserver(() => {
    // 每个 mutation 批应用后的快照：body 一旦出现即记录违规。
    if (document.querySelector(".msg-merged__body") !== null) {
      (observer as unknown as { __bodySeen?: boolean }).__bodySeen = true;
    }
    // 全文帧的文本级证据：分段正文哨兵在任何 mutation 批里都不该出现在 DOM。
    if ((document.getElementById("root")?.textContent ?? "").includes("哨兵回执")) {
      (observer as unknown as { __fullTextSeen?: boolean }).__fullTextSeen = true;
    }
  });
  observer.observe(rootEl, { childList: true, subtree: true });

  // F1: 用户行 face——合并体「append」（首次 render 即挂载时机）。
  let o = observer as unknown as { __bodySeen?: boolean; __fullTextSeen?: boolean };
  o.__bodySeen = false as boolean; o.__fullTextSeen = false as boolean; // as boolean 防字面量窄化（运行时 observer 回调改值，TS 静态不可见——tl2123 同族 TS2367 判例）
  await render(<UserMessage id="tl2125f1" text={MERGED_BODY} />);
  ok(document.querySelector(".msg-merged__head") !== null, "F1 append→mount：首帧即合并折叠标题栏");
  ok(document.querySelector(".msg-merged__body") === null, "F1 首帧 body 未渲染（无全文帧）");
  ok(o.__bodySeen !== true, "F1 全部 mutation 批内 body 从未出现（挂载时序实测，非仅终态断言）");
  ok(o.__fullTextSeen !== true, "F1 全部 mutation 批内分段哨兵文本从未出现");

  // F2: collab 来源回信 ×2 特定形态（06:37 现场：投递文本内嵌 [合并消息 ×2]）。
  o.__bodySeen = false as boolean; o.__fullTextSeen = false as boolean; // as boolean 防字面量窄化（运行时 observer 回调改值，TS 静态不可见——tl2123 同族 TS2367 判例）
  await render(<UserMessage id="tl2125f2" text={deliveryText(MERGED_BODY)} />);
  ok(document.querySelector(".msg--user[data-im-source='collab'] .msg-merged__head") !== null, "F2 collab 回信×2 形态：卡内首帧即折叠标题栏");
  ok(document.querySelector(".msg-merged__body") === null, "F2 首帧 body 未渲染");
  ok(o.__bodySeen !== true && o.__fullTextSeen !== true, "F2 全部 mutation 批内无 body/无全文帧");

  // F3: ↪ steer 面同款到达时序。
  o.__bodySeen = false as boolean; o.__fullTextSeen = false as boolean; // as boolean 防字面量窄化（运行时 observer 回调改值，TS 静态不可见——tl2123 同族 TS2367 判例）
  await render(<SteerCard id="tl2125f3" text={`${STEER_NOTICE_PREFIX}${MERGED_BODY}`} />);
  ok(document.querySelector(".steer-line__bubble .msg-merged__head") !== null, "F3 ↪ 面合并体 append→mount 首帧即折叠");
  ok(document.querySelector(".steer-line__bubble .msg-merged__body") === null, "F3 首帧 body 未渲染");
  ok(o.__bodySeen !== true && o.__fullTextSeen !== true, "F3 全部 mutation 批内无 body/无全文帧");

  observer.disconnect();
} finally {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
  setCollabContactDirectory(null);
  resetCollabContactNamesForTest();
  setCollabAutoFold(undefined);
  dom.window.close();
}

console.log(`\n${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
