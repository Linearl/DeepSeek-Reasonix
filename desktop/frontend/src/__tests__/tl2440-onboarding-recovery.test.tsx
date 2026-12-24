// Run: node scripts/tsx-test.mjs src/__tests__/tl2440-onboarding-recovery.test.tsx
// tl2440 首次接入失败可恢复 — 验收矩阵（onboarding 半边）：
//   ① 模拟连接成功/失败重试/快速关闭：校验中可见且防重复，失败后焦点回到
//      输入框且保留已输入内容，晚到结果不夺焦点、不触发 onComplete，跳过
//      不写密钥；
//   ② 首屏与失败后键盘均可到达"获取密钥"，模拟打开器核查目标 URL，参数
//      不含输入内容；
//   ③ 模拟 401/403/超时/含假密钥错误文本：反馈可操作（分类文案），界面
//      不泄露测试密钥、请求头或原始服务端异常；
//   ④ 反例钉：未知错误绝不渲染原始消息；locale 的 unknown 文案不得带
//      {msg} 插值；tagline/privacy 口号与内部实现说明必须退场。
// 桥接缝：app.ConnectKey 经 window.go.main.App 代理、openExternal 经
// window.runtime.BrowserOpenURL —— 两个 jsdom 全局即是官方测试缝。

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { JSDOM } from "jsdom";

import { OnboardingOverlay, classifyConnectError } from "../components/OnboardingOverlay";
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

const here = dirname(fileURLToPath(import.meta.url));
const frontendRoot = resolve(here, "..", "..");

// ── ④ 三语键集合互等 + 反例钉（源码级，无需 DOM）────────────────────
{
  const locales = ["en.ts", "zh.ts", "zh-TW.ts"].map((name) =>
    readFileSync(resolve(frontendRoot, "src", "locales", name), "utf8"),
  );
  const requiredKeys = [
    "onboarding.validateWhere",
    "onboarding.error.authFailed",
    "onboarding.error.forbidden",
    "onboarding.error.network",
    "onboarding.error.unknown",
    "onboarding.error.empty",
    "onboarding.getKey",
    "onboarding.skip",
    "onboarding.submit",
    "onboarding.validating",
  ];
  for (const key of requiredKeys) {
    for (const [index, source] of locales.entries()) {
      ok(source.includes(`"${key}"`), `locale[${index}] has ${key}`);
    }
  }
  // 反例钉 1：口号与内部实现说明退场，三语都不再携带。
  for (const key of ["onboarding.tagline", "onboarding.privacy", "onboarding.error.invalid"]) {
    for (const [index, source] of locales.entries()) {
      ok(!source.includes(`"${key}"`), `locale[${index}] retired ${key}`);
    }
  }
  // 反例钉 2：unknown 文案禁止 {msg} 插值——插值回来=原始错误重新上屏。
  for (const [index, source] of locales.entries()) {
    const line = source.split("\n").find((l) => l.includes('"onboarding.error.unknown"')) ?? "";
    ok(line.length > 0 && !line.includes("{msg}"), `locale[${index}] onboarding.error.unknown has no {msg} interpolation`);
  }
  // 组件源码不再渲染 tagline/privacy/原始 msg。
  const overlaySrc = readFileSync(resolve(frontendRoot, "src", "components", "OnboardingOverlay.tsx"), "utf8");
  ok(!overlaySrc.includes("onboarding.tagline"), "overlay source drops tagline");
  ok(!overlaySrc.includes("onboarding.privacy"), "overlay source drops privacy note");
  ok(overlaySrc.includes("onboarding.validateWhere"), "overlay source discloses where validation goes");
  ok(!/setError\(\s*(msg|message)/.test(overlaySrc), "overlay never renders the raw error message");
}

// ── 分类器单元（401→认证 / 403→无权 / 网络→超时 / 其余→未知）────────
{
  ok(classifyConnectError('validate: balance: status 401: {"error"}') === "auth", "401 maps to auth");
  ok(classifyConnectError("Authentication Fails for api key") === "auth", "Authentication text maps to auth");
  ok(classifyConnectError("validate: balance: status 403: forbidden") === "forbidden", "403 maps to forbidden");
  ok(classifyConnectError('validate: balance: Get "https://api": context deadline exceeded') === "network", "deadline maps to network");
  ok(classifyConnectError("dial tcp: connection refused") === "network", "dial maps to network");
  ok(classifyConnectError("validate: balance: decode: unexpected token") === "unknown", "decode error maps to unknown");
  ok(classifyConnectError("") === "unknown", "empty maps to unknown");
}

// ── DOM 装载（每个用例独立 JSDOM，隔离 window.go / window.runtime）──
type ConnectImpl = (apiKey: string) => Promise<string>;

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", {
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
  globalThis.HTMLInputElement = dom.window.HTMLInputElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  return dom;
}

type Harness = {
  dom: JSDOM;
  root: Root;
  connectCalls: string[];
  connect: (impl: ConnectImpl) => void;
  openedUrls: string[];
  completed: number;
  skipped: number;
  choseProvider: number;
  setKey: (value: string) => Promise<void>;
  submit: () => Promise<void>;
  flush: (ms?: number) => Promise<void>;
  cleanup: () => Promise<void>;
};

async function mount(dom: JSDOM): Promise<Harness> {
  const connectCalls: string[] = [];
  const openedUrls: string[] = [];
  const counters = { completed: 0, skipped: 0, choseProvider: 0 };
  let connectImpl: ConnectImpl = async () => "ok";
  (dom.window as unknown as { go: unknown }).go = {
    main: {
      App: {
        ConnectKey: (apiKey: string) => {
          connectCalls.push(apiKey);
          return connectImpl(apiKey);
        },
      },
    },
  };
  (dom.window as unknown as { runtime: unknown }).runtime = {
    BrowserOpenURL: (url: string) => {
      openedUrls.push(url);
    },
  };

  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <OnboardingOverlay
          onComplete={() => {
            counters.completed += 1;
          }}
          onChooseProvider={() => {
            counters.choseProvider += 1;
          }}
          onSkip={() => {
            counters.skipped += 1;
          }}
        />
      </LocaleProvider>,
    );
    await new Promise((r) => setTimeout(r, 0));
  });

  const input = () => document.getElementById("onboarding-key") as HTMLInputElement;
  const setKey = async (value: string) => {
    await act(async () => {
      // React 受控输入必须走原型 value setter，否则 value tracker 视为无变化。
      const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!;
      setter.call(input(), value);
      input().dispatchEvent(new dom.window.Event("input", { bubbles: true }));
      await new Promise((r) => setTimeout(r, 0));
    });
  };
  const submit = async () => {
    const btn = document.querySelector(".onboarding__submit") as HTMLButtonElement;
    await act(async () => {
      btn.click();
      await new Promise((r) => setTimeout(r, 0));
    });
  };
  const flush = (ms = 0) => new Promise((r) => setTimeout(r, ms));
  const cleanup = async () => {
    await act(async () => {
      root.unmount();
    });
    dom.window.close();
  };
  return {
    dom,
    root,
    connectCalls,
    connect: (impl) => {
      connectImpl = impl;
    },
    openedUrls,
    get completed() {
      return counters.completed;
    },
    get skipped() {
      return counters.skipped;
    },
    get choseProvider() {
      return counters.choseProvider;
    },
    setKey,
    submit,
    flush,
    cleanup,
  };
}

const FAKE_KEY = "sk-test-LEAK1234567890";
const LEAKY_401 =
  'validate: balance: status 401: {"error":{"content":"Authentication Fails, Your api key: ' + FAKE_KEY + ' is invalid"}}';
const LEAKY_403 = 'validate: balance: status 403: {"error":{"content":"Insufficient Balance",' + FAKE_KEY + '}}';
const TIMEOUT_ERR = 'validate: balance: Get "https://api.deepseek.com/balance": context deadline exceeded (timeout)';
const UNKNOWN_ERR = "validate: balance: decode: unexpected token " + FAKE_KEY;

console.log("\ntl2440 onboarding recovery");

// ① 跳过不写密钥：onSkip 走 dismiss 通道，ConnectKey 零调用。
{
  const h = await mount(installDom());
  await h.setKey(FAKE_KEY);
  const skip = document.querySelector(".onboarding__skip") as HTMLButtonElement;
  await act(async () => {
    skip.click();
    await h.flush();
  });
  ok(h.connectCalls.length === 0, "skip writes no key (ConnectKey never called)");
  ok(h.skipped === 1, "skip notifies onSkip once");
  await h.cleanup();
}

// ① 校验中可见且防重复；成功恰好完成一次。
{
  const h = await mount(installDom());
  let resolveConnect: (() => void) | null = null;
  h.connect(
    () =>
      new Promise<string>((resolve) => {
        resolveConnect = resolve as () => void;
      }),
  );
  await h.setKey(FAKE_KEY);
  await h.submit();
  const submitBtn = document.querySelector(".onboarding__submit") as HTMLButtonElement;
  ok(submitBtn.disabled, "submit disabled while validating");
  ok(document.querySelector(".onboarding__spinner") !== null, "validating spinner visible");
  ok(submitBtn.textContent?.includes("Validating"), "validating label visible");
  // 校验中跳过/其他提供方入口被禁用，防重复触发。
  const skipBtn = document.querySelector(".onboarding__skip") as HTMLButtonElement;
  const providerBtn = document.querySelector(".onboarding__provider") as HTMLButtonElement;
  ok(skipBtn.disabled && providerBtn.disabled, "skip and provider disabled while validating");
  // Enter 再按一次不产生第二次调用。
  const input = document.getElementById("onboarding-key") as HTMLInputElement;
  await act(async () => {
    input.dispatchEvent(new h.dom.window.KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    await h.flush();
  });
  ok(h.connectCalls.length === 1, "repeat Enter during validation does not re-submit");
  await act(async () => {
    resolveConnect?.();
    await h.flush();
  });
  ok(h.completed === 1, "success completes exactly once");
  ok(h.connectCalls[0] === FAKE_KEY, "submit forwards the typed key once");
  await h.cleanup();
}

// ① 快速关闭（校验挂起时卸载）：晚到结果不夺焦点、不再触发 onComplete/onSkip。
{
  const h = await mount(installDom());
  let resolveConnect: (() => void) | null = null;
  h.connect(
    () =>
      new Promise<string>((resolve) => {
        resolveConnect = resolve as () => void;
      }),
  );
  await h.setKey(FAKE_KEY);
  await h.submit();
  await act(async () => {
    h.root.unmount(); // 模拟快速关闭
    await h.flush();
  });
  await act(async () => {
    resolveConnect?.(); // 晚到的成功结果
    await h.flush();
  });
  ok(h.completed === 0, "late success after close does not complete");
  ok(document.activeElement === document.body, "late result does not steal focus");
  h.dom.window.close();
}

// ③ 四类失败：分类文案可操作、不泄露假密钥/原始服务端异常；输入保留且焦点回输入框。
for (const [label, errMsg, mustContain, mustNotContain] of [
  ["401 auth failure", LEAKY_401, "Authentication failed", FAKE_KEY],
  ["403 forbidden", LEAKY_403, "billing", FAKE_KEY],
  ["network timeout", TIMEOUT_ERR, "timed out", "context deadline"],
  ["unknown error", UNKNOWN_ERR, "Couldn't connect", "decode"],
] as const) {
  const h = await mount(installDom());
  h.connect(async () => {
    throw new Error(errMsg);
  });
  await h.setKey(FAKE_KEY);
  await h.submit();
  const alert = document.querySelector(".onboarding__error") as HTMLElement | null;
  ok(alert !== null, `${label}: error alert rendered`);
  const text = alert?.textContent ?? "";
  ok(text.includes(mustContain), `${label}: actionable classified copy shown (got: ${text.slice(0, 60)})`);
  ok(!text.includes(mustNotContain), `${label}: sensitive/raw text withheld from UI`);
  ok(!document.getElementById("root")!.innerHTML.includes(FAKE_KEY), `${label}: fake key never appears in DOM`);
  const input = document.getElementById("onboarding-key") as HTMLInputElement;
  ok(input.value === FAKE_KEY, `${label}: typed key preserved for re-editing`);
  ok(document.activeElement === input, `${label}: focus returns to the key input`);
  ok(!(input as HTMLInputElement & { disabled: boolean }).disabled, `${label}: input re-enabled for editing`);
  // 失败重试：按钮恢复可用，再按一次会再次调用。
  const submitBtn = document.querySelector(".onboarding__submit") as HTMLButtonElement;
  ok(!submitBtn.disabled, `${label}: retry available after failure`);
  h.connect(async () => "ok");
  await h.submit();
  ok(h.connectCalls.length === 2, `${label}: retry resubmits`);
  ok(h.completed === 1, `${label}: retry success completes`);
  await h.cleanup();
}

// ② 获取密钥帮助入口：键盘可达、模拟打开器目标精确、参数不含输入内容。
{
  const h = await mount(installDom());
  await h.setKey(FAKE_KEY);
  const link = document.querySelector(".onboarding__link") as HTMLButtonElement;
  ok(link !== null && !link.disabled, "get-key help link reachable in DOM");
  ok(link.tabIndex === 0, "get-key link is keyboard-focusable");
  await act(async () => {
    link.click();
    await h.flush();
  });
  ok(h.openedUrls.length === 1 && h.openedUrls[0] === "https://platform.deepseek.com/api_keys", "opener target is exact keys page");
  ok(!h.openedUrls[0].includes(FAKE_KEY), "opener URL carries no key material");
  await h.cleanup();
}

// ① 首屏：校验去向说明在输入前可见（输入前说清校验发往何处）。
{
  const h = await mount(installDom());
  const html = document.getElementById("root")!.innerHTML;
  ok(html.includes("sent to the DeepSeek service"), "validation destination disclosed up front");
  ok(!html.includes("recommended"), "no slogan on the first screen");
  await h.cleanup();
}

process.stdout.write(`\ntl2440 onboarding: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
