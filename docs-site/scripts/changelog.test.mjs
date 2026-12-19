import { test } from "node:test";
import assert from "node:assert/strict";
import { checkReleases, prepareChangelog } from "./changelog.mjs";

const published = '<span class="vtag vtag-release">正式 Release</span>';
const internal = '<span class="vtag vtag-internal">内部包</span>';
const count = "<!-- changelog:counts -->";
const summary = "> **升级看点** 切回会话可保留阅读位置。";
const latest = "desktop-v1.38.3-20261219-0500";
const previous = "desktop-v1.38.3-20261115-0841";
const early = "desktop-v1.34.0+fork";

function fixture() {
  return [
    { rel: "index.md", body: `# 更新日志\n\n<!-- changelog:public -->\n\n${count}` },
    { rel: "releases.md", body: `${count}\n\n### ${early} ${published}` },
    { rel: "2026-11.md", body: `${count}\n\n## 2026-11-15（1 个包）\n\n### v1.38.3-20261115-0841 ${published}\n\n${summary}` },
    { rel: "2026-12.md", body: [
      count, "## 2026-12-19", `### 1.38.3-20261219-1830 ${internal}（未单独装机）`,
      `### 1.38.3-20261219-0500 ${published}`, summary, "- 工程细节",
    ].join("\r\n\r\n") },
  ];
}

test("从月页生成日、月和跨月计数，早期归档单列，正式版链接和说明可查", () => {
  const items = fixture();
  const tags = prepareChangelog(items);
  const [index, archive, nov, dec] = items;
  assert.deepEqual(tags.sort(), [early, previous, latest].sort());
  assert.match(index.body, /共 3 个不同版本（内部包 1、正式 Release 2）/);
  assert.match(index.body, /1 个早期正式版本/);
  assert.ok(index.body.includes("| [2026-12](2026-12.html) | 2 | 1 | 1 |"));
  assert.ok(index.body.indexOf(latest) < index.body.indexOf(previous));
  assert.ok(index.body.includes("切回会话可保留阅读位置。"));
  assert.ok(!index.body.includes("工程细节"));
  assert.ok(archive.body.includes("/releases/tag/desktop-v1.34.0%2Bfork"));
  assert.ok(nov.body.includes("## 2026-11-15（1 个包）"));
  assert.ok(dec.body.includes("## 2026-12-19（2 个包）"));
  assert.ok(dec.body.includes("本页 2 个包（内部包 1、正式 Release 1）"));
  assert.ok(dec.body.includes("未单独装机") && dec.body.includes("工程细节"));
  assert.ok(dec.body.includes(`/releases/tag/${latest}`));
  assert.ok(!dec.body.includes("/releases/tag/desktop-v1.38.3-20261219-1830"));
  assert.ok(items.every(item => !item.body.includes("<!-- changelog:")));
});

test("加内部包只写一个标题，无需同步三处数字", () => {
  const items = fixture();
  items[3].body += `\n\n### v1.38.3-20261219-2312 ${internal}`;
  prepareChangelog(items);
  assert.match(items[3].body, /## 2026-12-19（3 个包）/);
  assert.match(items[3].body, /本页 3 个包（内部包 2、正式 Release 1）/);
  assert.match(items[0].body, /共 4 个不同版本（内部包 2、正式 Release 2）/);
});

for (const [name, page, from, to, error] of [
  ["不同前缀的重复版本", 3, "工程细节", `工程细节\n\n### ${latest} ${internal}`, /版本重复/],
  ["重复日标题", 3, "工程细节", "工程细节\n\n## 2026-12-19", /日期/],
  ["不存在的日期", 2, "2026-11-15", "2026-11-31", /日期/],
  ["错误标题层级导致漏记", 3, "### 1.38.3-20261219-1830", "#### 1.38.3-20261219-1830", /版本标题/],
  ["版本归错日", 3, "20261219-1830", "20261218-1830", /日期与版本不符/],
  ["旧日计数有误", 2, "1 个包", "2 个包", /日计数异常/],
  ["月页手填值", 2, count, `本页 2 个包\n\n${count}`, /手填/],
  ["索引手填总数", 0, count, "共 128 个不同版本", /手填/],
  ["索引丢失汇总入口", 0, count, "", /changelog:counts/],
  ["标记与文字不符", 2, "vtag-release", "vtag-internal", /发行标记/],
  ["正式版误改为内部包", 2, published, internal, /升级看点/],
  ["正式版缺用户说明", 2, summary, "", /升级看点/],
]) {
  test(`拒绝${name}`, () => {
    const items = fixture();
    items[page].body = items[page].body.replace(from, to);
    assert.throws(() => prepareChangelog(items), error);
  });
}

test("逐项核对 GitHub 标签和下载资产，忽略草稿及预发布，不能只比总数", () => {
  const tags = prepareChangelog(fixture());
  const releases = tags.map(tag_name => ({ tag_name, draft: false, prerelease: false, assets: [{}] }));
  const other = { ...releases[0], tag_name: "desktop-v1.38.3-20261219-1830" };
  checkReleases(tags, [releases, [{ ...other, draft: true }, { ...other, prerelease: true }]]);
  assert.throws(() => checkReleases(tags, [...releases.slice(1), other]), /未正式发行.*文档遗漏或误标.*1830/);
  assert.throws(() => checkReleases(tags, [{ ...other, assets: [] }]), /没有下载资产/);
  assert.throws(() => checkReleases(tags, []), /GitHub 未正式发行/);
});
