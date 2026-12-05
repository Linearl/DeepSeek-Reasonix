// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1927-subagent-detail-messaging.test.tsx
// tl1927 任务面板子代理详情补输入框 + 过时文案退役 contract under test。
//
// tl1953 r2 口径升级（用户 20261203：子代理=对话，输入收拢到主区）：详情面
// 的输入框按 B′ 方案退役为指向主区的文案提示，发送通道收拢到主区回放 tab
// （App.SendSubagentMessage 同一通道）。本文件随之改钉「降级后」的合同：
// 1. 运行中子代理（带 ref + sessionPath）：详情面不渲染任何输入框
//    （0 input/textarea），只渲染指向主区的提示（data-subagent-send-hint）；
//    列表/状态查看（预览、过程流、只读脚注）原样保留；
// 2. 语义守卫（只读态）：已结束子代理（done / error / stopped）绝不渲染
//    输入框，且「已结束」脚注指向主区（tl1950 唤醒续跑口径）；
// 3. 破坏即红对偶用例：
//    - 无 ref 的运行中子代理不渲染输入框、不渲染提示，也不误报「已结束」；
//    - 三语（zh / zh-TW / en）过时文案彻底退役（「无法接收消息」随 tl1950
//      唤醒口径退役；「请使用任务面板或底部任务胶囊」随输入收拢退役）；
//    - App.tsx 接线静态断言：发送桥唯一落点 = 主区回放 tab
//      （SubagentReplayTab onSendMessage={capsuleSendSubagentMessage}），
//      面板/胶囊不再接输入桥；「主 pane 替换」旧形态（primarySubagentReplay）
//      不再出现在 App.tsx。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}
function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

const { buildSubagentDirectory } = await import("../lib/subagentDirectory");
const { SubagentsDockPanel, setDockLivePollMsForTests } = await import("../components/SubagentsDockPanel");
const { LocaleProvider } = await import("../lib/i18n");
const { zh } = await import("../locales/zh");
const { zhTW } = await import("../locales/zh-TW");
const { en } = await import("../locales/en");
await import("react");
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");

import type { Item } from "../lib/useController";
import type { HistoryMessage } from "../lib/types";

type ToolItem = Extract<Item, { kind: "tool" }>;

let seq = 0;
function subagentTool(overrides: Partial<ToolItem> = {}): ToolItem {
  seq += 1;
  return {
    kind: "tool",
    id: `call-1927-${seq}`,
    name: "task",
    args: '{"prompt":"检查任务面板"}',
    readOnly: false,
    status: "running",
    startedAt: 10_000,
    ...overrides,
  };
}

const flush = async (ms = 20) => {
  await act(async () => {
    await new Promise((resolveFn) => setTimeout(resolveFn, ms));
  });
};

console.log("\ntl1927 (tl1953 r2 口径) right-dock detail: input demoted to main-area pointer");

// 1. Running entry with ref + sessionPath: zero inputs, main-area hint, view surface intact.
{
  // Park poll far away; this file pins the demotion shape, not the live cadence.
  setDockLivePollMsForTests(600_000);
  const readCalls: Array<[string, string]> = [];
  const onReadSubagent = async (sessionPath: string, ref: string): Promise<HistoryMessage[]> => {
    readCalls.push([sessionPath, ref]);
    return [
      { role: "user", content: "初始任务" },
      { role: "assistant", content: "正在分析" },
    ] as HistoryMessage[];
  };

  const runningItem = subagentTool({
    id: "s-run-1",
    status: "running",
    subagentProgress: {
      phase: "responding",
      reasoning: "",
      text: "",
      notice: "",
      lastActivityAt: 11_000,
      truncated: false,
      startedAt: 10_000,
      ref: "sa_run_1927",
    },
  });

  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
      directory: buildSubagentDirectory([runningItem]),
     
      sessionPath: "C:/sessions/parent.jsonl",
      onReadSubagent,
    })));
  });

  await act(async () => {
    (container.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
  });
  await flush();

  const hint = container.querySelector('[data-subagent-send-hint="true"]');
  ok(hint !== null && (hint.textContent ?? "").length > 0, "running: main-area pointer hint renders in place of the retired composer");
  eq(container.querySelectorAll("input, textarea").length, 0, "running: zero input/textarea elements (inputs converge on the main-area replay tab)");
  eq(container.querySelector(".capsule-panel__mail"), null, "running: no mail composer in the detail view");
  eq(readCalls.length, 1, "running: transcript read/view surface still wired");
  eq(
    container.querySelector(".subagents-panel__live")?.getAttribute("data-subagents-live-state"),
    "ready",
    "running: status view (process stream) stays intact after the demotion",
  );

  await act(async () => { root.unmount(); });
  container.remove();
  setDockLivePollMsForTests(2000);
}

// 2. Semantic guard across all terminal statuses (done / error / stopped): never render inputs,
//    and the ended footnote points at the main area (tl1950 wake wording keeps 已结束).
{
  const terminalStatuses: Array<ToolItem["status"]> = ["done", "error", "stopped"];
  for (const status of terminalStatuses) {
    const item = subagentTool({
      status,
      subagentProgress: {
        phase: status === "done" ? "completed" : status === "error" ? "failed" : "cancelled",
        reasoning: "",
        text: "",
        notice: "",
        lastActivityAt: 12_000,
        truncated: false,
        startedAt: 10_000,
        ref: `sa_ended_${status}`,
      },
    });
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
        directory: buildSubagentDirectory([item]),
       
        sessionPath: "C:/sessions/parent.jsonl",
        onReadSubagent: async () => [],
      })));
    });
    await act(async () => {
      (container.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
    });
    await flush();
    eq(container.querySelectorAll("input, textarea").length, 0, `guard(${status}): zero inputs on ended subagent`);
    ok(container.querySelector(".subagents-panel__readonly") !== null, `guard(${status}): ended notice renders`);
    ok(container.querySelector('[data-subagent-send-hint="true"]') !== null, `guard(${status}): main-area pointer hint renders`);
    await act(async () => { root.unmount(); });
    container.remove();
  }
}

// 3. Adversarial / dual cases: ref-less running child renders neither input nor hint.
{
  const reflessRunning = subagentTool({ status: "running", subagentProgress: undefined });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
      directory: buildSubagentDirectory([reflessRunning]),
     
      sessionPath: "C:/sessions/parent.jsonl",
    })));
  });
  await act(async () => {
    (container.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
  });
  await flush();
  eq(container.querySelectorAll("input, textarea").length, 0, "dual(ref-less running): renders zero inputs (cannot address mailbox without ref)");
  eq(container.querySelector('[data-subagent-send-hint="true"]'), null, "dual(ref-less running): no main-area hint either (opening in main cannot address it)");
  eq(container.querySelector(".subagents-panel__readonly"), null, "dual(ref-less running): never falsely says the running subagent has ended");
  await act(async () => { root.unmount(); });
  container.remove();
}

// 4. Three-locale obsolete-copy retirement audit (zh / zh-TW / en).
{
  const obsoletePatterns = [
    "不提供输入",
    "不提供輸入",
    "there is no input",
    "尚未提供",
    "not available yet",
    "不提供任何输入框",
    "不提供任何輸入框",
    "offers no input",
    // tl1953 r2: retired with the demotion / wake semantics.
    "无法接收消息",
    "無法接收訊息",
    "cannot receive messages",
    "请使用任务面板或底部任务胶囊",
    "請使用任務面板或底部任務膠囊",
    "use the Tasks panel or the bottom task capsule",
  ];
  const checkedKeys = [
    "subagentPanel.detailReadOnly",
    "subagentPanel.replayReadOnly",
    "subagentPanel.sendFromMainHint",
    // tl2053 B1：settings.subagentDetailHint 随实验室页退役出词表（键级退役
    // 由 tl1425 退役零残留钉承接，此处只钉面板内条目键）。
  ] as const;
  const dicts = [
    ["zh", zh],
    ["zh-TW", zhTW],
    ["en", en],
  ] as const;
  for (const [lang, dict] of dicts) {
    for (const key of checkedKeys) {
      const value = dict[key];
      ok(typeof value === "string" && value.length > 0, `locale(${lang}): ${key} is non-empty`);
      for (const bad of obsoletePatterns) {
        ok(!value.includes(bad), `locale(${lang}): ${key} retired obsolete phrase "${bad}"`);
      }
    }
  }
  ok(zh["subagentPanel.detailReadOnly"].includes("已结束"), "locale(zh): detailReadOnly still states the subagent has ended");
  ok(zhTW["subagentPanel.detailReadOnly"].includes("已結束"), "locale(zh-TW): detailReadOnly still states the subagent has ended");
  ok(en["subagentPanel.detailReadOnly"].toLowerCase().includes("ended"), "locale(en): detailReadOnly still states the subagent has ended");
  // 新提示必须真实指向主区出口（「在主区打开」按钮的同名文案）。
  ok(zh["subagentPanel.sendFromMainHint"].includes("在主区打开"), "locale(zh): sendFromMainHint points at the main-area entry");
  ok(zhTW["subagentPanel.sendFromMainHint"].includes("在主區打開"), "locale(zh-TW): sendFromMainHint points at the main-area entry");
  ok(en["subagentPanel.sendFromMainHint"].includes("main area"), "locale(en): sendFromMainHint points at the main-area entry");
  // 回放面徽章/脚注不再自称只读（输入框就在下方）。
  ok(!zh["subagentPanel.replayBadge"].includes("只读") && !zh["subagentPanel.replayBadge"].includes("唯讀"), "locale(zh): replayBadge no longer claims read-only");
  ok(!zh["subagentPanel.replayReadOnly"].includes("只读视图") && !zh["subagentPanel.replayReadOnly"].includes("唯讀視圖"), "locale(zh): replayReadOnly footnote no longer claims a read-only view");
  ok(zh["subagentPanel.replayReadOnly"].includes("下方输入框"), "locale(zh): replayReadOnly footnote points at the composer below");
  ok(zhTW["subagentPanel.replayReadOnly"].includes("下方輸入框"), "locale(zh-TW): replayReadOnly footnote points at the composer below");
  ok(en["subagentPanel.replayReadOnly"].toLowerCase().includes("below"), "locale(en): replayReadOnly footnote points at the composer below");
}

// 5. Static wiring check (破坏即红): the send bridge's ONLY landing is the main-area
//    replay tab; the old "primary pane swap" form must never reappear.
{
  const here = dirname(fileURLToPath(import.meta.url));
  const appSrc = readFileSync(resolve(here, "../App.tsx"), "utf-8");
  ok(
    appSrc.includes('onSendMessage={capsuleSendSubagentMessage}'),
    "wiring: App.tsx passes capsuleSendSubagentMessage to the replay tab (SubagentReplayTab)",
  );
  ok(
    appSrc.includes("<SubagentReplayTab"),
    "wiring: App.tsx renders the replay tab component",
  );
  ok(
    !appSrc.includes("primarySubagentReplay"),
    "break-red: the tl1664 primary-pane swap form (primarySubagentReplay) never reappears in App.tsx",
  );
  ok(
    !appSrc.includes("primarySubagentReplay ?? primaryTrajectory"),
    "break-red: the replay surface is never spliced back into the primary pane chain",
  );
  ok(
    !appSrc.includes("onCapsuleSendSubagentMessage") && !appSrc.includes("onSendMessage={onSendMessage}"),
    "wiring: dock panel / capsule no longer receive a send bridge (inputs demoted)",
  );
  ok(
    appSrc.includes("openSubagentReplayTab({"),
    "wiring: onOpenInMain opens a replay tab via openSubagentReplayTab",
  );
  ok(
    !appSrc.includes("Boolean(subagentReplay)"),
    "break-red: the composer readOnly channel is never keyed on a replay-surface-open state again",
  );
  const dockSrc = readFileSync(resolve(here, "../components/SubagentsDockPanel.tsx"), "utf-8");
  ok(
    !dockSrc.includes("SubagentMailComposer"),
    "wiring: SubagentsDockPanel no longer mounts the mail composer",
  );
  const composerSrc = readFileSync(resolve(here, "../components/Composer.tsx"), "utf-8");
  ok(
    !composerSrc.includes("onCapsuleSendSubagentMessage"),
    "wiring: Composer no longer threads a capsule send bridge",
  );
}

console.log(`\n  tl1927: ${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
