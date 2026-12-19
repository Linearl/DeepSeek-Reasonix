// 月页标题是站内版本清单。构建不访问网络，发布时另用 --check-releases 核对 GitHub。
import { readFileSync, readdirSync } from "node:fs";
import { pathToFileURL } from "node:url";

const dayHeading = /^## (\d{4}-\d\d-\d\d)(?:（(\d+) 个包）)?$/;
const versionHeading = /^### (?:desktop-v|v)?(\d+\.\d+\.\d+(?:-(\d{8})-\d{4}|\+fork)?) <span class="vtag vtag-(release|internal)">(正式 Release|内部包)<\/span>(?:（.*）)?$/;
const summaryPrefix = "> **升级看点** ";

function fill(item, name, content) {
  const marker = `<!-- changelog:${name} -->`;
  if (item.body.split(marker).length !== 2) throw new Error(`${item.rel} 应恰有一个 ${marker}`);
  item.body = item.body.replace(marker, () => content);
}

function parsePage(item, versions) {
  const { rel } = item;
  const archive = rel === "releases.md";
  const month = rel.slice(0, 7);
  const lines = item.body.split(/\r?\n/);
  let day;
  let total = 0;
  let published = 0;

  // 接受仍带旧式日计数的草稿，但拒绝过期计数。新稿只需日期。
  function finishDay() {
    if (!day) return;
    const { date, count, stated, index } = day;
    if (!count || (stated != null && Number(stated) !== count)) {
      throw new Error(`${rel} ${date} 日计数异常，实际 ${count} 个包，请只写日期`);
    }
    lines[index] = `## ${date}（${count} 个包）`;
  }

  for (const [index, line] of lines.entries()) {
    if (/^##\s/.test(line)) {
      finishDay();
      const [, date, stated] = dayHeading.exec(line) ?? [];
      if (archive || !date?.startsWith(month) || !Number.isFinite(Date.parse(date))
        || new Date(date).toISOString().slice(0, 10) !== date || (day && day.date <= date)) {
        throw new Error(`${rel} 日期应属于当月、唯一且倒序，发现 ${line}`);
      }
      day = { date, stated, index, count: 0 };
      continue;
    }
    if (!/^###\s/.test(line) && !line.includes('class="vtag ')) continue;
    const [, version, date, type, label] = versionHeading.exec(line) ?? [];
    const released = type === "release";
    if (!version || released !== (label === "正式 Release") || (archive && !released)) {
      throw new Error(`${rel} 版本标题或发行标记错误，发现 ${line}`);
    }
    const tag = `desktop-v${version}`;
    if (versions.has(tag)) throw new Error(`${rel} 版本重复 ${tag}`);
    if (!archive) {
      if (!day || date !== day.date.replaceAll("-", "")) throw new Error(`${rel} 日期与版本不符 ${tag}`);
      day.count++;
    }

    const url = `https://github.com/Linearl/DeepSeek-Reasonix/releases/tag/${encodeURIComponent(tag)}`;
    let summary;
    if (archive) {
      lines[index] += `\n\n[查看当时的发行说明](${url})`;
    } else {
      let next = index + 1;
      while (next < lines.length && !lines[next].trim()) next++;
      if (lines[next]?.startsWith(summaryPrefix)) summary = lines[next].slice(summaryPrefix.length).trim();
      if (released !== Boolean(summary) || summary?.includes("|")) {
        throw new Error(`${rel} ${tag} 仅正式版须在标题下一段写单行「${summaryPrefix}摘要」，不含表格分隔符`);
      }
      if (released) lines[next] += `\n\n[发行说明与下载](${url}) · **工程记录**`;
    }
    total++;
    if (released) published++;
    versions.set(tag, { version, released, summary, url });
  }
  finishDay();
  if (!total) throw new Error(`${rel} 缺少版本记录`);
  item.body = lines.join("\n");
  const counts = archive ? `本页收录 ${total} 个早期正式版本。`
    : `本页 ${total} 个包（内部包 ${total - published}、正式 Release ${published}）。`;
  fill(item, "counts", counts);
  return { month, total, published };
}

export function prepareChangelog(items) {
  const index = items.find(item => item.rel === "index.md");
  const archive = items.find(item => item.rel === "releases.md");
  if (!index || !archive) throw new Error("更新日志必须保留 index.md 与 releases.md");
  for (const { rel, body } of items) {
    const intro = body.split(/^##\s/m, 1)[0];
    if (/(?:本页|共|合计)\s*\d+\s*个|（内部\s*\d+／Release/.test(rel === "index.md" ? body : intro)) {
      throw new Error(`${rel} 不应手填汇总数字，请使用 changelog:counts`);
    }
  }

  const versions = new Map();
  const early = parsePage(archive, versions);
  const months = items.filter(item => /^\d{4}-\d{2}\.md$/.test(item.rel))
    .map(item => parsePage(item, versions)).sort((a, b) => b.month.localeCompare(a.month));
  if (!months.length || months.length + 2 !== items.length) throw new Error("更新日志月页应使用 YYYY-MM.md 文件名");
  // 只按版本末尾的 YYYYMMDD-HHMM 排序，忽略版本基线差异。
  const releases = [...versions.values()].filter(v => v.summary)
    .sort((a, b) => b.version.slice(-13).localeCompare(a.version.slice(-13)));
  const total = versions.size - early.total;
  fill(index, "public", [
    "| 桌面正式版 | 升级看点 |",
    "| --- | --- |",
    ...releases.map(v => `| [${v.version}](${v.url}) | ${v.summary} |`),
  ].join("\n"));
  fill(index, "counts", [
    `月页共 ${total} 个不同版本（内部包 ${total - releases.length}、正式 Release ${releases.length}）。另有 [${early.total} 个早期正式版本](releases.html)。`,
    "",
    "| 月份 | 版本数 | 内部包 | 正式版 |",
    "| --- | --- | --- | --- |",
    ...months.map(m => `| [${m.month}](${m.month}.html) | ${m.total} | ${m.total - m.published} | ${m.published} |`),
  ].join("\n"));
  return [...versions].filter(([, v]) => v.released).map(([tag]) => tag);
}

// 输入为 gh api releases 返回的数组，或 --paginate --slurp 产生的分页数组。
export function checkReleases(tags, pages) {
  const actual = new Set();
  for (const release of pages.flat()) {
    const { tag_name: tag, draft, prerelease, assets } = release;
    if (!tag || typeof draft !== "boolean" || typeof prerelease !== "boolean") throw new Error("GitHub 发行数据不完整");
    if (draft || prerelease || !tag.startsWith("desktop-v")) continue;
    if (!assets?.length) throw new Error(`GitHub 正式版没有下载资产 ${tag}`);
    actual.add(tag);
  }
  const missing = tags.filter(tag => !actual.has(tag));
  const extra = [...actual].filter(tag => !tags.includes(tag));
  if (missing.length || extra.length) {
    throw new Error(`GitHub 未正式发行 [${missing.join(", ")}]，文档遗漏或误标 [${extra.join(", ")}]`);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  if (process.argv[2] !== "--check-releases") throw new Error("请传入 --check-releases 并从标准输入提供 GitHub 发行 JSON");
  const dir = new URL("../changelog/", import.meta.url);
  const items = readdirSync(dir).filter(rel => rel.endsWith(".md"))
    .map(rel => ({ rel, body: readFileSync(new URL(rel, dir), "utf8") }));
  const tags = prepareChangelog(items);
  checkReleases(tags, JSON.parse(readFileSync(0, "utf8").replace(/^\uFEFF/, "")));
  console.log(`已核对 ${tags.length} 个桌面正式版本，发行标签一致，均有下载资产。`);
}
