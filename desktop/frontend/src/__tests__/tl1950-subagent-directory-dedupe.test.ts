// tl1950 Shortboard 5: subagent directory ref-based deduplication & round count
// across running/ended sections.
// Run with: node scripts/tsx-test.mjs src/__tests__/tl1950-subagent-directory-dedupe.test.ts

import {
  buildSubagentDirectory,
  mergeEndedSubagentRecords,
  mergePersistedRunningSubagents,
  mergeRegistryRunningSubagents,
  registryRunningEntries,
} from "../lib/subagentDirectory";
import type { JobView, SubagentArtifactView } from "../lib/types";
import type { Item, SubagentProgress } from "../lib/useController";

let passed = 0;
let failed = 0;

function eq<T>(actual: T, expected: T, label: string): void {
  if (actual === expected) {
    passed++;
    console.log(`  ok - ${label}`);
  } else {
    failed++;
    console.error(`  FAIL - ${label}: got ${JSON.stringify(actual)}, want ${JSON.stringify(expected)}`);
  }
}

type ToolItem = Extract<Item, { kind: "tool" }>;

function makeOutcome(ref: string, status: string): readonly [string, string, undefined, undefined] {
  return [ref, status, undefined, undefined];
}

function makeRunningProgress(ref: string, startedAt = 5000): SubagentProgress {
  return {
    phase: "running",
    reasoning: "",
    text: "",
    notice: "",
    lastActivityAt: startedAt,
    truncated: false,
    startedAt,
    ref,
  };
}

function makeSubagentCard(overrides: Partial<ToolItem> = {}): ToolItem {
  return {
    kind: "tool",
    id: "call-1",
    name: "task",
    args: "{}",
    readOnly: false,
    status: "done",
    startedAt: 1000,
    subject: "auth investigation",
    ...overrides,
  };
}

function makeArtifactView(overrides: Partial<SubagentArtifactView> = {}): SubagentArtifactView {
  return {
    ref: "sa_20261203_000000_000000000_aaaa",
    createdAt: 1000,
    updatedAt: 2000,
    status: "running",
    kind: "task",
    name: "task",
    description: "auth investigation",
    hasTranscript: true,
    pendingMail: 0,
    ...overrides,
  };
}

console.log("\ntl1950 subagentDirectory ref deduplication and round count");

// 1. Transcript cards sharing one ref (round 1 ended + round 2 running):
//    only ONE row in running, ZERO in ended, rounds === 2.
{
  const ref = "sa_20261203_000000_000000000_1111";
  const round1 = makeSubagentCard({
    id: "call-1",
    status: "done",
    startedAt: 1000,
    subagentOutcome: makeOutcome(ref, "completed"),
  });
  const round2 = makeSubagentCard({
    id: "call-2",
    status: "running",
    startedAt: 5000,
    subagentProgress: makeRunningProgress(ref, 5000),
  });
  const dir = buildSubagentDirectory([round1, round2]);
  eq(dir.running.length, 1, "transcript continue: single running row");
  eq(dir.running[0]?.item.id, "call-2", "transcript continue: newest running card wins");
  eq(dir.running[0]?.ref, ref, "transcript continue: ref preserved");
  eq(dir.running[0]?.rounds, 2, "transcript continue: rounds = 2");
  eq(dir.ended.length, 0, "transcript continue: zero residual row in ended");
}

// 2. Transcript cards sharing one ref (both ended):
//    merged to ONE row in ended (newest) with rounds === 2.
{
  const ref = "sa_20261203_000000_000000000_2222";
  const round1 = makeSubagentCard({
    id: "call-1",
    status: "done",
    startedAt: 1000,
    subagentOutcome: makeOutcome(ref, "completed"),
  });
  const round2 = makeSubagentCard({
    id: "call-2",
    status: "done",
    startedAt: 6000,
    subagentOutcome: makeOutcome(ref, "completed"),
  });
  const dir = buildSubagentDirectory([round1, round2]);
  eq(dir.running.length, 0, "both ended: running empty");
  eq(dir.ended.length, 1, "both ended: deduplicated to one ended row");
  eq(dir.ended[0]?.item.id, "call-2", "both ended: newest card wins");
  eq(dir.ended[0]?.rounds, 2, "both ended: rounds = 2");
}

// 3. send_message wake: round 1 ended in transcript + persisted sidecar flips to running (round 2):
//    running gets persisted:sa_x with rounds=2, ended has ZERO ghost for that ref.
{
  const ref = "sa_20261203_000000_000000000_3333";
  const otherRef = "sa_20261203_000000_000000000_other";
  const base = buildSubagentDirectory([
    makeSubagentCard({ id: "call-1", status: "done", startedAt: 1000, subagentOutcome: makeOutcome(ref, "completed") }),
    makeSubagentCard({ id: "call-other", status: "done", startedAt: 900, subagentOutcome: makeOutcome(otherRef, "completed") }),
  ]);
  const views: SubagentArtifactView[] = [
    makeArtifactView({ ref, status: "running", round: 2, executionId: "exec_2" }),
    makeArtifactView({ ref: otherRef, status: "completed", round: 1 }),
  ];
  const afterPersisted = mergePersistedRunningSubagents(base, views);
  const afterEnded = mergeEndedSubagentRecords(afterPersisted, views);

  eq(afterEnded.running.length, 1, "persisted wake: single running row");
  eq(afterEnded.running[0]?.ref, ref, "persisted wake: woken ref is running");
  eq(afterEnded.running[0]?.rounds, 2, "persisted wake: rounds = 2");
  eq(afterEnded.ended.length, 1, "persisted wake: only unrelated ref remains in ended");
  eq(afterEnded.ended[0]?.ref, otherRef, "persisted wake: woken ref purged from ended (no ghost)");
}

// 4. Immediate WebSocket background JobView with subagentRef (before 2s persisted poll):
//    job row enters running with ref, immediately removes old ended row, and
//    dedupes cleanly against persisted:sa_x once persisted poll lands.
{
  const ref = "sa_20261203_000000_000000000_4444";
  const base = buildSubagentDirectory([
    makeSubagentCard({ id: "call-1", status: "done", startedAt: 1000, subagentOutcome: makeOutcome(ref, "completed") }),
  ]);
  const wakeJob: JobView = {
    id: "task-9",
    kind: "task",
    label: "auth investigation",
    status: "running",
    startedAt: 9000,
    subagentRef: ref,
    executionId: "exec_wake_2",
  };
  const registry = registryRunningEntries({ jobs: [wakeJob] }, "tab-1");
  eq(registry.length, 1, "registry job: projects one row");
  eq(registry[0]?.ref, ref, "registry job: stamps subagentRef onto entry.ref");

  // Before persisted poll: registry merge alone purges ended and bumps rounds to 2.
  const immediate = mergeRegistryRunningSubagents(base, registry);
  eq(immediate.running.length, 1, "immediate wake: single running row from job");
  eq(immediate.running[0]?.ref, ref, "immediate wake: running entry carries ref");
  eq(immediate.running[0]?.rounds, 2, "immediate wake: rounds bumped to 2");
  eq(immediate.ended.length, 0, "immediate wake: ended purged immediately (no ghost)");

  // After persisted poll arrives: persisted + registry dedupe by ref -> STILL 1 running, 0 ended.
  const persistedViews = [makeArtifactView({ ref, status: "running", round: 2, executionId: "exec_wake_2" })];
  const withPersisted = mergePersistedRunningSubagents(base, persistedViews);
  const withRegistry = mergeRegistryRunningSubagents(withPersisted, registry);
  const finalDir = mergeEndedSubagentRecords(withRegistry, persistedViews);
  eq(finalDir.running.length, 1, "persisted + registry wake: deduped to single running row");
  eq(finalDir.running[0]?.rounds, 2, "persisted + registry wake: rounds = 2");
  eq(finalDir.ended.length, 0, "persisted + registry wake: zero residual in ended");
}

// 5. After round 2 completes: persisted view flips to completed (round: 2),
//    transcript still holds call-1 ended -> ended row carries rounds === 2.
{
  const ref = "sa_20261203_000000_000000000_5555";
  const base = buildSubagentDirectory([
    makeSubagentCard({ id: "call-1", status: "done", startedAt: 1000, subagentOutcome: makeOutcome(ref, "completed") }),
  ]);
  const terminalViews = [makeArtifactView({ ref, status: "completed", outcome: "completed", round: 2 })];
  const withPersisted = mergePersistedRunningSubagents(base, terminalViews);
  const finalDir = mergeEndedSubagentRecords(withPersisted, terminalViews);
  eq(finalDir.running.length, 0, "settled round 2: running empty");
  eq(finalDir.ended.length, 1, "settled round 2: single ended row");
  eq(finalDir.ended[0]?.rounds, 2, "settled round 2: ended row reflects round=2");
}

console.log(`\ntl1950 directory dedupe: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
