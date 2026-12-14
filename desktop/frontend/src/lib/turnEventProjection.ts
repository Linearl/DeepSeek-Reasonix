import { asArray } from "./array";
import { app } from "./bridge";
import { recordFrontendDiagnostic } from "./frontendDiagnosticBridge";
import type { TurnEventEnvelope, TurnEventReplayView, WireEvent } from "./types";

type WireHandler = (event: WireEvent) => void;
type ResetHandler = (tabId: string, replay: TurnEventReplayView) => Promise<boolean>;

const MAX_REPLAY_PAGES = 32;

// tl2216 P0-1: delivery-liveness thresholds. `DELIVERY_STALL_MS` bounds how long
// a ledger that is ahead of the surface may stay un-consumed before the pull
// self-heal fires; `GAP_STALL_MS` bounds a gap-repair that never drains (the
// G-04 deadlock). Var so the破坏即红 test can shrink them.
export let DELIVERY_STALL_MS = 5000;
export let GAP_STALL_MS = 5000;
export function __setDeliveryStallThresholdsForTest(deliveryMs: number, gapMs: number): void {
  DELIVERY_STALL_MS = deliveryMs;
  GAP_STALL_MS = gapMs;
}

// 任务469: a prompt-kind event stranded in the gap queue is a silently dead
// ask/approval/mcp panel — the same "arrived at the webview but never
// presented" shape the wire fences had. The stranded callback lets the owner
// trigger the authoritative prompt replay (seq-less, so it bypasses this
// projector entirely) instead of leaving the panel blocked on a stalled
// sequence repair.
function isPromptKindEvent(event: WireEvent): boolean {
  return event.kind === "ask_request" || event.kind === "approval_request" || event.kind === "mcp_interaction";
}

// TurnEventProjector is the per-tab ordered projection boundary. While a gap or
// checkpoint reset is being repaired, live events are held and applied only
// after the durable page and transcript prefix agree.
export class TurnEventProjector {
  private readonly sequenceByTab = new Map<string, number>();
  private readonly repairByTab = new Map<string, Promise<void>>();
  private readonly pendingRepairByTab = new Map<string, { afterSeq: number; runtimeEpoch?: string }>();
  private readonly gapQueueByTab = new Map<string, WireEvent[]>();
  private readonly epochByTab = new Map<string, string>();
  private readonly generationByTab = new Map<string, number>();
  private readonly projectingReplayByTab = new Set<string>();
  // tl1739: a voided cursor (epoch flip) loses the truth "the surface already
  // folded everything up to here". The next accepted live event then exposes a
  // fake gap from 0 and the repair re-pours the WHOLE durable ledger — every
  // painted row re-applied past any watermark that a rebuild reset in the same
  // window (the 20261120 duplicate-render incident). Keeping the pre-void
  // cursor as the repair's starting floor bounds the repair to genuinely
  // unseen events on the continuing-numbering shape; the restarted-numbering
  // shape is adjudicated inside replayGap from the response itself.
  private readonly preVoidCursorByTab = new Map<string, number>();
  // tl2216 P0-1（投递活性对账/停滞看门狗）: the highest `latest` the backend has
  // reported for each tab (observeRuntime) and when the surface last *advanced*
  // its projected cursor. Together they answer "is the ledger ahead of the
  // surface and the surface not catching up" — the delivery-liveness contract
  // the push channel never had. `gapSinceByTab` stamps when a gap queue first
  // formed and has not drained; that is the repair-failed (gap-deadlock) shape.
  private readonly latestByTab = new Map<string, number>();
  private readonly advancedAtByTab = new Map<string, number>();
  private readonly gapSinceByTab = new Map<string, number>();
  private strandedHandler?: (tabId: string) => void;
  private deliveryStallHandler?: (tabId: string, reason: string) => void;
  private handler: WireHandler = () => {};
  private resetHandler?: ResetHandler;

  bind(handler: WireHandler) { this.handler = handler; }
  unbind(handler: WireHandler) { if (this.handler === handler) this.handler = () => {}; }
  bindReset(handler: ResetHandler) { this.resetHandler = handler; }
  unbindReset(handler: ResetHandler) { if (this.resetHandler === handler) this.resetHandler = undefined; }
  onPromptsStranded(handler?: (tabId: string) => void) { this.strandedHandler = handler; }
  // tl2216 P0-1: fired by deliveryStallVerdict when the surface is provably not
  // consuming a ledger that is advancing (or a gap repair is stuck). The owner
  // triggers the pull self-heal (hydrate reload — the automated 「关 tab 重开」).
  onDeliveryStall(handler?: (tabId: string, reason: string) => void) { this.deliveryStallHandler = handler; }
  // tl1739: whether a ledger replay is mid-flight on this tab. The wire layer
  // uses it to dispatch replayed text deltas ONE SEGMENT EACH instead of into
  // the shared rAF batch — a batch would merge a re-projected folded delta
  // with the next new delta under the max seq, so the watermark could no
  // longer drop the folded prefix and it re-streamed onto the painted bubble
  // (the 20261120 duplicate-render incident).
  isProjectingReplay(tabId: string): boolean {
    return this.projectingReplayByTab.has(tabId);
  }

  // Runs at every repair terminal that can leave prompt-kind events sitting in
  // the gap queue (failed/abandoned repair, page budget exhausted, epoch
  // mismatch early-return). Firing the handler triggers the backend prompt
  // replay, which re-presents the panel without depending on this projector.
  private reportStrandedPrompts(tabId: string): void {
    if (!this.strandedHandler) return;
    const queued = this.gapQueueByTab.get(tabId);
    if (!queued?.some(isPromptKindEvent)) return;
    this.strandedHandler(tabId);
  }

  release(tabId: string) {
    this.generationByTab.set(tabId, (this.generationByTab.get(tabId) ?? 0) + 1);
    this.sequenceByTab.delete(tabId);
    this.gapQueueByTab.delete(tabId);
    this.epochByTab.delete(tabId);
    this.preVoidCursorByTab.delete(tabId);
    this.projectingReplayByTab.delete(tabId);
    this.pendingRepairByTab.delete(tabId);
    this.repairByTab.delete(tabId);
    this.latestByTab.delete(tabId);
    this.advancedAtByTab.delete(tabId);
    this.gapSinceByTab.delete(tabId);
  }

  // `replayAfter` is the backend's durable floor of events this webview has not
  // provably seen (Ledger.ProjectionCursor: turnStartSeq-1 while a turn is
  // live, latest once terminal/compacted). 任务675: seeding a fresh cursor at
  // `latest` when that floor is known is SELF-SEALING — the seed jumps past
  // turn-head events that were never delivered (session rebind while the
  // backend turn already runs, the one-click-analysis shape), and every later
  // observeRuntime sees latest == projected so the `latest > projected`
  // back-fill can never fire again. The floor outranks the active flag: an
  // idle session's floor IS latest (terminal/compacted), so trusting it costs
  // no replay on the paths the active gate used to protect.
  observeRuntime(tabId: string, runtimeEpoch: string | undefined, latest: number, replayAfter: number | undefined, _active = false) {
    if (runtimeEpoch && runtimeEpoch !== this.epochByTab.get(tabId)) {
      this.generationByTab.set(tabId, (this.generationByTab.get(tabId) ?? 0) + 1);
      this.epochByTab.set(tabId, runtimeEpoch);
      this.sequenceByTab.delete(tabId);
      this.gapQueueByTab.delete(tabId);
      // tl1739: a fresh authoritative seed from the snapshot supersedes the
      // pre-void hint — the snapshot's durable floor is the better truth.
      this.preVoidCursorByTab.delete(tabId);
      this.pendingRepairByTab.delete(tabId);
      this.repairByTab.delete(tabId);
    }
    let projected = this.sequenceByTab.get(tabId);
    if (projected === undefined) {
      projected = Math.min(replayAfter ?? latest, latest);
      this.sequenceByTab.set(tabId, projected);
      this.advancedAtByTab.set(tabId, Date.now());
    }
    // tl2216 P0-1: record the ledger's high-water mark. `latest > projected` is
    // exactly "the ledger is ahead of the surface" — the delivery-liveness
    // disagreement the push channel never reported. deliveryStallVerdict reads
    // this alongside the surface's last advance to decide whether the surface is
    // stuck (ledger moving, surface not) or merely in a transient repair.
    if (latest > (this.latestByTab.get(tabId) ?? 0)) {
      this.latestByTab.set(tabId, latest);
    }
    if (latest > projected) this.requestReplay(tabId, projected, runtimeEpoch);
  }

  acceptLive(tabId: string, event: WireEvent, runtimeEpoch?: string): boolean {
    if (this.projectingReplayByTab.has(tabId)) return true;
    if (typeof event.seq !== "number" || event.seq <= 0) return true;
    const voided = !this.sequenceByTab.has(tabId);
    const last = this.sequenceByTab.get(tabId) ?? 0;
    if (event.seq <= last) return false;
    if (this.repairByTab.has(tabId) || event.seq > last + 1) {
      const queued = this.gapQueueByTab.get(tabId) ?? [];
      queued.push(event);
      this.gapQueueByTab.set(tabId, queued);
      // tl2216 P0-1: stamp the gap's first formation — a queue that never drains
      // is the repair-failed deadlock (G-04) whose symptom is a permanently
      // silent tab. Cleared when the queue empties (below / replayGap drain).
      if (!this.gapSinceByTab.has(tabId)) this.gapSinceByTab.set(tabId, Date.now());
      if (!this.repairByTab.has(tabId)) {
        // tl1739: a voided cursor must not blind-start the repair at 0 — the
        // pre-void cursor is the floor of what the surface already folded.
        const repairFrom = voided ? (this.preVoidCursorByTab.get(tabId) ?? last) : last;
        this.requestReplay(tabId, repairFrom, event.runtimeEpoch ?? runtimeEpoch);
      }
      return false;
    }
    this.sequenceByTab.set(tabId, event.seq);
    this.advancedAtByTab.set(tabId, Date.now());
    return true;
  }

  // tl2216 P0-1: whether the surface is provably not consuming a ledger that is
  // advancing, or a gap repair has been stuck past its budget. Returns the stall
  // reason when a pull self-heal is warranted; undefined = healthy / transient.
  // Thresholds are external so the破坏即红 test can shrink them.
  deliveryStallVerdict(tabId: string, now: number): string | undefined {
    const gapSince = this.gapSinceByTab.get(tabId);
    const gapQueue = this.gapQueueByTab.get(tabId);
    if (gapQueue && gapQueue.length > 0 && gapSince !== undefined) {
      if (now - gapSince >= GAP_STALL_MS) return "gap_repair_stuck";
    }
    const latest = this.latestByTab.get(tabId) ?? 0;
    const projected = this.sequenceByTab.get(tabId) ?? 0;
    const advancedAt = this.advancedAtByTab.get(tabId) ?? 0;
    if (latest > projected && advancedAt > 0 && now - advancedAt >= DELIVERY_STALL_MS) {
      return "ledger_ahead_surface_stalled";
    }
    return undefined;
  }

  // tl2216 P0-1: evaluate the stall and, when warranted, fire the self-heal
  // handler exactly once per episode (the already-projected/gap state resets it).
  // Returns the reason when a heal was requested — used by the watchdog timer.
  checkDeliveryStall(tabId: string, now = Date.now()): string | undefined {
    const reason = this.deliveryStallVerdict(tabId, now);
    if (!reason) return undefined;
    if (this.deliveryStallHandler) this.deliveryStallHandler(tabId, reason);
    // Reset the episode so one stall does not re-fire every tick: advance the
    // stamped time (a re-arm) and, for the gap shape, keep the queue but move
    // its clock so the next fire is a fresh threshold away. The owner's heal
    // (hydrate reload) resets the projector wholesale via release+reseed.
    this.advancedAtByTab.set(tabId, now);
    this.gapSinceByTab.set(tabId, now);
    return reason;
  }

  // tl1653x: fence-anchor/projector epoch single-point alignment. The wire
  // fence anchor (runtimeEpochByTabRef) is re-armed by every meta refresh
  // (loadMetaForTab), but this projector's epochByTab only moves through
  // observeRuntime — which runs solely inside dispatchRuntimeStatusForTab. A
  // controller rebuild (resume, Diet/self-heal rewrite, effort switch) flips
  // the runtime epoch; the fence reconcile re-arms the ANCHOR, the next event
  // passes the fence into acceptLive, exposes its seq gap, and requests a
  // replay — which then early-returns at replayGap's epoch check because the
  // PROJECTOR still holds the old epoch (requestedEpoch=new vs currentEpoch=old).
  // Every reasoning/text delta dropped by the fence stays un-filled until a tab
  // switch reseeds the cursor — the "thinking block appears only after
  // switching tabs" report. Re-arming the anchor and the projector in the same
  // breath keeps the two epoch authorities from diverging; the teardown matches
  // observeRuntime's epoch-flip branch byte for byte (an epoch flip voids the
  // old epoch's cursor, queues, and in-flight repair).
  reanchorEpoch(tabId: string, runtimeEpoch: string | undefined) {
    if (!runtimeEpoch || runtimeEpoch === this.epochByTab.get(tabId)) return;
    // tl1739: preserve the folded truth across the void — the pre-void cursor
    // becomes the next repair's floor (see preVoidCursorByTab). Cleared on
    // release and on the next authoritative flip (observeRuntime), kept here:
    // this flip IS the one that created the void it describes.
    const preVoid = this.sequenceByTab.get(tabId);
    if (preVoid !== undefined) this.preVoidCursorByTab.set(tabId, preVoid);
    this.generationByTab.set(tabId, (this.generationByTab.get(tabId) ?? 0) + 1);
    this.epochByTab.set(tabId, runtimeEpoch);
    this.sequenceByTab.delete(tabId);
    this.gapQueueByTab.delete(tabId);
    this.pendingRepairByTab.delete(tabId);
    this.repairByTab.delete(tabId);
  }

  // tl2003 验收②（fence 对账主动回填）：内容 fence 丢弃 turn 增量后，对账
  // 体此前依赖「下一条放行事件暴露 seq 缺口 → acceptLive 触发权威重放」的
  // 被动假设。tl2003 现场两个条件把它打破：①promote 重建/会话身份搬迁后，
  // 会话移动 follow 的 release/重播种让游标自愈到后端 floor（turn 已终态时
  // floor=latest，`latest > projected` 永假）；②搬迁窗后的事件全部 seq-less
  // （账本未绑窗内 append 不落账），永不暴露缺口。结果：被吞增量既无重放请
  // 求、也无历史覆盖，只能关 tab 重开。本方法把对账改成主动：对账体在锚重
  // 挂后带着本 episode 最早被吞的 seq 调用，游标强制压回被吞段之前并请求
  // 持久账本重放——重放通道不带 sessionGeneration（fence 不拦），已上屏内
  // 容由 657 水位线与 tl1739r2 turn-id 去重防双绘。beforeSeq 是最早被吞事件
  // 的 seq（游标压到 beforeSeq-1）；无防御价值时（≤0）忽略。
  requestFenceBackfill(tabId: string, beforeSeq: number): void {
    if (typeof beforeSeq !== "number" || beforeSeq <= 0) return;
    const floor = beforeSeq - 1;
    this.sequenceByTab.set(tabId, floor);
    this.requestReplay(tabId, floor, this.epochByTab.get(tabId));
  }

  private requestReplay(tabId: string, afterSeq: number, runtimeEpoch?: string) {
    if (typeof app.TurnEventsForTab !== "function") return;
    if (this.repairByTab.has(tabId)) {
      this.pendingRepairByTab.set(tabId, { afterSeq, runtimeEpoch });
      return;
    }
    const generation = this.generationByTab.get(tabId) ?? 0;
    const repair = this.replayGap(tabId, afterSeq, runtimeEpoch, generation)
      .catch((error) => recordFrontendDiagnostic("runtime", "turn-events-gap-repair-failed", {
        afterSeq: this.sequenceByTab.get(tabId) ?? afterSeq,
        error: error instanceof Error ? error.message : String(error),
      }))
      .finally(() => {
        if (this.repairByTab.get(tabId) !== repair) return;
        this.repairByTab.delete(tabId);
        const pending = this.pendingRepairByTab.get(tabId);
        // 任务469: a repair that ended without draining the gap queue must not
        // strand a pending ask/approval panel behind a stalled sequence. Only
        // at the true terminal — a follow-up repair continuation gets first
        // crack at the queue.
        if (!pending) this.reportStrandedPrompts(tabId);
        if (!pending) return;
        this.pendingRepairByTab.delete(tabId);
        this.requestReplay(tabId, pending.afterSeq, pending.runtimeEpoch);
      });
    this.repairByTab.set(tabId, repair);
  }

  private async replayGap(tabId: string, afterSeq: number, requestedEpoch: string | undefined, generation: number) {
    // tl2216 G2（游标不回拨）: the repair's floor is a *hint* about what the
    // surface may not have folded yet — it is NOT permission to rewind the
    // high-water mark. Before this clamp, any caller (acceptLive's
    // `preVoidCursor` floor, observeRuntime's `latest > projected` reseed, a
    // stale `afterSeq`) could push the cursor backwards, letting the durable
    // ledger re-pour the already-folded prefix onto the surface — the tl1902 /
    // tl2183 duplicate-render face. The folded truth (sequenceByTab) only
    // moves forward; a repair that legitimately needs a rewind must go
    // through a true reset path (epoch flip / resetRequired checkpoint).
    const alreadyProjected = this.sequenceByTab.get(tabId);
    let cursor = typeof alreadyProjected === "number" && alreadyProjected > afterSeq ? alreadyProjected : afterSeq;
    for (let page = 0; page < MAX_REPLAY_PAGES; page += 1) {
      if ((this.generationByTab.get(tabId) ?? 0) !== generation) return;
      const replay = await app.TurnEventsForTab!(tabId, cursor);
      if ((this.generationByTab.get(tabId) ?? 0) !== generation) return;
      const currentEpoch = this.epochByTab.get(tabId);
      if ((requestedEpoch && currentEpoch && requestedEpoch !== currentEpoch) ||
        (replay.runtimeEpoch && currentEpoch && replay.runtimeEpoch !== currentEpoch)) {
        // 任务469: this early return used to be fully silent — the repair gave
        // up and every queued event (prompt cards included) stayed stranded
        // with no trace and no recovery. Name the stall; the repair's finally
        // terminal reports stranded prompts (single reporting point).
        recordFrontendDiagnostic("runtime", "turn-events-gap-repair-epoch-mismatch", {
          afterSeq: cursor,
          requestedEpoch: requestedEpoch ?? "",
          currentEpoch: currentEpoch ?? "",
          replayEpoch: replay.runtimeEpoch ?? "",
        });
        return;
      }

      const envelopes = asArray(replay.events).slice().sort((a, b) => a.seq - b.seq);
      // tl1739: a repair that starts from a pre-void floor (or any blind high
      // guess) can land on a ledger whose numbering RESTARTED beneath it (new
      // session head, crash-analysis rebind): every envelope sits at or below
      // the floor and the page comes back empty. The empty page alone would
      // end the repair and drain nothing; the queued small-seq events would
      // then be dropped as duplicates of a numbering the surface never folded
      // (the 657 live-tail loss shape). Adjudicate on page 0: the ledger's
      // latest sitting strictly behind the requested position IS the restart
      // signal — drop the floor to the checkpoint boundary and re-fetch.
      if (page === 0 && !replay.resetRequired && envelopes.length === 0) {
        const restartFloor = Math.max(0, replay.floorSeq - 1);
        // tl2216 G2: this is the ONE place a rewind is legitimately allowed —
        // an actual ledger restart (new session head / crash-analysis rebind)
        // has to re-project from the new floor. But `afterSeq` in the `behind`
        // comparison is now the *clamped* cursor (post-G2), so a restart still
        // reads correctly; and the rewound cursor is written back only when
        // the restart signal is real, not as a side-effect of any hint.
        const behind = replay.latestSeq > 0
          ? replay.latestSeq < afterSeq
          : restartFloor < afterSeq;
        if (behind && restartFloor < cursor) {
          cursor = restartFloor;
          this.sequenceByTab.set(tabId, cursor);
          continue;
        }
      }

      if (replay.resetRequired) {
        if (!this.resetHandler || !(await this.resetHandler(tabId, replay))) {
          throw new Error("turn event checkpoint reset could not hydrate the transcript");
        }
        if ((this.generationByTab.get(tabId) ?? 0) !== generation) return;
        cursor = Math.max(0, replay.floorSeq - 1);
        this.sequenceByTab.set(tabId, cursor);
      }

      for (const envelope of envelopes) {
        if (envelope.seq <= cursor) continue;
        if (envelope.seq !== cursor + 1) throw new Error(`turn event replay gap after ${cursor}`);
        this.projectEnvelope(tabId, envelope, requestedEpoch);
        cursor = envelope.seq;
        this.sequenceByTab.set(tabId, cursor);
      }
      if (replay.hasMore) {
        const next = replay.nextAfterSeq;
        if (next !== cursor) throw new Error(`turn event replay cursor mismatch: projected ${cursor}, backend ${next}`);
        if (envelopes.length === 0) throw new Error("turn event replay made no progress");
        continue;
      }

      const pending = asArray(this.gapQueueByTab.get(tabId)).slice().sort((a, b) => (a.seq ?? 0) - (b.seq ?? 0));
      this.gapQueueByTab.delete(tabId);
      this.gapSinceByTab.delete(tabId);
      const remaining: WireEvent[] = [];
      for (const live of pending) {
        // tl1848: the terminal drain dispatch rides the same
        // authoritative-replay flag as projectEnvelope below. Without it every
        // drained live event re-entered acceptLive while this repair promise
        // was still pending (its finally had not run, so repairByTab still
        // held the tab) and was re-queued instead of delivered: the drain
        // drained nothing, the cursor stalled right below the queued prompt
        // card, and an ask waiting on a quiet turn — no further live events,
        // no snapshot reconcile while the user keeps watching the tab — never
        // mounted its panel (the tl1848 "session stuck waiting, no AskCard,
        // no toast" shape). These events are already sequence-adjacent
        // (cursor+1) by the drain's own admission, so the replay face is the
        // correct admission path; fence/generation gates upstream in the
        // handler keep adjudicating as before.
        this.projectingReplayByTab.add(tabId);
        try {
          if (typeof live.seq !== "number" || live.seq <= 0) {
            this.handler(live);
            continue;
          }
          if (live.seq <= cursor) continue;
          if (live.seq !== cursor + 1) {
            remaining.push(live);
            continue;
          }
          this.handler(live);
          cursor = live.seq;
          this.sequenceByTab.set(tabId, cursor);
        } finally {
          this.projectingReplayByTab.delete(tabId);
        }
      }
      if (remaining.length === 0) return;
      this.gapQueueByTab.set(tabId, remaining);
      if (!this.gapSinceByTab.has(tabId)) this.gapSinceByTab.set(tabId, Date.now());
    }
    recordFrontendDiagnostic("runtime", "turn-events-gap-repair-incomplete", {
      afterSeq: this.sequenceByTab.get(tabId) ?? cursor,
    });
    this.reportStrandedPrompts(tabId);
  }

  private projectEnvelope(tabId: string, envelope: TurnEventEnvelope, runtimeEpoch?: string) {
    const durable = envelope?.event;
    if (!durable || typeof envelope.seq !== "number") return;
    this.projectingReplayByTab.add(tabId);
    try {
      this.handler({
        ...durable,
        turnId: envelope.turnId || durable.turnId,
        seq: envelope.seq,
        status: (envelope.status || durable.status) as WireEvent["status"],
        tabId,
        runtimeEpoch: envelope.runtimeEpoch ?? runtimeEpoch,
      });
    } finally {
      this.projectingReplayByTab.delete(tabId);
    }
  }
}
