// lib/commands.mjs — 指令集：click/find（防污染核心）+ 单步分发
import { withTimeout, log } from "./bound.mjs";

// role 优先（排除转录污染），逐级回退；每个候选：可见性预过滤(Playwright isVisible) → inert/转录排除 → 点击
// 失败时报告候选统计（总数/可见/被污染过滤），区分「没这个控件」与「有但都不可点」
export async function doClick(page, text) {
  const skip = (el) => el.inert || !!el.closest('.msg__text, [class*="transcript"], [role="transcript"]');
  const stats = [];
  for (const maker of [
    () => page.getByRole("button", { name: text, exact: false }),
    () => page.getByRole("tab", { name: text, exact: false }),
    () => page.getByRole("switch", { name: text, exact: false }),
    () => page.getByText(text, { exact: false }),
  ]) {
    const tag = maker.toString().match(/getBy\w+\("(\w+)"/)?.[1] || "text";
    const locs = maker();
    const n = await withTimeout(locs.count(), 3000, `count:${text}`);
    if (!n) continue;
    let visible = 0;
    for (let i = 0; i < n; i++) {
      const loc = locs.nth(i);
      const isVis = await loc.isVisible().catch(() => false); // 可见性预过滤：不可见不再等 click 超时
      if (!isVis) continue;
      visible++;
      const ok = await loc.evaluate(skip).catch(() => false);
      if (!ok) continue;
      if (visible > 1) log(`  ⚠ ${tag} 多候选(${n} 总/${visible} 可见) → 取首个可点`);
      await withTimeout(loc.click({ timeout: 4000 }), 5000, `click:${text}`);
      await page.waitForTimeout(500);
      return `CLICKED: ${text}`;
    }
    stats.push(`${tag}:${n}总/${visible}可见`);
  }
  return stats.length
    ? `NOT FOUND(clickable): ${text} — 候选 ${stats.join(", ")}（有文本但不可点/被转录排除）`
    : `NOT FOUND: ${text}（role/text 均零匹配）`;
}

// DOM 级查找：范围（--scope）+ 双重排除（内置侧栏/转录 + --exclude）+ 可见性 + 最深匹配去重
export async function find(page, kw, { scope = "main", excl = [] } = {}) {
  const hits = await withTimeout(page.evaluate(({ kw, scope, excl }) => {
    const root = scope === "all" ? document.body
      : scope === "main" ? (document.querySelector("main") || document.body)
      : (document.querySelector(scope) || document.body);
    const BAD = '[class*="sidebar"], [class*="transcript"], [role="transcript"], nav, [aria-label="转录"]';
    const out = [], seen = new Set();
    for (const el of root.querySelectorAll("*")) {
      if (out.length >= 8) break;
      const t = (el.textContent || "").trim();
      if (!t || !t.includes(kw)) continue;
      if (el.closest(BAD)) continue;
      if (excl.some(x => t.includes(x))) continue;
      if (el.offsetParent === null && getComputedStyle(el).position !== "fixed") continue;
      if (el.parentElement && (el.parentElement.textContent || "").includes(kw) && el.parentElement !== root) continue;
      const key = t.slice(0, 80);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(`<${el.tagName.toLowerCase()}> ${t.slice(0, 140)}`);
    }
    return out;
  }, { kw, scope, excl }), 5000, `find:${kw}`);
  return hits.length ? hits.join("\n") : `NO MATCH: ${kw} (scope=${scope})`;
}

// 单步分发：click/find/snap/esc/wait/eval/shot —— 返回结果字符串
export async function runStep(page, cmd, arg, ctx) {
  switch (cmd) {
    case "click": return doClick(page, arg);
    case "find": return find(page, arg, { scope: ctx.scope, excl: ctx.exclude });
    case "snap": return withTimeout(page.locator(arg || "body").ariaSnapshot({ timeout: 5000 }), 6000, "snap");
    case "esc":
      await withTimeout(page.keyboard.press("Escape"), 3000, "esc");
      await page.waitForTimeout(300);
      return "ESC";
    case "wait":
      await page.waitForTimeout(Number(arg) || 500);
      return `WAIT ${arg}`;
    case "eval": return JSON.stringify(await withTimeout(page.evaluate(arg), 5000, "eval"));
    case "shot": {
      const p = arg || `tmp/ui-snapshot/shot-${Date.now()}.png`;
      await withTimeout(page.screenshot({ path: p, timeout: 5000 }), 6000, "shot");
      return `SAVED: ${p}`;
    }
    default: return `UNKNOWN: ${cmd}`;
  }
}

// 引号感知分号分割：eval 等指令参数内的 ; 不切断（'…' 与 "…" 内部不分）
export function splitChain(chain) {
  const steps = []; let cur = "", q = null;
  for (const ch of chain) {
    if (q) { cur += ch; if (ch === q) q = null; }
    else if (ch === "'" || ch === '"') { q = ch; cur += ch; }
    else if (ch === ";") { if (cur.trim()) steps.push(cur.trim()); cur = ""; }
    else cur += ch;
  }
  if (cur.trim()) steps.push(cur.trim());
  return steps;
}
