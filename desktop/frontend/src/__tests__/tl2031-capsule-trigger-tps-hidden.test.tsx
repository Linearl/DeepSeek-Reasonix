// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2031-capsule-trigger-tps-hidden.test.tsx
//
// tl2031 acceptance — the composer toolbar「任务与子代理」capsule trigger must
// NOT render its `~N tok/s` readout (tl1928 live4 retirement, user feedback
// 20261205): numbers live inside the panel rows only.
//   A1 collapsed trigger: no TPS readout at all, running-count badge intact
//      (破坏即红: re-adding the `[data-capsule-trigger-tps]` span turns A1 red)
//   A2 panel open: per-row `[data-capsule-tps]` readouts keep streaming
//      (对偶方向: deleting the panel-row readouts turns A2 red)
//   A3 lab flag subagentTps OFF: row readouts hide (flag semantics unchanged),
//      trigger stays numberless either way
//   G  source/CSS guards: no `data-capsule-trigger-tps` / `.capsule__tps` left

import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { JSDOM } from "jsdom";
import type { State } from "../lib/useController";
import type { JobView, WireEvent } from "../lib/types";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css") || specifier.endsWith(".svg") || specifier.endsWith(".png")) {
      return nextResolve("./asset-stub-for-tests.ts", { ...context, parentURL: import.meta.url });
    }
    return nextResolve(specifier, context);
  },
});

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.ResizeObserver = class ResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
globalThis.requestAnimationFrame = ((cb: FrameRequestCallback) =>
  setTimeout(() => cb(Date.now()), 0) as unknown as number) as typeof requestAnimationFrame;
globalThis.cancelAnimationFrame = ((id: number) => clearTimeout(id as unknown as ReturnType<typeof setTimeout>)) as typeof cancelAnimationFrame;
globalThis.window.requestAnimationFrame = globalThis.requestAnimationFrame;
globalThis.window.cancelAnimationFrame = globalThis.cancelAnimationFrame;
globalThis.getComputedStyle = dom.window.getComputedStyle.bind(dom.window);
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.SVGElement = dom.window.SVGElement;
globalThis.Element = dom.window.Element;
globalThis.Node = dom.window.Node;
globalThis.Range = dom.window.Range;
globalThis.Event = dom.window.Event;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
if (!globalThis.window.matchMedia) {
  globalThis.window.matchMedia = (() => ({
    matches: false,
    media: "",
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
}

let passed = 0;
let failed = 0;
function show(v: unknown): string {
  if (v === null || typeof v !== "object") return JSON.stringify(v);
  const tag = (v as { tagName?: string; className?: string }).tagName
    ? `<${(v as { tagName: string }).tagName.toLowerCase()} class="${(v as { className: string }).className}">`
    : "[object]";
  return tag;
}
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${show(expected)}, got ${show(actual)}\n`);
    failed += 1;
  }
}
function ok(value: unknown, label: string) {
  eq(Boolean(value), true, label);
}
function dispatch(s: State, events: WireEvent[]): State {
  return events.reduce<State>((acc, ev) => reducer(acc, { type: "event", e: ev }), s);
}

const {
  reducer,
  initialState,
  SUBAGENT_PROGRESS_STATUS,
} = await import("../lib/useController");
const { applyLabFlags } = await import("../lib/labFlags");
const { mergeActiveTabJobs } = await import("../lib/subagentLiveStream");
const { CapsuleIndicator, setCapsuleLivePollMsForTests } = await import("../components/CapsulePanel");
const { LocaleProvider } = await import("../lib/i18n");
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");

const here = dirname(fileURLToPath(import.meta.url));
const read = (rel: string) => readFileSync(resolve(here, rel), "utf8");

setCapsuleLivePollMsForTests(50_000);

// Fixture identical in shape to tl1928 live4 5E/5C: one running background
// sub-agent, fresh 1s-polled BackgroundRuntimes carrying tps=45 (the exact
// readout from the user screenshot), plus live wire progress at 45 tok/s.
const staleJobs: JobView[] = [{ id: "job-2031", kind: "task", label: "后台写作子代理", status: "running", startedAt: 1000, tps: 0, parentToolCallId: "bg-2031" }];
const freshRuntimes = [{
  tabId: "tab-active",
  title: "当前会话",
  detached: false,
  running: false,
  pendingPrompt: false,
  jobs: [{ id: "job-2031", kind: "task", label: "后台写作子代理", status: "running", startedAt: Date.now() - 4_000, tps: 45, parentToolCallId: "bg-2031" }],
}];
const mergedJobs = mergeActiveTabJobs(staleJobs, freshRuntimes, "tab-active");
eq(mergedJobs[0]?.tps, 45, "fixture: merged fresh job carries tps=45");

const liveState: State = dispatch(initialState, [
  { kind: "tool_progress", tool: { id: "bg-2031", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: false, tokensPerSec: 45, subagentRef: "sa_2031" } },
]);

const host = document.createElement("div");
document.body.appendChild(host);
const root = createRoot(host);

async function renderCapsule(state: State) {
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(CapsuleIndicator, {
      jobs: mergedJobs,
      subagents: [],
      subagentProgress: state.subagentLiveProgress,
      sessionPath: "C:/session.jsonl",
      onListSubagents: async () => [],
    })));
  });
}

// A1 — collapsed trigger (popover closed): fresh live data flowing, yet the
// toolbar entry renders NO tok/s readout. Badge (running count) must survive.
await renderCapsule(liveState);
const trigger = host.querySelector(".capsule__trigger");
ok(Boolean(trigger), "A1 trigger button renders while a sub-agent runs");
eq(host.querySelector(".capsule__badge")?.textContent, "1", "A1 running-count badge stays on the trigger (collapse hides the readout only)");
eq(host.querySelector("[data-capsule-trigger-tps]"), null, "A1 破坏即红: no [data-capsule-trigger-tps] span on the collapsed trigger");
eq(host.querySelector(".capsule__tps"), null, "A1 破坏即红: no .capsule__tps element anywhere on the collapsed entry");
ok(!((trigger?.textContent ?? "").includes("tok/s")), "A1 trigger text contains no 'tok/s' readout even with live wire progress at 45 tok/s");

// A2 — panel open (展开态): per-row readouts keep streaming; the trigger
// itself stays numberless in BOTH states (the hide is unconditional). The
// popover portals to document.body, so panel queries go through `document`.
await act(async () => {
  (trigger as HTMLButtonElement).click();
});
const panel = document.querySelector(".capsule-panel");
ok(Boolean(panel), "A2 展开态: popover panel opens on trigger click");
const rowTps = document.querySelector("[data-capsule-tps]");
ok(Boolean(rowTps), "A2 展开态: panel row renders its own TPS readout element");
ok((rowTps?.textContent ?? "").includes("~45 tok/s"), `A2 展开态: row readout streams ~45 tok/s (got=${JSON.stringify(rowTps?.textContent ?? "")})`);
eq(document.querySelector("[data-capsule-trigger-tps]"), null, "A2 panel-open state does not resurrect the trigger readout");

// A3 — lab flag subagentTps OFF: row readouts hide (flag semantics preserved),
// trigger stays numberless; back ON: row readouts return.
applyLabFlags({ subagentTps: false });
await renderCapsule(liveState);
eq(host.querySelector("[data-capsule-trigger-tps]"), null, "A3 flag OFF: trigger stays numberless");
eq(document.querySelector("[data-capsule-tps]"), null, "A3 flag OFF: panel row readout hides (lab flag semantics unchanged)");
applyLabFlags({ subagentTps: true });
await renderCapsule(liveState);
ok((document.querySelector("[data-capsule-tps]")?.textContent ?? "").includes("~45 tok/s"), "A3 flag ON: panel row readout returns");
eq(host.querySelector("[data-capsule-trigger-tps]"), null, "A3 flag ON: trigger still numberless (unconditional hide)");

await act(async () => root.unmount());
host.remove();
setCapsuleLivePollMsForTests(2000);
applyLabFlags({ subagentTps: true });

// G — source/CSS guards: the retired surface must leave no render path or
// stylesheet rule behind (reintroducing either turns G red). The CSS guard
// matches the rule form `.capsule__tps {` so prose comments are not tripped.
const capsuleSrc = read("../components/CapsulePanel.tsx");
ok(!capsuleSrc.includes("data-capsule-trigger-tps"), "G 破坏即红: CapsulePanel.tsx no longer references data-capsule-trigger-tps");
ok(!capsuleSrc.includes("capsule__tps"), "G 破坏即红: CapsulePanel.tsx no longer references .capsule__tps");
ok(!read("../styles.css").includes(".capsule__tps {"), "G 破坏即红: styles.css no longer carries a .capsule__tps rule");

process.stdout.write(`\ntl2031 capsule trigger TPS hidden: ${passed} passed, ${failed} failed\n`);
process.exit(failed === 0 ? 0 : 1);
