// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1898-quick-card-overflow-drag.test.tsx
//
// tl1898 regression coverage:
// 1. Low-resolution viewport overflow handling (flip + clamp) for the
//    translate/explain result card, including resize re-clamping.
// 2. Long-press blank-area drag repositioning via Pointer Events (both mouse
//    and touch), while preserving short-press, text-selection drag, and
//    interactive button clicks inside the card.

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import {
  TranscriptSelectionMenu,
  clampQuickCardPoint,
  computeQuickCardPosition,
  QUICK_CARD_LONG_PRESS_MS,
} from "../components/TranscriptSelectionMenu";
import { LocaleProvider } from "../lib/i18n";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function drainFrame(): Promise<void> {
  await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
  await sleep(0);
}

process.stdout.write("\ntl1898 quick-action card overflow & long-press drag\n");

// ── 1. Pure positioning math (low-res viewport matrix) ──────────────────────
{
  const normal = computeQuickCardPosition(
    { left: 100, top: 120 },
    { width: 420, height: 240 },
    { width: 1280, height: 720 },
  );
  eq(normal.left, 100, "normal viewport keeps anchor left");
  eq(normal.top, 120, "normal viewport keeps anchor top when room below");

  // Low-res 800x600: anchor near bottom-right -> clamp left + flip above
  const lowResFlip = computeQuickCardPosition(
    { left: 760, top: 520 },
    { width: 420, height: 260 },
    { width: 800, height: 600 },
  );
  eq(lowResFlip.left, 800 - 420 - 8, "low-res 800x600 clamps horizontal right overflow to 372");
  eq(lowResFlip.top, 520 - 260 - 8, "low-res 800x600 flips vertically above anchor (top=252)");
  ok(lowResFlip.left >= 8 && lowResFlip.left + 420 <= 800 - 8, "flipped card stays inside 800px width");
  ok(lowResFlip.top >= 8 && lowResFlip.top + 260 <= 600 - 8, "flipped card stays inside 600px height");

  // Tiny viewport 640x400: neither below nor above fits 320px card -> clamp inside [8, maxTop]
  const tinyClamp = computeQuickCardPosition(
    { left: 500, top: 200 },
    { width: 420, height: 320 },
    { width: 640, height: 400 },
  );
  eq(tinyClamp.left, 640 - 420 - 8, "tiny 640x400 clamps left to 212");
  eq(tinyClamp.top, 400 - 320 - 8, "tiny 640x400 clamps top to 72 when neither side fits");
  ok(tinyClamp.top >= 8 && tinyClamp.top + 320 <= 400 - 8, "tiny 640x400 card never clips top or bottom");

  // Negative/offscreen anchor (e.g. -10000) clamps back inside viewport
  const offscreen = clampQuickCardPoint(
    { left: -10_000, top: -10_000 },
    { width: 420, height: 240 },
    { width: 800, height: 600 },
  );
  eq(offscreen.left, 8, "offscreen negative left clamps to edge gap 8");
  eq(offscreen.top, 8, "offscreen negative top clamps to edge gap 8");
}

// ── 2. DOM integration: low-res render + resize + long-press drag ───────────
const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div><div class=\"transcript\"><div class=\"msg\"><div class=\"msg__body\"><p id=\"p1\">Hello world explanation target</p></div></div></div></body></html>", {
  url: "http://localhost/",
});
const { window } = dom;
Object.assign(globalThis, {
  window,
  document: window.document,
  Node: window.Node,
  Element: window.Element,
  HTMLElement: window.HTMLElement,
  Event: window.Event,
  MouseEvent: window.MouseEvent,
  KeyboardEvent: window.KeyboardEvent,
  requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 0),
  cancelAnimationFrame: (id: number) => clearTimeout(id),
  IS_REACT_ACT_ENVIRONMENT: true,
});

// Polyfill PointerEvent for jsdom
class MockPointerEvent extends window.MouseEvent {
  pointerId: number;
  pointerType: string;
  constructor(type: string, init: MouseEventInit & { pointerId?: number; pointerType?: string } = {}) {
    super(type, init);
    this.pointerId = init.pointerId ?? 1;
    this.pointerType = init.pointerType ?? "mouse";
  }
}
Object.assign(globalThis, { PointerEvent: MockPointerEvent });
Object.assign(window, { PointerEvent: MockPointerEvent });

// Set low-resolution viewport 800x600
Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 800 });
Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 600 });

// Mock card rect so layout effect sees a real 420x280 card
const origGetBoundingClientRect = window.HTMLElement.prototype.getBoundingClientRect;
window.HTMLElement.prototype.getBoundingClientRect = function mockRect(this: HTMLElement) {
  if (this.classList?.contains("transcript-selection-result-card")) {
    const left = parseFloat(this.style.left || "0") || 0;
    const top = parseFloat(this.style.top || "0") || 0;
    return {
      x: left,
      y: top,
      left,
      top,
      right: left + 420,
      bottom: top + 280,
      width: 420,
      height: 280,
      toJSON: () => ({}),
    } as DOMRect;
  }
  return origGetBoundingClientRect.call(this);
};

const rootEl = window.document.getElementById("root")!;
const root = createRoot(rootEl);

await act(async () => {
  root.render(
    <LocaleProvider>
      <TranscriptSelectionMenu
        enabled
        resetKey="tab-1"
        onAddToChat={() => {}}
        quickActionsEnabled
        onQuickAction={async () => "Detailed explanation text for low-res viewport test."}
      />
    </LocaleProvider>,
  );
  await drainFrame();
});

// Simulate selecting text near bottom-right (760, 520) on an 800x600 screen
const p1 = window.document.getElementById("p1")!;
const textNode = p1.firstChild!;
const range = window.document.createRange();
range.setStart(textNode, 0);
range.setEnd(textNode, 11);
range.getBoundingClientRect = () => ({
  x: 700,
  y: 500,
  left: 700,
  top: 500,
  right: 760,
  bottom: 512,
  width: 60,
  height: 12,
  toJSON: () => ({}),
} as DOMRect);

const selection = window.document.getSelection()!;
selection.removeAllRanges();
selection.addRange(range);

await act(async () => {
  p1.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, button: 0, clientX: 760, clientY: 512 }));
  await drainFrame();
});

const explainBtn = Array.from(window.document.querySelectorAll<HTMLButtonElement>(".transcript-selection-action button"))
  .find((btn) => btn.textContent?.includes("Explain") || btn.textContent?.includes("解释"));
ok(explainBtn != null, "action bar exposes explain button");

await act(async () => {
  explainBtn!.click();
  await drainFrame();
});

const card = window.document.querySelector<HTMLElement>(".transcript-selection-result-card");
ok(card != null, "result card renders after clicking explain");

const initialLeft = parseFloat(card!.style.left);
const initialTop = parseFloat(card!.style.top);
ok(initialLeft >= 8 && initialLeft + 420 <= 800 - 8, `DOM low-res 800x600 clamps left inside viewport (left=${initialLeft})`);
ok(initialTop >= 8 && initialTop + 280 <= 600 - 8, `DOM low-res 800x600 flips/clamps top inside viewport (top=${initialTop})`);

// Resize viewport smaller (640x420) -> card re-clamps inside new viewport
await act(async () => {
  Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 640 });
  Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 420 });
  window.dispatchEvent(new window.Event("resize"));
  await drainFrame();
});

const resizedLeft = parseFloat(card!.style.left);
const resizedTop = parseFloat(card!.style.top);
ok(resizedLeft >= 8 && resizedLeft + 420 <= 640 - 8, `resize 640x420 re-clamps left (left=${resizedLeft})`);
ok(resizedTop >= 8 && resizedTop + 280 <= 420 - 8, `resize 640x420 re-clamps top (top=${resizedTop})`);

// Restore 800x600 for drag tests
await act(async () => {
  Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 800 });
  Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 600 });
  window.dispatchEvent(new window.Event("resize"));
  await drainFrame();
});

// Dual/negative test 1: short press (< QUICK_CARD_LONG_PRESS_MS) does NOT start drag
const beforeShortPress = { left: parseFloat(card!.style.left), top: parseFloat(card!.style.top) };
await act(async () => {
  card!.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 10, pointerType: "mouse", clientX: 250, clientY: 160 }));
  await sleep(40);
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, button: 0, pointerId: 10, pointerType: "mouse", clientX: 250, clientY: 160 }));
  await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
});
eq(card!.dataset.dragging, undefined, "short press does not enter dragging state");
eq(parseFloat(card!.style.left), beforeShortPress.left, "short press does not move card");

// Dual/negative test 2: moving >6px on the BODY text before long-press threshold cancels drag (preserves text selection)
const bodyEl = card!.querySelector<HTMLElement>(".transcript-selection-result-card__body")!;
const beforeBodySelect = { left: parseFloat(card!.style.left), top: parseFloat(card!.style.top) };
await act(async () => {
  bodyEl.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 11, pointerType: "mouse", clientX: 250, clientY: 200 }));
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 11, pointerType: "mouse", clientX: 280, clientY: 200 }));
  await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
});
eq(card!.dataset.dragging, undefined, "mouse drag on body text before threshold cancels drag to preserve text selection");
eq(parseFloat(card!.style.left), beforeBodySelect.left, "body text-selection drag does not move card");
await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 11, pointerType: "mouse", clientX: 280, clientY: 200 }));
});

// Positive test 0 (tl1898r2): mouse immediate drag on head/blank area (no 220ms hold) activates drag & preserves position after release
const headEl = card!.querySelector<HTMLElement>(".transcript-selection-result-card__head")!;
const immStartLeft = parseFloat(card!.style.left);
const immStartTop = parseFloat(card!.style.top);
const origSetCapture = card!.setPointerCapture;
card!.setPointerCapture = () => { throw new Error("NotFoundError"); };
await act(async () => {
  headEl.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 19, pointerType: "mouse", clientX: 250, clientY: 160 }));
  // Immediate move (0ms delay, >4px threshold) — real desktop mouse drag
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 19, pointerType: "mouse", clientX: 200, clientY: 190 }));
});
eq(card!.dataset.dragging, "true", "mouse immediate drag on head activates dragging without 220ms wait (even when setPointerCapture throws)");
eq(parseFloat(card!.style.left), immStartLeft - 50, "mouse immediate drag moves card horizontally by -50px");
eq(parseFloat(card!.style.top), immStartTop + 30, "mouse immediate drag moves card vertically by +30px");
await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 19, pointerType: "mouse", clientX: 200, clientY: 190 }));
});
card!.setPointerCapture = origSetCapture;
eq(card!.dataset.dragging, undefined, "mouse immediate drag pointerup ends dragging state");
eq(parseFloat(card!.style.left), immStartLeft - 50, "mouse immediate drag keeps horizontal position after release");
eq(parseFloat(card!.style.top), immStartTop + 30, "mouse immediate drag keeps vertical position after release");

// Dual/negative test 3: pressing interactive button (Pin) never starts drag
const pinBtn = card!.querySelector<HTMLButtonElement>(".transcript-selection-result-card__pin")!;
await act(async () => {
  pinBtn.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 12, pointerType: "mouse", clientX: 400, clientY: 140 }));
  await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
});
eq(card!.dataset.dragging, undefined, "long-pressing pin button does not start drag");
await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 12, pointerType: "mouse", clientX: 400, clientY: 140 }));
});

// Positive test 1: mouse long-press on blank card area activates drag & clamps to viewport
const dragStartLeft = parseFloat(card!.style.left);
const dragStartTop = parseFloat(card!.style.top);
await act(async () => {
  card!.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 20, pointerType: "mouse", clientX: 250, clientY: 160 }));
  await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
});
eq(card!.dataset.dragging, "true", "mouse long-press on card blank area activates dragging");

await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 20, pointerType: "mouse", clientX: 190, clientY: 200 }));
});
eq(parseFloat(card!.style.left), dragStartLeft - 60, "mouse drag moves card horizontally by -60px");
eq(parseFloat(card!.style.top), dragStartTop + 40, "mouse drag moves card vertically by +40px");

// Drag way past bottom-right -> clamped inside 800x600
await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 20, pointerType: "mouse", clientX: 2000, clientY: 2000 }));
});
eq(parseFloat(card!.style.left), 800 - 420 - 8, "mouse drag clamps right edge to viewport");
eq(parseFloat(card!.style.top), 600 - 280 - 8, "mouse drag clamps bottom edge to viewport");

await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 20, pointerType: "mouse", clientX: 2000, clientY: 2000 }));
});
eq(card!.dataset.dragging, undefined, "pointerup ends mouse dragging state");

// Positive test 2: touch long-press on card blank area activates drag
const touchStartLeft = parseFloat(card!.style.left);
const touchStartTop = parseFloat(card!.style.top);
await act(async () => {
  card!.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 30, pointerType: "touch", clientX: 400, clientY: 350 }));
  await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
});
eq(card!.dataset.dragging, "true", "touch long-press on card blank area activates dragging");

await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 30, pointerType: "touch", clientX: 300, clientY: 250 }));
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 30, pointerType: "touch", clientX: 300, clientY: 250 }));
});
eq(parseFloat(card!.style.left), touchStartLeft - 100, "touch drag moves card horizontally by -100px");
eq(parseFloat(card!.style.top), touchStartTop - 100, "touch drag moves card vertically by -100px");
eq(card!.dataset.dragging, undefined, "touch pointerup ends dragging state");

// ── 3. tl1929 (tl1898 打回) real-device form: rest-state CSS + touch slop ───
// 真机 vs 合成事件差异点：UA 在 pointerdown 时刻按当时的 effective
// touch-action 决定整条手势归滚动还是归 pointer 流；touch-action 只写在
// [data-dragging]（220ms 后才翻转）等于真机上从未生效——WebView2 在手势
// 起点就把手指声明为滚动，微动即 pointercancel 杀掉 pending 会话。因此
// rest 态（pointerdown 前）卡片本体必须已携带 touch-action: none。
{
  const { readFileSync } = await import("node:fs");
  const { fileURLToPath } = await import("node:url");
  const stylesPath = fileURLToPath(new URL("../styles.css", import.meta.url));
  const css = readFileSync(stylesPath, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const blockOf = (selector: string): string => {
    const start = css.indexOf(selector);
    if (start < 0) return "";
    const open = css.indexOf("{", start);
    let depth = 0;
    for (let i = open; i < css.length; i++) {
      if (css[i] === "{") depth++;
      if (css[i] === "}") { depth--; if (depth === 0) return css.slice(open + 1, i); }
    }
    return "";
  };
  const cardBlock = blockOf(".transcript-selection-result-card {");
  const draggingBlock = blockOf(".transcript-selection-result-card[data-dragging=\"true\"]");
  const headBlock = blockOf(".transcript-selection-result-card__head {");
  ok(/\btouch-action:\s*none\b/.test(cardBlock), "card carries touch-action:none at REST (UA consults it at pointerdown, before data-dragging exists)");
  ok(!/touch-action/.test(draggingBlock), "touch-action is not deferred to the [data-dragging] block (too late for the UA gesture decision)");
  ok(/\buser-select:\s*none\b/.test(headBlock), "card head blocks native touch text-selection handles (user-select:none)");
  ok(/\bcursor:\s*grab\b/.test(headBlock) && /\bcursor:\s*grabbing\b/.test(draggingBlock), "grab/grabbing cursor contract retained on head and dragging");
}

// Positive test 3: real touch tremor — a 10px drift (between the 6px mouse
// slop and the 12px touch slop) during the long-press hold must NOT cancel the
// pending session; this is the exact gesture WebView2 produces with a resting
// finger and the exact case the shared 6px slop killed on real hardware.
const tremorLeft = parseFloat(card!.style.left);
await act(async () => {
  card!.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 40, pointerType: "touch", clientX: 300, clientY: 300 }));
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 40, pointerType: "touch", clientX: 310, clientY: 300 }));
  await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
});
eq(card!.dataset.dragging, "true", "touch tremor (10px, within 12px touch slop) keeps the long-press alive");

await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 40, pointerType: "touch", clientX: 240, clientY: 280 }));
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 40, pointerType: "touch", clientX: 240, clientY: 280 }));
});
eq(parseFloat(card!.style.left), tremorLeft - 60, "post-activation drag still tracks from the original press origin");

// Dual/negative test 4: touch drift beyond the 12px touch slop before the
// threshold still cancels (preserves scroll/selection gestures on the card).
await act(async () => {
  card!.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 41, pointerType: "touch", clientX: 300, clientY: 300 }));
  window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 41, pointerType: "touch", clientX: 325, clientY: 300 }));
  await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
});
eq(card!.dataset.dragging, undefined, "touch drift beyond 12px slop before threshold still cancels long-press drag");
await act(async () => {
  window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 41, pointerType: "touch", clientX: 325, clientY: 300 }));
});

await act(async () => {
  root.unmount();
});

process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exit(1);
