// Run: tsx src/__tests__/tl2436-result-dock-collapse.test.tsx
//
// tl2436 验收①②：本轮结果收拢分层，保留失败提示与待验证事项。
//   ① 完成汇报卡（助手文本尾部的结构化 report）默认折叠为一行——首层不再
//     与「本轮结果」折叠头叠两张大卡；展开后四字段（交付物/变更/验证/未做）
//     全部可达，助手原文正文不动。
//   ② 本轮结果卡展开层集中展示「尚待验证事项」（receipt.gaps/risks）——
//     不再只藏在「查看检查详情」弹层里。
//   反例钉（破坏即红）：
//   - 零用例（verifications 全 noTests）不得显示「检查通过」（tl2392 语义）；
//   - 检查失败必须首层文案可见「失败」（failed）。

import { createTranscriptHarness } from "./transcript-dom-harness";
import { turnCheckState, turnCheckText } from "../lib/turnResult";
import type { Item } from "../lib/useController";
import type { TurnChanges, WireCompletionSummary } from "../lib/types";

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

// ---------- 纯函数层：零用例不绿 / 失败提示保留（反例钉） ----------

console.log("\ntl2436 检查状态语义（零用例不绿 / 失败保留）——tl2392 既有语义复验钉");

const noTestsSummary = {
  preset: "balanced", verdict: "complete", mutations: 1,
  checks_passed: 0, checks_failed: 0, checks_suppressed: 0, review: "none",
  receipt: {
    verdict: "complete",
    verifications: [
      { command: "go build ./...", passed: true, exitCode: 0, noTests: true },
      { command: "node scripts/check.mjs", passed: true, exitCode: 0, noTests: true },
    ],
  },
} as unknown as WireCompletionSummary;
ok(turnCheckState(noTestsSummary).status === "no_tests", "反例：全部零用例（命令退出成功）状态=no_tests，不是 passed");
ok(!/passed/i.test(turnCheckText(noTestsSummary, (k) => String(k))), "反例：零用例文案不含 passed");

const failedSummary = {
  preset: "balanced", verdict: "partial", mutations: 1,
  checks_passed: 0, checks_failed: 1, checks_suppressed: 0, review: "none",
  receipt: {
    verdict: "partial",
    verifications: [
      { command: "go test ./...", passed: false, exitCode: 1 },
    ],
  },
} as unknown as WireCompletionSummary;
ok(turnCheckState(failedSummary).status === "failed", "检查失败状态=failed");
ok(/failed/i.test(turnCheckText(failedSummary, (k) => String(k))), "失败提示文案可见（failed 不被吞）");

// ---------- 组件层 ----------

const assistantBody = [
  "文档已更新，装机验证还没做。补了搜索和引用的验收步骤。",
  "交付物: 验收说明、测试清单",
  "变更: 补充搜索与引用的复测步骤",
  "验证: 已回读文档",
  "未做/风险: 待装机复核",
].join("\n");

const diff: TurnChanges = {
  id: "0:1", turn: 0, coverage: "partial",
  files: [
    { path: "验收说明.md", kind: "modify", added: 44, removed: 0 },
    { path: "测试清单.md", kind: "create", added: 18, removed: 0 },
  ],
  added: 62, removed: 0, reasons: ["部分文件未纳入统计"],
};

const summary = {
  preset: "balanced", verdict: "partial", mutations: 2,
  checks_passed: 0, checks_failed: 0, checks_suppressed: 0, review: "none",
  turnId: "t1", checkpointTurn: 0,
  receipt: {
    verdict: "partial", diff,
    gaps: [{ kind: "manual_verification", detail: "装机验证还没做" }],
    risks: ["待装机复核"],
  },
} as unknown as WireCompletionSummary;

const items: Item[] = [
  { kind: "user", id: "u1", text: "更新两份验收文档，告诉我还差什么。" },
  { kind: "assistant", id: "a1", text: assistantBody, reasoning: "", streaming: false },
  { kind: "notice", id: "q1", level: "info", variant: "completion", title: "Turn result", text: "body", action: "open_changes", completionSummary: summary },
] as Item[];

const harness = await createTranscriptHarness();
try {
  await harness.render(items, {
    running: false,
    onOpenChanges: () => {},
    onOpenVerification: () => {},
    onRewind: () => {},
  });

  // 字典异步预载（判例：20261223 locale 假红）——先等真实文案上屏。
  await harness.waitFor(() => {
    const text = harness.container.textContent ?? "";
    return text.includes("Completion report") || text.includes("完成汇报");
  }, "i18n 字典加载（完成汇报标题上屏）");

  console.log("\ntl2436 完成汇报卡折叠化 + 结果展开层待验证事项");

  const report = harness.container.querySelector(".completion-report");
  ok(report !== null, "完成汇报卡挂载");

  // ① 默认折叠：details.open=false（jsdom 里关闭 details 的内容仍在 DOM，
  // 浏览器可见性由 open 属性驱动——以 open 断言折叠态，等价首层无正文）。
  const reportToggle = report?.querySelector("summary, button") as HTMLElement | null;
  ok(reportToggle !== null, "完成汇报卡首层是可展开开关");
  ok(
    report instanceof harness.dom.window.HTMLDetailsElement && report.open === false,
    "默认折叠（details.open=false，首层不展开四字段正文）",
  );
  ok(/Completion report|完成汇报/.test(report?.textContent ?? ""), "折叠态标题行可见");

  // 展开后四字段全部可达（内容不丢，助手原文正文独立在上）。
  reportToggle?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await harness.flush();
  ok((report instanceof harness.dom.window.HTMLDetailsElement && report.open === true), "点击后展开（details.open=true）");
  ok((report?.querySelector("dl") != null), "展开后渲染字段列表");
  const reportText = report?.textContent ?? "";
  for (const field of ["验收说明、测试清单", "补充搜索与引用的复测步骤", "已回读文档", "待装机复核"]) {
    ok(reportText.includes(field), `展开后字段内容可达：「${field}」`);
  }

  // ② 本轮结果卡：折叠头保留改动+检查结论；展开层含待验证事项。
  const toggle = () => harness.container.querySelector<HTMLButtonElement>(".notice-line__summary-toggle");
  await harness.waitFor(() => {
    const text = toggle()?.textContent ?? "";
    return text.length > 0 && !text.includes("notice.");
  }, "i18n 字典加载（本轮结果折叠头上屏）");
  ok(Boolean(toggle()), "本轮结果折叠头渲染");
  ok(/check/i.test(toggle()?.textContent ?? ""), "折叠头保留检查结论（首层失败/未记录可见通道）");

  toggle()?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await harness.flush();
  const expanded = harness.container.querySelector(".notice-line__expanded");
  ok(expanded !== null, "本轮结果展开");
  ok(
    (expanded?.textContent ?? "").includes("装机验证还没做"),
    "展开层集中展示尚待验证事项（gaps 摘要在卡内，不只在弹层）",
  );
  ok(
    (expanded?.textContent ?? "").includes("待装机复核"),
    "展开层含风险行（risks）",
  );

  // 无 gaps 的结果：展开层不渲染空容器。
  const summaryNoGaps = { ...summary, receipt: { ...summary.receipt, gaps: [], risks: [] } } as unknown as WireCompletionSummary;
  await harness.render([
    { kind: "user", id: "u2", text: "again" },
    { kind: "assistant", id: "a2", text: "done", reasoning: "", streaming: false },
    { kind: "notice", id: "q2", level: "info", variant: "completion", title: "Turn result", text: "body", action: "open_changes", completionSummary: summaryNoGaps },
  ] as Item[], {
    running: false,
    onOpenChanges: () => {},
    onOpenVerification: () => {},
    onRewind: () => {},
  });
  const toggle2 = harness.container.querySelector<HTMLButtonElement>(".notice-line__summary-toggle");
  toggle2?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await harness.flush();
  const expanded2 = harness.container.querySelector(".notice-line__expanded");
  ok(
    expanded2 !== null && !(expanded2.textContent ?? "").includes("装机验证还没做"),
    "无 gaps 时展开层不渲染待验证容器",
  );
} finally {
  await harness.unmount();
  await harness.close();
}

process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exitCode = 1;
