import { spawn } from "node:child_process";
import { createRequire } from "node:module";
import { closeSync, mkdtempSync, openSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { selectTestPlan } from "./affected-tests.mjs";
import { discoveredTests, testPlan } from "./ci-test-plan.mjs";
import { createSchedule, runSchedule } from "./ci-test-scheduler.mjs";
import {
  DEFAULT_BASELINE_PATH,
  FRONTEND_ROOT,
  buildReportPayload,
  loadBaseline,
  printClassificationReport,
  validateBaseline,
} from "./runtime-test-baseline.mjs";

// Resolve caller-supplied paths BEFORE chdir into desktop/frontend.
const argv = process.argv.slice(2);
const noBaseline = argv.includes("--no-baseline") || process.env.REASONIX_TEST_BASELINE === "0";
const baselineArg = argv.find(arg => arg.startsWith("--baseline="));
const baselinePath = baselineArg ? path.resolve(baselineArg.slice("--baseline=".length)) : DEFAULT_BASELINE_PATH;
const filterArg = argv.find(arg => arg.startsWith("--filter="));
const filter = filterArg ? filterArg.slice("--filter=".length) : null;
const reportJsonArg = argv.find(arg => arg.startsWith("--report-json="));
const reportJsonPath = reportJsonArg ? path.resolve(reportJsonArg.slice("--report-json=".length)) : null;

process.chdir(FRONTEND_ROOT);
const scripts = JSON.parse(readFileSync("package.json", "utf8")).scripts;
const plan = testPlan(scripts, discoveredTests());
const { selectedPlan, scope } = selectTestPlan(plan, argv, FRONTEND_ROOT);
const list = argv.includes("--list");
const explain = argv.includes("--explain");
if (scope.mode === "review-required" && (!explain || list)) {
  console.error(`run-ci-tests: review-required — ${scope.reasons.join("; ")}`);
  console.error("No commands scheduled. Review changes with --explain, then replace --changed-from with --suite=PATH for each related suite.");
  process.exitCode = 1;
} else if (list || explain) {
  const output = explain ? { scope, keys: selectedPlan.map(entry => entry.key) } : selectedPlan;
  console.log(JSON.stringify(output, null, 2));
} else {
  const schedule = createSchedule(selectedPlan, scope, process.env.REASONIX_TEST_CONCURRENCY);
  const { concurrency } = schedule;
  const keepGoing = argv.includes("--keep-going");
  // tl1788 pattern 1 triage switch: an ordinary nonzero exit gets exactly
  // one serial re-run. A green retry (ENV-FLAKY) does not establish why
  // the first attempt failed. Set REASONIX_TEST_REVERIFY=0 for the old
  // first-failure-is-final semantics.
  const reverify = process.env.REASONIX_TEST_REVERIFY !== "0";
  // tl1788 preflight: catch a broken pnpm resolution chain BEFORE scheduling,
  // so a poisoned environment aborts with one actionable error instead of
  // mass-red noise (tl1776: 230/287 suites red with ERR_MODULE_NOT_FOUND
  // pointing into the linked store while every suite passed when run alone).
  const require = createRequire(import.meta.url);
  try {
    require.resolve("jsdom");
  } catch {
    console.error("run-ci-tests: preflight failed — jsdom does not resolve from desktop/frontend/node_modules.");
    console.error("The pnpm link structure backing this checkout is broken; fix node_modules (reinstall deps in the real checkout this worktree links to) and re-run. Aborting instead of mass-red.");
    process.exit(1);
  }
  // tl1909 runtime baseline preflight (same module as run-tests.mjs): fail-closed
  // on invalid/unmatchable baseline BEFORE scheduling any test worker.
  let baseline = null;
  if (!noBaseline) {
    try {
      baseline = loadBaseline(baselinePath);
    } catch (err) {
      console.error(`run-ci-tests: preflight failed — ${err.message}`);
      process.exit(1);
    }
    const check = validateBaseline(baseline, FRONTEND_ROOT);
    if (!check.ok) {
      console.error(`run-ci-tests: preflight failed — runtime baseline has ${check.issues.length} unmatchable/invalid entry(s):`);
      for (const issue of check.issues) console.error(`  INVALID_BASELINE  ${issue.suite ?? "(_meta)"}: ${issue.reason}`);
      process.exit(1);
    }
  }
  const commands = { tsx: require.resolve("tsx/cli"), tsc: require.resolve("typescript/bin/tsc") };
  const logs = mkdtempSync(path.join(tmpdir(), "reasonix-ci-tests-"));
  const logIds = new Map(selectedPlan.map((entry, index) => [entry.key, index]));
  let interruptedBy = null;
  const children = new Set();
  for (const signal of ["SIGTERM", "SIGINT"]) process.on(signal, () => {
    interruptedBy = signal;
    for (const child of children) child.kill(signal);
    process.exitCode = 1;
  });
  async function runOnce(entry, attempt) {
    const started = performance.now();
    const log = path.join(logs, `${logIds.get(entry.key)}.${attempt}.log`);
    const [command, ...args] = entry.args;
    const fd = openSync(log, "wx");
    try {
      const result = await new Promise(resolve => {
        let child;
        try {
          child = spawn(process.execPath, command === "node" ? args : [commands[command], ...args], {
            stdio: ["ignore", fd, fd],
            env: { ...process.env, LANG: "en_US.UTF-8", LC_ALL: "en_US.UTF-8" },
          });
        } catch (error) {
          resolve({ started: false, code: null, error });
          return;
        }
        children.add(child);
        let spawned = false;
        let timedOut = false;
        let error;
        // Record the reason ourselves: a timeout kill can look like a numeric
        // exit on Windows, and an external SIGTERM is not a timeout.
        const timer = setTimeout(() => {
          timedOut = true;
          child.kill("SIGTERM");
        }, 10 * 60 * 1000);
        function stopTracking() {
          clearTimeout(timer);
          children.delete(child);
        }
        child.once("spawn", () => { spawned = true; });
        child.on("error", err => { error = err; });
        child.once("exit", stopTracking);
        // A failed spawn may have no exit event. Always drain stdio on close
        // before freeing the scheduler slot, including after an error.
        child.once("close", (code, signal) => {
          stopTracking();
          resolve({
            started: spawned, code, signal: signal ?? (child.killed ? interruptedBy : null),
            error, timedOut,
          });
        });
      });
      return { result, log, durationMs: Math.round(performance.now() - started) };
    } finally {
      closeSync(fd);
    }
  }
  function onEvent(status, entry, attempt, first) {
    const confirmation = first ? " — re-run confirmed red" : "";
    if (status === "PASS") {
      console.log(`PASS ${entry.key} (${attempt.durationMs}ms)`);
    } else if (status === "REVERIFY") {
      console.log(`REVERIFY ${entry.key} (${attempt.durationMs}ms first attempt failed; re-running alone with identical argv)`);
    } else if (status === "ENV-FLAKY") {
      console.log(`ENV-FLAKY ${entry.key} (green on serial re-run, ${attempt.durationMs}ms)`);
    } else if (status === "REGISTERED_FAIL") {
      console.log(`REGISTERED_FAIL ${entry.key} (${attempt.durationMs}ms)${confirmation} — known debt in runtime-test-baseline.json (does not block)`);
    } else if (status === "UNREGISTERED_FAIL" || status === "INFRA_FAIL") {
      if (status === "INFRA_FAIL") {
        const { outcome, attempt: number } = attempt.record;
        console.error(`INFRA_FAIL ${entry.key} (${attempt.durationMs}ms) attempt ${number}: ${outcome} — BLOCKING`);
      } else {
        console.error(`UNREGISTERED_FAIL ${entry.key} FAILED (${attempt.durationMs}ms)${confirmation}`);
      }
      if (first) {
        console.error(`First attempt (${first.durationMs}ms):`);
        console.error(readFileSync(first.log, "utf8"));
        console.error("Serial re-run:");
      }
      console.error(attempt.result.error ?? attempt.result.signal ?? `exit ${attempt.result.code}`);
      console.error(readFileSync(attempt.log, "utf8"));
    } else {
      throw new Error(`Unexpected CI test status: ${status}`);
    }
  }
  let result;
  try {
    console.log(
      `CI: ${selectedPlan.length}/${plan.length} commands${filter ? ` (filter="${filter}")` : ""}; ` +
        `concurrency=${concurrency}; performance benchmark runs alone; re-verify=${reverify ? "on" : "off"}; ` +
        `baseline=${noBaseline ? "off" : `${baseline.keys.size} registered`}`,
    );
    if (scope.mode !== "all") console.log([`CI: scope=${scope.mode}`, ...scope.reasons].join(" — "));
    result = await runSchedule(schedule, {
      runOnce, onEvent, baseline, reverify, keepGoing, isInterrupted: () => interruptedBy !== null,
    });
  } finally {
    rmSync(logs, { recursive: true, force: true });
  }
  const { classification, report } = result;
  const { envFlaky, completedKeys, notRunKeys, infrastructureFailures } = report;
  if (envFlaky.length > 0) {
    console.log(`CI: ${envFlaky.length}/${selectedPlan.length} ENV-FLAKY (first attempt failed, passed on isolated retry):`);
    for (const key of envFlaky) console.log(`  ENV-FLAKY ${key}`);
  }
  if (reportJsonPath) {
    const payload = buildReportPayload("run-ci-tests", classification, {
      filter,
      totalPlanCount: plan.length,
      baselineEnabled: !noBaseline,
      baselinePath: noBaseline ? null : baselinePath,
      ...report,
    });
    writeFileSync(reportJsonPath, `${JSON.stringify(payload, null, 2)}\n`, "utf8");
  }
  printClassificationReport("CI", classification, baseline);
  console.log(`CI: ${completedKeys.length}/${selectedPlan.length} commands completed`);
  if (infrastructureFailures.length) console.error(`CI: ${infrastructureFailures.length} INFRA_FAIL (BLOCKING)`);
  if (notRunKeys.length) console.error(`CI: ${notRunKeys.length} selected commands not run`);
  if (report.exitCode !== 0) process.exitCode = report.exitCode;
}
