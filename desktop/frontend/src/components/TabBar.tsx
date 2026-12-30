// TabBar renders the browser-like workspace tab strip. Each tab represents one
// open project/global topic, so switching tabs switches the active conversation.
import { crossGroupDropIntent, isSplitViewEnabled, onSplitViewEnabledChange } from "../lib/splitView";
import { Fragment, memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { CSSProperties, DragEvent, KeyboardEvent as ReactKeyboardEvent, MouseEvent as ReactMouseEvent } from "react";
import { createPortal } from "react-dom";
import { CheckCheck, ChevronDown, Copy, FileJson, FileText, Folder, FolderSymlink, MessageSquare, Plus, Search, X } from "lucide-react";
import { normalizeCollaborationMode, normalizeMode, normalizeToolApprovalMode, type CollaborationMode, type LastSessionWorkspaceInfo, type Mode, type TabMeta, type ToolApprovalMode } from "../lib/types";
import { projectColorValue } from "../lib/projectColors";
import { prefetchTabTranscript } from "../lib/transcriptPrefetch";
import { useI18n } from "../lib/i18n";
import { Tooltip } from "./Tooltip";
import { ContextMenu, contextMenuPointFromEvent, type ContextMenuItem, type ContextMenuPoint } from "./ContextMenu";
import { WorktreeBadge } from "./WorktreeBadge";
import { selectCloseInactiveIds, selectCloseOtherIds, selectCloseRightIds } from "../lib/tabClosePolicy";
// wt-zcode-288：标签页右键「全部已读」——读档/写档与未读判定统一走 readActivity 存档。
import { markTabsAllRead } from "../lib/readActivity";
// 任务 506：标签栏自适应压缩开关（experimental_tab_compress，默认关）。
import { labFlagEnabled, onLabFlagsChange, tabPermissionIndicatorMode } from "../lib/labFlags";
// tl1797：tab 悬停卡片——纯模型与完整标题迁库（tabDisplayTitle/tabFullTitle
// 原 TabBar 模块内函数，转 lib 供卡片模型与标签条共用同一事实源）。
import { tabDisplayTitle, tabFullTitle, tabHoverCardModel, type TabHoverExtra, type TabHoverCardSections } from "../lib/tabHoverCard";
import { writeObjectRefDrag } from "../lib/objectRefDrag";
import { useTick } from "../lib/workStatus";
// tl2408：标签页右键「复制 ▸」——剪贴板出口与项目栏会话右键同一出口（writeClipboardText）。
import { writeClipboardText } from "../lib/clipboard";
import { useToast } from "../lib/toast";

interface TabBarProps {
  tabs: TabMeta[];
  activeTabId?: string;
  onTabChange: (tabId: string) => void;
  onTabClose: (tabId: string) => void;
  onTabsClose: (tabIds: string[], nextActiveTabId?: string) => void;
  onTabStopAndClose?: (tabId: string) => void;
  onTabsReorder: (tabIds: string[]) => void;
  onNewTab: () => void;
  onOpenPalette?: () => void;
  commandCompact?: boolean;
  revealActiveSignal?: number;
  /** Tab currently shown in the secondary pane, when a split is open (task 70). */
  splitTabId?: string | null;
  /** Toggle the split for this tab; the secondary pane holds one other tab. */
  onToggleSplit?: (tabId: string) => void;
  /** 任务546：拉取「最近一次活动会话的 cwd」载荷；path 为空表示无候选。
   * 两个回调都提供时才渲染「新建」下拉，主按钮行为不受影响。 */
  onFetchLastSessionWorkspace?: () => Promise<LastSessionWorkspaceInfo | null>;
  /** 任务546：用户选择「沿用最近会话的目录」（含失效回落，由挂载点处理提示）。 */
  onNewTabInWorkspace?: (hint: LastSessionWorkspaceInfo) => void;
  /** tl1797：拉取悬停卡片补充数据（树查找 + ContextUsageForTab）；未提供时
   * 卡片只渲染 TabMeta 直读字段（身份/运行两区块的直读部分）。 */
  onFetchTabHoverInfo?: (tab: TabMeta) => Promise<TabHoverExtra | null>;
  /** tl2408：「复制 ▸ 日志路径」叶取值源，与标题栏「更多」菜单同一装配层
   * 变量（App topicbarLogDirectory）；缺省时该叶置灰。 */
  logDirectory?: string;
}

type DropSide = "before" | "after";

/** Task 123 (S5): hover intent is a 150 ms debounce — long enough that dragging
 * the pointer across the strip does not start speculative reads, short enough
 * that a real click still lands on a warm tab. */
const HOVER_PREFETCH_DEBOUNCE_MS = 150;

/** tl1797：悬停卡片弹出延迟。任务书定 400ms——比 prefetch 的 150ms 长
 * （划过标签条不弹卡），比原生 tooltip 的 ~1s 短（卡片先到，原生 title 在
 * 该签悬停期间置空避免双 tooltip）。 */
const HOVER_CARD_DELAY_MS = 400;

/** tl1797 悬停卡片状态：打开中的 tab id + 卡片定位锚（tab 元素）+ 异步补
 * 充数据。extra 为 null = resolver 未提供/未返回；卡片先渲染 TabMeta 直读
 * 区块，extra 到达后补渲染消耗区与模型/轮次/最后活跃行（与 tl1769 职责行
 * 按需拉取同款：卡片即时出现，重数据后到填充）。 */
interface TabHoverCardState {
  tabId: string;
  anchor: HTMLElement;
  extra: TabHoverExtra | null;
}

/**
 * 任务 506 降宽档位（溢出驱动判据，修订自按标签数量分档的首版）：
 * - 触发条件是「放不下」而不是「数量多」：容器可用宽度装得下就保持
 *   176px 不动（宽窗口 20+ 个标签也不降），装不下才逐级降——窄窗口
 *   两三个标签该降也降。档宽 176→148→122→100→84 逐级收，取「最小的
 *   放得下的档位」（见 tabCompressTierForWidth）；
 * - 148px 即既有窄窗口（≤980px）档宽，保持同一把尺子；
 * - 下限 84px：状态点(7px) + 左右内边距压缩后仍剩 ~46px 标签文案
 *   （约 3~4 个汉字），再低就只剩色点无法辨认——那之后是搜索/图墙（505）
 *   的保底范围；
 * - tier 3（100px 档）起隐藏 plan/goal/auto/yolo 文本徽章（宽度过小徽章
 *   挤掉标题），模式信息始终保留在 hover title 里。
 * 宽度以 inline `--tabbar-tab-width` 注入 `.tabbar` 根节点：行内样式压过
 * 所有样式面（darwin/native-tabs/theme-style 共 5 处消费块），开关关闭时
 * 不注入 = 逐像素等价旧行为。
 */
export const TAB_COMPRESS_TIERS = [
  { minTabs: 9, widthPx: 148 },
  { minTabs: 13, widthPx: 122 },
  { minTabs: 17, widthPx: 100 },
  { minTabs: 21, widthPx: 84 },
] as const;

/** 未压缩档的基础宽度，对应 styles.css `.tabbar { --tabbar-tab-width: 176px }`。 */
export const TAB_COMPRESS_BASE_WIDTH_PX = 176;

/**
 * 数量档位：仅作测量不可用时的初始档位参考（首帧前 / jsdom 等无布局
 * 环境），溢出判据（tabCompressTierForWidth）优先于它。
 * 给定标签数返回档位：0=不压缩，1..4=TAB_COMPRESS_TIERS 下标+1。
 */
export function tabCompressTier(tabCount: number): number {
  let tier = 0;
  for (let index = 0; index < TAB_COMPRESS_TIERS.length; index += 1) {
    if (tabCount >= TAB_COMPRESS_TIERS[index].minTabs) tier = index + 1;
  }
  return tier;
}

/**
 * 溢出驱动档位（纯函数）：给定标签条可用宽度与标签数，返回「最小的
 * 放得下的档位」。宽度 ≤0（测量不可用）时回退到数量档位。档宽差
 * 22~26px，可用宽度误差几个像素不会引起跳档抖动。
 */
export function tabCompressTierForWidth(availableWidth: number, tabCount: number): number {
  if (tabCount <= 0) return 0;
  if (!(availableWidth > 0)) return tabCompressTier(tabCount);
  if (tabCount * TAB_COMPRESS_BASE_WIDTH_PX <= availableWidth) return 0;
  for (let index = 0; index < TAB_COMPRESS_TIERS.length; index += 1) {
    if (tabCount * TAB_COMPRESS_TIERS[index].widthPx <= availableWidth) return index + 1;
  }
  return TAB_COMPRESS_TIERS.length;
}

/**
 * 测量标签条的可用宽度：`.tabbar` 内容宽，减去除标签条外的兄弟项占宽
 * 与列间距。可伸缩兄弟（spacer/命令框）按其 min-width 计——剩余空间本来
 * 就是留给标签条的空隙；固定兄弟（新建按钮等）按实际占宽计。最后与
 * `.tabbar__tabs` 的 max-width 上限（calc(100% - 36px)）取小。测量值与
 * 当前档位无关（可伸缩项恒按 min-width 计），所以档位变化不会反过来
 * 改变测量值，无反馈回路。
 */
const TABBAR_TABS_MAX_WIDTH_RESERVE_PX = 36;

function measureTabStripAvailWidth(bar: HTMLElement, strip: HTMLElement): number {
  const barStyle = window.getComputedStyle(bar);
  const barInner =
    bar.clientWidth - (Number.parseFloat(barStyle.paddingLeft) || 0) - (Number.parseFloat(barStyle.paddingRight) || 0);
  if (!(barInner > 0)) return 0;
  const gap = Number.parseFloat(barStyle.columnGap) || Number.parseFloat(barStyle.gap) || 0;
  const children = Array.from(bar.children);
  let availFlex = barInner - gap * Math.max(0, children.length - 1);
  for (const child of children) {
    if (child === strip) continue;
    const style = window.getComputedStyle(child);
    const rect = child.getBoundingClientRect();
    const margins = (Number.parseFloat(style.marginLeft) || 0) + (Number.parseFloat(style.marginRight) || 0);
    const grow = Number.parseFloat(style.flexGrow) || 0;
    const minWidth = Number.parseFloat(style.minWidth) || 0;
    availFlex -= grow > 0 && minWidth > 0 ? minWidth : rect.width + margins;
  }
  const avail = Math.min(availFlex, barInner - TABBAR_TABS_MAX_WIDTH_RESERVE_PX);
  return Math.max(0, Math.round(avail));
}

// tl1797：tabDisplayTitle/tabFullTitle 迁 lib/tabHoverCard.ts（原位删除，
// import 承接——标签条与悬停卡片同一事实源，不复制两份标题拼接逻辑）。

function tabMode(tab: TabMeta): Mode {
  return normalizeMode(tab.mode);
}

/**
 * 任务 504 色调阶梯（纯函数）：给定协作模式与审批模式，返回该标签的
 * 模式色调档位（写在 data-mode-tint 上，由 styles.css 的任务504 独立段
 * 映射为低透明底色——651 起降为 10%）；null = 不着色（ask + normal 默认
 * 态）。仅任务 651 background 档消费本函数。
 *
 * 优先级（高→低）：autopilot > yolo > auto > goal > plan。审批档位压过
 * 协作档位——用户点名的四档（询问/自动/YOLO/autopilot）以审批为轴；
 * autopilot 恒含 yolo 审批，是最自主的状态故居首。一签一色，四档各自
 * 色相可辨：询问=无色（基线）、自动=蓝、YOLO=红、autopilot=橙；
 * goal=青、plan=紫为协作档补充（任务 614 语义色调映射，与模式条对齐：
 * autopilot 原紫让位给 plan，改随 --mode-autopilot-* 橙）。模式全文仍由
 * hover title 承接。
 */
export type TabModeTint = "autopilot" | "yolo" | "auto" | "goal" | "plan";

export function tabModeTintFor(collaborationMode: CollaborationMode, toolApprovalMode: ToolApprovalMode): TabModeTint | null {
  if (collaborationMode === "autopilot") return "autopilot";
  if (toolApprovalMode === "yolo") return "yolo";
  if (toolApprovalMode === "auto") return "auto";
  if (collaborationMode === "goal") return "goal";
  if (collaborationMode === "plan") return "plan";
  return null;
}

function projectAccentStyle(color?: string): CSSProperties | undefined {
  const value = projectColorValue(color);
  if (!value) return undefined;
  return { "--project-accent": value } as CSSProperties;
}

export const TabBar = memo(function TabBar({ tabs, activeTabId, onTabChange, onTabClose, onTabsClose, onTabStopAndClose, onTabsReorder, onNewTab, onOpenPalette, commandCompact = false, revealActiveSignal = 0, splitTabId = null, onToggleSplit, onFetchLastSessionWorkspace, onNewTabInWorkspace, onFetchTabHoverInfo, logDirectory }: TabBarProps) {
  // Task 70-1: the split is an experiment - with the switch off the menu below is
  // exactly the pre-split list.
  const [splitViewEnabled, setSplitViewEnabled] = useState(isSplitViewEnabled());
  useEffect(() => onSplitViewEnabledChange(setSplitViewEnabled), []);
  // 任务 506：压缩开关走 lab 模块门（设置保存即重放快照，无需重启），
  // 关闭时 tier 恒为 0，不注入任何行内样式。
  const [tabCompressEnabled, setTabCompressEnabled] = useState(labFlagEnabled("tabCompress"));
  useEffect(() => onLabFlagsChange(() => setTabCompressEnabled(labFlagEnabled("tabCompress"))), []);
  // 任务 651：标签权限指示三档（badge | off | background，默认 badge）。
  // background 档以 10% 低透明模式底色代替 plan/goal/auto/yolo 文本徽章，
  // off 档连徽章一并隐藏，badge 档徽章渲染与旧路径逐字一致；服务端把
  // 504 legacy bool 解析进同一设置，设置保存即重放快照，无需重启。
  const [permIndicator, setPermIndicator] = useState(tabPermissionIndicatorMode);
  useEffect(() => onLabFlagsChange(() => setPermIndicator(tabPermissionIndicatorMode())), []);
  // 任务 506 溢出驱动：测量标签条可用宽度（0=测量不可用，档位退回数量
  // 分档参考）。useLayoutEffect 在首帧绘制前完成首次测量，避免先按回退
  // 档位画一帧再跳档的闪动；窗口/面板尺寸变化由 ResizeObserver 跟随。
  const barRef = useRef<HTMLDivElement>(null);
  const tabsStripRef = useRef<HTMLDivElement>(null);
  const [measuredAvailWidth, setMeasuredAvailWidth] = useState(0);
  const measureAvailWidth = useCallback(() => {
    const bar = barRef.current;
    const strip = tabsStripRef.current;
    if (!bar || !strip) return;
    setMeasuredAvailWidth(measureTabStripAvailWidth(bar, strip));
  }, []);
  const { t, locale } = useI18n();
  // tl2408：复制叶的剪贴板出口与项目栏会话右键同式（writeClipboardText +
  // msg.copied toast；失败静默——沿用现有出口的既有行为）。
  const { showToast } = useToast();
  const copyToClipboard = useCallback((value: string) => {
    void writeClipboardText(value)
      .then(() => showToast(t("msg.copied")))
      .catch(() => {});
  }, [showToast, t]);
  const [draggingTabId, setDraggingTabId] = useState<string | null>(null);
  const [dropTarget, setDropTarget] = useState<{ id: string; side: DropSide } | null>(null);
  const [menuTabId, setMenuTabId] = useState<string | null>(null);
  const [menuPoint, setMenuPoint] = useState<ContextMenuPoint | null>(null);
  // 任务546：「新建」旁的下拉——沿用最近一次活动会话的目录。拉取到候选才
  // 弹菜单（无候选/桥接失败时不出现入口项），主按钮（左侧 +）行为逐字不变。
  const [newMenuOpen, setNewMenuOpen] = useState(false);
  const [newMenuPoint, setNewMenuPoint] = useState<ContextMenuPoint | null>(null);
  const [lastWorkspace, setLastWorkspace] = useState<LastSessionWorkspaceInfo | null>(null);
  const lastMenuEnabled = Boolean(onFetchLastSessionWorkspace && onNewTabInWorkspace);
  const suppressClickRef = useRef(false);
  const tabRefs = useRef(new Map<string, HTMLButtonElement>());
  const hoverPrefetchTimer = useRef<number | null>(null);
  // tl1797：悬停卡片定时器与状态。fetchGen 计数丢弃过期 resolver 结果
  // （快速划过多签时，慢返回不得覆盖另一签的卡片数据）。
  const [hoverCard, setHoverCard] = useState<TabHoverCardState | null>(null);
  const hoverCardTimer = useRef<number | null>(null);
  const hoverCardFetchGen = useRef(0);
  const backendActiveTabId = tabs.find((tab) => tab.active)?.id;
  const activeTabIdExists = Boolean(activeTabId && tabs.some((tab) => tab.id === activeTabId));
  const resolvedActiveTabId = activeTabIdExists ? activeTabId : backendActiveTabId;
  const tabOrderKey = tabs.map((tab) => tab.id).join("\u0000");

  useEffect(() => {
    if (!resolvedActiveTabId) return;
    const frame = window.requestAnimationFrame(() => {
      tabRefs.current.get(resolvedActiveTabId)?.scrollIntoView({
        block: "nearest",
        inline: "nearest",
      });
    });
    return () => window.cancelAnimationFrame(frame);
  }, [backendActiveTabId, resolvedActiveTabId, revealActiveSignal, tabOrderKey]);

  useEffect(() => () => cancelHoverPrefetch(), []);

  // ── tl1797：tab 悬停卡片 ────────────────────────────────────────────────
  // 400ms 延迟弹卡（任务书定档）；移出/拖拽/右键菜单/关闭即收。extra 由
  // App 注入的 resolver 异步拉取（树查找+ContextUsageForTab），卡片即时
  // 渲染直读区块、extra 到达后填充（tl1769 职责行按需拉取同款）。
  const cancelTabHoverCard = useCallback(() => {
    if (hoverCardTimer.current !== null) {
      window.clearTimeout(hoverCardTimer.current);
      hoverCardTimer.current = null;
    }
    hoverCardFetchGen.current += 1;
    setHoverCard((current) => (current ? null : current));
  }, []);

  const scheduleTabHoverCard = useCallback((element: HTMLElement, tab: TabMeta) => {
    if (hoverCardTimer.current !== null) window.clearTimeout(hoverCardTimer.current);
    hoverCardTimer.current = window.setTimeout(() => {
      hoverCardTimer.current = null;
      if (!element.isConnected) return;
      const generation = hoverCardFetchGen.current + 1;
      hoverCardFetchGen.current = generation;
      setHoverCard({ tabId: tab.id, anchor: element, extra: null });
      if (!onFetchTabHoverInfo) return;
      // Promise 链包一层：resolver 同步返回/同步抛错（测试桩、未来的轻量
      // 实现）都走同一异步链，不炸 setTimeout 回调。
      void Promise.resolve().then(() => onFetchTabHoverInfo(tab)).then((extra) => {
        if (hoverCardFetchGen.current !== generation) return;
        setHoverCard((current) => (current && current.tabId === tab.id ? { ...current, extra: extra ?? null } : current));
      }).catch(() => {
        // resolver 失败 = 补充数据缺席；卡片保持直读区块，不弹错误。
      });
    }, HOVER_CARD_DELAY_MS);
  }, [onFetchTabHoverInfo]);

  // 被悬停的 tab 关闭/不可见后卡片必须跟着消失（标签条重排、批量关闭）。
  const hoverCardTabId = hoverCard?.tabId;
  useEffect(() => {
    if (!hoverCardTabId) return;
    if (tabs.some((tab) => tab.id === hoverCardTabId)) return;
    cancelTabHoverCard();
  }, [cancelTabHoverCard, hoverCardTabId, tabs]);

  useEffect(() => () => {
    if (hoverCardTimer.current !== null) window.clearTimeout(hoverCardTimer.current);
  }, []);


  const handleClose = (tabId: string) => {
    onTabClose(tabId);
  };

  const clearDragState = () => {
    setDraggingTabId(null);
    setDropTarget(null);
  };

  const dropSideForEvent = (event: DragEvent<HTMLButtonElement>): DropSide => {
    const rect = event.currentTarget.getBoundingClientRect();
    return event.clientX > rect.left + rect.width / 2 ? "after" : "before";
  };

  const reorderTabIds = (draggedId: string, targetId: string, side: DropSide): string[] => {
    const ids = tabs.map((tab) => tab.id);
    const from = ids.indexOf(draggedId);
    const target = ids.indexOf(targetId);
    if (from < 0 || target < 0 || draggedId === targetId) return ids;
    const next = ids.filter((id) => id !== draggedId);
    const targetAfterRemoval = next.indexOf(targetId);
    const insertAt = side === "after" ? targetAfterRemoval + 1 : targetAfterRemoval;
    next.splice(insertAt, 0, draggedId);
    return next;
  };

  const handleDragStart = (event: DragEvent<HTMLButtonElement>, tabId: string) => {
    cancelTabHoverCard();
    setDraggingTabId(tabId);
    setDropTarget(null);
    // tl2409（R1）：允许 copy——输入框接收对象引用落点用 dropEffect=copy；
    // 既有树内重排/分屏跨组的 move 消费不受影响（copyMove 允许 move）。
    event.dataTransfer.effectAllowed = "copyMove";
    event.dataTransfer.setData("text/plain", tabId);
    // tl2409（R1）：追加统一对象引用载荷——只追加新类型，不改 text/plain
    // 原值格式。仅当标签带可靠主题身份（topicId 非空）才生成会话引用；
    // 不能把任意标签 ID 当会话 ID（desktop/tabs.go 同口径），file 型标签
    // 与无主题身份的标签不生成。
    const draggedTab = tabs.find((candidate) => candidate.id === tabId);
    const topicId = (draggedTab?.topicId ?? "").trim();
    if (draggedTab && topicId && draggedTab.tabType !== "file" && draggedTab.scope !== "file") {
      writeObjectRefDrag(event.dataTransfer, {
        kind: "session",
        id: topicId,
        topicId,
        title: (draggedTab.topicTitle || draggedTab.label || "").replace(/^●\s*/, "") || tabId,
        ...(draggedTab.workspaceName ? { projectName: draggedTab.workspaceName } : {}),
        ...(draggedTab.workspaceRoot ? { projectRoot: draggedTab.workspaceRoot } : {}),
      });
    }
  };

  const handleDragOver = (event: DragEvent<HTMLButtonElement>, tabId: string) => {
    if (!draggingTabId || draggingTabId === tabId) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    setDropTarget({ id: tabId, side: dropSideForEvent(event) });
  };

  const handleDrop = (event: DragEvent<HTMLButtonElement>, tabId: string) => {
    event.preventDefault();
    const draggedId = draggingTabId || event.dataTransfer.getData("text/plain");
    const side = dropTarget?.id === tabId ? dropTarget.side : dropSideForEvent(event);
    clearDragState();
    if (!draggedId || draggedId === tabId) return;
    // Task 70 二期: with a split open a drop that lands on the OTHER group's
    // tab moves the tab across instead of reordering inside one group. Both
    // directions ride the same toggle the context menu uses: replacing the
    // secondary, or clearing it (which closes the split).
    const cross = crossGroupDropIntent(draggedId, tabId, splitTabId);
    if (cross && onToggleSplit) {
      suppressClickRef.current = true;
      onToggleSplit(draggedId);
      return;
    }
    const next = reorderTabIds(draggedId, tabId, side);
    if (next.join("\u0000") !== tabs.map((tab) => tab.id).join("\u0000")) {
      suppressClickRef.current = true;
      onTabsReorder(next);
    }
  };

  const cancelHoverPrefetch = () => {
    if (hoverPrefetchTimer.current === null) return;
    window.clearTimeout(hoverPrefetchTimer.current);
    hoverPrefetchTimer.current = null;
  };

  const scheduleHoverPrefetch = (tab: TabMeta) => {
    cancelHoverPrefetch();
    if (tab.id === resolvedActiveTabId) return;
    const sessionPath = (tab.sessionPath ?? "").trim();
    if (!sessionPath) return;
    hoverPrefetchTimer.current = window.setTimeout(() => {
      hoverPrefetchTimer.current = null;
      prefetchTabTranscript({
        tabId: tab.id,
        sessionPath,
        revision: tab.sessionRevision,
        digest: tab.sessionDigest,
      });
    }, HOVER_PREFETCH_DEBOUNCE_MS);
  };

  const handleTabClick = (tabId: string) => {
    if (suppressClickRef.current) {
      suppressClickRef.current = false;
      return;
    }
    onTabChange(tabId);
  };

  const handleTabAuxClick = (event: ReactMouseEvent<HTMLButtonElement>, tabId: string) => {
    // DOM MouseEvent.button: 1 is the auxiliary button, normally the middle/wheel button.
    if (event.button !== 1) return;
    event.preventDefault();
    event.stopPropagation();
    handleClose(tabId);
  };

  const openTabMenu = (event: ReactMouseEvent<HTMLButtonElement> | ReactKeyboardEvent<HTMLButtonElement>, tabId: string) => {
    event.preventDefault();
    event.stopPropagation();
    cancelTabHoverCard();
    setMenuTabId(tabId);
    setMenuPoint(contextMenuPointFromEvent(event));
  };

  const closeNewMenu = useCallback(() => {
    setNewMenuOpen(false);
    setNewMenuPoint(null);
  }, []);
  const openNewMenu = useCallback(async (event: ReactMouseEvent<HTMLButtonElement>) => {
    if (!onFetchLastSessionWorkspace) return;
    const point = contextMenuPointFromEvent(event);
    let hint: LastSessionWorkspaceInfo | null = null;
    try {
      hint = await onFetchLastSessionWorkspace();
    } catch {
      return;
    }
    if (!hint?.path) return;
    setLastWorkspace(hint);
    setNewMenuPoint(point);
    setNewMenuOpen(true);
  }, [onFetchLastSessionWorkspace]);

  const closeTabMenu = useCallback(() => {
    setMenuTabId(null);
    setMenuPoint(null);
  }, []);

  const closeTabsFromMenu = (tabIds: string[], nextActiveTabId?: string) => {
    closeTabMenu();
    onTabsClose(tabIds, nextActiveTabId);
  };

  // Task 70-4: with a split open the strip reads as two groups - the primary pane's
  // tabs first, then a divider, then the tab shown in the secondary pane.
  const orderedTabs = useMemo(() => {
    if (!splitTabId) return tabs;
    const secondary = tabs.find((tab) => tab.id === splitTabId);
    if (!secondary) return tabs;
    return [...tabs.filter((tab) => tab.id !== splitTabId), secondary];
  }, [tabs, splitTabId]);

  // tl2584: keep only the anchor ID across renders. Reordering or toggling a
  // split while the menu is open must update the count and action together.
  const menuTab = menuTabId ? orderedTabs.find((tab) => tab.id === menuTabId) : undefined;
  const closeRight = selectCloseRightIds(orderedTabs, menuTabId, resolvedActiveTabId);
  useEffect(() => {
    if (menuTabId && !menuTab) closeTabMenu();
  }, [menuTabId, menuTab, closeTabMenu]);

  // tl2408：右键目标 tab 及其四叶取值——与标题栏「更多」菜单同一字段/同一式
  // （TopicbarMoreMenuContent：topicTitle / sessionPath / logDirectory /
  // topicId||id），不另造第二套口径。
  const menuTopicTitle = menuTab?.topicTitle || "";
  const menuSessionPath = menuTab?.sessionPath ?? "";
  const menuSessionId = menuTab ? (menuTab.topicId || menuTab.id) : "";
  const tabMenuItems: ContextMenuItem[] = menuTabId && menuTab
    ? [
        ...(splitViewEnabled
          ? [{
              key: "split-view",
              label: splitTabId && splitTabId === menuTabId ? t("tabBar.closeSplitView") : t("tabBar.splitView"),
              disabled: tabs.length <= 1,
              onSelect: () => onToggleSplit?.(menuTabId),
            }]
          : []),
        {
          key: "mark-all-read",
          icon: <CheckCheck size={13} />,
          // wt-zcode-288：当前上下文 = 打开的全部标签页对应的会话。
          label: t("projectTree.markAllRead"),
          onSelect: () => markTabsAllRead(tabs),
        },
        // tl2408：标签页右键「复制 ▸」——四叶顺序/图标/文案键与项目栏会话
        // 右键（ProjectTree copy-info）逐项相同，取值与标题栏「更多」菜单
        // 同源（见上方 menuTopicTitle 等四个局部量）；远端标签页整体不显示
        // （同项目栏 !node.remoteSession 口径），取值源缺失置灰不隐藏；
        // 叶点击后菜单自动关闭（ContextMenu 契约），无需再调 closeTabMenu。
        ...(!(menuTab?.remote) ? [{
          type: "submenu" as const,
          key: "copy-info",
          icon: <Copy size={13} />,
          label: t("topicBar.copyInfo"),
          items: [
            {
              key: "copy-session-name",
              icon: <MessageSquare size={13} />,
              label: t("topicBar.copyName"),
              disabled: !menuTopicTitle,
              onSelect: () => copyToClipboard(menuTopicTitle),
            },
            {
              key: "copy-session-path",
              icon: <Folder size={13} />,
              label: t("topicBar.copySessionPath"),
              disabled: !menuSessionPath,
              onSelect: () => copyToClipboard(menuSessionPath),
            },
            {
              key: "copy-log-path",
              icon: <FileText size={13} />,
              label: t("topicBar.copyLogPath"),
              disabled: !logDirectory,
              onSelect: () => copyToClipboard(logDirectory ?? ""),
            },
            {
              key: "copy-session-id",
              icon: <FileJson size={13} />,
              label: t("topicBar.copySessionId"),
              disabled: !menuSessionId,
              onSelect: () => copyToClipboard(menuSessionId),
            },
          ] satisfies ContextMenuItem[],
        }] : []),
        {
          // tl1290: the last tab is closable — the backend replenishes a fresh
          // session tab after the close, so no length guard on this item.
          key: "close-current",
          label: t("tabBar.closeTab"),
          onSelect: () => closeTabsFromMenu([menuTabId]),
        },
        ...(onTabStopAndClose
          ? [{
              key: "stop-and-close",
              label: t("tabBar.stopAndCloseTab"),
              onSelect: () => {
                const target = menuTabId;
                closeTabMenu();
                if (target) onTabStopAndClose(target);
              },
            }]
          : []),
        {
          key: "close-other",
          label: t("tabBar.closeOtherTabs"),
          disabled: tabs.length <= 1,
          onSelect: () => {
            const target = selectCloseOtherIds(tabs, menuTabId);
            closeTabsFromMenu(target.ids, target.nextActiveTabId);
          },
        },
        {
          // 任务 368：关闭非活跃标签页——保留的是「当前活跃标签」而非右击的
          // 那个（对齐 Chrome「关闭其他标签页」语义，锚点=活跃而非锚点=右击）。
          // 无副作用：批量关闭走 keep_running（任务 223），会话零删除，无确认弹窗。
          key: "close-inactive",
          label: t("tabBar.closeInactiveTabs"),
          disabled: tabs.length <= 1,
          onSelect: () => {
            const target = selectCloseInactiveIds(tabs, resolvedActiveTabId);
            closeTabsFromMenu(target.ids, target.nextActiveTabId);
          },
        },
        {
          key: "close-right",
          label: t("tabBar.closeTabsToRight", { count: closeRight.ids.length }),
          disabled: closeRight.ids.length === 0,
          onSelect: () => closeTabsFromMenu(closeRight.ids, closeRight.nextActiveTabId),
        },
      ]
    : [];

  // 任务 506 溢出驱动：开关开启时测量标签条可用宽度（0=测量不可用，档位
  // 退回数量分档参考）。useLayoutEffect 在首帧绘制前完成首次测量，避免先
  // 按回退档位画一帧再跳档的闪动；窗口/面板尺寸变化由 ResizeObserver 跟随
  // （仓内既有守卫模式：环境不提供时跳过，靠依赖变化重测兜底）。
  // 任务 818（817 修复）：观察目标改为 .tabbar 根节点——原观察 .tabbar__tabs
  // 在 theme-style（graphite）下 strip 是 width: max-content 内容定宽，已收缩
  // 档时窗口拉宽/最大化/跨屏 strip 尺寸纹丝不动，观察器永不触发，档位锁死
  // 在历史窄值。bar 恒 flex 撑满容器，任何窗口变化必触发；测量值与档位解耦
  // （可伸缩兄弟恒按 min-width 计），无反馈环。另补 window resize 监听兜底：
  // 与 ResizeObserver 互为冗余，覆盖 RO 缺席环境与 per-monitor DPI 变化
  // （WebView2 的 DPI 变化会派发 resize 事件），故置于 RO 守卫之外。
  const tabCount = orderedTabs.length;
  useLayoutEffect(() => {
    if (!tabCompressEnabled) return;
    measureAvailWidth();
    const bar = barRef.current;
    const observer = typeof ResizeObserver !== "undefined" && bar
      ? new ResizeObserver(() => measureAvailWidth())
      : null;
    if (bar && observer) observer.observe(bar);
    window.addEventListener("resize", measureAvailWidth);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", measureAvailWidth);
    };
  }, [measureAvailWidth, tabCompressEnabled, tabCount, commandCompact]);

  // 任务 506：开关开启时按溢出判据（可用宽度 vs 标签需求宽度）取最小够用
  // 档位，把档位宽度写进行内 `--tabbar-tab-width`；tier 0（含开关关闭、
  // 放得下的场景）不注入任何样式 = 与旧渲染逐像素等价。
  const compressTier = tabCompressEnabled ? tabCompressTierForWidth(measuredAvailWidth, tabCount) : 0;
  const compressStyle = compressTier > 0
    ? ({ "--tabbar-tab-width": `${TAB_COMPRESS_TIERS[compressTier - 1].widthPx}px` } as CSSProperties)
    : undefined;
  // 任务 506 判据修正（697 回归）：只有压缩 tier 3（100px 档）起文本徽章
  // 才让位 hover title（宽度不足徽章挤标题）——原 `compressTier > 0` 前置
  // 门禁把 tier 0（压缩开关关闭的默认装机态，或 ≤8 签放得下）的徽章一并
  // 灭掉，判据口径过宽；651 装机实测暴露为「背景色档切回徽章档后徽章不
  // 渲染」（background 档底色不依赖压缩档，切回徽章档徽章却回不来）。
  // 任务 651 三档语义：badge 档渲染徽章、background 档底色代替徽章（可
  // 着色档位集合 ⊇ 徽章集合）、off 档徽章一并隐藏。
  const badgesVisible = permIndicator === "badge" && compressTier < 3;

  // 任务546：菜单项文案与路径副标题；失效态在标签上直说（将用默认目录），
  // 选择后的回落与提示由挂载点的 onNewTabInWorkspace 处理。
  const newMenuItems: ContextMenuItem[] = useMemo(() => {
    if (!lastWorkspace?.path || !onNewTabInWorkspace) return [];
    return [
      {
        key: "last-session-workspace",
        icon: <FolderSymlink size={13} />,
        label: (
          <span className="tabbar__newmenu">
            <span className="tabbar__newmenu-title">
              {lastWorkspace.usable ? t("tabBar.lastCwd") : t("tabBar.lastCwdStale")}
            </span>
            <span className="tabbar__newmenu-path" title={lastWorkspace.path}>{lastWorkspace.path}</span>
            {lastWorkspace.sessionTitle
              ? <span className="tabbar__newmenu-source">{t("tabBar.lastCwdFrom", { title: lastWorkspace.sessionTitle })}</span>
              : null}
          </span>
        ),
        onSelect: () => onNewTabInWorkspace(lastWorkspace),
      },
    ];
  }, [lastWorkspace, onNewTabInWorkspace, t]);

  // ── tl1797：悬停卡片数据面 ─────────────────────────────────────────────
  // useTick 驱动运行中的已耗时/相对时间每秒重算（workStatus.ts 既有件，
  // 隐藏 webview 节流时 visibilitychange 立即补一帧）；卡片随 tab props
  // 更新自动重渲染（running/turnStatus 变化零额外订阅）。
  const hoverCardTab = hoverCard ? orderedTabs.find((tab) => tab.id === hoverCard.tabId) : undefined;
  const hoverNow = useTick(Boolean(hoverCardTab?.running));
  const hoverSections: TabHoverCardSections | null = hoverCard && hoverCardTab
    ? tabHoverCardModel(hoverCardTab, hoverCard.extra ?? undefined, t, hoverNow, locale)
    : null;
  const hoverAnchorRect = hoverCard?.anchor.isConnected ? hoverCard.anchor.getBoundingClientRect() : null;
  // 水平钳位：卡片最宽 360px + 8px 边距；窗口过窄退到左缘 8px。
  const hoverLeft = hoverAnchorRect
    ? Math.min(Math.max(hoverAnchorRect.left, 8), Math.max(8, window.innerWidth - 368))
    : 8;
  const hoverTop = hoverAnchorRect ? hoverAnchorRect.bottom + 8 : 8;

  return (
    <div
      ref={barRef}
      className="tabbar"
      style={compressStyle}
      data-tab-compress={tabCompressEnabled ? "on" : undefined}
      data-tab-tier={compressTier > 0 ? compressTier : undefined}
    >
      <div ref={tabsStripRef} className="tabbar__tabs">
        {orderedTabs.map((tab) => {
          const displayTitle = tabDisplayTitle(tab);
          const fullTitle = tabFullTitle(tab);
          const mode = tabMode(tab);
          const collaborationMode = normalizeCollaborationMode(tab.collaborationMode, tab.goal, mode);
          const planMode = collaborationMode === "plan";
          const goalMode = collaborationMode === "goal";
          const toolApprovalMode = normalizeToolApprovalMode(tab.toolApprovalMode, mode);
          // 任务 619 ②: a restored-but-not-yet-built tab (lazy background
          // restore) shows a "未加载" badge. Only the previously-active and
          // autopilot tabs build at startup now; the rest load on click. The
          // visible tabs (active + split secondary) are excluded — they are
          // either already loading with their own transcript placeholder or
          // fully built.
          const notLoaded = !tab.ready
            && tab.runtime?.phase === "starting"
            && tab.id !== resolvedActiveTabId
            && tab.id !== splitTabId;
          // 任务 730: a pending-prompt tab is waiting on the user, not running —
          // the strip projection already skips it; the marker classes re-guard
          // here so spinner and「待确认」can never coexist, and the hover title
          // names the waiting state with the same wording the tree pill uses.
          const waitingConfirmation = Boolean(tab.pendingPrompt);
          // tl 1266: backend 已把实体查无（session_missing）的 tab 投影为
          // 非 running + failed issue；这里再防御一层——running 类与断开态
          // 互斥，徽章/hover title 承接「已断开」文案（含活跃 tab：断开是
          // 状态真相，不像「未加载」只属于后台骨架）。
          const sessionMissing = tab.runtime?.issue?.code === "session_missing";
          const runningMarker = tab.running && !waitingConfirmation && !sessionMissing;
          const stateTitle = [
            runningMarker ? "Running" : "",
            waitingConfirmation ? t("projectTree.status.waitingConfirmation") : "",
            planMode ? "Plan" : "",
            goalMode ? "Goal" : "",
            // 任务 711：autopilot 状态进 hover title（原缺——autopilot 档此前
            // 只能看到「YOLO approval」，档位本身不可见）。
            collaborationMode === "autopilot" ? "Autopilot" : "",
            toolApprovalMode === "auto" ? "Auto approve" : "",
            toolApprovalMode === "yolo" ? "YOLO approval" : "",
            notLoaded ? t("tabBar.notLoaded") : "",
            sessionMissing ? t("tabBar.disconnected") : "",
          ].filter(Boolean).join(" · ");
          const annotatedTitle = stateTitle ? `${stateTitle} · ${fullTitle}` : fullTitle;
          // 任务 651：background 档按色调阶梯取本签档位；badge/off 档（或
          // 默认态 ask+normal）恒为 null → 不写 data-mode-tint，样式零匹配。
          const modeTint = permIndicator === "background" ? tabModeTintFor(collaborationMode, toolApprovalMode) : null;
          return (
            <Fragment key={tab.id}>
              {splitTabId === tab.id && <span className="tabbar__split-divider" aria-hidden="true" />}
            <button
              ref={(node) => {
                if (node) {
                  tabRefs.current.set(tab.id, node);
                } else {
                  tabRefs.current.delete(tab.id);
                }
              }}
              draggable
              className={[
                "tabbar__tab",
                tab.id === resolvedActiveTabId ? "tabbar__tab--active" : "",
                runningMarker ? "tabbar__tab--running" : "",
                toolApprovalMode === "yolo" ? "tabbar__tab--yolo" : "",
                draggingTabId === tab.id ? "tabbar__tab--dragging" : "",
                dropTarget?.id === tab.id ? `tabbar__tab--drop-${dropTarget.side}` : "",
              ].filter(Boolean).join(" ")}
              title={hoverCard?.tabId === tab.id ? undefined : annotatedTitle}
              aria-label={annotatedTitle}
              data-mode-tint={modeTint ?? undefined}
              style={projectAccentStyle(tab.projectColor)}
              onClick={() => handleTabClick(tab.id)}
              onAuxClick={(event) => handleTabAuxClick(event, tab.id)}
              onMouseEnter={(event) => {
                scheduleHoverPrefetch(tab);
                scheduleTabHoverCard(event.currentTarget, tab);
              }}
              onMouseLeave={() => {
                cancelHoverPrefetch();
                cancelTabHoverCard();
              }}
              onMouseDown={(event) => {
                // Prevent the browser/webview middle-click auto-scroll before auxclick fires.
                if (event.button === 1) event.preventDefault();
              }}
              onContextMenu={(event) => openTabMenu(event, tab.id)}
              onKeyDown={(event) => {
                if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
                  openTabMenu(event, tab.id);
                }
              }}
              onDragStart={(event) => handleDragStart(event, tab.id)}
              onDragOver={(event) => handleDragOver(event, tab.id)}
              onDrop={(event) => handleDrop(event, tab.id)}
              onDragEnd={clearDragState}
            >
              {tab.tabType === "file" || tab.scope === "file" ? (
                <FileText size={12} className="tabbar__file-icon" />
              ) : (
                <span
                  className={[
                    "tabbar__status",
                    runningMarker ? "tabbar__status--running" : "",
                  ].filter(Boolean).join(" ")}
                />
              )}
              <span className="tabbar__tab-label">{displayTitle}</span>
              {/* 任务 619 ②: load-state badge, independent of the 506 mode-badge
                  gate (badgesVisible only opens under compression) — the user
                  must see it at any width. Still yields at tier 3 (84-100px),
                  where the hover title carries it instead. */}
              {notLoaded && !sessionMissing && compressTier < 3 && <span className="tabbar__mode-badge tabbar__mode-badge--plan">{t("tabBar.notLoaded")}</span>}
              {/* tl 1266: 实体查无的「已断开」徽章——断开是状态真相，活跃 tab
                  也显示（事故截图正是活跃 tab 挂残影）；深压缩档（tier 3）由
                  hover title 承接文案，与未加载徽章同一让位规则。
                  断开优先于「未加载」：同一槽位只渲染一个徽章——断开是更强的
                  状态真相（未加载只是还没读入，断开是实体已不存在）。 */}
              {sessionMissing && compressTier < 3 && <span className="tabbar__mode-badge tabbar__mode-badge--session-missing">{t("tabBar.disconnected")}</span>}
              {tab.isolatedWorktree && <WorktreeBadge size={11} />}
              {badgesVisible && planMode && <span className="tabbar__mode-badge tabbar__mode-badge--plan">plan</span>}
              {badgesVisible && goalMode && <span className="tabbar__mode-badge tabbar__mode-badge--goal">goal</span>}
              {badgesVisible && toolApprovalMode === "auto" && <span className="tabbar__mode-badge tabbar__mode-badge--auto">auto</span>}
              {/* 任务 711：autopilot 档显橙「autopilot」徽章并压过 yolo——
                  此前无 autopilot 分支，而 Go 侧 tab 快照 collaborationMode
                  恒为 normal（currentTabCollaborationMode 缺分支，711 修复），
                  autopilot 恒含 yolo 审批 → 徽章落到 yolo 红（用户实测截图）。
                  压过方向与 tabModeTintFor 阶梯（504）同序。 */}
              {badgesVisible && collaborationMode === "autopilot" && <span className="tabbar__mode-badge tabbar__mode-badge--autopilot">autopilot</span>}
              {badgesVisible && toolApprovalMode === "yolo" && collaborationMode !== "autopilot" && <span className="tabbar__mode-badge tabbar__mode-badge--yolo">yolo</span>}
              <span
                className="tabbar__tab-close"
                onClick={(e) => {
                  e.stopPropagation();
                  handleClose(tab.id);
                }}
              >
                <X size={10} />
              </span>
            </button>
            </Fragment>
          );
        })}
      </div>
      <Tooltip label={t("tabBar.newSession")}>
        <button className="tabbar__new" type="button" aria-label={t("tabBar.newSession")} onClick={onNewTab}>
          <Plus size={13} />
        </button>
      </Tooltip>
      {lastMenuEnabled && (
        <button
          className="tabbar__new-caret"
          type="button"
          aria-label={t("tabBar.newSessionMore")}
          aria-haspopup="menu"
          aria-expanded={newMenuOpen}
          onClick={(event) => void openNewMenu(event)}
        >
          <ChevronDown size={9} />
        </button>
      )}
      {onOpenPalette && <span className="tabbar__spacer" aria-hidden="true" />}
      {onOpenPalette && (
        <button
          className={["tabbar__command", commandCompact ? "tabbar__command--compact" : ""].filter(Boolean).join(" ")}
          type="button"
          onClick={onOpenPalette}
          aria-label={t("palette.placeholder")}
          title={t("palette.placeholder")}
        >
          <Search size={commandCompact ? 16 : 13} className="tabbar__command-icon" />
          {!commandCompact && (
            <>
              <span className="tabbar__command-text tabbar__command-text--full">{t("tabBar.commandSearch")}</span>
              <span className="tabbar__command-text tabbar__command-text--compact">{t("tabBar.commandSearchCompact")}</span>
              <kbd className="tabbar__command-kbd">⌘K</kbd>
            </>
          )}
        </button>
      )}
      <ContextMenu
        open={Boolean(menuTab)}
        point={menuPoint}
        items={tabMenuItems}
        minWidth={170}
        ariaLabel={t("tabBar.tabActions")}
        onClose={closeTabMenu}
      />
      <ContextMenu
        open={newMenuOpen}
        point={newMenuPoint}
        items={newMenuItems}
        minWidth={240}
        ariaLabel={t("tabBar.newSessionMore")}
        onClose={closeNewMenu}
      />
      {hoverCard && hoverSections && createPortal(
        /* tl1797 悬停卡片：body portal + position:fixed（tl1769 同款层——
           复用既有 hover-card 弹出层机制，不新建弹窗体系）；pointer-events:none
           不抢悬停；悬停期间该签原生 title 置空防双 tooltip（ProjectTree
           classic 行同款手法）。定位：tab 正下方 8px，水平钳位不出窗。 */
        <div
          className="tabbar__hover-card"
          data-tab-hover-card=""
          style={{ left: hoverLeft, top: hoverTop }}
          aria-hidden="true"
        >
          <div className="tabbar__hover-card-title">{hoverSections.identityTitle}</div>
          <div className="tabbar__hover-card-section" data-section="identity">
            {hoverSections.identityRows.map((row) => (
              <div key={row.key} className="tabbar__hover-card-row">
                <span className="tabbar__hover-card-row-label">{row.label}</span>
                <span className="tabbar__hover-card-row-value">{row.value}</span>
              </div>
            ))}
          </div>
          <div className="tabbar__hover-card-section" data-section="runtime">
            {hoverSections.runtimeRows.map((row) => (
              <div
                key={row.key}
                className={[
                  "tabbar__hover-card-row",
                  row.tone === "running" ? "tabbar__hover-card-row--running" : "",
                  row.tone === "attention" ? "tabbar__hover-card-row--attention" : "",
                ].filter(Boolean).join(" ")}
              >
                <span className="tabbar__hover-card-row-label">{row.label}</span>
                <span className="tabbar__hover-card-row-value">{row.value}</span>
              </div>
            ))}
          </div>
          {hoverSections.consumptionRows.length > 0 && (
            <div className="tabbar__hover-card-section" data-section="consumption">
              {hoverSections.consumptionRows.map((row) => (
                <div
                  key={row.key}
                  className={[
                    "tabbar__hover-card-row",
                    row.tone === "attention" ? "tabbar__hover-card-row--attention" : "",
                  ].filter(Boolean).join(" ")}
                >
                  <span className="tabbar__hover-card-row-label">{row.label}</span>
                  <span className="tabbar__hover-card-row-value">{row.value}</span>
                </div>
              ))}
            </div>
          )}
        </div>,
        document.body,
      )}
    </div>
  );
});
