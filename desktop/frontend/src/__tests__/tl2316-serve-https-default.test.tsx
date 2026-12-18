// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2316-serve-https-default.test.tsx
//
// tl2316 acceptance pins — bare-IP http default + 「启用 https」 switch +
// 「复制链接」 copy fix (用户 20261217 报障拍板):
// F1 four-shape normalization (default state, switch OFF):
//      bare IP        "100.66.1.3"            → http://100.66.1.3   (BREAK-IF-RED:
//        the old blanket https:// default made the scanned URL unconnectable -
//        local serve is plain http with no TLS; any https:// output here is red)
//      bare IP + port "100.66.1.3:18789"      → http://…:18789
//      http:// input  "http://10.0.0.5:8080"  → verbatim
//      https:// input "https://ts.example.com"→ verbatim
//      bare tunnel    "xxx.trycloudflare.com" → https://… (tl1539 default kept)
// F2 「启用 https」 switch (QR block, right of the copy-link button, default
//      OFF, persisted in localStorage like the address book): ON forces https://
//      for ALL bare input (https reverse-proxy / tunnel case); scheme-carrying
//      input is never touched by the switch; EXISTING book entries are never
//      rewritten - only new input normalization is affected. (pinned below)
// F3 「复制连接」→「复制链接」 copy fix, tri-locale. (pinned below)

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

console.log("\ntl2316 serve https default + switch + copy-link fix");

// ── F1: four-shape normalization pins (pure function, default switch-OFF) ──
const { normalizeServeConnectBase, buildServeConnectURLFromBase } = await import("../components/LocalServerPage");

// BREAK-IF-RED core: bare IP must normalize to http://. The tl2205-era
// blanket https:// default (the user-reported defect) fails this by
// construction - restore https:// here and this file goes red.
ok(
  normalizeServeConnectBase("100.66.1.3") === "http://100.66.1.3",
  `BREAK-IF-RED: bare IP defaults to http:// (got "${normalizeServeConnectBase("100.66.1.3")}")`,
);
ok(
  normalizeServeConnectBase("100.66.1.3:18789") === "http://100.66.1.3:18789",
  `bare IP with port defaults to http:// with the port kept (got "${normalizeServeConnectBase("100.66.1.3:18789")}")`,
);
ok(
  normalizeServeConnectBase("192.168.1.5") === "http://192.168.1.5",
  `four-shape ① bare IP → http:// (got "${normalizeServeConnectBase("192.168.1.5")}")`,
);
ok(
  normalizeServeConnectBase("localhost:18789") === "http://localhost:18789",
  `bare localhost defaults to http:// too (got "${normalizeServeConnectBase("localhost:18789")}")`,
);
ok(
  normalizeServeConnectBase("http://10.0.0.5:8080") === "http://10.0.0.5:8080",
  `four-shape ② http:// input stays verbatim (got "${normalizeServeConnectBase("http://10.0.0.5:8080")}")`,
);
ok(
  normalizeServeConnectBase("https://ts.example.com") === "https://ts.example.com",
  `four-shape ③ https:// input stays verbatim (got "${normalizeServeConnectBase("https://ts.example.com")}")`,
);
ok(
  normalizeServeConnectBase("xxx.trycloudflare.com") === "https://xxx.trycloudflare.com",
  `four-shape ④ bare tunnel domain keeps the tl1539 https default (got "${normalizeServeConnectBase("xxx.trycloudflare.com")}")`,
);
ok(
  normalizeServeConnectBase("  https://a.example.com/  ") === "https://a.example.com"
    && normalizeServeConnectBase("") === ""
    && normalizeServeConnectBase("   ") === "",
  "tl1539 trim / trailing-slash / empty semantics are unchanged",
);

// The QR constructor keeps its pinned signature (tl1536 source-level pin) and
// encodes the fixed default: bare IP → scannable http URL, bare tunnel → https.
ok(
  buildServeConnectURLFromBase("100.66.1.3", "t") === "http://100.66.1.3?token=t",
  `QR constructor encodes the bare IP as a scannable http URL (got "${buildServeConnectURLFromBase("100.66.1.3", "t")}")`,
);
ok(
  buildServeConnectURLFromBase("tunnel.example.com", "t") === "https://tunnel.example.com?token=t",
  `QR constructor keeps the bare tunnel domain on https (got "${buildServeConnectURLFromBase("tunnel.example.com", "t")}")`,
);

// ── F2 (unit half): the preferHttps argument forces https:// for bare input ──
ok(
  normalizeServeConnectBase("100.66.1.3", true) === "https://100.66.1.3",
  `switch ON: bare IP normalizes to https:// (got "${normalizeServeConnectBase("100.66.1.3", true)}")`,
);
ok(
  normalizeServeConnectBase("10.0.0.5", true) === "https://10.0.0.5",
  `switch ON: bare localhost-shaped input normalizes to https:// (got "${normalizeServeConnectBase("10.0.0.5", true)}")`,
);
ok(
  normalizeServeConnectBase("http://10.0.0.5", true) === "http://10.0.0.5"
    && normalizeServeConnectBase("https://a.example.com", true) === "https://a.example.com",
  "switch ON never rewrites scheme-carrying input (带 scheme 原样识别)",
);
ok(
  normalizeServeConnectBase("xxx.trycloudflare.com", true) === "https://xxx.trycloudflare.com",
  "switch ON keeps the tunnel domain on https (unchanged shape)",
);

// Legacy migration (R4 channel): a bare-IP legacy base_override seeds http://
// by default (the fix), https:// when the switch preference is passed through;
// bare domains stay on the tl1539 https default (tl2205 pin re-checked).
const { migrateLegacyCustomBase } = await import("../components/ServeAddressPicker");
ok(
  JSON.stringify(migrateLegacyCustomBase("100.66.1.3", [])) === JSON.stringify(["http://100.66.1.3"]),
  `legacy bare-IP base_override migrates to http:// (got "${JSON.stringify(migrateLegacyCustomBase("100.66.1.3", []))}")`,
);
ok(
  JSON.stringify(migrateLegacyCustomBase("legacy.example.com", [], true)) === JSON.stringify(["https://legacy.example.com"]),
  "legacy migration honors a passed-in https preference for bare input",
);
ok(
  JSON.stringify(migrateLegacyCustomBase("  legacy.example.com/  ", [])) === JSON.stringify(["https://legacy.example.com"]),
  "legacy bare DOMAIN migration keeps https (tl2205 R4 pin stays green)",
);

// ── F2 source-level pins: switch storage + threading + placement ──
const localServerSource = readFileSync(new URL("../components/LocalServerPage.tsx", import.meta.url), "utf8");
const pickerSource = readFileSync(new URL("../components/ServeAddressPicker.tsx", import.meta.url), "utf8");
const zhSource = readFileSync(new URL("../locales/zh.ts", import.meta.url), "utf8");
const enSource = readFileSync(new URL("../locales/en.ts", import.meta.url), "utf8");
const zhTWSource = readFileSync(new URL("../locales/zh-TW.ts", import.meta.url), "utf8");

ok(
  pickerSource.includes('SERVE_HTTPS_PREF_KEY = "serve.preferHttps.v1"'),
  "the switch persists in localStorage (serve.preferHttps.v1) beside the address book",
);
ok(
  pickerSource.includes("normalizeServeConnectBase(addDraft, preferHttps)")
    && pickerSource.includes("normalizeServeConnectBase(editDraft, preferHttps)")
    && pickerSource.includes("migrateLegacyCustomBase(activeCustomBase, cur, preferHttps)"),
  "the switch threads into add / edit / migration normalization (new input only)",
);
ok(
  localServerSource.includes('data-testid="serve-https-toggle"') && localServerSource.includes("aria-pressed={preferHttps}"),
  "the QR block carries the switch button with aria-pressed wiring",
);
ok(
  localServerSource.indexOf('data-testid="serve-https-toggle"') > localServerSource.indexOf('t("localserver.qrCopyLink")'),
  "the switch sits to the RIGHT of the copy-link button (placement pin)",
);

// Storage helper unit pins (fresh JSDOM store).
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

const { loadPreferHttps, savePreferHttps, loadCustomBases } = await import("../components/ServeAddressPicker");

ok(loadPreferHttps() === false, "loadPreferHttps degrades to OFF on a fresh store");
savePreferHttps(true);
ok(loadPreferHttps() === true && window.localStorage.getItem("serve.preferHttps.v1") === "1", "savePreferHttps(true) persists the ON state");
savePreferHttps(false);
ok(loadPreferHttps() === false && window.localStorage.getItem("serve.preferHttps.v1") === "0", "savePreferHttps(false) persists the OFF state");

// ── F2 render-level pins ──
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
  token: "tl2316-token", listen: "0.0.0.0:18789", lan_hosts: statusHosts, base_override: overrideNow,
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
  });
}
async function settle(ms = 220) {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, ms)); });
}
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

const qrCodeText = () => document.querySelector('[data-testid="serve-qr"] code')?.textContent ?? "";
const pickerBtn = () => document.querySelector<HTMLButtonElement>('[data-testid="serve-addr-picker"]');
const gearBtn = () => document.querySelector<HTMLButtonElement>('[data-testid="serve-addr-manage"]');
const manageRows = () => document.querySelectorAll('[data-testid="serve-addr-manage-row"]');
const customOptions = () => document.querySelectorAll('[data-testid="serve-addr-option-custom"]');
const httpsToggle = () => document.querySelector<HTMLButtonElement>('[data-testid="serve-https-toggle"]');
const addInput = () => document.querySelector<HTMLInputElement>('[data-testid="serve-addr-add-input"]');
const addBtn = () => document.querySelector<HTMLButtonElement>('[data-testid="serve-addr-add-btn"]');

async function openManage() {
  click(gearBtn()!);
  await waitFor(() => addInput() !== null);
}
/** addAndPick adds a draft through the manage panel (waiting until the book
 *  grows to expectedRows - a stale-pick race would poison the QR read), then
 *  selects the new entry from the dropdown so the QR re-encodes - the full
 *  user-reported scan path (add bare ip → pick → read the encoded URL). */
async function addAndPick(draft: string, expectedRows: number) {
  await openManage();
  setInput(addInput()!, draft);
  click(addBtn()!);
  await waitFor(() => manageRows().length === expectedRows);
  click(gearBtn()!); // close manage
  await settle(30);
  click(pickerBtn()!);
  await waitFor(() => customOptions().length === expectedRows);
  click(customOptions()[expectedRows - 1]!);
  await settle();
}

function freshSlate() {
  window.localStorage.clear();
  overrideNow = "";
  savedBases.length = 0;
  statusHosts = ["192.168.1.5", "100.100.2.3"];
}

/** unmountPage tears the mounted page down (narrowed through a local const so
 *  the mutable module binding never leaks a null into the closure). */
async function unmountPage() {
  const cur = mounted;
  if (!cur) return;
  mounted = null;
  await act(async () => { cur.root.unmount(); });
  cur.el.remove();
}

// ① default OFF + the reported path end-to-end (switch untouched)
freshSlate();
await mountPage();
ok(httpsToggle() !== null, "the switch renders in the QR block");
ok(httpsToggle()?.getAttribute("aria-pressed") === "false", "the switch ships OFF (aria-pressed=false, default)");
await addAndPick("100.66.1.3", 1);
// tl2325: the rendered QR now completes the portless bare-local base with the
// CURRENT listen port (harness status.port=18789) - the portless shape these
// pins used to expect was precisely the user-reported pairing blocker.
ok(
  qrCodeText() === "http://100.66.1.3:18789?token=tl2316-token",
  `BREAK-IF-RED render: scan-path QR for a bare IP is the http URL with the listen port (got "${qrCodeText()}")`,
);
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["http://100.66.1.3"]),
  `the book stores the normalized http:// entry (got "${JSON.stringify(loadCustomBases())}")`,
);

// ② switch ON: persists, flips NEW input end-to-end, keeps old entries
click(httpsToggle()!);
await settle(30);
ok(httpsToggle()?.getAttribute("aria-pressed") === "true", "clicking the switch turns it ON (aria-pressed=true)");
ok(window.localStorage.getItem("serve.preferHttps.v1") === "1", "the ON state persists to localStorage immediately");
await addAndPick("100.66.1.4", 2);
ok(
  qrCodeText() === "https://100.66.1.4:18789?token=tl2316-token",
  `switch ON: the newly added bare IP normalizes to https:// end-to-end, port completed (got "${qrCodeText()}")`,
);
await mountPage(); // remount = simulated next session (same localStorage)
ok(httpsToggle()?.getAttribute("aria-pressed") === "true", "switch ON survives a remount (跨会话持久, lazy init from localStorage)");
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["http://100.66.1.3", "https://100.66.1.4"]),
  "the earlier OFF-era entry keeps its http:// shape (存量不自动改写)",
);

// ③ switch OFF again: never rewrites stored https entries
click(httpsToggle()!);
await settle(30);
ok(httpsToggle()?.getAttribute("aria-pressed") === "false", "clicking again turns the switch OFF");
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["http://100.66.1.3", "https://100.66.1.4"]),
  "turning the switch OFF leaves stored https entries untouched (只影响新输入)",
);
await addAndPick("100.66.1.5", 3);
ok(
  qrCodeText() === "http://100.66.1.5:18789?token=tl2316-token",
  `switch OFF again: new bare input goes http:// with the listen port (got "${qrCodeText()}")`,
);

// ── F3: 「复制链接」 copy pins (tri-locale source level) ──
ok(
  zhSource.includes('"localserver.qrCopyLink": "复制链接"'),
  'zh qrCopyLink reads 「复制链接」 (the 复制连接 typo is gone)',
);
ok(
  zhSource.includes('"localserver.qrCopyLink": "复制连接"') === false,
  "BREAK-IF-RED copy pin: the zh typo form must not reappear",
);
ok(
  zhTWSource.includes('"localserver.qrCopyLink": "複製連結"'),
  'zh-TW qrCopyLink reads 「複製連結」 (correct, pinned)',
);
ok(
  enSource.includes('"localserver.qrCopyLink": "Copy link"'),
  'en qrCopyLink reads "Copy link" (correct, pinned)',
);
ok(
  zhSource.includes('"localserver.qrHttpsToggle": "启用 https"')
    && zhTWSource.includes('"localserver.qrHttpsToggle": "啟用 https"')
    && enSource.includes('"localserver.qrHttpsToggle": "Enable https"'),
  "the switch label key exists in all three locales",
);
ok(
  zhSource.includes('"localserver.qrHttpsHint"')
    && zhTWSource.includes('"localserver.qrHttpsHint"')
    && enSource.includes('"localserver.qrHttpsHint"'),
  "the switch hint key exists in all three locales",
);

await unmountPage();

dom.window.close();
console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
