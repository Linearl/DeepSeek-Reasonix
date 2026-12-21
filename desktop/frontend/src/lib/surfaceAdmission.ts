// surfaceAdmission —— tl1802 消息渲染通道归一化单一准入闸
//
// tl1801 盘点（docs/reasonix/report/消息渲染通道盘点-20261125.md）定性：5 写入者
// × 8 世代键互认矩阵非对角 9 格空白 = 双绘/重入/漏渲染同族 7 件修复（无一共享
// 判定函数）复发的结构性根因。本模块把散在 reducer 七 case 与渲染入口的准入
// 判定收拢为单一入口（评审共识 20261125）：不加层、不加 action、不落盘、不新增
// 后端字段；判定全部读既有键（K3 seq 水位线 / K4 revision / K5 行身份 / K7
// inboxItemId），渲染动作（折叠过滤、并集保留）留在原 case，闸只收「判定」。
//
// 行身份 SSOT：唯一真相源 = per-tab State.items 表面数据位本身（盘点报告 §1
// 「全部汇入唯一表面数据位」）。renderedTurnRows / renderedItemIds 以
// 「items 派生 + 引用级 WeakMap memo」承载（surfaceRowFacts）：items 数组不可变
// （每次变更产生新数组），故 memo 命中即 O(1)、失手即一次 O(n) 派生且结果与
// 现状全表扫描逐字节一致——不可能漂移（无需在任何行创建/移除点维护索引），
// 语义等价性由构造保证。行身份唯一断言门禁（acceptance 3）：
// src/__tests__/surface-admission-gate.test.ts 守卫「装配层行 id 集合
// 派生只允许出现在本模块」（含 stableItemIdSet 引用扫描）。
//
// W1×W2 交叉窗收口依据（评审共识）：reducer 单线程同步落位天然原子——
// dispatchTo 串行应用 action（useController dispatchTo：reducer(prev, a) 后
// 同步 states.set），不存在两写入者并发读改写窗口，无需加锁；闸判定始终读到
// 已完全落位的前序状态。
//
// ── tl2256 退役观察清单（本件只标注不删）────────────────────────────────
// 以下判定是「内容启发式」世代：同一消息的 live/replay/hydrate 三通道各自
// 命名（u<seq> / a:<turnId>:<ordinal> / h<startTurn>-<seq>），行 id 互不相通，
// 只能按同文孪生折叠。tl2256 起三通道携带同一 durable messageId，凡双端都带
// id 的场景由 K9（judgeDurableUserMessageArrival / liveRowPageTwinByID）按
// 身份裁决。下列函数保留的原因=消费侧兼容（无 id 旧数据 / 尚不带 id 的发射
// 端：乐观 composer 行、desktop 直提 announce）：
//   1. replayDuplicatesRenderedTurn（tl1739r2，assistant 重放方向）
//   2. guidanceBubbleDuplicateOnSurface（tl1802 尾邻孪生，notice 无消息 id）
//   3. isHostAnnouncedTwin（tl1712 form-2）
//   4. userLiveRowPageTwin（tl1902 同文互认）
//   5. pageUserTwinExtension（tl1902 孪生在场证据）
//   6. replayUserPageTwin（tl2216 G4 重放方向尾邻同文）
//   7. judgeOptimisticUser / K8 submissionId（乐观行无消息 id，天然不在 K9
//      覆盖面）
//   8. steerConsumePairing 重建面兜底分支（tl2256 R2，useController）——主键
//      inboxItemId 现状保留；兜底只服务「历史 steer 行无键」的重建面，后端
//      给 steer 行透传持久键（HistoryMessage.ItemID/MessageID）后按 id 收敛
//      退役（tl2256 R2 回执登记）
//   9. assistantLiveRowPageTwin 签名孪生（tl2256 R3，本件新增）——live
//      assistant 行在段落 commit 前无终局 id（R1 交底 §七遗留 2），合并点
//      （rebase/prepend）对其只余内容签名可判；「text+reasoning 全等 + 页面
//      增长在场证据 + multiset 配额」三重收窄后误杀面=重复同文且页增长配额
//      耗尽的形态（信息论不可分，与 tl2216 尾邻纪律同级的确定性残迹判定）。
//      live 面接线终局 id（wire 扩展或 append 后回填）后按
//      assistantLiveRowPageTwinByID 收敛退役
// 退役路径：后端发射端全量带 id + 存量会话翻页占比归零后，按宪法 IV 三终局
// 走「删除」；观察期记入 tl2256 note。
import type { Item, State } from "./useController";

// ── 行身份派生（SSOT 访问器）─────────────────────────────────────────────────

export interface SurfaceRowFacts {
  /** turnId → 已上屏 `a:<turnId>:*` 行数（tl1739r2 turn-id 去重判定的 O(1) 形态）。 */
  readonly renderedTurnRows: ReadonlyMap<string, number>;
  /** 全部已上屏行 id（renderedItemIds SSOT 访问结果）。 */
  readonly renderedItemIds: ReadonlySet<string>;
  /** notice 行携带的 inboxItemId（K7 幂等：guidance_bubble / steer 消费侧）。 */
  readonly noticeInboxItemIds: ReadonlySet<string>;
  /** user 行携带的 inboxItemId（K7 幂等：user_input 物化，580/723 判定）。 */
  readonly userInboxItemIds: ReadonlySet<string>;
  /** user 行携带的 submissionId（K8 幂等：W5 乐观双发判定）。 */
  readonly userSubmissionIds: ReadonlySet<string>;
  /** user 行携带的 durable messageId（tl2256 K9：三通道同一身份的单键幂等）。 */
  readonly renderedMessageIds: ReadonlySet<string>;
  /**
   * tl2256 R4：durable messageId → 展示角色位（user/assistant/notice）。
   * 同一消息可以在屏上以两种角色各有一面（tl2256 R2 配对：steer ↪ 气泡降级
   * 占位 + 转新一轮 user 实体行，同 messageId），K9 身份判定必须按「同会话
   * 同消息同展示角色」裁决——user_input 物化不得被同 id 的 notice 面误拒。
   */
  readonly renderedMessageIdKinds: ReadonlyMap<string, number>;
}

/** tl2256 R4 展示角色位（renderedMessageIdKinds 的值语义）。 */
export const MESSAGE_ROLE_USER = 1;
export const MESSAGE_ROLE_ASSISTANT = 2;
export const MESSAGE_ROLE_NOTICE = 4;

// 行的 durable 身份读取（判别联合收窄：只有带 messageId 字段的行种可读）。
function durableMessageIdOf(item: Item): string | undefined {
  switch (item.kind) {
    case "user":
    case "assistant":
    case "notice":
      return item.messageId;
    default:
      return undefined;
  }
}

// 行的 durable 身份角色位：该行种带 messageId 时返回对应角色位，否则 0。
function rowMessageRoleBit(item: Item): number {
  if (!durableMessageIdOf(item)) return 0;
  switch (item.kind) {
    case "user": return MESSAGE_ROLE_USER;
    case "assistant": return MESSAGE_ROLE_ASSISTANT;
    case "notice": return MESSAGE_ROLE_NOTICE;
    default: return 0;
  }
}

/** tl2256 R4：同 id 的指定展示角色面是否已在屏（K9 身份判定的角色感知形态）。 */
export function messageRoleRendered(kinds: ReadonlyMap<string, number>, messageId: string | undefined, role: number): boolean {
  if (!messageId) return false;
  return ((kinds.get(messageId) ?? 0) & role) !== 0;
}

const rowFactsCache = new WeakMap<readonly Item[], SurfaceRowFacts>();

// items 数组不可变 ⇒ 以数组引用为 key 的 memo 命中即 O(1)、失手即一次派生。
// 派生结果与「逐行扫描 items」逐字节一致（同一事实源），不存在第二真相源。
export function surfaceRowFacts(items: readonly Item[]): SurfaceRowFacts {
  const cached = rowFactsCache.get(items);
  if (cached) return cached;
  const renderedTurnRows = new Map<string, number>();
  const renderedItemIds = new Set<string>();
  const noticeInboxItemIds = new Set<string>();
  const userInboxItemIds = new Set<string>();
  const userSubmissionIds = new Set<string>();
  const renderedMessageIds = new Set<string>();
  const renderedMessageIdKinds = new Map<string, number>();
  for (const item of items) {
    if (item.id) renderedItemIds.add(item.id);
    const turnId = turnRowIdOf(item);
    if (turnId) renderedTurnRows.set(turnId, (renderedTurnRows.get(turnId) ?? 0) + 1);
    const roleBit = rowMessageRoleBit(item);
    if (roleBit) {
      const durableId = durableMessageIdOf(item) as string;
      renderedMessageIds.add(durableId);
      renderedMessageIdKinds.set(durableId, (renderedMessageIdKinds.get(durableId) ?? 0) | roleBit);
    }
    if (item.kind === "notice") {
      if (item.inboxItemId) noticeInboxItemIds.add(item.inboxItemId);
    } else if (item.kind === "user") {
      if (item.inboxItemId) userInboxItemIds.add(item.inboxItemId);
      if (item.submissionId) userSubmissionIds.add(item.submissionId);
    }
  }
  const facts: SurfaceRowFacts = { renderedTurnRows, renderedItemIds, noticeInboxItemIds, userInboxItemIds, userSubmissionIds, renderedMessageIds, renderedMessageIdKinds };
  rowFactsCache.set(items, facts);
  return facts;
}

// `a:<turnId>:<ordinal>` 由 ensureAssistant 唯一命名（assistantItems.ts，全仓
// grep 可证）；`a<seq>`（无 turnId 回退命名）不携带 turn 世代，不进 Map。
// 与现状 hasRenderedTurnRows 的前缀扫描等价：any-kind id 前缀匹配 ⟺ 解析出的
// turnId 相等（历史行 h*、乐观行 u*、notice n/s/g* 均不可能携带 `a:` 前缀）。
function turnRowIdOf(item: Item): string | undefined {
  const id = item.id;
  if (!id || !id.startsWith("a:")) return undefined;
  const end = id.lastIndexOf(":");
  return end > 2 ? id.slice(2, end) : undefined;
}

// ── 判定（七 case 单一入口）───────────────────────────────────────────────────

export type SurfaceVerdict = { admit: true } | { admit: false; reason: string };

// K3 seq 水位线（任务657）——reducer case "event" 顶部判定，语义逐字节沿现状。
export function judgeEventSeq(s: State, seq: number | undefined): SurfaceVerdict {
  if (typeof seq === "number" && seq > 0 && seq <= s.appliedEventSeq) return { admit: false, reason: "seq_watermark" };
  return { admit: true };
}

// K3 seq 水位线（任务657）——reducer case "stream_batch" 逐段判定；返回放行段
// （空数组 = 整批拒收）。seq-less 段照现状旁路（投影器设计内）。
export function judgeStreamSegments<S extends { seq?: number }>(s: State, segments: readonly S[]): S[] {
  return segments.filter((segment) => typeof segment.seq !== "number" || segment.seq <= 0 || segment.seq > s.appliedEventSeq);
}

// K4 revisionBand（historyRevisionIsOlder 原样内迁）——history_replace /
// history_rebase / history_prepend / history_page 顶部判定。
export function judgeHistoryRevision(s: State, revision: number | undefined): SurfaceVerdict {
  if (historyRevisionIsOlder(s.historyRevision, revision)) return { admit: false, reason: "revision_older" };
  return { admit: true };
}

export function historyRevisionIsOlder(current: number | undefined, incoming: number | undefined): boolean {
  return typeof current === "number" && current > 0
    && typeof incoming === "number" && incoming > 0
    && incoming < current;
}

// K7 inboxItemId 幂等（任务258 receipt/consume 家族收敛：guidance_bubble:3333、
// steer:2546）——O(1) 查表。
export function noticeBubbleWithItemIdRendered(s: State, inboxItemId: string | undefined): boolean {
  if (!inboxItemId) return false;
  return surfaceRowFacts(s.items).noticeInboxItemIds.has(inboxItemId);
}

// K7 user 行幂等（user_input 物化:2564，O(1) 查表）。
export function userInputRowWithItemIdRendered(s: State, inboxItemId: string | undefined): boolean {
  if (!inboxItemId) return false;
  return surfaceRowFacts(s.items).userInboxItemIds.has(inboxItemId);
}

// W4×W4 空白格收口（tl1802 新增判定，方案 §6.2 inbox 行「1712 判定扩展一行」）：
// 无 id 气泡的「尾邻孪生」折叠——紧邻上一行是同文 notice 行即拒（双发/重注入
// 窗口内气泡必然连续落位）。O(1) 尾查，不做全表面派生（追加路径每次 items
// 都是新引用，memo 永不命中，全表面派生=每追加一次 O(n)——bench 实测 51×
// 回退，故收窄）。漏检方向=现状行为（放行），不会造成漏渲染。P17 重注入不受
// 影响：replace 擦除气泡后尾行非同文气泡，判定放行——「表面重建即恢复」语义
// 保持。
export function guidanceBubbleDuplicateOnSurface(s: State, renderedText: string): boolean {
  const last = s.items[s.items.length - 1];
  return last !== undefined && last.kind === "notice" && last.text === renderedText;
}

// guidance_bubble 顶部统一判定（现状 K7 幂等 + 新增 W4 尾邻孪生折叠）。
export function judgeGuidanceBubble(s: State, inboxItemId: string | undefined, renderedText: string): SurfaceVerdict {
  if (noticeBubbleWithItemIdRendered(s, inboxItemId)) return { admit: false, reason: "inbox_item_idempotent" };
  if (!inboxItemId && guidanceBubbleDuplicateOnSurface(s, renderedText)) return { admit: false, reason: "bubble_consecutive_duplicate" };
  return { admit: true };
}

// steer 消费侧（case "steer":2546 同机制收敛）——只做 K7 幂等（无 id 直通照现状）。
export function judgeSteerNoticeArrival(s: State, inboxItemId: string | undefined): SurfaceVerdict {
  if (noticeBubbleWithItemIdRendered(s, inboxItemId)) return { admit: false, reason: "inbox_item_idempotent" };
  return { admit: true };
}

// W5×W5 空白格收口（tl1802 新增最小门，方案 §6.2 optimistic 行的拆解落地形态）：
// K8 submissionId 幂等——同一 submission 的重复派发（同 submissionId 再 append）
// 拒收；不同 submissionId 的同文连续提交是合法行为（tl1712 族钉「composer rows
// render optimistically as typed」明文钉死 580 case 5），不拒。
// 拆解说明（对方案字面「pendingSubmissionId 活跃时拒绝同文重复 append」的偏差）：
// 字面形态与 tl1712 族钉直接冲突（两条不同 submissionId 的同文乐观行都未确认时，
// 族钉要求两行都渲染），故按「真双发」形态收窄为 submissionId 幂等——submissionId
// 内嵌 (seq, sessionGen, epoch)，新提交必得新 id；同一 id 只可能来自同一次 send
// 的重复派发（idempotency 面），拒绝它不会吞掉任何合法新 turn。
export function judgeOptimisticUser(s: State, submissionId: string | undefined): SurfaceVerdict {
  if (submissionId && surfaceRowFacts(s.items).userSubmissionIds.has(submissionId)) {
    return { admit: false, reason: "optimistic_duplicate_submission" };
  }
  return { admit: true };
}

// ── K9 durable messageId（tl2256 身份驱动判定）───────────────────────────────

// tl2256 K9 入列方向单键幂等：同一 durable messageId 的同一展示角色面已在屏
// → 拒。id 是落盘/重放/live 三通道共享的唯一身份（provider Message.ID，写侧
// mint 一次三处透传），双端都带 id 时不再依赖任何内容启发式。无 id（旧数据/
// 乐观行/desktop 直提 announce）返回放行——调用方继续走既有启发式（消费侧
// 兼容，行为与现状逐字节一致）。
// tl2256 R4 角色感知：判定收窄为「同会话同消息同展示角色」——steer 的 ↪
// notice 面（R2 配对降级占位）与转新一轮的 user 实体行可同屏共持同一
// messageId，user_input 物化不得被 notice 面误拒（反之亦然）。
export function judgeDurableUserMessageArrival(s: State, messageId: string | undefined): SurfaceVerdict {
  if (!messageId) return { admit: true };
  if (messageRoleRendered(surfaceRowFacts(s.items).renderedMessageIdKinds, messageId, MESSAGE_ROLE_USER)) {
    return { admit: false, reason: "durable_message_idempotent" };
  }
  return { admit: true };
}

// tl2256 R4 (B2) steer 通道的历史先到判定：水合页（SteerRows 透传 messageId）
// 已按身份显示该补充 → 同角色（notice）id 在场即拒。宿主引导/未应用通知等
// 其他 ↪ 形 notice 不带 steer 身份，永不入此判定（明确类型边界）。
export function steerNoticeWithMessageIdRendered(s: State, messageId: string | undefined): boolean {
  return messageRoleRendered(surfaceRowFacts(s.items).renderedMessageIdKinds, messageId, MESSAGE_ROLE_NOTICE);
}

// tl2256 K9 页面到达方向 id 折叠：live 行带 messageId 且页面（本次到达的
// 持久化行集合）已携同一 id → 同一消息的两面，确定性折叠 live 面、保页面面。
// 与文本孪生（userLiveRowPageTwin）的分工：本判定是身份判定，无在场证据
// 前置条件、无尾邻约束——id 相等即同一消息，不存在「同文不同消息」的误杀
// 形态。无 id 行返回 false，调用方回退文本孪生（现状不变）。
export function liveRowPageTwinByID(item: Item, pageMessageIds: ReadonlySet<string>): boolean {
  return item.kind === "user" && Boolean(item.messageId) && pageMessageIds.has(item.messageId as string);
}

// tl2256 R4 (B3 统一判定顺序) 页面到达方向的跨行种身份折叠：user/assistant/
// notice 三行种统一走「双侧 ID 一致且同展示角色 → 折 live 保页面；双侧 ID
// 不同 → 绝不按正文折叠（本判定返回 false 后，调用方链上的文本孪生对带 id
// 行一律不再展开）」。一条历史候选至多消费一次由调用方的单遍 filter 保证。
export function durableRowPageTwinByID(item: Item, pageIdKinds: ReadonlyMap<string, number>): boolean {
  const bit = rowMessageRoleBit(item);
  if (!bit) return false;
  return ((pageIdKinds.get(durableMessageIdOf(item) as string) ?? 0) & bit) !== 0;
}

// tl2256：页面行集合的 durable id 集（rebase/prepend 到达合并点共用）。
// 复用 surfaceRowFacts 派生（同一事实源，memo 共享）。
export function pageMessageIdSet(pageItems: readonly Item[]): ReadonlySet<string> {
  return surfaceRowFacts(pageItems).renderedMessageIds;
}

// tl2256 R4：页面行集合的 durable id → 展示角色位映射（durableRowPageTwinByID
// 的输入；与 pageMessageIdSet 同一次 surfaceRowFacts 派生，memo 共享）。
export function pageMessageIdKinds(pageItems: readonly Item[]): ReadonlyMap<string, number> {
  return surfaceRowFacts(pageItems).renderedMessageIdKinds;
}

// ── tl1739r2 渲染入口 turn-id 去重（自 assistantItems.ts 内迁，实现走 O(1) 查表）──

// tl1739r2: the surface's rendered-row fingerprint for one backend turn. The
// live path names every assistant segment `a:<turnId>:<ordinal>` (ensureAssistant),
// so "this turn already rendered here" is decidable from the row facts alone.
export function hasRenderedTurnRows(items: readonly Item[], turnId: string): boolean {
  if (!turnId) return false;
  return surfaceRowFacts(items).renderedTurnRows.has(turnId);
}

// tl1739r2: render-entry turn-id dedupe for the reconcile replay channel
// (reconcile 重放不重复 append). A replayed event whose turn is NOT the
// surface's active turn but already has rendered rows is a display-layer
// double-write: the seq watermark usually adjudicates it, but a restarted
// ledger (backend_status ledgerRestarted → appliedEventSeq reset, the tl1739
// tightening) re-arms small seqs and the whole settled turn re-pours onto the
// intact surface — the 20261120/20261121/20261123 duplicate-render recurrence
// (数据层无重复、display 层双写). The active-turn back-fill (fence-swallowed
// deltas, tl1444/tl1739 main shape) is preserved: equal activeTurnId passes.
//
// tl1970 收窄（中断恢复不吞增量）：上面的判定把「非活跃 + 已有渲染行」一概当
// 双写，但 activeTurnId 在 turn 边界异常时会与后端脱钩——被中断恢复（同一
// turnId 续跑）的轮，turn_done(interrupted) 清空 activeTurnId 后快照若看不见
// 恢复轮（后台恢复 / 空闲快照），重放通道上该轮的全部后续增量被永久吞掉
// （20261203 16:04 turn_75eccc05 形态，「工作中不流式」）。收窄后的判定：
//   ① activeTurnId 相等照旧放行（活跃轮回填，tl1444/tl1739 主形态）；
//   ② 无渲染行照旧放行（新 turn 的重放从头建行）；
//   ③ 水位线为 0（账本重启哨兵——行是旧编号画的，tl1739 收紧的归零分支）→
//     照旧丢弃（tl1739r2 三例复发形态的防线原样保留）；
//   ④ 事件 seq ≤ 水位线 → 照旧丢弃（reducer 水位线也会拒，双保险）；
//   ⑤ 具体的「另一轮」活跃（activeTurnId 有值且 ≠ 本轮）→ 照旧丢弃（steer/
//     新轮运行中，旧轮恢复增量不得折进当前气泡）；
//   ⑥ 其余（连续账本、无他轮活跃、seq > 水位线）→ 放行：这是恢复轮的真实
//     新增，交给 reducer 的水位线逐条裁决。
//
// tl2256 退役观察：assistant 面的身份判定（a:<turnId> 已是跨通道键）；hydrate
// assistant 行带 messageId 后本判定的「文本/水位线兜底」职能随 id 覆盖面收窄
// （见头部清单 1）。
export function replayDuplicatesRenderedTurn(
  state: Pick<State, "items" | "activeTurnId" | "appliedEventSeq"> | undefined,
  turnId: string | undefined,
  seq: number | undefined,
): boolean {
  if (!state || !turnId) return false;
  if (state.activeTurnId === turnId) return false;
  if (!hasRenderedTurnRows(state.items, turnId)) return false;
  if (state.appliedEventSeq === 0) return true;
  if (typeof seq === "number" && seq > 0 && seq <= state.appliedEventSeq) return true;
  if (state.activeTurnId !== undefined) return true;
  return false;
}

// ── tl1712 host-announced 同文折叠（判定内迁；过滤动作留在 history 两 case）────

// 页面行携带的 user 同文序列（有序派生）。tl1902 零份面收口后是孪生在场证据
// （pageUserTwinExtension）的输入；pageUserTextSet 保留为集合视图（A6 判定钉消费）。
export function pageUserTextSequence(pageItems: readonly Item[]): string[] {
  const texts: string[] = [];
  for (const item of pageItems) {
    if (item.kind === "user") texts.push(item.text);
  }
  return texts;
}

// 页面行携带的 user 同文集合（每次 rebase/prepend 一次性派生，冷路径维持原位
// 原频次，方案 §6.4）。
export function pageUserTextSet(pageItems: readonly Item[]): Set<string> {
  return new Set(pageUserTextSequence(pageItems));
}

// tl1712 (form-2): live announce 行（id `u<seq>`，hostAnnounced 标记）与其已
// 持久化页面行是同一条消息——两个 id 体系永不碰撞，按同文折叠。composer 行
// 无标记，打字重复不受影响（判定收敛，语义与 useController 原 hostTwin 一致）。
// tl2256 退役观察：带 messageId 的 announce 行已在 rebase/prepend 走 K9 身份折叠
// （liveRowPageTwinByID）；本判定只服务无 id announce（desktop 直提面）。
export function isHostAnnouncedTwin(item: Item, pageUserTexts: ReadonlySet<string>): boolean {
  return item.kind === "user" && Boolean(item.hostAnnounced) && pageUserTexts.has(item.text);
}

// tl1902: user 行「页面-live 同一消息」统一判定——W2×W5 空白格收口（用户
// 20261201 定调「路径归一化」：一个多通道入列判定，全部页面到达合并点共用）。
//
// 方向性（为什么可以按同文折叠 live 行）：乐观行（case "user"）与 announce 行
// 都先于本条消息的持久化页面行存在（send/announce → 落盘 → 页面行随
// rebase/prepend/history_page 到达），故「页面行到达时表面有同文 live user
// 行」= 同一消息的两个渲染面 → 折叠 live 行、保页面行（durable 身份在页面行
// 上）。反方向（live 入列时同文页面已在）是用户重复发同文新消息，由入列路径
// 自身的判定保留（1712 族钉 580 case 5 typed-as-typed）——本函数只在页面到达
// 方向调用。
//
// 折叠的短暂让位无损：页面行本身在屏；live 行对应的消息落盘后由其页面行接管
// （最迟下一次页面到达归位），不存在漏渲染终态。
//
// tl1902 零份面收口（20261211 复发升级）：第二参数语义收窄为「孪生候选集」
// （pageUserTwinExtension 的增长行），不再是页面同文全集——同文全集折叠没有
// twin 在场证据，页面里任意同文历史行（重复 prompt 场景）都会误杀在途 live
// 行 = 零份渲染（20261211 ANC 现场：气泡整条消失、回合结束重新水合恢复）。
// 在场证据由调用点经 pageUserTwinExtension 派生，本函数只裁「同文 ∈ 候选集」。
//
// scope 纪律：只作用于 live 尾行（historyPrefixCount 之后）——前缀行走
// task-316 id-drop，同文前缀行是历史消息（同文不同消息合法），绝不可折叠。
// tl2256 退役观察：双端带 id 的行面由 K9（liveRowPageTwinByID）身份折叠接管；
// 本判定只服务无 id live 行（乐观 composer 行 / desktop 直提 announce）。
// tl2256 R4 (B3)：带 messageId 的 live 行一律不进文本孪生——身份判定已裁决
// （同角色同 id 在 durableRowPageTwinByID 折叠；异 id = 不同消息，绝不按正文
// 折叠。现场实证：异 ID 同文退回文本比较 → 3/3 只剩 M1（漏显），故此 guard
// 是「防同文误删」的承重墙，破坏即红对偶钉在 tl2256r4 用例。
export function userLiveRowPageTwin(item: Item, twinCandidateTexts: ReadonlySet<string>): boolean {
  return item.kind === "user" && !item.messageId && twinCandidateTexts.has(item.text);
}

// tl1902 零份面收口（20261211 复发升级）：页面到达方向同文折叠的「孪生在场
// 证据」——持久化 user 行序列的增长。
//
// 机制依据（任务书教训 B）：fence 松则双写（同文全集折叠）、紧则不流（无在场
// 证据的误杀），两现象同根。twin 真随页到达时，页面的 user 同文序列必然比被
// 替换前缀区「长出一截」：把 prev（前缀区 user 同文序列）与 page（页面 user
// 同文序列）做尾锚对齐（page 头 = prev 尾的最大重叠），重叠之后的增长行才是
// twin 候选。页面与替换区持平（取页先于落盘——ANC 现场的误杀形态）时增长为
// 空 → 不折叠，在途行保留；页面覆盖新落盘孪生时增长非空且含孪生 → 折叠照旧
// （20261201 双份面判定一条不丢）。全无重叠（rewind 重写等发散形态）时按现状
// 语义放行全页为候选（漏检方向=折叠照旧，不新增误杀也不新增双写）。
//
// 代价：O(min(prev,page)²) 串比较，仅页面到达冷路径（页 ≤ 60 turn 窗），
// 不在流式热路径上。
// tl2256 退役观察：输入=pageUserTextSequence 派生；id 全覆盖后由
// pageMessageIdSet 身份集合替代（见头部清单 5）。
export function pageUserTwinExtension(prevUserTexts: readonly string[], pageUserTexts: readonly string[]): ReadonlySet<string> {
  let overlap = 0;
  const max = Math.min(prevUserTexts.length, pageUserTexts.length);
  for (let k = max; k > 0; k -= 1) {
    let same = true;
    for (let i = 0; i < k; i += 1) {
      if (prevUserTexts[prevUserTexts.length - k + i] !== pageUserTexts[i]) {
        same = false;
        break;
      }
    }
    if (same) {
      overlap = k;
      break;
    }
  }
  const extension = new Set<string>();
  for (let i = overlap; i < pageUserTexts.length; i += 1) extension.add(pageUserTexts[i]);
  return extension;
}

// tl2216 G4（重放方向同文互认，user_input 物化第二面收口）: tl1902 折叠只管
// 「页面到达方向」（userLiveRowPageTwin：live 行 → 页孪生，折 live 保页）。反方向
// ——**重放通道**的 user_input 物化——从不折叠：K7 幂等查 `userInboxItemIds`，而
// 页面行（`h*`）不带 inboxItemId 永不命中；pendingUser 已被 reset 清。于是
// 「reset → history_replace 落页（含同文 user 行）→ 重放重灌该轮 user_input」
// 物化出第二条 `u<seq>` 行（20261214 face2）。
//
// 方向反转的同文互认（复用 1712/1902 折叠思路，判定收敛）：user_input 永远是
// 后端 direct-submission announce（composer 打字走 `case "user"` 不进这里，见
// useController user_input 注释），故同文页面行是它孪生的强信号。但 tl1902 教训
// ——同文全集折叠会误杀重复 prompt（零份面）——故收窄为「尾邻孪生」：只在页面
// （historyPrefixCount 前缀）的**最后一个 user 行**同文时才折叠。重放物化刚落盘
// 的消息，其页面孪生必然是页面最新 user 行（尾邻），而任意同文历史行（重复
// prompt）不是尾邻、不误杀。范围只作用 user_input 物化方向，composer/announce
// 入列路径行为不变。
//
// 只对带 itemId 的 user_input（重放/durable 形态）生效：无 itemId 的 announce
// 已有独立的前缀同文折叠（useController user_input `!e.itemId` 分支），此处不重复。
// tl2256 退役观察：带 messageId 的重放物化由 K9 单键幂等接管（id 在屏即拒，id 不
// 在屏即物化——不再看文本）；本判定只服务无 messageId 的重放（旧 ledger/旧后端）。
export function replayUserPageTwin(s: Pick<State, "items" | "historyPrefixCount">, text: string, inboxItemId: string | undefined): boolean {
  if (!inboxItemId) return false;
  const prefixEnd = Math.min(s.historyPrefixCount ?? 0, s.items.length);
  for (let i = prefixEnd - 1; i >= 0; i -= 1) {
    const item = s.items[i];
    if (item.kind !== "user") continue;
    return item.text === text;
  }
  return false;
}

// ── tl2256 R3 assistant 正文双源收敛（合并点第三行种）──────────────────────────
//
// R3 复现定性（包161 装机 2127，证据 tmp/cdp-161/32-dup-evidence.png）：结算轮
// 的 live assistant 行（`a:<turnId>:<ordinal>`）留在尾区，投影器 reset / epoch
// 翻代 / tl2313 空闲刷新 → history_rebase（useController resetTurnEventProjection）
// 倒回含同一已落盘消息的页——retainedLiveTail 的 task-316 id 并集判「留存」
// （`a:*` 与 `he:*`/`h*` 两套 id 体系永不碰撞），tl1712/1902/K9 孪生折叠又只裁
// user 行 → 同文本两份 msg__body 同构气泡。tool 行两链共享 toolCallId（id 并集
// 天然去重）、user 行有孪生折叠，assistant 行是唯一双面共存行种。
//
// 收敛判定两面（消费侧兼容，无 id 路径行为确定性可证伪）：
//   ① id 判定（assistantLiveRowPageTwinByID）：双端都带 durable messageId 时按
//      身份裁决——不存在「同文不同消息」误杀形态（与 user 侧 liveRowPageTwinByID
//      同构）。live 流式行现无终局 id，此路为 live 面接线 id 后的收敛通道。
//   ② 签名孪生（assistantLiveRowPageTwin）：无 id live 行的现行判定。三重收窄：
//      a) 全签名相等（text+reasoning 字节级）——assistant 消息按段落 commit
//         落盘（run_loop appendTurnMessage 在流收尾后），页行永远是终态全文，
//         流中行（streaming）是全文的严格前缀、字节不等 → 漏流式形态结构性
//         不可能，另加 streaming 硬护栏；
//      b) 增长在场证据（assistantPageTwinGrowth multiset 差集：page−prev 按数
//         相减负数钳零）——只折「本页新增长」的签名，页里任意同文历史行
//         （重复 prompt 场景）不在增长区不折（tl1902 零份面同款防线）；
//      c) multiset 配额（consumed 计数）——页增长 N 份同签名至多折 N 份 live
//         行，重复同文独立消息不连坐。

// assistant 行的内容签名（text+reasoning 字节级）。空正文行不参与折叠
// （页行从不为空——historySearchAndAnswer 跳过空内容；空 live 行由
// removeEmptyAssistantItems 在 turn_done 收除，不进合并点）。
export function assistantRowSignature(item: Item): string | undefined {
  if (item.kind !== "assistant") return undefined;
  if (item.text.trim() === "" && (item.reasoning ?? "").trim() === "") return undefined;
  return `${item.text}\u0000${item.reasoning ?? ""}`;
}

// 页面到达方向的 assistant 增长签名 multiset：page 的签名多重集减去 prev
// （被替换前缀区）的签名多重集，按数相减、负数钳零——只有页面**新增长**的
// 签名才是折叠候选。比尾锚对齐（pageUserTwinExtension 同款）更精确：prev=[X]
// / page=[X,Y] 形态下对齐法会把未增长的 X 误计入候选（零份风险），差集法
// 正确给出 {Y}；持平页 → 空（零份防线）；rewind 发散页 → 差集只含新写行，
// 旧行不折（漏检方向=放行，与现状同向）。冷路径（页面到达合并点），不在
// 流式热路径上。
export function assistantPageTwinGrowth(prevItems: readonly Item[], pageItems: readonly Item[]): ReadonlyMap<string, number> {
  const prev = new Map<string, number>();
  for (const item of prevItems) {
    const sig = assistantRowSignature(item);
    if (sig !== undefined) prev.set(sig, (prev.get(sig) ?? 0) + 1);
  }
  const growth = new Map<string, number>();
  for (const item of pageItems) {
    const sig = assistantRowSignature(item);
    if (sig === undefined) continue;
    const remaining = prev.get(sig) ?? 0;
    if (remaining > 0) {
      prev.set(sig, remaining - 1);
      continue;
    }
    growth.set(sig, (growth.get(sig) ?? 0) + 1);
  }
  return growth;
}

// tl2256 R3：live assistant 行的页面孪生判定（rebase/prepend 合并点共用）。
// 返回 true=该行是页面已携带消息的 live 面，调用方折叠（动作与日志留在调用
// 方，与 user 孪生同分工）。consumed 由调用方持有（同一次合并的配额账本）。
// id 判定先于签名判定（身份权威）；无 id live 行走签名孪生。
// tl2256 R4 (B3)：带 messageId 的行「只认身份」——同 id 折（true）、异 id
// 不折（false，绝不退回签名/正文比较）。现场实证：合成 M1/M2 同签名异 ID
// 时签名孪生 3/3 只留 M1（漏显形态），故带 id 行的签名分支必须关死。
export function assistantLiveRowPageTwin(
  item: Item,
  growth: ReadonlyMap<string, number>,
  consumed: Map<string, number>,
  pageMessageIds: ReadonlySet<string>,
): boolean {
  if (item.kind !== "assistant") return false;
  // 漏流式硬护栏：流中行是终态全文的严格前缀（落盘=段落 commit 粒度），
  // 永不与页行字节相等；护栏防未来落盘粒度变化时静默失守。
  if (item.streaming) return false;
  if (item.messageId) return pageMessageIds.has(item.messageId);
  const sig = assistantRowSignature(item);
  if (sig === undefined) return false;
  const remaining = growth.get(sig) ?? 0;
  if (remaining <= 0) return false;
  const used = consumed.get(sig) ?? 0;
  if (used >= remaining) return false;
  consumed.set(sig, used + 1);
  return true;
}

// tl2256 R3：assistant 面的 id 判定单测形态（双端带 id 的收敛通道；与 user 侧
// liveRowPageTwinByID 同构——id 相等即同一消息，无 id 回退签名孪生）。
export function assistantLiveRowPageTwinByID(item: Item, pageMessageIds: ReadonlySet<string>): boolean {
  return item.kind === "assistant" && Boolean(item.messageId) && pageMessageIds.has(item.messageId as string);
}

// ── 行 id 集合派生（W2 装配层消费者共用）────────────────────────────────────

// 稳定行 id 集合派生的单一实现（task316 并集判定、retainedLiveTail 等 W2
// 消费者从本模块 import；行身份唯一断言门禁守卫「装配层不得再有本地派生」）。
export function stableItemIdSet(items: readonly { id?: string }[]): Set<string> {
  const ids = new Set<string>();
  for (const item of items) if (item.id) ids.add(item.id);
  return ids;
}
