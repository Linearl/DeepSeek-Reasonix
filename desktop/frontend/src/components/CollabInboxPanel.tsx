// 跨会话收件箱面板 (task 320): the one place that shows every cross-session
// mail — five-bucket aggregation (views, not storage), sender/recipient/date
// filtering with an asc/desc date toggle (a), revision-stamped dismiss
// (contract ①), retention picker, approval sub-states with their decider
// recorded (task 320 d), and the thread-chain view (task 320 g). The panel is
// a pure consumer of the Go index: everything
// it shows already sits in a recipient inbox — a queued send is not an entry
// (contract ②), and dismissed/decided/retention state lives on disk, so a
// restart keeps all of it (contract f).
// 任务587（后端正常前端空断裂修复）：读取失败/读取中与健康空三态分离——失败
// 显式报错+重试按钮+退避自动恢复，绝不渲染成「暂无信件」；所有 catch 路径
// 经 reportFrontendLog 落 console + ring buffer（网关断连也有本地痕迹）。
// 任务 980 ③（用户验收实测）：详情弹窗——列表条目/预览行点开 → portal 弹窗
// 展示全文（ReadCollabMail 按需取全文；列表保持 preview-only 设计不变）。
// 任务 980 ②：协作中心嵌入形态（embedded in Hub）的列表滚动由 Hub 壳层 CSS
// 承担（.collab-hub-panel__body 后代规则 overflow:auto），本组件零改动。

import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useConfirmDialog } from "./ConfirmDialog";
import { CollabDispatchPanel } from "./CollabDispatchPanel";
import { app } from "../lib/bridge";
import { collabTitleFor, rememberCollabContactNames, shortContactId } from "../lib/collabContactNames";
import {
  invalidateCollabInboxPlaceholder,
  isDefaultCollabInboxQuery,
  loadCollabInboxPlaceholder,
  saveCollabInboxPlaceholder,
} from "../lib/collabInboxPlaceholder";
import { reportFrontendLog } from "../lib/frontendLog";
import { useT } from "../lib/i18n";
import { groupForProject, projectGroupAssignView, projectGroupRosterView } from "../lib/projectGroups";
import { acquireOverlayOrder } from "../lib/stackingOrder";
import { formatTimestampMs } from "../lib/messageTimestamp";
import { createSafeMeasureElement, createSafeObserveElementRect } from "../lib/virtualViewport";

export type CollabMailEntry = {
  id: string;
  from: string;
  fromSession?: string;
  to: string;
  toTitle?: string;
  at: number;
  threadId: string;
  hop?: number;
  cardId?: string;
  approver?: string;
  requireReply?: boolean;
  delivery?: string;
  bucket: string;
  /** 任务 349n1 群标识：fan-out 来源频道名（空 = 点对点信）。
   *  任务 1016：意见箱通知也走该字段（值为「意见箱」），渲染成来源标签。 */
  channel?: string;
  /** 任务 1016：条目引用的文件绝对路径（意见箱通知=对应 md），非空时
   *  渲染「打开来源」动作（复用 RevealPath）。 */
  refPath?: string;
  preview: string;
  delivered: boolean;
  read: boolean;
  dismissed?: boolean;
  /** 任务 461 P8 ③：完全同内容折叠计数（>1 时渲染 ×N 徽标）。 */
  duplicateCount?: number;
  decidedBy?: string;
  decidedAt?: number;
  pendingMe?: boolean;
  mine?: boolean;
};

export type CollabMailSettings = {
  retention: string;
  /** 任务 464：会话删除时的清理规则（never 默认 | sender | receiver | both）。 */
  cleanupRule?: string;
};

export type CollabMailSnapshot = {
  revision: string;
  settings: CollabMailSettings;
  total: number;
  returned: number;
  truncated: boolean;
  entries: CollabMailEntry[];
  /** tl2231：全库信件总数（含已隐藏，与筛选无关）——计数「筛选命中/全库
   * 总数」的分母。可选=向前兼容缝：旧 bindings fake / 旧网关不带该字段时
   * 计数位不渲染（与 ReadCollabMail 同款手法），绝不显示误导性的 total/total。 */
  allTotal?: number;
  /** 任务511：锁繁忙时后端照常返回快照但标 degraded——空面板此时是「读取
   * 受限」而非「真的没信」，展示位必须区分（排查报告 §4 缺口 1）。 */
  degraded?: boolean;
};

/** 任务 980 ③：单封信件的全文详情（collabinbox.MailDetail）——列表保持
 * preview-only（性能与 320 设计意图不变），弹窗按需取全文。 */
export type CollabMailDetail = {
  id: string;
  from: string;
  fromSession?: string;
  to: string;
  toTitle?: string;
  at: number;
  threadId: string;
  bucket: string;
  channel?: string;
  preview: string;
  /** 任务 1016：详情弹窗同样携带引用文件路径（意见箱通知=对应 md）。 */
  refPath?: string;
  /** 完整正文，无截断。 */
  body: string;
};

export type CollabMailChain = {
  threadId: string;
  participants: string[];
  count: number;
  firstAt: number;
  lastAt: number;
  preview: string;
  /** 任务 1016：链首条目的引用文件路径（意见箱通知=对应 md）。 */
  refPath?: string;
  entries: CollabMailEntry[];
};

export type CollabMailChains = {
  revision: string;
  settings: CollabMailSettings;
  total: number;
  chains: CollabMailChain[];
};

/** 任务 620：立即清理的结果——物理移除数 + 清理后的默认视图快照。 */
export type CollabInboxCleanResult = { removed: number; snapshot: CollabMailSnapshot };

/**
 * tl2435：清理/清空两条路径共用的四态反馈。状态语义严格三分，绝不互相冒充：
 *   processing = 请求在途（服务尚未回话）；
 *   success    = 服务回执确认（短驻保留期后消失，任务 620 语义保留）；
 *   failed     = 服务明确拒绝/失败（保留到用户处置，不自动消失；文案不含
 *                内部异常原文，原文只进前端日志）；
 *   unknown    = 回执等待超时——结果未知 ≠ 失败 ≠ 成功（服务可能已执行），
 *                只提供只读刷新核对，禁止再次发起删除。
 */
export type CollabInboxCleanFeedback = {
  kind: "processing" | "success" | "failed" | "unknown";
  key: string;
  /** 成功态的移除数（以服务回执为准；failed/unknown 不携带）。 */
  n?: number;
};

/** tl2435：回执等待窗口——桌面 IPC 正常毫秒级回包，超时几乎必然意味着回执
 * 丢失而非慢。超时不判定成败，只转「结果未知」。测试可经 props 注入短窗口
 * （生产路径用本默认值）。 */
export const collabCleanAckTimeoutMs = 15_000;
/** tl2435：成功提示的保留期（任务 620 既有口径 6 秒，抽为常量便于测试注入）。 */
export const collabCleanNoteTtlMs = 6_000;

// tl2121：信件列表虚拟化参数（与 Tasklist/History 同款安全视口兜底）。
// 滚动容器 = 面板根本体（.collab-inbox-panel 自身 overflow:auto，独立/嵌入
// 两形态一致——tl1230 既有契约），所以 observe 的 rect 就是面板 rect；
// estimateSize 覆盖 meta+按钮+正文三段 wrap 行高。
const INBOX_ROW_ESTIMATE_PX = 96;
const INBOX_OVERSCAN = 8;
const INBOX_INITIAL_RECT = { width: 596, height: 560 };
const INBOX_OBSERVE_RECT = createSafeObserveElementRect(INBOX_INITIAL_RECT);
const INBOX_MEASURE_ELEMENT = createSafeMeasureElement(INBOX_ROW_ESTIMATE_PX);

export type CollabInboxBindings = {
  ListCollabMail(bucket: string, from: string, to: string, state: string, limit: number, includeDismissed: boolean, order: string): Promise<CollabMailSnapshot>;
  ListCollabMailChains(bucket: string, limit: number): Promise<CollabMailChains>;
  /** 任务 980 ③：详情弹窗的全文读口。可选 = 向前兼容缝——旧 bindings fake /
   * 旧网关面缺方法时面板降级为「预览即正文」展示，不崩不阻塞（生产 bridge
   * 恒有此方法）。 */
  ReadCollabMail?(id: string): Promise<CollabMailDetail>;
  CountUnreadCollabMail(): Promise<number>;
  DismissCollabMail(ids: string[]): Promise<CollabMailSnapshot>;
  MarkCollabMailRead(ids: string[]): Promise<CollabMailSnapshot>;
  UndismissCollabMail(ids: string[]): Promise<CollabMailSnapshot>;
  MarkCollabMailDecided(messageID: string, by: string): Promise<CollabMailSnapshot>;
  SetCollabMailRetention(retention: string): Promise<CollabMailSnapshot>;
  /** 任务 464：会话删除语义四选一，设置即生效并返回新快照。 */
  SetCollabMailCleanupRule(rule: string): Promise<CollabMailSnapshot>;
  /** 任务 620：立即清理——按当前保留期与清理规则执行一次清理，返回移除数与新快照。 */
  CleanCollabMailNow(): Promise<CollabInboxCleanResult>;
  /** 任务 856 ②：批量删除——物理移除所选留档（对话留档语义：不影响已注入内容），
   * 返回新快照；折叠簇随主条目整体删除。 */
  DeleteCollabMail(ids: string[]): Promise<CollabMailSnapshot>;
  /** 任务 856 ②：清空全部——物理清空全部留档（含已处理），返回移除数与新快照（620 形状）。 */
  ClearAllCollabMail(): Promise<CollabInboxCleanResult>;
};

/** 任务461-P4: one ListAddressableSessions row — the addressable roster that
 * backs the from/to filter dropdowns (options read 会话名, hover shows
 * 项目 › 分组 › 会话名 › contact_id). Kept as a separate seam so existing
 * CollabInboxBindings fakes stay valid. */
export type CollabSessionDirectoryRow = {
  contactId: string;
  purpose?: string;
  title?: string;
  topicId?: string;
  sessionPath: string;
  scope?: string;
  workspaceRoot?: string;
  open: boolean;
  archived?: boolean;
};

export type CollabSessionDirectory = {
  ListAddressableSessions(): Promise<CollabSessionDirectoryRow[]>;
};

export const collabInboxRetryDelaysMs = [2_000, 4_000, 8_000, 15_000];

/**
 * tl1230（用户钦定方案）：信件列表首屏只加载 20 条，滚动到接近底部再增量
 * 加载——「信件读取中…」长时间不出数据的 UI 侧根治：首屏小页 + 渲染减负。
 * 后端 List 本就支持任意 limit（hard max 500，collab_inbox_app.go 注释契约），
 * 本改动零后端变更。collabInboxMaxPageSize 对齐后端 hard max：达到后停止增
 * 长——后端给不出更多，必须由前端自停，否则滚动会反复空拉。
 */
export const collabInboxFirstPageSize = 20;
export const collabInboxMaxPageSize = 500;

export {
  forwardCollabInboxOpen,
  isCollabInboxOpen,
  notifyCollabMailChanged,
  onCollabInboxOpenChange,
  onCollabMailChanged,
  setCollabInboxOpen,
  syncCollabInboxOpen,
  useCollabInboxUnreadCount,
} from "../lib/collabHubState";
import {
  isCollabInboxOpen,
  notifyCollabMailChanged,
  onCollabInboxOpenChange,
  setCollabInboxOpen,
} from "../lib/collabHubState";

const BUCKETS = ["all", "approval", "mention", "automation", "system"] as const;
const STATES = ["all", "pendingMe", "mine", "decided"] as const;
const RETENTIONS = ["7d", "30d", "90d", "forever"] as const;
// 任务 464：会话删除时的清理规则，四选一，与保留期正交。
const CLEANUP_RULES = ["never", "sender", "receiver", "both"] as const;
const ORDERS = ["desc", "asc"] as const;

type Bucket = (typeof BUCKETS)[number];
type StateFilter = (typeof STATES)[number];
type OrderFilter = (typeof ORDERS)[number];

/**
 * tl2482 ②：协作中心容器持有的信件视图状态缓存（会话级、仅内存）。
 * 协作中心内切到聊天/通知视图会卸载 CollabInboxPanel，组件本地状态（已懒
 * 加载的多页快照/筛选条件/滚动位置）随之清空，切回就重头懒加载。容器在
 * 挂载期持有本缓存，面板卸载即写、重挂即读，切回原位恢复且不重发列表请求；
 * 协作中心关闭时容器一并卸载 → 缓存销毁，重开仍走 tl2233 占位 + 刷新语义。
 * 「快照是否可信」不入缓存字段：只有成功读取/写入得到的快照才写缓存，占位
 * 快照（tl2233）与失配查询不入缓存，避免切回时把旧数据当新结果。
 */
export type CollabInboxViewState = {
  bucket: Bucket;
  state: StateFilter;
  order: OrderFilter;
  from: string;
  to: string;
  showDismissed: boolean;
  snapshot: CollabMailSnapshot;
  pageSize: number;
  scrollTop: number;
};

export type CollabInboxViewStateStore = { current: CollabInboxViewState | null };

function inboxQueryKeyOf(
  q: Pick<CollabInboxViewState, "bucket" | "state" | "order" | "from" | "to" | "showDismissed">,
): string {
  return `${q.bucket}|${q.state}|${q.order}|${q.from}|${q.to}|${q.showDismissed ? 1 : 0}`;
}

/** 缓存形状校验：损坏/缺字段一律按「无缓存」走首进懒加载路径（绝不崩）。 */
function isCachedInboxViewState(value: unknown): value is CollabInboxViewState {
  if (!value || typeof value !== "object") return false;
  const v = value as Partial<CollabInboxViewState>;
  if (!BUCKETS.includes(v.bucket as Bucket)
    || !STATES.includes(v.state as StateFilter)
    || !ORDERS.includes(v.order as OrderFilter)) return false;
  if (typeof v.from !== "string" || typeof v.to !== "string" || typeof v.showDismissed !== "boolean") return false;
  if (typeof v.pageSize !== "number" || !Number.isFinite(v.pageSize) || v.pageSize < collabInboxFirstPageSize) return false;
  if (typeof v.scrollTop !== "number" || !Number.isFinite(v.scrollTop) || v.scrollTop < 0) return false;
  const snap = v.snapshot as CollabMailSnapshot | null | undefined;
  if (!snap || typeof snap !== "object" || !Array.isArray(snap.entries)) return false;
  return snap.entries.every((e) => !!e && typeof e === "object" && typeof (e as { id?: unknown }).id === "string");
}

// tl1758：本地 formatTime 并入 lib/messageTimestamp.formatTimestampMs（同构守卫版，
// 行为逐字节不变）。
const formatTime = formatTimestampMs;

// 任务461-P4: the dropdown option label is the session name; the hover title is
// the address breadcrumb 「项目 › 分组 › 会话名 › contact_id」. Missing segments
// (no project, no group, no title) are dropped rather than guessed.
function sessionHoverLabel(row: CollabSessionDirectoryRow, globalLabel: string): string {
  const parts: string[] = [];
  if (row.scope === "project" && row.workspaceRoot) {
    parts.push(workspaceBasename(row.workspaceRoot));
    const groupId = groupForProject(projectGroupAssignView(), row.workspaceRoot);
    const group = groupId ? projectGroupRosterView().find((g) => g.id === groupId) : undefined;
    if (group?.title) parts.push(group.title);
  } else if (row.scope !== "project") {
    parts.push(globalLabel);
  }
  if (row.title) parts.push(row.title);
  if (row.contactId) parts.push(row.contactId);
  return parts.join(" › ");
}

function workspaceBasename(root: string): string {
  return root.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || root;
}

// tl2232：发信方/收信方可搜索下拉（combobox）——原生 select 长列表全靠手滚的
// 根治。契约（任务书验收 1-5）：输入对会话名做不区分大小写的包含匹配；「全部」
// 恒首位不参与过滤；点开可直接输入、列表实时收窄；↑↓ 移动、Enter 选中、Esc
// 关闭并还原（选择只在显式选中时变更，Esc/外点只关不改）；无命中显式「无匹配」
// 空态，清空输入即恢复全量；hover 提示（项目›分组›会话名›contact_id）原样保留。
// 当前选择以 placeholder 呈现（输入框本身只承载搜索词，不造第二份选择真相源）。
type CollabFilterOption = { value: string; label: string; title: string };

// optionDomId 生成列表项 DOM id（供 aria-activedescendant 引用）；「全部」用
// 固定别名，空 value 不会与任何 contact_id 撞名。
function optionDomId(listId: string, value: string): string {
  return `${listId}-opt-${value || "__all__"}`;
}

function FilterCombobox({ value, options, onChange, ariaLabel, noMatchLabel, disabled }: {
  value: string;
  options: CollabFilterOption[];
  onChange: (value: string) => void;
  ariaLabel: string;
  noMatchLabel: string;
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const listRef = useRef<HTMLUListElement | null>(null);
  const listId = useId();

  const needle = query.trim().toLowerCase();
  // 「全部」（value=""）恒首位不过滤；其余按会话名（label）包含匹配。
  const matches = useMemo(() => {
    const head = options.filter((o) => o.value === "");
    const rest = options.filter((o) => o.value !== "");
    const hit = needle ? rest.filter((o) => o.label.toLowerCase().includes(needle)) : rest;
    return [...head, ...hit];
  }, [options, needle]);
  // 「全部」恒在 → matches 永不为空；「无命中」必须按会话项判定（有输入且零
  // 会话命中），否则空态行永远不渲染（实测：无命中时列表只剩一行「全部」）。
  const noSessionHit = needle !== "" && !matches.some((o) => o.value !== "");

  // 当前选择的 label 走 placeholder 呈现（未输入时用户看到的即当前筛选者）。
  const selectedLabel = options.find((o) => o.value === value)?.label ?? "";

  const resetSearch = () => {
    setQuery("");
    setActive(0);
  };
  const commit = (next: string) => {
    setOpen(false);
    resetSearch();
    if (next !== value) onChange(next);
  };
  const openList = () => {
    resetSearch();
    // 高亮落在当前选中项上（Enter 即确认现状），而非恒定首位「全部」——否则
    // 「刚点开就误按 Enter」会把已选筛选者悄悄清成「全部」。
    const idx = options.findIndex((o) => o.value === value);
    setActive(idx < 0 ? 0 : idx);
    setOpen(true);
  };
  // 已聚焦状态下列表被关（Esc/选中后）再点输入框：focus 不会再触发，由 click 重开。
  const onInputClick = () => {
    if (!open) openList();
  };

  // ↑↓ 移动时让高亮项滚进可视区（jsdom 无 scrollIntoView——可选调用，惰性）。
  useEffect(() => {
    if (!open) return;
    const el = listRef.current?.querySelector<HTMLElement>('[data-active="true"]');
    el?.scrollIntoView?.({ block: "nearest" });
  }, [active, open]);

  // 外点关闭并还原（清搜索词、选择不变——与 Esc 同语义，绝不清除用户选择）。
  useEffect(() => {
    if (!open) return;
    const onDown = (event: MouseEvent) => {
      if (rootRef.current?.contains(event.target as Node)) return;
      setOpen(false);
      resetSearch();
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const onKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    if (!open) {
      // 关闭态下 ↑↓/Enter 也能直接开列表（键盘可用性：不必先鼠标点开）。
      if (event.key === "ArrowDown" || event.key === "ArrowUp" || event.key === "Enter") {
        event.preventDefault();
        openList();
      }
      return;
    }
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActive((i) => (matches.length === 0 ? 0 : Math.min(i + 1, matches.length - 1)));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setActive((i) => Math.max(i - 1, 0));
    } else if (event.key === "Enter") {
      event.preventDefault();
      const pick = matches[active];
      if (pick) commit(pick.value);
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation(); // 只关本下拉，不连带触发面板/Hub 的 Esc 关闭链
      setOpen(false);
      resetSearch();
    } else if (event.key === "Tab") {
      // 焦点移走时列表不悬空（默认行为照常移焦，不拦截）。
      setOpen(false);
      resetSearch();
    }
  };

  return (
    <div className="collab-inbox-panel__combo" ref={rootRef}>
      <input
        id={`${listId}-input`}
        type="text"
        role="combobox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        aria-activedescendant={open && matches[active] ? optionDomId(listId, matches[active].value) : undefined}
        aria-autocomplete="list"
        aria-label={ariaLabel}
        className="collab-inbox-panel__filter"
        value={query}
        placeholder={selectedLabel}
        disabled={disabled}
        autoComplete="off"
        spellCheck={false}
        onFocus={openList}
        onClick={onInputClick}
        onKeyDown={onKeyDown}
        onChange={(event) => {
          setQuery(event.target.value);
          setActive(0);
        }}
      />
      {open && (
        <ul id={listId} ref={listRef} className="collab-inbox-panel__combolist" role="listbox" aria-label={ariaLabel}>
          {matches.map((o, i) => (
            <li
              key={o.value || "__all__"}
              id={optionDomId(listId, o.value)}
              role="option"
              data-value={o.value}
              aria-selected={o.value === value}
              data-active={i === active ? "true" : undefined}
              className={`collab-inbox-panel__combooption${i === active ? " collab-inbox-panel__combooption--active" : ""}`}
              title={o.title || undefined}
              // onMouseDown 防 input blur 先于 click 关列表；preventDefault 保焦点。
              onMouseDown={(event) => {
                event.preventDefault();
                commit(o.value);
              }}
            >
              {o.label}
            </li>
          ))}
          {noSessionHit && (
            // 无会话命中显式空态（绝不冒充选项）：「全部」仍居首可直接选回，
            // 空态行紧随其后如实说明；清空输入框即恢复全量列表。
            <li className="collab-inbox-panel__combonomatch" role="presentation">{noMatchLabel}</li>
          )}
        </ul>
      )}
    </div>
  );
}

// 任务462: contact_id → 会话名（显示层）。优先级：名单现读名（改名后即新名）
// > 邮件自带 ToTitle（发送时刻的时间戳快照，可能过期，仅在名单查不到时兜底）
// > 截短 id —— 查不到名字绝不渲染空白。
function contactDisplayName(contactId: string, staleTitle?: string): string {
  const live = collabTitleFor(contactId);
  if (live) return live;
  const stale = (staleTitle ?? "").trim();
  if (stale) return stale;
  return shortContactId(contactId);
}

// 任务462: hover 保留完整 contact_id（id 降为次要信息但不丢失）。
function contactHoverLabel(display: string, contactId: string): string {
  const id = contactId.trim();
  if (!id) return display;
  return display === id ? `contact_id=${id}` : `${display}（contact_id=${id}）`;
}

// 任务 1016：来源标签文案——意见箱频道给专属说明（区别于群聊频道的
// 「群聊频道」title），其余频道沿用既有文案。
function channelLabel(channel: string, t: ReturnType<typeof useT>): string {
  if (channel === "意见箱") return t("collabInbox.channelFeedback");
  return t("collabInbox.channel");
}

// 任务 1016 增强项②：打开条目引用的文件（意见箱通知=对应 md）。复用
// RevealPath（文件管理器定位），失败走前端日志留痕（与 587 的静默失败防线
// 同源——失败可见，不装作成功）。
async function revealRef(refPath?: string): Promise<void> {
  const path = (refPath ?? "").trim();
  if (!path) return;
  try {
    await app.RevealPath(path);
  } catch (err) {
    reportFrontendLog("collab-inbox", "reveal ref failed", `${path} err=${String(err)}`, "warn");
  }
}

export function CollabInboxPanel({ bindings, directory, embedded, cleanAckTimeoutMs, cleanNoteTtlMs, viewStateStore }: {
  bindings?: CollabInboxBindings;
  directory?: CollabSessionDirectory;
  embedded?: boolean;
  /** tl2435：回执等待窗口注入缝（测试用；生产默认 collabCleanAckTimeoutMs）。 */
  cleanAckTimeoutMs?: number;
  /** tl2435：成功提示保留期注入缝（测试用；生产默认 collabCleanNoteTtlMs）。 */
  cleanNoteTtlMs?: number;
  /** tl2482 ②：容器级视图状态缓存（协作中心跨视图切换保活在 Hub 挂载期内；
   *  缺省 = 不缓存，独立形态与既有调用方行为零变化）。 */
  viewStateStore?: CollabInboxViewStateStore;
} = {}) {
  const t = useT();
  const b: CollabInboxBindings = bindings ?? app;
  // 任务461-P4: the from/to dropdowns read the addressable roster. The
  // directory seam is injectable; a bindings fake that also carries the method
  // works, otherwise the real bridge does. A directory without the method
  // degrades to an empty roster (the「全部」option still filters nothing-off).
  const dir: CollabSessionDirectory | undefined = useMemo(() => {
    if (directory) return directory;
    if (bindings && typeof (bindings as Partial<CollabSessionDirectory>).ListAddressableSessions === "function") {
      return bindings as unknown as CollabSessionDirectory;
    }
    return app as CollabSessionDirectory;
  }, [bindings, directory]);
  const [open, setOpen] = useState(isCollabInboxOpen);
  // 任务 856 ①：embedded（协作中心信件视图）= 渲染由 Hub 决定，忽略模块 open。
  const effectiveOpen = Boolean(embedded) || open;
  // tl2482 ②：容器缓存有效才走「切回原位」路径（还原筛选/已加载页/滚动位，
  // 跳过挂载刷新=不重新请求）；缓存为空或损坏按首次进入走原懒加载路径。
  const [initialViewState] = useState<CollabInboxViewState | null>(() => {
    const cached = viewStateStore?.current;
    return isCachedInboxViewState(cached) ? cached : null;
  });
  const [bucket, setBucket] = useState<Bucket>(initialViewState?.bucket ?? "all");
  const [state, setState] = useState<StateFilter>(initialViewState?.state ?? "all");
  const [order, setOrder] = useState<OrderFilter>(initialViewState?.order ?? "desc");
  const [from, setFrom] = useState(initialViewState?.from ?? "");
  const [to, setTo] = useState(initialViewState?.to ?? "");
  const [sessions, setSessions] = useState<CollabSessionDirectoryRow[]>([]);
  // tl1696：视图第三态「派发」——发件侧四态审计面（CollabDispatchPanel），
  // 与列表/对话链同壳，不新增独立入口。
  const [view, setView] = useState<"list" | "chains" | "dispatch">("list");
  // 任务 856 ②：批量选择模式——list 视图选中 entry.id，chains 视图选中
  // threadId（删除时展开为链内全部信件 id，=「按链选择=删除链内全部信件」）。
  const [multi, setMulti] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [showDismissed, setShowDismissed] = useState(initialViewState?.showDismissed ?? false);
  // tl2233 方案 B（旧快照先行）：挂载即以上次成功的默认查询快照占位——面板在
  // 协作中心里按视图卸载重挂、状态本会清空；占位让重开/冷启动「先出上次结果 +
  // 更新中微标」，紧随的刷新把它替换（口径见 lib/collabInboxPlaceholder）。
  // tl2482 ②：容器缓存命中则直接还原已加载的完整快照（含多页懒加载段）。
  const [snapshot, setSnapshot] = useState<CollabMailSnapshot | null>(() =>
    initialViewState
      ? initialViewState.snapshot
      : (loadCollabInboxPlaceholder() as CollabMailSnapshot | null),
  );
  // staleFirst：屏上这份是占位且本轮首次刷新尚未结束——微标只在这段窗口显示；
  // 刷新无论成败都结束该窗口（失败走任务 587 的「上次刷新失败」细条，微标不滞留）。
  // tl2482 ②：缓存还原不是占位（是上次会话里的真实读取结果），不挂微标。
  const [staleFirst, setStaleFirst] = useState(initialViewState === null && snapshot !== null);
  // tl1230：列表懒加载水位——首屏 20 条，滚动近底增量 +20，写操作回读快照
  // 可能带更大的默认页（后端默认 limit 50），此时水位上对齐防「越滚越少」。
  // tl2482 ②：缓存命中时连水位一并还原（已加载到第几段就恢复到第几段）。
  const [pageSize, setPageSize] = useState(initialViewState?.pageSize ?? collabInboxFirstPageSize);
  // tl2482 ②：容器视图状态缓存的读写状态——query 键对齐才写快照，失配即清
  // 缓存（切回时按首进路径重新读取），避免旧查询快照配给新筛选；滚动位置由
  // onPanelScroll 实时回写。
  const activeQueryKey = inboxQueryKeyOf({ bucket, state, order, from, to, showDismissed });
  const restoredInitialRefreshRef = useRef<(() => void) | null>(null);
  const snapshotTrustedRef = useRef(initialViewState !== null);
  const snapshotQueryKeyRef = useRef(initialViewState ? inboxQueryKeyOf(initialViewState) : "");
  const scrollTopRef = useRef(initialViewState?.scrollTop ?? 0);
  const restoreScrollTargetRef = useRef(initialViewState?.scrollTop ?? 0);
  const restoreScrollDoneRef = useRef(false);
  const restoreScrollGuardRef = useRef<number | null>(null);
  // tl1230：滚动面板根（.collab-inbox-panel 自身是 overflow:auto 的滚动容器，
  // 嵌入形态亦同）。
  const panelScrollRef = useRef<HTMLDivElement | null>(null);
  // tl1230：refresh 在途标记——滚动连发时一页未回不放下一页（快照整体替换，
  // 并发回包乱序会把小页后写覆盖大页）。
  const fetchingRef = useRef(false);
  const [chains, setChains] = useState<CollabMailChains | null>(null);
  const [expanded, setExpanded] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // tl1768：当前视图内已消除条目的 id 集——批量消除跳过已消除行、批量恢复
  // 只作用于已消除行（chains 视图展开到链内条目）。必须挂在早退 return 之前的
  // hooks 区：晚于此处的 useMemo 会在面板开合时钩数漂移（React hooks 顺序
  // 契约），渲染期读 snapshot 直取，不经 rows（rows 在早退之后才声明）。
  const dismissedIds = useMemo(() => {
    const entries =
      view === "chains"
        ? (chains?.chains ?? []).flatMap((c) => c.entries)
        : (snapshot?.entries ?? []);
    return new Set(entries.filter((e) => e.dismissed).map((e) => e.id));
  }, [view, chains, snapshot]);
  // 任务 856 ②：删除/清空的二次确认（项目统一 ConfirmDialog，danger 声调）。
  const { confirm, dialog: confirmDialog } = useConfirmDialog();
  // 任务587（失败态与空态分离）：loading = 读取进行中（不得冒充「暂无信件」），
  // loadError = 最近一次读取失败（显式报错 + 重试按钮，绝不渲染成空态）。
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  // 任务620（立即清理）→ tl2435 升级：一次点击的四态反馈（处理中/明确成功/
  // 明确失败/结果待确认），显示在维护行原操作位置。成功短驻（保留期由
  // cleanNoteTtlMs 决定，与 620 的 6 秒口径一致）；失败与结果未知不自动消失
  //（保留到用户处置）。计时器随面板卸载回收，绝不存活到组件外。
  const [cleanFeedback, setCleanFeedback] = useState<CollabInboxCleanFeedback | null>(null);
  const cleanNoteTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  // tl2435：回执等待计时器——超时即转「结果未知」（服务可能已执行，前端无从
  // 判定，绝不冒充成功或失败）。
  const cleanAckTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  // tl2435：同步在途守卫——React 状态是异步的，同帧连点在重渲染前能各自进入
  // 函数体，仅靠 disabled={busy} 挡不住（验收：重复点击最多发出 1 次请求）。
  const cleanBusyRef = useRef(false);
  // tl2435：结果未知期间禁止再次发起清理/清空（防重复删除——上一次请求可能
  // 仍在服务端执行）；用户经「刷新核对」成功读到服务端实况后解除。
  const cleanUnknownRef = useRef(false);
  useEffect(() => () => {
    if (cleanNoteTimer.current !== null) clearTimeout(cleanNoteTimer.current);
    if (cleanAckTimer.current !== null) clearTimeout(cleanAckTimer.current);
  }, []);

  // tl2439（先读后管）：维护操作（保留期/清理条件/立即清理/清空）收进「管理
  // 信箱」折叠区，默认收起——阅读路径优先信件与筛选，清空按钮不在默认 DOM、
  // Tab 序永不该命中它。开关仅 UI 态（会话内保留，不持久化、不进协议）。
  // manageRegionId 供开关 aria-controls 指向；manageSectionRef/checkAllRef
  // 供下方滚动锚定补偿测高。
  const [manageOpen, setManageOpen] = useState(false);
  const manageToggleRef = useRef<HTMLButtonElement | null>(null);
  const manageSectionRef = useRef<HTMLDivElement | null>(null);
  const checkAllRef = useRef<HTMLLabelElement | null>(null);
  const manageRegionId = useId();

  useEffect(() => onCollabInboxOpenChange((next) => setOpen(next)), []);

  // 任务 980 ③（用户验收实测）：详情弹窗——点信件条目/预览行 → 弹窗展示全文。
  // full=null（尚未取回或绑定面缺读口走预览降级）、detailLoading=取全文中、
  // error=取全文失败（弹窗内显式报错 + 重试，绝不把「读不到」渲染成空正文，
  // 与 587 空/败分离同口径）。entry 骨架先行渲染（发/收/时间即刻可见）。
  const [detail, setDetail] = useState<{ entry: CollabMailEntry; full: CollabMailDetail | null } | null>(null);
  // 任务 986：详情弹窗层内 LIFO 序——打开时取单调递增号，点击置前重新取号，
  // zIndex = calc(--z-popover-elevated + order)（后弹在前 + 点击置前，用户两原则）。
  const [detailOrder, setDetailOrder] = useState(0);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  const openDetail = useCallback(async (entry: CollabMailEntry) => {
    const read = b.ReadCollabMail;
    setDetail({ entry, full: null });
    setDetailOrder(acquireOverlayOrder());
    setDetailError(null);
    // tl1238 ②：点开查看即已读——详情弹窗打开的瞬间结算该信的已读游标
    //（复用既有 MarkCollabMailRead 写口：后端推进 seen 游标、回读新快照），
    // 并广播 mail-changed 令未读角标即时重查。用户实测「点开看完、面板关了
    // 角标仍挂 27 封」的根因 = 查看路径从不推进游标（此前唯一已读口是工具条
    // 「全部已读」），角标计数与用户的已读认知长期不对账。邮件客户端标准范式
    // （打开即已读）：读到哪封结算哪封，未读态仍逐信有意义，批量口保持不变。
    // 已读条目不再发写（零多余往返）；失败保留快照并留痕（与 act 同款容错，
    // 不阻塞全文读取）；ReadCollabMail 的只读契约不动（结算走写口，不在读口
    // 搭车）。后端零改动。
    if (!entry.read) {
      void b.MarkCollabMailRead([entry.id])
        .then((next) => {
          setSnapshot(next);
          // tl2233 方案 B：写成功即作废占位（写操作回读的快照口径不一，不拿它刷新占位）。
          invalidateCollabInboxPlaceholder();
          // 写回读是后端默认页（tl1230 同款水位对齐，防越滚越少）。
          setPageSize((size) => Math.max(size, next.returned));
          notifyCollabMailChanged();
        })
        .catch((err) => {
          reportFrontendLog("collab-inbox", "read-on-view failed", `id=${entry.id} err=${String(err)}`, "warn");
        });
    }
    if (typeof read !== "function") {
      // 向前兼容缝：无全文口 → 弹窗展示预览行（不空白、不崩）。
      setDetailLoading(false);
      return;
    }
    setDetailLoading(true);
    try {
      const full = await read.call(b, entry.id);
      setDetail((cur) => (cur?.entry.id === entry.id ? { ...cur, full } : cur));
    } catch (err) {
      reportFrontendLog("collab-inbox", "detail read failed", `id=${entry.id} err=${String(err)}`, "warn");
      setDetailError(String(err));
    } finally {
      setDetailLoading(false);
    }
  }, [b]);

  // Esc 关闭详情弹窗（capture 相 + stopPropagation = 只关弹窗，不连带触发
  // Hub 外点/Esc 关闭——协作中心壳层的 Esc 在 document bubble 相，980 ①）。
  useEffect(() => {
    if (!detail) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      setDetail(null);
    };
    document.addEventListener("keydown", onKey, true);
    return () => document.removeEventListener("keydown", onKey, true);
  }, [detail]);

  // 任务461-P4: the roster backs the from/to dropdowns — loaded while the
  // panel is open, failures degrade to an empty roster (「全部」 keeps working).
  // 任务462: the same rows also feed the shared contact-id→会话名 cache, so
  // transcript cards resolve names from data the panel already fetched.
  useEffect(() => {
    if (!effectiveOpen) return;
    let alive = true;
    dir.ListAddressableSessions()
      .then((rows) => {
        if (alive) {
          rememberCollabContactNames(rows);
          setSessions(Array.isArray(rows) ? rows : []);
        }
      })
      .catch((err) => {
        if (alive) setSessions([]);
        // 任务587：the roster degrades to an empty dropdown by design, but the
        // failure itself must stay diagnosable (console + ring buffer).
        reportFrontendLog("collab-inbox", "addressable roster failed", String(err), "warn");
      });
    return () => {
      alive = false;
    };
  }, [effectiveOpen, dir]);

  // 任务587（失败后自动恢复）：the retry loop lives in refs so re-creating
  // `refresh` (every filter change) never stacks timers, and the pending timer
  // always calls the LATEST refresh closure.
  const retryRef = useRef<{ timer: ReturnType<typeof setTimeout> | null; attempt: number }>({ timer: null, attempt: 0 });
  const refreshRef = useRef<() => void>(() => {});

  const cancelRetry = useCallback(() => {
    if (retryRef.current.timer !== null) {
      clearTimeout(retryRef.current.timer);
      retryRef.current.timer = null;
    }
  }, []);

  const scheduleRetry = useCallback(() => {
    if (retryRef.current.timer !== null) return; // one pending retry is enough
    const delays = collabInboxRetryDelaysMs;
    const delay = delays[Math.min(retryRef.current.attempt, delays.length - 1)];
    retryRef.current.timer = setTimeout(() => {
      retryRef.current.timer = null;
      retryRef.current.attempt += 1;
      refreshRef.current();
    }, delay);
  }, []);

  const refresh = useCallback(async () => {
    // tl1230：在途标记先立——滚动触发的新页请求期间，再次近底滚动不再放页。
    fetchingRef.current = true;
    setLoading(true);
    // 任务587：the banner describes the LATEST attempt only — starting a new
    // read retires the previous attempt's error (it returns as a fresh
    // failure if this one fails too, and as data if it succeeds).
    setLoadError(null);
    try {
      if (view === "chains") {
        setChains(await b.ListCollabMailChains(bucket, 100));
      } else {
        // tl1230：limit=pageSize（首屏 20，滚动递增），offset 恒 0——快照整
        // 体替换保持单一真相源，过滤/排序/revision 语义不因拼页漂移。
        const next = await b.ListCollabMail(bucket, from.trim(), to.trim(), state, pageSize, showDismissed, order);
        setSnapshot(next);
        // tl2482 ②：成功列表读取＝可信快照，登记它所属的查询（仅同查询快照
        // 才入容器缓存；占位快照与失配旧快照绝不充当切回时的「原位数据」）。
        snapshotTrustedRef.current = true;
        snapshotQueryKeyRef.current = inboxQueryKeyOf({ bucket, state, order, from, to, showDismissed });
        // tl2233 方案 B：默认查询的成功读取刷新占位（面板重开时筛选恒为默认；
        // 非默认查询的结果不写——占位只服务默认查询。降级快照由 lib 拒收）。
        if (isDefaultCollabInboxQuery({ bucket, state, from: from.trim(), to: to.trim(), order, showDismissed })) {
          saveCollabInboxPlaceholder(next, collabInboxFirstPageSize);
        }
      }
      // 任务587：success stops the recovery loop and resets its backoff for
      // the next failure.
      retryRef.current.attempt = 0;
      cancelRetry();
      // tl2435：只读刷新核对成功（列表视图）——屏上列表已反映服务端实况，
      // 解除「结果未知」：提示消失、清理/清空按钮恢复可用。用户已凭列表核对
      // 过，此后再操作是知情决定；刷新失败（catch 分支）则保持未知态，绝不
      // 把「没核对到」当成「核对过了」。
      if (view === "list" && cleanUnknownRef.current) {
        cleanUnknownRef.current = false;
        setCleanFeedback((cur) => (cur?.kind === "unknown" ? null : cur));
      }
    } catch (err) {
      // A closed gateway must not crash the panel — it keeps the last
      // snapshot. 任务587：but a failure must never RENDER as 「暂无信件」 —
      // the panel now carries an explicit failure state (retry button below),
      // and the error travels console + ring buffer + desktop.log.
      setLoadError(String(err));
      reportFrontendLog("collab-inbox", "list failed",
        `view=${view} bucket=${bucket} state=${state} order=${order} from=${from.trim()} to=${to.trim()} dismissed=${showDismissed} err=${String(err)}`,
        "warn");
      scheduleRetry();
    } finally {
      fetchingRef.current = false;
      setLoading(false);
      setStaleFirst(false);
    }
  }, [b, bucket, from, to, state, order, showDismissed, view, pageSize, cancelRetry, scheduleRetry]);

  useEffect(() => {
    refreshRef.current = () => void refresh();
  }, [refresh]);

  useEffect(() => {
    if (!effectiveOpen) {
      cancelRetry();
      return;
    }
    // tl2482 ②：容器缓存还原的挂载首拍不重发列表请求（已加载页/滚动位原样
    // 恢复）——按 refresh 闭包身份判定「仍是还原首拍」（StrictMode 双 setup
    // 同样跳过）；筛选/页水位变更后 refresh 闭包换新即照常读取。缓存为空
    // （首次进入）无 initialViewState，走原首屏懒加载路径。
    if (initialViewState) {
      if (restoredInitialRefreshRef.current === null) restoredInitialRefreshRef.current = refresh;
      if (refresh === restoredInitialRefreshRef.current) return;
    }
    void refresh();
  }, [effectiveOpen, refresh, cancelRetry, initialViewState]);

  // unmount cleanup: no retry timer may outlive the panel.
  useEffect(() => cancelRetry, [cancelRetry]);

  // ── tl1230：信件列表懒加载（首屏 20 条 + 滚动近底增量 +20）──────────────
  // 过滤/排序/视图任一变化都回到首屏页（新查询从头翻页，水位沿用旧值会把新
  // 查询直接放到第 N 页的语义）。
  const resetPaging = useCallback(() => {
    setPageSize(collabInboxFirstPageSize);
  }, []);

  const growPage = useCallback(() => {
    // busy（写操作在途）与 fetchingRef（读在途）都挡：快照整体替换方案下，
    // 并发读回包乱序会把小页后写覆盖大页。到后端 hard max 自停（setPageSize
    // 同值 bail-out，不会再触发 refresh，自动续载效应不会成环）。
    if (busy || fetchingRef.current) return;
    setPageSize((size) => (size >= collabInboxMaxPageSize ? size : size + collabInboxFirstPageSize));
  }, [busy]);

  const onPanelScroll = useCallback(() => {
    const el = panelScrollRef.current;
    if (!el) return;
    // tl2482 ②：列表视图滚动位置实时回写容器缓存（切回原位恢复的数据之一；
    // 对话链/派发视图的滚动不覆盖已缓存的列表位置）。
    if (view === "list") {
      scrollTopRef.current = el.scrollTop;
      const store = viewStateStore;
      if (store?.current) store.current = { ...store.current, scrollTop: el.scrollTop };
    }
    // tl2482 ②：还原 scrollTop 自身触发的首个 scroll 事件不放页（否则停在
    // 近底位置的还原会立刻多拉一页 = 重新请求）；后续用户滚动照常放页。
    const guard = restoreScrollGuardRef.current;
    if (guard !== null) {
      restoreScrollGuardRef.current = null;
      if (Math.abs(el.scrollTop - guard) <= 2) return;
    }
    // 已到底（Truncated 翻假）就不再放页——滚动事件在满载后仍会连发，不能让
    // 它们反复空拉。
    if (!snapshot?.truncated) return;
    // 距底 64px 内视为「想看更多」。滚动容器是面板根本体（overflow:auto，
    // 独立/嵌入两形态一致，见 styles.css .collab-inbox-panel）。
    if (el.scrollTop + el.clientHeight < el.scrollHeight - 64) return;
    growPage();
  }, [growPage, snapshot, viewStateStore, view]);

  // tl1230：截断态但内容不足以滚动（大屏 + 矮列表）时自动续载一页——否则
  // 「永远到不了底」，剩余信件成死胡同。无布局度量（clientHeight=0，含测试
  // harness）不介入，jsdom 下该效应恒惰性、由测试显式驱动滚动。
  useEffect(() => {
    if (loading || busy || view !== "list") return;
    if (!snapshot?.truncated) return;
    const el = panelScrollRef.current;
    if (!el || el.clientHeight <= 0) return;
    if (el.scrollHeight > el.clientHeight) return;
    growPage();
  }, [snapshot, loading, busy, view, growPage]);

  // tl2482 ②：容器视图状态缓存写入——仅「列表视图 + 可信快照 + 查询键对齐 +
  // 无在途读写」时落缓存；查询一变（新结果未回）立即清缓存，切回按首进路径
  // 重新读取，绝不把旧查询快照配给新筛选。非列表视图不覆盖既有列表缓存。
  useEffect(() => {
    const store = viewStateStore;
    if (!store) return;
    if (view !== "list") return;
    if (!snapshot) {
      store.current = null;
      return;
    }
    if (!snapshotTrustedRef.current || snapshotQueryKeyRef.current !== activeQueryKey) {
      store.current = null;
      return;
    }
    if (loading || busy) return;
    store.current = {
      bucket,
      state,
      order,
      from,
      to,
      showDismissed,
      snapshot,
      pageSize,
      scrollTop: scrollTopRef.current,
    };
  }, [
    viewStateStore, view, bucket, state, order, from, to, showDismissed,
    snapshot, pageSize, loading, busy, activeQueryKey,
  ]);

  // ── tl2439：阅读位置锚定（先读后管的另一半）──────────────────────────
  // 管理区开合 / 多选进出会在列表上方增删 UI 块（折叠区本体、多选「全选」行），
  // 把信件内容整体推移。逐渲染记录这两块的高度基线，开合当拍同额补偿 scrollTop
  // ——就近锚定、不跳顶；其余内容高度变化（虚拟列表重测、新信到达、筛选切换）
  // 不介入，交浏览器原生 scroll anchoring 与既有分页语义。面板关→开不补偿
  // （重开即新阅读会话，从头部开始）。jsdom 无布局恒 0、补偿恒惰性（与 tl1230
  // 滚动效应同口径），算术由测试以显式高度桩验证。
  const anchorBlocksRef = useRef<{ key: string; above: number }>({ key: "", above: 0 });
  useLayoutEffect(() => {
    const el = panelScrollRef.current;
    const above = (manageSectionRef.current?.offsetHeight ?? 0) + (checkAllRef.current?.offsetHeight ?? 0);
    const key = effectiveOpen ? "open" : "";
    const prev = anchorBlocksRef.current;
    anchorBlocksRef.current = { key, above };
    if (!el || key === "" || prev.key === "") return;
    const delta = above - prev.above;
    if (delta !== 0) el.scrollTop = Math.max(0, el.scrollTop + delta);
  });

  // tl2482 ②：切回（组件重挂）时原位恢复滚动位置——首拍一次；缓存无滚动
  // 位置（首次进入）惰性。设置 scrollTop 可能触发一次 scroll 事件，由
  // restoreScrollGuardRef 吞掉该次放页判定（见 onPanelScroll），不因还原
  // 停在近底位置而多拉一页。
  useLayoutEffect(() => {
    if (restoreScrollDoneRef.current) return;
    const target = restoreScrollTargetRef.current;
    if (target <= 0) {
      restoreScrollDoneRef.current = true;
      return;
    }
    const el = panelScrollRef.current;
    if (!el) return;
    restoreScrollDoneRef.current = true;
    restoreScrollGuardRef.current = target;
    el.scrollTop = target;
    scrollTopRef.current = target;
  });

  // 任务461-P4: dropdown options — one addressable session per contact id,
  // labeled by session name, hover showing 项目 › 分组 › 会话名 › contact_id.
  // Rows without a contact id cannot reach the backend's exact-match filter,
  // so they are not offered (「全部」 stays the honest catch-all).
  const addressable = useMemo(() => {
    const seen = new Set<string>();
    const out: CollabSessionDirectoryRow[] = [];
    for (const row of sessions) {
      const contactId = (row.contactId || "").trim();
      if (!contactId || seen.has(contactId)) continue;
      seen.add(contactId);
      out.push(row);
    }
    return out;
  }, [sessions]);
  const globalLabel = t("collabInbox.hover.global");
  // tl2232：combobox 选项源=同一 addressable 目录（label=会话名，title=
  // 项目›分组›会话名›contact_id 面包屑），「全部」恒首位（value=""）。
  const filterOptions = useMemo<CollabFilterOption[]>(() => [
    { value: "", label: t("collabInbox.bucket.all"), title: "" },
    ...addressable.map((row) => ({
      value: row.contactId,
      label: row.title || row.contactId,
      title: sessionHoverLabel(row, globalLabel),
    })),
  ], [addressable, globalLabel, t]);


  if (!effectiveOpen) return null;

  const act = async (fn: () => Promise<CollabMailSnapshot>) => {
    setBusy(true);
    try {
      const next = await fn();
      setSnapshot(next);
      // tl2482 ②：写成功回读快照同样是服务端可信结果，供容器缓存保存。
      snapshotTrustedRef.current = true;
      snapshotQueryKeyRef.current = activeQueryKey;
      // tl2233 方案 B：写成功即作废占位（下一次默认查询读取成功会重新写入）。
      invalidateCollabInboxPlaceholder();
      // tl1230：写操作回读快照是后端默认页（默认 limit 50）——可能比当前已
      // 加载页更高。水位上对齐到回读页，防后续滚动增量反而缩小列表。
      setPageSize((size) => Math.max(size, next.returned));
      // tl1226：写成功即广播（已读/消除/恢复/裁决/保留期/清理规则都走本口），
      // 未读角标 hook 收到后重查 CountUnreadCollabMail——「全部已读」后角标
      // 不必等面板开/合即清零。
      notifyCollabMailChanged();
      setView("list");
    } catch (err) {
      // keep the previous snapshot on failure; 任务587：the failure itself
      // still leaves a trace (console + ring buffer) instead of vanishing.
      reportFrontendLog("collab-inbox", "action failed", String(err), "warn");
    } finally {
      setBusy(false);
    }
  };

  // tl1230：懒加载后「全部已读」的口径仍是「当前视图全部未读」——截断态先
  // 取一页全量（后端 hard max）再汇总未读 id，防止 27 封未读只清掉已加载的
  // 20 封（tl1226 用户实测「全部已读→角标清零」在懒加载下的复发形态）。
  // 取全量失败退回已加载页并留痕：至少读完看得见的，不静默吞。
  const markAllRead = async () => {
    let ids = rows.filter((entry) => !entry.read).map((entry) => entry.id);
    if (snapshot?.truncated) {
      try {
        const full = await b.ListCollabMail(bucket, from.trim(), to.trim(), state, collabInboxMaxPageSize, showDismissed, order);
        ids = (full.entries ?? []).filter((entry) => !entry.read).map((entry) => entry.id);
      } catch (err) {
        reportFrontendLog("collab-inbox", "mark-all-read full fetch failed", String(err), "warn");
      }
    }
    if (ids.length === 0) return;
    await act(() => b.MarkCollabMailRead(ids));
  };

  // ── tl2435：清理/清空共用的四态反馈机器 ─────────────────────────────
  // 两条路径（任务620 立即清理 / 任务856② 清空整个信箱）状态机一致：
  //   processing →（服务回执）success / failed；（回执等待超时）unknown。
  // 关键契约：
  //   ① 同步守卫——在途或结果未知时直接拒绝再次发起（重复点击最多 1 次请求；
  //     unknown 期间防重复删除，必须先刷新核对）。
  //   ② 新操作开始即清除上次成功提示与旧计时器（无遗留成功提示）。
  //   ③ unknown 后到达的任何回执（成功或失败）一律不应用——用户可能已刷新
  //     核对出更新视图，旧响应不得覆盖；只留痕。
  //   ④ 明确失败保留列表与筛选；文案不回显内部异常（原文只进日志）。
  //   ⑤ 成功以服务回执为准更新列表与移除数；写侧维护（占位作废/水位对齐/
  //     角标广播/视图收敛）与既有口径逐项保留。
  const cleanAckTimeout = cleanAckTimeoutMs ?? collabCleanAckTimeoutMs;
  const cleanNoteTtl = cleanNoteTtlMs ?? collabCleanNoteTtlMs;

  const disarmCleanAck = () => {
    if (cleanAckTimer.current !== null) {
      clearTimeout(cleanAckTimer.current);
      cleanAckTimer.current = null;
    }
  };

  const runCleanAction = async (
    opName: string,
    op: () => Promise<CollabInboxCleanResult>,
    failKey: string,
    successFor: (removed: number) => { key: string; n?: number },
  ): Promise<boolean> => {
    if (cleanBusyRef.current || cleanUnknownRef.current) return false;
    // 清除上次成功提示与旧计时器，再进入处理中。
    if (cleanNoteTimer.current !== null) {
      clearTimeout(cleanNoteTimer.current);
      cleanNoteTimer.current = null;
    }
    disarmCleanAck();
    setCleanFeedback({ kind: "processing", key: "collabInbox.cleanProcessing" });
    cleanBusyRef.current = true;
    setBusy(true);
    let expired = false;
    cleanAckTimer.current = setTimeout(() => {
      cleanAckTimer.current = null;
      expired = true;
      cleanBusyRef.current = false;
      setBusy(false);
      cleanUnknownRef.current = true;
      setCleanFeedback({ kind: "unknown", key: "collabInbox.cleanUnknown" });
    }, cleanAckTimeout);
    try {
      const result = await op();
      disarmCleanAck();
      if (expired) {
        // 迟到回执：结果未知期间用户可能已刷新核对，旧响应绝不覆盖更新后的
        // 视图（也无从断定它仍代表当前状态），仅留痕。
        reportFrontendLog("collab-inbox", `${opName} late ack ignored`, "ack window expired; stale response discarded", "warn");
        return false;
      }
      cleanBusyRef.current = false;
      setBusy(false);
      // 明确成功：以服务回执为准更新列表与移除数。
      setSnapshot(result.snapshot);
      // tl2482 ②：写成功回读快照同样是服务端可信结果，供容器缓存保存。
      snapshotTrustedRef.current = true;
      snapshotQueryKeyRef.current = activeQueryKey;
      // tl2233 方案 B：写成功即作废占位——清理/清空会移除信件，重开不得闪现已删信。
      invalidateCollabInboxPlaceholder();
      // tl1230：与 act 同款水位对齐（清理回读也是后端默认页）。
      setPageSize((size) => Math.max(size, result.snapshot.returned));
      // tl1226：清理物理移除信件，未读数可能变小——同样广播给角标。
      notifyCollabMailChanged();
      setView("list");
      const note = successFor(result.removed);
      setCleanFeedback({ kind: "success", key: note.key, n: note.n });
      if (cleanNoteTimer.current !== null) clearTimeout(cleanNoteTimer.current);
      cleanNoteTimer.current = setTimeout(() => setCleanFeedback(null), cleanNoteTtl);
      return true;
    } catch (err) {
      disarmCleanAck();
      if (expired) {
        // 迟到失败回执：同上，不覆盖已核对视图，仅留痕。
        reportFrontendLog("collab-inbox", `${opName} late failure ignored`, String(err), "warn");
        return false;
      }
      cleanBusyRef.current = false;
      setBusy(false);
      // 明确失败：保留列表与筛选（不动 snapshot），通用文案就地可见，
      // 不自动消失（保留到用户处置），内部异常原文只进日志不回显。
      reportFrontendLog("collab-inbox", `${opName} failed`, String(err), "warn");
      setCleanFeedback({ kind: "failed", key: failKey });
      return false;
    }
  };

  // 任务620（立即清理）：与面板打开路径同一套写侧维护（保留期 + 清理规则，
  // 去任务511节流），后端一并带回清理后的新快照——tl2435 起失败/未知就地反馈。
  const cleanNow = async () => {
    await runCleanAction(
      "clean now",
      () => b.CleanCollabMailNow(),
      "collabInbox.cleanFailed",
      (removed) => (removed > 0 ? { key: "collabInbox.cleaned", n: removed } : { key: "collabInbox.cleanNothing" }),
    );
  };

  // 任务 856 ②：批量删除——二次确认（带「对话留档不影响已注入内容」语义句，
  // demo v2 钦定文案）→ 物理删除 → 退出多选并刷新。chains 视图把选中的
  // threadId 展开为链内全部信件 id（tl1768：展开规则提为 selectedEntryIDs，
  // 批量消除/恢复共用同一展开，不造第二份选择语义）。
  const selectedEntryIDs = (): string[] => {
    if (view !== "chains") return [...selected];
    const chainsById = new Map((chains?.chains ?? []).map((c) => [c.threadId, c]));
    const expanded: string[] = [];
    for (const tid of selected) {
      for (const e of chainsById.get(tid)?.entries ?? []) expanded.push(e.id);
    }
    return expanded;
  };

  const deleteSelected = async () => {
    if (selected.size === 0) return;
    const ids = selectedEntryIDs();
    if (ids.length === 0) return;
    const ok = await confirm({
      title: t("collabInbox.deleteConfirmTitle", { n: view === "chains" ? ids.length : selected.size }),
      message: (
        <>
          {t("collabInbox.deleteConfirmBody")}
          <span className="collab-inbox-panel__confirmnote">{t("collabInbox.deleteConfirmNote")}</span>
        </>
      ),
      confirmLabel: t("collabInbox.deleteSelected"),
      cancelLabel: t("collabInbox.cancel"),
      tone: "danger",
    });
    if (!ok) return;
    setBusy(true);
    try {
      setSnapshot(await b.DeleteCollabMail(ids));
      // tl2482 ②：写成功回读快照同样是服务端可信结果，供容器缓存保存。
      snapshotTrustedRef.current = true;
      snapshotQueryKeyRef.current = activeQueryKey;
      // tl2233 方案 B：写成功即作废占位——重开不得闪现已删除的信。
      invalidateCollabInboxPlaceholder();
      // tl1226：删除移除留档（含未读），广播角标重查。
      notifyCollabMailChanged();
      setMulti(false);
      setSelected(new Set());
    } catch (err) {
      reportFrontendLog("collab-inbox", "delete failed", String(err), "warn");
    } finally {
      setBusy(false);
    }
  };

  // tl1768：批量消除/恢复——可恢复路径（与逐行消除同一写口 DismissCollabMail
  // / UndismissCollabMail，无二次确认；不可逆路径仍是带确认的批量删除）。
  // 已消除的行不再重复消除、未消除的行无需恢复——各按钮只操作交集
  // （dismissedIds 在 rows 声明之后计算，见下方 useMemo）。
  const archiveSelected = async () => {
    const ids = selectedEntryIDs().filter((id) => !dismissedIds.has(id));
    if (ids.length === 0) return;
    await act(() => b.DismissCollabMail(ids));
    setMulti(false);
    setSelected(new Set());
  };

  const restoreSelected = async () => {
    const ids = selectedEntryIDs().filter((id) => dismissedIds.has(id));
    if (ids.length === 0) return;
    await act(() => b.UndismissCollabMail(ids));
    setMulti(false);
    setSelected(new Set());
  };

  // 任务 856 ②：清空全部——并入清理条件区的入口 + 二次确认（不可撤销；
  // 同样的「仅清留档」语义句）。
  // tl2302①：确认计数必须用全库数 allTotal 而非筛选数 total——ClearAll 后端
  // 全量清空（含各桶/已处理/已折叠），筛选态下报筛选数会让人误以为只清筛选
  // 命中部分（评审 20261217 防误删）。
  // tl2435③：allTotal 缺席（极端旧 bindings）时不再退 total 兜底——筛选数冒充
  // 全库数本身就是误导；改为省略确数的全量文案（正文仍写明「整个信箱」范围），
  // 宁可少给数，不给错数。
  const clearAll = async () => {
    const allTotal = snapshot?.allTotal;
    const ok = await confirm({
      title: t("collabInbox.clearAllConfirmTitle"),
      message: (
        <>
          {allTotal !== undefined
            ? t("collabInbox.clearAllConfirmBody", { n: allTotal })
            : t("collabInbox.clearAllConfirmBodyNoTotal")}
          <span className="collab-inbox-panel__confirmnote">{t("collabInbox.deleteConfirmNote")}</span>
        </>
      ),
      confirmLabel: t("collabInbox.clearAll"),
      cancelLabel: t("collabInbox.cancel"),
      tone: "danger",
    });
    if (!ok) return;
    const cleared = await runCleanAction(
      "clear all",
      () => b.ClearAllCollabMail(),
      "collabInbox.clearAllFailed",
      (removed) => ({ key: "collabInbox.clearAllDone", n: removed }),
    );
    // 既有口径保留：清空成功后退出多选并清空选择；失败/未知则保留选择
    //（tl2435：明确失败保留列表与筛选，选择同样不动）。
    if (cleared) {
      setMulti(false);
      setSelected(new Set());
    }
  };

  const toggleSelected = (key: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const exitMulti = () => {
    setMulti(false);
    setSelected(new Set());
  };

  // tl2439：管理区开合——关闭（开关再点或区域内 Esc）后焦点返回触发点，键盘
  // 路径闭环；展开不抢焦点（aria-expanded 播报状态，Tab 顺位自然进入区域）。
  const closeManage = () => {
    setManageOpen(false);
    manageToggleRef.current?.focus();
  };
  const toggleManage = () => {
    if (manageOpen) closeManage();
    else setManageOpen(true);
  };

  const rows: CollabMailEntry[] = snapshot?.entries ?? [];

  // tl1238 ①：多选态「全选」入口的第二落位——列表头部主控复选框。batchbar 的
  // 全选按钮挂在滚动内容最底部，懒加载长列表（tl1230 首屏 20 条）下它沉在折叠
  // 线以下，用户实测即「多选模式没有全选按钮」（tl1238 ①：入口在 DOM 里但
  // 看不见 = 可见性缺陷，不是控件缺失）。头部主控框随列表首行渲染、进多选态
  // 即可见，CSS sticky 常驻滚动可见区；batchbar 同步 sticky 底部。两处读写同
  // 一 selected 状态，不造第二份选择真相源。
  const selectionKeys: string[] =
    view === "chains"
      ? (chains?.chains ?? []).map((chain) => chain.threadId)
      : rows.map((entry) => entry.id);
  const allSelected = selectionKeys.length > 0 && selectionKeys.every((key) => selected.has(key));
  // tl1768：全选跨页——懒加载下「全选」若只选已加载页，批量清理仍要求用户先
  // 滚完整个长列表（tl1230 首屏 20 条）；截断态先取一页全量（与 markAllRead
  // 同款后端 hard max）再选，失败退回已加载页并留痕，不静默吞。全部已选时
  // 仍按已加载页语义清除（与旧行为一致，只读操作无需重取）。
  const selectAllMatching = async () => {
    let keys = selectionKeys;
    if (snapshot?.truncated && view === "list") {
      try {
        const full = await b.ListCollabMail(bucket, from.trim(), to.trim(), state, collabInboxMaxPageSize, showDismissed, order);
        keys = (full.entries ?? []).map((entry) => entry.id);
      } catch (err) {
        reportFrontendLog("collab-inbox", "select-all full fetch failed", String(err), "warn");
      }
    }
    setSelected(new Set(keys));
  };
  const toggleAllSelected = () => {
    if (allSelected) {
      setSelected((prev) => {
        const next = new Set(prev);
        for (const key of selectionKeys) next.delete(key);
        return next;
      });
      return;
    }
    void selectAllMatching();
  };

  // 任务587（失败态与空态分离）：四个展示位互斥——
  //   失败+无数据 → 显式错误块（含重试）；失败+有旧数据 → 旧数据照常渲染 +
  //   顶部细条提示「上次刷新失败」；读取中 → 「读取中」；健康空 → 「暂无信件」。
  const listEmpty = view === "list" && rows.length === 0;
  const chainsEmpty = view === "chains" && (chains?.chains?.length ?? 0) === 0;
  const viewEmpty = listEmpty || chainsEmpty;


  // 任务 856 ①：embedded（协作中心信件视图）渲染在 Hub 的 React 树内（壳体
  // 内部，DOM 同处一树，样式可被壳层容器约束）；独立模式保持 portal-at-root
  // （task 121/123 规则——settings 覆盖层打开时也可见）。
  const panelTree = (
    <div
      className="collab-inbox-panel"
      role="dialog"
      aria-label={t("collabInbox.title")}
      ref={panelScrollRef}
      onScroll={onPanelScroll}
    >
      {/* 任务716 ①（用户拖拽定稿）：头部=标题横排（nowrap 防窄容器竖排截断）+
          关闭按钮右上角；副标题按定稿③不设。
          任务 856 ①：embedded（协作中心信件视图）时头部由 Hub 壳承担，不渲染。 */}
      {!embedded && (
        <div className="collab-inbox-panel__head">
          <span className="collab-inbox-panel__title">{t("collabInbox.title")}</span>
          <button type="button" className="btn btn--small" onClick={() => setCollabInboxOpen(false)}>
            {t("collabInbox.close")}
          </button>
        </div>
      )}

      {/* tl2439：原任务716 ②「维护行」已整体迁出阅读路径——保留期/清理条件/
          立即清理/清空全部现收进下方「管理信箱」折叠区（filters 之后、列表
          之前），默认收起；头部之后直接是视图工具条，读信不再经过清空操作。 */}

      {/* tl2482 ①：顶部筛选区整体 sticky——视图工具条/桶筛选/状态行/发收发
          筛选（含多选态头部全选框）随列表下滚常驻面板顶部，z-index 盖过列表；
          tl2439 管理与折叠区留在流内（DOM 在 sticky 区之后），两者同屏不
          叠压。 */}
      <div className="collab-inbox-panel__sticky">
      {/* 任务716 ③（定稿第三位）：视图工具条——视图切换 + 排序切换（649 ①的
          胶囊分段样式保留，落位从头行 actions 移到本条灰底工具条），全部已读
          属批量浏览动作随行。 */}
      <div className="collab-inbox-panel__toolbar">
        <span className="collab-inbox-panel__tlabel">{t("collabInbox.viewLabel")}</span>
        <div className="collab-inbox-panel__viewtoggle" role="group" aria-label={t("collabInbox.viewGroup")}>
          <button
            type="button"
            className={`collab-inbox-panel__state${view === "list" ? " collab-inbox-panel__state--on" : ""}`}
            onClick={() => { setView("list"); resetPaging(); }}
          >
            {t("collabInbox.view.list")}
          </button>
          <button
            type="button"
            className={`collab-inbox-panel__state${view === "chains" ? " collab-inbox-panel__state--on" : ""}`}
            onClick={() => { setView("chains"); resetPaging(); }}
          >
            {t("collabInbox.view.chains")}
          </button>
          {/* tl1696：派发记录（发件侧四态审计面）——同壳第三视图。 */}
          <button
            type="button"
            className={`collab-inbox-panel__state${view === "dispatch" ? " collab-inbox-panel__state--on" : ""}`}
            onClick={() => { setView("dispatch"); resetPaging(); }}
          >
            {t("collabInbox.view.dispatch")}
          </button>
        </div>
        {/* tl1696：排序/全部已读/多选均为收件列表专属动作，派发视图不渲染
            （派发面板自带只读审计语义，无批量操作）。 */}
        {view !== "dispatch" && (
          <>
            <span className="collab-inbox-panel__sep" aria-hidden="true" />
            <span className="collab-inbox-panel__tlabel">{t("collabInbox.sortLabel")}</span>
            <div className="collab-inbox-panel__ordertoggle" role="group" aria-label={t("collabInbox.sortByDate")}>
              {ORDERS.map((name) => (
                <button
                  key={name}
                  type="button"
                  aria-pressed={order === name}
                  className={`collab-inbox-panel__state${order === name ? " collab-inbox-panel__state--on" : ""}`}
                  onClick={() => { setOrder(name); resetPaging(); }}
                >
                  {t(`collabInbox.order.${name}` as "collabInbox.order.desc")}
                </button>
              ))}
            </div>
            {rows.some((entry) => !entry.read) && (
              <button
                type="button"
                className="btn btn--secondary btn--small"
                disabled={busy}
                onClick={() => void markAllRead()}
              >
                {t("collabInbox.markAllRead")}
              </button>
            )}
            {/* 任务 856 ②：批量选择模式开关（多选态=复选框+底部浮动条）。 */}
            <button
              type="button"
              className={`btn btn--small${multi ? " btn--primary" : " btn--secondary"}`}
              disabled={busy}
              onClick={() => (multi ? exitMulti() : setMulti(true))}
            >
              {multi ? t("collabInbox.multiSelectExit") : t("collabInbox.multiSelect")}
            </button>
            {/* tl2233 方案 B：旧快照先行的「更新中」微标——屏上是占位快照且首次
                刷新在途时显示；列表为空时读取中空态已自带文案，不重复标注。 */}
            {view === "list" && staleFirst && loading && rows.length > 0 && (
              <span className="collab-inbox-panel__refreshing" role="status" title={t("collabInbox.refreshingHint")}>
                {t("collabInbox.refreshing")}
              </span>
            )}
            {/* tl2231：计数双数字「筛选命中/全库总数」——任务书钦定位（多选右侧
                空白区）。真总数口径（后端折叠后条目数，懒加载截断不影响）；
                allTotal 缺席（旧 bindings）不渲染，绝不显示误导性的 total/total。 */}
            {view === "list" && snapshot?.allTotal !== undefined && (
              <span className="collab-inbox-panel__count" title={t("collabInbox.countHint")}>
                {snapshot.total}/{snapshot.allTotal}
              </span>
            )}
          </>
        )}
      </div>

      {/* 任务716 ④（定稿第四位）：桶过滤标签行。tl1696：派发视图无桶概念。 */}
      {view !== "dispatch" && (
        <div className="collab-inbox-panel__buckets" role="tablist">
          {BUCKETS.map((name) => (
            <button
              key={name}
              type="button"
              role="tab"
              aria-selected={bucket === name}
              className={`collab-inbox-panel__bucket${bucket === name ? " collab-inbox-panel__bucket--on" : ""}`}
              onClick={() => { setBucket(name); resetPaging(); }}
            >
              {t(`collabInbox.bucket.${name}` as "collabInbox.bucket.all")}
            </button>
          ))}
        </div>
      )}

      {bucket === "approval" && (
        <div className="collab-inbox-panel__states">
          {STATES.map((name) => (
            <button
              key={name}
              type="button"
              className={`collab-inbox-panel__state${state === name ? " collab-inbox-panel__state--on" : ""}`}
              onClick={() => { setState(name); resetPaging(); }}
            >
              {t(`collabInbox.state.${name}` as "collabInbox.state.all")}
            </button>
          ))}
        </div>
      )}

      {/* tl1696：from/to 过滤为收件列表专属，派发视图不渲染。 */}
      {view !== "dispatch" && (
      <div className="collab-inbox-panel__filters">
        {/* 任务461-P4: from/to 过滤改下拉 —— 选项=会话名（值=contact_id，与后端
            精确匹配口径一致），hover 显示 项目 › 分组 › 会话名 › contact_id，
            顶部「全部」= 不过滤。消除「不知填会话名还是 id」的误导。
            任务 649 ②：下拉左侧补「发信方/收信方」可见标签词（此前只有会话名，
            左右两个下拉无文字说明，用户截图实证分不清哪边是发信方）。 */}
        <div className="collab-inbox-panel__filterwrap">
          <span>{t("collabInbox.senderLabel")}</span>
          {/* tl2232：select → 可搜索 combobox（点开即输入、实时收窄、键盘可选），
              选中值语义不变（contact_id 透传后端精确匹配）。 */}
          <FilterCombobox
            value={from}
            options={filterOptions}
            onChange={(v) => { setFrom(v); resetPaging(); }}
            ariaLabel={t("collabInbox.from")}
            noMatchLabel={t("collabInbox.comboNoMatch")}
            disabled={busy}
          />
        </div>
        <div className="collab-inbox-panel__filterwrap">
          <span>{t("collabInbox.recipientLabel")}</span>
          <FilterCombobox
            value={to}
            options={filterOptions}
            onChange={(v) => { setTo(v); resetPaging(); }}
            ariaLabel={t("collabInbox.to")}
            noMatchLabel={t("collabInbox.comboNoMatch")}
            disabled={busy}
          />
        </div>
        {/* tl2495: 「显示已隐藏」改药丸开关（tl2493/tl2494 同面
            provider-capability-row__switch）+role=switch+固定可访问名称；
            行标签（轨道+文字）≥44px 热区，flex:0 0 auto+nowrap 窄屏不挤掉
            收信方下拉。语义零改动：仍只改 setShowDismissed+resetPaging，
            不触碰信件隐藏状态。 */}
        <label className="collab-inbox-panel__showdismissed">
          <input
            className="provider-capability-row__switch"
            type="checkbox"
            role="switch"
            aria-label={t("collabInbox.showDismissed")}
            data-testid="inbox-show-dismissed"
            checked={showDismissed}
            onChange={(event) => { setShowDismissed(event.target.checked); resetPaging(); }}
          />
          <span>{t("collabInbox.showDismissed")}</span>
        </label>
      </div>
      )}

        {/* tl1238 ①：多选态列表头部主控「全选」复选框——勾=全选当前视图，
            再点=清空当前视图选择；与 batchbar 的全选按钮同一 selected 状态。
            list 视图选 entry.id、chains 视图选 threadId，与行首复选框口径一致。
            tl2482：随顶部筛选区一起 sticky 常驻（tl2439 锚定补偿仍经
            checkAllRef 测高，插入/移除高度照旧从 scrollTop 补偿）。 */}
        {multi && selectionKeys.length > 0 && (
          <label ref={checkAllRef} className="collab-inbox-panel__checkall">
            <input
              type="checkbox"
              checked={allSelected}
              disabled={busy}
              onChange={toggleAllSelected}
            />
            <span>{t("collabInbox.selectAll")}</span>
          </label>
        )}
      </div>

      {/* tl2439（先读后管，评审清单第 8 项）：管理信箱折叠条——维护入口单行
          低权重收尾阅读控件区；真按钮 = 键盘可发现（Tab 可达），aria-expanded/
          controls 播报开合与从属区域。展开区在下方按需渲染，收起时维护控件
          完全不在 DOM（默认阅读顺序不可能聚焦清空按钮——反例红线）。 */}
      <div className="collab-inbox-panel__managebar">
        <button
          type="button"
          ref={manageToggleRef}
          className={`btn btn--secondary btn--small collab-inbox-panel__managetoggle${manageOpen ? " collab-inbox-panel__managetoggle--on" : ""}`}
          aria-expanded={manageOpen}
          aria-controls={manageRegionId}
          title={t("collabInbox.manageHint")}
          onClick={toggleManage}
        >
          {t("collabInbox.manageToggle")}
        </button>
      </div>

      {/* tl2439：管理信箱折叠区（原任务716 ②维护行整体迁入，控件与语义原样
          保留）——保留期 + 清理条件（定稿①②）+ 立即清理 + 清空全部，暖色警示
          底让危险操作分组可达但不与阅读控件混杂。区域内 Esc = 收起并回焦开关
          （stopPropagation 不连带外层）。 */}
      {manageOpen && (
        <div
          id={manageRegionId}
          ref={manageSectionRef}
          className="collab-inbox-panel__maint"
          role="region"
          aria-label={t("collabInbox.manageToggle")}
          onKeyDown={(event) => {
            if (event.key !== "Escape") return;
            event.stopPropagation();
            closeManage();
          }}
        >
          <span className="collab-inbox-panel__maintlabel">{t("collabInbox.maintLabel")}</span>
          <label className="collab-inbox-panel__retention">
            <span>{t("collabInbox.retention")}</span>
            <select
              value={snapshot?.settings?.retention ?? "7d"}
              disabled={busy}
              onChange={(event) => void act(() => b.SetCollabMailRetention(event.target.value))}
            >
              {RETENTIONS.map((r) => (
                <option key={r} value={r}>{t(`collabInbox.retention.${r}` as "collabInbox.retention.7d")}</option>
              ))}
            </select>
          </label>
          {/* 任务 464：清理条件四选一，与保留期正交（716 更名后选项文案去掉
              「…清理」后缀，与定稿「清理条件：收信方删除时」一致）。 */}
          <label className="collab-inbox-panel__retention">
            <span>{t("collabInbox.cleanupRule")}</span>
            <select
              value={snapshot?.settings?.cleanupRule ?? "never"}
              disabled={busy}
              onChange={(event) => void act(() => b.SetCollabMailCleanupRule(event.target.value))}
            >
              {CLEANUP_RULES.map((rule) => (
                <option key={rule} value={rule}>{t(`collabInbox.cleanup.${rule}` as "collabInbox.cleanup.never")}</option>
              ))}
            </select>
          </label>
          {/* 任务 620：立即清理——选完规则后手动触发一次批量清理，反馈就地可见。
              tl2435：结果未知期间禁用（上一次请求可能仍在服务端执行，防重复
              删除——必须先经「刷新核对」读到服务端实况）。 */}
          <button
            type="button"
            className="btn btn--secondary btn--small collab-inbox-panel__cleannow"
            title={t("collabInbox.cleanNowHint")}
            disabled={busy || cleanFeedback?.kind === "unknown"}
            onClick={() => void cleanNow()}
          >
            {t("collabInbox.cleanNow")}
          </button>
          {/* 任务 856 ②：清空全部（危险操作，与清理同区；二次确认见 clearAll）。 */}
          <button
            type="button"
            className="btn btn--danger btn--small collab-inbox-panel__clearall"
            title={t("collabInbox.clearAllHint")}
            disabled={busy || cleanFeedback?.kind === "unknown"}
            onClick={() => void clearAll()}
          >
            {t("collabInbox.clearAll")}
          </button>
          {/* tl2435：清理/清空反馈槽——四态全部在原操作位置就地可读。读屏通道：
              failed 用 role=alert（打断播报），其余 role=status + aria-live=polite；
              failed/unknown 不自动消失（保留到用户处置），颜色之外有文字语义，
              不单靠颜色表达。failed 附「知道了」处置键；unknown 只提供「刷新核对」
              只读键（refresh 仅调列表读口，绝不重发删除请求）。 */}
          {cleanFeedback && (cleanFeedback.kind === "failed" ? (
            <span className="collab-inbox-panel__cleanstatus collab-inbox-panel__cleanstatus--failed" role="alert">
              <span>{t(cleanFeedback.key as "collabInbox.cleanFailed")}</span>
              <button
                type="button"
                className="btn btn--secondary btn--small"
                onClick={() => setCleanFeedback(null)}
              >
                {t("collabInbox.cleanAck")}
              </button>
            </span>
          ) : (
            <span
              className={`collab-inbox-panel__cleanstatus${cleanFeedback.kind === "unknown" ? " collab-inbox-panel__cleanstatus--unknown" : ""}`}
              role="status"
              aria-live="polite"
            >
              <span>
                {t(cleanFeedback.key as "collabInbox.cleaned", { n: cleanFeedback.n ?? 0 })}
              </span>
              {cleanFeedback.kind === "unknown" && (
                <button
                  type="button"
                  className="btn btn--secondary btn--small"
                  onClick={() => void refresh()}
                >
                  {t("collabInbox.cleanVerifyRefresh")}
                </button>
              )}
            </span>
          ))}
        </div>
      )}

      <div className="collab-inbox-panel__rows">
        {/* tl1696：派发视图——发件侧四态审计面（只读；点击行直达目标会话）。
            面板自管读取三态（加载/失败/降级）与空态，不冒充「暂无信件」。 */}
        {view === "dispatch" && (
          <CollabDispatchPanel
            bindings={b as unknown as import("./CollabDispatchPanel").CollabDispatchBindings}
            directory={dir}
            embedded={embedded}
          />
        )}
        {/* 任务587：读取失败但有旧数据 → 旧数据优先（可用性>新鲜度），顶部细条
            如实声明「显示的不是最新结果」，附重试。 */}
        {loadError && !viewEmpty && (
          <div className="collab-inbox-panel__errorstrip" role="alert">
            <span>{t("collabInbox.error.stale")}</span>
            <button type="button" className="btn btn--secondary btn--small" onClick={() => void refresh()}>
              {t("collabInbox.retry")}
            </button>
          </div>
        )}
        {/* 任务587：读取失败且无数据 → 显式失败块（错误原文在 title/详情里，
            绝不冒充「暂无信件」）。 */}
        {viewEmpty && loadError && (
          <div className="collab-inbox-panel__error" role="alert">
            <span className="collab-inbox-panel__error-label">{t("collabInbox.error")}</span>
            <span className="collab-inbox-panel__error-detail" title={loadError}>{loadError}</span>
            <button type="button" className="btn btn--secondary btn--small" onClick={() => void refresh()}>
              {t("collabInbox.retry")}
            </button>
          </div>
        )}
        {view === "list" && rows.length === 0 && !loadError && (
          <div
            className={`collab-inbox-panel__empty${snapshot?.degraded ? " collab-inbox-panel__empty--degraded" : ""}`}
          >
            {/* 任务511：锁繁忙导致的空必须与「真空」可区分——降级提示代替
                「暂无信件」，否则空面板依旧无从诊断。 */}
            {/* 任务587：读取进行中同样不冒充「暂无信件」——in-flight / 失败 /
                健康空 三态分开展示。 */}
            {snapshot?.degraded
              ? t("collabInbox.degraded")
              : loading
                ? t("collabInbox.loading")
                : t("collabInbox.empty")}
          </div>
        )}
        {view === "list" && rows.length > 0 && (
          <CollabInboxVirtualList
            items={rows}
            getKey={(entry) => entry.id}
            scrollRef={panelScrollRef}
            busy={busy}
            renderItem={(entry) => (
              <div className={`collab-inbox-panel__row${entry.dismissed ? " collab-inbox-panel__row--dismissed" : ""}`}>
                {/* 任务 856 ②：多选态行首复选框。 */}
                {multi && (
                  <label className="collab-inbox-panel__check">
                    <input
                      type="checkbox"
                      checked={selected.has(entry.id)}
                      disabled={busy}
                      onChange={() => toggleSelected(entry.id)}
                    />
                  </label>
                )}
                <div className="collab-inbox-panel__meta">
                  <span className={`collab-inbox-panel__bucketbadge collab-inbox-panel__bucketbadge--${entry.bucket}`}>
                    {t(`collabInbox.bucket.${entry.bucket as Bucket}` as "collabInbox.bucket.all")}
                  </span>
                  {entry.channel && (
                    <span
                      className="collab-inbox-panel__channel"
                      title={channelLabel(entry.channel, t)}
                    >
                      #{entry.channel}
                    </span>
                  )}
                  {/* 任务462: 双方显示会话名（查不到降级截短 id），完整
                      contact_id 保留在 hover 里。
                      任务 649 ②：补「发信方/收信方」标签词——箭头两侧只有会话名
                      时分不清谁发谁收（用户截图实证），横向空间足够，就地标注。 */}
                  <span
                    className="collab-inbox-panel__route"
                    title={`${t("collabInbox.senderLabel")} ${contactHoverLabel(contactDisplayName(entry.from), entry.from)} → ${t("collabInbox.recipientLabel")} ${contactHoverLabel(contactDisplayName(entry.to, entry.toTitle), entry.to)}`}
                  >
                    <span className="collab-inbox-panel__routelabel">{t("collabInbox.senderLabel")}</span>
                    {" "}{contactDisplayName(entry.from)}
                    {" → "}
                    <span className="collab-inbox-panel__routelabel">{t("collabInbox.recipientLabel")}</span>
                    {" "}{contactDisplayName(entry.to, entry.toTitle)}
                  </span>
                  <span className="collab-inbox-panel__time">{formatTime(entry.at)}</span>
                  <span className={`collab-inbox-panel__read${entry.read ? " collab-inbox-panel__read--on" : ""}`}>
                    {entry.read ? t("collabInbox.read") : t("collabInbox.unread")}
                  </span>
                  {!!entry.duplicateCount && entry.duplicateCount > 1 && (
                    <span className="collab-inbox-panel__dupcount" title={t("collabInbox.duplicateCount")}>
                      ×{entry.duplicateCount}
                    </span>
                  )}
                  {entry.decidedBy && (
                    <span className="collab-inbox-panel__decided">
                      {t("collabInbox.decidedBy", { by: entry.decidedBy })}
                    </span>
                  )}
                  {entry.pendingMe && !entry.decidedBy && (
                    <span className="collab-inbox-panel__pending">{t("collabInbox.state.pendingMe")}</span>
                  )}
                </div>
                {/* tl2084 C：rowactions 在 DOM 中移到 preview 之前——配合
                    .collab-inbox-panel__row 的 wrap 布局（正文 basis 100% 独占整行），
                    行1 = meta+按钮（按钮 margin-left:auto 顶右）、行2 = 正文独占。
                    按钮出现/消失/增减只影响行1，正文宽度恒等行宽。 */}
                <div className="collab-inbox-panel__rowactions">
                  {/* 任务 980 ③：显式「详情」入口（用户报告的可发现性缺口——
                      预览行可点但无提示时不被发现）。 */}
                  <button
                    type="button"
                    className="btn btn--secondary btn--small"
                    onClick={() => void openDetail(entry)}
                  >
                    {t("collabInbox.detail")}
                  </button>
                  {/* 任务 1016 增强项②：条目可点开对应 md（意见箱通知指向权威
                      md 文件；复用 RevealPath 在文件管理器中定位）。 */}
                  {entry.refPath && (
                    <button
                      type="button"
                      className="btn btn--secondary btn--small"
                      onClick={() => void revealRef(entry.refPath)}
                      title={entry.refPath}
                    >
                      {t("collabInbox.openSource")}
                    </button>
                  )}
                  {entry.bucket === "approval" && !entry.decidedBy && !entry.dismissed && (
                    <button
                      type="button"
                      className="btn btn--primary btn--small"
                      disabled={busy}
                      onClick={() => void act(() => b.MarkCollabMailDecided(entry.id, "human"))}
                    >
                      {t("collabInbox.decide")}
                    </button>
                  )}
                  {!entry.dismissed ? (
                    <button
                      type="button"
                      className="btn btn--secondary btn--small"
                      disabled={busy}
                      onClick={() => void act(() => b.DismissCollabMail([entry.id]))}
                    >
                      {t("collabInbox.dismiss")}
                    </button>
                  ) : (
                    <button
                      type="button"
                      className="btn btn--secondary btn--small"
                      disabled={busy}
                      onClick={() => void act(() => b.UndismissCollabMail([entry.id]))}
                    >
                      {t("collabInbox.restore")}
                    </button>
                  )}
                </div>
                {/* 任务 980 ③：预览行可点 → 详情弹窗展示全文（hint 明示可点）。
                    tl2525：单行 ellipsis 后 title 载预览全文，hover 可读被截断部分。 */}
                <button
                  type="button"
                  className="collab-inbox-panel__preview collab-inbox-panel__preview--btn"
                  title={entry.preview}
                  onClick={() => void openDetail(entry)}
                >
                  {entry.preview}
                </button>
              </div>
            )}
          />
        )}

        {view === "chains" && (chains?.chains?.length ?? 0) === 0 && !loadError && (
          <div className="collab-inbox-panel__empty">
            {/* 任务587：链视图同样区分读取中与真空。 */}
            {loading ? t("collabInbox.loading") : t("collabInbox.empty")}
          </div>
        )}
        {view === "chains" && (chains?.chains?.length ?? 0) > 0 && (
          <CollabInboxVirtualList
            items={chains?.chains ?? []}
            getKey={(chain) => chain.threadId}
            scrollRef={panelScrollRef}
            busy={busy}
            renderItem={(chain) => (
            <div className="collab-inbox-panel__chain">
              {/* 任务 856 ②：按链选择=删除链内全部信件（删除时展开 entries id）。 */}
              {multi && (
                <label className="collab-inbox-panel__check">
                  <input
                    type="checkbox"
                    checked={selected.has(chain.threadId)}
                    disabled={busy}
                    onChange={() => toggleSelected(chain.threadId)}
                  />
                </label>
              )}
              <button
                type="button"
                className="collab-inbox-panel__chainhead"
                onClick={() => setExpanded(expanded === chain.threadId ? null : chain.threadId)}
              >
                <span className="collab-inbox-panel__chaincount">
                  {t("collabInbox.rounds", { n: chain.count })}
                </span>
                {/* 任务462: 参与者显示会话名（降级截短 id），hover 留完整 id。 */}
                <span
                  className="collab-inbox-panel__chainroute"
                  title={chain.participants.map((p) => contactHoverLabel(contactDisplayName(p), p)).join(" ↔ ")}
                >
                  {chain.participants.map((p) => contactDisplayName(p)).join(" ↔ ")}
                </span>
                <span className="collab-inbox-panel__time">{formatTime(chain.lastAt)}</span>
              </button>
              {expanded === chain.threadId && (
                <div className="collab-inbox-panel__chainbody">
                  {chain.entries.map((entry) => (
                    <div key={entry.id} className="collab-inbox-panel__chainentry">
                      {entry.channel && (
                        <span className="collab-inbox-panel__channel" title={t("collabInbox.channel")}>
                          #{entry.channel}
                        </span>
                      )}
                      {/* 任务462: 发方显示会话名，hover 留完整 contact_id。 */}
                      <span
                        className="collab-inbox-panel__route"
                        title={contactHoverLabel(contactDisplayName(entry.from), entry.from)}
                      >
                        {contactDisplayName(entry.from)}
                      </span>
                      {/* tl2525：链内预览同走单行 ellipsis，title 载全文可读。 */}
                      <span className="collab-inbox-panel__preview" title={entry.preview}>{entry.preview}</span>
                      <span className="collab-inbox-panel__time">{formatTime(entry.at)}</span>
                      {/* 任务 980 ③：链内条目同享详情弹窗（预览行无法再放按钮，
                          动作位补一个显式入口）。 */}
                      <button
                        type="button"
                        className="btn btn--secondary btn--small"
                        onClick={() => void openDetail(entry)}
                      >
                        {t("collabInbox.detail")}
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
            )}
          />
        )}
      </div>

      {/* 任务 856 ②：批量操作浮动条（选中后浮现：全选/消除/删除/取消）。
          tl1768：增「消除」（可恢复归档，与逐行消除同一写口与词汇；showDismissed
          视图下加「恢复」），与带二次确认的不可逆「删除」并列成双语义
          （tl1722 回收/硬删先例）；「全选」升格为跨页全量（懒加载长列表不再
          要求滚完才能全选）。 */}
      {multi && (
        <div className="collab-inbox-panel__batchbar" role="toolbar" aria-label={t("collabInbox.batchbar")}>
          <span className="collab-inbox-panel__batchcount">{t("collabInbox.selectedCount", { n: selected.size })}</span>
          {/* tl2439②：已选 / 筛选命中 / 全库三数同条可辨——已选是操作对象数，
              筛选命中是当前视图范围，全库含各桶与已隐藏（allTotal 缺席的旧
              bindings 不渲染全库段，绝不拿筛选数冒充全库数）。选择数与当前
              范围一致：选择集只随用户显式勾选变化，进出多选/开合管理不动它。 */}
          {view === "list" && snapshot && (
            <>
              <span className="collab-inbox-panel__batchscope" title={t("collabInbox.countHint")}>
                {t("collabInbox.scopeFiltered", { n: snapshot.total })}
              </span>
              {snapshot.allTotal !== undefined && (
                <span className="collab-inbox-panel__batchscope">
                  {t("collabInbox.scopeAll", { n: snapshot.allTotal })}
                </span>
              )}
            </>
          )}
          <button
            type="button"
            className="btn btn--secondary btn--small"
            disabled={busy}
            onClick={() => void selectAllMatching()}
          >
            {t("collabInbox.selectAll")}
          </button>
          <button
            type="button"
            className="btn btn--secondary btn--small"
            disabled={busy || !selectedEntryIDs().some((id) => !dismissedIds.has(id))}
            onClick={() => void archiveSelected()}
          >
            {t("collabInbox.dismiss")}
          </button>
          {showDismissed && (
            <button
              type="button"
              className="btn btn--secondary btn--small"
              disabled={busy || !selectedEntryIDs().some((id) => dismissedIds.has(id))}
              onClick={() => void restoreSelected()}
            >
              {t("collabInbox.restore")}
            </button>
          )}
          <button
            type="button"
            className="btn btn--danger btn--small"
            disabled={busy || selected.size === 0}
            onClick={() => void deleteSelected()}
          >
            {t("collabInbox.deleteSelected")}
          </button>
          <button type="button" className="btn btn--small" disabled={busy} onClick={exitMulti}>
            {t("collabInbox.cancel")}
          </button>
        </div>
      )}

      <div className="collab-inbox-panel__foot">
        <span className="collab-inbox-panel__revision">
          {t("collabInbox.revision", { rev: snapshot?.revision ?? chains?.revision ?? "-" })}
        </span>
        <span className="collab-inbox-panel__note">{t("collabInbox.note")}</span>
      </div>

      {/* 任务 980 ③：详情弹窗——modal 家族先例（与 ConfirmDialog 同款
          backdrop/modal 结构），portal 到 body 防壳体裁剪（529 先例）。三路
          关闭：backdrop 点击 / Esc（capture 相自拦，不连带关 Hub）/ 关闭按钮；
          backdrop 在 Hub 外点检测中被排除（语义上面板专属浮层）。 */}
      {detail && createPortal(
        <div
          className="modal-backdrop collab-inbox-detail-backdrop"
          role="presentation"
          style={{ zIndex: `calc(var(--z-popover-elevated) + ${detailOrder})` }}
          onMouseDown={(event) => {
            // 任务 986 ②：点击置前——mousedown 即抬 order（显式抬号，不依赖 DOM 重排）。
            setDetailOrder(acquireOverlayOrder());
            if (event.target === event.currentTarget) setDetail(null);
          }}
        >
          <div
            className="modal collab-inbox-detail"
            role="dialog"
            aria-modal="true"
            aria-label={t("collabInbox.detailTitle")}
          >
            <div className="modal__title collab-inbox-detail__title">{t("collabInbox.detailTitle")}</div>
            <div className="collab-inbox-detail__meta">
              <span
                className="collab-inbox-panel__route"
                title={`${t("collabInbox.senderLabel")} ${contactHoverLabel(contactDisplayName(detail.entry.from), detail.entry.from)} → ${t("collabInbox.recipientLabel")} ${contactHoverLabel(contactDisplayName(detail.entry.to, detail.entry.toTitle), detail.entry.to)}`}
              >
                {contactDisplayName(detail.entry.from)}
                {" → "}
                {contactDisplayName(detail.entry.to, detail.entry.toTitle)}
              </span>
              <span className="collab-inbox-panel__time">{formatTime(detail.entry.at)}</span>
              <span className={`collab-inbox-panel__bucketbadge collab-inbox-panel__bucketbadge--${detail.entry.bucket}`}>
                {t(`collabInbox.bucket.${detail.entry.bucket as Bucket}` as "collabInbox.bucket.all")}
              </span>
              {detail.entry.channel && (
                <span className="collab-inbox-panel__channel" title={channelLabel(detail.entry.channel, t)}>
                  #{detail.entry.channel}
                </span>
              )}
              {/* 任务 1016：详情弹窗同样可打开引用 md（与列表行同一动作）。 */}
              {detail.entry.refPath && (
                <button
                  type="button"
                  className="btn btn--secondary btn--small"
                  onClick={() => void revealRef(detail.entry.refPath)}
                  title={detail.entry.refPath}
                >
                  {t("collabInbox.openSource")}
                </button>
              )}
            </div>
            {detailError ? (
              <div className="collab-inbox-panel__error" role="alert">
                <span className="collab-inbox-panel__error-label">{t("collabInbox.error")}</span>
                <span className="collab-inbox-panel__error-detail" title={detailError}>{detailError}</span>
              </div>
            ) : detail.full ? (
              // tl2144 r3：正文挂 data-transcript-selectable marker（与
              // transcript 各面同值 message；marker 在 transcript 外惰性，
              // 挂上是为「marker=可读子树」契约与未来逻辑栈进入协作面零二次
              // 改 DOM——r2 群聊/对话链同款口径）。
              <div className="collab-inbox-detail__body" data-transcript-selectable="message">{detail.full.body}</div>
            ) : detailLoading ? (
              <div className="collab-inbox-detail__body collab-inbox-detail__body--loading">{t("collabInbox.loading")}</div>
            ) : (
              // 向前兼容缝：绑定面无全文读口 → 预览行即展示内容（有啥展示啥，
              // 不空白）。marker 同上（此时它是唯一可读文本）。
              <div className="collab-inbox-detail__body" data-transcript-selectable="message">{detail.entry.preview}</div>
            )}
            <div className="modal__actions">
              {detailError && typeof b.ReadCollabMail === "function" && (
                <button
                  type="button"
                  className="btn btn--secondary btn--small"
                  onClick={() => void openDetail(detail.entry)}
                >
                  {t("collabInbox.retry")}
                </button>
              )}
              <button type="button" className="btn btn--primary btn--small" onClick={() => setDetail(null)}>
                {t("collabInbox.close")}
              </button>
            </div>
          </div>
        </div>,
        document.body,
      )}

      {/* 任务 856 ②：删除/清空的统一二次确认对话框。 */}
      {confirmDialog}
    </div>
  );
  return embedded ? panelTree : createPortal(panelTree, document.body);
}

/**
 * tl2121：信件列表与链视图共享虚拟化挂载器。滚动容器 = 面板根本体
 * （.collab-inbox-panel overflow:auto，tl1230 契约）；使用流式上下占位
 * 维持总滚动高度并保留卡片间 gap，避免展开链条目或动态多行正文时与邻行重叠。
 */
function CollabInboxVirtualList<T>({
  items,
  getKey,
  scrollRef,
  busy,
  renderItem,
}: {
  items: T[];
  getKey: (item: T) => string;
  scrollRef: RefObject<HTMLDivElement | null>;
  busy: boolean;
  renderItem: (item: T) => ReactNode;
}) {
  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => INBOX_ROW_ESTIMATE_PX,
    getItemKey: (index) => {
      const item = items[index];
      return item ? getKey(item) : index;
    },
    overscan: INBOX_OVERSCAN,
    initialRect: INBOX_INITIAL_RECT,
    observeElementRect: INBOX_OBSERVE_RECT,
    measureElement: INBOX_MEASURE_ELEMENT,
  });
  const virtualItems = virtualizer.getVirtualItems();
  const totalSize = virtualizer.getTotalSize();
  const paddingTop = virtualItems.length > 0 ? virtualItems[0].start : 0;
  const paddingBottom = virtualItems.length > 0
    ? Math.max(0, totalSize - virtualItems[virtualItems.length - 1].end)
    : 0;

  return (
    <div
      className="collab-inbox-panel__vrows"
      data-virtualized="true"
      data-virtual-total={items.length}
      aria-busy={busy || undefined}
    >
      {paddingTop > 0 && (
        <div className="collab-inbox-panel__vspacer" aria-hidden="true" style={{ height: paddingTop }} />
      )}
      {virtualItems.map((virtualItem) => {
        const item = items[virtualItem.index];
        if (!item) return null;
        return (
          <div
            key={getKey(item)}
            data-index={virtualItem.index}
            ref={virtualizer.measureElement}
            className="collab-inbox-panel__vrow"
          >
            {renderItem(item)}
          </div>
        );
      })}
      {paddingBottom > 0 && (
        <div className="collab-inbox-panel__vspacer" aria-hidden="true" style={{ height: paddingBottom }} />
      )}
    </div>
  );
}
