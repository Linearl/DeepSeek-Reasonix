// 只检查本站生成器输出的双引号属性。站外链接不在离线构建中请求。
import { readdirSync, readFileSync } from "node:fs";
import { join, sep } from "node:path";

export function validateSite(dist, base) {
  const paths = new Set(readdirSync(dist, { recursive: true }).map(name => name.split(sep).join("/")));
  return checkPages(paths, path => readFileSync(join(dist, path), "utf8"), base);
}

export function checkPages(paths, read, base) {
  const root = new URL(base, "https://docs.invalid");
  const pages = new Map();
  const errors = [];
  for (const path of paths) {
    if (!path.endsWith(".html")) continue;
    const html = read(path);
    const ids = new Set();
    for (const [, id] of html.matchAll(/\sid="([^"]*)"/g)) {
      if (!id || ids.has(id)) errors.push(`${path} 锚点为空或重复 #${id}`);
      ids.add(id);
    }
    if (/&lt;\/?(?:button|script)\b/i.test(html)) errors.push(`${path} 检测到未渲染的控件源码`);
    pages.set(path, { html, ids });
  }
  for (const [path, { html }] of pages) {
    const source = new URL(path, root);
    for (const [, href] of html.matchAll(/\s(?:href|src)="([^"]*)"/g)) {
      if (/^https?:\/\//i.test(href)) continue;
      const url = new URL(href, source);
      const target = decodeURIComponent(url.pathname.slice(base.length)) + (url.pathname.endsWith("/") ? "index.html" : "");
      const id = decodeURIComponent(url.hash.slice(1));
      if (url.origin !== root.origin || !url.pathname.startsWith(base) || !paths.has(target)
        || (id && !pages.get(target)?.ids.has(id))) {
        errors.push(`${path} 无效站内链接 ${href}`);
      }
    }
  }
  if (errors.length) throw new Error(errors.join("\n"));
}
