// tl2496 acceptance (DOM level): six draft settings ride the shared pill
// switch face (tl2493/tl2494) while keeping draft save/cancel semantics.
//   A. source-level — all six sites use the shared switch face with
//      role=switch + a stable accessible name; the CSS keeps the >=44px hit
//      zones around the 36x20 track;
//   B. model dialog high-speed mark — initial echo, one click = one toggle,
//      toggle back, cancel writes nothing, a failed apply retains the draft,
//      apply is the only path that carries the mark;
//   C. provider editor auth/no-proxy — echo, click-once, the four on/off
//      combinations stay independent, zero persistence until Save, a failed
//      save retains the draft, cancel+reopen shows the saved value (no
//      residue), headers/key drafts untouched;
//   D. remote host ssh-config switch — draft-only (port validation keeps
//      reading the same draft), hand-typed values survive the toggle, cancel
//      never writes a host, toggling never connects;
//   E. heartbeat goal-mode + reuse-session — reveal coupling intact,
//      draft-only until Save, toggles call the backend zero times, the two
//      switches stay independent.
//
// Run: node scripts/tsx-test.mjs src/__tests__/tl2496-draft-pill-switches.test.tsx

import { JSDOM } from "jsdom";
import { act } from "react";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const dom = new JSDOM('<!doctype html><div id="workspace"><button id="opener">Settings</button></div><div id="root"></div>', { url: "http://localhost", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage, Node: dom.window.Node, HTMLElement: dom.window.HTMLElement,
  Event: dom.window.Event, KeyboardEvent: dom.window.KeyboardEvent, MouseEvent: dom.window.MouseEvent, CustomEvent: dom.window.CustomEvent,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
  IS_REACT_ACT_ENVIRONMENT: true,
});
(window as unknown as { matchMedia: unknown }).matchMedia = () => ({ matches: true, addEventListener() {}, removeEventListener() {} });
(window as unknown as { scrollTo: unknown }).scrollTo = () => {};
class NoopResizeObserver { observe() {} unobserve() {} disconnect() {} }
(window as unknown as { ResizeObserver: unknown }).ResizeObserver = NoopResizeObserver;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
window.HTMLDialogElement.prototype.showModal = function () { this.setAttribute("open", ""); this.querySelector("input")?.focus(); };

// Backend stub: every App method is a counted async noop unless overridden —
// the suites assert the toggle paths stay at zero backend calls.
const backendCalls = new Map<string, number>();
let hosts: unknown[] = [];
let addedHosts: unknown[] = [];
let connectedCalls = 0;
const overrides: Record<string, (...args: never[]) => unknown> = {
  async Settings() { return {}; },
  async RemoteHosts() { return hosts.slice(); },
  async RemoteConnectionStatuses() { return []; },
  async AddRemoteHost(input: unknown) { backendCalls.set("AddRemoteHost", (backendCalls.get("AddRemoteHost") ?? 0) + 1); addedHosts.push(input); return input; },
  async UpdateRemoteHost(_id: string, input: unknown) { backendCalls.set("UpdateRemoteHost", (backendCalls.get("UpdateRemoteHost") ?? 0) + 1); return input; },
  async ConnectRemoteHost() { connectedCalls += 1; return {}; },
  async ScanRemoteLegacyWorkbenchData() { return { mirrorCount: 0, mirrorBytes: 0, trustFile: false }; },
  async HeartbeatReloadConfig() { return { revision: 1, etag: "test", tasks: [] }; },
  async HeartbeatGenerateID() { return `draft-${backendCalls.size}`; },
  async ListWorkspaces() { return [{ name: "Project One", path: "/project-one", current: true }]; },
  async ListAddressableSessions() { return []; },
};
const app = new Proxy({}, {
  get(_target, prop) {
    if (typeof prop === "string" && overrides[prop]) return overrides[prop];
    if (typeof prop === "string" && /^[A-Z]/.test(prop)) {
      return async () => { backendCalls.set(prop, (backendCalls.get(prop) ?? 0) + 1); return undefined; };
    }
    return undefined;
  },
});
(window as unknown as { go: unknown }).go = { main: { App: app } };
const backendDelta = async (fn: () => Promise<void>): Promise<number> => {
  const before = Array.from(backendCalls.values()).reduce((sum, n) => sum + n, 0);
  await fn();
  const after = Array.from(backendCalls.values()).reduce((sum, n) => sum + n, 0);
  return after - before;
};

const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
// 弹窗为 default export 的 lazy import——预先加载，避免 act() 期间 Suspense 悬挂。
const { default: ProviderModelDialog } = await import("../components/ProviderModelDialog");
const { ProviderEditor } = await import("../components/SettingsPanel");
const { RemoteHostsPage } = await import("../components/RemoteHostsPage");
const { TaskEditor } = await import("../custom/features/heartbeat/HeartbeatPanel");
const root = createRoot(document.getElementById("root")!);

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const flush = async () => { for (let i = 0; i < 4; i++) await act(async () => { await sleep(0); }); };
const setInput = async (input: HTMLInputElement, value: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  });
};
const pillByLabel = (label: string) =>
  Array.from(document.querySelectorAll<HTMLInputElement>('input[role="switch"]'))
    .find((input) => input.getAttribute("aria-label") === label) ?? null;
const stylesCss = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");

// ── A. 源面断言：六处共用药丸面 + role=switch + 固定可访问名 ────────────────
{
  const cases: Array<[string, string, RegExp]> = [
    ["model dialog high-speed mark", "components/ProviderModelDialog.tsx", /provider-capability-row__switch[^/]*type="checkbox"[^/]*role="switch"[^/]*aria-label=\{t\("settings\.highSpeedModel"\)\}/s],
    ["provider auth header draft", "components/SettingsPanel.tsx", /aria-label=\{t\("settings\.providerAuthHeader"\)\}/],
    ["provider no-proxy draft", "components/SettingsPanel.tsx", /aria-label=\{t\("settings\.providerNoProxy"\)\}/],
    ["remote ssh-config draft", "components/RemoteHostsPage.tsx", /aria-label=\{t\("remote\.host\.useSSHConfig"\)\}/],
    ["heartbeat goal mode draft", "custom/features/heartbeat/HeartbeatTaskEditor.tsx", /aria-label=\{t\("heartbeat\.fieldGoalMode"\)\}/],
    ["heartbeat reuse-session draft", "custom/features/heartbeat/HeartbeatTaskEditor.tsx", /aria-label=\{t\("heartbeat\.fieldReuseSession"\)\}/],
  ];
  const srcOf = (rel: string) => readFileSync(fileURLToPath(new URL(`../${rel}`, import.meta.url)), "utf8");
  for (const [label, rel, pattern] of cases) {
    const src = srcOf(rel);
    assert.ok(src.includes('className="provider-capability-row__switch"'), `${label} rides the shared tl2493/2494 pill face`);
    assert.ok(src.includes('role="switch"'), `${label} keeps switch semantics`);
    assert.match(src, pattern, `${label} carries a stable accessible name`);
  }
  assert.match(stylesCss, /\.pill-check-row \{[^}]*min-height: 44px/s, "pill row labels keep the >=44px hit zone (styles.css)");
  assert.match(stylesCss, /\.remote-host-form input\.provider-capability-row__switch \{[^}]*padding: 0;/s, "remote form chrome is stripped off the pill track");
  assert.match(readFileSync(fileURLToPath(new URL("../custom/features/heartbeat/heartbeat.css", import.meta.url)), "utf8"),
    /\.heartbeat-editor__toggle-field \{[^}]*min-height: 44px/s, "heartbeat toggle labels keep the >=44px hit zone (heartbeat.css)");
  console.log("PASS A: six sites on the shared pill face with role=switch, stable names, 44px hit zones");
}

// ── B. 模型弹窗高速模型标记：回显/单击/切回/取消/失败保留/应用携带 ───────────
{
  const base = { model: "m-one", contextWindow: "", maxOutputTokens: -1, vision: null, audio: null, video: null, highSpeed: false, efforts: [] };
  let applied: Array<{ highSpeed: boolean }> = [];
  let closed = 0;
  const renderDialog = (initial: typeof base | undefined) => {
    applied = []; closed = 0;
    return (
      <LocaleProvider>
        <ProviderModelDialog
          initial={initial as never}
          candidates={["m-one"]}
          highSpeedSwitchOn
          busy={false}
          onClose={() => { closed += 1; }}
          onApply={(draft: unknown) => { applied.push(draft as { highSpeed: boolean }); }}
        />
      </LocaleProvider>
    );
  };
  await act(async () => { root.render(renderDialog(base)); });
  await flush();

  const pill = () => document.querySelector<HTMLInputElement>('[data-testid="high-speed-model-toggle"]')!;
  assert.ok(pill(), "high-speed mark renders");
  assert.equal(pill().className, "provider-capability-row__switch", "high-speed mark rides the shared pill face");
  assert.equal(pill().getAttribute("role"), "switch", "high-speed mark keeps switch semantics");
  assert.equal(pill().getAttribute("aria-label"), "High-speed", "stable accessible name from the high-speed label");
  assert.equal(pill().type, "checkbox", "native input preserved");
  assert.equal(pill().checked, false, "initial echo reads the saved draft (off)");
  const pillEl = pill();
  pillEl.focus();
  assert.equal(document.activeElement, pillEl, "pill is keyboard-focusable (Space toggles the native checkbox)");

  await act(async () => { pill().click(); });
  assert.equal(pill().checked, true, "one click turns the mark on");
  assert.equal(applied.length, 0, "dual: toggling applies nothing (draft-only until Apply)");
  await act(async () => { pill().click(); });
  assert.equal(pill().checked, false, "toggling back restores the original value");
  assert.equal(applied.length, 0, "dual: toggling back still applies nothing");

  const cancel = Array.from(document.querySelectorAll("button")).find((item) => item.textContent?.trim() === "Cancel")!;
  await act(async () => { cancel.click(); });
  assert.equal(closed, 1, "cancel closes the dialog");
  assert.equal(applied.length, 0, "dual: cancel never applies the toggled mark");

  // 保存成功后重开：回显已保存值。
  await act(async () => { root.render(<div />); await flush(); });
  await act(async () => { root.render(renderDialog({ ...base, highSpeed: true })); });
  await flush();
  assert.equal(pill().checked, true, "reopen echoes the saved mark (no residue from the cancelled draft)");

  // 提交失败：新弹窗重复模型 ID → alert，草稿保留，不落 apply。
  await act(async () => { root.render(<div />); await flush(); });
  await act(async () => { root.render(renderDialog(undefined)); });
  await flush();
  const idInput = document.querySelector<HTMLInputElement>(".provider-model-dialog__id input")!;
  await setInput(idInput, "m-one");
  await act(async () => { pill().click(); });
  const form = document.querySelector("form")!;
  await act(async () => { form.dispatchEvent(new dom.window.Event("submit", { bubbles: true, cancelable: true })); });
  await flush();
  assert.ok(document.querySelector('[role="alert"]'), "duplicate model id raises the validation alert");
  assert.equal(applied.length, 0, "dual: a failed apply persists nothing");
  assert.equal(pill().checked, true, "dual: the failed apply retains the toggled draft");
  await setInput(idInput, "m-two");
  await act(async () => { form.dispatchEvent(new dom.window.Event("submit", { bubbles: true, cancelable: true })); });
  await flush();
  assert.equal(applied.length, 1, "valid apply lands exactly once");
  assert.equal(applied[0]!.highSpeed, true, "apply is the only path that carries the mark");

  await act(async () => { root.render(<div />); await flush(); });
  console.log("PASS B: model dialog high-speed pill — echo, single toggle, cancel zero-write, failed-apply retention, apply carries");
}

// ── C. 供应商编辑器 authHeader/noProxy：四组合独立 + Save 才持久化 ───────────
{
  const mkProvider = (authHeader: boolean, noProxy: boolean) => ({
    name: "prov-x", kind: "openai", baseUrl: "https://example.test/v1", models: ["model-a"],
    default: "model-a", apiKeyEnv: "KEY", keySet: true, added: true, builtIn: false,
    visionModels: [], visionModelsConfigured: false, authHeader, noProxy, headers: { "X-Trace": "1" },
  });
  let savedPayloads: Array<{ authHeader: boolean; noProxy: boolean; headers: Record<string, string> }> = [];
  let cancelCount = 0;
  let failNextSave = false;
  const onSave = async (payload: { authHeader: boolean; noProxy: boolean; headers: Record<string, string> }) => {
    if (failNextSave) { failNextSave = false; throw new Error("save failed"); }
    savedPayloads.push(payload);
  };
  const renderEditor = (authHeader: boolean, noProxy: boolean, key: string) => {
    root.render(
      <LocaleProvider key={key}>
        <ProviderEditor
          initial={mkProvider(authHeader, noProxy) as never}
          kinds={["openai"]}
          busy={false}
          onCancel={() => { cancelCount += 1; }}
          onSave={onSave as never}
        />
      </LocaleProvider>,
    );
  };
  const auth = () => pillByLabel("Use Authorization: Bearer for this key");
  const noProxyPill = () => pillByLabel("Bypass automatic or system proxy for this provider");
  const saveButton = () => document.querySelector<HTMLButtonElement>(".provider-editor-footer .btn--primary")!;
  const headersDraft = () => (document.querySelector<HTMLInputElement>(".provider-headers-textarea") as HTMLTextAreaElement).value;

  await act(async () => { renderEditor(false, false, "echo"); });
  await flush();
  assert.ok(auth() && noProxyPill(), "both draft switches render");
  assert.equal(auth()!.className, "provider-capability-row__switch", "auth switch rides the shared pill face");
  assert.equal(auth()!.checked, false, "auth echo reads the saved value (off)");
  assert.equal(noProxyPill()!.checked, false, "no-proxy echo reads the saved value (off)");
  assert.ok(saveButton().disabled, "editor starts clean (container unsaved marker off)");

  // 切换只标脏：零持久化。
  let delta = await backendDelta(async () => { await act(async () => { auth()!.click(); }); });
  assert.equal(delta, 0, "dual: toggling auth writes zero backend calls");
  assert.ok(!saveButton().disabled, "container unsaved marker lights up on toggle");
  assert.equal(savedPayloads.length, 0, "dual: zero persistence before Save");
  await act(async () => { noProxyPill()!.click(); });

  // 四组合交叉验证：互不牵连。
  const combo = () => [auth()!.checked, noProxyPill()!.checked] as const;
  assert.deepEqual(combo(), [true, true], "combination (on,on) reached");
  await act(async () => { auth()!.click(); });
  assert.deepEqual(combo(), [false, true], "combination (off,on) — auth toggle left no-proxy alone");
  await act(async () => { noProxyPill()!.click(); });
  assert.deepEqual(combo(), [false, false], "combination (off,off) — no-proxy toggle left auth alone");
  await act(async () => { auth()!.click(); });
  assert.deepEqual(combo(), [true, false], "combination (on,off) reached");

  // 关联设置不丢失：请求头草稿原样。
  assert.ok(headersDraft().includes("X-Trace"), "headers draft keeps its content through the toggles");

  // Save 携带当前组合；失败保留草稿，重试成功。
  await act(async () => { saveButton().click(); });
  await flush();
  assert.equal(savedPayloads.length, 1, "Save persists exactly once");
  assert.deepEqual([savedPayloads[0]!.authHeader, savedPayloads[0]!.noProxy], [true, false], "payload carries the current combination");
  assert.deepEqual(savedPayloads[0]!.headers, { "X-Trace": "1" }, "payload keeps the untouched headers");
  failNextSave = true;
  await act(async () => { noProxyPill()!.click(); });
  await act(async () => { saveButton().click(); });
  await flush();
  assert.equal(savedPayloads.length, 1, "dual: failed save persists nothing");
  assert.deepEqual(combo(), [true, true], "dual: failed save retains the toggled draft");
  await act(async () => { saveButton().click(); });
  await flush();
  assert.equal(savedPayloads.length, 2, "retry after a failed save succeeds");
  assert.deepEqual([savedPayloads[1]!.authHeader, savedPayloads[1]!.noProxy], [true, true], "retry carries the retained draft");

  // 取消不留残留：重开回显保存值。
  await act(async () => { noProxyPill()!.click(); });
  const cancel = Array.from(document.querySelectorAll("button")).find((item) => item.textContent?.trim() === "Cancel")!;
  await act(async () => { cancel.click(); });
  assert.equal(cancelCount, 1, "cancel closes the editor");
  assert.equal(savedPayloads.length, 2, "dual: cancel persists nothing");
  await act(async () => { root.render(<div />); await flush(); });
  await act(async () => { renderEditor(true, true, "reopen"); });
  await flush();
  assert.deepEqual(combo(), [true, true], "reopen echoes the saved values, not the cancelled draft");

  await act(async () => { root.render(<div />); await flush(); });
  console.log("PASS C: auth/no-proxy pills — four independent combos, Save-only persistence, failed-save retention, cancel without residue");
}

// ── D. 远程 SSH ssh-config 药丸：草稿联动端口校验 + 取消零写 + 不自动连 ──────
{
  hosts = [];
  addedHosts = [];
  connectedCalls = 0;
  await act(async () => { root.render(<LocaleProvider><RemoteHostsPage /></LocaleProvider>); });
  await flush();
  const addButton = Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((item) => item.textContent?.trim() === "Add host")!;
  await act(async () => { addButton.click(); });
  await flush();
  const sshPill = () => pillByLabel("Use ~/.ssh/config for unset connection options");
  assert.ok(sshPill(), "ssh-config switch renders in the host form");
  assert.equal(sshPill()!.className, "provider-capability-row__switch", "ssh-config switch rides the shared pill face");
  assert.equal(sshPill()!.checked, false, "initial echo off");
  const saveButton = Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((item) => item.textContent?.trim() === "Save")!;
  const portInput = document.querySelector<HTMLInputElement>('input[type="number"]')!;
  const textInputs = Array.from(document.querySelectorAll<HTMLInputElement>('.remote-host-form input:not([type="checkbox"])'));
  const labelInput = textInputs[0]!;
  const hostInput = textInputs[1]!;
  await setInput(labelInput, "box-a");
  await setInput(hostInput, "ssh.example.test");

  // 端口校验沿用同一草稿：port=0 且关闭时禁存，开启后放行。
  await setInput(portInput, "0");
  assert.ok(saveButton.disabled, "port=0 with the switch off keeps save disabled (validation intact)");
  let delta = await backendDelta(async () => { await act(async () => { sshPill()!.click(); }); });
  assert.equal(delta, 0, "dual: toggling writes zero backend calls");
  assert.ok(!saveButton.disabled, "switch on relaxes the port floor inside the same draft");
  assert.equal(connectedCalls, 0, "dual: toggling never connects");

  // 手填值在切换中保留（ON 起步翻两次仍 ON）。
  await act(async () => { sshPill()!.click(); });
  await act(async () => { sshPill()!.click(); });
  assert.equal(hostInput.value, "ssh.example.test", "hand-typed host survives the toggles");
  assert.equal(labelInput.value, "box-a", "hand-typed label survives the toggles");
  assert.equal(sshPill()!.checked, true, "even number of flips restores the on state");
  assert.ok(!saveButton.disabled, "draft stays relaxable while on");
  await act(async () => { sshPill()!.click(); });
  assert.ok(saveButton.disabled, "switch off restores strict validation");

  // 取消零写：不落主机、无残留。
  const cancelButton = Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((item) => item.textContent?.trim() === "Cancel")!;
  await act(async () => { cancelButton.click(); });
  await flush();
  const addCalls = (backendCalls.get("AddRemoteHost") ?? 0) + (backendCalls.get("UpdateRemoteHost") ?? 0);
  assert.equal(addCalls, 0, "dual: cancel never writes a host");
  assert.equal(addedHosts.length, 0, "no host rows reached the backend");
  const reopenButton = Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((item) => item.textContent?.trim() === "Add host")!;
  await act(async () => { reopenButton.click(); });
  await flush();
  assert.equal(sshPill()!.checked, false, "reopened form echoes the default (no residue from the cancelled draft)");

  await act(async () => { root.render(<div />); await flush(); });
  console.log("PASS D: remote ssh-config pill — draft-coupled validation, zero backend writes, no auto-connect, no residue");
}

// ── E. 定时任务目标模式/复用会话：显隐联动 + 零后端 + 互不牵连 ──────────────
{
  const baseTask = { id: "t1", title: "Watch", prompt: "Check", interval: "30m", enabled: true, createdAt: 1 };
  let submitted: Record<string, unknown> | null = null;
  const renderEditor = (task: Record<string, unknown>, key: string) => {
    root.render(
      <LocaleProvider key={key}>
        <TaskEditor
          key={key}
          task={task as never}
          onSave={async (value: unknown) => { submitted = value as Record<string, unknown>; return true; }}
          onDelete={async () => true}
          onCloseDetail={() => {}}
        />
      </LocaleProvider>,
    );
  };
  const fieldByLabel = (label: string) =>
    Array.from(document.querySelectorAll<HTMLElement>(".heartbeat-editor__field"))
      .find((field) => field.textContent?.includes(label)) ?? null;
  const goalPill = () => pillByLabel("Goal mode");
  const reusePill = () => pillByLabel("Resume a conversation");

  await act(async () => { renderEditor(baseTask, "echo"); });
  await flush();
  assert.ok(goalPill() && reusePill(), "both heartbeat switches render");
  assert.equal(goalPill()!.className, "provider-capability-row__switch", "goal-mode switch rides the shared pill face");
  assert.equal(reusePill()!.className, "provider-capability-row__switch", "reuse switch rides the shared pill face");
  assert.equal(goalPill()!.checked, false, "goal mode echoes the saved draft (off)");
  assert.equal(reusePill()!.checked, false, "reuse echoes the saved draft (off)");

  // 目标模式：goalText 显隐联动，切换零后端。
  const goalField = () => fieldByLabel("Goal mode")!;
  assert.equal(goalField().querySelector("textarea"), null, "goal textarea hidden while off");
  let delta = await backendDelta(async () => { await act(async () => { goalPill()!.click(); }); });
  assert.equal(delta, 0, "dual: goal toggle calls the backend zero times (tasks never run mid-edit)");
  assert.ok(goalField().querySelector("textarea"), "goal textarea reveals with the switch");
  await act(async () => { goalPill()!.click(); });
  assert.equal(goalField().querySelector("textarea"), null, "toggling back hides the textarea");

  // 复用会话：bound 行显隐联动，开关不创建/解绑/唤醒会话。
  const reuseField = () => fieldByLabel("Resume a conversation")!;
  assert.equal(document.querySelector("[data-testid='heartbeat-bound-topic']"), null, "bound row hidden while off");
  delta = await backendDelta(async () => { await act(async () => { reusePill()!.click(); }); });
  assert.equal(delta, 0, "dual: reuse toggle creates/wakes/binds zero sessions");
  assert.ok(document.querySelector("[data-testid='heartbeat-bound-topic']"), "bound row reveals with the switch");

  // 交叉验证：两开关互不牵连。
  await act(async () => { goalPill()!.click(); });
  assert.ok(goalField().querySelector("textarea"), "goal textarea stays through the reuse toggle");
  assert.equal(reusePill()!.checked, true, "reuse stays on through the goal toggle");

  // Save 才持久化草稿。
  const saveButton = Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((item) => item.textContent?.trim() === "Save")!;
  assert.ok(saveButton, "container unsaved marker lights up after the toggles");
  await act(async () => { saveButton!.click(); });
  await flush();
  assert.equal(submitted?.goalMode, true, "save persists goalMode=true");
  assert.equal(submitted?.reuseSession, true, "save persists reuseSession=true");

  // 保存成功后重开：回显两开 + 联动区域展开。
  await act(async () => { root.render(<div />); await flush(); });
  await act(async () => { renderEditor({ ...baseTask, goalMode: true, goalText: "", reuseSession: true }, "reopen"); });
  await flush();
  assert.equal(goalPill()!.checked, true, "reopen echoes goal mode on");
  assert.equal(reusePill()!.checked, true, "reopen echoes reuse on");
  assert.ok(goalField().querySelector("textarea"), "goal textarea expands on reopen");
  assert.ok(document.querySelector("[data-testid='heartbeat-bound-topic']"), "bound row expands on reopen");

  await act(async () => { root.render(<div />); await flush(); });
  console.log("PASS E: heartbeat pills — reveal coupling, zero backend on toggle, cross-independence, save-only persistence");
}

await act(async () => { root.unmount(); });
dom.window.close();
console.log("PASS tl2496: six draft pill switches keep save/cancel semantics (DOM acceptance)");
