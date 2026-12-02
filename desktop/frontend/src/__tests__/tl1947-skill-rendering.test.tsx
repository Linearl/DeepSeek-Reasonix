// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1947-skill-rendering.test.tsx
//
// tl1947 acceptance & fail-red regression suite:
//   Gap 1: UserMessage InvocationBadge renders even when submit === display (or submitText omitted)
//   Gap 2: run_skill renders dedicated SkillActivationRow (flat, non-expandable, wand icon + name + status)
//          and breaks tool-group / tool-batch streams without regressing task/explore subagent cards.

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act, createElement, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { invocationSegmentsFromMessage, type InvocationMetadataMap } from "../lib/invocationDisplay";
import { skillActivationName, streamingToolSubject, subjectOf } from "../lib/tools";
import { isBatchedReadOnlyTool } from "../lib/searchTranscript";
import { toolGroupKind } from "../components/ToolGroup";
import { resolveToolCardDefaultOpen } from "../lib/transcriptRowGeometry";
import {
  buildTranscriptRowBlocks,
  buildTurnModels,
  NO_LIVE,
  type FoldMap,
  type ToolItem,
} from "../lib/transcriptRows";
import type { Item } from "../lib/useController";
import { LocaleProvider } from "../lib/i18n";
import { InvocationMetadataContext, UserMessage } from "../components/Message";
import { ToolCard } from "../components/ToolCard";
import { SkillActivationRow } from "../components/SkillActivationRow";
import "../components/editors/HljsCode";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

const settle = () => new Promise<void>((resolve) => setImmediate(resolve));

function makeTool(patch: Partial<ToolItem> & { id: string; name: string }): ToolItem {
  return {
    kind: "tool",
    args: "{}",
    readOnly: false,
    status: "done",
    ...patch,
  };
}

async function mountNode(element: ReactNode) {
  const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", {
    url: "http://localhost/",
    pretendToBeVisual: true,
  });
  Object.assign(globalThis, {
    window: dom.window,
    document: dom.window.document,
    Node: dom.window.Node,
    Element: dom.window.Element,
    HTMLElement: dom.window.HTMLElement,
    Event: dom.window.Event,
    MouseEvent: dom.window.MouseEvent,
    IS_REACT_ACT_ENVIRONMENT: true,
    requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
    cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
  });
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(createElement(LocaleProvider, null, element));
    await settle();
  });
  return {
    root,
    async cleanup() {
      await act(async () => root.unmount());
      dom.window.close();
    },
  };
}

// ── 1. Gap 1: invocationSegmentsFromMessage when submit === display ───────────
{
  const meta: InvocationMetadataMap = {
    "code-reviewer": { kind: "skill" },
    "plugin:tdd-helper": { kind: "skill" },
    explore: { kind: "subagent" },
  };

  // Fail-red: bare no-arg skill with submit === display must still yield an invocation segment.
  const bare = invocationSegmentsFromMessage("/code-reviewer", "/code-reviewer", meta);
  assert.equal(bare.length, 1);
  assert.equal(bare[0]?.type, "invocation");
  if (bare[0]?.type === "invocation") {
    assert.equal(bare[0].invocation.name, "code-reviewer");
    assert.equal(bare[0].invocation.label, "Code Reviewer");
    assert.equal(bare[0].invocation.kind, "skill");
  }

  // Short args including a file path with slashes must NOT drop the badge when submit === display.
  const withPath = invocationSegmentsFromMessage(
    "/code-reviewer check src/components/ToolCard.tsx",
    "/code-reviewer check src/components/ToolCard.tsx",
    meta,
  );
  assert.equal(withPath.length, 2);
  assert.equal(withPath[0]?.type, "invocation");
  assert.equal(withPath[1]?.type, "text");
  if (withPath[1]?.type === "text") {
    assert.equal(withPath[1].content, "check src/components/ToolCard.tsx");
  }

  // Omitted submitText (hydrated/direct display) restores plugin-qualified skill badge too.
  const qualified = invocationSegmentsFromMessage("/plugin:tdd-helper", undefined, meta);
  assert.equal(qualified.length, 1);
  assert.equal(qualified[0]?.type, "invocation");
  if (qualified[0]?.type === "invocation") {
    assert.equal(qualified[0].invocation.source, "plugin");
    assert.equal(qualified[0].invocation.label, "Tdd Helper");
  }

  // Consecutive leading invocations with submit === display.
  const consecutive = invocationSegmentsFromMessage(
    "/code-reviewer /explore audit",
    "/code-reviewer /explore audit",
    meta,
  );
  assert.deepEqual(
    consecutive.map((seg) => (seg.type === "invocation" ? `[${seg.invocation.name}]` : seg.content)),
    ["[code-reviewer]", "[explore]", "audit"],
  );

  // Negative guards: unknown commands, mid-text slash tokens, and prose slashes stay plain text.
  const unknown = invocationSegmentsFromMessage("/unknown-cmd", "/unknown-cmd", meta);
  assert.deepEqual(unknown, [{ type: "text", content: "/unknown-cmd", start: 0 }]);

  const midText = invocationSegmentsFromMessage("please run /code-reviewer soon", "please run /code-reviewer soon", meta);
  assert.deepEqual(midText, [{ type: "text", content: "please run /code-reviewer soon", start: 0 }]);

  const proseSlash = invocationSegmentsFromMessage("compare a/b", "compare a/b", meta);
  assert.deepEqual(proseSlash, [{ type: "text", content: "compare a/b", start: 0 }]);
}

// ── 2. Gap 1 DOM: UserMessage renders InvocationBadge when submit === display ─
{
  const meta: InvocationMetadataMap = { "code-reviewer": { kind: "skill" } };
  const ui = await mountNode(
    createElement(
      InvocationMetadataContext.Provider,
      { value: meta },
      createElement(UserMessage, { text: "/code-reviewer", submitText: "/code-reviewer" }),
    ),
  );
  try {
    const badge = document.querySelector(".invocation-display--message.invocation-display--skill");
    assert.ok(badge, "UserMessage must render InvocationBadge when submit === display");
    assert.equal(badge.querySelector(".invocation-display__name")?.textContent, "Code Reviewer");
    assert.ok(badge.querySelector("svg"), "skill InvocationBadge includes wand icon");
  } finally {
    await ui.cleanup();
  }
}

// ── 3. Gap 2: skillActivationName extraction priority ─────────────────────────
{
  assert.equal(subjectOf("run_skill", JSON.stringify({ name: "gh-issue-submit" })), "gh-issue-submit");
  assert.equal(subjectOf("run_skill", JSON.stringify({ skill: "systematic-debugging" })), "systematic-debugging");
  assert.equal(streamingToolSubject("run_skill", '{"skill":"plan-mode'), "plan-mode");

  assert.equal(
    skillActivationName({ args: JSON.stringify({ name: "alpha", skill: "beta" }), subject: "gamma", summary: "delta rest" }),
    "alpha",
    "args.name takes highest priority",
  );
  assert.equal(
    skillActivationName({ args: JSON.stringify({ skill: "beta" }), subject: "gamma", summary: "delta rest" }),
    "beta",
    "args.skill is supported when args.name is absent",
  );
  assert.equal(
    skillActivationName({ args: "", subject: "archived-skill", summary: "delta rest" }),
    "archived-skill",
    "subject fallback covers archived args",
  );
  assert.equal(
    skillActivationName({ args: "", argsPreview: '{"name":"streaming-sk' }),
    "streaming-sk",
    "argsPreview fallback covers streaming dispatch",
  );
  assert.equal(
    skillActivationName({ args: "{}", summary: "code-review extra details" }),
    "code-review",
    "summary first word fallback matches claudette PR#777",
  );
  assert.equal(
    skillActivationName({ args: "{}" }, "Skill"),
    "Skill",
    "default fallback name when no source yields a name",
  );
}

// ── 4. Gap 2 DOM: run_skill renders dedicated SkillActivationRow (4 states) ──
{
  const states: Array<{ status: ToolItem["status"]; expectedStatus: string; error?: string }> = [
    { status: "running", expectedStatus: "activating…" },
    { status: "done", expectedStatus: "activated" },
    { status: "error", expectedStatus: "activation failed", error: "error: skill not found\nstack trace" },
    { status: "stopped", expectedStatus: "stopped" },
  ];
  for (const spec of states) {
    const item = makeTool({
      id: `skill-${spec.status}`,
      name: "run_skill",
      args: JSON.stringify({ name: "code-reviewer" }),
      output: "# Full skill instructions...",
      status: spec.status,
      error: spec.error,
    });
    const ui = await mountNode(createElement(ToolCard, { item }));
    try {
      const row = document.querySelector<HTMLElement>(".skill-activation");
      assert.ok(row, `run_skill (${spec.status}) must render .skill-activation`);
      assert.equal(row.dataset.toolKind, "skill-activation");
      assert.equal(row.dataset.status, spec.status);
      assert.equal(row.dataset.transcriptLayoutVariant, "tool-collapsed");
      assert.ok(row.querySelector("svg.skill-activation__icon"), "wand icon rendered");
      assert.equal(row.querySelector(".skill-activation__name")?.textContent, "code-reviewer");
      assert.equal(row.querySelector(".skill-activation__status")?.textContent, spec.expectedStatus);
      // Fail-red: must NOT render subagent chrome or expandable tool card controls.
      assert.equal(document.querySelector(".tool--subagent"), null, "run_skill must not use .tool--subagent");
      assert.equal(document.querySelector(".tool__head"), null, "run_skill must not render collapsible .tool__head button");
      assert.equal(document.querySelector(".tool__body"), null, "run_skill must not render expandable .tool__body");
      if (spec.status === "error") {
        assert.equal(row.querySelector(".skill-activation__error")?.textContent, "skill not found");
      }
    } finally {
      await ui.cleanup();
    }
  }

  // Inline compact variant (claudette PR#777 parity).
  const inlineUi = await mountNode(
    createElement(SkillActivationRow, {
      item: makeTool({ id: "skill-inline", name: "run_skill", args: JSON.stringify({ skill: "tdd" }) }),
      inline: true,
    }),
  );
  try {
    const row = document.querySelector(".skill-activation.skill-activation--inline");
    assert.ok(row, "SkillActivationRow inline mode adds .skill-activation--inline");
    assert.equal(row.querySelector(".skill-activation__name")?.textContent, "tdd");
  } finally {
    await inlineUi.cleanup();
  }
}

// ── 5. Gap 2: run_skill breaks tool-group / tool-batch streams ───────────────
{
  const skillItem = makeTool({ id: "sk-1", name: "run_skill", args: JSON.stringify({ name: "my-skill" }), readOnly: true });
  assert.equal(isBatchedReadOnlyTool("run_skill", true), false, "run_skill must never enter ReadOnlyBatch even when readOnly=true");
  assert.equal(toolGroupKind(skillItem), null, "run_skill must never enter ToolGroup");
  assert.equal(resolveToolCardDefaultOpen(skillItem, 0, "deep"), false, "run_skill stays compact even in deep mode");

  // Consecutive shells split by run_skill: [bash1, bash2, run_skill, bash3, bash4]
  const shellItems: Item[] = [
    { kind: "user", id: "u1", text: "go" },
    makeTool({ id: "b1", name: "bash", args: JSON.stringify({ command: "echo 1" }) }),
    makeTool({ id: "b2", name: "bash", args: JSON.stringify({ command: "echo 2" }) }),
    makeTool({ id: "sk", name: "run_skill", args: JSON.stringify({ name: "code-reviewer" }) }),
    makeTool({ id: "b3", name: "bash", args: JSON.stringify({ command: "echo 3" }) }),
    makeTool({ id: "b4", name: "bash", args: JSON.stringify({ command: "echo 4" }) }),
  ];
  const shellModels = buildTurnModels(shellItems, NO_LIVE, false);
  const openAll: FoldMap = new Map(shellModels[0].segments.map((s) => [s.key, { open: true, userOverridden: true, running: false }]));
  const shellRows = buildTranscriptRowBlocks(shellModels, {
    folds: openAll,
    sessionExperience: "standard",
    hasOlderHistory: false,
    turnForUser: () => 0,
    toolGroupingEnabled: true,
  })[0].rows.filter((r) => r.kind === "tool" || r.kind === "tool-group" || r.kind === "tool-batch");

  assert.deepEqual(
    shellRows.map((r) => r.kind === "tool" ? `tool:${r.item.name}` : `${r.kind}:${r.items.map((i) => i.id).join(",")}`),
    ["tool-group:b1,b2", "tool:run_skill", "tool-group:b3,b4"],
    "run_skill breaks consecutive shell tool-groups into before/skill/after",
  );

  // Mixed sequence [bash, read, run_skill(readOnly=true), grep, edit]: skill stays standalone and breaks read-only batches.
  const mixedItems: Item[] = [
    { kind: "user", id: "u2", text: "go" },
    makeTool({ id: "m-bash", name: "bash", args: JSON.stringify({ command: "ls" }) }),
    makeTool({ id: "m-read", name: "read_file", args: JSON.stringify({ path: "a.ts" }), readOnly: true }),
    makeTool({ id: "m-skill", name: "run_skill", args: JSON.stringify({ name: "refactor" }), readOnly: true }),
    makeTool({ id: "m-grep", name: "grep", args: JSON.stringify({ pattern: "foo" }), readOnly: true }),
    makeTool({ id: "m-edit", name: "edit_file", args: JSON.stringify({ path: "a.ts", old_string: "a", new_string: "b" }) }),
  ];
  const mixedModels = buildTurnModels(mixedItems, NO_LIVE, false);
  const openMixed: FoldMap = new Map(mixedModels[0].segments.map((s) => [s.key, { open: true, userOverridden: true, running: false }]));
  const mixedRows = buildTranscriptRowBlocks(mixedModels, {
    folds: openMixed,
    sessionExperience: "deep",
    hasOlderHistory: false,
    turnForUser: () => 0,
    toolGroupingEnabled: true,
  })[0].rows.filter((r) => r.kind === "tool" || r.kind === "tool-group" || r.kind === "tool-batch");

  assert.deepEqual(
    mixedRows.map((r) => r.kind === "tool" ? `tool:${r.item.name}:${r.layoutVariant}` : `${r.kind}:${r.items.map((i) => i.id).join(",")}`),
    [
      "tool:bash:tool-expanded",
      "tool-batch:m-read",
      "tool:run_skill:tool-collapsed",
      "tool-batch:m-grep",
      "tool:edit_file:tool-expanded",
    ],
    "run_skill breaks read-only batches and stays compact even in deep mode",
  );
}

// ── 6. Zero-regression: task / explore subagent cards keep .tool--subagent ───
{
  for (const name of ["task", "explore"] as const) {
    const subagent = makeTool({
      id: `sub-${name}`,
      name,
      args: JSON.stringify({ description: `run ${name} audit` }),
      output: "subagent result",
      status: "done",
    });
    const ui = await mountNode(createElement(ToolCard, { item: subagent }));
    try {
      const card = document.querySelector(".tool.tool--subagent");
      assert.ok(card, `${name} must still render .tool.tool--subagent`);
      assert.equal(document.querySelector(".skill-activation"), null, `${name} must not render SkillActivationRow`);
      const head = card.querySelector<HTMLButtonElement>("button.tool__head");
      assert.ok(head, `${name} must keep its collapsible button.tool__head`);
      assert.equal(head.getAttribute("aria-expanded"), "false");
      await act(async () => { head.click(); await settle(); });
      assert.equal(head.getAttribute("aria-expanded"), "true", `${name} card still expands on click`);
    } finally {
      await ui.cleanup();
    }
  }
}

// ── 7. Three-locale i18n completeness ────────────────────────────────────────
{
  const keys = [
    "tool.skillActivated",
    "tool.skillActivating",
    "tool.skillFailed",
    "tool.skillStopped",
    "tool.skillFallbackName",
  ] as const;
  for (const key of keys) {
    assert.ok(en[key].trim().length > 0, `en missing ${key}`);
    assert.ok(zh[key].trim().length > 0, `zh missing ${key}`);
    assert.ok(zhTW[key].trim().length > 0, `zh-TW missing ${key}`);
  }
}

console.log("tl1947 skill rendering tests passed");
