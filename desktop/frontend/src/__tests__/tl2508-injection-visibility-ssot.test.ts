// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2508-injection-visibility-ssot.test.ts
// tl2508：折叠分类器消费 SSOT 生成件的一致性钉。
//
// 前端折叠分类器（lib/hostProtocolNotice.ts）不再持有手工镜像数组，锚点表
// 全部来自 injectionVisibility.generated.json（= internal/injectionvisibility/
// rules.json 字节级生成件）。本文件以生成件为期望表逐条验证分类器行为：
// action != visible 的锚点命中 → 折叠；visible 类 → 不折叠。GC 端经
// serve GET /injection-visibility 读同一份 rules.json（checksum 一致），
// 三端同值。

import data from "../lib/injectionVisibility.generated.json";
import { hostProtocolNoticeBody, isHostProtocolNoticeText } from "../lib/hostProtocolNotice";

let passed = 0;
let failed = 0;

function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

interface Entry {
  id: string;
  action: string;
  codes?: string[];
  leads?: string[];
  tags?: string[];
}

const rules = data as { version: number; injections: Entry[] };

console.log("\ntl2508：注入可见性 SSOT 一致性（前端面）");

// ① 验收③·类1 —— compaction briefing（hidden）：泄漏面必须折叠。
ok(
  isHostProtocolNoticeText(
    "Compact the preceding conversation prefix into a durable resume briefing.\n## Standing facts",
  ),
  "compaction_briefing(hidden) lead 命中折叠",
);
// ② 验收③·类2 —— host 引导（folded）：notice 行折叠成条。
ok(
  isHostProtocolNoticeText("↪ [Feedback inbox nudge] 有 2 条待领取反馈"),
  "host_guidance(folded) lead（含 ↪ 前缀）命中折叠",
);
// ③ 验收③·类3 —— steer（visible）：完整可见不折叠。
ok(
  isHostProtocolNoticeText(
    "[Mid-turn steer queued by the user. Do not treat this as a new task; use it only as additional guidance for the current task after completing the current step.]\n改用只读方式排查",
  ) === false,
  "steer(visible) lead 不折叠",
);
// ④ decision-patterns 历史块（folded，tl2133 形态）仍折叠——回归钉。
ok(
  isHostProtocolNoticeText(
    '<decision-patterns>\n决策索引…\n</decision-patterns>\n\n---\n\n用户消息：\n正文',
  ),
  "host_transient_block(folded) tag 命中折叠",
);
// ⑤ tl2501 消费面锚点：<compaction-summary> 标签折叠（GC 渲染同读本规则）。
ok(
  isHostProtocolNoticeText("<compaction-summary>\n摘要正文…\n</compaction-summary>"),
  "compaction_summary_tag(folded) tag 命中折叠",
);
// ⑥ 用户正文提及标签名不误伤（tag 锚点要求开标签形态）。
ok(
  isHostProtocolNoticeText("帮我对比 compaction-summary 与 session-context 这两个标签的用法") === false,
  "普通正文提及标签名不命中",
);
// ⑦ ↪ 前缀剥离语义保持。
ok(hostProtocolNoticeBody("↪ 正文") === "正文", "↪ 前缀剥离");
// ⑧ 空文本不折叠。
ok(isHostProtocolNoticeText("") === false, "空文本不命中");

// ⑨ 表驱动全量扫描：生成件每条 folded/hidden 锚点至少一个样本命中折叠，
// visible 条目锚点不折叠——分类器与 SSOT 逐条对齐，防单点漏配。
let anchorChecks = 0;
for (const entry of rules.injections ?? []) {
  const shouldFold = entry.action !== "visible";
  for (const lead of entry.leads ?? []) {
    const folded = isHostProtocolNoticeText(lead + "\n后续正文");
    if (folded !== shouldFold) {
      failed += 1;
      process.stdout.write(`  FAIL  ${entry.id}(${entry.action}) lead 未按 action 折叠: ${lead.slice(0, 40)}…\n`);
    } else {
      anchorChecks += 1;
    }
  }
  for (const tag of entry.tags ?? []) {
    const folded = isHostProtocolNoticeText(`<${tag} v="1">\n块正文\n</${tag}>`);
    if (folded !== shouldFold) {
      failed += 1;
      process.stdout.write(`  FAIL  ${entry.id}(${entry.action}) tag 未按 action 折叠: <${tag}>\n`);
    } else {
      anchorChecks += 1;
    }
  }
}
process.stdout.write(`  PASS  表驱动锚点全量对齐 ${anchorChecks} 条\n`);
passed += 1;

// ⑩ 生成件在位且带三类代表注入（端点/前端/桌面同读的契约面）。
const byId = new Map((rules.injections ?? []).map((entry) => [entry.id, entry]));
ok(
  byId.get("compaction_briefing")?.action === "hidden" &&
    byId.get("host_guidance")?.action === "folded" &&
    byId.get("steer")?.action === "visible",
  "生成件三类代表 action 契约在位",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
