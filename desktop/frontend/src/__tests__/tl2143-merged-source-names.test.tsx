// Run: node scripts/tsx-test.mjs src/__tests__/tl2143-merged-source-names.test.tsx
//
// tl2143: 合并卡来源名三面补接（破坏即红）——任务462 collabContactNames 显示层
// 名字管线复用到 MergedMessageCard 的三个漏接面：
//  1. 标题面：单来源（same_sender 档形态）「… · 来自 <名>」/ 多来源（all 档）
//     「… · 来自 <名1>、<名2> 等 N 个会话」（N=去重来源数，列前 2 名防过长）；
//  2. 分段头面：`collab:sc_…`→会话名、inbox 条目 UUID 缩写前 8 位（hover 全量）；
//  3. 正文头面：成员投递文本 raw header `[跨会话消息] 来自 contact_id=…` 剥除，
//     人话化为与单条卡 msg.collabRoute 同款路由行（任务758/1566 先例）。
//
// 降级与收敛契约（462 既有语义，合并面同守）：查不到名 → 截短 id 绝不空白；
// 改名 → TTL 窗口内订阅推送就地收敛；完整 id 恒在 hover。投递文本不动。
//
// 折叠载体（tl2108）/徽章（tl2124）/折叠口径（tl2125）不在本件范围，由各自
// 套件守护；本套件断言全部落在标题/分段头/正文头三面。

import { JSDOM } from "jsdom";
import { registerHooks } from "node:module";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// TranscriptCards 拉了传递性 CSS import；tsx 无 asset loader，按 Vite 方式
// 重定向到共享 stub（tl2108 同款）。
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
  shortContactId,
} from "../lib/collabContactNames";
import { parseMergedSegmentMeta } from "../components/MergedMessageCard";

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

// 现场 id 形态（用户 20261209 截图）：25/27 位 sc_ id + 36 位 inbox UUID。
const SC_ONE = "sc_3ce3ba59beb6460805bf8476"; // 值守哨兵
const SC_TWO = "sc_7072abcd1234ef5678901234"; // fork开发-新18
const UUID_ONE = "47628574-908f-4d05-b0ff-9d0f4ea1c2d3";
const UUID_TWO = "8822a861-1234-4abc-9def-556677889900";

// same_sender 档形态：两段同源；段1 是完整投递文本（含 raw header + 元数据尾）。
const MERGED_SINGLE = [
  "[合并消息 ×2]",
  "",
  `── 合并自 inbox 条目 ${UUID_ONE}（来源 collab:${SC_ONE}） ──`,
  `[跨会话消息] 来自 contact_id=${SC_ONE} → 发至 contact_id=${SC_TWO} (hop=1)`,
  "",
  "正文甲：请查收对齐结论。",
  "",
  "---",
  "会话线程：threadId=msg_01",
  "",
  `── 合并自 inbox 条目 ${UUID_TWO}（来源 collab:${SC_ONE}） ──`,
  "哨兵回执：转线通知收到。",
].join("\n");

// all 档形态：两段来源互异（每段头各自解析本段 Source）。
const MERGED_MULTI = [
  "[合并消息 ×2]",
  "",
  `── 合并自 inbox 条目 ${UUID_ONE}（来源 collab:${SC_ONE}） ──`,
  "哨兵回执：第一段。",
  "",
  `── 合并自 inbox 条目 ${UUID_TWO}（来源 collab:${SC_TWO}） ──`,
  "新18回执：第二段。",
].join("\n");

// 完全无来源段（旧存量/无 Source 条目形态）。
const MERGED_LEGACY = [
  "[合并消息 ×2]",
  "",
  "── 合并自 inbox 条目 legacy-a ──",
  "旧存量：无来源段。",
  "",
  "── 合并自 inbox 条目 legacy-b ──",
  "旧存量二：也无来源段。",
].join("\n");

// 非 collab 来源（desktop）段形态——来源本就人类可读，原样透出。
const MERGED_DESKTOP = [
  "[合并消息 ×2]",
  "",
  "── 合并自 inbox 条目 47628574（来源 desktop） ──",
  "桌面段：本就人类可读。",
  "",
  "── 合并自 inbox 条目 legacy-b ──",
  "旧存量二：无来源段。",
].join("\n");

console.log("\ntl2143 merged source names（合并卡三面补接：标题/分段头/正文头）");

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
const headText = () => document.querySelector<HTMLElement>(".msg-merged__head")?.textContent ?? "";
const titleSourceEl = () => document.querySelector<HTMLElement>(".msg-merged__title-source");
const segmentHeads = () => Array.from(document.querySelectorAll<HTMLElement>(".msg-merged__segment-head"));
const routeEl = () => document.querySelector<HTMLElement>(".msg-merged__segment-route");
const seedNames = (rows: { contactId: string; title: string }[]) => {
  setCollabContactDirectory({ async ListAddressableSessions() { return rows; } });
  act(() => { rememberCollabContactNames(rows); });
};

try {
  // ── 0. 头解析单元（Go parseMergedSegmentHeader 显示侧孪生）───────────────
  ok(JSON.stringify(parseMergedSegmentMeta(`── 合并自 inbox 条目 ${UUID_ONE}（来源 collab:${SC_ONE}） ──`)) === JSON.stringify({ id: UUID_ONE, source: `collab:${SC_ONE}` }),
    "meta: canonical header (writer bytes, space before ──) decodes id+source");
  ok(JSON.stringify(parseMergedSegmentMeta("── 合并自 inbox 条目 i1（来源 collab:sc_1）──")) === JSON.stringify({ id: "i1", source: "collab:sc_1" }),
    "meta: task258-era fixture suffix without leading space still decodes");
  ok(JSON.stringify(parseMergedSegmentMeta("── 合并自 inbox 条目 x ──")) === JSON.stringify({ id: "x", source: "" }),
    "meta: source-less header decodes id with empty source");
  ok(parseMergedSegmentMeta("── 合并自 inbox 条目 （来源 x） ──") === null,
    "meta: empty id after source cut yields null (raw passthrough upstream)");
  ok(parseMergedSegmentMeta("普通正文行") === null,
    "meta: non-header line yields null");

  // ── A. 验收1 单来源标题（same_sender 档形态）+ 验收2 分段头 + 验收3 正文头 ──
  resetCollabContactNamesForTest();
  seedNames([{ contactId: SC_ONE, title: "值守哨兵" }, { contactId: SC_TWO, title: "fork开发-新18" }]);
  await render(<SteerCard id="tl2143a" text={`${STEER_NOTICE_PREFIX}${MERGED_SINGLE}`} />);
  ok(document.querySelector(".msg-merged__head") !== null, "A0 merged body folds to the title bar (tl2108 rail intact)");
  ok(headText().includes("[合并消息 ×2]"), "A1 mechanical ×N title preserved verbatim");
  ok(headText().includes("· 来自 值守哨兵"), "A1 single-source title renders the resolved session name");
  ok(!headText().includes("等"), "A1 single-source form never renders the multi-source tail");
  ok(titleSourceEl() !== null, "A1 title summary rides its own span (badge-free mechanical row kept)");
  ok(document.querySelector(".msg-merged__body") === null, "A0 collapsed by default (no leak of segments)");

  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  const bodyA = document.querySelector<HTMLElement>(".msg-merged__body")?.textContent ?? "";
  ok(!(bodyA.includes("[跨会话消息] 来自 contact_id=")), "A3 member raw delivery header is stripped from the body (验收3)");
  ok(routeEl() !== null, "A3 humanized route line replaces the raw header");
  ok((routeEl()?.textContent ?? "") === "来自 值守哨兵 → 发至 fork开发-新18",
    "A3 route line wording equals the single-face msg.collabRoute template");
  ok((routeEl()?.getAttribute("title") ?? "").includes(`contact_id=${SC_ONE}`) && (routeEl()?.getAttribute("title") ?? "").includes(`contact_id=${SC_TWO}`),
    "A3 route hover keeps both full contact_ids (462 hover contract)");
  ok(bodyA.includes("正文甲：请查收对齐结论。"), "A3 member body content survives the header strip");
  ok(bodyA.includes("会话线程：threadId=msg_01"), "A3 metadata tail stays verbatim (same presentation as the single face)");

  ok(bodyA.includes(`── 合并自 inbox 条目 ${UUID_ONE.slice(0, 8)}（来源 值守哨兵） ──`),
    "A2 segment head resolves the source name and abbreviates the UUID to 8 chars (验收2)");
  ok(!bodyA.includes("collab:sc_3ce3") && !bodyA.includes("sc_3ce3ba59beb6460805bf8476"),
    "A2 no bare sc_ id leaks into the segment head or body with names resolved");
  ok(!bodyA.includes("-908f-"), "A2 the full UUID never renders in text (8-char abbreviation only)");
  ok((segmentHeads()[0]?.getAttribute("title") ?? "").includes(UUID_ONE),
    "A2 segment head hover keeps the full raw header (full UUID + full source id)");

  // ── B. 验收1 多来源标题（all 档形态）+ 每段头各自解析本段 Source ──────────
  resetCollabContactNamesForTest();
  seedNames([{ contactId: SC_ONE, title: "值守哨兵" }, { contactId: SC_TWO, title: "fork开发-新18" }]);
  await render(<SteerCard id="tl2143b" text={`${STEER_NOTICE_PREFIX}${MERGED_MULTI}`} />);
  ok(headText().includes("· 来自 值守哨兵、fork开发-新18 等 2 个会话"),
    "B1 multi-source title lists the first two names plus the distinct-source count");
  ok((titleSourceEl()?.getAttribute("title") ?? "").includes(`contact_id=${SC_ONE}`) && (titleSourceEl()?.getAttribute("title") ?? "").includes(`contact_id=${SC_TWO}`),
    "B1 title summary hover keeps both full contact_ids");
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  const headsB = segmentHeads();
  ok((headsB[0]?.textContent ?? "").includes("（来源 值守哨兵）") && (headsB[1]?.textContent ?? "").includes("（来源 fork开发-新18）"),
    "B2 each segment head resolves its OWN segment source (all 档逐段解析)");
  ok((headsB[1]?.getAttribute("title") ?? "").includes(UUID_TWO), "B2 second segment hover keeps its own full UUID");

  // ── C. 验收2 空名单降级（破坏即红：462 既有降级路径不回退）─────────────────
  resetCollabContactNamesForTest();
  setCollabContactDirectory({ async ListAddressableSessions() { return []; } });
  await render(<SteerCard id="tl2143c" text={`${STEER_NOTICE_PREFIX}${MERGED_MULTI}`} />);
  ok(headText().includes(`· 来自 ${shortContactId(SC_ONE)}、${shortContactId(SC_TWO)} 等 2 个会话`),
    "C2 empty directory degrades to truncated ids, never blank (both surfaces stay alive)");
  ok((titleSourceEl()?.getAttribute("title") ?? "").includes(`contact_id=${SC_ONE}`),
    "C2 degraded title hover still carries the full contact_id");
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  const headsC = segmentHeads();
  ok((headsC[0]?.textContent ?? "").includes(`（来源 ${shortContactId(SC_ONE)}）`),
    "C2 segment head degrades to the truncated sc id");
  ok((headsC[0]?.getAttribute("title") ?? "").includes(UUID_ONE) && (headsC[0]?.getAttribute("title") ?? "").includes(`collab:${SC_ONE}`),
    "C2 degraded segment head hover keeps the full UUID and full source id");

  // C3 降级态的正文头：路由行降级截短 id，raw header 仍剥除。
  resetCollabContactNamesForTest();
  setCollabContactDirectory({ async ListAddressableSessions() { return []; } });
  await render(<SteerCard id="tl2143c3" text={`${STEER_NOTICE_PREFIX}${MERGED_SINGLE}`} />);
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  ok((routeEl()?.textContent ?? "") === `来自 ${shortContactId(SC_ONE)} → 发至 ${shortContactId(SC_TWO)}`,
    "C3 degraded route line uses the same 462 truncated-id fallback as the single face");
  ok(!(document.querySelector<HTMLElement>(".msg-merged__body")?.textContent ?? "").includes("[跨会话消息] 来自 contact_id="),
    "C3 raw delivery header stays stripped even without names");

  // ── D. 验收5 改名 TTL 收敛（462 既有语义，合并面同守）─────────────────────
  resetCollabContactNamesForTest();
  seedNames([{ contactId: SC_ONE, title: "值守哨兵" }, { contactId: SC_TWO, title: "fork开发-新18" }]);
  await render(<SteerCard id="tl2143d" text={`${STEER_NOTICE_PREFIX}${MERGED_MULTI}`} />);
  ok(headText().includes("值守哨兵"), "D1 pre-rename name renders");
  act(() => { rememberCollabContactNames([{ contactId: SC_ONE, title: "值守哨兵二代" }, { contactId: SC_TWO, title: "fork开发-新18" }]); });
  ok(headText().includes("值守哨兵二代") && !headText().includes("· 来自 值守哨兵、"),
    "D2 renamed title converges in place via the 462 subscription (no remount)");
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  ok((segmentHeads()[0]?.textContent ?? "").includes("值守哨兵二代"),
    "D2 renamed name also converges on the segment head");

  // ── E. 无来源/非 collab 来源段：摘要缺省与原样透出（零丢字）────────────────
  resetCollabContactNamesForTest();
  seedNames([{ contactId: SC_ONE, title: "值守哨兵" }]);
  await render(<SteerCard id="tl2143e" text={`${STEER_NOTICE_PREFIX}${MERGED_LEGACY}`} />);
  ok(headText() === "[合并消息 ×2]展开 2 条", "E1 fully source-less segments keep the legacy bare title (summary absent)");
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  const bodyE = document.querySelector<HTMLElement>(".msg-merged__body")?.textContent ?? "";
  ok(bodyE.includes("── 合并自 inbox 条目 legacy-a ──") && bodyE.includes("旧存量：无来源段。"),
    "E2 legacy segment header and body pass through verbatim");

  // E3 非 collab 来源（desktop）：原样透出且参与标题摘要（档位表口径：单名）。
  resetCollabContactNamesForTest();
  seedNames([{ contactId: SC_ONE, title: "值守哨兵" }]);
  await render(<SteerCard id="tl2143e3" text={`${STEER_NOTICE_PREFIX}${MERGED_DESKTOP}`} />);
  ok(headText().includes("· 来自 desktop"), "E3 non-collab source joins the title summary as-is");
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  ok((segmentHeads()[0]?.textContent ?? "").includes("── 合并自 inbox 条目 47628574（来源 desktop） ──"),
    "E3 non-collab source renders raw in the segment head (already human-readable)");
} finally {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
  setCollabContactDirectory(null);
  resetCollabContactNamesForTest();
}

console.log(`\n${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
