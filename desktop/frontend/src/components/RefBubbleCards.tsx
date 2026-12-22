// tl2413（批 B）R1：气泡内引用卡。复用附件区（msg-attachments）的布局、
// 图标尺寸、选区排除与菜单外观，数据类型独立（RefBubbleCard，不伪造 path
// 塞进文件数组）。行为边界（R1/R7 non-goals）：
//   - 点击卡面不跳转、不打开、不读盘；只显式复制（按钮，键盘可达）；
//   - 卡面与复制取原值（批 A 的 `@` 编码不进卡面）；
//   - data-transcript-selection-ignore：框选和复制消息不多出卡片标签；
//   - 窄栏标题截断、编号保持完整（CSS 处理，编号在独立列）。

import { MessageSquare, Folder, FolderOpen, Building2, ScrollText, Copy } from "lucide-react";
import { useT } from "../lib/i18n";
import { useToast } from "../lib/toast";
import type { RefBubbleCard } from "../lib/refSummary";

function kindIcon(kind: RefBubbleCard["kind"]) {
  switch (kind) {
    case "session": return <MessageSquare size={16} />;
    case "topicGroup": return <Folder size={16} />;
    case "project": return <Building2 size={16} />;
    case "projectGroup": return <FolderOpen size={16} />;
    case "transcript": return <ScrollText size={16} />;
  }
}

export function RefBubbleCards({ cards }: { cards: RefBubbleCard[] }) {
  const t = useT();
  const { showToast } = useToast();
  if (cards.length === 0) return null;
  const copyCard = async (card: RefBubbleCard) => {
    if (!card.copyValue) return;
    try {
      await navigator.clipboard.writeText(card.copyValue);
      showToast(t("msg.refCardCopied"), "info");
    } catch {
      showToast(t("msg.refCardCopyFailed"), "warn");
    }
  };
  // A32（R5）：附带对话卡的三态文案在渲染层单一出处——「已附带 N 条对话
  // 消息」（N=实际纳入数，截断如实标注可能未含全部）/「无可用对话内容」
  // （零条不写「会话为空」）/「读取失败，未附带内容」。
  const transcriptSubtitle = (card: RefBubbleCard): string => {
    if (card.transcriptState === "failed") return t("msg.refCardAttachedFailed");
    if (card.transcriptState === "empty") return t("msg.refCardAttachedEmpty");
    const n = card.attachedCount ?? 0;
    return t("msg.refCardAttached", { n }) + (card.truncated ? t("msg.refCardAttachedTruncatedNote") : "");
  };
  return (
    <div className="msg-attachments msg-refcards" aria-label={t("msg.refCards")} data-transcript-selection-ignore>
      {cards.map((card, index) => (
        <div
          className={`msg-attachment msg-refcard msg-refcard--${card.kind}`}
          key={`${card.slot ?? "t"}:${card.kind}:${index}`}
          title={card.subtitle}
        >
          <span className="msg-refcard__slot" aria-hidden="true">{card.slot !== undefined ? `{${card.slot}}` : ""}</span>
          <span className={`msg-attachment__icon msg-refcard__icon msg-refcard__icon--${card.kind}`} aria-hidden="true">
            {kindIcon(card.kind)}
          </span>
          <span className="msg-attachment__main">
            <span className="msg-attachment__name">{card.title}</span>
            <span className="msg-attachment__meta">{card.kind === "transcript" ? transcriptSubtitle(card) : card.subtitle}</span>
          </span>
          {card.copyValue && (
            <button
              className="msg-refcard__copy"
              type="button"
              aria-label={t("msg.refCardCopy", { target: card.slot !== undefined ? `{${card.slot}} ${card.title}` : card.title })}
              onClick={(event) => {
                event.stopPropagation();
                void copyCard(card);
              }}
            >
              <Copy size={13} />
            </button>
          )}
        </div>
      ))}
    </div>
  );
}
