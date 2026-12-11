import { writeClipboardText } from "./clipboard";
import { transcriptSelectionStore } from "./transcriptSelectionStore";

// tl1609: one menu for every selectable transcript text. The list names the
// body container of each transcript surface that renders readable prose:
// assistant/user message bodies, reasoning bodies, notice cards (guide and
// completion variants — the whole `.notice-line__text` region, so an expanded
// turn-result card selects too), steer bubbles and their deferred expansion,
// collab delivery card text, completion report cards, and the expanded
// host-protocol body. Path detection stays content-based downstream
// (selectionPathCandidate), so a path-looking selection opens the same way
// from any of these surfaces.
// tl2144 (tl2129 #2+#3): 两通道补齐——压缩卡展开摘要、phase 行、扩展卡正文、
// 工具卡正文（transcript 内四面）与群聊气泡/派活卡正文、对话链回放气泡
// （transcript 外两面）接入同一浮动工具条 + ⌘C 规范化 + 右键复制菜单；
// 对应的 data-transcript-selectable marker 见各组件（transcript 内面）。
const MESSAGE_SELECTION_SELECTOR = [
  ".msg__body",
  ".reasoning__body",
  ".notice-line__text",
  ".steer-line__bubble",
  ".steer-line__expanded",
  ".im-source-card__text",
  ".completion-report",
  ".host-protocol-bar__body",
  ".compaction__body",
  ".phase",
  ".extension-card__body",
  ".tool__body",
  ".channel-chat__bubble",
  ".channel-chat__dispatchbody",
  ".collab-chat-view__bubble",
  // tl2144 r3：信件阅读弹窗正文（CollabInboxPanel 详情 modal，r2 §九自留
  // 缺口正式收口——全文 body 是信件面唯一完整可读文本，划选是贴出错误
  // 详情场景的主通道；CSS 已有 user-select:text，只差 selector 成员）。
  ".collab-inbox-detail__body",
].join(", ");
export const TRANSCRIPT_COPY_FAILED_EVENT = "reasonix:transcript-copy-failed";

export interface MessageSelectionCopyState {
  text: string;
  isCollapsed: boolean;
  targetIsEditable: boolean;
  intersectsMessage: boolean;
  canWriteClipboard: boolean;
}

export function messageSelectionCopyText(state: MessageSelectionCopyState): string | null {
  if (state.isCollapsed) return null;
  if (state.targetIsEditable) return null;
  if (!state.intersectsMessage) return null;
  if (!state.canWriteClipboard) return null;
  if (state.text.trim() === "") return null;
  return state.text;
}

// Gates the transcript right-click menu the same way the copy interceptor
// gates ⌘C — a non-collapsed, non-editable selection touching a transcript
// text surface (MESSAGE_SELECTION_SELECTOR) — plus one menu-only rule: the
// right-click must land inside a body container that the selection itself
// touches. A selection outlives
// clicks elsewhere: surfaces like the project tree and tab bar own their
// right-click menus, and offering Copy on message B while message A holds
// the selection would copy text from somewhere other than the click. A
// selection spanning several messages accepts a right-click on any of them.
// Returns the text the menu would copy, or null when the menu should not
// open. canWriteClipboard is true because the menu writes through
// writeClipboardText rather than a ClipboardEvent's clipboardData.
export function messageSelectionContextText(doc: Document, target: EventTarget | null): string | null {
  const selection = doc.getSelection();
  if (!targetWithinSelectedMessage(target, selection)) return null;
  return messageSelectionCopyText({
    text: restoreLatexInSelection(selection),
    isCollapsed: selection == null || selection.isCollapsed,
    targetIsEditable: isEditableTarget(target),
    intersectsMessage: selectionIntersectsMessage(selection, doc),
    canWriteClipboard: true,
  });
}

function targetWithinSelectedMessage(target: EventTarget | null, selection: Selection | null): boolean {
  const el = elementFromEventTarget(target);
  const message = el?.closest(MESSAGE_SELECTION_SELECTOR);
  if (!message || !selection || selection.rangeCount === 0) return false;
  for (let i = 0; i < selection.rangeCount; i += 1) {
    if (rangeIntersectsNode(selection.getRangeAt(i), message)) return true;
  }
  return false;
}

// Range.intersectsNode with a boundary-point fallback for DOM implementations
// that lack it (jsdom). Ranges intersect a node when the range starts before
// the node's end and ends after the node's start.
function rangeIntersectsNode(range: Range, node: Node): boolean {
  try {
    if (typeof range.intersectsNode === "function") return range.intersectsNode(node);
    const doc = node.ownerDocument;
    if (!doc) return false;
    const nodeRange = doc.createRange();
    nodeRange.selectNodeContents(node);
    return range.compareBoundaryPoints(nodeRange.END_TO_START, nodeRange) < 0
      && range.compareBoundaryPoints(nodeRange.START_TO_END, nodeRange) > 0;
  } catch {
    return false;
  }
}

export function installMessageSelectionCopy(doc: Document = document): () => void {
  const onCopy = (event: ClipboardEvent) => {
    const logical = transcriptSelectionStore.getSnapshot();
    if (logical.mode === "logical-dragging" || logical.mode === "logical-settled") {
      if (isEditableTarget(event.target)) return;
      const snapshotId = logical.id;
      const sourceTabId = logical.tabId;
      event.preventDefault();
      void transcriptSelectionStore.resolveText(snapshotId).then(async (text) => {
        if (!text || !transcriptSelectionStore.isCurrent(snapshotId, sourceTabId)) return;
        const copied = await writeClipboardText(text);
        if (!transcriptSelectionStore.isCurrent(snapshotId, sourceTabId)) return;
        if (copied) transcriptSelectionStore.clear("copy");
        else doc.dispatchEvent(new CustomEvent(TRANSCRIPT_COPY_FAILED_EVENT));
      });
      return;
    }
    const selection = doc.getSelection();
    const text = messageSelectionCopyText({
      text: restoreLatexInSelection(selection),
      isCollapsed: selection == null || selection.isCollapsed,
      targetIsEditable: isEditableTarget(event.target),
      intersectsMessage: selectionIntersectsMessage(selection, doc),
      canWriteClipboard: event.clipboardData != null,
    });
    if (text == null || event.clipboardData == null) return;

    event.clipboardData.setData("text/plain", text);
    event.preventDefault();
  };

  doc.addEventListener("copy", onCopy);
  return () => doc.removeEventListener("copy", onCopy);
}

function restoreLatexInSelection(selection: Selection | null): string {
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return "";
  const range = selection.getRangeAt(0);
  const baseText = selection.toString();
  if (baseText.trim() === "") return "";

  const formulas = selectedKatexRoots(range);
  if (formulas.length === 0) return baseText;

  const doc = range.commonAncestorContainer.ownerDocument;
  if (!doc) return baseText;

  let cursorNode = range.startContainer;
  let cursorOffset = range.startOffset;
  let text = "";

  for (const formula of formulas) {
    const source = katexSource(formula);
    if (source == null) continue;

    const formulaRange = doc.createRange();
    formulaRange.selectNode(formula);
    if (comparePoints(
      doc,
      formulaRange.endContainer,
      formulaRange.endOffset,
      range.startContainer,
      range.startOffset,
    ) <= 0) continue;
    if (comparePoints(
      doc,
      formulaRange.startContainer,
      formulaRange.startOffset,
      range.endContainer,
      range.endOffset,
    ) >= 0) break;

    if (comparePoints(
      doc,
      cursorNode,
      cursorOffset,
      formulaRange.startContainer,
      formulaRange.startOffset,
    ) < 0) {
      const before = doc.createRange();
      before.setStart(cursorNode, cursorOffset);
      before.setEnd(formulaRange.startContainer, formulaRange.startOffset);
      text += before.toString();
    }

    text += source;
    if (comparePoints(
      doc,
      formulaRange.endContainer,
      formulaRange.endOffset,
      range.endContainer,
      range.endOffset,
    ) >= 0) {
      return text;
    }
    cursorNode = formulaRange.endContainer;
    cursorOffset = formulaRange.endOffset;
  }

  if (comparePoints(
    doc,
    cursorNode,
    cursorOffset,
    range.endContainer,
    range.endOffset,
  ) < 0) {
    const after = doc.createRange();
    after.setStart(cursorNode, cursorOffset);
    after.setEnd(range.endContainer, range.endOffset);
    text += after.toString();
  }
  return text || baseText;
}

function selectedKatexRoots(range: Range): HTMLElement[] {
  const common = elementFromNode(range.commonAncestorContainer);
  if (!common) return [];

  const roots = new Set<HTMLElement>();
  const ancestor = katexRoot(common);
  if (ancestor && rangeIntersectsNode(range, ancestor)) roots.add(ancestor);

  const candidates = common.matches(".katex, .katex-display")
    ? [common, ...Array.from(common.querySelectorAll(".katex, .katex-display"))]
    : Array.from(common.querySelectorAll(".katex, .katex-display"));
  for (const candidate of candidates) {
    const root = katexRoot(candidate);
    if (root && rangeIntersectsNode(range, root)) roots.add(root);
  }

  return Array.from(roots).sort((a, b) => {
    if (a === b) return 0;
    const position = a.compareDocumentPosition(b);
    return position & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1;
  });
}

function katexRoot(node: Element): HTMLElement | null {
  const display = node.closest<HTMLElement>(".katex-display");
  if (display) return display;
  return node.closest<HTMLElement>(".katex");
}

function katexSource(root: HTMLElement): string | null {
  const annotation = root.querySelector<HTMLElement>(
    'annotation[encoding="application/x-tex"]',
  );
  const tex = annotation?.textContent ?? root.getAttribute("data-latex-source");
  if (!tex) return null;
  return root.classList.contains("katex-display")
    ? `$$\n${tex}\n$$`
    : `$${tex}$`;
}

function comparePoints(
  doc: Document,
  leftNode: Node,
  leftOffset: number,
  rightNode: Node,
  rightOffset: number,
): number {
  const left = doc.createRange();
  left.setStart(leftNode, leftOffset);
  left.collapse(true);
  const right = doc.createRange();
  right.setStart(rightNode, rightOffset);
  right.collapse(true);
  return left.compareBoundaryPoints(0, right);
}

function selectionIntersectsMessage(selection: Selection | null, root: ParentNode): boolean {
  if (selection == null || selection.rangeCount === 0 || selection.isCollapsed) return false;
  for (let i = 0; i < selection.rangeCount; i += 1) {
    if (rangeIntersectsMessage(selection.getRangeAt(i), root)) return true;
  }
  return false;
}

function rangeIntersectsMessage(range: Range, root: ParentNode): boolean {
  const common = elementFromNode(range.commonAncestorContainer);
  const directMessage = common?.closest(MESSAGE_SELECTION_SELECTOR);
  if (directMessage) return true;

  const scope = common ?? root;
  const candidates = scope instanceof Element && scope.matches(MESSAGE_SELECTION_SELECTOR)
    ? [scope, ...Array.from(scope.querySelectorAll(MESSAGE_SELECTION_SELECTOR))]
    : Array.from(scope.querySelectorAll(MESSAGE_SELECTION_SELECTOR));

  return candidates.some((node) => rangeIntersectsNode(range, node));
}

function isEditableTarget(target: EventTarget | null): boolean {
  const el = elementFromEventTarget(target);
  if (!el) return false;
  if (el.closest("input, textarea, select")) return true;
  for (let node: Element | null = el; node; node = node.parentElement) {
    if (node instanceof HTMLElement && node.isContentEditable) return true;
  }
  return false;
}

function elementFromEventTarget(target: EventTarget | null): Element | null {
  return target instanceof Element ? target : null;
}

function elementFromNode(node: Node | null): Element | null {
  if (!node) return null;
  return node.nodeType === Node.ELEMENT_NODE ? node as Element : node.parentElement;
}
