// Run: node scripts/tsx-test.mjs src/__tests__/tl2432-cache-tuning-ui.test.ts
//
// tl2432 交付2+3 的 UI 面：状态徽章（已保存/使用中/尚未确认/失败）、MB
// 显示、驻留上限 0 = 恢复默认 24、重启提示只留在确需项（本卡已无）、活跃
// 驻留与回放缓存分开读回。文本断言读源（settings-cold-cache 先例），三语
// 互等做键集合比对。
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const lab = readFileSync(resolve(testDir, "../components/ExperimentalLabSection.tsx"), "utf8");
const css = readFileSync(resolve(testDir, "../styles.css"), "utf8");
const zh = readFileSync(resolve(testDir, "../locales/zh.ts"), "utf8");
const en = readFileSync(resolve(testDir, "../locales/en.ts"), "utf8");
const zhTW = readFileSync(resolve(testDir, "../locales/zh-TW.ts"), "utf8");

let passed = 0;
function ok(condition: unknown, label: string) {
  assert.ok(condition, label);
  passed++;
  process.stdout.write(`  PASS  ${label}\n`);
}

// ── 1. 状态徽章：四态齐、语义由文字承载、失败永不报已应用 ─────────────────────

ok(lab.includes("function TuningStatusBadge"), "the row-level status badge component exists");
ok(lab.includes("tuning-status-badge tuning-status-badge--${tone}"), "the badge renders the tone modifier class");
for (const tone of ["ok", "neutral", "warn", "danger"]) {
  ok(css.includes(`.tuning-status-badge--${tone}`), `badge tone ${tone} is themed`);
}
ok(lab.includes('role="status"'), "the badge is announced to screen readers (status not carried by color alone)");
ok(lab.includes('tuning-status-badge__dot'), "the badge carries a color dot (text + dot, not color alone)");
// 保存链状态机：pending → failed/saved，失败分支永不落「已保存」。
ok(lab.includes('[key]: "pending"') && lab.includes('okResult ? "saved" : "failed"'), "the save-state machine marks pending, then saved-or-failed from the apply result");
ok(lab.includes('if (st === "failed") return <TuningStatusBadge tone="danger"'), "a failed save renders the failed badge (never「已保存」)");

// ── 2. 使用中判定读生效值，不读表单声称 ────────────────────────────────────────

ok(lab.includes("function cacheTuningAppliedState"), "the applied-state helper exists");
ok(lab.includes("effectiveMaxResidentSessions() === tabsApplied") && lab.includes("effectiveHistoryBodyBudgetBytes() === bodySavedMb * 1048576"), "「使用中」compares the live effective budgets against the saved values");
ok(lab.includes("const tabsApplied = tabsSaved > 0 ? tabsSaved : 24;"), "resident 0 reads as the shipped default 24 (tl2311 budget-function semantics)");

// ── 3. 显示按 B-1 使用 MB，预算换算保持 1024² ────────────────────────────────────────────────────────────────

// Commit 014d47ce83 standardized the labels. Check each row as well as its byte conversion.
for (const [row, budget, effective] of [
  ["body", "bodySavedMb", "effectiveHistoryBodyBudgetBytes"],
  ["markdown", "markdownSavedMb", "effectiveMarkdownBudgetBytes"],
] as const) {
  const start = lab.indexOf(`tuningBadge("${row}",`);
  const end = lab.indexOf("</SettingsField>", start);
  ok(start >= 0 && end > start && (lab.slice(start, end).match(/<span>MB<\/span>/g) ?? []).length === 1,
    `${row} shows MB per the B-1 display convention`);
  ok(lab.includes(`${effective}() === ${budget} * 1048576`), `${row} still compares the binary byte budget`);
}
ok(!lab.includes("<span>MiB</span>"), "the tuning card follows the shared B-1 display convention");

// ── 4. 重启提示只留在确需项（本卡已无） ────────────────────────────────────────

ok(!lab.includes('t("settings.cacheTuning.restartHint")'), "the card-tail restart hint is gone from the tuning card");
ok(!zh.includes('"settings.cacheTuning.restartHint"') && !en.includes('"settings.cacheTuning.restartHint"') && !zhTW.includes('"settings.cacheTuning.restartHint"'), "the restartHint key is retired in all three locales");
for (const [file, text] of [["zh", zh], ["en", en], ["zh-TW", zhTW]] as const) {
  ok(
    text.includes('"settings.cacheTuning.dagCacheHint"') && /无需重启|no restart|無需重啟/.test(text.slice(text.indexOf('"settings.cacheTuning.dagCacheHint"'), text.indexOf('"settings.cacheTuning.dagCacheHint"') + 400)),
    `${file}: the replay-cache hint keeps its write-applies-no-restart wording`,
  );
}

// ── 5. 驻留 0 = 恢复默认 24（旧「不限制」文案三语清除） ─────────────────────────

ok(zh.includes("0 = 恢复默认 24") && zhTW.includes("0 = 恢復預設 24") && en.includes("0 = restore the default of 24"), "the tabs hint states 0 = restore default 24 in all three locales");
ok(!zh.includes("（0 = 不限制）") && !zhTW.includes("（0 = 不限制）") && !en.includes("(0 = unlimited)"), "the old unlimited wording is gone in all three locales");

// ── 6. 活跃驻留与回放缓存分开读回（各读各键、各写各 setter） ────────────────────

ok(lab.includes("app.SetExperimentalActiveTabResident(on)") && lab.includes("t(\"settings.activeTabResident\")"), "the residency row reads its own key and writes its own setter");
ok(lab.includes("app.SetSessionGraphCacheCapacity(v)") && lab.includes("s.sessionGraphCacheCapacity || 3"), "the replay-cache row reads the effective value and writes its own setter");
ok(!/SetSessionGraphCacheCapacity[\s\S]{0,200}SetTranscriptCacheTuning|SetTranscriptCacheTuning[\s\S]{0,200}SetSessionGraphCacheCapacity/.test(lab.slice(lab.indexOf("set-coldcache-card"))), "the replay cache writes through its own setter, never bundled into the budget push");

// ── 7. 三语互等：cacheTuning 键集合一致（含新增 status 族） ─────────────────────

function localeKeys(text: string): Set<string> {
  return new Set((text.match(/"settings\.cacheTuning[^"]*"/g) ?? []).map((k) => k.slice(1, -1)));
}
const zhKeys = localeKeys(zh);
const enKeys = localeKeys(en);
const twKeys = localeKeys(zhTW);
function diffKeys(a: Set<string>, b: Set<string>, al: string, bl: string): string[] {
  return [...a].filter((k) => !b.has(k)).map((k) => `${al}→${bl}: ${k}`);
}
const diffs = [...diffKeys(zhKeys, enKeys, "zh", "en"), ...diffKeys(enKeys, zhKeys, "en", "zh"), ...diffKeys(zhKeys, twKeys, "zh", "zh-TW"), ...diffKeys(twKeys, zhKeys, "zh-TW", "zh"), ...diffKeys(enKeys, twKeys, "en", "zh-TW"), ...diffKeys(twKeys, enKeys, "zh-TW", "en")];
ok(diffs.length === 0, `cacheTuning key sets are equal across zh/en/zh-TW${diffs.length ? ` — ${diffs.join("; ")}` : ""}`);
for (const key of ["settings.cacheTuning.status.inUse", "settings.cacheTuning.status.inUseDefaultLabel", "settings.cacheTuning.status.saved", "settings.cacheTuning.status.pending", "settings.cacheTuning.status.pendingTitle", "settings.cacheTuning.status.failed"]) {
  ok(zhKeys.has(key) && enKeys.has(key) && twKeys.has(key), `the status key ${key} exists in all three locales`);
}

process.stdout.write(`\n${passed} passed\n`);
