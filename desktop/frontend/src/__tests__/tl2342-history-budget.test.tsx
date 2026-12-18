import { JSDOM } from "jsdom";
import { act } from "react";

import type { AppBindings } from "../lib/bridge";

const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
Object.assign(globalThis, { window: dom.window, document: dom.window.document, Node: dom.window.Node, Element: dom.window.Element, HTMLElement: dom.window.HTMLElement, HTMLInputElement: dom.window.HTMLInputElement });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const { StorageSettingsPage } = await import("../components/StorageSettingsPage");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("en");
let limit = 256;
let writes: number[] = [];
let failSave = false;
let ignoreSave = false;
let viewFields = true;
function setup() {
  writes = [];
  window.go = { main: { App: {
    StorageSettings: async () => ({ defaultWorkspace: "", statePath: "", cachePath: "", extensionsPath: "", ...(viewFields ? { historySearchMaxMb: limit, historySearchSizeBytes: 10485760, historySearchActiveMb: 128 } : {}) }),
    SetHistorySearchMaxMB: async (mb: number) => {
      writes.push(mb);
      if (failSave) throw new Error("write failed");
      if (!ignoreSave) limit = mb || 256;
    },
    ListRecoveryCopyGroups: async () => [], ListSessionVersionGroups: async () => [], ListRecoveryChains: async () => [],
  } as unknown as AppBindings } } as typeof window.go;
}
async function render() {
  const host = document.createElement("div"); document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => { root.render(<LocaleProvider><StorageSettingsPage /></LocaleProvider>); });
  return { host, root };
}
function assert(ok: boolean, message: string) { if (!ok) throw new Error(message); }
async function changeInput(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  await act(async () => { setter?.call(input, value); input.dispatchEvent(new dom.window.Event("input", { bubbles: true })); input.dispatchEvent(new dom.window.Event("change", { bubbles: true })); });
}

setup();
const page = await render();
const input = page.host.querySelector('input[aria-label="History full-text index disk limit"]') as HTMLInputElement;
const button = (text: string) => {
  const found = [...page.host.querySelectorAll("button")].find(b => b.textContent?.startsWith(text));
  if (!found) throw Error("button missing: " + text);
  return found;
};
const click = (text: string) => act(async () => { button(text).click(); });
assert(input?.value === "256", "initial value is loaded from storage settings");
assert(!!page.host.textContent?.includes("Index usage 10.0 MB"), "used bytes use the shared MB formatter");
for (const value of ["", "0", "-1", "1.5", "1048577", "1e3"]) {
  await changeInput(input, value);
  assert(button("Save").disabled && input.getAttribute("aria-invalid") === "true", "reject " + value);
  await click("Save");
}
assert(writes.length === 0, "invalid drafts must not be written");
await changeInput(input, "512");
await click("Save");
assert(writes[0] === 512 && limit === 512, "save writes the requested limit");
assert(!!page.host.textContent?.includes("Saved and verified"), "successful save reads back and reports success");
assert(!!page.host.textContent?.includes("Currently active limit 128 MB"), "saved limit is distinct from the live limit");

failSave = true;
await changeInput(input, "300");
await click("Save");
assert(!!page.host.textContent?.includes("Save or readback verification failed"), "failed write must not report success");
failSave = false;
ignoreSave = true;
await click("Save");
assert(!!page.host.textContent?.includes("Save or readback verification failed"), "stale readback must not report success");
ignoreSave = false;
await click("Restore default");
assert(writes.at(-1) === 0 && limit === 256 && input.value === "256", "reset uses zero and restores default");
viewFields = false;
await click("Restore default");
assert(!!page.host.textContent?.includes("Save or readback verification failed"), "missing readback cannot prove reset");
await act(async () => { page.root.unmount(); });
page.host.remove();

const legacy = await render();
assert(!legacy.host.textContent?.includes("History full-text index disk limit"), "older bindings must not show a fictitious limit");
await act(async () => { legacy.root.unmount(); });
console.log("tl2342 history budget interaction checks passed");
