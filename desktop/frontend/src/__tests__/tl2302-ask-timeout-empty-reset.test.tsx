// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2302-ask-timeout-empty-reset.test.tsx
//
// tl2303（并入 tl2302 合批②）：实验室 ask 超时留空/0 语义修复。
// 旧行为：留空/0 前端 Number()=0 直传共享桥，后端 `seconds != 0` 才写入——
// 0=跳过写入，旧值（如 60s）继续生效，与提示「留空/0 用默认 15 秒」不符。
// 修复：留空/0/非法值前端显式翻译成保存 15（兑现提示）；「恢复默认」成为
// 明确动作（显式保存 15 并同步框内显示）；共享桥 0=跳过约定不动。
// harness 骨架沿 tl1179（SettingsPanel + window.go.main.App Proxy 打桩）。

import * as React from "react"; // tsconfig exclude 了 __tests__，tsx 对本文件走 classic JSX——必须显式绑定 React
// tsc(tsconfig.test.json, react-jsx) 视 import 为未用（TS6133）——显式引用消除。
void React;
import { registerHooks } from "node:module";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// SettingsPanel import 图带 vite 资源约定（.css / ?raw yaml / ?url），tsx-runner
// 不认——resolve 层就地内联（tl1179 同款）。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css")) {
      return { url: "data:text/javascript,export default {};", shortCircuit: true };
    }
    if (specifier.endsWith("?raw")) {
      const resolved = nextResolve(specifier.slice(0, -"?raw".length), context);
      const text = readFileSync(fileURLToPath(resolved.url), "utf8");
      return { url: `data:text/javascript,export default ${encodeURIComponent(JSON.stringify(text))};`, shortCircuit: true };
    }
    if (specifier.endsWith("?url")) {
      const resolved = nextResolve(specifier.slice(0, -"?url".length), context);
      return { url: `data:text/javascript,export default ${encodeURIComponent(JSON.stringify(resolved.url))};`, shortCircuit: true };
    }
    return nextResolve(specifier, context);
  },
});

import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  Event: dom.window.Event,
  CustomEvent: dom.window.CustomEvent,
  localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

// ── bridge 打桩：ask 超时族 setter 记录调用并写回 fixture（与真后端「写盘后
// Settings 读盘」同构）。60 秒旧值场景=tl2303 验收①「从 60 秒走留空/0」。──
type Fixture = Record<string, unknown>;
const fixture: Fixture = {
  experimentalAutopilotAskTimeout: true,
  autopilotAskWaitSeconds: 60,
  desktopLanguage: "zh",
};
const askTimeoutCalls: Array<{ enabled: boolean; seconds: number }> = [];
const clone = (v: Fixture): Fixture => JSON.parse(JSON.stringify(v)) as Fixture;
Object.assign(dom.window, {
  go: {
    main: {
      App: new Proxy({
        Settings: async () => clone(fixture),
        SetDesktopAutopilotAskTimeout: async (enabled: boolean, seconds: number) => {
          askTimeoutCalls.push({ enabled, seconds });
          fixture.experimentalAutopilotAskTimeout = enabled;
          // 后端语义原样：enabled && seconds != 0 才写秒数（0=跳过约定不动）。
          if (enabled && seconds !== 0) fixture.autopilotAskWaitSeconds = seconds;
        },
        GetModelSettingsApplication: async () => ({ application: "current" as const }),
        DesktopStartupSettings: async () => clone(fixture),
        ListAddressableSessions: async () => [],
      }, {
        get(target, prop: string) {
          if (prop in target) return (target as Record<string, unknown>)[prop];
          return async () => null;
        },
      }),
    },
  },
});

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { SettingsPanel } = await import("../components/SettingsPanel");
await import("../components/ExperimentalLabSection");
const { en } = await import("../locales/en");

const root = createRoot(document.getElementById("root")!);
const renderPanel = () => act(async () => {
  root.render(
    <LocaleProvider>
      <SettingsPanel
        initialTab="experimental"
        desktopPlatform="windows"
        onClose={() => {}}
        onChanged={() => {}}
        onUseSubagent={() => {}}
      />
    </LocaleProvider>,
  );
});
const settle = async (rounds = 30) => {
  for (let i = 0; i < rounds; i += 1) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const flushQueue = async () => { for (let i = 0; i < 40; i += 1) await Promise.resolve(); };

await renderPanel();
await settle();

console.log("\ntl2303 ask timeout empty/0 semantics");

// 进实验室 rail，展开分组并选中 autopilot 卡。
const groupToggles = Array.from(document.querySelectorAll<HTMLButtonElement>("button.experimental-lab__group-toggle"));
for (const btn of groupToggles) await act(async () => { btn.click(); });
const entryBtn = document.getElementById("lab-entry-autopilot") as HTMLButtonElement | null;
ok(entryBtn != null, "autopilot entry exists in lab rail");
if (entryBtn) await act(async () => { entryBtn.click(); });
await settle(4);

const askInput = () =>
  document.querySelector<HTMLInputElement>(`input[aria-label="${en["settings.autopilotAskWaitSeconds"]}"]`);
ok(askInput() != null, "ask-wait-seconds input rendered");
ok(askInput()?.value === "60", `old value 60 rendered on open (got ${askInput()?.value})`);

// React onBlur 走 focusout 委托——jsdom 下须走原生 focus()/blur() 链才会触发
// （dispatchEvent(new Event("blur")) 不产生 focusout，apply 不发）。
const blurInput = async () => {
  const input = askInput()!;
  await act(async () => {
    input.focus();
    input.value = String(rawDraft);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    input.blur();
  });
};
let rawDraft = "";

const resetBtn = () =>
  Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === en["settings.autopilotAskWaitSecondsReset"]);
ok(resetBtn() != null, "「恢复默认」button rendered as an explicit action");

// ── ① 留空兑现提示：60 → 清空 → blur → 显式保存 15（红态=传 0 被后端跳过）──
rawDraft = "";
await blurInput();
await flushQueue();
await settle(4);
ok(askTimeoutCalls.length >= 1 && askTimeoutCalls[askTimeoutCalls.length - 1].seconds === 15,
  `empty blur EXPLICITLY saves 15 (got ${JSON.stringify(askTimeoutCalls.at(-1))})`);
ok(fixture.autopilotAskWaitSeconds === 15, "config-on-disk analogue now 15 (hint「用默认 15 秒」兑现)");

// ── ② 0 兑现提示：15 → 输 0 → blur → 保存 15 ──
rawDraft = "0";
await blurInput();
await flushQueue();
await settle(4);
ok(askTimeoutCalls.at(-1)?.seconds === 15, `blur with 0 saves 15 (got ${JSON.stringify(askTimeoutCalls.at(-1))})`);

// ── ③ 恢复默认：框显 15 且显式保存 15 ──
await act(async () => {
  const input = askInput()!;
  input.value = "60";
  input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
});
await act(async () => { resetBtn()!.click(); });
await flushQueue();
await settle(4);
ok(askInput()?.value === "15", `reset button refreshes the input display to 15 (got ${askInput()?.value})`);
ok(askTimeoutCalls.at(-1)?.seconds === 15 && askTimeoutCalls.at(-1)?.enabled === true,
  `reset button EXPLICITLY saves enabled=true seconds=15 (got ${JSON.stringify(askTimeoutCalls.at(-1))})`);
ok(fixture.autopilotAskWaitSeconds === 15, "reset persisted 15 to config analogue");

// ── ④ 合法值照传：30 原样保存 ──
rawDraft = "30";
await blurInput();
await flushQueue();
await settle(4);
ok(askTimeoutCalls.at(-1)?.seconds === 30, `valid value 30 passes through (got ${JSON.stringify(askTimeoutCalls.at(-1))})`);

// ── ⑤ 区分开关关闭上限与开启秒数：关开关不动秒数 ──
// 「关」按钮全 pane 多处同名——定位锁在 ask 秒数输入框所在 field 的前一个
// field（ask 超时开/关分段）内。
const askField = askInput()!.closest(".settings-field") as HTMLElement;
const timeoutField = askField.previousElementSibling as HTMLElement;
const offBtn = Array.from(timeoutField.querySelectorAll<HTMLButtonElement>("button.set-seg__btn"))
  .find((b) => b.textContent === en["settings.autopilotAskTimeout.off"]);
ok(offBtn != null, "ask-timeout off segment rendered");
const secondsBeforeOff = fixture.autopilotAskWaitSeconds;
await act(async () => { offBtn!.click(); });
await flushQueue();
await settle(4);
ok(askTimeoutCalls.at(-1)?.enabled === false, "turning the toggle off records enabled=false");
ok(fixture.autopilotAskWaitSeconds === secondsBeforeOff, "toggle-off does NOT touch the seconds value (per-tab wait cap distinction)");
ok((resetBtn()?.disabled ?? true) === true, "reset button disabled while the toggle is off");

root.unmount();
process.stdout.write(`\ntl2302-ask-timeout: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
