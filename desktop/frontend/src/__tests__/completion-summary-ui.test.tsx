// Run: tsx src/__tests__/completion-summary-ui.test.tsx

import { createTranscriptHarness } from "./transcript-dom-harness";
import type { Item } from "../lib/useController";
import type { WireCompletionSummary } from "../lib/types";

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

console.log("\ncompletion summary UI");

const harness = await createTranscriptHarness();
const changesOpens: (WireCompletionSummary | undefined)[] = [];
const earlierSummary = {
  preset: "balanced",
  verdict: "partial",
  mutations: 1,
  checks_passed: 2,
  checks_failed: 1,
  checks_suppressed: 0,
  review: "passed",
} satisfies WireCompletionSummary;
const laterSummary = {
  preset: "balanced",
  verdict: "partial",
  mutations: 3,
  checks_passed: 4,
  checks_failed: 0,
  checks_suppressed: 1,
  review: "passed",
} satisfies WireCompletionSummary;
type CompletionNotice = Extract<Item, { kind: "notice" }> & { completionSummary: WireCompletionSummary };
const completionNotice = (id: string, summary: WireCompletionSummary): CompletionNotice => ({
  kind: "notice",
  id,
  level: "warn",
  variant: "completion",
  title: "This turn still needs attention",
  text: "One or more checks did not pass. Review the changes before continuing.",
  action: "open_changes",
  completionSummary: summary,
});
const items: Item[] = [
  { kind: "user", id: "u1", text: "update it" },
  { kind: "assistant", id: "a1", text: "Updated.", reasoning: "", streaming: false },
  completionNotice("q1", earlierSummary),
  { kind: "user", id: "u2", text: "update it again" },
  { kind: "assistant", id: "a2", text: "Updated again.", reasoning: "", streaming: false },
  completionNotice("q2", laterSummary),
];

try {
  const verificationOpens: WireCompletionSummary[] = [];
  await harness.render(items, {
    running: false,
    onOpenChanges: (summary?: WireCompletionSummary) => { changesOpens.push(summary); },
    onOpenVerification: (summary: WireCompletionSummary) => { verificationOpens.push(summary); },
  });
    // tl2434（既有偶发修复）：vite 冷启动时字典晚于首轮断言到达（同
  // turn-result-notice-collapse 20261223 判例）——先等 NoticeCard 渲染出
  // 真实文案再断言（等不到 = 字典链路真红）。
  await harness.waitFor(() => {
    const text = harness.container.textContent ?? "";
    return text.includes("Turn result") && !text.includes("completion.changesUnknown");
  }, "i18n dictionary loaded (result notice shows real copy)");

ok(harness.container.textContent?.includes("Turn result"), "result stays visible outside the process fold");
  ok(harness.container.textContent?.includes("Change statistics unavailable"), "legacy mutations do not become file counts");
  ok(!harness.container.textContent?.includes("balanced"), "compact notice exposes no internal enum values");
  // 任务524: the notices default to a collapsed one-line summary; the actions
  // live behind the toggle, so expand both before exercising the entry points.
  const toggles = Array.from(harness.container.querySelectorAll<HTMLButtonElement>(".notice-line__summary-toggle"));
  ok(toggles.length === 2, "each completion notice renders a collapsible summary line");
  ok(toggles.every((node) => node.getAttribute("aria-expanded") === "false"), "completion notices start collapsed");
  for (const toggle of toggles) toggle.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await harness.flush();
  const button = Array.from(harness.container.querySelectorAll("button")).find((node) => node.textContent?.includes("View changes"));
  ok(button, "completion notice offers a View changes action");
  button?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await harness.flush();
  ok(changesOpens[0] === earlierSummary, "View changes delegates the clicked historical summary");
  const verifyButtons = Array.from(harness.container.querySelectorAll("button")).filter((node) => /View check details/.test(node.textContent ?? ""));
  ok(verifyButtons.length === 2, "each completion notice offers a Turn verification action");
  verifyButtons[0]?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  verifyButtons[1]?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await harness.flush();
  ok(verificationOpens[0] === earlierSummary, "an older notice opens its own turn summary");
  ok(verificationOpens[1] === laterSummary, "the latest notice opens its own turn summary");
} finally {
  await harness.unmount();
  await harness.close();
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
