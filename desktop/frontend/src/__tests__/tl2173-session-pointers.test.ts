// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2173-session-pointers.test.ts
//
// tl2173 @ 会话指针引用 sessions: 的定向回归——只测纯序列化层（组件接线走
// tsc + build 门禁）。两条破坏即红都在这里：
//   红① 序列化路径绝不读会话内容：mock PreviewSession 计数必须=0，
//        指针路径一旦开始注入内容本用例即红；
//   红② 序列化输出必须携带 contact_id：缺 id 的指针=无效引用，不产出段，
//        若未来有人放宽成「缺 id 也出段」或吞掉 id，本用例即红。

import { formatSessionPointerEntryLine, formatSessionPointersContext, SESSION_POINTERS_MENU_ITEM } from "../components/Composer";
import type { SessionPointer } from "../lib/types";
import { zh } from "../locales/zh";
import { app } from "../lib/bridge";

let passed = 0;
let failed = 0;

function ok(cond: boolean, label: string, detail = "") {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}${detail ? `: ${detail}` : ""}\n`);
    failed += 1;
  }
}

// 真 zh 词典 + 占位符替换，等价 lib/i18n 的 t 形态。
const t = (key: string, vars?: Record<string, string | number>): string => {
  let s = (zh as Record<string, string>)[key] ?? key;
  for (const [k, v] of Object.entries(vars ?? {})) s = s.split(`{${k}}`).join(String(v));
  return s;
};

const pointer = (overrides: Partial<SessionPointer>): SessionPointer => ({
  contactId: "sc_contact_0001",
  title: "另一个会话",
  ...overrides,
});

console.log("\ntl2173 sessions: 指针序列化");

// ── 红①：序列化路径零内容读取 ────────────────────────────────────────────
{
  const calls: unknown[][] = [];
  const original = (app as { PreviewSession?: unknown }).PreviewSession;
  (app as { PreviewSession?: unknown }).PreviewSession = (...args: unknown[]) => {
    calls.push(args);
    return Promise.resolve([]);
  };
  try {
    const out = formatSessionPointersContext(
      [pointer({}), pointer({ contactId: "sc_contact_0002", title: "研究线" })],
      t,
    );
    ok(calls.length === 0, "红① PreviewSession 计数=0（指针路径不注入内容）", `got ${calls.length} calls`);
    ok(out.length > 0, "红① 前置：双指针输出非空（保证断言有意义）");
  } finally {
    (app as { PreviewSession?: unknown }).PreviewSession = original;
  }
}

// ── 红②：输出必含 contact_id；缺 id=无效引用不出段 ────────────────────────
{
  const out = formatSessionPointersContext([pointer({ topicId: "topic_123" })], t);
  ok(out.includes("contact_id: sc_contact_0001"), "红② 输出含 contact_id", out);
  ok(out.includes("topic_id: topic_123"), "指针段带 topic_id（通讯录行有时）", out);
  ok(out.includes("session_hub"), "指针段带 tail 提示（模型自取内容）", out);
  ok(out.includes("[会话指针]"), "指针段带 tl2173 标记头", out);
  ok(out.includes("另一个会话"), "指针段带 title", out);
}
{
  const out = formatSessionPointersContext([pointer({ topicId: undefined })], t);
  ok(!out.includes("topic_id"), "topicId 空=不出 topic_id 片段（NoTopic 形态）", out);
  ok(out.includes("contact_id: sc_contact_0001"), "NoTopic 形态仍含 contact_id", out);
}
{
  const out = formatSessionPointersContext(
    [pointer({ contactId: "   ", title: "坏指针" }), pointer({ contactId: "sc_good", title: "好指针" })],
    t,
  );
  ok(!out.includes("坏指针"), "红② 缺 contact_id 的指针不产出段", out);
  ok(out.includes("sc_good") && out.includes("好指针"), "红② 同批有效指针不受影响", out);
}
{
  const out = formatSessionPointersContext([pointer({ contactId: "   " })], t);
  ok(out === "", "红② 全部无效=输出空串（不 prepend 任何内容）", out);
}

// ── 条目级形态 ────────────────────────────────────────────────────────────
{
  ok(formatSessionPointerEntryLine(pointer({}), t) !== null, "有效指针产出行");
  ok(formatSessionPointerEntryLine(pointer({ contactId: "" }), t) === null, "空 id 行=null（无效引用）");
  ok(
    formatSessionPointerEntryLine(pointer({ title: "", contactId: "sc_short_id_here" }), t)!.includes("sc_short_id_here"),
    "title 空=降级显示短 id（不出现空标题）",
  );
}

// ── @ 菜单过滤形态（R1 的可测部分：frag 前缀命中规则与 past:chats 同构）───
{
  ok(SESSION_POINTERS_MENU_ITEM === "sessions:", "菜单项字面量=sessions:（拍板①命名）");
  ok(SESSION_POINTERS_MENU_ITEM.startsWith(""), "空 frag（@ 刚输入）命中");
  ok(SESSION_POINTERS_MENU_ITEM.startsWith("ses"), "frag=ses 命中（过滤输入 ses）");
  ok(!SESSION_POINTERS_MENU_ITEM.startsWith("past"), "frag=past 不命中（与 past:chats 区分）");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
