import assert from "node:assert/strict";
import {
  defaultUsageFilters, localStamp, projectUsage, usageColumns, usageResults, usageStates, usageWindows,
  type SkillCall, type SkillUsageItem, type SkillUsageReport, type UsageFilters,
} from "../lib/skillUsage";

process.env.TZ = "Asia/Shanghai";
const now = Date.parse("2026-07-01T12:00:00+08:00");
const ago = (days: number) => now - days * 86_400_000;
const at = (date: string) => Date.parse(`2026-${date}+08:00`);
function call(id: string, result: SkillCall["result"], time = ago(1), trigger: SkillCall["trigger"] = "auto"): SkillCall {
  return { id, result, trigger, at: time, form: result === "loaded" ? "inline" : "subagent",
    entry: "run_skill", host: "desktop", version: "fixture", parent: "" };
}
function item(name: string, calls: SkillCall[] = [], extra: Partial<SkillUsageItem> = {}): SkillUsageItem {
  return { name, scope: "project", path: `fixture/project/.reasonix/skills/${name}/SKILL.md`, plugin: "",
    visible: true, enabled: true, available: true, firstSeen: ago(120), since: ago(120), calls, ...extra };
}
const report: SkillUsageReport = {
  started: ago(120), since: ago(120), last: now, now, gap: 0, version: "fixture", unattributed: 0,
  items: [
    item("syn-alpha", [
      call("c-success-1", "success", at("06-30T10:00:00"), "explicit"),
      call("c-fail-2", "failure", at("06-30T10:01:00")),
      call("c-success-3", "success", at("06-30T10:02:00")),
    ]),
    item("syn-guide", [call("g-load-explicit", "loaded", ago(2), "explicit"), call("g-load-auto", "loaded")]),
    item("deploy", [call("p1", "success"), call("p2", "success")]),
    item("deploy", [call("g1", "failure")], { scope: "global", path: "fixture/global/skills/deploy/SKILL.md" }),
    item("skill-library", [call("lib-1", "loaded")]), item("syn-rare-helper"),
    item("syn-unused-observed"),
    item("syn-never-new", [], { since: ago(10), firstSeen: ago(10) }),
    item("syn-never-gap", [], { since: ago(30) }),
    item("syn-disabled", [], { enabled: false, since: 0 }),
    item("syn-disabled-used", [call("d", "failure")], { enabled: false, since: 0 }),
    item("syn-edge-in", [call("in", "success", at("06-02T00:00:00"))]),
    item("syn-edge-out", [call("out", "success", at("06-01T23:59:59"))]),
    item("syn-old-90", [call("old", "success", at("04-02T12:00:00"))]),
    item("syn-old-89", [call("less", "success", at("04-03T12:00:00"))]),
    item("waiting", [call("x", "cancelled"), call("y", "unfinished")], { plugin: "fixture-plugin" }),
    item("past", [call("past", "failure")], { visible: false, available: false }),
  ],
};
const run = (patch: Partial<UsageFilters> = {}, data = report) =>
  projectUsage(data, { ...defaultUsageFilters, ...patch }, skill => skill.plugin || skill.scope);
const view = run();
const row = (name: string) => {
  const match = view.rows.find(entry => entry.name === name);
  assert.ok(match, name);
  return match;
};
assert.equal(view.rows.length, report.items.length - 1);
assert.equal(view.archived, 1);
assert.equal(view.ranking[0].name, "syn-alpha");
assert.equal(row("syn-alpha").count, 3);
assert.deepEqual(row("syn-alpha").counts, { explicit: 1, auto: 2, success: 2, failure: 1, loaded: 0, cancelled: 0, unfinished: 0 });
assert.equal(localStamp(row("syn-alpha").latest), "2026-06-30 10:02:00");
assert.equal(row("syn-alpha").days, 1);
assert.equal(row("syn-guide").counts.loaded, 2);
assert.equal(row("syn-guide").counts.success, 0);
assert.equal(row("syn-rare-helper").count, 0);
assert.deepEqual(run({ search: "DEPLOY" }).ranking.map(r => [r.source, r.count]), [["project", 2], ["global", 1]]);
assert.equal(run({ source: "global" }).rows[0].counts.failure, 1);
assert.equal(run({ search: "plugin" }).total, 2);
assert.equal(run({ state: "archived" }).rows[0].name, "past");
assert.equal(row("syn-unused-observed").state, "observed");
assert.equal(row("syn-never-new").state, "new");
assert.equal(row("syn-never-gap").state, "insufficient");
assert.equal(row("syn-disabled").state, "disabled");
assert.equal(row("syn-disabled-used").count, 1);
assert.equal(view.buckets.disabled, 2);
assert.equal(view.buckets.never, 2);
assert.equal(view.buckets.observed, 2);
assert.equal(run({}, { ...report, started: now, since: now, items: [item("fresh")] }).rows[0].state, "insufficient");
assert.equal(run({}, { ...report, gap: ago(2) }).buckets.observed, 0);
assert.equal(run({}, { ...report, since: 0 }).buckets.observed, 0);
const hidden = run({}, { ...report, items: [item("deploy", [], { shadowed: true })] });
assert.equal(hidden.rows[0].state, "insufficient");
assert.equal(hidden.buckets.observed, 0);
assert.equal(localStamp(view.from), "2026-06-02 00:00:00");
assert.equal(localStamp(view.until), "2026-07-02 00:00:00");
assert.equal(row("syn-edge-in").count, 1);
assert.equal(row("syn-edge-out").count, 0);
assert.equal(row("syn-edge-out").days, 30);
assert.equal(row("syn-edge-out").state, "used");
assert.equal(row("syn-edge-out").bucket, "month");
assert.equal(run({}, { ...report, items: [item("syn-end", [call("end", "success", at("07-02T00:00:00"))])] }).total, 0);
assert.equal(row("syn-old-90").bucket, "old");
assert.equal(row("syn-old-89").bucket, "quarter");
assert.equal(run({ range: 90 }).rows.find(r => r.name === "syn-old-90")?.count, 0);
assert.equal(run({ range: 0 }).rows.find(r => r.name === "syn-old-90")?.count, 1);
assert.equal(run({ result: "failure", trigger: "explicit" }).total, 0);
assert.equal(run({ result: "loaded", trigger: "explicit" }).total, 1);
const oldSuccess = run({ search: "syn-edge-out", result: "success", range: 7 });
assert.equal(oldSuccess.rows[0].count, 0);
assert.equal(oldSuccess.rows[0].days, 30);
assert.deepEqual(oldSuccess.buckets, run({ search: "syn-edge-out", result: "success", range: 90 }).buckets);
const sameScope = run({}, { ...report, items: [
  item("deploy", [call("b", "loaded")], { scope: "custom", path: "fixture/b/deploy.md" }),
  item("deploy", [call("a", "loaded")], { scope: "custom", path: "fixture/a/deploy.md" }),
] });
assert.equal(sameScope.rows.length, 2);
assert.notEqual(sameScope.rows[0].source, sameScope.rows[1].source);
for (const range of usageWindows) {
  for (const patch of [
    ...usageColumns.map(sort => ({ sort, descending: false })),
    ...usageStates.map(state => ({ state })),
    ...usageResults.map(result => ({ result })),
    { trigger: "explicit" as const }, { trigger: "auto" as const }, { source: "global" }, { search: "guide" },
  ]) {
    const v = run({ ...patch, range });
    assert.equal(v.total, v.ranking.reduce((sum, r) => sum + r.count, 0));
    assert.equal(v.total, v.rows.reduce((sum, r) => sum + r.count, 0));
    assert.equal(v.rows.length, Object.values(v.buckets).reduce((a, b) => a + b, 0));
    for (const [i, r] of v.ranking.entries()) {
      assert.equal(r, v.rows.find(item => item.key === r.key));
      assert.ok(r.count && (!i || v.ranking[i - 1].count >= r.count));
      assert.equal(r.count, r.counts.explicit + r.counts.auto);
      assert.equal(r.count, usageResults.reduce((sum, key) => sum + r.counts[key], 0));
    }
  }
}
for (const sort of usageColumns) {
  for (const descending of [true, false]) {
    const sorted = run({ sort, descending }).rows.filter(r => r.latest);
    const values = sorted.map(r => r[sort] ?? 0);
    const expected = [...values].sort((a, b) => typeof a === "string" ? a.localeCompare(String(b)) : a - Number(b));
    assert.deepEqual(values, descending ? expected.reverse() : expected);
  }
}
