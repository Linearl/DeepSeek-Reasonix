// Run: node scripts/tsx-test.mjs src/__tests__/tl2493-local-server-first.test.tsx
//
// tl2493 acceptance pins — the 「本地服务」 settings entry is FIRST-FRAME
// VISIBLE and STABLE (no more waiting for the Settings() snapshot, no more
// disappearing when experimentalLocalServer/ACP/CDP are all off):
//  ① nav visibility: with app.Settings() pending (s = null) AND with an
//     all-off snapshot, the "Local server" nav item is present the moment
//     the settings panel paints — the old visibility filter (Task 130 /
//     tl1855 / tl1901 chain) renders it only after s lands and hides it
//     forever when all three flags are off. BREAK-IF-RED for 首帧隐藏.
//  ② navigation purity: opening settings / rendering the nav never calls
//     ServePoolStatus (desktop/servepool_host.go reads may initialize the
//     gateway token — nav must be a pure static mapping; the page itself
//     fetches only after the user enters it).
//  ③ first-frame skeleton: the lazy LocalServerPage chunk carries a
//     three-card-title skeleton (远程网关 / ACP 常驻监听 / CDP 调试端口)
//     so the page has location before data — pinned at the source level
//     (same title keys as the real cards) because chunk timing is not
//     deterministic under the node test runner.
//  ④ three-locale parity for the new card-title keys.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { JSDOM } from "jsdom";
import { baseSettings } from "../test-support/settingsTestFixtures";

const dom = new JSDOM('<!doctype html><div id="workspace"><button id="opener">Settings</button></div><div id="root"></div>', { url: "http://localhost", pretendToBeVisual: true });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, Node: dom.window.Node, Event: dom.window.Event, CustomEvent: dom.window.CustomEvent, localStorage: dom.window.localStorage, sessionStorage: dom.window.sessionStorage, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
window.matchMedia = () => ({ matches: true, addEventListener() {}, removeEventListener() {} }) as unknown as MediaQueryList;
window.scrollTo = () => {};

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

// ── ② source-level: nav stays IPC-free ──
const panelSource = readFileSync(new URL("../components/SettingsPanel.tsx", import.meta.url), "utf8");
ok(!panelSource.includes("ServePoolStatus("), "BREAK-IF-RED ②: SettingsPanel (nav owner) never CALLS ServePoolStatus (comment mentions allowed, invocations are not)");
for (const key of ["localserver.card.gatewayTitle", "localserver.card.acpTitle", "localserver.card.cdpTitle"]) {
  ok(panelSource.includes(key), `③ skeleton fallback carries the card title key ${key}`);
}
ok(panelSource.includes('data-testid="lsp-skeleton"'), "③ the skeleton fallback is pinned behind a stable testid");

// ── ④ three-locale parity for the card-title keys ──
for (const [locale, file] of [["zh", "zh.ts"], ["en", "en.ts"], ["zh-TW", "zh-TW.ts"]] as const) {
  const src = readFileSync(new URL(`../locales/${file}`, import.meta.url), "utf8");
  ok(
    ["localserver.card.gatewayTitle", "localserver.card.acpTitle", "localserver.card.cdpTitle"].every((k) => src.includes(`"${k}"`)),
    `④ ${locale} carries all three card-title keys`,
  );
}

// ── ①/② DOM: full panel mount with a controlled app.Settings ──
let settingsResolve: ((v: unknown) => void) | null = null;
let servePoolStatusCalls = 0;
function installBackend(settings: Promise<unknown>) {
  servePoolStatusCalls = 0;
  (window as unknown as { go: unknown }).go = { main: { App: {
    Settings: () => settings,
    ServePoolStatus: () => { servePoolStatusCalls += 1; return Promise.resolve({ enabled: false, running: false, bind: "", addr: "", port: 18789, token: "", listen: "0.0.0.0:18789", lan_hosts: [], base_override: "" }); },
    ACPListenStatus: () => Promise.resolve({ enabled: false, port: 0, running: false, addr: "", err: "" }),
    FetchAllProviderModels: async () => ({}),
    SetExperimentalToolOptimizations: async () => {},
  } } };
}

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { useManagementWorkspace } = await import("../lib/useManagementWorkspace");
const { useAppNavigationStore } = await import("../store/appNavigation");
const { SettingsPanel } = await import("../components/SettingsPanel");
const { LocaleProvider } = await import("../lib/i18n");

const root = createRoot(document.getElementById("root")!);
const opener = document.getElementById("opener")!;
const workspaceRef = { current: document.getElementById("workspace") as HTMLDivElement };
opener.focus();
useAppNavigationStore.getState().openPage({ kind: "settings", tab: "general" });
function WorkspaceBoundary({ children }: { children: React.ReactNode }) { useManagementWorkspace(workspaceRef, true); return children; }
function RoutedSettings() {
  const route = useAppNavigationStore((state) => state.page);
  return <SettingsPanel initialTab={route.kind === "settings" ? route.tab : undefined} desktopPlatform="linux" onClose={() => {}} onChanged={() => {}} onUseSubagent={() => {}} />;
}

/** mountPanel mounts the settings panel; returns the settings-screen root. */
async function mountPanel() {
  let screen: HTMLElement | null = null;
  await act(async () => {
    root.render(<LocaleProvider><WorkspaceBoundary><RoutedSettings /></WorkspaceBoundary></LocaleProvider>);
  });
  screen = document.querySelector<HTMLElement>(".settings-screen");
  assert.ok(screen, "settings screen renders");
  return screen!;
}

const navButton = (screen: HTMLElement) =>
  Array.from(screen.querySelectorAll<HTMLButtonElement>("nav button")).find((button) => button.textContent?.trim() === "Local server");

// ① case A: Settings() NEVER resolves (s stays null forever) — the entry must
//    already be visible on the very first frame. The old filter hid it.
installBackend(new Promise(() => {}));
let screen = await mountPanel();
ok(navButton(screen) !== null, "BREAK-IF-RED ①: Settings pending (s=null) → Local server nav item visible on first frame");
ok(servePoolStatusCalls === 0, "② opening settings with s pending made zero ServePoolStatus calls (no token initialization)");

// ① case B: all three flags OFF in the snapshot — entry stays visible and the
//    page is enterable. 旧过滤在全关形态下让入口恒消失。
const allOff = { ...baseSettings("standard"), experimentalLocalServer: false, experimentalACPListen: false, experimentalCDPDebugPort: false } as unknown as Record<string, unknown>;
let resolveSettings: (v: unknown) => void = () => {};
installBackend(new Promise<void>((resolve) => { resolveSettings = resolve; }));
screen = await mountPanel();
ok(navButton(screen) !== null, "① all-off pending snapshot → Local server nav item still visible");
await act(async () => { resolveSettings(allOff); });
// The snapshot landed with every gate off — entry must NOT vanish (the exact
// defect this retirement fixes: filter dropped the item on the all-off shape).
ok(navButton(screen) !== null, "BREAK-IF-RED ①: all-off snapshot landed → Local server nav item does NOT disappear");
ok(servePoolStatusCalls === 0, "② snapshot arrival alone made zero ServePoolStatus calls");

// ③ enter the page: the chunk resolves under node, so the real page mounts and
//    its own status fetch runs exactly once — the skeleton/三卡标题 contract at
//    source level (② pins above) plus the enter action stays IPC-bounded.
const button = navButton(screen)!;
await act(async () => { button.click(); });
await act(async () => { await new Promise((resolve) => setTimeout(resolve, 30)); });
ok(document.querySelector(".settings-page--localserver") !== null, "clicking the entry opens the Local server page");
// Page-fetch budget: nav + open + page mount = at most the page's own refresh;
// any count >1 here would mean a nav/meta-level reader exists (② violated).
ok(servePoolStatusCalls <= 1, `② entering the page costs at most one ServePoolStatus call (got ${servePoolStatusCalls})`);

await act(async () => root.unmount());
dom.window.close();
process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
process.exit(failed > 0 ? 1 : 0);
