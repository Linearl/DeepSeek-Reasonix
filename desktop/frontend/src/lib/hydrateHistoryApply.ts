// tl1802: 行 id 集合派生消费 surfaceAdmission SSOT 访问器（装配层消费者形态）。
import { stableItemIdSet } from "./surfaceAdmission";
import { sameGeneration } from "./sessionIdentity";

/** Live-turn markers that a lagging history snapshot must not replace. */
export type HydrateLiveState = {
  running?: boolean;
  turnActive?: boolean;
  live?: unknown;
  currentAssistant?: unknown;
  pendingUser?: unknown;
  historyTotalTurns?: number;
  /** Rows on the surface that came from a history page (0 = none yet). */
  historyPrefixCount?: number;
  items: ReadonlyArray<{ kind: string; streaming?: boolean; status?: string; historyTurn?: number }>;
  historyRevision?: number;
  historyDigest?: string;
};

export type HydratedHistoryApplyMode = "replace" | "prepend" | "rebase" | "skip";

export type HydrateProjection = {
  items: ReadonlyArray<unknown>;
  revision?: number;
  digest?: string;
};

export type SessionHydrateIdentity = {
  sessionPath?: string;
  sessionGeneration?: number;
};

export type HydrateSurfacePolicy = "preserve-current" | "replace-surface";

type ActiveTabHydrationTarget = SessionHydrateIdentity & {
  sessionRevision?: number;
  sessionDigest?: string;
};

export type ActiveTabHydrationLoadOptions = ActiveTabHydrationTarget & {
  preserveCachedHistory: boolean;
  surfacePolicy?: HydrateSurfacePolicy;
};

export function activeTabHydrationPlan(
  target: ActiveTabHydrationTarget,
  current: SessionHydrateIdentity | undefined,
  reset: boolean,
  requestedPolicy?: HydrateSurfacePolicy,
  requestedCache?: boolean,
): {
  sameSession: boolean;
  surfacePolicy: HydrateSurfacePolicy;
  loadOptions: ActiveTabHydrationLoadOptions;
} {
  const sameSession = sameSessionHydrateIdentity(target, current);
  const surfacePolicy = requestedPolicy ?? (sameSession ? "preserve-current" : "replace-surface");
  if (surfacePolicy === "replace-surface") {
    return {
      sameSession,
      surfacePolicy,
      loadOptions: {
        preserveCachedHistory: false,
        surfacePolicy,
        sessionPath: target.sessionPath,
        sessionRevision: target.sessionRevision,
        sessionDigest: target.sessionDigest,
        sessionGeneration: target.sessionGeneration,
      },
    };
  }
  return {
    sameSession,
    surfacePolicy,
    loadOptions: {
      preserveCachedHistory: sameSession && (requestedCache ?? !reset),
      sessionPath: target.sessionPath,
      sessionRevision: target.sessionRevision,
      sessionDigest: target.sessionDigest,
    },
  };
}

type UnboundLiveSurfaceState = HydrateLiveState & {
  hydrateHistoryLoaded?: boolean;
};

/** A surface may retain content only when the target session is provably the same. */
export function sameSessionHydrateIdentity(
  target: SessionHydrateIdentity | undefined,
  current: SessionHydrateIdentity | undefined,
): boolean {
  const targetPath = (target?.sessionPath ?? "").trim();
  const currentPath = (current?.sessionPath ?? "").trim();
  if (!targetPath || !currentPath || targetPath !== currentPath) return false;
  return sameGeneration(target?.sessionGeneration, current?.sessionGeneration);
}

/**
 * Adopt only a live runtime tail that has never been bound to persisted
 * history. This is the compatibility bridge for background runtime events
 * that predate the tab metadata snapshot: it must never retain a resident
 * transcript merely because the tab id matches.
 */
export function canAdoptUnboundLiveSurface(
  target: SessionHydrateIdentity | undefined,
  current: SessionHydrateIdentity | undefined,
  state: UnboundLiveSurfaceState | undefined,
  backendRunning: boolean,
  targetRuntimeEpoch?: string,
  currentRuntimeEpoch?: string,
): boolean {
  if (!state) return false;
  if (!(target?.sessionPath ?? "").trim()) return false;
  if ((current?.sessionPath ?? "").trim()) return false;
  if (state.hydrateHistoryLoaded || (state.historyTotalTurns ?? 0) > 0 || (state.historyPrefixCount ?? 0) > 0) return false;
  if (state.items.some((item) => (item.historyTurn ?? 0) > 0)) return false;
  if (state.historyRevision !== undefined || (state.historyDigest ?? "").trim()) return false;
  if (targetRuntimeEpoch && currentRuntimeEpoch && targetRuntimeEpoch !== currentRuntimeEpoch) return false;
  // tl2016: an idle resume announcement may precede both the first page
  // and runtime metadata. Keep only the unversioned, never-persisted tail.
  if (!backendRunning) return !state.running && !state.turnActive && !targetRuntimeEpoch && !currentRuntimeEpoch &&
    !target?.sessionGeneration && !current?.sessionGeneration && state.items.some((item) => item.kind === "assistant");
  if (!state.running && !state.turnActive) return false;
  return Boolean(
    state.live ||
    state.currentAssistant ||
    state.pendingUser !== undefined ||
    state.items.some((item) =>
      (item.kind === "assistant" && item.streaming) ||
      (item.kind === "tool" && item.status === "running"),
    ),
  );
}

/** Project, global and explicit topic opens share the same pre-bind cache decision. */
export function openTopicCache(target: ActiveTabHydrationTarget, state: (HydrateLiveState & { meta?: SessionHydrateIdentity }) | undefined, running: boolean) {
  const sameSession = sameSessionHydrateIdentity(target, state?.meta);
  const preserveCachedHistory = sameSession && hasReusableCachedTranscript(state, target.sessionPath, target.sessionRevision, target.sessionDigest);
  // Task 232: reset-emptied surfaces reuse the LRU snapshot (local-snapshot).
  // 任务726: 活动轮目标不走 peek——过时快照在轮内不会被后台 reconcile 修正，
  // 交给共享 hydrate（580 门 + 有界拉取 + rebase 落页）。
  const residentSnapshot = sameSession && !running && !preserveCachedHistory && hasResidentSnapshotForEmptySurface(state, target.sessionPath);
  return { sameSession, preserveCachedHistory, residentSnapshot };
}

export function shouldPreferResidentHistory(reset: boolean, preserveCachedHistory?: boolean): boolean {
  return !reset && preserveCachedHistory !== false;
}

// ── 任务580: switch-back freshness ───────────────────────────────────────────
//
// The switch-back reuse path (hasReusableCachedTranscript) serves the resident
// surface with zero fetches; nothing in that path noticed the session growing
// while the tab was away — a background inbox turn consumed by the idle
// bridge, a collab message, any other writer (the 2026-10-07 "切回不刷新"
// report: the consumed message never appeared, and switching away and back
// kept serving the stale resident transcript). The gate below is the canonical
// fingerprint comparison against a fresh branch-meta read (a sidecar file, not
// a history decode): a match keeps the fast path fast; a mismatch — or an
// unreadable meta / fingerprint-less resident, where freshness is unprovable —
// sends the hydrate back to the bounded latest-page fetch.
export function fingerprintMatchesMeta(
  history: { revision: number; revisionKnown?: boolean; digest?: string },
  meta: { sessionRevision?: number; sessionDigest?: string },
): boolean {
  const expectedDigest = (meta.sessionDigest ?? "").trim();
  if (expectedDigest && (history.digest ?? "") !== expectedDigest) return false;
  const expectedRevision = meta.sessionRevision ?? 0;
  if (expectedRevision > 0 && (!history.revisionKnown || history.revision !== expectedRevision)) return false;
  return true;
}

/** The resident tab surface's page fingerprint against fresh meta (任务580). */
export function residentSurfaceFresh(
  state: Pick<HydrateLiveState, "historyRevision" | "historyDigest"> | undefined,
  meta: { sessionRevision?: number; sessionDigest?: string } | undefined,
): boolean {
  if (!state || !meta) return false;
  return fingerprintMatchesMeta(
    {
      revision: state.historyRevision ?? 0,
      revisionKnown: state.historyRevision !== undefined,
      digest: state.historyDigest ?? "",
    },
    meta,
  );
}

// ── tl1518: caller-contract skip still owes the tail reconcile ───────────────
//
// 任务580's freshness gate ran only for skip decisions made inside the reuse
// branch (`skipHistory && !options.skipHistory`). switch-tab's caller-contract
// skip — the local-snapshot fast path — bypassed it entirely: a turn that ran
// and SETTLED while the surface was away left the new assistant rows in the
// jsonl but never on the resident page, and every switch-back kept serving the
// pre-turn transcript with zero fetches (任务726 re-routes only the
// still-running case, so the settled case had no reconcile at all). "切走切回
// 无效、关闭 tab 重开有效": the rebuild forces the fetch the reuse path
// skipped. The gate applies to a caller-contract skip too, unless the surface
// holds no rows — the Task-232 reset-emptied local-snapshot peek has nothing
// to reconcile and keeps its fetch-free contract.
export function callerSkipOwesFreshnessGate(
  callerSkipHistory: boolean,
  residentItemCount: number,
): boolean {
  return callerSkipHistory && residentItemCount > 0;
}

function sameHydrateFingerprint(state: HydrateLiveState | undefined, projection: HydrateProjection | undefined): boolean {
  if (!state || !projection) return false;
  const revision = projection.revision ?? 0;
  const digest = (projection.digest ?? "").trim();
  if (revision > 0 && state.historyRevision === revision) return true;
  if (digest !== "" && (state.historyDigest ?? "") === digest) return true;
  return false;
}

export function isStaleResidentProjection(
  state: HydrateLiveState | undefined,
  projection: HydrateProjection | undefined,
): boolean {
  if (!state || !projection || state.items.length === 0) return false;
  if (projection.items.length >= state.items.length) return false;
  return sameHydrateFingerprint(state, projection);
}

// 任务726 (2026-10-10 调研-1): the fetched page provably covers turns the
// resident page does not have. Strictly-newer revision only — an equal or
// unknown revision can never order the two pages, and a rollback (incoming <
// resident) must stay "skip" so Retry/clear cannot rewind the transcript.
export function projectionNewerThanResident(
  state: HydrateLiveState | undefined,
  projection: HydrateProjection | undefined,
): boolean {
  const resident = state?.historyRevision;
  const incoming = projection?.revision;
  return typeof resident === "number" && resident > 0
    && typeof incoming === "number" && incoming > resident;
}

// A live turn is only "cached" once a history page has landed behind it.
// Without that, a session opened mid-stream reports a cached turn, skips the
// fetch, and streams over a blank transcript.
export function hasCachedLiveTurn(state: HydrateLiveState | undefined): boolean {
  if (!state?.running && !state?.turnActive) return false;
  if ((state.historyTotalTurns ?? 0) === 0) return false;
  if (state.live || state.currentAssistant || state.pendingUser !== undefined) return true;
  return state.items.some((item) =>
    (item.kind === "assistant" && item.streaming) ||
    (item.kind === "tool" && item.status === "running"),
  );
}

export function hasReusableCachedTranscript(
  state: (HydrateLiveState & { meta?: SessionHydrateIdentity }) | undefined,
  sessionPath?: string,
  _revision?: number,
  _digest?: string,
): boolean {
  // Task 151 (A-level): drop the `historyTotalTurns === 0` veto. That counter
  // is unreliable for tabs hydrated under the old always-skip behaviour —
  // useController's own comment says so — and it rejected *resident* tabs,
  // forcing switch-tab into a full history reload (3.9-5.2 s on large
  // sessions). Reuse now requires items on the surface; the LRU/byte budgets
  // still bound memory and a background refresh reconciles the fingerprint.
  if (!state || state.items.length === 0) return false;
  // #8727: a live surface with no history prefix behind it was opened
  // mid-stream - its live text makes it look cached, and reusing it streams the
  // new turn over a blank transcript.
  // 2026-09-18 (idle-resume): the prefix requirement must not be conditional on a turn
  // being live. A session resumed after a long idle — or a tab opened over a stale
  // surface — also holds rows with no history behind them, passed this check on
  // `items.length > 0` alone, and skipped the shared fetch: the transcript rendered
  // without its history, and closing/reopening the tab "fixed" it because that clears
  // the surface. Resident tabs carry a prefix in every case, so task 151's fast reuse
  // stays intact; the unreliable historyTotalTurns counter is still deliberately not
  // consulted here.
  if ((state.historyPrefixCount ?? 0) === 0) return false;
  const expectedSessionPath = (sessionPath ?? "").trim();
  if (!expectedSessionPath) return true;
  // Task 151 (B-level, 2026-09-17 log evidence): strict string equality vetoed
  // resident tabs whenever the two stored spellings of the SAME session file
  // drifted (desktop-tabs meta vs the controller's session path — observed on
  // 1655 as fork开发 flipping between no-reusable-cache 6.8 s reloads and fast
  // cached switches). Session file names are globally unique
  // (timestamp.nanos-model), so comparing by basename keeps the identity check
  // while tolerating spelling drift. Recovery copies keep their
  // -recovery-<hash> suffix and still never match.
  const metaPath = (state.meta?.sessionPath ?? "").trim();
  if (!metaPath) return true;
  return pathBasename(metaPath) === pathBasename(expectedSessionPath);
}

// Task 232 (M-audit): a reset-surface hydrate legitimately empties the
// surface (items and prefix cleared), which then reads as "nothing cached"
// on the next switch even though the transcript-store LRU still holds the
// projection that very reload fetched. When the surface is empty and the
// identity still matches, the caller may serve history from the local
// snapshot (local-snapshot) instead of a full reload. Only the emptied
// surface takes this path — a non-empty surface goes through the regular
// reusable-transcript contract.
export function hasResidentSnapshotForEmptySurface(
  state: (HydrateLiveState & { meta?: SessionHydrateIdentity }) | undefined,
  sessionPath?: string,
): boolean {
  if (!state || state.items.length > 0) return false;
  const expected = (sessionPath ?? "").trim();
  if (!expected) return false;
  const metaPath = (state.meta?.sessionPath ?? "").trim();
  if (!metaPath) return false;
  return pathBasename(metaPath) === pathBasename(expected);
}

/** Case-insensitive file-name tail of a session path (Windows-folded). */
function pathBasename(p: string): string {
  const norm = p.replace(/[\\/]+/g, "\\").toLowerCase();
  const idx = norm.lastIndexOf("\\");
  return idx >= 0 ? norm.slice(idx + 1) : norm;
}

/**
 * Task 151: why hasReusableCachedTranscript said no (empty string = reusable).
 * Logged on the no-reusable-cache branch so one desktop.log line is enough to
 * tell a genuine eviction from a spelling drift — the 2026-09-17 investigation
 * stalled exactly because only the reason label was recorded.
 */
export function explainReusableCache(
  state: (HydrateLiveState & { meta?: SessionHydrateIdentity }) | undefined,
  sessionPath?: string,
): string {
  if (!state) return "no resident state";
  if (state.items.length === 0) return "resident items empty";
  const expected = (sessionPath ?? "").trim();
  if (!expected) return "";
  const metaPath = (state.meta?.sessionPath ?? "").trim();
  if (!metaPath) return "";
  if (pathBasename(metaPath) !== pathBasename(expected)) {
    return `sessionPath mismatch meta=${metaPath} expected=${expected}`;
  }
  return "";
}

// ── tl1653x: session-changed reload fingerprint gate ─────────────────────────
//
// A session_changed+sessionReset event orders a full reload (head switch from
// /switch, /branch, /rewind — and, since tl1653 F1, the Diet/self-heal rewrite).
// The resume flow already rendered that content once (the startup replace-surface
// hydrate); when the rewrite did not actually move this session file's content
// (same revision + digest), the ordered reload re-poured the identical page over
// the resident surface — the "resume 后同内容渲染两次" report (two surface batches
// for one unchanged session). The gate compares the resident surface fingerprint
// against a fresh branch-meta read: a proven match skips the second pour, any
// unknown or differing fingerprint keeps the reload (rewind/branch semantics stay
// conservative — an unverifiable state always reloads).
export function sessionChangedReloadNeeded(
  resident: { historyRevision?: number; historyDigest?: string } | undefined,
  fresh: { sessionRevision?: number; sessionDigest?: string } | undefined,
): boolean {
  const residentRev = resident?.historyRevision;
  const freshRev = fresh?.sessionRevision;
  if (typeof residentRev !== "number" || residentRev <= 0) return true;
  if (typeof freshRev !== "number" || freshRev <= 0) return true;
  const residentDigest = (resident?.historyDigest ?? "").trim();
  const freshDigest = (fresh?.sessionDigest ?? "").trim();
  if (residentDigest && freshDigest && residentDigest !== freshDigest) return true;
  return freshRev !== residentRev;
}

// An empty surface has to apply history or switch-back shows Welcome. A turn
// that has already streamed rows keeps them — but a tab with no history page
// behind it still gets one, prepended, instead of a blank transcript above the
// live turn. Only an already-hydrated live turn is left alone. An idle
// same-fingerprint resident page that is shorter than the visible transcript
// is skipped so Retry/clear cannot roll the chat back.
export function hydratedHistoryApplyMode(
  skipHistory: boolean,
  hasProjection: boolean,
  foregroundTurnActive: boolean,
  state: HydrateLiveState | undefined,
  projection?: HydrateProjection,
): HydratedHistoryApplyMode {
  // Task 232: skipHistory normally means "surface already shows history".
  // The reset-emptied-surface case is the exception: it holds nothing, so the
  // local snapshot the caller peeked from the LRU must be applied (replace)
  // or the switch-back renders an empty transcript.
  if (skipHistory && (state?.items.length ?? 0) > 0) return "skip";
  if (!hasProjection) return "skip";
  if (skipHistory) return "replace";
  if (!foregroundTurnActive) {
    if (isStaleResidentProjection(state, projection)) return "skip";
    // tl2016: rows sitting on a surface with NO history page behind them are
    // unhydrated live rows — on a fresh process (update restart) that is the
    // auto-resume announce row that crossed the wire before the startup page
    // landed. "No page behind" needs BOTH marks absent: no prefix count and
    // no page fingerprint (a landed page stamps revision/digest even where
    // the prefix count predates tracking). A plain replace here wipes the
    // row, and the resumed turn then streams with no user row to group under
    // — the resumed content merges into the last pre-restart turn
    // ("restart后回合边界混渲染", fixed only by a tab switch). Rebase keeps
    // the live tail (task 316 stable-id union) and collapses a same-text
    // persisted twin (tl1902 userLiveRowPageTwin), so a late page that
    // already carries the persisted announce never double-renders it either.
    const noPageBehind = (state?.historyPrefixCount ?? 0) === 0
      && !state?.historyRevision
      && !(state?.historyDigest ?? "").trim();
    if (noPageBehind && (state?.items.length ?? 0) > 0) return "rebase";
    return "replace";
  }
  if ((state?.items.length ?? 0) === 0 && !hasCachedLiveTurn(state)) return "replace";
  // 任务726 (2026-10-10 调研-1): a live turn over a resident page the fetch
  // just proved stale (projection revision strictly newer than the surface's)
  // must REBASE — the old "an already-hydrated running transcript is left
  // alone" skip assumed the resident page covers the fetched one, which is
  // exactly what a background turn (idle→steer→auto-open) invalidates: the
  // fetch landed in the bit bucket and the transcript stayed on the pre-turn
  // surface until the projector caught up on its own. history_rebase keeps
  // the live tail and dedups it against the page (task 316 stable-id union).
  if ((state?.historyTotalTurns ?? 0) === 0) return "prepend";
  return projectionNewerThanResident(state, projection) ? "rebase" : "skip";
}

type SignatureItem = {
  kind: string;
  id: string;
  text?: string;
  reasoning?: string;
  name?: string;
  level?: string;
  trigger?: string;
  messages?: number;
  surfaceKey?: string;
  generation?: number;
  /** tl2256 R4: the durable transcript identity when the row carries one. */
  messageId?: string;
};

function itemSignature(item: SignatureItem): string {
  switch (item.kind) {
    case "tool": return `tool|${item.id}|${item.name ?? ""}`;
    case "extension": return `extension|${item.surfaceKey ?? ""}|${item.generation ?? 0}`;
    case "compaction": return `compaction|${item.trigger ?? ""}|${item.messages ?? 0}`;
    default: return `${item.kind}|${item.level ?? ""}|${item.text ?? ""}|${item.reasoning ?? ""}`;
  }
}

// tl2256 R4 (B3 位置1 · removeIds 前置过滤)：同一消息判定。
//   双侧都带 durable messageId → 只认身份：同 id = 同一条；异 id = 不同消息，
//   绝不按正文折叠（现场实证：异 ID 同文退回文本比较 3/3 漏显——「非空旧页
//   前插把老问题认作新提交」的防误删承重墙）。
//   单侧缺身份 → 不判同（保守方向=保留 live 行，重复显示由合并层按身份/在场
//   证据裁决；提前删除不可逆，两害取其轻）。
//   双侧都缺身份 → 内容签名（旧数据兼容，行为与现状逐字节一致）。
function pageLiveSameMessage(page: SignatureItem, live: SignatureItem): boolean {
  if (page.messageId && live.messageId) return page.messageId === live.messageId;
  if (page.messageId || live.messageId) return false;
  return itemSignature(page) === itemSignature(live);
}

// A page read while its turn is live can already carry rows the live stream
// rendered. Only a suffix of the page can overlap a prefix of the live rows, so
// the longest such match is the duplicate set.
export function duplicateLiveItemIds(
  pageItems: readonly SignatureItem[],
  liveItems: readonly SignatureItem[],
): string[] {
  for (let k = Math.min(pageItems.length, liveItems.length); k > 0; k -= 1) {
    let same = true;
    for (let i = 0; i < k && same; i += 1) {
      same = pageLiveSameMessage(pageItems[pageItems.length - k + i], liveItems[i]);
    }
    if (same) return liveItems.slice(0, k).map((item) => item.id);
  }
  return [];
}

// ── task 316: stable-key union dedup (the main fix) ───────────────────────────
//
// The signature suffix match above has two hard preconditions, both broken in
// the field (see __tests__/history-merge-dedup.test.ts reproduction asserts):
//   L1 — ref-resolved patch between reads: same stable id, different text ⇒
//        signature mismatch ⇒ nothing removed.
//   L2 — reset window / off-head / non-contiguous overlap ⇒ longest run 0.
// The union of stable ids is the actual truth of "this row is already shown"
// (the steer inboxItemId precedent, useController :1930/:2443): a page row and
// a live row sharing an id are the same message regardless of text. Rows
// without ids keep the signature fallback — transient injections
// (session-context etc.) carry distinct ids by design and are never touched.

// retainedLiveTail computes the live rows that survive a rebase against the
// incoming page. Two keys, strictly ranked (task 316):
//   - rows WITH a stable id are judged by the id union alone — the patch
//     window (L1) changed their text, so a signature veto would wrongly keep
//     them, and id-distinct transients with identical content are design rows
//     the union deliberately leaves alone;
//   - rows WITHOUT an id fall back to the signature suffix match over the
//     id-less subset only, addressed by object identity (every id-less row
//     shares "" as an id, so ids cannot tell them apart).
// tl1802: 行 id 集合派生改读 surfaceAdmission 的 SSOT 访问器（消费者形态）——
// 装配层不再本地派生行 id 集合（唯一断言门禁守卫）。
export function retainedLiveTail<T extends { id?: string }>(liveTail: readonly T[], pageItems: readonly T[]): T[] {
  const pageIds = stableItemIdSet(pageItems);
  const idLessPage = pageItems.filter((item) => !item.id);
  const idLessLive = liveTail.filter((item) => !item.id);
  const idLessOverlap = longestSuffixHeadMatch(idLessPage, idLessLive);
  const idLessDupes = new Set<unknown>(idLessLive.slice(0, idLessOverlap));
  return liveTail.filter((item) => {
    if (item.id) return !pageIds.has(item.id);
    return !idLessDupes.has(item);
  });
}

// longestSuffixHeadMatch is the positional core of duplicateLiveItemIds (same
// signature rule) returning the overlap LENGTH instead of ids, so id-less rows
// can be addressed by object identity.
function longestSuffixHeadMatch(pageItems: readonly { id?: string }[], liveItems: readonly { id?: string }[]): number {
  for (let k = Math.min(pageItems.length, liveItems.length); k > 0; k -= 1) {
    let same = true;
    for (let i = 0; i < k && same; i += 1) {
      same = itemSignature(pageItems[pageItems.length - k + i] as SignatureItem) === itemSignature(liveItems[i] as SignatureItem);
    }
    if (same) return k;
  }
  return 0;
}

// prependRestAfterMerge computes the existing rows that stay when an older
// page is prepended: caller-provided removeIds (signature path) UNION the
// stable-id overlap with the page. The reducer applies this on top of its own
// remove-set so both keys always agree.
export function prependRestAfterMerge<T extends { id?: string }>(
  existing: readonly T[],
  pageItems: readonly T[],
  removeIds: readonly string[],
): T[] {
  const drop = new Set(removeIds);
  for (const id of stableItemIdSet(pageItems)) drop.add(id);
  return existing.filter((item) => !item.id || !drop.has(item.id));
}

// mergeDedupMissAfterMerge reports same-id duplicates still present in the
// merged result (task 316 observability): the signature match fired nothing
// AND the union could not help (id-less rows collapsed by content). It must
// never fire after this fix — a fired line is a new forensic scene, and its
// seq= ties it to the 268 switch grouping (one probe, both consumers).
export function countSameIdDuplicates(items: readonly { id?: string }[]): number {
  const seen = new Set<string>();
  let dup = 0;
  for (const item of items) {
    if (!item.id) continue;
    if (seen.has(item.id)) dup += 1;
    else seen.add(item.id);
  }
  return dup;
}

export function sameSessionPlaceholderItems<T>(
  target: SessionHydrateIdentity | undefined,
  prev: { meta?: SessionHydrateIdentity; items?: T[] } | undefined,
): T[] | undefined {
  return sameSessionHydrateIdentity(target, prev?.meta) ? prev?.items : undefined;
}

// ── tl1332 (tl1083 §5.1 最小档): resident-stale 大会话降级 ───────────────────
//
// 多写者会话的指纹必然动（保存/fork/inbox 轮在背后持续写），切回 tab 时
// resident-stale → 放弃缓存全量重载。45MB/5369+ 条的会话上这是一次秒级
// 主线程卡死（tl1083 实例③：后端读 771-841ms + 前端重灌数千条）。降级
// 形状与「关 tab 重开能缓解」的冷启动 tail 首绘（LoadSessionTail/任务
// 831③ 通道，后端只解码尾部窗口）同构：先用一个很浅的尾窗页换回指纹、
// 立即 hydrate_done 首绘，再在后台把整页取回、分片 prepend 补史。
//
// 门槛刻意收窄：仅 resident 核鲜失败且驻留页本身已证明很重（messages>N
// 或 bytes>M）才降级。小会话（两条腿都不中）一条指令都不变，快路径命中
// 不受影响；LRU 已驱逐（无驻留页）的冷开路径也不在本次范围。

/** 首绘尾窗页深（turns）。只服务首绘换指纹，完整页由后台补史恢复。 */
export const HISTORY_TAIL_FIRST_TURNS = 12;

/** 后台补史每片最大行数；片间让出主线程，保证无 >500ms 单任务。 */
export const HISTORY_FILL_CHUNK_ITEMS = 600;

/** messages>N 门槛：驻留页消息记录数（一条 provider 消息一条 record）。 */
export const TAIL_FIRST_PAGE_MIN_RECORDS = 1200;

/** bytes>M 门槛：驻留页已解码消息体字节。 */
export const TAIL_FIRST_PAGE_MIN_BYTES = 2 << 20;

/**
 * 驻留页是否重到「全量重载会卡死主线程」。stats 来自 transcriptStore
 * 的 sessionStats()（records = 消息条数，bodyBytes = 已解码消息体字节）；
 * undefined = 无驻留页（LRU 已驱逐），返回 false——冷开路径不在本件范围。
 */
export function residentPageHeavy(
  stats: { records: number; bodyBytes: number } | undefined,
): boolean {
  if (!stats) return false;
  return stats.records >= TAIL_FIRST_PAGE_MIN_RECORDS || stats.bodyBytes >= TAIL_FIRST_PAGE_MIN_BYTES;
}

/**
 * 把整页 items 切成补史分片（下标区间，升序覆盖 [0, items.length)）。
 * 空页返回空数组；余量片允许小于 chunkSize。
 */
export function planHistoryFillChunks(itemsLength: number, chunkSize: number): Array<[number, number]> {
  const chunks: Array<[number, number]> = [];
  if (itemsLength <= 0 || chunkSize <= 0) return chunks;
  for (let start = 0; start < itemsLength; start += chunkSize) {
    chunks.push([start, Math.min(start + chunkSize, itemsLength)]);
  }
  return chunks;
}

/**
 * 一个补史分片的 historyStartTurn：分片首条带 historyTurn 的行就是锚；
 * 一片里一行锚都没有（罕见：纯 tool/assistant 前缀片）时回退整页
 * startTurn——中间片的暂态值随后续分片被覆盖，只有最后落地的最老片
 * （调用方保证其 startTurn=整页起点）决定最终 historyStartTurn。
 */
export function fillChunkStartTurn(
  items: ReadonlyArray<unknown>,
  from: number,
  to: number,
  pageStartTurn: number,
): number {
  for (let i = from; i < to && i < items.length; i += 1) {
    const turn = (items[i] as { historyTurn?: number } | undefined)?.historyTurn;
    if (typeof turn === "number" && turn > 0) return turn;
  }
  return pageStartTurn;
}
