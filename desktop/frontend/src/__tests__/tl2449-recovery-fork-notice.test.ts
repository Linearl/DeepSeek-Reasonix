// Run: tsx src/__tests__/tl2449-recovery-fork-notice.test.ts
//
// tl2449: a diverged recovery fork must stop being silent. The 20261223 field
// shape: the fork switched the user onto a version holding none of the pre-fork
// history while the transcript panel dropped the fork notice (quiet table) and
// the divergence toast claimed "all content has been preserved". The notice now
// speaks from the user's seat (R0) with the history range (R2) and a real
// switch-back entry (R3), two-way copy (A3), three locales (R5).

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";

import { appendNoticeItem, divergedForkNoticeReadings, historyNoticeItems, localizedNoticeText } from "../lib/controllerNotices";
import { preloadLocale } from "../lib/i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

// tl2116 懒加载：裸 tsx 直跑环境先落定 en 字典，t() 才返回真实文案。
await preloadLocale("en");

const here = dirname(fileURLToPath(import.meta.url));
const rendererSource = readFileSync(resolve(here, "../components/useTranscriptRowRenderer.tsx"), "utf8");

// The exact Detail shape the Go emission attaches (internal/control/controller.go,
// tl2449 block). Format drift silences the disclosure — pinned here on purpose.
const forkDetail = "snapshot_messages=1 disk_messages=42350 conflict_kind=diverged";

// --- readings parser ----------------------------------------------------

assert.deepEqual(divergedForkNoticeReadings(forkDetail), { snapshotMessages: 1, diskMessages: 42350 }, "Go Detail shape parses into readings");
assert.equal(divergedForkNoticeReadings(undefined), undefined, "missing detail yields no readings");
assert.equal(divergedForkNoticeReadings("conflict_kind=diverged"), undefined, "detail without both counts yields no readings (stays quiet, no placeholders)");
console.log("  PASS  fork readings parse the Go Detail shape and refuse partial data");

// --- A1/B1: the disclosure renders in the transcript flow ----------------

const disclosed = appendNoticeItem([], 0, "n0", "warn", "session changed on disk; unsaved local transcript was saved as a conflict copy", forkDetail, "session_recovery_forked").items[0];
assert.equal(disclosed.kind, "notice", "diverged fork notice is not dropped by the quiet table");
assert.equal(disclosed.kind === "notice" && disclosed.level, "warn", "diverged fork notice stays warn-level");
assert.equal(disclosed.kind === "notice" && disclosed.action, "view_versions", "diverged fork notice carries the view_versions switch-back action");
assert.ok(disclosed.kind === "notice" && disclosed.text.includes("does not include the 42350 messages from before the fork"), `missing history is said outright: ${disclosed.kind === "notice" ? disclosed.text : ""}`);
assert.ok(disclosed.kind === "notice" && disclosed.text.includes("holds 1 "), "current-version message count is reported");
assert.ok(disclosed.kind === "notice" && !disclosed.text.includes("{"), "copy is fully interpolated");
console.log("  PASS  diverged fork with readings renders the missing-history disclosure with a view_versions action");

// B1 red proof: the same notice WITHOUT readings keeps the legacy quiet face.
// If the exemption is widened to all forked notices, the disclosed assertion
// above still holds but this guard keeps the legacy face pinned; if the
// exemption is removed (re-quieted), the disclosed assertions go red.
const legacyQuiet = appendNoticeItem([], 0, "n1", "warn", "session changed on disk; unsaved local transcript was saved as a conflict copy", undefined, "session_recovery_forked");
assert.equal(legacyQuiet.items.length, 0, "readings-less forked notice stays quiet (legacy face preserved)");
console.log("  PASS  readings-less forked notice keeps the legacy quiet face");

// --- A3/B2: two-way copy ------------------------------------------------

// B2 red proof: the two directions are pinned against each other. Inverting
// the snapshot<disk judgment flips both assertions; forcing always-missing or
// always-neutral breaks one of them.
const neutral = localizedNoticeText("session changed on disk; unsaved local transcript was saved as a conflict copy", "session_recovery_forked", "snapshot_messages=42350 disk_messages=1 conflict_kind=diverged");
assert.ok(neutral.includes("holds 42350"), "non-missing direction reports the counts");
assert.ok(!neutral.includes("does not include"), "non-missing direction must not claim missing history");
const equal = localizedNoticeText("session changed on disk; unsaved local transcript was saved as a conflict copy", "session_recovery_forked", "snapshot_messages=3 disk_messages=3 conflict_kind=diverged");
assert.ok(!equal.includes("does not include"), "equal counts take the neutral branch, not the missing branch");
console.log("  PASS  two-way copy: missing vs neutral is driven by the reading comparison");

// --- hydration parity ----------------------------------------------------

const rebuilt = historyNoticeItems({ role: "notice", content: "session changed on disk; unsaved local transcript was saved as a conflict copy", code: "session_recovery_forked", level: "warn", detail: forkDetail } as Parameters<typeof historyNoticeItems>[0], "h0")[0];
assert.equal(rebuilt.kind === "notice" && rebuilt.action, "view_versions", "rebuilt history fork notice keeps the switch-back action");
assert.ok(rebuilt.kind === "notice" && rebuilt.text.includes("does not include the 42350 messages from before the fork"), "rebuilt history fork notice keeps the missing-history copy");
console.log("  PASS  hydrated fork notice renders the same disclosure");

// --- A5/B4 + A6: locale parity and entry-name parity ---------------------

// B4 red proof: removing either new key (or an edited divergedToast) from any
// locale breaks the parity assertions below.
const newKeys = ["recovery.noticeForkedMissingHistory", "recovery.noticeForkedDiverged", "recovery.divergedToast", "recovery.inspectLineage"] as const;
for (const [name, dict] of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
  for (const key of newKeys) {
    const value = (dict as Record<string, string>)[key];
    assert.ok(typeof value === "string" && value.trim() !== "", `${name} locale carries ${key}`);
  }
  const missing = (dict as Record<string, string>)["recovery.noticeForkedMissingHistory"];
  const neutralCopy = (dict as Record<string, string>)["recovery.noticeForkedDiverged"];
  assert.ok(missing.includes("{snapshotMessages}") && missing.includes("{diskMessages}"), `${name} missing-history copy interpolates both readings`);
  assert.ok(neutralCopy.includes("{snapshotMessages}") && neutralCopy.includes("{diskMessages}"), `${name} neutral copy interpolates both readings`);
}
// R0 red proof: the old "everything is preserved" claim must be gone from the
// divergence toast in every language.
const misleading = ["所有内容均已保留", "所有內容均已保留", "All content has been preserved"];
for (const [name, dict] of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
  const toast = (dict as Record<string, string>)["recovery.divergedToast"];
  for (const phrase of misleading) {
    assert.ok(!toast.includes(phrase), `${name} divergedToast drops the misleading claim "${phrase}"`);
  }
}
// A6: the action button label key is the same one the history panel uses; the
// explicit view_versions branch must sit before the forked-code consolidate
// fallback (order flip pinned — a regression hands the fork notice a wrong
// consolidate handler with a mismatched label).
const viewVersionsIdx = rendererSource.indexOf('row.item.action === "view_versions" && onViewVersions');
const consolidateIdx = rendererSource.indexOf('row.item.code === "session_recovery_forked" && onConsolidateRecovery');
assert.ok(viewVersionsIdx >= 0 && consolidateIdx >= 0 && viewVersionsIdx < consolidateIdx, "explicit view_versions action wins over the forked-code consolidate fallback");
console.log("  PASS  three locales carry the fork keys, drop the misleading claim, and keep entry-name parity");

console.log("\ntl2449 recovery fork disclosure: all assertions passed");
