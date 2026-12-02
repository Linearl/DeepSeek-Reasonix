#!/usr/bin/env node
// tl1929 (tl1898 打回) real-Chromium touch-drag bench for the quick-action
// result card. The delivered synthetic suite passed 31/31 because jsdom
// PointerEvents bypass the UA gesture layer; real WebView2 consults
// touch-action at pointerdown, claims the finger for scrolling, fires
// pointercancel, and the 220ms long-press timer dies. This runner drives the
// REAL Chromium input pipeline via CDP Input.dispatchTouchEvent (touchStart ->
// stationary hold past the 220ms threshold -> touchMove sequence -> touchEnd)
// and asserts:
//   1. rest-state gesture face: card touch-action:none + head user-select:none
//      (the exact input the UA reads at gesture start — the fix surface);
//   2. a REAL touch long-press + drag moves the card and toggles
//      data-dragging (with the pre-fix CSS this fails via pointercancel);
//   3. a quick touch tap-drift (< threshold, short of the timer) never moves
//      the card — tap semantics survive.
//
// Usage:
//   PLAYWRIGHT_BROWSERS_PATH=.pw-browsers node bench/quick-card-touch-drag.mjs

import path from "node:path";
import { fileURLToPath } from "node:url";
import { build, loadConfigFromFile, preview } from "vite";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
process.env.PLAYWRIGHT_BROWSERS_PATH = !process.env.PLAYWRIGHT_BROWSERS_PATH || process.env.PLAYWRIGHT_BROWSERS_PATH === ".pw-browsers"
  ? path.join(root, ".pw-browsers") : process.env.PLAYWRIGHT_BROWSERS_PATH;
const { chromium } = await import("playwright");

function assert(condition, message) {
  if (!condition) throw new Error(`FAIL: ${message}`);
  process.stdout.write(`  PASS  ${message}\n`);
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

let server;
let browser;
try {
  const loaded = await loadConfigFromFile({ command: "build", mode: "production" }, path.join(root, "vite.config.ts"));
  const config = loaded.config;
  const output = path.join(root, ".bench-quick-card-touch-out");
  await build({ ...config, configFile: false, root, logLevel: "error",
    plugins: (config.plugins ?? []).filter((plugin) => !["archive-hidden-sourcemaps", "keep-dist-placeholder"].includes(plugin?.name)),
    build: { ...config.build, outDir: output, minify: false, sourcemap: false,
      rolldownOptions: { ...config.build.rolldownOptions, input: path.join(root, "bench/quick-card-touch-drag.html") } },
  });
  server = await preview({ configFile: false, root, logLevel: "error", build: { outDir: output },
    preview: { host: "127.0.0.1", port: 0 } });
  const address = server.httpServer.address();
  const url = `http://127.0.0.1:${address.port}/bench/quick-card-touch-drag.html`;
  browser = await chromium.launch({ headless: true });
  // hasTouch makes the context a real touch environment (the gesture layer is
  // only armed for touch input when the context declares it).
  const context = await browser.newContext({ hasTouch: true, viewport: { width: 1000, height: 700 } });
  const page = await context.newPage();
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(String(error)));
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForSelector("#p1", { timeout: 30_000 });

  // ── Open the card through app-level logic (selection -> toolbar -> translate)
  await page.evaluate(() => window.quickCardTouchFixture.openCard());
  await page.waitForSelector(".transcript-selection-action", { timeout: 10_000 });
  await page.locator(".transcript-selection-action button").nth(1).click(); // addToChat | translate | explain | speak
  await page.waitForSelector(".transcript-selection-result-card", { timeout: 10_000 });
  await sleep(350); // let the pop-in animation and the positioning layout effect settle

  const state = () => page.evaluate(() => window.quickCardTouchFixture.state());
  const initial = await state();
  assert(initial.present === true, "result card renders in the real browser");
  assert(initial.touchAction === "none", `card touch-action is none at REST, before any pointerdown (got "${initial.touchAction}")`);
  assert(String(initial.headUserSelect).includes("none"), `card head user-select is none (got "${initial.headUserSelect}")`);

  // ── Real touch long-press + drag through the CDP input pipeline ────────────
  const cdp = await context.newCDPSession(page);
  const send = (type, x, y) => cdp.send("Input.dispatchTouchEvent", {
    type,
    touchPoints: type === "touchEnd" ? [] : [{ x, y }],
  });
  // Blank press point: head-row left edge (title carries user-select:none;
  // pin/close buttons live on the right).
  const px = initial.rectLeft + 12;
  const py = initial.rectTop + 14;

  await send("touchStart", px, py);
  await sleep(340); // stationary hold past the 220ms activation threshold

  await send("touchMove", px - 40, py - 20);
  await sleep(60);
  const mid = await state();
  assert(mid.dragging === "true", "real touch long-press activates data-dragging (no pointercancel from the UA gesture layer)");

  await send("touchMove", px - 80, py - 40);
  await sleep(60);
  const dragged = await state();
  assert(Math.round(dragged.styleLeft) === Math.round(initial.styleLeft - 80), `card followed the real touch drag horizontally (-80px; got ${dragged.styleLeft} from ${initial.styleLeft})`);
  assert(Math.round(dragged.styleTop) === Math.round(initial.styleTop - 40), `card followed the real touch drag vertically (-40px; got ${dragged.styleTop} from ${initial.styleTop})`);

  await send("touchEnd");
  await sleep(60);
  const released = await state();
  assert(released.dragging === "", "touchEnd ends the drag state");

  // ── Quick tap-drift (< slop, short of the timer) never moves the card ──────
  const beforeTap = await state();
  await send("touchStart", beforeTap.rectLeft + 12, beforeTap.rectTop + 14);
  await sleep(40);
  await send("touchMove", beforeTap.rectLeft + 15, beforeTap.rectTop + 15);
  await sleep(30);
  await send("touchEnd");
  await sleep(300); // longer than the 220ms threshold would need
  const afterTap = await state();
  assert(afterTap.dragging === "" && Math.round(afterTap.styleLeft) === Math.round(beforeTap.styleLeft) && Math.round(afterTap.styleTop) === Math.round(beforeTap.styleTop),
    "quick tap-drift below the threshold never activates or moves the card");

  // ── Real mouse drag via Playwright mouse API (tl1898r2) ────────────────────
  // 1. Rest-state grab cursor on head
  const beforeMouse = await state();
  assert(beforeMouse.headCursor === "grab", `mouse hover face on card head is grab (got "${beforeMouse.headCursor}")`);

  // 2. Immediate mouse drag on head (NO 220ms stationary wait)
  const mx = beforeMouse.rectLeft + 16;
  const my = beforeMouse.rectTop + 14;
  await page.mouse.move(mx, my);
  await page.mouse.down();
  await page.mouse.move(mx + 70, my + 35, { steps: 5 });
  await sleep(40);
  const midMouse = await state();
  assert(midMouse.dragging === "true" && midMouse.cardCursor === "grabbing",
    `real mouse immediate drag activates data-dragging & grabbing cursor (dragging="${midMouse.dragging}", cursor="${midMouse.cardCursor}")`);
  assert(Math.round(midMouse.styleLeft) === Math.round(beforeMouse.styleLeft + 70),
    `card followed real mouse drag horizontally (+70px; got ${midMouse.styleLeft} from ${beforeMouse.styleLeft})`);
  assert(Math.round(midMouse.styleTop) === Math.round(beforeMouse.styleTop + 35),
    `card followed real mouse drag vertically (+35px; got ${midMouse.styleTop} from ${beforeMouse.styleTop})`);

  await page.mouse.up();
  await sleep(40);
  const afterMouse = await state();
  assert(afterMouse.dragging === "", "mouse up ends mouse dragging state");
  assert(Math.round(afterMouse.styleLeft) === Math.round(beforeMouse.styleLeft + 70)
    && Math.round(afterMouse.styleTop) === Math.round(beforeMouse.styleTop + 35),
    "card preserves dragged position after mouse release");

  // 3. Mouse drag inside card body selects text without moving the card
  const bx = afterMouse.bodyLeft + 6;
  const by = afterMouse.bodyTop + 10;
  await page.mouse.move(bx, by);
  await page.mouse.down();
  await page.mouse.move(bx + 90, by, { steps: 5 });
  await page.mouse.up();
  await sleep(40);
  const afterBodySelect = await state();
  assert(afterBodySelect.dragging === ""
    && Math.round(afterBodySelect.styleLeft) === Math.round(afterMouse.styleLeft)
    && Math.round(afterBodySelect.styleTop) === Math.round(afterMouse.styleTop),
    "mouse drag on card body does not move card");
  assert(String(afterBodySelect.selectionText).trim().length > 0,
    `mouse drag on card body selects text (got "${afterBodySelect.selectionText}")`);

  assert(pageErrors.length === 0, `no page errors during the touch+mouse gesture run (${JSON.stringify(pageErrors)})`);
  process.stdout.write("\nquick-card real-browser touch+mouse drag gate passed\n");
} finally {
  await browser?.close();
  await server?.httpServer?.close();
}
