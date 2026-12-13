// tl1902 零份面收口（20261211 复发升级）判定钉。
//
// 背景：双份面归一化（userLiveRowPageTwin 铺到全部页面到达合并点）以「页面
// user 同文全集」为折叠依据，没有孪生在场证据——页面里任意同文历史行（重复
// prompt 场景）都触发折叠，而在途消息的持久化孪生行未必在这页上（取页先于
// 落盘 / 旧区补史页不含最新区）→ live 行被误杀 = 零份渲染（20261211 ANC 现场：
// 气泡整条消失、assistant 开场复述顶替、回合结束重新水合恢复）。任务书教训 B：
// fence 松则双写（双份面）、紧则不流（零份面），两现象同根。
//
// 收口形态：孪生在场证据 = 持久化 user 行序列增长（pageUserTwinExtension 尾锚
// 对齐）；旧区 prepend（loadOlder / tl1332 补史分片）与 history_page prepend
// 模式结构性不含孪生，折叠整体撤除。
//
// 覆盖组：
//   A. 双份面回归钉（20261201 抓包路径，验收1/6）：孪生随页到达 → 折叠 live
//      行，新消息恰渲染一次；
//   B. 零份面对偶红转绿（ANC 现场，验收4）：同文历史行在页 + 孪生未随页（页
//      与驻留前缀持平）→ 在途行不消失（基线误杀形态行数=0 即红）；回合结束
//      重新水合（孪生随页到达）后恰一份不双份；
//   C. 旧区 prepend 不折叠（loadOlder / tl1332 补史分片，误杀点撤除钉）；
//   D. history_page prepend 模式不折叠（同 C，另一到达通道）；
//   E. tl2016 首页形态保持：空前缀首页折叠 announce 孪生（双份面钉不回退）；
//   F. pageUserTwinExtension 判定语义钉；
//   G. 丢弃埋点钉（验收5）：折叠 / replace 擦除落 frontendLog ring，携带
//      mode + reason + entryId。
import { drainFrontendLogRing } from "../lib/frontendLog";
import { initialState, reducer } from "../lib/useController";
import type { Item } from "../lib/useController";
import { pageUserTextSequence, pageUserTwinExtension } from "../lib/surfaceAdmission";
import type { WireEvent } from "../lib/types";

function ok(cond: unknown, msg: string): void {
  if (!cond) throw new Error(`FAIL: ${msg}`);
}
function eq(actual: unknown, expected: number | string, msg: string): void {
  if (actual !== expected) throw new Error(`FAIL: ${msg}: got ${String(actual)}, want ${String(expected)}`);
}

const ev = (event: Omit<WireEvent, "seq">, seq?: number): { type: "event"; e: WireEvent } => ({
  type: "event",
  e: { ...event, seq } as WireEvent,
});

const userRows = (s: { items: Item[] }) => s.items.filter((item) => item.kind === "user");
const countText = (s: { items: Item[] }, text: string) => userRows(s).filter((item) => item.kind === "user" && item.text === text).length;

const assistantRow = (id: string, text: string): Item => ({ kind: "assistant", id, text, reasoning: "", streaming: false });
const historyUserRow = (id: string, text: string): Item => ({ kind: "user", id, text, historyTurn: 1 });

// 基座：前缀历史（1 条 user + 1 条 assistant）经 history_replace 上屏。
function baseSurface(userText: string): ReturnType<typeof reducer> {
  return reducer(initialState, {
    type: "history_replace",
    items: [historyUserRow("h1-0", userText), assistantRow("a:turn-1:0", "上一轮回答")],
    startTurn: 0,
    totalTurns: 2,
    hasOlder: false,
    revision: 1,
  });
}

// 在途乐观行（composer 提交）。
function optimisticTurn(s: ReturnType<typeof reducer>, text: string, submissionId: string): ReturnType<typeof reducer> {
  return reducer(s, { type: "user", seq: 5, text, submissionId });
}

// ── A. 双份面回归钉：孪生随页到达 → 折叠 live 行，新消息恰一份 ────────────────
{
  let s = baseSurface("旧问题");
  s = optimisticTurn(s, "继续", "sub-a1");
  eq(countText(s, "继续"), 1, "在途乐观行上屏（1 份）");
  // 孪生落盘后随 rebase 页到达：页 = 前缀区 + 孪生行（序列增长）。
  s = reducer(s, {
    type: "history_rebase",
    items: [historyUserRow("h1-0", "旧问题"), assistantRow("a:turn-1:0", "上一轮回答"), historyUserRow("h2-1", "继续")],
    startTurn: 0,
    totalTurns: 3,
    hasOlder: false,
    revision: 2,
  });
  eq(countText(s, "继续"), 1, "双份面钉：孪生随页到达折叠乐观行，新消息恰渲染一次（20261201 抓包路径=1）");
  eq(userRows(s).length, 2, "整表 user 行数正确（旧消息 + 孪生页面行）");
}

// ── A2. 验收1 字面构造：乐观行 + 回放通道（user_input announce 同文）双入列 → 1 行 ┐
{
  let s = baseSurface("旧问题");
  s = optimisticTurn(s, "继续", "sub-a2");
  // 回放通道：无 itemId announce（hostAnnounced 形态）与 pendingUser 同文 → 入列闸拒收。
  s = reducer(s, ev({ kind: "user_input", text: "继续" }, 2));
  eq(countText(s, "继续"), 1, "乐观+回放双通道同文：announce 被 pendingUser 判定拒收，恰渲染一次（验收1 字面构造）");
}

// ── B. 零份面对偶红转绿（ANC 现场，验收4）─────────────────────────────────────
{
  // 用户重复发同文：历史里已有「继续」，在途新消息也是「继续」。
  let s = baseSurface("继续");
  s = optimisticTurn(s, "继续", "sub-b1");
  eq(countText(s, "继续"), 2, "同文历史行 + 在途乐观行并存（打字重复合法，1712 族钉语义）");
  // 回合在途 mid-turn rebase：页与驻留前缀持平（取页先于落盘，孪生不在页中）
  // ——基线（同文全集折叠）在此把在途行误杀 = 行数 0 份，破坏即红。
  s = reducer(s, {
    type: "history_rebase",
    items: [historyUserRow("h1-0", "继续"), assistantRow("a:turn-1:0", "上一轮回答")],
    startTurn: 0,
    totalTurns: 2,
    hasOlder: false,
    revision: 2,
  });
  eq(countText(s, "继续"), 2, "零份面收口：无增长页（孪生未随页到达）不折叠在途行，气泡不消失");
  // 回合结束重新水合：孪生随页到达（序列增长）→ 折叠乐观行、保页面行，恰一份。
  s = reducer(s, {
    type: "history_rebase",
    items: [historyUserRow("h1-0", "继续"), assistantRow("a:turn-1:0", "上一轮回答"), historyUserRow("h2-1", "继续")],
    startTurn: 0,
    totalTurns: 3,
    hasOlder: false,
    revision: 3,
  });
  eq(countText(s, "继续"), 2, "重新水合后：旧同文行 + 新消息孪生页面行（新消息恰一份，不双份）");
  const optimisticGone = !s.items.some((item) => item.kind === "user" && item.id === "u5");
  ok(optimisticGone, "重新水合后乐观行已折叠进孪生页面行（in-memory 行让位 durable 行）");
}

// ── C. 旧区 prepend 不折叠（loadOlder / tl1332 补史分片，误杀点撤除钉）────────
{
  let s = baseSurface("继续");
  s = optimisticTurn(s, "继续", "sub-c1");
  // 旧区补史页 prepend：页在替换区之前落位，含同文历史行，不含在途行的孪生。
  s = reducer(s, {
    type: "history_prepend",
    items: [historyUserRow("h0-0", "继续"), assistantRow("a:turn-0:0", "更早的回答")],
    removeIds: [],
    startTurn: 0,
    totalTurns: 5,
    hasOlder: true,
    revision: 2,
  });
  eq(countText(s, "继续"), 3, "旧区 prepend 不折叠在途行（基线同文全集折叠误杀=2，零份面）");
  eq(s.items[0]?.id, "h0-0", "旧区页仍落位在前缀头部（prepend 语义不变）");
}

// ── D. history_page prepend 模式不折叠（tl1332 后台 fill 走的另一通道）────────
{
  let s = baseSurface("继续");
  s = optimisticTurn(s, "继续", "sub-d1");
  s = reducer(s, {
    type: "history_page",
    page: {
      messages: [
        { role: "user", content: "继续" },
        { role: "assistant", content: "更早的回答" },
      ],
      startTurn: 0,
      totalTurns: 5,
      hasOlder: true,
      revision: 2,
    },
    mode: "prepend",
  } as unknown as Parameters<typeof reducer>[1]);
  const optimisticSurvived = s.items.some((item) => item.kind === "user" && item.id === "u5");
  ok(optimisticSurvived, "history_page prepend（旧区页）不折叠在途行（零份面误杀点之三撤除）");
}

// ── E. tl2016 首页形态保持：空前缀首页折叠 announce 孪生（双份面钉不回退）─────
{
  // host-announced 行先上屏（后端直提 announce），首页后到且携带孪生。
  let s = reducer(initialState, ev({ kind: "user_input", text: "The app updated, continue." }, 1));
  eq(countText(s, "The app updated, continue."), 1, "announce 行上屏（空前缀）");
  s = reducer(s, {
    type: "history_prepend",
    items: [historyUserRow("h1-0", "The app updated, continue."), assistantRow("a:turn-1:0", "恢复现场")],
    removeIds: [],
    startTurn: 0,
    totalTurns: 1,
    hasOlder: false,
    revision: 1,
  });
  eq(countText(s, "The app updated, continue."), 1, "tl2016 首页形态：announce 行与首页孪生折叠（同文折叠保留在首页落空前缀形态）");
}

// ── F. pageUserTwinExtension 判定语义钉 ───────────────────────────────────────
{
  eq(pageUserTwinExtension(["a", "b"], ["a", "b"]).size, 0, "页面与替换区持平（取页先于落盘）→ 无孪生候选");
  ok(pageUserTwinExtension(["a", "b"], ["a", "b", "c"]).has("c"), "序列增长行是孪生候选");
  ok(!pageUserTwinExtension(["a", "b"], ["a", "b", "c"]).has("a"), "重叠区行不是候选");
  eq(pageUserTwinExtension([], ["x", "y"]).size, 2, "空前缀（首页/tl2016 形态）→ 全页为候选");
  ok(pageUserTwinExtension(["a", "b"], ["b", "c"]).has("c"), "部分重叠（尾锚对齐）后增长行是候选");
  eq(pageUserTwinExtension(["a", "b"], ["x"]).size, 1, "完全发散（rewind 重写）→ 现状语义放行全页候选");
  eq(pageUserTwinExtension(["a", "b"], []).size, 0, "空页 → 无候选");
  eq(pageUserTextSequence([{ kind: "user", id: "1", text: "u" } as Item, assistantRow("2", "a"), { kind: "user", id: "3", text: "v" } as Item]).join(","), "u,v", "有序 user 同文序列派生（尾锚对齐的输入）");
}

// ── G. 丢弃埋点钉（验收5）：折叠 / replace 擦除落 frontendLog ring ─────────────
{
  // G1: rebase 折叠埋点。
  drainFrontendLogRing();
  let s = baseSurface("旧问题");
  s = optimisticTurn(s, "继续", "sub-g1");
  s = reducer(s, {
    type: "history_rebase",
    items: [historyUserRow("h1-0", "旧问题"), assistantRow("a:turn-1:0", "上一轮回答"), historyUserRow("h2-1", "继续")],
    startTurn: 0,
    totalTurns: 3,
    hasOlder: false,
    revision: 2,
  });
  const foldLine = drainFrontendLogRing().find((line) => line.includes("twin_fold"));
  ok(foldLine !== undefined, "折叠埋点落 ring（twin_fold）");
  ok(foldLine!.includes("mode=rebase"), `埋点携带判定模式 mode=rebase — ${foldLine}`);
  ok(foldLine!.includes("entryId=u5"), `埋点携带 entryId — ${foldLine}`);
  // G2: replace 擦除埋点（行为不变，只观测）。独立基座：前缀 + 在途乐观行，
  // replace 整表重建时在途行被擦 → 埋点落 ring。
  drainFrontendLogRing();
  let g2 = baseSurface("旧问题");
  g2 = optimisticTurn(g2, "继续", "sub-g2");
  g2 = reducer(g2, {
    type: "history_replace",
    items: [historyUserRow("h9-0", "旧问题"), historyUserRow("h9-1", "继续"), assistantRow("a:turn-2:0", "新回答")],
    startTurn: 0,
    totalTurns: 3,
    hasOlder: false,
    revision: 4,
  });
  const wipeLine = drainFrontendLogRing().find((line) => line.includes("replace_wipe"));
  ok(wipeLine !== undefined, "replace 擦除埋点落 ring（replace_wipe）");
  ok(wipeLine!.includes("mode=replace"), `擦除埋点携带判定模式 mode=replace — ${wipeLine}`);
  ok(wipeLine!.includes("entryId="), `擦除埋点携带 entryId — ${wipeLine}`);
  // G3: 无增长 rebase（在途行保留）不产生折叠埋点。
  drainFrontendLogRing();
  let s2 = baseSurface("继续");
  s2 = optimisticTurn(s2, "继续", "sub-g3");
  s2 = reducer(s2, {
    type: "history_rebase",
    items: [historyUserRow("h1-0", "继续"), assistantRow("a:turn-1:0", "上一轮回答")],
    startTurn: 0,
    totalTurns: 2,
    hasOlder: false,
    revision: 2,
  });
  eq(drainFrontendLogRing().filter((line) => line.includes("twin_fold")).length, 0, "保留路径（无孪生到场）零埋点（控量）");
}

process.stdout.write("tl1902 user row zero-face tests passed\n");
