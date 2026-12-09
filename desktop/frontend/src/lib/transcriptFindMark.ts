// tl2148: in-row substring flash for transcript find hits.
//
// Search TRUTH stays in the model layer (`lib/transcriptFind.ts`: which rows
// hit, which row is active, the committed needle). This module is presentation
// positioning only: given a mounted row element and that same needle, it
// locates the literal occurrences inside the row's rendered text and paints
// them through the CSS Custom Highlight API (platform built-in — no DOM
// mutation, so streaming re-renders can never clobber React-managed nodes).
// Matching semantics mirror the group-chat list highlighter
// (`renderSearchHighlightedText` in ChannelStreamTools) exactly: case-
// insensitive literal substring, non-overlapping, left to right.
//
// Browsers/tests without the Custom Highlight API (older WebView, jsdom) keep
// the registry bookkeeping (assertable) while the paint step is a detected
// no-op — the row-level find classes remain the honest fallback, as before
// tl2148.

/** One located occurrence. Node references stay live: the applicator turns
 *  them into Ranges, tests assert against them directly. */
export interface FindMatchDescriptor {
  startNode: Text;
  startOffset: number;
  endNode: Text;
  endOffset: number;
  /** The matched substring exactly as rendered (may differ from the needle
   *  in case only — matching is case-insensitive). */
  text: string;
}

// Minimal structural types so this file does not depend on the TS lib.dom
// version shipping the Highlight/HighlightRegistry globals.
interface HighlightLike {
  add(range: Range): unknown;
  clear(): unknown;
}
interface HighlightRegistryLike {
  set(name: string, highlight: HighlightLike): unknown;
  delete(name: string): unknown;
  has(name: string): boolean;
}
interface MutationObserverLike {
  observe(node: Node, options: unknown): void;
  disconnect(): void;
}

/** Registered pseudo-highlight name; styled by the `::highlight()` rule in
 *  styles.css (same visuals as the group-chat `collab-search__mark`). */
export const TRANSCRIPT_FIND_FLASH_HIGHLIGHT_NAME = "transcript-find-flash";

function highlightRegistry(): HighlightRegistryLike | null {
  const css = (globalThis as { CSS?: { highlights?: HighlightRegistryLike | null } }).CSS;
  const registry = css?.highlights;
  if (!registry || typeof registry.set !== "function") return null;
  return registry;
}

function highlightConstructor(): (new (...ranges: Range[]) => HighlightLike) | null {
  const ctor = (globalThis as { Highlight?: unknown }).Highlight;
  return typeof ctor === "function" ? (ctor as new (...ranges: Range[]) => HighlightLike) : null;
}

// Block-level tags terminate a text run: the search model joins fields with
// "\n", so a needle never matches across them (browser-find parity — matches
// stay inside one block). Inline elements concatenate directly.
const BLOCK_TAGS: ReadonlySet<string> = new Set([
  "ADDRESS", "ARTICLE", "ASIDE", "BLOCKQUOTE", "DD", "DETAILS", "DIV", "DL", "DT",
  "FIELDSET", "FIGCAPTION", "FIGURE", "FOOTER", "FORM", "H1", "H2", "H3", "H4", "H5", "H6",
  "HEADER", "LI", "MAIN", "NAV", "OL", "P", "PRE", "SECTION", "SUMMARY", "TABLE",
  "TBODY", "TD", "TFOOT", "TH", "THEAD", "TR", "UL",
]);

const SKIP_TAGS: ReadonlySet<string> = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEXTAREA"]);

function nearestBlockAncestor(node: Node, root: Node): Node | null {
  let current: Node | null = node.parentNode;
  while (current && current !== root) {
    const tag = (current as Element).tagName;
    if (typeof tag === "string" && BLOCK_TAGS.has(tag.toUpperCase())) return current;
    current = current.parentNode;
  }
  return root;
}

function skippedSubtree(node: Node): boolean {
  let current: Node | null = node.parentNode;
  while (current) {
    const tag = (current as Element).tagName;
    if (typeof tag === "string" && SKIP_TAGS.has(tag.toUpperCase())) return true;
    current = current.parentNode;
  }
  return false;
}

/** Locate every case-insensitive literal occurrence of `query` under `root`,
 *  in document order. Occurrences inside one block can span text-node
 *  boundaries (markdown emphasis, code spans); matches never cross block
 *  boundaries. Empty query → no descriptors. */
export function collectFindMatchDescriptors(root: Node, query: string): FindMatchDescriptor[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [];
  const doc = root.ownerDocument;
  if (!doc || typeof doc.createTreeWalker !== "function") return [];

  const texts: Text[] = [];
  const starts: number[] = [];
  // Same shape as the group-chat highlighter: match against the lowercased
  // run, slice the ORIGINAL text so the descriptor keeps the rendered case.
  let combined = "";
  let combinedOriginal = "";
  const walker = doc.createTreeWalker(root, 4 /* NodeFilter.SHOW_TEXT */);
  let previousBlock: Node | null = null;
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const value = node.nodeValue ?? "";
    if (!value) continue;
    if (skippedSubtree(node)) continue;
    const block = nearestBlockAncestor(node, root);
    if (previousBlock !== null && block !== previousBlock) {
      combined += "\n";
      combinedOriginal += "\n";
    }
    previousBlock = block;
    starts.push(combined.length);
    combined += value.toLowerCase();
    combinedOriginal += value;
    texts.push(node as Text);
  }

  const descriptors: FindMatchDescriptor[] = [];
  let at = combined.indexOf(needle);
  while (at !== -1) {
    const end = at + needle.length;
    const startLoc = locate(texts, starts, at);
    const endLoc = locate(texts, starts, end - 1);
    descriptors.push({
      startNode: startLoc.node,
      // Positions that landed on a run separator clamp to the owning node.
      startOffset: Math.min(at - startLoc.start, startLoc.node.length),
      endNode: endLoc.node,
      endOffset: Math.min(end - endLoc.start, endLoc.node.length),
      text: combinedOriginal.slice(at, end),
    });
    at = combined.indexOf(needle, end);
  }
  return descriptors;
}

function locate(texts: readonly Text[], starts: readonly number[], position: number): { node: Text; start: number } {
  let index = texts.length - 1;
  while (index > 0 && starts[index] > position) index -= 1;
  return { node: texts[index], start: starts[index] };
}

// ── registry: rowKey → live descriptors ──────────────────────────────────────

const flashRegistry = new Map<string, readonly FindMatchDescriptor[]>();
let registeredHighlight: HighlightLike | null = null;
const NO_DESCRIPTORS: readonly FindMatchDescriptor[] = [];

/** Replace one row's flash descriptors. Empty list clears. Painting (when the
 *  Custom Highlight API exists) rebuilds the single registered Highlight from
 *  the whole registry — rows own their ranges, the registry owns the paint. */
export function setTranscriptFindFlash(rowKey: string, descriptors: readonly FindMatchDescriptor[]): void {
  if (descriptors.length === 0) {
    if (!flashRegistry.delete(rowKey)) return;
  } else {
    flashRegistry.set(rowKey, descriptors);
  }
  syncTranscriptFindFlashPaint();
}

/** Test/diagnostic accessor — descriptor bookkeeping exists regardless of
 *  Custom Highlight API support. */
export function peekTranscriptFindFlash(rowKey: string): readonly FindMatchDescriptor[] {
  return flashRegistry.get(rowKey) ?? NO_DESCRIPTORS;
}

function syncTranscriptFindFlashPaint(): void {
  const registry = highlightRegistry();
  if (!registry) return;
  const ctor = highlightConstructor();
  if (!ctor) return;
  if (flashRegistry.size === 0) {
    registry.delete(TRANSCRIPT_FIND_FLASH_HIGHLIGHT_NAME);
    registeredHighlight = null;
    return;
  }
  const highlight = registeredHighlight ?? new ctor();
  registeredHighlight = highlight;
  highlight.clear();
  const doc = document;
  for (const list of flashRegistry.values()) {
    for (const descriptor of list) {
      const range = doc.createRange();
      range.setStart(descriptor.startNode, descriptor.startOffset);
      range.setEnd(descriptor.endNode, descriptor.endOffset);
      highlight.add(range);
    }
  }
  registry.set(TRANSCRIPT_FIND_FLASH_HIGHLIGHT_NAME, highlight);
}

/** Repaint watcher for one flashing row. Folded cards that own their
 *  expand/collapse locally (merged-message card, compaction card) mount their
 *  body WITHOUT a row re-render, so the flash must watch the row subtree and
 *  re-collect while the window is open. Platform MutationObserver, scoped to
 *  the flashing row, disconnected on cleanup — no idle observers. Null on
 *  environments without MutationObserver (paint still happens on commit). */
export function watchTranscriptFindFlash(
  element: Node,
  rowKey: string,
  query: string,
): () => void {
  // globalThis first; fall back to the element's realm (tests wire only
  // document/window, and cross-realm nodes carry their own constructors).
  const defaultView = element.ownerDocument?.defaultView as
    | { MutationObserver?: new (cb: () => void) => MutationObserverLike }
    | null
    | undefined;
  const observerCtor = (globalThis as { MutationObserver?: new (cb: () => void) => MutationObserverLike }).MutationObserver
    ?? defaultView?.MutationObserver;
  if (typeof observerCtor !== "function") return () => undefined;
  const observer = new observerCtor(() => {
    setTranscriptFindFlash(rowKey, collectFindMatchDescriptors(element, query));
  });
  observer.observe(element, { childList: true, subtree: true, characterData: true });
  return () => observer.disconnect();
}
