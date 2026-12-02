// tl1929 (tl1898 打回) real-Chromium fixture: the translate/explain result
// card mounted with the production CSS, so the REAL Chromium gesture pipeline
// (touch-action evaluation at pointerdown, pointercancel semantics, pointer
// capture) can be driven through CDP touch input. jsdom dispatches synthetic
// PointerEvents that bypass the UA gesture layer entirely — exactly why the
// original 31/31 synthetic suite stayed green while real hardware failed.
import { createRoot } from "react-dom/client";
import { TranscriptSelectionMenu } from "../src/components/TranscriptSelectionMenu";
import { LocaleProvider } from "../src/lib/i18n";
import "../src/styles.css";

declare global {
  interface Window {
    quickCardTouchFixture: {
      openCard: () => void;
      state: () => Record<string, unknown>;
    };
  }
}

function Fixture() {
  return (
    <LocaleProvider>
      <div className="transcript" data-surface="transcript" style={{ padding: 24 }}>
        <div className="msg">
          <div className="msg__body">
            <p id="p1">Hello world explanation target paragraph for the tl1929 real-browser touch drag verification.</p>
          </div>
        </div>
      </div>
      <TranscriptSelectionMenu
        enabled
        resetKey="tab-1"
        onAddToChat={() => {}}
        quickActionsEnabled
        onQuickAction={async () => "Mock translation result body for the touch drag verification."}
      />
    </LocaleProvider>
  );
}

createRoot(document.getElementById("root")!).render(<Fixture />);

window.quickCardTouchFixture = {
  // Open path rides the app-level logic (selection + pointerup -> toolbar ->
  // translate click); the drag gesture itself is driven by REAL CDP touch
  // input in the runner, which is the layer jsdom cannot reproduce.
  openCard: () => {
    const p = document.getElementById("p1")!;
    const range = document.createRange();
    range.selectNodeContents(p);
    const selection = window.getSelection()!;
    selection.removeAllRanges();
    selection.addRange(range);
    const rect = p.getBoundingClientRect();
    p.dispatchEvent(new PointerEvent("pointerup", {
      bubbles: true, button: 0, pointerId: 7, pointerType: "touch",
      clientX: rect.right, clientY: rect.bottom,
    }));
  },
  state: () => {
    const card = document.querySelector<HTMLElement>(".transcript-selection-result-card");
    if (!card) return { present: false };
    const head = card.querySelector<HTMLElement>(".transcript-selection-result-card__head");
    const body = card.querySelector<HTMLElement>(".transcript-selection-result-card__body");
    const rect = card.getBoundingClientRect();
    const bodyRect = body?.getBoundingClientRect();
    return {
      present: true,
      styleLeft: parseFloat(card.style.left),
      styleTop: parseFloat(card.style.top),
      rectLeft: rect.left,
      rectTop: rect.top,
      width: rect.width,
      height: rect.height,
      bodyLeft: bodyRect?.left ?? 0,
      bodyTop: bodyRect?.top ?? 0,
      bodyWidth: bodyRect?.width ?? 0,
      bodyHeight: bodyRect?.height ?? 0,
      // The gesture-declaration face: what the UA consults AT pointerdown.
      touchAction: getComputedStyle(card).touchAction,
      headUserSelect: head ? getComputedStyle(head).userSelect : "",
      headCursor: head ? getComputedStyle(head).cursor : "",
      cardCursor: getComputedStyle(card).cursor,
      dragging: card.getAttribute("data-dragging") ?? "",
      selectionText: window.getSelection()?.toString() ?? "",
    };
  },
};
