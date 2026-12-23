// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2430-refcard-oscillation.test.ts
//
// tl2430：引用气泡卡片形态振荡（三态：卡片+重叠 → 纯文本 → 又回卡片）。
//
// 现场定谳（20261223 包167 装机 B 组，三截图 + desktop.log twin_fold_by_id +
// 磁盘 transcript/.display.json 三方互证）：
//   - 数据层（H1+H3）：refSummary 是发送现场内存字段，回合结束 history_rebase
//     按 id 折叠乐观行（tl2256 R4）时随行丢弃 → 页面行接管后卡片存亡落到重开
//     识别 fallback；fallback 对页面行 text 形态敏感（sidecar 命中 token 形态
//     出卡 / 未命中 raw 形态被 A25 互证判伪头），sidecar 写（Go 回合收尾 defer）
//     与前端拉页存在时序窗 → 卡片形态随行源来回振荡。
//   - 渲染层（H2）排除：fallback 对给定输入确定性，「时成时败」源于行数据分叉。
//
// 修复（档2 前端面）：页面到达五通道（history / history_page replace /
// history_replace / history_rebase / history_prepend）按 messageId 把被替换行
// 上的 refSummary 过户给接管行。只认 durable id，绝不按正文同文补挂
// （A31/B21）；fallback 保守语义零改动（A24/A25）。
//
// 验收对照任务书 v2：
//   ① 形态收敛硬门（连续回合+切窗+重启回放形态不振荡）——本文件 §1-§4 ×3；
//   ② live/历史形态一致（拍板形态=卡片）——§1 每步存活行 refSummary 在场；
//   ③ 破坏即红对偶——§5 摘要缺位时 raw 形态页行 fallback 必然不出卡
//      （=修复前的振荡现场），backfill 移除则 §1-§4 直接红；
//   ④ 偶发类 ×3——§1 主链同路径独立跑 3 遍；
//   ⑤ A24/A25 保守语义回归——§5 raw 形态互证 null 不变 + 既有 tl2413 用例
//      不动（fallback 代码零改动）。

import { initialState, reducer, type Item, type State } from "../lib/useController";
import { backfillRefSendFaces, refSendFacesByMessageId, type RefSendFace } from "../lib/refSendFace";
import { buildRefSummary, parseRefSummary } from "../lib/refSummary";
import { parseSubmitHeadRefBlock } from "../lib/submitHeadRefBlock";

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`); failed += 1; process.exitCode = 1; }
}
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}

const userRows = (s: State): Extract<Item, { kind: "user" }>[] =>
  s.items.filter((i): i is Extract<Item, { kind: "user" }> => i.kind === "user");

// ── 现场还原素材（脱敏自 20261223 09:47 消息 01MAG9ABQZ13S6WY3GESV7ZKMW）────
// 条目行（tl2409 批 A 三语模板 zh 会话指针形态，与 formatReferenceEntryLine 同构）。
const ENTRY_LINE = "{1} [会话指针] 会话「人类专属调研员2」（contact_id: sc_demo_contact; topic_id: topic_demo_1）——如需内容请自行用 session_hub 的 tail 动作读取。";
const BODY = "B组：\n1通过\n3我拖了一个会话进来，看起来确实渲染了占位{1}\n被动项转watching吧";
const IMG_REFS = " @[image.png](.reasonix/attachments/clipboard-000001.png) @[image.png](.reasonix/attachments/clipboard-000002.png)";
// 发送现场（composer displayText / sidecar 命中读法）= token 形态：无条目行。
const TOKEN_TEXT = BODY + IMG_REFS;
// sidecar 未命中读法（ReplayUserContent(Content) == RawContent）= raw 形态：条目行内联。
const RAW_TEXT = ENTRY_LINE + "\n\n" + BODY + IMG_REFS;
// 提交稿（wire HistoryMessage.submitText = ReplayUserContent 形态，头部=条目行）。
const SUBMIT_TEXT = ENTRY_LINE + "\n\n" + BODY;
// 发送现场摘要（buildRefSummary 真产物格式）。
const REF_SUMMARY = buildRefSummary(
  [{ slot: 1, kind: "session", title: "人类专属调研员2", subtitle: "会话 sc_demo_con…", copyValue: "sc_demo_contact" }],
  [],
);
const SUBMISSION_ID = "sub-tl2430";
const MESSAGE_ID = "01MAG9ABQZ13S6WY3GESV7ZKMW";

type UserItem = Extract<Item, { kind: "user" }>;

/** 页面行（wire HistoryMessage → historyMessagesToItems 同构的最小行）。 */
function pageUser(text: string, id: string, fields: { submitText?: string; messageId?: string } = {}): UserItem {
  return { kind: "user", id, text, submitText: fields.submitText, messageId: fields.messageId };
}

function optimistic(summary?: string): { type: "user"; seq: number; text: string; submissionId: string; refSummary?: string } {
  return { type: "user", seq: 0, text: TOKEN_TEXT, submissionId: SUBMISSION_ID, ...(summary ? { refSummary: summary } : {}) } as never;
}

function admitted(): { type: "turn_admitted"; turnId: string; submissionId: string; messageId: string } {
  return { type: "turn_admitted", turnId: "turn-tl2430", submissionId: SUBMISSION_ID, messageId: MESSAGE_ID } as never;
}

/** §1 主链：三截图场景回放（×3 由调用方循环驱动）。
 * 步骤：发送（卡片态）→ 受理拿 id → rebase#1（sidecar 时序窗内 raw 形态页）
 * → rebase#2（sidecar 落盘后 token 形态页）。每步存活行必须保持卡片态。 */
function oscillationSequenceRun(run: number): void {
  process.stdout.write(`\n§1 形态收敛主链（第 ${run}/3 遍）：发送→受理→raw 形态页折叠→token 形态页折叠\n`);
  let s = reducer(initialState, { type: "reset" } as never);
  s = reducer(s, optimistic(REF_SUMMARY) as never);
  s = reducer(s, admitted() as never);
  {
    const rows = userRows(s);
    eq(rows.length, 1, `[run${run}] 乐观行在屏`);
    eq(rows[0].refSummary, REF_SUMMARY, `[run${run}] 发送现场=卡片态（截图1）`);
    eq(parseRefSummary(rows[0].refSummary).length, 1, `[run${run}] 摘要可解析出卡`);
  }
  // rebase#1：折叠现场（log 09:54:42 twin_fold_by_id）。页行=raw 形态（sidecar
  // 时序窗内拉页）、无摘要、messageId 相同、不同 item id（he:/h* 体系）。
  s = reducer(s, {
    type: "history_rebase",
    items: [pageUser(RAW_TEXT, "he:entry-1", { submitText: SUBMIT_TEXT, messageId: MESSAGE_ID })],
    startTurn: 1, totalTurns: 1, hasOlder: false, revision: 2,
  } as never);
  {
    const rows = userRows(s);
    eq(rows.length, 1, `[run${run}] 折叠后单行（无重复渲染）`);
    eq(rows[0].messageId, MESSAGE_ID, `[run${run}] 存活行=页面行（durable 身份接管）`);
    ok(rows[0].refSummary === REF_SUMMARY, `[run${run}] 摘要过户：raw 形态页折叠后仍卡片态（10:47 纯文本翻转点已收敛）`);
    eq(parseRefSummary(rows[0].refSummary).length, 1, `[run${run}] 卡可解析`);
  }
  // rebase#2：sidecar 落盘后的 fresh 页（token 形态，仍无摘要）——链式过户
  //（上一步过户后的前缀行在 s.items 里提供索引）。
  s = reducer(s, {
    type: "history_rebase",
    items: [pageUser(TOKEN_TEXT, "he:entry-2", { submitText: SUBMIT_TEXT, messageId: MESSAGE_ID })],
    startTurn: 1, totalTurns: 2, hasOlder: false, revision: 3,
  } as never);
  {
    const rows = userRows(s);
    eq(rows.length, 1, `[run${run}] 二次 rebase 后仍单行`);
    eq(rows[0].text, TOKEN_TEXT, `[run${run}] 页行 text=token 形态（条目行不再内联）`);
    ok(rows[0].refSummary === REF_SUMMARY, `[run${run}] 链式过户：连续回合卡片形态稳定（10:58 卡片态=不再振荡）`);
  }
}

process.stdout.write("\n§0 前置：raw/token 两形态的 fallback 判定（机制条件实证）\n");
{
  // raw 形态：互证判伪头（A25 原样）→ 重开识别不出卡 → 修复前页行=纯文本。
  const rawHead = parseSubmitHeadRefBlock(SUBMIT_TEXT, { displayText: RAW_TEXT });
  eq(rawHead, null, "红（A25 原样）：raw 形态页行 fallback=伪头不出卡（10:47 纯文本的机制条件）");
  // token 形态：互证通过 → fallback 出卡（重启后确定性形态）。
  const tokenHead = parseSubmitHeadRefBlock(SUBMIT_TEXT, { displayText: TOKEN_TEXT });
  ok(tokenHead !== null && tokenHead.slots.includes(1), "token 形态页行 fallback 出卡（重启后确定性收敛形态）");
}

oscillationSequenceRun(1);
oscillationSequenceRun(2);
oscillationSequenceRun(3);

process.stdout.write("\n§2 history_replace（切窗/切会话整表重建面）×3\n");
for (let run = 1; run <= 3; run += 1) {
  let s = reducer(initialState, { type: "reset" } as never);
  s = reducer(s, optimistic(REF_SUMMARY) as never);
  s = reducer(s, admitted() as never);
  s = reducer(s, {
    type: "history_rebase",
    items: [pageUser(TOKEN_TEXT, "he:entry-1", { submitText: SUBMIT_TEXT, messageId: MESSAGE_ID })],
    startTurn: 1, totalTurns: 1, hasOlder: false, revision: 2,
  } as never);
  // 切回本会话：switch-tab 全量重建（replace）——页行不含摘要。
  s = reducer(s, {
    type: "history_replace",
    items: [pageUser(TOKEN_TEXT, "he:rebuild-1", { submitText: SUBMIT_TEXT, messageId: MESSAGE_ID })],
    startTurn: 0, totalTurns: 1, hasOlder: false, revision: 4,
  } as never);
  const rows = userRows(s);
  eq(rows.length, 1, `[replace run${run}] 重建后单行`);
  ok(rows[0].refSummary === REF_SUMMARY, `[replace run${run}] 切窗往返卡片形态不翻面`);
}

process.stdout.write("\n§3 history 整表水合（重启重开回放面）×3\n");
for (let run = 1; run <= 3; run += 1) {
  let s = reducer(initialState, { type: "reset" } as never);
  s = reducer(s, optimistic(REF_SUMMARY) as never);
  s = reducer(s, admitted() as never);
  // 同会话全量水合（historyMessagesToItems 通道；页行不含摘要）。
  s = reducer(s, {
    type: "history",
    messages: [
      { role: "user", content: TOKEN_TEXT, submitText: SUBMIT_TEXT, messageId: MESSAGE_ID, createdAt: 1797990420000 },
    ],
  } as never);
  const rows = userRows(s);
  eq(rows.length, 1, `[hydrate run${run}] 水合后单行`);
  ok(rows[0].refSummary === REF_SUMMARY, `[hydrate run${run}] 水合重建卡片形态保持`);
}

process.stdout.write("\n§4 history_prepend 首页落空前缀（tl2016 重启形态）×3\n");
for (let run = 1; run <= 3; run += 1) {
  let s = reducer(initialState, { type: "reset" } as never);
  s = reducer(s, optimistic(REF_SUMMARY) as never);
  s = reducer(s, admitted() as never);
  // 首页落到空前缀：live 行按身份折叠进页行。
  s = reducer(s, {
    type: "history_prepend",
    items: [pageUser(TOKEN_TEXT, "h0-0", { submitText: SUBMIT_TEXT, messageId: MESSAGE_ID })],
    removeIds: [],
    startTurn: 1, totalTurns: 1, hasOlder: false, revision: 2,
  } as never);
  const rows = userRows(s);
  eq(rows.length, 1, `[prepend run${run}] 折叠后单行`);
  ok(rows[0].refSummary === REF_SUMMARY, `[prepend run${run}] 首页折叠摘要过户`);
}

process.stdout.write("\n§5 破坏即红对偶 + A31/B21 同文不补挂 + 行自带摘要优先\n");
{
  // 5a 对偶（红面实证）：移除过户逻辑后的形态——rebase 页行无摘要，
  // raw 形态 fallback 出不了卡（§0 已证）→ 形态翻面。这里直接钉：
  // 空索引回填=修复前行为（页行保持无摘要）。
  const barePage: UserItem[] = [pageUser(RAW_TEXT, "he:entry-1", { submitText: SUBMIT_TEXT, messageId: MESSAGE_ID })];
  const unbackfilled = backfillRefSendFaces(barePage, new Map<string, RefSendFace>());
  eq(unbackfilled[0].refSummary, undefined, "红（破坏即红对偶）：无过户时页行无摘要 → fallback raw 形态不出卡 = 10:47 振荡现场");
  // 5b 身份过户单测：id 相等才过户。
  const summaries = refSendFacesByMessageId([{ kind: "user", id: "u0", text: TOKEN_TEXT, submissionId: SUBMISSION_ID, messageId: MESSAGE_ID, refSummary: REF_SUMMARY } as Item]);
  eq(summaries.get(MESSAGE_ID)?.refSummary, REF_SUMMARY, "索引按 messageId 建（面=摘要+显示稿）");
  eq(summaries.get(MESSAGE_ID)?.displayText, TOKEN_TEXT, "索引携带发送现场显示稿");
  const backfilled = backfillRefSendFaces(barePage, summaries);
  eq(backfilled[0].refSummary, REF_SUMMARY, "id 相等：页行拿到摘要");
  // 5b-2 显示稿随面过户：raw 形态页行（条目行内联）收敛为发送现场 token 形态
  //（行数据同构，消灭「卡片+条目行内联」第三形态）。
  eq(backfilled[0].text, TOKEN_TEXT, "id 相等：raw 形态页行 text 收敛为发送现场显示稿");
  // 5c A31/B21：同文不同 id = 不同消息，绝不按正文补挂。
  const otherMsgPage: UserItem[] = [pageUser(TOKEN_TEXT, "he:entry-9", { messageId: "01OTHERMESSAAAAAAAAAAAAAAA" })];
  const notBackfilled = backfillRefSendFaces(otherMsgPage, summaries);
  eq(notBackfilled[0].refSummary, undefined, "红（A31/B21）：同文异 id 页行不得补挂摘要");
  // 5d 无 id 页行（legacy 数据）：行为不变。
  const legacyPage: UserItem[] = [pageUser(RAW_TEXT, "he:legacy-1", { submitText: SUBMIT_TEXT })];
  eq(backfillRefSendFaces(legacyPage, summaries)[0].refSummary, undefined, "无 messageId 页行不回填（legacy 两形态兼容）");
  // 5e 行自带摘要优先：不覆盖。
  const selfSummary = buildRefSummary([{ slot: 1, kind: "session", title: "自带", subtitle: "" }], []);
  const selfPage: UserItem[] = [{ kind: "user", id: "he:entry-1", text: TOKEN_TEXT, messageId: MESSAGE_ID, refSummary: selfSummary }];
  eq(backfillRefSendFaces(selfPage, summaries)[0].refSummary, selfSummary, "页行自带摘要不被过户覆盖");
  // 5f reducer 级同文不补挂：两条同文、页只带其一 id，另一条不串。
  let s = reducer(initialState, { type: "reset" } as never);
  s = reducer(s, optimistic(REF_SUMMARY) as never);
  s = reducer(s, { type: "user", seq: 1, text: TOKEN_TEXT, submissionId: "sub-second" } as never);
  s = reducer(s, { type: "turn_admitted", turnId: "turn-a", submissionId: SUBMISSION_ID, messageId: MESSAGE_ID } as never);
  s = reducer(s, { type: "turn_admitted", turnId: "turn-b", submissionId: "sub-second", messageId: "01OTHERMESSAAAAAAAAAAAAAAA" } as never);
  s = reducer(s, {
    type: "history_rebase",
    items: [
      pageUser(TOKEN_TEXT, "he:entry-1", { submitText: SUBMIT_TEXT, messageId: MESSAGE_ID }),
      pageUser(TOKEN_TEXT, "he:entry-2", { submitText: SUBMIT_TEXT, messageId: "01OTHERMESSAAAAAAAAAAAAAAA" }),
    ],
    startTurn: 1, totalTurns: 1, hasOlder: false, revision: 2,
  } as never);
  const rows = userRows(s);
  eq(rows.length, 2, "同文两条都由各自页行接管");
  eq(rows.find((r) => r.messageId === MESSAGE_ID)?.refSummary, REF_SUMMARY, "带发送摘要的消息过户正常");
  eq(rows.find((r) => r.messageId === "01OTHERMESSAAAAAAAAAAAAAAA")?.refSummary, undefined, "红（A31/B21）：无摘要消息的同文页行不串摘要");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
