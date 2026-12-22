import type { Item, State } from "./useController";
import type { HistoryMessage, WireCompletionSummary } from "./types";
import { labFlagEnabled } from "./labFlags";
import { t } from "./i18n";
import { completionSummaryPresentation, normalizeCompletionSummary, sessionQualityFloor } from "./completionSummary";
import { mergeTurnResult } from "./turnResult";

function lastUserIndex(items: Item[]): number {
  for (let i = items.length - 1; i >= 0; i--) if (items[i].kind === "user") return i;
  return -1;
}

export function historicalResultNotice(message: HistoryMessage, id: string): Extract<Item, { kind: "notice" }> | undefined {
  // Task 265: the desktop notice is behind the lab flag; the summary state and
  // the dock entry points stay available.
  if (!labFlagEnabled("completionSummary")) return undefined;
  const summary = normalizeCompletionSummary(mergeTurnResult(message.completionSummary, message.completionReceipt, message.turnId, message.checkpointTurn));
  const presentation = completionSummaryPresentation(summary, "standard", t);
  return presentation ? { kind: "notice", id, variant: "completion", action: "open_changes", level: presentation.level, title: presentation.title, text: presentation.body, completionSummary: summary } : undefined;
}

/**
 * tl2102: the hydration converter above has no State access, so a mid-turn
 * partial completionSummary persisted into a history notice message mounts as
 * a transcript card the moment a page (re)builds the surface (switch-tab full
 * rebuild, live-turn rebase, background replay reconcile) — 「本轮结果」sharing
 * the screen with 「工作中」. Task 522's never-share contract already holds on
 * the live path (withLiveTurnResult's turnActive gate) and turn_started keeps
 * the "card follows its own turn" judgment (strip only past the last user
 * boundary, so an earlier settled turn's card survives a new user bubble);
 * this is the SAME judgment applied at the state boundary where a hydrated
 * page meets live state — the single place that knows turnActive.
 *
 * Deliberately NOT baked into the transcript-store projection: the projection
 * cache is state-independent, and a momentary turnActive baked there would
 * swallow the settled card on the next switch-back. turn_done keeps mounting
 * the full card (withTurnResult); a settled turn's page card is untouched.
 *
 * tl2216 G5（strip 判定信号源，修模式不修形态）: the old gate keyed only on
 * `turnActive` — a local residual the `reset` action wipes to `false`. The
 * tl2215 face was exactly that: open-topic `reset` (turnActive=false) →
 * `history_replace` landing the still-running turn's mid-turn partial card →
 * strip no-op → card mounts → the turn's real content replays after it and the
 * card 「漂入」 the next region. Per 「门/判据耦合不稳定状态」 the judgment must not
 * read a field that does not survive the reset. Two authoritative inputs now
 * feed the decision instead of the single reset-wiped flag:
 *   ① `turnLive` (caller-supplied) is OR-widened at every call site to the
 *      live-face union (`running || turnActive || live !== undefined`) — the
 *      streaming face is not wiped by `reset` while deltas keep arriving, so a
 *      still-streaming tail turn is still seen as live right after a rebuild.
 *   ② A completion card that is itself a mid-turn partial (`completionSummary
 *      .checking` / `.liveChecks`) is stripped unconditionally — a checking
 *      card is never a settled turn's card and must never mount alongside the
 *      live face regardless of any local boolean. The marker rides the card, so
 *      it survives every state rebuild that carries the card.
 */
export function stripLiveCompletionNotices<T extends Item>(items: readonly T[], turnLive: boolean): T[] {
  const hasCompletionNotice = items.some((item) => item.kind === "notice" && item.variant === "completion");
  if (!hasCompletionNotice) return items as T[];
  const lastUserBoundary = items.reduce((acc, item, index) => (item.kind === "user" ? index : acc), -1);
  return items.filter((item, index) => {
    if (item.kind !== "notice" || item.variant !== "completion" || index <= lastUserBoundary) return true;
    // A card past the last user boundary is this turn's card. Strip it when the
    // tail turn is live (①) OR the card is a mid-turn partial (②).
    return !(turnLive || isMidTurnPartialCard(item));
  });
}

/** tl2216 G5 ②: a persisted mid-turn partial carries its own liveness marker. */
function isMidTurnPartialCard(item: Extract<Item, { kind: "notice" }>): boolean {
  const summary = item.completionSummary;
  return Boolean(summary && (summary.checking === true || (Array.isArray(summary.liveChecks) && summary.liveChecks.length > 0)));
}

/**
 * 任务522: mid-turn result updates (turn_phase verifying/checking, the
 * completion_summary event of a still-running turn, running tool checks) feed
 * only the state — the dock entry points and the CLI receipt stay alive, but
 * the transcript notice ("本轮结果" title + 终态按钮) must not mount while a
 * turn is running. While the turn is live, any mounted panel (left over from
 * the previous round, e.g. an auto-continued turn that started without a new
 * user bubble) is unmounted, so "工作中" and "本轮结果" never share the screen.
 * A late event after the turn settled keeps the turn_done mounting semantics.
 */
export function withLiveTurnResult(s: State, summary: WireCompletionSummary): State {
  // tl2410（H1 双真相源收敛）：live 门与 G5 strip 面读同一 live-face 判据
  // （running || turnActive || live !== undefined——「工作中」面判定
  // turnWorkingFacesPresent 的三信号）。此前本门只读 turnActive：reset 擦
  // turnActive 而 delta 在途重建 live 时，completion_summary 走 !turnActive
  // 分支直接挂卡，与「工作中」同屏——G5 修了 strip 面但 live 面未同步同源
  // 判定（修模式不修形态的另一半）。三信号全空的收尾态（turn_done 后迟到
  // completion_summary）仍走 withTurnResult，turn_done 挂载语义不变。
  if (!(s.running || s.turnActive || s.live !== undefined)) return withTurnResult(s, summary);
  const items = s.items.some((item) => item.kind === "notice" && item.variant === "completion")
    ? s.items.filter((item) => !(item.kind === "notice" && item.variant === "completion"))
    : s.items;
  return { ...s, completionSummary: summary, items };
}

/** Replace only the current user turn's result, keeping its mounted identity. */
export function withTurnResult(s: State, summary: WireCompletionSummary): State {
  const boundary = lastUserIndex(s.items);
  const index = s.items.findIndex((item, i) => i > boundary && item.kind === "notice" && item.variant === "completion");
  // Task 265: with the lab flag off the summary state still updates (the dock
  // detail entry points stay alive) but no notice item is inserted.
  if (!labFlagEnabled("completionSummary")) return { ...s, completionSummary: summary, items: index < 0 ? s.items : s.items.filter((_, i) => i !== index) };
  const presentation = completionSummaryPresentation(summary, sessionQualityFloor(s.meta), t);
  if (!presentation) return { ...s, completionSummary: summary, items: index < 0 ? s.items : s.items.filter((_, i) => i !== index) };
  const id = index < 0 ? `q${s.seq}` : s.items[index].id;
  const notice: Item = { kind: "notice", id, variant: "completion", action: "open_changes", level: presentation.level, title: presentation.title, text: presentation.body, completionSummary: summary };
  const items = [...s.items];
  if (index < 0) items.push(notice); else items[index] = notice;
  return { ...s, completionSummary: summary, items, seq: s.seq + Number(index < 0) };
}

export function withRunningChecks(s: State): State {
  const boundary = lastUserIndex(s.items);
  const tools = s.items.slice(boundary + 1).filter((item): item is Extract<Item, { kind: "tool" }> => item.kind === "tool" && item.verifying === true && item.status === "running");
  if (tools.length === 0 && !s.completionSummary?.checking) return s;
  const liveChecks = tools.map(tool => {
    let command = tool.name;
    try { const args = JSON.parse(tool.args); command = typeof args.command === "string" ? args.command : command; } catch { /* incomplete legacy arguments */ }
    return { toolCallId: tool.id, command, output: tool.output?.slice(-65536) };
  });
  const summary = mergeTurnResult(s.completionSummary, undefined, s.activeTurnId);
  return withLiveTurnResult(s, { ...summary, checking: tools.length > 0, liveChecks });
}
