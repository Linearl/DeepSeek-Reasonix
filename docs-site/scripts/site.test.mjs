import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { checkPages } from "./check.mjs";
import { legacyIds } from "./legacy-ids.mjs";

const read = path => readFileSync(new URL("../" + path, import.meta.url), "utf8");
const page = path => read("dist/" + path);
const base = process.env.DOCS_BASE_URL || "/DeepSeek-Reasonix/";
const latest = "https://github.com/Linearl/DeepSeek-Reasonix/releases/latest";

test("首页一次选择能进入安装、协作、审批和手机连接说明", () => {
  const home = page("index.html");
  for (const url of ["getting-started/install.html", "features/key-features.html#chat",
    "features/key-features.html#away", "features/key-features.html#phone"]) {
    assert.ok(home.includes(`href="${url}"`), url);
  }
  for (const section of ["getting-started", "features", "reference", "troubleshooting", "changelog", "about"]) {
    assert.ok(home.includes(`href="${base}${section}/"`), section);
  }
  assert.match(home, /<video [^>]*preload="none"/);
});

test("安装和故障恢复只从本分支下载", () => {
  for (const path of ["getting-started/install.html", "troubleshooting/logs.html", "troubleshooting/faq.html"]) {
    const links = [...page(path).matchAll(/href="([^"]*\/releases\/latest)"/g)].map(m => m[1]);
    assert.ok(links.length && links.every(url => url === latest), path);
    assert.doesNotMatch(page(path), /href="https:\/\/github.com\/esengine\/[^"]+\/releases/);
  }
});

test("保留原编号、折叠区和旧标题链接", () => {
  const index = page("features/feature-index.html");
  assert.ok([...index.matchAll(/<tr id="f-\d+">/g)].length >= 87);
  assert.equal([...page("features/key-features.html").matchAll(/<details class="acc">/g)].length, 6);
  for (const [name, aliases] of Object.entries(legacyIds)) {
    const html = page(name.replace(/\.md$/, ".html"));
    for (const id of Object.values(aliases).flat()) assert.ok(html.includes(` id="${id}"`), name + "#" + id);
  }
  assert.ok(page("changelog/2026-11.html").includes('id="v1-38-3-20261115-0841-span-class-vtag-vtag-internal-内部包-span"'));
  const month = page("changelog/2026-12.html");
  for (const id of ["2026-12-19", "2026-12-19-1-个包", "2026-12-19-2-个包"]) {
    assert.ok(month.includes(` id="${id}"`), id);
  }
});

test("技能表与编译时嵌入清单一致", () => {
  const embed = read("../internal/skill/builtincontent/embed.go");
  const names = [...embed.matchAll(/^\/\/go:embed ([^\s/]+)/gm)].map(m => m[1]);
  const doc = read("features/skills.md");
  const listed = [...doc.matchAll(/^\| (?:fork|上游) \| `([^`]+)` \|/gm)].map(m => m[1]);
  assert.deepEqual(listed.sort(), names.sort());
  assert.ok(doc.includes(`内置的 ${names.length} 个技能`));
});

const check = html => {
  const files = new Map([["index.html", html], ["features/index.html", '<h1 id="入口">文档</h1>']]);
  return checkPages(new Set(files.keys()), path => files.get(path), "/docs/");
};

test("相对链接、部署前缀和编码片段能定位", () => {
  check('<a href="features/#入口">甲</a><a href="/docs/features/#%E5%85%A5%E5%8F%A3">乙</a>');
});

for (const [label, input, error] of [
  ["站外前缀误用", '<a href="/features/">甲</a>', /无效站内链接/],
  ["页面缺失", '<a href="missing.html">甲</a>', /无效站内链接/],
  ["片段错误", '<a href="features/#失效">甲</a>', /无效站内链接/],
  ["重复标题", '<h2 id="x">甲</h2><h2 id="x">乙</h2>', /重复/],
  ["按钮转义", "<p>&lt;button&gt;全部展开&lt;/button&gt;</p>", /未渲染/],
]) test("拒绝" + label, () => assert.throws(() => check(input), error));
