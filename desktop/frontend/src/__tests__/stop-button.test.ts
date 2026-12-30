// Run: tsx src/__tests__/stop-button.test.ts
// tl2567 停止简化: the stop button's view-state machine (pure helper).
// One click stops the current turn; the button reads 「正在停止」 for the
// whole bounded window, flips to 「状态待确认」 once the backend's single
// auto-finalization deadline (or the local confirmation bound) passes without
// a confirmed outcome, and holds 「已终止」 briefly after the turn ends.
// The click ladder (461-P7 L1/L2/L3) is retired — no countdown, no escalation
// faces, no "press again" copy. Backend mirror fields (stopLevel/stopDeadline)
// stay compatible: 1 = stop acknowledged, 3 = auto-finalization fired, 2 = a
// legacy backend's grace (rendered as stopping, never a countdown).
// tl1420/tl1847 presentation contract keeps holding: no text on the button,
// state-matched aria-label + hover title; unused legacy keys stay in the
// locales (防回滚).

import assert from "node:assert/strict";
import {
  stopButtonView,
  stopButtonTier,
  stopButtonLabelSpec,
  stopButtonCompactLabelSpec,
  stopButtonTitleSpec,
  STOP_COMPACT_LABEL_MAX_CHARS,
  STOP_SETTLE_LINGER_MS,
  STOP_UNCONFIRMED_ENVELOPE_MS,
} from "../lib/stopButton";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import { localizedNoticeText } from "../lib/controllerNotices";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

const NOW = 1_000_000;

// tl2567 破坏即红（对偶）：任何把点击次数升级带回视图机的改动——把重复点击
// 翻成 grace/force 档、或把停止中渲染成倒计时——都会让下面的「同一状态」
// 断言变红；把 unconfirmed 面撤掉（假装成功）会立刻踩中「不显示虚假成功」。

// Idle: no stop in flight.
ok(stopButtonView({ stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: null, running: true, now: NOW }).phase === "idle", "no stop → idle");
ok(stopButtonView({ stopLevel: 1, stopDeadlineUnix: 0, stopInitiatedAt: null, running: false, now: NOW }).phase === "idle", "a level without a running turn → idle");

// Backend acknowledged (level 1) without a local click reads stopping.
ok(stopButtonView({ stopLevel: 1, stopDeadlineUnix: 0, stopInitiatedAt: null, running: true, now: NOW }).phase === "stopping", "backend L1 without a local click reads stopping");

// A fresh local click reads stopping — and STAYS stopping however often the
// surface re-clicks: there is no armed/grace face to graduate into.
ok(stopButtonView({ stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: NOW - 400, running: true, now: NOW }).phase === "stopping", "0.4s after the click → stopping");
ok(stopButtonView({ stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: NOW - 1500, running: true, now: NOW }).phase === "stopping", "1.5s after the click → still stopping (no armed tier, no escalation)");
ok(stopButtonView({ stopLevel: 1, stopDeadlineUnix: (NOW + 20) / 1000, stopInitiatedAt: NOW - 1500, running: true, now: NOW }).phase === "stopping", "re-click past the old arm window keeps stopping (ladder retired)");

// The bounded window: inside the backend deadline the button keeps reading
// stopping regardless of the deadline value — no countdown face.
ok(stopButtonView({ stopLevel: 1, stopDeadlineUnix: (NOW + 14_300) / 1000, stopInitiatedAt: null, running: true, now: NOW }).phase === "stopping", "deadline in the future keeps stopping (no countdown face)");

// 状态待确认, face ①: the backend's deadline passed while the turn is still
// running — the view must not fake success and must not sit on 停止中 forever.
ok(stopButtonView({ stopLevel: 1, stopDeadlineUnix: NOW / 1000, stopInitiatedAt: null, running: true, now: NOW }).phase === "unconfirmed", "an expired backend deadline reads 状态待确认, never a stuck face");
// 状态待确认, face ②: the backend fired the auto-finalization (level 3, the
// legacy mirror value) while the turn has not ended yet.
ok(stopButtonView({ stopLevel: 3, stopDeadlineUnix: 0, stopInitiatedAt: null, running: true, now: NOW }).phase === "unconfirmed", "backend force-finalization (L3 mirror) reads 状态待确认 until the turn ends");
// 状态待确认, face ③: the local confirmation bound elapsed with the mirror
// still unescalated (wedged publish lane) — the same no-dead-view discipline.
{
  const shrunk = 1_000;
  ok(stopButtonView({ stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: NOW - shrunk - 1, running: true, now: NOW, unconfirmedAfterMs: shrunk }).phase === "unconfirmed", "tl2567 the local bound past 31s (test-shrunk) reads 状态待确认 (无界等待禁止)");
  ok(stopButtonView({ stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: NOW - shrunk + 1, running: true, now: NOW, unconfirmedAfterMs: shrunk }).phase === "stopping", "tl2567 inside the local bound keeps stopping");
  ok(stopButtonView({ stopLevel: 1, stopDeadlineUnix: 0, stopInitiatedAt: NOW - shrunk - 1, running: true, now: NOW, unconfirmedAfterMs: shrunk }).phase === "unconfirmed", "tl2567 the bound also applies with a stale backend L1 mirror");
  const envelopeCase = stopButtonView({ stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: NOW - STOP_UNCONFIRMED_ENVELOPE_MS - 1, running: true, now: NOW });
  ok(envelopeCase.phase === "unconfirmed", `tl2567 default bound (${STOP_UNCONFIRMED_ENVELOPE_MS}ms = 30s deadline + margin) reads 状态待确认 past the backend ceiling`);
  const settledNotUnconfirmed = stopButtonView({ stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: NOW - STOP_UNCONFIRMED_ENVELOPE_MS - 1, running: false, now: NOW, stopEverEngaged: true, stopSettledAt: NOW });
  ok(settledNotUnconfirmed.phase === "settled", "tl2567 a settled turn is untouched by the bound");
}

// A legacy backend's grace mirror (level 2) renders as plain stopping — the
// old-client field is compatible, but the new view never shows a countdown.
ok(stopButtonView({ stopLevel: 2, stopDeadlineUnix: (NOW + 5_000) / 1000, stopInitiatedAt: null, running: true, now: NOW }).phase === "stopping", "a legacy L2 grace mirror reads stopping (countdown face retired)");
ok(stopButtonView({ stopLevel: 2, stopDeadlineUnix: NOW / 1000, stopInitiatedAt: null, running: true, now: NOW }).phase === "unconfirmed", "a legacy L2 with an expired deadline reads 状态待确认, never 强制停止 · 0s");

// tl1420 L3 定格: settled hold after an engaged stop settles the turn…
const settled = stopButtonView({
  stopLevel: 1, stopDeadlineUnix: 0, stopInitiatedAt: null,
  running: false, now: NOW,
  stopEverEngaged: true, stopSettledAt: NOW - 600,
});
ok(settled.phase === "settled" && settled.countdownSeconds === null, "within the linger the button holds 已终止 (settled)");
// …and returns to idle once the hold expires (input restored).
const settledDone = stopButtonView({
  stopLevel: 1, stopDeadlineUnix: 0, stopInitiatedAt: null,
  running: false, now: NOW + STOP_SETTLE_LINGER_MS,
  stopEverEngaged: true, stopSettledAt: NOW,
});
ok(settledDone.phase === "idle", "after the linger the button is back to idle (unmounts)");
// A turn that ends without any stop engagement skips the hold entirely.
const naturalEnd = stopButtonView({
  stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: null,
  running: false, now: NOW, stopEverEngaged: false, stopSettledAt: NOW - 100,
});
ok(naturalEnd.phase === "idle", "a non-stop ending does not hold 已终止");
// Engagement missing → no hold even with a fresh settle stamp.
const stampWithoutEngagement = stopButtonView({
  stopLevel: 0, stopDeadlineUnix: 0, stopInitiatedAt: null,
  running: false, now: NOW, stopEverEngaged: false, stopSettledAt: NOW,
});
ok(stampWithoutEngagement.phase === "idle", "no engagement → settle stamp alone does not hold");
// A running turn never reads settled (the hold is a post-turn state only).
const runningNotSettled = stopButtonView({
  stopLevel: 1, stopDeadlineUnix: 0, stopInitiatedAt: null,
  running: true, now: NOW, stopEverEngaged: true, stopSettledAt: NOW - 100,
});
ok(runningNotSettled.phase === "stopping", "a running turn never shows settled");

// tl1420 → tl2567: state → CSS modifier class pairing (琥珀 / 待确认 / 定格).
ok(stopButtonTier("stopping") === "stopping", "stopping → stopping tier (琥珀+脉冲)");
ok(stopButtonTier("unconfirmed") === "unconfirmed", "unconfirmed → unconfirmed tier (虚线待确认)");
ok(stopButtonTier("settled") === "settled", "settled → settled tier");
ok(stopButtonTier("idle") === null, "idle keeps the resting look (no tier class)");

// tl1420: label spec — tl1847: not on the button; it feeds the aria-label so
// screen readers keep the full state text (三文案 preserved, ladder keys gone
// from the mapping).
ok(stopButtonLabelSpec("stopping").key === "composer.stopStopping", "stopping aria reads 停止中…");
ok(stopButtonLabelSpec("unconfirmed").key === "composer.stopUnconfirmed", "unconfirmed aria reads 状态待确认 (no fake success)");
ok(stopButtonLabelSpec("settled").key === "composer.stopTerminated", "settled aria keeps reading 已终止 during the hold");
ok(stopButtonLabelSpec("idle").key === "composer.stopStopping", "idle falls back to the stopping label (button unmounts anyway)");

// tl1847: hover title spec — the on-button text moved here (state-matched
// hint copy; the component overrides it with 状态未知 under unknown). No hint
// may instruct another click.
ok(stopButtonTitleSpec("idle").key === "composer.stopNormal", "idle title reads the single-press semantics");
ok(stopButtonTitleSpec("stopping").key === "composer.stopStoppingHint", "stopping title reads the no-ladder note");
ok(stopButtonTitleSpec("unconfirmed").key === "composer.stopUnconfirmedHint", "unconfirmed title reads the auto-finalization note");
ok(stopButtonTitleSpec("settled").key === "composer.stopNormal", "settled title carries no click guidance during the hold");

// tl1582 按钮紧凑化 → tl1847: the compact tags no longer render anywhere (the
// button is text-free). The spec helpers stay to pin the live composer.stopCompact*
// i18n keys — the retired stopCompactGrace key stays in the locales (防回滚),
// so a rollback is a one-line revert. idle has no tag (the button unmounts).
ok(stopButtonCompactLabelSpec("idle") === null, "tl1582 idle has no compact tag");
ok(stopButtonCompactLabelSpec("stopping")?.key === "composer.stopCompactStopping", "tl1582 stopping → 停止中 tag");
ok(stopButtonCompactLabelSpec("unconfirmed")?.key === "composer.stopCompactStopping", "tl2567 unconfirmed shares the 停止中 compact tag (no ladder face)");
ok(stopButtonCompactLabelSpec("settled")?.key === "composer.stopCompactTerminated", "tl1582 settled → 终止 tag");

// tl1582 宽度实测（验收①：各段宽度 ≤ 按钮）。jsdom 没有布局引擎，宽度按
// 任务1033 判例用确定性代理：半角当量字符预算（CJK=2）× 11px 字号 ≈ 33px，
// 按钮物理上限 72px（styles.css max-width，含图标 12 + gap 5 + padding 18 +
// border 2）。断言三份 locale 的两段 compact tag 全部落在预算内——未来任何
// 一段文案加长即红，不会静默溢出；配合 CSS ellipsis 双保险。
const cjkUnits = (s: string): number =>
  [...s].reduce((n, ch) => n + (/[\u2E80-\u9FFF\uF900-\uFAFF\uFF01-\uFF60\u3000-\u303F]/.test(ch) ? 2 : 1), 0);
const compactKeys = [
  "composer.stopCompactStopping",
  "composer.stopCompactTerminated",
] as const;
for (const [localeName, dict] of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
  for (const key of compactKeys) {
    const rendered = dict[key];
    const units = cjkUnits(rendered);
    ok(units <= STOP_COMPACT_LABEL_MAX_CHARS, `tl1582 ${localeName} ${key} fits the width budget: "${rendered}" = ${units}/${STOP_COMPACT_LABEL_MAX_CHARS} half-width units`);
  }
}

// tl2567 文案红线：任何仍渲染的停止提示都不得引导连点或描述点击阶梯。
const noClickLadder = (text: string): boolean =>
  !/再次点击|再按|连点|press (the )?stop again|press stop again|点击两次|点击三次|click 2|click 3|逐级/.test(text);
for (const [localeName, dict] of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
  const liveKeys = [
    "composer.stopNormal",
    "composer.stopStoppingHint",
    "composer.stopUnconfirmed",
    "composer.stopUnconfirmedHint",
    "composer.stopUnconfirmedNotice",
    "composer.stopDeliveryFailed",
    "composer.stopStopping",
    "composer.stopTerminated",
    "composer.stopUnknownState",
  ] as const;
  for (const key of liveKeys) {
    ok(noClickLadder(dict[key]), `tl2567 ${localeName} ${key} carries no click-ladder guidance: "${dict[key]}"`);
  }
}

// tl1931 档②③: backend notice localization for stop_escalated &
// tool_watchdog_timeout. The grace level is retired with the ladder — only
// the force (auto-finalization) notice is produced, its copy names the
// executor's automatic finalization without any click guidance.
ok(
  localizedNoticeText("fallback", "tool_watchdog_timeout", "tool=ui_interact timeout=5m0s reason=watchdog_abandoned")
    .includes("ui_interact") &&
    localizedNoticeText("fallback", "tool_watchdog_timeout", "tool=ui_interact timeout=5m0s reason=watchdog_abandoned")
      .includes("5m0s"),
  "tl1931 tool_watchdog_timeout localizes with tool & timeout params",
);
ok(
  localizedNoticeText("fallback", "stop_escalated", "level=force") === en["notice.stopEscalatedForce"],
  "tl2567 stop_escalated level=force localizes to the auto-finalization copy",
);
ok(
  noClickLadder(en["notice.stopEscalatedForce"]) && noClickLadder(zh["notice.stopEscalatedForce"]) && noClickLadder(zhTW["notice.stopEscalatedForce"]),
  "tl2567 the force notice carries no click guidance (三语)",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
