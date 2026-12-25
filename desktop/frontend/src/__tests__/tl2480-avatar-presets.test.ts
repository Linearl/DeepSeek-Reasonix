// Run: node scripts/tsx-test.mjs src/__tests__/tl2480-avatar-presets.test.ts
// tl2480 头像预设库 + 自定义头像库存储面单测：
//   - 预设：≥8 个内置、id/label/dataUrl 唯一、合法 SVG dataURL 且不超上限、
//     未知 id 返回 null（资源缺失降级不抛）；
//   - 库：空/损坏 JSON/非法条目剔除、追加幂等、库满拒绝、存储失败不静默；
//   - store 读写与既有 contactId 映射打通（预设 dataURL 直接走 tl2463 持久映射）。
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  localStorage: dom.window.localStorage,
});

const { AVATAR_PRESETS, avatarPresetById } = await import("../lib/avatarPresets");
const {
  AVATAR_DATAURL_MAX_CHARS,
  AVATAR_CUSTOM_LIBRARY_MAX,
  CHANNEL_AVATAR_LIBRARY_KEY,
  CHANNEL_AVATAR_CUSTOM_KEY,
  readChannelAvatars,
  writeChannelAvatar,
  readCustomAvatarLibrary,
} = await import("../lib/channelAvatars");
const { setChannelAvatar, addCustomAvatarToLibrary, useChannelAvatarsStore } = await import("../store/channelAvatars");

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
  useChannelAvatarsStore.setState({ enabled: false, avatars: {}, library: [] });
}

console.log("\ntl2480 预设头像库: 内置集合与合法资源");
ok(AVATAR_PRESETS.length >= 8, `built-in preset count >= 8 (got ${AVATAR_PRESETS.length})`);
ok(new Set(AVATAR_PRESETS.map((p) => p.id)).size === AVATAR_PRESETS.length, "preset ids are unique");
ok(new Set(AVATAR_PRESETS.map((p) => p.label)).size === AVATAR_PRESETS.length, "preset labels are unique");
ok(AVATAR_PRESETS.every((p) => p.dataUrl.startsWith("data:image/svg+xml")), "every preset is an SVG dataURL");
ok(
  AVATAR_PRESETS.every((p) => {
    const svg = decodeURIComponent(p.dataUrl.slice(p.dataUrl.indexOf(",") + 1));
    return svg.includes("<svg") && svg.includes('xmlns="http://www.w3.org/2000/svg"') && svg.includes('viewBox="0 0 96 96"');
  }),
  "every preset decodes to a self-contained 96x96 SVG",
);
ok(new Set(AVATAR_PRESETS.map((p) => p.dataUrl)).size === AVATAR_PRESETS.length, "preset dataURLs are unique");
ok(
  AVATAR_PRESETS.every((p) => p.dataUrl.length > 0 && p.dataUrl.length <= AVATAR_DATAURL_MAX_CHARS),
  "every preset dataURL fits the avatar storage cap",
);
const found = avatarPresetById("b");
ok(found === AVATAR_PRESETS.find((p) => p.id === "b"), "avatarPresetById resolves a known preset");
ok(avatarPresetById("no-such-preset") === null && avatarPresetById("") === null, "unknown/missing preset id degrades to null (no throw)");

console.log("\ntl2480 自定义头像库: 读取/净化/追加/上限");
resetEnv();
ok(readCustomAvatarLibrary().length === 0, "fresh storage: custom avatar library empty");
ok(useChannelAvatarsStore.getState().library.length === 0, "store starts with an empty library");
window.localStorage.setItem(CHANNEL_AVATAR_LIBRARY_KEY, "{not json");
ok(readCustomAvatarLibrary().length === 0, "corrupted JSON degrades to empty library (no crash)");
const goodA = "data:image/png;base64,AAAA";
const goodB = "data:image/png;base64,BBBB";
window.localStorage.setItem(
  CHANNEL_AVATAR_LIBRARY_KEY,
  JSON.stringify([goodA, "javascript:alert(1)", goodA, 42, "", goodB]),
);
const sanitized = readCustomAvatarLibrary();
ok(sanitized.length === 2 && sanitized[0] === goodA && sanitized[1] === goodB, "invalid/non-string/duplicate library entries are stripped");

resetEnv();
ok(addCustomAvatarToLibrary(goodA) === true, "add valid custom avatar succeeds");
ok(JSON.stringify(readCustomAvatarLibrary()) === JSON.stringify([goodA]), "added avatar persists in library (read back identical)");
ok(useChannelAvatarsStore.getState().library[0] === goodA, "store library synced after add");
ok(Boolean(window.localStorage.getItem(CHANNEL_AVATAR_LIBRARY_KEY)), "library key written to localStorage");
ok(addCustomAvatarToLibrary(goodB) === true, "second valid avatar added");
ok(JSON.stringify(readCustomAvatarLibrary()) === JSON.stringify([goodB, goodA]), "newest custom avatar lists first");
ok(addCustomAvatarToLibrary(goodA) === true, "re-adding an existing avatar is idempotent");
ok(readCustomAvatarLibrary().length === 2, "idempotent add never duplicates an entry");
ok(addCustomAvatarToLibrary("javascript:alert(1)") === false, "non data:image URL rejected by library");
ok(addCustomAvatarToLibrary(`data:image/png;base64,${"A".repeat(AVATAR_DATAURL_MAX_CHARS + 1)}`) === false, "over-cap dataURL rejected by library");
ok(readCustomAvatarLibrary().length === 2, "rejected writes never land in the library");

resetEnv();
for (let i = 0; i < AVATAR_CUSTOM_LIBRARY_MAX; i += 1) {
  ok(addCustomAvatarToLibrary(`data:image/png;base64,FILL${i}`) === true, `fill library slot ${i + 1}/${AVATAR_CUSTOM_LIBRARY_MAX}`);
}
const beforeFull = readCustomAvatarLibrary().length;
ok(beforeFull === AVATAR_CUSTOM_LIBRARY_MAX, "library holds exactly the configured cap");
ok(addCustomAvatarToLibrary("data:image/png;base64,OVERFLOW") === false, "adding beyond the cap is rejected (no silent eviction)");
ok(readCustomAvatarLibrary().length === AVATAR_CUSTOM_LIBRARY_MAX, "over-cap rejection leaves the library untouched");

resetEnv();
const storageProto = Object.getPrototypeOf(window.localStorage) as Storage & { setItem: Storage["setItem"] };
const realSetItem = storageProto.setItem;
storageProto.setItem = function (key: string, value: string) {
  if (key === CHANNEL_AVATAR_LIBRARY_KEY) throw new Error("quota");
  return realSetItem.call(this, key, value);
};
let failedAdd = true;
try {
  failedAdd = addCustomAvatarToLibrary(goodA);
} finally {
  storageProto.setItem = realSetItem;
}
ok(failedAdd === false, "storage failure on library add returns false (honest failure)");
ok(useChannelAvatarsStore.getState().library.length === 0, "failed library add leaves store library unchanged");

console.log("\ntl2480 预设选择走既有 contactId 映射（持久化打通）");
resetEnv();
const presetB = AVATAR_PRESETS.find((p) => p.id === "b")!;
ok(writeChannelAvatar("sc_dev6", presetB.dataUrl) === true, "preset dataURL accepted by the existing avatar mapping");
ok(readChannelAvatars().sc_dev6 === presetB.dataUrl, "preset selection reads back from localStorage map");
resetEnv();
ok(setChannelAvatar("sc_dev6", presetB.dataUrl) === true, "store-aware preset selection succeeds");
ok(useChannelAvatarsStore.getState().avatars.sc_dev6 === presetB.dataUrl, "store avatar map synced with selected preset");
const persistedMap = JSON.parse(window.localStorage.getItem(CHANNEL_AVATAR_CUSTOM_KEY) ?? "{}");
ok(persistedMap.sc_dev6 === presetB.dataUrl, "selected preset persisted under the contact map key");

console.log(`\n${passed} assertions passed`);
if (process.exitCode) {
  process.stderr.write("tl2480-avatar-presets: FAILED\n");
} else {
  process.stdout.write("tl2480-avatar-presets: ALL PASS\n");
}
