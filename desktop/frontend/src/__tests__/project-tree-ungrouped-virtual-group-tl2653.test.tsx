// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/project-tree-ungrouped-virtual-group-tl2653.test.tsx
//
// tl2653 —— RX desktop「未分组」虚拟分组（对照 GC 端 SessionOrganizationProjection
// 的 UngroupedHeader 形态：分组头+计数、收起只藏 children、排在全部普通组之前）。
// 破坏即红：
//   P1 分组头+计数钉 —— 有自定义分组且存在未入组会话时，「未分组」区头必须
//      渲染（title+count+chevron），且位于全部普通组之前；缺失即红。
//   P2 隔离钉 —— 有自定义分组的会话不受影响：分组行照常渲染（标题/计数徽标
//      不变），成员绝不并入未分组区，既有 .project-tree__group 查询不被区头
//      干扰。
//   P3 不落库 —— __ungrouped__ 保留键永不进入花名册：挂载/折叠/展开全程对
//      SaveSessionGroups 零调用；组件源码不触及任何花名册突变助手。
//   P4 平铺回退 —— 分区无自定义分组时不渲染区头（不伪造层级，GC 同款）；
//      全会话已入组时区头同样不出现。
//   P5 折叠持久 —— 收起只藏 children（头与计数保留），折叠键
//      `project|<root>|__ungrouped__` 持久化并在重挂载后读回。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { StrictMode } from "react";
import { act } from "react";
import type { ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { ProjectTreeGroupRows, useProjectTreeOrganization } from "../components/ProjectTreeOrganization";
import { SESSION_GROUP_UNGROUPED_KEY } from "../components/ProjectTreeUngroupedGroup";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import type { Translator } from "../lib/i18n";
import type { ProjectNode, ProjectTreeOrganizationBindings, SessionGroup } from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else {
    failed += 1;
    process.exitCode = 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

console.log("\nproject tree ungrouped virtual group (tl2653)");

// ── 保留键与文案（对照 GC 端 SESSION_ORG_UNGROUPED_KEY 形态） ────────────────
eq(SESSION_GROUP_UNGROUPED_KEY, "__ungrouped__", "the reserved ungrouped key matches the GC-side spelling");
eq(en["projectTree.ungroupedGroup"], "Ungrouped", "en locale carries the ungrouped group title");
eq(zh["projectTree.ungroupedGroup"], "未分组", "zh locale carries the ungrouped group title");
eq(zhTW["projectTree.ungroupedGroup"], "未分組", "zh-TW locale carries the ungrouped group title");

// ── source guards：虚拟分组不落库 + 平铺回退闸 + 渲染期形态 ─────────────────
{
  const thisFile = fileURLToPath(import.meta.url);
  const dir = resolve(dirname(thisFile));
  const sectionSource = readFileSync(resolve(dir, "../components/ProjectTreeUngroupedGroup.tsx"), "utf8");
  const orgSource = readFileSync(resolve(dir, "../components/ProjectTreeOrganization.tsx"), "utf8");
  const cssSource = readFileSync(resolve(dir, "../styles.css"), "utf8");
  ok(sectionSource.includes('export const SESSION_GROUP_UNGROUPED_KEY = "__ungrouped__"'),
    "the reserved key is exported from the virtual-group component");
  ok(sectionSource.includes("groups.length === 0 || ungrouped.length === 0"),
    "the flat fallback gate keeps the no-group rendering byte-identical (GC 不伪造层级口径)");
  ok(sectionSource.includes("!collapsed && ungrouped.map") && sectionSource.includes('aria-expanded={!collapsed}'),
    "collapse hides only the children — header and count survive (GC 同款)");
  ok(!/mutateGroups|dropGroup|moveTopicInRoster|SaveSessionGroups|dropTopicInto/.test(sectionSource),
    "the virtual-group component never touches the roster mutation paths (P3 源级钉)");
  ok(orgSource.includes("<ProjectTreeUngroupedSection") && !orgSource.includes("groupedIDs"),
    "ProjectTreeGroupRows renders the ungrouped section (the inline filter moved out)");
  // 形态适配（20270101 汇入合一）：ungrouped-main 在前、group-main 保持块尾
  // （tl2020/tl1199 按 `.project-tree__group-main {` 字面定位规则体），两选择器
  // 共用同一声明块的语义不变。
  ok(cssSource.includes(".project-tree__ungrouped-main,\n.project-tree__group-main {"),
    "the ungrouped header reuses the session-group header visual baseline");
  ok(cssSource.includes(".project-tree__ungrouped-main + .project-tree__group"),
    "the ungrouped header keeps the 2px session-domain breathing room");
}

// ── render harness（与 project-tree-group-count 同一挂载形态） ───────────────
function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.MouseEvent = dom.window.MouseEvent as unknown as typeof MouseEvent;
  globalThis.PointerEvent = dom.window.MouseEvent as unknown as typeof PointerEvent;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: false,
      media: "(prefers-reduced-motion: reduce)",
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

const t = ((key: string) => key) as unknown as Translator;

const folder: ProjectNode = {
  key: "project-/repo",
  kind: "project",
  label: "Repo",
  root: "/repo",
  children: [],
};

const topic = (id: string): ProjectNode => ({ key: id, kind: "topic", label: id, topicId: id, children: [] });

function harnessFor() {
  const saves: SessionGroup[][] = [];
  const bindings: ProjectTreeOrganizationBindings = {
    ReorderTopics: async () => {},
    ListProjectGroups: async () => [{ id: "A", title: "A", topicIds: ["a", "b"] }],
    SaveSessionGroups: async (_scope, _root, groups) => { saves.push(groups); },
  };
  // 组内成员行与未分组行走同一个 renderNode；用带标记的行元素区分落点：
  // 未分组行是 #root 的直接子（区头同级），组内行挂在 .project-tree__group-children 里。
  const renderNode = (node: ProjectNode): ReactNode => <div key={node.topicId ?? node.key} data-tl2653-row={node.topicId ?? node.key} />;
  return { saves, bindings, renderNode };
}

function GroupHarness({ bindings, children, renderNode }: {
  bindings: ProjectTreeOrganizationBindings;
  children: ProjectNode[];
  renderNode: (node: ProjectNode, depth: number, section: "pinned" | "projects", visible: boolean) => ReactNode;
}) {
  const organization = useProjectTreeOrganization({
    tree: [folder],
    refresh: async () => {},
    organizationRevision: 0,
    bindings,
  });
  return <ProjectTreeGroupRows
    folder={folder}
    children={children}
    depth={1}
    section="pinned"
    visible
    organization={organization}
    renderNode={renderNode}
    t={t}
  />;
}

async function mount(bindings: ProjectTreeOrganizationBindings, children: ProjectNode[], renderNode: (node: ProjectNode, depth: number, section: "pinned" | "projects", visible: boolean) => ReactNode) {
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <StrictMode>
        <GroupHarness bindings={bindings} children={children} renderNode={renderNode} />
      </StrictMode>,
    );
    await new Promise((r) => setTimeout(r, 0));
  });
  return root;
}

const ungroupedHeader = () => document.querySelector(".project-tree__ungrouped-main");
const groupRow = () => document.querySelector(".project-tree__group");
const topLevelRowIDs = () =>
  Array.from(document.querySelectorAll("#root > [data-tl2653-row]"), (el) => el.getAttribute("data-tl2653-row"));
const groupMemberRowIDs = () =>
  Array.from(document.querySelectorAll(".project-tree__group-children [data-tl2653-row]"), (el) => el.getAttribute("data-tl2653-row"));

// ── P1 分组头+计数钉 + P2 隔离钉 ────────────────────────────────────────────
{
  const dom = installDom();
  const harness = harnessFor();
  const children = [topic("a"), topic("b"), topic("u1"), topic("u2"), topic("u3")];
  const root = await mount(harness.bindings, children, harness.renderNode);

  const header = ungroupedHeader();
  ok(header !== null, "P1: the ungrouped section header renders when custom groups exist");
  eq(header?.querySelector(".project-tree__group-title")?.textContent ?? null, "projectTree.ungroupedGroup",
    "P1: the header title is the localized 未分组 label");
  eq(header?.querySelector(".project-tree__group-count")?.textContent ?? null, "3",
    "P1: the header count shows the real number of ungrouped sessions");
  eq(header?.querySelector(".project-tree__group-chevron")?.textContent ?? null, "▾",
    "P1: the header chevron starts expanded");
  eq(header?.getAttribute("aria-expanded"), "true", "P1: aria-expanded tracks the expanded state");
  eq((header as HTMLElement | null)?.style.paddingLeft ?? null, "8px",
    "P1: the header sits on the session-group header column (8px at folder depth 0)");
  ok(header !== null && groupRow() !== null &&
    Boolean(header!.compareDocumentPosition(groupRow()!) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING),
    "P1: the ungrouped section renders before every custom group (GC 口径)");

  eq(JSON.stringify(topLevelRowIDs()), JSON.stringify(["u1", "u2", "u3"]),
    "P1/P2: exactly the ungrouped sessions render as top-level rows, in order");
  eq(JSON.stringify(groupMemberRowIDs()), JSON.stringify(["a", "b"]),
    "P2: the grouped members render inside their group, not in the ungrouped section");
  const row = groupRow();
  eq(row?.querySelector(".project-tree__group-main")?.getAttribute("title") ?? null, "A",
    "P2: the custom group row still resolves first under .project-tree__group");
  eq(row?.querySelector(".project-tree__group-count")?.textContent ?? null, "2",
    "P2: the custom group count badge is untouched (2 members)");

  eq(harness.saves.length, 0, "P3: mounting writes nothing to the roster");

  // P5 collapse: rows hide, header + count stay, persistence lands.
  await act(async () => { (ungroupedHeader() as HTMLElement).click(); await new Promise((r) => setTimeout(r, 0)); });
  eq(topLevelRowIDs().length, 0, "P5: collapsing unmounts the ungrouped rows");
  ok(ungroupedHeader()?.className.includes("project-tree__ungrouped-main--collapsed"),
    "P5: the collapsed modifier paints on the header row");
  eq(ungroupedHeader()?.querySelector(".project-tree__group-chevron")?.textContent ?? null, "▸",
    "P5: the chevron flips to ▸");
  eq(ungroupedHeader()?.getAttribute("aria-expanded"), "false", "P5: aria-expanded follows the collapse");
  eq(ungroupedHeader()?.querySelector(".project-tree__group-count")?.textContent ?? null, "3",
    "P5: the count survives the collapse (头与计数保留)");
  let persisted: string[] = [];
  try { persisted = JSON.parse(dom.window.localStorage.getItem("projectTree:sessionGroupCollapsed") ?? "[]") as string[]; } catch { /* unreadable */ }
  ok(persisted.includes(`project|/repo|${SESSION_GROUP_UNGROUPED_KEY}`),
    "P5: the collapse key persists under the session-group collapse channel");
  eq(harness.saves.length, 0, "P3: collapsing writes nothing to the roster");

  // P5 remount reads the persisted collapse back.
  await act(async () => root.unmount());
  const root2 = await mount(harness.bindings, children, harness.renderNode);
  eq(topLevelRowIDs().length, 0, "P5: a remount restores the persisted collapsed state (rows stay hidden)");
  eq(ungroupedHeader()?.querySelector(".project-tree__group-count")?.textContent ?? null, "3",
    "P5: the remounted header still shows the count");

  // Expand again: rows return, roster still untouched.
  await act(async () => { (ungroupedHeader() as HTMLElement).click(); await new Promise((r) => setTimeout(r, 0)); });
  eq(JSON.stringify(topLevelRowIDs()), JSON.stringify(["u1", "u2", "u3"]),
    "P5: re-expanding renders the ungrouped rows again");
  eq(harness.saves.length, 0, "P3: expanding writes nothing to the roster");

  await act(async () => root2.unmount());
  dom.window.close();
}

// ── P4 平铺回退：无自定义分组 → 无区头（旧行为逐字节保留） ───────────────────
{
  const dom = installDom();
  const saves: SessionGroup[][] = [];
  const bindings: ProjectTreeOrganizationBindings = {
    ReorderTopics: async () => {},
    ListProjectGroups: async () => [],
    SaveSessionGroups: async (_scope, _root, groups) => { saves.push(groups); },
  };
  const renderNode = (node: ProjectNode): ReactNode => <div key={node.topicId ?? node.key} data-tl2653-row={node.topicId ?? node.key} />;
  const root = await mount(bindings, [topic("u1"), topic("u2")], renderNode);
  ok(ungroupedHeader() === null, "P4: no ungrouped header renders when the partition has no groups");
  eq(JSON.stringify(topLevelRowIDs()), JSON.stringify(["u1", "u2"]), "P4: the flat fallback keeps rendering every session");
  eq(saves.length, 0, "P3: the flat fallback writes nothing to the roster");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── P4 全会话已入组 → 区头不出现 ────────────────────────────────────────────
{
  const dom = installDom();
  const harness = harnessFor();
  const root = await mount(harness.bindings, [topic("a"), topic("b")], harness.renderNode);
  ok(ungroupedHeader() === null, "P4: no ungrouped header renders when every session is grouped");
  eq(topLevelRowIDs().length, 0, "P4: grouped members never render as ungrouped rows");
  eq(JSON.stringify(groupMemberRowIDs()), JSON.stringify(["a", "b"]), "P4: the group keeps rendering its own members");
  await act(async () => root.unmount());
  dom.window.close();
}

ok(passed >= 26, `expected at least 26 checks, got ${passed}`);
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
