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

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Activity, ExternalLink, RefreshCw, RotateCcw, Settings2, X } from "lucide-react";
import { createSafeMeasureElement, createSafeObserveElementRect } from "../lib/virtualViewport";
import { Tooltip } from "./Tooltip";
import {
  app,
  type TasklistBoardOpenResult,
  type TasklistCount,
  type TasklistOverview,
  type TasklistQueryFilters,
  type TasklistQueryResult,
  type TasklistTaskRow,
  type TasklistWriteProbe,
} from "../lib/bridge";
import type { SettingsView } from "../lib/settingsViewTypes";
import type { ProjectNode, TabMeta } from "../lib/types";
import { findProjectNodeForTab } from "../lib/tabHoverCard";
import {
  clearTasklistFilters,
  hasActiveTasklistFilters,
  normalizeTasklistFilters,
  readTasklistFilters,
  writeTasklistFilters,
} from "../lib/tasklistFilterMemory";
import {
  readTasklistView,
  writeTasklistView,
  type TasklistSortDir,
  type TasklistSortKey,
  type TasklistTab,
  type TasklistViewState,
} from "../lib/tasklistViewMemory";
import { useAppNavigationStore } from "../store/appNavigation";
import { useT } from "../lib/i18n";
import { useMountTransition } from "../lib/useMountTransition";
import { SEARCH_HISTORY_TASKLIST_STORAGE_KEY } from "../lib/searchHistory";
import { useSearchHistoryField } from "../lib/useSearchHistoryField";
import { SearchHistoryMenu } from "./SearchHistoryMenu";
import { TASKLIST_STATUS_KEYS, tasklistStatusLabel } from "../lib/tasklistStatus";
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
  /** tl1907: 可选项目树注入缝；缺省时 fixture 保持全局默认语义（1746 harness 零变化）。 */
  listProjectTree?(): Promise<ProjectNode[]>;
}

const REAL_BINDINGS: TasklistPanelBindings = {
  getOverview: (path, refresh) => app.GetTasklistOverview(path, refresh),
  queryTasks: (path, filters) => app.QueryTasks(path, filters),
  settings: () => app.Settings(),
  openBoard: (path) => app.OpenTasklistBoard(path),
  getTaskDetail: (path, num) => app.GetTasklistTaskDetail(path, num),
  saveTask: (req) => app.SaveTasklistTask(req),
  probeWrite: () => app.ProbeTasklistWrite(),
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
  const { mounted, status } = useMountTransition(open, 200);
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
  // tl2159 详情弹窗：detailNum 非空即弹窗开着（详情列/标题双入口）；Esc 让
  // 路由——面板 Esc 处理器见 detailNumRef 判空跳过，先关弹窗再关面板。
  const [detailNum, setDetailNum] = useState<number | null>(null);
  const detailNumRef = useRef<number | null>(null);
  // tl2159 护栏1：面板加载时探测 python+tl.py；不可用 → 弹窗编辑按钮置灰
  // （title 带原因），面板其余功能不受影响（优雅降级）。
  const [writeProbe, setWriteProbe] = useState<TasklistWriteProbe | null>(null);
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

  // tl2159 保存成功回调：重拉总览 + 列表（首批），批次内立即可见。
  const onDetailSaved = useCallback(() => {
    void loadOverview(true);
    if (tab === "list") void loadList();
  }, [loadOverview, loadList, tab]);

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
  // 让路（弹窗自己的捕获级 Esc 先关弹窗）。
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        if (detailNumRef.current !== null) return;
        e.preventDefault();
        onClose();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  const onBackdropPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (e.target === e.currentTarget) onClose();
    },
    [onClose],
  );

  // tl1775「浏览器打开」：交给 Go 侧 shell 打开（cmd start 后台化，面板不阻塞）；
  // 过期只在面板提示（不自动跑 export——子进程生命周期不在本期）。
  const openBoard = useCallback(async () => {
    try {
      const res = await b.openBoard(activePath);
      if (!mountedRef.current) return;
      if (res.error) {
        setBoardHint({ kind: "error", text: res.error });
      } else if (res.stale) {
        setBoardHint({ kind: "stale", text: t("tasklist.board.stale") });
      } else {
        setBoardHint(null);
      }
    } catch (err) {
      if (!mountedRef.current) return;
      setBoardHint({ kind: "error", text: err instanceof Error ? err.message : String(err) });
    }
  }, [b, activePath, t]);

  const maxStatus = useMemo(() => Math.max(1, ...(overview?.byStatus ?? []).map((c) => c.count)), [overview]);
  const maxDomain = useMemo(() => Math.max(1, ...(overview?.openByDomain ?? []).map((c) => c.count)), [overview]);
  const maxPrio = useMemo(() => Math.max(1, ...(overview?.openByPriority ?? []).map((c) => c.count)), [overview]);
  const priorityOptions = useMemo(() => {
    const base = (overview?.byPriority ?? []).map((c) => c.key).filter((k) => k !== "");
    return filters.priority && !base.includes(filters.priority) ? [filters.priority, ...base] : base;
  }, [overview, filters.priority]);
  const domainOptions = useMemo(() => {
    const base = (overview?.byDomain ?? []).map((c) => c.key).filter((k) => k !== "");
    return filters.domain && !base.includes(filters.domain) ? [filters.domain, ...base] : base;
  }, [overview, filters.domain]);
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
          <span className="res-panel__spacer" />
          {overview && (
            <span className="wf-panel__runstate res-panel__tick" data-testid="tl-cached">
              {overview.cached ? t("tasklist.cached") : new Date(Date.parse(overview.generatedAt) || Date.now()).toLocaleTimeString()}
            </span>
          )}
          <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-refresh"
            title={t("tasklist.refresh")} onClick={() => { void loadOverview(true); if (tab === "list") void loadList(); }}>
            <RefreshCw size={13} />
            {t("tasklist.refresh")}
          </button>
          {/* tl1775：一键在系统默认浏览器打开 tl.py export 静态看板。 */}
          <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-open-board"
            title={t("tasklist.board.open")} onClick={() => { void openBoard(); }}>
            <ExternalLink size={13} />
            {t("tasklist.board.open")}
          </button>
          <button type="button" className="palette__esc" onClick={onClose} aria-label={t("tasklist.close")}>
            <X size={13} />
          </button>
        </div>

        <div className="res-panel__body">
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
                <button type="button" className="btn btn--secondary btn--small" onClick={() => void loadOverview(true)}>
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
                <h3 className="res-panel__section-title">{t("tasklist.overview.statusDist")}</h3>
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
              </section>

              <section className="res-panel__section">
                <h3 className="res-panel__section-title">{t("tasklist.overview.domainDist")}</h3>
                {(overview.openByDomain.length === 0) ? (
                  <p className="settings-field__hint-line">{t("tasklist.overview.emptyOpen")}</p>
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
                <h3 className="res-panel__section-title">{t("tasklist.overview.prioDist")}</h3>
                {(overview.openByPriority.length === 0) ? (
                  <p className="settings-field__hint-line">{t("tasklist.overview.emptyOpen")}</p>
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
                <select value={filters.status ?? ""} data-testid="tl-status-filter"
                  onChange={(e) => updateFilter({ status: e.target.value })}>
                  <option value="">{t("tasklist.list.allStatuses")}</option>
                  {TASKLIST_STATUS_KEYS.map((key) => (
                    <option key={key} value={key}>{t(`tasklist.status.${key}`)}</option>
                  ))}
                </select>
                <select value={filters.priority ?? ""} data-testid="tl-priority-filter"
                  onChange={(e) => updateFilter({ priority: e.target.value })}>
                  <option value="">{t("tasklist.list.allPriorities")}</option>
                  {priorityOptions.map((key) => (
                    <option key={key} value={key}>{key}</option>
                  ))}
                </select>
                <select value={filters.domain ?? ""} data-testid="tl-domain-filter"
                  onChange={(e) => updateFilter({ domain: e.target.value })}>
                  <option value="">{t("tasklist.list.allDomains")}</option>
                  {domainOptions.map((key) => (
                    <option key={key} value={key}>{key}</option>
                  ))}
                </select>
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
                  不跳变）。查询在飞（list=null）与查询失败（listError）仍
                  不渲染表格，行为同前。 */}
              {!listError && sortedList && (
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
    </div>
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
            {/* tl2159：详情列——点击开详情弹窗（与标题点击双入口）。 */}
            <th>{t("tasklist.list.col.detail")}</th>
          </tr>
        </thead>
        <tbody>
          {virtualPaddingTop > 0 && (
            <tr aria-hidden="true" className="tlpanel__virtual-spacer">
              <td colSpan={8} style={{ height: virtualPaddingTop, padding: 0, border: 0 }} />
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
                <td>
                  <span className={`tlpanel__status tlpanel__status--${row.status}`}>
                    {tasklistStatusLabel(row.status, t)}
                  </span>
                </td>
                <td><PrioLabel value={row.priority} t={t} fallback="—" /></td>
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
                </td>
                <td className="tlpanel__date">{row.createdAt || "—"}</td>
                <td className="tlpanel__date">{row.doneAt || "—"}</td>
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
              <td colSpan={8} style={{ height: virtualPaddingBottom, padding: 0, border: 0 }} />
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
