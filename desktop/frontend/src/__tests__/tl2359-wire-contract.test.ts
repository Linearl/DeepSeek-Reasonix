// Run: node scripts/tsx-test.mjs src/__tests__/tl2359-wire-contract.test.ts
//
// tl2359 B1：Go 实发 × 前端真实消费共用同一份样例（防止两边在同一键上各自写
// 出自洽测试）。本文件是前端半边：
//   - 读取 desktop/internal/desktop/tabcore/testdata/wire-user-input-2359.json
//     （Go 侧 TestWireContract2359 从 ToWireTabWithSubmission 真实 json.Marshal
//     输出产生的同源样例），缺失或为空直接失败。
//   - 运行时检查 kind / messageId / itemId / tabId / submissionId / 代次的值
//     与缺席条件，随后把实际对象直接送进 reducer——禁止先转换键名、补默认
//     messageId 或用新对象重新拼 payload。
//   - 用 keyof WireEvent 对关键字面量做编译期约束（本文件头部）：前端声明
//     漂移（tl2356 的 msgId 误拼回潜 / messageId 声明被删）在 pnpm
//     test:typecheck 红，JSON 动态类型掩盖不住。
//   - 突变对照证明校验有效：仅对内存副本把 messageId 改名 msgId 必须被明确
//     点名；仅注入无关新键必须继续通过（消费者忽略未知字段，演进不卡死）。
//
// Go 半边与样例再生纪律见 wire_contract_2359_test.go 头注释。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { historyMessagesToItems, initialState, reducer, type Item, type State } from "../lib/useController";
import { judgeDurableUserMessageArrival } from "../lib/surfaceAdmission";
import type { WireEvent } from "../lib/types";

// ── 编译期约束：样例键字面量 ⊆ WireEvent 声明成员 ─────────────────────────
const contractKeys = [
  "kind", "text", "itemId", "messageId", "tabId", "runtimeEpoch",
  "sessionGeneration", "emittedAt", "submissionId",
] as const;
// 每个键都必须出现在 keyof WireEvent 里。前端声明漂移（键改名回 msgId、
// messageId 声明被删）→ 该类型变 never → 下面的常量声明在 typecheck 红。
type KeysAreWireEventMembers = (typeof contractKeys)[number] extends keyof WireEvent ? true : never;
const _keysAreWireEventMembers: KeysAreWireEventMembers = true;
void _keysAreWireEventMembers;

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
const userRows = (s: State): Extract<Item, { kind: "user" }>[] => s.items.filter((i): i is Extract<Item, { kind: "user" }> => i.kind === "user");

// ── 同源样例读取（缺失/为空直接失败）─────────────────────────────────────
const here = dirname(fileURLToPath(import.meta.url));
const samplePath = resolve(here, "../../../internal/desktop/tabcore/testdata/wire-user-input-2359.json");
let sampleText: string;
try {
  sampleText = readFileSync(samplePath, "utf8");
} catch (err) {
  process.stdout.write(`FAIL 无法读取共享样例 ${samplePath}: ${String(err)}\n`);
  process.exitCode = 1;
  process.exit(1);
}
interface SampleDoc { cases?: Record<string, Record<string, unknown>> }
const doc = JSON.parse(sampleText) as SampleDoc;
const cases = doc.cases;
const plain = cases?.plain;
const correlated = cases?.correlated;
const legacy = cases?.legacy;
if (!plain || !correlated || !legacy || Object.keys(plain).length === 0 || Object.keys(correlated).length === 0 || Object.keys(legacy).length === 0) {
  process.stdout.write(`FAIL 共同样例缺失或为空（须含 plain/correlated/legacy 三形态）: ${samplePath}\n`);
  process.exitCode = 1;
  process.exit(1);
}

// Go 侧同构校验器（wire_contract_2359_test.go wire2359ValidateCase 镜像）。
function validateWireCase(m: Record<string, unknown>, wantMessageID: boolean): string[] {
  const problems: string[] = [];
  if (wantMessageID && !("messageId" in m)) problems.push("messageId 缺失（wire 真键=eventwire.Event.MessageID json:\"messageId\"）");
  if ("msgId" in m) problems.push("未知键 msgId——历史上前端误拼键，wire 从未携带");
  return problems;
}

const FIXED_EMITTED_AT = 1750000000000;

console.log("\nS1: 样例键值与缺席（三形态，运行时逐键验证）");
{
  eq(plain.kind, "user_input", "plain kind=user_input");
  eq(plain.text, "question-2359", "plain text 固定");
  eq(plain.itemId, "inbox-2359", "plain itemId 固定");
  eq(plain.messageId, "m-2359", "plain messageId=m-2359（wire 真键）");
  eq(plain.tabId, "tab-2359", "plain tabId 固定（WireEventTab 路由标签）");
  eq(plain.runtimeEpoch, "epoch-2359", "plain runtimeEpoch 固定");
  eq(plain.sessionGeneration, 7, "plain 代次=7");
  ok(typeof plain.emittedAt === "number" && plain.emittedAt > 0, "plain emittedAt 为正数");
  eq(plain.emittedAt, FIXED_EMITTED_AT, "plain emittedAt 已归一固定值");
  ok(!("submissionId" in plain), "plain 无 submissionId（空 submission 不包外层）");
  eq(correlated.submissionId, "submit-2359", "correlated submissionId=submit-2359");
  eq(correlated.messageId, "m-2359", "correlated messageId 同 id");
  ok(!("messageId" in legacy), "legacy 无 messageId（旧消息 omitempty 键整体省略）");
  ok(!("submissionId" in legacy), "legacy 无 submissionId");
  for (const [name, c] of [["plain", plain], ["correlated", correlated], ["legacy", legacy]] as const) {
    ok(!("msgId" in c), `${name} 无旧误拼键 msgId`);
    eq(validateWireCase(c, name !== "legacy").length, 0, `${name} 通过同构校验器`);
  }
}

console.log("\nS2: 真实消费——样例对象直接进 reducer（禁止键名转换/重拼）");
{
  // 前后状态检查：事件前 0 行 → 事件后 1 行，证明物化真实发生（不是本来就有
  // 一条或事件被静默丢弃的假绿）。
  let s: State = reducer(initialState, { type: "reset" });
  eq(userRows(s).length, 0, "plain 事件前 user 行=0（前状态）");
  s = reducer(s, { type: "event", e: plain as unknown as WireEvent });
  eq(userRows(s).length, 1, "plain 事件后 user 行=1");
  eq(userRows(s)[0]?.messageId, "m-2359", "物化行携带 messageId");
  eq(userRows(s)[0]?.text, "question-2359", "物化行文本来自样例");
  eq(userRows(s)[0]?.inboxItemId, "inbox-2359", "物化行 inboxItemId 来自样例 itemId");

  let s2: State = reducer(initialState, { type: "reset" });
  s2 = reducer(s2, { type: "event", e: correlated as unknown as WireEvent });
  eq(userRows(s2).length, 1, "correlated 形态同样物化 1 行");
  eq(userRows(s2)[0]?.messageId, "m-2359", "correlated 物化行携带 messageId");

  let s3: State = reducer(initialState, { type: "reset" });
  s3 = reducer(s3, { type: "event", e: legacy as unknown as WireEvent });
  eq(userRows(s3).length, 1, "legacy（无 id）按原兼容逻辑物化 1 行");
  eq(userRows(s3)[0]?.messageId, undefined, "legacy 物化行无 messageId（两形态兼容）");
  eq(userRows(s3)[0]?.inboxItemId, "inbox-2359", "legacy 物化行保留 itemId 关联");
}

console.log("\nS3: 已加载历史页（入列方向）——同 id 不同文不同 itemId → 恰 1 行");
{
  const page = historyMessagesToItems(
    [{ role: "user", content: "persisted-2359-history", messageId: "m-2359" }],
    "h5-", 0,
  );
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "history_replace", items: page.items, startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7506, digest: "d1" });
  eq(userRows(s).length, 1, "落页后 user 行=1（前状态）");
  const verdict = judgeDurableUserMessageArrival(s, "m-2359");
  eq(verdict.admit, false, "K9 判定：同 id 重投被拒");
  ok(!verdict.admit && verdict.reason === "durable_message_idempotent", "拒收因=durable_message_idempotent");
  s = reducer(s, { type: "event", e: plain as unknown as WireEvent });
  eq(userRows(s).length, 1, "事件后仍 1 行（单键幂等）");
  eq(userRows(s)[0]?.text, "persisted-2359-history", "保留的是页行文本（事件被拒而非覆盖的正面证据）");
}

console.log("\nS4: 先事件后历史（页面到达方向）——同 id 页行折叠 live 行 → 恰 1 行");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "event", e: plain as unknown as WireEvent });
  eq(userRows(s).length, 1, "live announce 先物化 1 行（前状态）");
  s = reducer(s, { type: "history_rebase", items: [{ kind: "user", id: "h0-0", text: "question-2359 (display form)", messageId: "m-2359" }], startTurn: 0, totalTurns: 1, hasOlder: false });
  eq(userRows(s).length, 1, "rebase 后仍 1 行（live 面按 id 折叠）");
  eq(userRows(s)[0]?.id, "h0-0", "保留的是页行（id 折叠方向正确）");
}

console.log("\nS5: 异 ID 同文正向对照（限定先 history_replace 再 event）→ 2 行");
{
  const page = historyMessagesToItems(
    [{ role: "user", content: "question-2359", messageId: "m-other" }],
    "h5-", 0,
  );
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "history_replace", items: page.items, startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7507, digest: "d2" });
  eq(userRows(s).length, 1, "落页后 1 行（前状态）");
  s = reducer(s, { type: "event", e: plain as unknown as WireEvent });
  eq(userRows(s).length, 2, "异 id 同文 → 物化第二条（id 优先，文本启发式不误杀）");
  eq(userRows(s)[0]?.messageId, "m-other", "第一行是历史页行");
  eq(userRows(s)[1]?.messageId, "m-2359", "第二行是本次事件行");
}

console.log("\nS6: 无 ID 样本按原兼容逻辑（不增加按文本去重）");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "event", e: legacy as unknown as WireEvent });
  eq(userRows(s).length, 1, "legacy 事件物化 1 行");
  // 无 id 兼容路径复读：同 itemId 再达被 K7 拒（现状），异 itemId 同文物化第二条（现状）。
  s = reducer(s, { type: "event", e: legacy as unknown as WireEvent });
  eq(userRows(s).length, 1, "同 itemId 再达被 K7 收拢（无 id 现状不变）");
  const other: Record<string, unknown> = { ...legacy, itemId: "inbox-other-2359" };
  s = reducer(s, { type: "event", e: other as unknown as WireEvent });
  eq(userRows(s).length, 2, "异 itemId 无 id 同文物化第二条（无按文本去重）");
}

console.log("\nS7: 突变对照——坏输入被点名、无关键注入不卡死");
{
  // 改名副本：仅内存把 messageId 改名 msgId（tl2356 错配回潜形态），校验器必须点名。
  const renamed: Record<string, unknown> = { ...correlated };
  renamed.msgId = renamed.messageId;
  delete renamed.messageId;
  const problems = validateWireCase(renamed, true);
  ok(problems.length > 0, "改名 msgId 的坏输入被拒绝");
  ok(problems.some((p) => p.includes("messageId") || p.includes("msgId")), `校验问题点名 messageId/msgId：${problems.join("; ")}`);
  // 并存形态（messageId 在 + 额外拼 msgId）同样被点名。
  const coexisting: Record<string, unknown> = { ...plain, msgId: plain.messageId };
  ok(validateWireCase(coexisting, true).length > 0, "并存 msgId 旧键被点名");
  // 注入对照：仅向样例副本注入无关新键 → 校验通过 + 真实 reducer 照常消费
  // （消费者忽略未知字段，演进新增可选字段不卡死前端）。
  const injected: Record<string, unknown> = { ...plain, futureOptionalField: true };
  eq(validateWireCase(injected, true).length, 0, "注入无关新键后校验仍通过");
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "event", e: injected as unknown as WireEvent });
  eq(userRows(s).length, 1, "注入无关键的对象进 reducer 仍物化 1 行");
  eq(userRows(s)[0]?.messageId, "m-2359", "注入不改变消费结果");
}

// ── 另记既有行为观察（任务书 B1.4 末段；不并入本件修复，不固化为断言）────
// 同文两条：实时 id=m-2359（样例 plain），历史 id=m-other。
// 任务书（基准 0534d13562）记录：先 history_replace 后 event 可见两条（=S5，
// 已断言）；反向先 event 后 history_rebase 只留 m-other 一条（未匹配 ID 后按
// 文本折叠）。
// 最新代码（dbc8124916）实测：反向 rebase 后 2 行都保留——tl2256r4 (B3) 给
// userLiveRowPageTwin 加了 !item.messageId guard（surfaceAdmission.ts：带 id
// live 行一律不进文本孪生，异 id=不同消息绝不按正文折叠；注释自证旧「异 ID
// 同文退回文本比较」是 3/3 只剩 M1 的漏显 bug，guard 是防同文误删承重墙，
// 破坏即红对偶钉在 tl2256r4 用例）。无 id live 行（hostAnnounced 形态）的
// 文本折叠路径现状保持（单独观察：同文 rebase 后折剩页行 1 行）。
// 两个观察值都交协调线核对真实业务预期，不把单行固化为正确断言。
console.log("\nOBS: 输入顺序对照观察（另记，非断言）");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "event", e: plain as unknown as WireEvent });
  const beforeRows = userRows(s).length;
  s = reducer(s, { type: "history_rebase", items: [{ kind: "user", id: "h0-0", text: "question-2359", messageId: "m-other" }], startTurn: 0, totalTurns: 1, hasOlder: false });
  const afterRows = userRows(s);
  process.stdout.write(`  OBS   带 id 行：先 event(m-2359, 同文) 后 history_rebase(m-other, 同文)：事件后=${beforeRows} 行 → rebase 后=${afterRows.length} 行，保留=[${afterRows.map((r) => `${r.id}:${r.messageId ?? "无id"}`).join(", ")}]（tl2256r4 B3 guard 后行为，与任务书基准描述不同，交协调线核对预期）\n`);
}

console.log(`\ntl2359 wire contract: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
