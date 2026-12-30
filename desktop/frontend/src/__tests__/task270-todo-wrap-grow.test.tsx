// Task 270: todo list wrap + panel growth (right-dock todos tab).
//
// User evidence (0923 screenshot, re-hit 0930 with 14 items): long item text
// forced a horizontal scrollbar (no break rule on .todobar__text) and the
// hardcoded 220px list cap forced a vertical scrollbar long before the
// sidebar ran out of space (14 items ≈ 350px > 220px).
//
// Fix surface (CSS only, per dispatch "no layout refactor beyond the panel
// container"):
//  1. .todobar__text gains `overflow-wrap: anywhere` (status chips keep their
//     nowrap; item text wraps like the decision/ask shelves do);
//  2. `.workbench-dock__todo .todobar__list { max-height: none }` lifts the
//     cap ONLY inside the right dock — the dock container
//     (.workbench-dock__todo) already has height:100% + overflow-y:auto, so
//     it scrolls only when content truly exceeds the available sidebar
//     height (acceptance: scrollbar appears only when genuinely needed);
//  3. the base .todobar__list keeps max-height:220px — the composer-shelf
//     footer has no taller scrollable ancestor, so its behaviour (and 259's
//     zero-regression contract) is untouched.
//
// Render face: a 14-item list (including an unbreakable long token) renders
// every item with its text node intact inside .todobar__text.
//
// Run: npx tsx src/__tests__/task270-todo-wrap-grow.test.tsx

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const css = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

console.log("\ntask 270 todo wrap + panel growth");

// ── CSS rule face ────────────────────────────────────────────────────────────
{
  // ① wrap rule on the item text
  const textRule = css.match(/\.todobar__text\s*\{[^}]*\}/);
  ok(!!textRule && /overflow-wrap:\s*anywhere/.test(textRule![0]), "① .todobar__text carries overflow-wrap:anywhere (horizontal scrollbar eliminated)");

  // ② dock-scoped cap lift
  const dockRule = css.match(/\.workbench-dock__todo \.todobar__list\s*\{[^}]*\}/);
  ok(!!dockRule && /max-height:\s*none/.test(dockRule![0]), "② dock list cap lifted (max-height:none, panel grows with content)");

  // cascade: the dock-scoped override must come AFTER the base 220px rule so
  // it wins at equal-or-higher specificity (0,2,0 > 0,1,0 anyway, but order
  // keeps the intent readable and future-proof).
  const baseIdx = css.indexOf("max-height: 220px");
  const dockIdx = css.indexOf(".workbench-dock__todo .todobar__list");
  ok(baseIdx > 0 && dockIdx > baseIdx, "② dock override declared after the base cap (cascade intent)");

  // ③ composer-shelf footer keeps its cap (zero regression for the footer
  //    surface + 259's other behaviour).
  ok(/\.todobar__list\s*\{[^}]*max-height:\s*220px/.test(css), "③ base .todobar__list keeps max-height:220px (composer-shelf footer unchanged)");

  // dock container is the scrolling fallback (pre-existing, asserted so the
  // cap lift can never strand content without a scroller).
  const todoWrap = css.match(/\.workbench-dock__todo\s*\{[^}]*\}/);
  ok(!!todoWrap && /overflow-y:\s*auto/.test(todoWrap![0]), "dock container keeps overflow-y:auto (scrollbar only when content exceeds available space)");

  // status chips stay single-line (dispatch: tab-label-like chips unchanged)
  const chip = css.match(/\.todobar__status\s*\{[^}]*\}/);
  ok(!!chip && /white-space:\s*nowrap/.test(chip![0]), "status chips keep nowrap (only item text changed)");
}

// ── Render face: 14-item list with an unbreakable long token ────────────────
{
  const dom = new (await import("jsdom")).JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  dom.window.HTMLElement.prototype.scrollIntoView = () => {};

  const React = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { act } = await import("react");
  const { TodoPanel } = await import("../components/TodoPanel");
  const { LocaleProvider } = await import("../lib/i18n");

  // 14 items, statuses mirroring a real dispatch state; item 3 carries the
  // long unbreakable CJK/latin token from the user's screenshot.
  const longToken = "B2：233UI验证（L）/222→227/173面板/219+闸门+审计——超长无空格混排令牌假AAAAABBBBBCCCCCDDDDD";
  const todos = Array.from({ length: 14 }, (_, i) => ({
    content: i === 2 ? longToken : `任务 ${i + 1}：并行开发批次条目`,
    activeForm: i === 2 ? `正在处理 ${longToken}` : `正在处理任务 ${i + 1}`,
    status: i === 0 ? ("completed" as const) : i === 1 ? ("in_progress" as const) : ("pending" as const),
    level: i >= 12 ? 1 : 0,
  }));

  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(React.createElement(
      LocaleProvider,
      null,
      React.createElement(TodoPanel, {
        stateKey: "task270-harness",
        todos,
        running: false,
        pendingPrompt: false,
        onDismiss: () => {},
        defaultOpen: true,
      }),
    ));
  });

  // Task 1107 focus mode: the same 14-item batch collapses into 5 rows
  // (done group + current + LOOKAHEAD=2 pending + pending group). The 270
  // contract — wrap rule, dock cap lift, chip nowrap — is re-anchored on the
  // collapsed face; the plain-row face reappears when the pending group is
  // expanded (asserted below).
  const rows = host.querySelectorAll(".todobar__item, .todobar__group");
  ok(rows.length === 5, "④ 14-item batch renders 5 focus rows (done group + current + lookahead + pending group)");
  const texts = [...host.querySelectorAll(".todobar__text")];
  // 3 plain rows: current + 2 lookahead units (unit 0 is the current one).
  ok(texts.length === 3 && texts.every((n) => (n.textContent || "").length > 0), "④ every plain row has a non-empty .todobar__text node");
  ok(!texts.some((n) => (n.textContent || "").includes("任务 14")), "④ the deepest sub-steps stay folded inside the pending group");

  const list = host.querySelector(".todobar__list");
  ok(!!list, "④ .todobar__list present under the dock-shaped mount (class contract for the CSS override)");

  const subs = host.querySelectorAll(".todobar__item--sub");
  ok(subs.length === 0, "④ sub-level rows stay inside the collapsed pending group (no indent row leaks)");

  // 3 plain rows: the current row carries the static arrow marker instead of
  // a status chip (task 1107: no spinner on a long-lived row).
  const chips = host.querySelectorAll(".todobar__status");
  ok(chips.length === 2, "④ status chips render per plain row (unchanged single-line elements)");

  // Expand the pending group: the plain tree rows reappear with the long
  // token intact (the wrap face 270 originally pinned) and the sub-level
  // indent classes back.
  // tl2434：折叠标题不再按状态命名（尾组读「N more below」）——按结构位
  // 定位（data-todo-group），文案改名不再破坏定位。
  const pendingToggle = host.querySelector<HTMLButtonElement>('[data-todo-group="pending"] .todobar__group-toggle');
  const doneToggle = host.querySelector<HTMLButtonElement>('[data-todo-group="done"] .todobar__group-toggle');
  if (!pendingToggle || !doneToggle) throw new Error("expected both group toggles");
  ok(pendingToggle.getAttribute("aria-expanded") === "false" && doneToggle.getAttribute("aria-expanded") === "false",
    "④ both groups start collapsed");
  await act(async () => { pendingToggle.click(); });
  ok(pendingToggle.getAttribute("aria-expanded") === "true" && doneToggle.getAttribute("aria-expanded") === "false",
    "④ expanding pending leaves done collapsed");
  const expandedTexts = [...host.querySelectorAll(".todobar__text")];
  ok(expandedTexts.some((n) => n.textContent?.includes(longToken)), "④ the entire unbreakable token reaches the DOM intact");
  ok(expandedTexts.length === 13 && host.querySelectorAll(".todobar__status--pending").length === 12 &&
    host.querySelectorAll(".todobar__mark--paused").length === 1 && !host.querySelector(".todobar__item--completed"),
    "④ pending expanded: 12 pending chips and one paused current arrow");
  ok(host.querySelectorAll(".todobar__item--sub").length === 2, "④ both sub-level rows keep their indent class");

  // The completed group is independent. Task 1107 uses a single static
  // arrow on the current row even when both groups have been expanded.
  await act(async () => { doneToggle.click(); });
  const allRows = [...host.querySelectorAll(".todobar__item")];
  ok(doneToggle.getAttribute("aria-expanded") === "true" && pendingToggle.getAttribute("aria-expanded") === "true" &&
    allRows.length === 14, "④ both groups expanded expose all 14 rows");
  ok(host.querySelectorAll(".todobar__status").length === 13 && host.querySelectorAll(".todobar__mark").length === 1,
    "④ the 14 rows have exactly 13 chips and one current marker");
  for (const [index, todo] of todos.entries()) {
    const row = allRows[index];
    const current = todo.status === "in_progress";
    const expectedText = current ? todo.activeForm : todo.content;
    const marker = row?.querySelector(".todobar__status, .todobar__mark");
    const markerClass = current ? "todobar__mark--paused" : "todobar__status--" + todo.status;
    ok(!!row && row.querySelector(".todobar__text")?.textContent?.endsWith(expectedText) === true &&
      row.classList.contains("todobar__item--sub") === (todo.level > 0) &&
      row.querySelectorAll(".todobar__status, .todobar__mark").length === 1 &&
      !!marker && marker.classList.contains(current ? "todobar__mark" : "todobar__status") &&
      marker.classList.contains(markerClass) && (current ? marker.textContent === "→" : !!marker.textContent?.trim()),
      `④ row ${index + 1} preserves its own text, hierarchy and marker`);
  }

  await act(async () => { root.unmount(); });
  host.remove();
}

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
