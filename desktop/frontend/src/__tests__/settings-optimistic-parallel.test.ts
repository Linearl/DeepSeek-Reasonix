// Run: tsx src/__tests__/settings-optimistic-parallel.test.ts
//
// Task 280 — "parallel-write safety check" re-homed into the lab as
// "optimistic parallel writes": the permissions-area entry is gone, the lab
// entry reads `sandbox.optimistic_write` upright (On = optimistic),
// the underlying key never changed (old configs load as-is and roll back
// losslessly), and all three locales ship the new pair with the old one gone.
// Task 650 — the detail checkbox became a two-segment capsule control
// (Off | On) in the permission-tier switch style; binding stays upright.
// Task 650 also moved the lab entry from the automation group to efficiency
// (less write-lock waiting is an efficiency gain, not autonomy); the config
// key and semantics are untouched.
// Task 724 — the render table left SettingsPanel for the layout data
// (lab-layout.yaml + labLayoutDefault.ts, safety-net fallback), so the group
// and on-state assertions read the layout documents (561 test idiom) instead
// of string-pinning the panel.

import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";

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
const repoRoot = join(root, "..", "..", "..");
// tl1309 预存红修正：tl1134 实验室 chunk 拆分后 optimisticParallel 的 pane 行
// 落在懒加载的 ExperimentalLabSection.tsx、白名单/union 在 labPaneRegistry.ts
// ——本测试只读 SettingsPanel.tsx，基线上四个 pin 假红。对齐 722/562 同款
// 三文件拼接。
const panelRaw = readFileSync(join(root, "components/SettingsPanel.tsx"), "utf8")
  + "\n" + readFileSync(join(root, "components/ExperimentalLabSection.tsx"), "utf8")
  + "\n" + readFileSync(join(root, "lab", "labPaneRegistry.ts"), "utf8");
const panel = panelRaw.replace(/\n\s*/g, " ");
const en = readFileSync(join(root, "locales/en.ts"), "utf8");
const zh = readFileSync(join(root, "locales/zh.ts"), "utf8");
const zhTW = readFileSync(join(root, "locales/zh-TW.ts"), "utf8");

// ── old entry removed, new entry present (no double入口) ────────────────────
ok(!panelRaw.includes("settings.optimisticWrite"), "the permissions-area entry no longer references the old label key");
// Task 724: group membership lives in the layout documents, not the panel.
const labDefaultRaw = readFileSync(join(root, "lab", "labLayoutDefault.ts"), "utf8");
const labYaml = readFileSync(join(root, "lab", "lab-layout.yaml"), "utf8");
const labDefault = labDefaultRaw.replace(/\n\s*/g, " ");
function groupBlock(source: string, keyMarker: string, endMarker: string): string {
  const start = source.indexOf(keyMarker);
  const end = source.indexOf(endMarker, start + keyMarker.length);
  return start >= 0 ? source.slice(start, end === -1 ? undefined : end) : "";
}
const effBlockDefault = groupBlock(labDefault, 'key: "efficiency"', 'key: "ui"');
const autoBlockDefault = groupBlock(labDefault, 'key: "automation"', 'key: "efficiency"');
const effBlockYaml = groupBlock(labYaml, "key: efficiency", "key: ui");
const autoBlockYaml = groupBlock(labYaml, "key: automation", "key: efficiency");
ok(effBlockDefault.includes('{ id: "optimisticParallel"'),
  "the built-in default layout puts the lab entry in the efficiency group (task 650)");
ok(!autoBlockDefault.includes('{ id: "optimisticParallel"'),
  "the built-in default layout's automation group no longer lists the entry (task 650)");
ok(effBlockYaml.includes("- id: optimisticParallel"),
  "lab-layout.yaml puts the lab entry in the efficiency group (task 650)");
ok(!autoBlockYaml.includes("- id: optimisticParallel"),
  "lab-layout.yaml's automation group no longer lists the entry (task 650)");
// tl1309 卡①：optimisticParallel 独立 pane 退役，union id 同步摘除
// （961 先例——成员行承载，rail 面经 contextGovernance 卡）。
ok(!panel.includes('| "optimisticParallel"'), "the pane union drops the retired standalone id (tl1309 member fold)");

// ── segmented-control binding: reads the field upright (On=乐观, task 650) ──
ok(panel.includes('className={`set-seg__btn${Boolean(s.sandbox?.optimisticWrite) === on ? " set-seg__btn--on" : ""}`}'),
  "the detail capsule control binds the field upright (On segment = optimistic on)");
ok(panel.includes("onClick={() => void apply(() => app.SetOptimisticWrite(on))}"),
  "the setter receives the segment value directly (no double negation)");
ok(panel.includes('{t(on ? "settings.optimisticParallel.on" : "settings.optimisticParallel.off")}'),
  "the segments are labelled via the optimisticParallel.on/off keys");
ok(!panelRaw.includes("checked={Boolean(s.sandbox?.optimisticWrite)}"),
  "the old checkbox binding is gone");
ok(!panelRaw.includes('onChange={(e) => void apply(() => app.SetOptimisticWrite(e.target.checked))}'),
  "the old checkbox onChange is gone");
// Task 724: the entry's on-state is an onKeys reference resolved against the
// light-key registry; the predicate itself is the old upright field read.
const labLights = readFileSync(join(root, "lab", "labLightKeys.ts"), "utf8");
// tl1309 卡①：两键随并入迁为 contextGovernance onKeys 尾段（灯语义不变）。
ok(effBlockDefault.includes('{ id: "optimisticParallel", labelKey: "settings.optimisticParallel", tier: "recommended", onKeys: ["optimisticWrite", "experimentalBashHeavyGuard"] }')
  || (effBlockDefault.includes('{ id: "optimisticParallel"') && effBlockYaml.includes("optimisticWrite, experimentalBashHeavyGuard]")),
  "the lab entry's on-state references the optimisticWrite light key (default false = off = safety check on)");
ok(/optimisticWrite:\s*\(s:\s*SettingsView\)\s*=>\s*Boolean\(s\.sandbox\?\.optimisticWrite\)/.test(labLights),
  "the optimisticWrite light predicate reads the field upright (task 724 registry)");

// ── the underlying key is untouched (lossless rollback) ─────────────────────
const configGo = readFileSync(join(repoRoot, "internal", "config", "config.go"), "utf8");
const renderGo = readFileSync(join(repoRoot, "internal", "config", "render.go"), "utf8");
// tl2058/tl2065：SandboxView 读回装配迁 binds_runtime.go、视图结构迁
// internal/desktop/settingsview/views.go——三源并集读（rot154 批4）。
const shellSupport = readFileSync(join(repoRoot, "desktop", "shell_support.go"), "utf8") +
  readFileSync(join(repoRoot, "desktop", "binds_runtime.go"), "utf8") +
  readFileSync(join(repoRoot, "desktop", "internal", "desktop", "settingsview", "views.go"), "utf8");
const bootGo = readFileSync(join(repoRoot, "internal", "boot", "boot.go"), "utf8");
ok(configGo.includes('OptimisticWrite bool `toml:"optimistic_write"`'),
  "the toml key stays optimistic_write (old configs load as-is)");
ok(renderGo.includes('optimistic_write = %v') && renderGo.includes("optimistic_write = false"),
  "the render table still writes optimistic_write explicitly (81/123 lesson)");
ok(shellSupport.includes("OptimisticWrite:       cfg.Sandbox.OptimisticWrite") || shellSupport.includes("OptimisticWrite: cfg.Sandbox.OptimisticWrite") || /OptimisticWrite:\s+cfg\.Sandbox\.OptimisticWrite/.test(shellSupport),
  "the settings readback still feeds SandboxView");
ok(bootGo.includes("subagentScheduler.SetOptimistic(cfg.Sandbox.OptimisticWrite)"),
  "the 315 subagent gate still reads the same field (boot snapshot; restart to apply)");

// ── locales: new pair present in all three, old pair gone ───────────────────
for (const [name, table] of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
  ok(table.includes('"settings.optimisticParallel"'), `${name} ships settings.optimisticParallel`);
  ok(table.includes('"settings.optimisticParallelHint"'), `${name} ships settings.optimisticParallelHint`);
  ok(table.includes('"settings.optimisticParallel.on"'), `${name} ships settings.optimisticParallel.on`);
  ok(table.includes('"settings.optimisticParallel.off"'), `${name} ships settings.optimisticParallel.off`);
  ok(!table.includes('"settings.optimisticWrite"'), `${name} dropped the old settings.optimisticWrite key`);
  ok(!table.includes('"settings.optimisticWriteHint"'), `${name} dropped the old hint key`);
}

assert.ok(passed >= 32, `expected at least 32 checks, got ${passed}`);
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
// ── Task 374fix: read-back chain pinned at the Go source ──────────────────
{
  ok(
    /OptimisticWrite\s+bool\s+`json:"optimisticWrite"`/.test(shellSupport),
    "SandboxView carries the optimisticWrite JSON field",
  );
  // (the assignment itself is already pinned above by the 280-era assertion,
  // which covers all three spacing shapes of the struct literal)
}

if (failed > 0) process.exit(1);
