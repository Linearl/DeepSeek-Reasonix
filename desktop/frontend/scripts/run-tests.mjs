#!/usr/bin/env node
// Discovery-based test runner: every src/__tests__/*.test.ts{,x} runs as its
// own tsx process (suites install their own jsdom/globals and exit non-zero
// on failure), so adding a test file needs no package.json registration.
// Suites owned by a dedicated pnpm script are excluded here, named with their
// owner, and their absence fails the run so a rename cannot silently drop
// coverage.
//
// Runtime baseline gate (tl1909): known red suites live in
// scripts/runtime-test-baseline.json. Any UNREGISTERED failure still fails
// fast (unless --keep-going) and exits non-zero; REGISTERED failures are
// reported without aborting; baseline entries that run and pass surface as
// RECOVERED for tl1908 shrinkage. Pass --no-baseline or REASONIX_TEST_BASELINE=0
// to disable baseline absorption (strict zero-red mode).
import { spawnSync } from "node:child_process";
import { existsSync, readdirSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { join, resolve } from "node:path";
import {
  DEFAULT_BASELINE_PATH,
  buildReportPayload,
  classifyResults,
  isRegisteredSuite,
  loadBaseline,
  printClassificationReport,
  validateBaseline,
} from "./runtime-test-baseline.mjs";
import { suiteArgv } from "./tsx-test.mjs";

const TESTS_DIR = "src/__tests__";

const OWNED_ELSEWHERE = new Map(Object.entries({
  "terminal-events.test.ts": "test:terminal",
  "terminal-store.test.ts": "test:terminal",
  "terminal-output.test.ts": "test:terminal",
  "terminal-theme.test.ts": "test:terminal",
  "task-monitor-navigation.test.ts": "test:task-monitor",
  "workspace-refresh-store.test.ts": "test:workspace",
  "workspace-selection-isolation.test.tsx": "test:workspace",
  "workspace-changes-errors.test.tsx": "test:workspace",
  "workspace-preview-css.test.ts": "test:workspace",
  "workspace-context-menu.test.tsx": "test:workspace",
  "workspace-resize-interaction.test.tsx": "test:workspace",
  "rich-composer-selection.test.tsx": "pretest",
  "context-center-contract.test.ts": "pretest",
  "provider-model-cache.test.ts": "pretest",
  "format-tokens.test.ts": "pretest",
  "usage-stats-format.test.ts": "test:usage-stats",
  "usage-stats-panel.test.tsx": "test:usage-stats",
  "settings-responsive-layout.test.ts": "test:settings-responsive",
  "raf-batch.test.ts": "test:stream",
  "stream-delta-batch.test.ts": "test:stream",
  "use-controller-stream-progress.test.ts": "test:stream",
  "transcript-kernel.test.ts": "test:transcript",
  "transcript-kernel-races.test.ts": "test:transcript",
  "transcript-timeline.test.ts": "test:transcript",
  "transcript-viewport.test.tsx": "test:transcript",
  "transcript-question-jump.test.ts": "test:transcript",
  "nested-scroll-handoff.test.ts": "test:transcript",
  "markdown-table-virtual.test.tsx": "test:transcript",
  "markdown-table-export.test.tsx": "test:transcript",
  "typography-overflow-contract.test.ts": "test:transcript",
  "transcript-selection-retention.test.tsx": "test:transcript",
  "composer-menu-viewport.test.ts": "test:composer-menu-viewport",
  "virtual-menu-identity.test.tsx": "test:composer-menu-viewport",
  "remote-workspace-launch.test.ts": "test:remote",
  "remote-store.test.ts": "test:remote",
  "remote-error-ux.test.tsx": "test:remote",
  "remote-hosts-page.test.tsx": "test:remote",
  "remote-connect-wizard.test.tsx": "test:remote (needs the css stub register)",
  "add-project-entries.test.ts": "test:remote",
  "remote-secret-dialog.test.tsx": "test:remote",
  "remote-server-panel.test.tsx": "test:remote (needs the svg stub register)",
  "remote-session-surface.test.tsx": "test:remote (needs the svg stub register)",
  "remote-running-reconcile.test.ts": "test:remote",
  "remote-project-tree.test.tsx": "test:remote",
  "statusbar-workspace.test.tsx": "test:remote",
  "updater-shared-state.test.tsx": "test:updater",
  "window-state-ordering.test.ts": "test:window-state",
}));

const keepGoing = process.argv.includes("--keep-going");
// Subset dispatch/verification entry (tl1788): --filter=SUBSTR runs only the
// discovered suites whose file name contains SUBSTR. The OWNED_ELSEWHERE
// absence guard below always checks the FULL discovered list, so a filtered
// run can never mask a rename that dropped coverage.
const filterArg = process.argv.find(arg => arg.startsWith("--filter="));
const filter = filterArg ? filterArg.slice("--filter=".length) : null;

const noBaseline = process.argv.includes("--no-baseline") || process.env.REASONIX_TEST_BASELINE === "0";
const baselineArg = process.argv.find(arg => arg.startsWith("--baseline="));
const baselinePath = baselineArg ? resolve(baselineArg.slice("--baseline=".length)) : DEFAULT_BASELINE_PATH;
const reportJsonArg = process.argv.find(arg => arg.startsWith("--report-json="));
const reportJsonPath = reportJsonArg ? resolve(reportJsonArg.slice("--report-json=".length)) : null;

// Per-suite wall-clock ceiling. Some suites print all their assertions and
// then never exit (timer/jsdom handles surviving under multi-layer output
// redirection), which would block this sequential runner on spawnSync
// forever. This is the same 10-minute ceiling run-ci-tests.mjs applies, and
// the approach was proven on exactly this failure mode by 634's resumer
// (hang suites get ETIMEDOUT/SIGTERM-killed instead of stalling the run).
// Set REASONIX_TEST_SUITE_TIMEOUT_MS to override; 0 disables the ceiling.
const suiteTimeoutMs = Number(process.env.REASONIX_TEST_SUITE_TIMEOUT_MS ?? 10 * 60 * 1000);
if (!Number.isFinite(suiteTimeoutMs) || suiteTimeoutMs < 0) {
  console.error("run-tests: REASONIX_TEST_SUITE_TIMEOUT_MS must be a non-negative number of milliseconds (0 disables)");
  process.exit(1);
}
const files = readdirSync(TESTS_DIR)
  .filter((name) => /\.test\.tsx?$/.test(name))
  .sort();

for (const [name, owner] of OWNED_ELSEWHERE) {
  if (!files.includes(name)) {
    console.error(`run-tests: excluded suite ${name} (owner: ${owner}) no longer exists — update OWNED_ELSEWHERE`);
    process.exit(1);
  }
}

// CSS/SVG/PNG browser assets, the tsx-runner tsconfig (768b ③) and the
// locale pin now live in ONE canonical face: suiteArgv() from tsx-test.mjs
// (tl1788). Discovery previously built its own copy of that face; the two
// copies drifting apart is exactly how loader holes (ERR_UNKNOWN_FILE_
// EXTENSION `.css`/`.svg` crash family) reopened in dispatch paths.

const discovered = files.filter((name) => !OWNED_ELSEWHERE.has(name));
const suites = filter ? discovered.filter((name) => name.includes(filter)) : discovered;
console.log(`run-tests: ${suites.length} discovered suites (${OWNED_ELSEWHERE.size} owned by dedicated scripts)${filter ? `; filter "${filter}" matched ${suites.length}` : ""}`);

// tl1788 preflight: catch a broken pnpm resolution chain before the loop, so
// a poisoned environment aborts with one actionable error instead of
// mass-red noise (tl1776: 230/287 suites red with ERR_MODULE_NOT_FOUND
// pointing into the linked store while every suite passed when run alone).
try {
  createRequire(import.meta.url).resolve("jsdom");
} catch {
  console.error("run-tests: preflight failed — jsdom does not resolve from desktop/frontend/node_modules.");
  console.error("The pnpm link structure backing this checkout is broken; fix node_modules (reinstall deps in the real checkout this worktree links to) and re-run. Aborting instead of mass-red.");
  process.exit(1);
}

// tl1909: three suites import the GENERATED wailsjs bindings (settings-cdp-
// debug-port / settings-lifecycle-noise-gate / tl1434-workflow-node-trace).
// wailsjs/ is gitignored, so a fresh worktree lacks it and exactly those suites
// die with ENOENT — environment tax, not test debt (tl1756 "worktree 环境税"
// precedent; they are deliberately NOT in runtime-test-baseline.json). Warn so
// the three ENOENT reds are never misread as unregistered regressions: copy
// wailsjs/ from the main checkout or run wails generate first.
if (!existsSync(join("wailsjs", "go", "main", "App.d.ts"))) {
  console.error("run-tests: WARNING — wailsjs/go/main/App.d.ts missing (generated artifact, gitignored). Suites importing wailsjs bindings (settings-cdp-debug-port / settings-lifecycle-noise-gate / tl1434-workflow-node-trace) will fail with ENOENT — copy wailsjs/ from the main checkout or run wails generate first.");
}

// tl1909 baseline preflight: load + static matchability check BEFORE running
// suites (fail-closed if any registered entry is missing/misplaced on disk).
let baseline = null;
if (!noBaseline) {
  try {
    baseline = loadBaseline(baselinePath);
  } catch (err) {
    console.error(`run-tests: preflight failed — ${err.message}`);
    process.exit(1);
  }
  const check = validateBaseline(baseline, process.cwd());
  if (!check.ok) {
    console.error(`run-tests: preflight failed — runtime baseline has ${check.issues.length} unmatchable/invalid entry(s):`);
    for (const issue of check.issues) console.error(`  INVALID_BASELINE  ${issue.suite ?? "(_meta)"}: ${issue.reason}`);
    process.exit(1);
  }
  console.log(`run-tests: runtime baseline active (${baseline.keys.size} registered suites; unregistered red blocks, registered red reports without aborting)`);
} else {
  console.log("run-tests: runtime baseline disabled (--no-baseline / REASONIX_TEST_BASELINE=0); strict zero-red mode");
}

// tl1788 env-noise triage switch (same face as run-ci-tests.mjs): a failed
// suite gets exactly one immediate single re-run with identical argv. Green
// there means environment noise (ENV-FLAKY, recorded and reported, does not
// abort fail-fast); a second red is a real failure and follows the original
// fail-fast/keep-going semantics. REASONIX_TEST_REVERIFY=0 restores
// first-failure-is-final.
const reverify = process.env.REASONIX_TEST_REVERIFY !== "0";
if (!reverify) console.log("run-tests: env-noise re-verify disabled (REASONIX_TEST_REVERIFY=0)");
const envFlaky = [];

const ranSuites = [];
const failures = [];
function writeReportIfRequested(classification) {
  if (!reportJsonPath) return;
  const payload = buildReportPayload("run-tests", classification, {
    filter,
    baselineEnabled: !noBaseline,
    baselinePath: noBaseline ? null : baselinePath,
    envFlaky,
  });
  writeFileSync(reportJsonPath, `${JSON.stringify(payload, null, 2)}\n`, "utf8");
}

for (const name of suites) {
  const suiteKey = `${TESTS_DIR}/${name}`;
  const path = join(TESTS_DIR, name);
  ranSuites.push(suiteKey);
  console.log(`\n▶ ${path}`);
  // English locale mirrors the Go convention (LANG=en_US.UTF-8 go test):
  // Node's built-in navigator.language follows the machine's ICU locale, and
  // suites assert English UI strings.
  const env = { ...process.env, LANG: "en_US.UTF-8", LC_ALL: "en_US.UTF-8" };
  const spawnOpts = {
    stdio: "inherit",
    env,
    timeout: suiteTimeoutMs > 0 ? suiteTimeoutMs : undefined,
  };
  let result = spawnSync(process.execPath, suiteArgv(path), spawnOpts);
  if (result.error) console.error(`run-tests: spawn failed for ${path}: ${result.error.message}`);
  // spawnSync sets error code ETIMEDOUT only for its own timeout kill, so
  // external kills are not miscounted as suite timeouts.
  const timedOut = result.error?.code === "ETIMEDOUT";
  if (timedOut) console.error(`run-tests: ${path} exceeded ${suiteTimeoutMs}ms and was killed (process did not exit)`);
  // Triage only genuine suite failures (a spawn error would repeat on re-run).
  if (result.status !== 0 && !result.error && reverify) {
    console.error(`run-tests: ${path} failed once — re-running alone with identical argv (env-noise triage)`);
    const second = spawnSync(process.execPath, suiteArgv(path), spawnOpts);
    if (second.status === 0 && !second.error) {
      envFlaky.push(suiteKey);
      console.log(`ENV-FLAKY ${suiteKey} (failed once, green on single re-run — environment noise, NOT red)`);
      continue;
    }
    result = second;
  }
  if (result.status !== 0) {
    const secondTimedOut = result.error?.code === "ETIMEDOUT";
    failures.push({ key: suiteKey, name, timedOut: secondTimedOut });
    if (isRegisteredSuite(suiteKey, baseline)) {
      console.log(`REGISTERED_FAIL ${suiteKey}${secondTimedOut ? " (TIMEOUT)" : ""} — known debt in runtime-test-baseline.json (reported, not aborting)`);
      continue;
    }
    console.error(`\nrun-tests: UNREGISTERED_${secondTimedOut ? "TIMEOUT" : "FAIL"} at ${suiteKey}`);
    if (!keepGoing) {
      const partial = classifyResults(ranSuites, failures, baseline);
      writeReportIfRequested(partial);
      printClassificationReport("run-tests", partial, baseline);
      const ran = ranSuites.length;
      const remaining = suites.length - ran;
      if (remaining > 0) {
        // Compare counts directly: 50/101 is below half even though it rounds to 50%.
        const warning = ran < remaining ? "⚠ " : "";
        const percent = Math.floor((100 * ran) / suites.length);
        console.error(
          `${warning}run-tests: ABORTED EARLY — ran ${ran}/${suites.length} suites (${percent}%); ` +
            `${remaining} suite(s) NOT run. Re-run with --keep-going for the full picture.`,
        );
      }
      process.exit(result.status ?? 1);
    }
  }
}

if (envFlaky.length > 0) {
  console.log(`\nrun-tests: ${envFlaky.length}/${suites.length} ENV-FLAKY (failed once, green on single re-run — environment noise, NOT red):`);
  for (const key of envFlaky) console.log(`  ENV-FLAKY ${key}`);
}

const classification = classifyResults(ranSuites, failures, baseline);
writeReportIfRequested(classification);
printClassificationReport("run-tests", classification, baseline);

if (classification.unregistered.length > 0) {
  process.exit(1);
}
console.log(
  `\nrun-tests: gate PASSED (${classification.passed.length}/${suites.length} passed` +
    `${classification.registered.length > 0 ? `, ${classification.registered.length} registered baseline debt` : ""}` +
    `${classification.recovered.length > 0 ? `, ${classification.recovered.length} recovered` : ""}` +
    `${envFlaky.length > 0 ? `, ${envFlaky.length} env-flaky` : ""})`,
);
