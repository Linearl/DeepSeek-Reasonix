// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2056r3-turnid-guard.test.tsx
// tl2056 R3（第 3 例现场定谳准备·turnId 守卫静默丢弃机理钉）。
// 权威源：rx 09:48 追加派单（第 3 例=正常回合 turn_6166c6c7 commit_deltas=4027
// 全到达零丢弃仍「工作中」，断点收窄至 reducer turnId 守卫）。
//
// 本文件钉 reducer 机理三面：
//   ①守卫吞机理坐实：activeTurnId 陈旧时带新 turnId 的 turn_done 被 return s
//     静默丢（现场形态——pump 层已补 `turnId guard drop` warn 打点，见
//     useController handleWireEvent；机理推定来源=ledger l.active=="" 透传
//     无 TurnID 的 turn_started + `?? s.activeTurnId` 保留，坐实待打点数据）；
//   ②同 turnId 双 turn_done：第一条翻 idle、第二条幂等——嫌疑 A（turntrace
//     ended 位「先落者赢静默后续」）在 reducer 面的对照：trace 层静默只管
//     日志行（internal/turntrace Observe 为 void 纯观测，ledger.go:642 在
//     Append 落盘后独立调用，无转发语义），reducer 层事件本身照常处理；
//   ③守卫放行正路：activeTurnId 匹配的 turn_done 照常翻 idle（守卫没误伤）。

const { initialState, reducer, turnWorkingFacesPresent } = await import("../lib/useController");
import type { Item, State } from "../lib/useController";
import type { WireEvent } from "../lib/types";

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const match = actual === expected;
  if (!match) process.stdout.write(`        expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
  ok(match, label);
}

const userItem = { kind: "user", id: "u-1", text: "干个活" } as Item;

function runningState(activeTurnId: string | undefined): State {
  return {
    ...initialState,
    running: true,
    turnActive: true,
    cancellable: true,
    activeTurnId,
    items: [userItem, { kind: "assistant", id: "a-1", text: "", streaming: true } as Item],
  };
}

function dispatch(state: State, e: WireEvent): State {
  return reducer(state, { type: "event", e });
}

// ① 守卫吞机理坐实（现场形态）：activeTurnId 陈旧 → 带新 turnId 的 turn_done
//    被 return s 静默丢——状态引用相等即证据（reducer 纯函数无副作用出口）。
{
  const before = runningState("turn_stale_anchor");
  const after = dispatch(before, { kind: "turn_done", turnId: "turn_fresh_6166" });
  eq(after === before, true, "stale activeTurnId: fresh-turn turn_done is silently dropped (现场机理钉)");
  eq(after.activeTurnId, "turn_stale_anchor", "dropped turn_done leaves the stale anchor untouched");
  eq(after.running, true, "dropped turn_done leaves the tab 工作中 (the field scene)");
  eq(turnWorkingFacesPresent(after), true, "working faces survive the drop");
}

// ② 同 turnId 双 turn_done：第一条翻 idle，第二条幂等无害——turntrace ended
//    位（嫌疑 A）的静默只作用于 trace 日志行，reducer 层事件照常处理。
{
  let s = runningState("turn_same");
  const first = dispatch(s, { kind: "turn_done", turnId: "turn_same" });
  eq(first.running, false, "first turn_done (same id) flips to idle");
  eq(first.activeTurnId, undefined, "first turn_done clears the anchor");
  const second = dispatch(first, { kind: "turn_done", turnId: "turn_same" });
  eq(second === first || (second.running === false && second.activeTurnId === undefined), true, "second turn_done (same id) is an idle-idempotent no-op");
  ok(second.running === false, "double turn_done never resurrects 工作中");
  void s;
}

// ③ 守卫放行正路：activeTurnId 匹配 → turn_done 照常翻 idle（守卫无误伤）。
{
  const before = runningState("turn_match");
  const after = dispatch(before, { kind: "turn_done", turnId: "turn_match" });
  eq(after.running, false, "matching turn_done flips to idle (guard pass-through)");
  eq(after.activeTurnId, undefined, "matching turn_done clears the anchor");
}

// ④ 守卫放行旁路：activeTurnId 未设（undefined）→ 带 turnId 的 turn_done
//    放行（守卫要求双侧都有值才丢）——清锚类治本的放行语义预演。
{
  const before = runningState(undefined);
  const after = dispatch(before, { kind: "turn_done", turnId: "turn_any" });
  eq(after.running, false, "unset anchor: turn_done passes the guard and flips to idle");
}

// ⑤ turn_started 带 turnId 置锚（守卫的数据源正面钉）。
{
  const before = runningState(undefined);
  const after = dispatch(before, { kind: "turn_started", turnId: "turn_new" });
  eq(after.activeTurnId, "turn_new", "turn_started with turnId sets the anchor");
  eq(after.running, true, "turn_started arms the working faces");
}

// ⑥ turn_started 不带 turnId：保留现锚（`?? s.activeTurnId` 现行语义——
//    陈旧锚风险的存在面，机理推定来源；治本修法候拍板，本文件只记录现状）。
{
  const before = runningState("turn_old");
  const after = dispatch(before, { kind: "turn_started" });
  eq(after.activeTurnId, "turn_old", "turn_started without turnId keeps the old anchor (现行语义·风险面记录)");
  eq(after.running, true, "turn_started without turnId still arms working faces");
  // 该形态下随后带新 turnId 的 turn_done 即触发①的静默丢——打点已就位
  // （`turnId guard drop`），坐实后按数据修守卫判定。
}

process.stdout.write(`\ntl2056r3 turnid-guard: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
