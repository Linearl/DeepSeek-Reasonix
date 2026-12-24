// Run: node scripts/tsx-test.mjs src/__tests__/tl2463-channel-avatars.test.ts
// tl2463 头像存储面（lib/channelAvatars.ts）单测：
//   - A1/A5 存储侧契约：开关缺省=false、损坏值=false、写读回环（重进保持）；
//   - A3 存储侧契约：自定义头像写入→读回同值；移除幂等；非法/超限拒绝；
//   - A4 存储侧契约：损坏 JSON/非法条目剔除（不裂面）；
//   - normalizeAvatarImageFile 错误族（not-image/decode-failed/canvas-unavailable）
//     与 happy path（fake canvas 管道）——画布真实像素面在 jsdom 不可跑，
//     管道逻辑与错误路径在本 harness 钉住（B2 同族：失败必 reject 不静默）。
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Image: dom.window.Image,
  FileReader: dom.window.FileReader,
  localStorage: dom.window.localStorage,
});

const {
  readSenderAvatarsEnabled,
  writeSenderAvatarsEnabled,
  readChannelAvatars,
  writeChannelAvatar,
  avatarInitialOf,
  avatarToneTokenFor,
  AVATAR_TONE_TOKENS,
  AVATAR_DATAURL_MAX_CHARS,
  normalizeAvatarImageFile,
  CHANNEL_AVATAR_ENABLED_KEY,
  CHANNEL_AVATAR_CUSTOM_KEY,
} = await import("../lib/channelAvatars");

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

function resetStorage(): void {
  window.localStorage.clear();
}

console.log("\ntl2463 A1/A5: 开关缺省与持久（存储侧）");
resetStorage();
ok(readSenderAvatarsEnabled() === false, "fresh storage: avatar toggle defaults to false (A1/A5)");
window.localStorage.setItem(CHANNEL_AVATAR_ENABLED_KEY, "yes");
ok(readSenderAvatarsEnabled() === false, "corrupted toggle value falls back to false (A5)");
writeSenderAvatarsEnabled(true);
ok(readSenderAvatarsEnabled() === true, "write true -> read true (A5 persist)");
writeSenderAvatarsEnabled(false);
ok(readSenderAvatarsEnabled() === false, "write false -> read false (A5 persist)");
ok(window.localStorage.getItem(CHANNEL_AVATAR_ENABLED_KEY) === "false", "explicit false persists as false (not removed)");

console.log("\ntl2463 A3/A4: 自定义映射写读/剔除/拒绝");
resetStorage();
ok(Object.keys(readChannelAvatars()).length === 0, "fresh storage: custom avatar map empty");
window.localStorage.setItem(CHANNEL_AVATAR_CUSTOM_KEY, "{not json");
ok(Object.keys(readChannelAvatars()).length === 0, "corrupted JSON degrades to empty map (A4, no crash)");
window.localStorage.setItem(
  CHANNEL_AVATAR_CUSTOM_KEY,
  JSON.stringify({ sc_a: "data:image/png;base64,AAA", sc_b: "javascript:alert(1)", "": "data:image/png;base64,BBB", sc_c: 42 }),
);
const filtered = readChannelAvatars();
ok(filtered.sc_a === "data:image/png;base64,AAA", "valid data:image entry survives read");
ok(!("sc_b" in filtered) && !("sc_c" in filtered) && !("" in filtered), "non-data/scheme/non-string/empty-key entries are stripped (A4)");

const tinyUrl = "data:image/png;base64,iVBORw0KGgo=";
ok(writeChannelAvatar("sc_a", tinyUrl) === true, "write valid custom avatar succeeds");
ok(readChannelAvatars().sc_a === tinyUrl, "written avatar reads back identical (A3 persist)");
ok(writeChannelAvatar("sc_a", null) === true, "remove (null) succeeds");
ok(!("sc_a" in readChannelAvatars()), "removed avatar no longer reads back");
ok(writeChannelAvatar("sc_a", null) === true, "idempotent remove still succeeds");
ok(writeChannelAvatar("", tinyUrl) === false, "empty contactId rejected");
ok(writeChannelAvatar("sc_x", "javascript:alert(1)") === false, "non-data-image URL rejected");
ok(writeChannelAvatar("sc_x", `data:image/png;base64,${"A".repeat(AVATAR_DATAURL_MAX_CHARS + 1)}`) === false, "over-cap dataURL rejected (quota guard)");
ok(!("sc_x" in readChannelAvatars()), "rejected writes never land in storage");

console.log("\ntl2463 A4: 占位首字母与确定性色板");
ok(avatarInitialOf("You") === "Y", "latin initial uppercased");
ok(avatarInitialOf("我") === "我", "CJK initial is the first character");
ok(avatarInitialOf("  alice ") === "A", "trimmed initial");
ok(avatarInitialOf("") === "" && avatarInitialOf("   ") === "", "empty/blank name -> empty initial (icon fallback)");
ok(avatarInitialOf("🤖bot") === "🤖", "emoji-led name yields the emoji grapheme (no crash)");
ok(AVATAR_TONE_TOKENS.includes(avatarToneTokenFor("human:local") as never), "tone token always from the palette");
ok(avatarToneTokenFor("sc_dev6") === avatarToneTokenFor("sc_dev6"), "same contactId -> same tone (deterministic, A4 stable)");
const tones = new Set(["a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"].map(avatarToneTokenFor));
ok(tones.size > 1, "distinct contactIds spread across the palette");

console.log("\ntl2463 normalizeAvatarImageFile: 错误族与管道");
function makeFile(type: string, name = "a.png"): File {
  return new dom.window.File(["x"], name, { type });
}
await assert.rejects(
  () => normalizeAvatarImageFile(makeFile("text/plain")),
  /not-image/,
  "non-image MIME rejects with not-image",
);
// jsdom 的 Image 无资源加载既不 fire load 也不 fire error（真实浏览器里
// decode-failed 由 img.onerror 承载）——解码路径只能用可控 fake Image 钉。

// fake Image：可控 onload/onerror + naturalWidth（钉解码零尺寸路径）
class FakeImage {
  onerror: (() => void) | null = null;
  onload: (() => void) | null = null;
  naturalWidth = 0;
  naturalHeight = 0;
  src = "";
  constructor() {
    queueMicrotask(() => { this.onerror?.(); });
  }
}
(globalThis as { Image: unknown }).Image = FakeImage;
await assert.rejects(
  () => normalizeAvatarImageFile(makeFile("image/png")),
  /decode-failed/,
  "fake Image error path rejects with decode-failed (never silent)",
);
class ZeroSizeImage extends FakeImage {
  constructor() {
    super();
    queueMicrotask(() => {
      queueMicrotask(() => {
        this.naturalWidth = 0;
        this.onload?.();
      });
    });
  }
}
(globalThis as { Image: unknown }).Image = ZeroSizeImage;
await assert.rejects(
  () => normalizeAvatarImageFile(makeFile("image/png")),
  /decode-failed/,
  "zero naturalWidth decode rejects (no canvas touched)",
);

// happy path：fake canvas 管道（真实像素面浏览器持有，jsdom 不跑）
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
(globalThis as { Image: unknown }).Image = LoadedImage;
const realCreateElement = document.createElement.bind(document);
(document as { createElement: typeof document.createElement }).createElement = ((tag: string) => {
  if (tag === "canvas") {
    return {
      width: 0,
      height: 0,
      getContext: () => ({ drawImage: () => undefined }),
      toDataURL: () => "data:image/png;base64,iVBORw0KGgoAAAANSUhEUg==",
    };
  }
  return realCreateElement(tag);
}) as typeof document.createElement;
const normalized = await normalizeAvatarImageFile(makeFile("image/png"));
ok(normalized.startsWith("data:image/png;base64,"), "happy path resolves to a PNG dataURL through the pipeline");
ok(normalized.length <= AVATAR_DATAURL_MAX_CHARS, "normalized output within storage cap");
(document as { createElement: typeof document.createElement }).createElement = realCreateElement;
(globalThis as { Image: unknown }).Image = dom.window.Image;

console.log(`\n${passed} assertions passed`);
if (process.exitCode) {
  process.stderr.write("tl2463-channel-avatars: FAILED\n");
} else {
  process.stdout.write("tl2463-channel-avatars: ALL PASS\n");
}
