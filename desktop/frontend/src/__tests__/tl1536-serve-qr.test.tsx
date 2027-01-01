// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1536-serve-qr.test.tsx
//
// tl1536 acceptance pins — desktop serve connect QR for the GC mobile client:
// ① the QR value IS a fillable serve URL with auth in it:
//    http://<lan-host>:<port>?token=<gateway-token> (buildServeConnectURL is
//    the single constructor; the rendered <code> shows the same string);
// ② the pre-existing QR surface does not regress: SettingsPanel's bot-install
//    QR keeps its value source (install.result?.url), the botMobileRemote
//    locale keys survive in all three dictionaries, and the bridge mock keeps
//    carrying lan_hosts;
// ③ entry visibility: the QR block renders only when the gateway is enabled
//    + running + token + lan_hosts are all present (settings → 集成与连接 →
//    本地服务器服务 — no new surface, reinforcement of the existing panel).
//
// tl1539 additions — custom connect base (tunnel/公网中转):
// ④ buildServeConnectURLFromBase emits <base>?token=<token> and shares the
//    lan constructor's token encoding (encodeURIComponent appears exactly
//    once in the component source; both constructors delegate to one helper);
// ⑤ base_override (config key serve_connect_base_override) switches the QR:
//    non-empty → <base>?token=<token> even with no lan_hosts; empty → the
//    verbatim tl1536 lan URL (fallback default);
// ⑥ [tl2205 update] the custom base entry moved from a <details> expand item
//    into the unified ServeAddressPicker (dropdown + gear-managed book). The
//    QR-value contract here is unchanged: the override still flows through
//    SetServePoolConnectBase, still stored verbatim (user-typed scheme kept,
//    none added - tl2316 R2 存取分离), and the builtin hosts STAY listed in
//    custom mode (append-not-replace). The full add/edit/remove/migration
//    matrix lives in tl2205-serve-addr-picker.test.tsx.

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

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

console.log("\ntl1536 serve connect QR");

// ── source-level pins (② and lazy-import contract) ──
const frontendSrc = fileURLToPath(new URL("..", import.meta.url));
const localServerSource = readFileSync(new URL("../components/LocalServerPage.tsx", import.meta.url), "utf8");
const settingsPanelSource = readFileSync(new URL("../components/SettingsPanel.tsx", import.meta.url), "utf8");
const bridgeSource = readFileSync(new URL("../lib/bridge.ts", import.meta.url), "utf8");
const servepoolHostSource = readFileSync(new URL("../../../servepool_host.go", import.meta.url), "utf8");
const zhSource = readFileSync(new URL("../locales/zh.ts", import.meta.url), "utf8");
const enSource = readFileSync(new URL("../locales/en.ts", import.meta.url), "utf8");
const zhTWSource = readFileSync(new URL("../locales/zh-TW.ts", import.meta.url), "utf8");

ok(
  localServerSource.includes('lazy(() => import("qrcode.react")'),
  "LocalServerPage lazy-loads qrcode.react (no static chunk bloat, same shape as SettingsPanel)",
);
ok(
  localServerSource.includes("installQrURL") === false && settingsPanelSource.includes('const installQrURL = install.result?.url ?? ""'),
  "bot-install QR value source in SettingsPanel is untouched (原功能不回退)",
);
ok(
  settingsPanelSource.includes('value={installQrURL}'),
  "bot-install QRCodeSVG still renders value={installQrURL}",
);
for (const [name, src] of [["zh", zhSource], ["en", enSource], ["zh-TW", zhTWSource]] as const) {
  ok(src.includes('"settings.botInstallQrAlt"'), `${name} keeps the live QR image label`);
  ok(!src.includes('"settings.botMobileRemoteTitle"'), `${name} omits the retired bot remote title`);
}
ok(
  // tl2116 mock 拆分：mock 实现断言改读 bridgeBrowserMock.ts（rot154 批1，根因 0e58fa6818）。
  readFileSync(new URL("../lib/bridgeBrowserMock.ts", import.meta.url), "utf8").includes('lan_hosts: ["192.168.1.10"]'),
  "browser mock ServePoolStatus carries lan_hosts (preview parity)",
);
ok(
  localServerSource.includes('export function buildServeConnectURL(host: string, port: number, token: string): string'),
  "buildServeConnectURL keeps the tl1536 lan constructor signature (default path verbatim)",
);
// tl1539 adaptation of the "single exported URL constructor" pin: two
// constructor shapes (lan / custom base) are allowed, but token encoding
// stays a single point — encodeURIComponent(token) appears exactly once and
// both constructors delegate to the shared serveConnectTokenQuery helper.
ok(
  localServerSource.split("encodeURIComponent(token)").length - 1 === 1,
  "token encoding lives in exactly one place (encodeURIComponent(token) x1) — the single-encoder contract holds",
);
ok(
  // tl2316R2×tl2325 滚合并集 pin：签名 = preferHttps（R2 第 3 参）+ listenPort
  // （tl2325 第 4 参，缺省 0 keeps legacy two/three-arg calls byte-identical）；
  // the single-encoder contract still holds.
  localServerSource.includes('export function buildServeConnectURLFromBase(base: string, token: string, preferHttps = false, listenPort = 0): string')
    && localServerSource.split("serveConnectTokenQuery(token)").length - 1 === 2,
  "buildServeConnectURLFromBase delegates to the shared token query helper (no second encoder); tl2316 R2 threads preferHttps",
);
ok(
  servepoolHostSource.includes('json:"serve_connect_base_override') && servepoolHostSource.includes("SetServePoolConnectBase"),
  "Go side persists the override under serve_connect_base_override + SetServePoolConnectBase binding",
);
ok(
  bridgeSource.includes("SetServePoolConnectBase") &&
    // tl2116 mock 拆分：mock 实现断言改读 bridgeBrowserMock.ts（rot154 批1）。
    readFileSync(new URL("../lib/bridgeBrowserMock.ts", import.meta.url), "utf8").includes('base_override: ""'),
  "bridge carries SetServePoolConnectBase and the mock status keeps base_override (preview parity)",
);
for (const [name, src] of [["zh", zhSource], ["en", enSource], ["zh-TW", zhTWSource]] as const) {
  // tl2205: the qrCustom keys retired with the <details> entry; the qrAddr
  // keys carry the unified picker's copy. Parity is asserted for both shapes.
  ok(src.includes('"localserver.qrAddrManage"') && src.includes('"localserver.qrAddrHint"') && src.includes('"localserver.qrCustomToggle"') === false, `${name} keeps the tl2205 qrAddr locale keys (qrCustom retired)`);
}

// ── render-level pins (① and ③) ──
const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });

const [{ createRoot }, { LocalServerPage }, { LocaleProvider }, { buildServeConnectURL, buildServeConnectURLFromBase }] = await Promise.all([
  import("react-dom/client"),
  import("../components/LocalServerPage"),
  import("../lib/i18n"),
  import("../components/LocalServerPage"),
]);

// ① pure constructor: auth rides inside the URL as ?token= — the field the
// gateway checkToken accepts and GrandCouncil's HttpClientFactory injects.
ok(
  buildServeConnectURL("192.168.1.5", 18789, "tok-abc") === "http://192.168.1.5:18789?token=tok-abc",
  "buildServeConnectURL emits http://host:port?token=<token>",
);
ok(
  buildServeConnectURL("10.0.0.2", 1234, "a/b?c") === "http://10.0.0.2:1234?token=a%2Fb%3Fc",
  "token is URL-encoded so special characters survive the QR roundtrip",
);

// ④ tl1539: the custom-base constructor swaps only the Base; the query string
// is byte-identical to the lan constructor's for the same token.
ok(
  buildServeConnectURLFromBase("https://tunnel.example.com", "tok-abc") === "https://tunnel.example.com?token=tok-abc",
  "buildServeConnectURLFromBase emits <base>?token=<token>",
);
ok(
  buildServeConnectURL("h", 1, "a/b?c").split("?")[1] === buildServeConnectURLFromBase("https://tunnel.example.com", "a/b?c").split("?")[1],
  "lan and custom-base constructors emit identical ?token= query strings (encoding consistency)",
);
ok(
  buildServeConnectURLFromBase("https://tunnel.example.com/", "t") === "https://tunnel.example.com?token=t",
  "trailing slash on the custom base is stripped",
);
ok(
  buildServeConnectURLFromBase("tunnel.example.com", "t") === "http://tunnel.example.com?token=t"
    && buildServeConnectURLFromBase("tunnel.example.com", "t", true) === "https://tunnel.example.com?token=t",
  "scheme-less custom base follows the 「启用 https」 switch (OFF=http default, ON=https - tl2316 R2 纯开关口径)",
);
ok(
  buildServeConnectURLFromBase("   ", "t") === "",
  "blank custom base yields an empty URL (lan fallback, nothing scannable)",
);

const serveStatusCalls: number[] = [];
window.go = { main: { App: {
  async ServePoolStatus() {
    serveStatusCalls.push(1);
    return { enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5", "100.100.2.3"] };
  },
  async SetServePoolEnabled() {},
  async SetServePoolPort() {},
} as Partial<AppBindings> as AppBindings } };

const { act } = await import("react");

// Each renderWithStatus mounts a fresh root on a fresh container: the page
// fetches ServePoolStatus only on mount, so a new status needs a new mount.
let mounted: { root: ReturnType<typeof createRoot>; el: HTMLDivElement } | null = null;
async function renderWithStatus(status: Record<string, unknown>) {
  if (mounted) {
    const prev = mounted;
    mounted = null;
    await act(async () => { prev.root.unmount(); });
    prev.el.remove();
  }
  (window.go!.main.App as { ServePoolStatus(): Promise<unknown> }).ServePoolStatus = async () => status;
  const el = document.createElement("div");
  document.body.appendChild(el);
  const r = createRoot(el);
  mounted = { root: r, el };
  // First act: mount + status fetch. The lazy qrcode.react chunk settles
  // outside this act (module loader macrotask), so a second act flushes the
  // Suspense recovery — one combined act never sees the svg.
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
  // tl2493 配对隐私：QR 块默认折叠，展开配对区后才渲染（各用例的扫码断言
  // 都在展开态进行；gateway off 时展开后 qrURL 仍为空、断言不回归）。
  await act(async () => {
    document.querySelector<HTMLButtonElement>('[data-testid="serve-pairing-toggle"]')?.click();
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
}

const qrBlock = () => document.querySelector('[data-testid="serve-qr"]');
const qrCodeText = () => qrBlock()?.querySelector("code")?.textContent ?? "";
const qrSvg = () => qrBlock()?.querySelector("svg");

// ③ visibility: enabled + running + token + hosts → block with an svg.
await renderWithStatus({ enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5", "100.100.2.3"] });
ok(qrBlock() !== null, "QR entry renders on the existing 本地服务 panel when enabled+running");
ok(qrSvg() !== null, "the QR renders as an svg (qrcode.react resolved through Suspense)");

// ① the value: same string the constructor builds, token inside the URL.
ok(
  qrCodeText() === "http://192.168.1.5:18789?token=••••••••",
  `displayed link shows the MASKED form (host+port, credential hidden) (got "${qrCodeText()}")`,
);
ok(qrCodeText().includes("token="), "auth parameter rides inside the URL (?token=)");

// tl2205: the bare <select> became the unified ServeAddressPicker button
// (visible even for a single host now). The switch interaction itself is
// pinned in tl2205-serve-addr-picker.test.tsx; here we pin the surface
// contract: the old select is gone, the picker button is present.
ok(qrBlock()?.querySelector("select") === null, "the bare <select> host picker is retired (tl2205)");
ok(qrBlock()?.querySelector('[data-testid="serve-addr-picker"]') !== null, "the unified address picker button renders inside the QR block");

// ③ visibility: gateway off → no QR entry at all.
await renderWithStatus({ enabled: false, running: false, bind: "", addr: "", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5"] });
ok(qrBlock() === null && document.querySelector("svg") === null, "gateway disabled: no QR block renders");

// ③ visibility: running but no LAN hosts (e.g. no non-loopback IPv4) → no QR.
await renderWithStatus({ enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: [] });
ok(qrBlock() === null, "no reachable hosts: no QR block renders (nothing scannable to show)");

// ── tl1539: base_override switches the QR's Base source ──

// Default view keeps the unified picker (gear-managed custom book lives in
// ServeAddressPicker since tl2205), while the QR itself stays the verbatim
// tl1536 lan URL.
await renderWithStatus({ enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5"], base_override: "" });
ok(qrBlock()?.querySelector('[data-testid="serve-addr-picker"]') !== null && qrBlock()?.querySelector('[data-testid="serve-addr-manage"]') !== null, "unified picker + gear manage both present inside the existing QR block (default lan URL untouched)");
ok(qrCodeText() === "http://192.168.1.5:18789?token=••••••••", `empty base_override keeps the verbatim lan URL (masked display) (got "${qrCodeText()}")`);

// ⑤ custom mode: a non-empty base_override wins for the QR's Base source, and
// since tl2205 the builtin hosts STAY listed (append-not-replace) - the old
// UI swapped the picker out entirely, which is the defect tl2205 fixes.
await renderWithStatus({ enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5", "100.100.2.3"], base_override: "https://tl1539-tunnel.example.com" });
ok(
  qrCodeText() === "https://tl1539-tunnel.example.com?token=••••••••",
  `base_override set: displayed link encodes <base>?token=<masked> (got "${qrCodeText()}")`,
);
ok(qrBlock()?.querySelector('[data-testid="serve-addr-picker"]') !== null, "custom mode keeps the unified picker visible (builtin hosts stay reachable - tl2205 append-not-replace)");

// ⑤ tunnel-only visibility: no lan_hosts at all, the custom base still
// renders a scannable QR (the whole point of a tunnel address).
await renderWithStatus({ enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: [], base_override: "https://tl1539-tunnel.example.com" });
ok(qrBlock() !== null && qrSvg() !== null, "custom mode renders the QR even with no lan hosts (tunnel-only setup)");

// ⑥ [tl2205] the trimmed-save flow moved into ServeAddressPicker's manage
// panel (add stores the sanitized raw value before persisting - tl2316 R2)
// and is pinned in tl2205-serve-addr-picker.test.tsx. Here we keep the backend
// channel contract: whatever value the override channel carries reaches the
// QR verbatim after a refresh.
await renderWithStatus({ enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5"], base_override: "https://typed.example.com" });
ok(
  qrCodeText() === "https://typed.example.com?token=••••••••",
  `override channel value reaches the displayed link verbatim (masked token) (got "${qrCodeText()}")`,
);

// ⑤ fallback: clearing the override returns to the verbatim lan URL.
await renderWithStatus({ enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "tl1536-test-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5"], base_override: "" });
ok(
  qrCodeText() === "http://192.168.1.5:18789?token=••••••••",
  `cleared override falls back to the verbatim tl1536 lan URL (masked display) (got "${qrCodeText()}")`,
);

if (mounted) {
  const cur = mounted;
  mounted = null;
  await act(async () => { cur.root.unmount(); });
  cur.el.remove();
}

dom.window.close();
console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
