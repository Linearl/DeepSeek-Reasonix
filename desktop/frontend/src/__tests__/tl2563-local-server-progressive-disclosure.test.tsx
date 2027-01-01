// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2563-local-server-progressive-disclosure.test.tsx
//
// tl2563 第一笔回归：本地服务页渐进披露。任务书点名的三个反例各自必须「破坏即红」：
//   ① 宽屏重新并排（三卡必须所有宽度单列同宽）
//   ② 无鼠标看不到详情（长说明收进信息按钮后，键盘/触屏必须仍能看到全文）
//   ③ 重启警告被隐藏（重启提示必须常显，不得跟着长说明一起收进详情）
// 外加对偶：默认 Tooltip 行为逐字节不变（151 处既有挂点不受 dismissible 影响）、
// 网关正文状态在读取中/失败时不再假报「已停止」。
//
// 断言文案一律用运行时同一个 t() 取值，不写死语言。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";

import type { AppBindings } from "../lib/bridge";
import type { SettingsView } from "../lib/settingsViewTypes";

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
function section(title: string) {
  process.stdout.write(`\n${title}\n`);
}

console.log("\ntl2563 local server progressive disclosure (first slice)");

// ── 源码钉 ──────────────────────────────────────────────────────────────────
const pageSource = readFileSync(new URL("../components/LocalServerPage.tsx", import.meta.url), "utf8");
const tooltipSource = readFileSync(new URL("../components/Tooltip.tsx", import.meta.url), "utf8");
const formSource = readFileSync(new URL("../components/SettingsForm.tsx", import.meta.url), "utf8");

section("① 反例：宽屏重新并排");
{
  const styleStart = pageSource.indexOf("<style>{`");
  const styleEnd = pageSource.indexOf("`}</style>", styleStart);
  ok(styleStart >= 0 && styleEnd > styleStart, "the page carries its inline <style> block (anchor sanity)");
  const styleBlock = pageSource.slice(styleStart, styleEnd);
  const lspCardsRule = styleBlock.match(/\.lsp-cards\s*\{([^}]*)\}/);
  const columns = lspCardsRule?.[1].match(/grid-template-columns:\s*([^;]+);/)?.[1].trim() ?? "";
  const columnDecls = styleBlock.match(/grid-template-columns\s*:/g) ?? [];
  ok(
    columns === "minmax(0, 1fr)" && columnDecls.length === 1,
    `.lsp-cards is a single column at every width — exactly one grid-template-columns declaration in the card style block (got ${columnDecls.length}; the baseline carried a second one inside a 900px media query)`,
  );
  ok(!styleBlock.includes("@media"), "no media query re-flows the card grid (BREAK-IF-RED: a wide-screen two-column rule is back)");
  ok(!styleBlock.includes("repeat("), "no repeat() column list in the card grid (BREAK-IF-RED: side-by-side cards are back)");
  ok(!styleBlock.includes("grid-column:"), "no card spans grid columns (BREAK-IF-RED: gateway full-row span of the two-column layout is back)");
  const order = ["gateway-section", "acp-listen-section", "cdp-debug-port-section"].map(
    (id) => pageSource.indexOf(`data-testid="${id}"`),
  );
  ok(
    order.every((index) => index >= 0) && order[0] < order[1] && order[1] < order[2],
    "gateway → ACP → CDP keep this vertical order in source",
  );
}

section("③ 反例：重启警告被隐藏（源码钉）");
{
  const infoButtons = pageSource.match(/<SettingsInfoButton[\s\S]*?<\/SettingsInfoButton>/g) ?? [];
  ok(infoButtons.length === 2, `exactly two info buttons are mounted (ACP + CDP; got ${infoButtons.length})`);
  ok(
    infoButtons.every((jsx) => !/restart/i.test(jsx)),
    "no info button carries restart copy (restart stays always-visible, BREAK-IF-RED if it moves into the popover)",
  );
  ok(
    pageSource.includes('className="banner settings-restart-banner" role="status"') &&
      pageSource.includes("app.RestartDesktop()"),
    "the restart banner with its RestartDesktop action is still rendered inline",
  );
  // 长说明只经信息按钮进入页面：卡头/正文不得再常显。
  const longKeys = ['t("settings.acpListenHint")', 't("settings.cdpDebugPortHint")'];
  for (const key of longKeys) {
    const at = pageSource.indexOf(key);
    const inside = infoButtons.some((jsx) => jsx.includes(key));
    ok(at >= 0 && inside && pageSource.indexOf(key, at + 1) === -1, `${key} appears once and only inside an info button`);
  }
  // 网关说明含「监听 0.0.0.0」的风险信息 → 必须常显，不收进详情。
  ok(
    pageSource.includes('<p className="lsp-card__status">{t("localserver.enableHint")}</p>'),
    "the gateway hint (0.0.0.0 exposure, risk copy) stays always-visible",
  );
}

section("对偶：默认 Tooltip 行为不变（源码钉）");
{
  ok(
    /dismissible = false,/.test(tooltipSource),
    "dismissible defaults to false (BREAK-IF-RED: flipping the default changes all 151 existing call sites)",
  );
  ok(
    tooltipSource.includes("onPointerDownCapture: dismissible ? togglePin : hide"),
    "press-to-hide stays the default trigger behaviour (toggle-pin only in dismissible mode)",
  );
  ok(
    formSource.includes("dismissible") && formSource.includes("ariaLabel={name}"),
    "SettingsInfoButton opts in on behalf of its call sites (named, focusable info button)",
  );
}

// ── 渲染钉 ──────────────────────────────────────────────────────────────────
const dom = new JSDOM('<!doctype html><html><body></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;

type ServeStatus = Record<string, unknown>;
let serveStatus: ServeStatus = {};
let serveMode: "ok" | "pending" | "fail" = "ok";
let acpRunning = false;
const acpSetCalls: boolean[] = [];

function installBackend() {
  (window as unknown as { go: unknown }).go = { main: { App: {
    async ServePoolStatus() {
      if (serveMode === "pending") return new Promise<never>(() => {});
      if (serveMode === "fail") throw new Error("boom");
      return serveStatus;
    },
    async ACPListenStatus() {
      return { enabled: false, port: 0, running: acpRunning, addr: acpRunning ? "127.0.0.1:18790" : "", err: "" };
    },
    async SetServePoolEnabled() {},
    async SetExperimentalACPListen(next: boolean) {
      acpSetCalls.push(next);
    },
    async SetExperimentalCDPDebugPort() {},
    async SetCDPDebugPort() {},
    async RestartDesktop() {},
  } as Partial<AppBindings> as AppBindings } };
}

const OFF_STATUS: ServeStatus = {
  enabled: false, running: false, bind: "", addr: "", port: 18789, token: "", listen: "0.0.0.0:18789", lan_hosts: [], base_override: "",
};

// react/react-dom MUST be imported after the JSDOM globals are installed.
const [{ createRoot }, { LocalServerPage }, { Tooltip }, { t, tFor, LocaleProvider, preloadLocale }, { act }] = await Promise.all([
  import("react-dom/client"),
  import("../components/LocalServerPage"),
  import("../components/Tooltip"),
  import("../lib/i18n"),
  import("react"),
]);

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
/** 一次触摸/点击的 pointerdown。JSDOM 31 提供 PointerEvent；更旧的环境退化为同类型名的
 *  MouseEvent（React 只按事件类型名分发，不要求事件对象是 PointerEvent 实例）。 */
function pointerEvent(): Event {
  const Ctor = (window as unknown as { PointerEvent?: typeof PointerEvent }).PointerEvent;
  return Ctor
    ? new Ctor("pointerdown", { bubbles: true, pointerType: "touch" } as PointerEventInit)
    : new MouseEvent("pointerdown", { bubbles: true });
}
async function settle(rounds = 4) {
  await act(async () => {
    for (let i = 0; i < rounds; i++) {
      await Promise.resolve();
      await sleep(10);
    }
  });
}

type Root = ReturnType<typeof createRoot>;
let pageRoot: Root | null = null;
let pageHost: HTMLDivElement | null = null;
async function mountPage(s?: SettingsView) {
  if (pageRoot) {
    const prevRoot = pageRoot;
    const prevHost = pageHost;
    pageRoot = null;
    pageHost = null;
    await act(async () => { prevRoot.unmount(); });
    prevHost?.remove();
  }
  pageHost = document.createElement("div");
  document.body.appendChild(pageHost);
  pageRoot = createRoot(pageHost);
  await act(async () => {
    pageRoot!.render(
      <LocaleProvider>
        <LocalServerPage s={s} />
      </LocaleProvider>,
    );
    await sleep(20);
  });
  await settle();
}
const q = <T extends Element = HTMLElement>(selector: string) => document.querySelector<T>(selector);
const acpInfo = () => q<HTMLElement>('[data-testid="acp-listen-section"] .settings-info-button');
const tooltip = () => q<HTMLElement>('[role="tooltip"]');
/** 词典是异步加载的（i18n 的 preloadLocale 走动态 import）：LocaleProvider 挂载之前 t() 返回的是
 *  键名而不是正文。所以长说明正文必须在挂载之后取，否则「页面不含长说明」一类断言会退化成
 *  恒真（首跑实录：取到的是 "settings.acpListenHint" 这 22 个字符）。 */
const acpLong = () => t("settings.acpListenHint");
const acpLongHead = () => acpLong().slice(0, 12);
const pageText = () => pageHost?.textContent ?? "";

// 词典显式预加载：下面几段断言要比较「正文」，而 t()/tFor() 在词典未加载时返回的是键名
// （首跑实录：本段三条断言在未加载时全部假绿——比较的其实是 "localserver.card.acpInfo"）。
for (const locale of ["zh", "zh-TW", "en"] as const) await preloadLocale(locale);
const ACP_INFO_KEY = "localserver.card.acpInfo";
const CDP_INFO_KEY = "localserver.card.cdpInfo";

section("三语：信息按钮名称齐全");
{
  for (const locale of ["zh", "zh-TW", "en"] as const) {
    const acp = tFor(locale)(ACP_INFO_KEY);
    const cdp = tFor(locale)(CDP_INFO_KEY);
    ok(acp !== ACP_INFO_KEY && cdp !== CDP_INFO_KEY && acp.length > 0 && cdp.length > 0, `${locale}: both info-button names resolve to real copy (not the key name)`);
    ok(
      !acp.includes(acpLongHead()) && acp.length < 40 && cdp.length < 40,
      `${locale}: the button name is a short label, not the long help text`,
    );
  }
  // 自检：长说明确实解析成了正文。它若还是键名，下面所有「页面不含长说明」断言都会恒真。
  ok(!acpLong().startsWith("settings.") && acpLong().length > 100, `sanity: the long help resolved to prose (${acpLong().length} chars), not its key name`);
}

section("① 布局 + ② 长说明不常显：配置全关");
{
  serveMode = "ok";
  serveStatus = OFF_STATUS;
  acpRunning = false;
  installBackend();
  await mountPage({ experimentalACPListen: false, experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView);

  const cards = q(".lsp-cards");
  const kids = cards ? Array.from(cards.children) : [];
  eqIds(kids, ["gateway-section", "acp-listen-section", "cdp-debug-port-section"]);

  const acpStatus = q('[data-testid="acp-listen-status"]')?.textContent ?? "";
  const cdpStatus = q('[data-testid="cdp-debug-port-status"]')?.textContent ?? "";
  ok(acpStatus === t("settings.acpListen.off"), `ACP headline is the short config state "${t("settings.acpListen.off")}" (got "${acpStatus}")`);
  ok(cdpStatus === t("settings.cdpDebugPort.off"), `CDP headline is the short config state "${t("settings.cdpDebugPort.off")}" (got "${cdpStatus}")`);
  ok(
    pageText().indexOf(acpLongHead()) === -1,
    "② the long help is NOT in the always-visible page text before anything is expanded",
  );
  ok(tooltip() === null, "no popover is open on mount");
  const acpStatusEls = q('[data-testid="acp-listen-section"]')?.querySelectorAll(".lsp-card__status").length ?? -1;
  ok(acpStatusEls === 1, `the ACP card shows exactly one status line (headline only; got ${acpStatusEls} — 2 means the duplicated help paragraph is back)`);
  // 只约束信息按钮自身，不是全页约束：既有折叠态断言用「页面无 svg」代理「二维码未渲染」，
  // 所以按钮字形有意用字符（统筹 20261228 21:41：勿新增禁用普通图标的全页约束）。
  ok(acpInfo()?.querySelector("svg") === null && acpInfo()?.textContent === "i", "the info button glyph is the character i (no svg inside the button)");
}

function eqIds(kids: Element[], ids: string[]) {
  ok(kids.length === ids.length, `the card grid has exactly ${ids.length} cards (got ${kids.length})`);
  ok(
    ids.every((id, i) => kids[i]?.getAttribute("data-testid") === id),
    "cards are direct grid children in order gateway → ACP → CDP (one column ⇒ same width)",
  );
}

function infoButtonChecks(button: HTMLElement | null, name: string, tag: string) {
  ok(button !== null, `${tag}: the heading carries an info button`);
  if (!button) return;
  ok(button.closest("h3") !== null, `${tag}: it sits in the card heading`);
  ok(button.closest(".lsp-switch") === null, `${tag}: it is outside the switch hit-area`);
  ok(button.getAttribute("role") === "button", `${tag}: role=button`);
  ok(button.getAttribute("tabindex") === "0", `${tag}: focusable via Tab`);
  ok(button.getAttribute("aria-label") === name, `${tag}: accessible name is "${name}"`);
  ok(button.getAttribute("aria-expanded") === "false", `${tag}: collapsed on mount`);
}

section("② 信息按钮有名称、在标题旁、不在开关热区");
{
  infoButtonChecks(acpInfo(), t("localserver.card.acpInfo"), "ACP");
  infoButtonChecks(
    q<HTMLElement>('[data-testid="cdp-debug-port-section"] .settings-info-button'),
    t("localserver.card.cdpInfo"),
    "CDP",
  );
}

section("② 反例：无鼠标看不到详情 —— 仅键盘");
{
  const button = acpInfo();
  ok(button !== null, "keyboard: the ACP info button exists");
  if (button) {
    ok(pageText().indexOf(acpLongHead()) === -1, "keyboard: help hidden before focus");
    await act(async () => { button.focus(); });
    await settle(2);
    const tip = tooltip();
    ok(tip !== null, "keyboard: Tab-focus reveals the help");
    ok((tip?.textContent ?? "") === acpLong(), "keyboard: the popover carries the FULL long help, untruncated");
    ok(button.getAttribute("aria-describedby") === tip?.id, "keyboard: aria-describedby points at the popover");
    ok(tip?.classList.contains("tooltip--dismissible") === true, "the popover is a dismissible card (pointer-events: auto class)");

    // Enter 固定：焦点移走也不收起。
    await act(async () => { button.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })); });
    ok(button.getAttribute("aria-expanded") === "true", "Enter pins the help (aria-expanded=true)");
    await act(async () => { button.dispatchEvent(new window.FocusEvent("focusout", { bubbles: true })); });
    await settle(2);
    ok(tooltip() !== null, "pinned help survives blur (Tab away does not hide it)");

    // 再按 Enter 收起。
    await act(async () => { button.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })); });
    ok(tooltip() === null && button.getAttribute("aria-expanded") === "false", "Enter again dismisses");

    // 空格展开（并阻止页面滚动）。
    let space: KeyboardEvent | null = null;
    await act(async () => {
      space = new window.KeyboardEvent("keydown", { key: " ", bubbles: true, cancelable: true });
      button.dispatchEvent(space);
    });
    ok(tooltip() !== null && space?.defaultPrevented === true, "Space expands and does not scroll the page");

    // Esc 收起并回到触发点。
    await act(async () => { button.blur(); });
    await act(async () => { button.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })); });
    ok(tooltip() === null, "Escape dismisses");
    ok(document.activeElement === button, "Escape returns focus to the info button");
  }
}

section("② 触摸形态：未悬停直接点按即展开");
{
  const button = acpInfo();
  ok(button !== null, "touch: the ACP info button exists");
  if (button) {
    ok(tooltip() === null, "touch: help hidden before tap");
    await act(async () => { button.dispatchEvent(pointerEvent()); });
    ok(tooltip() !== null && button.getAttribute("aria-expanded") === "true", "a tap (pointerdown, no hover first) pins the help");
    await act(async () => { button.dispatchEvent(pointerEvent()); });
    ok(tooltip() === null, "a second tap dismisses");
  }
}

section("配置开但未运行 / 运行中：短状态仍分态");
{
  serveMode = "ok";
  serveStatus = OFF_STATUS;
  acpRunning = false;
  installBackend();
  await mountPage({ experimentalACPListen: true, experimentalCDPDebugPort: true, cdpDebugPort: 0 } as unknown as SettingsView);
  ok(
    (q('[data-testid="acp-listen-status"]')?.textContent ?? "") === t("settings.acpListen.awaitRestart"),
    "ACP enabled + not running → the await-restart short state",
  );
  ok(
    (q('[data-testid="cdp-debug-port-status"]')?.textContent ?? "") === t("settings.cdpDebugPort.on"),
    "CDP enabled → the short on state",
  );
  acpRunning = true;
  installBackend();
  await mountPage({ experimentalACPListen: true, experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView);
  ok(
    (q('[data-testid="acp-listen-status"]')?.textContent ?? "").includes("127.0.0.1:18790"),
    "ACP running → the short state carries the live addr",
  );
}

section("③ 反例：重启警告常显 —— 不展开详情也看得见");
{
  serveMode = "ok";
  serveStatus = OFF_STATUS;
  acpRunning = false;
  installBackend();
  acpSetCalls.length = 0;
  await mountPage({ experimentalACPListen: false, experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView);
  const pill = q<HTMLInputElement>('input[data-testid="acp-listen-toggle"]');
  ok(pill !== null && tooltip() === null, "no popover is open before the flip");
  await act(async () => { pill?.click(); });
  await settle();
  ok(acpSetCalls.length === 1 && acpSetCalls[0] === true, "flipping the ACP pill writes SetExperimentalACPListen(true)");
  const acpCard = q('[data-testid="acp-listen-section"]');
  const banner = acpCard?.querySelector<HTMLElement>(".settings-restart-banner[role=status]") ?? null;
  ok(banner !== null, "the restart banner renders inline after the flip (no popover involved)");
  ok((banner?.textContent ?? "").includes(t("settings.restartRequired")), "the banner carries the restart-required copy");
  ok(banner?.closest('[role="tooltip"]') === null, "the banner is not inside the popover");
  ok(banner?.closest(".settings-info-button") === null, "the banner is not inside the info button");
  ok(pageText().indexOf(acpLongHead()) === -1, "…while the long help is still collapsed");

  // 展开 → 收起信息按钮，横幅不受影响。
  const button = acpInfo();
  await act(async () => { button?.dispatchEvent(pointerEvent()); });
  ok(tooltip() !== null, "expanding the help opens the popover");
  ok(acpCard?.querySelector(".settings-restart-banner[role=status]") !== null, "the restart banner is still in the card with the help expanded");
  await act(async () => { button?.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })); });
  ok(tooltip() === null, "Escape closes the popover");
  ok(acpCard?.querySelector(".settings-restart-banner[role=status]") !== null, "the restart banner is still in the card after dismissing");
}

section("安全对偶：凭据不上屏 —— 新增的详情卡与单列布局不带来凭据泄漏");
{
  // 统筹 20261228 21:41 指定的真实安全断言：默认无二维码区域、无 Token、无完整凭据链接；
  // 展开后二维码存在、可见链接为掩码。这里只钉与本件新增面相关的部分，完整形态见 tl2493 §4。
  const SECRET = "tl2563-secret-token-value";
  serveMode = "ok";
  serveStatus = { ...OFF_STATUS, enabled: true, running: true, token: SECRET, lan_hosts: ["192.168.1.7"] };
  acpRunning = false;
  installBackend();
  await mountPage({ experimentalACPListen: false, experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView);
  ok(q('[data-testid="serve-pairing"]') !== null && q('[data-testid="serve-qr"]') === null, "gateway on: the pairing section is collapsed by default (no QR area)");
  ok(!pageText().includes(SECRET) && !pageText().includes("token="), "collapsed: neither the credential nor a token= link is on screen");
  // 网关风险说明（含 0.0.0.0 监听）保持常显，没有被本件收进详情。
  ok(pageText().includes(t("localserver.enableHint")), "the gateway exposure hint stays always-visible");

  // 展开 ACP、CDP 两张详情卡：说明文案里不得带凭据。
  const cdpInfo = q<HTMLElement>('[data-testid="cdp-debug-port-section"] .settings-info-button');
  await act(async () => { acpInfo()?.dispatchEvent(pointerEvent()); });
  const acpCardText = tooltip()?.textContent ?? "";
  await act(async () => { cdpInfo?.dispatchEvent(pointerEvent()); });
  const cdpCardText = tooltip()?.textContent ?? "";
  ok(acpCardText === acpLong() && cdpCardText === t("settings.cdpDebugPortHint"), "both help cards open on demand and carry the full help text");
  ok(!acpCardText.includes(SECRET) && !cdpCardText.includes(SECRET), "neither help card carries the credential");
  ok(!pageText().includes(SECRET), "no credential on screen with the help cards open");
  await act(async () => { cdpInfo?.dispatchEvent(pointerEvent()); });
  ok(tooltip() === null, "help cards dismissed");

  // 展开配对区：二维码出现在配对区内，可见链接为掩码，凭据不以文本出现。
  await act(async () => { q<HTMLButtonElement>('[data-testid="serve-pairing-toggle"]')?.click(); });
  await settle(4);
  ok(q('[data-testid="serve-qr"] svg') !== null, "expanding the pairing section renders the QR inside the pairing area");
  ok(!pageText().includes(SECRET), "expanded: the visible link is masked, the credential never appears as text");
}

section("对偶：网关正文状态不假报「已停止」");
{
  serveMode = "pending";
  installBackend();
  await mountPage({ experimentalACPListen: false, experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView);
  const readPending = q('[data-testid="gateway-section"] .settings-field__value')?.textContent ?? "";
  ok(readPending === t("settings.loading"), `while the gateway read is pending the body status reads "${t("settings.loading")}" (got "${readPending}")`);
  ok(readPending !== t("localserver.off"), "BREAK-IF-RED: the body status fakes 'Stopped' while the read is unresolved");

  serveMode = "fail";
  installBackend();
  await mountPage({ experimentalACPListen: false, experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView);
  const headline = q('[data-testid="gateway-status"]')?.textContent ?? "";
  const readFailed = q('[data-testid="gateway-section"] .settings-field__value')?.textContent ?? "";
  ok(
    readFailed.length > 0 && headline.includes(readFailed) && readFailed !== t("localserver.off"),
    `on a failed read the body status carries the error line (got "${readFailed}"), not 'Stopped'`,
  );

  serveMode = "ok";
  serveStatus = { ...OFF_STATUS, enabled: true, running: true, token: "t" };
  installBackend();
  await mountPage({ experimentalACPListen: false, experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView);
  const readRunning = q('[data-testid="gateway-section"] .settings-field__value')?.textContent ?? "";
  ok(readRunning === t("localserver.running"), `when running the body status reads "${t("localserver.running")}"`);
}

section("对偶：默认 Tooltip（非 dismissible）逐字节不变");
{
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(<Tooltip label="plain label"><span>trigger</span></Tooltip>);
  });
  const span = host.querySelector<HTMLElement>(".tooltip-trigger")!;
  ok(span.getAttribute("role") === null && span.getAttribute("tabindex") === null && span.getAttribute("aria-expanded") === null, "default trigger has no button role / tabindex / aria-expanded");
  await act(async () => { span.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: null })); await sleep(220); });
  const plain = tooltip();
  ok(plain !== null && plain.classList.contains("tooltip--dismissible") === false, "default popover renders without the dismissible class");
  await act(async () => { span.dispatchEvent(pointerEvent()); });
  ok(tooltip() === null, "default trigger still hides on press (press-to-toggle is NOT the default)");
  await act(async () => { root.unmount(); });
  host.remove();
}

section("Tooltip dismissible 细节：移入不消失、无名称不抢 Tab 站点");
{
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(<Tooltip label="long help text" dismissible><span>inner</span></Tooltip>);
  });
  const span = host.querySelector<HTMLElement>(".tooltip-trigger")!;
  ok(span.getAttribute("role") === null && span.getAttribute("tabindex") === null, "dismissible without ariaLabel leaves the trigger a plain element (children own the tab stop)");
  // 悬停显示 → 移到提示上不消失。
  await act(async () => { span.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: null })); await sleep(220); });
  const card = tooltip();
  ok(card !== null && card.classList.contains("tooltip--dismissible") === true, "hover shows the dismissible card");
  await act(async () => { span.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: card ?? null })); });
  await act(async () => { card?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: span })); });
  await act(async () => { await sleep(300); });
  ok(tooltip() === card, "moving the pointer onto the card keeps it open (BREAK-IF-RED: hover-through gap closes it)");
  // 离开提示 → 延迟后收起。
  await act(async () => { card?.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: document.body })); });
  await act(async () => { await sleep(300); });
  ok(tooltip() === null, "leaving the card closes it after the grace delay");
  // 点击固定 → 离开不隐藏；点击外部收起。
  await act(async () => { span.dispatchEvent(pointerEvent()); });
  ok(tooltip() !== null, "press pins the card");
  await act(async () => { span.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: document.body })); });
  await act(async () => { await sleep(300); });
  ok(tooltip() !== null, "pinned card ignores pointer leave");
  await act(async () => { document.body.dispatchEvent(pointerEvent()); });
  ok(tooltip() === null, "pressing outside dismisses the pinned card");
  await act(async () => { root.unmount(); });
  host.remove();
}

if (pageRoot) {
  const cur = pageRoot;
  await act(async () => { cur.unmount(); });
  pageHost?.remove();
  pageRoot = null;
  pageHost = null;
}

process.stdout.write(`\ntl2563 local server progressive disclosure: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
