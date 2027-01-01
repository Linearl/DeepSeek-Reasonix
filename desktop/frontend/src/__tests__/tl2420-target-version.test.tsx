// tl2420 — 目标版本列/下拉/筛选全链 DOM 断言（R1-R8：表头列与 colSpan=9、
// 行内显示包167/未排期—、下拉三态与 released 置灰、saveTask 落库 168/清空 0、
// 筛选 -1/168、旧库 versions 空数组降级——验收 3 面板侧）。

import { createRoot } from "react-dom/client";
import { act } from "react";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", {
  url: "http://localhost/",
  pretendToBeVisual: true,
});
globalThis.document = dom.window.document as unknown as Document;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
// navigator 是 Node/undici 只读 getter——jsdom 实例经 window 透传即可，不覆盖。
try { Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true }); } catch { /* 只读环境降级：组件不触达 navigator */ }
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

import { LocaleProvider } from "../lib/i18n";
import type { TasklistQueryResult, TasklistVersion, TasklistWriteProbe } from "../lib/bridge";
const { TasklistPanel } = await import("../components/TasklistPanel");
type TasklistPanelBindings = import("../components/TasklistPanel").TasklistPanelBindings;

const PASS: string[] = [];
const FAIL: string[] = [];
function ok(name: string, cond: boolean, detail = "") {
  if (cond) {
    PASS.push(name);
    console.log("  PASS ", name);
  } else {
    FAIL.push(name);
    console.log("  FAIL ", name, detail);
  }
}

function fixtureProbe(): TasklistWriteProbe {
  return { available: true, reason: "", python: "python", scriptPath: "tl.py" };
}

const VERSIONS: TasklistVersion[] = [
  { pack: 168, version: "", releaseDate: "", status: "planned", note: "开发中" },
  { pack: 167, version: "1.38.3-20261222-2020", releaseDate: "2026-12-22", status: "released", note: "已出包" },
];

const mkRow = (num: number, targetPack = 0) => ({
  num, title: `任务${num}`, status: "pending" as const, priority: "P2",
  domain: "测试", createdAt: "2026-12-20", doneAt: "", leftover: "",
  blockReason: "", groupTag: "", note: "", targetPack,
});

async function renderWith(
  rows: ReturnType<typeof mkRow>[],
  versions: TasklistVersion[],
  hooks: {
    saves: { num: number; targetPack?: number; baseHash: string }[];
    queries: { targetPack?: number }[];
  },
) {
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const bindings: TasklistPanelBindings = {
    getOverview: () => Promise.resolve({
      path: "D:/fixture/tasklist.db", total: rows.length, pending: rows.length, done: 0, cancelled: 0,
      byStatus: [], byDomain: [], byPriority: [], openByDomain: [], openByPriority: [],
      generatedAt: "2026-12-20T09:00:00+08:00", cached: false,
    }),
    queryTasks: (_path, filters) => {
      hooks.queries.push({ targetPack: filters.targetPack });
      const res: TasklistQueryResult = {
        path: "D:/fixture/tasklist.db", rows: rows.map((r) => ({ ...r })),
        total: rows.length, limited: false, elapsedMs: 1,
      };
      return Promise.resolve(res);
    },
    settings: (() => Promise.resolve({ tasklistDbPath: "" })) as unknown as TasklistPanelBindings["settings"],
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: (_path, num) => Promise.resolve({
      num, title: `任务${num}`, status: "pending", priority: "P2", domain: "测试",
      createdAt: "2026-12-20", doneAt: "", leftover: "", blockReason: "", commitRef: "",
      body: "", groupTag: "", targetPack: rows.find((r) => r.num === num)?.targetPack ?? 0,
      hash: "c".repeat(64), timeline: [],
    }),
    saveTask: (req) => {
      hooks.saves.push({ num: req.num, targetPack: req.targetPack, baseHash: req.baseHash });
      return Promise.resolve({ ok: true, conflict: false, error: "", output: "updated", num: req.num });
    },
    addTask: () => Promise.resolve({ ok: true, error: "", output: "created", num: 9999 }),
    probeWrite: () => Promise.resolve(fixtureProbe()),
    listVersions: () => Promise.resolve({ path: "D:/fixture/tasklist.db", hasTable: versions.length > 0, versions }),
  };
  await act(async () => {
    root.render(<LocaleProvider><TasklistPanel open onClose={() => {}} bindings={bindings} /></LocaleProvider>);
  });
  // 切到任务列表 tab（面板默认总览）。
  const listTab = document.querySelector("[data-testid='tl-tab-list']") as HTMLButtonElement | null;
  if (listTab) {
    await act(async () => { listTab.click(); });
  }
  return root;
}

async function main() {
  try {
    // ── R1–R7：新库形态 ──
    {
      const rootEl = document.getElementById("root")!;
      const root = createRoot(rootEl);
      const saves: { num: number; targetPack?: number; baseHash: string }[] = [];
      const queries: { targetPack?: number }[] = [];
      // renderWith 已含切 tab，直接用。
      root.unmount();
      dom.window.document.body.innerHTML = "<div id='root'></div>";

      const root2 = await renderWith([mkRow(601, 167), mkRow(602, 0)], VERSIONS, { saves, queries });

      // R1 表头列 + colSpan=9
      const ths = [...document.querySelectorAll("thead th")].map((th) => th.textContent ?? "");
      ok("R1a 表头含「目标版本」列", ths.some((x) => x.includes("目标版本") || x.includes("Target version")), JSON.stringify(ths));
      const spacers = [...document.querySelectorAll("td[colspan]")];
      ok("R1b 虚拟 spacer colSpan=9", spacers.length === 0 || [...spacers].every((s) => s.getAttribute("colspan") === "9"),
        spacers.map((s) => s.getAttribute("colspan")).join(","));

      // R2 行内显示
      const c601 = document.querySelector("[data-testid='tl-cell-target-601']");
      const c602 = document.querySelector("[data-testid='tl-cell-target-602']");
      ok("R2a 601 显示「包167」", /包167|Pack 167/.test(c601?.textContent ?? ""), c601?.textContent ?? "null");
      ok("R2b 602 未排期显示「—」", (c602?.textContent ?? "").trim() === "—", c602?.textContent ?? "null");

      // R3 点 602 单元格弹下拉（602 未排期可改 168）
      await act(async () => { (c602 as HTMLElement).click(); });
      const menu168 = document.querySelector("[data-testid='tl-cell-menu-target-168']");
      const menu167 = document.querySelector("[data-testid='tl-cell-menu-target-167']");
      const menuClear = document.querySelector("[data-testid='tl-cell-menu-target-clear']");
      ok("R3 下拉含包168/包167/未排期三态项", Boolean(menu168 && menu167 && menuClear));

      // R4 released（167）置灰
      const WBtn = dom.window.HTMLButtonElement;
      ok("R4 released 包167 置灰", menu167 instanceof WBtn && (menu167 as HTMLButtonElement).disabled,
        String(menu167 instanceof WBtn ? (menu167 as HTMLButtonElement).disabled : "not-button"));

      // R5 点包168 → saveTask targetPack=168
      await act(async () => { (menu168 as HTMLElement).click(); });
      const s5 = saves[saves.length - 1];
      ok("R5 选择包168 落库（targetPack=168 且 hash 随行）",
         s5?.num === 602 && s5?.targetPack === 168 && s5?.baseHash === "c".repeat(64),
         JSON.stringify(s5));

      // R6 点未排期 → targetPack=0（清空）
      await act(async () => { (document.querySelector("[data-testid='tl-cell-target-601']") as HTMLElement).click(); });
      const clearBtn = document.querySelector("[data-testid='tl-cell-menu-target-clear']") as HTMLElement;
      await act(async () => { clearBtn.click(); });
      const s6 = saves[saves.length - 1];
      ok("R6 未排期清空落库（targetPack=0）", s6?.num === 601 && s6?.targetPack === 0, JSON.stringify(s6));

      // R7 筛选下拉（tl2654：tl-target-filter 换 SettingsSelect 自定义下拉——
      // 触发器 button + 门控 listbox，选项经点击设置；原生 select 的
      // value 赋值 + change 事件通道随本件退役，同改交互驱动。）
      const filter = document.querySelector("[data-testid='tl-target-filter']") as HTMLButtonElement;
      ok("R7a 筛选下拉存在", Boolean(filter));
      const pickTargetFilter = async (value: string) => {
        await act(async () => {
          filter.click();
          await new Promise((r) => setTimeout(r, 0));
          const option = [...document.querySelectorAll<HTMLElement>(".settings-select-menu__option")]
            .find((o) => o.dataset.value === value);
          if (!option) throw new Error(`missing target filter option ${value}`);
          option.click();
          await new Promise((r) => setTimeout(r, 0));
        });
      };
      await pickTargetFilter("-1");
      ok("R7b 未排期筛选 → queryFilters.targetPack=-1", queries[queries.length - 1]?.targetPack === -1,
         JSON.stringify(queries[queries.length - 1]));
      await pickTargetFilter("168");
      ok("R7c 包168 筛选 → targetPack=168", queries[queries.length - 1]?.targetPack === 168,
         JSON.stringify(queries[queries.length - 1]));

      await act(async () => { root2.unmount(); });
      dom.window.document.body.innerHTML = "<div id='root'></div>";
    }

    // ── R8：旧库形态（versions 空）──
    {
      const saves: { num: number; targetPack?: number; baseHash: string }[] = [];
      const queries: { targetPack?: number }[] = [];
      const root = await renderWith([mkRow(701, 0)], [], { saves, queries });
      const c701 = document.querySelector("[data-testid='tl-cell-target-701']");
      ok("R8a 旧库行内全「—」", (c701?.textContent ?? "").trim() === "—");
      await act(async () => { (c701 as HTMLElement).click(); });
      const menu167 = document.querySelector("[data-testid='tl-cell-menu-target-167']");
      const menuClear = document.querySelector("[data-testid='tl-cell-menu-target-clear']");
      ok("R8b 旧库下拉仅「未排期」项（无包选项）", !menu167 && Boolean(menuClear));
      await act(async () => { root.unmount(); });
    }

    console.log("\n===== tl2420 前端结果：%d PASS / %d FAIL =====", PASS.length, FAIL.length);
    if (FAIL.length) {
      for (const f of FAIL) console.log("  FAIL:", f);
      process.exit(1);
    }
    process.exit(0);
  } catch (err) {
    console.error("harness error:", err);
    process.exit(2);
  }
}

void main();
