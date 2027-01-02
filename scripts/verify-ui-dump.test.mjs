// verify-ui-dump 单测（node --test scripts/verify-ui-dump.test.mjs）。
// 判读面正反双测离线跑：展开态+已滚入图=0；lazy 未滚入（防呆①）=1；折叠态
// 工具行（防呆②）=1；uiautomator XML 转证判读混合=1；无参=2。
// 采点形制对照 tl2320/tl2638 判例（复制整条按钮、工具行、fold 态）。
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const CLI = join(HERE, "verify-ui-dump.py");

function run(args) {
  const p = spawnSync("python", [CLI, ...args], { encoding: "utf8", timeout: 60_000 });
  return { rc: p.status ?? 1, out: `${p.stdout ?? ""}${p.stderr ?? ""}` };
}

function writeJson(dir, name, doc) {
  const p = join(dir, name);
  writeFileSync(p, JSON.stringify(doc), "utf8");
  return p;
}

test("ui-dump --selftest 退出 0", () => {
  const { rc, out } = run(["--selftest"]);
  assert.equal(rc, 0, out);
  assert.match(out, /SELFTEST OK 8 cases/);
});

test("ui-dump 判读正测：展开态+图片已滚入已加载 → 退出 0", () => {
  const dir = mkdtempSync(join(tmpdir(), "uidump-"));
  const ev = writeJson(dir, "ev.json", {
    source: "cdp", fold_expanded: true,
    records: [
      { selector: ".turn-tools", count: 2, texts: ["复制整条", "收藏"] },
      { images: [{ src: "x.png", naturalWidth: 100, complete: true, scrolled: true }] },
    ],
  });
  const rules = writeJson(dir, "rules.json", { title: "正测", rules: [
    { case: "工具行在", source: "cdp", op: "count", selector: ".turn-tools",
      min: 1, fold_expanded_required: true },
    { case: "复制整条", source: "cdp", op: "text_contains", selector: ".turn-tools",
      contains: "复制整条" },
    { case: "图片已加载", source: "cdp", op: "image_loaded", min: 1 },
  ] });
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 0, out);
  assert.match(out, /SUMMARY pass=3\/3/);
});

test("ui-dump 防呆①：lazy 图未 scrollIntoView → 采点无效 FAIL 退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "uidump-"));
  const ev = writeJson(dir, "ev.json", {
    source: "cdp", fold_expanded: true,
    records: [{ images: [{ src: "y.png", naturalWidth: 0, complete: false, scrolled: false }] }],
  });
  const rules = writeJson(dir, "rules.json", { rules: [
    { case: "图片已加载", source: "cdp", op: "image_loaded", min: 1 },
  ] });
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /scrollIntoView/);
  assert.match(out, /懒加载/);
});

test("ui-dump 防呆②：折叠态验工具行 → FAIL「须展开」退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "uidump-"));
  const ev = writeJson(dir, "ev.json", {
    source: "cdp", fold_expanded: false,
    records: [{ selector: ".turn-tools", count: 0, texts: [] }],
  });
  const rules = writeJson(dir, "rules.json", { rules: [
    { case: "工具行在", source: "cdp", op: "count", selector: ".turn-tools",
      min: 1, fold_expanded_required: true },
  ] });
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /须先展开或改判据/);
});

test("ui-dump --xml 转证后判读：uiautomator 混合判定", () => {
  const dir = mkdtempSync(join(tmpdir(), "uidump-"));
  const xml = join(dir, "dump.xml");
  writeFileSync(xml, '<?xml version="1.0"?>\n<hierarchy>'
    + '<node class="android.widget.FrameLayout"/>'
    + '<node text="复制整条" content-desc="复制整条" resource-id="com.gc:id/copy_btn" class="android.widget.Button"/>'
    + '<node text="发送" class="android.widget.Button"/></hierarchy>', "utf8");
  const ev = join(dir, "ev.json");
  const conv = run(["--xml", xml, "--out", ev]);
  assert.equal(conv.rc, 0, conv.out);
  assert.match(conv.out, /XML 3 nodes/);

  const rules = writeJson(dir, "rules.json", { rules: [
    { case: "复制按钮在", source: "uiautomator", attr: "text", match: "复制整条", min: 1 },
    { case: "resource-id", source: "uiautomator", attr: "resource-id",
      match: "copy_btn", min: 1 },
    { case: "不存在的控件", source: "uiautomator", attr: "text", match: "撤回", min: 1 },
  ] });
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /\[PASS\] 复制按钮在/);
  assert.match(out, /\[PASS\] resource-id/);
  assert.match(out, /\[FAIL\] 不存在的控件/);
});

test("ui-dump 无参用法退出 2", () => {
  const { rc } = run([]);
  assert.equal(rc, 2);
});
