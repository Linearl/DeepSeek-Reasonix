// tl2434 验收：待办进度按终止状态写「已结束 N/M」，折叠标题描述位置和数量
// （如「后面还有 4 项」），有子树时标明组数，展开可见子项的真实状态；
// 折叠不吞进行中任务；八项原序可达。
//
// 验收矩阵第 3/4 行 + 反例守卫：恢复「待处理 N 项」措辞时混合样本断言必须报错。
//
// Run: node scripts/tsx-test.mjs src/__tests__/tl2434-todo-progress-fold.test.ts

import assert from "node:assert/strict";
import {
  todoEndedProgress,
  todoFocusGroupInfo,
  todoFocusGroupTodos,
  todoFocusRows,
  shouldShowTodoPanel,
  type TodoFocusRow,
} from "../lib/todoVisibility";
import type { Todo } from "../lib/tools";

let passed = 0;
let failed = 0;
function check(label: string, fn: () => void) {
  try {
    fn();
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } catch (err) {
    process.stdout.write(`  FAIL  ${label}\n      ${err}\n`);
    failed += 1;
  }
}

console.log("\ntl2434 todo progress and fold");

// ── 验收第 3 行：完成/进行中/完成/待处理/完成/归档/放弃/待处理 ───────────────

const acceptance8: Todo[] = [
  { content: "一 完成", status: "completed" },
  { content: "二 进行中", status: "in_progress" },
  { content: "三 完成", status: "completed" },
  { content: "四 待处理", status: "pending" },
  { content: "五 完成", status: "completed" },
  { content: "六 归档", status: "archived" },
  { content: "七 放弃", status: "abandoned" },
  { content: "八 待处理", status: "pending" },
];

check("已结束数按终止状态口径：completed+archived+abandoned = 5/8", () => {
  assert.deepEqual(todoEndedProgress(acceptance8), { ended: 5, total: 8 });
});

check("八项批次行布局：首组 1 项、当前+向后两项、尾组 4 项", () => {
  const rows = todoFocusRows(acceptance8);
  assert.deepEqual(rows.map((row) => row.kind), ["done", "current", "focus", "focus", "pending"]);
  assert.deepEqual(rows[0]!.indices, [0], "首组只有第 1 项");
  assert.deepEqual(rows[1]!.indices, [1], "第 2 项（进行中）为当前行");
  assert.deepEqual(rows[2]!.indices, [2], "向后两项窗口含第 3 项");
  assert.deepEqual(rows[3]!.indices, [3], "向后两项窗口含第 4 项");
  assert.deepEqual(rows[4]!.indices, [4, 5, 6, 7], "尾组为第 5–8 项（仅第 8 项待处理，标题按位置+数量描述）");
});

check("扁平尾组信息：4 项 4 单元、无子树（标题不加组数）", () => {
  const rows = todoFocusRows(acceptance8);
  const tail = rows.find((row) => row.kind === "pending")!;
  assert.deepEqual(todoFocusGroupInfo(acceptance8, tail), { items: 4, units: 4, subtreeUnits: 0 });
  const done = rows.find((row) => row.kind === "done")!;
  assert.deepEqual(todoFocusGroupInfo(acceptance8, done), { items: 1, units: 1, subtreeUnits: 0 });
});

// ── 子树：组数标明 ──────────────────────────────────────────────────────────

// 尾部带真实子树（窗口外）：m1 单元含「尾中 + 尾叶」（parent_id 链挂在
// 非根父上——chained child of root 各自成单元，只有非根父的孩子才并入单元）。
const subtreeTail: Todo[] = [
  { content: "甲 完成", status: "completed" },
  { content: "当前", status: "in_progress" },
  { content: "窗甲", status: "pending" },
  { content: "尾根", status: "pending", step_id: "r1" },
  { content: "尾中", status: "pending", step_id: "m1", parent_id: "r1" },
  { content: "尾叶", status: "pending", step_id: "l1", parent_id: "m1" },
];

check("尾部子树单元：信息含 items/units/subtreeUnits（标题据此加组数）", () => {
  const rows = todoFocusRows(subtreeTail);
  const tail = rows.find((row) => row.kind === "pending");
  assert.ok(tail, "尾部存在折叠组");
  assert.deepEqual(todoFocusGroupInfo(subtreeTail, tail!), { items: 2, units: 1, subtreeUnits: 1 },
    "2 项 1 组（尾中+尾叶构成一个子树单元；尾根单行不属该组）");
});

check("首部子树组（全结束）：已结束组信息同样可标组数", () => {
  const todos: Todo[] = [
    { content: "阶段", status: "completed", step_id: "s1" },
    { content: "任务", status: "completed", step_id: "t1", parent_id: "s1" },
    { content: "子步", status: "completed", step_id: "t2", parent_id: "t1" },
    { content: "当前", status: "in_progress" },
  ];
  const rows = todoFocusRows(todos);
  const done = rows.find((row) => row.kind === "done")!;
  assert.deepEqual(todoFocusGroupInfo(todos, done), { items: 3, units: 2, subtreeUnits: 1 });
});

// ── 折叠不吞进行中任务 ──────────────────────────────────────────────────────

const doubleCurrent: Todo[] = [
  { content: "前甲", status: "completed" },
  { content: "前乙", status: "completed" },
  { content: "当前", status: "in_progress" },
  { content: "窗甲", status: "pending" },
  { content: "窗乙", status: "completed" },
  { content: "尾甲", status: "pending" },
  { content: "尾乙 进行中", status: "in_progress" },
  { content: "尾丙", status: "pending" },
];

check("窗口外的进行中单元折叠为普通行，绝不进折叠组", () => {
  const rows = todoFocusRows(doubleCurrent);
  const groupRows = rows.filter((row) => row.kind === "done" || row.kind === "pending") as Extract<TodoFocusRow, { kind: "done" | "pending" }>[];
  for (const group of groupRows) {
    for (const member of todoFocusGroupTodos(doubleCurrent, group)) {
      assert.notEqual(member.status, "in_progress", `折叠组吞掉了进行中任务：${member.content}`);
    }
  }
  // 尾乙（index 6）必须是普通行（focus/current），不在任何组里。
  const plainIndices = rows.filter((row) => row.kind === "focus" || row.kind === "current").flatMap((row) => row.indices);
  assert.ok(plainIndices.includes(6), "第二个进行中单元必须保持普通行可见");
});

// ── 验收第 4 行：全部结束 / 空列表 ──────────────────────────────────────────

check("全部结束批次：保持平铺列表，不产生组头", () => {
  const rows = todoFocusRows(acceptance8.map((todo) => ({ ...todo, status: "completed" as const })));
  assert.deepEqual(rows.map((row) => row.kind), Array.from({ length: 8 }, () => "focus"));
});

check("空列表：无行、面板不显示", () => {
  assert.deepEqual(todoFocusRows([]), []);
  assert.equal(shouldShowTodoPanel("key", null, []), false);
});

// ── jsdom 渲染（zh）：徽标、组标题、展开原序、真实状态 ──────────────────────
{
  const { JSDOM } = await import("jsdom");
  const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  // zh 渲染：detectLocale 读 navigator.language —— jsdom 默认 en-US，在
  // jsdom navigator 实例上覆写 language（保留 userAgent 等其余字段，
  // react-dom 启动时要读）。
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
  dom.window.HTMLElement.prototype.scrollIntoView = () => {};
  if (typeof (dom.window as unknown as { localStorage?: unknown }).localStorage === "undefined") {
    throw new Error("jsdom realm lost its localStorage — persistence assertions would silently pass on nothing");
  }

  const React = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { act } = await import("react");
  const { preloadLocale, tFor } = await import("../lib/i18n");
  await preloadLocale("zh");
  const { TodoPanel, TodoTree } = await import("../components/TodoPanel");
  const { TodoDockEmptyState } = await import("../components/TodoDockEmptyState");
  const { LocaleProvider } = await import("../lib/i18n");

  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(React.createElement(LocaleProvider, null, React.createElement(TodoPanel, {
      stateKey: "session:tl2434 八项",
      todos: acceptance8 as never,
      running: true,
      pendingPrompt: false,
      onDismiss: () => {},
      defaultOpen: true,
    })));
  });

  const groupTitles = () => [...host.querySelectorAll(".todobar__group-toggle")].map((b) => (b.textContent ?? "").replace(/^[▸▾]\s*/, ""));
  // 行文本带层级码前缀（T1 一 完成），断言前剥掉。
  const itemTexts = () => [...host.querySelectorAll(".todobar__text")].map((n) => (n.textContent ?? "").replace(/^T[\d.]+\s*/, ""));

  check("渲染：进度徽标写「已结束 5/8」（非裸 5/8、非已完成）", () => {
    const badge = host.querySelector(".prompt-shelf__badge")?.textContent ?? "";
    assert.equal(badge, "已结束 5/8");
  });

  check("渲染：首组标题「已结束 1 项」（含归档/放弃口径，非已完成）", () => {
    assert.equal(groupTitles()[0], "已结束 1 项");
  });

  check("渲染：尾组标题「后面还有 4 项」——反例守卫（恢复「待处理 N 项」即红）", () => {
    const tailTitle = groupTitles().find((title) => title.includes("后面还有"));
    assert.ok(tailTitle, `尾组标题必须描述位置+数量：${JSON.stringify(groupTitles())}`);
    assert.equal(tailTitle, "后面还有 4 项");
    for (const title of groupTitles()) {
      assert.ok(!title.includes("待处理"), `折叠标题不得恢复「待处理 N 项」：${title}`);
    }
  });

  check("渲染：折叠态只有组头与窗口行（第 5–8 项不可见）", () => {
    const texts = itemTexts();
    assert.equal(texts.length, 3, "折叠态可见项 = 当前 + 向后两项");
    assert.ok(!texts.some((text) => text.includes("八")), "尾组项在折叠态不可见");
  });

  // 展开两组（done + tail），八项原序可达。
  const toggles = [...host.querySelectorAll(".todobar__group-toggle")] as HTMLButtonElement[];
  await act(async () => {
    for (const toggle of toggles) toggle.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
  });

  check("渲染：展开后八项原序可达（验收第 3 行展开可达性）", () => {
    const texts = itemTexts();
    assert.equal(texts.length, 8);
    assert.deepEqual(texts, acceptance8.map((todo) => todo.content), "展开后按原始顺序出现全部八项");
  });

  check("渲染：展开后子项真实状态可见（归档/放弃/待处理各有状态面）", () => {
    const items = [...host.querySelectorAll(".todobar__item")];
    const classOf = (content: string) =>
      items.find((n) => (n.querySelector(".todobar__text")?.textContent ?? "").includes(content))?.className ?? "";
    assert.ok(classOf("六 归档").includes("todobar__item--archived"), classOf("六 归档"));
    assert.ok(classOf("七 放弃").includes("todobar__item--abandoned"), classOf("七 放弃"));
    assert.ok(classOf("八 待处理").includes("todobar__item--pending"), classOf("八 待处理"));
    assert.ok(classOf("二 进行中").includes("todobar__item--in_progress"), classOf("二 进行中"));
  });

  check("渲染：组开关是可聚焦按钮且 aria-expanded 可见（键盘可达）", () => {
    const toggle = toggles[0]!;
    assert.equal(toggle.tagName, "BUTTON");
    assert.equal(toggle.getAttribute("aria-expanded"), "true");
  });

  const promptBatch: Todo[] = [
    { content: "完成", status: "completed" },
    { content: "等外部", status: "pending" },
    { content: "确认范围", status: "in_progress" },
    { content: "之后", status: "pending" },
    { content: "仍在做", status: "in_progress" },
  ];
  const renderBatch = async (batch: Todo[], pendingPrompt: boolean) => {
    await act(async () => {
      root.render(React.createElement(LocaleProvider, null, React.createElement(TodoPanel, {
        key: "tl2447", stateKey: "session:tl2447", todos: batch, running: true,
        pendingPrompt, onDismiss: () => {}, defaultOpen: true,
      })));
    });
  };
  await renderBatch(promptBatch, true);
  check("tl2447 等用户输入只标当前项，其他进行中项排在普通待办前，编号不变", () => {
    assert.ok(host.querySelector(".todobar__list > :first-child.todobar__item--waiting"));
    assert.equal(host.querySelectorAll(".todobar__item--waiting").length, 1);
    assert.deepEqual(itemTexts().slice(0, 3), ["确认范围", "仍在做", "之后"]);
    assert.equal(host.querySelector(".todobar__code")?.textContent, "T3");
    assert.equal(promptBatch[0]!.content, "完成");
  });
  await renderBatch(promptBatch, false);
  check("tl2447 应答后不保留等待提示", () => {
    assert.equal(host.querySelectorAll(".todobar__item--waiting").length, 0);
    assert.equal(host.querySelectorAll(".todobar__item--in_progress").length, 2);
  });
  const deepPrompt: Todo[] = [
    ...subtreeTail.slice(0, 5).map((item) => ({ ...item, status: "pending" })),
    { content: "普通兄弟", status: "pending", parent_id: "m1" },
    { ...subtreeTail[5]!, status: "in_progress" },
  ];
  await renderBatch(deepPrompt, true);
  check("tl2447 深层待批保留祖先，排在普通兄弟前", () => {
    assert.ok(host.querySelector(".todobar__item--waiting")?.textContent?.includes("尾叶"));
    assert.deepEqual(itemTexts().slice(0, 4).map((text) => text.split(" ").pop()), ["尾根", "尾中", "尾叶", "普通兄弟"]);
  });
  const parentCaret = host.querySelector<HTMLButtonElement>(".todobar__caret")!;
  await act(async () => { parentCaret.click(); });
  check("tl2447 收起父节点时保留待批项整条上级路径", () => {
    assert.deepEqual(itemTexts().slice(0, 3).map((text) => text.split(" ").pop()), ["尾根", "尾中", "尾叶"]);
    assert.ok(!itemTexts().some((text) => text.includes("普通兄弟")));
  });
  await act(async () => { parentCaret.click(); });
  const expandTail = host.querySelector<HTMLButtonElement>(".todobar__group-toggle");
  await act(async () => { expandTail?.click(); });
  check("tl2447 每条步骤只出现一次", () => {
    assert.equal(itemTexts().filter((text) => text.includes("尾叶")).length, 1);
    assert.equal(itemTexts().length, deepPrompt.length);
  });

  // ── 历史呈现：右 dock 的已封存记录（TodoTree 复用同一树单元） ─────────────
  const sealHost = document.createElement("div");
  document.body.appendChild(sealHost);
  const sealRoot = createRoot(sealHost);
  const zhT = tFor("zh");
  await act(async () => {
    sealRoot.render(React.createElement(LocaleProvider, null, React.createElement(TodoDockEmptyState, {
      t: zhT,
      canonicalTodos: acceptance8 as never,
    })));
  });
  check("历史呈现：封存记录展开后与实时同一树单元、同一组标题", () => {
    const toggle = sealHost.querySelector("[data-todo-sealed-toggle]") as HTMLButtonElement | null;
    assert.ok(toggle, "封存记录有展开钮");
    const sealedTitles = () => [...sealHost.querySelectorAll(".todobar__group-toggle")].map((b) => (b.textContent ?? "").replace(/^[▸▾]\s*/, ""));
    const sealedTexts = () => [...sealHost.querySelectorAll(".todobar__text")].map((n) => (n.textContent ?? "").replace(/^T[\d.]+\s*/, ""));
    assert.equal(sealedTitles().length, 0, "默认折叠（记录形态）");
    act(() => { toggle!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    const titles = sealedTitles();
    assert.ok(titles.some((title) => title.includes("后面还有 4 项")), `封存记录组标题与实时一致：${JSON.stringify(titles)}`);
    assert.ok(!titles.some((title) => title.includes("待处理")), "封存记录同样不恢复「待处理 N 项」");
    assert.deepEqual(sealedTexts(), acceptance8.slice(1, 4).map((todo) => todo.content),
      "封存记录的焦点窗（当前 + 向后两项）与实时面一致，尾组仍收起");
  });

  // ── 子树批次：标题带组数 ──────────────────────────────────────────────────
  const subHost = document.createElement("div");
  document.body.appendChild(subHost);
  const subRoot = createRoot(subHost);
  await act(async () => {
    subRoot.render(React.createElement(LocaleProvider, null, React.createElement(TodoTree, {
      stateKey: "session:tl2434 子树",
      todos: subtreeTail as never,
      running: false,
      pendingPrompt: false,
      currentRef: { current: null },
    })));
  });
  check("子树批次：尾组标题标明组数（后面还有 2 项 · 1 组）", () => {
    const titles = [...subHost.querySelectorAll(".todobar__group-toggle")].map((b) => (b.textContent ?? "").replace(/^[▸▾]\s*/, ""));
    assert.ok(titles.some((title) => title === "后面还有 2 项 · 1 组"), `子树组标题需含组数：${JSON.stringify(titles)}`);
  });

  // ── 空列表：面板不渲染任何内容 ────────────────────────────────────────────
  const emptyHost = document.createElement("div");
  document.body.appendChild(emptyHost);
  const emptyRoot = createRoot(emptyHost);
  await act(async () => {
    emptyRoot.render(React.createElement(LocaleProvider, null, React.createElement(TodoPanel, {
      stateKey: "session:tl2434 空",
      todos: [],
      running: false,
      pendingPrompt: false,
      onDismiss: () => {},
      defaultOpen: true,
    })));
  });
  check("空列表：面板渲染为空（无任何行或组）", () => {
    assert.equal(emptyHost.querySelectorAll(".todobar__item, .todobar__group").length, 0);
    assert.equal(emptyHost.querySelector(".prompt-shelf__badge"), null);
  });

  await act(async () => {
    root.unmount();
    sealRoot.unmount();
    subRoot.unmount();
    emptyRoot.unmount();
  });
}

if (failed > 0) {
  process.stdout.write(`\n${failed} failed, ${passed} passed\n`);
  process.exit(1);
}
process.stdout.write(`\n  PASS  tl2434 todo progress and fold suite (${passed} assertions)\n`);
