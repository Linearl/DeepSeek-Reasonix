// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2149-imsource-provider-fold.test.tsx
//
// tl2149（tl2129 盘点 #1 剩余 T3）：lark/feishu/weixin imSource 卡折叠补面。
//
// 定谳（20261209 核实）：T3 的生产折叠面已由 tl2125 滚合（784075d316 →
// 95924ee5f7）落位——Message.tsx 的 imFoldFloorCandidate（!imMerged &&
// shouldFoldLongMessage）是 provider 无关的通用底门，parseImSourceMessage
// 收任意 provider 信封，摘要条渲染分支同样 provider 无关；tl2125 套件 C2 已
// 钉 lark 形长文首帧摘要条。tl2129 报告 T3 行与「仍缺」结论基于滚合前基线
// 4d32be4fb3（07:08，早于滚合 07:43），对 imSource 底门漏核。
//
// 本文件只补 tl2149 验收单上 tl2125 未显式覆盖的证据格（纯测试件，零生产改
// 动——底门单一真相源纪律：不新增任何阈值判断，全部断言踩在
// shouldFoldLongMessage 既有 14 行档上）：
//  G1/G2: feishu / weixin 形长文（14 估算行）到达首帧即摘要条（lark 由
//         tl2125 C2 钉，本件补齐报告 T3 点名的另两 provider）；
//  G3: feishu 长文展开全文可达（折叠态不丢内容）；
//  G4-G6: lark/feishu/weixin 短文（13 估算行，阈值下界对偶）零回退——
//         全文直渲、无摘要条、无折叠控件（<14 行永不折叠断言）。
//
// 破坏即红映射：拆 imSource 摘要条底门（shouldFoldLongMessage 恒 false）→
// G1/G2 红（tl2125 C1/C2/D3 同批红）；复底门 → 全绿。红证已执行并记录于
// 交付报告 包147-交付-tl2149-20261209.md。

import { JSDOM } from "jsdom";
import { registerHooks } from "node:module";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// TranscriptCards 拉了传递性 CSS import；tsx 无 asset loader，按 Vite 方式
// 重定向到共享 stub（758/811/2108/2125 同款）。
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

// ── 边界样本：与 tl2125 同款（每行 ~30 ASCII 单位，恰 1 估算行，13/14 卡阈值）──
const boundaryLines = (n: number): string =>
  Array.from({ length: n }, (_, i) => `boundary line ${String(i + 1).padStart(2, "0")} plain ascii filler`).join("\n");
const BODY13 = boundaryLines(13);
const BODY14 = boundaryLines(14);

// imSource 信封（[[reasonix-im]] 元数据块 + 正文）。provider/label/sender/chat
// 形态对齐 bridgeBrowserMock 既有投递样例（provider=lark+label=Feishu / Lark、
// provider=weixin+label=微信）；feishu 作独立 provider id 直通同一信封。
const imEnvelope = (provider: string, label: string, sender: string, chat: string, body: string): string =>
  [
    "[[reasonix-im]]",
    `provider=${provider}`,
    `label=${label}`,
    `sender=${sender}`,
    `chat=${chat}`,
    "[[/reasonix-im]]",
    body,
  ].join("\n");

console.log("\ntl2149 imSource provider 折叠补面（feishu/weixin 长卡首帧摘要条 + 三 provider 短卡零回退）");

// ── DOM 装置（tl2125 同款）────────────────────────────────────────────────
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

try {
  // ── G. 长卡到达即折叠（feishu/weixin 补面；lark 见 tl2125 C2）─────────────
  // G1: feishu 形长文 → 首帧摘要条（此前盘点 T3 点名的永不折叠面之一）。
  await render(<UserMessage id="tl2149g1" text={imEnvelope("feishu", "飞书", "ou_feishu_001", "p2p 会话", BODY14)} />);
  ok(document.querySelector(".msg--user[data-im-source='feishu']") !== null, "G1 feishu 信封卡片化");
  const g1Bar = document.querySelector<HTMLElement>(".msg--user .im-source-card__text--folded");
  ok(g1Bar !== null, "G1 feishu 长文到达首帧即摘要条（14 行底门，任意来源口径）");
  ok(!(g1Bar?.textContent ?? "").includes("boundary line 07"), "G1 折叠态正文不可见（只露首行预览）");
  const g1Toggle = document.querySelector<HTMLButtonElement>(".msg--user .im-source-card__fold-toggle");
  ok(g1Toggle !== null && g1Toggle.getAttribute("aria-expanded") === "false", "G1 展开钮初始收起");
  await click(g1Toggle!);
  ok((document.querySelector(".msg--user .im-source-card__text")?.textContent ?? "").includes("boundary line 14"), "G3 feishu 展开全文可达（折叠态不丢内容）");

  // G2: weixin 形长文 → 首帧摘要条。
  await render(<UserMessage id="tl2149g2" text={imEnvelope("weixin", "微信", "wxid_wx_001", "单聊", BODY14)} />);
  ok(document.querySelector(".msg--user[data-im-source='weixin']") !== null, "G2 weixin 信封卡片化");
  ok(document.querySelector(".msg--user .im-source-card__text--folded") !== null, "G2 weixin 长文到达首帧即摘要条（14 行底门）");

  // ── G4-G6. 短卡零回退（13 估算行=阈值下界对偶；<14 行永不折叠断言）───────
  const shortCases: Array<[string, string, string, string]> = [
    ["lark", "Feishu / Lark", "ou_mock_user_001", "p2p 会话"],
    ["feishu", "飞书", "ou_feishu_001", "p2p 会话"],
    ["weixin", "微信", "wxid_wx_001", "单聊"],
  ];
  for (const [provider, label, sender, chat] of shortCases) {
    await render(<UserMessage id={`tl2149-short-${provider}`} text={imEnvelope(provider, label, sender, chat, BODY13)} />);
    ok(document.querySelector(".msg--user .im-source-card__text--folded") === null, `G4 ${provider} 短文（13 估算行）不折叠（底门阈值下界）`);
    ok((document.querySelector(".msg--user .im-source-card__text")?.textContent ?? "").includes("boundary line 01"), `G5 ${provider} 短文全文直渲`);
    ok(document.querySelector(".msg--user .im-source-card__fold-toggle") === null, `G6 ${provider} 短文无折叠控件（DOM 零变化）`);
  }
} finally {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
  dom.window.close();
}

console.log(`\n${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
