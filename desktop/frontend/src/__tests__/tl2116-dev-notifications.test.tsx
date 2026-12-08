import assert from "node:assert/strict";
import test from "node:test";
import {
  executeDevNotificationAction,
  fetchDevNotifySnapshot,
  markDevNotificationRead,
  queueDevPollVote,
} from "../lib/devNotifications";

test("tl2116: executeDevNotificationAction allows only open_url/open_webview/set_setting", () => {
  const called: string[] = [];
  const executors = {
    openUrl: (u: string) => called.push(`url:${u}`),
    openWebview: (u: string) => called.push(`webview:${u}`),
    setSetting: (k: string, v: string) => called.push(`setting:${k}=${v}`),
  };

  assert.equal(executeDevNotificationAction({ key: "open_url", value: "https://reasonix.iepose.cn" }, executors), true);
  assert.equal(executeDevNotificationAction({ key: "open_webview", value: "https://reasonix.iepose.cn/a" }, executors), true);
  assert.equal(executeDevNotificationAction({ key: "set_setting", value: "desktop.layout_style=workbench" }, executors), true);

  // Unsupported or unsafe directives must be rejected fail-closed.
  assert.equal(executeDevNotificationAction({ key: "exec_shell", value: "whoami" }, executors), false);
  assert.equal(executeDevNotificationAction({ key: "open_url", value: "javascript:alert(1)" }, executors), false);
  assert.equal(executeDevNotificationAction({ key: "set_setting", value: "invalid_without_equals" }, executors), false);

  assert.deepEqual(called, [
    "url:https://reasonix.iepose.cn",
    "webview:https://reasonix.iepose.cn/a",
    "setting:desktop.layout_style=workbench",
  ]);
});

test("tl2116: silent degrade when bridge is unavailable or throws", async () => {
  const origGo = (globalThis as Record<string, unknown>).go;
  try {
    (globalThis as Record<string, unknown>).go = undefined;
    const snap = await fetchDevNotifySnapshot();
    assert.equal(snap.enabled, false);
    assert.deepEqual(snap.notifications, []);
    assert.deepEqual(snap.polls, []);

    (globalThis as Record<string, unknown>).go = {
      main: {
        App: {
          DevNotifyDispatch: async () => {
            throw new Error("NAS unreachable");
          },
        },
      },
    };
    const snap2 = await fetchDevNotifySnapshot();
    assert.equal(snap2.enabled, false);
  } finally {
    (globalThis as Record<string, unknown>).go = origGo;
  }
});

test("tl2116: mark_read and queue_vote dispatch through DevNotifyDispatch", async () => {
  const calls: Array<{ op: string; payload: string }> = [];
  const origGo = (globalThis as Record<string, unknown>).go;
  try {
    (globalThis as Record<string, unknown>).go = {
      main: {
        App: {
          DevNotifyDispatch: async (op: string, payload: string) => {
            calls.push({ op, payload });
            return JSON.stringify({
              enabled: true,
              notifications: [],
              polls: [{ id: "p1", title: "Topic", options: [{ id: "o1", label: "Opt1" }], myVote: "o1" }],
              pendingVotes: { p1: "o1" },
            });
          },
        },
      },
    };
    await markDevNotificationRead("uuid-1");
    const snap = await queueDevPollVote("p1", "o1");
    assert.equal(snap.enabled, true);
    assert.equal(snap.pendingVotes.p1, "o1");
    assert.deepEqual(calls, [
      { op: "mark_read", payload: JSON.stringify({ uuid: "uuid-1" }) },
      { op: "queue_vote", payload: JSON.stringify({ poll_id: "p1", option_id: "o1" }) },
    ]);
  } finally {
    (globalThis as Record<string, unknown>).go = origGo;
  }
});
