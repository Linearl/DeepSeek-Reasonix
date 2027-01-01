import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { installBridgeApp, installDom, renderComposer } from "./composerInboxHarness";
import { ContextPanel } from "../components/ContextPanel";
import { McpListLayers } from "../components/McpListLayers";
import { StatusBar } from "../components/StatusBar";
import { LocaleProvider, preloadLocale, tFor } from "../lib/i18n";
import { __resetComposerRunStripPreferenceForTests } from "../lib/composerRunStripPreference";
import { DEFAULT_STATUS_BAR_ITEMS } from "../lib/statusBarItems";
import type { ServerView } from "../lib/types";
import type { Item } from "../lib/useController";
import { useMcpStatusStore } from "../store/mcpStatus";

const query = (selector: string) => document.querySelector<HTMLElement>(selector)!;
const notices: Item[] = [
  { kind: "notice", id: "a", level: "info", code: "mcp_tools_list", text: "", detail: '{"source":"shared_host"}' },
  { kind: "notice", id: "b", level: "info", text: "MCP tools/list", detail: '{"source":"disk_cache"}' },
  { kind: "notice", id: "c", level: "info", text: "MCP tools/list", detail: '{"source":"remote","network_call":true}' },
];
const server: ServerView = {
  name: "test", transport: "stdio", status: "failed", autoStart: true, tools: 0, prompts: 0, resources: 0,
};

test("narrow viewports keep configured metrics scrollable and use theme text for ordinary values", () => {
  const css = readFileSync(new URL("../styles.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  assert.doesNotMatch(css, /\.statusbar__item\[data-statusbar-item[^{}]*\{[^}]*display:\s*none/);
  assert.match(css, /\.statusbar\s*\{[^}]*overflow-x:\s*auto/);
  assert.match(css, /\.stat b\s*\{[^}]*color:\s*var\(--fg\)/);
  assert.doesNotMatch(css, /\.statusbar__(?:cost|balance|workspace|branch) b\s*\{[^}]*\bcolor:/);
});

for (const [lang, locale] of [["zh-CN", "zh"], ["zh-TW", "zh-TW"], ["en-US", "en"]] as const) {
  test(`${locale} keeps activity and retry clocks readable outside the live region`, async ctx => {
    const dom = installDom(lang);
    installBridgeApp({});
    await preloadLocale(locale);
    __resetComposerRunStripPreferenceForTests();
    const t = tFor(locale);
    const now = Date.now();
    let subscriptions = 0;
    const { root, rerender } = await renderComposer({
      running: true, turnRuntimeState: "unknown", turnStartAt: now - 15000, turnTokens: 250, lastTurnEventAt: now - 3000,
      liveStore: {
        subscribe: () => { subscriptions++; return () => {}; },
        getSnapshot: () => undefined,
      },
    });
    ctx.after(async () => { await act(async () => root.unmount()); dom.window.close(); });
    const live = () => query(".composer-card .sr-only[role=status]").textContent;
    const strip = () => query(".composer-run-strip__text").textContent;
    const more = query(".composer-run-strip__more");
    const detail = query(".composer-run-strip__detail");
    assert.equal(live(), t("composer.runAnnounceRunning"));
    assert.equal(subscriptions, 2);
    assert.notEqual(strip(), live());
    assert.equal(more.getAttribute("aria-label"), t("composer.runStripDetails"));
    assert.equal(document.getElementById(more.getAttribute("aria-controls")!), detail);
    assert(detail.hidden);
    more.focus();
    await act(async () => more.click());
    assert(!detail.hidden && detail.textContent?.includes("250"));
    const before = strip();
    await rerender({ lastTurnEventAt: now - 8000 });
    assert.notEqual(strip(), before);
    assert.equal(live(), t("composer.runAnnounceRunning"));
    assert.equal(document.activeElement, more);
    await rerender({ pendingApprovalLabel: "test" });
    assert.equal(live(), t("composer.runWaitingApproval", { tool: "test" }));
    await rerender({ pendingApprovalLabel: undefined, turnRuntimeState: "stopping" });
    assert.equal(live(), t("status.jobStopping"));
    assert(query(".composer-run-strip[data-warning]"));
    const messages = new Set<string | null>();
    for (const lane of [{ queue: true }, { quota_wait: true }, { waiting: true, phase: "connect" }]) {
      const retry = (delay: number) => ({ attempt: 2, max: 3, recovery: { ...lane, next_attempt_at: now + delay } });
      await rerender({ turnRuntimeState: "running", retry: retry(60000) });
      const announcement = live();
      const visible = strip();
      assert(announcement && !/\d/.test(announcement));
      messages.add(announcement);
      await rerender({ retry: retry(20000) });
      assert.notEqual(strip(), visible);
      assert.equal(live(), announcement);
      assert(query(".composer-run-strip[data-warning]"));
    }
    assert.equal(messages.size, 3);
    await rerender({ retry: { attempt: 3, max: 3, recovery: { budget_exhausted: true, queue: true } } });
    assert.equal(live(), t("status.retryExhausted", { used: 3, limit: 3 }));
    assert.equal(subscriptions, 2, "no extra stream subscriptions on expand, heartbeat, approvals or retries");
  });

  test(`${locale} keeps MCP failures reachable without a panel or a configured MCP item`, async ctx => {
    const dom = installDom(lang);
    installBridgeApp({});
    await preloadLocale(locale);
    const t = tFor(locale);
    const root = createRoot(query("#root"));
    let refreshes = 0;
    let opens = 0;
    const previous = useMcpStatusStore.getState();
    useMcpStatusStore.setState({ servers: [], refresh: async () => { refreshes++; } });
    ctx.after(async () => {
      await act(async () => root.unmount());
      useMcpStatusStore.setState(previous);
      dom.window.close();
    });
    const context = { used: 0, window: 8000, sessionTokens: 0, noReading: true, compactRatio: 0.8 };
    const render = (items?: string[], observations?: Item[]) => act(async () => {
      root.render(<LocaleProvider>
        <StatusBar context={context} running={false} items={items} workspaceName="repo" onOpenMcp={() => opens++} />
        {observations && <McpListLayers items={observations} t={t} />}
      </LocaleProvider>);
    });
    const ids = () => Array.from(document.querySelectorAll<HTMLElement>("[data-statusbar-item]"), el => el.dataset.statusbarItem);
    await render();
    assert.deepEqual(ids(), DEFAULT_STATUS_BAR_ITEMS);
    assert.equal(query(".statusbar__ctx b").textContent, t("context.readoutUnknown"));
    assert.equal(query(".statusbar").tabIndex, 0);
    assert(query(".statusbar").getAttribute("aria-label"));
    assert.equal(query(".statusbar__ctx .stat__label").getAttribute("aria-label"), t("status.ctxLabel"));
    await act(async () => useMcpStatusStore.getState().publish([server]));
    const warning = query("button.statusbar__mcp--failed");
    assert(warning && warning.getAttribute("aria-label")?.includes("MCP"));
    assert.deepEqual(ids(), DEFAULT_STATUS_BAR_ITEMS);
    await act(async () => warning.click());
    assert.equal(opens, 1);
    const saved = ["compact", "session_tokens", "workspace"];
    await render(saved, []);
    assert.deepEqual(ids(), saved);
    assert.equal(query("button.statusbar__mcp--failed"), warning);
    assert.equal(refreshes, 0);
    const empty = query(".context-panel__mcp-empty").closest("details");
    assert(empty && !empty.open && empty.querySelector("summary")?.textContent?.includes("MCP"));
    assert(!warning.closest("details"));
    await render(saved, notices);
    assert.deepEqual(Array.from(document.querySelectorAll(".context-panel__mcp-row strong"), el => el.textContent), ["1", "1", "1"]);
    assert(!query(".context-panel__mcp-row").closest("details:not([open])"));
    await render(["compact", "mcp", "workspace"], []);
    assert.deepEqual(ids(), ["compact", "mcp", "workspace"]);
    assert.equal(document.querySelectorAll(".statusbar__mcp--failed").length, 1);
    assert(refreshes > 0);
    await act(async () => useMcpStatusStore.getState().publish([{ ...server, status: "connected" }]));
    assert(!query(".statusbar__mcp"));
  });

  test(`${locale} distinguishes unknown capacity from measured zero and retains remote cost`, async ctx => {
    const dom = installDom(lang);
    installBridgeApp({});
    await preloadLocale(locale);
    const t = tFor(locale);
    const root = createRoot(query("#root"));
    ctx.after(async () => { await act(async () => root.unmount()); dom.window.close(); });
    const render = (noReading: boolean, used = 0, window = 8000) => act(async () => {
      root.render(<LocaleProvider><ContextPanel context={{ used, window, compactRatio: 0.85,
        sessionTokens: 0, noReading }} sessionCost={1.25} sessionCurrency="USD" /></LocaleProvider>);
    });
    await render(true);
    const meter = query(".context-panel__capacity-meter");
    assert(!meter.getAttribute("aria-label")?.includes("0%"));
    assert.equal(query(".context-panel__capacity-status").textContent, t("context.readoutUnknown"));
    assert(query(".context-panel__summary-rows").textContent?.includes("1.25"));
    assert(!query(".context-panel__mini-stat--interactive"));
    await render(false, 0, 0);
    assert.equal(query(".context-panel__capacity-status").textContent, t("context.readoutUnknown"));
    await render(false);
    assert.match(meter.getAttribute("aria-label")!, /0%/);
    assert.match(meter.getAttribute("aria-label")!, /85%/);
    assert.equal(query(".context-panel__capacity-pin--compact").textContent, "85%");
    assert.match(query(".context-panel__capacity-remaining strong").textContent!, /6.8/);
    await render(false, 6500);
    assert(!query(".context-panel__capacity-pin--compact"));
    assert.match(query(".context-panel__capacity-remaining").textContent!, /85%/);
    assert.equal(query(".context-panel__capacity-remaining strong").textContent, "300");
  });
}
