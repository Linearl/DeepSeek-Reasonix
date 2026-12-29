// Task 359 acceptance (lab navigation, four requirements):
//  Q1-A  intro = collapsed top banner (default closed), single entry — the old
//        bottom section is gone;
//  Q2①   groups collapsed by default, header is a toggle with an on-count;
//  Q2③   sticky group directory: click jumps to the group AND auto-expands it;
//  ③     "disabled items last" top switch — on = enabled first (stable sort),
//        off = source order; persisted in localStorage (page preference only,
//        no experimental_* chain); switch semantics untouched;
//  ④     task 353 sticky-rail guards stay green (run alongside this file).
//
// Run: npx tsx src/__tests__/task359-lab-navigation.test.tsx

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { zh } from "../locales/zh";
import { en } from "../locales/en";
import { zhTW } from "../locales/zh-TW";
import { scrollBehavior } from "../lib/motion";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

const lab = readFileSync(fileURLToPath(new URL("../components/ExperimentalLabSection.tsx", import.meta.url)), "utf8");
const panel = readFileSync(fileURLToPath(new URL("../components/SettingsPanel.tsx", import.meta.url)), "utf8") + "\n" + lab;
const intro = readFileSync(fileURLToPath(new URL("../components/ForkFeaturesIntro.tsx", import.meta.url)), "utf8");

console.log("\ntask 359 lab navigation");

// Q1-A: entry default-collapsed, single entry point (task 379: the open state
// now hosts the large dialog instead of the inline banner).
ok(/const \[introOpen, setIntroOpen\] = useState\(false\)/.test(panel), "intro entry state defaults to CLOSED (dialog not open)");
ok(panel.includes("aria-expanded={introOpen}"), "entry exposes aria-expanded");
ok(panel.includes("{introOpen ? <ForkFeaturesIntroDialog t={t} onClose={() => setIntroOpen(false)} /> : null}"), "intro dialog mounts only while open");
{
  const calls = panel.match(/<ForkFeaturesIntro/g) ?? [];
  ok(calls.length === 1, `exactly ONE ForkFeaturesIntro mount point (got ${calls.length}) — no double entry`);
  // 任务 764（用户 0325 裁决）：顶部带计数筛选 chips 已删除（与 toc 双入口
  // 去重，保下面那组）；intro 入口仍在 rail 目录之上（顶部横幅位置）。
  const idx = panel.indexOf("<ForkFeaturesIntro");
  const tocIdx = panel.indexOf('experimental-rail__toc');
  const navIdx = panel.indexOf("</nav>");
  ok(idx > 0 && idx < tocIdx && tocIdx < navIdx, "mount sits above the rail toc (top banner position)");
  ok(!panel.includes("experimental-lab__chip"), "top filter chips removed (764: one chip row left on the page — the toc)");
}
ok(!/<input\b|<select\b|type="checkbox"|type="radio"/.test(intro), "ForkFeaturesIntro itself still has no form controls (task 282 contract)");

// Q2①: groups collapsed by default + header toggle with count.
// 任务 764：初始化器多了搜索直达分支——无 focusEntry 时仍空集（契约不变）。
ok(/useState<ReadonlySet<LabGroupKey>>\(\(\) => \{\s*if \(!focusEntry\) return new Set<LabGroupKey>\(\);/.test(panel), "expandedGroups starts EMPTY without a focus entry = every group collapsed by default");
ok(panel.includes("aria-expanded={expanded}"), "group header is a real toggle (aria-expanded)");
ok(panel.includes("const expanded = expandedGroups.has(g.key);") && panel.includes("{expanded ? items.map((feature)"), "items render only while the group is expanded");
ok(panel.includes('t("settings.labGroup.onCount"') && panel.includes("const onCount ="), "group header shows the enabled count via the onCount key");

// Q2③: sticky directory — click jumps AND auto-expands.
ok(panel.includes("experimental-rail__toc"), "group directory rendered inside the rail (sticky via task 132/353 rail)");
ok(lab.includes("onClick={() => jumpToGroup(g.key)}"), "directory item click routes to jumpToGroup");
const jump = (lab.match(/  const jumpToGroup = \(key: LabGroupKey\) => \{([\s\S]*?)\r?\n  \};/)?.[1] ?? "")
  .replace(/\/\/[^\n]*/g, "");
const expandAt = jump.indexOf("setExpandedGroups((prev) => (prev.has(key) ? prev : new Set(prev).add(key)));");
const frameAt = jump.indexOf("requestAnimationFrame(() => {");
const scrollAt = jump.indexOf('document.getElementById(`lab-group-${key}`)?.scrollIntoView({ block: "start", behavior: scrollBehavior() });');
const groupClass = lab.indexOf('className="experimental-lab__group-title experimental-lab__group-toggle"');
const groupButton = lab.slice(lab.lastIndexOf("<button", groupClass), lab.indexOf("</button>", groupClass));
const groupId = 'id={`lab-group-${g.key}`}';
const hasAnchor = (button: string) => button.split(/\r?\n/).some((line) => line.trim() === groupId);
ok(groupClass >= 0 && hasAnchor(groupButton), "the real group toggle owns the DOM id");
ok(!hasAnchor(groupButton.replace(groupId, "")) && !hasAnchor('data-testid={`lab-group-${g.key}`}'),
  "a test-only data-testid cannot stand in for the jump target");
ok(expandAt >= 0 && frameAt > expandAt, "jump expands the target group before scheduling the scroll");
ok(lab.includes('import { scrollBehavior } from "../lib/motion"') && frameAt >= 0 &&
  scrollAt > frameAt && scrollAt < jump.indexOf("});", frameAt) && jump.match(/scrollIntoView\(/g)?.length === 1,
  "jump scrolls once to the selected group id at block start using the motion preference");

// tl2442: a user can change the OS preference without reopening the lab.
const previousWindow = Object.getOwnPropertyDescriptor(globalThis, "window");
let reduce = false;
try {
  Object.defineProperty(globalThis, "window", { configurable: true, value: {
    matchMedia: (query: string) => ({ matches: reduce && query === "(prefers-reduced-motion: reduce)" }),
  } });
  ok(scrollBehavior() === "smooth", "normal motion keeps smooth group navigation");
  reduce = true;
  ok(scrollBehavior() === "auto", "reduced motion jumps directly to the group");
  reduce = false;
  ok(scrollBehavior() === "smooth", "the next jump honors a live switch back to normal motion");
} finally {
  if (previousWindow) Object.defineProperty(globalThis, "window", previousWindow);
  else Reflect.deleteProperty(globalThis, "window");
}

// ③: enabled-first switch — display order only, persisted, bidirectional.
ok(panel.includes('role="switch"') && panel.includes("aria-checked={enabledFirst}"), "order switch rendered with switch semantics");
ok(panel.includes("useState<boolean>(") && panel.includes('getItem("reasonix.lab.enabledFirst") === "1"'), "switch state initializes from localStorage (survives restart)");
ok(panel.includes('setItem("reasonix.lab.enabledFirst"'), "switch writes back to localStorage");
ok(panel.includes("const items = enabledFirst ? [...filtered].sort((a, b) => Number(b.on) - Number(a.on)) : filtered;"), "on = stable enabled-first sort, off = source order (bidirectional)");
{
  // Scope the check to this switch's own wiring (the panel legitimately calls
  // SetExperimental* for OTHER lab switches): the enabledFirst setter body and
  // the order-toggle element must not touch the experimental chain.
  const setterStart = panel.indexOf("const setEnabledFirstPref");
  const setterBody = setterStart >= 0 ? panel.slice(setterStart, setterStart + 400) : "";
  const toggleStart = panel.indexOf('className={`experimental-lab__order-toggle');
  const toggleBody = toggleStart >= 0 ? panel.slice(toggleStart, toggleStart + 500) : "";
  ok(
    setterBody.length > 0 && toggleBody.length > 0 && !setterBody.includes("SetExperimental") && !toggleBody.includes("SetExperimental"),
    "order switch does NOT ride the experimental_* chain (display-only preference)",
  );
}

// Locale keys in all three languages (task 359 set + task 361 split the
// order-switch caption into on/off state keys).
for (const [name, dict] of [["zh", zh], ["en", en], ["zh-TW", zhTW]] as const) {
  const keys = ["settings.labGroup.onCount", "settings.lab.enabledFirst.on", "settings.lab.enabledFirst.off", "settings.lab.tocLabel"];
  const missing = keys.filter((k) => !(k in dict));
  ok(missing.length === 0, `locale ${name} carries all 4 task-359/361 keys`);
}
ok(String(zh["settings.labGroup.onCount"]) === "{n} 开", "zh count format keeps the {n} placeholder");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
