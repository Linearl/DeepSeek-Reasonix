// Run: node scripts/tsx-test.mjs src/__tests__/tl2463-stream-avatars.test.tsx
// tl2463 消息流头像接线（ChannelMessageStream）单测：
//   - A1/B1：开关缺省关 → 全流零头像节点、行无 --avatars 修饰类（默认改开
//     本用例必红）；rowmeta/气泡/复制钮结构照旧（N1/N6 零回归）；
//   - A2/B3：开启后 human 端点与 session 双侧行首各有头像（只做单侧本用例
//     必红）；撤回墓碑行不渲染头像（墓碑非消息行）；
//   - A2+：session 成员自定义头像直接上图；
//   - A6：zh ↔ en 重挂后头像/占位不丢、--avatars 布局类不丢（行不错位）。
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
const { ChannelMessageStream } = await import("../components/ChannelMessageStream");
const { HUMAN_LOCAL } = await import("../components/ChannelChatPanel");
const { setSenderAvatarsEnabled, setChannelAvatar } = await import("../store/channelAvatars");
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

function resetEnv(): void {
  window.localStorage.clear();
  setSenderAvatarsEnabled(false);
  setChannelAvatar(HUMAN_LOCAL, null);
  setChannelAvatar("sc_dev6", null);
}

const NAMES: Record<string, string> = { [HUMAN_LOCAL]: "You", sc_dev6: "Dev Session", sc_merge: "Merge Session" };
const messages = [
  { id: "m1", sender: "sc_dev6", body: "hi from session", at: 1_700_000_000_000 },
  { id: "m2", sender: HUMAN_LOCAL, body: "hello from me", at: 1_700_000_001_000, fanout: [] },
];
const memberDetails = [
  { contact: HUMAN_LOCAL, type: "human" as const, joinedAt: 1 },
  { contact: "sc_dev6", type: "session" as const, joinedAt: 2 },
];

const container = document.getElementById("root") as HTMLElement;
// React 19：root.unmount() 后同一 root 不可再 render——每次 mount 建新 root。
let root: ReturnType<typeof createRoot> | null = null;
async function mountStream(streamMessages: unknown[] = messages, expectedHumanLabel?: string): Promise<void> {
  container.innerHTML = "";
  root = createRoot(container);
  await act(async () => {
    root!.render(
      <LocaleProvider>
        <ChannelMessageStream
          messages={streamMessages as never}
          memberDetails={memberDetails as never}
          directoryTitle={(id: string) => NAMES[id] ?? id}
        />
      </LocaleProvider>,
    );
  });
  // LocaleProvider 字典异步装载：轮询到期待文案出现（zh 未就绪时 translate
  // 会回落 en 词典——文案级等待才能区分「zh 就绪」与「en 回退态」）。
  for (let i = 0; i < 200; i += 1) {
    const meta = container.querySelector(".channel-chat__row--own .channel-chat__rowmeta");
    if (meta && (expectedHumanLabel === undefined || meta.textContent?.includes(expectedHumanLabel))) return;
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 5)); });
  }
}
function unmount(): void {
  if (root) act(() => { root!.unmount(); });
  root = null;
  container.innerHTML = "";
}

console.log("\ntl2463 A1/B1: 默认关=零头像、行结构零回归");
resetEnv();
await mountStream();
ok(container.querySelectorAll(".channel-chat__row").length === 2, "both message rows render");
ok(container.querySelectorAll("[data-sender-avatar]").length === 0, "fresh default: zero avatar nodes (A1)");
const rowEl = container.querySelector(".channel-chat__row") as HTMLElement;
ok(!rowEl.className.includes("channel-chat__row--avatars"), "row carries no --avatars modifier when off");
ok(Boolean(rowEl.querySelector(".channel-chat__rowmeta .channel-chat__typebadge")), "typebadge intact (N1)");
ok(Boolean(rowEl.querySelector(".channel-chat__bubble")), "bubble intact");
ok(Boolean(container.querySelector(".channel-chat__rowmeta .channel-chat__copy")), "copy button intact (N6 face)");
ok(Boolean(container.querySelector(".channel-chat__rowbody")), "rowbody wrapper present (layout-equivalent nesting)");
unmount();

console.log("\ntl2463 A2/B3: 开启=双侧行首头像、墓碑行不渲染");
resetEnv();
setSenderAvatarsEnabled(true);
await mountStream();
const avatars = container.querySelectorAll("[data-sender-avatar]");
ok(avatars.length === 2, `both rows carry an avatar (got ${avatars.length}, B3: human-only impl red)`);
ok(Boolean(container.querySelector('[data-sender-avatar="human:local"]')), "human endpoint row has avatar (R1 own side)");
ok(Boolean(container.querySelector('[data-sender-avatar="sc_dev6"]')), "session sender row has avatar (R1 session side)");
const avatarRow = container.querySelector(".channel-chat__row") as HTMLElement;
ok(avatarRow.className.includes("channel-chat__row--avatars"), "rows carry --avatars modifier (social layout)");
ok((avatarRow.querySelector("[data-sender-avatar]") as HTMLElement).style.width === "28px", "stream avatar renders at 28px");
const initialText = (avatarRow.querySelector(".channel-chat__avatarinitial") as HTMLElement).textContent;
ok(initialText === "D", `session placeholder initial from display name (got: ${initialText})`);
unmount();

// 撤回墓碑行：开启态下也不渲染头像（墓碑=诚实标注非消息行）
resetEnv();
setSenderAvatarsEnabled(true);
const withTombstone = [
  { id: "m0", sender: "sc_dev6", body: "recalled", at: 1_699_999_000_000, cancelledAt: 1_699_999_500_000 },
  ...messages,
];
await mountStream(withTombstone);
ok(container.querySelectorAll("[data-sender-avatar]").length === 2, "tombstone row renders no avatar even when enabled");
ok(Boolean(container.querySelector(".channel-chat__tombstone")), "tombstone still renders (349 semantics intact)");
unmount();

console.log("\ntl2463 A2+: session 成员自定义头像上图");
resetEnv();
setSenderAvatarsEnabled(true);
ok(setChannelAvatar("sc_dev6", "data:image/png;base64,AAAA") === true, "session custom avatar stored");
await mountStream();
const sessionAvatar = container.querySelector('[data-sender-avatar="sc_dev6"]') as HTMLElement;
const sessionImg = sessionAvatar.querySelector("img") as HTMLImageElement;
ok(Boolean(sessionImg) && sessionImg.getAttribute("src") === "data:image/png;base64,AAAA", "session row shows the custom image layer");
const humanAvatar = container.querySelector('[data-sender-avatar="human:local"]') as HTMLElement;
ok(!humanAvatar.querySelector("img"), "human row without custom avatar stays on placeholder (A4 chain)");
unmount();

console.log("\ntl2480 预设头像: 双侧行首直接上图（预设复用既有映射）");
resetEnv();
setSenderAvatarsEnabled(true);
const presetA = AVATAR_PRESETS.find((p) => p.id === "a")!;
const presetB = AVATAR_PRESETS.find((p) => p.id === "b")!;
ok(setChannelAvatar(HUMAN_LOCAL, presetA.dataUrl) === true, "human preset selection stored");
ok(setChannelAvatar("sc_dev6", presetB.dataUrl) === true, "session preset selection stored");
await mountStream();
const humanPresetAvatar = container.querySelector('[data-sender-avatar="human:local"]') as HTMLElement;
const sessionPresetAvatar = container.querySelector('[data-sender-avatar="sc_dev6"]') as HTMLElement;
ok((humanPresetAvatar.querySelector("img") as HTMLImageElement | null)?.getAttribute("src") === presetA.dataUrl, "human row shows the selected preset image");
ok((sessionPresetAvatar.querySelector("img") as HTMLImageElement | null)?.getAttribute("src") === presetB.dataUrl, "session row shows the selected preset image");
unmount();

console.log("\ntl2463 A6: zh ↔ en 重挂——头像/占位不丢、布局类不丢");
// navigator.language 只读 getter——整体换一个可配置 navigator 对象切换 locale。
function setNavLang(language: string): void {
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: { ...dom.window.navigator, language },
  });
}
resetEnv();
setSenderAvatarsEnabled(true);
setNavLang("zh-CN");
await mountStream(messages, "我");
ok(container.querySelectorAll("[data-sender-avatar]").length === 2, "zh: both avatars present");
ok(container.querySelector(".channel-chat__row--own .channel-chat__rowmeta")?.textContent?.includes("我") === true, "zh: human label 我 rendered");
const zhRowClass = (container.querySelector(".channel-chat__row") as HTMLElement).className;
unmount();
setNavLang("en-US");
await mountStream(messages, "You");
ok(container.querySelectorAll("[data-sender-avatar]").length === 2, "en remount: both avatars still present (A6)");
ok((container.querySelector(".channel-chat__row") as HTMLElement).className === zhRowClass, "en remount: row layout classes unchanged (A6 no shift)");
ok(container.querySelector(".channel-chat__row--own .channel-chat__rowmeta")?.textContent?.includes("You") === true, "en: human label You rendered");
unmount();

// 环境还原（不给其他套件留状态——store 是模块级单源）
resetEnv();
console.log(`\n${passed} assertions passed`);
if (process.exitCode) {
  process.stderr.write("tl2463-stream-avatars: FAILED\n");
} else {
  process.stdout.write("tl2463-stream-avatars: ALL PASS\n");
}
