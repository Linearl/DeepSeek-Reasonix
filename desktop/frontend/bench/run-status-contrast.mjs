// node --import tsx bench/run-status-contrast.mjs
// tl2585: same DOM across switches. Chromium computes the cascade on isolated
// fixtures. The component tests separately exercise the actual state transitions.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { RecoveryWaitBanner } from "../src/components/RecoveryWaitBanner.tsx";
import { LocaleProvider, preloadDetectedLocale } from "../src/lib/i18n.tsx";
import { THEME_STYLES } from "../src/lib/theme.ts";
import { applyThemePack } from "../src/lib/themePack.ts";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const pack = JSON.parse(read("../../internal/desktop/theme/themes/media/media-broadsheet-rose/theme.json"));
// Obtain the shipped overlay through the real token mapper, including panel
// overrides. JSDOM is only a host for the injected styles, never a color oracle.
const dom = new JSDOM();
globalThis.document = dom.window.document;
applyThemePack(pack);
const overlay = document.head.textContent;
delete globalThis.document;
dom.window.close();

// Use the production banner markup for both recovery phases. A pending
// approval/Ask hides the entire composer in App, including its legacy strip.
await preloadDetectedLocale();
const banners = ["headers", "connect"].map(phase => {
  const now = 1_700_000_000_000;
  const recovery = { phase, waiting: true, next_attempt_at: now + 42_000, wait_budget_ms: 600_000 };
  const banner = createElement(RecoveryWaitBanner, { retry: { attempt: 4, max: 3, recovery }, now, onStop() {} });
  return { phase, html: renderToStaticMarkup(createElement(LocaleProvider, null, banner)) };
});

process.env.PLAYWRIGHT_BROWSERS_PATH ||= fileURLToPath(new URL("../.pw-browsers", import.meta.url));
const { chromium } = await import("playwright");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.PLAYWRIGHT_EXECUTABLE_PATH ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH } : {}),
});
try {
  const page = await browser.newPage({ reducedMotion: "no-preference" });
  await page.setContent(`<!doctype html><div class="chat-pane"><main class="main">
    <div class="transcript-shell"><div class="transcript">
      <div class="turn-collapse">
        <button class="reasoning__head"><span class="turn-collapse__label">已工作 · 2 个工具</span></button>
        <div class="turn-collapse__live-status">
          <div class="turn-collapse__live-row"><span class="turn-collapse__live-action">执行中</span></div>
          <div class="turn-collapse__live-row"><span class="turn-collapse__live-summary">子任务</span></div>
          <div class="turn-collapse__live-row">
            <span class="turn-collapse__live-thinking">思考中</span>
            <button class="turn-collapse__live-summary reasoning-summary" data-follow-end>核对变更</button>
          </div>
        </div>
      </div>
      <div class="reasoning"><button class="reasoning__head">
        <span>思考</span><span class="reasoning__meta">12s</span>
      </button></div>
      <div class="turn-collapse__body">
        <button class="turn-collapse__reasoning-head"><span>思考中</span></button>
        <div class="tool"><button class="tool__head">
          <span class="tool__summary">检查文件</span><span class="tool__unverified-badge">结果待核验</span>
          <span class="tool__status-icon tool__status-icon--ok">✓</span><span class="tool__status-icon tool__status-icon--err">✗</span>
        </button></div>
        <div class="tool"><button class="tool__head" data-running>
          <span class="tool__label-group"><span class="tool__name">read_file</span></span>
          <span class="tool__summary">接收参数中</span>
          <span class="tool__duration">12s</span>
        </button></div>
      </div>
    </div></div>
    <footer class="footer"><div class="composer-decision-host"><div class="composer-wrap">
      <div class="composer-guidance-item" role="status"><span class="composer-guidance-item__unconfirmed">发送结果未确认</span></div>
      <div class="composer-card composer-card--running">
        <div class="composer-run-strip"><span class="composer-run-strip__dot"></span>
          <span class="composer-run-strip__text">Running</span>
          <div class="composer-run-strip__detail"><span class="composer-run-strip__metrics">40s</span>
            <span class="composer-run-strip__tally">2 tools</span></div>
        </div>
      </div>
    </div></div></footer>
  </main></div>`);
  await page.addStyleTag({ content: read("../src/styles.css") });
  await page.addStyleTag({ content: overlay });
  const failures = [];
  for (const style of [...THEME_STYLES, pack.id]) {
    for (const mode of ["light", "dark"]) {
      const rows = await page.evaluate(({ style, mode, pack, banners }) => {
        const root = document.documentElement;
        root.dataset.themeStyle = style === pack.id ? pack.baseStyle : style;
        root.dataset.theme = mode;
        if (style === pack.id) root.dataset.themePack = pack.id;
        else delete root.dataset.themePack;
        const find = (cls) => document.querySelector("." + cls);
        const ctx = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
        const pixel = () => [...ctx.getImageData(0, 0, 1, 1).data];
        function paint(color) {
          ctx.fillStyle = color;
          ctx.fillRect(0, 0, 1, 1);
          return pixel();
        }
        function luminance(rgb) {
          const [r, g, b] = rgb.map(v => v / 255).map(v => v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
          return 0.2126 * r + 0.7152 * g + 0.0722 * b;
        }
        const results = [];
        function measure(el, label, clippedHead = null, color = getComputedStyle(el).color) {
          if (!el.getClientRects().length || getComputedStyle(el).visibility !== "visible") throw Error("Hidden " + label);
          if (!CSS.supports("color", color)) throw Error("Unresolved foreground: " + color);
          const layers = [];
          for (let node = el; node; node = node.parentElement) {
            const css = getComputedStyle(node);
            // A text-clipped gradient paints the glyphs, not the surface
            // behind them. Only skip the head verified in the loop below.
            if ((css.backgroundImage !== "none" && node !== clippedHead) || css.opacity !== "1") {
              throw Error("Unsupported layer: " + node.className);
            }
            layers.unshift(css.backgroundColor);
            ctx.clearRect(0, 0, 1, 1);
            if (paint(css.backgroundColor)[3] === 255) break;
          }
          ctx.clearRect(0, 0, 1, 1);
          layers.forEach(paint);
          const bg = pixel();
          if (bg[3] !== 255) throw Error("Missing opaque background for " + label);
          const fg = paint(color);
          const a = luminance(fg), b = luminance(bg);
          results.push({ label, color, fg, bg, ratio: (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05) });
        }
        function matches(cls, token, property = "color") {
          const el = find(cls);
          const probe = document.createElement("span");
          probe.style.color = "var(--" + token + ")";
          el.parentElement.append(probe);
          const expected = getComputedStyle(probe).color;
          probe.remove();
          if (getComputedStyle(el)[property] !== expected) throw Error([style, mode, cls, token].join(" "));
        }
        const strip = find("composer-run-strip");
        const card = find("composer-card");
        strip.removeAttribute("data-warning");
        strip.className = "composer-run-strip";
        card.className = "composer-card composer-card--running";
        matches("composer-run-strip__text", "fg");
        matches("composer-run-strip__dot", "accent", "backgroundColor");
        const dot = find("composer-run-strip__dot");
        const accent = getComputedStyle(dot).backgroundColor;
        if (getComputedStyle(dot).animationName !== "pulse") throw Error("Lost the activity pulse");
        matches("tool__status-icon--ok", "ok");
        matches("tool__status-icon--err", "err");
        if (style === pack.id && getComputedStyle(root).getPropertyValue("--fg").trim().toLowerCase() !== pack.tokens[mode].fg.toLowerCase()) {
          throw Error("Theme pack overlay did not apply");
        }
        for (const cls of ["composer-run-strip__text", "composer-run-strip__metrics", "composer-run-strip__tally",
          "composer-guidance-item__unconfirmed", "turn-collapse__label", "turn-collapse__live-action",
          "turn-collapse__live-summary", "turn-collapse__live-thinking", "reasoning-summary",
          "turn-collapse__reasoning-head", "reasoning__meta", "tool__summary", "tool__unverified-badge"]) measure(find(cls), cls);
        // A scoped surface can have a different foreground from the root.
        card.style.setProperty("--fg", "var(--fg-dim)");
        matches("composer-run-strip__text", "fg");
        card.style.removeProperty("--fg");
        const text = find("composer-run-strip__text");
        strip.setAttribute("data-warning", "true");
        measure(text, "warning");
        for (const { phase, html } of banners) {
          card.insertAdjacentHTML("beforebegin", html);
          const banner = card.previousElementSibling;
          if (!banner.matches(".recovery-wait-banner[role=region]") || banner.dataset.phase !== phase) {
            throw Error("Missing recovery banner: " + phase);
          }
          for (const part of ["title", "countdown"]) {
            const el = banner.querySelector(".recovery-wait-banner__" + part);
            if (!el?.textContent.trim()) throw Error("Missing recovery " + part);
            measure(el, "recovery-" + phase + "-" + part);
          }
          banner.remove();
        }
        strip.removeAttribute("data-warning");
        strip.classList.add("composer-run-strip--waiting");
        card.className = "composer-card composer-card--waiting";
        measure(text, "legacy-prompt");
        const normal = results.find(row => row.label === "composer-run-strip__text").fg;
        const warnings = results.filter(row => row.label === "warning" || row.label === "legacy-prompt");
        if (warnings.some(row => row.fg.every((v, i) => v === normal[i]))) throw Error("Lost warning color");
        if (getComputedStyle(dot).animationName !== "none" || getComputedStyle(dot).backgroundColor === accent) {
          throw Error("Waiting must keep a distinct stationary dot");
        }
        for (const selector of [".reasoning .reasoning__head", ".turn-collapse__reasoning-head", ".tool__head[data-running]"]) {
          const head = document.querySelector(selector);
          const wasRunning = head.hasAttribute("data-running");
          head.setAttribute("data-running", "");
          const css = getComputedStyle(head);
          if (css.animationName !== "shimmer-sweep" || css.backgroundClip !== "text") {
            throw Error("Lost running highlight: " + selector);
          }
          // Read the resolved colors (including repeated stops) from Chromium.
          // Fail closed if the gradient shape changes instead of sampling a subset.
          const gradient = css.backgroundImage.match(/^linear-gradient\([^,]+,\s*(.+)\)$/);
          const stops = gradient?.[1].split(/(?<=%),\s*/);
          if (stops?.length !== 6) throw Error("Unexpected gradient: " + css.backgroundImage);
          const glyph = head.querySelector(".tool__name") ?? head.querySelector("span");
          ctx.clearRect(0, 0, 1, 1);
          if (paint(getComputedStyle(glyph).color)[3] !== 0) throw Error("Gradient obscured: " + selector);
          for (const stop of stops) {
            const match = stop.match(/^(.+)\s+([\d.]+%)$/);
            if (!match) throw Error("Unresolved stop: " + stop);
            measure(glyph, selector + " " + match[2], head, match[1]);
          }
          if (head.matches(".tool__head")) {
            measure(head.querySelector(".tool__duration"), "running tool duration", head);
            // ToolCard renders this sibling for streamed arguments and pending input.
            // It must inherit the same gradient whose stops were measured above.
            const summary = head.querySelector(".tool__summary");
            if (!summary.getClientRects().length || getComputedStyle(summary).visibility !== "visible" ||
                getComputedStyle(summary).color !== getComputedStyle(glyph).color) {
              throw Error("Running tool summary lost its visible gradient");
            }
          }
          // AssistantReasoningPanel renders meta only after completion (measured
          // above). Retain it here solely to guard the data-running CSS selector.
          if (head.matches(".reasoning__head")) measure(head.querySelector(".reasoning__meta"), "running meta (CSS probe)", head);
          if (!wasRunning) head.removeAttribute("data-running");
        }
        return results;
      }, { style, mode, pack, banners });
      for (const row of rows) {
        console.log(style, mode, JSON.stringify(row));
        if (!(row.ratio >= 4.5)) failures.push({ style, mode, ...row });
      }
    }
  }
  assert.deepEqual(failures, [], "run text and process summaries require 4.5:1");
} finally {
  await browser.close();
}
