import { formatGoalWorkTime } from "../lib/goalRuntime";
import type { Translator } from "../lib/i18n";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

function equal(actual: unknown, expected: unknown, label: string) {
  if (actual !== expected) throw new Error(`${label}: expected ${String(expected)}, got ${String(actual)}`);
}

function stubTranslator(dict: Record<string, string>): Translator {
  return ((key: string, vars?: Record<string, string | number>) => {
    let out = dict[key] ?? key;
    if (vars) {
      for (const [k, v] of Object.entries(vars)) out = out.replaceAll(`{${k}}`, String(v));
    }
    return out;
  }) as Translator;
}

const tZh = stubTranslator(zh as unknown as Record<string, string>);
const tZhTW = stubTranslator(zhTW as unknown as Record<string, string>);

equal(formatGoalWorkTime(undefined), "0s", "old payload without workDurationMs");
equal(formatGoalWorkTime(0), "0s", "zero duration");
equal(formatGoalWorkTime(45_000), "45s", "second duration");
equal(formatGoalWorkTime(42 * 60_000), "42m 0s", "minute duration (tl1924 unified)");
equal(formatGoalWorkTime((2 * 60 + 7) * 60_000), "2h 7m 0s", "hour duration (tl1924 unified)");
equal(formatGoalWorkTime(42 * 60_000, tZh), "42分0秒", "zh minute duration");
equal(formatGoalWorkTime((2 * 60 + 7) * 60_000, tZh), "2小时7分0秒", "zh hour duration");
equal(formatGoalWorkTime((2 * 60 + 7) * 60_000, tZhTW), "2小時7分0秒", "zh-TW hour duration");

console.log("goal runtime formatting: passed");
