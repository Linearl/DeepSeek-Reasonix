// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2316-serve-https-default.test.tsx
//
// tl2316 R2 acceptance pins — 存取两侧分离 (用户 20261218 口径推翻 R1 存时
// 归一化补头; rework of the R1 surface on the same four shapes):
// R2-1 存裸 (BREAK-IF-RED): the address book / base_override store the user's
//      RAW input (trim + trailing slash only) - a bare IP entry contains NO
//      scheme; a scheme-carrying input is stored verbatim. The R1 shape
//      (migrateLegacyCustomBase/addEntry normalizing with a scheme prefix)
//      fails the storage pins below by construction.
// R2-2 开关随动 (BREAK-IF-RED): the SAME stored bare entry generates
//      http:// with the 「启用 https」 switch OFF and https:// with it ON -
//      the switch decides at URL-GENERATION time (resolveBaseScheme), not at
//      save time. The R1 latent bug (buildServeConnectURLFromBase defaulted
//      preferHttps OFF, the switch never reached URL generation and was
//      masked by save-time prefixing) fails the constructor pins below.
// R2-3 手写写死 (BREAK-IF-RED): a user-typed http:// entry stays http:// even
//      with the switch ON - hardcoded semantics, the switch never rewrites
//      scheme-carrying values. 存量带 scheme 条目 (R1 era) = same treatment,
//      documented non-goal: no backfill migration.
// F3 「复制链接」 copy fix, tri-locale (R1 pin kept).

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

console.log("\ntl2316 R2 save/use split (sanitizeBase + resolveBaseScheme)");

// ── R2-1: 存裸 — sanitizeBase stores raw (save side, no scheme ever) ──
const { sanitizeBase, resolveBaseScheme, buildServeConnectURLFromBase } = await import("../components/LocalServerPage");

ok(
  sanitizeBase("100.66.1.3") === "100.66.1.3",
  `BREAK-IF-RED R2-1: bare IP is stored BARE, no scheme added (got "${sanitizeBase("100.66.1.3")}")`,
);
ok(
  sanitizeBase("100.66.1.3:18789") === "100.66.1.3:18789",
  `bare IP with port is stored bare with the port kept (got "${sanitizeBase("100.66.1.3:18789")}")`,
);
ok(
  sanitizeBase("localhost:18789") === "localhost:18789",
  `bare localhost is stored bare too (got "${sanitizeBase("localhost:18789")}")`,
);
ok(
  sanitizeBase("  https://ts.example.com/  ") === "https://ts.example.com",
  `scheme-carrying input is stored verbatim (trim + trailing slash only, got "${sanitizeBase("  https://ts.example.com/  ")}")`,
);
ok(
  sanitizeBase("http://10.0.0.5:8080") === "http://10.0.0.5:8080",
  `手写 http:// is stored with its scheme (got "${sanitizeBase("http://10.0.0.5:8080")}")`,
);
ok(
  sanitizeBase("") === "" && sanitizeBase("   ") === "" && sanitizeBase("///") === "",
  "empty / whitespace / slash-only input sanitizes to empty (no-op seeding)",
);

// ── R2-2: 开关随动 — resolveBaseScheme decides at USE time ──
ok(
  resolveBaseScheme("100.66.1.3") === "http://100.66.1.3",
  `BREAK-IF-RED R2-2: bare IP + switch OFF generates http:// (got "${resolveBaseScheme("100.66.1.3")}")`,
);
ok(
  resolveBaseScheme("100.66.1.3", true) === "https://100.66.1.3",
  `BREAK-IF-RED R2-2: the SAME bare IP + switch ON generates https:// (got "${resolveBaseScheme("100.66.1.3", true)}")`,
);
ok(
  resolveBaseScheme("tunnel.example.com") === "http://tunnel.example.com"
    && resolveBaseScheme("tunnel.example.com", true) === "https://tunnel.example.com",
  "bare domain follows the switch too (R2 pure-switch 口径 - the R1 bare-domain https default is retired)",
);
ok(
  resolveBaseScheme("https://ts.example.com", false) === "https://ts.example.com"
    && resolveBaseScheme("https://ts.example.com", true) === "https://ts.example.com",
  "scheme-carrying values are verbatim on both switch states",
);

// ── R2-3: 手写写死 — the switch never rewrites scheme-carrying input ──
ok(
  resolveBaseScheme("http://10.0.0.5", true) === "http://10.0.0.5",
  `BREAK-IF-RED R2-3: 手写 http:// + switch ON stays http:// (写死不跟随, got "${resolveBaseScheme("http://10.0.0.5", true)}")`,
);

// ── QR constructor: the single use-side exit, switch-threaded (tl1536 shape) ──
ok(
  buildServeConnectURLFromBase("100.66.1.3", "t") === "http://100.66.1.3?token=t",
  `QR constructor: bare IP + switch OFF encodes the scannable http URL (got "${buildServeConnectURLFromBase("100.66.1.3", "t")}")`,
);
ok(
  buildServeConnectURLFromBase("100.66.1.3", "t", true) === "https://100.66.1.3?token=t",
  `BREAK-IF-RED R2-2: QR constructor threads the switch - bare IP + ON encodes https (got "${buildServeConnectURLFromBase("100.66.1.3", "t", true)}")`,
);
ok(
  buildServeConnectURLFromBase("http://10.0.0.5:8080", "t", true) === "http://10.0.0.5:8080?token=t",
  `BREAK-IF-RED R2-3: QR constructor keeps 手写 http:// on http even with the switch ON (got "${buildServeConnectURLFromBase("http://10.0.0.5:8080", "t", true)}")`,
);
ok(
  buildServeConnectURLFromBase("https://tunnel.example.com/", "t") === "https://tunnel.example.com?token=t",
  `trailing slash on a scheme-carrying base is stripped at URL generation (got "${buildServeConnectURLFromBase("https://tunnel.example.com/", "t")}")`,
);
ok(
  buildServeConnectURLFromBase("   ", "t") === "",
  "blank base yields an empty URL (QR block hidden)",
);

// ── Migration seeds RAW (the R1 save-time prefixing root cause, now bare) ──
const { migrateLegacyCustomBase } = await import("../components/ServeAddressPicker");
ok(
  JSON.stringify(migrateLegacyCustomBase("100.66.1.3", [])) === JSON.stringify(["100.66.1.3"]),
  `BREAK-IF-RED R2-1: legacy bare-IP base_override seeds BARE into the book (got "${JSON.stringify(migrateLegacyCustomBase("100.66.1.3", []))}")`,
);
ok(
  JSON.stringify(migrateLegacyCustomBase("https://legacy.example.com", [])) === JSON.stringify(["https://legacy.example.com"]),
  "legacy scheme-carrying base_override seeds verbatim (= 手写写死 semantics, R1-era存量 non-goal)",
);
ok(
  JSON.stringify(migrateLegacyCustomBase("  legacy.example.com/  ", [])) === JSON.stringify(["legacy.example.com"]),
  `BREAK-IF-RED R2-1: legacy bare domain seeds bare - no scheme default at save time (got "${JSON.stringify(migrateLegacyCustomBase("  legacy.example.com/  ", []))}")`,
);
ok(
  JSON.stringify(migrateLegacyCustomBase("https://a.example.com", ["https://a.example.com"])) === JSON.stringify(["https://a.example.com"]),
  "already-present legacy values remain a no-op (tl2205 append semantics kept)",
);

// ── Source-level pins: the save/use split is structural ──
const localServerSource = readFileSync(new URL("../components/LocalServerPage.tsx", import.meta.url), "utf8");
const pickerSource = readFileSync(new URL("../components/ServeAddressPicker.tsx", import.meta.url), "utf8");
const zhSource = readFileSync(new URL("../locales/zh.ts", import.meta.url), "utf8");
const enSource = readFileSync(new URL("../locales/en.ts", import.meta.url), "utf8");
const zhTWSource = readFileSync(new URL("../locales/zh-TW.ts", import.meta.url), "utf8");

ok(
  pickerSource.includes("sanitizeBase(addDraft)")
    && pickerSource.includes("sanitizeBase(editDraft)")
    && pickerSource.includes("migrateLegacyCustomBase(activeCustomBase, cur)"),
  "the picker's add / edit / migration all save through sanitizeBase (存裸, no switch input)",
);
ok(
  pickerSource.includes("normalizeServeConnectBase") === false
    && pickerSource.includes("preferHttps: boolean") === false
    && pickerSource.includes("preferHttps = false") === false,
  "BREAK-IF-RED R2-1: the R1 save-time normalization name and switch threading (prop/param) are GONE from the picker",
);
ok(
  // 滚合并集 pin（tl2316R2×tl2325）：preferHttps 居第 3 参（R2 口径），
  // listenPort 居第 4 参（tl2325 缺省 0）。
  localServerSource.includes("export function buildServeConnectURLFromBase(base: string, token: string, preferHttps = false, listenPort = 0): string"),
  "the QR constructor carries the preferHttps parameter (R1 latent-bug shape retired at the signature)",
);
ok(
  localServerSource.includes("buildServeConnectURLFromBase(baseOverride, status.token, preferHttps, status.port)"),
  "BREAK-IF-RED R2-2: the QR path threads the switch into the constructor (the R1 default-OFF call is red)",
);
ok(
  localServerSource.includes("export function sanitizeBase") && localServerSource.includes("export function resolveBaseScheme"),
  "the split exists: sanitizeBase (save) + resolveBaseScheme (use) as exported functions",
);
ok(
  localServerSource.includes("resolveBaseScheme(base, preferHttps)"),
  "the constructor delegates scheme resolution to resolveBaseScheme with the switch (single use-side exit)",
);

// ── Switch UI pins (placement + aria, kept from R1) ──
ok(
  localServerSource.includes('data-testid="serve-https-toggle"') && localServerSource.includes("aria-pressed={preferHttps}"),
  "the QR block carries the switch button with aria-pressed wiring",
);
ok(
  localServerSource.indexOf('data-testid="serve-https-toggle"') > localServerSource.indexOf('t("localserver.qrCopyLink")'),
  "the switch sits to the RIGHT of the copy-link button (placement pin)",
);
ok(
  pickerSource.includes('SERVE_HTTPS_PREF_KEY = "serve.preferHttps.v1"'),
  "the switch persists in localStorage (serve.preferHttps.v1) beside the address book",
);

// ── Storage helper unit pins (fresh JSDOM store) ──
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

// ── R2 render-level pins (the full user-reported scan path, R2 口径) ──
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
 *  user-reported scan path (add → pick → read the encoded URL). */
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

// ① default OFF + the reported path end-to-end (switch untouched): the book
//    stores BARE, the QR encodes http:// (switch-off generation).
freshSlate();
await mountPage();
ok(httpsToggle() !== null, "the switch renders in the QR block");
ok(httpsToggle()?.getAttribute("aria-pressed") === "false", "the switch ships OFF (aria-pressed=false, default)");
await addAndPick("100.66.1.3", 1);
// tl2325: the rendered QR now completes the portless bare-local base with the
// CURRENT listen port (harness status.port=18789) - the portless shape these
// pins used to expect was precisely the user-reported pairing blocker.
ok(
  // tl2316R2×tl2325 并集：switch OFF → scheme 段给 http://（R2 口径），端口段
  // 给裸本地 authority 补当前监听端口（tl2325，status.port=18789 动态读）。
  qrCodeText() === "http://100.66.1.3:18789?token=••••••••",
  `BREAK-IF-RED render: scan-path QR for a bare IP + switch OFF is the http URL with the listen port (got "${qrCodeText()}")`,
);
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["100.66.1.3"]),
  `BREAK-IF-RED render R2-1: the book stores the entry BARE - no scheme in storage (got "${JSON.stringify(loadCustomBases())}")`,
);
ok(
  savedBases[savedBases.length - 1] === "100.66.1.3",
  `the override channel receives the bare value too (got "${savedBases[savedBases.length - 1]}")`,
);

// ② switch ON: the SAME stored bare entry flips its generated URL to https
//    (开关随动 - the core R2 semantic, impossible under the R1 save-time
//    shape) while the stored value stays untouched.
click(httpsToggle()!);
await settle(30);
ok(httpsToggle()?.getAttribute("aria-pressed") === "true", "clicking the switch turns it ON (aria-pressed=true)");
ok(window.localStorage.getItem("serve.preferHttps.v1") === "1", "the ON state persists to localStorage immediately");
ok(
  // 滚合并集：scheme 段随开关翻 https（R2），端口段对裸本地 authority 补
  // 当前监听端口（tl2325）——两半正交，同程产出。
  qrCodeText() === "https://100.66.1.3:18789?token=••••••••",
  `BREAK-IF-RED render R2-2: the SAME bare entry + switch ON now generates https:// with the listen port (got "${qrCodeText()}")`,
);
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["100.66.1.3"]),
  "the stored bare entry is untouched by the flip (开关不改存量)",
);
// A NEW bare add under the ON switch also stores bare and generates https.
await addAndPick("100.66.1.4", 2);
ok(
  // tl2316R2×tl2325 并集：https（开关随动）+ 端口补全同程。
  qrCodeText() === "https://100.66.1.4:18789?token=••••••••",
  `switch ON: the newly added bare IP generates https:// end-to-end, port completed (got "${qrCodeText()}")`,
);
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["100.66.1.3", "100.66.1.4"]),
  `BREAK-IF-RED render R2-1: the new entry is stored bare even with the switch ON (got "${JSON.stringify(loadCustomBases())}")`,
);
await mountPage(); // remount = simulated next session (same localStorage)
ok(httpsToggle()?.getAttribute("aria-pressed") === "true", "switch ON survives a remount (跨会话持久, lazy init from localStorage)");
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["100.66.1.3", "100.66.1.4"]),
  "the book survives the remount with both entries bare (no scheme ever written)",
);

// ③ 手写写死: a user-typed http:// entry stays http:// even with the switch ON.
await addAndPick("http://10.0.0.5:8080", 3);
ok(
  qrCodeText() === "http://10.0.0.5:8080?token=••••••••",
  `BREAK-IF-RED render R2-3: 手写 http:// + switch ON still generates http:// (写死不跟随, got "${qrCodeText()}")`,
);
ok(
  JSON.stringify(loadCustomBases()) === JSON.stringify(["100.66.1.3", "100.66.1.4", "http://10.0.0.5:8080"]),
  `the scheme-carrying entry is stored verbatim (got "${JSON.stringify(loadCustomBases())}")`,
);

// ④ switch OFF again: bare entries generate http:// once more; stored values
//    (bare or scheme-carrying) were never rewritten at any point.
click(httpsToggle()!);
await settle(30);
ok(httpsToggle()?.getAttribute("aria-pressed") === "false", "clicking again turns the switch OFF");
await mountPage(); // remount so the active selection re-reads the book state cleanly
await openManage();
ok(
  // R2 口径：存量恒裸（写侧 sanitizeBase 不拼头），开关只影响生成不改存量。
  // （滚合并集注：tl2325 侧「switch OFF 新输入补端口」场景已由上方①的并集
  // 形态覆盖——裸 IP + OFF + :18789——此处不再加第四条目，保持后续断言下标。）
  manageRows().length === 3
    && (manageRows()[2]?.querySelector(".serve-addr-manage__addr")?.textContent ?? "") === "http://10.0.0.5:8080",
  "switch OFF leaves all stored entries untouched (只影响生成, 不改存量)",
);
click(gearBtn()!); // close manage
await settle(30);

// ── F3: 「复制链接」 copy pins (tri-locale source level, kept from R1) ──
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
ok(
  zhSource.includes("生成连接/二维码时自动补 https://") && zhSource.includes("写死不跟随"),
  "zh qrHttpsHint describes the R2 semantics (generation-time scheme, hardcoded scheme-carrying)",
);

await unmountPage();

dom.window.close();
console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
