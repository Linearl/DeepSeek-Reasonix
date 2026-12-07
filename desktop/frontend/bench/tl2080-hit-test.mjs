#!/usr/bin/env node
// tl2080: frameless 右上角 .help-menu-button × .app__dock-toggle 矩形重叠与点击命中复测。
//
// 方法：vite dev server（源伺服，CSS 改动免构建）+ Playwright Chromium，
// elementFromPoint 法读命中元素；?platform=windows 走 frameless chrome 档。
// 真点击（locator.click）3s 短超时——修前预期被 help 拦截（本 bug 本体），
// 失败后用 JS click 兜底继续功能链，并记录「真点击是否可达」作为验收核心读数。
// 输出 "TL2080_REPORT {json}" 一行到 stdout；退出码恒 0，红绿判定由调用方按
// 修复阶段对照解读（见交付报告）。
//
// 用法： node bench/tl2080-hit-test.mjs
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const port = Number(process.env.REASONIX_TL2080_PORT ?? 4679);

const vite = await import("vite");
const server = await vite.createServer({
  root: frontendDir,
  logLevel: "silent",
  server: { host: "127.0.0.1", port, strictPort: true },
});
await server.listen();

const { chromium } = await import("playwright");
const browser = await chromium.launch({ headless: true });

async function settle(page, frames = 8) {
  await page.evaluate((c) => new Promise((res) => {
    const tick = () => (--c <= 0 ? res() : requestAnimationFrame(tick));
    requestAnimationFrame(tick);
  }), frames);
}

async function chooseLayout(page, label, className) {
  await page.locator('button:has(svg.lucide-settings)').last().click();
  await page.locator('.settings-screen').waitFor();
  await page.getByRole('navigation', { name: 'Settings', exact: true }).getByRole('button', { name: 'General', exact: true }).click();
  await page.locator('.settings-screen .set-seg__btn').filter({ hasText: new RegExp(`^${label}$`) }).click();
  await page.locator(`.app.${className}`).waitFor();
  await page.locator('.settings-screen .management-screen__back').click();
  await page.locator('.settings-screen').waitFor({ state: 'detached' });
  await settle(page);
}

// 真点击（3s 短超时）→ 记录可达性；被拦截时 JS click 兜底（功能链不中断）。
async function realClick(page, locator, tag) {
  const outcome = { via: tag, realClickWorked: null, interceptedBy: null, jsFallback: false };
  try {
    await locator.click({ timeout: 3000 });
    outcome.realClickWorked = true;
  } catch (err) {
    outcome.realClickWorked = false;
    const m = /<svg[^>]*from <button[^>]*class="([^"]+)"[^>]*> subtree intercepts pointer events/.exec(String(err));
    const m2 = /<button[^>]*class="([^"]+)"[^>]*> subtree intercepts pointer events/.exec(String(err));
    outcome.interceptedBy = m ? m[1] : m2 ? m2[1] : String(err).slice(0, 160);
    await locator.evaluate((el) => el.click());
    outcome.jsFallback = true;
  }
  return outcome;
}

async function closeHelpMenu(page) {
  await page.keyboard.press("Escape");
  await settle(page);
  const stillOpen = await page.locator(".context-menu").first().isVisible().catch(() => false);
  if (stillOpen) {
    await page.mouse.click(200, 400);
    await settle(page);
  }
}

const collect = () => {
  const grab = (el) => {
    if (!el) return null;
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    return {
      x: Math.round(r.x * 10) / 10, y: Math.round(r.y * 10) / 10,
      w: Math.round(r.width * 10) / 10, h: Math.round(r.height * 10) / 10,
      cssRight: cs.right, cssTop: cs.top, zIndex: cs.zIndex,
      position: cs.position, pointerEvents: cs.pointerEvents, visibility: cs.visibility,
    };
  };
  const hit = (x, y) => {
    const el = document.elementFromPoint(x, y);
    if (!el) return null;
    const btn = el.closest("button");
    return {
      tag: el.tagName,
      cls: (el.getAttribute("class") || "").slice(0, 140),
      btnCls: btn ? (btn.getAttribute("class") || "").slice(0, 140) : null,
      aria: btn ? btn.getAttribute("aria-label") : null,
    };
  };
  const out = { hits: {}, overlap: null };
  const help = document.querySelector(".help-menu-button");
  const dockBtn = document.querySelector(".app__dock-toggle .topicbar__chrome-btn--workspace");
  const dockWrap = document.querySelector(".app__dock-toggle");
  const win = document.querySelector(".windows-window-controls");
  out.help = grab(help);
  out.dockWrap = grab(dockWrap);
  out.dockBtn = grab(dockBtn);
  out.win = grab(win);
  if (help) {
    const hr = help.getBoundingClientRect();
    out.hits.helpCenter = hit(hr.x + hr.width / 2, hr.y + hr.height / 2);
  }
  if (dockBtn) {
    const dr = dockBtn.getBoundingClientRect();
    out.hits.dockCenter = hit(dr.x + dr.width / 2, dr.y + dr.height / 2);
    if (help) {
      const hr = help.getBoundingClientRect();
      const x1 = Math.max(hr.x, dr.x), x2 = Math.min(hr.x + hr.width, dr.x + dr.width);
      const y1 = Math.max(hr.y, dr.y), y2 = Math.min(hr.y + hr.height, dr.y + dr.height);
      out.overlap = x2 > x1 && y2 > y1
        ? { x: Math.round(x1 * 10) / 10, y: Math.round(y1 * 10) / 10, w: Math.round((x2 - x1) * 10) / 10, h: Math.round((y2 - y1) * 10) / 10 }
        : null;
      if (out.overlap) out.hits.overlapCenter = hit(out.overlap.x + out.overlap.w / 2, out.overlap.y + out.overlap.h / 2);
    }
  }
  return out;
};

const report = { phases: {} };
const page = await browser.newPage({ locale: "en-US", viewport: { width: 1440, height: 900 } });
const pageErrors = [];
page.on("pageerror", (e) => pageErrors.push(e.message));

try {
  await page.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&platform=windows&layout=workbench`, { waitUntil: "domcontentloaded" });
  await page.locator("textarea.composer__input:not([aria-hidden=true])").waitFor({ timeout: 30000 });
  await page.locator(".project-tree").waitFor({ timeout: 15000 });
  await settle(page);

  const wb = {};
  report.phases.workbench = wb;
  wb.framelessWorkbench = await page.evaluate(() => {
    const app = document.querySelector(".app");
    return app.classList.contains("app--windows-frameless") && app.classList.contains("app--workbench");
  });

  // —— workbench：dock 初始态（mock 默认开）测量 + 按实际态标注 ——
  const dockStateNow = () => page.evaluate(() => {
    const btn = document.querySelector(".app__dock-toggle .topicbar__chrome-btn--workspace");
    const dock = document.querySelector(".workbench-dock");
    const pressed = btn ? btn.getAttribute("aria-pressed") : null;
    return { pressed, open: pressed === "true", dockVisible: !!dock && dock.getBoundingClientRect().width > 0 };
  });
  const dockInitial = await dockStateNow();
  wb.initialDockState = dockInitial;
  const firstLabel = dockInitial.open ? "expanded" : "collapsed";
  const secondLabel = dockInitial.open ? "collapsed" : "expanded";
  wb[firstLabel] = await page.evaluate(collect);
  const dockBtnLoc = page.locator(".app__dock-toggle .topicbar__chrome-btn--workspace");
  wb.dockTogglePresent = (await dockBtnLoc.count()) > 0;
  if (wb.dockTogglePresent) {
    wb.dockToggleClick1 = await realClick(page, dockBtnLoc, "dock-toggle(1st)");
    await settle(page);
    const afterFirst = await dockStateNow();
    wb[`afterClick1_${firstLabel}To${afterFirst.open ? "Expanded" : "Collapsed"}`] = afterFirst;
    wb[secondLabel] = await page.evaluate(collect);
    // help 菜单在 dock 展开态可开
    wb.helpMenuOpenClick = await realClick(page, page.locator(".help-menu-button"), "help(dock open)");
    await settle(page);
    wb.helpMenuOpensDockOpen = await page.locator(".context-menu").first().waitFor({ state: "visible", timeout: 5000 }).then(() => true).catch(() => false);
    await closeHelpMenu(page);
    // 收回 dock
    wb.dockCloseClick = await realClick(page, dockBtnLoc, "dock-toggle(dock open)");
    await settle(page);
    wb.dockClosesOnClick = await page.evaluate(() => {
      const btn = document.querySelector(".app__dock-toggle .topicbar__chrome-btn--workspace");
      const dock = document.querySelector(".workbench-dock");
      return { pressed: btn ? btn.getAttribute("aria-pressed") : null, dockVisible: !!dock && dock.getBoundingClientRect().width > 0 };
    });
  }
  // help 菜单在 dock 收起态可开
  if ((await page.locator(".help-menu-button").count()) > 0) {
    wb.helpMenuClosedClick = await realClick(page, page.locator(".help-menu-button"), "help(dock closed)");
    await settle(page);
    wb.helpMenuOpensDockClosed = await page.locator(".context-menu").first().waitFor({ state: "visible", timeout: 5000 }).then(() => true).catch(() => false);
    await closeHelpMenu(page);
  } else {
    wb.helpMenuOpensDockClosed = "help-not-rendered";
  }

  // —— 经设置页真实切换路径进 classic ——
  await chooseLayout(page, "Classic", "app--classic");
  const cl = {};
  report.phases.classic = cl;
  cl.measure = await page.evaluate(collect);
  cl.fixedDockTogglePresent = await page.evaluate(() => !!document.querySelector(".app__dock-toggle"));
  cl.workspaceToggleInTopicbar = await page.evaluate(() => !!document.querySelector(".topicbar__actions .topicbar__chrome-btn--workspace"));
  if (cl.workspaceToggleInTopicbar) {
    const tbLoc = page.locator(".topicbar__actions .topicbar__chrome-btn--workspace");
    cl.dockOpenClick = await realClick(page, tbLoc, "topicbar workspace toggle(classic)");
    await settle(page);
    cl.dockOpensOnClick = await page.evaluate(() => {
      const btn = document.querySelector(".topicbar__actions .topicbar__chrome-btn--workspace");
      const dock = document.querySelector(".workbench-dock");
      return { pressed: btn ? btn.getAttribute("aria-pressed") : null, dockVisible: !!dock && dock.getBoundingClientRect().width > 0 };
    });
    cl.dockCloseClick = await realClick(page, tbLoc, "topicbar workspace toggle(classic, open)");
    await settle(page);
  }
  if ((await page.locator(".help-menu-button").count()) > 0) {
    cl.helpMenuOpenClick = await realClick(page, page.locator(".help-menu-button"), "help(classic)");
    await settle(page);
    cl.helpMenuOpens = await page.locator(".context-menu").first().waitFor({ state: "visible", timeout: 5000 }).then(() => true).catch(() => false);
    await closeHelpMenu(page);
  } else {
    cl.helpMenuOpens = "help-not-rendered";
  }
} catch (err) {
  report.fatal = String(err && err.stack ? err.stack : err);
}

report.pageErrors = pageErrors;
console.log("TL2080_REPORT " + JSON.stringify(report));
await browser.close().catch(() => {});
await server.close().catch(() => {});
process.exit(0);
