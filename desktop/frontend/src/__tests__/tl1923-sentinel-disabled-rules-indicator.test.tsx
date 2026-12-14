// Run: npx tsx src/__tests__/tl1923-sentinel-disabled-rules-indicator.test.tsx
// tl1923 验收③：[sentinel].disabled_rules 设置页常驻指示的 UI 面——
//  ① 「安全 / 成本控制」卡（safetyCostControl）内紧贴穿透封堵开关之下的一条
//     只读指示行：计数 label（{n} 插值）、人话列出禁用 id、空集合显示未禁用；
//  ② 只读：卡内零写入点（无 setter、无 Set* 调用），配置增删走 config.toml；
//  ③ 快照与桥接：settingsViewTypes + DesktopStartupSettingsView 双视图字段、
//     Go 侧双快照 struct + 双构建器赋值齐（both-views 纪律）；
//  ④ 三语 i18n：label/hint/empty 三键三语齐全。
// （transient 不落盘面与存量读侧过滤的回归矩阵在 desktop/sentinel_transient_notice_test.go
//   与 internal/boot/sentinel_disabled_rules_test.go、internal/control/turn_events_test.go。）

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import process from "node:process";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const frontendRoot = fileURLToPath(new URL("../..", import.meta.url));
const repoRoot = `${frontendRoot}/../..`;
const read = (rel: string) => readFileSync(`${frontendRoot}/${rel}`, "utf8");
const readRepo = (rel: string) => readFileSync(`${repoRoot}/${rel}`, "utf8");

const panel = [
  "src/components/SettingsPanel.tsx",
  "src/components/ExperimentalLabSection.tsx",
].map(read).join("");
const viewTypes = read("src/lib/settingsViewTypes.ts");
const startupTypes = read("src/lib/types.ts");
const zh = read("src/locales/zh.ts");
const en = read("src/locales/en.ts");
const zhTW = read("src/locales/zh-TW.ts");
const goSettingsApp = readRepo("desktop/settings_app.go");

console.log("\ntl1923 sentinel 禁用硬规则常驻指示（UI 面）");

// ① 卡内只读指示行，紧贴穿透封堵开关之下。
{
  const start = panel.indexOf('{selected === "safetyCostControl" && (');
  const end = panel.indexOf('{selected === "modelStrategy" && (');
  ok(start >= 0 && end > start, "safetyCostControl pane branch located");
  const card = start >= 0 && end > start ? panel.slice(start, end) : "";
  ok(card.includes('t("settings.sentinelDisabledRules"'),
    "card carries the indicator label key");
  ok(card.includes('t("settings.sentinelDisabledRulesHint")'),
    "indicator row keeps its own hint key");
  ok(card.includes('t("settings.sentinelDisabledRules.empty")'),
    "empty-set face key present (未禁用人话)");
  ok(card.includes("s.sentinelDisabledRules?.length ?? 0"),
    "row reads the snapshot set with empty fallback");
  ok(card.includes(".join(\", \")"),
    "disabled ids are listed in plain text (join, 人话列出 id)");
  // 只读：指示行块内零写入点。
  const rowStart = card.indexOf('testId="lab-readout-sentinelDisabledRules"');
  const rowEnd = card.indexOf("</SettingsField>", rowStart);
  const row = rowStart >= 0 && rowEnd > rowStart ? card.slice(rowStart, rowEnd) : "";
  ok(row.length > 0, "indicator row block located");
  ok(!/app\.Set[A-Za-z]+\(/.test(row), "indicator row has ZERO writers (read-only)");
  // 紧贴穿透封堵开关之下（同卡相邻成员行，零新增入口）。
  const guardEnd = card.indexOf("</SettingsField>", card.indexOf('t("settings.sentinelPenetrationGuard")'));
  ok(guardEnd >= 0 && rowStart > guardEnd && rowStart - guardEnd < 900,
    "indicator sits directly beneath the penetration-guard switch");
  ok(card.includes('data-testid="sentinel-disabled-rules-value"'),
    "value line carries a stable automation anchor");
}

// ② 视图字段与 Go both-views 链路。
for (const [name, src] of [["settingsViewTypes", viewTypes], ["types/DesktopStartup", startupTypes]] as const) {
  ok(src.includes("sentinelDisabledRules?: string[];"), `${name} declares the snapshot field`);
}
{
  // tl2058/tl2065：双视图结构迁 internal/desktop/settingsview/views.go（×2），
  // builder 留 settings_app.go（rot154 批4）。
  const goSettingsViewGo = readRepo("desktop/internal/desktop/settingsview/views.go");
  ok((goSettingsViewGo.match(/SentinelDisabledRules \[\]string `json:"sentinelDisabledRules,omitempty"`/g) ?? []).length === 2,
    "both Go snapshot structs (SettingsView + startup) carry the field");
  ok((goSettingsApp.match(/SentinelDisabledRules: append\(\[\]string\(nil\), cfg\.Sentinel\.DisabledRules\.\.\.\)/g) ?? []).length === 1,
    "Settings() builder populates the set");
  ok((goSettingsApp.match(/view\.SentinelDisabledRules = append\(\[\]string\(nil\), cfg\.Sentinel\.DisabledRules\.\.\.\)/g) ?? []).length === 1,
    "DesktopStartupSettings() builder populates the set");
  ok(!goSettingsApp.includes("SetSentinelDisabledRules"),
    "no setter exists (config semantics untouched, non-goal)");
}

// ③ 三语 i18n：label/hint/empty 三键三语齐全，label 带 {n} 计数插值。
for (const [name, src] of [["zh", zh], ["zh-TW", zhTW], ["en", en]] as const) {
  for (const key of ["settings.sentinelDisabledRules\"", "settings.sentinelDisabledRulesHint", "settings.sentinelDisabledRules.empty"]) {
    ok(src.includes(`"${key}`), `${name} carries ${key.replace(/"/g, "")}`);
  }
  ok(src.includes('"settings.sentinelDisabledRules": "') && /\{n\}/.test(src.split('"settings.sentinelDisabledRules": "')[1]?.split('"')[0] ?? ""),
    `${name} label interpolates the {n} count`);
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
