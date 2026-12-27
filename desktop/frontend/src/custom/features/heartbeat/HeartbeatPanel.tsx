import { ManagementPageShell } from "../../../components/ManagementPageShell";
import { useConfirmDialog } from "../../../components/ConfirmDialog";
import { useManagementT } from "../../../lib/managementLocale";
import { useAutomationDraftStore, automationDraftDirty, reconcileAutomationDraft } from "../../../store/automationDrafts";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronsUpDown,
  Circle,
  CirclePause,
  FolderTree,
  Heart,
  Lightbulb,
  List,
  MessageSquare,
  MoreHorizontal,
  Play,
  Plus,
  Search,
  Trash2,
  X,
} from "lucide-react";
import { app } from "../../../lib/bridge";
import { AnchoredPopover } from "../../../components/AnchoredPopover";
import { Tooltip } from "../../../components/Tooltip";
import {
  heartbeatListTasks,
  heartbeatMutateTasks,
  heartbeatTriggerNow,
  heartbeatGenerateID,
  heartbeatConfigError,
} from "./heartbeat.bridge";
import type { HeartbeatTask } from "./heartbeat.types";
import { useHeartbeatT, type HeartbeatTranslator } from "./heartbeat.i18n";
// 样式跟着组件走：App.tsx 通过 React.lazy 按需加载本组件，CSS 在此动态
// 静态导入：Vite 保证 CSS 在模块 evaluate 前注入 DOM，避免首次访问自动化页
// 无样式闪烁（FOUC）。node 单测通过 css-stub-register.mjs 的 loader hook 解析。
import "./heartbeat.css";
import { formatInterval, formatTaskNextRun, prepareTasksByNextRun, normalizeHeartbeatApproval, demoteAutoForHeartbeat, heartbeatTaskType, heartbeatTaskPriority, hasExplicitHeartbeatPriority, sortHeartbeatEntries, type HeartbeatApprovalMode, type HeartbeatSortMode, type HeartbeatTaskType, type HeartbeatPriority } from "./heartbeat.presentation";
import { useHeartbeatSessionDirectory, useHeartbeatBoundTopicLabel } from "./heartbeat.directory";
import { TaskEditor } from "./HeartbeatTaskEditor";
import { CirclePlaySolid } from "./HeartbeatShared";
export { changeHeartbeatFrequency, cronToInterval, heartbeatNextRunAt, intervalToCron, nextCycleRunAt, prepareTasksByNextRun } from "./heartbeat.presentation";
export { heartbeatBuildCycleInterval } from "./HeartbeatCycleEditor";
export { TaskEditor } from "./HeartbeatTaskEditor";
export { mergeEngineRunState } from "./HeartbeatShared";



// tl2172：类型徽章——一次性/固定次数/周期三类，全部由现有字段派生
// （maxRuns 1 / >1 / 0缺省），零新增存储。MaxRunsBadge 的 k/N 进度与
// 「已完成（已自动禁用）」终态并入固定次数徽章（替换而非并列，避免两枚
// 徽章堆叠）；周期任务此前不显示任何徽章，现在显示「周期」。
function TypeBadge({ task, t }: { task: HeartbeatTask; t: HeartbeatTranslator }) {
  const kind = heartbeatTaskType(task);
  const used = task.runsUsed ?? 0;
  const done = kind === "fixed" && !task.enabled && used >= (task.maxRuns ?? 0);
  const label = kind === "once"
    ? t("heartbeat.typeOnce")
    : kind === "fixed"
      ? t("heartbeat.maxRunsProgress", { used, max: task.maxRuns ?? 0 })
      : t("heartbeat.typeRecurring");
  const hint = kind === "once"
    ? t("heartbeat.typeOnceHint")
    : kind === "fixed"
      ? t("heartbeat.maxRunsHint")
      : t("heartbeat.typeRecurringHint");
  return (
    // tl2172 R1：不再借用 worktree-node__scope-tag——meta 行的 flatten 规则
    // （background:transparent/color:inherit）会把徽章拍平成纯灰文字（装机
    // 反馈 R1 根因）。徽章自持 lab-tier 同款 chip 基座，见 heartbeat.css。
    <span
      className={`heartbeat-type-badge heartbeat-type-badge--${kind}${done ? " heartbeat-type-badge--done" : ""}`}
      data-testid="heartbeat-type-badge"
      data-task-type={kind}
      title={hint}
    >
      {label}
      {done ? ` · ${t("heartbeat.maxRunsCompleted")}` : ""}
    </span>
  );
}

// tl2172：优先级徽章——仅显式设置了 P0-P3 的任务渲染（默认态视觉安静）；
// 空/缺省按 P2 参与筛选与排序但不显示徽章。文案用 P0-P3 原文（语言无关）。
function PriorityBadge({ task, t }: { task: HeartbeatTask; t: HeartbeatTranslator }) {
  if (!hasExplicitHeartbeatPriority(task)) return null;
  const priority = heartbeatTaskPriority(task);
  return (
    <span
      className={`heartbeat-priority-badge heartbeat-priority-badge--${priority.toLowerCase()}`}
      data-testid="heartbeat-priority-badge"
      title={t("heartbeat.priorityHint")}
    >
      {priority}
    </span>
  );
}

interface HeartbeatPanelProps {
  active?: boolean; onBack?: () => void;
  onOpenTopic?: (scope: string, workspaceRoot: string, topicId: string) => void;
}

export function HeartbeatView({ onOpenTopic, active = true, onBack = () => {} }: HeartbeatPanelProps) {
  const t = useHeartbeatT();
  const m = useManagementT();
  const entries = useAutomationDraftStore((state) => state.entries);
  const drafts = useAutomationDraftStore.getState;
  const { confirm, dialog, dismiss } = useConfirmDialog();
  const [loadError, setLoadError] = useState(false);
  // 任务 823 ②: invalid-config banner — the engine keeps running its in-memory
  // tasks while the on-disk config is broken; the banner explains why saving
  // fails and names the validate command.
  const [configError, setConfigError] = useState("");
  const [operationError, setOperationError] = useState(false);
  const [tasks, setTasks] = useState<HeartbeatTask[]>([]);
  const [loading, setLoading] = useState(false);
  const [mutationError, setMutationError] = useState(false);
  const editorIntent = useRef(0);
  const [editing, setEditing] = useState<HeartbeatTask | null>(null);
  const [searchQuery, setSearchQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState<"all" | "enabled" | "disabled">("all");
  const [scopeFilter, setScopeFilter] = useState<string>("all");
  const [scopeFilterOpen, setScopeFilterOpen] = useState(false);
  const scopeFilterRef = useRef<HTMLButtonElement>(null);
  // tl2172：类型/优先级筛选与排序下拉。与状态 tabs、项目筛选 AND 叠加；
  // 排序 default = 现有顺序零改动。默认视图（全部不激活）不出现任何新控件
  // 之外的变化——新下拉与现有项目下拉并列挂在工具栏右侧。
  const [typeFilter, setTypeFilter] = useState<HeartbeatTaskType | "all">("all");
  const [typeFilterOpen, setTypeFilterOpen] = useState(false);
  const typeFilterRef = useRef<HTMLButtonElement>(null);
  const [priorityFilter, setPriorityFilter] = useState<HeartbeatPriority | "all">("all");
  const [priorityFilterOpen, setPriorityFilterOpen] = useState(false);
  const priorityFilterRef = useRef<HTMLButtonElement>(null);
  const [sortMode, setSortMode] = useState<HeartbeatSortMode>("default");
  const [sortOpen, setSortOpen] = useState(false);
  const sortRef = useRef<HTMLButtonElement>(null);
  const [expandedProjects, setExpandedProjects] = useState<Set<string> | null>(null);
  const [workspaceMap, setWorkspaceMap] = useState<Record<string, string>>({});
  // Left list view: flat (default) or grouped by project scope.
  const [listView, setListView] = useState<"flat" | "grouped">("grouped");
  // Detail panel: hidden by default (the list fills the pane, like ChatGPT),
  // opens on task click with a 50/50 split and a draggable divider.
  const [detailOpen, setDetailOpen] = useState(false);
  // 分割线拖拽宽度持久化：localStorage 缓存上次拖拽比例（30-70），
  // 重新打开面板/切换视图后恢复，无需每次重拖。
  const [listWidthPct, setListWidthPct] = useState(() => {
    try {
      const raw = localStorage.getItem("reasonix-heartbeat-list-width");
      const cached = raw === null ? 40 : Number(raw);
      return Number.isFinite(cached) ? Math.min(70, Math.max(30, cached)) : 40;
    } catch {
      return 40;
    }
  });
  // ── 自定义滚动条：隐藏系统滚动条，DOM 直接驱动 + rAF 帧同步 ──
  const listRef = useRef<HTMLDivElement>(null);
  const thumbRef = useRef<HTMLDivElement>(null);
  const scrollbarRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const list = listRef.current;
    const thumb = thumbRef.current;
    const track = scrollbarRef.current;
    if (!list || !thumb || !track) return;

    // 滚动条自动隐藏：滚动/拖动时显示，停止 1.2s 后淡出
    let hideTimer = 0;
    const show = () => {
      track.classList.add("heartbeat-scrollbar--visible");
      window.clearTimeout(hideTimer);
      hideTimer = window.setTimeout(() => {
        track.classList.remove("heartbeat-scrollbar--visible");
      }, 1200);
    };

    const update = () => {
      const { scrollTop, scrollHeight, clientHeight } = list;
      if (scrollHeight <= clientHeight + 1) {
        thumb.style.display = "none";
        return;
      }
      thumb.style.display = "block";
      // 轨道（.heartbeat-scrollbar）覆盖整个 left 列，高度 ≠ 列表可视区；
      // thumb 尺寸/行程按轨道实际高度计算，保证滚到底时 thumb 也到底。
      const trackHeight = track.clientHeight;
      const height = Math.max(24, (clientHeight / scrollHeight) * trackHeight);
      const maxTop = trackHeight - height;
      const top = maxTop <= 0 ? 0 : (scrollTop / (scrollHeight - clientHeight)) * maxTop;
      thumb.style.height = `${Math.round(height)}px`;
      thumb.style.top = `${Math.round(top)}px`;
    };

    // rAF 节流：滚动/尺寸变化时在下一帧同步一次滑块位置
    let raf = 0;
    const schedule = () => {
      if (!raf) raf = requestAnimationFrame(() => { raf = 0; update(); });
    };
    // 滚动（含拖动 thumb 触发的 scroll）时显示滚动条并重置隐藏计时
    const onScroll = () => {
      show();
      schedule();
    };

    update();
    list.addEventListener("scroll", onScroll, { passive: true });
    const ro = new ResizeObserver(schedule);
    ro.observe(list);

    // 内容变化后 scrollHeight 更新，下一帧校准（含首次挂载）
    const t = window.setTimeout(update, 50);
    return () => {
      if (raf) cancelAnimationFrame(raf);
      window.clearTimeout(t);
      window.clearTimeout(hideTimer);
      list.removeEventListener("scroll", onScroll);
      ro.disconnect();
    };
  }, [tasks]);

  const onScrollThumbMouseDown = useCallback((e: React.MouseEvent) => {
    e.preventDefault();
    const list = listRef.current;
    const track = scrollbarRef.current;
    if (!list || !track) return;
    // 拖动开始即显示滚动条，拖动过程中保持可见（scroll 事件会重置隐藏计时）
    track.classList.add("heartbeat-scrollbar--visible");
    const startY = e.clientY;
    const startScroll = list.scrollTop;
    const { scrollHeight, clientHeight } = list;
    // 与 update() 一致：thumb 行程按轨道实际高度映射
    const trackHeight = track.clientHeight;
    const height = Math.max(24, (clientHeight / scrollHeight) * trackHeight);
    const maxTop = trackHeight - height;
    const maxScroll = scrollHeight - clientHeight;
    const ratio = maxTop > 0 ? maxScroll / maxTop : 1;
    const onMove = (ev: MouseEvent) => {
      list.scrollTop = startScroll + (ev.clientY - startY) * ratio;
    };
    const onUp = () => {
      document.removeEventListener("mousemove", onMove);
      document.removeEventListener("mouseup", onUp);
    };
    document.addEventListener("mousemove", onMove);
    document.addEventListener("mouseup", onUp);
  }, []);

  const listGeneration = useRef(0);
  const loadTasks = useCallback(async (): Promise<HeartbeatTask[] | null> => {
    const generation = ++listGeneration.current;
    setLoading(true);
    try {
      const [taskList, wsList] = await Promise.all([
        heartbeatListTasks(),
        app.ListWorkspaces(),
      ]);
      if (generation !== listGeneration.current) return null;
      setTasks(taskList);
      setConfigError(heartbeatConfigError());
      drafts().reconcile(taskList);
      setLoadError(false);
      const map: Record<string, string> = {};
      if (wsList) {
        wsList.forEach((ws) => { if (ws.path) map[ws.path] = ws.name; });
      }
      setWorkspaceMap(map);
      return taskList;
    } catch {
      if (generation === listGeneration.current) setLoadError(true);
      return null;
    } finally {
      if (generation === listGeneration.current) setLoading(false);
    }
  }, []);

  useEffect(() => { if (active) void loadTasks(); else { editorIntent.current++; dismiss(); } }, [active, loadTasks, dismiss]);

  // tl1851 ①: bound-conversation display names（项目名-会话名）. Refetches on
  // activation and on every tasks revision (load/save/trigger reload), so a
  // session rename follows without a page reload.
  const sessionDirectory = useHeartbeatSessionDirectory(active, tasks);
  const boundTopicLabel = useHeartbeatBoundTopicLabel(sessionDirectory, t("heartbeat.scopeGlobal"));

  // tl 1142：全局默认审批模式（设置→默认工具审批模式）。手动新建跟随它，
  // 推荐区例外（保留 ask 安全默认）。读取失败保持 ""，新建时按 ask 兜底。
  const [globalApprovalDefault, setGlobalApprovalDefault] = useState<HeartbeatApprovalMode | "">("");
  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    app.Settings()
      .then((view) => {
        if (!cancelled) setGlobalApprovalDefault(normalizeHeartbeatApproval((view as { defaultToolApprovalMode?: unknown } | null)?.defaultToolApprovalMode));
      })
      .catch(() => {
        // 读取失败回到未知态：新建按 ask 兜底，不沿用上一轮读到的旧值。
        if (!cancelled) setGlobalApprovalDefault("");
      });
    return () => { cancelled = true; };
  }, [active]);

  const save = useCallback(
    async (mutate: (current: HeartbeatTask[]) => HeartbeatTask[]): Promise<HeartbeatTask[] | null> => {
      try {
        const persisted = await heartbeatMutateTasks(mutate);
        ++listGeneration.current;
        setLoading(false);
        setTasks(persisted);
        drafts().reconcile(persisted);
        setMutationError(false);
        return persisted;
      } catch {
        setMutationError(true);
        // A concurrent external edit wins; reload the authoritative config so
        // the list cannot continue from a stale baseline. The editor keeps its
        // local draft and reports the failure instead of pretending it saved.
        await loadTasks();
        return null;
      }
    },
    [loadTasks],
  );

  const openUnsavedDraft = useCallback((task: HeartbeatTask, intent: number) => {
    if (drafts().entries[task.id]) task = { ...task, id: `hb-${Date.now()}-${Math.random().toString(36).slice(2)}` };
    drafts().ensure(task, true);
    if (editorIntent.current === intent) { setEditing(task); setDetailOpen(true); }
  }, []);

  const handleAdd = useCallback(async () => {
    const intent = ++editorIntent.current;
    let id = `hb-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    try {
      id = await heartbeatGenerateID();
    } catch {
      // 生成失败时使用本地 fallback id，仍可正常打开新建详情
    }
    // 不设 createdAt：isNew=true，详情显示项目字段、删除按钮禁用。
    // tl 1142：approvalMode 跟随全局默认，auto 降级 yolo（编辑器内提示）。
    openUnsavedDraft({
      id,
      title: "",
      prompt: "",
      interval: "30m",
      enabled: false,
      approvalMode: demoteAutoForHeartbeat(globalApprovalDefault === "" ? "ask" : globalApprovalDefault),
      newConversationEachRun: false,
      notifyChannels: false,
    }, intent);
  }, [openUnsavedDraft, globalApprovalDefault]);

  const handleAddToScope = useCallback(async (scopeKey: string) => {
    const intent = ++editorIntent.current;
    let id = `hb-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    try {
      id = await heartbeatGenerateID();
    } catch {      // 生成失败时使用本地 fallback id
    }
    const isProject = scopeKey !== "global";
    // tl 1142：与 handleAdd 同规则——跟随全局默认，auto 降级 yolo。
    openUnsavedDraft({
      id,
      title: "",
      prompt: "",
      interval: "30m",
      enabled: false,
      approvalMode: demoteAutoForHeartbeat(globalApprovalDefault === "" ? "ask" : globalApprovalDefault),
      scope: isProject ? "project" : "global",
      workspaceRoot: isProject ? scopeKey : "",
    }, intent);
  }, [openUnsavedDraft, globalApprovalDefault]);

  // 建议区：用预设内容打开未保存草稿，由用户确认后再创建。
  // 动态推荐：建议只在"对应标题的任务不存在"时显示——添加后消失，删除后恢复。
  const handleAddSuggestion = useCallback(
    async (sug: Suggestion) => {
      const intent = ++editorIntent.current;
      let id = `hb-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
      try {
        id = await heartbeatGenerateID();
      } catch {
        // 生成失败时使用本地 fallback id
      }
      // 推荐卡片只打开编辑器，不直接创建并启用任务：预置 prompt 可能涉及
      // 读取对话/扫描本地文件/访问网络等敏感操作，默认禁用 + ask 审批，
      // 由用户在编辑器中确认作用域与权限后再启用。
      const task: HeartbeatTask = {
        id,
        title: sug.title,
        prompt: sug.prompt,
        interval: sug.interval,
        enabled: false,
        approvalMode: "ask",
        newConversationEachRun: false,
        notifyChannels: false,
        scope: "global",
        workspaceRoot: "",
      };
      openUnsavedDraft(task, intent);
    },
    [openUnsavedDraft],
  );

  const handleEdit = useCallback((task: HeartbeatTask) => {
    editorIntent.current++;
    drafts().ensure(task);
    setEditing(task);
    setDetailOpen(true);
  }, []);

  // 列表行点击状态图标切换任务启用/暂停（即时保存）
  const handleToggle = useCallback(async (task: HeartbeatTask) => {
    drafts().ensure(task);
    const version = drafts().begin(task.id);
    if (version === null) return false;
    const saved = await save((current) => current.map((item) => item.id === task.id ? { ...item, enabled: !item.enabled } : item));
    drafts().settle(task.id, version, saved !== null);
    return saved !== null;
  }, [save]);

  const handleDelete = useCallback(async (id: string) => {
    const entry = drafts().entries[id];
    if (entry?.busy) return false;
    const name = entry?.draft.title || tasks.find((task) => task.id === id)?.title || t("heartbeat.untitled");
    if (!await confirm({ title: m("deleteTask"), message: m("deleteTaskDescription", { name }), confirmLabel: m("confirm"), cancelLabel: m("cancel"), tone: "danger" })) return false;
    const original = tasks.find((task) => task.id === id);
    if (original) drafts().ensure(original);
    const version = drafts().begin(id);
    if (version === null) return false;
    const saved = await save((current) => current.filter((task) => task.id !== id));
    drafts().settle(id, version, saved !== null);
    if (!saved) return false;
    drafts().remove(id);
    setEditing((previous) => previous?.id === id ? null : previous);
    return true;
  }, [save, tasks, t, m, confirm]);

  // 任务行 ⋯ 菜单（仅删除任务）：单个 popover，anchor 动态指向当前点击的按钮
  const [menuTaskId, setMenuTaskId] = useState<string | null>(null);
  const menuAnchorRef = useRef<HTMLButtonElement | null>(null);
  useEffect(() => { if (!active) { setMenuTaskId(null); setScopeFilterOpen(false); setTypeFilterOpen(false); setPriorityFilterOpen(false); setSortOpen(false); } }, [active]);

  const handleTrigger = useCallback(async (id: string) => {
    const task = tasks.find((item) => item.id === id); if (!task) return;
    drafts().ensure(task);
    const version = drafts().begin(id); if (version === null) return;
    setOperationError(false);
    let success = false;
    try { await heartbeatTriggerNow(id); success = true; await loadTasks(); }
    catch { setOperationError(true); }
    finally { drafts().settle(id, version, success); }
  }, [tasks, loadTasks]);

  const handleSaveEdit = useCallback(async (input: HeartbeatTask) => {
    let task = input;
    drafts().ensure(task, !task.createdAt);
    if (!drafts().entries[task.id].baseline && tasks.some((item) => item.id === task.id)) {
      const oldId = task.id;
      let id = await heartbeatGenerateID().catch(() => "");
      if (!id || tasks.some((item) => item.id === id) || drafts().entries[id]) id = `hb-${Date.now()}-${Math.random().toString(36).slice(2)}`;
      const latest = drafts().entries[oldId];
      if (!latest || latest.busy) return false;
      task = { ...latest.draft, id };
      drafts().ensure(task, true); drafts().remove(oldId);
      const replacement = task;
      setEditing((current) => current?.id === oldId ? replacement : current);
    }
    const entry = drafts().entries[task.id];
    if (entry.missing || entry.conflicts.length) return false;
    const version = drafts().begin(task.id);
    if (version === null) return false;
    const saved = await save((current) => {
      const existing = current.find((item) => item.id === task.id);
      if (!entry.baseline && existing) throw new Error("Automation ID conflict");
      const merged = reconcileAutomationDraft(entry, existing);
      if (merged.missing || merged.conflicts.length) throw new Error("Automation changed elsewhere");
      const persisted = { ...merged.draft, createdAt: merged.draft.createdAt || Date.now() };
      return existing ? current.map((item) => item.id === task.id ? persisted : item) : [...current, persisted];
    });
    const persisted = saved?.find((item) => item.id === task.id);
    drafts().finish(task.id, version, persisted);
    return Boolean(persisted);
  }, [save, tasks]);

  const saveAsNew = useCallback(async (task: HeartbeatTask) => {
    const version = drafts().begin(task.id);
    if (version === null) return false;
    let id = await heartbeatGenerateID().catch(() => "");
    if (!id || tasks.some((item) => item.id === id) || drafts().entries[id]) id = `hb-${Date.now()}-${Math.random().toString(36).slice(2)}`;
    const copy = { ...task, id, enabled: false, createdAt: undefined, topicId: undefined, lastRunAt: undefined, runHistory: [] };
    drafts().ensure(copy, true);
    const saved = await handleSaveEdit(copy);
    drafts().settle(task.id, version, saved);
    if (saved) {
      drafts().discard(task.id);
      setEditing((current) => current?.id === task.id ? drafts().entries[id].draft : current);
    } else { setEditing((current) => current?.id === task.id ? copy : current); }
    return saved;
  }, [handleSaveEdit, tasks]);

  const onDividerMouseDown = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    e.preventDefault();
    const splitEl = e.currentTarget.parentElement;
    if (!splitEl) return;
    const rect = splitEl.getBoundingClientRect();
    const onMove = (ev: MouseEvent) => {
      const pct = ((ev.clientX - rect.left) / rect.width) * 100;
      const clamped = Math.min(70, Math.max(30, pct));
      setListWidthPct(clamped);
      // 拖拽过程中同步缓存（最后一次 onMove 即松手时的值，无需在 onUp 再写）
      try {
        localStorage.setItem("reasonix-heartbeat-list-width", String(clamped));
      } catch {
        // Storage may be unavailable in hardened webviews; in-memory state still works.
      }
    };
    const onUp = () => {
      document.removeEventListener("mousemove", onMove);
      document.removeEventListener("mouseup", onUp);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
    };
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    document.addEventListener("mousemove", onMove);
    document.addEventListener("mouseup", onUp);
  }, []);

  const scopeFilterLabel = (filter: string, map: Record<string, string>): string => {
    if (filter === "all") return t("heartbeat.filterAllProjects");
    if (filter === "global") return t("heartbeat.scopeGlobal");
    return map[filter] || filter.split("/").pop() || filter;
  };

  // tl2172：筛选谓词单源——列表与工具栏计数共用同一条 AND 链（状态、搜索、
  // 项目、类型、优先级），保证「共 N 项」与列表行数永不各说各话。
  const matchesFilters = useCallback((task: HeartbeatTask): boolean => {
    if (statusFilter === "enabled" && !task.enabled) return false;
    if (statusFilter === "disabled" && task.enabled) return false;
    if (searchQuery && !task.title.toLowerCase().includes(searchQuery.toLowerCase())) return false;
    if (scopeFilter === "global" && (task.scope === "project" && task.workspaceRoot)) return false;
    if (scopeFilter !== "all" && scopeFilter !== "global") {
      if (task.scope !== "project" || task.workspaceRoot !== scopeFilter) return false;
    }
    if (typeFilter !== "all" && heartbeatTaskType(task) !== typeFilter) return false;
    if (priorityFilter !== "all" && heartbeatTaskPriority(task) !== priorityFilter) return false;
    return true;
  }, [statusFilter, searchQuery, scopeFilter, typeFilter, priorityFilter]);

  const filtersActive = statusFilter !== "all" || scopeFilter !== "all" || typeFilter !== "all" || priorityFilter !== "all" || searchQuery !== "";
  const shownCount = useMemo(() => tasks.filter(matchesFilters).length, [tasks, matchesFilters]);
  const clearAllFilters = useCallback(() => {
    setSearchQuery("");
    setStatusFilter("all");
    setScopeFilter("all");
    setTypeFilter("all");
    setPriorityFilter("all");
  }, []);

  return (
    <ManagementPageShell active={active} onBack={onBack} title={t("heartbeat.heroTitle")} description={t("heartbeat.heroSubtitle")}
      actions={<><button className="btn btn--small" disabled={loading} onClick={() => void loadTasks()}>{m("refresh")}</button><button className="btn btn--primary btn--small" onClick={() => void handleAdd()}><Plus size={14} />{t("heartbeat.addTask")}</button></>}>
    {loadError && <div className="management-notice" role="alert">{m("loadFailed")}<button className="btn btn--secondary btn--small" onClick={() => void loadTasks()}>{m("retry")}</button></div>}
    {/* 任务 823 ②: resident banner while the on-disk config is invalid — the
        task list shown is the engine's in-memory fail-open copy. */}
    {configError && <div className="management-notice" role="alert" style={{ flexDirection: "column", alignItems: "flex-start" }}>
      <div>{t("heartbeat.configInvalidBanner")}</div>
      <div style={{ fontFamily: "var(--font-mono, monospace)", opacity: 0.8 }}>{configError}</div>
      <div>{t("heartbeat.configInvalidHowTo")}</div>
    </div>}
    {operationError && <div className="management-notice" role="alert">{m("operationFailed")}</div>}
    <div className="heartbeat-page" data-detail={detailOpen}>
      <div className={`heartbeat-split${detailOpen ? " heartbeat-split--detail-open" : ""}`}>
          {/* ── Left column: task list（含列表区头部工具栏） ── */}
          <div className={`heartbeat-split__left${detailOpen ? "" : " heartbeat-split__left--full"}`} style={{ width: detailOpen ? `${listWidthPct}%` : "100%" }}>
            <div className="heartbeat-toolbar">
              <div className="heartbeat-status-tabs" role="tablist" aria-label={t("heartbeat.filterStatus")}>
                {(["all", "enabled", "disabled"] as const).map((key) => (
                  <button
                    key={key}
                    type="button"
                    role="tab"
                    aria-selected={statusFilter === key}
                    className={`heartbeat-status-tabs__tab${statusFilter === key ? " heartbeat-status-tabs__tab--on" : ""}`}
                    onClick={() => setStatusFilter(key)}
                  >
                    {key === "all" ? t("heartbeat.filterAll") : key === "enabled" ? t("heartbeat.filterEnabled") : t("heartbeat.filterDisabled")}
                  </button>
                ))}
              </div>
              <div className="heartbeat-toolbar__view" style={{ marginLeft: "auto" }}>
                {true && (
                <div className="heartbeat-scope-filter">
                <button
                  ref={scopeFilterRef}
                  className="heartbeat-toolbar__btn heartbeat-toolbar__btn--select"
                  type="button"
                  onClick={() => setScopeFilterOpen((v) => !v)}
                >
                  <span>{scopeFilterLabel(scopeFilter, workspaceMap)}</span>
                  <ChevronsUpDown size={12} />
                </button>
                <AnchoredPopover
                  open={scopeFilterOpen}
                  anchorRef={scopeFilterRef}
                  onClose={() => setScopeFilterOpen(false)}
                  className="heartbeat-filter-menu"
                  placement="bottom"
                >
                  <div className="heartbeat-filter-menu__list" role="listbox">
                    <button
                      className={`heartbeat-filter-menu__option${scopeFilter === "all" ? " heartbeat-filter-menu__option--selected" : ""}`}
                      role="option"
                      aria-selected={scopeFilter === "all"}
                      type="button"
                      onClick={() => { setScopeFilter("all"); setScopeFilterOpen(false); }}
                    >
                      <span>{t("heartbeat.filterAllProjects")}</span>
                      {scopeFilter === "all" && <Check size={12} className="heartbeat-filter-menu__check" />}
                    </button>
                    <button
                      className={`heartbeat-filter-menu__option${scopeFilter === "global" ? " heartbeat-filter-menu__option--selected" : ""}`}
                      role="option"
                      aria-selected={scopeFilter === "global"}
                      type="button"
                      onClick={() => { setScopeFilter("global"); setScopeFilterOpen(false); }}
                    >
                      <span>{t("heartbeat.scopeGlobal")}</span>
                      {scopeFilter === "global" && <Check size={12} className="heartbeat-filter-menu__check" />}
                    </button>
                    {(() => {
                      const seen = new Set<string>();
                      const items: { value: string; label: string }[] = [];
                      for (const task of tasks) {
                        const key = task.scope !== "project" || !task.workspaceRoot ? "global" : task.workspaceRoot;
                        if (seen.has(key)) continue;
                        seen.add(key);
                        if (key !== "global") {
                          items.push({
                            value: key,
                            label: workspaceMap[key] || key.split("/").pop() || key,
                          });
                        }
                      }
                      return items.map((item) => (
                        <button
                          key={item.value}
                          className={`heartbeat-filter-menu__option${scopeFilter === item.value ? " heartbeat-filter-menu__option--selected" : ""}`}
                          role="option"
                          aria-selected={scopeFilter === item.value}
                          type="button"
                          onClick={() => { setScopeFilter(item.value); setScopeFilterOpen(false); }}
                        >
                          <span>{item.label}</span>
                          {scopeFilter === item.value && <Check size={12} className="heartbeat-filter-menu__check" />}
                        </button>
                      ));
                    })()}
                  </div>
                </AnchoredPopover>
                </div>
                )}
                {/* tl2172：有激活筛选时显示计数与「清除筛选」；全部未激活时
                    本块不渲染，默认视图零改动。 */}
                {filtersActive && (
                  <span className="heartbeat-filter-count" data-testid="heartbeat-filter-count">
                    <span>{t("heartbeat.filterCount", { n: shownCount })}</span>
                    <button className="btn btn--secondary btn--small" type="button" onClick={clearAllFilters}>{m("clearFilters")}</button>
                  </span>
                )}
                {/* tl2172：类型筛选——复用 heartbeat-filter-menu 单选弹层，
                    与状态 tabs/项目筛选 AND 叠加。 */}
                <div className="heartbeat-type-filter">
                <button
                  ref={typeFilterRef}
                  className="heartbeat-toolbar__btn heartbeat-toolbar__btn--select"
                  type="button"
                  title={t("heartbeat.filterTypeLabel")}
                  onClick={() => setTypeFilterOpen((v) => !v)}
                >
                  <span>{typeFilter === "all" ? t("heartbeat.filterAllTypes") : typeFilter === "once" ? t("heartbeat.typeOnce") : typeFilter === "fixed" ? t("heartbeat.typeFixed") : t("heartbeat.typeRecurring")}</span>
                  <ChevronsUpDown size={12} />
                </button>
                <AnchoredPopover
                  open={typeFilterOpen}
                  anchorRef={typeFilterRef}
                  onClose={() => setTypeFilterOpen(false)}
                  className="heartbeat-filter-menu"
                  placement="bottom"
                >
                  <div className="heartbeat-filter-menu__list" role="listbox" aria-label={t("heartbeat.filterTypeLabel")}>
                    {([
                      ["all", t("heartbeat.filterAllTypes")],
                      ["once", t("heartbeat.typeOnce")],
                      ["fixed", t("heartbeat.typeFixed")],
                      ["recurring", t("heartbeat.typeRecurring")],
                    ] as const).map(([value, label]) => (
                      <button
                        key={value}
                        className={`heartbeat-filter-menu__option${typeFilter === value ? " heartbeat-filter-menu__option--selected" : ""}`}
                        role="option"
                        aria-selected={typeFilter === value}
                        type="button"
                        onClick={() => { setTypeFilter(value); setTypeFilterOpen(false); }}
                      >
                        <span>{label}</span>
                        {typeFilter === value && <Check size={12} className="heartbeat-filter-menu__check" />}
                      </button>
                    ))}
                  </div>
                </AnchoredPopover>
                </div>
                {/* tl2172：优先级筛选——未设级别按 P2 参与（历史任务零迁移）。 */}
                <div className="heartbeat-priority-filter">
                <button
                  ref={priorityFilterRef}
                  className="heartbeat-toolbar__btn heartbeat-toolbar__btn--select"
                  type="button"
                  title={t("heartbeat.fieldPriority")}
                  onClick={() => setPriorityFilterOpen((v) => !v)}
                >
                  <span>{priorityFilter === "all" ? t("heartbeat.filterAllPriorities") : priorityFilter}</span>
                  <ChevronsUpDown size={12} />
                </button>
                <AnchoredPopover
                  open={priorityFilterOpen}
                  anchorRef={priorityFilterRef}
                  onClose={() => setPriorityFilterOpen(false)}
                  className="heartbeat-filter-menu"
                  placement="bottom"
                >
                  <div className="heartbeat-filter-menu__list" role="listbox" aria-label={t("heartbeat.fieldPriority")}>
                    <button
                      className={`heartbeat-filter-menu__option${priorityFilter === "all" ? " heartbeat-filter-menu__option--selected" : ""}`}
                      role="option"
                      aria-selected={priorityFilter === "all"}
                      type="button"
                      onClick={() => { setPriorityFilter("all"); setPriorityFilterOpen(false); }}
                    >
                      <span>{t("heartbeat.filterAllPriorities")}</span>
                      {priorityFilter === "all" && <Check size={12} className="heartbeat-filter-menu__check" />}
                    </button>
                    {(["P0", "P1", "P2", "P3"] as const).map((value) => (
                      <button
                        key={value}
                        className={`heartbeat-filter-menu__option${priorityFilter === value ? " heartbeat-filter-menu__option--selected" : ""}`}
                        role="option"
                        aria-selected={priorityFilter === value}
                        type="button"
                        onClick={() => { setPriorityFilter(value); setPriorityFilterOpen(false); }}
                      >
                        <span>{value}</span>
                        {priorityFilter === value && <Check size={12} className="heartbeat-filter-menu__check" />}
                      </button>
                    ))}
                  </div>
                </AnchoredPopover>
                </div>
                {/* tl2172：排序下拉——default=现有顺序零改动；优先级排序未设
                    级别按 P2。 */}
                <div className="heartbeat-sort-filter">
                <button
                  ref={sortRef}
                  className="heartbeat-toolbar__btn heartbeat-toolbar__btn--select"
                  type="button"
                  title={t("heartbeat.sortLabel")}
                  onClick={() => setSortOpen((v) => !v)}
                >
                  <span>{sortMode === "default" ? t("heartbeat.sortDefault") : sortMode === "priority" ? t("heartbeat.sortPriority") : sortMode === "nextRun" ? t("heartbeat.sortNextRun") : t("heartbeat.sortName")}</span>
                  <ChevronsUpDown size={12} />
                </button>
                <AnchoredPopover
                  open={sortOpen}
                  anchorRef={sortRef}
                  onClose={() => setSortOpen(false)}
                  className="heartbeat-filter-menu"
                  placement="bottom"
                >
                  <div className="heartbeat-filter-menu__list" role="listbox" aria-label={t("heartbeat.sortLabel")}>
                    {([
                      ["default", t("heartbeat.sortDefault")],
                      ["priority", t("heartbeat.sortPriority")],
                      ["nextRun", t("heartbeat.sortNextRun")],
                      ["name", t("heartbeat.sortName")],
                    ] as const).map(([value, label]) => (
                      <button
                        key={value}
                        className={`heartbeat-filter-menu__option${sortMode === value ? " heartbeat-filter-menu__option--selected" : ""}`}
                        role="option"
                        aria-selected={sortMode === value}
                        type="button"
                        onClick={() => { setSortMode(value); setSortOpen(false); }}
                      >
                        <span>{label}</span>
                        {sortMode === value && <Check size={12} className="heartbeat-filter-menu__check" />}
                      </button>
                    ))}
                  </div>
                </AnchoredPopover>
                </div>
                <button
                  className="heartbeat-toolbar__btn heartbeat-toolbar__btn--icon"
                  type="button"
                  onClick={() => setListView(listView === "flat" ? "grouped" : "flat")}
                  title={listView === "flat" ? t("heartbeat.viewGrouped") : t("heartbeat.viewFlat")}
                >
                  {listView === "flat" ? <FolderTree size={14} /> : <List size={14} />}
                </button>

              </div>
            </div>

            <div className="heartbeat-split__list-wrap">
              <div className="heartbeat-list-search">
                <Search size={13} className="heartbeat-list-search__icon" />
                <input
                  className="heartbeat-list-search__input"
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") setSearchQuery("");
                  }}
                  placeholder={t("heartbeat.searchPlaceholder")}
                />
                {searchQuery && (
                  <button className="heartbeat-list-search__clear" onClick={() => setSearchQuery("")}>
                    <X size={12} />
                  </button>
                )}
              </div>
              <div className="heartbeat-split__list" ref={listRef}>
                {Object.values(entries).filter((entry) => !entry.baseline || entry.missing).length > 0 && <section className="automation-draft-list"><h3>{m("drafts")}</h3>{Object.values(entries).filter((entry) => !entry.baseline || entry.missing).map((entry) => <button className="btn" key={entry.draft.id} onClick={() => handleEdit(entry.draft)}>{entry.draft.title || t("heartbeat.untitled")} <span>{m("unsaved")}</span></button>)}</section>}
                {(() => {
                const now = Date.now();
                // tl2172：筛选走与计数共享的 matchesFilters（AND 叠加），
                // 排序四态挂在 prepare 之后（default=prepare 顺序原样）。
                const filtered = sortHeartbeatEntries(
                  prepareTasksByNextRun(tasks.filter(matchesFilters), now),
                  sortMode,
                  now,
                );

                // Group tasks by scope
                const groups = new Map<string, (typeof filtered)[number][]>();
                for (const entry of filtered) {
                  const { task } = entry;
                  const key = task.scope === "project" && task.workspaceRoot
                    ? task.workspaceRoot : "global";
                  if (!groups.has(key)) groups.set(key, []);
                  groups.get(key)!.push(entry);
                }

                const sortedGroups = Array.from(groups.entries()).sort(([a], [b]) => {
                  if (a === "global") return -1;
                  if (b === "global") return 1;
                  return (workspaceMap[a] || a).localeCompare(workspaceMap[b] || b);
                });

                const toggleProject = (key: string) => {
                  setExpandedProjects((prev) => {
                    if (prev === null) {
                      // All groups are currently expanded (null = all). The
                      // first click must collapse the clicked group while
                      // keeping every other group expanded, so seed the set
                      // with all groups minus the clicked one.
                      const next = new Set<string>();
                      for (const [k] of groups) {
                        if (k !== key) next.add(k);
                      }
                      return next;
                    }
                    const next = new Set(prev);
                    if (next.has(key)) next.delete(key);
                    else next.add(key);
                    return next;
                  });
                };

                const isGroupExpanded = (key: string): boolean => {
                  if (expandedProjects === null) return true;
                  return expandedProjects.has(key);
                };

                return loading ? (
                  <div className="heartbeat-empty">
                    <Heart size={24} className="heartbeat-pulse" />
                    <span>{t("workspace.loading")}</span>
                  </div>
                ) : loadError && tasks.length === 0 ? null : filtered.length === 0 ? (
                  tasks.length === 0 ? (
                    <div className="heartbeat-empty heartbeat-empty--guided">
                      <Heart size={28} />
                      <span>{m("noTasks")}</span>
                      <button className="heartbeat-btn heartbeat-btn--primary" type="button" onClick={handleAdd}>
                        <Plus size={13} />
                        {t("heartbeat.addTask")}
                      </button>
                    </div>
                  ) : (
                    <div className="heartbeat-empty">
                      <Heart size={24} />
                      <span>{t("heartbeat.noMatchingTasks")}</span><button className="btn btn--small" onClick={clearAllFilters}>{m("clearFilters")}</button>
                    </div>
                  )
                ) : listView === "flat" ? (
                  <div className="worktree-tree heartbeat-flat">
                    {filtered.map(({ task, nextRunAt }) => {
                      const isSelected = detailOpen && editing?.id === task.id;
                      const nextRun = formatTaskNextRun(nextRunAt, now, t);
                      const scopeLabel = task.scope === "project" && task.workspaceRoot
                        ? (workspaceMap[task.workspaceRoot] || task.workspaceRoot.split("/").pop() || task.workspaceRoot)
                        : t("heartbeat.scopeGlobal");
                      return (
                        <div
                          key={task.id}
                          className={`worktree-node worktree-node--task${task.enabled ? "" : " worktree-node--paused"}${isSelected ? " worktree-node--selected" : ""}`}
                          style={{ paddingLeft: "21px" }}
                          onClick={() => handleEdit(task)}
                        >
                          <div className="worktree-node__main">
                            <span className="worktree-node__marker">
                              <Tooltip
                                label={task.enabled ? t("heartbeat.clickPause") : t("heartbeat.clickStart")}
                                side="top"
                                delay={60}
                              >
                                <button
                                  className={`worktree-node__toggle${task.enabled ? " worktree-node__toggle--on" : ""}`}
                                  type="button"
                                  onClick={(e) => { e.stopPropagation(); void handleToggle(task); }}
                                >
                                  {task.enabled ? (
                                    <>
                                      <Circle className="worktree-node__toggle-circle" size={15} strokeWidth={2.4} />
                                      <CirclePause className="worktree-node__toggle-hover" size={15} strokeWidth={2.4} />
                                    </>
                                  ) : (
                                    <CirclePlaySolid size={15} />
                                  )}
                                </button>
                              </Tooltip>
                            </span>
                            <button type="button" className="worktree-node__label automation-task-select" onClick={(event) => { event.stopPropagation(); handleEdit(task); }}>{task.title || t("heartbeat.untitled")}{entries[task.id] && automationDraftDirty(entries[task.id]) && <small className="automation-dirty"> · {m("unsaved")}</small>}</button>
                            <span className="worktree-node__actions">
                              <button
                                className="worktree-node__action-btn"
                                type="button"
                                onClick={(e) => { e.stopPropagation(); void handleTrigger(task.id); }}
                                title={t("heartbeat.runNow")}
                              >
                                <Play size={14} strokeWidth={1.9} />
                              </button>
                              {/* tl 1248：行内直达暂停/恢复——与左侧状态图标同一 toggle 语义，
                                  暂停后本按钮切换为恢复（图标+文案），详情页右上角入口保留。 */}
                              <button
                                className="worktree-node__action-btn"
                                type="button"
                                onClick={(e) => { e.stopPropagation(); void handleToggle(task); }}
                                title={task.enabled ? t("heartbeat.btnPause") : t("heartbeat.btnResume")}
                              >
                                {task.enabled ? <CirclePause size={14} strokeWidth={1.9} /> : <CirclePlaySolid size={14} />}
                              </button>
                              <button
                                className="worktree-node__action-btn"
                                type="button"
                                disabled={!task.topicId}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  if (task.topicId && onOpenTopic) {
                                    onOpenTopic(task.scope || "global", task.workspaceRoot || "", task.topicId);
                                  }
                                }}
                                title={task.topicId ? t("heartbeat.openTopic") : ""}
                              >
                                <MessageSquare size={14} strokeWidth={1.9} />
                              </button>
                              <button
                                className="worktree-node__action-btn"
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  menuAnchorRef.current = e.currentTarget;
                                  setMenuTaskId(task.id);
                                }}
                                title={t("common.moreActions")}
                              >
                                <MoreHorizontal size={14} strokeWidth={1.9} />
                              </button>
                            </span>
                          </div>
                          <div className="worktree-node__meta">
                            <span className="worktree-node__scope-tag">{scopeLabel}</span>
                            {task.reuseSession && (
                              <span
                                className="worktree-node__scope-tag heartbeat-reuse-badge"
                                title={task.topicId ? `${t("heartbeat.reuseBadgeTip")} (${task.topicId})` : t("heartbeat.reuseBadgeTip")}
                              >
                                {task.topicId ? t("heartbeat.reuseBadge", { name: boundTopicLabel(task.topicId).name }) : t("heartbeat.reuseBadgeUnbound")}
                              </span>
                            )}
                            <PriorityBadge task={task} t={t} />
                            <TypeBadge task={task} t={t} />
                            <span className="worktree-node__interval">{formatInterval(task.interval, t)}{nextRun ? ` · ${nextRun}` : ""}</span>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                ) : (
                  <div className="worktree-tree">
                    {sortedGroups.map(([key, groupTasks]) => {
                      const isExpanded = isGroupExpanded(key);
                      const label = key === "global"
                        ? t("heartbeat.scopeGlobal")
                        : workspaceMap[key] || key.split("/").pop() || key;

                      return (
                        <div key={key}>
                          {/* ── Group header (depth 0: 8px indent) ── */}
                          <div
                            className={`worktree-node worktree-node--scope`}
                            style={{ paddingLeft: "8px" }}
                            onClick={() => toggleProject(key)}
                          >
                            <span className="worktree-node__icon">
                              {isExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                            </span>
                            <span className="worktree-node__label">{label}</span>
                            <span className="worktree-node__scope-add" onClick={(e) => { e.stopPropagation(); void handleAddToScope(key); }} title={t("heartbeat.addTaskToScope", { name: label })}>
                              <Plus size={12} strokeWidth={2.5} />
                            </span>
                          </div>

                          {/* ── Tasks under group (depth 1: 14 + 16 = 30px indent) ── */}
                          {isExpanded && groupTasks.map(({ task, nextRunAt }) => {
                            const isSelected = detailOpen && editing?.id === task.id;
                            const nextRun = formatTaskNextRun(nextRunAt, now, t);
                            return (
                              <div
                                key={task.id}
                                className={`worktree-node worktree-node--task${task.enabled ? "" : " worktree-node--paused"}${isSelected ? " worktree-node--selected" : ""}`}
                                style={{ paddingLeft: "21px" }}
                                onClick={() => handleEdit(task)}
                              >
                                <div className="worktree-node__main">
                                  <span className="worktree-node__marker">
                                    <Tooltip
                                      label={task.enabled ? t("heartbeat.clickPause") : t("heartbeat.clickStart")}
                                      side="top"
                                      delay={60}
                                    >
                                      <button
                                        className={`worktree-node__toggle${task.enabled ? " worktree-node__toggle--on" : ""}`}
                                        type="button"
                                        onClick={(e) => { e.stopPropagation(); void handleToggle(task); }}
                                      >
                                        {task.enabled ? (
                                          <>
                                            <Circle className="worktree-node__toggle-circle" size={15} strokeWidth={2.4} />
                                            <CirclePause className="worktree-node__toggle-hover" size={15} strokeWidth={2.4} />
                                          </>
                                        ) : (
                                          <CirclePlaySolid size={15} />
                                        )}
                                      </button>
                                    </Tooltip>
                                  </span>
                                  <button type="button" className="worktree-node__label automation-task-select" onClick={(event) => { event.stopPropagation(); handleEdit(task); }}>{task.title || t("heartbeat.untitled")}{entries[task.id] && automationDraftDirty(entries[task.id]) && <small className="automation-dirty"> · {m("unsaved")}</small>}</button>
                                  <span className="worktree-node__actions">
                                  <button
                                    className="worktree-node__action-btn"
                                    onClick={(e) => { e.stopPropagation(); void handleTrigger(task.id); }}
                                    title={t("heartbeat.runNow")}
                                  >
                                    <Play size={14} strokeWidth={1.9} />
                                  </button>
                                  {/* tl 1248：行内直达暂停/恢复——与左侧状态图标同一 toggle 语义，
                                      暂停后本按钮切换为恢复（图标+文案），详情页右上角入口保留。 */}
                                  <button
                                    className="worktree-node__action-btn"
                                    type="button"
                                    onClick={(e) => { e.stopPropagation(); void handleToggle(task); }}
                                    title={task.enabled ? t("heartbeat.btnPause") : t("heartbeat.btnResume")}
                                  >
                                    {task.enabled ? <CirclePause size={14} strokeWidth={1.9} /> : <CirclePlaySolid size={14} />}
                                  </button>
                                  <button
                                    className="worktree-node__action-btn"
                                    type="button"
                                    disabled={!task.topicId}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      if (task.topicId && onOpenTopic) {
                                        onOpenTopic(task.scope || "global", task.workspaceRoot || "", task.topicId);
                                      }
                                    }}
                                    title={task.topicId ? t("heartbeat.openTopic") : ""}
                                  >
                                    <MessageSquare size={14} strokeWidth={1.9} />
                                  </button>
                                  <button
                                    className="worktree-node__action-btn"
                                    type="button"
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      menuAnchorRef.current = e.currentTarget;
                                      setMenuTaskId(task.id);
                                    }}
                                    title={t("common.moreActions")}
                                  >
                                    <MoreHorizontal size={14} strokeWidth={1.9} />
                                  </button>
                                </span>
                                </div>
                                <div className="worktree-node__meta">
                                  {task.reuseSession && (
                                    <span
                                      className="worktree-node__scope-tag heartbeat-reuse-badge"
                                      title={task.topicId ? `${t("heartbeat.reuseBadgeTip")} (${task.topicId})` : t("heartbeat.reuseBadgeTip")}
                                    >
                                      {task.topicId ? t("heartbeat.reuseBadge", { name: boundTopicLabel(task.topicId).name }) : t("heartbeat.reuseBadgeUnbound")}
                                    </span>
                                  )}
                                  <PriorityBadge task={task} t={t} />
                                  <TypeBadge task={task} t={t} />
                                  <span className="worktree-node__interval">{formatInterval(task.interval, t)}{nextRun ? ` · ${nextRun}` : ""}</span>
                                </div>
                              </div>
                            );
                          })}
                        </div>
                      );
                    })}
                  </div>
                );
              })()}
              {statusFilter === "all" && !searchQuery && scopeFilter === "all" && typeFilter === "all" && priorityFilter === "all" && suggestions(t).some((sug) => !tasks.some((task) => task.title === sug.title)) && (
                <div className="heartbeat-suggestions">
                  <div className="heartbeat-suggestions__header">
                    <Lightbulb size={13} />
                    <span>{t("heartbeat.suggestions")}</span>
                    <span className="heartbeat-suggestions__hint">{t("heartbeat.suggestionsHint")}</span>
                  </div>
                  {suggestions(t)
                    .filter((sug) => !tasks.some((task) => task.title === sug.title))
                    .map((sug) => (
                      <button
                        key={sug.id}
                        className="heartbeat-suggestion"
                        type="button"
                        onClick={() => void handleAddSuggestion(sug)}
                      >
                        <div className="heartbeat-suggestion__main">
                          <span className="heartbeat-suggestion__title">{sug.title}</span>
                          <span className="heartbeat-suggestion__freq">{sug.freqLabel}</span>
                        </div>
                        <span className="heartbeat-suggestion__desc">{sug.desc}</span>
                      </button>
                    ))}
                </div>
              )}
              </div>
            </div>
            <div className={`heartbeat-scrollbar${detailOpen ? "" : " heartbeat-scrollbar--edge"}`} aria-hidden="true" ref={scrollbarRef}>
              <div
                ref={thumbRef}
                className="heartbeat-scrollbar__thumb"
                onMouseDown={onScrollThumbMouseDown}
              />
            </div>
          </div>

          {/* 任务行 ⋯ 菜单：仅删除任务 */}
          <AnchoredPopover
            open={menuTaskId !== null}
            anchorRef={menuAnchorRef}
            onClose={() => setMenuTaskId(null)}
            className="heartbeat-task-menu"
            placement="bottom"
          >
            <button
              className="heartbeat-task-menu__item heartbeat-task-menu__item--danger"
              type="button"
              onClick={() => {
                if (menuTaskId) void handleDelete(menuTaskId);
                setMenuTaskId(null);
              }}
            >
              <Trash2 size={13} />
              <span>{t("common.delete")}</span>
            </button>
          </AnchoredPopover>

          {/* ── Vertical divider (draggable, visible only when detail open) ── */}
          {detailOpen && (
            <div className="heartbeat-split__divider" onMouseDown={onDividerMouseDown} />
          )}

          {/* ── Right column: detail / editor (ChatGPT-style, opens on task click) ── */}
          {detailOpen && (
            <div className="heartbeat-split__right">
              <button className="btn btn--secondary btn--small management-list-back" onClick={() => setDetailOpen(false)}>{m("listBack")}</button>
              {editing && ((searchQuery && !editing.title.toLowerCase().includes(searchQuery.toLowerCase())) || (statusFilter === "enabled" && !editing.enabled) || (statusFilter === "disabled" && editing.enabled) || (scopeFilter !== "all" && (editing.scope === "project" ? editing.workspaceRoot : "global") !== scopeFilter) || (typeFilter !== "all" && heartbeatTaskType(editing) !== typeFilter) || (priorityFilter !== "all" && heartbeatTaskPriority(editing) !== priorityFilter)) && <div className="management-notice">{m("filteredDetail")}<button className="btn btn--small" onClick={clearAllFilters}>{m("clearFilters")}</button></div>}
              {editing ? (
                <TaskEditor key={editing.id} task={entries[editing.id]?.baseline ?? editing} onSave={handleSaveEdit}
                  onToggleEnabled={() => handleToggle(entries[editing.id]?.baseline ?? editing)} onSaveAsNew={saveAsNew}
                  onDelete={() => handleDelete(editing.id)}
                  onDiscard={() => { const id = editing.id; drafts().discard(id); if (!drafts().entries[id]) { setEditing(null); setDetailOpen(false); } }}
                  onCloseDetail={() => setDetailOpen(false)} onOpenTopic={onOpenTopic} onTrigger={handleTrigger}
                  globalApprovalDefault={globalApprovalDefault}
                  sessionDirectory={sessionDirectory} globalScopeLabel={t("heartbeat.scopeGlobal")} />
              ) : (
                <div className="heartbeat-split__empty">
                  <div className="heartbeat-split__empty-inner">
                    <Activity size={28} />
                    <span>{t("heartbeat.selectTask")}</span>

                  </div>
                </div>
              )}
            </div>
          )}
        </div>
        {mutationError && (
          <div className="heartbeat-editor__save-notice" role="alert">
            <span className="heartbeat-editor__save-error">{t("heartbeat.saveFailed")}</span>
          </div>
        )}
      </div>
      {active && dialog}
    </ManagementPageShell>
  );
}

// ── Cycle Editor ──────────────────────────────────────────────────────────────


// ── 建议区：预填的自动化任务草稿 ──
interface Suggestion {
  id: string;
  title: string;
  desc: string;
  prompt: string;
  interval: string;
  freqLabel: string;
}

function suggestions(t: HeartbeatTranslator): Suggestion[] {
  return [
    {
      id: "daily-review",
      title: t("heartbeat.sugDailyReview"),
      desc: t("heartbeat.sugDailyReviewDesc"),
      prompt: t("heartbeat.sugDailyReviewPrompt"),
      interval: "24h|daily@20:00",
      freqLabel: t("heartbeat.sugDailyReviewFreq"),
    },
    {
      id: "product-update",
      title: t("heartbeat.sugProductUpdate"),
      desc: t("heartbeat.sugProductUpdateDesc"),
      prompt: t("heartbeat.sugProductUpdatePrompt"),
      interval: "24h|daily@12:00",
      freqLabel: t("heartbeat.sugProductUpdateFreq"),
    },
    {
      id: "downloads-report",
      title: t("heartbeat.sugDownloads"),
      desc: t("heartbeat.sugDownloadsDesc"),
      prompt: t("heartbeat.sugDownloadsPrompt"),
      interval: "168h|weekly:fri@16:00",
      freqLabel: t("heartbeat.sugDownloadsFreq"),
    },
  ];
}

// ── Editor ─────────────────────────────────────────────────────────────────────
