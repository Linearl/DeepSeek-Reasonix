// Run: tsx src/__tests__/tl2003-fence-backfill.test.ts
//
// tl2003 验收②：stale fence 丢弃 turn 内容后对账必须恢复当前视图（不需关
// tab 重开），跨 tab / 跨轮各一条破坏即红用例。
//
// tl2003 现场（20261204 联网调研1，desktop.log 14:18:29 / 14:18:42）两个
// 条件打破了 tl1444 的被动回填假设（「对账后下一条放行事件必然暴露 seq 缺
// 口 → 权威重放回填」）：
//   ① fork/promote 让会话身份两次搬迁，移动 follow 的 release/重播种让投
//      影器游标自愈到后端 floor（turn 终态时 floor=latest，缺口判定永假）；
//   ② 搬迁窗后的事件全部 seq-less（账本未绑窗内 append 不落账），永不暴露
//      缺口——被吞增量既无重放请求、也无历史覆盖，只能重开 tab。
//
// 修复：对账体（schedulePromptFenceReconcile）在锚重挂后，把本 episode 最
// 早被吞的 seq 交给 projector.requestFenceBackfill —— 游标强制压回被吞段之
// 前并请求持久账本重放。重放通道不带 sessionGeneration（fence 不拦）；已
// 上屏内容由 657 水位线与 tl1739r2 turn-id 去重防双绘。
//
// 本件钉四段：
//   ① 跨轮（破坏即红）：fence 吞掉 mid-turn 增量后 turn 终态、后续事件全
//      部 seq-less（现场②形态）——无 requestFenceBackfill 时游标自愈到
//      latest 永不重放；修复后对账体调用它，游标压回、重放逐条回填。
//   ② 跨 tab（破坏即红）：tabA 被 fence 吞增量并回填，tabB 同窗口的游标
//      与重放面零扰动（per-tab 隔离不被回填通道跨污染）。
//   ③ 双绘防线：已上屏增量（水位线已过）的回填重放被 reducer 水位线裁决
//      丢弃——回填通道不重绘已渲染内容。
//   ④ 无害守卫：seq-less（≤0/undefined）的 fence 丢弃不触发回填。

import assert from "node:assert/strict";
import type { AppBindings } from "../lib/bridge";
import type { TurnEventEnvelope, TurnEventReplayView, WireEvent } from "../lib/types";

const binding: Partial<AppBindings> = {};
Object.defineProperty(globalThis, "window", {
  configurable: true,
  value: { go: { main: { App: binding as AppBindings } } } as Window,
});

const { TurnEventProjector } = await import("../lib/turnEventProjection");

function drain(): Promise<void> {
  return new Promise((r) => setTimeout(r, 30));
}

async function waitFor(predicate: () => boolean, label: string): Promise<void> {
  for (let i = 0; i < 200; i += 1) {
    if (predicate()) return;
    await drain();
  }
  throw new Error(`timeout waiting for ${label}`);
}

// ---- ① 跨轮（破坏即红）：turn 终态 + 后续全 seq-less 的主动回填 ----
{
  binding.TurnEventsForTab = async (_tabId: string, afterSeq: number): Promise<TurnEventReplayView> => {
    const envelopes: TurnEventEnvelope[] = [4, 5, 6, 7, 8].map((seq) => ({
      seq,
      turnId: "turn-a",
      createdAt: 0,
      event: { kind: seq === 8 ? "turn_done" : "text", text: `被吞增量#${seq}` },
    } as unknown as TurnEventEnvelope));
    return {
      events: envelopes.filter((envelope) => envelope.seq > afterSeq),
      floorSeq: 0,
      latestSeq: 8,
      nextAfterSeq: 8,
      hasMore: false,
      resetRequired: false,
      runtimeEpoch: "epoch-1",
    };
  };
  const projector = new TurnEventProjector();
  const delivered: WireEvent[] = [];
  projector.bind((event) => delivered.push(event));

  // 现场形态复刻：游标 3（seq 1-3 已上屏）；fence 回收期吞掉 4..8（从不进
  // acceptLive，游标停在 3）；turn 在账本侧终态（floor=latest=8）。移动
  // follow 的重播种把游标自愈到 8（observeRuntime 读 floor=latest）——此后
  // `latest > projected` 永假、后续事件 seq-less 永不暴露缺口（tl1444 的被
  // 动假设失效形态）。
  projector.observeRuntime("turn-tab", "epoch-1", 3, 3, false);
  for (let seq = 4; seq <= 8; seq += 1) {
    assert.equal(projector.acceptLive("turn-tab", { kind: "text", seq } as WireEvent, "epoch-1"), true,
      "fence 在 handleWireEvent 层丢弃（不调 acceptLive）之前，投影器本体对增量无意见——此断言只钉 acceptLive 语义不变");
  }
  projector.observeRuntime("turn-tab", "epoch-1", 8, 8, false); // floor=latest 的自愈播种
  assert.deepEqual(delivered.map((e) => e.seq), [], "被动假设下无任何回填（现场黑屏形态）");

  // 修复面：对账体（锚重挂后）主动回填——最早被吞 seq=4，压到 3 之前重放。
  projector.requestFenceBackfill("turn-tab", 4);
  await waitFor(() => delivered.length >= 5, "durable replay back-fill");
  assert.deepEqual(
    delivered.map((e) => e.seq),
    [4, 5, 6, 7, 8],
    `被吞的整段 turn 增量必须逐条回填，got ${JSON.stringify(delivered.map((e) => e.seq))}`,
  );
  assert.equal(delivered[0]?.text, "被吞增量#4", "回填首条是被吞的第 4 条");
}

// ---- ② 跨 tab（破坏即红）：回填通道 per-tab 隔离 ----
{
  const perTab: Record<string, number[]> = { fenced: [], quiet: [] };
  let quietCursorSeen = -1;
  binding.TurnEventsForTab = async (tabId: string, afterSeq: number): Promise<TurnEventReplayView> => {
    if (tabId === "quiet-tab") {
      quietCursorSeen = afterSeq; // quiet tab 若被误回填，这里会留下调用痕迹
      return { events: [], floorSeq: 0, latestSeq: 2, nextAfterSeq: 2, hasMore: false, resetRequired: false, runtimeEpoch: "epoch-1" };
    }
    const envelopes: TurnEventEnvelope[] = [2, 3].map((seq) => ({
      seq,
      turnId: "turn-b",
      createdAt: 0,
      event: { kind: "text", text: `tabA 回填#${seq}` },
    } as unknown as TurnEventEnvelope));
    return {
      events: envelopes.filter((envelope) => envelope.seq > afterSeq),
      floorSeq: 0,
      latestSeq: 3,
      nextAfterSeq: 3,
      hasMore: false,
      resetRequired: false,
      runtimeEpoch: "epoch-1",
    };
  };
  const projector = new TurnEventProjector();
  projector.bind((event) => {
    perTab[event.tabId === "fenced-tab" ? "fenced" : "quiet"].push(event.seq ?? -1);
  });

  // tabA：fence 吞掉 seq 2-3（游标停 1）；tabB：正常直播到 2，无 fence 丢弃。
  projector.observeRuntime("fenced-tab", "epoch-1", 1, 1, false);
  projector.observeRuntime("quiet-tab", "epoch-1", 2, 2, false);
  projector.requestFenceBackfill("fenced-tab", 2);
  await waitFor(() => perTab.fenced.length >= 2, "fenced tab back-fill");
  assert.deepEqual(perTab.fenced, [2, 3], "fenced tab 的被吞增量回填");
  await drain();
  assert.deepEqual(perTab.quiet, [], "quiet tab 不得被回填通道污染");
  assert.equal(quietCursorSeen, -1, "quiet tab 不得发起任何重放调用");
  // quiet tab 直播语义原样。
  assert.equal(projector.acceptLive("quiet-tab", { kind: "text", seq: 3 } as WireEvent, "epoch-1"), true, "quiet tab 增量照常放行");
}

// ---- ③ 双绘防线：已上屏增量的回填被水位线裁决（657 不回退） ----
{
  const { initialState, reducer } = await import("../lib/useController");
  let s = reducer(initialState, { type: "stream_batch", segments: [{ kind: "text", delta: "已上屏#1", seq: 4 }] });
  assert.ok((s.live?.text ?? "").includes("已上屏#1"));
  // 回填重放把同一段（seq 4 ≤ 水位线）再派发一次：水位线裁决丢弃，不重复入屏。
  const before = s.live?.text ?? "";
  s = reducer(s, { type: "stream_batch", segments: [{ kind: "text", delta: "已上屏#1", seq: 4 }] });
  assert.equal(s.live?.text ?? "", before, "水位线必须丢弃回填重放的已上屏段（657 双绘防线）");
  // 未上屏的被吞段照常入屏。
  s = reducer(s, { type: "stream_batch", segments: [{ kind: "text", delta: "；回填新段", seq: 5 }] });
  assert.ok((s.live?.text ?? "").includes("；回填新段"), "被吞段（seq > 水位线）入屏");
}

// ---- ④ 无害守卫：seq-less 丢弃不触发回填 ----
{
  binding.TurnEventsForTab = async () => {
    throw new Error("seq-less fence drops must not request a replay");
  };
  const projector = new TurnEventProjector();
  projector.bind(() => {});
  projector.observeRuntime("no-seq-tab", "epoch-1", 5, 5, false);
  projector.requestFenceBackfill("no-seq-tab", 0);
  projector.requestFenceBackfill("no-seq-tab", Number.NaN);
  await drain();
  process.stdout.write("seq-less guard passed\n");
}

process.stdout.write("tl2003-fence-backfill: all assertions passed\n");
