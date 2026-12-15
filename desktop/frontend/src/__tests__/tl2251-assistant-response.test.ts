// Run: node --import tsx src/__tests__/tl2251-assistant-response.test.ts
//
// tl2251: the question anchors feed the jump bar's hover preview, and the
// preview now renders the agent side too. These tests pin the data-source
// rule in assistantResponsesByUser (pure, no DOM) — which reply each user
// turn gets and which turns get none.

import { assistantResponsesByUser } from "../lib/transcriptGrouping";
import { JUMP_PREVIEW_RESPONSE_MAX_CHARS } from "../lib/jumpPreview";
import type { Item } from "../lib/useController";

let passed = 0;
let failed = 0;

function eq(actual: unknown, expected: unknown, label: string) {
  const same = JSON.stringify(actual) === JSON.stringify(expected);
  if (same) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

function user(id: string, text: string): Item {
  return { kind: "user", id, text };
}

function assistant(id: string, text: string, streaming = false): Item {
  return { kind: "assistant", id, text, reasoning: "", streaming };
}

function tool(id: string): Item {
  return { kind: "tool", id, name: "bash", args: "", readOnly: true, status: "done" };
}

console.log("\ntl2251 assistant response mapping");

// ── 基本配对：user 后首个非空 assistant 回复 ─────────────────
{
  const responses = assistantResponsesByUser([
    user("u1", "第一问"),
    tool("t1"),
    assistant("a1", "第一问的回复"),
    assistant("a2", "第二段不取"),
    user("u2", "第二问"),
    assistant("a3", "第二问的回复"),
  ]);
  eq(responses.get("u1"), "第一问的回复", "a turn maps to its first non-empty assistant reply");
  eq(responses.get("u2"), "第二问的回复", "each user maps to its own turn's reply");
  eq(responses.size, 2, "unmapped users stay out of the map");
}

// ── 三负例不产 response（卡不渲染空段）───────────────────────
{
  const responses = assistantResponsesByUser([user("u1", "回复为空"), assistant("a1", "   ")]);
  eq(responses.has("u1"), false, "an empty assistant text maps to no response");
}
{
  const responses = assistantResponsesByUser([user("u1", "仅工具输出"), tool("t1"), tool("t2")]);
  eq(responses.has("u1"), false, "a tool-only turn maps to no response");
}
{
  const responses = assistantResponsesByUser([user("u1", "还在流式"), assistant("a1", "半截文本", true)]);
  eq(responses.has("u1"), false, "a streaming-only turn maps to no response (no half-written previews)");
}
{
  const responses = assistantResponsesByUser([user("u1", "下一轮之前没回复"), user("u2", "下一问")]);
  eq(responses.has("u1"), false, "a reply-less turn before the next user maps to no response");
}

// ── 流式中跳过、settled 后取到 ──────────────────────────────
{
  const responses = assistantResponsesByUser([
    user("u1", "提问"),
    assistant("a1", "先流式跳过", true),
    assistant("a2", "settled 后取这条"),
  ]);
  eq(responses.get("u1"), "settled 后取这条", "a streaming assistant is skipped for the settled one");
}

// ── 清洗 + 截断 ─────────────────────────────────────────────
{
  const responses = assistantResponsesByUser([user("u1", "提问"), assistant("a1", "  多  余 空 格 \n 压缩  ")]);
  eq(responses.get("u1"), "多 余 空 格 压缩", "the response is attachment-safe, whitespace-compacted to one line");
}
{
  const responses = assistantResponsesByUser([user("u1", "提问"), assistant("a1", "字".repeat(500))]);
  eq(responses.get("u1")?.length, JUMP_PREVIEW_RESPONSE_MAX_CHARS, "the response is capped at the preview limit");
}

// ── 空列表 ──────────────────────────────────────────────────
{
  eq(assistantResponsesByUser([]).size, 0, "an empty transcript maps nothing");
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
