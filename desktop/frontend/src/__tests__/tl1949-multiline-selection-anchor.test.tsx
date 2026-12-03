// Run: node scripts/tsx-test.mjs src/__tests__/tl1949-multiline-selection-anchor.test.tsx
//
// tl1949 regression coverage:
// 1. Table-driven pure anchor & viewport-placement matrix for multi-line
//    selections (single line, 3+ lines, short-first/long-last, trailing empty
//    line / short line, inline fragments, select-all with Blink block wrappers,
//    right/bottom edge clamping & flipping, tiny viewport, fallback paths).
// 2. Dual fail-on-revert check: reverting to range.getBoundingClientRect().right
//    fails the multi-line trailing-edge invariant.
// 3. DOM integration with TranscriptSelectionMenu verifying both the selection
//    toolbar (.transcript-selection-action) and the quick-action result card
//    (.transcript-selection-result-card) share the same last-line anchor SSOT
//    and stay inside the viewport on right/bottom edges.

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import {
  TranscriptSelectionMenu,
  computeQuickCardPosition,
  computeSelectionOverlayPosition,
} from "../components/TranscriptSelectionMenu";
import {
  SELECTION_ANCHOR_FALLBACK,
  SELECTION_ANCHOR_VERTICAL_GAP,
  pickSelectionRangeAnchorRect,
  resolveSelectionRangeAnchor,
  type SelectionClientRectLike,
  type SelectionRangeRectSource,
} from "../lib/transcriptSelectionDom";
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

function makeRect(left: number, top: number, right: number, bottom: number): SelectionClientRectLike {
  return {
    left,
    top,
    right,
    bottom,
    width: Math.max(0, right - left),
    height: Math.max(0, bottom - top),
  };
}

function makeRangeSource(
  rects: readonly SelectionClientRectLike[] | null,
  bbox?: SelectionClientRectLike | null,
): SelectionRangeRectSource {
  const computedBbox = bbox !== undefined
    ? bbox
    : rects && rects.length > 0
    ? makeRect(
        Math.min(...rects.map((r) => r.left)),
        Math.min(...rects.map((r) => r.top)),
        Math.max(...rects.map((r) => r.right)),
        Math.max(...rects.map((r) => r.bottom)),
      )
    : makeRect(0, 0, 0, 0);
  return {
    getClientRects: rects === null ? undefined : () => rects,
    getBoundingClientRect: computedBbox === null ? undefined : () => computedBbox,
  };
}

function assertInViewport(
  pos: { left: number; top: number },
  overlay: { width: number; height: number },
  viewport: { width: number; height: number },
  edgeGap: number,
  label: string,
) {
  const fitsWidth = overlay.width + edgeGap * 2 <= viewport.width;
  const fitsHeight = overlay.height + edgeGap * 2 <= viewport.height;
  ok(
    pos.left >= edgeGap && (!fitsWidth || pos.left + overlay.width <= viewport.width - edgeGap),
    `${label}: left=${pos.left} stays within viewport width=${viewport.width}`,
  );
  ok(
    pos.top >= edgeGap && (!fitsHeight || pos.top + overlay.height <= viewport.height - edgeGap),
    `${label}: top=${pos.top} stays within viewport height=${viewport.height}`,
  );
}

process.stdout.write("\ntl1949 multi-line selection toolbar anchor & viewport clamping\n");

// ── 1. Table-driven pure anchor & placement matrix ──────────────────────────
type MatrixCase = {
  name: string;
  range: SelectionRangeRectSource;
  viewport: { width: number; height: number };
  overlay: { width: number; height: number };
  expectedAnchor: { left: number; top: number; flipAboveTop?: number };
  expectedPos: { left: number; top: number };
  assertExtra?: (pos: { left: number; top: number }) => void;
};

const DEFAULT_VIEWPORT = { width: 1280, height: 720 };
const TOOLBAR_SIZE = { width: 320, height: 40 };
const EDGE_GAP = 8;

const matrixCases: MatrixCase[] = [
  {
    name: "single-line selection mid-screen",
    range: makeRangeSource([makeRect(120, 200, 310, 220)]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 310, top: 228, flipAboveTop: 200 },
    expectedPos: { left: 310, top: 228 },
  },
  {
    name: "multi-line (4 lines) with short trailing line anchors to last line end, not wide bbox",
    range: makeRangeSource([
      makeRect(340, 100, 920, 120),
      makeRect(80, 122, 920, 142),
      makeRect(80, 144, 920, 164),
      makeRect(80, 166, 230, 186),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 230, top: 194, flipAboveTop: 166 },
    expectedPos: { left: 230, top: 194 },
  },
  {
    name: "short first line + very long last line anchors to long last line end",
    range: makeRangeSource([
      makeRect(80, 100, 120, 120),
      makeRect(80, 122, 860, 142),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 860, top: 150, flipAboveTop: 122 },
    expectedPos: { left: 860, top: 150 },
  },
  {
    name: "trailing empty line (zero-width newline/<br> rect) falls back to last visible text line",
    range: makeRangeSource([
      makeRect(80, 100, 640, 120),
      makeRect(80, 122, 260, 142),
      makeRect(80, 144, 80, 164),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 260, top: 150, flipAboveTop: 122 },
    expectedPos: { left: 260, top: 150 },
  },
  {
    name: "trailing collapsed empty block (zero-height rect) falls back to last visible text line",
    range: makeRangeSource([
      makeRect(80, 100, 640, 120),
      makeRect(80, 122, 210, 142),
      makeRect(80, 144, 640, 144),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 210, top: 150, flipAboveTop: 122 },
    expectedPos: { left: 210, top: 150 },
  },
  {
    name: "very short last line (single 8px char) keeps its own right edge instead of wide line 1",
    range: makeRangeSource([
      makeRect(80, 100, 700, 120),
      makeRect(80, 122, 88, 142),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 88, top: 150, flipAboveTop: 122 },
    expectedPos: { left: 88, top: 150 },
  },
  {
    name: "inline styled fragments on last line pick trailing text fragment even when earlier <code> is 1px taller",
    range: makeRangeSource([
      makeRect(80, 100, 633, 119),
      makeRect(80, 121, 150, 140),
      makeRect(150, 122, 187, 141),
      makeRect(154, 124, 183, 139),
      makeRect(187, 121, 212, 140),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 212, top: 148, flipAboveTop: 121 },
    expectedPos: { left: 212, top: 148 },
  },
  {
    name: "select-all multi-paragraph (Blink emits <p> container box before child text rect)",
    range: makeRangeSource([
      makeRect(40, 40, 640, 84),
      makeRect(40, 41, 593, 60),
      makeRect(40, 63, 301, 82),
      makeRect(40, 98, 640, 120),
      makeRect(40, 99, 128, 118),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 128, top: 126, flipAboveTop: 99 },
    expectedPos: { left: 128, top: 126 },
  },
  {
    name: "select-all extending below viewport clamps inside viewport bottom",
    range: makeRangeSource([
      makeRect(40, 40, 640, 62),
      makeRect(40, 980, 160, 1000),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 160, top: 1008, flipAboveTop: 980 },
    expectedPos: { left: 160, top: 720 - 40 - EDGE_GAP },
  },
  {
    name: "selection near right viewport edge clamps left inside viewport",
    range: makeRangeSource([
      makeRect(80, 178, 1220, 198),
      makeRect(80, 200, 1230, 220),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 1230, top: 228, flipAboveTop: 200 },
    expectedPos: { left: 1280 - 320 - EDGE_GAP, top: 228 },
  },
  {
    name: "selection near bottom viewport edge flips cleanly above last line without overlapping it",
    range: makeRangeSource([
      makeRect(80, 640, 900, 660),
      makeRect(80, 662, 900, 682),
      makeRect(80, 684, 260, 704),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 260, top: 712, flipAboveTop: 684 },
    expectedPos: { left: 260, top: 684 - 40 - EDGE_GAP },
    assertExtra: (pos) => {
      ok(pos.top + TOOLBAR_SIZE.height <= 684 - EDGE_GAP, "flipped toolbar clears the top edge of the last selected line");
    },
  },
  {
    name: "selection near bottom-right corner clamps left and flips cleanly above last line",
    range: makeRangeSource([
      makeRect(80, 660, 1240, 680),
      makeRect(900, 684, 1240, 704),
    ]),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 1240, top: 712, flipAboveTop: 684 },
    expectedPos: { left: 1280 - 320 - EDGE_GAP, top: 684 - 40 - EDGE_GAP },
  },
  {
    name: "tiny viewport where neither below nor above fits clamps inside vertical bounds",
    range: makeRangeSource([makeRect(50, 35, 200, 55)]),
    viewport: { width: 400, height: 90 },
    overlay: TOOLBAR_SIZE,
    expectedAnchor: { left: 200, top: 63, flipAboveTop: 35 },
    expectedPos: { left: 400 - 320 - EDGE_GAP, top: 90 - 40 - EDGE_GAP },
  },
  {
    name: "empty getClientRects (jsdom) falls back to getBoundingClientRect",
    range: makeRangeSource([], makeRect(700, 500, 760, 512)),
    viewport: { width: 800, height: 600 },
    overlay: { width: 200, height: 40 },
    expectedAnchor: { left: 760, top: 520, flipAboveTop: 500 },
    expectedPos: { left: 800 - 200 - EDGE_GAP, top: 520 },
  },
  {
    name: "all degenerate/empty rects fall back to default safe anchor",
    range: makeRangeSource([makeRect(0, 0, 0, 0)], makeRect(0, 0, 0, 0)),
    viewport: DEFAULT_VIEWPORT,
    overlay: TOOLBAR_SIZE,
    expectedAnchor: SELECTION_ANCHOR_FALLBACK,
    expectedPos: { left: 12, top: 12 },
  },
];

for (const tc of matrixCases) {
  const anchor = resolveSelectionRangeAnchor(tc.range);
  eq(anchor.left, tc.expectedAnchor.left, `[matrix] ${tc.name}: anchor.left`);
  eq(anchor.top, tc.expectedAnchor.top, `[matrix] ${tc.name}: anchor.top`);
  eq(anchor.flipAboveTop, tc.expectedAnchor.flipAboveTop, `[matrix] ${tc.name}: anchor.flipAboveTop`);

  const pos = computeSelectionOverlayPosition(anchor, tc.overlay, tc.viewport);
  eq(pos.left, tc.expectedPos.left, `[matrix] ${tc.name}: pos.left`);
  eq(pos.top, tc.expectedPos.top, `[matrix] ${tc.name}: pos.top`);
  assertInViewport(pos, tc.overlay, tc.viewport, EDGE_GAP, `[matrix] ${tc.name}`);

  // SSOT parity check: quick-action card positioning shares the exact same math
  const cardPos = computeQuickCardPosition(anchor, tc.overlay, tc.viewport);
  eq(cardPos.left, pos.left, `[matrix] ${tc.name}: computeQuickCardPosition parity (left)`);
  eq(cardPos.top, pos.top, `[matrix] ${tc.name}: computeQuickCardPosition parity (top)`);

  tc.assertExtra?.(pos);
}

// Also verify zero-width-only fallback (when every rect is zero-width, e.g. blank-only selection)
{
  const onlySlivers = [makeRect(40, 100, 40, 120), makeRect(40, 122, 40, 142)];
  const picked = pickSelectionRangeAnchorRect(onlySlivers, makeRect(40, 100, 40, 142));
  eq(picked?.top, 122, "all-sliver selection falls back to last non-degenerate sliver rect");
  eq(picked?.right, 40, "all-sliver selection preserves sliver x");
}

// ── 2. Dual fail-on-revert check (bounding rect vs last-line rect) ──────────
{
  const line1 = makeRect(320, 100, 920, 120);
  const line2 = makeRect(80, 122, 920, 142);
  const line3 = makeRect(80, 144, 190, 164);
  const boundingRect = makeRect(80, 100, 920, 164);
  const range = makeRangeSource([line1, line2, line3], boundingRect);

  const fixedAnchor = resolveSelectionRangeAnchor(range);
  const legacyBboxAnchor = {
    left: boundingRect.right,
    top: boundingRect.bottom + SELECTION_ANCHOR_VERTICAL_GAP,
  };

  eq(fixedAnchor.left, line3.right, "[dual] fixed anchor tracks last line trailing edge (190)");
  ok(
    legacyBboxAnchor.left - fixedAnchor.left > 700,
    `[dual] legacy bounding-rect right (${legacyBboxAnchor.left}) drifts >700px right of last line (${fixedAnchor.left})`,
  );
  ok(
    fixedAnchor.left !== legacyBboxAnchor.left,
    "[dual] reverting to getBoundingClientRect().right breaks the multi-line last-line anchor invariant",
  );
}

// ── 3. DOM integration: TranscriptSelectionMenu toolbar + quick card ────────
function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function drainFrame(): Promise<void> {
  await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
  await sleep(0);
}

const dom = new JSDOM(
  '<!doctype html><html><body><div id="root"></div><div class="transcript"><div class="msg"><div class="msg__body"><p id="p1">First long line across message body</p><p id="p2">Short end</p></div></div></div></body></html>',
  { url: "http://localhost/" },
);
const { window: domWindow } = dom;

class MockPointerEvent extends domWindow.MouseEvent {
  pointerId: number;
  pointerType: string;
  constructor(type: string, init: MouseEventInit & { pointerId?: number; pointerType?: string } = {}) {
    super(type, init);
    this.pointerId = init.pointerId ?? 1;
    this.pointerType = init.pointerType ?? "mouse";
  }
}

Object.assign(globalThis, {
  window: domWindow,
  document: domWindow.document,
  Node: domWindow.Node,
  Element: domWindow.Element,
  HTMLElement: domWindow.HTMLElement,
  Event: domWindow.Event,
  MouseEvent: domWindow.MouseEvent,
  KeyboardEvent: domWindow.KeyboardEvent,
  PointerEvent: MockPointerEvent,
  requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 0),
  cancelAnimationFrame: (id: number) => clearTimeout(id),
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.assign(domWindow, { PointerEvent: MockPointerEvent });

Object.defineProperty(domWindow, "innerWidth", { configurable: true, writable: true, value: 1280 });
Object.defineProperty(domWindow, "innerHeight", { configurable: true, writable: true, value: 720 });

const origGetBoundingClientRect = domWindow.HTMLElement.prototype.getBoundingClientRect;
domWindow.HTMLElement.prototype.getBoundingClientRect = function mockOverlayRect(this: HTMLElement) {
  if (this.classList?.contains("transcript-selection-action")) {
    const left = parseFloat(this.style.left || "0") || 0;
    const top = parseFloat(this.style.top || "0") || 0;
    return {
      x: left,
      y: top,
      left,
      top,
      right: left + TOOLBAR_SIZE.width,
      bottom: top + TOOLBAR_SIZE.height,
      width: TOOLBAR_SIZE.width,
      height: TOOLBAR_SIZE.height,
      toJSON: () => ({}),
    } as DOMRect;
  }
  if (this.classList?.contains("transcript-selection-result-card")) {
    const left = parseFloat(this.style.left || "0") || 0;
    const top = parseFloat(this.style.top || "0") || 0;
    return {
      x: left,
      y: top,
      left,
      top,
      right: left + 420,
      bottom: top + 240,
      width: 420,
      height: 240,
      toJSON: () => ({}),
    } as DOMRect;
  }
  return origGetBoundingClientRect.call(this);
};

const rootEl = domWindow.document.getElementById("root")!;
const root = createRoot(rootEl);

await act(async () => {
  root.render(
    <LocaleProvider>
      <TranscriptSelectionMenu
        enabled
        resetKey="tab-1949"
        onAddToChat={() => {}}
        quickActionsEnabled
        onQuickAction={async () => "Multi-line explanation result."}
      />
    </LocaleProvider>,
  );
  await drainFrame();
});

const p1 = domWindow.document.getElementById("p1")!;
const p2 = domWindow.document.getElementById("p2")!;

function installSelectionRange(rects: readonly SelectionClientRectLike[], bbox: SelectionClientRectLike) {
  const range = domWindow.document.createRange();
  range.setStart(p1.firstChild!, 0);
  range.setEnd(p2.firstChild!, (p2.firstChild!.textContent ?? "").length);
  range.getClientRects = (() => {
    const list = [...rects] as unknown as DOMRectList;
    Object.defineProperty(list, "item", { value: (index: number) => rects[index] ?? null });
    return list;
  }) as unknown as typeof range.getClientRects;
  range.getBoundingClientRect = () => ({ ...bbox, x: bbox.left, y: bbox.top, toJSON: () => ({}) } as DOMRect);
  const sel = domWindow.document.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
}

// 3a. Multi-line selection: wide lines 1..3 (right=920), short last line 4 (right=210)
installSelectionRange(
  [
    makeRect(320, 100, 920, 120),
    makeRect(80, 122, 920, 142),
    makeRect(80, 144, 920, 164),
    makeRect(80, 166, 210, 186),
  ],
  makeRect(80, 100, 920, 186),
);
await act(async () => {
  p2.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, button: 0, clientX: 210, clientY: 176 }));
  await drainFrame();
});

const toolbar = domWindow.document.querySelector<HTMLElement>('.transcript-selection-action[data-surface="transcript"]')!;
eq(toolbar.dataset.state, "open", "[DOM] multi-line selection opens selection toolbar");
eq(parseFloat(toolbar.style.left), 210, "[DOM] multi-line toolbar anchors at last line right (210), not bbox right (920)");
eq(parseFloat(toolbar.style.top), 194, "[DOM] multi-line toolbar anchors 8px below last line bottom (194)");

// Clicking Explain opens the quick-action card from the exact same last-line anchor SSOT
const explainBtn = Array.from(toolbar.querySelectorAll<HTMLButtonElement>("button"))
  .find((btn) => btn.textContent?.includes("Explain") || btn.textContent?.includes("解释"));
ok(explainBtn != null, "[DOM] toolbar exposes Explain button");
await act(async () => {
  explainBtn!.click();
  await drainFrame();
});
const quickCard = domWindow.document.querySelector<HTMLElement>(".transcript-selection-result-card")!;
ok(quickCard != null, "[DOM] quick-action result card opens from toolbar");
eq(parseFloat(quickCard.style.left), 210, "[DOM] quick-action card shares the same last-line anchor left (210)");
eq(parseFloat(quickCard.style.top), 194, "[DOM] quick-action card shares the same last-line anchor top (194)");

// Dismiss card before testing edge clamping/flipping
await act(async () => {
  domWindow.document.dispatchEvent(new domWindow.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  await drainFrame();
});

// 3b. Multi-line selection ending near right viewport edge -> horizontal clamp
installSelectionRange(
  [
    makeRect(80, 178, 1220, 198),
    makeRect(80, 200, 1230, 220),
  ],
  makeRect(80, 178, 1230, 220),
);
await act(async () => {
  p2.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, button: 0, clientX: 1230, clientY: 210 }));
  await drainFrame();
});
eq(parseFloat(toolbar.style.left), 1280 - TOOLBAR_SIZE.width - EDGE_GAP, "[DOM] right-edge selection clamps toolbar left to 952");
eq(parseFloat(toolbar.style.top), 228, "[DOM] right-edge selection keeps toolbar top at 228");
assertInViewport(
  { left: parseFloat(toolbar.style.left), top: parseFloat(toolbar.style.top) },
  TOOLBAR_SIZE,
  DEFAULT_VIEWPORT,
  EDGE_GAP,
  "[DOM] right-edge toolbar",
);

// 3c. Multi-line selection ending near bottom viewport edge -> flips cleanly above last line
installSelectionRange(
  [
    makeRect(80, 640, 900, 660),
    makeRect(80, 662, 900, 682),
    makeRect(80, 684, 240, 704),
  ],
  makeRect(80, 640, 900, 704),
);
await act(async () => {
  p2.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, button: 0, clientX: 240, clientY: 694 }));
  await drainFrame();
});
eq(parseFloat(toolbar.style.left), 240, "[DOM] bottom-edge multi-line toolbar anchors at last line right (240), not bbox (900)");
eq(parseFloat(toolbar.style.top), 684 - TOOLBAR_SIZE.height - EDGE_GAP, "[DOM] bottom-edge toolbar flips above last line top (636)");
assertInViewport(
  { left: parseFloat(toolbar.style.left), top: parseFloat(toolbar.style.top) },
  TOOLBAR_SIZE,
  DEFAULT_VIEWPORT,
  EDGE_GAP,
  "[DOM] bottom-edge toolbar",
);

await act(async () => {
  root.unmount();
});
domWindow.close();

process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exit(1);
