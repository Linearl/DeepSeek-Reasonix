// 任务 856 ①③：协作中心聊天视图。
//
// 通道两类（demo v2 ④，v2 返工口径）：「对话链（单聊）」= 会话↔会话协作消
// 息流（两端均为会话身份；数据源=信件留档按参与者对聚合的 ListCollabDirectChains
// 读口；只读回放——回复请直接打开对应对话或走派单，不经协作中心）与「群聊」
// = ChannelChatPanel 原样（802 复用面零回退）。
//
// ⑦ 消息右键跳转（v2 返工新增，纯前端）：对话链消息与群聊消息右键 →「打开
// 发信方会话 / 打开收信方会话」两项——经 openSessionFromCollabHub 模块信号，
// App.tsx 注册后调用既有「打开会话」导航；打开失败 toast（App 侧责任）。
//
// 用户 1138：文本截断处（链名/预览/群名）一律挂 title hover 提示。
//
// tl1439 修②：打开即恢复「上次打开」——通道 tab（collabChat.lastTab）、对话
// 链（collabChat.lastDirectsPair）、群聊（collabChat.lastGroupsChannel）三键
// 按 scope 各自记忆（lib/collabChatMemory.ts）；恢复前先对照列表校验，目标已
// 删除/归档/解散即丢弃记忆回落默认视图。显式回到列表（链 tab 重击/群返回键/
// 退群/解散）即清对应记忆。
//
// 409 观察窗（sessions 视图）按计划降级为本视图的辅助入口——「协作动态」
// 次级按钮弹出 CollabGroupPanel（embedded + sessionsOnly 形态）。刷新机制
// 零新增：各半边自管轮询与退避。

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ChevronDown, Search } from "lucide-react";
import { app as appBridge } from "../lib/bridge";
import type { CollabDirectChainPairView, CollabDirectChainReadView } from "../lib/bridge";
import { rememberCollabContactNames, collabTitleFor } from "../lib/collabContactNames";
import { ChannelChatPanel, HUMAN_LOCAL } from "./ChannelChatPanel";
import {
  ChatJumpBottomButton,
  ChatMessageSearchBar,
  scrollStreamToMessage,
  useChatStreamScroll,
  type ChatSearchItem,
} from "./ChannelStreamTools";
import { CollabGroupPanel } from "./CollabGroupPanel";
// tl2144: 对话链回放气泡复制钮——与群聊行 meta 尾同款 CopyButton 形态。
import { CopyButton } from "./CopyButton";
import { getLocale, useT } from "../lib/i18n";
// tl2147：回放气泡全文 + tl2125 通用折叠——折叠判定只走 messageFold 单一真
// 相源（通用底门 14 估算行常开 + 705 autoFold 8 行提前，与 im-source 卡双门
// 同构），不造第二套估算。
import {
  COLLAB_MSG_FOLD_LINE_THRESHOLD,
  USER_MSG_FOLD_LINE_THRESHOLD,
  estimateUserMessageLines,
  firstDisplayLine,
  shouldFoldLongMessage,
} from "../lib/messageFold";
import { useCollabDisplayStore } from "../store/collabDisplay";
// 任务1012：回放视图时间戳补日期——与消息气泡同一三档契约（lib/messageTimestamp.ts）。
import { formatMessageTimestamp, formatTimestampMs } from "../lib/messageTimestamp";
// tl1439 修②：「上次打开」记忆（tab/对话链/群聊三键，读侧恢复均先校验列表）。
import {
  readCollabChatTab,
  writeCollabChatTab,
  readCollabChatLastPairId,
  writeCollabChatLastPairId,
  readCollabChatLastChannelId,
} from "../lib/collabChatMemory";

export { onCollabChatOpenSession, openSessionFromCollabHub } from "../lib/collabHubState";
import { openSessionFromCollabHub } from "../lib/collabHubState";

type ChatChannelTab = "directs" | "groups";

// tl2147：对话链回放气泡 = 全文正文 + tl2125 通用折叠。折叠判定只走
// messageFold 单一真相源（14 估算行通用底门常开 + 705 autoFold 8 行提前，
// 与 im-source 卡双门同构）；摘要条轨=首行+展开钮（内容离 DOM）。搜索命中
// 高亮（forceExpanded）即自动展开——命中落在折叠体内时不能只露摘要条。
// 旧 backend 无 body → 上层回落 preview（读路径两形态兼容），本件只收全文。
function CollabDirectBubble({ text, jumpHint, forceExpanded }: { text: string; jumpHint: string; forceExpanded: boolean }) {
  const t = useT();
  const autoFold = useCollabDisplayStore((state) => state.autoFold);
  const [manualExpanded, setManualExpanded] = useState(false);
  const foldCandidate =
    shouldFoldLongMessage(text, USER_MSG_FOLD_LINE_THRESHOLD) ||
    (autoFold && estimateUserMessageLines(text) >= COLLAB_MSG_FOLD_LINE_THRESHOLD);
  const expanded = manualExpanded || forceExpanded;
  const foldActive = foldCandidate && !expanded;
  if (foldActive) {
    return (
      // tl2144 r2：折叠态摘要条同样挂划选 marker——摘要条是真实可读文本
      // （首行 preview），与「折叠态内容离 DOM 才零 marker」的 host/压缩卡
      // 先例不同；展开钮在 marker 子树内同 notice-line__text 含折叠 details
      // 先例（collab 面无 retention，marker 纯契约无行为副作用）。
      <div className="collab-chat-view__bubble collab-chat-view__bubble--folded" title={jumpHint} data-transcript-selectable="message">
        <span className="collab-chat-view__bubbleline">{firstDisplayLine(text)}</span>
        <button
          type="button"
          className="collab-chat-view__bubbletoggle"
          aria-expanded={false}
          onClick={() => setManualExpanded(true)}
        >
          <ChevronDown size={13} aria-hidden="true" />
          {t("msg.collabFoldExpand")}
        </button>
      </div>
    );
  }
  return (
    // tl2144 r2：展开态气泡挂划选 marker（与 MESSAGE_SELECTION_SELECTOR 的
    // .collab-chat-view__bubble 根类契约同一容器，marker 不改选择器形状）。
    <div className="collab-chat-view__bubble" title={jumpHint} data-transcript-selectable="message">
      {text}
      {foldCandidate && (
        <button
          type="button"
          className="collab-chat-view__bubbletoggle"
          aria-expanded={true}
          data-expanded="true"
          onClick={() => setManualExpanded(false)}
        >
          <ChevronDown size={13} aria-hidden="true" />
          {t("msg.collabFoldCollapse")}
        </button>
      )}
    </div>
  );
}

export function CollabChatView() {
  const t = useT();
  // tl1439 修②：通道 tab 恢复上次停留处（无记录/损坏值回落群聊=现状默认）。
  const [tab, setTab] = useState<ChatChannelTab>(() => readCollabChatTab());
  // 409 观察窗降级形态：次级按钮弹出，关即卸载。
  const [activityOpen, setActivityOpen] = useState(false);

  // ── 对话链（单聊）通道状态 ──
  const [pairs, setPairs] = useState<CollabDirectChainPairView[] | null>(null);
  const [pairsError, setPairsError] = useState<string | null>(null);
  const [openPairId, setOpenPairId] = useState<string | null>(null);
  const [replay, setReplay] = useState<CollabDirectChainReadView | null>(null);
  const [replayError, setReplayError] = useState<string | null>(null);
  // ⑦ 右键菜单状态（对话链回放内；群聊菜单在 ChannelChatPanel 内自管）。
  const [msgMenu, setMsgMenu] = useState<{ x: number; y: number; from: string; to: string } | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);

  // 通讯录：对话链名渲染走共享缓存（collabTitleFor；会话名查不到降级截短 id，
  // 绝不渲染空白——320 同款口径）。此处拉一次目录喂缓存；右键跳转的可达性
  // 与导航由 App 侧注册的信号处理（既有「打开会话」路由自会校验）。
  useEffect(() => {
    let alive = true;
    appBridge.ListAddressableSessions()
      .then((rows) => { if (alive) rememberCollabContactNames(rows); })
      .catch(() => { /* 缓存为空 = 名字降级截短 id，不阻塞链列表 */ });
    return () => { alive = false; };
  }, []);

  const refreshPairs = useCallback(async () => {
    setPairsError(null);
    try {
      const snap = await appBridge.ListCollabDirectChains(100);
      setPairs(Array.isArray(snap?.pairs) ? snap.pairs : []);
    } catch (err) {
      setPairsError(String(err));
    }
  }, []);

  // 切到对话链通道即拉列表；群聊态不拉（零成本）。
  useEffect(() => {
    if (tab === "directs") void refreshPairs();
  }, [tab, refreshPairs]);

  // tl1439 修②：「上次打开的对话链」恢复——列表就绪后校验记忆 pairId 仍在
  // 列表里才恢复；已被删除/归档 → 丢弃记忆、回落占位视图（验收③：不报错不
  // 空白）。只消费一次（重试/重拉不重复代开，用户后续手开不覆写判定）。
  const lastPairRestoreRef = useRef<string | null | undefined>(undefined);
  useEffect(() => {
    if (!pairs || lastPairRestoreRef.current !== undefined) return;
    lastPairRestoreRef.current = null;
    const stored = readCollabChatLastPairId();
    if (!stored) return;
    if (pairs.some((p) => p.pairId === stored)) setOpenPairId(stored);
  }, [pairs]);

  // 打开一条链：拉双向回放。
  useEffect(() => {
    if (!openPairId) {
      setReplay(null);
      return;
    }
    let alive = true;
    setReplayError(null);
    appBridge.ReadCollabDirectChain(openPairId, 200)
      .then((view) => { if (alive) setReplay(view); })
      .catch((err) => { if (alive) { setReplay(null); setReplayError(String(err)); } });
    return () => { alive = false; };
  }, [openPairId]);

  const displayName = useCallback((contactId: string): string => collabTitleFor(contactId), []);

  // tl2109：单聊（对话链）消息流跳到底部 + 面板内关键字搜索（与群聊同用 ChannelStreamTools）。
  const directStreamRef = useRef<HTMLDivElement | null>(null);
  const [directSearchOpen, setDirectSearchOpen] = useState(false);
  const [directSearchQuery, setDirectSearchQuery] = useState("");
  const [highlightedDirectMsgId, setHighlightedDirectMsgId] = useState<string | null>(null);
  const directHighlightTimerRef = useRef<number | null>(null);
  const {
    showJumpBottom: showDirectJumpBottom,
    onStreamScroll: onDirectStreamScroll,
    jumpToBottom: jumpDirectToBottom,
  } = useChatStreamScroll(directStreamRef, {
    resetKey: openPairId,
    messageCount: replay?.entries?.length ?? 0,
  });

  useEffect(() => {
    setDirectSearchOpen(false);
    setDirectSearchQuery("");
    setHighlightedDirectMsgId(null);
    if (directHighlightTimerRef.current !== null) {
      window.clearTimeout(directHighlightTimerRef.current);
      directHighlightTimerRef.current = null;
    }
  }, [openPairId]);

  useEffect(() => () => {
    if (directHighlightTimerRef.current !== null) {
      window.clearTimeout(directHighlightTimerRef.current);
      directHighlightTimerRef.current = null;
    }
  }, []);

  const directSearchItems = useMemo<ChatSearchItem[]>(() => {
    const entries = replay?.entries ?? [];
    // tl2147：搜索索引吃全量回放文本（全文 body；旧 backend 无 body 回落
    // preview）——此前只吃 preview=只能命中首行前 160 rune。
    return entries.map((e) => ({
      id: e.id,
      senderLabel: displayName(e.from),
      text: e.body || e.preview,
      at: e.at,
    }));
  }, [replay?.entries, displayName]);

  const handleSelectDirectSearchMessage = useCallback((messageId: string) => {
    setHighlightedDirectMsgId(messageId);
    scrollStreamToMessage(directStreamRef.current, messageId);
    onDirectStreamScroll();
    if (directHighlightTimerRef.current !== null) {
      window.clearTimeout(directHighlightTimerRef.current);
    }
    directHighlightTimerRef.current = window.setTimeout(() => {
      setHighlightedDirectMsgId((cur) => (cur === messageId ? null : cur));
      directHighlightTimerRef.current = null;
    }, 2600);
  }, [onDirectStreamScroll]);

  const jumpTo = useCallback((contactId: string) => {
    if (contactId === HUMAN_LOCAL) {
      // human 端点不经协作中心（v2 口径）：对话链内按聚合口径不会出现，此处兜底。
      return;
    }
    openSessionFromCollabHub(contactId);
    setMsgMenu(null);
  }, []);

  const openPair = pairs?.find((p) => p.pairId === openPairId) ?? null;
  const pairTitle = (p: CollabDirectChainPairView) => `${displayName(p.a)} ↔ ${displayName(p.b)}`;

  // tl1369 同类收口：协作动态浮层点外部关闭（此前只有头部关闭钮；浮层家族
  // 点外关闭一次收口，与 Hub 980/邀请框 1242/详情抽屉 tl1369 行为一致）。
  // house 形态：mousedown+click 双通道、捕获阶段、closest 守卫。豁免三处：
  //   ① 浮层自身（内嵌的协作动态内容点击不误关）；
  //   ② tools 行触发 toggle（.collab-chat-view__activitybtn，本件起常挂基类）
  //      ——不豁免则 mousedown 先关、click 的 toggle 再开，按钮关不掉浮层；
  //   ③ 对话链右键菜单 .collab-chat-view__ctx（980 同款排除：portal 到 body
  //      但语义属本视图，菜单点击不计入外部）。
  useEffect(() => {
    if (!activityOpen) return;
    const isOutside = (event: MouseEvent) => {
      const target = event.target as Element | null;
      return !target?.closest(".collab-chat-view__activity, .collab-chat-view__activitybtn, .collab-chat-view__ctx");
    };
    const onDocMouseDown = (event: MouseEvent) => {
      if (isOutside(event)) setActivityOpen(false);
    };
    const onDocClick = (event: MouseEvent) => {
      if (isOutside(event)) setActivityOpen(false);
    };
    document.addEventListener("mousedown", onDocMouseDown, true);
    document.addEventListener("click", onDocClick, true);
    return () => {
      document.removeEventListener("mousedown", onDocMouseDown, true);
      document.removeEventListener("click", onDocClick, true);
    };
  }, [activityOpen]);

  // ⑦ Esc/点击外部关闭右键菜单。
  useEffect(() => {
    if (!msgMenu) return;
    const close = () => setMsgMenu(null);
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    document.addEventListener("click", close);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("click", close);
      document.removeEventListener("keydown", onKey);
    };
  }, [msgMenu]);

  return (
    <div className="collab-chat-view">
      <div className="collab-chat-view__tools">
        {/* 通道切换（demo v2 左栏工具行）：对话链（单聊）/ 群聊。 */}
        <div className="collab-chat-view__tabs" role="tablist" aria-label={t("collabHub.channelGroup")}>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "directs"}
            className={`collab-chat-view__tab${tab === "directs" ? " collab-chat-view__tab--on" : ""}`}
            onClick={() => {
              // tl1439 修②：回链列表 = 显式关闭打开中的链，记忆同步清（重开
              // 不再代开）；tab 停留处照落。
              setTab("directs");
              setOpenPairId(null);
              writeCollabChatTab("directs");
              writeCollabChatLastPairId(null);
            }}
          >
            {t("collabHub.channel.directs")}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "groups"}
            className={`collab-chat-view__tab${tab === "groups" ? " collab-chat-view__tab--on" : ""}`}
            onClick={() => { setTab("groups"); writeCollabChatTab("groups"); }}
          >
            {t("collabHub.channel.groups")}
          </button>
        </div>
        <span className="collab-chat-view__spacer" aria-hidden="true" />
        <button
          type="button"
          className={`btn btn--small collab-chat-view__activitybtn${activityOpen ? " collab-chat-view__activitybtn--on" : ""}`}
          aria-expanded={activityOpen}
          onClick={() => setActivityOpen((v) => !v)}
        >
          {t("collabHub.activity")}
        </button>
      </div>

      <div className="collab-chat-view__body">
        {tab === "groups" ? (
          <ChannelChatPanel
            onOpenSession={jumpTo}
            onViewDirectChains={() => { setTab("directs"); setOpenPairId(null); writeCollabChatLastPairId(null); }}
            // tl1439 修②：注入「上次打开的群」初值（挂载后列表校验再恢复；
            // 每次渲染现读存储——切 tab 重挂也能拿到最新记忆）。
            initialOpenChannelId={readCollabChatLastChannelId()}
          />
        ) : (
          <>
            {/* 左列表：对话链（单聊）段——会话↔会话协作消息流，只读回放。 */}
            <div className="collab-chat-view__dirlist">
              <div className="collab-chat-view__sect">{t("collabHub.directs.sect")}</div>
              {pairsError && (
                <div className="collab-chat-view__direrror" role="alert">
                  <span>{t("collabGroup.error.stale")}</span>
                  <button type="button" className="btn btn--secondary btn--small" onClick={() => void refreshPairs()}>
                    {t("collabGroup.retry")}
                  </button>
                </div>
              )}
              {(pairs?.length ?? 0) === 0 && !pairsError && (
                <div className="collab-chat-view__dirempty">{t("collabHub.directs.empty")}</div>
              )}
              {(pairs ?? []).map((p) => (
                <button
                  key={p.pairId}
                  type="button"
                  className={`collab-chat-view__diritem${openPairId === p.pairId ? " collab-chat-view__diritem--on" : ""}`}
                  onClick={() => { setOpenPairId(p.pairId); writeCollabChatLastPairId(p.pairId); }}
                >
                  {/* 用户 1138：链名截断时 hover 提示完整链名。 */}
                  <span className="collab-chat-view__dirname" title={pairTitle(p)}>
                    {pairTitle(p)}
                  </span>
                  <span className="collab-chat-view__dirmeta">
                    <span className="collab-chat-view__dirpreview" title={p.preview || undefined}>{p.preview}</span>
                    <span className="collab-chat-view__dircount">{t("collabInbox.rounds", { n: p.count })}</span>
                  </span>
                </button>
              ))}
            </div>

            {/* 右侧：只读回放（无输入框）。 */}
            <div className="collab-chat-view__replay">
              {!openPair ? (
                <div className="collab-chat-view__placeholder">
                  {t("collabHub.directs.placeholder")}
                  <span className="collab-chat-view__placeholderhint">{t("collabHub.directs.hint")}</span>
                </div>
              ) : (
                <>
                  <div className="collab-chat-view__replayhead">
                    {/* 用户 1138：链名 hover 提示。 */}
                    <span className="collab-chat-view__replaytitle" title={pairTitle(openPair)}>
                      {t("collabHub.directs.replayTitle", { pair: pairTitle(openPair) })}
                    </span>
                    <span className="collab-chat-view__replaysub">{t("collabHub.directs.replaySub")}</span>
                    <button
                      type="button"
                      className={`btn btn--small collab-chat-view__searchtoggle${directSearchOpen ? " collab-chat-view__searchtoggle--on" : ""}`}
                      aria-expanded={directSearchOpen}
                      aria-label={t("collabChat.search.toggle")}
                      title={t("collabChat.search.toggle")}
                      onClick={() => {
                        setDirectSearchOpen((v) => {
                          if (v) setDirectSearchQuery("");
                          return !v;
                        });
                      }}
                    >
                      <Search size={13} aria-hidden="true" />
                      {t("collabChat.search.toggle")}
                    </button>
                  </div>
                  {directSearchOpen && (
                    <ChatMessageSearchBar
                      items={directSearchItems}
                      query={directSearchQuery}
                      onQueryChange={setDirectSearchQuery}
                      onSelectMessage={handleSelectDirectSearchMessage}
                      onClose={() => {
                        setDirectSearchOpen(false);
                        setDirectSearchQuery("");
                      }}
                    />
                  )}
                  <div className="collab-stream-wrap">
                    <div className="collab-chat-view__stream" ref={directStreamRef} onScroll={onDirectStreamScroll}>
                      {replayError && (
                        <div className="collab-chat-view__direrror" role="alert">
                          <span>{replayError}</span>
                          <button type="button" className="btn btn--secondary btn--small" onClick={() => setOpenPairId((id) => id)}>
                            {t("collabGroup.retry")}
                          </button>
                        </div>
                      )}
                      {!replayError && (replay?.entries?.length ?? 0) === 0 && (
                        <div className="collab-chat-view__dirempty">{t("collabHub.directs.emptyStream")}</div>
                      )}
                      {(replay?.entries ?? []).map((e) => {
                        const onRight = e.from === openPair.b;
                        const other = onRight ? openPair.a : openPair.b;
                        const isHighlighted = Boolean(highlightedDirectMsgId && highlightedDirectMsgId === e.id);
                        return (
                          <div
                            key={e.id}
                            data-message-id={e.id}
                            // tl2144 r2：划选 marker 行身份（协作中心行结构扫描根
                            // 契约，群聊行同款；值=entry id 与 data-message-id
                            // 同源单一真相）。
                            data-transcript-row-key={e.id}
                            data-search-highlighted={isHighlighted ? "true" : undefined}
                            className={`collab-chat-view__msg${onRight ? " collab-chat-view__msg--right" : ""}${isHighlighted ? " collab-chat-view__msg--highlighted" : ""}`}
                            // ⑦ 右键跳转：消息携带收发双方（data-* 供菜单与测试）。
                            data-from={e.from}
                            data-to={e.to}
                            onContextMenu={(event) => {
                              event.preventDefault();
                              setMsgMenu({ x: event.clientX, y: event.clientY, from: e.from, to: e.to });
                            }}
                          >
                            <div className="collab-chat-view__msgmeta">
                              <span className="collab-chat-view__msgfrom" title={e.from}>{displayName(e.from)}</span>
                              <span className="collab-chat-view__typebadge">{t("collabGroup.chat.typeSession")}</span>
                              <span className="collab-chat-view__msgtime" title={formatTimestampMs(e.at)}>{formatMessageTimestamp(new Date(e.at), new Date(), getLocale())}</span>
                              {/* tl2144 滚合随件（tl2147 指针升级）：复制钮挂消息 meta
                                  尾；payload=e.body||e.preview——wire DirectChainEntry
                                  已带全文 Body（tl2147），旧 backend 无 body 回落
                                  preview 两形态兼容，读口契约同 tl2147。 */}
                              <CopyButton text={e.body || e.preview} label={t("msg.copy")} showInlineLabel={false} className="collab-chat-view__copy" />
                            </div>
                            {/* tl2147×tl2144 并集解：气泡=CollabDirectBubble（tl2147 全文
                                body+折叠；根类 .collab-chat-view__bubble 保留——tl2144 划选
                                工具条 MESSAGE_SELECTION_SELECTOR 契约不破）；本容器在
                                transcript 外，无 retention marker 需求（原生选区不被清）。 */}
                            <CollabDirectBubble
                              text={e.body || e.preview}
                              jumpHint={t("collabHub.directs.jumpHint")}
                              forceExpanded={isHighlighted}
                            />
                            <span className="collab-chat-view__msgpeer">→ {displayName(other)}</span>
                          </div>
                        );
                      })}
                    </div>
                    <ChatJumpBottomButton visible={showDirectJumpBottom} onClick={jumpDirectToBottom} />
                  </div>
                  <div className="collab-chat-view__readonly">
                    {t("collabHub.directs.readonly")} <b>{t("collabHub.directs.readonlyHint")}</b> {t("collabHub.directs.jumpTip")}
                  </div>
                </>
              )}
            </div>
          </>
        )}
      </div>

      {activityOpen && (
        <div className="collab-chat-view__activity" role="region" aria-label={t("collabGroup.title")}>
          <div className="collab-chat-view__activityhead">
            <span className="collab-chat-view__activitytitle">{t("collabHub.activity")}</span>
            <button type="button" className="btn btn--small" onClick={() => setActivityOpen(false)}>
              {t("collabHub.closeActivity")}
            </button>
          </div>
          <CollabGroupPanel embedded sessionsOnly />
        </div>
      )}

      {/* ⑦ 对话链消息右键菜单：两项跳转（demo v2 返工口径）。 */}
      {msgMenu && createPortal(
        <div className="collab-chat-view__ctx" style={{ left: msgMenu.x, top: msgMenu.y }} role="menu" ref={menuRef}>
          <div className="collab-chat-view__ctxhead">
            {t("collabHub.directs.ctxHead", { pair: `${displayName(msgMenu.from)} ↔ ${displayName(msgMenu.to)}` })}
          </div>
          <button type="button" role="menuitem" onClick={() => jumpTo(msgMenu.from)}>
            {t("collabHub.directs.ctxSender", { name: displayName(msgMenu.from) })}
          </button>
          <button type="button" role="menuitem" onClick={() => jumpTo(msgMenu.to)}>
            {t("collabHub.directs.ctxRecipient", { name: displayName(msgMenu.to) })}
          </button>
        </div>,
        document.body,
      )}
    </div>
  );
}
