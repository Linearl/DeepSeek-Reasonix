import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { act } from "react";
import { installBridgeApp, installDom, renderComposer } from "./composerInboxHarness";
import { drainFrontendLogRing } from "../lib/frontendLog";
import { reportBootSubmission } from "../lib/bootTimeline";
import { initialState, reducer } from "../lib/useController";

const appSource = readFileSync(new URL("../App.tsx", import.meta.url), "utf8");
const controllerSource = readFileSync(new URL("../lib/useController.ts", import.meta.url), "utf8").replace(/\r\n/g, "\n");
assert.match(appSource, /^\s*bootSurface=\{[^}]*startupSplashVisible[^}]*\(workspacePanelOpen && workspacePanelMaximized\)[^}]*state\.bootHydrated/m);
assert.match(appSource, /^\s*return await sendToTab\(sourceTabId, .*refSummary, composerStarted\);/m);
assert.match(controllerSource, /^\s*dispatchTo\(tabId, \{ type: "history", messages: \[\] \}\);\s*dispatchTo\(tabId, \{ type: "hydrate_done", completed: true \}\);/m);
for (const tab of ["targetTabId", "tabId"]) {
  const pageApplied = `dispatchTo(${tab}, { type: "history_page", page, mode: "replace" });`;
  assert.ok(controllerSource.includes(`${pageApplied}\n      dispatchTo(${tab}, { type: "hydrate_done", completed: true });`),
    `successful page load missing completion for ${tab}`);
}
assert.match(controllerSource, /^\s*reportBootSubmission\(submissionId, composerStarted\);/m);

const dom = installDom();
installBridgeApp({ ReportFrontendLog: async () => {} });
const marks = () => drainFrontendLogRing().filter(line => line.includes("[frontend:boot-timeline]")).join("\n");
const loading = reducer(initialState, { type: "hydrate_start", reason: "startup" });
assert.ok(!loading.bootHydrated && !reducer(loading, { type: "hydrate_done" }).bootHydrated);
assert.ok(!reducer(loading, { type: "hydrate_error", reason: "startup", error: "failed" }).bootHydrated);
assert.equal(reducer(loading, { type: "hydrate_done", completed: true }).bootHydrated, true);

let started: number | undefined;
const { root, rerender } = await renderComposer({
  onSend: (_text, _submit, _tab, _structured, _summary, at) => { started = at; },
}, true);
try {
  assert.equal(marks(), "", "unselected or hidden composer");
  await rerender({ bootSurface: "hydrated", readOnly: true });
  await rerender({ readOnly: false, disabled: true });
  assert.equal(marks(), "", "disabled input");
  await rerender({ disabled: false, bootSurface: "editing", submitDisabled: true });
  assert.match(marks(), /kind=input_editable/);
  await rerender({ bootSurface: "hydrated", running: true, submitDisabled: false });
  assert.equal(marks(), "", "a follow-up is not a new turn");
  await rerender({ bootSurface: "loading", running: false });
  const early = marks();
  assert.match(early, /kind=send_capable/);
  assert.doesNotMatch(early, /composer_ready|send_enabled/);
  await rerender({ bootSurface: "hydrated" });
  const ready = marks();
  assert.match(ready, /kind=composer_ready atMs=\d+ epochMs=\d+/);
  assert.doesNotMatch(ready, /send_enabled/);
  const button = () => document.querySelector<HTMLButtonElement>(".composer__btn--send")!;
  assert.equal(button().disabled, true, "blank draft stays disabled");
  await rerender({ insertRequest: { id: 2598, text: "private draft", mode: "replace" } });
  assert.equal(button().disabled, false);
  const enabled = marks();
  assert.match(enabled, /kind=send_enabled/);
  assert.doesNotMatch(enabled, /composer_ready|private draft|session-a|tab-a/);
  const before = Date.now();
  await act(async () => { button().click(); });
  assert.ok(started !== undefined && started >= before && started <= Date.now());
  reportBootSubmission("hello", started);
  const sent = marks();
  assert.match(sent, /kind=composer_submit .*key=1335831723/);
  assert.doesNotMatch(sent, /hello|private draft|queued/);
} finally {
  await act(async () => { root.unmount(); });
  dom.window.close();
}
