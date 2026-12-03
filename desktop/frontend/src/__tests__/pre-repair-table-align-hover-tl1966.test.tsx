// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/pre-repair-table-align-hover-tl1966.test.tsx
//
// tl1966 验收钉（对话版本管理面板表格两修：表头与数据列对齐 + 行 hover 高亮）：
//  ① 对齐根因钉（破坏即红）：pre-repair 表（rc-pretable）的表头与每行是独立
//     grid 容器，对齐只能靠共享模板「全部确定性轨」保证——旧模板
//     `minmax(0, auto) auto`（状态/操作按各自容器内容取宽）让 1fr 名称轨漂移、
//     其后的定宽轨（修改时间/大小）错位（用户红框两列）。本钉解析 styles.css
//     的共享模板，出现 auto/max-content/fit-content/min-content 即红；
//  ② DOM 结构 parity 钉：主表（rc-maintable）表头 th 数 = 数据行 td 数（colSpan
//     行除外）；pre-repair 表头格数 = 每行格数，且逐位类别配对——未来加列漏改
//     任一侧立即红；
//  ③ hover 高亮钉（破坏即红）：主表数据行（.rc-child:hover > td）与 pre-repair
//     行（.rc-pretable__row:hover）的 hover 规则必须存在、用 currentColor 半透明
//     洗底（主题自适应零新色）、不含硬编码色——删规则即红；
//  ④ 三区统一：待处理/已合入共用同一张主表（同一 CSS 面），pre-repair 行与主表
//     数据行 hover 配方一致（同为 currentColor 10% 洗底）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type {
  AppBindings,
  PreRepairBackupView,
  RecoveryChainSet,
  RecoveryCopyGroupView,
} from "../lib/bridge";

const testDir = dirname(fileURLToPath(import.meta.url));
const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8");

const dom = new JSDOM("<!doctype html><html><body></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "en-US" });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
globalThis.HTMLInputElement = dom.window.HTMLInputElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.localStorage = dom.window.localStorage;

const { RecoveryCopiesSection } = await import("../components/RecoveryCopiesSection");
const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
const { ToastProvider } = await import("../lib/toast");

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else failed += 1;
}

async function flush(ms = 0) {
  await act(async () => {
    await new Promise((r) => setTimeout(r, ms));
  });
}

function installDom(): HTMLElement {
  document.getElementById("root")?.remove();
  window.localStorage.clear();
  const root = document.createElement("div");
  root.id = "root";
  document.body.appendChild(root);
  return root;
}

function query<T extends HTMLElement = HTMLElement>(selector: string): T | undefined {
  return document.querySelector<T>(selector) ?? undefined;
}

function queryAll<T extends HTMLElement = HTMLElement>(selector: string): T[] {
  return Array.from(document.querySelectorAll<T>(selector));
}

// ── 样本：一个带副本 + 一个 in-log head 的会话（主表渲染主线/副本/版本三类
//    数据行）+ 两份 pre-repair 备份（pre-repair 表头与数据行）。 ──
const MAIN_GROUP: RecoveryCopyGroupView = {
  mainPath: "/sessions/researcher3.jsonl",
  mainLabel: "researcher3",
  directory: "/sessions",
  mainExists: true,
  mainMessages: 20,
  mainTurns: 5,
  mainBytes: 4096,
  mainModified: "2026-12-01T12:00:00Z",
  copies: [
    {
      path: "/sessions/researcher3-recovery-0123456789abcdef.jsonl",
      label: "researcher3 copy 1",
      bytes: 512,
      modified: "2026-12-01T12:00:00Z",
      messages: 6,
      turns: 2,
      shared: 4,
      unique: 2,
      scanned: true,
    },
  ],
};

const BACKUP_A: PreRepairBackupView = {
  dir: "/sessions/researcher3.pre-repair-20261201T140000",
  transcript: "/sessions/researcher3.pre-repair-20261201T140000/researcher3.jsonl",
  ownerPath: "/sessions/researcher3.jsonl",
  label: "researcher3",
  stamp: "20261201T140000",
  bytes: 102400,
  files: 3,
  modifiedAt: "2026-12-01T14:00:00Z",
};

const BACKUP_B: PreRepairBackupView = {
  dir: "/sessions/researcher3.pre-repair-20261201T150000",
  transcript: "/sessions/researcher3.pre-repair-20261201T150000/researcher3.jsonl",
  ownerPath: "/sessions/researcher3.jsonl",
  spliced: true,
  splicedBy: "auto",
  label: "researcher3",
  stamp: "20261201T150000",
  bytes: 204800,
  files: 3,
  modifiedAt: "2026-12-01T15:00:00Z",
};

function stubBridge(groups: RecoveryCopyGroupView[], backups: PreRepairBackupView[]) {
  const chainSet: RecoveryChainSet = {
    mainPath: MAIN_GROUP.mainPath,
    mainLabel: MAIN_GROUP.mainLabel,
    chains: [
      {
        path: MAIN_GROUP.mainPath,
        headId: "",
        label: "",
        isMain: true,
        selected: true,
        covered: false,
        messageCount: 20,
        turns: 5,
        lastActivity: "2026-12-01T12:00:00Z",
        bytes: 4096,
        preview: "",
        degraded: false,
      },
      {
        path: MAIN_GROUP.copies[0].path,
        headId: "",
        label: "",
        isMain: false,
        selected: false,
        covered: false,
        messageCount: 6,
        turns: 2,
        lastActivity: "2026-12-01T12:00:00Z",
        bytes: 512,
        preview: "",
        degraded: false,
      },
      {
        path: "/sessions/researcher3-inlog-head.jsonl",
        headId: "3f2a1b0c4d5e6f70",
        label: "",
        isMain: false,
        selected: false,
        covered: false,
        messageCount: 18,
        turns: 4,
        lastActivity: "2026-12-01T11:00:00Z",
        bytes: 3800,
        preview: "",
        degraded: false,
      },
    ],
    longestPath: MAIN_GROUP.copies[0].path,
    longestHead: "",
    newestPath: "",
    newestHead: "",
  };
  const base = {
    ListRecoveryCopyGroups: async () => groups,
    ListSessionVersionGroups: async () => [],
    ListRecoveryChains: async () => chainSet,
    ListSessionRepairRecordsFor: async () => [],
    ListPreRepairBackups: async () => backups,
    DeletePreRepairBackup: async () => ({ trashed: true }),
    DeletePreRepairBackups: async (dirs: string[]) => ({
      trashed: dirs.length,
      trashedBytes: 1024,
      staged: 0,
      failed: 0,
      failures: [],
    }),
    MergePreRepairBackup: async () => ({ merged: false, grafted: 0, ownerPath: "", afterMessages: 0 }),
    InspectSessionHealthFor: async (path: string) => ({ path, healthy: true }),
    RepairSessionFor: async (path: string) => ({ path, healthy: true, repaired: false, actions: [] }),
  };
  window.go = {
    main: {
      App: base as unknown as AppBindings,
    },
  } as typeof window.go;
}

async function mountAndOpen() {
  stubBridge([MAIN_GROUP], [BACKUP_A, BACKUP_B]);
  await preloadLocale("en");
  const root = createRoot(installDom());
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ToastProvider>
          <RecoveryCopiesSection />
        </ToastProvider>
      </LocaleProvider>,
    );
  });
  await flush();
  await act(async () => {
    Array.from(document.querySelectorAll<HTMLButtonElement>("button"))
      .find((b) => b.textContent?.includes("Manage session copies"))
      ?.click();
  });
  await flush();
  // 展开待处理组里的会话行（渲染主线/副本/版本子行）
  await act(async () => {
    query<HTMLButtonElement>(".rc-session__toggle")?.click();
  });
  await flush();
  // 展开 pre-repair 分区
  await act(async () => {
    query<HTMLButtonElement>("[data-pre-repair-toggle]")?.click();
  });
  await flush();
  return root;
}

console.log("\ntl1966 versions-panel table alignment + row hover");

// ① 共享列模板确定性钉（破坏即红：auto 弹性轨回归即红）
{
  // 捕获 .rc-pretable__head 与 .rc-pretable__row 共享的那条规则里的模板。
  const ruleMatch = styles.match(
    /\.rc-pretable__head,\s*\.rc-pretable__row\s*\{[^}]*?grid-template-columns:\s*([^;]+);/s,
  );
  ok(Boolean(ruleMatch), "① shared .rc-pretable__head/.rc-pretable__row grid rule exists");
  const template = ruleMatch?.[1]?.trim() ?? "";
  ok(Boolean(template), "① shared grid-template-columns is declared");
  // 括号内的空格不是轨分隔（minmax(0, 1fr) 是一条轨）——先折叠再切分。
  const tracks = template
    .replace(/\(\s*/g, "(")
    .replace(/\s*\)/g, ")")
    .replace(/\s*,\s*/g, ",")
    .split(/\s+/)
    .filter(Boolean);
  ok(
    tracks.length === 6,
    `① template declares exactly 6 tracks (check/name/when/size/state/ops), got ${tracks.length}: "${template}"`,
  );
  const flexibleTrack = tracks.find((t) =>
    /(^|\()auto(\)|$)|max-content|fit-content|min-content/.test(t),
  );
  ok(
    !flexibleTrack,
    `① no content-dependent track in the shared template (破坏即红: old "minmax(0, auto) auto" misalignment), found: ${flexibleTrack ?? "none"}`,
  );
  // 旧坏模板字面回归防线
  ok(
    !/grid-template-columns:\s*26px minmax\(0, 1fr\) 136px 78px minmax\(0, auto\) auto/.test(styles),
    "① the old misaligned template literal is gone (破坏即红 on revert)",
  );
}

// ③ hover 规则钉（破坏即红：删规则即红）
{
  const childHover = styles.match(/\.rc-maintable \.rc-child:hover > td\s*\{[^}]*\}/);
  ok(Boolean(childHover), "③ main-table data-row hover rule (.rc-child:hover > td) exists");
  ok(
    Boolean(childHover?.[0]?.includes("color-mix(in srgb, currentColor")),
    "③ main-table hover uses the theme-adaptive currentColor wash (no new color)",
  );
  const rowHover = styles.match(/\.rc-pretable__row:hover\s*\{[^}]*\}/);
  ok(Boolean(rowHover), "③ pre-repair row hover rule (.rc-pretable__row:hover) exists");
  ok(
    Boolean(rowHover?.[0]?.includes("color-mix(in srgb, currentColor")),
    "③ pre-repair hover uses the same theme-adaptive recipe",
  );
  ok(
    ![childHover?.[0], rowHover?.[0]].some((rule) => rule?.includes("#")),
    "③ neither hover rule carries a hardcoded hex color",
  );
  const washOf = (rule: string | undefined) => rule?.match(/(\d+)%/)?.[1] ?? "";
  ok(
    washOf(childHover?.[0]) === washOf(rowHover?.[0]) && washOf(rowHover?.[0]) !== "",
    `④ three-area uniformity: both data-row hovers share one wash value (${washOf(rowHover?.[0])}%)`,
  );
}

// ② DOM 结构 parity 钉（未来加列漏改任一侧立即红）
{
  const root = await mountAndOpen();
  const headerCells = queryAll(".rc-maintable__head th").length;
  ok(headerCells === 9, `② main-table header declares 9 columns, got ${headerCells}`);
  const bodyRows = queryAll<HTMLTableRowElement>(".rc-maintable tbody tr");
  ok(bodyRows.length >= 5, `② main-table renders session + main/copy/version rows (${bodyRows.length} tr)`);
  const malformed: string[] = [];
  for (const tr of bodyRows) {
    const tds = tr.querySelectorAll("td");
    if (tds.length === 9) continue;
    const colSpan = tds.length === 1 ? tds[0].getAttribute("colspan") : null;
    if (tds.length === 1 && colSpan === "9") continue; // 组行/加载行整行合并
    malformed.push(`${tr.className}: ${tds.length} td (colspan=${colSpan ?? "n/a"})`);
  }
  ok(
    malformed.length === 0,
    `② every main-table data row fills the 9-column grid (破坏即红 on column drift), offenders: ${malformed.join(" | ") || "none"}`,
  );
  ok(
    bodyRows.some((tr) => tr.classList.contains("rc-child") && tr.querySelectorAll("td").length === 9),
    "② copy/version child rows are rendered and counted in the parity check",
  );

  const headSpans = query("[data-pre-repair-head]")?.children.length ?? 0;
  ok(headSpans === 6, `② pre-repair header declares 6 cells, got ${headSpans}`);
  const rows = queryAll<HTMLLIElement>("[data-pre-repair-list] > li");
  ok(rows.length === 2, `② pre-repair list renders both backups (${rows.length})`);
  const rowShape: string[] = [];
  for (const li of rows) {
    rowShape.push(String(li.children.length));
    const classes = Array.from(li.children).map((el) => el.className);
    ok(
      li.children.length === headSpans,
      "② pre-repair row cell count equals header cell count (破坏即红 on column drift)",
    );
    ok(
      /rc-pretable__check/.test(classes[0]) &&
        /rc-pretable__name/.test(classes[1]) &&
        /rc-pretable__when/.test(classes[2]) &&
        /rc-pretable__size/.test(classes[3]) &&
        /rc-pretable__state/.test(classes[4]) &&
        /rc-pretable__ops/.test(classes[5]),
      `② pre-repair row cells pair 1:1 with header columns by position (${classes.join(",")})`,
    );
  }
  ok(rowShape.every((n) => n === "6"), `② all pre-repair rows render 6 cells (${rowShape.join(",")})`);

  await act(async () => {
    root.unmount();
  });
}

console.log(`\ntl1966: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
