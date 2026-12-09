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
//
// tl2143: 合并卡三面补接来源名解析——标题来源摘要 / 分段头 `collab:sc_…`→会话名
// + 条目 UUID 缩写前 8 位 / 成员正文 raw header 剥除为人话化路由行。全部复用
// 既有机制（任务462 collabContactNames 显示层名字管线 + 任务758
// collabAsImSource 投递形态判定），不造新机制、不动投递文本（模型侧 id 稳定
// 是设计，462 口径）。合并三档（off/same_sender/all，mergeGroupFor）机制不动
// 只适配渲染：same_sender 各段同源 → 单名标题；all 段来源互异 → 多名标题，
// 且每段头各自解析本段 Source；off 无合并卡，不涉及。

import { useCallback, useMemo, useState } from "react";
import { ChevronDown } from "lucide-react";
import { useT } from "../lib/i18n";
// tl2124: 展开分段接技能徽章——与 tl1947 用户行、tl2124 steer 面同一提取器
// 与同一 InvocationBadge（面 B）。折叠标题行保持纯文本（tl2108 语义：默认
// 折叠态只露「[合并消息 ×N] + 展开提示」机械计数行，徽章挂分段级——分段
// 才是「一条原始消息」，徽章标识的是该条消息内的技能指令；标题行加徽章
// 需要在折叠态解析全部分段并动 Go golden 字节契约面，违背最小面）。
import { InvocationRichText } from "./InvocationRichText";
// tl2143: 名字解析（任务462）与投递形态判定（任务758）——合并卡三面与单条
// 卡共用同一管线，降级/hover 契约不另起一份。
import { collabDisplayLabel, useCollabContactNames } from "../lib/collabContactNames";
import { collabAsImSource } from "../lib/collabMessage";
// tl2151: 逐段继承单条渲染道——复制钮（tl2144）、时间戳（tl2146 CardTime，
// 本件平移成独立模块避免与 TranscriptCards 成环）、逐段折叠门（tl2125
// shouldFoldLongMessage 单一真相源）与首行预览（705/811 摘要条同构）。
import { CopyButton } from "./CopyButton";
import { CardTime } from "./CardTime";
import { firstDisplayLine, shouldFoldLongMessage } from "../lib/messageFold";

export type MergedMessage = { title: string; count: number; segments: { header: string; body: string }[] };

// tl2151: 结构化 segments 元数据（Go mergeInboxEnvelope 的
// Extra["mergedSegmentsV1"] JSON，经 user_input wire 事件 mergedSegments 键
// 随行）。字段与 Go mergedSegmentMetaV1 一一对应；展平叶段（task 1106
// 载体重合并）只带 id/source——intent/createdAtMs 原队列行已删不可恢复，
// Go 侧零值省略，消费侧逐字段降级，不假造。
export type MergedSegmentMetaV1 = { id?: string; source?: string; intent?: string; createdAtMs?: number };

/**
 * tl2151: 两形态兼容读口（tl2147 Body 先例同款）——有结构化 stamp（新数据，
 * 活到 user_input 事件或 ledger replay 随行）返回元数据数组；历史行/旧存量/
 * 解析失败返回 null，合并卡走既有拆文本路径（渲染逐字节同 tl2151 前）。
 */
export function parseMergedSegmentsV1(raw: string | undefined): MergedSegmentMetaV1[] | null {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed) || parsed.length === 0) return null;
    return parsed.filter((entry): entry is MergedSegmentMetaV1 => typeof entry === "object" && entry !== null);
  } catch {
    return null;
  }
}

const MERGED_TITLE_RE = /^\[合并消息 ×(\d+)\]$/;
const MERGED_SEGMENT_PREFIX = "── 合并自 inbox 条目 ";
// tl2143: segment header 的收尾与来源引子——与 Go writer/reader 同字面
// （internal/control/inbox_merge.go mergedSegmentHeaderSuffix/SourceSep），
// 双真相源禁漂移由 tl2108 golden 契约测试钉住。
const MERGED_SEGMENT_SUFFIX = " ──";
const MERGED_SEGMENT_SOURCE_SEP = "（来源 ";
const COLLAB_SOURCE_PREFIX = "collab:";
// tl2143: 分段头条目 id 的显示位——inbox UUID 缩写前 8 位，全量留 hover。
const SEGMENT_ID_DISPLAY_CHARS = 8;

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

// tl2143: decode one segment header into the member item id + optional
// provenance — the display-side twin of Go parseMergedSegmentHeader
// (internal/control/inbox_merge.go): 「── 合并自 inbox 条目 <id>（来源 <src>） ──」
// or 「── 合并自 inbox 条目 <id> ──」. parseMergedMessage only feeds real
// segment headers here, so null is defensive (odd lines render verbatim).
export function parseMergedSegmentMeta(header: string): { id: string; source: string } | null {
  let rest = header.trim();
  if (!rest.startsWith(MERGED_SEGMENT_PREFIX)) return null;
  rest = rest.slice(MERGED_SEGMENT_PREFIX.length);
  if (rest.endsWith(MERGED_SEGMENT_SUFFIX)) {
    rest = rest.slice(0, rest.length - MERGED_SEGMENT_SUFFIX.length);
  } else if (rest.endsWith("──")) {
    // task258 时代的 fixture 写过无前导空格的 `…）──`；Go writer 字节恒带
    // 空格，这里的宽容只影响显示重建，不碰解析契约（tl2108 golden 面不动）。
    rest = rest.slice(0, rest.length - 2);
  }
  let source = "";
  const sepAt = rest.indexOf(MERGED_SEGMENT_SOURCE_SEP);
  if (sepAt >= 0) {
    source = rest.slice(sepAt + MERGED_SEGMENT_SOURCE_SEP.length);
    if (source.endsWith("）")) source = source.slice(0, -1);
    rest = rest.slice(0, sepAt);
  }
  const id = rest.trim();
  return id ? { id, source } : null;
}

// tl2143: 来源 → 显示名。collab 来源剥 `collab:` 前缀走任务462 名字解析
// （缓存有名字用名字，查不到降级截短 id，绝不空白）；其余来源（如 desktop）
// 本就人类可读，原样透出。
export function collabSourceLabel(source: string, label: (contactId: string) => string): string {
  if (!source.startsWith(COLLAB_SOURCE_PREFIX)) return source;
  return label(source.slice(COLLAB_SOURCE_PREFIX.length));
}

// tl2143: hover 用全量形态——collab 来源还原 `contact_id=<id>`（与单条卡
// im-source-card__meta 的 title 契约同款），其余来源原样。
function sourceHoverId(source: string): string {
  return source.startsWith(COLLAB_SOURCE_PREFIX)
    ? `contact_id=${source.slice(COLLAB_SOURCE_PREFIX.length)}`
    : source;
}

// tl2151: 结构化卡片渲染体。segmentsMeta 非 null（wire mergedSegments 在）
// 即结构化路径：逐段继承单条渲染道——foot 行（CardTime 时间戳 + CopyButton
// 段正文复制）与逐段折叠（tl2125 shouldFoldLongMessage 单一真相源，摘要条
// 轨=首行+展开钮，内容离 DOM）。segmentsMeta 为 null（历史行/旧存量/解析
// 失败）时整卡走既有拆文本路径——渲染逐字节同 tl2151 前（破坏即红对偶①钉）。
// 逐段降级：结构化卡内查不到元数据的段（异常形态防御）按旧式样渲染。
const NO_SEGMENTS_EXPANDED: ReadonlySet<string> = new Set();

export function MergedMessageBody({ merged, segmentsMeta }: { merged: MergedMessage; segmentsMeta?: MergedSegmentMetaV1[] | null }) {
  const t = useT();
  const [expanded, setExpanded] = useState(false);
  // tl2143: 任务462 名单缓存订阅——名字与降级形态和单条卡同一管线（TTL 15s，
  // 改名最迟一个 TTL 窗口收敛；名单变化经订阅推送就地重渲染，合并面同守）。
  const contactNames = useCollabContactNames();
  const label = useCallback(
    (contactId: string) => contactNames.get(contactId.trim()) || collabDisplayLabel(contactId),
    [contactNames],
  );
  // tl2151: 段 id → 结构化元数据（同 id 取首个；Go 侧 stamp 与段列表同源
  // 同序，这里的防御只对异常数据兜底）。
  const segmentMetaById = useMemo(() => {
    const map = new Map<string, MergedSegmentMetaV1>();
    for (const entry of segmentsMeta ?? []) {
      if (typeof entry.id === "string" && entry.id && !map.has(entry.id)) map.set(entry.id, entry);
    }
    return map;
  }, [segmentsMeta]);
  // tl2151: 逐段折叠态——键=段 React key（header:index，与容器键同构造）。
  const [segExpandedKeys, setSegExpandedKeys] = useState<ReadonlySet<string>>(NO_SEGMENTS_EXPANDED);
  const toggleSegExpanded = useCallback((key: string) => {
    setSegExpandedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }, []);
  // tl2143 标题面: 按 raw source 去重（段序取首个出现序）。单来源（same_sender
  // 档形态）→「… · 来自 <名>」；多来源（all 档）→「… · 来自 <名1>、<名2> 等
  // N 个会话」——列前 2 名防标题过长，N=去重来源数。无来源段（旧存量或无
  // Source 条目）不参与；全无来源时摘要缺省，标题与 tl2143 前逐字节一致。
  // hover title 与单条卡 meta 行同契约：collab 来源还原 contact_id 全量。
  const titleSource = useMemo(() => {
    const seen = new Map<string, string>();
    for (const segment of merged.segments) {
      const meta = parseMergedSegmentMeta(segment.header);
      if (!meta || !meta.source || seen.has(meta.source)) continue;
      seen.set(meta.source, collabSourceLabel(meta.source, label));
    }
    if (seen.size === 0) return null;
    const names = [...seen.values()];
    const hover = [...seen.keys()].map(sourceHoverId).join(" → ");
    if (seen.size === 1) {
      return { text: t("msg.mergedFrom", { name: names[0] }), hover };
    }
    return {
      text: t("msg.mergedFromMany", { name1: names[0], name2: names[1], count: seen.size }),
      hover,
    };
  }, [merged.segments, label, t]);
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
        {/* tl2143 标题面: 来源摘要缀在机械计数标题之后——标题本体（golden
            契约的 [合并消息 ×N] 字节形态）不动，摘要是有来源才出现的增额。 */}
        {titleSource && <span className="msg-merged__title-source" title={titleSource.hover}>{titleSource.text}</span>}
        <span className="msg-merged__hint">{expanded ? t("msg.mergedCollapse") : t("msg.mergedExpand", { n: merged.count })}</span>
      </button>
      {expanded && (
        <div className="msg-merged__body">
          {merged.segments.length === 0
            ? null
            : merged.segments.map((segment, index) => {
                // tl2143 分段头面: 「collab:sc_…」→ 会话名、inbox 条目 UUID
                // 缩写前 8 位；hover（title）保全量 raw header——完整 UUID 与
                // 完整来源 id 都在（462/758 hover 契约）。解析不了的行原样
                // 透出，永不因解析丢字。all 档各段 Source 互异，这里逐段解析
                // 本段来源（same_sender 档同名重复出现，段头各自如实）。
                const meta = parseMergedSegmentMeta(segment.header);
                const headText = meta
                  ? `${MERGED_SEGMENT_PREFIX}${meta.id.slice(0, SEGMENT_ID_DISPLAY_CHARS)}${meta.source ? `${MERGED_SEGMENT_SOURCE_SEP}${collabSourceLabel(meta.source, label)}）` : ""}${MERGED_SEGMENT_SUFFIX}`
                  : segment.header;
                // tl2143 正文头面: 成员正文是原始投递文本时（任务758 形态，
                // Go 逐字拼接的 stamping），首行 raw header
                // `[跨会话消息] 来自 contact_id=…` 剥除，人话化为与单条卡
                // msg.collabRoute 同款路由行（hover 同单条 meta 行全量契约）；
                // 非投递形态正文原样（tl2124 徽章轨消费的 text 随之切换——
                // 剥头后的正文与单条卡呈现同一份内容）。
                const memberCollab = segment.body ? collabAsImSource(segment.body) : null;
                // tl2151: 渲染正文（剥头后）——逐段折叠门量它、复制钮拷它、
                // 时间/折叠都挂它。降级路径（segMeta 缺）三件全不出现。
                const displayBody = memberCollab ? memberCollab.text : segment.body || "";
                const segMeta = meta?.id ? segmentMetaById.get(meta.id) : undefined;
                const segFoldKey = `${segment.header}:${index}`;
                const segFoldable = Boolean(segMeta) && displayBody !== "" && shouldFoldLongMessage(displayBody);
                const segFolded = segFoldable && !segExpandedKeys.has(segFoldKey);
                return (
                  <div className="msg-merged__segment" key={segFoldKey}>
                    <div className="msg-merged__segment-head" title={segment.header}>{headText}</div>
                    {segment.body && (
                      <>
                        {memberCollab && (
                          <div
                            className="msg-merged__segment-route"
                            data-transcript-selection-ignore
                            title={[memberCollab.sender, memberCollab.chat]
                              .filter(Boolean)
                              .map((id) => `contact_id=${id.trim()}`)
                              .join(" → ") || undefined}
                          >
                            {t("msg.collabRoute", { from: label(memberCollab.sender), to: label(memberCollab.chat) })}
                          </div>
                        )}
                        {segFolded ? (
                          /* tl2151: 折叠态=首行+展开钮（705/811 摘要条轨同构，
                              内容离 DOM）。发送人信息已在段头行，摘要条不重复。 */
                          <div className="msg-merged__segment-folded">
                            <span className="msg-merged__segment-preview">{firstDisplayLine(displayBody)}</span>
                            <button
                              type="button"
                              className="msg-merged__segment-toggle"
                              aria-expanded={false}
                              onClick={() => toggleSegExpanded(segFoldKey)}
                            >
                              <ChevronDown size={13} />
                              {t("msg.collabFoldExpand")}
                            </button>
                          </div>
                        ) : (
                          <>
                            {/* tl2124 面 B: 分段正文接技能徽章（no-badge 时原样返回文本，
                                与改动前 DOM 一致）。成员正文是 Go mergeInboxEnvelope 逐字
                                拼接的原始投递文本，slash 形态只在文本里（结构化
                                envelope.Invocations 合并时仅保留 first 且前端 UI 契约不
                                读），徽章走 metadata 白名单 leading-slash fallback。 */}
                            <div className="msg__text"><InvocationRichText text={displayBody} /></div>
                            {segFoldable && (
                              <button
                                type="button"
                                className="msg-merged__segment-toggle"
                                aria-expanded={true}
                                data-expanded="true"
                                onClick={() => toggleSegExpanded(segFoldKey)}
                              >
                                <ChevronDown size={13} />
                                {t("msg.collabFoldCollapse")}
                              </button>
                            )}
                          </>
                        )}
                        {segMeta && (
                          /* tl2151: foot 行=时间戳+复制（与单条卡
                              .im-source-card__time-row 同构——卡片右下弱化行，
                              tl1639 同行右对齐契约）。时间取结构化 createdAtMs
                              （成员 enqueue 墙钟——desktop 来源段也有，文本派生
                              路径唯一拿不到的字段）；复制拷剥头后正文（与单条卡
                              source.text 契约一致）。行挂 selection-ignore：划选
                              正文在段文本容器，工具行不参与（单条卡同款）。 */
                          <div className="msg-merged__segment-foot" data-transcript-selection-ignore>
                            <CardTime createdAt={segMeta.createdAtMs || undefined} className="msg-meta__time" />
                            <CopyButton text={displayBody} label={t("msg.copy")} showInlineLabel={false} className="msg-merged__segment-copy" />
                          </div>
                        )}
                      </>
                    )}
                  </div>
                );
              })}
        </div>
      )}
    </div>
  );
}
