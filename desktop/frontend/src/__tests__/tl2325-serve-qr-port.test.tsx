// Run: node node_modules/tsx/dist/cli.mjs --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2325-serve-qr-port.test.tsx
//
// tl2325 acceptance pins — the scan QR lost its port (user-reported 20261218,
// 包161 P1): a picker-selected bare LAN address stores the normalized
// scheme-carrying PORTLESS shape ("http://10.222.222.1"), and the old QR exit
// concatenated it verbatim → "http://10.222.222.1?token=…" scans to nothing.
//
// ① portless bare-local base + current listen port → completed URL
//    (BREAK-IF-RED: the portless output IS the reported defect)
// ② explicit port wins verbatim ("10.222.222.1:9000" / "http://…:9000")
// ③ built-in address WITH a port → unchanged
// ④ tunnel domain → unchanged (never port-completed)
// + three exits consistent: QR svg value / displayed link / clipboard copy
//   all consume the single qrURL string (single exit by construction).
// + port truth source = the settings listen-port config read LIVE at QR
//   generation (ServePoolStatus.port): change 18789→9000 and the QR follows -
//   no hardcoded 18789, no cached value.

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

console.log("\ntl2325 serve QR port completion (listen-port truth source)");

// ── F1: four-shape unit pins on the QR exit (listenPort threaded in) ──
const { buildServeConnectURLFromBase } = await import("../components/LocalServerPage");

// BREAK-IF-RED core: the portless output below is byte-for-byte the reported
// defect shape - remove the completion and this file goes red.
ok(
  buildServeConnectURLFromBase("10.222.222.1", "t", false, 18789) === "http://10.222.222.1:18789?token=t",
  `BREAK-IF-RED: bare IP completes with the current listen port (got "${buildServeConnectURLFromBase("10.222.222.1", "t", false, 18789)}")`,
);
ok(
  buildServeConnectURLFromBase("http://10.222.222.1", "t", false, 18789) === "http://10.222.222.1:18789?token=t",
  `four-shape ①b: the picker-stored scheme-carrying portless shape completes too (got "${buildServeConnectURLFromBase("http://10.222.222.1", "t", false, 18789)}")`,
);
ok(
  buildServeConnectURLFromBase("localhost", "t", false, 18789) === "http://localhost:18789?token=t",
  `four-shape ①c: bare localhost completes as well (got "${buildServeConnectURLFromBase("localhost", "t", false, 18789)}")`,
);
ok(
  buildServeConnectURLFromBase("10.222.222.1:9000", "t", false, 18789) === "http://10.222.222.1:9000?token=t"
    && buildServeConnectURLFromBase("http://10.222.222.1:9000", "t", false, 18789) === "http://10.222.222.1:9000?token=t",
  `four-shape ②: explicit port wins verbatim, listen port never overrides (got "${buildServeConnectURLFromBase("10.222.222.1:9000", "t", false, 18789)}")`,
);
ok(
  buildServeConnectURLFromBase("http://192.168.1.5:18789", "t", false, 18789) === "http://192.168.1.5:18789?token=t",
  `four-shape ③: built-in address with a port is untouched (got "${buildServeConnectURLFromBase("http://192.168.1.5:18789", "t", false, 18789)}")`,
);
ok(
  // 滚合并集（tl2316R2×tl2325）：scheme 段归 R2 口径——裸域名 + switch OFF =
  // http://（不再走 R1 的「域名→https」形状区分）；端口段不变——隧道域名
  // 永不补端口（无端口 https 域名是公开隧道形态）。手写 https:// 原样。
  buildServeConnectURLFromBase("xxx.trycloudflare.com", "t", false, 18789) === "http://xxx.trycloudflare.com?token=t"
    && buildServeConnectURLFromBase("https://xxx.trycloudflare.com", "t", false, 18789) === "https://xxx.trycloudflare.com?token=t",
  `four-shape ④: tunnel domain never gets a port (got "${buildServeConnectURLFromBase("xxx.trycloudflare.com", "t", false, 18789)}")`,
);

// Port truth source = the LIVE listen-port value: same base, a different
// current listen port changes the output - nothing is hardcoded or cached.
ok(
  buildServeConnectURLFromBase("10.222.222.1", "t", false, 9000) === "http://10.222.222.1:9000?token=t",
  `port truth source is dynamic: listen port 9000 completes :9000 (got "${buildServeConnectURLFromBase("10.222.222.1", "t", false, 9000)}")`,
);
// Legacy two-arg calls stay byte-identical (listenPort defaults 0 = skip):
// the tl1536/tl2316 pins rely on this exact shape.
ok(
  buildServeConnectURLFromBase("100.66.1.3", "t") === "http://100.66.1.3?token=t"
    && buildServeConnectURLFromBase("10.222.222.1", "t", false, 0) === "http://10.222.222.1?token=t"
    && buildServeConnectURLFromBase("10.222.222.1", "t", false, -1) === "http://10.222.222.1?token=t"
    && buildServeConnectURLFromBase("10.222.222.1", "t", false, 70000) === "http://10.222.222.1?token=t",
  "legacy two-arg call + invalid listenPort (0/-1/70000) skip completion byte-identically",
);
ok(
  buildServeConnectURLFromBase("   ", "t", false, 18789) === "",
  "empty base still yields \"\" so callers keep hiding the QR block",
);

// ── F2: source-level pins — caller wiring + single-exit placement ──
const localServerSource = readFileSync(new URL("../components/LocalServerPage.tsx", import.meta.url), "utf8");
ok(
  // 滚合并集（tl2316R2×tl2325）：调用点同程穿开关与监听端口——
  // preferHttps（R2 第 3 参）+ status.port（tl2325 第 4 参，动态读）。
  localServerSource.includes("buildServeConnectURLFromBase(baseOverride, status.token, preferHttps, status.port)"),
  "BREAK-IF-RED (wiring): the QR exit is called with status.port - the live listen-port read (a caller that drops it re-breaks pairing)",
);
ok(
  localServerSource.includes("function appendServeListenPort(b: string, listenPort: number): string")
    && localServerSource.includes("appendServeListenPort(b, listenPort)"),
  "port completion lives INSIDE the QR exit function (scheme strategy and port strategy stay two halves of ONE exit - never two half-built URLs)",
);
ok(
  localServerSource.includes("<QRCodeSVG value={qrURL}") && localServerSource.includes("await navigator.clipboard.writeText(qrURL)")
    && localServerSource.includes("{maskedConnectURL(qrURL)}</code>"),
  "tl2493: QR svg value + clipboard copy consume the FULL qrURL; the displayed code consumes the MASKED face (one truth, two faces)",
);

// ── F3: render-level pins — the reported path end-to-end + three exits ──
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
const clipWrites: string[] = [];
Object.defineProperty(dom.window.navigator, "clipboard", {
  configurable: true,
  value: { writeText: async (s: string) => { clipWrites.push(s); } },
});

const [{ createRoot }, { LocalServerPage }, { LocaleProvider }] = await Promise.all([
  import("react-dom/client"),
  import("../components/LocalServerPage"),
  import("../lib/i18n"),
]);
const { act } = await import("react");

// Mutable backend snapshot - remount reads the CURRENT values, which is
// exactly how the live listen port reaches the QR (refresh after the gateway
// restarts on a port change).
let listenPortNow = 18789;
let baseOverrideNow = "";
type StatusShape = {
  enabled: boolean; running: boolean; bind: string; addr: string; port: number;
  token: string; listen: string; lan_hosts: string[]; base_override: string;
};
const statusNow = (): StatusShape => ({
  enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: listenPortNow,
  token: "tl2325-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5"], base_override: baseOverrideNow,
});

window.go = { main: { App: {
  async ServePoolStatus() { return statusNow(); },
  async SetServePoolEnabled() {},
  async SetServePoolPort() {},
  async SetServePoolConnectBase(b: unknown) { baseOverrideNow = String(b); },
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
const qrBlock = () => document.querySelector('[data-testid="serve-qr"]');
const qrCodeText = () => qrBlock()?.querySelector("code")?.textContent ?? "";
const qrSvg = () => qrBlock()?.querySelector("svg");
const copyBtn = () => qrBlock()?.querySelector(".settings-actions button:not(.serve-https-toggle)");
const click = (elm: Element) => {
  act(() => { elm.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
};

// Reported defect path: picker-selected LAN address stored as the normalized
// portless shape; the QR/link/copy must all carry the CURRENT listen port.
window.localStorage.clear();
baseOverrideNow = "http://10.222.222.1";
listenPortNow = 18789;
clipWrites.length = 0;
await mountPage();
ok(qrBlock() !== null && qrSvg() !== null, "reported path renders the QR block with an svg");
ok(
  qrCodeText() === "http://10.222.222.1:18789?token=••••••••",
  `BREAK-IF-RED (render): displayed link carries the listen port with the MASKED credential (got "${qrCodeText()}")`,
);
if (copyBtn()) {
  click(copyBtn()!);
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 30)); });
} else {
  failed += 1;
  process.stdout.write("  FAIL  copy button renders in the QR block\n");
}
ok(
  clipWrites[0] === "http://10.222.222.1:18789?token=tl2325-token",
  `tl2493: copy exit still writes the FULL completed URL while the display is masked (got "${clipWrites[0] ?? "(nothing)"}")`,
);

// Dynamic truth source: the user changes the listen port 18789→9000 in the
// settings page, the gateway restarts, the refreshed status carries 9000 -
// the QR follows WITHOUT any cached value.
listenPortNow = 9000;
await mountPage();
ok(
  qrCodeText() === "http://10.222.222.1:9000?token=••••••••",
  `BREAK-IF-RED (dynamic): changed listen port 9000 flows into the QR live (got "${qrCodeText()}")`,
);

// Explicit port wins end-to-end: the address already carries :9000, the
// listen port (back at 18789) must not override it.
baseOverrideNow = "http://10.222.222.1:9000";
listenPortNow = 18789;
await mountPage();
ok(
  qrCodeText() === "http://10.222.222.1:9000?token=••••••••",
  `explicit port survives end-to-end (got "${qrCodeText()}")`,
);

// Tunnel domain: never port-completed, byte-identical tl1539 shape.
baseOverrideNow = "https://xxx.trycloudflare.com";
await mountPage();
ok(
  qrCodeText() === "https://xxx.trycloudflare.com?token=••••••••",
  `tunnel domain stays portless end-to-end (got "${qrCodeText()}")`,
);

// Builtin lan path is untouched (built-in address carries the port from
// buildServeConnectURL, byte-for-byte the tl1536 contract).
baseOverrideNow = "";
await mountPage();
ok(
  qrCodeText() === "http://192.168.1.5:18789?token=••••••••",
  `builtin lan URL unchanged after the fix (got "${qrCodeText()}")`,
);

// Final unmount inside a function (tl2316 unmountPage pattern): module-scope
// CFA can't see the in-function assignments, so an inline `if (mounted)` at
// the top level narrows the module let to null→never.
async function finalUnmount() {
  const cur = mounted;
  if (!cur) return;
  mounted = null;
  await act(async () => { cur.root.unmount(); });
  cur.el.remove();
}
await finalUnmount();

process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
process.exit(failed > 0 ? 1 : 0);
