// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2409a-group-gesture-drop.test.tsx
//
// tl2409 批 A（R2/A14/B7）：会话分组指针手势松手三分——
//   ① 输入框落点（[data-object-ref-drop-zone] 祖先）→ 只复制（onObjectRefDrop
//      通知 Composer），树零变化；「按住甲组、先经过乙组、再松手到输入框」
//      不再把甲组移入乙组；
//   ② pointercancel → 清理，不提交上次悬停目标；
//   ③ 树内释放 → 按既有规则移动（排序/嵌套语义不变，A16）；
//   ④ 树外其他元素释放 → 取消，不提交上次悬停目标。
// 拖入 Composer 侧（注册/占位符）见 tl2409a-object-ref-compose；事件总线解
// 耦，本套件用独立落点元素收 payload，不需要真实 Composer。

import { JSDOM } from "jsdom";
import type { Root } from "react-dom/client";
import type { Translator } from "../lib/i18n";
import type { ProjectNode, ProjectTreeOrganizationBindings, SessionGroup } from "../lib/types";
import { OBJECT_REF_DROP_EVENT, type ObjectRefDragPayload } from "../lib/objectRefDrag";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string, detail = "") {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}${detail ? `: ${detail}` : ""}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  const same = JSON.stringify(actual) === JSON.stringify(expected);
  ok(same, label, same ? "" : `expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div><div id="composer-stub" data-object-ref-drop-zone="true"></div></body></html>', {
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
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.PointerEvent = dom.window.MouseEvent as unknown as typeof PointerEvent;
globalThis.localStorage = dom.window.localStorage;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
Object.defineProperty(window, "matchMedia", {
  configurable: true,
  value: () => ({
    matches: false, media: "", onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {},
    dispatchEvent: () => false,
  }),
});

// React 必须在 jsdom 全局之后加载（canUseDOM 在模块加载时定格）。
const { StrictMode, act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { ProjectTreeGroupRows, useProjectTreeOrganization } = await import("../components/ProjectTreeOrganization");

const t = ((key: string) => key) as unknown as Translator;

const folder: ProjectNode = { key: "project-/repo", kind: "project", label: "Repo", root: "/repo", children: [] };

interface Saved { payloads: SessionGroup[][] }

function casBindings(initial: SessionGroup[], saved: Saved): ProjectTreeOrganizationBindings {
  let groups = initial.map((g) => ({ ...g }));
  let revision = 1;
  return {
    ReorderTopics: async () => {},
    ListProjectGroups: async () => groups.map((g) => ({ ...g })),
    SaveSessionGroups: async () => {},
    GetProjectGroups: async () => ({ groups: groups.map((g) => ({ ...g })), revision, applied: true }),
    SaveSessionGroupsVersioned: async (_scope, _root, expected, next) => {
      if (expected !== revision) return { groups: groups.map((g) => ({ ...g })), revision, applied: false };
      groups = next.map((g) => ({ ...g }));
      revision += 1;
      saved.payloads.push(next.map((g) => ({ ...g })));
      return { groups: groups.map((g) => ({ ...g })), revision, applied: true };
    },
  };
}

function Harness({ bindings }: { bindings: ProjectTreeOrganizationBindings }) {
  const organization = useProjectTreeOrganization({
    tree: [folder],
    refresh: async () => {},
    organizationRevision: 0,
    bindings,
  });
  return <ProjectTreeGroupRows
    folder={folder}
    children={[]}
    depth={1}
    section="pinned"
    visible
    organization={organization}
    renderNode={() => null}
    t={t}
  />;
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

let activeRoot: Root | null = null;
async function mount(bindings: ProjectTreeOrganizationBindings) {
  if (activeRoot) await act(async () => activeRoot!.unmount());
  window.localStorage.clear();
  const root = createRoot(document.getElementById("root")!);
  activeRoot = root;
  await act(async () => {
    root.render(<StrictMode><Harness bindings={bindings} /></StrictMode>);
    await flush();
  });
  return root;
}

function headers(): HTMLElement[] {
  return [...document.querySelectorAll(".project-tree__group-main")].filter(
    (el): el is HTMLElement => el instanceof HTMLElement,
  );
}

function handleOf(index: number): HTMLElement {
  const handle = document.querySelectorAll(".project-tree__group")[index]?.querySelector(".project-tree__group-drag");
  if (!(handle instanceof HTMLElement)) throw new Error(`missing drag handle for group row ${index}`);
  return handle;
}

async function pressHandle(index: number) {
  await act(async () => { handleOf(index).dispatchEvent(new window.MouseEvent("pointerdown", { bubbles: true, button: 0 })); await flush(); });
}

async function hoverHeader(index: number, clientY: number) {
  const target = headers()[index]!;
  target.getBoundingClientRect = () => ({ top: 0, left: 0, right: 400, bottom: 90, width: 400, height: 90, x: 0, y: 0, toJSON: () => ({}) });
  await act(async () => { target.dispatchEvent(new window.MouseEvent("pointerover", { bubbles: true, clientY })); await flush(); });
}

// 释放点派发在指定元素上（真实指针语义：event.target = 释放点元素）。
async function releaseOn(el: Element, kind: "pointerup" | "pointercancel" = "pointerup") {
  await act(async () => {
    el.dispatchEvent(new window.MouseEvent(kind, { bubbles: true, cancelable: kind === "pointercancel" }));
    await flush();
  });
}

function composerStub(): HTMLElement {
  const el = document.getElementById("composer-stub");
  if (!(el instanceof HTMLElement)) throw new Error("composer stub missing");
  return el;
}

function recordedDrops(): ObjectRefDragPayload[] {
  return (globalThis as { __tl2409aDrops?: ObjectRefDragPayload[] }).__tl2409aDrops ?? [];
}

function watchDrops(): void {
  (globalThis as { __tl2409aDrops?: ObjectRefDragPayload[] }).__tl2409aDrops = [];
  window.addEventListener(OBJECT_REF_DROP_EVENT, (event) => {
    const detail = (event as CustomEvent<{ payload: ObjectRefDragPayload }>).detail;
    (globalThis as { __tl2409aDrops?: ObjectRefDragPayload[] }).__tl2409aDrops?.push(detail.payload);
  });
}

function rosterOrder(): string[] {
  return headers().map((header) => header.getAttribute("title") ?? "");
}

console.log("\ntl2409a R2/A14 分组手势松手三分");

{
  watchDrops();
  const saved: Saved = { payloads: [] };
  await mount(casBindings([
    { id: "g-a", title: "甲组", topicIds: [] },
    { id: "g-b", title: "乙组", topicIds: [] },
  ], saved));

  // ① 按住甲组 → 先经过乙组（悬停记录 to=乙）→ 松手到输入框 → 只复制，树不变。
  await pressHandle(0);
  await hoverHeader(1, 45);
  await releaseOn(composerStub());
  eq(saved.payloads.length, 0, "A14：越组后松手输入框 → 树零变化（甲组未移入乙组）");
  const drops = recordedDrops();
  eq(drops.length, 1, "R2：输入框落点通知一次");
  ok(drops[0]?.kind === "topicGroup" && drops[0]?.id === "g-a" && drops[0]?.title === "甲组", "R1：payload=甲组身份", JSON.stringify(drops[0]));
  ok(drops[0]?.projectName === "Repo" && drops[0]?.projectRoot === "/repo", "R1：所属项目名与根路径随载荷", JSON.stringify(drops[0]));
  eq(rosterOrder(), ["甲组", "乙组"], "A14：树顺序不变");

  // ② pointercancel：按住甲组 → 越过乙组 → cancel → 不提交上次悬停目标。
  await pressHandle(0);
  await hoverHeader(1, 45);
  await releaseOn(headers()[0]!, "pointercancel");
  eq(saved.payloads.length, 0, "B7：pointercancel 不提交上次悬停目标");
  eq(recordedDrops().length, 1, "B7：pointercancel 不走复制分支");
  eq(rosterOrder(), ["甲组", "乙组"], "B7：树不变");

  // ③ 树内释放：甲组中带悬停乙组（入组）→ 松手在乙组 header 上 → 照常移动。
  await pressHandle(0);
  await hoverHeader(1, 45);
  await releaseOn(headers()[1]!);
  eq(saved.payloads.length, 1, "A16：树内释放按既有规则移动（入组=入组尾）");
  eq(saved.payloads[0]?.map((group) => group.id), ["g-b", "g-a"], "A16：甲组成为乙组成员（入组尾）");

  // ④ 树外其他元素释放：按住（现次序）乙组[即 g-a] → 越过首组 → 松手在树外 body → 取消不提交。
  await pressHandle(1);
  await hoverHeader(0, 45);
  await releaseOn(document.body);
  eq(saved.payloads.length, 1, "R2：树外释放=取消，不提交上次悬停目标");

  await act(async () => activeRoot?.unmount());
  dom.window.close();
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
