// Run: node scripts/tsx-test.mjs src/__tests__/tl2485-steer-badge-convergence.test.tsx
//
// tl2485: steer 中调用技能——卡片不渲染技能徽章（复发族第 5 次收敛根修）。
//
// 机理定谳（本件实证，20261225）：
//   - tl2124 的 steer 面接线在基线 c751b9b 仍绿（36/36 复跑），tl2467 的
//     notice 路径改造对无引用 steer 是 head=null 零影响（剥头只在解析出
//     编号/指针头块时发生，slash 正文不命中）——「弄丢挂接」不成立；
//   - 真正的结构缺陷=组装点分裂：正常消息面（Message.tsx rich-text 分支）
//     自己 map 渲染 InvocationBadge（组装点①，display/submit 结构化配对
//     驱动、不依赖 metadata 白名单），steer/notice 面（TranscriptCards→
//     InvocationRichText，组装点②）只走 metadata 白名单 leading-slash
//     fallback（无结构化 submit 配对——steer 通道 EnqueueInboxSteerForTurn
//     硬编码 invocations=nil，tl2124 滚合信息自证）。两组装点条件不同，
//     每改一处丢另一处（tl1739→tl1802→tl1902→tl1970→tl2124→tl2467 六环）。
//   - tl2124 原面 A 测试没拦住的原因（假绿排查结论）：它是接线测试——
//     自供 SKILL_META Provider，接线在就绿；生产 metadata 断供/形态漂移
//     一概不可见（覆盖边界，非测试失效）。
//
// 本件收敛（c1）：segments→徽章的 JSX 组装全库只存在 InvocationRichText 的
// invocationSegmentsToNode 一份；Message.tsx rich-text 分支改调同一函数。
// 本测试件钉三件事：
//   R1 复现×1（稳定复现类）：steer 技能调用 → 徽章渲染，与正常调用同面
//      同表一致（验收①）；
//   R3 破坏即红对偶：空 metadata 表 → 无徽章（白名单守卫不删，删守卫=
//      转发散文长徽章）；@附件剥除后 slash 仍居首 → 徽章仍在；
//   R4/R5 收敛防复发钉（验收②的可执行化）：`<InvocationBadge` 直接 JSX
//      只允许出现在 InvocationRichText.tsx（消息面单一组装点）与
//      RichComposerInput.tsx（composer 输入 token 面，非消息组装、历史
//      域外）；Message.tsx 禁再出现 segments→徽章的直连 map。新增第四处
//      即红——这就是「grep InvocationBadge 的 map 渲染点，除
//      InvocationRichText 外零直接调用」长在门禁里的形态。

import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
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
const { SteerCard } = await import("../components/TranscriptCards");

const rootEl = document.getElementById("root")!;
let liveRoot: Root | null = null;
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

process.stdout.write("\ntl2485 steer 徽章收敛（单一组装点 + 复现 + 破坏即红）\n");

process.stdout.write("── R1 复现×1：steer 技能调用徽章渲染（与正常调用一致）────\n");
{
  // 验收①：steer 中调用技能 → 卡片渲染技能徽章（与 tl2124 面 A 同路径的
  // 独立复现件——tl2124 换代/移除时本件复现面不失守）。破坏实证：把
  // SteerGuidanceBody 的 InvocationRichText 接线摘除换回纯文本，本组即红。
  await render(<SteerCard id="tl2485r1" text={`${STEER_NOTICE_PREFIX}/code-reviewer 检查一下`} />);
  const badge = document.querySelector(".steer-line .steer-line__text .invocation-display--message.invocation-display--skill");
  ok(badge !== null, "R1 steer /code-reviewer → 徽章渲染在引导正文行内");
  ok((badge?.querySelector(".invocation-display__name")?.textContent ?? "") === "Code Reviewer", "R1 徽章名走 invocationLabel（Code Reviewer）");
  ok((document.querySelector(".steer-line__text")?.textContent ?? "").includes("检查一下"), "R1 徽章不吞正文");

  // 与正常调用一致：同一文本、同一 metadata 表，用户消息行 rich-text 面
  // 出同款徽章（c1 收敛后两面同一组装函数——正常面回归即红）。
  const { UserMessage } = await import("../components/Message");
  await render(<UserMessage id="tl2485r1u" text="/code-reviewer 检查一下" submitText="/code-reviewer 检查一下" />);
  const userBadge = document.querySelector(".msg__rich-text .invocation-display--message.invocation-display--skill");
  ok(userBadge !== null, "R1 正常调用 /code-reviewer → rich-text 面徽章同款（c1 收敛不回归）");
  ok((userBadge?.querySelector(".invocation-display__name")?.textContent ?? "") === "Code Reviewer", "R1 正常面徽章名一致");
}

process.stdout.write("── R3 破坏即红对偶：白名单守卫与 @剥除交互 ────────────────\n");
{
  // 对偶①：空 metadata 表 → 无徽章（生产断供形态=纯文本，白名单守卫是
  // 「转发散文不长徽章」的防线，禁删；tl2124 A2 同款守卫的本件复刻）。
  await render(<SteerCard id="tl2485r3e" text={`${STEER_NOTICE_PREFIX}/code-reviewer 检查一下`} />, {});
  ok(document.querySelector(".steer-line__text .invocation-display") === null,
    "R3 空 metadata 表 → steer 纯文本（白名单硬门守卫不删）");

  // 对偶②：@附件引用剥除后 slash 仍居首 → 徽章仍在（剥除器与提取器的
  // 交互回归面——parseAttachmentRefsForDisplay 先行，fallback 后行）。
  await render(<SteerCard id="tl2485r3a" text={`${STEER_NOTICE_PREFIX}/code-reviewer 检查 @.reasonix/attachments/shot.png`} />);
  ok(document.querySelector(".steer-line__text .invocation-display--skill") !== null,
    "R3 steer 带 @附件 → 剥除后 slash 仍居首 → 徽章仍在");
  ok((document.querySelector(".steer-line__text")?.textContent ?? "").includes("检查"), "R3 正文保留");
}

process.stdout.write("── R4/R5 收敛防复发钉（源码文本钉，新增即红）──────────────\n");
{
  // 收集 src 下全部 ts/tsx 源文件（测试运行 cwd=desktop/frontend）。
  const walk = (dir: string, out: string[] = []): string[] => {
    for (const entry of readdirSync(dir)) {
      const full = join(dir, entry);
      if (statSync(full).isDirectory()) walk(full, out);
      else if (/\.(ts|tsx)$/.test(entry)) out.push(full);
    }
    return out;
  };
  const srcDir = join(process.cwd(), "src");
  // 钉只扫生产源码——__tests__ 是断言载体（本文件字面量就含被钉 token），
  // 不在防回潮域内。
  const files = walk(srcDir).filter((file) => !file.includes("__tests__"));

  // 钉①（验收②可执行化）：`<InvocationBadge` 直接 JSX 全库只允许两处——
  // InvocationRichText.tsx（消息面单一组装点 invocationSegmentsToNode）与
  // RichComposerInput.tsx（composer 输入 token 面：可删除 chip，非消息
  // 渲染域，tl1947/tl2124 历史口径一致）。其余任何文件（含未来的
  // notice/卡片面）出现即红。
  const offenders = files
    .map((file) => ({ file, hits: readFileSync(file, "utf8").split("<InvocationBadge").length - 1 }))
    .filter(({ file, hits }) => hits > 0 && !file.endsWith("InvocationRichText.tsx") && !file.endsWith("RichComposerInput.tsx"))
    .map(({ file, hits }) => `${file}×${hits}`);
  ok(offenders.length === 0,
    "R4 <InvocationBadge 直接 JSX 只在 InvocationRichText/RichComposerInput 两处（新增即红）"
      + (offenders.length ? `；越界=${offenders.join(", ")}` : ""));
  const richTextHits = readFileSync(join(srcDir, "components", "InvocationRichText.tsx"), "utf8").split("<InvocationBadge").length - 1;
  ok(richTextHits === 1, "R4 InvocationRichText 内恰一处徽章 JSX（组装点唯一）");

  // 钉②：Message.tsx 禁再各自 map——c1 收敛后 rich-text 分支只调
  // invocationSegmentsToNode；直连 `invocationSegments.map(` 回潮即红。
  const messageSrc = readFileSync(join(srcDir, "components", "Message.tsx"), "utf8");
  ok(!messageSrc.includes("invocationSegments.map("),
    "R5 Message.tsx 无直连 segments map（组装点分裂禁回潮）");
  ok(messageSrc.includes("invocationSegmentsToNode(invocationSegments)"),
    "R5 Message.tsx rich-text 分支走共享组装函数");
}

try {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
} catch { /* harness teardown */ }

process.stdout.write(`\ntl2485 收敛: ${passed} checks passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
assert.ok(true);
