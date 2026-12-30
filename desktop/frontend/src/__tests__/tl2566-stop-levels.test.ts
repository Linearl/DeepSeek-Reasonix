// tl2566: late stop snapshots, terminal paths and tier ownership across turns.
import assert from "node:assert/strict";
import { initialState, promptEventClock, reducer, type State } from "../lib/useController";

const event = (s: State, turnId: string, kind: "turn_started" | "turn_done") =>
  reducer(s, { type: "event", e: { kind, turnId, status: kind === "turn_done" ? "interrupted" : "in_progress" } });
const tier = (s: State) => [s.cancelRequested, s.stopLevel, s.stopDeadlineUnix];
const failures: string[] = [];
function check(name: string, actual: unknown, expected: unknown) {
  try {
    assert.deepEqual(actual, expected);
    console.log("PASS", name);
  } catch (error) {
    if (!(error instanceof assert.AssertionError)) throw error;
    console.error("FAIL", name, actual, "expected", expected);
    failures.push(name);
  }
}

for (const stopLevel of [1, 2, 3]) {
  const stopDeadlineUnix = stopLevel === 2 ? Math.floor(Date.now() / 1000) + 15 : 0;
  const prefix = "L" + stopLevel + " ";
  const started = event(initialState, "A", "turn_started");
  const busy = { type: "backend_status", turnId: "A", running: true, cancellable: true,
    cancelRequested: true, stopLevel, stopDeadlineUnix, turnEventSeq: 7, snapshotAt: promptEventClock() } as const;
  const active = reducer(started, busy);
  assert.deepEqual(tier(active), [true, stopLevel, stopDeadlineUnix]);
  const stale = { ...busy, snapshotAt: promptEventClock() };
  const done = event(active, "A", "turn_done");
  check(prefix + "interrupted", tier(done), [false, 0, 0]);
  check(prefix + "sweep during cancellation", reducer(active, { type: "turn_finalize_stall" }), active);
  const sweep = reducer({ ...active, cancelRequested: false }, { type: "turn_finalize_stall" });
  check(prefix + "accepted finalization", tier(sweep), [false, 0, 0]);
  check(prefix + "late old read ignored", reducer(done, stale), done);
  const unsent = reducer(active, { type: "unsend" });
  check(prefix + "discarded", tier(event(unsent, "A", "turn_done")), [false, 0, 0]);
  const idle = reducer(active, { ...busy, running: false, cancellable: false, cancelRequested: false,
    stopLevel: 0, stopDeadlineUnix: 0, turnEventSeq: 8, snapshotAt: promptEventClock() });
  check(prefix + "idle read first", tier(event(idle, "A", "turn_done")), [false, 0, 0]);
  check(prefix + "same turn re-announced", tier(event(active, "A", "turn_started")), tier(active));
  const resumed = event(done, "A", "turn_started");
  check(prefix + "same id resumed after completion", [resumed.activeTurnId, resumed.running, ...tier(resumed)], ["A", true, false, 0, 0]);
  const stoppedThenB = reducer(event(done, "B", "turn_started"),
    { ...busy, turnEventSeq: 9, turnId: "B", snapshotAt: promptEventClock() });
  const delayedStart = event(stoppedThenB, "A", "turn_started");
  check(prefix + "old start on stopping B", [delayedStart.activeTurnId, ...tier(delayedStart)], ["B", ...tier(active)]);
  const next = event(active, "B", "turn_started");
  check(prefix + "new turn after lost terminal", tier(next), [false, 0, 0]);
  const stoppingB = reducer(next, { ...busy, turnEventSeq: 9, turnId: "B", snapshotAt: promptEventClock() });
  assert.deepEqual(tier(stoppingB), [true, stopLevel, stopDeadlineUnix]);
  for (const state of [stoppingB, reducer(stoppingB, { type: "unsend" })]) {
    const late = event(state, "A", "turn_done");
    check(prefix + "late terminal, discard=" + state.discardTurn,
      [late.activeTurnId, late.discardTurn, ...tier(late)], ["B", state.discardTurn, ...tier(state)]);
  }
}
const withdrawn = reducer({ ...initialState, running: true, pendingUser: "pending", pendingSubmissionId: "own" }, { type: "unsend" });
const snapshot = (turnId: string, turnSubmissionId?: string) => ({
  type: "backend_status", turnId, turnSubmissionId, running: true, cancellable: true, snapshotAt: promptEventClock(),
} as const);
const start = (turnId: string, submissionId: string) =>
  reducer(withdrawn, { type: "event", e: { kind: "turn_started", turnId, submissionId } });
const own = reducer(withdrawn, snapshot("B", "own"));
check("keep suppression on own snapshot", own.discardTurn, true);
check("keep suppression on own start", start("B", "own").discardTurn, true);
for (const [name, active] of [
  ["new snapshot + missing terminal", reducer(withdrawn, snapshot("C", "other"))],
  ["new snapshot + old runtime", reducer(own, snapshot("C"))],
  ["new event + missing terminal", start("C", "other")],
] as const) {
  const late = event(active, "B", "turn_done");
  const tool = reducer(late, { type: "event", e: { kind: "tool_dispatch", turnId: "C",
    tool: { id: "C-tool", name: "read_file", readOnly: true, args: "{}" } } });
  check(name, [!!tool.discardTurn, tool.activeTurnId, tool.running, ...tier(tool),
    tool.items.some(item => item.kind === "tool" && item.id === "C-tool" && item.status === "running")],
    [false, "C", true, false, 0, 0, true]);
}
const quiet = { type: "backend_status", running: false, snapshotAt: promptEventClock() } as const;
check("an early idle is not admission", reducer(withdrawn, quiet).discardTurn, true);
const idle = reducer(own, quiet);
check("idle after lost terminal", !!idle.discardTurn, false);
assert.deepEqual(failures, []);
