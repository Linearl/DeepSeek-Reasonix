// tl2494: batch model-selection set operations shared by the provider editor
// picker, the post-refresh draft picker and the discovery dialog. Every
// function is a pure set operation over stable model IDs; `scope` is the
// actionable range (models matched by the active filter AND editable —
// locked/already-added rows are excluded by the caller). Selections outside
// the scope always survive untouched: filtering may hide rows, but a batch
// action must never clear or flip what it cannot see. Locating models by
// display name or list index is out of contract — IDs only.

/** select-all within the scope: union, incoming order first, additions in scope order. */
export function unionModelSelection(selected: string[], scope: string[]): string[] {
  const seen = new Set(selected);
  const out = selected.slice();
  for (const id of scope) {
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

/** clear within the scope: drop exactly the scoped IDs, keep everything else. */
export function subtractModelSelection(selected: string[], scope: string[]): string[] {
  const scopeSet = new Set(scope);
  return selected.filter((id) => !scopeSet.has(id));
}

/** invert within the scope: flip every scoped ID, keep out-of-scope selections
 *  in their incoming order. Callers re-normalize the result through their
 *  canonical candidate order, so invert twice is the identity — the default
 *  model (first entry) never drifts. */
export function invertModelSelection(selected: string[], scope: string[]): string[] {
  const selectedSet = new Set(selected);
  const scopeSet = new Set(scope);
  const out: string[] = [];
  for (const id of scope) {
    if (id && !selectedSet.has(id)) out.push(id);
  }
  for (const id of selected) {
    if (!scopeSet.has(id)) out.push(id);
  }
  return out;
}
