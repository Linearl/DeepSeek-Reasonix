// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1924-time-format-consolidation.test.ts
//
// tl1924 (选项 B 中等档): 时间/时长格式化 5 档唯一真相源收口断言与源码级防复发门禁。
//   - 真相源 1: lib/durationFormat.ts (formatDurationLabel / formatCompactDurationMs / formatRelativeAgeLabel)
//   - 真相源 2: lib/messageTimestamp.ts (formatMessageTimestamp / formatCalendarDate / formatDayLabel / formatTimestampMs / formatIsoTimestamp)

import assert from "node:assert/strict";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, it } from "node:test";
import type { Translator } from "../lib/i18n";
import { formatCompactDurationMs, formatDurationLabel, formatRelativeAgeLabel } from "../lib/durationFormat";
import { formatDayLabel, formatIsoTimestamp, formatTimestampMs, resolveTimestampLocale } from "../lib/messageTimestamp";
import { formatGoalWorkTime } from "../lib/goalRuntime";
import { resetCountdown } from "../lib/opencodeGoUsage";
import { formatRelativeTime, isCronExpr } from "../custom/features/heartbeat/heartbeat.presentation";
import type { HeartbeatTranslator } from "../custom/features/heartbeat/heartbeat.i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

function stubTranslator(dict: Record<string, string>): Translator {
  return ((key: keyof typeof en, vars?: Record<string, string | number>) => {
    let out: string = dict[key as string] ?? String(key);
    if (vars) {
      for (const [k, v] of Object.entries(vars)) out = out.replaceAll(`{${k}}`, String(v));
    }
    return out;
  }) as Translator;
}

const tEn = stubTranslator(en as unknown as Record<string, string>);
const tZh = stubTranslator(zh as unknown as Record<string, string>);
const tZhTW = stubTranslator(zhTW as unknown as Record<string, string>);

describe("tl1924 tier 2: formatCompactDurationMs (ToolCard settled duration)", () => {
  it("guards negative and non-finite inputs to empty string", () => {
    assert.equal(formatCompactDurationMs(-1, tEn), "");
    assert.equal(formatCompactDurationMs(Number.NaN, tEn), "");
    assert.equal(formatCompactDurationMs(Number.POSITIVE_INFINITY, tEn), "");
    assert.equal(formatCompactDurationMs(Number.NEGATIVE_INFINITY, tEn), "");
  });

  it("renders sub-second durations in ms and promotes 999.6ms cleanly to 1.0s (anti-regression dual)", () => {
    assert.equal(formatCompactDurationMs(0, tEn), "0ms");
    assert.equal(formatCompactDurationMs(42, tZh), "42ms");
    assert.equal(formatCompactDurationMs(450, tZhTW), "450ms");
    assert.equal(formatCompactDurationMs(999, tEn), "999ms");
    assert.equal(formatCompactDurationMs(999.6, tEn), "1.0s");
    assert.equal(formatCompactDurationMs(999.6, tZh), "1.0秒");
  });

  it("renders 1s~<60s with 1 decimal localized (zero bare English in zh/zh-TW) and promotes 59950ms to 1m 0s", () => {
    assert.equal(formatCompactDurationMs(1000, tEn), "1.0s");
    assert.equal(formatCompactDurationMs(1234, tEn), "1.2s");
    assert.equal(formatCompactDurationMs(1234, tZh), "1.2秒");
    assert.equal(formatCompactDurationMs(12345, tZh), "12.3秒");
    assert.equal(formatCompactDurationMs(12345, tZhTW), "12.3秒");
    assert.equal(formatCompactDurationMs(59_949, tEn), "59.9s");
    // Dual case: 59950ms must NOT emit "60.0s" / "60.0秒".
    assert.equal(formatCompactDurationMs(59_950, tEn), "1m 0s");
    assert.equal(formatCompactDurationMs(59_950, tZh), "1分0秒");
  });

  it("transitions seamlessly to formatDurationLabel at >=60s (no raw ms cliff)", () => {
    assert.equal(formatCompactDurationMs(83_421, tEn), formatDurationLabel(83, tEn));
    assert.equal(formatCompactDurationMs(83_421, tZh), "1分23秒");
    assert.equal(formatCompactDurationMs(83_421, tZhTW), "1分23秒");
    assert.equal(formatCompactDurationMs(3_661_000, tZh), "1小时1分1秒");
    assert.equal(formatCompactDurationMs(3_661_000, tZhTW), "1小時1分1秒");
    assert.equal(formatCompactDurationMs(90_000_000, tZh), "1天1小时");
  });
});

describe("tl1924 tier 3: relative time convergence (heartbeat.presentation -> durationFormat)", () => {
  it("heartbeat.formatRelativeTime matches formatRelativeAgeLabel across bands and locales", () => {
    const now = 1_795_000_000_000;
    const cases = [0, 5, 59, 60, 12 * 60, 2 * 3600 + 7 * 60, 3 * 86400];
    for (const [label, translator] of [["en", tEn], ["zh", tZh], ["zh-TW", tZhTW]] as const) {
      for (const seconds of cases) {
        const viaHeartbeat = formatRelativeTime(now - seconds * 1000, now, translator as unknown as HeartbeatTranslator);
        const viaSingleSource = formatRelativeAgeLabel(seconds, translator);
        assert.equal(viaHeartbeat, viaSingleSource, `${label} @ ${seconds}s`);
      }
    }
    // Dual cases proving the old heartbeat drift (<1m -> just now, hour band dropping minutes) is gone.
    assert.equal(formatRelativeTime(now - 5_000, now, tZh as unknown as HeartbeatTranslator), "5秒前");
    assert.equal(formatRelativeTime(now - (2 * 3600 + 7 * 60) * 1000, now, tZh as unknown as HeartbeatTranslator), "2小时7分钟前");
  });

  it("preserves heartbeat business semantics untouched", () => {
    assert.equal(isCronExpr("0 9 * * 1-5"), true);
    assert.equal(isCronExpr("99 * * * *"), false);
  });
});

describe("tl1924 tier 4: formatDayLabel and app-locale timestamps", () => {
  it("buckets today / yesterday / YYYY-MM-DD deterministically across three locales", () => {
    const now = new Date(2026, 11, 2, 15, 0, 0); // local 2026-12-02 15:00
    const todayMs = new Date(2026, 11, 2, 9, 30, 0).getTime();
    const yesterdayMs = new Date(2026, 11, 1, 22, 15, 0).getTime();
    const olderMs = new Date(2026, 10, 30, 8, 0, 0).getTime();
    const futureMs = new Date(2026, 11, 3, 1, 0, 0).getTime();

    assert.equal(formatDayLabel(todayMs, tEn, now), "Today");
    assert.equal(formatDayLabel(yesterdayMs, tEn, now), "Yesterday");
    assert.equal(formatDayLabel(olderMs, tEn, now), "2026-11-30");

    assert.equal(formatDayLabel(todayMs, tZh, now), "今天");
    assert.equal(formatDayLabel(yesterdayMs, tZh, now), "昨天");
    assert.equal(formatDayLabel(olderMs, tZh, now), "2026-11-30");

    assert.equal(formatDayLabel(todayMs, tZhTW, now), "今天");
    assert.equal(formatDayLabel(yesterdayMs, tZhTW, now), "昨天");
    assert.equal(formatDayLabel(olderMs, tZhTW, now), "2026-11-30");

    assert.equal(formatDayLabel(futureMs, tZh, now), "今天");
    assert.equal(formatDayLabel(0, tZh, now), "");
    assert.equal(formatDayLabel(Number.NaN, tZh, now), "");
  });

  it("maps app locale to BCP-47 tags for formatTimestampMs / formatIsoTimestamp", () => {
    assert.equal(resolveTimestampLocale("en"), "en");
    assert.equal(resolveTimestampLocale("zh"), "zh-CN");
    assert.equal(resolveTimestampLocale("zh-TW"), "zh-TW");
    const ms = Date.parse("2026-12-01T15:04:05Z");
    assert.equal(formatTimestampMs(ms, "zh"), new Date(ms).toLocaleString("zh-CN"));
    assert.equal(formatIsoTimestamp("2026-12-01T15:04:05Z", "zh-TW"), new Date(ms).toLocaleString("zh-TW"));
  });
});

describe("tl1924 tier 1 & 5: goalRuntime & resetCountdown three-locale + <1m fix", () => {
  it("formatGoalWorkTime outputs localized duration labels without bare English", () => {
    assert.equal(formatGoalWorkTime(0, tZh), "0秒");
    assert.equal(formatGoalWorkTime(45_000, tZh), "45秒");
    assert.equal(formatGoalWorkTime(12 * 60_000, tZh), "12分0秒");
    assert.equal(formatGoalWorkTime((1 * 60 + 5) * 60_000, tZhTW), "1小時5分0秒");
  });

  it("resetCountdown routes through formatDurationLabel and never shows 0m for <1m", () => {
    const now = Date.parse("2026-12-01T12:00:00Z");
    assert.equal(resetCountdown("", now, tZh), "");
    assert.equal(resetCountdown("2026-12-01T11:59:00Z", now, tZh), "");
    // Dual cases: <1m used to render "0m".
    assert.equal(resetCountdown("2026-12-01T12:00:00.200Z", now, tZh), "1秒");
    assert.equal(resetCountdown("2026-12-01T12:00:30Z", now, tZh), "30秒");
    assert.equal(resetCountdown("2026-12-01T12:00:30Z", now, tEn), "30s");
    assert.equal(resetCountdown("2026-12-01T12:42:00Z", now, tZh), "42分0秒");
    assert.equal(resetCountdown("2026-12-01T15:12:00Z", now, tZh), "3小时12分0秒");
    assert.equal(resetCountdown("2026-12-01T15:12:00Z", now, tZhTW), "3小時12分0秒");
    assert.equal(resetCountdown("2026-12-03T16:00:00Z", now, tZh), "2天4小时");
  });
});

describe("tl1924 source-level consolidation guard (anti-drift)", () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const srcRoot = resolve(here, "..", "..", "src");

  function walk(dir: string): string[] {
    const out: string[] = [];
    for (const entry of readdirSync(dir)) {
      const full = join(dir, entry);
      if (statSync(full).isDirectory()) {
        if (entry === "__tests__" || entry === "node_modules" || entry === "wailsjs") continue;
        out.push(...walk(full));
      } else if (/\.tsx?$/.test(entry) && !/\.test\.tsx?$/.test(entry)) {
        out.push(full);
      }
    }
    return out;
  }

  function stripLineComments(src: string): string {
    return src
      .split(/\r?\n/)
      .map((line) => line.replace(/^\s*\/\/.*$/, ""))
      .join("\n");
  }

  const files = walk(srcRoot);
  const rel = (f: string) => f.replace(/\\/g, "/").slice(srcRoot.replace(/\\/g, "/").length + 1);

  it("no bare toLocaleDateString() calls remain under src", () => {
    const offenders = files
      .filter((f) => /\.toLocaleDateString\s*\(/.test(stripLineComments(readFileSync(f, "utf8"))))
      .map(rel);
    assert.deepEqual(offenders, [], `bare toLocaleDateString found in: ${offenders.join(", ")}`);
  });

  it("no bare Date.toLocaleString() calls without locale remain under src", () => {
    const pattern = /(?:new Date\([^)]*\)|\b(?:date|sentAt|collabSentAt|at)\b|\)\!)\s*\.toLocaleString\s*\(\s*\)/;
    // tl2167 属性卡 formatRemoteMtime 用裸 toLocaleString()（文件管理器惯例的
    // OS-locale 显示；rot154 批4 登记例外+产品侧换 formatTimestampMs 候选单列
    // 候拍板——本件测试面零产品改动，漂移实体在交付报告挂账）。
    const exempt = new Set(["components/RemotePanel.tsx"]);
    const offenders = files
      .filter((f) => pattern.test(stripLineComments(readFileSync(f, "utf8"))) && !exempt.has(rel(f)))
      .map(rel);
    assert.deepEqual(offenders, [], `bare Date.toLocaleString() found in: ${offenders.join(", ")}`);
  });

  it("no private duplicate dayLabel implementations remain under src", () => {
    const offenders = files
      .filter((f) => {
        const code = stripLineComments(readFileSync(f, "utf8"));
        return /^\s*function\s+dayLabel\s*\(/m.test(code)
          || (/const\s+dayLabel\s*=/.test(code) && !/formatDayLabel/.test(code));
      })
      .map(rel);
    assert.deepEqual(offenders, [], `duplicate dayLabel implementation found in: ${offenders.join(", ")}`);
  });

  it("TabOverviewPanel no longer imports heartbeat and routes through durationFormat", () => {
    const src = readFileSync(resolve(srcRoot, "components/TabOverviewPanel.tsx"), "utf8");
    assert.ok(!src.includes("features/heartbeat"), "TabOverviewPanel must not cross-import heartbeat");
    assert.ok(src.includes("formatRelativeAgeLabel"), "TabOverviewPanel must use formatRelativeAgeLabel");
  });

  it("consolidated main surfaces route through durationFormat / messageTimestamp", () => {
    const durationConsumers = [
      "components/StatusBar.tsx",
      "components/CapsulePanel.tsx",
      "lib/goalRuntime.ts",
      "components/ToolCard.tsx",
      "lib/opencodeGoUsage.ts",
      "custom/features/heartbeat/heartbeat.presentation.ts",
    ];
    for (const r of durationConsumers) {
      const src = readFileSync(resolve(srcRoot, r), "utf8");
      assert.ok(src.includes("durationFormat"), `${r} must import from lib/durationFormat`);
    }
    const forkReleases = readFileSync(resolve(srcRoot, "components/ForkReleasesList.tsx"), "utf8");
    assert.ok(forkReleases.includes("formatCalendarDate"), "ForkReleasesList must use formatCalendarDate");

    const dayLabelConsumers = [
      "components/HistoryPanel.tsx",
      "App.tsx",
      "components/SessionWallPanel.tsx",
    ];
    for (const r of dayLabelConsumers) {
      const src = readFileSync(resolve(srcRoot, r), "utf8");
      assert.ok(src.includes("formatDayLabel"), `${r} must use formatDayLabel`);
    }
  });
});
