import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { CHECKS, runIntegrityChecks } from "./check-fork-integrity.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));
const checks = CHECKS.filter(c => c.feature.startsWith("tl2613 "));
const live = runIntegrityChecks(root, checks);
assert.equal(live.failed, 0, live.results.join("\n"));
const fixture = mkdtempSync(join(tmpdir(), "skill-usage-checks-"));
const missed = [];
let count = 0;
try {
  for (const [file, wire] of [
    ["internal/boot/boot.go", "skillStore.ConfigureUsage("],
    ["internal/boot/skill_usage.go", "store.UsageOrigin(sk)"],
    ["internal/skill/tools.go", "t.store.UsageOrigin(sk).Begin("],
    ["internal/skill/tools.go", "defer usage.End(&err)"],
    ["internal/skill/usage.go", 'o.journal.write("begin",'],
    ["internal/skill/usage.go", 'c.journal.write("finish",'],
    ["internal/skill/usage.go", "AND identity=? AND form=?"],
    ["internal/skill/usage_store.go", "fileutil.RenameNoReplace(tmp, path)"],
    ["internal/skill/usage_store.go", 'os.Lstat(j.dir + ".ready")'],
    ["internal/skill/usage_writer.go", 'recordUsageGap(path, usageWrite{op: "shutdown"'],
    ["internal/control/turn_orchestrator.go", "c.skills.runSlash("],
    ["internal/control/controller.go", "c.submitInlineSkill("],
    ["internal/control/controller.go", "request.skillOrigin != skillOriginDigest(sk)"],
    ["internal/control/inbox_run.go", "inv.SkillOrigin = skillOriginDigest(sk)"],
    ["internal/control/inbox_run.go", "skillOrigin: invocation.SkillOrigin"],
    ["internal/control/skill_usage_replay.go", "receipt.record("],
    ["internal/control/inbox_refs.go", "withSkillLoads(req.Extra, req.skillLoads)"],
    ["internal/control/inbox_merge.go", "mergeSkillLoads(extra, envelopes)"],
    ["internal/control/inbox_merge.go", "if hasInboxInvocations(env)"],
    ["internal/control/inbox_steer.go", "return !hasInboxInvocations(env)"],
    ["internal/control/inbox_steer.go", "steerable := c.canSteerEnvelope(env)"],
    ["internal/control/inbox_steer.go", "recordSkillLoads("],
    ["internal/agent/subagent_wake.go", "profileWakeSource{}"],
    ["internal/cli/review.go", "skillStore.UsageOrigin(reviewSk).Begin("],
    ["internal/cli/review.go", "defer usage.End(&err)"],
    ["internal/acp/service.go", "onSkillLoad()"],
    ["internal/command/slashtool.go", "e.OnLoad(ctx)"],
    ["internal/agent/task.go", "spec.Worker.SkillOrigin.Begin("],
    ["internal/agent/task.go", "defer finishProfileDispatch("],
    ["internal/agent/skill_usage.go", "usage.Finish(*err)"],
    ["internal/agent/skill_usage.go", "call.Finish(*err)"],
    ["internal/agent/task_background.go", "spec.Worker.SkillOrigin.Resume("],
    ["internal/agent/task_background.go", "defer usage.End(&err)"],
    ["desktop/binds_skill_usage.go", "skill.ReadUsage("],
    ["desktop/binds_runtime.go", "defer flushDesktopWrites(a.flushQueuedTabsSave)"],
    ["desktop/shutdown.go", "skill.FlushUsage("],
    ["desktop/shutdown.go", "drains.Go("],
    ["desktop/shutdown.go", "drains.Wait()"],
    ["desktop/frontend/src/components/SkillUsageDialog.tsx", "candidate.path === item.path"],
    ["desktop/frontend/src/components/SkillUsageDialog.tsx", "await app.RevealPath(item.path)"],
    ["internal/cli/usage_catalog_lifecycle.go", "skill.FlushUsage("],
  ]) {
    const source = readFileSync(join(root, file), "utf8");
    const target = join(fixture, file);
    mkdirSync(dirname(target), { recursive: true });
    assert.ok(source.includes(wire), wire);
    for (let pos = source.indexOf(wire); pos >= 0; pos = source.indexOf(wire, pos + wire.length)) {
      count++;
      writeFileSync(target, source.slice(0, pos) + source.slice(pos + wire.length));
      const { failed } = runIntegrityChecks(fixture, checks.filter(c => c.file === file));
      if (!failed) missed.push(`${file} @ ${pos}: ${wire}`);
    }
  }
} finally {
  rmSync(fixture, { recursive: true, force: true });
}
assert.deepEqual(missed, []);
console.log(`tl2613: ${checks.length} anchors intact, ${count} disconnections detected`);
