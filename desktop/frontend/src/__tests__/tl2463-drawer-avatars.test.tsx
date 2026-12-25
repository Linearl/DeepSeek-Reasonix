// Run: node scripts/tsx-test.mjs src/__tests__/tl2463-drawer-avatars.test.tsx
// tl2463 群详情抽屉头像面（ChannelDetailDrawer）单测：
//   - A5/B1：开关缺省关（aria-pressed=false、成员行零头像 chip）；点开后
//     aria-pressed=true 且 localStorage 落盘，重挂仍=开（重进保持）；
//   - A3：预置 session 成员自定义头像 → chip 内 img + 「移除头像」钮渲染；
//     点击移除 → chip 回落占位、移除钮消失、localStorage 同步；
//   - 失败面：移除失败（存储拒绝）在开关行出 role=alert 错误提示（不静默）。
// tl2480 随件换代：chip 由 label+file input 升级为按钮→预设选择弹窗（自定义
// 入口移入弹窗底部），故原「chip 携带隐藏 file input」断言替换为「chip 是按钮 +
// 点开弹窗」；新增双侧/双人频道预设选择与缺失资源 initials 回退断言。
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
const { ChannelDetailDrawer } = await import("../components/ChannelDetailDrawer");
const { HUMAN_LOCAL } = await import("../components/ChannelChatPanel");
const { setChannelAvatar, setSenderAvatarsEnabled, useChannelAvatarsStore } = await import("../store/channelAvatars");
const { readSenderAvatarsEnabled, readChannelAvatars, readCustomAvatarLibrary } = await import("../lib/channelAvatars");
const { AVATAR_PRESETS } = await import("../lib/avatarPresets");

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

const NAMES: Record<string, string> = { [HUMAN_LOCAL]: "You", sc_dev6: "Dev Session", sc_merge: "Merge Session" };
const channel = {
  id: "ch_mine",
  name: "发布协调",
  createdAt: 1_699_000_000_000,
  hourlyLimit: 30,
  members: [HUMAN_LOCAL, "sc_dev6", "sc_merge"],
  messages: 0,
  ownerType: "human",
  ownerId: HUMAN_LOCAL,
};
const memberDetails = [
  { contact: HUMAN_LOCAL, type: "human" as const, joinedAt: 1 },
  { contact: "sc_dev6", type: "session" as const, joinedAt: 2 },
  { contact: "sc_merge", type: "session" as const, joinedAt: 3 },
];

const noop = () => undefined;
const container = document.getElementById("root") as HTMLElement;
let root: ReturnType<typeof createRoot> | null = null;
async function mountDrawer(drawerChannel: unknown = channel, drawerMembers: unknown = memberDetails): Promise<void> {
  container.innerHTML = "";
  root = createRoot(container);
  await act(async () => {
    root!.render(
      <LocaleProvider>
        <ChannelDetailDrawer
          channel={drawerChannel as never}
          memberDetails={drawerMembers as never}
          directoryTitle={(id: string) => NAMES[id] ?? id}
          iAmOwner
          hasOwner
          deputyBusy={false}
          onClose={noop}
          onRemoveMember={noop}
          onToggleHumanMuted={noop}
          onInvite={noop}
          onSetDeputy={noop}
          onUnsetDeputy={noop}
          onLeave={noop}
          onDissolve={noop}
          onClearHistory={noop}
          onRestoreHistory={noop}
          inviteOpen={false}
          onInviteOpenChange={noop}
          invitePicked={[]}
          onInvitePickedChange={noop}
          inviteQuery=""
          onInviteQueryChange={noop}
        />
      </LocaleProvider>,
    );
  });
  // 词典异步装载：轮询到开关钮文案就绪（zh/en 均含「头像/Avatars」面）。
  for (let i = 0; i < 200; i += 1) {
    const btn = container.querySelector(".channel-chat__detailavatars button");
    if (btn && !btn.textContent?.includes("collabGroup.chat.")) return;
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 5)); });
  }
}
function unmount(): void {
  if (root) act(() => { root!.unmount(); });
  root = null;
  container.innerHTML = "";
}
function resetEnv(): void {
  window.localStorage.clear();
  useChannelAvatarsStore.setState({ enabled: false, avatars: {}, library: [] });
}
const avatarsToggle = (): HTMLButtonElement => container.querySelector(".channel-chat__detailavatars button") as HTMLButtonElement;

console.log("\ntl2463 A5/B1: 开关缺省关、点击开启并持久（抽屉面）");
resetEnv();
await mountDrawer();
ok(Boolean(avatarsToggle()), "avatar toggle row renders (entry point in group detail, R3)");
ok(avatarsToggle().getAttribute("aria-pressed") === "false", "default aria-pressed=false (A5 default off)");
ok(container.querySelectorAll(".channel-chat__memberavatar").length === 0, "no member avatar chips when off (closed-state row structure unchanged)");
act(() => { avatarsToggle().click(); });
ok(avatarsToggle().getAttribute("aria-pressed") === "true", "click -> aria-pressed=true");
ok(useChannelAvatarsStore.getState().enabled === true, "store synced to enabled");
unmount();
ok(readSenderAvatarsEnabled() === true, "toggle persisted to localStorage (A5 重进保持)");
await mountDrawer();
ok(avatarsToggle().getAttribute("aria-pressed") === "true", "remount keeps the toggle on (A5)");
ok(container.querySelectorAll(".channel-chat__memberavatar").length === 3, "enabled: every member row renders an avatar chip");
ok(container.querySelectorAll(".channel-chat__memberavatar input[type='file']").length === 0, "chips no longer carry file inputs (custom upload moved into the tl2480 picker)");
ok([...container.querySelectorAll<HTMLElement>(".channel-chat__memberavatar")].every((el) => el.tagName === "BUTTON"), "each avatar chip is a button opening the preset picker");
const selfChip = container.querySelector(".channel-chat__member .channel-chat__memberavatar [data-sender-avatar='human:local']");
ok(Boolean(selfChip), "self (human) member row has an avatar chip (R2 human side)");

console.log("\ntl2463 A3: session 自定义头像 chip 上图、移除回落");
let presetStored: boolean = false;
act(() => { presetStored = setChannelAvatar("sc_dev6", "data:image/png;base64,AAAA"); });
ok(presetStored === true, "preset session custom avatar");
await act(async () => { await new Promise((resolve) => setTimeout(resolve, 5)); });
const devChip = container.querySelector("[data-sender-avatar='sc_dev6']");
ok(Boolean(devChip?.querySelector("img")), "session chip shows the custom image layer (A3 session side)");
// 词典按 navigator.language（JSDOM=en）装载——文案断言双语兼容。
const isRemoveAvatarLabel = (text: string | null | undefined): boolean => text === "移除头像" || text === "Remove avatar";
const removeBtns = [...container.querySelectorAll(".channel-chat__member button")].filter((b) => isRemoveAvatarLabel(b.textContent));
ok(removeBtns.length === 1, `remove button renders only for the member with a custom avatar (got ${removeBtns.length})`);
act(() => { (removeBtns[0] as HTMLButtonElement).click(); });
ok(!devChip?.querySelector("img") && Boolean(devChip?.querySelector(".channel-chat__avatarinitial")), "after removal chip falls back to placeholder (A4 chain)");
ok([...container.querySelectorAll(".channel-chat__member button")].every((b) => !isRemoveAvatarLabel(b.textContent)), "remove button disappears once no custom avatar");
ok(!("sc_dev6" in JSON.parse(window.localStorage.getItem("collabChat.senderAvatars.custom") ?? "{}")), "removal persisted to localStorage");
unmount();

console.log("\ntl2480 抽屉交互: 点头像弹预设网格→点选即生效持久化→双侧/双人频道");
const chipFor = (contact: string): HTMLButtonElement | null =>
  container.querySelector(`[data-sender-avatar='${contact}']`)?.closest("button") as HTMLButtonElement | null;
const presetB = AVATAR_PRESETS.find((p) => p.id === "b")!;
const presetC = AVATAR_PRESETS.find((p) => p.id === "c")!;
resetEnv();
setSenderAvatarsEnabled(true);
await mountDrawer();
act(() => { chipFor("sc_dev6")?.click(); });
const pickerDialog = document.querySelector(".avatar-picker-dialog") as HTMLElement | null;
ok(Boolean(pickerDialog) && pickerDialog?.getAttribute("role") === "dialog", "clicking a member avatar opens the preset picker dialog");
ok((pickerDialog?.querySelector(".avatar-picker__title")?.textContent ?? "").includes("Dev Session"), "picker title names the clicked member");
ok(pickerDialog?.querySelectorAll("[data-avatar-preset]").length === AVATAR_PRESETS.length, "picker grid lists every built-in preset (>= 8)");
act(() => { (pickerDialog?.querySelector(`[data-avatar-preset='${presetB.id}']`) as HTMLButtonElement).click(); });
ok(document.querySelector(".avatar-picker-dialog") === null, "picking a preset closes the picker");
ok(useChannelAvatarsStore.getState().avatars.sc_dev6 === presetB.dataUrl, "picked preset applied immediately (store)");
ok(readChannelAvatars().sc_dev6 === presetB.dataUrl, "picked preset persisted to localStorage");
ok((chipFor("sc_dev6")?.querySelector("img") as HTMLImageElement | null)?.getAttribute("src") === presetB.dataUrl, "session chip shows the picked preset image");

act(() => { chipFor(HUMAN_LOCAL)?.click(); });
const humanDialog = document.querySelector(".avatar-picker-dialog") as HTMLElement | null;
ok(Boolean(humanDialog) && (humanDialog?.querySelector(".avatar-picker__title")?.textContent ?? "").includes("You"), "human member avatar opens the same picker (both sides walk the new interaction)");
act(() => { (humanDialog?.querySelector(`[data-avatar-preset='${presetC.id}']`) as HTMLButtonElement).click(); });
ok(
  useChannelAvatarsStore.getState().avatars[HUMAN_LOCAL] === presetC.dataUrl && readChannelAvatars()[HUMAN_LOCAL] === presetC.dataUrl,
  "human side preset selection persists too",
);
ok((chipFor(HUMAN_LOCAL)?.querySelector("img") as HTMLImageElement | null)?.getAttribute("src") === presetC.dataUrl, "human chip shows the picked preset image");
unmount();

// 重挂（重开应用路径）：预设选择从 localStorage 读回仍上图。
useChannelAvatarsStore.setState({ avatars: readChannelAvatars(), library: readCustomAvatarLibrary() });
await mountDrawer();
ok((chipFor("sc_dev6")?.querySelector("img") as HTMLImageElement | null)?.getAttribute("src") === presetB.dataUrl, "preset selection survives drawer remount (reopen app path)");
unmount();

// 双人频道（单聊口径）：两人成员行同构走新交互。
const directChannel = { ...channel, id: "ch_direct", name: "直接协作", members: [HUMAN_LOCAL, "sc_dev6"] };
const directMembers = memberDetails.filter((m) => m.contact !== "sc_merge");
await mountDrawer(directChannel, directMembers);
ok(container.querySelectorAll(".channel-chat__memberavatar").length === 2, "two-member (direct) channel shows avatar chips on both sides");
act(() => { chipFor("sc_dev6")?.click(); });
const directDialog = document.querySelector(".avatar-picker-dialog") as HTMLElement | null;
ok(Boolean(directDialog) && directDialog?.querySelectorAll("[data-avatar-preset]").length === AVATAR_PRESETS.length, "direct chat member avatar opens the preset picker too");
act(() => { (directDialog?.querySelector("[data-avatar-preset='a']") as HTMLButtonElement).click(); });
ok(useChannelAvatarsStore.getState().avatars.sc_dev6 === AVATAR_PRESETS[0].dataUrl, "direct chat preset selection applies immediately");
unmount();

// 破坏即红对偶：预设资源缺失/损坏 → initials 回退不崩。
resetEnv();
setSenderAvatarsEnabled(true);
window.localStorage.setItem("collabChat.senderAvatars.custom", JSON.stringify({ sc_dev6: "data:image/svg+xml;charset=utf-8,<svg" }));
useChannelAvatarsStore.setState({ avatars: readChannelAvatars() });
await mountDrawer();
const staleChip = container.querySelector("[data-sender-avatar='sc_dev6']") as HTMLElement;
ok(staleChip.querySelector(".channel-chat__avatarinitial")?.textContent === "D", "missing preset resource still shows the initials fallback");
const staleImg = staleChip.querySelector("img") as HTMLImageElement | null;
if (staleImg) act(() => { staleImg.dispatchEvent(new dom.window.Event("error")); });
ok(!staleChip.querySelector("img") && staleChip.querySelector(".channel-chat__avatarinitial")?.textContent === "D", "missing preset resource degrades to initials without crashing");
unmount();

console.log("\ntl2463 失败面: 移除失败如实报错（不静默）");
resetEnv();
setSenderAvatarsEnabled(true);
// 抽屉渲染消费的是 store 缓存——预置必须走 store 感知入口（lib 直写会让
// store 缓存 stale，chip/移除钮根本不渲染）。
ok(setChannelAvatar("sc_dev6", "data:image/png;base64,AAAA") === true, "preset via store-aware setter");
await mountDrawer();
// 拦截 localStorage setItem 抛错模拟存储满（配额面）：点击移除 →
// writeChannelAvatar 返回 false → setAvatarError(true) → role=alert。
// 注意 jsdom Storage 实例属性不可覆盖（unforgeable）——打桩必须落在
// Storage.prototype（实例身份不变，恢复=还原原型方法）。
const storageProto = Object.getPrototypeOf(window.localStorage) as Storage & { setItem: Storage["setItem"] };
const realSetItem = storageProto.setItem;
let storageFail = false;
storageProto.setItem = function (key: string, value: string) {
  if (storageFail) throw new Error("quota");
  return realSetItem.call(this, key, value);
};
storageFail = true;
act(() => {
  const btn = [...container.querySelectorAll(".channel-chat__member button")]
    .find((b) => isRemoveAvatarLabel(b.textContent)) as HTMLButtonElement | undefined;
  btn?.click();
});
storageFail = false;
storageProto.setItem = realSetItem;
ok(Boolean(container.querySelector(".channel-chat__detailavatars [role='alert']")), "storage failure surfaces role=alert near the toggle (honest failure)");
ok(
  container.textContent?.includes("头像设置失败") === true || container.textContent?.includes("Setting the avatar failed") === true,
  "failure message is locale text (zh/en both accepted)",
);
unmount();
resetEnv();
console.log(`\n${passed} assertions passed`);
if (process.exitCode) {
  process.stderr.write("tl2463-drawer-avatars: FAILED\n");
} else {
  process.stdout.write("tl2463-drawer-avatars: ALL PASS\n");
}
