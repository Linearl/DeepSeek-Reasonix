// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2205-serve-addr-picker.test.tsx
//
// tl2205 acceptance pins — QR connect address switching, three-in-one:
// R1 dropdown affordance: the address control is a ▼-marked button
//    (data-testid=serve-addr-picker) that opens an AnchoredPopover menu
//    listing ALL candidates; it renders even for a single builtin host
//    (the old <select> vanished at lanHosts <= 1) and in custom mode;
//    picking a candidate re-encodes the QR immediately.
// R2 gear management: the gear button (data-testid=serve-addr-manage) opens
//    a manage panel with add / inline edit / remove; operations reflect in
//    the dropdown instantly and persist through localStorage
//    (serve.customBases.v1); removing the ACTIVE entry falls back to the
//    builtin lan URL (bridge receives "").
// R3 append-not-replace (break-if-red): after saving custom addresses the
//    builtin candidate count is UNCHANGED and builtin entries stay
//    selectable - picking one yields the verbatim buildServeConnectURL
//    shape. The old UI swapped the builtin picker out entirely in custom
//    mode; that shape now fails this test by construction.
// R4 migration: a legacy tl1539 single base_override upgrades to the FIRST
//    element of the custom book on first mount (marker key
//    serve.customBasesMigrated.v1), QR behavior byte-identical; removing the
//    migrated entry does not resurrect it on remount.
// R5 locale parity is pinned at source level for zh/en/zh-TW.

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";

import type { AppBindings } from "../lib/bridge";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

console.log("\ntl2205 serve address picker (three-in-one)");

// ── source-level pins ──
const localServerSource = readFileSync(new URL("../components/LocalServerPage.tsx", import.meta.url), "utf8");
const pickerSource = readFileSync(new URL("../components/ServeAddressPicker.tsx", import.meta.url), "utf8");
const zhSource = readFileSync(new URL("../locales/zh.ts", import.meta.url), "utf8");
const enSource = readFileSync(new URL("../locales/en.ts", import.meta.url), "utf8");
const zhTWSource = readFileSync(new URL("../locales/zh-TW.ts", import.meta.url), "utf8");

ok(
  pickerSource.includes('data-testid="serve-addr-picker"') && pickerSource.includes('data-testid="serve-addr-manage"'),
  "picker button + gear button carry stable testids (R1/R2 affordances)",
);
ok(
  pickerSource.includes("AnchoredPopover") && pickerSource.includes("▼"),
  "dropdown uses the shared AnchoredPopover with an explicit ▼ affordance (R1)",
);
ok(
  pickerSource.includes('CUSTOM_BASES_STORAGE_KEY = "serve.customBases.v1"')
    && pickerSource.includes('CUSTOM_BASES_MIGRATED_KEY = "serve.customBasesMigrated.v1"'),
  "address book persists in localStorage (R2 restart survival) with a one-shot migration marker (R4)",
);
ok(
  pickerSource.includes("export function migrateLegacyCustomBase") && pickerSource.includes("[b, ...existing]"),
  "legacy base_override migrates to the FIRST element of the book (R4, append semantics)",
);
ok(
  localServerSource.includes("<ServeAddressPicker") && localServerSource.includes("qrCustomToggle") === false,
  "LocalServerPage wires the unified picker; the tl1539 <details> single-value entry is retired",
);
ok(
  localServerSource.includes("<select") === false,
  "the bare <select> address control is gone (R1 visual defect removed at the source)",
);
for (const [name, src] of [["zh", zhSource], ["en", enSource], ["zh-TW", zhTWSource]] as const) {
  ok(
    src.includes('"localserver.qrAddrManage"') && src.includes('"localserver.qrAddrHint"') && src.includes('"localserver.qrAddrDup"')
      && src.includes('"localserver.qrCustomToggle"') === false,
    `${name} carries the tl2205 qrAddr keys and drops the retired qrCustom keys (R5 tri-locale parity)`,
  );
}

// ── pure migration pins (R4) ──
const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Node = dom.window.Node;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
// jsdom lacks matchMedia; AnchoredPopover reads prefers-reduced-motion on the
// close path (capsule-panel test stub, same shape).
Object.defineProperty(globalThis.window, "matchMedia", {
  configurable: true,
  value: (query: string) => ({
    matches: false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }),
});

const { migrateLegacyCustomBase, loadCustomBases } = await import("../components/ServeAddressPicker");

ok(
  JSON.stringify(migrateLegacyCustomBase("https://legacy.example.com", [])) === JSON.stringify(["https://legacy.example.com"]),
  "empty book + legacy override → legacy becomes the first element",
);
ok(
  JSON.stringify(migrateLegacyCustomBase("https://legacy.example.com", ["https://a.example.com", "https://b.example.com"]))
    === JSON.stringify(["https://legacy.example.com", "https://a.example.com", "https://b.example.com"]),
  "existing book entries are preserved - migration appends, never replaces",
);
ok(
  JSON.stringify(migrateLegacyCustomBase("  legacy.example.com/  ", [])) === JSON.stringify(["legacy.example.com"]),
  "legacy value is sanitized before seeding (trim + trailing slash, stored RAW - no scheme added, tl2316 R2 口径)",
);
ok(
  JSON.stringify(migrateLegacyCustomBase("", ["https://a.example.com"])) === JSON.stringify(["https://a.example.com"])
    && JSON.stringify(migrateLegacyCustomBase("https://a.example.com", ["https://a.example.com"])) === JSON.stringify(["https://a.example.com"]),
  "empty or already-present legacy values are no-ops",
);
ok(Array.isArray(loadCustomBases()) && loadCustomBases().length === 0,
  "loadCustomBases degrades to an empty book on a fresh store",
);

// ── render-level pins ──
const [{ createRoot }, { LocalServerPage }, { LocaleProvider }] = await Promise.all([
  import("react-dom/client"),
  import("../components/LocalServerPage"),
  import("../lib/i18n"),
]);
const { act } = await import("react");

let overrideNow = "";
let statusHosts: string[] = ["192.168.1.5", "100.100.2.3"];
const savedBases: string[] = [];
type StatusShape = {
  enabled: boolean; running: boolean; bind: string; addr: string; port: number;
  token: string; listen: string; lan_hosts: string[]; base_override: string;
};
const statusNow = (): StatusShape => ({
  enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789,
  token: "tl2205-token", listen: "0.0.0.0:18789", lan_hosts: statusHosts, base_override: overrideNow,
});

window.go = { main: { App: {
  async ServePoolStatus() { return statusNow(); },
  async SetServePoolEnabled() {},
  async SetServePoolPort() {},
  async SetServePoolConnectBase(b: unknown) { savedBases.push(String(b)); overrideNow = String(b); },
} as Partial<AppBindings> as AppBindings } };

let mounted: { root: ReturnType<typeof createRoot>; el: HTMLDivElement } | null = null;
async function mountPage() {
  if (mounted) {
    const prev = mounted;
    mounted = null;
    await act(async () => { prev.root.unmount(); });
    prev.el.remove();
  }
  const el = document.createElement("div");
  document.body.appendChild(el);
  const r = createRoot(el);
  mounted = { root: r, el };
  await act(async () => {
    r.render(
      <LocaleProvider>
        <LocalServerPage />
      </LocaleProvider>,
    );
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  await act(async () => {
    for (let i = 0; i < 6; i++) {
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 10));
    }

  // tl2493 配对隐私：QR 块默认折叠，展开配对区后才渲染（扫码断言在展开态）。
  await act(async () => {
    document.querySelector<HTMLButtonElement>('[data-testid="serve-pairing-toggle"]')?.click();
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  });
}
async function settle(ms = 220) {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, ms)); });
}
/** waitFor polls a DOM condition inside act - popover content commits on the
 *  next frame after the trigger click, so a single sleep can race it. */
async function waitFor(fn: () => boolean, tries = 24) {
  for (let i = 0; i < tries; i++) {
    if (fn()) return;
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 25)); });
  }
}
const click = (elm: Element) => {
  act(() => { elm.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
};
const setInput = (elm: HTMLInputElement, value: string) => {
  const set = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  act(() => {
    set?.call(elm, value);
    elm.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  });
};

const qrBlock = () => document.querySelector('[data-testid="serve-qr"]');
const qrCodeText = () => qrBlock()?.querySelector("code")?.textContent ?? "";
const pickerBtn = () => document.querySelector<HTMLButtonElement>('[data-testid="serve-addr-picker"]');
const gearBtn = () => document.querySelector<HTMLButtonElement>('[data-testid="serve-addr-manage"]');
const builtinOptions = () => document.querySelectorAll('[data-testid="serve-addr-option-builtin"]');
const customOptions = () => document.querySelectorAll('[data-testid="serve-addr-option-custom"]');
const manageRows = () => document.querySelectorAll('[data-testid="serve-addr-manage-row"]');
const rowAddr = (i: number) => manageRows()[i]?.querySelector(".serve-addr-manage__addr")?.textContent ?? "";

// Fresh slate per scenario (the book is localStorage-backed).
function freshBook() {
  window.localStorage.clear();
  overrideNow = "";
  savedBases.length = 0;
  statusHosts = ["192.168.1.5", "100.100.2.3"];
}

// ── R1-b: single builtin host STILL shows the address control ──
freshBook();
statusHosts = ["192.168.1.5"];
await mountPage();
ok(qrBlock() !== null && pickerBtn() !== null, "single builtin host: the picker button still renders (old select vanished at lanHosts<=1)");
ok((pickerBtn()?.textContent ?? "").includes("192.168.1.5") && (pickerBtn()?.textContent ?? "").includes("▼"), "picker shows the active host with a ▼ affordance");

// ── R1: open menu → both builtin candidates; picking re-encodes the QR ──
freshBook();
await mountPage();
click(pickerBtn()!);
await waitFor(() => builtinOptions().length > 0);
ok(builtinOptions().length === 2, `menu lists both builtin candidates (got ${builtinOptions().length})`);
click(builtinOptions()[1]!);
await settle();
ok(
  qrCodeText() === "http://100.100.2.3:18789?token=••••••••",
  `picking the second builtin re-encodes the QR (got "${qrCodeText()}")`,
);

// ── R3 break-if-red + R2 add flow ──
freshBook();
await mountPage();
ok(builtinOptions().length === 0, "menu starts closed (no candidate rows before opening)");
click(gearBtn()!);
await waitFor(() => document.querySelector('[data-testid="serve-addr-manage-list"]') !== null);
ok(document.querySelector('[data-testid="serve-addr-manage-list"]') !== null, "gear opens the manage panel");
const addInput = document.querySelector<HTMLInputElement>('[data-testid="serve-addr-add-input"]');
ok(addInput !== null, "manage panel exposes the add input");
setInput(addInput!, "  https://ts.example.com  ");
click(document.querySelector('[data-testid="serve-addr-add-btn"]')!);
await waitFor(() => manageRows().length === 1);
ok(manageRows().length === 1 && rowAddr(0) === "https://ts.example.com", "add stores the sanitized raw value (trim + trailing slash; user-typed scheme kept) and lists the entry");
const storedRaw = window.localStorage.getItem("serve.customBases.v1") ?? "";
ok(storedRaw.includes("https://ts.example.com"), "the book persists to localStorage immediately (R2 restart survival)");

// R3 core assertion: builtin candidates survive the custom save, count unchanged.
// (overrideNow is still "" here, so picking a builtin is a pure local hostIdx
// switch; the clear-the-channel contract is pinned in the remove-active flow.)
click(pickerBtn()!);
await waitFor(() => builtinOptions().length > 0);
ok(builtinOptions().length === 2, `BREAK-IF-RED: builtin candidates still 2 after saving a custom address (got ${builtinOptions().length})`);
ok(customOptions().length === 1, "the custom entry appears in the same dropdown (merged list)");
click(builtinOptions()[0]!);
await settle();
ok(
  qrCodeText() === "http://192.168.1.5:18789?token=••••••••",
  `BREAK-IF-RED: builtin selection yields the verbatim lan URL in custom-mode aftermath (got "${qrCodeText()}")`,
);

// ── R2: duplicate add is rejected with a visible error, list unchanged ──
click(gearBtn()!);
await waitFor(() => document.querySelector('[data-testid="serve-addr-add-input"]') !== null);
setInput(document.querySelector<HTMLInputElement>('[data-testid="serve-addr-add-input"]')!, "https://ts.example.com");
click(document.querySelector('[data-testid="serve-addr-add-btn"]')!);
await waitFor(() => document.querySelector('[role="alert"]') !== null);
ok(document.querySelector('[role="alert"]') !== null, "duplicate add surfaces an error (role=alert)");
ok(manageRows().length === 1, "duplicate add does not grow the book");

// ── R2: inline edit updates the book + the dropdown ──
const firstRowButtons = manageRows()[0]!.querySelectorAll("button");
ok(firstRowButtons.length === 2, "each book row exposes edit + remove actions");
click(firstRowButtons[0]!);
await waitFor(() => document.querySelector('[data-testid="serve-addr-edit-row"]') !== null);
const editRow = document.querySelector('[data-testid="serve-addr-edit-row"]');
ok(editRow !== null, "edit switches the row inline");
setInput(editRow!.querySelector("input")!, "https://edited.example.com");
click(editRow!.querySelectorAll("button")[0]!);
await waitFor(() => (window.localStorage.getItem("serve.customBases.v1") ?? "").includes("https://edited.example.com"));
ok((window.localStorage.getItem("serve.customBases.v1") ?? "").includes("https://edited.example.com"), "edit persists the renamed entry");
click(pickerBtn()!);
await waitFor(() => customOptions().length > 0);
ok(customOptions()[0]?.textContent === "https://edited.example.com", "the dropdown reflects the edit instantly");
click(pickerBtn()!); // close menu
await settle(30);

// ── R2: removing the ACTIVE entry falls back to the builtin URL ──
overrideNow = "https://edited.example.com";
await mountPage(); // remount so the override + book line up
ok(
  qrCodeText() === "https://edited.example.com?token=••••••••",
  `custom active mode encodes <base>?token= (got "${qrCodeText()}")`,
);
click(gearBtn()!);
await waitFor(() => manageRows().length === 1);
const removeBtns = manageRows()[0]!.querySelectorAll("button");
click(removeBtns[1]!);
await settle();
ok(savedBases[savedBases.length - 1] === "", "removing the active entry clears the override channel");
ok(
  qrCodeText() === "http://192.168.1.5:18789?token=••••••••",
  `removing the active entry falls back to the builtin lan URL (got "${qrCodeText()}")`,
);
ok(
  (window.localStorage.getItem("serve.customBases.v1") ?? "").includes("https://edited.example.com") === false,
  "the removed entry is gone from the persisted book",
);

// ── R4: legacy single base_override upgrades to the book head, QR unchanged ──
freshBook();
overrideNow = "https://legacy.example.com";
await mountPage();
ok(
  qrCodeText() === "https://legacy.example.com?token=••••••••",
  `legacy override keeps the QR behavior byte-identical (got "${qrCodeText()}")`,
);
click(gearBtn()!);
await waitFor(() => manageRows().length === 1);
ok(manageRows().length === 1 && rowAddr(0) === "https://legacy.example.com", `the legacy value appears as the first (only) book entry (rows=${manageRows().length}, row0=${JSON.stringify(rowAddr(0))})`);
ok(
  window.localStorage.getItem("serve.customBasesMigrated.v1") === "1",
  "the migration marker is set (one-shot)",
);

// ── R4 no-resurrect: removing the migrated entry survives a remount ──
click(manageRows()[0]!.querySelectorAll("button")[1]!);
await settle();
savedBases.length = 0;
await mountPage();
click(gearBtn()!);
// Wait for the manage panel to be OPEN (add input present) before asserting
// the row count - zero rows with a closed popover would be a false positive.
await waitFor(() => document.querySelector('[data-testid="serve-addr-add-input"]') !== null);
ok(document.querySelector('[data-testid="serve-addr-manage-list"]') !== null && manageRows().length === 0, "removed migrated entry does not resurrect on remount (marker guards re-seeding)");
ok(document.querySelector('[role="alert"]') === null, "no stray errors after the migration cycle");

if (mounted) {
  // 闭包内赋值不进 tsc 模块顶层数据流——这里显式断言绕开「恒 null → never」误窄化。
  const cur = mounted as { root: ReturnType<typeof createRoot>; el: HTMLDivElement };
  mounted = null;
  await act(async () => { cur.root.unmount(); });
  cur.el.remove();
}

dom.window.close();
console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
