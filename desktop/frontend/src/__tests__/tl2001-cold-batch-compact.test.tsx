import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

// tl2001 项目右键「一键压缩冷对话」：入口挂项目右键菜单、阈值挂压缩模型
// 下方「高级运行设置 - 冷压缩」折叠区（tl2037 改名区分同名折叠；UI 变更对
// 现有体验影响最小——不新增独立页面），
// 后台批次的结果走 coldBatchCompact:done 事件。本文件钉三层：
// ①三语文案齐全且非空（验收 1）②菜单项与事件链接线真实存在（破坏即红：
// 菜单 onSelect 断链/事件名漂移即红）③阈值拨盘的越界显式报错链（验收 3）。

const here = dirname(fileURLToPath(import.meta.url));

const PROJECT_TREE_KEYS = [
  "projectTree.coldBatchCompact",
  "projectTree.coldBatchCompactStarted",
  "projectTree.coldBatchCompactNoModel",
  "projectTree.coldBatchCompactRunning",
  "projectTree.coldBatchCompactDone",
  "projectTree.coldBatchCompactFailures",
] as const;

const SETTINGS_KEYS = [
  "settings.coldBatchAdvanced",
  "settings.coldBatchIdleHours",
  "settings.coldBatchIdleHoursHint",
  "settings.coldBatchMinKB",
  "settings.coldBatchMinKBHint",
] as const;

test("tl2001: menu + summary + threshold copy is present and non-empty in all three locales", () => {
  const dicts: Array<[string, Record<string, string>]> = [["en", en], ["zh", zh], ["zh-TW", zhTW]];
  for (const [name, dict] of dicts) {
    for (const key of [...PROJECT_TREE_KEYS, ...SETTINGS_KEYS]) {
      const value = (dict as Record<string, string>)[key];
      assert.ok(typeof value === "string" && value.trim().length > 0, `${name} missing empty copy for ${key}`);
    }
  }
  // 中文菜单文案与任务书命名一致（用户原话「一键压缩冷对话」）。
  assert.equal(zh["projectTree.coldBatchCompact"], "一键压缩冷对话");
  assert.equal(zhTW["projectTree.coldBatchCompact"], "一鍵壓縮冷對話");
  assert.equal(en["projectTree.coldBatchCompact"], "Compact cold conversations");
});

test("tl2001: the project context menu wires the batch entry to the backend call", () => {
  const source = readFileSync(resolve(here, "../components/ProjectTree.tsx"), "utf8");
  // 菜单项真实存在且只挂项目 scope（不做会话级入口——non-goals）。
  assert.match(source, /key: "cold-batch-compact"/, "menu item missing");
  assert.match(source, /label: t\("projectTree\.coldBatchCompact"\)/, "menu label key missing");
  assert.match(source, /app\.CompactColdSessionsForProject\(projectRoot \?\? node\.root\)/, "backend call missing");
  // 结果通知链：done 事件监听 + toast 摘要（含模型名插值）。
  assert.match(source, /onColdBatchCompactDone\(/, "done-event listener missing");
  assert.match(source, /t\("projectTree\.coldBatchCompactDone", \{ compacted: payload\.compacted/, "summary interpolation missing");
  // 门条件错误映射：未设置压缩模型 → 指路文案，不静默。
  assert.match(source, /msg\.includes\("no compact model"\)/, "no-compact-model error mapping missing");
});

test("tl2001: thresholds live in the advanced fold under the compaction model row", () => {
  const source = readFileSync(resolve(here, "../components/SettingsPanel.tsx"), "utf8");
  // 折叠区与压缩模型行同条件（experimentalCompactModel），形态沿用既有
  // settings-subagent-advanced <details>——不新增独立页面（UI 纪律）。
  assert.match(source, /<details className="settings-subagent-advanced">[\s\S]*?t\("settings\.coldBatchAdvanced"\)/, "advanced fold missing");
  assert.match(source, /app\.SetColdBatchCompactIdleHours\(/, "hours dial not wired");
  assert.match(source, /app\.SetColdBatchCompactMinBytes\(/, "size dial not wired");
  assert.match(source, /max=\{720\}/, "hours dial missing the 1..720 band marker");
  // 越界值不静默：setter 报错必须落到行内提示（role=status）。
  assert.match(source, /setColdBatchThresholdError\(String\(err\)\)/, "out-of-band refusal not surfaced");
  assert.match(source, /\{coldBatchThresholdError && <p role="status"/, "inline error row missing");
});

test("tl2001: the bridge contract covers the three new bindings with dev-mock stubs", () => {
  const source = readFileSync(resolve(here, "../lib/bridge.ts"), "utf8");
  for (const method of ["SetColdBatchCompactIdleHours", "SetColdBatchCompactMinBytes", "CompactColdSessionsForProject"]) {
    assert.match(source, new RegExp(`${method}\\(`), `AppBindings declaration missing: ${method}`);
  }
  assert.match(source, /async SetColdBatchCompactIdleHours\(\) \{\}/, "dev-mock stub missing: SetColdBatchCompactIdleHours");
  assert.match(source, /async SetColdBatchCompactMinBytes\(\) \{\}/, "dev-mock stub missing: SetColdBatchCompactMinBytes");
  assert.match(source, /async CompactColdSessionsForProject\(\) \{\}/, "dev-mock stub missing: CompactColdSessionsForProject");
  // 事件封装：real shell 走 EventsOn("coldBatchCompact:done")，mock 返回 no-op。
  assert.match(source, /EventsOn\("coldBatchCompact:done"/, "done event channel missing");
});
