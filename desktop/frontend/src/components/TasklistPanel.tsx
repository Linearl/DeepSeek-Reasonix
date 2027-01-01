// tl1746 phase 1 — 任务面板（桌面内嵌只读直读 tasklist.db）。
//
// 形态：独立覆盖层面板（ResourcePanel 同款 wf-panel backdrop + Esc/点
// backdrop 关闭），命令面板 Ctrl+K「工具与诊断 → 任务面板」直达；实验室
// 可观测性组「任务面板」卡承载开关与数据库路径。
//
// 只读红线：数据通道只有 GetTasklistOverview / QueryTasks（Go 侧 mode=ro、
// 仅 SELECT）；面板无任何写 UI——任务增改引导走 tl.py（SSOT，含 changelog
// +backup）。读数口径与 tl.py 对齐：优先级 = prio_mark 列；待办 = 非
// done/verified/cancelled；完成 = done+verified。
//
// 性能：总览 30s 缓存在 Go 侧（cached=true 标记命中），刷新按钮 refresh=true
// 强制重查；列表查询按筛选即查（1697 行级 <10ms 量级，不缓存）。
// 错误态：库不存在/路径无效 → 面板内错误卡（原因 + 去实验室设置 + 重试），
// 不白屏不崩溃。
//
// 测试注入缝：bindings 缺省走真实 bridge；harness 传 fixture（ResourcePanel
// load / CollabHub inboxBindings 同款先例）。
//
// tl2160 批2 增量（写通道 UI 三件 + 观察期 + 快捷键）：
//   第10项 新建任务 — toolbar「新建」→ 表单弹层（title/domain/prio 必填 +
//   body 可选）→ AddTasklistTask（tl.py add 通道，编号自增单点在 tl.py）；
//   成功后关表单重拉列表并打开新件详情（num>0 时）。
//   第11项 导出 — 筛选栏「导出」→ csv/md 菜单（AnchoredPopover）；数据
//   面循环 offset 拉当前筛选全量命中（不依赖已加载页，验收行数=命中数）。
//   第12项 watching 观察期 — 行内 note 解析「观察期 YYYYMMDD→YYYYMMDD」
//   （parseTasklistWatchPeriod），显示起算日/进度；满 14 天提示可升
//   verified；解析失败零渲染零报错。
//   第13项 快捷键 — `/`（焦点不在输入控件）聚焦搜索框；Esc 关面板（既有，
//   下拉/弹窗开着时让路）。
//   第14项 下拉内联编辑 — 状态/优先级单元格点击弹 AnchoredPopover 菜单
//   （Excel 式）；选择即保存：getTaskDetail 取护栏2 哈希 → saveTask 同源
//   通道（Go diff → tl.py set/edit）；失败（含 conflict）行值不变。
//   护栏1：probe 不可用 → 新建/态迁/内联编辑入口全部置灰只读降级。

import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Activity, BarChart3, Download, ExternalLink, PieChart, Plus, RefreshCw, RotateCcw, Settings2, X } from "lucide-react";
import { createSafeMeasureElement, createSafeObserveElementRect } from "../lib/virtualViewport";
import { Tooltip } from "./Tooltip";
import { AnchoredPopover } from "./AnchoredPopover";
import { SettingsSelect } from "./SettingsSelect";
import {
  app,
  type TasklistBoardOpenResult,
  type TasklistCount,
  type TasklistOverview,
  type TasklistQueryFilters,
  type TasklistQueryResult,
  type TasklistTaskAddRequest,
  type TasklistTaskRow,
  type TasklistVersion,
  type TasklistVersionsResult,
  type TasklistWriteProbe,
} from "../lib/bridge";
import type { SettingsView } from "../lib/settingsViewTypes";
import type { ProjectNode, TabMeta } from "../lib/types";
import { findProjectNodeForTab } from "../lib/tabHoverCard";
import { tasklistKeyedFilterOptions, tasklistStatusFilterOptions, tasklistTargetFilterOptions } from "../lib/tasklistFilterOptions";
import {
  clearTasklistFilters,
  hasActiveTasklistFilters,
  normalizeTasklistFilters,
  readTasklistFilters,
  writeTasklistFilters,
} from "../lib/tasklistFilterMemory";
import {
  readTasklistChartModes,
  readTasklistView,
  writeTasklistChartModes,
  writeTasklistView,
  type TasklistChartCard,
  type TasklistChartModes,
  type TasklistSortDir,
  type TasklistSortKey,
  type TasklistTab,
  type TasklistViewState,
} from "../lib/tasklistViewMemory";
import {
  buildTasklistPieHotGradient,
  buildTasklistPieSlices,
  tasklistPieAngleFromPoint,
  tasklistPieIndexAtAngle,
  type TasklistPieModel,
} from "../lib/tasklistPieChart";
import { useAppNavigationStore } from "../store/appNavigation";
import { useT } from "../lib/i18n";
import { useMountTransition } from "../lib/useMountTransition";
import { DUR_FAST } from "../lib/motion";
import { SEARCH_HISTORY_TASKLIST_STORAGE_KEY } from "../lib/searchHistory";
import { useSearchHistoryField } from "../lib/useSearchHistoryField";
import { SearchHistoryMenu } from "./SearchHistoryMenu";
import { TASKLIST_STATUS_KEYS, tasklistStatusLabel } from "../lib/tasklistStatus";
import { parseTasklistWatchPeriod } from "../lib/tasklistWatchPeriod";
import {
  buildTasklistCsvText,
  buildTasklistMdText,
  downloadTasklistExport,
  tasklistExportFileName,
  type TasklistExportFormat,
} from "../lib/tasklistExport";
import { TasklistTaskModal, type TasklistModalBindings } from "./TasklistTaskModal";

/** 数据通道注入缝：harness 传 fixture；生产不传 = 真实 bridge（行为零变化）。 */
export interface TasklistPanelBindings extends TasklistModalBindings {
  getOverview(path: string, refresh: boolean): Promise<TasklistOverview>;
  queryTasks(path: string, filters: TasklistQueryFilters): Promise<TasklistQueryResult>;
  /** 面板每次打开读一次设置快照拿 tasklistDbPath（方案 §三.2：免重启动态）。 */
  settings(): Promise<SettingsView>;
  /** tl1775: 在系统默认浏览器打开 tl.py export 静态看板（tasklist.html）。 */
  openBoard(path: string): Promise<TasklistBoardOpenResult>;
  /** tl2159 写通道护栏1：python+tl.py 可用性探测（不可用 → 编辑置灰只读）。 */
  probeWrite(): Promise<TasklistWriteProbe>;
  /** tl2160 第10项：面板内新建（tl.py add 通道；编号自增单点在 tl.py）。 */
  addTask(req: TasklistTaskAddRequest): Promise<{ ok: boolean; error: string; output: string; num: number }>;
  /** tl1907: 可选项目树注入缝；缺省时 fixture 保持全局默认语义（1746 harness 零变化）。 */
  listProjectTree?(): Promise<ProjectNode[]>;
  /** tl2420: versions 表全量（目标版本列/下拉/筛选数据源；旧库空数组降级）。 */
  listVersions(path: string): Promise<TasklistVersionsResult>;
}

const REAL_BINDINGS: TasklistPanelBindings = {
  getOverview: (path, refresh) => app.GetTasklistOverview(path, refresh),
  queryTasks: (path, filters) => app.QueryTasks(path, filters),
  settings: () => app.Settings(),
  openBoard: (path) => app.OpenTasklistBoard(path),
  getTaskDetail: (path, num) => app.GetTasklistTaskDetail(path, num),
  saveTask: (req) => app.SaveTasklistTask(req),
  addTask: (req) => app.AddTasklistTask(req),
  probeWrite: () => app.ProbeTasklistWrite(),
  listVersions: (path) => app.ListTasklistVersions(path),
};

/** tl1810 — 标准优先级集 → 定义字典键。合法口径与 tl.py _norm_prio 一致
 * （P0-P3；trim+大小写容错）。20261125 起写入侧已由 tl.py 统一归一，
 * 这里只做显示层识别：命中才挂 tooltip，未标标准优先级不出空 tooltip。 */
const PRIO_DICT: Record<string, "tasklist.prio.p0" | "tasklist.prio.p1" | "tasklist.prio.p2" | "tasklist.prio.p3"> = {
  P0: "tasklist.prio.p0",
  P1: "tasklist.prio.p1",
  P2: "tasklist.prio.p2",
  P3: "tasklist.prio.p3",
};

/** tl1810 — 优先级标签统一出口：P0-P3 悬停出定义 tooltip（复用共享
 * Tooltip：delay=300ms 不遮行操作，pointerdown 即隐）。未标标准优先级
 * （空 / 遗留符号如 🟡）原样展示，无 tooltip。
 * tl2159：P0-P3 挂色块徽章类（--prio-p0..p3 → 配色表；色块+文字并存）。 */
function PrioLabel({ value, t, fallback }: { value: string; t: ReturnType<typeof useT>; fallback?: string }) {
  const norm = value.trim().toUpperCase();
  const key = PRIO_DICT[norm];
  if (!key) return <>{value || fallback || "—"}</>;
  return (
    <Tooltip label={t(key)} delay={300} side="top">
      <span className={`tlpanel__prio tlpanel__prio--${norm.toLowerCase()}`}>{value}</span>
    </Tooltip>
  );
}

/** tl2420 — 目标版本显示出口：0（未排期/旧库）→「—」（title=未排期）；有包号
 * →「包N」（versions 命中 released 时 title 附版本串与锁定提示；未知包仅包号
 * ——防御 versions 加载失败/包被裁剪的形态）。 */
function tasklistTargetLabel(pack: number, versions: TasklistVersion[], t: ReturnType<typeof useT>): ReactNode {
  if (!pack) {
    return <Tooltip label={t("tasklist.cell.targetNone")} delay={300} side="top"><span>—</span></Tooltip>;
  }
  const v = versions.find((x) => x.pack === pack);
  const base = t("tasklist.cell.targetPack", { pack });
  const title = v?.status === "released"
    ? `${base} · ${v.version || t("tasklist.cell.versionPending")} · ${t("tasklist.cell.released")}`
    : v
      ? `${base} · ${t("tasklist.cell.planned")}`
      : base;
  return (
    <Tooltip label={title} delay={300} side="top">
      <span className={`tlpanel__target${v?.status === "released" ? " tlpanel__target--released" : ""}`}>{base}</span>
    </Tooltip>
  );
}

type Tab = TasklistTab;

// tl2121：任务列表虚拟化参数（对齐 MarkdownTable 先例：initialRect + safe observe
// 保障首帧与 jsdom 环境下立即按视口窗口虚拟化，不整表全量挂载也不折叠成 0 行）。
const TASKLIST_ESTIMATED_ROW_HEIGHT = 34;
const TASKLIST_OVERSCAN = 10;
const TASKLIST_INITIAL_RECT = { width: 800, height: 480 };
const TASKLIST_OBSERVE_RECT = createSafeObserveElementRect(TASKLIST_INITIAL_RECT);
const TASKLIST_MEASURE_ELEMENT = createSafeMeasureElement(TASKLIST_ESTIMATED_ROW_HEIGHT);

/** tl1971 — 各排序键首击的惯用方向（同键再点翻转；tl1834 表头先例同款约定）：
 * 编号/优先级升序（小编号在前、P0 最紧急在前），创建日期降序（最新在前）。 */
const SORT_FIRST_DIR: Record<"num" | "priority" | "created", TasklistSortDir> = {
  num: "asc",
  priority: "asc",
  created: "desc",
};

/** tl1971 — 优先级排序口径：P0<P1<P2<P3（P0 最前=最紧急，任务书验收 5）。
 * 非标准优先级（空/遗留符号）不参与方向翻转，恒排末尾、并列保持原相对序。 */
const PRIO_SORT_RANK: Record<string, number> = { P0: 0, P1: 1, P2: 2, P3: 3 };

/** tl2292 — 新建弹窗可选的初始状态三态（done/verified 等终态不入新建，
 * tl2292 non-goals；Go 侧 validateTlPyAddRequest 同一白名单双面钉）。 */
const CREATE_STATUS_KEYS = ["pending", "in_progress", "blocked"] as const;

function prioSortRank(value: string): number {
  const rank = PRIO_SORT_RANK[value.trim().toUpperCase()];
  return rank === undefined ? Number.POSITIVE_INFINITY : rank;
}

/** tl1971 — 三键本地排序（QueryTasks 返回后前端排；Go 查询通道无 order 参数）。
 * 排序键为空时原样返回结果对象（引用不变，渲染零扰动）。V8 sort 稳定：并列
 * 行保持查询默认序。created 口径：tl.py created_at 为 "YYYY-MM-DD"，ISO 前缀
 * 字典序=时间序；空日期视为未知恒排末尾（不随方向翻转）。 */
function sortTasklistRows(
  result: TasklistQueryResult | null,
  sortKey: TasklistSortKey,
  sortDir: TasklistSortDir,
): TasklistQueryResult | null {
  if (!result || !sortKey) return result;
  const rows = [...result.rows];
  const factor = sortDir === "asc" ? 1 : -1;
  rows.sort((a, b) => {
    if (sortKey === "num") return (a.num - b.num) * factor;
    if (sortKey === "priority") {
      const ra = prioSortRank(a.priority);
      const rb = prioSortRank(b.priority);
      const aUnknown = !Number.isFinite(ra);
      const bUnknown = !Number.isFinite(rb);
      if (aUnknown && bUnknown) return 0;
      if (aUnknown) return 1;
      if (bUnknown) return -1;
      return (ra - rb) * factor;
    }
    const ca = a.createdAt;
    const cb = b.createdAt;
    if (!ca && !cb) return 0;
    if (!ca) return 1;
    if (!cb) return -1;
    return (ca < cb ? -1 : ca > cb ? 1 : 0) * factor;
  });
  return { ...result, rows };
}

export function TasklistPanel({
  open,
  onClose,
  bindings,
  activeTab,
}: {
  open: boolean;
  onClose: () => void;
  /** 缺省走真实 bridge；harness 注入 fixture。 */
  bindings?: TasklistPanelBindings;
  /** tl1871：前台会话 tab——打开时据此推默认项目数据源（按前台项目默认）。 */
  activeTab?: TabMeta;
}) {
  const t = useT();
  const b = bindings ?? REAL_BINDINGS;
  const { mounted, status } = useMountTransition(open, DUR_FAST) /* tl2442: 退场 fast 档 120ms，与 CSS palette-out var(--dur-fast) 同源 */;
  // tl1971：tab 停留位 + 列表排序共用一份视图态，按数据源作用域（全局/各项目）
  // 独立记忆（tasklistViewMemory，对齐 tl1907 体系）；写穿只在显式动作处理器里
  // 触发，切作用域经 applyScope 同批恢复，避免 effect 级联把旧项目视图串写进新项目。
  const [view, setView] = useState<TasklistViewState>(() => readTasklistView(""));
  const viewRef = useRef<TasklistViewState>(view);
  const tab = view.tab;
  const [dbPath, setDbPath] = useState(""); // 设置里的覆盖路径（"" = 默认）
  // tl1871 项目切换：selRoot=""=全局（走设置 dbPath/内置默认）；非空=项目级
  // <root>/.reasonix/tasklist/tasklist.db（首任务由 tl.py --db 懒创建）。
  const [selRoot, setSelRoot] = useState("");
  const [projectOptions, setProjectOptions] = useState<{ root: string; label: string }[]>([]);
  const [overview, setOverview] = useState<TasklistOverview | null>(null);
  const [overviewError, setOverviewError] = useState("");
  const [list, setList] = useState<TasklistQueryResult | null>(null);
  const [listError, setListError] = useState("");
  // tl1907：按数据源作用域（全局 / 各项目 root）独立记忆筛选条件；
  // 写穿只在显式修改/重置处理器中触发，切作用域经 applyScope 同批切换
  // selRoot + filters，避免 effect 级联把旧项目筛选串写进新项目。
  const [filters, setFilters] = useState<TasklistQueryFilters>(() => readTasklistFilters(""));
  const filtersRef = useRef<TasklistQueryFilters>(filters);
  const selRootRef = useRef<string>(selRoot);
  const wasOpenRef = useRef(open);
  const [loadingOverview, setLoadingOverview] = useState(false);
  // tl1775 浏览器打开看板：stale = 导出早于数据库（提示可刷新，不拦截）；
  // error = 未导出/库缺失/打开失败（直接展示 Go 侧文案，任务列表错误同款）。
  const [boardHint, setBoardHint] = useState<{ kind: "stale" | "error"; text: string } | null>(null);
  // tl2363：打开前 Go 侧兜底刷新进行中（「正在刷新看板…」提示行）。
  const [boardRefreshing, setBoardRefreshing] = useState(false);
  // tl2159 详情弹窗：detailNum 非空即弹窗开着（详情列/标题双入口）；Esc 让
  // 路由——面板 Esc 处理器见 detailNumRef 判空跳过，先关弹窗再关面板。
  const [detailNum, setDetailNum] = useState<number | null>(null);
  const detailNumRef = useRef<number | null>(null);
  // tl2159 护栏1：面板加载时探测 python+tl.py；不可用 → 弹窗编辑按钮置灰
  // （title 带原因），面板其余功能不受影响（优雅降级）。
  const [writeProbe, setWriteProbe] = useState<TasklistWriteProbe | null>(null);
  const writeAvailable = writeProbe?.available === true;
  // tl2160 第10项：新建任务表单态（title/domain/prio 必填 + body 可选）。
  // tl2292：domain 改下拉（已有领域 + 自定义…），status 可选三态（默认 pending），
  // createMenu 记三个下拉的互斥开合态（单开——开一个关其余），ref 供 Esc 判空让路。
  const [createOpen, setCreateOpen] = useState(false);
  const [createForm, setCreateForm] = useState({ title: "", domain: "", priority: "", body: "", status: "pending" });
  const [createSaving, setCreateSaving] = useState(false);
  const [createError, setCreateError] = useState("");
  const [createDomainCustom, setCreateDomainCustom] = useState(false);
  const [createMenu, setCreateMenu] = useState<"domain" | "prio" | "status" | null>(null);
  const createMenuRef = useRef<"domain" | "prio" | "status" | null>(null);
  const createDomainBtnRef = useRef<HTMLButtonElement | null>(null);
  const createPrioBtnRef = useRef<HTMLButtonElement | null>(null);
  const createStatusBtnRef = useRef<HTMLButtonElement | null>(null);
  // tl2160 第11项：导出（循环 offset 拉全量）在飞态 + 菜单开关。
  const [exporting, setExporting] = useState(false);
  const [exportMenuOpen, setExportMenuOpen] = useState(false);
  const exportBtnRef = useRef<HTMLButtonElement | null>(null);
  // tl2160 第13项：`/` 聚焦搜索框目标。
  const searchRef = useRef<HTMLInputElement | null>(null);
  // tl2160 第14项：内联下拉编辑态（Excel 式）。anchor 用函数式 ref 捕获
  // 单元格按钮元素；savingCell 挡重入。tl2420：field 扩 "target"（目标版本）。
  const [cellMenu, setCellMenu] = useState<{ num: number; field: "status" | "priority" | "target"; anchor: HTMLElement } | null>(null);
  const cellMenuAnchorRef = useRef<HTMLElement | null>(null);
  const cellMenuRef = useRef<{ num: number; field: "status" | "priority" | "target" } | null>(null);
  const [savingCell, setSavingCell] = useState(false);
  // tl2420：versions 表全量（目标版本下拉/筛选选项；旧库空数组降级）。
  const [versions, setVersions] = useState<TasklistVersion[]>([]);
  // tl2159 懒加载续载：列表 rows 累积态（首批 500 + 滚动到底续载下一批）。
  // 累积在 list.rows 上做 append；queryingMore 防滚动事件重入。
  const [loadingMore, setLoadingMore] = useState(false);
  const loadMoreBusyRef = useRef(false);
  // generation fence（ResourcePanel 同款）：面板关闭后过期回包零写入。
  // tl1971 起总览/列表分栅栏：tab 记忆会让面板首开直接停「任务列表」，两条
  // 查询并发在飞——若共享一个代号，后发的 loadList 自增会把先发的 loadOverview
  // 回包作废（tl1746 错误卡用例实锤：getOverview reject 被丢、错误卡不渲染）。
  // 两通道写不相交的状态集，按通道各自作废过期回包，原保证不变。
  const overviewSeqRef = useRef(0);
  const listSeqRef = useRef(0);
  const mountedRef = useRef(false);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      overviewSeqRef.current += 1;
      listSeqRef.current += 1;
    };
  }, []);

  const applyScope = useCallback((nextRoot: string) => {
    const restored = readTasklistFilters(nextRoot);
    const restoredView = readTasklistView(nextRoot);
    selRootRef.current = nextRoot;
    filtersRef.current = restored;
    viewRef.current = restoredView;
    setSelRoot(nextRoot);
    setFilters(restored);
    setView(restoredView);
  }, []);

  const updateFilter = useCallback((patch: Partial<TasklistQueryFilters>) => {
    const next = normalizeTasklistFilters({ ...filtersRef.current, ...patch });
    filtersRef.current = next;
    setFilters(next);
    writeTasklistFilters(selRootRef.current, next);
  }, []);

  const resetFilters = useCallback(() => {
    filtersRef.current = {};
    setFilters({});
    clearTasklistFilters(selRootRef.current);
  }, []);

  // tl2142: 任务面板搜索历史——接线走通用 hook（lib/useSearchHistoryField 六件
  // 套抽象，与项目栏/设置同一份接线）。存储键分域 search:history:tasklist：tl
  // 编号/标题词与项目/会话名语义不同，历史互不串写（分域断言见
  // search-history-domain-key.test）。回填通道 = updateFilter({ search })，宿主
  // 自身筛选状态通道不变；默认收起：仅聚焦且无查询词时展示，默认视图零改动。
  const tasklistSearchHistory = useSearchHistoryField({
    storageKey: SEARCH_HISTORY_TASKLIST_STORAGE_KEY,
    query: filters.search ?? "",
    setQuery: (term) => updateFilter({ search: term }),
  });

  // tl1971：视图态写穿——只在用户显式动作（切 tab / 点表头）里触发。
  const changeTab = useCallback((next: Tab) => {
    const nextView: TasklistViewState = { ...viewRef.current, tab: next };
    viewRef.current = nextView;
    setView(nextView);
    writeTasklistView(selRootRef.current, nextView);
  }, []);

  const toggleSort = useCallback((key: "num" | "priority" | "created") => {
    const cur = viewRef.current;
    const dir: TasklistSortDir = cur.sortKey === key
      ? (cur.sortDir === "asc" ? "desc" : "asc")
      : SORT_FIRST_DIR[key];
    const nextView: TasklistViewState = { ...cur, sortKey: key, sortDir: dir };
    viewRef.current = nextView;
    setView(nextView);
    writeTasklistView(selRootRef.current, nextView);
  }, []);

  // tl2281：统计子卡片图表形态（bar|pie）——全局显示偏好（跨会话持久，
  // 不随项目作用域切换；记忆机制见 tasklistViewMemory chartModes 节）。
  const [chartModes, setChartModes] = useState<TasklistChartModes>(() => readTasklistChartModes());
  const toggleChartMode = useCallback((card: TasklistChartCard) => {
    setChartModes((prev) => {
      const next: TasklistChartModes = { ...prev, [card]: prev[card] === "pie" ? "bar" : "pie" };
      writeTasklistChartModes(next);
      return next;
    });
  }, []);

  // 组件保活跨开合（open: false -> true）时重新从 storage 同步当前作用域记忆。
  useEffect(() => {
    const wasOpen = wasOpenRef.current;
    wasOpenRef.current = open;
    if (!wasOpen && open) {
      const restored = readTasklistFilters(selRootRef.current);
      const restoredView = readTasklistView(selRootRef.current);
      filtersRef.current = restored;
      viewRef.current = restoredView;
      setFilters(restored);
      setView(restoredView);
    }
  }, [open]);

  // tl1871：打开时拉项目树（下拉选项）+ 按前台会话推默认选中；fixture 环境
  // 未注入 listProjectTree 时跳过——1746 harness 保持全局默认语义零变化。
  useEffect(() => {
    const fetchProjects = bindings ? bindings.listProjectTree : () => app.ListProjectTree();
    if (!open || !fetchProjects) return;
    let alive = true;
    void fetchProjects()
      .then((nodes) => {
        if (!alive) return;
        const opts: { root: string; label: string }[] = [];
        const walk = (ns?: ProjectNode[]) => {
          for (const n of ns ?? []) {
            if (n.kind === "project" && n.root) opts.push({ root: n.root, label: n.label });
            walk(n.children);
          }
        };
        walk(nodes);
        setProjectOptions(opts);
        const cur = activeTab ? findProjectNodeForTab(nodes, activeTab) : undefined;
        applyScope(cur?.root ?? "");
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [open, bindings, activeTab, applyScope]);

  // 数据源路径：全局态=设置 dbPath/内置默认；项目态=项目级懒建路径。
  const activePath = selRoot
    ? `${selRoot.replace(/[\\/]+$/, "")}/.reasonix/tasklist/tasklist.db`
    : dbPath;
  // scope 切换重拉：loadOverview/loadList 的 deps 含 activePath——引用变化
  // 会触发下方 [open, loadOverview] / [open, tab, loadList] 两个既有 effect
  // 自动重查（无需单独 effect，代号栅栏防错乱）。

  const loadOverview = useCallback(async (refresh: boolean) => {
    const seq = ++overviewSeqRef.current;
    setLoadingOverview(true);
    try {
      const ov = await b.getOverview(activePath, refresh);
      if (!mountedRef.current || seq !== overviewSeqRef.current) return;
      setOverview(ov);
      setOverviewError("");
    } catch (err) {
      if (!mountedRef.current || seq !== overviewSeqRef.current) return;
      setOverview(null);
      setOverviewError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mountedRef.current && seq === overviewSeqRef.current) setLoadingOverview(false);
    }
  }, [b, activePath]);

  const loadList = useCallback(async () => {
    const seq = ++listSeqRef.current;
    try {
      const res = await b.queryTasks(activePath, filters);
      if (!mountedRef.current || seq !== listSeqRef.current) return;
      setList(res);
      setListError("");
    } catch (err) {
      if (!mountedRef.current || seq !== listSeqRef.current) return;
      setList(null);
      setListError(err instanceof Error ? err.message : String(err));
    }
  }, [b, activePath, filters]);

  // tl2159 懒加载续载：滚动到底触发，以已累计行数作 offset 拉下一批并 append。
  // 代号沿用 listSeqRef 栅栏（与 loadList 同通道——续载回包不得覆盖新查询）。
  const loadMore = useCallback(async () => {
    if (!open || tab !== "list" || !list || loadingMore) return;
    if (loadMoreBusyRef.current) return;
    if (!list.limited) return; // 本页之后没有更多行
    const offset = list.rows.length;
    loadMoreBusyRef.current = true;
    setLoadingMore(true);
    const seq = listSeqRef.current;
    try {
      const res = await b.queryTasks(activePath, { ...filters, offset });
      if (!mountedRef.current || seq !== listSeqRef.current) return;
      setList((prev) => {
        if (!prev || prev !== list) return prev; // 期间换了筛选/作用域：丢弃
        const seen = new Set(prev.rows.map((r) => r.num));
        const fresh = res.rows.filter((r) => !seen.has(r.num));
        return { ...res, rows: [...prev.rows, ...fresh], total: res.total, limited: res.limited };
      });
      setListError("");
    } catch (err) {
      // 续载失败不打断既有列表：错误条提示，可再滚动重试。
      if (!mountedRef.current || seq !== listSeqRef.current) return;
      setListError(err instanceof Error ? err.message : String(err));
    } finally {
      loadMoreBusyRef.current = false;
      if (mountedRef.current) setLoadingMore(false);
    }
  }, [b, activePath, filters, list, loadingMore, open, tab]);

  // tl2159 详情弹窗开关：detailNumRef 同步给 Esc 处理器（弹窗开着时面板 Esc
  // 让路，先关弹窗再关面板）。
  const openDetail = useCallback((num: number) => {
    detailNumRef.current = num;
    setDetailNum(num);
  }, []);
  const closeDetail = useCallback(() => {
    detailNumRef.current = null;
    setDetailNum(null);
  }, []);

  // tl2159 护栏1：面板打开时探测写通道可用性（失败/不可用都不崩——probe
  // 带原因，编辑按钮置灰）。
  useEffect(() => {
    if (!open) return;
    let alive = true;
    void b.probeWrite()
      .then((p) => { if (alive) setWriteProbe(p); })
      .catch((err: unknown) => {
        if (alive) setWriteProbe({ available: false, reason: err instanceof Error ? err.message : String(err), python: "", scriptPath: "" });
      });
    return () => { alive = false; };
  }, [open, b]);

  // tl2420：versions 全量加载（面板打开/换库时刷新；失败降级空数组——
  // 下拉与筛选退化为「未排期」单项，不阻塞面板）。
  useEffect(() => {
    if (!open) return;
    let alive = true;
    void b.listVersions?.(activePath) // ?.：旧 harness 未注入时运行时降级空数组（tl1746 形态防御）
      .then((r: TasklistVersionsResult) => {
        if (alive) setVersions(r.versions);
      })
      .catch(() => {
        if (alive) setVersions([]);
      });
    return () => { alive = false; };
  }, [open, activePath, b]);

  // tl2159 保存成功回调：重拉总览 + 列表（首批），批次内立即可见。
  const onDetailSaved = useCallback(() => {
    void loadOverview(true);
    if (tab === "list") void loadList();
  }, [loadOverview, loadList, tab]);

  // ── tl2160 第14项：状态/优先级单元格内联下拉 ───────────────────────
  // （writeAvailable 的闸门在渲染层：通道不可用单元格退纯文本，本回调
  // 只会被可编辑按钮触达——这里不重复判定，避免空依赖闭包捕获旧 probe。）
  const openCellMenu = useCallback((num: number, field: "status" | "priority" | "target", anchor: HTMLElement) => {
    cellMenuAnchorRef.current = anchor;
    cellMenuRef.current = { num, field };
    setCellMenu({ num, field, anchor });
  }, []);
  const closeCellMenu = useCallback(() => {
    cellMenuRef.current = null;
    setCellMenu(null);
  }, []);

  // 选择即保存：先 getTaskDetail 取护栏2 内容哈希与六字段原值，再 saveTask
  // 同源通道（与弹窗编辑一致：Go diff 后只把变化字段交给 tl.py set/edit）。
  // 失败（含 conflict）→ listError 错误条 + 行值不动（破坏即红对偶钉面：
  // 伪造「直接改内存态」的路径在这里没有 saveTask 调用，测试断言即红）。
  // tl2420：field="target" 时 value 是 "clear" 或包号字符串（released 拒改
  // 由 tl.py stderr 透传——错误条显示原文）。
  const cellSave = useCallback(async (num: number, field: "status" | "priority" | "target", value: string) => {
    closeCellMenu();
    if (savingCell) return;
    setSavingCell(true);
    try {
      const detail = await b.getTaskDetail(activePath, num);
      const targetValue = field === "target"
        ? (value === "clear" ? 0 : parseInt(value, 10) || 0)
        : (detail.targetPack ?? 0);
      const req = {
        path: activePath,
        num,
        baseHash: detail.hash,
        title: detail.title,
        body: detail.body,
        status: field === "status" ? value : detail.status,
        priority: field === "priority" ? value : detail.priority,
        domain: detail.domain,
        targetPack: targetValue,
      };
      const res = await b.saveTask(req);
      if (!res.ok) {
        setListError(res.error);
        return;
      }
      setListError("");
      void loadOverview(true);
      void loadList();
    } catch (err) {
      setListError(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingCell(false);
    }
  }, [activePath, b, closeCellMenu, loadList, loadOverview, savingCell]);

  // ── tl2160 第11项：导出当前筛选全量命中 ───────────────────────────
  const exportAll = useCallback(async (format: TasklistExportFormat) => {
    setExportMenuOpen(false);
    if (exporting) return;
    setExporting(true);
    try {
      // 循环 offset 拉全量（页大小 500 同 Go 默认；不依赖已加载页——验收
      // 「导出行数=筛选命中数」对懒加载分页免疫）。
      const pageSize = 500;
      const all: TasklistTaskRow[] = [];
      let offset = 0;
      for (;;) {
        const res = await b.queryTasks(activePath, { ...filters, limit: pageSize, offset });
        all.push(...res.rows);
        if (!res.limited || res.rows.length === 0) break;
        offset += res.rows.length;
        if (offset > 200000) break; // 硬上限防御（Go 单查询上限 2000/页；实测库远小于此）
      }
      const content = format === "csv"
        ? buildTasklistCsvText(all)
        : buildTasklistMdText(all, t, t("tasklist.export.mdTitle"));
      const mime = format === "csv" ? "text/csv;charset=utf-8" : "text/markdown;charset=utf-8";
      if (!downloadTasklistExport(content, tasklistExportFileName(format), mime)) {
        setListError(t("tasklist.export.failed"));
      }
    } catch (err) {
      setListError(err instanceof Error ? err.message : String(err));
    } finally {
      setExporting(false);
    }
  }, [activePath, b, exporting, filters, t]);

  // ── tl2160 第10项：新建任务提交（tl2292：加初始状态；成功/关闭统一清
  //     下拉与自定义领域态）──────────────────────────────────────────
  const closeCreateMenus = useCallback(() => {
    createMenuRef.current = null;
    setCreateMenu(null);
  }, []);
  const openCreateMenu = useCallback((which: "domain" | "prio" | "status") => {
    createMenuRef.current = which;
    setCreateMenu(which);
  }, []);
  const toggleCreateMenu = useCallback((which: "domain" | "prio" | "status") => {
    if (createMenuRef.current === which) {
      closeCreateMenus();
    } else {
      openCreateMenu(which);
    }
  }, [closeCreateMenus, openCreateMenu]);
  const resetCreateUi = useCallback(() => {
    closeCreateMenus();
    setCreateDomainCustom(false);
  }, [closeCreateMenus]);
  const createSubmit = useCallback(async () => {
    if (createSaving) return;
    setCreateSaving(true);
    setCreateError("");
    try {
      const res = await b.addTask({
        path: activePath,
        title: createForm.title,
        body: createForm.body,
        priority: createForm.priority.trim().toUpperCase(),
        domain: createForm.domain,
        status: createForm.status,
      });
      if (!res.ok) {
        setCreateError(res.error);
        return;
      }
      setCreateOpen(false);
      setCreateForm({ title: "", domain: "", priority: "", body: "", status: "pending" });
      setCreateError("");
      resetCreateUi();
      void loadOverview(true);
      void loadList();
      if (res.num > 0) openDetail(res.num); // 直接开新件详情（回执编号可见化）
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : String(err));
    } finally {
      setCreateSaving(false);
    }
  }, [activePath, b, createForm, createSaving, loadList, loadOverview, openDetail, resetCreateUi]);

  // ── tl2160 第13项：`/` 聚焦搜索（焦点不在任何输入控件时生效）────────
  // 面板 open 且列表 tab；搜索框内按 `/` 时 target 已是输入框 → 命中
  // 输入控件判定 → 不重复触发（验收：不与输入框冲突）。
  useEffect(() => {
    if (!open) return;
    const onSlash = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.ctrlKey || e.altKey || e.metaKey) return;
      const target = e.target;
      const tag = target instanceof HTMLElement ? target.tagName : "";
      if (
        target instanceof HTMLInputElement ||
        target instanceof HTMLTextAreaElement ||
        target instanceof HTMLSelectElement ||
        (target instanceof HTMLElement && (target.isContentEditable || tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT"))
      ) {
        return;
      }
      if (viewRef.current.tab !== "list") return;
      e.preventDefault();
      searchRef.current?.focus();
    };
    document.addEventListener("keydown", onSlash);
    return () => document.removeEventListener("keydown", onSlash);
  }, [open]);

  // 首开：读一次设置拿路径 → 拉总览（30s 缓存窗口内命中缓存，秒开）。
  useEffect(() => {
    if (!open) return;
    let alive = true;
    void b.settings()
      .then((s) => { if (alive) setDbPath(s.tasklistDbPath ?? ""); })
      .catch(() => { if (alive) setDbPath(""); });
    return () => { alive = false; };
  }, [open, b]);

  useEffect(() => {
    if (!open) return;
    void loadOverview(false);
  }, [open, loadOverview]);

  // 切到列表 tab（或筛选变化）即查；总览/列表共享代号栅栏。
  useEffect(() => {
    if (!open || tab !== "list") return;
    void loadList();
  }, [open, tab, loadList]);

  // Esc 关闭（document 级；ResourcePanel 同款）。tl2159：详情弹窗开着时面板
  // 让路（弹窗自己的捕获级 Esc 先关弹窗）。tl2160：内联下拉/新建表单开着时
  // 面板同样让路——下拉的 Esc 由 AnchoredPopover window 级 handler 消费，
  // 这里判空让路避免「关下拉连面板一起关」叠关；新建表单置顶层先关表单。
  // tl2292：新建表单里的领域/优先级/状态下拉开着时 Esc 只关下拉（再按才关表单）。
  const createOpenRef = useRef(false);
  useEffect(() => { createOpenRef.current = createOpen; }, [createOpen]);
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        if (detailNumRef.current !== null) return;
        if (cellMenuRef.current !== null) {
          closeCellMenu(); // 兜底（AnchoredPopover 通常先消费）；防叠关
          return;
        }
        if (createMenuRef.current !== null) {
          closeCreateMenus(); // 兜底（AnchoredPopover 通常先消费）；只关下拉不关表单
          return;
        }
        if (createOpenRef.current) {
          setCreateOpen(false);
          setCreateError("");
          return;
        }
        e.preventDefault();
        onClose();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, onClose, closeCellMenu, closeCreateMenus]);

  const onBackdropPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (e.target === e.currentTarget) onClose();
    },
    [onClose],
  );

  // tl1775「浏览器打开」+ tl2363 打开前兜底刷新：刷新期间显示「正在刷新看板…」；
  // 刷新失败不拦截打开（refreshError→「已打开旧看板」提示），stale=可重试。
  const openBoard = useCallback(async () => {
    setBoardRefreshing(true);
    setBoardHint(null);
    try {
      const res = await b.openBoard(activePath);
      if (!mountedRef.current) return;
      if (res.error) {
        setBoardHint({ kind: "error", text: res.error });
      } else if (res.refreshError) {
        setBoardHint({ kind: "stale", text: t("tasklist.board.refreshFailed", { reason: res.refreshError }) });
      } else if (res.stale) {
        setBoardHint({ kind: "stale", text: t("tasklist.board.stale") });
      } else {
        setBoardHint(null);
      }
    } catch (err) {
      if (!mountedRef.current) return;
      setBoardHint({ kind: "error", text: err instanceof Error ? err.message : String(err) });
    } finally {
      if (mountedRef.current) setBoardRefreshing(false);
    }
  }, [b, activePath, t]);

  const maxStatus = useMemo(() => Math.max(1, ...(overview?.byStatus ?? []).map((c) => c.count)), [overview]);
  const maxDomain = useMemo(() => Math.max(1, ...(overview?.openByDomain ?? []).map((c) => c.count)), [overview]);
  const maxPrio = useMemo(() => Math.max(1, ...(overview?.openByPriority ?? []).map((c) => c.count)), [overview]);
  // tl2281：饼形态分片模型——与条形图同源 counts（状态按 8 态固定序补零桶，
  // 领域/优先级用未完成分布原序）；占比=count/总和（纯函数单点出口，测试钉面）。
  const statusPieModel = useMemo(
    () => buildTasklistPieSlices(
      TASKLIST_STATUS_KEYS.map((key) => {
        const bucket = (overview?.byStatus ?? []).find((c) => c.key === key);
        return { key, count: bucket?.count ?? 0 };
      }),
    ),
    [overview],
  );
  const domainPieModel = useMemo(() => buildTasklistPieSlices(overview?.openByDomain ?? []), [overview]);
  const prioPieModel = useMemo(() => buildTasklistPieSlices(overview?.openByPriority ?? []), [overview]);
  const priorityOptions = useMemo(() => {
    const base = (overview?.byPriority ?? []).map((c) => c.key).filter((k) => k !== "");
    return filters.priority && !base.includes(filters.priority) ? [filters.priority, ...base] : base;
  }, [overview, filters.priority]);
  const domainOptions = useMemo(() => {
    const base = (overview?.byDomain ?? []).map((c) => c.key).filter((k) => k !== "");
    return filters.domain && !base.includes(filters.domain) ? [filters.domain, ...base] : base;
  }, [overview, filters.domain]);
  // tl2292：新建弹窗的领域下拉候选=任务库已有领域去重（全库口径 byDomain +
  // 当前列表行兜底——overview 未回包/失败时下拉仍有已有领域可选，自定义通道不受影响）。
  const createDomainOptions = useMemo(() => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const d of [...(overview?.byDomain ?? []).map((c) => c.key), ...(list?.rows ?? []).map((r) => r.domain)]) {
      const k = d.trim();
      if (k !== "" && !seen.has(k)) {
        seen.add(k);
        out.push(k);
      }
    }
    return out;
  }, [overview, list]);
  const hasActiveFilters = useMemo(() => hasActiveTasklistFilters(filters), [filters]);
  // tl1971：列表本地排序（QueryTasks 返回后；未选排序键 = 查询默认序原样透传）。
  // 筛选变化走 loadList 重查，排序键在结果之上独立作用——排序与筛选共存。
  const sortedList = useMemo(
    () => sortTasklistRows(list, view.sortKey, view.sortDir),
    [list, view.sortKey, view.sortDir],
  );
  // tl1971：表头方向标识（▲/▼ 走 tl1834 表先例；aria-sort 给读屏，title 给悬停）。
  const sortAriaOf = (key: "num" | "priority" | "created") =>
    view.sortKey === key ? (view.sortDir === "asc" ? "ascending" : "descending") : undefined;
  const sortArrowOf = (key: "num" | "priority" | "created") =>
    view.sortKey === key ? (view.sortDir === "asc" ? "▲" : "▼") : "";
  const sortHeaderTitle = (key: "num" | "priority" | "created", label: string) =>
    view.sortKey === key
      ? `${label} · ${t(view.sortDir === "asc" ? "tasklist.list.sort.asc" : "tasklist.list.sort.desc")}`
      : label;

  if (!mounted) return null;

  return (
    <div className="drawer-backdrop wf-panel-backdrop" data-state={status} onPointerDown={onBackdropPointerDown}>
      <div className="wf-panel res-panel tlpanel" role="dialog" aria-modal="true" aria-label={t("tasklist.title")} data-testid="tl-panel">
        <div className="wf-panel__toolbar">
          <span className="wf-panel__title">
            <Activity size={15} />
            <span className="wf-panel__name">{t("tasklist.title")}</span>
          </span>
          {/* tl1871：数据源切换——默认前台会话所在项目，可切全局/任一项目。
              样式走 .tlpanel select 统一规则（tl1874），不套 set-seg__btn。 */}
          <select
            data-testid="tl-scope"
            aria-label={t("tasklist.scope.label")}
            value={selRoot}
            onChange={(e) => applyScope(e.target.value)}
          >
            <option value="">{t("tasklist.scope.global")}</option>
            {projectOptions.map((p) => (
              <option key={p.root} value={p.root}>{p.label}</option>
            ))}
          </select>
          <span className="res-panel__interval" role="tablist" aria-label={t("tasklist.tabGroup")}>
            <button type="button" role="tab" aria-selected={tab === "overview"} data-testid="tl-tab-overview"
              className={`set-seg__btn${tab === "overview" ? " set-seg__btn--on" : ""}`} onClick={() => changeTab("overview")}>
              {t("tasklist.tab.overview")}
            </button>
            <button type="button" role="tab" aria-selected={tab === "list"} data-testid="tl-tab-list"
              className={`set-seg__btn${tab === "list" ? " set-seg__btn--on" : ""}`} onClick={() => changeTab("list")}>
              {t("tasklist.tab.list")}
            </button>
          </span>
          {/* tl2281：任务列表 tab 命中计数（筛选命中/全库总数，对齐 tl2231 双数字
              形态）。真总数口径：命中数=查询 total（懒加载截断不影响，与已加载
              行数无关）；全库=overview.total。任一缺席不渲染——绝不显示误导性
              的 total/total（tl2231 同约定）。 */}
          {tab === "list" && list && overview && (
            <span className="tlpanel__tab-count" data-testid="tl-list-count" title={t("tasklist.list.countHint")}>
              {list.total}/{overview.total}
            </span>
          )}
          <span className="res-panel__spacer" />
          {overview && (
            <span className="wf-panel__runstate res-panel__tick" data-testid="tl-cached">
              {overview.cached ? t("tasklist.cached") : new Date(Date.parse(overview.generatedAt) || Date.now()).toLocaleTimeString()}
            </span>
          )}
          {/* tl2442: 刷新等待反馈——总览在途即忙碌表态（首载+手动刷新共用
              loadingOverview 信号；内容在场时也有等待反馈），seq fence 保证
              过期回包不动忙碌态。 */}
          <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-refresh"
            data-busy={loadingOverview ? "true" : "false"} aria-busy={loadingOverview}
            title={loadingOverview ? t("tasklist.refreshing") : t("tasklist.refresh")}
            onClick={() => { void loadOverview(true); if (tab === "list") void loadList(); }}>
            <RefreshCw size={13} className={loadingOverview ? "res-panel__spin" : undefined} />
            {t("tasklist.refresh")}
          </button>
          {/* tl1775：一键在系统默认浏览器打开 tl.py export 静态看板。 */}
          <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-open-board"
            title={t("tasklist.board.open")} onClick={() => { void openBoard(); }}>
            <ExternalLink size={13} />
            {t("tasklist.board.open")}
          </button>
          {/* tl2160 第10项：面板内新建（tl.py add 通道；护栏1 不可用置灰）。 */}
          <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-create"
            title={writeAvailable ? t("tasklist.create.open") : (writeProbe?.reason || t("tasklist.create.open"))}
            disabled={!writeAvailable}
            onClick={() => { setCreateForm({ title: "", domain: "", priority: "", body: "", status: "pending" }); setCreateError(""); resetCreateUi(); setCreateOpen(true); }}>
            <Plus size={13} />
            {t("tasklist.create.open")}
          </button>
          <button type="button" className="palette__esc" onClick={onClose} aria-label={t("tasklist.close")}>
            <X size={13} />
          </button>
        </div>

        <div className="res-panel__body">
          {boardRefreshing && (
            <p className="settings-field__hint-line" data-testid="tl-board-refreshing">{t("tasklist.board.refreshing")}</p>
          )}
          {boardHint?.kind === "stale" && (
            <p className="settings-field__hint-line" data-testid="tl-board-stale">{boardHint.text}</p>
          )}
          {boardHint?.kind === "error" && (
            <p className="settings-field__hint-line tlpanel__error-reason" role="alert" data-testid="tl-board-error">{boardHint.text}</p>
          )}
          {overviewError ? (
            <div className="tlpanel__error" role="alert" data-testid="tl-error">
              <p className="tlpanel__error-title">{t("tasklist.error.title")}</p>
              <p className="tlpanel__error-reason">{overviewError}</p>
              <div className="tlpanel__error-actions">
                {/* tl1872：库不存在类错误提供一键建空库（幂等；建后自动重拉）。 */}
                {(overviewError.includes("不存在") || overviewError.includes("not found")) && (
                  <button
                    type="button"
                    className="btn btn--secondary btn--small"
                    data-testid="tl-error-create-db"
                    onClick={() => {
                      void app.CreateTasklistDB(activePath)
                        .then(() => {
                          setOverviewError("");
                          void loadOverview(true);
                          if (tab === "list") void loadList();
                        })
                        .catch((err: unknown) => setOverviewError(t("tasklist.error.createDbFailed", { reason: err instanceof Error ? err.message : String(err) })));
                    }}
                  >
                    {t("tasklist.error.createDb")}
                  </button>
                )}
                <button
                  type="button"
                  className="btn btn--secondary btn--small"
                  data-testid="tl-error-go-settings"
                  onClick={() => useAppNavigationStore.getState().setSettingsTarget("experimental")}
                >
                  <Settings2 size={13} />
                  {t("tasklist.error.goSettings")}
                </button>
                <button type="button" className="btn btn--secondary btn--small" data-testid="tl-error-retry" onClick={() => void loadOverview(true)}>
                  {t("tasklist.retry")}
                </button>
              </div>
            </div>
          ) : null}

          {!overviewError && !overview && loadingOverview && (
            <p className="settings-field__hint-line" data-testid="tl-loading">{t("tasklist.loading")}</p>
          )}

          {overview && tab === "overview" && (
            <>
              <div className="tlpanel__cards" data-testid="tl-cards">
                <StatCard label={t("tasklist.overview.total")} value={overview.total} />
                <StatCard label={t("tasklist.overview.pending")} value={overview.pending} tone="pending" />
                <StatCard label={t("tasklist.overview.done")} value={overview.done} tone="done" />
                <StatCard label={t("tasklist.overview.cancelled")} value={overview.cancelled} tone="cancelled" />
              </div>

              <section className="res-panel__section">
                {/* tl2281：子卡片头行——标题 + 右上角条形↔饼图切换钮（图标语义=
                    「点下去得到什么」：bar 态显饼图标、pie 态显条形图标）。 */}
                <div className="tlpanel__dist-head">
                  <h3 className="res-panel__section-title">{t("tasklist.overview.statusDist")}</h3>
                  <button
                    type="button"
                    className="tlpanel__chart-toggle"
                    data-testid="tl-chart-toggle-status"
                    aria-label={chartModes.status === "pie" ? t("tasklist.chart.toBar") : t("tasklist.chart.toPie")}
                    title={chartModes.status === "pie" ? t("tasklist.chart.toBar") : t("tasklist.chart.toPie")}
                    onClick={() => toggleChartMode("status")}
                  >
                    {chartModes.status === "pie" ? <BarChart3 size={13} /> : <PieChart size={13} />}
                  </button>
                </div>
                {chartModes.status === "pie" ? (
                  <DistPie
                    model={statusPieModel}
                    testId="status"
                    ariaLabel={t("tasklist.overview.statusDist")}
                    renderLabel={(key) => tasklistStatusLabel(key, t)}
                  />
                ) : (
                  <div className="tlpanel__bars">
                    {TASKLIST_STATUS_KEYS.map((key) => {
                      const bucket = overview.byStatus.find((c) => c.key === key);
                      const count = bucket?.count ?? 0;
                      return (
                        <div className="tlpanel__bar-row" key={key} data-testid={`tl-status-${key}`}>
                          <span className="tlpanel__bar-label">{t(`tasklist.status.${key}`)}</span>
                          {/* 轨道/填充必须用块级元素（ResourcePanel 同款 div 契约）：
                              span 在轨道内的 inline 格式化上下文里 width/height 不生效，
                              填充零宽不渲染（tl1746 返修根因）。 */}
                          <div className="res-panel__sysbar tlpanel__bar">
                            <div className="res-panel__sysbar-fill" style={{ width: `${Math.round((count / maxStatus) * 100)}%` }} />
                          </div>
                          <span className="tlpanel__bar-count">{count}</span>
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>

              <section className="res-panel__section">
                <div className="tlpanel__dist-head">
                  <h3 className="res-panel__section-title">{t("tasklist.overview.domainDist")}</h3>
                  <button
                    type="button"
                    className="tlpanel__chart-toggle"
                    data-testid="tl-chart-toggle-domain"
                    aria-label={chartModes.domain === "pie" ? t("tasklist.chart.toBar") : t("tasklist.chart.toPie")}
                    title={chartModes.domain === "pie" ? t("tasklist.chart.toBar") : t("tasklist.chart.toPie")}
                    onClick={() => toggleChartMode("domain")}
                  >
                    {chartModes.domain === "pie" ? <BarChart3 size={13} /> : <PieChart size={13} />}
                  </button>
                </div>
                {(overview.openByDomain.length === 0) ? (
                  <p className="settings-field__hint-line">{t("tasklist.overview.emptyOpen")}</p>
                ) : chartModes.domain === "pie" ? (
                  <DistPie
                    model={domainPieModel}
                    testId="domain"
                    ariaLabel={t("tasklist.overview.domainDist")}
                    renderLabel={(key) => key || t("tasklist.overview.unlabeled")}
                  />
                ) : (
                  <div className="tlpanel__bars">
                    {overview.openByDomain.map((c: TasklistCount) => (
                      <div className="tlpanel__bar-row" key={c.key || "__unlabeled__"}>
                        <span className="tlpanel__bar-label">{c.key || t("tasklist.overview.unlabeled")}</span>
                        <div className="res-panel__sysbar tlpanel__bar">
                          <div className="res-panel__sysbar-fill" style={{ width: `${Math.round((c.count / maxDomain) * 100)}%` }} />
                        </div>
                        <span className="tlpanel__bar-count">{c.count}</span>
                      </div>
                    ))}
                  </div>
                )}
              </section>

              <section className="res-panel__section">
                <div className="tlpanel__dist-head">
                  <h3 className="res-panel__section-title">{t("tasklist.overview.prioDist")}</h3>
                  <button
                    type="button"
                    className="tlpanel__chart-toggle"
                    data-testid="tl-chart-toggle-prio"
                    aria-label={chartModes.prio === "pie" ? t("tasklist.chart.toBar") : t("tasklist.chart.toPie")}
                    title={chartModes.prio === "pie" ? t("tasklist.chart.toBar") : t("tasklist.chart.toPie")}
                    onClick={() => toggleChartMode("prio")}
                  >
                    {chartModes.prio === "pie" ? <BarChart3 size={13} /> : <PieChart size={13} />}
                  </button>
                </div>
                {(overview.openByPriority.length === 0) ? (
                  <p className="settings-field__hint-line">{t("tasklist.overview.emptyOpen")}</p>
                ) : chartModes.prio === "pie" ? (
                  <DistPie
                    model={prioPieModel}
                    testId="prio"
                    ariaLabel={t("tasklist.overview.prioDist")}
                    renderLabel={(key) => <PrioLabel value={key} t={t} fallback={t("tasklist.overview.unlabeled")} />}
                  />
                ) : (
                  <div className="tlpanel__bars">
                    {overview.openByPriority.map((c: TasklistCount) => (
                      <div className="tlpanel__bar-row" key={c.key || "__unlabeled__"}>
                        <span className="tlpanel__bar-label">
                          <PrioLabel value={c.key} t={t} fallback={t("tasklist.overview.unlabeled")} />
                        </span>
                        <div className="res-panel__sysbar tlpanel__bar">
                          <div className="res-panel__sysbar-fill" style={{ width: `${Math.round((c.count / maxPrio) * 100)}%` }} />
                        </div>
                        <span className="tlpanel__bar-count">{c.count}</span>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            </>
          )}

          {overview && tab === "list" && (
            <>
              <div className="tlpanel__filters" data-testid="tl-filters">
                {/* tl2142: label 锚接管原 input 的 flex 伸缩位（布局零变化），
                    历史下拉 absolute 挂搜索框底，复用 .search-history 同款样式。 */}
                <label className="tlpanel__search-anchor">
                  <input
                    ref={searchRef}
                    type="search"
                    className="tlpanel__search"
                    placeholder={t("tasklist.list.search")}
                    value={filters.search ?? ""}
                    data-testid="tl-search"
                    onChange={(e) => updateFilter({ search: e.target.value })}
                    {...tasklistSearchHistory.inputProps}
                  />
                  {tasklistSearchHistory.visible && (
                    <SearchHistoryMenu {...tasklistSearchHistory.menuProps} />
                  )}
                </label>
                {/* tl2654：筛选行四控件由原生 select 换 SettingsSelect（AnchoredPopover
                    门控弹层，选项装配见 lib/tasklistFilterOptions）。原生弹层方向由
                    Chromium 按可视空间判定（面板在滚动约束内被判向上→越窗口上沿裁切
                    +强加滚动条）；placement="bottom" 固定向下+视口内钳制，320px 菜单
                    容纳状态 9 项免滚动。tl-scope 不在本件范围，保持原生 select。 */}
                <SettingsSelect className="tlpanel__filter-select" data-testid="tl-status-filter"
                  aria-label={t("tasklist.list.col.status")} placement="bottom"
                  value={filters.status ?? ""} onValueChange={(value) => updateFilter({ status: value })}
                  options={tasklistStatusFilterOptions(t)}
                />
                <SettingsSelect className="tlpanel__filter-select" data-testid="tl-priority-filter"
                  aria-label={t("tasklist.list.col.priority")} placement="bottom"
                  value={filters.priority ?? ""} onValueChange={(value) => updateFilter({ priority: value })}
                  options={tasklistKeyedFilterOptions(priorityOptions, t("tasklist.list.allPriorities"))}
                />
                <SettingsSelect className="tlpanel__filter-select" data-testid="tl-domain-filter"
                  aria-label={t("tasklist.list.col.domain")} placement="bottom"
                  value={filters.domain ?? ""} onValueChange={(value) => updateFilter({ domain: value })}
                  options={tasklistKeyedFilterOptions(domainOptions, t("tasklist.list.allDomains"))}
                />
                {/* tl2420：目标版本筛选（0=全部 / -1=未排期 / 包号精确）。tl2654 同批换
                    自定义下拉（选项多时菜单滚动但仍在下方展开不裁切）。 */}
                <SettingsSelect className="tlpanel__filter-select" data-testid="tl-target-filter"
                  aria-label={t("tasklist.list.col.target")} placement="bottom"
                  value={filters.targetPack ?? 0} onValueChange={(value) => updateFilter({ targetPack: parseInt(value, 10) || 0 })}
                  options={tasklistTargetFilterOptions(versions, t)}
                />
                <input type="date" value={filters.createdFrom ?? ""} data-testid="tl-from"
                  title={t("tasklist.list.dateFrom")}
                  onChange={(e) => updateFilter({ createdFrom: e.target.value })} />
                <input type="date" value={filters.createdTo ?? ""} data-testid="tl-to"
                  title={t("tasklist.list.dateTo")}
                  onChange={(e) => updateFilter({ createdTo: e.target.value })} />
                {/* tl1907：一键恢复默认筛选并清除当前项目记忆（无筛选时禁用）。 */}
                <button
                  type="button"
                  className="btn btn--secondary btn--sm tlpanel__reset-filters"
                  data-testid="tl-reset-filters"
                  disabled={!hasActiveFilters}
                  title={t("tasklist.list.resetFilters")}
                  onClick={resetFilters}
                >
                  <RotateCcw size={13} aria-hidden="true" />
                  {t("tasklist.list.resetFilters")}
                </button>
                {/* tl2160 第11项：导出当前筛选全量命中（csv/md 菜单）。 */}
                <button
                  ref={exportBtnRef}
                  type="button"
                  className="btn btn--secondary btn--sm tlpanel__export"
                  data-testid="tl-export"
                  disabled={exporting}
                  title={t("tasklist.export.button")}
                  onClick={() => setExportMenuOpen((v) => !v)}
                >
                  <Download size={13} aria-hidden="true" />
                  {exporting ? t("tasklist.export.working") : t("tasklist.export.button")}
                </button>
                <AnchoredPopover
                  open={exportMenuOpen}
                  anchorRef={exportBtnRef}
                  onClose={() => setExportMenuOpen(false)}
                  className="tlpanel__export-menu"
                  placement="bottom"
                >
                  <button
                    type="button"
                    className="tlpanel__cell-menu-item"
                    data-testid="tl-export-csv"
                    onClick={() => { void exportAll("csv"); }}
                  >
                    {t("tasklist.export.csv")}
                  </button>
                  <button
                    type="button"
                    className="tlpanel__cell-menu-item"
                    data-testid="tl-export-md"
                    onClick={() => { void exportAll("md"); }}
                  >
                    {t("tasklist.export.md")}
                  </button>
                </AnchoredPopover>
              </div>

              {listError ? (
                <p className="settings-field__hint-line tlpanel__error-reason" role="alert" data-testid="tl-list-error">{listError}</p>
              ) : null}
              {!listError && sortedList && sortedList.limited ? (
                <p className="settings-field__hint-line" data-testid="tl-limited">
                  {t("tasklist.list.limited", { total: String(sortedList.total), n: String(sortedList.rows.length) })}
                </p>
              ) : null}

              {/* tl2047：0 命中同样渲染完整表头 + 空表体（与有数据同构，去
                  「没有命中的任务」文字说明行——表头列序与列宽在筛选切换时
                  不跳变）。查询在飞（list=null）仍不渲染表格；查询失败面
                  不变：loadList 失败时 list=null → sortedList=null → 表格
                  不渲染。tl2160 修正：listError 不再隐藏既有列表——此前
                  `!listError &&` 会把续载失败（tl2159 注释「不打断既有列表」
                  与实现不符的既有缺陷）与内联保存失败的整表藏掉。 */}
              {sortedList && (
                <TasklistVirtualTable
                  rows={sortedList.rows}
                  t={t}
                  sortAriaOf={sortAriaOf}
                  sortArrowOf={sortArrowOf}
                  sortHeaderTitle={sortHeaderTitle}
                  toggleSort={toggleSort}
                  onLoadMore={loadMore}
                  loadingMore={loadingMore}
                  onOpenDetail={openDetail}
                  writeAvailable={writeAvailable}
                  writeBlockedReason={writeProbe?.reason || ""}
                  onOpenCellMenu={openCellMenu}
                  versions={versions}
                />
              )}
            </>
          )}
        </div>
      </div>
      {/* tl2159 详情弹窗（详情列/标题双入口；挂在面板 backdrop 内层——面板
          Esc 处理器以 detailNumRef 判空让路，先关弹窗再关面板）。 */}
      {detailNum !== null && (
        <TasklistTaskModal
          num={detailNum}
          path={activePath}
          bindings={b}
          probe={writeProbe}
          onClose={closeDetail}
          onSaved={onDetailSaved}
        />
      )}
      {/* tl2160 第14项：内联下拉菜单（portal 到 body；点外/Esc 关闭由
          AnchoredPopover 承载，面板 Esc 以 cellMenuRef 判空让路防叠关）。 */}
      <AnchoredPopover
        open={cellMenu !== null}
        anchorRef={cellMenuAnchorRef}
        onClose={closeCellMenu}
        className="tlpanel__cell-menu"
        placement="bottom"
      >
        {cellMenu?.field === "status" && (
          <>
            {TASKLIST_STATUS_KEYS.map((s) => (
              <button
                key={s}
                type="button"
                className="tlpanel__cell-menu-item"
                data-testid={`tl-cell-menu-status-${s}`}
                onClick={() => { void cellSave(cellMenu.num, "status", s); }}
              >
                <span className={`tlpanel__status tlpanel__status--${s}`}>{tasklistStatusLabel(s, t)}</span>
                <span className="tlpanel__cell-menu-key">{s}</span>
              </button>
            ))}
          </>
        )}
        {cellMenu?.field === "priority" && (
          <>
            {["P0", "P1", "P2", "P3"].map((p) => (
              <button
                key={p}
                type="button"
                className="tlpanel__cell-menu-item"
                data-testid={`tl-cell-menu-prio-${p}`}
                onClick={() => { void cellSave(cellMenu.num, "priority", p); }}
              >
                <PrioLabel value={p} t={t} />
              </button>
            ))}
            <button
              type="button"
              className="tlpanel__cell-menu-item"
              data-testid="tl-cell-menu-prio-clear"
              onClick={() => { void cellSave(cellMenu.num, "priority", ""); }}
            >
              {t("tasklist.cell.clearPrio")}
            </button>
          </>
        )}
        {/* tl2420：目标版本下拉（versions 全量；released 置灰=锁定，tl.py 亦拒）。
            versions 空（旧库/加载失败）→ 仅「未排期」单项可用。 */}
        {cellMenu?.field === "target" && (
          <>
            {versions.map((v) => (
              <button
                key={v.pack}
                type="button"
                className="tlpanel__cell-menu-item"
                data-testid={`tl-cell-menu-target-${v.pack}`}
                disabled={v.status === "released"}
                title={v.status === "released"
                  ? `${v.version || t("tasklist.cell.versionPending")} · ${t("tasklist.cell.releasedLocked")}`
                  : (v.version || t("tasklist.cell.planned"))}
                onClick={() => { void cellSave(cellMenu.num, "target", String(v.pack)); }}
              >
                <span>{t("tasklist.cell.targetPack", { pack: v.pack })}</span>
                <span className="tlpanel__cell-menu-key">{v.status === "released" ? t("tasklist.cell.released") : ""}</span>
              </button>
            ))}
            <button
              type="button"
              className="tlpanel__cell-menu-item"
              data-testid="tl-cell-menu-target-clear"
              onClick={() => { void cellSave(cellMenu.num, "target", "clear"); }}
            >
              {t("tasklist.cell.targetNone")}
            </button>
          </>
        )}
      </AnchoredPopover>
      {/* tl2160 第10项：新建任务表单（tl.py add 通道；title/domain/prio
          必填——tl.py 20261205 令；body 可选）。
          tl2292 返修：①领域改下拉（已有领域去重 + 「自定义…」展开文本输入，
          无常驻自由文本直写）；②优先级控件=任务列表同款 PrioLabel 徽章
          （tlpanel__prio--p0..p3 同源 class）；③状态可选三态（徽章样式同
          任务列表状态列，文案走 locale）；④Esc 递进：下拉→表单→面板。 */}
      {createOpen && (
        <div className="tlpanel__detail-backdrop" data-testid="tl-create-backdrop">
          <div className="tlpanel__detail tlpanel__create" role="dialog" aria-modal="true" aria-label={t("tasklist.create.open")} data-testid="tl-create-modal">
            <div className="tlpanel__detail-head">
              <span className="tlpanel__detail-title">{t("tasklist.create.title")}</span>
              <span className="res-panel__spacer" />
              <button type="button" className="palette__esc" onClick={() => { setCreateOpen(false); setCreateError(""); resetCreateUi(); }} aria-label={t("tasklist.close")} data-testid="tl-create-close">
                <X size={13} />
              </button>
            </div>
            <div className="tlpanel__detail-body">
              <div className="tlpanel__detail-form">
                <label className="tlpanel__detail-field">
                  <span>{t("tasklist.list.col.title")} *</span>
                  <input data-testid="tl-create-f-title" value={createForm.title}
                    onChange={(e) => setCreateForm({ ...createForm, title: e.target.value })} />
                </label>
                <div className="tlpanel__detail-fieldrow">
                  <label className="tlpanel__detail-field">
                    <span>{t("tasklist.list.col.domain")} *</span>
                    {createDomainCustom ? (
                      <span className="tlpanel__create-custom">
                        <input data-testid="tl-create-f-domain" value={createForm.domain}
                          placeholder={t("tasklist.create.domainPlaceholder")}
                          onChange={(e) => setCreateForm({ ...createForm, domain: e.target.value })} />
                        <button type="button" className="tlpanel__create-custom-back" data-testid="tl-create-domain-back"
                          title={t("tasklist.create.domainBack")} aria-label={t("tasklist.create.domainBack")}
                          onClick={() => { setCreateDomainCustom(false); setCreateForm({ ...createForm, domain: "" }); }}>
                          <X size={12} />
                        </button>
                      </span>
                    ) : (
                      <button type="button" ref={createDomainBtnRef} className="tlpanel__create-select"
                        data-testid="tl-create-domain-btn" aria-haspopup="listbox"
                        aria-expanded={createMenu === "domain"}
                        title={createForm.domain || t("tasklist.create.domainPick")}
                        onClick={() => toggleCreateMenu("domain")}>
                        <span className="tlpanel__create-select__value">{createForm.domain || "—"}</span>
                        <span className="tlpanel__create-select__caret" aria-hidden="true">▼</span>
                      </button>
                    )}
                  </label>
                  <div className="tlpanel__detail-field tlpanel__detail-field--ctl">
                    <span>{t("tasklist.list.col.priority")} *</span>
                    <button type="button" ref={createPrioBtnRef} className="tlpanel__create-select"
                      data-testid="tl-create-prio-btn" aria-haspopup="listbox"
                      aria-expanded={createMenu === "prio"}
                      title={t("tasklist.create.prioPick")}
                      onClick={() => toggleCreateMenu("prio")}>
                      {createForm.priority
                        ? <PrioLabel value={createForm.priority} t={t} />
                        : <span className="tlpanel__create-select__empty">—</span>}
                      <span className="tlpanel__create-select__caret" aria-hidden="true">▼</span>
                    </button>
                  </div>
                  <div className="tlpanel__detail-field tlpanel__detail-field--ctl">
                    <span>{t("tasklist.list.col.status")}</span>
                    <button type="button" ref={createStatusBtnRef} className="tlpanel__create-select"
                      data-testid="tl-create-status-btn" aria-haspopup="listbox"
                      aria-expanded={createMenu === "status"}
                      title={t("tasklist.create.statusPick")}
                      onClick={() => toggleCreateMenu("status")}>
                      <span className={`tlpanel__status tlpanel__status--${createForm.status}`}>
                        {tasklistStatusLabel(createForm.status, t)}
                      </span>
                      <span className="tlpanel__create-select__caret" aria-hidden="true">▼</span>
                    </button>
                  </div>
                </div>
                <label className="tlpanel__detail-field">
                  <span>{t("tasklist.detail.body")}</span>
                  <textarea data-testid="tl-create-f-body" rows={10} value={createForm.body}
                    onChange={(e) => setCreateForm({ ...createForm, body: e.target.value })} />
                </label>
                {createError && (
                  <p className="settings-field__hint-line tlpanel__error-reason" role="alert" data-testid="tl-create-error">{createError}</p>
                )}
                <div className="tlpanel__create-actions">
                  <button type="button" className="btn btn--primary btn--sm" data-testid="tl-create-submit"
                    disabled={createSaving || !createForm.title.trim() || !createForm.domain.trim() || !createForm.priority}
                    title={!createForm.title.trim() || !createForm.domain.trim() || !createForm.priority ? t("tasklist.create.required") : undefined}
                    onClick={() => { void createSubmit(); }}>
                    {t("tasklist.detail.save")}
                  </button>
                  <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-create-cancel"
                    disabled={createSaving}
                    onClick={() => { setCreateOpen(false); setCreateError(""); resetCreateUi(); }}>
                    {t("tasklist.detail.cancel")}
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      )}
      {/* tl2292：新建表单三个下拉（AnchoredPopover portal 到 body，挂在
          createOpen 块内随表单卸载；互斥单开；Esc 由 popover 自身 window 级
          handler 先消费，面板级 handler 判空兜底只关下拉不关表单）。 */}
      <AnchoredPopover open={createOpen && createMenu === "domain"} anchorRef={createDomainBtnRef}
        onClose={closeCreateMenus} className="tlpanel__cell-menu" placement="flip">
        <div role="listbox" aria-label={t("tasklist.list.col.domain")} data-testid="tl-create-domain-menu">
          {createDomainOptions.length === 0 && (
            <div className="tlpanel__create-menu-empty" data-testid="tl-create-domain-empty">
              {t("tasklist.create.domainEmpty")}
            </div>
          )}
          {createDomainOptions.map((d) => (
            <button key={d} type="button" role="option" aria-selected={createForm.domain === d}
              className="tlpanel__cell-menu-item" data-testid="tl-create-domain-opt" data-domain={d}
              title={d}
              onClick={() => { setCreateForm({ ...createForm, domain: d }); setCreateDomainCustom(false); closeCreateMenus(); }}>
              <span className="tlpanel__create-menu-domain">{d}</span>
            </button>
          ))}
          <button type="button" role="option" aria-selected={createDomainCustom}
            className="tlpanel__cell-menu-item" data-testid="tl-create-domain-custom"
            onClick={() => { setCreateDomainCustom(true); setCreateForm({ ...createForm, domain: "" }); closeCreateMenus(); }}>
            {t("tasklist.create.domainCustom")}
          </button>
        </div>
      </AnchoredPopover>
      <AnchoredPopover open={createOpen && createMenu === "prio"} anchorRef={createPrioBtnRef}
        onClose={closeCreateMenus} className="tlpanel__cell-menu" placement="flip">
        <div role="listbox" aria-label={t("tasklist.create.prioPick")} data-testid="tl-create-prio-menu">
          {["P0", "P1", "P2", "P3"].map((p) => (
            <button key={p} type="button" role="option" aria-selected={createForm.priority === p}
              className="tlpanel__cell-menu-item" data-testid={`tl-create-prio-opt-${p}`}
              onClick={() => { setCreateForm({ ...createForm, priority: p }); closeCreateMenus(); }}>
              {/* tl2292 同源断言面：此处 PrioLabel 与任务列表徽章同一出口，
                  class 契约 tlpanel__prio tlpanel__prio--p0..p3 完全一致。 */}
              <PrioLabel value={p} t={t} />
            </button>
          ))}
          <button type="button" role="option" aria-selected={createForm.priority === ""}
            className="tlpanel__cell-menu-item" data-testid="tl-create-prio-clear"
            onClick={() => { setCreateForm({ ...createForm, priority: "" }); closeCreateMenus(); }}>
            {t("tasklist.cell.clearPrio")}
          </button>
        </div>
      </AnchoredPopover>
      <AnchoredPopover open={createOpen && createMenu === "status"} anchorRef={createStatusBtnRef}
        onClose={closeCreateMenus} className="tlpanel__cell-menu" placement="flip">
        <div role="listbox" aria-label={t("tasklist.create.statusPick")} data-testid="tl-create-status-menu">
          {CREATE_STATUS_KEYS.map((s) => (
            <button key={s} type="button" role="option" aria-selected={createForm.status === s}
              className="tlpanel__cell-menu-item" data-testid={`tl-create-status-opt-${s}`}
              onClick={() => { setCreateForm({ ...createForm, status: s }); closeCreateMenus(); }}>
              {/* tl2292 同源断言面：状态徽章与任务列表状态列同一 class 契约。 */}
              <span className={`tlpanel__status tlpanel__status--${s}`}>{tasklistStatusLabel(s, t)}</span>
              <span className="tlpanel__cell-menu-key">{s}</span>
            </button>
          ))}
        </div>
      </AnchoredPopover>
    </div>
  );
}

/** tl2160 第12项 — watching 观察期徽章：起算日/进度/满两周提示。
 *  解析失败（note 无「观察期」字段或格式非法）→ null → 零渲染零报错。 */
function WatchPeriodBadge({ note, t }: { note: string; t: ReturnType<typeof useT> }) {
  const wp = useMemo(() => parseTasklistWatchPeriod(note), [note]);
  if (!wp) return null;
  return (
    <span
      className={`tlpanel__watch${wp.windowDone ? " tlpanel__watch--done" : ""}`}
      data-testid="tl-watch-badge"
      title={wp.end ? `${wp.start} → ${wp.end}` : wp.start}
    >
      {wp.windowDone
        ? t("tasklist.watch.done", { start: wp.start, days: String(wp.elapsedDays) })
        : t("tasklist.watch.progress", { start: wp.start, days: String(wp.elapsedDays) })}
    </span>
  );
}

function TasklistVirtualTable({
  rows,
  t,
  sortAriaOf,
  sortArrowOf,
  sortHeaderTitle,
  toggleSort,
  onLoadMore,
  loadingMore,
  onOpenDetail,
  writeAvailable,
  writeBlockedReason,
  onOpenCellMenu,
  versions,
}: {
  rows: TasklistTaskRow[];
  t: ReturnType<typeof useT>;
  sortAriaOf: (key: "num" | "priority" | "created") => "ascending" | "descending" | undefined;
  sortArrowOf: (key: "num" | "priority" | "created") => string;
  sortHeaderTitle: (key: "num" | "priority" | "created", label: string) => string;
  toggleSort: (key: "num" | "priority" | "created") => void;
  /** tl2159 懒加载：滚动到底触发续载下一批。 */
  onLoadMore: () => void;
  loadingMore: boolean;
  /** tl2159 详情弹窗入口（详情列按钮 + 标题点击双入口）。 */
  onOpenDetail: (num: number) => void;
  /** tl2160 第14项：写通道可用才开放内联下拉（护栏1 只读降级）。 */
  writeAvailable: boolean;
  writeBlockedReason: string;
  onOpenCellMenu: (num: number, field: "status" | "priority" | "target", anchor: HTMLElement) => void;
  /** tl2420：versions 全量（行内目标版本 tooltip 的版本串/锁定态来源）。 */
  versions: TasklistVersion[];
}) {
  const tableWrapRef = useRef<HTMLDivElement>(null);
  const rowVirtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => tableWrapRef.current,
    estimateSize: () => TASKLIST_ESTIMATED_ROW_HEIGHT,
    getItemKey: (index) => rows[index]?.num ?? index,
    overscan: TASKLIST_OVERSCAN,
    initialRect: TASKLIST_INITIAL_RECT,
    observeElementRect: TASKLIST_OBSERVE_RECT,
    measureElement: TASKLIST_MEASURE_ELEMENT,
  });
  const virtualRows = rowVirtualizer.getVirtualItems();
  const virtualTotalSize = rowVirtualizer.getTotalSize();
  const virtualPaddingTop = virtualRows.length > 0 ? virtualRows[0].start : 0;
  const virtualPaddingBottom = virtualRows.length > 0
    ? Math.max(0, virtualTotalSize - virtualRows[virtualRows.length - 1].end)
    : 0;

  // tl2159 懒加载续载：滚动到距底 <2 行高度即触发（~68px 阈值）；onLoadMore
  // 自带重入闸（busy ref）+ limited 判空，这里只管“到底”信号。
  const onScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const el = e.currentTarget;
      if (el.scrollTop + el.clientHeight >= el.scrollHeight - 68) {
        onLoadMore();
      }
    },
    [onLoadMore],
  );

  return (
    <div
      ref={tableWrapRef}
      className="tlpanel__table-wrap"
      data-testid="tl-table"
      data-virtualized="true"
      data-virtual-total={rows.length}
      onScroll={onScroll}
    >
      <table className="tlpanel__table">
        <thead>
          <tr>
            <th aria-sort={sortAriaOf("num")}>
              <button type="button" className="tlpanel__sort" data-testid="tl-sort-num"
                title={sortHeaderTitle("num", t("tasklist.list.col.num"))}
                onClick={() => toggleSort("num")}>
                {t("tasklist.list.col.num")}
                <span className="tlpanel__sort-arrow" aria-hidden="true">{sortArrowOf("num")}</span>
              </button>
            </th>
            <th>{t("tasklist.list.col.status")}</th>
            <th aria-sort={sortAriaOf("priority")}>
              <button type="button" className="tlpanel__sort" data-testid="tl-sort-priority"
                title={sortHeaderTitle("priority", t("tasklist.list.col.priority"))}
                onClick={() => toggleSort("priority")}>
                {t("tasklist.list.col.priority")}
                <span className="tlpanel__sort-arrow" aria-hidden="true">{sortArrowOf("priority")}</span>
              </button>
            </th>
            <th>{t("tasklist.list.col.domain")}</th>
            <th>{t("tasklist.list.col.title")}</th>
            <th aria-sort={sortAriaOf("created")}>
              <button type="button" className="tlpanel__sort" data-testid="tl-sort-created"
                title={sortHeaderTitle("created", t("tasklist.list.col.created"))}
                onClick={() => toggleSort("created")}>
                {t("tasklist.list.col.created")}
                <span className="tlpanel__sort-arrow" aria-hidden="true">{sortArrowOf("created")}</span>
              </button>
            </th>
            <th>{t("tasklist.list.col.done")}</th>
            {/* tl2420：目标版本列（行内下拉编辑；旧库全为未排期）。 */}
            <th>{t("tasklist.list.col.target")}</th>
            {/* tl2159：详情列——点击开详情弹窗（与标题点击双入口）。 */}
            <th>{t("tasklist.list.col.detail")}</th>
          </tr>
        </thead>
        <tbody>
          {virtualPaddingTop > 0 && (
            <tr aria-hidden="true" className="tlpanel__virtual-spacer">
              <td colSpan={9} style={{ height: virtualPaddingTop, padding: 0, border: 0 }} />
            </tr>
          )}
          {virtualRows.map((virtualRow) => {
            const row = rows[virtualRow.index];
            if (!row) return null;
            return (
              <tr
                key={row.num}
                data-index={virtualRow.index}
                ref={rowVirtualizer.measureElement}
                data-testid={`tl-row-${row.num}`}
              >
                <td className="tlpanel__num">{row.num}</td>
                <td className="tlpanel__cell-editable">
                  {/* tl2160 第14项：状态单元格点击弹下拉（Excel 式内联编辑；
                      写通道不可用退纯文本——护栏1 只读降级）。 */}
                  {writeAvailable ? (
                    <button
                      type="button"
                      className={`tlpanel__status tlpanel__status--${row.status} tlpanel__cell-btn`}
                      data-testid={`tl-cell-status-${row.num}`}
                      title={t("tasklist.cell.editHint")}
                      onClick={(e) => onOpenCellMenu(row.num, "status", e.currentTarget)}
                    >
                      {tasklistStatusLabel(row.status, t)}
                    </button>
                  ) : (
                    <span
                      className={`tlpanel__status tlpanel__status--${row.status}`}
                      title={writeBlockedReason}
                    >
                      {tasklistStatusLabel(row.status, t)}
                    </span>
                  )}
                </td>
                <td className="tlpanel__cell-editable">
                  {writeAvailable ? (
                    <button
                      type="button"
                      className="tlpanel__cell-btn"
                      data-testid={`tl-cell-prio-${row.num}`}
                      title={t("tasklist.cell.editHint")}
                      onClick={(e) => onOpenCellMenu(row.num, "priority", e.currentTarget)}
                    >
                      <PrioLabel value={row.priority} t={t} fallback="—" />
                    </button>
                  ) : (
                    <PrioLabel value={row.priority} t={t} fallback="—" />
                  )}
                </td>
                <td>{row.domain || "—"}</td>
                <td className="tlpanel__title-cell">
                  {/* tl2159：标题即详情入口（按钮化保可达性；note 仍纯展示）。 */}
                  <button type="button" className="tlpanel__title-link" data-testid={`tl-title-${row.num}`}
                    title={row.title}
                    onClick={() => onOpenDetail(row.num)}>
                    {row.title}
                  </button>
                  {row.leftover ? <span className="tlpanel__note">{t("tasklist.list.note.leftover", { note: row.leftover })}</span> : null}
                  {row.blockReason ? <span className="tlpanel__note">{t("tasklist.list.note.blocked", { note: row.blockReason })}</span> : null}
                  {/* tl2160 第12项：watching 观察期显示（note 解析失败零渲染
                      零报错；满 14 天提示可升 verified）。 */}
                  {row.status === "watching" && (
                    <WatchPeriodBadge note={row.note} t={t} />
                  )}
                </td>
                <td className="tlpanel__date">{row.createdAt || "—"}</td>
                <td className="tlpanel__date">{row.doneAt || "—"}</td>
                <td className="tlpanel__cell-editable">
                  {/* tl2420：目标版本单元格（写通道可用=按钮弹版本下拉；否则纯文本）。 */}
                  {writeAvailable ? (
                    <button
                      type="button"
                      className="tlpanel__cell-btn"
                      data-testid={`tl-cell-target-${row.num}`}
                      title={t("tasklist.cell.editHint")}
                      onClick={(e) => onOpenCellMenu(row.num, "target", e.currentTarget)}
                    >
                      {tasklistTargetLabel(row.targetPack ?? 0, versions, t)}
                    </button>
                  ) : (
                    <span title={writeBlockedReason}>
                      {tasklistTargetLabel(row.targetPack ?? 0, versions, t)}
                    </span>
                  )}
                </td>
                <td>
                  <button type="button" className="btn btn--secondary btn--sm tlpanel__detail-btn" data-testid={`tl-detail-${row.num}`}
                    onClick={() => onOpenDetail(row.num)}>
                    {t("tasklist.list.col.detail")}
                  </button>
                </td>
              </tr>
            );
          })}
          {virtualPaddingBottom > 0 && (
            <tr aria-hidden="true" className="tlpanel__virtual-spacer">
              <td colSpan={9} style={{ height: virtualPaddingBottom, padding: 0, border: 0 }} />
            </tr>
          )}
        </tbody>
      </table>
      {loadingMore && (
        <p className="settings-field__hint-line" data-testid="tl-loading-more">{t("tasklist.list.loadingMore")}</p>
      )}
    </div>
  );
}

function StatCard({ label, value, tone }: { label: string; value: number; tone?: "pending" | "done" | "cancelled" }) {
  return (
    <div className={`tlpanel__card${tone ? ` tlpanel__card--${tone}` : ""}`}>
      <span className="tlpanel__card-value">{value}</span>
      <span className="tlpanel__card-label">{label}</span>
    </div>
  );
}

/** tl2281 — 饼形态渲染：conic-gradient 盘面（纯 CSS，零图表库依赖）+ 图例。
 *  tl2281 R1 四点：①盘面放大（150px，卡片高度允许的合理上限）；②布局改
 *  「饼居中 + 图例分列两侧」（grid 三列，扇形多时两列均分不空旷）；③图例
 *  完整「名称+数值」且色槽与扇区一一对应；④hover 双向联动——悬停图例行 ↔
 *  对应扇区高亮（其余降透明度）、悬停扇区 ↔ 图例行高亮 + tooltip（名称+数值）。
 *  高亮实现=主盘面降透明度 + 顶层只涂单片的高亮层（buildTasklistPieHotGradient，
 *  停靠边界与主 gradient 同源），扇区命中=盘面坐标→角度→下标（纯函数）。
 *  仍不做点击分片筛选（non-goal 不变）。空数据集（总和 0）渲染空态素盘。 */
function DistPie({
  model,
  testId,
  ariaLabel,
  renderLabel,
}: {
  model: TasklistPieModel;
  testId: string;
  ariaLabel: string;
  renderLabel: (key: string) => ReactNode;
}) {
  const [hot, setHot] = useState<number | null>(null);
  const [tipPos, setTipPos] = useState<{ x: number; y: number } | null>(null);
  const hotValid = hot !== null && hot >= 0 && hot < model.slices.length;
  const hotSlice = hotValid ? model.slices[hot] : null;
  // 图例两列均分：左列取前半（向上取整），扇形多时左右不失衡。
  const leftCount = Math.ceil(model.slices.length / 2);
  const leftSlices = model.slices.slice(0, leftCount);
  const rightSlices = model.slices.slice(leftCount);
  const stageRef = useRef<HTMLDivElement | null>(null);

  const renderLegend = (slices: typeof leftSlices, offset: number, side: "left" | "right") => (
    <ul className={`tlpanel__pie-legend tlpanel__pie-legend--${side}`}>
      {slices.map((slice, i) => {
        const index = offset + i;
        const isHot = hotValid && hot === index;
        return (
          <li
            className={`tlpanel__pie-legend-item${isHot ? " tlpanel__pie-legend-item--hot" : ""}`}
            key={slice.key || "__unlabeled__"}
            data-testid={`tl-pie-${testId}-legend-${index}`}
            onMouseEnter={() => setHot(index)}
            onMouseLeave={() => setHot((prev) => (prev === index ? null : prev))}
          >
            <span aria-hidden="true" className="tlpanel__pie-swatch" style={{ background: `var(${slice.colorVar})` }} />
            <span className="tlpanel__pie-legend-label">{renderLabel(slice.key)}</span>
            <span className="tlpanel__pie-legend-count">{slice.count}</span>
          </li>
        );
      })}
    </ul>
  );

  // 扇区 hover 命中：盘面坐标 → 角度 → 下标（jsdom 无布局，矩形由运行时注入）。
  const handleDiscMove = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (!model.gradient || model.slices.length === 0) return;
    const disc = e.currentTarget;
    const rect = disc.getBoundingClientRect();
    const deg = tasklistPieAngleFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2, e.clientX, e.clientY);
    setHot(tasklistPieIndexAtAngle(model.slices, deg));
    const stage = stageRef.current;
    const stageRect = stage?.getBoundingClientRect();
    if (stageRect) setTipPos({ x: e.clientX - stageRect.left, y: e.clientY - stageRect.top });
  };
  const clearHot = () => {
    setHot(null);
    setTipPos(null);
  };

  return (
    <div className="tlpanel__pie" data-testid={`tl-pie-${testId}`}>
      {renderLegend(leftSlices, 0, "left")}
      <div className="tlpanel__pie-stage" ref={stageRef}>
        <div
          className={`tlpanel__pie-disc${model.gradient ? "" : " tlpanel__pie-disc--empty"}${hotValid ? " tlpanel__pie-disc--dim" : ""}`}
          role="img"
          aria-label={ariaLabel}
          style={model.gradient ? { background: model.gradient } : undefined}
          onMouseMove={handleDiscMove}
          onMouseLeave={clearHot}
        />
        {/* hover 高亮层：只涂 hot 片满色，盖在降透明度主盘上=双向联动可视面。
            data-hot-index=破坏即红断言锚（图例↔扇区 DOM 级对应）。 */}
        {hot !== null && hot >= 0 && hot < model.slices.length ? (
          <div
            aria-hidden="true"
            className="tlpanel__pie-hot"
            data-hot-index={hot}
            style={{ background: buildTasklistPieHotGradient(model.slices, hot) }}
          />
        ) : null}
        {/* tooltip（悬停扇区时）：名称 + 数值。 */}
        {hotSlice && tipPos ? (
          <div
            className="tlpanel__pie-tip"
            role="status"
            data-testid={`tl-pie-${testId}-tip`}
            style={{ left: tipPos.x, top: tipPos.y }}
          >
            {renderLabel(hotSlice.key)}
            <span className="tlpanel__pie-tip-count">{hotSlice.count}</span>
          </div>
        ) : null}
      </div>
      {renderLegend(rightSlices, leftCount, "right")}
    </div>
  );
}
