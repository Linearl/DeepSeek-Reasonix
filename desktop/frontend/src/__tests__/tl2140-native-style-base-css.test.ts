// Run: tsx src/__tests__/tl2140-native-style-base-css.test.ts
//
// Contract (tl2140, B 方案): native-style universal base layer.
//   ① .anchored-popover base skin (bg/border/radius/layered shadow) — every
//      AnchoredPopover consumer without its own skin stops rendering naked;
//      skinned consumers keep overriding via later/higher-specificity rules.
//   ② Element-group base skins for bare native elements (details/summary/
//      checkbox/table) — `:not([class])` scoping so classed instances (which
//      have their own rules) keep zero visual delta.
//   ③ select element-level base + tl1874 scoped-patch regression pins (the
//      audit's "missed-net" follow-up; failure-mode ⑥ cure-at-source).
//
// JSDOM has no layout engine, so these are static stylesheet assertions in
// the tool-recovery-panel-width-css.test.ts mold: lock the declarations and
// the structural scope coverage, not pixel output. Deleting any base block
// from styles.css must flip this file red (破坏即红对偶).

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
// Strip comments so declaration parsing never matches prose inside them.
function loadStyles(path: string): string {
  return readFileSync(resolve(testDir, path), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
}
const shellStyles = loadStyles("../styles.css");

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function matchingBlocks(source: string, selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(source)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

function finalDeclaration(source: string, selector: string, property: string): string | undefined {
  let value: string | undefined;
  for (const block of matchingBlocks(source, selector)) {
    const declaration = new RegExp(`(?:^|;)\\s*${property}\\s*:\\s*([^;]+)`, "g");
    let match: RegExpExecArray | null;
    while ((match = declaration.exec(block)) !== null) {
      value = match[1].trim();
    }
  }
  return value;
}

/** Declaration from the FIRST block matching the selector — the base layer is
 * the earliest `.anchored-popover` block; later selector-list rules (the
 * operational-surfaces shared background) intentionally override it, so the
 * cascade-final view cannot prove the base exists. */
function firstBlockDeclaration(source: string, selector: string, property: string): string | undefined {
  const blocks = matchingBlocks(source, selector);
  if (blocks.length === 0) return undefined;
  const declaration = new RegExp(`(?:^|;)\\s*${property}\\s*:\\s*([^;]+)`, "g");
  let value: string | undefined;
  let match: RegExpExecArray | null;
  while ((match = declaration.exec(blocks[0])) !== null) {
    value = match[1].trim();
  }
  return value;
}

function countSurfaceRules(source: string, className: string): number {
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let count = 0;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(source)) !== null) {
    const selectors = match[1].split(",").map((part) => part.split(/\s+/).join(" "));
    if (selectors.some((sel) => sel === `.${className}` || sel === `:root .${className}`)) count += 1;
  }
  return count;
}

console.log("\ntl2140 native style base css");

// ── 1. Popover base skin on .anchored-popover (破坏即红：删任一声明即红) ──
ok(
  firstBlockDeclaration(shellStyles, ".anchored-popover", "background") === "var(--surface)",
  "① popover base: background rides the --surface token",
);
ok(
  firstBlockDeclaration(shellStyles, ".anchored-popover", "border") === "1px solid var(--border)",
  "① popover base: 1px border on the --border token",
);
ok(
  firstBlockDeclaration(shellStyles, ".anchored-popover", "border-radius") === "var(--radius-md)",
  "① popover base: radius-md aligns with the skinned-popover convention",
);
const baseShadow = firstBlockDeclaration(shellStyles, ".anchored-popover", "box-shadow") ?? "";
ok(
  baseShadow.includes("color-mix(in srgb, var(--shadow-color)") && baseShadow.split(",").length >= 3,
  "① popover base: layered shadow built from --shadow-color (no bare colors)",
);

// Bare-popover red/green mirror: model-setting-help-popover has NO skin rules
// of its own — the base block is its only skin source. If the base is deleted
// the popover regresses to the pre-tl2140 naked form and assertion 1 fails
// while this one keeps documenting why it must exist.
ok(
  countSurfaceRules(shellStyles, "model-setting-help-popover") === 0,
  "① bare mirror: model-setting-help-popover owns zero surface rules (eats the base)",
);
const popoverComponent = readFileSync(resolve(testDir, "../components/AnchoredPopover.tsx"), "utf8");
ok(
  popoverComponent.includes("className={`anchored-popover ${className}`}"),
  "① wiring: every AnchoredPopover instance carries the base class unconditionally",
);
// Semi-bare mirrors: these two declare background only — radius/shadow must
// keep coming from the base, so nobody adds a competing surface-level copy.
ok(
  countSurfaceRules(shellStyles, "provider-access-more__menu") <= 1 &&
    (finalDeclaration(shellStyles, ".provider-access-more__menu", "border-radius") === undefined),
  "① semi-bare mirror: provider-access-more__menu keeps radius/shadow from the base only",
);
ok(
  countSurfaceRules(shellStyles, "settings-select-menu") <= 1 &&
    (finalDeclaration(shellStyles, ".settings-select-menu", "border-radius") === undefined),
  "① semi-bare mirror: settings-select-menu keeps radius/shadow from the base only",
);

// ── 2. Element-group base skins (bare-element scoping) ───────────────────
ok(
  finalDeclaration(shellStyles, "summary", "cursor") === "pointer",
  "② summary: pointer affordance on every fold head",
);
ok(
  finalDeclaration(shellStyles, "details:not([class])", "border") === "1px solid var(--border-soft)",
  "② bare details: border-soft box (classed details untouched via :not([class]))",
);
ok(
  finalDeclaration(shellStyles, "details:not([class])", "border-radius") === "var(--radius-sm)",
  "② bare details: radius-sm token",
);
ok(
  finalDeclaration(shellStyles, 'input[type="checkbox"]', "accent-color") === "var(--accent)",
  "② checkbox: theme accent replaces system default fill (dark-theme safe)",
);
ok(
  finalDeclaration(shellStyles, 'input[type="checkbox"]:not([class])', "cursor") === "pointer",
  "② bare checkbox: pointer affordance (classed checkboxes keep their own rules)",
);
ok(
  finalDeclaration(shellStyles, "table", "border-collapse") === "collapse",
  "② table: collapsed borders by default (all 13 live tables already declare it)",
);
ok(
  finalDeclaration(shellStyles, "th", "text-align") === "left",
  "② th: left-aligned header default (design convention, zero live delta)",
);
// Layout-drift guard: the base layer must not smuggle in sizing properties —
// zero layout shift is a hard acceptance constraint of this layer.
const selectBase = matchingBlocks(shellStyles, "select").join(";") ?? "";
ok(
  !/\b(padding|height|font-size|margin)\s*:/.test(selectBase),
  "②③ guard: select base stays layout-neutral (no padding/height/font-size)",
);

// ── 3. select element-level base + tl1874 regression pins ───────────────
ok(
  finalDeclaration(shellStyles, "select", "border") === "1px solid var(--border)",
  "③ select base: tokenized border (future bare selects stop rendering naked)",
);
ok(
  finalDeclaration(shellStyles, "select", "background") === "var(--bg-elev)",
  "③ select base: bg-elev surface",
);
// tl1874 scoped-patch rules must survive: they out-rank the element base and
// carry the aligned-row geometry (28px heights, padding) the base must NOT
// absorb. Removing any of these is the tl1874-family regression.
const tl1874Scopes = [
  ".tlpanel select",
  ".tlpanel__filters select",
  ".collab-inbox-panel__maint select",
  ".agent-import__policy select",
  ".taskmonitor__filters select",
  ".set-gates__item select",
];
for (const scope of tl1874Scopes) {
  ok(
    (finalDeclaration(shellStyles, scope, "border") ?? "").includes("var(--border)"),
    `③ tl1874 pin: ${scope} keeps its tokenized border`,
  );
}
// Structural scope coverage: every bare select in the tree sits inside a
// tl1874 scope container (20261209 rescan: 9 bare selects, all covered).
const tasklistPanel = readFileSync(resolve(testDir, "../components/TasklistPanel.tsx"), "utf8");
ok(
  tasklistPanel.includes('className="wf-panel res-panel tlpanel"'),
  "③ scope: TasklistPanel bare selects (4) live under .tlpanel",
);
const collabPanel = readFileSync(resolve(testDir, "../components/CollabInboxPanel.tsx"), "utf8");
ok(
  collabPanel.includes('className="collab-inbox-panel__maint"'),
  "③ scope: CollabInboxPanel bare selects (2) live under .collab-inbox-panel__maint",
);
const agentImport = readFileSync(resolve(testDir, "../components/AgentImportSection.tsx"), "utf8");
ok(
  agentImport.includes('className="agent-import__policy"'),
  "③ scope: AgentImportSection bare select lives under .agent-import__policy",
);
const labSection = readFileSync(resolve(testDir, "../components/ExperimentalLabSection.tsx"), "utf8");
ok(
  labSection.includes('className="set-gates__item'),
  "③ scope: ExperimentalLab bare select lives under .set-gates__item",
);
const taskMonitor = readFileSync(resolve(testDir, "../components/TaskMonitorPanel.tsx"), "utf8");
ok(
  taskMonitor.includes('className="taskmonitor__filters"'),
  "③ scope: TaskMonitorPanel bare select lives under .taskmonitor__filters",
);

console.log(`\n  ${passed} passed, ${failed} failed\n`);
process.exit(failed > 0 ? 1 : 0);
