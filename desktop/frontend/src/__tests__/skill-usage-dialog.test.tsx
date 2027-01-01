import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { SkillsSettingsPage } from "../components/CapabilitiesPanel";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import type { AppBindings } from "../lib/bridge";
import type { SkillUsageItem, SkillUsageReport } from "../lib/skillUsage";

process.env.TZ = "Asia/Shanghai";
const dom = new JSDOM('<!doctype html><div id="root"></div>', { pretendToBeVisual: true, url: "http://localhost/" });
const w = dom.window;
Object.defineProperty(w.navigator, "language", { configurable: true, value: "zh-CN" });
Object.defineProperty(w, "matchMedia", { value: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }) });
for (const name of ["attachEvent", "detachEvent"]) Object.defineProperty(w.HTMLElement.prototype, name, { value: () => {} });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: w.navigator });
Object.assign(globalThis, {
  IS_REACT_ACT_ENVIRONMENT: true, window: w, document: w.document, HTMLElement: w.HTMLElement, Element: w.Element,
  HTMLInputElement: w.HTMLInputElement, Node: w.Node, Event: w.Event, MouseEvent: w.MouseEvent, KeyboardEvent: w.KeyboardEvent,
  localStorage: w.localStorage, requestAnimationFrame: w.requestAnimationFrame.bind(w), cancelAnimationFrame: w.cancelAnimationFrame.bind(w),
});

const now = Date.parse("2026-07-01T12:00:00+08:00");
const day = 86_400_000;
function item(name: string, scope: string, count: number, age: number, enabled = true): SkillUsageItem {
  const path = `/fixture/${scope}/skills/${name}/SKILL.md`;
  return { name, scope, path, plugin: "", visible: true, available: true, enabled, firstSeen: now - day * 120, since: now - day * 120,
    calls: Array.from({ length: count }, (_, i) => ({
      id: path + i, at: now - day * age, trigger: i === 0 ? "explicit" : "auto",
      result: name === "guide" ? "loaded" : i === 1 ? "failure" : "success", entry: "run_skill", form: "inline",
      version: "fixture", host: "desktop", parent: "",
    })) };
}
const report: SkillUsageReport = {
  now, started: now - day * 120, since: now - day * 120, last: now, gap: 0, version: "fixture", unattributed: 0,
  items: [item("deploy", "project", 3, 1), item("deploy", "global", 1, 12), item("guide", "project", 1, 30),
    item("disabled", "global", 0, 0, false), item("unused", "project", 0, 0),
    { ...item("old", "project", 1, 90), available: false, visible: false }],
};
const calls: string[] = [];
const issues: string[] = [];
let lookup: SkillUsageReport | undefined;
const requests: Array<{ resolve: (value: SkillUsageReport) => void; reject: () => void }> = [];
const bindings = {
  Meta: async () => ({ cwd: "/fixture" }),
  ListTabs: async () => [{ id: "a", scope: "project", workspaceRoot: "/fixture", active: true }],
  SkillsSettings: async () => ({ skills: [], skillRoots: [], allowImplicitInvocation: true }),
  SkillUsage: () => lookup ? Promise.resolve(lookup) : new Promise<SkillUsageReport>((resolve, reject) => requests.push({ resolve, reject: () => reject(new Error("fixture")) })),
  ResolveRevealablePathForTab: async (_tab: string, path: string) => path.replace("%SYN_DIR%", "different"),
  RevealPath: async (path: string) => { calls.push(path); },
} as unknown as AppBindings;
window.go = { main: { App: bindings } };
await preloadLocale("zh");
const root = createRoot(document.getElementById("root")!);
const dialog = () => document.querySelector<HTMLElement>(".skill-usage");
const find = (selector: string, label: string) => [...document.querySelectorAll<HTMLElement>(selector)].find(e => e.textContent?.trim() === label);
const button = (label: string) => find("button", label);
const click = async (el: HTMLElement | null | undefined) => {
  assert.ok(el, "missing control");
  await act(async () => { el.click(); });
};
const wait = async (ready: () => boolean) => {
  for (let n = 0; n < 100 && !ready(); n++) {
    await act(async () => { await new Promise(resolve => setTimeout(resolve, 10)); });
  }
  assert.ok(ready(), "timed out waiting for UI");
};
const select = async (label: string, value: string) => {
  await click(document.querySelector<HTMLElement>(`.skill-usage [aria-label="${label}"]`));
  await click(document.querySelector<HTMLElement>(`[role="option"][data-value="${value}"]`));
};
const rows = () => [...document.querySelectorAll<HTMLTableRowElement>(".skill-usage tbody tr")];
const bars = () => [...document.querySelectorAll<HTMLElement>(".skill-usage__bar")];
const checkTotals = (count: number, total: number) => {
  assert.equal(rows().length, count);
  assert.equal(rows().reduce((sum, row) => sum + Number(row.cells[2].textContent), 0), total);
  const ranks = document.querySelectorAll(".skill-usage__charts section:first-child strong");
  assert.equal([...ranks].reduce((sum, el) => sum + Number(el.textContent), 0), total);
  const buckets = document.querySelectorAll(".skill-usage__charts section:last-child .skill-usage__pair strong");
  assert.equal([...buckets].reduce((sum, el) => sum + Number(el.textContent), 0), count);
};

await act(async () => { root.render(<LocaleProvider><SkillsSettingsPage activeWorkspaceKey="a" /></LocaleProvider>); });
await wait(() => !!button("使用统计"));
assert.equal(requests.length, 0);
await click(button("使用统计"));
await wait(() => requests.length === 1);
assert.ok(dialog()?.querySelector('[role="status"]'));
await act(async () => { requests.shift()!.reject(); });
assert.match(dialog()?.querySelector('[role="alert"]')?.textContent ?? "", /文件/);
await click(button("重试"));
await act(async () => { requests.shift()!.resolve(report); });
assert.match(dialog()?.textContent ?? "", /未观测 ≠ 跨端未用/);
assert.match(dialog()?.textContent ?? "", /长期未用阈值 90 天/);
assert.match(dialog()?.textContent ?? "", /2026-06-02 00:00:00, 2026-07-02 00:00:00/);
assert.match(dialog()?.textContent ?? "", /从未记录（禁用）/);
checkTotals(5, 4);
assert.equal(bars().length, 2);
assert.match(bars()[0].textContent ?? "", /执行成功 2 · 执行失败 1/);
assert.match(bars()[1].textContent ?? "", /全局/);
await click(button("近 7 天"));
checkTotals(5, 3);
await click(button("近 90 天"));
checkTotals(5, 5);
await click(button("全部"));
await select("来源", "项目");
checkTotals(3, 4);
await select("调用结果", "loaded");
checkTotals(1, 1);
assert.match(rows()[0].textContent ?? "", /guide/);
await select("触发方式", "auto");
checkTotals(0, 0);
await click(button("清除筛选"));
await select("状态", "observed");
checkTotals(1, 0);
assert.match(rows()[0].textContent ?? "", /unused/);
await select("状态", "archived");
checkTotals(1, 1);
await click(button("old"));
assert.match(dialog()?.textContent ?? "", /原件不可用/);
assert.equal(button("定位原件"), undefined);
await click(button("清除筛选"));
await click(button("名称"));
assert.equal(rows()[0].cells[0].textContent, "deploy");
await click(rows()[0].querySelector("button"));
const path = dialog()?.querySelector("code")?.textContent;
assert.match(path ?? "", /fixture.*deploy\/SKILL.md/);
lookup = report;
await click(button("定位原件"));
assert.deepEqual(calls, [path]);
await click(button("deploy"));
await click(rows()[1].querySelector("button"));
const otherPath = dialog()?.querySelector("code")?.textContent;
await click(button("定位原件"));
assert.deepEqual(new Set(calls), new Set([report.items[0].path, report.items[1].path]));
assert.notEqual(path, otherPath);
lookup = { ...report, items: report.items.map(row => row.path === otherPath ? { ...row, name: "replacement" } : row) };
await click(button("定位原件"));
if (calls.length !== 2 || !dialog()?.querySelector('[role="alert"]')) issues.push("revealed a replacement");
lookup = undefined;
await click(find(".skill-usage__header button", "刷新"));
if (!dialog()?.querySelector('[role="status"]') || rows().length || button("定位原件")) issues.push("stale report during refresh");
await act(async () => { requests.shift()!.reject(); });
assert.ok(dialog()?.querySelector('[role="alert"]'));
assert.equal(rows().length, 0);
await click(button("重试"));
await act(async () => { requests.shift()!.resolve({ ...report, items: report.items.filter(row => !row.visible) }); });
const past = button("历史原件（1）");
if (!past) issues.push("no access to history-only inventory");
else {
  await click(past);
  assert.match(rows()[0].textContent ?? "", /old/);
  await click(button("清除筛选"));
}
await click(find(".skill-usage__header button", "刷新"));
await act(async () => { requests.shift()!.resolve({
  ...report, items: Array.from({ length: 7 }, (_, i) => item("entry-" + i, "project", i + 1, 1)),
}); });
checkTotals(7, 28);
assert.equal(bars().length, 5);
assert.equal(find(".skill-usage__pair span", "其余 2 项")?.nextElementSibling?.textContent, "3");
await act(async () => { document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
assert.equal(dialog(), null);
await click(button("使用统计"));
await wait(() => requests.length === 1);
await act(async () => { requests.shift()!.resolve({ ...report, started: now, since: now, items: [] }); });
assert.match(dialog()?.textContent ?? "", /本机尚无调用记录/);
assert.match(dialog()?.textContent ?? "", /有效覆盖 0 天/);
await click(find(".skill-usage__header button", "刷新"));
const previous = requests.shift()!;
await act(async () => { root.render(<LocaleProvider><SkillsSettingsPage activeWorkspaceKey="b" /></LocaleProvider>); });
assert.equal(dialog(), null);
await click(button("使用统计"));
await wait(() => requests.length === 1);
const literal = { ...item("second", "global", 0, 0), shadowed: true, path: "C:\\fixture\\%SYN_DIR%\\second\\SKILL.md" };
await act(async () => { requests.shift()!.resolve({ ...report, items: [literal] }); });
await act(async () => { previous.resolve(report); });
assert.equal(rows().length, 1);
assert.match(rows()[0].textContent ?? "", /second/);
if (!rows()[0].textContent?.includes("同名遮蔽")) issues.push("missing shadowed status");
await click(button("second"));
lookup = { ...report, items: [literal] };
await click(button("定位原件"));
assert.deepEqual(calls.slice(2), [literal.path]);
lookup = { ...report, items: [{ ...literal, available: false }] };
await click(button("定位原件"));
assert.ok(dialog()?.querySelector('[role="alert"]'));
assert.equal(calls.length, 3);
lookup = undefined;
await click(button("定位原件"));
const pendingLookup = requests.shift();
await click(dialog()?.querySelector<HTMLElement>(".modal-close-button"));
assert.equal(dialog(), null);
assert.ok(pendingLookup);
await act(async () => { pendingLookup.resolve({ ...report, items: [literal] }); });
if (calls.length !== 3) issues.push("late reveal after close");
await act(async () => { root.unmount(); });
dom.window.close();
assert.deepEqual(issues, []);
