import assert from "node:assert/strict";
import { test } from "node:test";
import type { HeartbeatReceipt, TaskCardReceipt } from "../lib/heartbeatReceipt";
import { buildTranscriptRows, buildTurnModels, type FoldMap, type ToolItem } from "../lib/transcriptRows";
import { TranscriptStore } from "../lib/transcriptStore";
import type { HistoryMessage, WireEvent, WireTool } from "../lib/types";
import { historyMessagesToItems, initialState, reducer, type Item } from "../lib/useController";

const upsert = "heartbeat_task_upsert";
const toggle = "heartbeat_task_enable";
const receipt: TaskCardReceipt = { callId: "create", taskId: "a", createdAt: 20, revision: 1, title: "weekly", interval: "1h", enabled: false, action: "created" };
const result: WireTool = { id: "create", name: upsert, runState: "completed", readOnly: false, heartbeatReceipt: receipt };
const user: Item = { id: "u1", kind: "user", text: "schedule it" };
const call = (value: HeartbeatReceipt): ToolItem => ({
  id: value.callId, kind: "tool", name: value.action === "toggled" ? toggle : upsert, args: "", status: "done", readOnly: false, heartbeatReceipt: value,
});
const messages: HistoryMessage[] = [
  { role: "user", content: "schedule it" },
  { role: "assistant", content: "", toolCalls: [{ id: "create", name: upsert, arguments: "", argumentsArchived: true }] },
  { role: "tool", content: "", toolCallId: "create", toolName: upsert, toolResultArchived: true, heartbeatReceipt: receipt },
];
function live(tool: WireTool, kind: WireEvent["kind"] = "tool_result", remote = false) {
  const events: WireEvent[] = [
    { kind: "turn_started", turnId: "turn" },
    { kind: "tool_dispatch", tool: { id: "create", name: upsert, args: "{}", readOnly: false } },
    { kind, tool }, { kind, tool }, { kind: "turn_done", status: "completed", turnId: "turn" },
  ];
  return events.reduce((state, e) => reducer(state, { type: "event", e, remote }), { ...initialState, items: [user] } as typeof initialState).items;
}
function rows(items: Item[], sessionExperience: "concise" | "standard" | "deep" = "standard", folds: FoldMap = new Map()) {
  return buildTranscriptRows(buildTurnModels(items), { sessionExperience, folds, hasOlderHistory: false, turnForUser: () => undefined });
}
function cards(items: Item[]) {
  return rows(items).flatMap((row) => row.kind === "heartbeat" ? [row.receipt] : []);
}

for (const mode of ["concise", "standard", "deep"] as const) {
  test("completed live turn and manual fold in " + mode, () => {
    const items = live(result);
    const view = rows(items, mode);
    assert.deepEqual(view.flatMap((row) => row.kind === "heartbeat" ? [row.receipt] : []), [receipt]);
    assert.equal(view.filter((row) => row.kind === "tool").length, mode === "deep" ? 1 : 0);
    const segment = buildTurnModels(items)[0].segments[0];
    for (const open of [true, false]) {
      const toggled = rows(items, mode, new Map([[segment.key, { open, userOverridden: true, running: false }]]));
      assert.equal(toggled.filter((row) => row.kind === "heartbeat").length, 1);
      assert.equal(toggled.filter((row) => row.kind === "tool").length, open ? 1 : 0);
    }
  });
}

test("two tasks, same-turn toggle and replay retain one card per target", () => {
  const b = { ...receipt, taskId: "b", callId: "other", revision: 2, enabled: true, interval: "2h" };
  const enabled = call({ action: "toggled", callId: "enable", taskId: "a", createdAt: 20, revision: 3, enabled: true });
  const turn = [user, call(receipt), call(b), enabled, enabled, call(receipt)];
  assert.deepEqual(cards(turn), [{ ...receipt, enabled: true, revision: 3 }, b]);
  assert.equal(receipt.enabled, false);
  assert.equal(cards([...turn, ...turn]).length, 2);
  assert.equal(cards([user, call(receipt), call({ ...b, callId: receipt.callId })]).length, 1);
  assert.equal(cards([user, enabled]).length, 0);
  assert.equal(cards([user, call(receipt), { ...user, id: "u2" }, enabled])[0].enabled, false);
  assert.equal(cards([user, call({ ...b, action: "updated" })])[0].action, "updated");
});

for (const runState of [undefined, "unknown", "not_started", "failed", "cancelled", "pending", "running", "user_confirmed"]) {
  test("no actionable receipt for " + String(runState), () => assert.deepEqual(cards(live({ ...result, runState })), []));
}

test("only confirmed local results can create cards", () => {
  const output = JSON.stringify(receipt);
  for (const patch of [
    { err: "denied" }, { id: "" }, { id: "unrelated" }, { name: "bash" }, { name: "heartbeat_task_list" },
    { parentId: "child" }, { readOnly: true }, { output, heartbeatReceipt: undefined },
    { heartbeatReceipt: { ...receipt, taskId: "" } }, { heartbeatReceipt: { ...receipt, createdAt: 0 } },
    { heartbeatReceipt: { ...receipt, callId: "fake" } }, { heartbeatReceipt: { ...receipt, revision: 0 } },
  ]) assert.deepEqual(cards(live({ ...result, ...patch })), []);
  assert.deepEqual(cards(live(result, "tool_result_preview")), []);
  assert.deepEqual(cards(live(result, "tool_result", true)), []);
  for (const status of ["stopped", "unverified", "running", "error"] as const) {
    assert.deepEqual(cards([user, { ...call(receipt), status }]), []);
  }
  assert.deepEqual(cards([user, { kind: "assistant", id: "m", text: output, reasoning: "", streaming: false },
    { kind: "notice", id: "n", level: "info", text: output }, { ...call(receipt), name: "heartbeat_trigger" }]), []);
});

test("archived records require the original matching dispatch, including a nonempty ID", () => {
  const render = (input: HistoryMessage[]) => cards(historyMessagesToItems(input, "history").items);
  assert.deepEqual(render(messages), [receipt]);
  assert.deepEqual(render([messages[2]]), []);
  assert.deepEqual(render([messages[1], { ...messages[2], toolName: "bash" }]), []);
  assert.deepEqual(render([messages[1], { ...messages[2], toolResultError: "failed" }]), []);
  assert.deepEqual(render([{role:"assistant", content:"", toolCalls:[{id:"",name:upsert,arguments:""}]}, {...messages[2], toolCallId:""}]), []);
  assert.deepEqual(render([messages[1], { ...messages[2], content: JSON.stringify(receipt), heartbeatReceipt: undefined }]), []);
  assert.deepEqual(cards(reducer(initialState, { type: "history", messages, remote: true }).items), []);
});

test("paged replay needs neither full tool output nor a scheduler request", async () => {
  const store = new TranscriptStore({
    async HistorySliceForTab() {
      return { entries: messages.map((message, order) => ({ entryId: "e"+order, order, turn: 1, message, refs: [] })),
        nextCursor: "", hasOlder: false, totalTurns: 1, startTurn: 1, endTurn: 1, revision: 1, stale: false };
    },
    async HistoryContentForTab() { throw new Error("archive fetch is forbidden"); },
  });
  for (let i = 0; i < 3; i++) {
    const projection = await store.loadLatest("tab", "/isolated.jsonl");
    assert.ok(projection);
    assert.deepEqual(cards(projection.items), [receipt]);
  }
});
