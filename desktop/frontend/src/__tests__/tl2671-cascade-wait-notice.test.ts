// Run: tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2671-cascade-wait-notice.test.ts
//
// tl2671 (tl2644 leftover, tl2521 A-3 frontend half): the delegated cascade
// wait — the ask forwarded to the task source session — used to fall through
// to the backend's raw English line because "cascade_ask_wait" had no entry
// in noticeCodeKeys and no locale copy. Break-glass reds pinned here:
// ① the code maps in all three locales (delete the noticeCodeKeys entry →
//    localizedNoticeText degrades to the raw backend code line → these red);
// ② the three dictionaries carry the notice + composer-strip keys (drop any
//    key → these red);
// ③ the Go emitter still spells the code the frontend maps (rename it on the
//    Go side and the FE key becomes dead copy → red);
// ④ the snapshot gate discriminates the delegated wait (waiting_user, no
//    answerable panel) from a local ask (same status, pendingPrompt=true).

import { readFileSync } from "node:fs";
import { join } from "node:path";
import { preloadLocale, tFor } from "../lib/i18n";
import { appendNoticeItem, localizedNoticeText } from "../lib/controllerNotices";
import { selectCascadeWaitStall, type RuntimeState } from "../lib/runtimeStateStore";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string): void {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

// The backend face at the emission point (internal/control/turn_events.go,
// markCascadeWaitBegin): an English long sentence as Text, a Chinese line as
// Detail. Neither may leak through when the code is mapped.
const BACKEND_TEXT = "cascade · 1 prompt(s) forwarded to task source sentinel-7 — the turn waits for the source's decision (bounded); not stuck";
const BACKEND_DETAIL = "已转交任务来源会话处理。可按 Esc 或停止本轮来取消等待。";

// ① code → localized copy in all three locales (break-glass: no mapping →
// the backend English line falls through verbatim → red). localizedNoticeText
// speaks through the non-reactive t() mirror (currentLocale, "en" in tests —
// LocaleProvider is what flips it in the app), so the end-to-end path is
// pinned on en (the code→key map is locale-independent — one table), while
// the zh/zh-TW dictionary faces are pinned through tFor explicitly.
{
  await preloadLocale("en");
  const en = localizedNoticeText(BACKEND_TEXT, "cascade_ask_wait", BACKEND_DETAIL);
  const enT = tFor("en");
  ok(en === enT("notice.cascadeAskWait"), `en: cascade_ask_wait maps to the dictionary line → ${en}`);
  ok(!en.includes("cascade ·"), "en: never the raw backend line");
  ok(!/\{\w+\}/.test(en), "en: no raw {placeholder} survives");
  ok(en.includes("parent session"), "en: copy names the parent-session approval");
  ok(en.includes("10 min"), "en: copy carries the ~10 min bound (DefaultCascadeAskWait 口径)");
  for (const [locale, mustInclude] of [
    ["zh", "上级会话审批"],
    ["zh-TW", "上級會話審批"],
  ] as const) {
    await preloadLocale(locale);
    const tl = tFor(locale);
    const text = tl("notice.cascadeAskWait");
    ok(!text.includes("cascade ·") && text !== "notice.cascadeAskWait", `${locale}: dictionary line present → ${text}`);
    ok(text.includes(mustInclude), `${locale}: copy names the parent-session approval (“${mustInclude}”)`);
    ok(text.includes("10"), `${locale}: copy carries the ~10 min bound (DefaultCascadeAskWait 口径)`);
    ok(text.includes("Esc"), `${locale}: copy names the cancellable exit`);
  }
  // The live append path localizes too (appendNoticeItem is the notice entry).
  const item = appendNoticeItem([], 0, "n0", "info", BACKEND_TEXT, BACKEND_DETAIL, "cascade_ask_wait").items[0];
  ok(item.kind === "notice" && item.text === enT("notice.cascadeAskWait"), "the append path maps the code to the dictionary line");
  ok(item.kind === "notice" && item.detail === BACKEND_DETAIL, "the backend detail line stays attached (dual track)");
  // Break-glass drill: an unmapped code keeps the backend line verbatim (the
  // degraded face this task removes — the same face a reverted map would
  // restore for cascade_ask_wait).
  ok(localizedNoticeText(BACKEND_TEXT, "cascade_ask_wait_unknown", BACKEND_DETAIL) === BACKEND_TEXT, "an unmapped code keeps the backend text (降级面保持可辨)");
}

// ② three dictionaries carry every tl2671 key; the banner interpolates
// {elapsed} cleanly (drop any key from any locale → red).
{
  await preloadLocale("en");
  const keys = ["notice.cascadeAskWait", "composer.cascadeWaitBanner", "composer.cascadeWaitElapsedMinutes", "composer.cascadeWaitElapsedUnder"] as const;
  const [{ zh }, { zhTW }, { en }] = await Promise.all([
    import("../locales/zh"),
    import("../locales/zh-TW"),
    import("../locales/en"),
  ]);
  const dicts: Array<[string, Record<string, string>]> = [["zh", zh], ["zh-TW", zhTW], ["en", en]];
  for (const [name, dict] of dicts) {
    for (const key of keys) {
      const value = dict[key];
      ok(typeof value === "string" && value.length > 0, `${name}: ${key} is present`);
    }
  }
  for (const [name, tl] of [["zh", tFor("zh")]] as const) {
    const banner = tl("composer.cascadeWaitBanner", { elapsed: tl("composer.cascadeWaitElapsedMinutes", { n: 3 }) });
    ok(banner.includes("3 分钟") && !/\{\w+\}/.test(banner), `${name}: banner interpolates {elapsed} → ${banner}`);
    ok(banner.includes("可先做别的"), `${name}: banner says the user may do something else`);
  }
  const enT = tFor("en");
  ok(enT("composer.cascadeWaitElapsedMinutes", { n: 3 }) === "3 min", "en: elapsed grain renders “3 min”");
  ok(enT("composer.cascadeWaitElapsedUnder") === "under 1 min", "en: sub-minute grain renders “under 1 min”");
}

// ③ the Go emitter still spells the code the frontend maps (a Go-side rename
// would strand the FE key as dead copy → red).
{
  const goSrc = readFileSync(join(import.meta.dirname, "../../../../internal/control/turn_events.go"), "utf-8");
  ok(/Code:\s*"cascade_ask_wait"/.test(goSrc), "Go still emits the cascade_ask_wait code the FE dictionary maps");
}

// ④ the snapshot gate: delegated wait vs local ask vs every other status.
{
  const base: RuntimeState = {
    schemaVersion: 1, runtimeEpoch: "e", revision: 1, phase: "executing", running: true,
    turnId: "t1", turnStatus: "waiting_user", turnEventSeq: 1, pendingPrompt: false,
    cancelRequested: false, cancellable: true, backgroundJobs: 0, activity: "thinking",
  };
  ok(selectCascadeWaitStall(base) === true, "waiting_user + no pending prompt → the delegated wait face");
  ok(selectCascadeWaitStall({ ...base, pendingPrompt: true }) === false, "waiting_user + pending prompt → a local ask (panel on screen), not the strip");
  for (const status of ["in_progress", "interrupted", "recovery_required", "done", ""]) {
    ok(selectCascadeWaitStall({ ...base, turnStatus: status }) === false, `turnStatus=${status || "(empty)"} → no strip`);
  }
  ok(selectCascadeWaitStall(undefined) === false, "a missing projection lights nothing");
}

process.stdout.write(`\ntl2671-cascade-wait-notice: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
