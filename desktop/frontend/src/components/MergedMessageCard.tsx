// tl2108: the drain-merged injection presentation, shared by BOTH transcript
// entities that can carry a merged body — the user row (UserMessage, task 258)
// and the ↪ steer notice (SteerCard, tl2108). 任务758 established the "one
// delivery text, one presentation" rule for collab bodies; a merged body had
// the same split: UserMessage folded it into a 合并消息 ×N title bar while
// SteerCard rendered the full wall of text (the 20261208 15:21 现场 — a
// mid-turn steer consumed the merged carrier, the notice bubble showed every
// segment verbatim, and none of the UserMessage fold rails ever ran). Both
// faces now parse and render through this one module so the presentation
// cannot drift again.
//
// The parser is display-only: it never mutates what the model reads.

import { useState } from "react";
import { ChevronDown } from "lucide-react";
import { useT } from "../lib/i18n";
// tl2124: 展开分段接技能徽章——与 tl1947 用户行、tl2124 steer 面同一提取器
// 与同一 InvocationBadge（面 B）。折叠标题行保持纯文本（tl2108 语义：默认
// 折叠态只露「[合并消息 ×N] + 展开提示」机械计数行，徽章挂分段级——分段
// 才是「一条原始消息」，徽章标识的是该条消息内的技能指令；标题行加徽章
// 需要在折叠态解析全部分段并动 Go golden 字节契约面，违背最小面）。
import { InvocationRichText } from "./InvocationRichText";

export type MergedMessage = { title: string; count: number; segments: { header: string; body: string }[] };
const MERGED_TITLE_RE = /^\[合并消息 ×(\d+)\]$/;
const MERGED_SEGMENT_PREFIX = "── 合并自 inbox 条目 ";

export function parseMergedMessage(text: string): MergedMessage | null {
  const normalized = text.replace(/^[\uFEFF\u200B]+/, "");
  const firstBreak = normalized.search(/\r?\n/);
  const title = (firstBreak < 0 ? normalized : normalized.slice(0, firstBreak)).trim();
  const match = MERGED_TITLE_RE.exec(title);
  if (!match) return null;
  const rest = firstBreak < 0 ? "" : normalized.slice(firstBreak);
  const segments: { header: string; body: string[] }[] = [];
  for (const line of rest.split(/\r?\n/)) {
    if (line.startsWith(MERGED_SEGMENT_PREFIX)) {
      segments.push({ header: line.trim(), body: [] });
    } else if (segments.length > 0 && line.trim()) {
      segments[segments.length - 1].body.push(line);
    }
  }
  // Task 1106: a carrier that re-entered a merge group (failed admission kept
  // it queued holding a merged body) produced NESTED merged bodies — the old
  // title and segment headers survived verbatim inside a member's body. Flatten
  // them for display: a segment whose body parses as a merged message is a
  // carrier shell, so it is replaced by the originals it carried.
  const flat: { header: string; body: string }[] = [];
  for (const segment of segments) {
    const inner = parseMergedMessage(segment.body.join("\n"));
    if (inner) {
      flat.push(...inner.segments);
      continue;
    }
    flat.push({ header: segment.header, body: segment.body.join("\n") });
  }
  return {
    title,
    count: flat.length,
    segments: flat,
  };
}

export function MergedMessageBody({ merged }: { merged: MergedMessage }) {
  const t = useT();
  const [expanded, setExpanded] = useState(false);
  return (
    <div className="msg-merged">
      <button
        className="msg-merged__head"
        type="button"
        aria-expanded={expanded}
        aria-label={expanded ? t("msg.mergedCollapse") : t("msg.mergedExpand", { n: merged.count })}
        onClick={() => setExpanded((value) => !value)}
      >
        <ChevronDown size={14} className={expanded ? "msg-merged__chevron msg-merged__chevron--open" : "msg-merged__chevron"} />
        <span className="msg-merged__title">{merged.title}</span>
        <span className="msg-merged__hint">{expanded ? t("msg.mergedCollapse") : t("msg.mergedExpand", { n: merged.count })}</span>
      </button>
      {expanded && (
        <div className="msg-merged__body">
          {merged.segments.length === 0
            ? null
            : merged.segments.map((segment, index) => (
              <div className="msg-merged__segment" key={`${segment.header}:${index}`}>
                <div className="msg-merged__segment-head">{segment.header}</div>
                {/* tl2124 面 B: 分段正文接技能徽章（no-badge 时原样返回文本，
                    与改动前 DOM 一致）。成员正文是 Go mergeInboxEnvelope 逐字
                    拼接的原始投递文本，slash 形态只在文本里（结构化
                    envelope.Invocations 合并时仅保留 first 且前端 UI 契约不
                    读），徽章走 metadata 白名单 leading-slash fallback。 */}
                {segment.body && <div className="msg__text"><InvocationRichText text={segment.body} /></div>}
              </div>
            ))}
        </div>
      )}
    </div>
  );
}
