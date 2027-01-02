// Small transcript row cards: phase lines, steer bubbles, notice cards with decision receipts, and compaction cards.

import { Suspense, lazy, useCallback, useMemo, useState } from "react";
import { CheckCheck, ChevronDown, ChevronRight, CirclePlay, ClipboardCheck, Cog, FileSearch, GitBranch, Info, MessageSquare, TriangleAlert } from "lucide-react";
import { useT } from "../lib/i18n";
import { app } from "../lib/bridge";
import { dateSeparatorLabel } from "../lib/transcriptDateSeparators";
import type { CompactionItem, NoticeItem } from "../lib/transcriptRows";
import type { WireCompletionSummary } from "../lib/types";
import { turnChangeText, turnCheckState, turnCheckText } from "../lib/turnResult";
import { TurnResultSummary } from "./TurnResultSummary";
import { TurnEditList } from "./TurnEditList";
import { STEER_NOTICE_PREFIX } from "../lib/useController";
import { collabAsImSource, type CollabImSourceMessage } from "../lib/collabMessage";
import { collabDisplayLabel, useCollabContactNames } from "../lib/collabContactNames";
import { parseAttachmentRefsForDisplay } from "../lib/attachmentDisplay";
import { CopyButton } from "./CopyButton";
// tl2108: a drain-merged injection ("[合并消息 ×N]" stamped by internal/control/inbox_merge.go) can ride the ↪ steer noti
// ce face — a mid-turn steer consumes the merged carrier, and the live Steer event, the queued preview bubble and the
// reload notice row all render through THIS component. 任务258's fold used to live only on UserMessage, so the notice b
// ubble rendered the full wall of text (the 20261208 15:21 现场). The shared parser + body in MergedMessageCard gives t
// he notice the same fold-to-title presentation as the user row (任务758: one delivery text, one presentation).
import { MergedMessageBody, parseMergedMessage } from "./MergedMessageCard";
// tl2124: steer 注入的技能指令接徽章——与 tl1947 用户消息行同一提取器、同一 InvocationBadge（variant="message"）。SteerCard 的正文没有结构化 submit 配对 （c
// omposer 把 slash 形态序列化进文本后走 durable steer 通道），所以只走 metadata 白名单的 leading-slash fallback：正文以已知技能命令开头才出徽章， 路径/未知命令/中段
// slash 保持纯文本（tl1947 同款守卫）。
import { InvocationRichText } from "./InvocationRichText";
// tl2467: steer 气泡接引用卡——notice 文本=提交稿形态（Composer steer 分支 提交的 guidanceSubmitText 含编号头块，运行时与历史行同走本组件），接入与 用户消息同一解析源（re
// fSummary.refCardsFromHeadBlock；无显示稿可互证， 头部结构全验即画、失败宁少画不删字）。卡片组件与用户消息同一 RefBubbleCards 实现（悬停预览/显式复制同款；点击不跳转的 R1 边界不变
// ）。
import { RefBubbleCards } from "./RefBubbleCards";
import { refCardsFromHeadBlock } from "../lib/refSummary";
import { parseSubmitHeadRefBlock } from "../lib/submitHeadRefBlock";
// 任务1066：MessageAttachments 复用 234 的 React.lazy 模式（Message.tsx 同款）， 避免 TranscriptCards 首屏 bundle 静载图片预览模块。
const MessageAttachments = lazy(() => import("./MessageAttachments").then((module) => ({ default: module.MessageAttachments })));
// 任务998（tl2151 注）：messageTimestamp 三档契约随 CardTime 平移到 ./CardTime——本文件经 re-export 继续同一真相源。
import { formatTokens } from "../lib/format";
// 任务811: steer 卡复用 705 的折叠门（同一开关/阈值/首行预览），让 ↪ notice 实体与 user row 实体折叠行为一致。
import { useCollabDisplayStore } from "../store/collabDisplay";
import { COLLAB_MSG_FOLD_LINE_THRESHOLD, USER_MSG_FOLD_LINE_THRESHOLD, estimateUserMessageLines, firstDisplayLine, shouldFoldLongMessage } from "../lib/messageFold";
import { ProcessCompactIcon, ProcessPhaseIcon } from "./ProcessCard";
import { useTranscriptUserResizeIntent } from "./TranscriptLayoutIntentContext";
import { useTick } from "../lib/workStatus";
import { compactionLiveReadout } from "../lib/compactionLive";
// tl1588: 压缩回合内部状态沉淀的展示半边——rescue 人话行 + 可展开详情区。
import { episodeRescueLine, localizedCompactionFailureReason, type CompactionEpisodeNote } from "../lib/compactionEpisode";
import { hostProtocolNoticeBody } from "../lib/hostProtocolNotice";
// tl1689: 压缩卡 hover 指标——对标 tl1671 思考指标卡，同一条 Tooltip 载体。
import { Tooltip } from "./Tooltip";
import { CompactionMetricsCard, compactionHasMetrics } from "./CompactionMetricsCard";
// tl2023: 折叠地图最小形态——笔记 #n 源引用切分与可点渲染（纯逻辑见 lib/compactionFoldMap.ts；点击滚动的落点解析在 Transcript 层接线）。
import { splitFoldNoteRefs } from "../lib/compactionFoldMap";

export function PhaseCard({ id, text }: { id: string; text: string }) {
  // tl2144×tl2150 并集解：phase 行接划选通道（marker 让 retention 的 pointerdown 不再清选区，工具条经 MESSAGE_SELECTION_SELECTOR/.phase 弹出）
  // +role=status（读屏可辨过程状态行，新阶段插入 polite 播报，TL2129 D10）。
  return <div className="phase" data-entrance={id} data-transcript-selectable="message" role="status"><ProcessPhaseIcon size={12} /><span>{text}</span></div>;
}

// tl2272: 日期分隔条（今天/昨天/YYYY-MM-DD）——派生展示行，非消息行：无 item/messageId（tl2256 durable-id 准入面不可达）、无划选、Ctrl+F 不索引。 标签走 tl1924 f
// ormatDayLabel（HistoryPanel 同一 SSOT）；日键口径与行模型 的 dayKey 同出 formatCalendarDate（本地日历），键与标签永不歧义。
export function DateSeparatorCard({ dayKey, atMs }: { dayKey: string; atMs: number }) {
  const t = useT();
  const label = dateSeparatorLabel(atMs, t, new Date());
  return (
    <div className="date-sep" data-day-key={dayKey} role="separator" aria-label={label}>
      <span className="date-sep__label">{label}</span>
    </div>
  );
}

// 任务998（tl2151 平移注）：CardTime 本体平移到 ./CardTime（独立模块）—— MergedMessageCard 分段要接同一时间戳，而本文件反向 import MergedMessageCard （tl
// 2108），直接引用会成环。import（本文件自用）+re-export（既有 import 点 零改动），函数体逐字节平移，单一真相源不另起一份。
import { CardTime } from "./CardTime";
export { CardTime };

// 任务462: contact_id → 会话名 的显示解析（缓存有名字用名字，查不到降级 截短 id，绝不空白；完整 id 留在 hover）。758 的 steer 卡片与 user row 卡 共用同一解析管线。
function useCollabLabel(): (contactId: string) => string {
  const contactNames = useCollabContactNames();
  return useCallback(
    (contactId: string) => contactNames.get(contactId.trim()) || collabDisplayLabel(contactId),
    [contactNames],
  );
}

// 任务758: a cross-session delivery renders the same im-source card whichever entity carried it into the transcript (us
// er row in Message.tsx, ↪ steer notice here) — one delivery text, one presentation. The ↪ mark rides the card head s
// o the steer provenance stays visible; hover keeps the raw contact_ids (same contract as the user-row card).
//
// 任务811: 705 的自动折叠此前只实现在 Message.tsx 的 user-row 卡里——同一封 跨会话消息以 ↪ steer notice 落 transcript 时（758 直渲第三态）永远全文 铺开，与实验开关无
// 关（超长回执不折叠的复发根因）。这里复用同一开关 （collabDisplay store）、同一阈值与同一套摘要条 CSS 类，让两个实体的折叠 行为一致；`foldable=false` 供 723 deferred 占位展开
// 时使用（用户已显式 点开，不再二次折叠）。
function SteerCollabCard({ source, foldable = true }: { source: CollabImSourceMessage; foldable?: boolean }) {
  const t = useT();
  const collabLabel = useCollabLabel();
  const autoFold = useCollabDisplayStore((state) => state.autoFold);
  const [foldExpanded, setFoldExpanded] = useState(false);
  // tl2125: 合并形投递正文在卡内走 tl2108 同款合并折叠卡（与 Message.tsx imSource face 同一呈现——MergedMessageBody 挂载即折叠，到达首帧=标题栏）， 不吃摘要条底门（一
  // 个正文不穿两件折叠）。
  const merged = useMemo(() => parseMergedMessage(source.text), [source.text]);
  // tl2125: universal floor（14 估算行，任意来源常开）+ 705 早折叠（8 估算行， 开关开启时）双门——与用户行 im-source 卡同构。foldable=false（723 deferred 用
  // 户显式点开）保留任务811 的不二次折叠契约，对两门同时生效。
  const foldCandidate =
    foldable &&
    !merged &&
    (shouldFoldLongMessage(source.text, USER_MSG_FOLD_LINE_THRESHOLD) ||
      (autoFold && estimateUserMessageLines(source.text) >= COLLAB_MSG_FOLD_LINE_THRESHOLD));
  const foldActive = foldCandidate && !foldExpanded;
  const previewLine = foldActive ? firstDisplayLine(source.text) : "";
  return (
    <div className="im-source-card im-source-card--steer">
      <div className="im-source-card__head" data-transcript-selection-ignore>
        <MessageSquare size={14} />
        <span>{t("msg.fromIm", { source: t("msg.fromCollab") })}</span>
        <span className="im-source-card__steer-mark" title={t("transcript.steer")} aria-hidden="true">↪</span>
      </div>
      {source.text && (merged ? (
        /* tl2125: 合并形正文 → tl2108 合并折叠卡（758 one-text-one-presentation
            扩展到 ↪ 面的跨会话卡内）。 */
        <div className="im-source-card__text">
          <MergedMessageBody merged={merged} />
        </div>
      ) : foldActive ? (
        // 任务811: 折叠态与 user-row 卡同款摘要条（发件人 chip + 首行 + 展开）。
        <div className="im-source-card__text im-source-card__text--folded">
          {source.sender && <span className="im-source-card__fold-sender">{collabLabel(source.sender)}</span>}
          <span className="im-source-card__preview">{previewLine}</span>
          <button
            type="button"
            className="im-source-card__fold-toggle"
            aria-expanded={false}
            onClick={() => setFoldExpanded(true)}
          >
            <ChevronDown size={13} />
            {t("msg.collabFoldExpand")}
          </button>
        </div>
      ) : (
        <div className="im-source-card__text">
          {/* tl2124 面 C: ↪ 面的跨会话卡正文接同一徽章轨——Message.tsx 卡与
              本卡共用同一投递文本同一呈现（758 规则），徽章提取器/白名单
              契约也一致。 */}
          <InvocationRichText text={source.text} />
          {foldCandidate && (
            <button
              type="button"
              className="im-source-card__fold-toggle"
              aria-expanded={true}
              data-expanded="true"
              onClick={() => setFoldExpanded(false)}
            >
              <ChevronDown size={13} />
              {t("msg.collabFoldCollapse")}
            </button>
          )}
        </div>
      ))}
      {/* 任务1092: 发送时刻（header stamping 解析）+ 复制正文——与普通消息卡片
          （Message.tsx msg-meta 的 time + CopyButton）同款形态。独立 foot 行，
          即便旧投递文本无 sender/chat 也保证时间+复制入口存在；hover 全量
          contact_id 契约（462/758）留在整条 foot 行（不因 title 挪进内层 span
          而丢）。
          任务1122: 时间戳移出 foot 行——统一放卡片下方 meta-time 行（用户
          15:06 裁定，foot 行保留复制按钮）。 */}
      <div
        className="im-source-card__meta"
        data-transcript-selection-ignore
        title={(source.sender || source.chat) && [source.sender, source.chat].filter(Boolean).map((id) => `contact_id=${id.trim()}`).join(" → ") || undefined}
      >
        {(source.sender || source.chat) && (
          <span>
            {t("msg.collabRoute", { from: collabLabel(source.sender), to: collabLabel(source.chat) })}
          </span>
        )}
      </div>
      {/* 任务1122: 时间戳统一卡片下方 meta-time 行（与用户消息 msg-meta 同一
          位置样式）。tl1639: 复制按钮并入同一行（原在卡内 meta 行右贴尾，
          与卡下时间戳行构成两行分裂，用户截图 20261116 13:38）——时间戳+
          复制同行右对齐，与普通消息 msg-meta 同构。防回潮：勿在上方
          .im-source-card__meta 里重新加 CopyButton。 */}
      <div className="im-source-card__time-row" data-transcript-selection-ignore>
        <CardTime createdAt={source.sentAt} className="msg-meta__time" />
        <CopyButton text={source.text} label={t("msg.copy")} showInlineLabel={false} className="im-source-card__copy" />
      </div>
    </div>
  );
}

// 任务758: the deferred placeholder's one-line summary for a collab body — resolved route labels only, the raw `[跨会话消息]
// 来自 contact_id=…` header (and any hop/metadata tail) stays out of the collapsed row.
function SteerCollabRouteSummary({ source }: { source: CollabImSourceMessage }) {
  const t = useT();
  const collabLabel = useCollabLabel();
  return <>{t("msg.collabRoute", { from: collabLabel(source.sender), to: collabLabel(source.chat) })}</>;
}

// A mid-turn steer is the user's own message, so it renders on the user side
// of the transcript instead of disappearing into the work fold.
//
// 任务723: when the same inboxItemId later arrives as a NEW turn's user_input (the steer was injected-but-unconsumed /
// rejected-to-followup and the dispatch pump admitted it as its own turn), the bubble downgrades to a collapsed place
// holder — the tail user row is the entity, this row only marks where the message was first received. Collapsed shows
// the status label plus the body's first line; expanding reveals the full text. The dedup key is the inboxItemId carr
// ied on the item, never the text.
//
// 任务758: a body in the cross-session delivery shape (collabAsImSource hit) cardifies instead of rendering the raw tex
// t bubble — the exact same card a user row shows for the same message. The deferred placeholder keeps the 723 semant
// ics: collapsed route summary (no bare contact_id), expanding reveals the card below the toggle. 任务1066: steer 正文剥除
// @引用 + 图片缩略图 + 复制按钮——与用户消息 （Message.tsx）同款形态，三处引导场景（steer 气泡/723 deferred 展开/未 应用引导 notice 块）复用同一组件保证一致性。
//
// 任务1091: 排版对齐用户消息——文字块与附件区块**上下分离**（附件区块是文 字下方独立块，图片并排横排，不再嵌进文字流把正文挤成竖排窄条）；复制按钮 移出卡片，落在卡片下方的 meta 行（`.steer-meta`，与用
// 户消息 msg-meta 同 位）。`renderCopy=false` 场景（steer 气泡/deferred 展开）按钮由 wrapper meta 行统一渲染在卡片之后，避免同一按钮渲染两次；`asCardBottom`
// 场景 （未应用引导 notice 块）保留旧版按钮在卡片内右下的形态。
function SteerGuidanceBody({ body, className, asCardBottom = false, renderCopy = true }: {
  body: string;
  className?: string;
  asCardBottom?: boolean;
  renderCopy?: boolean;
}) {
  const { text: displayText, attachments } = parseAttachmentRefsForDisplay(body);
  const copyButton = (
    /* 复制 payload = 原文含 @引用（与用户消息 CopyButton 的 actionText 语义一致，便于直接重发）。 */
    <CopyButton text={body} label="复制" showInlineLabel={false} className="steer-line__copy" />
  );
  const content = (
    <>
      <span className={className ?? "steer-line__text"}>
        {/* tl2124: guidance 正文接技能徽章——no-badge 时 InvocationRichText
            原样返回文本，DOM 与改动前逐字节一致。 */}
        <InvocationRichText text={displayText} />
      </span>
      {attachments.length > 0 && <Suspense fallback={null}><MessageAttachments attachments={attachments} /></Suspense>}
    </>
  );
  if (!renderCopy) return content;
  return (
    <>
      {asCardBottom ? content : copyButton}
      {asCardBottom ? copyButton : content}
    </>
  );
}

export function SteerCard({ id, text, deferred = false, createdAt }: { id: string; text: string; deferred?: boolean; createdAt?: number }) {
  const t = useT();
  const [expanded, setExpanded] = useState(false);
  // tl2125: 普通引导长文接 clamp 折叠（14 估算行底门，Task 436 同形态同阈值： 内容留在 DOM、视觉 200px 截断+渐隐+展开钮）。合并/collab 形各走专用轨 （MergedMessageBo
  // dy / SteerCollabCard）不在此列；723 deferred 展开态不 二次折叠（任务811 显式意图优先）。
  const [bodyFoldExpanded, setBodyFoldExpanded] = useState(false);
  const body = text.startsWith(STEER_NOTICE_PREFIX) ? text.slice(STEER_NOTICE_PREFIX.length) : text;
  const collab = useMemo(() => collabAsImSource(body), [body]);
  // tl2108: a merged body folds into the 合并消息 ×N title bar on BOTH faces. Deferred-expanded stays plain on purpose (任
  // 务811 precedent: the user explicitly opened the placeholder — explicit intent is not re-folded).
  const merged = useMemo(() => (collab ? null : parseMergedMessage(body)), [body, collab]);
  // tl2467: 编号引用头块 → 引用卡。仅非 deferred 主面接入（collab/merged 是 异种消息面不抢解析）；notice 文本就是提交稿形态，无第二显示面可互证—— 头部结构全验即画，失败（null）零改
  // 动（正文原样，宁少画不删字）。「有卡 才剥头」：解析命中但产不出编号卡（旧式裸指针块）不剥——净删字换不来卡， 原文保持。剥头时显示体=remainder（与用户消息「正文不带头块+卡在正文后」 同款形态）；复制钮仍取完整原文
  // （含头块，重发保真与用户消息 actionText 语义一致）。
  const head = useMemo(() => (!deferred && !collab && !merged ? parseSubmitHeadRefBlock(body) : null), [body, collab, deferred, merged]);
  const refCards = useMemo(() => (head ? refCardsFromHeadBlock(head, t) : []), [head, t]);
  const displayBody = head && refCards.length > 0 ? head.remainder : body;
  const bodyFoldCandidate = !deferred && !collab && !merged && shouldFoldLongMessage(displayBody, USER_MSG_FOLD_LINE_THRESHOLD);
  const bodyFoldActive = bodyFoldCandidate && !bodyFoldExpanded;
  if (!deferred) {
    if (collab) {
      return (
        <div className="steer-line" data-entrance={id}>
          <SteerCollabCard source={collab} />
        </div>
      );
    }
    return (
      <div className="steer-line" data-entrance={id}>
        {/* 任务1091: 复制按钮移出卡片，落在卡片下方 meta 行——与用户消息
            （msg-meta 的 CopyButton）同位；meta 行渲染在卡片之后（DOM 顺序
            即视觉上下），右对齐。
            任务1122: 时间戳同样移出卡片（998 原在气泡内右对齐），统一放
            卡片下方 meta-time 行——与用户消息 msg-meta 同位同款。 */}
        {/* tl2144×tl2150 并集解：气泡正文接划选通道（marker 让 retention
            pointerdown 不再清选区，工具条经 MESSAGE_SELECTION_SELECTOR
            /.steer-line__bubble 既有项弹出）+非占位引导气泡 role=status
            （723 deferred 占位保持 button；status 新引导到达 polite 播报，
            TL2129 盘点 D10 缺口）。 */}
        <div className="steer-line__bubble" role="status" title={t("transcript.steer")} data-transcript-selectable="message">
          <span className="steer-line__icon" aria-hidden="true">↪</span>
          {/* tl2108: merged bodies fold to the title bar (expanded per
              segment on click) instead of the full-text wall. */}
          {merged ? (
            <MergedMessageBody merged={merged} />
          ) : bodyFoldCandidate ? (
            <>
              {/* 任务1066: 正文剥除 @引用 + 图片缩略图（1091 起与文字上下分离、
                  并排横排）。tl2125: 长引导文接 clamp 折叠容器（data-msg-fold
                  契约与用户行一致），折叠态内容留在 DOM 仅视觉截断。短文零
                  包装（tl1235 的「text 是气泡直接子元素」DOM 钉不动）。
                  tl2467: 折叠/平铺两分支统一取剥头后的显示体（无头块=原文）。 */}
              <div
                className={bodyFoldActive ? "msg-fold msg-fold--clamped" : "msg-fold"}
                data-msg-fold={bodyFoldActive ? "clamped" : "open"}
              >
                <SteerGuidanceBody body={displayBody} renderCopy={false} />
              </div>
              <button
                className="msg-fold__toggle"
                type="button"
                data-transcript-selection-ignore
                aria-expanded={bodyFoldExpanded}
                onClick={() => setBodyFoldExpanded((value) => !value)}
              >
                <ChevronDown size={13} className={bodyFoldExpanded ? "msg-fold__chevron msg-fold__chevron--open" : "msg-fold__chevron"} />
                <span>{bodyFoldExpanded ? t("msg.foldCollapse") : t("msg.foldExpand")}</span>
              </button>
            </>
          ) : (
            /* 任务1066: 正文剥除 @引用 + 图片缩略图（1091 起与文字上下分离、并排横排）。 */
            <SteerGuidanceBody body={displayBody} renderCopy={false} />
          )}
          {/* tl2467: 引用卡在正文之后（气泡 flex-wrap 布局里 .msg-refcards 随
              .msg-attachments 基础规则独占下一层）——与用户消息「正文后、
              附件前」同位；无卡零渲染（长度守卫，DOM 与改动前逐节点一致）。 */}
          {refCards.length > 0 && <RefBubbleCards cards={refCards} />}
        </div>
        {/* 任务998：入队时刻走 1012 三档（同日只显时分，宽度冲击最小）。
            tl1639: 复制按钮并入同一行（原独立 .steer-meta 行与时间戳行
            上下两行分裂，用户截图 20261116 13:38）——时间戳+复制同行
            右对齐，与普通消息 msg-meta 同构。 */}
        <div className="steer-meta steer-meta--time" data-transcript-selection-ignore>
          <CardTime createdAt={createdAt} className="msg-meta__time" />
          <CopyButton text={body} label="复制" showInlineLabel={false} className="steer-line__copy" />
        </div>
      </div>
    );
  }
  const firstLine = body.split("\n", 1)[0] ?? "";
  return (
    <div className="steer-line" data-entrance={id}>
      <button
        type="button"
        className={`steer-line__bubble steer-line__bubble--deferred${expanded ? " steer-line__bubble--open" : ""}`}
        title={t("transcript.steerDeferred")}
        aria-expanded={expanded}
        onClick={() => setExpanded((open) => !open)}
      >
        <span className="steer-line__icon" aria-hidden="true">↪</span>
        <span className="steer-line__status">{t("transcript.steerDeferred")}</span>
        <span className={`steer-line__text${collab || !expanded ? " steer-line__text--summary" : ""}`}>
          {collab ? <SteerCollabRouteSummary source={collab} /> : expanded ? parseAttachmentRefsForDisplay(body).text : firstLine}
        </span>
        {/* 任务1122: 时间戳移出折叠占位按钮（按钮内嵌 time 语义不合法）——
            放按钮下方 meta-time 行。 */}
        <ChevronRight size={12} className="steer-line__chevron" aria-hidden="true" />
      </button>
      {/* 任务1122: 时间戳放按钮下方 meta-time 行，与非 deferred steer 同位
          同款。tl1639: 复制按钮并入同一行（渲染时机不变=展开且非 collab；
          原独立 .steer-meta 行与时间戳行上下两行分裂，用户截图
          20261116 13:38）——时间戳+复制同行右对齐。 */}
      <div className="steer-meta steer-meta--time" data-transcript-selection-ignore>
        <CardTime createdAt={createdAt} className="msg-meta__time" />
        {expanded && !collab && (
          <CopyButton text={body} label="复制" showInlineLabel={false} className="steer-line__copy" />
        )}
      </div>
      {/* 任务811: deferred 占位展开时用户已显式点开，卡片不再套 705 二次折叠。 */}
      {expanded && collab && <SteerCollabCard source={collab} foldable={false} />}
      {/* 任务1066: 展开态与①同款形态（图片缩略图+复制按钮）。
          任务1091: 复制按钮移出卡片（tl1639 起落 .steer-meta--time 行、与
          时间戳同行）。 */}
      {expanded && !collab && (
        /* tl2144: 723 展开体接划选通道（折叠占位按钮是 button 不挂 marker，
            展开后的全文区域挂）。 */
        <div className="steer-line__expanded" data-transcript-selectable="message">
          <SteerGuidanceBody body={body} className="steer-line__text steer-line__text--expanded" renderCopy={false} />
        </div>
      )}
    </div>
  );
}

// tl2498: the rebuilt ask row face. Question rows show the prompt with its
// options; answer rows show the final picks and outcome. Both carry the ask
// id on the record, so the pair rebuilds the ask card after a reload — the
// live SSE card stays the interactive source while it is pending.
function AskRecordLine({ record }: { record: NonNullable<NoticeItem["askRecord"]> }) {
  const t = useT();
  const outcomeKeys: Record<string, string> = {
    answered: "notice.decisionAnswered",
    unanswered: "notice.decisionUnanswered",
  };
  const outcome = record.outcome && outcomeKeys[record.outcome] ? t(outcomeKeys[record.outcome] as never) : record.outcome;
  return (
    <div className="notice-line__decision-receipt">
      <span className="notice-line__decision-title">{t(record.kind === "question" ? "notice.askQuestion" as never : "notice.askAnswer" as never)}</span>
      {record.kind === "answer" && outcome ? <span className="notice-line__decision-outcome">{outcome}</span> : null}
      {(record.questions ?? []).map((q, index) => {
        const picked = record.kind === "answer" ? record.answers?.find((a) => a.questionId === (q.id || `q${index + 1}`))?.selected : undefined;
        return (
          <div key={q.id || index}>
            <div className="notice-line__text-body">{q.header ? `${q.header}: ${q.prompt}` : q.prompt}</div>
            {record.kind === "question"
              ? q.options.map((o, j) => (
                  <div key={j} className="notice-line__decision-subject">{String.fromCharCode(65 + j)}. {o.label}{o.description ? ` — ${o.description}` : ""}</div>
                ))
              : <div className="notice-line__decision-subject">{picked && picked.length > 0 ? picked.join(", ") : t("notice.decisionUnanswered")}</div>}
          </div>
        );
      })}
    </div>
  );
}

function DecisionReceiptLine({ receipt }: { receipt: NonNullable<NoticeItem["decisionReceipt"]> }) {
  const t = useT();
  // tl2602 B: an ask whose turn was cancelled keeps a receipt with outcome "unanswered" — the title must NOT claim it
  // was answered (the row is the only user-visible trace the ask ever happened, so the wording is load- bearing). Eve
  // rything else keeps the old face.
  const titleKey = receipt.kind === "ask"
    ? (receipt.outcome === "unanswered" ? "notice.decisionReceiptAskUnanswered" : "notice.decisionReceiptAsk")
    : receipt.kind === "plan"
    ? "notice.decisionReceiptPlan"
    : receipt.kind === "recovery"
    ? "notice.decisionReceiptRecovery"
    : "notice.decisionReceiptTool";
  const outcomeKeys: Record<string, string> = {
    allow_once: "notice.decisionAllowOnce",
    allow_session: "notice.decisionAllowSession",
    allow_persistent: "notice.decisionAllowPersistent",
    deny: "notice.decisionDeny",
    start_execution: "notice.decisionStartExecution",
    revise_plan: "notice.decisionRevisePlan",
    exit_plan: "notice.decisionExitPlan",
    recovery_continue: "notice.decisionRecoveryContinue",
    recovery_continue_task: "notice.decisionRecoveryContinueTask",
    recovery_revise: "notice.decisionRecoveryRevise",
    answered: "notice.decisionAnswered",
    unanswered: "notice.decisionUnanswered",
  };
  const outcome = outcomeKeys[receipt.outcome]
    ? t(outcomeKeys[receipt.outcome] as never)
    : receipt.outcome || t("notice.decisionReceiptTitle");
  const showOutcome = receipt.kind !== "ask" || (receipt.outcome !== "answered" && receipt.outcome !== "unanswered");
  return (
    <div className="notice-line__decision-receipt">
      <span className="notice-line__decision-title">{t(titleKey as never)}</span>
      {showOutcome && <span className="notice-line__decision-outcome">{outcome}</span>}
      {receipt.tool && <code>{receipt.tool}</code>}
      {receipt.subject && <span className="notice-line__decision-subject">{receipt.subject}</span>}
    </div>
  );
}

// tl2602 B: the late-answer affordance for an ask row that ended unanswered. Lives on the receipt row (仓库 UI 硬规范: no
// new entry point / dialog / page — 补强既有载体). Submit calls AnswerUnansweredAskForTab which queues ONE follow-up into t
// he session inbox (durable; dispatched at a turn boundary — a running turn is never interrupted, the Go side enforce
// s that). Empty input is not submitted (the Go side requires a non-empty answer).
function LateAnswerForm({ tabId, askId, question }: { tabId: string; askId: string; question?: string }) {
  const t = useT();
  const [text, setText] = useState("");
  const [state, setState] = useState<"idle" | "sending" | "sent" | "error">("idle");
  const [errorMsg, setErrorMsg] = useState("");
  const canSend = state !== "sending" && state !== "sent" && text.trim() !== "";
  const submit = useCallback(async () => {
    const answer = text.trim();
    if (!answer || state === "sending" || state === "sent") return;
    setState("sending");
    try {
      await app.AnswerUnansweredAskForTab(tabId, askId, question ?? "", answer);
      setState("sent");
    } catch (error) {
      setState("error");
      setErrorMsg(error instanceof Error ? error.message : String(error));
    }
  }, [askId, question, state, tabId, text]);
  return (
    <div className="notice-line__late-answer">
      {state === "sent" ? (
        <div className="notice-line__late-answer-sent">{t("notice.lateAnswerSent")}</div>
      ) : (
        <>
          <input
            className="notice-line__late-answer-input"
            type="text"
            value={text}
            placeholder={t("notice.lateAnswerPlaceholder")}
            disabled={state === "sending"}
            onInput={(e) => setText((e.target as HTMLInputElement).value)}
            onKeyDown={(e) => { if (e.key === "Enter") void submit(); }}
          />
          <button className="btn btn--primary btn--small" type="button" disabled={!canSend} onClick={() => void submit()}>
            {t("notice.lateAnswerSend")}
          </button>
          {state === "error" && (
            <div className="notice-line__late-answer-error">{t("notice.askSubmitFailed", { error: errorMsg })}</div>
          )}
        </>
      )}
    </div>
  );
}

export function NoticeCard({ item, onAction, onAccept, onOpenVerification, onUndoCode, actionDisabled = false, tabId }: { item: NoticeItem; onAction?: () => void; onAccept?: () => void; onOpenVerification?: (summary: WireCompletionSummary) => void; onUndoCode?: (turn: number) => void; actionDisabled?: boolean; tabId?: string }) {
  const t = useT();
  const StatusIcon = item.level === "warn" ? TriangleAlert : Info;
  const ActionIcon = item.action === "view_versions" ? GitBranch : item.action === "open_changes" ? FileSearch : CirclePlay;
  const showVerification = item.variant === "completion" && Boolean(item.completionSummary && onOpenVerification);
  const result = item.variant === "completion" ? item.completionSummary : undefined;
  // 任务524: the turn-result notice must not squat on the conversation viewport. It defaults to a one-line summary (tit
  // le + files/± + checks); expanding is an explicit click, the verdict actions (undo/review) stay hidden while colla
  // psed, and a newer result (different key) starts collapsed again.
  const resultKey = result ? `${result.turnId ?? ""}:${result.checkpointTurn ?? ""}:${result.receipt?.diff?.id ?? ""}` : "";
  const [expandedKey, setExpandedKey] = useState<string | null>(null);
  const resultExpanded = Boolean(result) && expandedKey === resultKey;
  // tl2125: unapplied_steer notice 体接 clamp 折叠（14 估算行底门）——与 steer 气泡同一引导文本同一折叠口径（任务1066 共用 SteerGuidanceBody 的呈现一致 性延
  // 伸到折叠轨）；短文 DOM 不变（仅多一层无样式 msg-fold 容器）。
  const [noticeFoldExpanded, setNoticeFoldExpanded] = useState(false);
  const noticeFoldCandidate = item.code === "unapplied_steer" && shouldFoldLongMessage(item.text, USER_MSG_FOLD_LINE_THRESHOLD);
  const noticeFoldActive = noticeFoldCandidate && !noticeFoldExpanded;
  const showActions = Boolean((item.action && onAction) || onAccept || showVerification);
  // tl2144: 复制钮只挂普通文本分支——decisionReceipt（结构化回执行）与 unapplied_steer（SteerGuidanceBody asCardBottom 自带复制钮）不重复挂； completi
  // on 展开体是结构化摘要（TurnResultSummary），非本钮语义。 payload=正文+详情原文（报告场景：notice 里英文错误详情想贴出去—— detail 在折叠 details 里，一并进剪贴板）。
  const showNoticeCopy = !result && !item.decisionReceipt && item.code !== "unapplied_steer";
  const noticeCopyText = [item.text, item.detail].filter((part): part is string => part != null && part.trim() !== "").join("\n");
  const turn = result?.checkpointTurn;
  const actionsRow = showActions ? (
    <div className="notice-line__actions">
      {item.action && onAction ? (
        <button className="btn btn--primary btn--small" type="button" onClick={onAction} disabled={actionDisabled}>
          <ActionIcon size={13} aria-hidden="true" />
          <span>{item.action === "manual_continue" ? t("notice.manualContinue") : item.action === "recover_context" ? t("notice.protocolRecoveryAction") : item.action === "open_changes" ? t("notice.completionViewChanges") : item.action === "view_versions" ? t("recovery.inspectLineage") : item.action === "retry_reasoning_only" ? t("notice.reasoningOnlyRetry") : t("notice.deliveryIncompleteContinue")}</span>
        </button>
      ) : null}
      {showVerification ? (
        <button className="btn btn--secondary btn--small" type="button" onClick={() => item.completionSummary && onOpenVerification?.(item.completionSummary)}>
          <ClipboardCheck size={13} aria-hidden="true" />
          <span>{t("notice.completionViewVerification")}</span>
        </button>
      ) : null}
      {onAccept ? (
        <button className="btn btn--primary btn--small" type="button" onClick={onAccept}>
          <CheckCheck size={13} aria-hidden="true" />
          <span>{t("notice.deliveryIncompleteAccept")}</span>
        </button>
      ) : null}
    </div>
  ) : null;
  // tl2150 #10: notice 面统一 role=status——原仅 incomplete_read 挂载， 其余 notice（含 unapplied_steer/unapplied 引导块与 completion
  // 变体） 读屏听不出「这是条状态条目」。status = polite live region：初始渲染 不播报，运行中新到的 notice/引导块 polite 播报（TL2129 盘点 D10）。
  return (
    <div className={`notice-line notice-line--${item.level}${item.variant ? ` notice-line--${item.variant}` : ""}`} data-entrance={item.id} role="status">
      {!result && <StatusIcon className="notice-line__icon" size={14} aria-hidden="true" />}
      {/* tl2144: 划选通道——marker 挂可读区（含 title/正文/suggestion/详情），
          retention pointerdown 不再清选区；工具条经 MESSAGE_SELECTION_SELECTOR
          （.notice-line__text 既有项）弹出。 */}
      <div className="notice-line__text" data-transcript-selectable="message">
        {result ? (
          <>
            <button type="button" className="notice-line__summary-toggle" aria-expanded={resultExpanded} onClick={() => setExpandedKey(resultExpanded ? null : resultKey)}>
              {resultExpanded ? <ChevronDown className="notice-line__chevron" size={14} aria-hidden="true" /> : <ChevronRight className="notice-line__chevron" size={14} aria-hidden="true" />}
              <span className="notice-line__title">{t("notice.completionChangesTitle")}</span>
              <span className="notice-line__summary-change">{turnChangeText(result, t)}</span>
              <span className={`notice-line__summary-checks turn-result-summary__checks--${turnCheckState(result).status}`}>{turnCheckText(result, t)}</span>
            </button>
            {resultExpanded && (
              <div className="notice-line__expanded">
                <TurnResultSummary summary={result} />
                {/* tl2436: 尚待验证事项（gaps/risks）集中进结果卡展开层——
                    原先只在「查看检查详情」弹层里，首层收拢后这里成为卡内
                    一等行；空 gaps/risks 不渲染容器。 */}
                {((result.receipt?.gaps?.length ?? 0) > 0 || (result.receipt?.risks?.length ?? 0) > 0) && (
                  <div className="notice-line__pending">
                    <div className="notice-line__pending-title">{t("completion.pendingVerification")}</div>
                    <ul className="notice-line__pending-list">
                      {(result.receipt?.gaps ?? []).map((gap, index) => (
                        <li key={`g${index}:${gap.kind}`}>{gap.detail || t("completion.checkUnknown")}</li>
                      ))}
                      {(result.receipt?.risks ?? []).map((risk, index) => (
                        <li key={`r${index}`}>{risk}</li>
                      ))}
                    </ul>
                  </div>
                )}
                {result.receipt?.diff && result.receipt.diff.files.length > 0 && (
                  <TurnEditList
                    diff={result.receipt.diff}
                    turn={turn}
                    onReview={onAction || (showVerification ? () => result && onOpenVerification?.(result) : undefined)}
                    onUndoCode={onUndoCode}
                    undoDisabled={actionDisabled}
                  />
                )}
                {actionsRow}
              </div>
            )}
          </>
        ) : item.askRecord ? (
          <AskRecordLine record={item.askRecord} />
        ) : item.decisionReceipt ? (
          <div>
            <DecisionReceiptLine receipt={item.decisionReceipt} />
            {/* tl2602 B: the ask row is the ONLY trace of an ask that went
                unanswered — the late-answer form rides the same row so the
                user can still answer it. Needs a tab to deliver into; a row
                with no tab (history preview, host preview) stays a label. */}
            {item.decisionReceipt.kind === "ask" && item.decisionReceipt.outcome === "unanswered" && tabId && item.decisionReceipt.id ? (
              <LateAnswerForm tabId={tabId} askId={item.decisionReceipt.id} question={item.decisionReceipt.subject} />
            ) : null}
          </div>
        ) : (
          <>
            {item.title ? <div className="notice-line__title">{item.title}</div> : null}
            {/* 任务1066: unapplied_steer 复用 SteerGuidanceBody——与 steer 气泡同款形态（图片缩略图+复制按钮）。
                任务1091: 文字与附件上下分离（图片并排横排）；复制按钮保留卡片内右下（notice 块无独立 meta 行，1091 气泡/展开态按钮移出卡片不波及此处）。 */}
            {item.code === "unapplied_steer" ? (
              noticeFoldCandidate ? (
                <div className="notice-line__body notice-line__body--unapplied-steer">
                  <div
                    className={noticeFoldActive ? "msg-fold msg-fold--clamped" : "msg-fold"}
                    data-msg-fold={noticeFoldActive ? "clamped" : "open"}
                  >
                    <SteerGuidanceBody body={item.text} className="notice-line__text-body" asCardBottom />
                  </div>
                  <button
                    className="msg-fold__toggle"
                    type="button"
                    data-transcript-selection-ignore
                    aria-expanded={noticeFoldExpanded}
                    onClick={() => setNoticeFoldExpanded((value) => !value)}
                  >
                    <ChevronDown size={13} className={noticeFoldExpanded ? "msg-fold__chevron msg-fold__chevron--open" : "msg-fold__chevron"} />
                    <span>{noticeFoldExpanded ? t("msg.foldCollapse") : t("msg.foldExpand")}</span>
                  </button>
                </div>
              ) : (
                /* tl2125: 短文零包装（与改动前 DOM 逐字节一致，tl1066 形态钉不动）。 */
                <div className="notice-line__body notice-line__body--unapplied-steer">
                  <SteerGuidanceBody body={item.text} className="notice-line__text-body" asCardBottom />
                </div>
              )
            ) : (
              /* tl2145: 一般 notice 正文接技能徽章（tl2129 盘点 #4 / tl2124 延伸半边）——
                  host 引导与回执文本可能以已知技能命令开头。no-badge 时
                  InvocationRichText 原样返回字符串（单文本节点，DOM 逐字节一致）；
                  徽章道=tl2124 同一 metadata 白名单 leading-slash fallback
                  （context 由 Transcript.tsx 全 transcript 包裹；provider 外的
                  NoticePreviewPanel 落 context 默认空表=恒纯文本，天然零变化）。 */
              <div className="notice-line__body"><InvocationRichText text={item.text} /></div>
            )}
            {/* 任务1079：notice 的「怎么办」行——detail 上方常显、弱化样式；
                空值时不渲染（与改动前逐字一致）。 */}
            {item.suggestion ? (
              <div className="notice-line__suggestion">{item.suggestion}</div>
            ) : null}
          </>
        )}
        {!result && actionsRow}
        {item.detail ? (
          <details className="notice-line__details">
            <summary>{t("notice.details")}</summary>
            <div>{item.detail}</div>
          </details>
        ) : null}
      </div>
      {/* 任务998：未应用 steer 块等 notice 补时间戳（1012 三档）。
          任务1122: 时间戳统一「卡片下方」——从 .notice-line__text 内末尾
          移到 .notice-line 卡片之外的末尾（flex column 容器，卡片最末尾
          一行，与三类消息时间戳同一位置口径：卡片下方）。
          tl2144: 复制钮并入同一行（tl1639 steer/imSource 同款形态：时间戳+
          复制同行右对齐）；无复制钮的分支（decisionReceipt/unapplied_steer）
          保持原 notice-line__time 单元素形态，DOM 与改动前逐字节一致。 */}
      {!result && (showNoticeCopy ? (
        <div className="notice-line__meta" data-transcript-selection-ignore>
          <CardTime createdAt={item.createdAt} className="msg-meta__time" />
          <CopyButton text={noticeCopyText} label={t("msg.copy")} showInlineLabel={false} className="notice-line__copy" />
        </div>
      ) : (
        <CardTime createdAt={item.createdAt} className="notice-line__time" />
      ))}
    </div>
  );
}

// tl1350: host 协议消息折叠条。host 生成的协议/引导消息（session-context 信封、 压缩 briefing、reasoning-language 约束、feedback/回信 nudge、finali
// zation nudge 等英文长段）走 notice 通道进 transcript，此前全宽逐字铺开，一条就能 挤掉整屏对话。折叠条把占用压到默认一行（⚙ host context · 首行截断），点击 展开全文——任务 172
// 的「host 插话必须可见」契约保留，只是最小化占位 （任务书方案①+③；不采用方案②默认隐藏，可见性是 notice 通道的存在意义）。 命中判定在渲染器入口（isHostProtocolNoticeText），本组件只负责形态
// 。
export function HostProtocolNoticeCard({ item }: { item: NoticeItem }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const body = hostProtocolNoticeBody(item.text);
  const firstLine = (body.split("\n", 1)[0] ?? "").trim();
  return (
    <div className="notice-line notice-line--host-protocol" data-entrance={item.id}>
      <button
        type="button"
        className="host-protocol-bar"
        aria-expanded={open}
        title={t("notice.hostProtocolHint")}
        onClick={() => setOpen((v) => !v)}
      >
        <Cog size={12} className="host-protocol-bar__icon" aria-hidden="true" />
        <span className="host-protocol-bar__label">{t("notice.hostProtocolLabel")}</span>
        {!open && firstLine && <span className="host-protocol-bar__summary">{firstLine}</span>}
        <ChevronRight size={12} className={open ? "host-protocol-bar__chevron host-protocol-bar__chevron--open" : "host-protocol-bar__chevron"} aria-hidden="true" />
      </button>
      {/* tl2145×tl2144 并集解：展开态正文接技能徽章（tl2129 #4/tl2124 延伸半边
          ——no-badge 时 InvocationRichText 原样返回字符串 pre 单文本节点与接线
          前逐字节一致；徽章命中 span/徽章均 inline white-space:pre 继承不断行；
          折叠态摘要条保持纯文本不动）+tl2144 划选通道 marker 与展开态复制钮
          （折叠态默认视图零改动——一行紧凑条不变）。 */}
      {open && <pre className="host-protocol-bar__body" data-transcript-selectable="message"><InvocationRichText text={body} /></pre>}
      {open && (
        <div className="host-protocol-bar__meta" data-transcript-selection-ignore>
          <CopyButton text={body} label={t("msg.copy")} showInlineLabel={false} className="host-protocol-bar__copy" />
        </div>
      )}
      {/* tl2146: host 注入块补卡下时间戳——数据面 NoticeItem.createdAt 本就
          存在（live 走 emittedAt，水合 notice 行同一条 appendNoticeItem 通道），
          这里只补显示半边：与 NoticeCard 同一 CardTime、同一
          notice-line__time 卡下末尾位置口径。无 createdAt 的旧 notice 行
          CardTime 返回 null，卡面与改动前逐字节一致（破坏即红对偶钉在
          tl2146-card-timestamps）。 */}
      <CardTime createdAt={item.createdAt} className="notice-line__time" />
    </div>
  );
}

// tl1446-6: the failure-reason localization moved to lib/compactionEpisode.ts (tl2216 R2: the aborted-reason notice i
// n the reducer shares the same mapping — one truth source; import below). The exact-match contract is unchanged: clo
// sed-set reasons localize, unknown reasons render verbatim.

// tl1588: 压缩回合沉淀块的展示半边。形态三件套： ① rescue 人话行——最近的兜底动作（裁剪/续轮/中断）一句话说明，常显； ② <details> 详情区——内部状态逐条（时间 + 该 notice 本来的本地化文案
// + 技术细节），默认收起，点开才展开（验收②：不逐条刷 transcript）； ③ 无沉淀时整块不渲染——973/1147/1559 各代判例的卡面逐字节不变。 挂点：pending/failed/终局三态卡共用在同一卡元素内（
// pending/failed 是 flex 行，块以 flex-basis:100% 换行；终局卡是块流直接续在头按钮后）。
function CompactionEpisodeBlock({ notes }: { notes: readonly CompactionEpisodeNote[] }) {
  const t = useT();
  const rescue = episodeRescueLine(notes, t);
  return (
    <>
      {rescue ? <div className="compaction__rescue" role="status">{rescue}</div> : null}
      <details className="compaction__notes">
        <summary>{t("compaction.episodeNotes", { n: notes.length })}</summary>
        <div className="compaction__notes-list">
          {notes.map((note, i) => (
            <div className="compaction__note" key={`${note.at}:${i}`}>
              <CardTime createdAt={note.at} className="compaction__note-time" />
              <span className="compaction__note-label">{note.label}</span>
              {note.detail ? <span className="compaction__note-detail">{note.detail}</span> : null}
            </div>
          ))}
        </div>
      </details>
    </>
  );
}

// tl2105b 增量3: pending card 的分段悬浮卡——分几段/几段在压/每段长度/每段 进度。同一 .tooltip__thoughtcard 行族载体（CompactionMetricsCard 同款）， 不新造弹
// 层；无内容片段行，只有计数与状态。 tl2156: exported for the copy/width assertions (tl1689 CompactionMetricsCard same pattern — rende
// r the popover card directly; Tooltip label is hover-only). tl2370: 标题计数与明细同源一致——标题只数有效段（排除已拆父段），明细里 父段行保留为可追溯历史（已并入
// 子段 → 子段号），子段行标注所属父段；列表 本身来自后端的来源顺序（子段插在父段原位）。统计行（初始计划/运行时拆分/ 实际分段请求/合并/重试/复用/整次累计）读 stats/sessionStats，缺数据整块 不渲染（未知
// ≠0，绝不据段数推算请求）。
export function CompactionSegmentsCard({ segments, stats, sessionStats }: { segments: NonNullable<CompactionItem["segments"]>; stats?: CompactionItem["stats"]; sessionStats?: CompactionItem["sessionStats"] }) {
  const t = useT();
  const live = segments.filter((seg) => seg.status !== "split");
  const running = live.filter((seg) => seg.status === "running").length;
  const done = live.filter((seg) => seg.status === "done" || seg.status === "reused").length;
  const statusLabel = (status: string): string => {
    switch (status) {
      case "running": return t("compaction.segRunning");
      case "done": return t("compaction.segDone");
      case "split": return t("compaction.segSplit");
      case "reused": return t("compaction.segReused");
      default: return t("compaction.segPending");
    }
  };
  const childrenOf = (index: number): number[] => segments.filter((seg) => seg.parent === index).map((seg) => seg.index);
  const statRows: string[] = [];
  if (stats) {
    if ((stats.plannedSegments ?? 0) > 0) statRows.push(t("compaction.statPlanned", { n: stats.plannedSegments ?? 0 }));
    if ((stats.splitCount ?? 0) > 0) statRows.push(t("compaction.statSplits", { n: stats.splitCount ?? 0 }));
    if ((stats.segmentRequests ?? 0) > 0) statRows.push(t("compaction.statSegReqs", { n: stats.segmentRequests ?? 0 }));
    if ((stats.mergeRequests ?? 0) > 0) statRows.push(t("compaction.statMergeReqs", { n: stats.mergeRequests ?? 0 }));
    if ((stats.retryRequests ?? 0) > 0) statRows.push(t("compaction.statRetries", { n: stats.retryRequests ?? 0 }));
    if ((stats.reusedSegments ?? 0) > 0) statRows.push(t("compaction.statReused", { n: stats.reusedSegments ?? 0 }));
  }
  const sessionReqs = sessionStats ? (sessionStats.segmentRequests ?? 0) + (sessionStats.mergeRequests ?? 0) : 0;
  const sessionSegs = sessionStats?.plannedSegments ?? 0;
  const sessionRow = sessionStats && (sessionReqs > 0 || sessionSegs > 0)
    ? t("compaction.statSession", { segs: sessionSegs, reqs: sessionReqs })
    : "";
  // tl2156（用户报障四问之1+3）三点： ① 文案去 tokens 冗余（locale 三语同步）； ② 完成态输出用实测——Go 回填 provider completion tokens（tl2156 Go 半 segm
  // entDoneOutTokens），done 行走 segOutputDone 无「约/~」；其余 （含 reused——携带摘要只有估算形态，tl2370）保持「约」（估计口径）。 输入侧恒为 planner 体量估计（无实
  // 测替代），保留「约」——不把估计 标成实测（读数口径诚实）。 ③ 行挂 tooltip__segments-row 宽度约束类：长行 nowrap 的 min-content 会 撑破 .tooltip 的 320px 上限（
  // fixed 元素 min-content 优先于 max-width）， 文本溢出卡边与背景文案重叠（20261210 用户截图）。行内省略号截断， CSS 见 styles.css tl2156 块。悬浮卡是浮层，hover
  // 交互本身不动。
  return (
    <span className="tooltip__thoughtcard tooltip__thoughtcard--segments">
      <span className="tooltip__thoughtcard-row tooltip__segments-title">{t("compaction.segmentsTitle", { total: live.length, running, done })}</span>
      {statRows.length ? <span className="tooltip__thoughtcard-row tooltip__segments-row tooltip__segments-stats">{statRows.join(" · ")}</span> : null}
      {sessionRow ? <span className="tooltip__thoughtcard-row tooltip__segments-row tooltip__segments-stats">{sessionRow}</span> : null}
      {segments.map((seg) => (
        <span className="tooltip__thoughtcard-row tooltip__segments-row" key={seg.index}>
          #{seg.index} · {statusLabel(seg.status)}
          {seg.parent ? ` · ${t("compaction.segChildOf", { n: seg.parent })}` : ""}
          {seg.status === "split" && childrenOf(seg.index).length ? ` · ${t("compaction.segSplitTo", { a: childrenOf(seg.index)[0], b: childrenOf(seg.index)[1] })}` : ""}
          {seg.messages ? ` · ${t("compaction.segMessages", { n: seg.messages })}` : ""}
          {seg.tokens ? ` · ${t("compaction.segTokens", { n: formatTokens(seg.tokens) })}` : ""}
          {seg.outputTokens ? ` · ${t(seg.status === "done" ? "compaction.segOutputDone" : "compaction.segOutput", { n: formatTokens(seg.outputTokens) })}` : ""}
        </span>
      ))}
    </span>
  );
}

// tl2146: 压缩卡卡下墙钟锚行——失败卡（flex wrap 容器）里 flex-basis:100% 换行成独立一行；终局卡（块流容器）里是普通块行。内部时间元素走 msg-meta__time（steer/用户行卡下时间同
// 一内层类）。无 createdAt 返回 null——调用点零 DOM，卡面与改动前逐字节一致（破坏即红对偶）。
function CompactionTimeRow({ createdAt }: { createdAt: number | undefined }) {
  if (createdAt == null) return null;
  return (
    <div className="compaction__time" data-transcript-selection-ignore>
      <CardTime createdAt={createdAt} className="msg-meta__time" />
    </div>
  );
}

export function CompactionCard({ item, onFoldRefClick, segmentActive }: { item: CompactionItem; /** tl2023: #n 源位置点击回调（Transcript 层滚动接线）；缺省 = 纯文本展示（预览面/旧调用点零变化）。 */ onFoldRefClick?: (item: CompactionItem) => void; /** tl2134: 所在折叠段仍有在飞工作（压缩后思考续流/投影未切）。缺省 false——既有调用点/水合卡卡面逐字节不变。 */ segmentActive?: boolean }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const beginUserResize = useTranscriptUserResizeIntent();
  // tl1446-6: the failed card's reason localizes by exact match against the backend's closed reason set (internal/age
  // nt compactionFailureReason); unknown reasons keep the backend text verbatim (dual-track, M3 form). 任务 973: the pe
  // nding card is the user's primary compaction surface (the static「正在压缩对话…」block from the screenshot) — it now carri
  // es the same live readout as the fold header:「已 Xs · XX tokens · X t/s」, fed by CompactionProgress events plus the
  // compaction_started stamp. The 1s tick keeps the elapsed leg moving between events; resolved/failed cards (pending
  // =false) never start the interval.
  const now = useTick(item.pending);
  // tl2023: #n 源引用切分——钩子必须挂在本函数全部早退（pending/failed 分支） 之前：同一组件实例会从 pending 翻转到 resolved，早退后挂钩子会让钩子数 随分支变化（React 「Rend
  // ered fewer/more hooks」即崩）。折叠只在终局卡 展开（open）时消费，这里无条件计算、渲染处再门控。
  const refSegments = useMemo(() => (open ? splitFoldNoteRefs(item.summary) : null), [open, item.summary]);
  if (item.pending) {
    // 任务 1021: a multi-pass compression session shows its round —「压缩中（第 2 轮…）」— so the user never reads a mid-session
    // round as the final state. The round suffix appends to the chunk-progress label when both exist. tl2370: 阶段词收口——
    // 后端 stage 直述当前阶段（分段完成/合并中/待提交）， "segments"/缺省保持历史文案（分块压缩中 N/M）；进度读数（round+readout） 不动。只有真正跑过分段道的载荷才带 stage，legac
    // y 卡逐字节不变。
    const stageBase = (stage: string | undefined): string | null => {
      switch (stage) {
        case "segments_done": return t("compaction.stageSegmentsDone");
        case "merging": return t("compaction.stageMerging");
        case "committing": return t("compaction.stageCommitting");
        default: return null;
      }
    };
    const stageLabel = stageBase(item.stage);
    const base = stageLabel ?? ((item.total ?? 0) > 0 ? t("compaction.progress", { done: item.done ?? 0, total: (item.total ?? 0) }) : t("compaction.working"));
    const round = (item.pass ?? 0) > 1 ? t("compaction.round", { n: item.pass ?? 0 }) : "";
    const label = round ? `${base} ${round}` : base;
    const readout = compactionLiveReadout(item, now, t);
    // tl1588: 一行进度（头行）+ 一条人话兜底行 + 可展开详情区，全部收在 这一张卡里；头行文案与读数逐字节不变（973 精确串钉零回退）。
    const card = <div className="compaction compaction--pending compaction--episode" data-entrance={item.id} data-transcript-layout-variant="static"><ProcessCompactIcon size={12} /><span>{label + readout}</span>{item.segments?.length ? <span className="compaction__meta">{t("compaction.segmentsHoverHint")}</span> : null}{item.episodeNotes?.length ? <CompactionEpisodeBlock notes={item.episodeNotes} /> : null}</div>;
    // tl2105b 增量3: per-fragment hover popover（悬浮查看分段进度）——复用 终局卡指标的同一条 Tooltip 载体（ReactNode 直渲，不新造弹层），默认 视图零改动：无 segme
    // nts 的载荷（legacy/单发摘要）卡面逐字节不变。 tl2370: 计数行随 stats/sessionStats 进悬浮卡（缺数据整块不渲染）。
    return item.segments?.length ? <Tooltip side="top" label={<CompactionSegmentsCard segments={item.segments} stats={item.stats} sessionStats={item.sessionStats} />}>{card}</Tooltip> : card;
  }
  // 任务 867: a failed pass renders as its own visible card instead of the historical silent removal — the user sees wh
  // ich attempt failed and why, with the retry state carried by the next pending card on the same id.
  if (item.failed) {
    const attempt = item.attempt ?? 0;
    // tl1648 失败卡事实行（缺口d）：fold_installed=false 明示「本次未安装任何 压缩，上下文读数不会下降」（20261116 14:50 现场用户误读「明明成功了」 的直接根源）；lastSucces
    // sAt 有值时补「上次成功压缩」时间锚，让「读数 为何不降」有对照。两行都挂 compaction__meta，随卡常驻转录。
    const showNoFold = item.foldInstalled === false;
    // tl2157: the failed card keeps the pass's per-fragment facts — the same hover popover the pending card used, so「
    // 15/15 全部完成」stays visible after the flip instead of vanishing with the pending state（信息不丢）. err_type 一行可展开（验收②）：
    // summary 行=封闭错误分类 token（遥测 err_type= 同源），展开体=失败原因技术串原文（双轨：上方 meta 行是本地 化文案，这里是 verbatim 轨）。两腿都是可选字段：legacy/水合旧载荷
    // 不携带 时整腿不渲染，卡面与改动前逐字节一致。
    const failedBody = (
      <div className="compaction compaction--failed compaction--episode" data-entrance={item.id} data-transcript-layout-variant="static" role="status">
        <ProcessCompactIcon size={12} />
        <span>{attempt > 0 ? t("compaction.failedAttempt", { n: attempt }) : t("compaction.failed")}</span>
        {/* 一行失败原因（验收①）：tl1446-6 本地化 reason，未知原因原文保留。 */}
        {item.reason ? <span className="compaction__meta">{localizedCompactionFailureReason(t, item.reason)}</span> : null}
        {showNoFold ? <span className="compaction__meta compaction__meta-line">{t("compaction.failedNoFold")}</span> : null}
        {item.segments?.length ? <span className="compaction__meta compaction__meta-line">{t("compaction.segmentsHoverHint")}</span> : null}
        {item.lastSuccessAt ? (
          <span className="compaction__meta compaction__meta-line">
            {t("compaction.failedLastSuccess")}
            <CardTime createdAt={item.lastSuccessAt} className="compaction__meta-time" />
          </span>
        ) : null}
        {item.errType ? (
          <details className="compaction__notes" data-errtype={item.errType}>
            <summary>{t("compaction.errTypeLabel", { errType: item.errType })}</summary>
            {item.reason ? <div className="compaction__note"><span className="compaction__note-detail">{item.reason}</span></div> : null}
          </details>
        ) : null}
        {item.episodeNotes?.length ? <CompactionEpisodeBlock notes={item.episodeNotes} /> : null}
        {/* tl2146: 失败卡的卡下墙钟锚（本次尝试的 started 时刻）——与终局卡同一
            compaction__time 行，回答「这次失败的压缩在几点」。无 createdAt
            （旧水合卡/legacy 载荷）不渲染，卡面与改动前逐字节一致。 */}
        <CompactionTimeRow createdAt={item.createdAt} />
      </div>
    );
    // tl2157: 分段悬浮腿与 pending 卡同一条 Tooltip 载体（tl2105b 先例）； 无 segments 的载荷（legacy/单发摘要）直接渲染裸卡，形态不变。 tl2370: 计数行随 stats/
    // sessionStats 进悬浮卡——「15/15 段完成、31 次 发送、合并失败」读数与段数不混淆。
    return item.segments?.length ? <Tooltip side="top" label={<CompactionSegmentsCard segments={item.segments} stats={item.stats} sessionStats={item.sessionStats} />}>{failedBody}</Tooltip> : failedBody;
  }
  // tl1689: 终局卡 hover 指标——对标 tl1671 思考指标卡，同一条 Tooltip 载体 （ReactNode 直渲，不新造弹层）。有任一可显数据行（耗时/吞吐/摘要输出/ 释放量/摘要输入）才挂 Toolti
  // p（判定收口在 compactionHasMetrics）； 卡面文本零变化（973 精确串钉不受影响：Tooltip 只在 hover 时渲染 label）。 只有 messages 的水合卡不挂——那个数字卡面上已有。
  const hasMetrics = compactionHasMetrics(item);
  // tl2023: 折叠地图最小形态——笔记全文里的 #n 源位置（tl1992 E7 产出面） 渲染为可点按钮，点击经 onFoldRefClick 滚动到本折原文段。接线存在且笔记 确有引用时才启用；无回调（预览面）或无引用（
  // 全量压缩摘要、旧会话）时 卡面与改动前逐字节一致（collapsed 态恒零变化——hint 只在展开体内）。
  const foldMapLive = Boolean(onFoldRefClick && refSegments?.some((segment) => segment.kind === "ref"));
  const head = (
    <button type="button" className="compaction__head" onClick={() => { beginUserResize(); setOpen((v) => !v); }} aria-expanded={open}>
      <ProcessCompactIcon size={12} />
      {/* tl2134: the terminal copy only once the episode has settled — while
          the segment still streams (post-compaction thinking in flight), the
          head keeps the intermediate「压缩中」title. Undefined segmentActive
          (preview surfaces / hydrated cards / old callers) keeps the
          historical byte-identical face. */}
      <span>{segmentActive ? t("context.windowStatusCompacting") : t("compaction.title")}</span>
      {/* 任务 1021: the terminal card names the session's total pass count when
          more than one round ran, so「已压缩」reads as the SESSION's result. */}
      <span className="compaction__meta">{t("compaction.messages", { n: item.messages })}{(item.pass ?? 0) > 1 ? ` · ${t("compaction.rounds", { n: item.pass ?? 0 })}` : ""}{item.trigger ? ` · ${item.trigger}` : ""}</span>
      <ChevronRight className={open ? "compaction__chevron--open" : ""} size={12} />
    </button>
  );
  return (
    <div className="compaction compaction--episode" data-entrance={item.id} data-transcript-layout-variant={open ? "compaction-expanded" : "compaction-collapsed"}>
      {/* tl2370: 摘要缺尾——ok 终局但合并输出被 provider 截断降级（tl2120r3 L3①
          尾标记），明示「缺尾」防止读作完整已应用。无标记（false/undefined）
          零渲染，卡面与改动前逐字节一致。 */}
      {item.summaryTruncated ? <div className="compaction__rescue" role="status">{t("compaction.summaryTruncatedRow")}</div> : null}
      {hasMetrics ? <Tooltip side="top" label={<CompactionMetricsCard item={item} />}>{head}</Tooltip> : head}
      {/* tl2144: 展开摘要接划选通道（marker 在 pre 上）+ 复制钮并入展开区
          末尾——折叠态默认视图零改动；payload=summary 原文（#n 源引用分段
          与纯文本两形态同一原文）。 */}
      {open && (
        foldMapLive ? (
          <>
            <div className="compaction__foldmap-hint">{t("compaction.foldMapHint")}</div>
            <pre className="compaction__body" data-transcript-selectable="message">
              {refSegments!.map((segment, i) =>
                segment.kind === "text"
                  ? <span key={i}>{segment.text}</span>
                  : <button key={i} type="button" className="compaction__ref" data-fold-ref={segment.n} title={t("compaction.foldMapRefTitle", { n: segment.n })} aria-label={t("compaction.foldMapRefTitle", { n: segment.n })} onClick={() => onFoldRefClick?.(item)}>#{segment.n}</button>,
              )}
            </pre>
          </>
        ) : (
          <pre className="compaction__body" data-transcript-selectable="message">{item.summary}</pre>
        )
      )}
      {open && (
        <div className="compaction__copyrow" data-transcript-selection-ignore>
          <CopyButton text={item.summary} label={t("msg.copy")} showInlineLabel={false} className="compaction__copy" />
        </div>
      )}
      {/* tl1588: 终局卡继承的回合详情——压缩结束后仍可展开查证。 */}
      {item.episodeNotes?.length ? <CompactionEpisodeBlock notes={item.episodeNotes} /> : null}
      {/* tl2146（tl2129 #5）：终局卡卡下墙钟锚——「这次压缩在几点」的显示半边
          （tl2129 用户场景：翻历史只有回合尾 doneAt 一个锚点，段内无法对时刻）。
          数据源=CompactionItem.createdAt（started 同刻内存戳 live 形态 / wire
          HistoryMessage.createdAt 透传的水合形态，双形态可选字段只加不改，不进
          持久化、sidecar 零变化——迁移/回退说明见交付报告）。无 createdAt
          （旧水合卡/legacy 载荷）不渲染，卡面与改动前逐字节一致。pending 卡
          不挂（进行中已有「已 Xs」活读数锚，卡面零变化）。 */}
      <CompactionTimeRow createdAt={item.createdAt} />
    </div>
  );
}
