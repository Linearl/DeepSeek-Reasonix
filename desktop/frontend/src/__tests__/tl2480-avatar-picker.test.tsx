// Run: node scripts/tsx-test.mjs src/__tests__/tl2480-avatar-picker.test.tsx
// tl2480 头像预设选择弹窗（AvatarPickerDialog）单测：
//   - 结构：portal 弹窗 + 标题 + 网格 ≥8 内置预设 + 底部「添加自定义头像」入口；
//   - 点选即生效并持久化：点预设 → store/localStorage 同步 → 重开仍选中；
//   - 自定义二级入口：选图 → 96px PNG 规一化 → 入库 → 网格出现可复选；
//   - 降级对偶（破坏即红）：预设库空不崩、坏图/缺资源回落 initials；
//   - 失败面：不可读图片/存储失败 role=alert 不静默、不误关弹窗。
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { AvatarPickerDialog } = await import("../components/AvatarPickerDialog");
const { AVATAR_PRESETS } = await import("../lib/avatarPresets");
const { CHANNEL_AVATAR_CUSTOM_KEY, readChannelAvatars, readCustomAvatarLibrary } = await import("../lib/channelAvatars");
const { useChannelAvatarsStore } = await import("../store/channelAvatars");

let passed = 0;
function ok(cond: boolean, label: string) {
  if (!cond) {
    process.stderr.write(`FAIL ${label}\n`);
    process.exitCode = 1;
    return;
  }
  passed += 1;
  process.stdout.write(`  PASS  ${label}\n`);
}

type PickerProps = {
  presets?: readonly { id: string; label: string; dataUrl: string }[];
};
const container = document.getElementById("root") as HTMLElement;
let root: ReturnType<typeof createRoot> | null = null;
let closedCount = 0;
const onClose = () => { closedCount += 1; };

function resetEnv(): void {
  window.localStorage.clear();
  useChannelAvatarsStore.setState({ enabled: false, avatars: {}, library: [] });
  closedCount = 0;
}

async function unmount(): Promise<void> {
  if (root) {
    await act(async () => { root!.unmount(); });
    root = null;
  }
  container.innerHTML = "";
}

async function waitFor(check: () => boolean, attempts = 200): Promise<void> {
  for (let i = 0; i < attempts && !check(); i += 1) {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 5)); });
  }
}

async function mountPicker(overrides: PickerProps = {}): Promise<void> {
  await unmount();
  root = createRoot(container);
  await act(async () => {
    root!.render(
      <LocaleProvider>
        <AvatarPickerDialog contactId="sc_dev6" contactName="Dev Session" onClose={onClose} {...overrides} />
      </LocaleProvider>,
    );
  });
  await waitFor(() => {
    const title = document.querySelector(".avatar-picker__title");
    return Boolean(title && title.textContent?.includes("Dev Session"));
  });
}

const dialog = (): HTMLElement | null => document.querySelector(".avatar-picker-dialog");
const tiles = (): HTMLButtonElement[] => Array.from(document.querySelectorAll<HTMLButtonElement>(".avatar-picker__tile"));
const presetTiles = (): HTMLButtonElement[] => Array.from(document.querySelectorAll<HTMLButtonElement>("[data-avatar-preset]"));
const customTiles = (): HTMLButtonElement[] => Array.from(document.querySelectorAll<HTMLButtonElement>("[data-avatar-custom]"));

console.log("\ntl2480 弹窗结构: 网格预设与二级自定义入口");
resetEnv();
await mountPicker();
ok(Boolean(dialog()) && dialog()?.getAttribute("role") === "dialog" && dialog()?.getAttribute("aria-modal") === "true", "picker renders as an accessible modal dialog");
ok(dialog()?.parentElement?.classList.contains("modal-backdrop") === true, "dialog mounts through the shared modal backdrop (portal to body)");
ok(
  document.querySelector(".avatar-picker__title")?.textContent === "Choose avatar for Dev Session" ||
    document.querySelector(".avatar-picker__title")?.textContent === "选择Dev Session的头像",
  "title names the contact being customized",
);
ok(presetTiles().length === AVATAR_PRESETS.length && presetTiles().length >= 8, `grid shows all built-in presets (>= 8, got ${presetTiles().length})`);
ok(document.querySelector(".avatar-picker__grid")?.getAttribute("role") === "group", "preset grid exposes group semantics");
ok(presetTiles().every((tile) => tile.getAttribute("aria-pressed") === "false"), "no tile is selected before a choice");
ok(
  presetTiles().every((tile, index) => (tile.querySelector("img") as HTMLImageElement | null)?.getAttribute("src") === AVATAR_PRESETS[index].dataUrl),
  "every preset tile renders its SVG dataURL",
);
const addButton = document.querySelector(".avatar-picker__foot button") as HTMLButtonElement | null;
ok(
  Boolean(addButton) && /Add custom avatar|添加自定义头像/.test(addButton?.textContent ?? ""),
  "footer carries the secondary add-custom entry",
);
const hiddenInput = document.querySelector(".avatar-picker__file") as HTMLInputElement | null;
ok(Boolean(hiddenInput) && hiddenInput?.type === "file" && hiddenInput?.accept === "image/*", "hidden file input feeds the add-custom entry");

console.log("\ntl2480 点选即生效并持久化（重开仍在）");
act(() => { presetTiles()[1].click(); });
ok(closedCount === 1, "clicking a preset closes the picker");
ok(useChannelAvatarsStore.getState().avatars.sc_dev6 === AVATAR_PRESETS[1].dataUrl, "clicked preset applied to the store immediately");
ok(readChannelAvatars().sc_dev6 === AVATAR_PRESETS[1].dataUrl, "clicked preset persisted to localStorage");
await unmount();
useChannelAvatarsStore.setState({ avatars: readChannelAvatars(), library: readCustomAvatarLibrary() });
closedCount = 0;
await mountPicker();
const selected = presetTiles().find((tile) => tile.getAttribute("aria-pressed") === "true");
ok(selected?.dataset.avatarPreset === AVATAR_PRESETS[1].id, "reopened picker marks the persisted preset selected");
ok(selected?.className.includes("avatar-picker__tile--selected") === true, "selected tile carries the selected modifier");
act(() => { document.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
ok(closedCount === 1, "Escape closes the picker");
await unmount();

console.log("\ntl2480 自定义二级入口: 规一化入库并在网格中可复选");
resetEnv();
await mountPicker();
ok(tiles().length === AVATAR_PRESETS.length, "no custom tiles before any upload");

class LoadedImage {
  onerror: (() => void) | null = null;
  onload: (() => void) | null = null;
  naturalWidth = 200;
  naturalHeight = 100;
  src = "";
  constructor() {
    queueMicrotask(() => { this.onload?.(); });
  }
}
const normalizedUrl = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUg==";
const realCreateElement = document.createElement.bind(document);
(document as unknown as { createElement: typeof document.createElement }).createElement = ((tag: string) => {
  if (tag === "canvas") {
    return {
      width: 0,
      height: 0,
      getContext: () => ({ drawImage: () => undefined }),
      toDataURL: () => normalizedUrl,
    };
  }
  return realCreateElement(tag);
}) as typeof document.createElement;
const realImage = (globalThis as { Image?: unknown }).Image;
const realFileReader = (globalThis as { FileReader?: unknown }).FileReader;
(globalThis as { Image?: unknown }).Image = LoadedImage;
(globalThis as { FileReader?: unknown }).FileReader = dom.window.FileReader;
try {
  const file = new dom.window.File(["x"], "avatar.png", { type: "image/png" });
  const input = document.querySelector(".avatar-picker__file") as HTMLInputElement;
  Object.defineProperty(input, "files", { configurable: true, value: [file] });
  await act(async () => {
    input.dispatchEvent(new dom.window.Event("change", { bubbles: true }));
    for (let i = 0; i < 200 && readCustomAvatarLibrary().length === 0; i += 1) {
      await new Promise((resolve) => setTimeout(resolve, 5));
    }
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  ok(readCustomAvatarLibrary()[0] === normalizedUrl, "uploaded image normalized to PNG and persisted in the library");
  ok(useChannelAvatarsStore.getState().library[0] === normalizedUrl, "store library synced after upload");
  ok(useChannelAvatarsStore.getState().avatars.sc_dev6 === normalizedUrl, "uploaded avatar selected for the contact");
  ok(readChannelAvatars().sc_dev6 === normalizedUrl, "uploaded selection persisted to localStorage");
  ok(closedCount === 0 && Boolean(dialog()), "successful upload keeps the picker open so the new tile is visible");
  ok(customTiles().length === 1, "new custom avatar appears in the grid");
  ok(customTiles()[0].getAttribute("aria-pressed") === "true", "new custom tile is marked selected");
  ok(
    (customTiles()[0].querySelector("img") as HTMLImageElement | null)?.getAttribute("src") === normalizedUrl,
    "custom tile renders the normalized PNG dataURL",
  );

  await unmount();
  useChannelAvatarsStore.setState({ avatars: readChannelAvatars(), library: readCustomAvatarLibrary() });
  closedCount = 0;
  await mountPicker();
  ok(customTiles().length === 1, "custom avatar survives reopen (library persisted)");
  act(() => { presetTiles()[0].click(); });
  ok(
    closedCount === 1 && useChannelAvatarsStore.getState().avatars.sc_dev6 === AVATAR_PRESETS[0].dataUrl,
    "preset click still applies immediately after a custom upload",
  );
  await unmount();
  closedCount = 0;
  await mountPicker();
  ok(customTiles().length === 1, "custom tile still in grid after switching back and reopening");
  act(() => { customTiles()[0].click(); });
  ok(
    closedCount === 1 && useChannelAvatarsStore.getState().avatars.sc_dev6 === normalizedUrl,
    "persisted custom tile can be re-selected from the grid",
  );
  await unmount();
} finally {
  (document as unknown as { createElement: typeof document.createElement }).createElement = realCreateElement;
  (globalThis as { Image?: unknown }).Image = realImage;
  (globalThis as { FileReader?: unknown }).FileReader = realFileReader;
}

console.log("\ntl2480 破坏即红对偶: 预设库空/资源缺失降级到 initials 不崩");
resetEnv();
await mountPicker({ presets: [] });
ok(Boolean(dialog()), "empty preset library still renders the dialog (no crash)");
ok(document.querySelector(".avatar-picker__grid") === null && Boolean(document.querySelector(".avatar-picker__empty")), "empty library shows the empty state instead of an empty grid");
ok(
  (document.querySelector(".avatar-picker__empty")?.textContent ?? "") === "No preset avatars available — add a custom one." ||
    (document.querySelector(".avatar-picker__empty")?.textContent ?? "") === "暂无可用预设头像，可添加自定义头像。",
  "empty state uses localized copy",
);
ok(Boolean(document.querySelector(".avatar-picker__foot button")), "add-custom entry stays available when preset resources are missing");
await unmount();

resetEnv();
const brokenPresets = [
  { id: "broken", label: "B", dataUrl: "data:image/svg+xml;charset=utf-8,<svg" },
  { id: "missing", label: "M", dataUrl: "" },
];
await mountPicker({ presets: brokenPresets });
const brokenTile = document.querySelector('[data-avatar-preset="broken"]') as HTMLElement;
const brokenImg = brokenTile.querySelector("img") as HTMLImageElement | null;
ok(Boolean(brokenImg), "broken preset still renders an img layer");
act(() => { brokenImg?.dispatchEvent(new dom.window.Event("error")); });
ok(!brokenTile.querySelector("img"), "broken preset image is removed on error (no cracked tile)");
ok(brokenTile.querySelector(".channel-chat__avatarinitial")?.textContent === "B", "broken preset falls back to its initial (initials chain)");
const missingTile = document.querySelector('[data-avatar-preset="missing"]') as HTMLElement;
ok(
  !missingTile.querySelector("img") && missingTile.querySelector(".channel-chat__avatarinitial")?.textContent === "M",
  "preset with missing resource degrades to initials without crashing",
);
await unmount();

console.log("\ntl2480 失败面: 上传不可读/存储失败如实报错");
resetEnv();
await mountPicker();
const badInput = document.querySelector(".avatar-picker__file") as HTMLInputElement;
Object.defineProperty(badInput, "files", { configurable: true, value: [new dom.window.File(["x"], "notes.txt", { type: "text/plain" })] });
await act(async () => {
  badInput.dispatchEvent(new dom.window.Event("change", { bubbles: true }));
  await new Promise((resolve) => setTimeout(resolve, 10));
});
await waitFor(() => Boolean(document.querySelector(".avatar-picker__error")));
ok(Boolean(document.querySelector(".avatar-picker__error[role='alert']")), "unreadable upload surfaces role=alert inside the picker");
ok(readCustomAvatarLibrary().length === 0 && !useChannelAvatarsStore.getState().avatars.sc_dev6, "failed upload leaves library and selection untouched");
ok(closedCount === 0 && Boolean(dialog()), "failed upload keeps the picker open");
await unmount();

resetEnv();
await mountPicker();
const storageProto = Object.getPrototypeOf(window.localStorage) as Storage & { setItem: Storage["setItem"] };
const realSetItem = storageProto.setItem;
let storageFail = true;
storageProto.setItem = function (key: string, value: string) {
  if (storageFail && key === CHANNEL_AVATAR_CUSTOM_KEY) throw new Error("quota");
  return realSetItem.call(this, key, value);
};
act(() => { presetTiles()[0].click(); });
storageFail = false;
storageProto.setItem = realSetItem;
ok(Boolean(document.querySelector(".avatar-picker__error[role='alert']")), "storage failure on preset click surfaces role=alert");
ok(closedCount === 0 && Boolean(dialog()), "failed preset selection keeps the picker open");
ok(!useChannelAvatarsStore.getState().avatars.sc_dev6, "failed preset selection leaves the avatar unset");
await unmount();
resetEnv();

console.log(`\n${passed} assertions passed`);
if (process.exitCode) {
  process.stderr.write("tl2480-avatar-picker: FAILED\n");
} else {
  process.stdout.write("tl2480-avatar-picker: ALL PASS\n");
}
