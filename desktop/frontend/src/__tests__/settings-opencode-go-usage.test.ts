// Run: tsx src/__tests__/settings-opencode-go-usage.test.ts
//
// Task 163 — OpenCode Go usage card (source guards + formatting): the
// render-table entry exists (81/123 lost-save lesson), the three locales
// ship the same key set, and the countdown/note helpers behave.
// tl1487 四组 — the switch is REMOVED (「不提供开关、始终打开」).
// tl2465 — the lab「用量监测」card shell is REMOVED entirely (用户 20261224
// 拍板「用量监测直接干掉吧」): no lab row, no pane branch, no display-shell
// card. The sidebar card owns the always-on query with only the 799
// provider-family gate left; this suite guards the moved wiring whole and
// that the settings/lab side keeps zero query and zero shell residue.

import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";
import { resetCountdown, usageNoteText } from "../lib/opencodeGoUsage";

let passed = 0;
let failed = 0;
function ok(condition: unknown, label: string) {
  if (condition) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
// 45381165f(任务1134)后 usageMonitoring 卡(开关门+ErrorBoundary+Go 行)在
// ExperimentalLabSection;tl2465 卡壳整体移除后拼接源只应零残留(负钉)——
// 拼接读源(1134 判例),union/pane/键摘除负钉在拼接源上仍成立。
const panel = (readFileSync(join(root, "components/SettingsPanel.tsx"), "utf8")
  + readFileSync(join(root, "components/ExperimentalLabSection.tsx"), "utf8")).replace(/\n\s*/g, " ");
const sidebar = readFileSync(join(root, "components/OpenCodeGoUsageSidebarCard.tsx"), "utf8").replace(/\n\s*/g, " ");
const styles = readFileSync(join(root, "styles.css"), "utf8");
const bridge = readFileSync(join(root, "lib/bridge.ts"), "utf8");
const en = readFileSync(join(root, "locales/en.ts"), "utf8");
const zh = readFileSync(join(root, "locales/zh.ts"), "utf8");
const zhTW = readFileSync(join(root, "locales/zh-TW.ts"), "utf8");

// ── render table + union + detail wiring ────────────────────────────────────
{
  // tl2465：卡壳整体移除后布局数据零残留（回潮即红）——observability 组只剩
  // runtimeObservability/logManagement/tasklistPanel 三卡。
  const { LAB_LAYOUT_DEFAULT_DATA } = await import("../lab/labLayoutDefault");
  const obs = LAB_LAYOUT_DEFAULT_DATA.groups.find((g: { key: string }) => g.key === "observability");
  ok(!(obs!.entries.some((e: { id: string }) => e.id === "usageMonitoring")),
    "NEGATIVE: no usageMonitoring entry in the layout (tl2465 壳移除, 回潮即红)");
  const memberIds = LAB_LAYOUT_DEFAULT_DATA.groups.flatMap((g: { entries: Array<{ members?: Array<{ id: string }> }> }) =>
    g.entries.flatMap((e) => e.members?.map((m: { id: string }) => m.id) ?? []));
  ok(!memberIds.includes("opencodeGoUsage") && !memberIds.includes("glmPlanUsage"),
    "NEGATIVE: no glmPlanUsage/opencodeGoUsage member row in the layout (81/123 lesson: the query wiring moved to the sidebar)");
}

// ── 任务 800：卡内明细与专属布局退役 ──────────────────────────────────────
// settings 卡走 settings-field 默认双列（说明左/开关右），163/337/346 三代
// 卡内专属布局样式与明细行样式全部删净。
ok(!styles.includes(".settings-field--opencode-usage"),
  "the task 346/337 single-column override class is retired from the CSS (任务 800)");
ok(!styles.includes("opencode-go-usage__") && !styles.includes(".opencode-go-usage "),
  "the in-card usage detail styles (rows/percent/reset/note/refresh) are gone (任务 800)");
ok(styles.includes("grid-template-columns: minmax(180px, 260px) minmax(320px, 1fr)"),
  "the shared settings-field grid (copy left / control right) still carries the switch row");

ok(!panel.includes('{selected === "usageMonitoring" && (') && !panel.includes('| "opencodeGoUsage"') && !panel.includes('| "usageMonitoring"'),
  "tl2465：the merged-card pane branch and both union ids are retired (回潮即红)");
ok(!panel.includes("experimentalOpenCodeGoUsage") && !panel.includes("SettingsOpenCodeGoUsageCard"),
  "tl1487+tl2465: the switch wiring and the display-shell card are both gone from the pane");
ok(bridge.includes("GetOpenCodeGoUsage(baseUrl: string): Promise<") && !bridge.includes("SetExperimentalOpenCodeGoUsage"),
  "tl1487: bridge keeps the query and drops the retired setter");

// ── 任务 800→tl2465：设置侧零查询——明细权威位在侧栏卡（783），family 门在侧栏（799）──
ok(!panel.includes("GetOpenCodeGoUsage"),
  "tl2465: the settings/lab side keeps zero usage query — the sidebar card is the only consumer");
ok(sidebar.includes("app.GetOpenCodeGoUsage(OPENCODE_GO_OFFICIAL_BASE)") && !sidebar.includes("labFlagEnabled") && !sidebar.includes("labFlags") && sidebar.includes('family !== "opencode-go"'),
  "tl1487: the sidebar card owns the always-on query with only the provider-family gate (the lab switch gate is gone)");

// ── malformed wire payloads can never crash render (opencodefix) ───────────
// The Go side used to marshal a nil Tiers slice as "tiers": null and render
// threw TypeError: null.find. The remaining settings-family consumer (tl2465
// 起唯一的明细渲染方) must normalize through Array.isArray (covers null
// AND non-array shapes like an object).
ok(sidebar.includes("Array.isArray(usage?.tiers) ? usage.tiers : []") && sidebar.includes("tiers.find((tier) => tier.window === key)"),
  "the sidebar render lookup normalizes null and non-array wire tiers payloads");

// ── formatting helpers ──────────────────────────────────────────────────────
const now = Date.parse("2026-09-25T12:00:00Z");
eqCountdown("", "", "empty iso stays empty");
eqCountdown("not-a-date", "", "invalid iso stays empty");
eqCountdown("2026-09-25T11:00:00Z", "", "past reset shows nothing");
eqCountdown("2026-09-25T12:00:30Z", "30s", "under a minute renders seconds instead of 0m (tl1924)");
eqCountdown("2026-09-25T12:00:00.200Z", "1s", "sub-second remaining rounds up to 1s (tl1924)");
eqCountdown("2026-09-25T12:42:00Z", "42m 0s", "under an hour routes through formatDurationLabel");
eqCountdown("2026-09-25T15:12:00Z", "3h 12m 0s", "under a day routes through formatDurationLabel");
eqCountdown("2026-09-27T16:00:00Z", "2d 4h", "over a day renders days+hours");

const t = (key: string) => key;
assert.equal(usageNoteText("", t), "", "empty note renders nothing");
assert.equal(usageNoteText("no-subscription", t), "settings.opencodeGoUsage.note.noSubscription", "403 maps to the entitlement note");
assert.equal(usageNoteText("auth-failed", t), "settings.opencodeGoUsage.note.authFailed", "401 maps to the auth note");
assert.equal(usageNoteText("no-key", t), "settings.opencodeGoUsage.note.noKey", "missing key maps to its own note");
ok(true, "note mapping covers 403/401/no-key distinctly");

// ── three locales ship the same key set ─────────────────────────────────────
// tl2465：settings.opencodeGoUsageHint 随卡壳退役出字典（唯一消费方=已删的
// 设置侧展示行）；功能键三语保留。
const keys = [
  "settings.opencodeGoUsage",
  "settings.opencodeGoUsage.window.rolling",
  "settings.opencodeGoUsage.window.weekly",
  "settings.opencodeGoUsage.window.monthly",
  "settings.opencodeGoUsage.resetsIn",
  "settings.opencodeGoUsage.refresh",
  "settings.opencodeGoUsage.note.noKey",
  "settings.opencodeGoUsage.note.noSubscription",
  "settings.opencodeGoUsage.note.authFailed",
  "settings.opencodeGoUsage.note.unsupported",
  "settings.opencodeGoUsage.note.failed",
  "settings.opencodeGoUsage.note.empty",
];
for (const key of keys) {
  ok(en.includes(`"${key}"`), `en ships ${key}`);
  ok(zh.includes(`"${key}"`), `zh ships ${key}`);
  ok(zhTW.includes(`"${key}"`), `zh-TW ships ${key}`);
}

// ── the no-key note carries setup guidance (task 337 acceptance ③) ─────────
// The card must tell users where to put the key: Settings → Model services →
// OpenCode Go (the configured connection they already saw), plus the env var.
const noKeyLine = (source: string) => (source.match(/"settings\.opencodeGoUsage\.note\.noKey":\s*"([^"]+)"/) ?? [])[1] ?? "";
ok(/设置\s*→\s*模型服务\s*→\s*OpenCode Go/.test(noKeyLine(zh)) && noKeyLine(zh).includes("OPENCODE_GO_API_KEY"),
  "zh no-key note points at Settings → Model services → OpenCode Go and the env var");
ok(/設定\s*→\s*模型服務\s*→\s*OpenCode Go/.test(noKeyLine(zhTW)) && noKeyLine(zhTW).includes("OPENCODE_GO_API_KEY"),
  "zh-TW no-key note carries the same guidance");
ok(/Settings → Model services → OpenCode Go/.test(noKeyLine(en)) && noKeyLine(en).includes("OPENCODE_GO_API_KEY"),
  "en no-key note carries the same guidance");

// ── tl2465: the shell copy is fully retired ────────────────────────────────
// The single-column override (task 337/346) and the whole lab shell row are
// gone: no pane source may consume the retired shell keys, and the sidebar
// card remains the only consumer of the live key set (任务 800 的去重/介绍位
// 断言随卡壳移除一并退役——回潮负钉由 task783 套守护).
ok(!panel.includes('t("settings.usageMonitoringHint")') && !panel.includes('t("settings.glmPlanUsageHint")') && !panel.includes('t("settings.opencodeGoUsageHint")'),
  "tl2465: no pane row consumes the retired shell hint keys (回潮即红)");
ok(sidebar.includes('t("settings.opencodeGoUsage")'),
  "the sidebar card keeps its live title key (功能键零连坐)");

function eqCountdown(iso: string, expected: string, label: string) {
  const actual = resetCountdown(iso, now);
  if (actual === expected) ok(true, `countdown: ${label}`);
  else ok(false, `countdown: ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

assert.ok(passed >= 60, `expected at least 60 checks, got ${passed} (tl1487 四组 -6 switch-label checks; tl2465 壳面断言换代为负钉)`);
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
