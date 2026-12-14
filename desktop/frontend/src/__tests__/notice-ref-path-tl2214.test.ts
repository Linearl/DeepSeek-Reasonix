// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/notice-ref-path-tl2214.test.ts
//
// tl2214：@ 路径引用两类未注入提示（ref_path_unresolved / ref_path_not_found）
// 三语化钉。此前 tl2208 的 crossProjectRefHint 是 Go 硬编码英文且走 info 级
// notice——桌面端把它折进工作过程折叠区，回合收起后用户视角=零提示（包152
// 装机实测 @D:\ 未弹任何提示）。新钉保证：
//   1. 两个 code 都映射到 locale 文案（localizedNoticeText 生效）；
//   2. token 从后端 Text 原样透传进文案（含 @ 前缀、含空格路径不截断），
//      且不出现双 @；
//   3. Text 形态漂移（无 " — " 分隔）时回落英文原文，token 不丢；
//   4. 两条提示都不进静默表（quietTranscriptNoticeKey 放行）。

import assert from "node:assert/strict";
import { appendNoticeItem, localizedNoticeText, quietTranscriptNoticeKey } from "../lib/controllerNotices";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

const unresolvedKey = "notice.refPathUnresolved";
const notFoundKey = "notice.refPathNotFound";

// 三语键齐全且非空。
for (const [dict, label] of [[en, "en"], [zh, "zh"], [zhTW, "zh-TW"]] as Array<[Record<string, string>, string]>) {
  assert.ok((dict[unresolvedKey] ?? "").length > 0, `${label} dict must carry a non-empty ${unresolvedKey}`);
  assert.ok((dict[notFoundKey] ?? "").length > 0, `${label} dict must carry a non-empty ${notFoundKey}`);
}

// code → 文案映射生效，token 原样进文案（含 @、含空格），无双 @。
const unresolvedText = localizedNoticeText(`@C:\\Program Files\\x.txt — the reference could not be resolved to a readable local path; the file was not injected into this turn (the message itself was sent)`, "ref_path_unresolved");
assert.equal(unresolvedText, en[unresolvedKey].replace("{token}", "@C:\\Program Files\\x.txt"));
assert.ok(!unresolvedText.includes("@@"), "localized copy must not double the @ prefix");
assert.ok(unresolvedText.includes("@C:\\Program Files\\x.txt"), "token with spaces must survive interpolation");

const notFoundText = localizedNoticeText(`@sub\\missing.txt — no file or directory exists at this path; the file was not injected into this turn (the message itself was sent)`, "ref_path_not_found");
assert.equal(notFoundText, en[notFoundKey].replace("{token}", "@sub\\missing.txt"));

// Text 形态漂移（无 " — " 分隔）→ 回落英文原文，token 不丢。
const drift = localizedNoticeText("@weird-token-without-separator", "ref_path_not_found");
assert.equal(drift, "@weird-token-without-separator");

// 两类提示都不进静默表——回合错误条必须可见。
for (const text of [unresolvedText, notFoundText]) {
  assert.equal(quietTranscriptNoticeKey(text), "", "path-miss notices must render in the transcript, never quiet-dropped");
}

// appendNoticeItem 通路：code 进条目、文案用映射结果。
const item = appendNoticeItem([], 0, "n0", "warn", `@sub\\missing.txt — no file or directory exists at this path; the file was not injected into this turn (the message itself was sent)`, undefined, "ref_path_not_found").items[0];
assert.equal(item.kind === "notice" && item.code, "ref_path_not_found");
assert.equal(item.kind === "notice" && item.text, en[notFoundKey].replace("{token}", "@sub\\missing.txt"));

console.log("  PASS  @path-miss notices localize with the token interpolated (2 codes x 3 locales, no double @, never quiet)");
