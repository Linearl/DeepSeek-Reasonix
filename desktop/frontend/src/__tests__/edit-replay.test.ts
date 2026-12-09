// Run: tsx src/__tests__/edit-replay.test.ts

import { replaySubmitText, replaySubmitTextPreservingSelectedContext } from "../lib/editReplay";
import { invocationSegmentsFromMessage, replaceInvocationTextRange, serializeInvocationSubmit, type ComposerInvocation } from "../lib/invocationDisplay";
import { formatSelectedTextContext, formatSelectionLabel, stripSelectionLabels } from "../lib/selectedTextContext";

let passed = 0;
let failed = 0;

function eq(a: unknown, b: unknown, label: string) {
  if (a === b) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}\n`);
    failed += 1;
  }
}

console.log("\nedit replay");

eq(
  replaySubmitText("hidden session context\nvisible prompt", "visible prompt", "visible prompt", "visible prompt"),
  "hidden session context\nvisible prompt",
  "unchanged edits preserve the original submitted text",
);

eq(
  replaySubmitText("hidden session context\nvisible prompt @.reasonix/attachments/a.png", "visible prompt @[a.png](.reasonix/attachments/a.png)", "updated prompt @[a.png](.reasonix/attachments/a.png)", "updated prompt @.reasonix/attachments/a.png"),
  "hidden session context\nupdated prompt @.reasonix/attachments/a.png",
  "edited visible text preserves submit-only prefix and raw attachment refs",
);

eq(
  replaySubmitText(undefined, "visible prompt", "updated prompt", "updated prompt"),
  "updated prompt",
  "messages without hidden submit context use the rebuilt submit text",
);

const selectedReferences = [{ id: "chat-1", text: "selected assistant response" }];
const selectedLabel = formatSelectionLabel(selectedReferences[0]);
const selectedContext = formatSelectedTextContext(selectedReferences);
const selectedDisplay = `visible prompt ${selectedLabel}`;
const selectedEditableDisplay = stripSelectionLabels(selectedDisplay, selectedReferences);
const replayedSelectedEdit = replaySubmitTextPreservingSelectedContext(
  `visible prompt\n\n${selectedContext}`,
  selectedEditableDisplay,
  "updated prompt",
  "updated prompt",
);
eq(
  replayedSelectedEdit,
  `updated prompt\n\n${selectedContext}`,
  "editing a selected-context message preserves the quoted context suffix without submitting its display label",
);

eq(
  replaySubmitText("/reasonix-develop review this change", "review this change", "review the updated change", "review the updated change"),
  "/reasonix-develop review the updated change",
  "editing a structured skill message preserves its slash invocation",
);

const mixedInvocations: ComposerInvocation[] = [
  { id: "primary", offset: 0, command: { name: "general-purpose", description: "", kind: "subagent" } },
  { id: "skill", offset: 2, command: { name: "activity-dynamic-debug", description: "", kind: "skill" } },
  { id: "explore", offset: 3, command: { name: "explore", description: "", kind: "subagent" } },
];
const mixedSubmit = serializeInvocationSubmit("你是再做", mixedInvocations);
eq(
  mixedSubmit,
  "/general-purpose 你是 /activity-dynamic-debug 再 /explore 做",
  "multiple abilities serialize in visual order",
);
const mixedSegments = invocationSegmentsFromMessage("你是再做", mixedSubmit);
eq(
  mixedSegments.filter((segment) => segment.type === "invocation").map((segment) => segment.type === "invocation" ? segment.invocation.name : "").join(","),
  "general-purpose,activity-dynamic-debug,explore",
  "multiple abilities restore from display and submit text",
);
eq(
  mixedSegments.filter((segment) => segment.type === "text").map((segment) => segment.type === "text" ? segment.content : "").join(""),
  "你是再做",
  "restored ability segments preserve visible task text",
);

eq(
  replaySubmitText(mixedSubmit, "你是再做", "请开发并检查", "请开发并检查"),
  "/general-purpose 请开发 /activity-dynamic-debug 并检 /explore 查",
  "editing a mixed ability message preserves every invocation",
);

const boundaryInvocations: ComposerInvocation[] = [
  { id: "first", offset: 0, command: { name: "general-purpose", description: "", kind: "subagent" } },
  { id: "second", offset: 0, command: { name: "explore", description: "", kind: "subagent" } },
];
const insertedAfterFirst = replaceInvocationTextRange("", boundaryInvocations, 0, 0, "task", "first");
eq(
  insertedAfterFirst.invocations.map((invocation) => `${invocation.id}:${invocation.offset}`).join(","),
  "first:0,second:4",
  "inserting after an invocation preserves the selected entity boundary",
);
eq(
  serializeInvocationSubmit(insertedAfterFirst.text, insertedAfterFirst.invocations),
  "/general-purpose task /explore",
  "same-offset entities serialize around inserted text in visual order",
);
eq(
  invocationSegmentsFromMessage("develop x", "/my-formatter develop /explore x")
    .filter((segment) => segment.type === "invocation")
    .map((segment) => segment.type === "invocation" ? segment.invocation.name : "")
    .join(","),
  "my-formatter,explore",
  "spaced English messages restore every inline invocation",
);

const sessionPrefix = "以下是用户引用的历史会话上下文：\n\n[会话：Earlier]\n...\n\n---\n\n当前用户问题：\n";
eq(
  replaySubmitText(
    `${sessionPrefix}/reasonix-develop review this change`,
    "review this change",
    "review the updated change",
    "review the updated change",
  ),
  `${sessionPrefix}/reasonix-develop review the updated change`,
  "editing a structured message keeps the hidden referenced-session prefix",
);

// Hydrated structured messages: reload resolves the recorded display (the
// serialized slash form) while submit is the composed model text, so badge
// restoration relies on the leading-known-token fallback.
const segmentNames = (display: string, submit: string, metadata: Record<string, { kind: "skill" | "subagent" }>) =>
  invocationSegmentsFromMessage(display, submit, metadata)
    .map((segment) => segment.type === "invocation" ? `[${segment.invocation.name}]` : segment.content)
    .join("|");
eq(
  segmentNames("/my-formatter fix the tests", "plan-wrapped composed body", { "my-formatter": { kind: "subagent" } }),
  "[my-formatter]|fix the tests",
  "hydrated slash-form display restores its leading known invocation",
);
eq(
  segmentNames("/my-formatter /explore fix", "composed body", { "my-formatter": { kind: "subagent" }, explore: { kind: "subagent" } }),
  "[my-formatter]|[explore]|fix",
  "hydrated display restores consecutive leading invocations",
);
eq(
  segmentNames("/unknown-name fix", "composed body", {}),
  "/unknown-name fix",
  "unknown leading slash names stay plain text after reload",
);
eq(
  segmentNames("see /my-formatter later", "composed body", { "my-formatter": { kind: "subagent" } }),
  "see /my-formatter later",
  "mid-text slash tokens stay plain text after reload",
);

// tl2150 #9 核验（tl2129 盘点）：imSource/merged 卡编辑铅笔的重放语义。
// 事实链：inbox 投递的 user_input 事件不带 SubmitText（Go inbox_run.go
// emitInboxUserInput 只发 Text/ItemID/At），UserMessage 的 actionText 已剥
// 路由头/信封（Message.tsx parseImSourceMessage / collabAsImSource），所以
// 编辑重放的 replay 输入面 submitText=undefined → 走 fallbackSubmit=剥壳正文。
// 钉三点：①路由头/信封绝不随编辑重发 ②collab 卡的 `---` 元数据尾随正文走
// （与卡片显示/复制同一 payload，758 one-text-one-presentation）③merged 形
// 编辑后仍是 merged 形（再渲染走合并卡）。
console.log("\ntl2150 #9 imSource/merged edit replay");

// Go SessionCollabDeliveryText（collab_delivery_core.go）的真实 stamping 形态：
// header 行 + 空行 + 正文 + "\n\n---\n" 元数据尾（线程/回复方式）。
const collabDeliveryText = [
  "[跨会话消息] 来自 contact_id=sc_alice → 发至 contact_id=sc_bob，发送于 2026-12-09T10:00:00+08:00 周三",
  "",
  "帮忙核对 644 的验收矩阵",
  "",
  "---",
  "会话线程：threadId=th_1",
  "回复方式：完成后用 talk_to_session 回信到 contact_id=sc_alice，hop 传 2。",
].join("\n");
// collabAsImSource 解析出的卡体（header 剥掉，body+元数据尾保留）= 编辑种子。
const collabCardBody = collabDeliveryText.slice(collabDeliveryText.indexOf("\n") + 1).replace(/^\n/, "");
const collabEditedBody = collabCardBody.replace("帮忙核对", "请重点核对");

eq(
  replaySubmitTextPreservingSelectedContext(undefined, collabCardBody, collabEditedBody, collabEditedBody),
  collabEditedBody,
  "editing a collab card replays the bare body — the [跨会话消息] routing header never rides the resend",
);
eq(
  replaySubmitTextPreservingSelectedContext(undefined, collabCardBody, collabEditedBody, collabEditedBody).includes("[跨会话消息]"),
  false,
  "replayed collab edit contains no routing header",
);
eq(
  replaySubmitTextPreservingSelectedContext(undefined, collabCardBody, collabCardBody, collabCardBody),
  collabCardBody,
  "unchanged collab card resend keeps the card body verbatim (metadata tail rides along, same payload as the card copy button)",
);

// [[reasonix-im]] 信封形态（channel 桥投递）：信封剥壳、只重发编辑后正文。
const imEnvelopeText = [
  "[[reasonix-im]]",
  "provider=lark",
  "sender=u_bob",
  "chat=ocs_dev",
  "[[/reasonix-im]]",
  "部署已完成，请验收",
].join("\n");
const imEnvelopeBody = "部署已完成，请验收";
const imEditedBody = "部署已完成，验收矩阵见 644 文档";
eq(
  replaySubmitTextPreservingSelectedContext(undefined, imEnvelopeBody, imEditedBody, imEditedBody),
  imEditedBody,
  "editing a [[reasonix-im]] card replays the bare body — the envelope never rides the resend",
);

// 防御面（历史回带 submitText 的行）：信封前缀保留、正文段换成编辑后文本。
eq(
  replaySubmitTextPreservingSelectedContext(imEnvelopeText, imEnvelopeBody, imEditedBody, imEditedBody),
  `${imEnvelopeText.slice(0, imEnvelopeText.length - imEnvelopeBody.length)}${imEditedBody}`,
  "with a submitText pairing present, the envelope prefix is preserved and only the body segment swaps",
);

// merged 形（drain-merged 注入）：无 imSource，actionText=全文；编辑后仍走合并卡。
const mergedDeliveryText = [
  "[合并消息 ×2]",
  "",
  "── 合并自 inbox 条目 1 ──",
  "第一条正文",
  "",
  "── 合并自 inbox 条目 2 ──",
  "第二条正文",
].join("\n");
const mergedEditedText = mergedDeliveryText.replace("第二条正文", "第二条正文（已修正）");
eq(
  replaySubmitTextPreservingSelectedContext(undefined, mergedDeliveryText, mergedEditedText, mergedEditedText),
  mergedEditedText,
  "editing a merged card replays the edited merged text verbatim — it re-renders through the merged card",
);

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
