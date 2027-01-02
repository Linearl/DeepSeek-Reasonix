// auto_coverage 单测（node --test scripts/auto_coverage.test.mjs）。
// tl2683：正反双测——分类边界/覆写优先/空包与坏库可解释报错/--out 落盘/--selftest。
// fixture 库经临时 build_db.py 构造（spawnSync 直传 argv，不经 shell）。
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const CLI = join(HERE, "auto_coverage.py");

function run(args) {
  const p = spawnSync("python", ["-I", CLI, ...args], { encoding: "utf8", timeout: 60_000 });
  return { rc: p.status ?? 1, out: `${p.stdout ?? ""}`, err: `${p.stderr ?? ""}` };
}

function makeFixtureDir() {
  const dir = mkdtempSync(join(tmpdir(), "autocov-"));
  const build = join(dir, "build_db.py");
  // 临时 TL 库：901 包 4 件（auto/semi/排期 none/空证据 none）+ 902 包 1 件（跨包对照）
  writeFileSync(build, `# -*- coding: utf-8 -*-
import sqlite3, sys
db = sys.argv[1]
conn = sqlite3.connect(db)
conn.execute("CREATE TABLE tasks (num INTEGER PRIMARY KEY, title TEXT, status TEXT, "
             "commit_ref TEXT, leftover TEXT, target_pack INTEGER)")
rows = [
    (3101, "单测绿件", "done", "交付 f00d: PlanUsageTest 4/4 绿+repolint clean", "", 901),
    (3102, "CDP 采点件", "watching", "装机面验证通过（CDP 0756, tmp/scripts/cdp_x_probe.py）", "", 901),
    (3103, "排期登记件", "watching", "包901装机分流 起算20270109", "", 901),
    (3104, "空证据件", "done", "", "", 901),
    (3105, "跨包件", "done", "go test 全绿", "", 902),
]
conn.executemany("INSERT INTO tasks VALUES (?,?,?,?,?,?)", rows)
conn.commit()
conn.close()
print("OK")
`, "utf8");
  const db = join(dir, "tasklist.db");
  const p = spawnSync("python", ["-I", build, db], { encoding: "utf8", timeout: 60_000 });
  assert.equal(p.status, 0, `fixture 建库失败: ${p.stderr}`);
  return { dir, db };
}

test("selftest：内置 29 用例全绿退出 0", () => {
  const { rc, out } = run(["--selftest"]);
  assert.equal(rc, 0, out);
  assert.match(out, /SELFTEST OK \d+ cases/);
});

test("用法错：无参退出 2；--pack 与 --nums 同给退出 2", () => {
  assert.equal(run([]).rc, 2);
  const both = run(["--pack", "901", "--nums", "tl3101"]);
  assert.equal(both.rc, 2);
  assert.match(both.err, /须且只须/);
});

test("坏库可解释报错：库文件不存在退出 2 且指名路径", () => {
  const { rc, err } = run(["--pack", "901", "--db", join(tmpdir(), "no-such-db-x9.db")]);
  assert.equal(rc, 2);
  assert.match(err, /TL 库不存在/);
});

test("空包可解释报错：pack 999 无任务退出 2", () => {
  const { db } = makeFixtureDir();
  const { rc, err } = run(["--pack", "999", "--db", db]);
  assert.equal(rc, 2);
  assert.match(err, /无任务/);
  assert.match(err, /核对 target_pack/);
});

test("正测：901 包逐件形态与覆盖率（auto 1/semi 1/none 2）", () => {
  const { db } = makeFixtureDir();
  const { rc, out, err } = run(["--pack", "901", "--db", db]);
  assert.equal(rc, 0, err);
  const report = JSON.parse(out);
  assert.equal(report.summary.total, 4);
  assert.equal(report.summary.auto, 1);
  assert.equal(report.summary.semi, 1);
  assert.equal(report.summary.none, 2);
  assert.equal(report.summary.coverage_pct, "1/4=25.0%");
  const byNum = Object.fromEntries(report.items.map((r) => [r.num, r]));
  assert.equal(byNum[3101].verdict, "auto"); // 4/4 绿+repolint clean
  assert.equal(byNum[3102].verdict, "semi"); // CDP 装机面人工判读
  assert.equal(byNum[3102].evidence_field, "commit_ref");
  assert.match(byNum[3102].evidence_hit, /cdp-probe/);
  assert.equal(byNum[3103].verdict, "none"); // 装机分流=排期登记
  assert.equal(byNum[3104].verdict, "none"); // 证据文本为空
  assert.match(byNum[3104].evidence_hit, /为空/);
});

test("--nums 混写清单与跨包件（902 包 go test 件可按号取出）", () => {
  const { db } = makeFixtureDir();
  const { rc, out, err } = run(["--nums", "tl3105,3101", "--db", db]);
  assert.equal(rc, 0, err);
  const report = JSON.parse(out);
  assert.deepEqual(report.items.map((r) => r.num), [3101, 3105]);
  assert.equal(report.items[1].verdict, "auto");
});

test("覆写优先：tl3101 auto 覆写为 none，source=override 且覆盖率随写翻落", () => {
  const { dir, db } = makeFixtureDir();
  const ov = join(dir, "ov.json");
  writeFileSync(ov, JSON.stringify({
    tl3101: { verdict: "none", reason: "人工复核：单测面不算装机验证证据" },
    "3102": "auto",
  }), "utf8");
  const { rc, out, err } = run(["--pack", "901", "--db", db, "--override", ov]);
  assert.equal(rc, 0, err);
  const report = JSON.parse(out);
  const byNum = Object.fromEntries(report.items.map((r) => [r.num, r]));
  assert.equal(byNum[3101].verdict, "none"); // 启发式 auto → 覆写 none
  assert.equal(byNum[3101].source, "override");
  assert.match(byNum[3101].override_reason, /人工复核/);
  assert.equal(byNum[3102].verdict, "auto"); // 启发式 semi → 覆写 auto
  assert.equal(byNum[3102].source, "override");
  assert.equal(byNum[3103].source, "heuristic"); // 未覆写件不受影响
  // 覆写双向生效：3101 auto→none、3102 semi→auto，净 auto 数不变（1/4）
  assert.equal(report.summary.coverage_pct, "1/4=25.0%");
});

test("坏覆写表：非法形态值退出 2 且可解释", () => {
  const { dir, db } = makeFixtureDir();
  const ov = join(dir, "bad.json");
  writeFileSync(ov, '{"3101": "broken"}', "utf8");
  const { rc, err } = run(["--pack", "901", "--db", db, "--override", ov]);
  assert.equal(rc, 2);
  assert.match(err, /verdict 非法/);
});

test("--out 落盘与 stdout SUMMARY 行一致，JSON 读回同源", () => {
  const { dir, db } = makeFixtureDir();
  const outPath = join(dir, "report.json");
  const { rc, out, err } = run(["--pack", "901", "--db", db, "--out", outPath]);
  assert.equal(rc, 0, err);
  assert.match(out, /SUMMARY pack=901 .*total=4 auto=1 semi=1 none=2 coverage=1\/4=25\.0%/);
  const back = JSON.parse(readFileSync(outPath, "utf8"));
  assert.equal(back.tool, "auto_coverage");
  assert.equal(back.summary.total, 4);
  assert.equal(back.items.length, 4);
});
