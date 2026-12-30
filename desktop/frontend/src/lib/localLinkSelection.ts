// tl2573: map a DOM selection to the one local link it belongs to.
//
// Selecting a link's visible words ("主报告") must still offer "open with
// default application" / "reveal in file manager" on that link's real target.
// The target is read from the selected link element itself (data-local-path),
// never looked up from the title text, so two links with the same title — or
// a title that merely looks like another path — can never cross targets.
//
// Ambiguity is refused rather than guessed: a selection touching two links, or
// carrying non-blank prose outside the link, yields null and the selection
// menu keeps only its text actions (plus its own text-based path detection).

const SELECTOR = "a.md-rich-link--local[data-local-path]";

function elementFromNode(node: Node | null): Element | null {
  if (!node) return null;
  return node.nodeType === 1 ? (node as Element) : node.parentElement;
}

function rangeIntersectsNode(range: Range, node: Node): boolean {
  try {
    if (typeof range.intersectsNode === "function") return range.intersectsNode(node);
    const doc = node.ownerDocument;
    if (!doc) return false;
    const nodeRange = doc.createRange();
    nodeRange.selectNodeContents(node);
    return range.compareBoundaryPoints(Range.END_TO_START, nodeRange) < 0
      && range.compareBoundaryPoints(Range.START_TO_END, nodeRange) > 0;
  } catch {
    return false;
  }
}

/** The link target the selection belongs to, or null when it is not exactly one. */
export function uniqueLocalLinkTargetFromRange(range: Range): string | null {
  const common = elementFromNode(range.commonAncestorContainer);
  if (!common) return null;
  const candidates = new Set<Element>();
  const host = common.closest(SELECTOR);
  if (host) candidates.add(host);
  for (const link of common.querySelectorAll(SELECTOR)) candidates.add(link);
  const hit = Array.from(candidates).filter((link) => rangeIntersectsNode(range, link));
  if (hit.length !== 1) return null;
  const link = hit[0];
  const before = range.cloneRange();
  before.setEndBefore(link);
  const after = range.cloneRange();
  after.setStartAfter(link);
  if (before.toString().trim() !== "" || after.toString().trim() !== "") return null;
  return link.getAttribute("data-local-path");
}
