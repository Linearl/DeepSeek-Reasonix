// tl1350: host 协议消息折叠分类器。
//
// host 生成的协议消息（session-context 信封、压缩 briefing、reasoning-language
// 约束、feedback/回信 nudge、finalization nudge 等英文长段）走 notice 通道进
// transcript（desktop history HostGuidanceRows → role=notice，live 侧 steer
// 事件同形态），此前以全宽 NoticeCard/SteerCard 逐字铺开，一条就能挤掉整屏
// 对话（用户 20261101 报）。后端隐藏类（压缩 briefing / pinned-context
// revision）在 Go history 门按 SSOT 整条滤出 transcript，但 guidance 类必须
// 可见（任务 172：host 插话不可静默）——所以修法是折叠而非删除：默认一行
// 摘要条（⚙ host context · 首行），点击展开全文。可见性契约保留，占用压到
// 一行/条。
//
// tl2508：锚点表收口 SSOT——本文件不再手工镜像 Go 侧标记（HOST_BLOCK_TAGS/
// HOST_PROTOCOL_LEADS 两次漏同步 tl2133/tl2155 在案），改为消费生成件
// injectionVisibility.generated.json（internal/injectionvisibility/rules.json
// 的字节级生成副本，同步由 Go 侧 TestFrontendGeneratedCopyMatchesCanonical 与
// TestSSOTCarriesTransientBlockRegistry 钉死）。折叠面 = action != visible 的
// 锚点（hidden 类历史泄漏行折叠兜底，folded 类引导折叠成条）；visible 类
// （steer/各 notice）走整卡。SSOT 损坏（生成件缺锚点）时分类器 fail-open
// 不折叠=内容可见，不崩。
//
// 锚点全部取自 host 独有标记（后端常量/注入文本首句，SSOT 与发射端一致性由
// agent 包锚点钉测试保证），用户措辞或真实用户 steer 不会命中；notice 文本
// 可能带 "↪ " 前缀（HostGuidanceRows 统一加），匹配前先剥掉。命中即整条进
// 折叠条（任务书方案①+③）。

import rulesData from "./injectionVisibility.generated.json";

/** 供折叠条剥掉 HostGuidanceRows/live steer 统一加的 ↪ 前缀。 */
export function hostProtocolNoticeBody(text: string): string {
  const trimmed = text.trimStart();
  return trimmed.startsWith("↪ ") ? trimmed.slice(2) : trimmed;
}

interface InjectionEntry {
  id: string;
  action: string;
  codes?: string[];
  leads?: string[];
  tags?: string[];
  note?: string;
}

interface RulesFile {
  version: number;
  injections: InjectionEntry[];
}

const rules = rulesData as RulesFile;

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

// Lead match is anchored to line starts: the plain HostGuidanceRows row is
// `<lead>…` outright, and a partially-stripped carrier leaves the lead at the
// start of its own line — free user prose never starts a line with these.
// Tag match requires the XML open-tag form `<tag` + whitespace or `>`, so a
// bare mention of a tag name in user prose never folds.
const FOLD_LEAD_RES: readonly RegExp[] = (rules.injections ?? [])
  .filter((entry) => entry.action !== "visible")
  .flatMap((entry) => entry.leads ?? [])
  .map((lead) => new RegExp(`(?:^|\\n)${escapeRegExp(lead)}`));

const FOLD_TAG_RES: readonly RegExp[] = (rules.injections ?? [])
  .filter((entry) => entry.action !== "visible")
  .flatMap((entry) => entry.tags ?? [])
  .map((tag) => new RegExp(`<${escapeRegExp(tag)}(?:[\\s>])`));

// isHostProtocolNoticeText reports whether a notice text is a host protocol or
// host-guidance message that should fold into the compact bar. Only the
// host writes these markers, so a real user steer never matches.
export function isHostProtocolNoticeText(text: string): boolean {
  const body = hostProtocolNoticeBody(text);
  if (!body) return false;
  for (const lead of FOLD_LEAD_RES) {
    if (lead.test(body)) return true;
  }
  for (const tag of FOLD_TAG_RES) {
    if (tag.test(body)) return true;
  }
  return false;
}
