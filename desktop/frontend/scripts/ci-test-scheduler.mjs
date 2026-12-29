import { classifyResults, isRegisteredSuite } from "./runtime-test-baseline.mjs";

// Reviewed pure format/parser assertions only. Unknown suites, timers, DOM,
// performance tests and non-suite commands stay exclusive in targeted runs.
const parallelSuites = new Set([
  "src/__tests__/format-bytes.test.ts",
  "src/__tests__/completion-report-parse.test.ts",
]);

export function createSchedule(selectedPlan, scope, configured) {
  const targeted = ["affected", "exact"].includes(scope.mode);
  if (!targeted && scope.mode !== "all" && scope.mode !== "filter") {
    throw new Error(`Cannot schedule ${scope.mode}: select related suites explicitly with --suite=PATH`);
  }
  if (!selectedPlan.length) throw new Error("run-ci-tests: no commands matched the selection");
  const requested = Number(configured ?? (targeted ? 1 : 2));
  if (!Number.isInteger(requested) || requested < 1 || requested > 4) throw new Error("test concurrency must be 1 to 4");
  const concurrency = targeted ? Math.min(requested, 2) : requested;
  const parallel = [];
  const serial = [];
  for (const entry of selectedPlan) {
    // With no opt-in, preserve the selected order even for allowlisted tests.
    const eligible = !targeted || (concurrency > 1 && parallelSuites.has(entry.key));
    if (!entry.serial && eligible) parallel.push(entry);
    else serial.push(entry);
  }
  return { scope, plannedKeys: selectedPlan.map(entry => entry.key), concurrency, parallel, serial };
}

// Only an ordinary exit can provide a test verdict. The real executor observes
// 'spawn' directly; for injected executors, an error alone is not proof of start.
function describeAttempt(key, attempt, { result, durationMs }) {
  const { code = null, signal = null, error } = result;
  const timedOut = result.timedOut === true || error?.code === "ETIMEDOUT";
  const hasExitCode = Number.isInteger(code) && code >= 0;
  const started = result.started ?? (timedOut || Boolean(signal) || (!error && hasExitCode));
  let outcome;
  if (result.started === false || (!started && error)) outcome = "spawn-error";
  else if (timedOut) outcome = "timeout";
  else if (signal) outcome = "signal";
  else if (error) outcome = "process-error";
  else if (!hasExitCode) outcome = "no-exit-code";
  else outcome = code === 0 ? "pass" : "fail";
  return {
    key, attempt, durationMs, started, outcome, code, signal, timedOut,
    error: error ? error.message ?? String(error) : null, errorCode: error?.code ?? null,
  };
}

export async function runSchedule(schedule, {
  runOnce, baseline = null, reverify = true, keepGoing = false,
  isInterrupted = () => false, onEvent = () => {},
}) {
  const { scope, plannedKeys, concurrency, parallel, serial } = schedule;
  const dispatchedKeys = [];
  const completedKeys = [];
  const infrastructureFailures = [];
  const failedKeys = [];
  const retriedKeys = [];
  const envFlaky = [];
  const attempts = [];
  let blocked = false;

  async function attempt(entry, number) {
    const run = await runOnce(entry, number);
    const record = describeAttempt(entry.key, number, run);
    attempts.push(record);
    return { ...run, record };
  }

  function finish(entry, run, first) {
    const { outcome } = run.record;
    if (outcome !== "pass" && outcome !== "fail") {
      blocked = true;
      infrastructureFailures.push(run.record);
      onEvent("INFRA_FAIL", entry, run, first);
      return;
    }
    completedKeys.push(entry.key);
    if (outcome === "pass") {
      if (first) envFlaky.push(entry.key);
      onEvent(first ? "ENV-FLAKY" : "PASS", entry, run, first);
      return;
    }
    failedKeys.push(entry.key);
    const registered = isRegisteredSuite(entry.key, baseline);
    if (!registered) blocked = true;
    onEvent(registered ? "REGISTERED_FAIL" : "UNREGISTERED_FAIL", entry, run, first);
  }

  const canStart = () => !isInterrupted() && (!blocked || keepGoing);
  async function dispatch(queue, limit) {
    let cursor = 0;
    while (cursor < queue.length && canStart()) {
      const retries = [];
      const errors = [];
      // Keep filling free slots as in CI, until any worker requests a retry.
      // Drain *all* live workers before retrying or letting the caller remove logs.
      async function worker() {
        try {
          while (cursor < queue.length && !retries.length && !errors.length && canStart()) {
            const entry = queue[cursor++];
            dispatchedKeys.push(entry.key);
            const first = await attempt(entry, 1);
            if (reverify && first.record.outcome === "fail" && !isInterrupted()) retries.push({ entry, first });
            else finish(entry, first);
          }
        } catch (error) {
          errors.push(error);
        }
      }
      await Promise.all(Array.from({ length: Math.min(limit, queue.length - cursor) }, worker));
      if (errors.length === 1) throw errors[0];
      if (errors.length) throw new AggregateError(errors, "CI workers failed");

      // Fail-fast stops new commands, not confirmation of already-started ones.
      for (const { entry, first } of retries) {
        if (isInterrupted()) {
          finish(entry, first);
          continue;
        }
        onEvent("REVERIFY", entry, first);
        const second = await attempt(entry, 2);
        if (second.record.started) retriedKeys.push(entry.key);
        finish(entry, second, first);
      }
    }
  }

  await dispatch(parallel, concurrency);
  await dispatch(serial, 1);
  const started = new Set(attempts.filter(a => a.started).map(a => a.key));
  const ranKeys = dispatchedKeys.filter(key => started.has(key));
  const notRunKeys = plannedKeys.filter(key => !started.has(key));
  const interrupted = isInterrupted();
  // classifyResults treats every non-failing input as passed/recovered. Give it
  // only final test verdicts, even when the first attempt exited normally.
  const classification = classifyResults(completedKeys, failedKeys, baseline);
  classification.ranCount = ranKeys.length;
  if (interrupted || notRunKeys.length || infrastructureFailures.length || completedKeys.length !== plannedKeys.length) {
    classification.blocked = true;
  }
  return {
    classification,
    report: {
      scope, plannedKeys, ranKeys, completedKeys, notRunKeys, attempts, retriedKeys, envFlaky,
      infrastructureFailures, exitCode: classification.blocked ? 1 : 0,
      concurrency, reverify, keepGoing, interrupted,
    },
  };
}
