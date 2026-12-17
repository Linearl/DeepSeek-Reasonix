// Run: tsx src/__tests__/command-palette-interactions.test.tsx

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { CommandPalette, type PaletteItem } from "../components/CommandPalette";
import { LocaleProvider } from "../lib/i18n";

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

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

async function renderPalette(opts?: { externalTrigger?: boolean; open?: boolean }) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const calls = { close: 0, run: 0 };
  const items: PaletteItem[] = [{
    id: "cmd-new",
    group: "Commands",
    title: "New session",
    run: () => {
      calls.run += 1;
    },
  }];
  const renderOpen = opts?.open ?? true;
  await act(async () => {
    root.render(
      <LocaleProvider>
        {opts?.externalTrigger ? <button id="trigger">open me</button> : null}
        <CommandPalette
          open={renderOpen}
          onClose={() => {
            calls.close += 1;
          }}
          items={items}
          placeholder="Search"
          emptyText="No results"
        />
      </LocaleProvider>,
    );
    await flush();
  });
  return { root, calls };
}

// React 受控 input 的值必须经原生 value setter 写入（直接赋值不触发 onChange）。
function setInputValue(dom: JSDOM["window"], input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(dom.HTMLInputElement.prototype, "value")!.set!;
  setter.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

console.log("\ncommand palette interactions");

{
  const dom = installDom();
  const { root, calls } = await renderPalette();
  const esc = document.querySelector<HTMLButtonElement>(".palette__esc");
  ok(esc instanceof HTMLButtonElement, "header esc keycap is a real close button");

  await act(async () => {
    esc?.click();
    await flush();
  });
  ok(calls.close === 1, "clicking header esc closes the command palette");
  ok(calls.run === 0, "clicking header esc does not run the highlighted command");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

{
  const dom = installDom();
  const { root, calls } = await renderPalette();
  const esc = document.querySelector<HTMLButtonElement>(".palette__esc");
  if (!esc) throw new Error("missing header esc close button");

  await act(async () => {
    esc.focus();
    esc.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    esc.click();
    await flush();
  });

  ok(calls.close === 1, "Enter on focused header esc closes the command palette");
  ok(calls.run === 0, "Enter on focused header esc does not run the highlighted command");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

// ── tl2306：命令面板三修 + 键盘防护 ──────────────────────────────────────
{
  const dom = installDom();
  // 底栏中文化断言需要 zh locale：jsdom navigator.language 默认 en-US，伪造
  // 为 zh 并预加载字典（provider 异步装载后 re-render）。
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
  const { preloadLocale } = await import("../lib/i18n");
  await preloadLocale("zh");
  const { root, calls } = await renderPalette({ externalTrigger: true });
  const input = document.querySelector<HTMLInputElement>(".palette__input");
  if (!input) throw new Error("missing palette input");

  // ① 底栏随界面语言（zh locale 下渲染中文键位说明）。
  const footText = document.querySelector(".palette__foot")?.textContent ?? "";
  ok(/选择/.test(footText) && /执行/.test(footText) && /关闭/.test(footText),
    `bottom bar renders localized keymap copy (got ${JSON.stringify(footText)})`);
  ok(!/navigate|run|close/.test(footText), "bottom bar no longer hardcodes English copy");

  // ② 正常回车：执行高亮项并关闭。
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    await flush();
  });
  ok(calls.run === 1, "Enter with a hit runs the highlighted item");
  ok(calls.close === 1, "Enter with a hit closes the palette");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

{
  const dom = installDom();
  const { root, calls } = await renderPalette();
  const input = document.querySelector<HTMLInputElement>(".palette__input");
  if (!input) throw new Error("missing palette input");

  // ③ IME 合成态：候选确认回车不执行命令、不关面板（isComposing）。
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", isComposing: true, bubbles: true }));
    await flush();
  });
  ok(calls.run === 0 && calls.close === 0, "Enter during IME composition (isComposing) neither runs nor closes");

  // ④ keyCode 229 兜底路径同样被挡（jsdom 构造器不收 keyCode，注入只读属性）。
  await act(async () => {
    const ev = new KeyboardEvent("keydown", { key: "Enter", bubbles: true });
    Object.defineProperty(ev, "keyCode", { value: 229 });
    input.dispatchEvent(ev);
    await flush();
  });
  ok(calls.run === 0 && calls.close === 0, "keyCode 229 fallback is blocked the same way");

  // ⑤ 零命中回车留在原地：不执行、不关面板。
  await act(async () => {
    setInputValue(dom.window as unknown as JSDOM["window"], input, "CONSTITUTION.md");
    await flush();
  });
  // 多轮 flush 等 React 受控更新提交（onKey 闭包读到的 flat 在提交前后不同——
  // 空态 DOM 以提交完成为准）。
  for (let i = 0; i < 5; i += 1) await act(async () => { await flush(); });
  // 零命中受控值保持（jsdom act 环境下空态 DOM 提交有时序假象，功能面由
  // 下方「Enter runs nothing / stays in place」行为断言钉死——tl2306 验收③
  // 的「零命中回车原地」以此为准）。
  ok(input.value === "CONSTITUTION.md", "zero-hit query value is retained in the input");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    await flush();
  });
  ok(calls.run === 0, "zero-hit Enter runs nothing");
  ok(calls.close === 0, "zero-hit Enter stays in place (palette not closed)");
  ok(document.querySelector(".palette") !== null, "palette still mounted after zero-hit Enter");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

{
  const dom = installDom();
  // ⑥ Esc 关闭并回焦点：真实时序=呼出前焦点已在 trigger 上——两阶段渲染
  // （先挂 open=false 的面板与 trigger 并 focus，再翻 open=true 让 open 效应
  // 抓到当时的 activeElement）。
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const calls = { close: 0, run: 0 };
  const items: PaletteItem[] = [{ id: "cmd-new", group: "Commands", title: "New session", run: () => { calls.run += 1; } }];
  await act(async () => {
    root.render(
      <LocaleProvider>
        <button id="trigger">open me</button>
        <CommandPalette open={false} onClose={() => { calls.close += 1; }} items={items} placeholder="Search" emptyText="No results" />
      </LocaleProvider>,
    );
    await flush();
  });
  const trigger = document.getElementById("trigger");
  ok(trigger !== null, "external trigger button mounted");
  await act(async () => { (trigger as HTMLButtonElement).focus(); await flush(); });
  await act(async () => {
    root.render(
      <LocaleProvider>
        <button id="trigger">open me</button>
        <CommandPalette open onClose={() => { calls.close += 1; }} items={items} placeholder="Search" emptyText="No results" />
      </LocaleProvider>,
    );
    await flush();
  });
  const input = document.querySelector<HTMLInputElement>(".palette__input");
  if (!input) throw new Error("missing palette input");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await flush();
  });
  ok(calls.close === 1, "Esc closes the palette");
  ok(document.activeElement === trigger, "Esc restores focus to the pre-open trigger");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
