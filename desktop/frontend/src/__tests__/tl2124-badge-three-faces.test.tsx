// Run: node scripts/tsx-test.mjs src/__tests__/tl2124-badge-three-faces.test.tsx
//
// tl2124: 技能徽章三面接入（tl1947 新增缺口）——用户 20261209 拍板「三面都应
// 该有技能徽章」。tl1947 只接了回合内用户消息行（Message.tsx msg__rich-text
// 分支）；本套件钉三面接入与破坏即红对偶：
//
//   面 A（steer 面）: SteerCard 非 collab 非 merged 分支（SteerGuidanceBody）
//     —— steer 注入的技能指令（composer 把 slash 形态序列化进 durable steer
//     文本）渲染为普通文本 → 现在接同一提取器+同一 InvocationBadge。
//   面 B（合并消息卡）: MergedMessageBody 展开分段（tl2108 折叠载体）——
//     见 commit 2 节。
//   面 C（imSource 跨会话面）: Message.tsx:268 清空条件改造 + SteerCollabCard
//     —— 见 commit 3 节。
//
// 提取契约（tl1947 语义不变，全部三面共用）：steer/转发正文没有结构化
// display/submit 配对，只走 metadata 白名单的 leading-slash fallback——正文
// 以【已知技能命令】开头才出徽章；未知命令、路径形态、中段 slash 一律纯文本
// （白名单是转发散文不长出徽章的守卫，禁硬造）。

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { STEER_NOTICE_PREFIX } from "../lib/useController";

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

const SKILL_META = { "code-reviewer": { kind: "skill" as const } };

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
const { InvocationMetadataContext } = await import("../components/Message");
const { SteerCard, NoticeCard } = await import("../components/TranscriptCards");

const rootEl = document.getElementById("root")!;
let liveRoot: Root | null = null;
// faceA 包 metadata Provider——生产环境由 Transcript.tsx:854 全 transcript 包裹，
// 这里同构。context 经 Message.tsx 的 re-export 面导入（钉住历史 import 面）。
const render = async (node: React.ReactElement, metadata: Record<string, { kind: "skill" | "subagent"; color?: string }> = SKILL_META) => {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
  liveRoot = createRoot(rootEl);
  await act(async () => {
    liveRoot!.render(
      React.createElement(InvocationMetadataContext.Provider, { value: metadata },
        React.createElement(LocaleProvider, null, node)),
    );
    await new Promise((r) => setTimeout(r, 0));
  });
};
const click = async (el: Element) => {
  await act(async () => {
    el.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 0));
  });
};

console.log("\ntl2124 技能徽章三面接入（steer / 合并消息卡 / imSource）");

console.log("── 面 A：steer 注入面（SteerCard / SteerGuidanceBody）─────────────────");
{
  // A1 验收①：steer 注入技能指令 → 徽章渲染（正文 + 徽章同面）。
  await render(<SteerCard id="tl2124a" text={`${STEER_NOTICE_PREFIX}/code-reviewer 检查一下`} />);
  const badge = document.querySelector(".steer-line .steer-line__text .invocation-display--message.invocation-display--skill");
  ok(badge !== null, "A1 steer 注入 /code-reviewer → 徽章渲染在引导正文行内");
  ok((badge?.querySelector(".invocation-display__name")?.textContent ?? "") === "Code Reviewer", "A1 徽章名走 invocationLabel（Code Reviewer）");
  ok((document.querySelector(".steer-line__text")?.textContent ?? "").includes("检查一下"), "A1 徽章不吞正文（参数文本保留）");
  ok(badge?.querySelector("svg") !== null, "A1 技能徽章带 wand 图标");

  // A2 破坏即红对偶①：删掉 SteerGuidanceBody 的 InvocationRichText 接线，
  // 下面这条立即红（无徽章即 FAIL）。
  await render(<SteerCard id="tl2124a2" text={`${STEER_NOTICE_PREFIX}/code-reviewer 检查一下`} />, {});
  ok(document.querySelector(".steer-line__text .invocation-display") === null,
    "A2 空元数据表 → 无徽章（Provider 提供空表时保持纯文本，白名单守卫生效）");

  // A3 破坏即红对偶②：白名单守卫——白名单=Provider 里的 metadata 表（生产
  // 环境=Composer 从 Commands 构建的技能/子代理全集）。表里没有的名字一律
  // 纯文本：未知命令 / 路径形态 / 中段 slash 不出徽章。
  await render(<SteerCard id="tl2124a3u" text={`${STEER_NOTICE_PREFIX}/totally-unknown-cmd 参数`} />);
  ok(document.querySelector(".steer-line__text .invocation-display") === null,
    "A3 未知命令（不在 metadata 表）→ 纯文本（fallback 白名单拦截）");
  await render(<SteerCard id="tl2124a3p" text={`${STEER_NOTICE_PREFIX}/usr/local/bin/tool --flag`} />);
  ok(document.querySelector(".steer-line__text .invocation-display") === null,
    "A3 路径形态 /usr/... → 纯文本（未登记名不徽章）");
  await render(<SteerCard id="tl2124a3m" text={`${STEER_NOTICE_PREFIX}请先跑 /code-reviewer 再说`} />);
  ok(document.querySelector(".steer-line__text .invocation-display") === null,
    "A3 中段 slash → 纯文本（leading-slash 契约）");

  // A4 723 deferred 展开面：折叠占位行保持纯文本（首行预览），展开后徽章出现。
  await render(<SteerCard id="tl2124a4" text={`${STEER_NOTICE_PREFIX}/code-reviewer 检查一下\n第二行展开才可见`} deferred={true} />);
  ok(document.querySelector("button.steer-line__bubble--deferred") !== null, "A4 deferred 折叠占位按钮在");
  ok(document.querySelector(".steer-line__text .invocation-display") === null, "A4 折叠态不出徽章（首行预览保持纯文本）");
  const deferredButton = document.querySelector("button.steer-line__bubble--deferred");
  if (!deferredButton) throw new Error("deferred button missing");
  await click(deferredButton);
  const expandedBadge = document.querySelector(".steer-line__expanded .steer-line__text--expanded .invocation-display--message.invocation-display--skill");
  ok(expandedBadge !== null, "A4 展开态徽章渲染在 steer-line__expanded 内");
  ok((document.querySelector(".steer-line__expanded")?.textContent ?? "").includes("第二行展开才可见"), "A4 展开态正文完整");

  // A5 普通文本零回退：无 slash → 无徽章，正文逐字保留。
  await render(<SteerCard id="tl2124a5" text={`${STEER_NOTICE_PREFIX}记得补一份对照表再汇报`} />);
  ok(document.querySelector(".steer-line__text .invocation-display") === null, "A5 普通 steer 文本零回退（无徽章）");
  ok(document.querySelector(".steer-line__text")?.textContent === "记得补一份对照表再汇报", "A5 正文逐字保留（no-badge DOM 不变）");

  // A6 未应用引导 notice 面（NoticeCard unapplied_steer 分支共用
  // SteerGuidanceBody）：本地化前导语先行，slash 不居首 → 提取链不出徽章。
  // 边界钉：本断言钉住「前导语吞 leading-slash」的不可得形态——若未来在此面
  // 出徽章，必须先给前导语剥离的结构化通道（禁硬造启发式剥壳）。
  await render(
    <NoticeCard
      item={{
        kind: "notice",
        id: "n-tl2124",
        level: "warn",
        code: "unapplied_steer",
        text: `本条引导未能应用，因为当前回合在处理它之前已结束。如仍需要，请重新发送：\n/code-reviewer 检查一下`,
        createdAt: Date.now(),
      } as never}
    />,
  );
  ok(document.querySelector(".notice-line__text-body")?.textContent?.includes("/code-reviewer") === true,
    "A6 未应用引导块正文保留 slash 文本");
  ok(document.querySelector(".notice-line__text-body .invocation-display") === null,
    "A6 本地化前导语先行 → slash 不居首 → 无徽章（边界钉，禁启发式剥壳）");
}

console.log("── 面 B：合并消息卡展开分段（MergedMessageBody，tl2108 折叠载体）──────");
{
  // 现场同构合并体（Go mergeInboxEnvelope 字节形态）：段1 正文以已知技能
  // 命令开头，段2 纯文本——同一卡内徽章只落在 slash 段。
  const MERGED_WITH_SKILL = [
    "[合并消息 ×2]",
    "",
    "── 合并自 inbox 条目 seg-a（来源 collab:sc_aaa111） ──",
    "/code-reviewer 审查这条线",
    "",
    "── 合并自 inbox 条目 seg-b ──",
    "普通回执：没有技能指令。",
  ].join("\n");

  // B1 tl2108 折叠态守护不回归：默认折叠标题行（无分段文本/无徽章泄漏），
  // 标题行形态与 tl2124 前逐字节一致（机械计数行不加徽章）。
  await render(<SteerCard id="tl2124b" text={`${STEER_NOTICE_PREFIX}${MERGED_WITH_SKILL}`} />);
  const mergedHead = document.querySelector<HTMLElement>(".msg-merged__head");
  ok(mergedHead !== null, "B1 合并体仍折叠为标题行（tl2108 面不回归）");
  ok((mergedHead?.textContent ?? "").includes("[合并消息 ×2]"), "B1 折叠标题携带 ×N 计数");
  ok(document.querySelector(".msg-merged__body") === null, "B1 默认折叠——分段与徽章都不在折叠态泄漏");
  ok(mergedHead?.querySelector(".invocation-display") === null, "B1 折叠标题行不加徽章（机械计数行形态不变）");

  // B2 验收②：展开分段含技能 → 徽章；纯文本段不出徽章（同卡差异化）。
  await click(mergedHead!);
  const body = document.querySelector<HTMLElement>(".msg-merged__body");
  ok(body !== null, "B2 点击展开分段");
  const segmentBadges = document.querySelectorAll(".msg-merged__segment .msg__text .invocation-display--message.invocation-display--skill");
  ok(segmentBadges.length === 1, "B2 展开后恰好一段的技能徽章渲染（段1 /code-reviewer）");
  ok((segmentBadges[0]?.querySelector(".invocation-display__name")?.textContent ?? "") === "Code Reviewer", "B2 徽章名 Code Reviewer");
  const segmentTexts = Array.from(document.querySelectorAll(".msg-merged__segment .msg__text"));
  ok((segmentTexts[1]?.textContent ?? "") === "普通回执：没有技能指令。" && segmentTexts[1]?.querySelector(".invocation-display") === null,
    "B2 纯文本段零回退（无徽章、正文逐字）");

  // B3 tl2108 双态守护：二次点击重新折叠。
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  ok(document.querySelector(".msg-merged__body") === null, "B3 二次点击重新折叠（tl2108 toggle 不回归）");

  // B4 UserMessage 合并轨同面：任务258 载体（Message.tsx MergedMessageBody）
  // 徽章同款渲染——同一投递文本同一呈现（758 规则扩展到徽章）。
  const { UserMessage } = await import("../components/Message");
  await render(<UserMessage id="u-tl2124b" text={MERGED_WITH_SKILL} />);
  await click(document.querySelector<HTMLElement>(".msg-merged__head")!);
  const userBadges = document.querySelectorAll(".msg-merged__segment .msg__text .invocation-display--message.invocation-display--skill");
  ok(userBadges.length === 1, "B4 UserMessage 合并轨展开分段徽章同款（258 载体）");
}

console.log("── 面 C：imSource 跨会话面（Message.tsx 卡 + SteerCollabCard）────────");
{
  // tl2108 同构的跨会话投递文本（Go sessionCollabDeliveryText stamping），
  // 正文带技能指令。
  const FROM_ID = "sc_aaaa1111bbbb2222cccc3333";
  const TO_ID = "sc_dddd4444eeee5555ffff6666";
  const COLLAB_WITH_SKILL = [
    "[跨会话消息] 来自 contact_id=" + FROM_ID + " → 发至 contact_id=" + TO_ID + " (hop=1)",
    "",
    "/code-reviewer 帮我审查一下",
    "",
    "---",
    "会话线程：threadId=msg_01",
    "回复方式：完成后用 talk_to_session 回信到 contact_id=" + FROM_ID + "，hop 传 2。",
  ].join("\n");
  const IM_ENVELOPE_WITH_SKILL = [
    "[[reasonix-im]]",
    "provider=collab",
    "sender=" + FROM_ID,
    "chat=" + TO_ID,
    "[[/reasonix-im]]",
    "/code-reviewer 信封正文也接徽章",
  ].join("\n");

  // C1 验收③：collab 形态跨会话转发含技能 → 徽章渲染在卡内。
  const { UserMessage } = await import("../components/Message");
  await render(<UserMessage id="u-tl2124c" text={COLLAB_WITH_SKILL} />);
  const cardBadge = document.querySelector(".im-source-card .im-source-card__text .invocation-display--message.invocation-display--skill");
  ok(cardBadge !== null, "C1 collab 转发含 /code-reviewer → 卡内徽章渲染");
  ok((cardBadge?.querySelector(".invocation-display__name")?.textContent ?? "") === "Code Reviewer", "C1 徽章名 Code Reviewer");
  ok((document.querySelector(".im-source-card__text")?.textContent ?? "").includes("帮我审查一下"), "C1 徽章不吞正文");
  ok(document.querySelector(".im-source-card__head") !== null, "C1 卡头（IM 来源标识）形态不变");

  // C2 [[reasonix-im]] 信封形态同面。
  await render(<UserMessage id="u-tl2124c2" text={IM_ENVELOPE_WITH_SKILL} />);
  ok(document.querySelector(".im-source-card .im-source-card__text .invocation-display--message.invocation-display--skill") !== null,
    "C2 [[reasonix-im]] 信封形态徽章同款");

  // C3 破坏即红对偶：白名单守卫——正文路径形态/未知命令不出徽章（原清空
  // 守卫的误判担忧由白名单承接，而非全面清空）。
  await render(<UserMessage id="u-tl2124c3" text={"[跨会话消息] 来自 contact_id=" + FROM_ID + " → 发至 contact_id=" + TO_ID + "\n/usr/local/bin/tool --flag"} />);
  ok(document.querySelector(".im-source-card .invocation-display") === null, "C3 正文路径形态 → 纯文本（白名单承接原守卫职责）");

  // C4 SteerCollabCard 面（↪ 面的跨会话卡）：同一投递文本同一呈现。
  await render(<SteerCard id="tl2124c4" text={`${STEER_NOTICE_PREFIX}${COLLAB_WITH_SKILL}`} />);
  const steerCardBadge = document.querySelector(".im-source-card--steer .im-source-card__text .invocation-display--message.invocation-display--skill");
  ok(steerCardBadge !== null, "C4 ↪ 面跨会话卡徽章同款（758 两实体一致）");
  ok(document.querySelector(".im-source-card--steer .msg-merged") === null, "C4 collab 卡不吞合并折叠轨");

  // C5 tl1947 用户消息行守护不回归（徽章照旧 + 无提交配对不受面 C 影响）。
  await render(<UserMessage id="u-tl2124c5" text="/code-reviewer" submitText="/code-reviewer" />);
  ok(document.querySelector(".msg__rich-text .invocation-display--message.invocation-display--skill") !== null,
    "C5 tl1947 用户消息行徽章不回归（submit === display 路径）");
  await render(<UserMessage id="u-tl2124c5b" text="普通用户消息，无技能" submitText="普通用户消息，无技能" />);
  ok(document.querySelector(".msg__rich-text .invocation-display") === null, "C5 普通用户消息无徽章（零回退）");
}

try {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
} catch { /* harness teardown */ }

console.log(`\ntl2124 三面: ${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
assert.ok(true);
