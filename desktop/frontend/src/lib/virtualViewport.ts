import { observeElementRect, type Rect, type Virtualizer } from "@tanstack/react-virtual";

/**
 * tl2121: Wraps TanStack Virtual's `observeElementRect` so a 0×0 element
 * (pre-layout first paint, collapsed/hidden ancestor, or jsdom unit tests)
 * falls back to a bounded viewport rect instead of collapsing the virtual
 * window to zero rendered items. Once real layout dimensions arrive (> 0),
 * the measured dimensions take precedence automatically.
 */
export function createSafeObserveElementRect(fallback: Rect) {
  return <TScrollElement extends Element, TItemElement extends Element>(
    instance: Virtualizer<TScrollElement, TItemElement>,
    cb: (rect: Rect) => void,
  ): (() => void) | void => {
    return observeElementRect(instance, (rect) => {
      if (rect.height > 0 && rect.width > 0) {
        cb(rect);
        return;
      }
      cb({
        width: rect.width > 0 ? rect.width : fallback.width,
        height: rect.height > 0 ? rect.height : fallback.height,
      });
    });
  };
}

/**
 * tl2121: Safe `measureElement` for TanStack Virtual.
 * In real browsers `getBoundingClientRect().height` is always > 0 and gives
 * exact dynamic row heights; in jsdom or hidden pre-layout containers it
 * returns 0, which would cause TanStack Virtual to treat rows as 0px tall and
 * balloon the mounted window. Falling back to `fallbackSize` preserves exact
 * windowing in both environments.
 */
export function createSafeMeasureElement(fallbackSize: number) {
  return (element: Element): number => {
    const height = element.getBoundingClientRect().height;
    return height > 0 ? Math.round(height) : fallbackSize;
  };
}

