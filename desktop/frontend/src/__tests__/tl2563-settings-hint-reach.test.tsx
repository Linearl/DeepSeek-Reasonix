// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2563-settings-hint-reach.test.tsx
//
// tl2563 二期回归：设置行提示通道补可达 + 实验室两条纯说明收进信息按钮。
// 任务书点名的反例各自必须「破坏即红」：
//   ① 仅 hover 可用（触屏/鼠标按下必须能固定全文卡，移进卡片不消失）
//   ② 同名「说明」无法区分（实验室两条信息按钮必须有可区分的可访问名称）
//   ③ 帮助失联（长说明键全文必须仍可达——收进信息按钮且零丢失）
//   ④ 新增入口/新增 Tab 站点（通道级 dismissible 不得给提示行加按钮角色或 tabindex）
// 外加对偶：Tooltip 默认挂点仍逐字节不变（dismissible 默认 false）。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";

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

console.log("\ntl2563 settings hint reachability (second slice)");

// ── 源码钉 ──────────────────────────────────────────────────────────────────
const formSource = readFileSync(new URL("../components/SettingsForm.tsx", import.meta.url), "utf8");
const tooltipSource = readFileSync(new URL("../components/Tooltip.tsx", import.meta.url), "utf8");
const labSource = readFileSync(new URL("../components/ExperimentalLabSection.tsx", import.meta.url), "utf8");

section("① 通道级补可达：SettingsHint 统一开启 dismissible");
{
  const hintFn = formSource.slice(formSource.indexOf("function SettingsHint"), formSource.indexOf("tl2563：标题旁的"));
  ok(
    /<Tooltip[^>]*dismissible/.test(hintFn),
    "SettingsHint opts into dismissible (BREAK-IF-RED: the press-to-hide channel is back for every settings hint)",
  );
  ok(
    hintFn.includes("<Tooltip") && !/ariaLabel/.test(hintFn),
    "SettingsHint passes no ariaLabel — the hint line stays a plain element (no new tab stop per row)",
  );
  ok(
    /dismissible = false,/.test(tooltipSource),
    "Tooltip's own default stays dismissible=false (the other call sites keep their byte-for-byte behavior)",
  );
  ok(
    tooltipSource.includes("onPointerDownCapture: dismissible ? togglePin : hide"),
    "press-to-hide stays the default trigger behaviour outside the opted-in channel",
  );
}

section("② 实验室两条纯说明收进信息按钮（源码钉）");
{
  const infoButtons = labSource.match(/<SettingsInfoButton[\s\S]*?<\/SettingsInfoButton>/g) ?? [];
  ok(infoButtons.length === 2, `exactly two info buttons in the lab section (workflow panel + templates; got ${infoButtons.length})`);
  // 长说明只经信息按钮进入页面：行内常显段落不得再整段渲染。
  const longKeys = ['t("settings.workflowPanelHint")', 't("settings.workflowTemplatesHint")'];
  for (const key of longKeys) {
    const at = labSource.indexOf(key);
    const inside = infoButtons.some((jsx) => jsx.includes(key));
    ok(at >= 0 && inside && labSource.indexOf(key, at + 1) === -1, `${key} appears once and only inside an info button`);
  }
  const shortKeys = ['t("settings.workflowPanelHintShort")', 't("settings.workflowTemplatesHintShort")'];
  for (const key of shortKeys) {
    const at = labSource.indexOf(key);
    ok(at >= 0 && !infoButtons.some((jsx) => jsx.includes(key)), `${key} renders always-visible outside the info buttons`);
  }
  // 可访问名称逐条不同（反例②：同名「说明」无法区分）。
  ok(
    labSource.includes('name={t("settings.workflowPanelInfoName")}') && labSource.includes('name={t("settings.workflowTemplatesInfoName")}') &&
      labSource.indexOf('workflowPanelInfoName') !== labSource.indexOf('workflowTemplatesInfoName'),
    "the two info buttons carry distinct accessible names",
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

// react/react-dom MUST be imported after the JSDOM globals are installed.
const [{ createRoot }, { SettingsField }, { t, tFor, LocaleProvider, preloadLocale }, { act }] = await Promise.all([
  import("react-dom/client"),
  import("../components/SettingsForm"),
  import("../lib/i18n"),
  import("react"),
]);

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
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
let root: Root | null = null;
let host: HTMLDivElement | null = null;
async function mountField(hintKey: "settings.workflowPanelHint" | "settings.cacheTuningHint") {
  if (root) {
    const prev = root;
    const prevHost = host;
    root = null;
    host = null;
    await act(async () => { prev.unmount(); });
    prevHost?.remove();
  }
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(
      <LocaleProvider>
        <SettingsField label={t("settings.workflowPanel")} hint={t(hintKey)}>
          <button type="button">{t("settings.workflowPanel.on")}</button>
        </SettingsField>
      </LocaleProvider>,
    );
    await sleep(20);
  });
  await settle();
}
const q = <T extends Element = HTMLElement>(selector: string) => document.querySelector<T>(selector);
const hintLine = () => q<HTMLElement>(".settings-field__hint-line");
const tooltipCard = () => q<HTMLElement>('[role="tooltip"]');

for (const locale of ["zh", "zh-TW", "en"] as const) await preloadLocale(locale);

section("三语：新键齐全且不是键名回退");
{
  const newKeys = [
    "settings.workflowPanelInfoName",
    "settings.workflowPanelHintShort",
    "settings.workflowTemplatesInfoName",
    "settings.workflowTemplatesHintShort",
  ] as const;
  for (const locale of ["zh", "zh-TW", "en"] as const) {
    const tt = tFor(locale);
    for (const key of newKeys) {
      const value = tt(key);
      ok(value !== key && value.length > 0, `${locale}: ${key} resolves to real copy`);
    }
  }
  const detailLong = t("settings.workflowPanelHint");
  ok(detailLong.length > 150, `sanity: the full hint resolved to prose (${detailLong.length} chars), not its key name`);
}

section("③ 触屏/鼠标按下固定全文卡（反例①：仅 hover 可用）");
{
  await mountField("settings.cacheTuningHint");
  const long = t("settings.cacheTuningHint");

  ok(hintLine() !== null, "the hint line renders");
  ok(hintLine()?.textContent === long, "the full hint text lives in the DOM even while collapsed (truncation is visual-only, screen readers get it all)");
  ok(tooltipCard() === null, "no popover before any interaction");

  const trigger = hintLine()!.parentElement!;
  ok(
    trigger.getAttribute("role") !== "button" && trigger.getAttribute("tabindex") === null && trigger.getAttribute("aria-expanded") === null,
    "the hint trigger stays a plain element (no button role, no tabindex, no aria-expanded)",
  );

  // 触屏按下 → 固定展开（不再「按下即隐藏」）。
  await act(async () => {
    hintLine()!.dispatchEvent(pointerEvent());
    await sleep(10);
  });
  let card = tooltipCard();
  ok(card !== null, "a touch press pins the full-text card open");
  ok(card?.textContent === long, "the pinned card carries the complete hint text");

  // 再按一次 → 收起。
  await act(async () => {
    hintLine()!.dispatchEvent(pointerEvent());
    await sleep(10);
  });
  ok(tooltipCard() === null, "pressing again collapses the pinned card");

  // 固定后移进卡片不消失（悬停跨间隙宽限；React 以 mouseout/mouseover 映射 leave/enter）。
  await act(async () => {
    hintLine()!.dispatchEvent(pointerEvent());
    await sleep(10);
  });
  card = tooltipCard();
  ok(card !== null, "re-pinned for the hover-through check");
  await act(async () => {
    hintLine()!.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: card ?? null }));
  });
  await act(async () => {
    card?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: hintLine() }));
    await sleep(300);
  });
  ok(tooltipCard() !== null, "moving the pointer onto the card keeps it open (BREAK-IF-RED: hover-through gap closes it)");

  // 固定态下按提示之外的地方 → 收起。
  await act(async () => {
    document.body.dispatchEvent(pointerEvent());
    await sleep(10);
  });
  ok(tooltipCard() === null, "pressing outside dismisses the pinned card");
}

await act(async () => { root?.unmount(); });
root = null;

console.log(`\ntl2563 settings hint reachability: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
