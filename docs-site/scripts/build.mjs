#!/usr/bin/env node
// 产品文档静态站。仅使用 Node 标准库，支持的 Markdown 子集见 docs-site/README.md。

import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, relative, sep } from "node:path";
import { fileURLToPath } from "node:url";

import { prepareChangelog } from "./changelog.mjs";
import { validateSite } from "./check.mjs";
import { legacyIds } from "./legacy-ids.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, "..");
const output = join(root, "dist");

// ── 站点元信息 ────────────────────────────────────────────────────────────
const SITE = {
  name: "Reasonix 产品文档",
  tagline: "Reasonix —— 面向个人与团队的 AI 编码协作桌面端。",
  baseUrl: process.env.DOCS_BASE_URL || "/DeepSeek-Reasonix/",
  repoUrl: "https://github.com/Linearl/DeepSeek-Reasonix",
};

// 本地预览在服务根下还原 Pages 前缀，生产构建仍直接上传 dist/。
if (!/^\/(?:[a-zA-Z0-9_-]+\/)*$/.test(SITE.baseUrl)) throw new Error("DOCS_BASE_URL 必须是以 / 开头和结尾的站内路径");
const dist = process.argv.includes("--preview") ? join(output, SITE.baseUrl.slice(1)) : output;

// 目录定义：slug 决定 URL 前缀与 dist 子目录，label/navOrder 决定导航顺序。
const SECTIONS = [
  { slug: "getting-started", label: "快速开始", navOrder: 1, blurb: "安装、首次运行、第一段对话。" },
  { slug: "features", label: "功能", navOrder: 2, blurb: "会话、工作区、扩展、实验室等核心能力。" },
  { slug: "reference", label: "参考", navOrder: 3, blurb: "配置项、命令、工具清单的查表式参考。" },
  { slug: "troubleshooting", label: "疑难排查", navOrder: 4, blurb: "日志位置、常见报错、诊断入口。" },

  { slug: "changelog", label: "更新日志", navOrder: 5, blurb: "版本时间线：按月分页，正式 Release 与内部包分开标注。" },
  { slug: "about", label: "关于", navOrder: 6, blurb: "上游问题、开发方法论、fork 取舍、版本规则与路线图。", rootPage: "about.md" },
];

// ── Markdown → HTML（够用子集）────────────────────────────────────────────
function escapeHtml(s) {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}

function inline(text) {
  // 任务 1263：白名单 HTML 透传。文档作者只写这几类装饰元素（徽章/编号
  // chip/版本标注），escape 之前先摘出占位保护，其余一律转义——不放开
  // 任意 HTML，避免把静态文档站变成注入面。
  // 任务 1358：changelog 已拆为纯 md 平铺（不再用块级 HTML），但白名单
  // 不能收窄——features/key-features 的手风琴折叠（tl1271）依赖 details/
  // summary 透传，收窄会把它转义成可见文本（20261102 实测）。
  const rawFragments = [];
  const allowed = /<(?:span|div|section|details|summary|p) class="(?:badge|fnum|vtag|tl-date|acc)[^"]*"[^>]*>|<(?:details|summary)(?:\s[^>]*)?>|<\/(?:span|div|section|details|summary|p)>|<video(?:\s[^>]*)?>|<\/video>/g;
  let src = String(text).replace(allowed, (m) => { rawFragments.push(m); return `\u0002${rawFragments.length - 1}\u0002`; });
  let out = escapeHtml(src);
  // 行内代码先摘出来保护，避免被下面的规则误伤。
  const codeSpans = [];
  out = out.replace(/`([^`]+)`/g, (_, c) => { codeSpans.push(c); return `\u0000${codeSpans.length - 1}\u0000`; });
  out = out.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
  out = out.replace(/(^|[\s(])\*([^*\n]+)\*/g, "$1<em>$2</em>");
  // 链接 [text](url)
  out = out.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, label, href) => {
    const external = /^https?:\/\//.test(href);
    const rel = external ? ' rel="noopener" target="_blank"' : "";
    return `<a href="${href}"${rel}>${label}</a>`;
  });
  out = out.replace(/\u0000(\d+)\u0000/g, (_, i) => `<code>${codeSpans[Number(i)]}</code>`);
  // 还原白名单 HTML 片段
  out = out.replace(/\u0002(\d+)\u0002/g, (_, i) => rawFragments[Number(i)]);
  return out;
}

// 标题允许显式的短链接。徽章、包数发生变化时，保留此前分享过的旧地址。
function slug(text) {
  return text.toLowerCase().replace(/[^\w\u4e00-\u9fa5]+/g, "-").replace(/^-+|-+$/g, "");
}

function heading(level, source, context) {
  const explicit = /\s+\{#([a-z][\w-]*)\}$/i.exec(source);
  const text = explicit ? source.slice(0, explicit.index) : source;
  const label = text.replace(/<span class="[^"]+">.*?<\/span>/g, "").replace(/（\d+ 个包）$/, "").trim();
  const id = explicit?.[1] || slug(label) || slug(text);
  const aliases = new Set([slug(text), ...(context.aliases?.[id] ?? [])]);
  // 同一天继续出包时，先前按包数分享过的链接也要可达。
  const day = /^(\d{4}-\d{2}-\d{2})（(\d+) 个包）$/.exec(text);
  if (day && context.month) {
    for (let n = 1; n < Number(day[2]); n++) aliases.add(`${day[1]}-${n}-个包`);
  }
  if (context.month && text.includes('class="vtag vtag-release"')) {
    aliases.add(slug(text.replace("vtag-release", "vtag-internal").replace("正式 Release", "内部包")));
  }
  aliases.delete(id);
  const targets = [...aliases].map(key => `<span class="anchor" id="${key}"></span>`).join("");
  if (level === 2 || (level === 3 && explicit)) {
    context.toc?.push(`<li><a href="#${id}">${inline(label)}</a></li>`);
  }
  return `<h${level} id="${id}">${targets}${inline(text)}</h${level}>`;
}

function renderArticle(md, path) {
  const toc = [];
  const body = markdownToHtml(md, {
    toc, aliases: legacyIds[path],
    month: /^changelog\/\d{4}-\d\d\.md$/.test(path),
    featureIndex: path === "features/feature-index.md",
  });
  const article = `<article class="prose">${body}</article>`;
  if (toc.length < 2) return article;
  const links = `<ul>${toc.join("")}</ul>`;
  return `<div class="reading">
    <nav class="toc" aria-label="本页目录">
      <details><summary>本页目录</summary>${links}</details>
      <div><strong>本页目录</strong>${links}</div>
    </nav>${article}</div>`;
}

function renderHome(md) {
  const blocks = md.split(/^<!-- home:(\w+) -->\s*$/gm);
  if (blocks.filter((_, i) => i % 2).join() !== "start,tasks,reference") throw new Error("index.md 首页分区或顺序有误");
  const parts = blocks.filter((_, i) => i % 2 === 0);
  const [hero, start, tasks, reference] = parts.map(part => markdownToHtml(part, { aliases: legacyIds["index.md"] }));
  return `<article class="home">
    <div class="hero"><div class="intro">${hero}</div><aside>${start}</aside></div>
    <section class="tasks">${tasks}</section>
    <section class="prose">${reference}</section>
  </article>`;
}

function markdownToHtml(md, context = {}) {
  const lines = md.replace(/\r\n/g, "\n").split("\n");
  const out = [];
  let i = 0;
  let listType = null; // "ul" | "ol" | null

  const closeList = () => { if (listType) { out.push(`</${listType}>`); listType = null; } };

  while (i < lines.length) {
    const line = lines[i];

    // 折叠区标签独占一行，避免被裹进段落。
    if (/^\s*<(?:div class="(?:timeline|inner|acc)"|\/div|section[^>]*|\/section|details[^>]*|\/details|\/summary)>\s*$/.test(line)
      || /^\s*<summary[^>]*>[\s\S]*<\/summary>\s*$/.test(line)
      || /^\s*<p class="tl-date">[^<]*<\/p>\s*$/.test(line)) {
      closeList();
      out.push(line.trim());
      i += 1;
      continue;
    }

    // 代码块
    if (/^```/.test(line)) {
      closeList();
      const lang = line.slice(3).trim();
      const buf = [];
      i += 1;
      while (i < lines.length && !/^```/.test(lines[i])) { buf.push(lines[i]); i += 1; }
      i += 1; // 跳过收尾 ```
      const cls = lang ? ` class="language-${escapeHtml(lang)}"` : "";
      out.push(`<pre><code${cls}>${escapeHtml(buf.join("\n"))}</code></pre>`);
      continue;
    }

    // 空行
    if (/^\s*$/.test(line)) { closeList(); i += 1; continue; }

    // 标题
    const h = /^(#{1,6})\s+(.*)$/.exec(line);
    if (h) {
      closeList();
      const level = h[1].length;
      out.push(heading(level, h[2].trim(), context));
      i += 1;
      continue;
    }

    // 引用块
    if (/^>\s?/.test(line)) {
      closeList();
      const buf = [];
      while (i < lines.length && /^>\s?/.test(lines[i])) { buf.push(lines[i].replace(/^>\s?/, "")); i += 1; }
      out.push(`<blockquote>${inline(buf.join(" "))}</blockquote>`);
      continue;
    }

    // 表格（| a | b | 行 + |---| 分隔行）
    if (/^\|.*\|\s*$/.test(line) && /^\|[\s:|-]+\|\s*$/.test(lines[i + 1] ?? "")) {
      closeList();
      const header = splitRow(line);
      i += 2;
      const rows = [];
      while (i < lines.length && /^\|.*\|\s*$/.test(lines[i])) { rows.push(splitRow(lines[i])); i += 1; }
      let t = `<div class="table-scroll" tabindex="0" role="region" aria-label="${escapeHtml(header.join("、"))}"><table><thead><tr>`;
      for (const c of header) t += `<th scope="col">${inline(c)}</th>`;
      t += "</tr></thead><tbody>";
      for (const row of rows) {
        const number = context.featureIndex && /<span class="fnum">(\d+)<\/span>/.exec(row[0]);
        t += number ? `<tr id="f-${number[1]}">` : "<tr>";
        for (const cell of row) t += `<td>${inline(cell)}</td>`;
        t += "</tr>";
      }
      t += "</tbody></table></div>";
      out.push(t);
      continue;
    }

    // 无序列表
    const ul = /^[-*]\s+(.*)$/.exec(line);
    if (ul) {
      if (listType !== "ul") { closeList(); out.push("<ul>"); listType = "ul"; }
      out.push(`<li>${inline(ul[1])}</li>`);
      i += 1;
      continue;
    }
    // 有序列表
    const ol = /^\d+\.\s+(.*)$/.exec(line);
    if (ol) {
      if (listType !== "ol") { closeList(); out.push("<ol>"); listType = "ol"; }
      out.push(`<li>${inline(ol[1])}</li>`);
      i += 1;
      continue;
    }

    // 段落（连续非空非特殊行合并）
    closeList();
    const buf = [line];
    i += 1;
    while (i < lines.length && !/^\s*$/.test(lines[i]) && !/^(#{1,6})\s|^```|^>|^[-*]\s|^\d+\.\s|^\|/.test(lines[i])) {
      buf.push(lines[i]);
      i += 1;
    }
    out.push(`<p>${inline(buf.join(" "))}</p>`);
  }
  closeList();
  return out.join("\n");
}

function splitRow(row) {
  return row.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map((c) => c.trim());
}

// ── front-matter 与文件发现 ───────────────────────────────────────────────
function parseFrontMatter(raw) {
  const m = /^\s*<!--\s*meta\s+([\s\S]*?)-->\s*\n?/.exec(raw);
  if (!m) return { meta: {}, body: raw };
  const meta = {};
  // 值可含空格：优先匹配引号包裹（title="..." / desc="..."），否则匹配到
  // 下一个 key= 或行尾。不这样做会把 "在 Windows 上安装" 截成 "在"。
  const re = /(\w+)=(?:"([^"]*)"|'([^']*)'|([^\s]+(?:\s+(?!\w+=)[^\s]+)*))/g;
  let mm;
  while ((mm = re.exec(m[1])) !== null) {
    const value = mm[2] ?? mm[3] ?? mm[4] ?? "";
    meta[mm[1]] = value.trim();
  }
  return { meta, body: raw.slice(m[0].length) };
}

function firstH1(body) {
  const m = /^#\s+(.*)$/m.exec(body);
  return m ? m[1].trim() : null;
}

function walkMarkdown(dir) {
  const out = [];
  if (!existsSync(dir)) return out;
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkMarkdown(p));
    else if (entry.name.endsWith(".md")) out.push(p);
  }
  return out.sort();
}

// ── 页面渲染 ──────────────────────────────────────────────────────────────
function navHtml(activeSlug) {
  let nav = "";
  for (const s of [...SECTIONS].sort((a, b) => a.navOrder - b.navOrder)) {
    const cls = s.slug === activeSlug ? ' class="is-active" aria-current="page"' : "";
    nav += `<li><a href="${SITE.baseUrl}${s.slug}/"${cls}>${s.label}</a></li>`;
  }
  return nav;
}

function layout({ title, description, activeSlug, body, breadcrumb }) {
  const full = title ? `${title} — ${SITE.name}` : SITE.name;
  return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${escapeHtml(full)}</title>
<meta name="description" content="${escapeHtml(description || SITE.tagline)}">
<link rel="icon" href="${SITE.baseUrl}assets/logo-symbol.svg" type="image/svg+xml">
<link rel="stylesheet" href="${SITE.baseUrl}assets/styles.css">
</head>
<body>
<a class="skip" href="#main">跳到正文</a>
<header class="site-header">
  <div class="wrap">
    <a class="brand" href="${SITE.baseUrl}"><img src="${SITE.baseUrl}assets/logo-symbol.svg" width="30" height="30" alt="">${escapeHtml(SITE.name)}</a>
    <nav aria-label="文档目录"><ul>${navHtml(activeSlug)}</ul></nav>
    <a class="repo-link" href="${SITE.repoUrl}" rel="noopener" target="_blank">GitHub</a>
  </div>
</header>
<main class="wrap" id="main">
${breadcrumb ? `<nav class="crumbs" aria-label="面包屑">${breadcrumb}</nav>` : ""}
${body}
</main>
<footer class="site-footer"><div class="wrap">${escapeHtml(SITE.name)} · <a href="${SITE.repoUrl}/tree/main-v2-stable/docs-site">文档源文件</a> · <a href="${SITE.repoUrl}/issues">反馈问题</a> · <a href="#main">回到顶部 ↑</a></div></footer>
</body>
</html>
`;
}

// ── 构建 ──────────────────────────────────────────────────────────────────
function build() {
  rmSync(output, { recursive: true, force: true });
  mkdirSync(join(dist, "assets"), { recursive: true });
  // 整目录拷贝：styles.css + 介绍视频 reasonix-fork-intro.mp4（33MB，任务 20261113 视频部署）
  cpSync(join(root, "assets"), join(dist, "assets"), { recursive: true });

  cpSync(join(root, "../desktop/frontend/src/assets/logo-symbol.svg"), join(dist, "assets/logo-symbol.svg"));
  const pages = [];

  // 首页
  const indexRaw = readFileSync(join(root, "index.md"), "utf8");
  const indexParsed = parseFrontMatter(indexRaw);
  pages.push({
    out: join(dist, "index.html"),
    html: layout({
      title: null,
      description: indexParsed.meta.desc || SITE.tagline,
      activeSlug: null,
      body: renderHome(indexParsed.body),
      breadcrumb: null,
    }),
  });

  // 每个目录：落地页（列出该目录全部文章）+ 每篇文章一个页面
  for (const section of SECTIONS) {
    // 根级单页（任务 1263）：md 在 docs-site/ 根，输出 dist/<slug>/index.html。
    if (section.rootPage) {
      const p = join(root, section.rootPage);
      if (existsSync(p)) {
        const { meta, body } = parseFrontMatter(readFileSync(p, "utf8"));
        const title = meta.title || firstH1(body) || section.label;
        pages.push({
          out: join(dist, section.slug, "index.html"),
          html: layout({
            title,
            description: meta.desc || section.blurb,
            activeSlug: section.slug,
            body: renderArticle(body, section.rootPage),
            breadcrumb: `<a href="${SITE.baseUrl}">首页</a> / ${escapeHtml(section.label)}`,
          }),
        });
      }
      continue;
    }

    const sectionDir = join(root, section.slug);
    const files = walkMarkdown(sectionDir);
    const items = files.map((file) => {
      const raw = readFileSync(file, "utf8");
      const { meta, body } = parseFrontMatter(raw);
      const rel = relative(sectionDir, file).split(sep).join("/");
      const urlBase = rel.replace(/\.md$/, "");
      const title = meta.title || firstH1(body) || urlBase;
      return { rel, title, desc: meta.desc || "", navOrder: Number(meta.navOrder || 0), body, url: `${SITE.baseUrl}${section.slug}/${urlBase}.html`, out: join(dist, section.slug, `${urlBase}.html`) };
    });

    if (section.slug === "changelog") prepareChangelog(items);

    if (!items.some(it => it.rel === "index.md")) {
      // 目录落地页
      // tl 1271: meta.navOrder 控制落地页条目顺序（升序；无值/0 排后按文件名），
      // 功能页四条目的用户指定顺序（上游特性/fork 特性/一览表/内置 skill）靠它。
      const landingItems = [...items].sort((a, b) => {
        const na = a.navOrder || 0;
        const nb = b.navOrder || 0;
        if (na && nb && na !== nb) return na - nb;
        if (na !== nb) return na ? -1 : 1;
        return a.title.localeCompare(b.title, "zh-Hans-CN");
      });
      let listing = `<h1>${section.label}</h1><p class="lede">${section.blurb}</p><ul class="page-list">`;
      for (const it of landingItems) {
        listing += `<li><a href="${it.url}">${escapeHtml(it.title)}</a>${it.desc ? `<p>${escapeHtml(it.desc)}</p>` : ""}</li>`;
      }
      listing += "</ul>";
      pages.push({
        out: join(dist, section.slug, "index.html"),
        html: layout({
          title: section.label,
          description: section.blurb,
          activeSlug: section.slug,
          body: `<article class="prose">${listing}</article>`,
          breadcrumb: `<a href="${SITE.baseUrl}">首页</a> / ${escapeHtml(section.label)}`,
        }),
      });
    }

    // 文章页
    for (const it of items) {
      pages.push({
        out: it.out,
        html: layout({
          title: it.title,
          description: it.desc,
          activeSlug: section.slug,
          body: renderArticle(it.body, `${section.slug}/${it.rel}`),
          breadcrumb: it.rel === "index.md"
            ? `<a href="${SITE.baseUrl}">首页</a> / ${escapeHtml(it.title)}`
            : `<a href="${SITE.baseUrl}">首页</a> / <a href="${SITE.baseUrl}${section.slug}/">${section.label}</a> / ${escapeHtml(it.title)}`,
        }),
      });
    }
  }

  for (const page of pages) {
    mkdirSync(dirname(page.out), { recursive: true });
    writeFileSync(page.out, page.html, "utf8");
  }

  // 404
  writeFileSync(join(dist, "404.html"), layout({
    title: "页面未找到",
    description: "404",
    activeSlug: null,
    body: `<article class="prose"><h1>页面未找到</h1><p>你访问的文档页面不存在。<a href="${SITE.baseUrl}">回到首页</a>。</p></article>`,
    breadcrumb: null,
  }), "utf8");

  validateSite(dist, SITE.baseUrl);
  const bytes = pages.reduce((n, p) => n + statSync(p.out).size, 0);
  console.log(`docs-site: built ${pages.length} pages (${(bytes / 1024).toFixed(1)} KB) into ${relative(process.cwd(), dist) || "dist"}`);
}

build();
