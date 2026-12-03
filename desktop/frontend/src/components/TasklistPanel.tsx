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
import { Activity, ExternalLink, RefreshCw, RotateCcw, Settings2, X } from "lucide-react";
import { Tooltip } from "./Tooltip";
import {
  app,
  type TasklistBoardOpenResult,
  type TasklistCount,
  type TasklistOverview,
  type TasklistQueryFilters,
  type TasklistQueryResult,
  type TasklistTaskRow,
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
import { useAppNavigationStore } from "../store/appNavigation";
import { useT } from "../lib/i18n";
import { useMountTransition } from "../lib/useMountTransition";

/** 数据通道注入缝：harness 传 fixture；生产不传 = 真实 bridge（行为零变化）。 */
export interface TasklistPanelBindings {
  getOverview(path: string, refresh: boolean): Promise<TasklistOverview>;
  queryTasks(path: string, filters: TasklistQueryFilters): Promise<TasklistQueryResult>;
  /** 面板每次打开读一次设置快照拿 tasklistDbPath（方案 §三.2：免重启动态）。 */
  settings(): Promise<SettingsView>;
  /** tl1775: 在系统默认浏览器打开 tl.py export 静态看板（tasklist.html）。 */
  openBoard(path: string): Promise<TasklistBoardOpenResult>;
  /** tl1907: 可选项目树注入缝；缺省时 fixture 保持全局默认语义（1746 harness 零变化）。 */
  listProjectTree?(): Promise<ProjectNode[]>;
}

const REAL_BINDINGS: TasklistPanelBindings = {
  getOverview: (path, refresh) => app.GetTasklistOverview(path, refresh),
  queryTasks: (path, filters) => app.QueryTasks(path, filters),
  settings: () => app.Settings(),
  openBoard: (path) => app.OpenTasklistBoard(path),
};

/** tl.py 的 8 态（固定序；状态分布按此展示）。 */
const STATUS_KEYS = ["pending", "in_progress", "partial", "watching", "blocked", "done", "verified", "cancelled"] as const;

/** 8 态 → 三语字典键（显式映射；t() 的 DictKey 是逐键验字典的 union，
 * 模板字面量动态键类型过不了——显式表既类型安全又保未知态原样展示）。 */
const STATUS_DICT: Record<string, "tasklist.status.pending" | "tasklist.status.in_progress" | "tasklist.status.partial" | "tasklist.status.watching" | "tasklist.status.blocked" | "tasklist.status.done" | "tasklist.status.verified" | "tasklist.status.cancelled"> = {
  pending: "tasklist.status.pending",
  in_progress: "tasklist.status.in_progress",
  partial: "tasklist.status.partial",
  watching: "tasklist.status.watching",
  blocked: "tasklist.status.blocked",
  done: "tasklist.status.done",
  verified: "tasklist.status.verified",
  cancelled: "tasklist.status.cancelled",
};

function statusLabel(status: string, t: ReturnType<typeof useT>): string {
  const key = STATUS_DICT[status];
  return key ? t(key) : status;
}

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
 * （空 / 遗留符号如 🟡）原样展示，无 tooltip。 */
function PrioLabel({ value, t, fallback }: { value: string; t: ReturnType<typeof useT>; fallback?: string }) {
  const key = PRIO_DICT[value.trim().toUpperCase()];
  if (!key) return <>{value || fallback || "—"}</>;
  return (
    <Tooltip label={t(key)} delay={300} side="top">
      <span className="tlpanel__prio">{value}</span>
    </Tooltip>
  );
}

type Tab = "overview" | "list";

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
  const [tab, setTab] = useState<Tab>("overview");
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
  // generation fence（ResourcePanel 同款）：面板关闭后过期回包零写入。
  const seqRef = useRef(0);
  const mountedRef = useRef(false);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      seqRef.current += 1;
    };
  }, []);

  const applyScope = useCallback((nextRoot: string) => {
    const restored = readTasklistFilters(nextRoot);
    selRootRef.current = nextRoot;
    filtersRef.current = restored;
    setSelRoot(nextRoot);
    setFilters(restored);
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

  // 组件保活跨开合（open: false -> true）时重新从 storage 同步当前作用域记忆。
  useEffect(() => {
    const wasOpen = wasOpenRef.current;
    wasOpenRef.current = open;
    if (!wasOpen && open) {
      const restored = readTasklistFilters(selRootRef.current);
      filtersRef.current = restored;
      setFilters(restored);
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
    const seq = ++seqRef.current;
    setLoadingOverview(true);
    try {
      const ov = await b.getOverview(activePath, refresh);
      if (!mountedRef.current || seq !== seqRef.current) return;
      setOverview(ov);
      setOverviewError("");
    } catch (err) {
      if (!mountedRef.current || seq !== seqRef.current) return;
      setOverview(null);
      setOverviewError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mountedRef.current && seq === seqRef.current) setLoadingOverview(false);
    }
  }, [b, activePath]);

  const loadList = useCallback(async () => {
    const seq = ++seqRef.current;
    try {
      const res = await b.queryTasks(activePath, filters);
      if (!mountedRef.current || seq !== seqRef.current) return;
      setList(res);
      setListError("");
    } catch (err) {
      if (!mountedRef.current || seq !== seqRef.current) return;
      setList(null);
      setListError(err instanceof Error ? err.message : String(err));
    }
  }, [b, activePath, filters]);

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

  // Esc 关闭（document 级；ResourcePanel 同款）。
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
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
              className={`set-seg__btn${tab === "overview" ? " set-seg__btn--on" : ""}`} onClick={() => setTab("overview")}>
              {t("tasklist.tab.overview")}
            </button>
            <button type="button" role="tab" aria-selected={tab === "list"} data-testid="tl-tab-list"
              className={`set-seg__btn${tab === "list" ? " set-seg__btn--on" : ""}`} onClick={() => setTab("list")}>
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
                  {STATUS_KEYS.map((key) => {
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
                <input
                  type="search"
                  className="tlpanel__search"
                  placeholder={t("tasklist.list.search")}
                  value={filters.search ?? ""}
                  data-testid="tl-search"
                  onChange={(e) => updateFilter({ search: e.target.value })}
                />
                <select value={filters.status ?? ""} data-testid="tl-status-filter"
                  onChange={(e) => updateFilter({ status: e.target.value })}>
                  <option value="">{t("tasklist.list.allStatuses")}</option>
                  {STATUS_KEYS.map((key) => (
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
              {!listError && list && list.rows.length === 0 ? (
                <p className="settings-field__hint-line" data-testid="tl-empty">{t("tasklist.list.empty")}</p>
              ) : null}
              {!listError && list && list.limited ? (
                <p className="settings-field__hint-line" data-testid="tl-limited">
                  {t("tasklist.list.limited", { total: String(list.total), n: String(list.rows.length) })}
                </p>
              ) : null}

              {list && list.rows.length > 0 && (
                <div className="tlpanel__table-wrap" data-testid="tl-table">
                  <table className="tlpanel__table">
                    <thead>
                      <tr>
                        <th>#</th>
                        <th>{t("tasklist.list.col.status")}</th>
                        <th>{t("tasklist.list.col.priority")}</th>
                        <th>{t("tasklist.list.col.domain")}</th>
                        <th>{t("tasklist.list.col.title")}</th>
                        <th>{t("tasklist.list.col.created")}</th>
                        <th>{t("tasklist.list.col.done")}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {list.rows.map((row: TasklistTaskRow) => (
                        <tr key={row.num} data-testid={`tl-row-${row.num}`}>
                          <td className="tlpanel__num">{row.num}</td>
                          <td>
                            <span className={`tlpanel__status tlpanel__status--${row.status}`}>
                              {statusLabel(row.status, t)}
                            </span>
                          </td>
                          <td><PrioLabel value={row.priority} t={t} fallback="—" /></td>
                          <td>{row.domain || "—"}</td>
                          <td className="tlpanel__title-cell">
                            {row.title}
                            {row.leftover ? <span className="tlpanel__note">{t("tasklist.list.note.leftover", { note: row.leftover })}</span> : null}
                            {row.blockReason ? <span className="tlpanel__note">{t("tasklist.list.note.blocked", { note: row.blockReason })}</span> : null}
                          </td>
                          <td className="tlpanel__date">{row.createdAt || "—"}</td>
                          <td className="tlpanel__date">{row.doneAt || "—"}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
        </div>
      </div>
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
