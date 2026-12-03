// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1960-sidebar-compact-time.test.ts
//
// tl1960 验收 harness —— 左侧项目栏会话时间精简（最高单位 + 去「前」），
// 完整时间移入现有 hover 面：
//  ① 行内紧凑脸 topicActivityCompactLabel：三语段位钉死——
//     - 「刚刚」/秒级保持 1299 原脸（任务书 non-goals：保持现状不变）；
//     - 分钟/小时/天 → 只留最高单位、不含「前」/“ago”/更小单位
//       （「1小时43分钟前」→「1小时」，任务书表格逐行对应）；
//     - 零/负/非法时间戳 → 空串（topicActivityLabel 同款契约）。
//  ② hover 完整绝对时间 topicActivityExactTimeLabel：日期+时分（「2026-12-03
//     11:06」），手工拼接（1012/1547 契约：三语逐字节一致，无美式斜杠/AM/PM）；
//     0/NaN → 空串；两位补零。
//  ③ classic 悬浮卡 model：metaLine 仍带「前」完整相对时间（词表未动）+
//     exactTime 升级为日期时分——「完整时间移入现有悬浮卡片」且零新组件。
//  ④ 静态守卫：只改左侧项目栏行内脸——ProjectTree 行换用 compact/exact，
//     SessionWallPanel（会话墙）等其余调用面仍走 topicActivityLabel 原词表。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import type { Translator } from "../lib/i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

import {
  projectTreeTopicHoverCardModel,
  topicActivityCompactLabel,
  topicActivityExactTimeLabel,
  topicActivityLabel,
} from "../lib/projectTreeTopic";
import type { ProjectNode } from "../lib/types";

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
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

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

console.log("\ntl1960 sidebar compact time: highest-unit row face + full hover time");

// ── ① 行内紧凑脸：三语段位 ─────────────────────────────────────────
{
  const now = Date.now();
  const bands: Array<[number, string, string, string]> = [
    // [秒, en, zh, zh-TW]
    [0, "just now", "刚刚", "剛剛"], // <1s：保持现状
    [30, "30s ago", "30秒前", "30秒前"], // 秒级：保持现状（含「前」，non-goals 明示不动）
    [25 * 60, "25m", "25分钟", "25分鐘"], // 分钟级：去「前」
    [60 * 60 + 43 * 60, "1h", "1小时", "1小時"], // 小时+分钟 → 只留最高单位
    [16 * 3600 + 48 * 60, "16h", "16小时", "16小時"],
    [3 * 3600 + 8 * 60, "3h", "3小时", "3小時"],
    [13 * 86400, "13d", "13天", "13天"], // 天级：本来就是单单位，去「前」
    [85 * 86400, "85d", "85天", "85天"],
  ];
  for (const [seconds, en_, zh_, tw_] of bands) {
    const ms = now - seconds * 1000;
    eq(topicActivityCompactLabel(ms, tEn), en_, `compact en @${seconds}s → ${en_}`);
    eq(topicActivityCompactLabel(ms, tZh), zh_, `compact zh @${seconds}s → ${zh_}`);
    eq(topicActivityCompactLabel(ms, tZhTW), tw_, `compact zh-TW @${seconds}s → ${tw_}`);
  }

  // 任务书实例抽查：紧凑脸绝不含「前」、不含被省略的次级单位。
  const mixed = topicActivityCompactLabel(now - (60 * 60 + 43 * 60) * 1000, tZh);
  ok(!mixed.includes("前") && !mixed.includes("分钟"), `zh hour band drops 「前」 and the minute unit (got: ${mixed})`);
  const mixedEn = topicActivityCompactLabel(now - (60 * 60 + 43 * 60) * 1000, tEn);
  ok(!mixedEn.includes("ago") && !mixedEn.includes("m "), `en hour band drops "ago" and the minute unit (got: ${mixedEn})`);

  // 零/负 → 空串（与 topicActivityLabel 同款契约）。
  eq(topicActivityCompactLabel(0, tZh), "", "compact zero/unknown renders empty");
  eq(topicActivityCompactLabel(-5, tZh), "", "compact negative renders empty");

  // 时间计算不动：同输入下 compact 与原词表取整口径一致（同一 ms→s quantize）。
  const ms = now - (2 * 3600 + 7 * 60) * 1000;
  eq(topicActivityCompactLabel(ms, tZh), "2小时", "compact face quantizes ms→s like the 1299 vocabulary");
  eq(topicActivityLabel(ms, tZh), "2小时7分钟前", "original full vocabulary untouched (hover face keeps 「前」)");
}

// ── ② hover 完整绝对时间：日期+时分 ────────────────────────────────
{
  const ms = new Date(2026, 11, 3, 11, 6).getTime(); // local 2026-12-03 11:06
  eq(topicActivityExactTimeLabel(ms), "2026-12-03 11:06", "exact time splices date + HH:mm");
  const pad = new Date(2026, 0, 5, 9, 7).getTime(); // local 2026-01-05 09:07
  eq(topicActivityExactTimeLabel(pad), "2026-01-05 09:07", "month/day/hour/minute all zero-padded");
  eq(topicActivityExactTimeLabel(0), "", "zero timestamp renders empty");
  eq(topicActivityExactTimeLabel(Number.NaN), "", "NaN timestamp renders empty");
}

// ── ③ classic 悬浮卡 model：完整相对（带「前」）+ 完整绝对共存 ──────
{
  const now = Date.now();
  const node: ProjectNode = {
    key: "topic:x",
    kind: "topic",
    label: "会话甲",
    root: "D:/workspace/proj-alpha",
    topicId: "topic-x",
    lastActivityAt: now - (60 * 60 + 43 * 60) * 1000,
  };
  const card = projectTreeTopicHoverCardModel(node, tZh, "Proj Alpha");
  ok(card.metaLine.includes("1小时43分钟前"), `hover meta line keeps the full relative label with 「前」 (got: ${card.metaLine})`);
  ok(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/.test(card.exactTime), `hover exactTime upgraded to date+HH:mm (got: ${card.exactTime})`);
  eq(card.exactTime, topicActivityExactTimeLabel(node.lastActivityAt ?? 0), "hover exactTime single-sourced through topicActivityExactTimeLabel");
}

// ── ④ 静态守卫：只改左侧项目栏行内脸 ───────────────────────────────
{
  const here = fileURLToPath(new URL(".", import.meta.url));
  const treeSrc = readFileSync(`${here}../components/ProjectTree.tsx`, "utf8");
  ok(
    treeSrc.includes("topicActivityCompactLabel(activityAt, t)") &&
      treeSrc.includes("topicActivityExactTimeLabel(activityAt)"),
    "ProjectTree row face uses the compact label and hover face uses the exact-time label",
  );
  ok(
    !treeSrc.includes("topicActivityDateLabel"),
    "ProjectTree no longer consumes the date-only label (fully moved to date+HH:mm)",
  );
  const topicSrc = readFileSync(`${here}../lib/projectTreeTopic.ts`, "utf8");
  ok(
    topicSrc.includes("const exactTime = activityAt ? topicActivityExactTimeLabel(activityAt) : \"\";"),
    "classic hover card model feeds the exact-time label into the existing card",
  );
  // 其余调用面不动：会话墙仍走完整词表（任务书 non-goals：只改左侧项目栏）。
  const wallSrc = readFileSync(`${here}../components/SessionWallPanel.tsx`, "utf8");
  ok(
    wallSrc.includes("topicActivityLabel"),
    "SessionWallPanel (session wall) keeps the full vocabulary — untouched surface",
  );
  // 三语 compact 键齐备。
  ok(
    zh["time.relative.compact.minutes"] === "{m}分钟" &&
      zhTW["time.relative.compact.hours"] === "{h}小時" &&
      en["time.relative.compact.days"] === "{d}d",
    "zh / zh-TW / en compact keys all present",
  );
}

console.log(`\ntl1960: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
