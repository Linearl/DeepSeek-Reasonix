import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactElement } from "react";
import { createPortal } from "react-dom";
import { app, onAskBackground, onEvent, type AskBackgroundNotice } from "../lib/bridge";
import { useT } from "../lib/i18n";
import { recordNotification } from "../lib/notifyArchive";
import { isNotifyKindEnabled, subscribeNotifyDisplayPrefs } from "../lib/notifyDisplayPrefs";
import { ensureRtNoticeStack } from "../lib/rtNotice";
import {
  clearFamilyNotices,
  dismissNotice,
  dismissNoticesWhere,
  enqueueNotice,
  sweepExpiredNotices,
  useNoticeQueue,
  type NoticeEntry,
} from "../lib/noticeQueue";

// 任务991: 后台 tab 的 ask 感知 toast。面板挂在一个用户看不见的 tab 里时，
// 806/844/849 的交互信号整体失效（鼠标够不着），45s 一到 autopilot 就替答——
// 观感是「我明明在用电脑，它自己把问题答了」。这里补一个右下角限时 toast：
//   · 计时与后端 askWaitFor 同源（事件携带 waitMs，不硬编码 15s），
//     剩余 3s 起按比例渐隐，到期消失——与后端自动决策同刻；
//     tl1464（用户修正2）：展示窗口下限 10s——waitMs 低于 10s 时抬到 10s
//     （「停留3~5s→延长10s」）；高于 10s 的窗口（15s/10min）原样跟随，
//     只延长不缩短。ask 终态（prompt_answered/closed）仍权威移除——不给
//     已被自动决策的问题留「待答」假提醒。
//   · 渐隐期 hover = 「我在看」→ 恢复满亮并同步重置后端窗口（844 信号，
//     hover 预算封顶照旧）；本地计时同样按含下限的满窗口重置。
//   · 点击 = 切 tab（未打开自动打开）+ 重置后端窗口（178 re-presented 语义，
//     非停表——防「点了就走」挂死 run，读完点选项 806 才停表）；
//   · 手动关闭 = 仅移除 toast，零后端调用（关闭≠撤回决策，后端窗口继续）。
// ask 被回答/关闭（含后端自动决策）时 toast 一并消失——prompt_answered /
// prompt_closed 事件是权威的终态信号，countdown 只是它的乐观镜像。
// tl1464：渲染面迁入右下角统一堆叠（#rt-notice-stack，任务 910 骨架），
// data-kind="action" 与 C 类诊断告警区分；.ask-bg-toast-container 容器退役。
// tl2274：队列本体迁统一通知队列 store（lib/noticeQueue，id 键去重/TTL sweep/
// max 同屏与三面板共用）；本组件只保留 UI 外壳（DOM 零改动）与家族副作用
// （切 tab / 844 / 178），消亡三路（关闭/超时/点击）同一 removal 收口。

/** ask-bg 条目的家族私有数据（tl2274：key→entry.id、deadlineAt→entry.expiresAt）。 */
export interface AskBackgroundToastItem {
  tabId: string;
  askId: string;
  waitMs: number;
  summary: string;
}

const FADE_MS = 3000;
const TICK_MS = 200;

/** tl1464：后台 ask toast 展示窗口下限（用户修正2：3~5s → 10s）。 */
export const ASK_BG_TOAST_MIN_MS = 10_000;

/** 测试缝：harness 用小窗口行为实证「跟随 waitMs / 下限抬升」双语义后复位。 */
let minDisplayMsForTest: number | null = null;

/** 测试缝：临时改写下限（null = 复位为 ASK_BG_TOAST_MIN_MS）。 */
export function setAskBgToastMinMsForTest(ms: number | null): void {
  minDisplayMsForTest = ms;
}

/**
 * 展示窗口的唯一起点：waitMs>0 时取 max(waitMs, 下限)（只延长不缩短），
 * attended ask（waitMs=0）无自动到期。到达与 hover 重置共用，保证两处
 * 语义永不漂移。
 */
export function askBgDeadlineAt(nowMs: number, waitMs: number): number | null {
  if (waitMs <= 0) return null;
  const min = minDisplayMsForTest ?? ASK_BG_TOAST_MIN_MS;
  return nowMs + Math.max(waitMs, min);
}

/** 统一队列条目 id：ask 维度去重键（同 tab 同 ask 双发只占一条）。 */
function askNoticeId(tabId: string, askId: string): string {
  return `ask-bg:${tabId}::${askId}`;
}

export function AskBackgroundToasts({ activeTabId, onSwitchTab }: {
  activeTabId?: string;
  onSwitchTab: (tabId: string) => void;
}): ReactElement | null {
  const t = useT();
  // tl2274：队列=统一 store 的 ask-bg 族（id 键去重/TTL sweep/max 同屏收口在彼处）。
  const { notices } = useNoticeQueue<AskBackgroundToastItem>("ask-bg");
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());
  // tl1464：右下统一堆叠容器（任务 910 骨架），挂载时取/建一次。
  const [stackEl, setStackEl] = useState<HTMLElement | null>(null);
  const hoveredIdRef = useRef<string | null>(null);
  hoveredIdRef.current = hoveredId;

  useEffect(() => {
    setStackEl(ensureRtNoticeStack());
  }, []);

  // tl2274：卸载清场——活族条目是本面板的展示态，无展示面即无活条目
  // （task991 fresh() 的卸载清场契约；StrictMode 挂载双跑时队列为空，清场无感）。
  useEffect(() => () => clearFamilyNotices("ask-bg"), []);

  // 渐隐 + 到期 tick（tl2274：同一 interval 既驱动剩余时间→透明度的渲染，也
  // 驱动 store 的 TTL sweep 收口——节拍/lifecycle 与旧组件的 200ms tick 完全
  // 对齐，到期感知精度不变）。
  const hasTtl = useMemo(() => notices.some((entry) => entry.expiresAt !== null), [notices]);
  useEffect(() => {
    if (!hasTtl) return;
    const timer = setInterval(() => {
      setNow(Date.now());
      sweepExpiredNotices();
    }, TICK_MS);
    return () => clearInterval(timer);
  }, [hasTtl]);

  // 后端通知到达：统一队列同 id 刷新（重发沉底=旧 filter+push 语义）。
  // tl1464：A 类开关关闭时只跳过展示态的堆叠（留档在上面照写——留档≠展示）；
  // 渲染处的实时闸门负责「开着时弹出的 toast 在关闭后立即隐藏」。
  useEffect(() => {
    return onAskBackground((notice: AskBackgroundNotice) => {
      if (!notice?.tabId || !notice?.askId) return;
      const waitMs = Number(notice.waitMs) || 0;
      // tl1458：后台 ask 落通知留档（warn 档——需要用户处置的挂起问题）。
      // 留档≠拦截：下方 toast 通路原样（计时/hover/点击语义零变化）。
      recordNotification({
        level: "warn",
        source: "ask-bg",
        text: String(notice.summary ?? "") || t("ask.bgToast"),
        detail: `tab ${notice.tabId} · ask ${notice.askId}`,
      });
      if (!isNotifyKindEnabled("actionFeedback")) return;
      enqueueNotice<AskBackgroundToastItem>({
        id: askNoticeId(notice.tabId, notice.askId),
        family: "ask-bg",
        text: String(notice.summary ?? "") || t("ask.bgToast"),
        level: "warn",
        // tl1464：展示窗口 = max(waitMs, 10s 下限)（用户修正2，只延长不缩短）。
        expiresAt: askBgDeadlineAt(Date.now(), waitMs),
        payload: {
          tabId: notice.tabId,
          askId: notice.askId,
          waitMs,
          summary: String(notice.summary ?? ""),
        },
      }, { moveToEnd: true });
    });
  }, []);

  // 终态信号：ask 被回答/关闭（含后端 806 自动决策、109 拒答、取消）时
  // toast 必须一并消失——countdown 与后端同源，但 hover 重置后两者可能短暂
  // 错位，prompt_* 事件是唯一权威的收尾。
  useEffect(() => {
    return onEvent((e) => {
      if (e.kind !== "prompt_answered" && e.kind !== "prompt_closed") return;
      const askId = e.itemId ?? (e.ask as { id?: string } | undefined)?.id;
      if (!askId) return;
      dismissNoticesWhere("ask-bg", (entry) => (entry.payload as AskBackgroundToastItem).askId === askId);
    });
  }, []);

  // 用户自己切到了该 tab：toast 完成使命，静默退场。
  useEffect(() => {
    if (!activeTabId) return;
    dismissNoticesWhere("ask-bg", (entry) => (entry.payload as AskBackgroundToastItem).tabId === activeTabId);
  }, [activeTabId]);

  // hover = 「我在看」：恢复满亮 + 本地计时重置为满窗口（tl1464 起同样含 10s
  // 下限，与到达口径同源）+ 同步重置后端窗口（844 activity 信号，重置而非停
  // 表；预算封顶在后端）。
  const handleHover = useCallback((entry: NoticeEntry<AskBackgroundToastItem>) => {
    setHoveredId((current) => (current === entry.id ? current : entry.id));
    if (entry.payload.waitMs > 0) {
      enqueueNotice<AskBackgroundToastItem>({
        id: entry.id,
        family: "ask-bg",
        text: entry.text,
        level: "warn",
        expiresAt: askBgDeadlineAt(Date.now(), entry.payload.waitMs),
        payload: entry.payload,
      });
      try {
        app.NotifyAskActivityForTab(entry.payload.tabId, entry.payload.askId).catch(() => {});
      } catch {
        // best effort
      }
    }
  }, []);

  const handleMouseLeave = useCallback((entry: NoticeEntry<AskBackgroundToastItem>) => {
    setHoveredId((current) => (current === entry.id ? null : current));
  }, []);

  // 点击 = 切 tab + 重置后端窗口（178 re-presented：fresh window + fresh budget，
  // 非停表）+ 移除 toast（tl2274：移除走统一队列 dismiss 收口）。
  const handleClick = useCallback((entry: NoticeEntry<AskBackgroundToastItem>) => {
    dismissNotice(entry.id);
    try {
      app.NotifyAskReattachForTab(entry.payload.tabId, entry.payload.askId).catch(() => {});
    } catch {
      // best effort
    }
    onSwitchTab(entry.payload.tabId);
  }, [onSwitchTab]);

  // 手动关闭：仅移除，零后端调用（关闭≠撤回决策）。
  const handleClose = useCallback((entry: NoticeEntry<AskBackgroundToastItem>) => {
    dismissNotice(entry.id);
  }, []);

  const fades = useMemo(() => notices.map((entry) => {
    if (entry.expiresAt === null) return { entry, opacity: 1 };
    const remaining = entry.expiresAt - now;
    if (hoveredId === entry.id) return { entry, opacity: 1 };
    return { entry, opacity: Math.max(0, Math.min(1, remaining / FADE_MS)) };
  }), [notices, now, hoveredId]);

  // tl1464：迁入右下统一堆叠（#rt-notice-stack）。每条自带 role="status" 保留
  // 原容器 aria-live=polite 的播报语义；data-kind="action" 与 C 类区分。
  // A 类开关实时闸门（useSyncExternalStore 订阅）：关闭 = 不展示，留档照写。
  const actionFeedbackOn = useSyncExternalStore(subscribeNotifyDisplayPrefs, () =>
    isNotifyKindEnabled("actionFeedback"),
  );
  if (fades.length === 0 || !stackEl || !actionFeedbackOn) return null;
  return createPortal(
    fades.map(({ entry, opacity }) => (
      <div
        key={entry.id}
        className="ask-bg-toast"
        data-kind="action"
        role="status"
        style={{ opacity }}
        onClick={() => handleClick(entry)}
        onMouseEnter={() => handleHover(entry)}
        onMouseLeave={() => handleMouseLeave(entry)}
      >
        <span className="ask-bg-toast__icon">⚠</span>
        <div className="ask-bg-toast__body">
          <div className="ask-bg-toast__title">{t("ask.bgToast")}</div>
          {entry.payload.summary && <div className="ask-bg-toast__summary">{entry.payload.summary}</div>}
        </div>
        <button
          type="button"
          className="ask-bg-toast__close"
          aria-label={t("common.close")}
          title={t("common.close")}
          onClick={(event) => {
            event.stopPropagation();
            handleClose(entry);
          }}
        >
          ✕
        </button>
      </div>
    )),
    stackEl,
  );
}
