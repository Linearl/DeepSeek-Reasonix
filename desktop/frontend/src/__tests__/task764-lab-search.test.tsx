// Task 764 acceptance (lab usability: settings search covers lab entries +
// double chip-row dedup):
//  ①  the settings nav search matches lab entry/member labels — searching
//      「心跳任务后台化」 (settings.heartbeatBackground) hits the lab tab
//      (searchTerms fed from the SAME resolved layout the rail renders);
//  ②  clicking the matched tab reaches the entry: the query rides onSelect,
//      findLabEntryIdByQuery maps it to the pane id, ExperimentalSection
//      preselects it, expands its group and scrolls the rail row into view;
//  ③  matching prefers layout order; member hits resolve to their parent
//      card; empty query / no hit → null (zero behavior);
//  ④  (dedup, user 0325 ruling) exactly one chip row remains on the lab page
//      — the rail toc (jump); the counted filter chips are gone with their
//      labFilter state and their dead CSS;
//  ⑤  zero new locale keys: search words come from the existing labelKeys in
//      all three languages (settings.heartbeatBackground pinned below).
//
// Run: npx tsx src/__tests__/task764-lab-search.test.tsx

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { zh } from "../locales/zh";
import { en } from "../locales/en";
import { zhTW } from "../locales/zh-TW";
import { findLabEntryIdByQuery } from "../lab/labLayout";
import { LAB_LAYOUT_DEFAULT_DATA } from "../lab/labLayoutDefault";
import type { DictKey } from "../locales/en";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const panel = readFileSync(fileURLToPath(new URL("../components/SettingsPanel.tsx", import.meta.url)), "utf8") + "\n" + readFileSync(fileURLToPath(new URL("../components/ExperimentalLabSection.tsx", import.meta.url)), "utf8") + "\n" + readFileSync(fileURLToPath(new URL("../lab/labPaneRegistry.ts", import.meta.url)), "utf8");
const nav = readFileSync(fileURLToPath(new URL("../components/SettingsNavigation.tsx", import.meta.url)), "utf8");
const styles = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");

/** Locale-backed translator matching the app's t() for dict keys. */
function translate(dict: Record<string, string>) {
  return (key: DictKey): string => dict[key] ?? key;
}

console.log("\ntask 764 lab search + chips dedup");

// ── ② wiring: query rides the nav click into a lab-entry preselect ─────────
ok(/onSelect: \(tab: SettingsTab, query\?: string\) => void;/.test(nav), "SettingsNavigation onSelect carries the query (764 signature)");
// tl1282: onClick 展开为多行块（先 commitQuery 记录检索历史，再转发查询词），
// 764 的转发语义不变，锚点改为按块内两条调用断言。
ok(nav.includes("commitQuery();") && nav.includes("onSelect(id, query);"), "nav item click forwards the current query");
// tl1791：初始化器随深链落位扩为 initialFocus lab 变体（无深链时仍 null，
// 764 语义零变化）——钉同步到新形态：状态本体 + 深链种子两行分别收口。
ok(panel.includes("const [pendingLabEntry, setPendingLabEntry] = useState<ExperimentFeatureId | null>(")
  && panel.includes('() => (initialFocus?.target === "lab" ? (initialFocus.entry as ExperimentFeatureId) : null),'),
  "pending lab entry state exists in SettingsPanel (tl1791: seeded from the lab deep-link focus, null when absent)");
// tl2088：selectTab 一次解析出卡 id + pane 行锚（findLabSearchHit），id 面
// 764 契约不变（成员/别名命中归父卡）；anchor 随件下传。
ok(panel.includes("findLabSearchHit(LAB_LAYOUT_FOR_SEARCH, query, t)"), "selectTab resolves the query to a lab hit via the shared layout");
ok(panel.includes("setPendingLabEntry((labHit?.id ?? null) as ExperimentFeatureId | null)"), "selectTab still feeds the resolved card id to the lab focus (764 id contract)");
ok(panel.includes("focusEntry={pendingLabEntry} focusAnchor={pendingLabAnchor}"), "ExperimentalSection receives the focus entry (and the tl2088 pane-row anchor)");
ok(panel.includes("focusEntry?: ExperimentFeatureId | null; focusAnchor?: string | null }"), "ExperimentalSection accepts focusEntry/focusAnchor (optional, zero behavior when absent)");
ok(panel.includes("id={`lab-entry-${feature.id}`}"), "rail rows carry per-entry anchor ids (scroll target for the focus jump)");
// tl2465 随件预存红收口（tl2432/tl2206 同款）：基线 f414d5681f 实证同红
// （探针树复跑 26/1/27 逐字节同读数）——tl2442 滚动统一把 behavior:"smooth"
// 换 scrollBehavior()（任务1134 后该滚动行宿主在 ExperimentalLabSection），
// 本断言漏跟=基点预存红，非本件引入。换代到现形态，断言语义不变
// （focus jump 仍把 rail 行滚入视野）。
ok(panel.includes("document.getElementById(`lab-entry-${focusEntry}`)?.scrollIntoView({ block: \"nearest\", behavior: scrollBehavior() })"),
  "focus jump scrolls the rail row into view");

// ① search terms share the rail's layout source (single source, yaml-fallback
// included) and feed the experimental tab's searchTerms.
ok(/const LAB_LAYOUT_FOR_SEARCH = resolveLabLayout\(labLayoutYaml, \{ allowedEntryIds: LAB_PANE_IDS \}\)\.layout;/.test(panel),
  "search layout resolves from the same yaml + pane whitelist as the rail");
ok(panel.includes(': id === "experimental" ? labSearchTerms : ""'), "experimental tab searchTerms = lab search terms");
ok(panel.includes("for (const member of entry.members ?? []) parts.push(t(member.labelKey), member.id);"),
  "search terms include member labels (merged-card members are searchable)");

// ── ③ matcher behavior on the built-in default layout ──────────────────────
{
  const tZh = translate(zh as Record<string, string>);
  const tEn = translate(en as Record<string, string>);
  // 任务 961：heartbeatBackground 并入「智能自动化」合并卡——成员命中返回
  // 父卡 id（成员没有独立 pane，父卡才是可打开面，764 契约不变）。
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "心跳任务后台化", tZh) === "smartAutomation",
    "「心跳任务后台化」 resolves to its parent merged card smartAutomation (zh)");
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "Heartbeat background mode", tEn) === "smartAutomation",
    "English label resolves to the same parent card (locale-driven, no extra word list)");
  // tl2002：compactModel（指定压缩模型）成员行随开关退役出卡——查询词换
  // pinnedIndex（置顶记忆索引化，tl1816 成员行；tl2039 随件换锚，契约不变：
  // 成员命中返回父卡）。
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "置顶记忆索引化", tZh) === "safetyCostControl",
    "member hit (置顶记忆索引化) resolves to its parent merged card");
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "  心跳任务后台化  ", tZh) === "smartAutomation",
    "query is trimmed (nav input whitespace tolerated)");
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "", tZh) === null && findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "   ", tZh) === null,
    "empty/blank query → null (zero behavior)");
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "绝对不存在的条目词", tZh) === null,
    "no hit → null (nav falls back to plain tab navigation)");
  // Disambiguation by layout order: a unique-but-common-word query must land
  // on the rail-first card mentioning it（tl1741：sessionCollab 退役，样例换
  // fullAccess「完全访问」——automation 组首卡）。
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "完全访问", tZh) === "fullAccess", "first rail match wins for ambiguous queries");
}

// ── ④ dedup: one chip row left, and it is the toc ──────────────────────────
ok(!panel.includes("experimental-lab__chip"), "no filter-chip markup left in SettingsPanel");
ok(!panel.includes("setLabFilter") && !panel.includes('labFilter === "all"'), "labFilter state fully removed (no zombie guard)");
ok(!styles.includes("experimental-lab__chip"), "dead chip CSS rules removed (no orphan selectors)");
ok(panel.includes("experimental-rail__toc") && panel.includes("onClick={() => jumpToGroup(g.key)}"),
  "the surviving chip row is the rail toc (jump + auto-expand, task 359 contract)");

// ── ⑤ zero new locale keys; the acceptance word exists in all three ────────
for (const [name, dict] of [["zh", zh], ["en", en], ["zh-TW", zhTW]] as const) {
  ok(typeof dict["settings.heartbeatBackground"] === "string", `locale ${name} carries settings.heartbeatBackground (search word source)`);
}
ok(!("settings.labGroup.all" in zh) && !("settings.labGroup.all" in en) && !("settings.labGroup.all" in zhTW),
  "dead settings.labGroup.all key removed from all three locales (764)");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
