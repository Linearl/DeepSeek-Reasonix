// Style screenshot-diff gate — baseline capture & compare spec (tl1865).
//
// Relation to bench/screenshot-settings.mjs (the task-335 human-eye walk):
//   - COPIED, with measured justification comments kept: the two-pass
//     isolation (settings walk must not zoom-nudge; main surface needs the
//     zoom nudge to flip stale compositor frames — probe matrix v2-v9), the
//     12s post-boot settle before opening settings, the viewport
//     double-switch frame forcing before every shot, and the
//     settings-load-error Retry recovery. Those behaviors are empirical
//     results; do not "simplify" them without re-measuring.
//   - CHANGED: `page.screenshot({ path })` becomes
//     `expect(page).toHaveScreenshot()` so a first run (--update-snapshots)
//     writes baselines and later runs pixel-diff against them; a mismatch is
//     a red test with -actual/-expected/-diff artifacts, not a PNG to eyeball.
//   - NOT copied: the per-tab try/catch SKIP fallback. A gate must not skip
//     silently; a broken tab is a red test naming the tab.
//
// Scope (拍板项 3-A, MVP): dark theme (colorScheme emulation) + full settings
// walk + main conversation surface, single viewport, single DPI.
import path from "node:path";
import fs from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { test, expect } from "playwright/test";
import { chromium } from "playwright";

const here = path.dirname(fileURLToPath(import.meta.url));
const frontendRoot = path.resolve(here, "..", "..");
const port = Number(process.env.REASONIX_VISUAL_PORT ?? 4693);
const baseURL = `http://127.0.0.1:${port}`;
// Per-pixel strict by default (0): the red/green verification measured a real
// 12px sidebar-padding shift as only 0.76% of pixels (12,219/1.6M) — the
// industry-conventional 0.01 tolerance swallows exactly the localized
// geometric regressions this gate exists to catch. Loosen via
// REASONIX_VISUAL_MAX_DIFF_RATIO only for a measured, registered reason.
const maxDiffRatio = Number(process.env.REASONIX_VISUAL_MAX_DIFF_RATIO ?? "0");
const group = process.env.REASONIX_VISUAL_GROUP ?? "all"; // all | settings | main
const headed = process.env.REASONIX_VISUAL_HEADED === "1";
// Fixed wall-clock for the rendered page. The demo mock seeds message
// timestamps as `t0 - offset` with t0 = boot instant, and the session list
// renders relative labels ("3m ago") from the same clock — with a live clock
// the baseline drifts between runs (measured: two transcript timestamps cost
// a 58-pixel diff). Freezing Date inside the page makes every time-derived
// render deterministic without touching product code. Epoch is arbitrary; it
// only fixes the deltas' rendering, so pick once and never change it (a
// change = every timestamp-bearing baseline must be regenerated).
const VISUAL_EPOCH = Number(process.env.REASONIX_VISUAL_EPOCH ?? 1_764_336_000_000); // 2025-11-28T12:00:00Z
const CLOCK_FREEZE_SCRIPT = `
  const Fixed = ${VISUAL_EPOCH};
  const RealDate = Date;
  class FrozenDate extends RealDate {
    constructor(...args) {
      if (args.length === 0) super(Fixed);
      else super(...args);
    }
    static now() { return Fixed; }
  }
  FrozenDate.parse = RealDate.parse;
  FrozenDate.UTC = RealDate.UTC;
  Object.defineProperty(window, "Date", { value: FrozenDate, configurable: true, writable: true });
`;

const settle = (page, frames = 3) => page.evaluate((k) => new Promise((r) => {
  let i = 0;
  const tick = () => (++i >= k ? r() : requestAnimationFrame(tick));
  requestAnimationFrame(tick);
}), frames);

async function zoomNudge(page) {
  await page.evaluate(() => { document.documentElement.style.zoom = "1.001"; });
  await settle(page, 2);
  await page.evaluate(() => { document.documentElement.style.zoom = "1"; });
  await settle(page, 3);
  await page.waitForTimeout(250);
}

// Frame forcing, modeled on the verified v3 walk (see screenshot-settings.mjs):
// the compositor only commits an overlay frame on a viewport-size change;
// waits, rAF, input and warm-up shots all left overlay shots on the stale
// main-surface frame (probe matrix v6-v9).
async function frameForce(page) {
  await page.setViewportSize({ width: 1598, height: 1000 });
  await page.setViewportSize({ width: 1600, height: 1000 });
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
  await page.waitForTimeout(300);
}

async function shot(page, name) {
  await frameForce(page);
  // toHaveScreenshot itself waits until two consecutive captures match and
  // disables CSS animations/transitions — a second anti-jitter layer on top
  // of the frame forcing above.
  await expect(page).toHaveScreenshot(`${name}.png`, {
    maxDiffPixelRatio: maxDiffRatio,
    animations: "disabled",
    caret: "hide",
  });
}

async function bootToShell(browser) {
  const context = await browser.newContext({
    locale: "en-US",
    colorScheme: "dark", // pins the default (auto) theme to dark — MVP scope
    viewport: { width: 1600, height: 1000 },
    deviceScaleFactor: 1,
  });
  const page = await context.newPage();
  await page.addInitScript(CLOCK_FREEZE_SCRIPT);
  await page.goto(`${baseURL}/?mock=deepseek_upgrade&bench=1&platform=windows`, { waitUntil: "domcontentloaded" });
  await page.locator("textarea.composer__input:not([aria-hidden=true])").waitFor({ timeout: 30000 });
  await page.locator(".startup-splash").waitFor({ state: "detached", timeout: 20000 });
  return page;
}

async function openSettings(page) {
  await page.locator('button:has(svg.lucide-settings)').last().click();
  await page.locator(".settings-screen").waitFor();
}

let diagShotTaken = false;
async function ensureSettingsHealthy(page, context) {
  if ((await page.locator(".settings-load-error").count()) === 0) return;
  if (!diagShotTaken) {
    const diagDir = path.join(frontendRoot, "test-results", "visual-diag");
    await fs.mkdir(diagDir, { recursive: true });
    await page.screenshot({ path: path.join(diagDir, "settings-load-failed.png") });
    diagShotTaken = true;
    console.log(`DIAG settings-load-error captured -> ${diagDir}`);
  } else {
    console.log(`DIAG settings-load-error again during ${context} (already captured)`);
  }
  await page.locator(".settings-load-error button").click();
  await page.waitForTimeout(2000);
  if ((await page.locator(".settings-load-error").count()) > 0) {
    throw new Error(`settings load failed and Retry did not recover during ${context}`);
  }
  console.log(`RECOVERED settings load during ${context} (Retry succeeded)`);
}

const slug = (s) => s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
const settingsDescribed = group === "all" || group === "settings" ? test.describe : test.describe.skip;
const mainDescribed = group === "all" || group === "main" ? test.describe : test.describe.skip;

// PASS settings — overlay shots (no zoom here: the zoom nudge measured as
// destructive to overlay frames in v6/v7).
settingsDescribed("settings-pass", () => {
  let browser;
  let page;

  test.beforeAll(async () => {
    // channel "chromium" = the full playwright-managed chromium (rev 1255 in
    // .pw-browsers) in new-headless mode; pins the exact binary so baselines
    // compare against the same renderer, not whichever headless shell variant
    // happens to be installed.
    browser = await chromium.launch({ headless: !headed, channel: "chromium" });
    // Sequence matters and it is empirical: opening settings too early after
    // boot leaves every overlay shot on the main-surface frame (v6/v7/v8 at
    // 300ms-2s); the verified v3 run idled ~15s after the composer mounted.
    page = await bootToShell(browser);
    await page.waitForTimeout(12000);
    await openSettings(page);
    await ensureSettingsHealthy(page, "first open");
  });

  test.afterAll(async () => {
    await browser?.close();
  });

  test("walks every settings nav tab (labels from the build)", async () => {
    const nav = page.getByRole("navigation", { name: "Settings", exact: true });
    const navButtons = nav.locator("button.settings-center__navitem");
    const navCount = await navButtons.count();
    console.log(`NAV items: ${navCount}`);
    for (let i = 0; i < navCount; i++) {
      const btn = navButtons.nth(i);
      const label = (await btn.innerText()).split("\n")[0].trim();
      await test.step(`tab ${String(i + 1).padStart(2, "0")} ${label}`, async () => {
        await btn.click();
        await page.waitForTimeout(600);
        await ensureSettingsHealthy(page, `tab ${label}`);
        await shot(page, `settings-${String(i + 1).padStart(2, "0")}-${slug(label)}`);
      });
    }

    const labBtn = nav.getByRole("button", { name: /^Lab$/ });
    if ((await labBtn.count()) > 0) {
      await labBtn.first().click();
      await page.waitForTimeout(500);
      await ensureSettingsHealthy(page, "lab open");
      // tl1453: the Dream card retired with the experimental_dream switch.
      for (const card of ["Optimistic parallel writes", "Autopilot"]) {
        const item = page.locator(".experimental-rail__item").filter({ hasText: card });
        if ((await item.count()) === 0) {
          console.log(`SKIP lab card ${card} (feature not present in this build)`);
          continue;
        }
        await test.step(`lab card ${card}`, async () => {
          await item.first().click();
          // Assert the selection really moved: a shot whose pane still shows
          // the previous card is a wrong baseline, not a stale positive.
          await page.waitForFunction((want) => [...document.querySelectorAll(".experimental-rail__item--active")]
            .some((el) => (el.textContent || "").includes(want)), card, { timeout: 10000 });
          await page.waitForTimeout(500);
          await ensureSettingsHealthy(page, `lab card ${card}`);
          await shot(page, `lab-detail-${slug(card)}`);
        });
      }
    } else {
      console.log("SKIP lab: nav item ^Lab$ not found");
    }
  });
});

// PASS main — main-surface shots only (fresh page; zoom nudge flips the stale
// splash frame; measured strat-G).
mainDescribed("main-pass", () => {
  let browser;
  let page;

  test.beforeAll(async () => {
    browser = await chromium.launch({ headless: !headed, channel: "chromium" }); // same pinned binary as settings-pass
    page = await bootToShell(browser);
  });

  test.afterAll(async () => {
    await browser?.close();
  });

  test("main conversation surface before and after settings round-trip", async () => {
    await zoomNudge(page);
    await shot(page, "app-main");

    await openSettings(page);
    await ensureSettingsHealthy(page, "main-pass open");
    await page.locator(".settings-screen .management-screen__back").click();
    await page.locator(".settings-screen").waitFor({ state: "detached" });
    await zoomNudge(page);
    await shot(page, "app-main-after-settings");
  });
});
