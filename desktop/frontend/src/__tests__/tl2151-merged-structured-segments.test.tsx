// Run: node scripts/tsx-test.mjs src/__tests__/tl2151-merged-structured-segments.test.tsx
//
// tl2151（tl2143 方案 B 续件）破坏即红三对偶：
//  ① 降级逐字节一致——旧存量/历史行（无结构化 segments stamp）的合并卡渲染
//     与 tl2151 前逐字节一致（.msg-merged__body innerHTML 全量钉 + 新增类/
//     控件零出现）；
//  ② 结构化路径元数据保真——wire mergedSegments 随行时逐段继承单条渲染道：
//     foot 行（CardTime createdAtMs 毫秒保真 + CopyButton 剪贴板=剥头正文）
//     + 逐段折叠（tl2125 shouldFoldLongMessage 单一真相源：长段摘要条内容
//     离 DOM，展开/收起往返）；元数据缺字段的段逐字段降级（无时间仍可复制），
//     查不到元数据的段防御性按旧式样；
//  ③ 编辑通道禁用——容器内按钮集合恰为 {容器头折叠, 段折叠钮, 复制钮}，
//     零编辑/重发/随附控件（tl2150 #9 口径：逐条重放=剥壳重投，本件不扩）。
//
// 数据面 Go 半边（Extra stamp 保真/只加不改/投递链线程化）由
// internal/control/inbox_merge_segments_tl2151_test.go +
// internal/eventwire/wire_merged_tl2151_test.go 钉。

import { JSDOM } from "jsdom";
import { registerHooks } from "node:module";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// TranscriptCards 拉了传递性 CSS import；tsx 无 asset loader，按 Vite 方式
// 重定向到共享 stub（tl2108/tl2143 同款）。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css") || specifier.endsWith(".svg")) {
      return nextResolve("./asset-stub-for-tests.ts", { ...context, parentURL: import.meta.url });
    }
    return nextResolve(specifier, context);
  },
});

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

// 现场形态 id（tl2143 同款族）。
const SC_ONE = "sc_3ce3ba59beb6460805bf8476";
const SC_TWO = "sc_7072abcd1234ef5678901234";
const ID_ONE = "47628574-908f-4d05-b0ff-9d0f4ea1c2d3";
const ID_TWO = "8822a861-1234-4abc-9def-556677889900";
const ID_THREE = "aabbccdd-1234-4abc-9def-556677889900";

// 段一：collab 投递形态（raw header + 正文）；段二：长普通段（≥14 估算行，
// 触发 tl2125 逐段折叠门）；段三：短普通段（不折叠）。
const LONG_LINE = "fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc";
const MERGED_TEXT = [
  "[合并消息 ×3]",
  "",
  `── 合并自 inbox 条目 ${ID_ONE}（来源 collab:${SC_ONE}） ──`,
  `[跨会话消息] 来自 contact_id=${SC_ONE} → 发至 contact_id=${SC_TWO} (hop=1)`,
  "",
  "正文甲：请查收对齐结论。",
  "",
  `── 合并自 inbox 条目 ${ID_TWO} ──`,
  Array.from({ length: 20 }, (_, i) => `${LONG_LINE} ${String(i).padStart(2, "0")}`).join("\n"),
  "",
  `── 合并自 inbox 条目 ${ID_THREE}（来源 desktop） ──`,
  "正文丙：短段不折叠。",
].join("\n");

const T_ONE = 1765265940000;
const T_THREE = 1766300000000;
// 段二故意缺 createdAtMs/intent（task 1106 展平叶段降级形态）；段一/三全字段。
const META = [
  { id: ID_ONE, source: `collab:${SC_ONE}`, intent: "followup", createdAtMs: T_ONE },
  { id: ID_TWO, source: "" },
  { id: ID_THREE, source: "desktop", createdAtMs: T_THREE },
];
const META_JSON = JSON.stringify(META);
// 结构化卡内查不到元数据的段（异常形态防御）。
const PARTIAL_META = JSON.stringify([{ id: ID_ONE, createdAtMs: T_ONE }]);

console.log("\ntl2151 merged structured segments（破坏即红三对偶）");

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { pretendToBeVisual: true, url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
// 剪贴板 spy（tl2144 同款）：CopyButton 第一层通道。
const clipboardWrites: string[] = [];
Object.defineProperty(dom.window.navigator, "clipboard", {
  configurable: true,
  value: { writeText: async (text: string) => { clipboardWrites.push(text); } },
});
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
const { MergedMessageBody, parseMergedMessage, parseMergedSegmentsV1 } = await import("../components/MergedMessageCard");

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
const expandMerged = async () => {
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
};
const bodyEl = () => document.querySelector<HTMLElement>(".msg-merged__body")!;
const segments = () => Array.from(document.querySelectorAll<HTMLElement>(".msg-merged__segment"));

// ① 的逐字节钉：降级路径 .msg-merged__body 的 innerHTML（探针实录，见交付
// 报告「破坏即红实锤」节）。改动降级路径的任何字节 → 此断言红。
const LEGACY_BODY_HTML = `<div class="msg-merged__segment"><div class="msg-merged__segment-head" title="── 合并自 inbox 条目 47628574-908f-4d05-b0ff-9d0f4ea1c2d3（来源 collab:sc_3ce3ba59beb6460805bf8476） ──">── 合并自 inbox 条目 47628574（来源 sc_3ce3ba59b…8476） ──</div><div class="msg-merged__segment-route" data-transcript-selection-ignore="true" title="contact_id=sc_3ce3ba59beb6460805bf8476 → contact_id=sc_7072abcd1234ef5678901234">来自 sc_3ce3ba59b…8476 → 发至 sc_7072abcd1…1234</div><div class="msg__text">正文甲：请查收对齐结论。</div></div><div class="msg-merged__segment"><div class="msg-merged__segment-head" title="── 合并自 inbox 条目 8822a861-1234-4abc-9def-556677889900 ──">── 合并自 inbox 条目 8822a861 ──</div><div class="msg__text">fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 00
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 01
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 02
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 03
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 04
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 05
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 06
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 07
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 08
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 09
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 10
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 11
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 12
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 13
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 14
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 15
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 16
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 17
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 18
fold-measure-line aaaaaaaaaa bbbbbbbbbb cccccccccc 19</div></div><div class="msg-merged__segment"><div class="msg-merged__segment-head" title="── 合并自 inbox 条目 aabbccdd-1234-4abc-9def-556677889900（来源 desktop） ──">── 合并自 inbox 条目 aabbccdd（来源 desktop） ──</div><div class="msg__text">正文丙：短段不折叠。</div></div>`;

try {
  // ── 0. parseMergedSegmentsV1 两形态读口 ─────────────────────────────────
  ok(parseMergedSegmentsV1(undefined) === null, "read: undefined stamp → null (legacy rows)");
  ok(parseMergedSegmentsV1("") === null, "read: empty stamp → null");
  ok(parseMergedSegmentsV1("not json {") === null, "read: garbage stamp → null (never throw)");
  ok(parseMergedSegmentsV1("[]") === null, "read: empty array → null");
  ok(parseMergedSegmentsV1('{"id":"x"}') === null, "read: non-array JSON → null");
  const parsed = parseMergedSegmentsV1(META_JSON);
  ok(Array.isArray(parsed) && parsed.length === 3, "read: valid stamp → array");
  ok(parseMergedSegmentsV1('[{"id":"a"},"str",3]')?.length === 1, "read: non-object entries filtered");

  // ── ① 降级逐字节一致（破坏即红：任何降级路径 DOM 变化即红）───────────────
  await render(<MergedMessageBody merged={parseMergedMessage(MERGED_TEXT)!} />);
  await expandMerged();
  const legacyHtml = bodyEl().innerHTML;
  if ((LEGACY_BODY_HTML as string) === "PROBE") {
    // 探针模式：打印实录 HTML 供钉入（首跑用，钉入后此分支永不触发）。
    console.log("PROBE legacy body innerHTML >>>\n" + legacyHtml + "\n<<< PROBE END");
  }
  ok(legacyHtml === LEGACY_BODY_HTML, "① legacy body innerHTML is byte-identical to the pinned pre-tl2151 output");
  ok(document.querySelector(".msg-merged__segment-foot") === null, "① legacy: no segment foot row");
  ok(document.querySelector(".msg-merged__segment-folded") === null, "① legacy: no per-segment fold summary bar");
  ok(document.querySelector(".msg-merged__segment-toggle") === null, "① legacy: no per-segment fold toggle");
  ok(document.querySelector(".msg-merged__segment-preview") === null, "① legacy: no per-segment preview line");
  ok(document.querySelector(".msg-merged__segment-copy") === null, "① legacy: no per-segment copy button");
  const legacyTexts = Array.from(document.querySelectorAll<HTMLElement>(".msg__text")).map((el) => el.textContent ?? "");
  ok(legacyTexts.some((text) => text.includes(`${LONG_LINE} 19`)), "① legacy: long segment renders in full (no per-segment fold on the degraded path)");

  // ── ② 结构化路径：foot 行保真 + 逐段折叠（tl2125 单一真相源）──────────────
  await render(<MergedMessageBody merged={parseMergedMessage(MERGED_TEXT)!} segmentsMeta={parseMergedSegmentsV1(META_JSON)} />);
  await expandMerged();
  const segs = segments();
  ok(segs.length === 3, "② structured: all three segments render");

  // 段一（collab 投递形态，全字段元数据）：foot 行时间毫秒保真 + 复制拷剥头正文。
  const seg1Foot = segs[0]?.querySelector<HTMLElement>(".msg-merged__segment-foot");
  ok(seg1Foot !== null, "② segment with meta renders its foot row");
  const seg1Time = seg1Foot?.querySelector<HTMLTimeElement>("time");
  ok(seg1Time?.getAttribute("datetime") === new Date(T_ONE).toISOString(),
    `② foot time carries createdAtMs with ms fidelity (${seg1Time?.getAttribute("datetime")})`);
  clipboardWrites.length = 0;
  await click(seg1Foot!.querySelector<HTMLElement>(".msg-merged__segment-copy")!);
  ok(clipboardWrites.length === 1 && clipboardWrites[0] === "正文甲：请查收对齐结论。",
    "② copy button writes the header-stripped member body to the clipboard (single-face source.text contract)");

  // 段二（长段，元数据缺时间字段）：tl2125 门触发摘要条——内容离 DOM；
  // foot 逐字段降级=只剩复制钮（无 time 元素），复制照常可用。
  const seg2 = segs[1]!;
  ok(seg2.querySelector(".msg-merged__segment-folded") !== null, "② long segment folds by its own length (tl2125 threshold)");
  ok(seg2.querySelector(".msg__text") === null, "② folded segment keeps its body OUT of the DOM (summary-bar rail)");
  const seg2Preview = seg2.querySelector<HTMLElement>(".msg-merged__segment-preview")?.textContent ?? "";
  ok(seg2Preview === `${LONG_LINE} 00`, "② folded preview shows exactly the first display line");
  const seg2Foot = seg2.querySelector<HTMLElement>(".msg-merged__segment-foot");
  ok(seg2Foot !== null && seg2Foot.querySelector("time") === null && seg2Foot.querySelector(".msg-merged__segment-copy") !== null,
    "② per-field degradation: meta without createdAtMs renders copy-only foot (no fake time)");

  // 展开段二 → 正文出现 + 收起钮；再收起 → 摘要条回来（往返）。
  await click(seg2.querySelector<HTMLElement>(".msg-merged__segment-toggle")!);
  const seg2Expanded = segments()[1]!;
  ok(seg2Expanded.querySelector(".msg__text") !== null, "② expanding the segment brings its body back");
  ok((seg2Expanded.querySelector<HTMLElement>(".msg__text")?.textContent ?? "").includes(`${LONG_LINE} 19`), "② expanded long segment renders in full");
  ok(seg2Expanded.querySelector(".msg-merged__segment-toggle")?.getAttribute("aria-expanded") === "true", "② expanded toggle reports aria-expanded=true");
  await click(segments()[1]!.querySelector<HTMLElement>(".msg-merged__segment-toggle")!);
  ok(segments()[1]!.querySelector(".msg-merged__segment-folded") !== null, "② collapse returns the segment to the summary bar");

  // 段三（短段）：不折叠、foot 带自身时间（desktop 段——文本派生路径拿不到的时间）。
  const seg3 = segments()[2]!;
  ok(seg3.querySelector(".msg-merged__segment-folded") === null, "② short segment never folds (its own length decides)");
  ok(seg3.querySelector(".msg__text")?.textContent === "正文丙：短段不折叠。", "② short segment body renders verbatim");
  ok(seg3.querySelector<HTMLTimeElement>("time")?.getAttribute("datetime") === new Date(T_THREE).toISOString(),
    "② desktop-source segment still gets its structured time (the field text parsing cannot derive)");

  // 防御降级：结构化卡内查不到元数据的段按旧式样（无 foot 无折叠）。
  await render(<MergedMessageBody merged={parseMergedMessage(MERGED_TEXT)!} segmentsMeta={parseMergedSegmentsV1(PARTIAL_META)} />);
  await expandMerged();
  const partialSegs = segments();
  ok(partialSegs[0]?.querySelector(".msg-merged__segment-foot") !== null, "② partial meta: known segment keeps the structured faces");
  ok(partialSegs[1]?.querySelector(".msg-merged__segment-foot") === null && partialSegs[1]?.querySelector(".msg__text") !== null,
    "② unknown segment degrades to the legacy style (no foot, full text, no fold)");

  // ── ③ 编辑通道禁用（破坏即红：容器内出现任何编辑/重发控件即红）─────────────
  const { UserMessage } = await import("../components/Message");
  await render(<UserMessage id="u2151" text={MERGED_TEXT} mergedSegments={META_JSON} />);
  await expandMerged();
  ok(document.querySelector(".msg__body")?.hasAttribute("data-transcript-selectable") === true,
    "② via UserMessage: the selectable root marker survives (划选 marker 链不断)");
  ok(document.querySelector(".msg-merged__segment-foot") !== null, "② via UserMessage: the structured faces ride the wire prop end-to-end");
  assertNoEditControls("③ structured card via UserMessage");
  await render(<UserMessage id="u2151b" text={MERGED_TEXT} />);
  await expandMerged();
  assertNoEditControls("③ legacy card via UserMessage");
  await render(<MergedMessageBody merged={parseMergedMessage(MERGED_TEXT)!} segmentsMeta={parseMergedSegmentsV1(META_JSON)} />);
  await expandMerged();
  assertNoEditControls("③ structured card direct");
} finally {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
}

// ── helpers ───────────────────────────────────────────────────────────────

/** ③ 容器内按钮白名单断言：恰为 容器头折叠/段折叠/复制 三类；零 textarea、
 * 零编辑表单。出现任何白名单外按钮（编辑/重发/随附）即红。 */
function assertNoEditControls(label: string) {
  const merged = document.querySelector<HTMLElement>(".msg-merged")!;
  const buttons = Array.from(merged.querySelectorAll("button"));
  const ALLOWED = new Set(["msg-merged__head", "msg-merged__segment-toggle", "copybtn"]);
  const rogue = buttons.filter((b) => !b.className.split(/\s+/).some((cls) => ALLOWED.has(cls)));
  ok(rogue.length === 0, `${label}: every container button is head-toggle / segment-toggle / copy (rogue=${rogue.map((b) => b.className).join("|") || "none"})`);
  ok(merged.querySelectorAll("textarea").length === 0, `${label}: no textarea inside the container (edit draft never lives here)`);
  ok(merged.querySelectorAll(".msg-edit").length === 0, `${label}: no edit form inside the container`);
}

console.log(`\n${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
