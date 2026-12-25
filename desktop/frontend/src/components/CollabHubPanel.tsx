// 任务 856 ①：协作中心容器（壳与融合）。
//
// 信件中心（task 320 CollabInboxPanel）与群聊/协作视图（task 409/802）原本
// 是侧栏工具行上两个独立图标、两个独立面板——用户核心不满即此入口割裂。
// 本组件把它们融合为一个「协作中心」入口 + 面板壳：标题栏 + 信件/聊天双
// 视图切换（segmented control）+ 关闭。
//
//   - 底层视图（信件）= 原样嵌入 CollabInboxPanel（embedded 模式，壳层头部
//     由本组件承担）；顶层视图（聊天）= CollabChatView（P1 = ChannelChatPanel
//     群聊 + 409 观察窗降级为「协作动态」次级浮层；P3 扩展对话链通道）。
//   - 视图选择持久化 localStorage `collabHub.view`（与 802 未读记账同模式），
//     重开面板恢复上次视图。
//   - 外部打开信号重定向：本模块 import 时即注册 forwardCollabInboxOpen /
//     forwardCollabGroupOpen——setCollabInboxOpen(true)（设置页副入口、派单
//     通知等既有调用方）升级为「打开 Hub 并切到信件视图」，setCollabGroupOpen
//     同理切聊天视图；调用方零改动（856 计划 ① 风险面）。
//   - 开关关 = 入口按钮不渲染（802 零痕迹策略沿用；入口挂 collabHub 实验室
//     开关，前置依赖 sessionCollab——见 experimentTiers.LAB_FEATURE_DEPS）。
//   - 任务 980 ①：外点空白 / Esc 关闭（面板家族 mousedown 外点先例；自家
//     portal 浮层排除见组件内注释）。inboxBindings 是注入接缝（测试注入信件
//     fixture；生产不传 = 走真实 bridge，行为零变化）。

import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  CollabInboxPanel,
  forwardCollabInboxOpen,
  syncCollabInboxOpen,
} from "./CollabInboxPanel";
import type { CollabInboxBindings, CollabInboxViewStateStore } from "./CollabInboxPanel";
import {
  forwardCollabGroupOpen,
  syncCollabGroupOpen,
} from "./CollabGroupPanel";
import { CollabChatView } from "./CollabChatView";
import { CollabNotificationsPanel } from "./CollabNotificationsPanel";
import { useT } from "../lib/i18n";

/** 聊天视图（P1 骨架 = 群聊 + 协作动态浮层；P3 挂对话链通道）。 */
export { CollabChatView };

/** 通知视图（tl1458：历史通知留档——数据面见 lib/notifyArchive.ts）。 */
export { CollabNotificationsPanel };

import {
  isCollabHubOpen,
  onCollabHubOpenChange,
  readStoredCollabHubView,
  setCollabHubOpen,
  writeStoredCollabHubView,
  type CollabHubView,
} from "../lib/collabHubState";
export { isCollabHubOpen, onCollabHubOpenChange, setCollabHubOpen, type CollabHubView };

const readStoredView = readStoredCollabHubView;
const writeStoredView = writeStoredCollabHubView;

// 外部信号重定向（856 计划 ①：老入口信号必须 grep 全量重定向，这里以转发缝
// 实现——调用方零改动、未挂 Hub 的独立渲染（既有测试）行为不变）。打开信号
// 带目标视图；关闭信号原样透传。
forwardCollabInboxOpen((next) => setCollabHubOpen(next, next ? "mail" : undefined));
forwardCollabGroupOpen((next) => setCollabHubOpen(next, next ? "chat" : undefined));

/** 任务 856 ①：Hub 开合同步两个子面板的模块 open（未读徽标刷新时机保持
 * 「面板开/合即刷」；子面板信号不再反向触发 forward）。 */
function publishSubPanelOpen(next: boolean): void {
  syncCollabInboxOpen(next);
  syncCollabGroupOpen(next);
}

/**
 * 面板家族外点域判定（任务 980 ①）：target 是否属于 Hub 语义域（= true 时不触发
 * 外点关闭）。提为纯函数（tl2232 R2）：jsdom 事件时序与真实浏览器不一致（React
 * 离散事件同步 flush 的时机不同），detached 目标的「鼠标点选关面板」路径在测试
 * 环境复现不出来，破坏即红必须直钉这个判定函数本体。
 */
export function collabHubTargetInsideDomain(panel: Node | null, target: EventTarget | null): boolean {
  if (!(target instanceof Node)) return true;
  if (panel?.contains(target)) return true;
  // tl2144 r3：划选工具条 .transcript-selection-action 加入排除——工具条
  // portal 到 body（DOM 上在外点语义的"外部"），但语义属划选它的面板：
  // 点工具条复制/朗读按钮若触发外点关闭，hub 连带卸载、选区丢失
  // （tl2097 同款排除先例：菜单语义属面板不计入外部）。
  // tl2232 R2：信件页 combobox 的 .collab-inbox-panel__combolist / __combooption
  // 加入排除——列表是面板内 DOM（非 portal），但鼠标点选选项的 mousedown 会在
  // React 委托监听器内 commit 并同步卸载列表，同一事件到达本处理器时目标 li 已
  // detach（contains=false）；排除项按类命中 detached 节点自身（closest 匹配
  // 自身），修前点选必关整个 Hub（用户 20261216 三截图返修件）。键盘路径不产生
  // document mousedown，不受影响。
  return target instanceof Element
    && target.closest(".modal-backdrop, .collab-chat-view__ctx, .channel-chat__menu, .transcript-selection-action, .collab-inbox-panel__combolist, .collab-inbox-panel__combooption") != null;
}

export function CollabHubPanel({ inboxBindings }: { inboxBindings?: CollabInboxBindings } = {}) {
  const t = useT();
  const [open, setOpen] = useState(isCollabHubOpen);
  const [view, setViewState] = useState<CollabHubView>(readStoredView());
  const panelRef = useRef<HTMLDivElement | null>(null);
  // tl2482 ②：协作中心挂载期的信件视图状态缓存——切到聊天/通知再切回信件
  // 时组件会卸载重挂，已懒加载的分页快照、筛选与滚动位置经此原位恢复（不
  // 重发列表请求）；协作中心关闭即随本容器销毁（重开走 tl2233 占位+刷新）。
  const [inboxViewStateStore] = useState<CollabInboxViewStateStore>(() => ({ current: null }));
  // 协作中心关闭即丢弃视图缓存（生产里 CollabHubHost 会卸载整个 Hub；这里
  // 同时清空内存，避免直接挂载形态下关闭后残留旧会话列表）。
  useEffect(() => {
    if (!open) inboxViewStateStore.current = null;
  }, [open, inboxViewStateStore]);

  useEffect(() => {
    const off = onCollabHubOpenChange((next, current) => {
      publishSubPanelOpen(next);
      setOpen(next);
      setViewState(current);
    });
    return () => { off(); };
  }, []);

  // 任务 980 ①（用户验收实测）：外点空白 / Esc 关闭面板。检测模式照用面板家
  // 族既有先例（QuestionSearchPanel 的 mousedown 外点 + Esc；AnchoredPopover
  // 的 document click 同源）。两条排除规则与「点击即关闭」的语义同等重要：
  //   ① 面板内部（含 embedded 子面板后代）不算外部；
  //   ② 本面板子树 portal 到 body 的浮层（ConfirmDialog 家族的 .modal-backdrop
  //      与对话链右键菜单 .collab-chat-view__ctx）不算外部——它们 DOM 上不在
  //      面板容器内（portal 脱离），但语义上属于面板：点确认/取消/菜单项若
  //      同时触发外点关闭，浮层会被连带卸载（确认变取消、跳转失效）。
  //      tl2097：同机制补齐群聊视图的 portal 菜单（消息右键 .channel-chat__menu
  //      与列表右键 .channel-chat__listmenu，同为 body portal 语义属面板——
  //      修前点菜单项会先触发外点把 Hub 连带关掉，菜单项永远点不中）。
  //      判定本体提为 collabHubTargetInsideDomain 纯函数（tl2232 R2，见其注释）。
  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: MouseEvent) => {
      if (collabHubTargetInsideDomain(panelRef.current, event.target)) return;
      setCollabHubOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") setCollabHubOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  const switchView = (next: CollabHubView) => {
    writeStoredView(next);
    setViewState(next);
  };

  if (!open) return null;

  return createPortal(
    <>
      {/* tl2084 A/B（来源：桌面版 UI 截图巡检报告 20261207 问题 1，方案 A+B 用户
          批准）：模态遮罩——①视觉 dim 表达「焦点在协作中心」；②遮罩盖住主区，
          底层会话不再响应点击（点击落点=遮罩=外点目标，走 980① 既有 mousedown
          外点关闭缝，等价关闭按钮，无新增关闭路径）；③关闭时随面板一并卸载，
          零残留。层级：遮罩 --z-overlay-backdrop(1300) < 面板 --z-popover(1301)
          < 自家 portal 浮层（ctx 菜单 1302 / 确认与详情弹窗 1303+），tl1768r2
          层级序不变。 */}
      <div className="collab-hub-backdrop" aria-hidden="true" />
      <div ref={panelRef} className="collab-hub-panel" role="dialog" aria-label={t("collabHub.title")}>
        {/* 壳层头部：标题 + 双视图 segmented control（demo v2 ①）+ 关闭。 */}
        <div className="collab-hub-panel__head">
          <span className="collab-hub-panel__title">{t("collabHub.title")}</span>
          <div className="collab-hub-panel__views" role="tablist" aria-label={t("collabHub.viewGroup")}>
            <button
              type="button"
              role="tab"
              aria-selected={view === "mail"}
              className={`collab-hub-panel__view${view === "mail" ? " collab-hub-panel__view--on" : ""}`}
              onClick={() => switchView("mail")}
            >
              {t("collabHub.view.mail")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={view === "chat"}
              className={`collab-hub-panel__view${view === "chat" ? " collab-hub-panel__view--on" : ""}`}
              onClick={() => switchView("chat")}
            >
              {t("collabHub.view.chat")}
            </button>
            {/* tl1458：通知视图 = 历史通知留档（四族数据面已接入，展示面照旧）。 */}
            <button
              type="button"
              role="tab"
              aria-selected={view === "notifications"}
              className={`collab-hub-panel__view${view === "notifications" ? " collab-hub-panel__view--on" : ""}`}
              onClick={() => switchView("notifications")}
            >
              {t("collabHub.view.notifications")}
            </button>
          </div>
          <button type="button" className="btn btn--small collab-hub-panel__close" onClick={() => setCollabHubOpen(false)}>
            {t("collabHub.close")}
          </button>
        </div>

        <div className="collab-hub-panel__body">
          {view === "mail"
            ? <CollabInboxPanel embedded bindings={inboxBindings} viewStateStore={inboxViewStateStore} />
            : view === "notifications"
              ? <CollabNotificationsPanel />
              : <CollabChatView />}
        </div>
      </div>
    </>,
    document.body,
  );
}
