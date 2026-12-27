// tl1441 ①：群聊消息流渲染共用件（ChannelChatPanel / ChannelWorkspacePanel
// 同用，单一实现杜绝双写）。
//
// 渲染契约与原 ChannelChatPanel 内联实现逐行同价（802/856/tl1406 口径不变）：
//   - 钉钉式标注：回执（delivered）不显示、已读（read）显示，且只出现在
//     自己的消息上；失败行是诚实错误仍显示；
//   - 撤回墓碑（349 Cancel 语义）；空流诚实空态；
//   - 气泡内 @名字 渲染为「查看对话链」快捷入口（onMentionClick 注入；
//     tab 工作区没有对话链通道时传 undefined = 纯文本渲染）；
//   - tl1564 派活卡：tl1406 确定性定向投递的消息以任务分配卡呈现
//     （谁→谁 + 任务摘要），判定依据见组件内 dispatchRecipientsOf 注释。
// 右键菜单本体留在宿主（portal + veil 的挂载点与视图相关）。
//
// tl1565（G1 渲染统一）：附件引用解析与卡片渲染收口到 attachmentDisplay +
// MessageAttachments（与会话内同一套真相源）。此前本组件自写 attachmentRefsOf
// 正则（只认图片扩展名+.reasonix/attachments/ 相对形态）——非图片文件与
// 绝对路径引用退化成纯文本；现在 parseAttachmentRefsForDisplay 拆出的
// DisplayAttachment 直接喂 MessageAttachments，跨会话绝对路径的读侧分流
// （isChannelAttachmentRef → ChannelAttachmentDataURL 包含边界）由
// MessageAttachments.loadPreview 原样承载，本组件零附件逻辑。
//
// tl2035：长文本粘贴块默认折叠——对齐跨会话消息的既有折叠原则（任务 705/811：
// 超阈值默认折叠为摘要行，点击展开/收起，重挂/重启后按同一确定性判定回到
// 默认折叠）。判定与估算器复用 lib/messageFold 单源（COLLAB_MSG_FOLD_LINE_
// THRESHOLD + estimateUserMessageLines + firstDisplayLine，与跨会话卡同一
// 阈值 8 估算行、CJK 双权）；摘要行 UI 形态抄 im-source-card__fold 族（首行
// preview + 行数/字符数徽标 + 展开钮）。折叠纯显示层：消息体存储与引用结构
// 不动（tl2035 non-goals），展开态 renderBody 全量照旧（@提及/附件一并可见）。

import { lazy, Suspense, useState, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { ChevronDown } from "lucide-react";
// tl2144: 群聊气泡复制钮——与跨会话卡（im-source-card__copy）同款 CopyButton
// 同款图标钮形态（showInlineLabel=false）。
import { CopyButton } from "./CopyButton";
import type { CollabChannelMemberView, CollabChannelMessageView } from "../lib/bridge";
import { parseAttachmentRefsForDisplay } from "../lib/attachmentDisplay";
import {
  COLLAB_MSG_FOLD_LINE_THRESHOLD,
  estimateUserMessageLines,
  firstDisplayLine,
} from "../lib/messageFold";
import { HUMAN_LOCAL } from "./ChannelChatPanel";
import { SenderAvatar } from "./SenderAvatar";
import { getLocale, useT } from "../lib/i18n";
// 任务1012：消息列表时间戳补日期——与消息气泡同一三档契约（lib/messageTimestamp.ts）。
import { formatMessageTimestamp, formatTimestampMs } from "../lib/messageTimestamp";
// tl2463：发送者头像偏好单源（开关在群详情抽屉翻转，本组件经 store 订阅
// 即时跟随；持久化在 lib/channelAvatars，宿主面板零接线）。
import { useChannelAvatarsStore } from "../store/channelAvatars";

// 任务1066 同款 lazy 模式：MessageAttachments 挂 ImageViewer（lightbox），
// 只在消息真带附件引用时才进包。
const MessageAttachments = lazy(() => import("./MessageAttachments").then((module) => ({ default: module.MessageAttachments })));

// tl1758 改名消歧：旧名 formatTime 与绝对时间戳族（lib/messageTimestamp
// formatTimestampMs）撞名易诱发抄错形态；本函数实为三档聊天气泡适配器
// （绑定渲染时刻 now + locale，委托 lib 三档单源，tl1012），行为零变化。
function formatChatTimestamp(ms: number): string {
  if (!ms) return "";
  const date = new Date(ms);
  return formatMessageTimestamp(date, new Date(), getLocale());
}

// tl2035: 摘要行「N 行」用真实行数（Composer lineCount 同款 split 口径）——
// 用户对「236 行」的感知是编辑器行数，不是 CJK 双权估算行数（估算只用于折叠
// 判定，与跨会话卡同一门）。
function channelBodyLineCount(text: string): number {
  if (text === "") return 0;
  return text.split(/\r\n|\r|\n/).length;
}

// tl2035: 长文本粘贴块默认折叠（对齐跨会话消息原则，任务 705/811 同构）。
//   - 判定：estimateUserMessageLines(剥附件引用后的显示文本) ≥
//     COLLAB_MSG_FOLD_LINE_THRESHOLD（8 估算行，CJK 双权）——短粘贴保持展开
//     不折叠（验收 2）；判定基于显示文本而非原始 body，附件引用路径行不虚增
//     行数（引用行是单行 @path，通常 1 行）。
//   - 折叠态：摘要行 = 首行 preview + 「N 行 · M 字符」徽标 + 展开钮（验收 1）；
//     摘要行不调 renderBody——长消息折叠态的渲染成本反而低于全量直渲。
//   - 展开态：renderBody 全量（@提及高亮/附件照旧）+ 收起钮。
//   - 持久化口径：与跨会话卡一致——per-mount useState(false)，无 per-message
//     展开态持久化；消息体由后端持久化，重启/翻历史读回同一文本走同一确定性
//     判定 → 折叠天然跨会话/重启保持（验收 3）。
//   - displayText 在组件内自算（body 含 "@" 才 parse），折叠态全程不调
//     renderBody → 判定多出的这一次 parse 只发生在带附件引用的消息上，量级
//     可忽略；非 @ 消息零额外开销。
function ChannelLongTextFold({ body, renderBody }: { body: string; renderBody: () => ReactNode }) {
  const t = useT();
  const [expanded, setExpanded] = useState(false);
  const displayText = body.includes("@") ? parseAttachmentRefsForDisplay(body).text : body;
  const foldCandidate = estimateUserMessageLines(displayText) >= COLLAB_MSG_FOLD_LINE_THRESHOLD;
  if (!foldCandidate) return <>{renderBody()}</>;
  if (!expanded) {
    return (
      <div className="channel-chat__fold" data-longtext-fold="folded">
        <span className="channel-chat__fold-preview">{firstDisplayLine(displayText)}</span>
        <span className="channel-chat__fold-meta">
          {t("collabGroup.chat.longFoldMeta", { lines: channelBodyLineCount(displayText), chars: [...displayText].length })}
        </span>
        <button
          type="button"
          className="channel-chat__fold-toggle"
          aria-expanded={false}
          onClick={() => setExpanded(true)}
        >
          <ChevronDown size={13} />
          {t("collabGroup.chat.longFoldExpand")}
        </button>
      </div>
    );
  }
  return (
    <div className="channel-chat__unfold" data-longtext-fold="open">
      {renderBody()}
      <button
        type="button"
        className="channel-chat__fold-toggle"
        data-expanded="true"
        aria-expanded={true}
        onClick={() => setExpanded(false)}
      >
        <ChevronDown size={13} />
        {t("collabGroup.chat.longFoldCollapse")}
      </button>
    </div>
  );
}

export interface ChannelMessageStreamProps {
  messages: CollabChannelMessageView[];
  memberDetails: CollabChannelMemberView[];
  /** 名册显示名（title || purpose || contact id；human 端点=「我/You」）。 */
  directoryTitle: (contactId: string) => string;
  /** 气泡右键（own=撤回菜单；宿主决定菜单实现）。 */
  onBubbleContextMenu?: (event: { messageId: string; sender: string; x: number; y: number }) => void;
  /** @名字 点击（对话链快捷入口；缺省 = 纯文本渲染）。 */
  onMentionClick?: () => void;
  /**
   * tl1564：群聊 owner 类型（CollabChannelView.ownerType 透传）。仅
   * "human"（human-owned 群）启用 tl1406 副管理员默认收件人分支（Go
   * routeRecipients 分支3 前的分支2）；session-owned/无主群是 fan-out-all
   * 广播语义（Go 分支4），不是派活——缺省 undefined = 该分支不参与判定。
   */
  channelOwnerType?: string;
  /** tl1564：在册副管理员 contact id（CollabChannelView.deputyId 透传；缺省=无）。 */
  deputyId?: string;
  /**
   * tl1721：消息清空墓碑（CollabChannelView.clearedAt 透传；缺省/0=未清空，
   * 分隔条不渲染=默认视图零改动）。>0 时在消息流顶部渲染「历史已清空」分隔
   * 条——清空是全体成员共享可见变化，流内诚实标注可见区间从清空点开始。
   */
  clearedAt?: number;
  /** tl2109：搜索命中跳转后短暂高亮的目标消息 ID（缺省=无高亮）。 */
  highlightedMessageId?: string | null;
}

export function ChannelMessageStream({
  messages,
  memberDetails,
  directoryTitle,
  onBubbleContextMenu,
  onMentionClick,
  channelOwnerType,
  deputyId,
  clearedAt,
  highlightedMessageId,
}: ChannelMessageStreamProps) {
  const t = useT();
  // tl2463：发送者头像（R1 双侧 + R3 默认关）。缺省 false=行结构与现状逐
  // 字节同价（rowbody 单子包裹等价，A1）；开启时行首加头像列（他人=左、
  // own=右，社交布局），头像数据（自定义 map）同源订阅。
  const avatarsEnabled = useChannelAvatarsStore((s) => s.enabled);
  const customAvatars = useChannelAvatarsStore((s) => s.avatars);

  // ── tl1564 派活判定（dispatchRecipientsOf）─────────────────────────────
  // 镜像 Go routeRecipients（internal/collabchannel/collabchannel.go tl1406
  // 四分支，用户 20261105 裁决）中「确定性定向投递」的呈现面，按本组件现有
  // 数据结构（routedTo 注记 / memberDetails / directoryTitle）落地。判定依据
  // （优先级与 Go 一致）：
  //   ① m.routedTo 非空 = 发布期权威注记（Go Publish 只在返回值携带；@ 命中
  //     与副管理员默认两路投递都汇聚于此，发送者已被 Go 排除）→ 收件人=routedTo；
  //   ② 历史读回 routedTo 恒缺（Go 不落库）→ 按 body 解析 @ 提及兜底：
  //     needle = @显示名(directoryTitle) 与 @contactId——与 Go mentionedMembers
  //     的「@contactID/@alias」needle 家族、renderBody 的可见高亮同一匹配口径
  //     （所见高亮即所派；isNameByte 边界与最长 needle 语义由 Go 侧持有）。
  //     命中 ≥1（含仅 @ 自己）即进提及分支 → 收件人=提及成员−发送者（Go
  //     Publish 发送者自排除同款；仅 @ 自己=零投递=非派活）；
  //   ③ 无提及 + human-owned（channelOwnerType==="human"）+ deputy 在册
  //     （deputyId ∈ memberDetails，Go「离册副管理员降级零投递」同款）+
  //     发送者≠deputy → 收件人=副管理员（tl1406 分支2「副管理员=默认任务
  //     收件人」裁决；发送者=deputy 的无提及发言自派自收被 Go 发送者排除
  //     =零投递=非派活）；
  //   ④ 其余不渲染卡：deputyless 零投递（Go 分支3——已有零投递提示条承载）；
  //     session-owned/无主群 fan-out-all（Go 分支4 广播语义非派活）。
  // 返回 null = 普通气泡（非派活消息渲染零回归）。
  const dispatchRecipientsOf = (m: CollabChannelMessageView): string[] | null => {
    if (m.routedTo && m.routedTo.length > 0) return m.routedTo;
    if (m.body.includes("@")) {
      const mentioned: string[] = [];
      for (const mm of memberDetails) {
        const displayName = directoryTitle(mm.contact);
        const hit =
          (displayName && m.body.includes(`@${displayName}`)) ||
          m.body.includes(`@${mm.contact}`);
        if (hit && !mentioned.includes(mm.contact)) mentioned.push(mm.contact);
      }
      if (mentioned.length > 0) {
        const recipients = mentioned.filter((c) => c !== m.sender);
        // 仅 @ 自己（或仅 @ 其他发送者形态）= Go 发送者自排除后零投递 ——
        // 归一化为 null（普通气泡），绝不渲染空卡。
        return recipients.length > 0 ? recipients : null;
      }
    }
    if (
      channelOwnerType === "human" &&
      deputyId &&
      deputyId !== m.sender &&
      memberDetails.some((mm) => mm.contact === deputyId)
    ) {
      return [deputyId];
    }
    return null;
  };

  // tl1565（G1）：附件引用解析唯一入口 = lib/attachmentDisplay（与 Message.tsx
  // 会话内同一真相源）。这里只消费它拆出的 DisplayAttachment 列表；@提及
  // 高亮作用在剥除附件引用后的显示文本上，互不干扰。tl1465 的读桥收裸路径
  // 契约由 MessageAttachments.loadPreview 承载（跨会话绝对路径分流同层）。
  const renderBody = (body: string): ReactNode => {
    const { text, attachments } = body.includes("@")
      ? parseAttachmentRefsForDisplay(body)
      : { text: body, attachments: [] };
    if (!text.includes("@") && attachments.length === 0) return text;
    const parts: ReactNode[] = [];
    let rest = text;
    let key = 0;
    for (const m of memberDetails) {
      const name = m.contact === HUMAN_LOCAL ? t("collabGroup.chat.you") : directoryTitle(m.contact);
      const needle = `@${name}`;
      for (;;) {
        const idx = rest.indexOf(needle);
        if (idx < 0) break;
        if (idx > 0) parts.push(rest.slice(0, idx));
        parts.push(
          <span
            key={`m:${key++}`}
            className="channel-chat__mention"
            title={t("collabGroup.chat.mentionHint")}
            role="link"
            tabIndex={0}
            onClick={() => onMentionClick?.()}
            onKeyDown={(e) => { if (e.key === "Enter") onMentionClick?.(); }}
          >
            {needle}
          </span>,
        );
        rest = rest.slice(idx + needle.length);
      }
    }
    if (rest) parts.push(rest);
    if (attachments.length > 0) {
      parts.push(
        <Suspense key="attachments" fallback={null}>
          <MessageAttachments attachments={attachments} />
        </Suspense>,
      );
    }
    return parts;
  };

  return (
    <>
      {/* tl1721：清空分隔条——共享历史从清空点开始的诚实标注（复用撤回墓碑
          同族行样式；未清空/已恢复时零渲染）。 */}
      {Boolean(clearedAt) && (
        <div className="channel-chat__tombstone">
          {t("collabGroup.chat.historyCleared", { time: formatChatTimestamp(clearedAt ?? 0) })}
        </div>
      )}
      {messages.length === 0 && (
        <div className="channel-chat__empty">{t("collabGroup.chat.emptyStream")}</div>
      )}
      {messages.map((m) => {
        const own = m.sender === HUMAN_LOCAL;
        if (m.cancelledAt) {
          return (
            <div key={m.id} className="channel-chat__tombstone">
              {t("collabGroup.chat.recalled", { sender: own ? t("collabGroup.chat.you") : directoryTitle(m.sender), time: formatChatTimestamp(m.cancelledAt) })}
            </div>
          );
        }
        // 钉钉口径：已读显示、回执（delivered/queued）不显示；
        // 失败行是诚实错误，保留；标注只出现在自己的消息上。
        const readMembers = own
          ? (m.fanout ?? []).filter((cell) => cell.readAt)
          : [];
        const failedMembers = own
          ? (m.fanout ?? []).filter((cell) => cell.state === "failed")
          : [];
        // tl1564：派活判定（判定依据见 dispatchRecipientsOf 注释）。非 null =
        // tl1406 确定性定向投递 → 气泡同位换装任务分配卡（徽标 + 谁→谁 +
        // 任务摘要），行结构/行meta/回执标注/右键撤回全部原样保留。
        const dispatchRecipients = dispatchRecipientsOf(m);
        const bubbleContextMenu = onBubbleContextMenu
          ? (event: ReactMouseEvent) => {
              event.preventDefault();
              onBubbleContextMenu({ messageId: m.id, sender: m.sender, x: event.clientX, y: event.clientY });
            }
          : undefined;
        // 卡体/气泡共用的消息体渲染（@提及快捷入口；附件经 renderBody 内
        // parseAttachmentRefsForDisplay → MessageAttachments 统一承载，tl1565）。
        // tl2035：长文本粘贴块默认折叠（对齐跨会话消息原则）——普通气泡与
        // 派活卡 body 同走 ChannelLongTextFold，折叠纯显示层、消息体不动。
        const bodyContent = (
          <ChannelLongTextFold body={m.body} renderBody={() => renderBody(m.body)} />
        );
        const isHighlighted = Boolean(highlightedMessageId && highlightedMessageId === m.id);
        // tl2463：行内发送者标签——头像首字母回退与行 meta 同源同一文案
        // （human 端点=「我/You」，session=名册显示名）。
        const senderLabel = own ? t("collabGroup.chat.you") : directoryTitle(m.sender);
        return (
          // tl2150 #10: 群聊消息行接 role=listitem（宿主流容器挂 role=list，
          // ChannelChatPanel/ChannelWorkspacePanel 两处）——读屏以「列表」导航
          // 消息流，行=条目，与 SettingsPanel 的 list/listitem 惯例同款
          // （TL2129 盘点 D10：行本身无 role）。墓碑/分隔条不入列表（非消息）。
          <div
            key={m.id}
            data-message-id={m.id}
            // tl2144 r2：划选通道 marker 行身份——协作中心行结构与 transcript
            // 的 .transcript__row[data-row-key] 不同构，扫描根（overlay 与
            // 逻辑栈未来消费方）按本属性解析行键；值=message id，与
            // data-message-id 同源单一真相。
            data-transcript-row-key={m.id}
            data-search-highlighted={isHighlighted ? "true" : undefined}
            role="listitem"
            className={`channel-chat__row${own ? " channel-chat__row--own" : ""}${isHighlighted ? " channel-chat__row--highlighted" : ""}${avatarsEnabled ? " channel-chat__row--avatars" : ""}`}
          >
            {/* tl2463：行首发送者头像（R1 双侧：human 端点与 session 同构渲染，
                撤回墓碑不入列表故不渲染）。关闭态零渲染=布局与现状一致（A1）；
                自定义图缺省走占位链（首字母/图标，A4）。 */}
            {avatarsEnabled && (
              <SenderAvatar contactId={m.sender} name={senderLabel} src={customAvatars[m.sender]} size={28} />
            )}
            {/* tl2463：原行结构整体收进 rowbody（纵向 flex 逐条同价）——关闭态
                单子包裹等价（A1 布局零变化），开启态供头像列同行排布。 */}
            <div className="channel-chat__rowbody">
              <div className="channel-chat__rowmeta">
                <span className={`channel-chat__sender${own ? " channel-chat__sender--own" : ""}`} title={own ? undefined : `${senderLabel}\n${m.sender}`}>
                  {senderLabel}
                </span>
                <span className={`channel-chat__typebadge channel-chat__typebadge--${own ? "human" : "session"}`}>
                  {own ? t("collabGroup.identity.human") : t("collabGroup.chat.typeSession")}
                </span>
                <span className="channel-chat__time" title={formatTimestampMs(m.at)}>{formatChatTimestamp(m.at)}</span>
                {/* tl2144: 复制钮挂行 meta 尾（撤回墓碑行不渲染到此处）；payload=
                    body 原文（含 @ 提及与附件引用——与用户行复制钮 actionText
                    语义一致，便于直接重发）。普通气泡与派活卡同享。 */}
                <CopyButton text={m.body} label={t("msg.copy")} showInlineLabel={false} className="channel-chat__copy" />
              </div>
              {dispatchRecipients ? (
                <div
                  className="channel-chat__dispatch"
                  data-dispatch-to={dispatchRecipients.map((c) => directoryTitle(c)).join(", ")}
                  onContextMenu={bubbleContextMenu}
                >
                  <div className="channel-chat__dispatchhead">
                    <span className="channel-chat__dispatchbadge">{t("collabGroup.chat.dispatchBadge")}</span>
                    <span className="channel-chat__dispatchto">
                      {t("collabGroup.chat.dispatchTo", {
                        sender: senderLabel,
                        executors: dispatchRecipients.map((c) => directoryTitle(c)).join(", "),
                      })}
                    </span>
                  </div>
                  {/* tl2144 r2：派活卡正文挂划选 marker（卡头徽标/头行在 marker 外，
                      与 ToolCard「按钮在 marker 外」同款边界）。 */}
                  <div className="channel-chat__dispatchbody" data-transcript-selectable="message">{bodyContent}</div>
                </div>
              ) : (
                // tl2144 r2：普通气泡挂划选 marker（marker 契约与 transcript 内
                // 各面同值 message；长文本折叠摘要条/展开钮在 marker 子树内，
                // notice-line__text 含折叠 details 同款先例）。
                <div className="channel-chat__bubble" data-transcript-selectable="message" onContextMenu={bubbleContextMenu}>
                  {bodyContent}
                </div>
              )}
              {(readMembers.length > 0 || failedMembers.length > 0) && (
                <div className="channel-chat__receipts">
                  {readMembers.map((cell) => (
                    <span key={`r:${cell.member}`} className="channel-chat__receipt channel-chat__receipt--read">
                      {t("collabGroup.chat.readBy", { member: directoryTitle(cell.member) })}
                    </span>
                  ))}
                  {failedMembers.map((cell) => (
                    <span key={`f:${cell.member}`} className="channel-chat__receipt channel-chat__receipt--failed">
                      {t("collabGroup.chat.failedTo", { member: directoryTitle(cell.member) })}
                    </span>
                  ))}
                </div>
              )}
            </div>
          </div>
        );
      })}
    </>
  );
}
