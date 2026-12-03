// turnTrace —— tl1979 观测基建一期：前端三环节 span（subscription-deliver /
// reducer-commit / render-flush）。
//
// 与 Go 侧 internal/turntrace 同一 trace 模型：trace_id = turn_id；每 stage
// 每回合至多 begin/end 两行（text/reasoning 增量只计数，绝不逐 delta 打
// 行）；span 行落 desktop.log 走既有 reportFrontendLog 通道（feature=
// turn-trace，detail 内 k=v；binding 异步故 ts 由前端自带，聚合脚本用
// 前端钟而非 Go 落盘钟）。回合收口时另发一行 feature=turn-metrics 汇总
// （desktop/turn_trace_app.go 特判解析并入 telemetry.json）。
//
// 只增不改：useController.ts 的接入全部为独立调用行（handleWireEvent 入口
// noteWire、两处丢弃分支 noteFenceDrop/noteReplaySkip、dispatchTo 内
// noteCommit）；本模块自持状态与 rAF，不触碰滚动/渲染逻辑。
//
// 红线：span/汇总行只携带 turnId/tabId/计数/毫秒边界，不携带任何消息正文。

import { reportFrontendLog } from "./frontendLog";

/** noteWire 只读这三个字段；lite 形态让测试与消费方都不必拖整个 WireEvent。 */
export type WireEventLite = { kind?: string; turnId?: string; tabId?: string };

// 前端三 stage 的 span 名（与 Go 侧枚举同一命名面）。
export const TURN_TRACE_SPANS = ["subscription-deliver", "reducer-commit", "render-flush"] as const;
export type TurnTraceSpan = (typeof TURN_TRACE_SPANS)[number];

export interface TurnTraceEnv {
	now(): number;
	raf(cb: () => void): number;
	caf(handle: number): void;
	report(feature: string, message: string, detail?: string, level?: "info" | "warn" | "error"): void;
}

function defaultEnv(): TurnTraceEnv {
	return {
		now: () => Date.now(),
		raf: (cb) => requestAnimationFrame(() => cb()),
		caf: (handle) => cancelAnimationFrame(handle),
		report: (feature, message, detail, level) => reportFrontendLog(feature, message, detail, level ?? "info"),
	};
}

// maxOpenTurnsFE 与 Go 侧同理设上界：丢失 turn_done 的回合被逐出时按已观测
// 数据收口（补 end 行与汇总行，标 evicted=1），状态必有界。
const maxOpenTurnsFE = 128;

interface TurnTraceSpanState {
	beginTs: number;
	endTs: number;
	deltas: number;
	open: boolean;
}

interface TurnTraceTurnState {
	turnId: string;
	tabId: string;
	spans: Record<TurnTraceSpan, TurnTraceSpanState>;
	fenceDrops: number;
	replaySkips: number;
	closing: boolean; // turn_done 已过 subscription-deliver
	pendingFlush: boolean; // 本帧有增量待冲刷计数
	rafHandle: number | null;
}

function newTurnState(turnId: string, tabId: string, ts: number): TurnTraceTurnState {
	const zero = (open: boolean): TurnTraceSpanState => ({ beginTs: ts, endTs: ts, deltas: 0, open });
	return {
		turnId,
		tabId,
		spans: {
			"subscription-deliver": zero(false),
			"reducer-commit": zero(false),
			"render-flush": zero(false),
		},
		fenceDrops: 0,
		replaySkips: 0,
		closing: false,
		pendingFlush: false,
		rafHandle: null,
	};
}

const activeTurnByTab = new Map<string, string>();
const turns = new Map<string, TurnTraceTurnState>();
const openOrder: string[] = [];

let env: TurnTraceEnv = defaultEnv();

/** 测试注入时钟/rAF/上报通道；生产保持默认。 */
export function configureTurnTrace(next: TurnTraceEnv): void {
	env = next;
}

export function resetTurnTraceForTest(): void {
	turns.clear();
	activeTurnByTab.clear();
	openOrder.length = 0;
	env = defaultEnv();
}

function spanLine(state: TurnTraceTurnState, span: TurnTraceSpan, phase: "begin" | "end"): void {
	const sp = state.spans[span];
	const dur = Math.max(0, (phase === "begin" ? sp.beginTs : sp.endTs) - sp.beginTs);
	env.report(
		"turn-trace",
		"span",
		`phase=${phase} trace_id=${state.turnId} span=${span} ts=${phase === "begin" ? sp.beginTs : sp.endTs} dur_ms=${dur} deltas=${sp.deltas}`,
	);
}

function ensureTurn(turnId: string, tabId: string, ts: number): TurnTraceTurnState {
	let t = turns.get(turnId);
	if (!t) {
		t = newTurnState(turnId, tabId, ts);
		turns.set(turnId, t);
		openOrder.push(turnId);
		if (openOrder.length > maxOpenTurnsFE) evictOldest();
	}
	return t;
}

function evictOldest(): void {
	const oldest = openOrder.shift();
	if (!oldest) return;
	const t = turns.get(oldest);
	if (!t) return;
	finalizeTurn(t, true);
}

function scheduleFlush(t: TurnTraceTurnState): void {
	t.pendingFlush = true;
	if (t.rafHandle !== null) return;
	t.rafHandle = env.raf(() => {
		t.rafHandle = null;
		onFlushFrame(t);
	});
}

function onFlushFrame(t: TurnTraceTurnState): void {
	if (t.pendingFlush) {
		t.pendingFlush = false;
		const sp = t.spans["render-flush"];
		if (!sp.open) {
			sp.open = true;
			sp.beginTs = env.now();
			spanLine(t, "render-flush", "begin");
		}
		sp.deltas += 1;
		sp.endTs = env.now();
	}
	if (t.closing) {
		// turn_done 已过 subscription-deliver：收口在本帧边界（reducer-commit
		// 与其冲刷若同帧发生，计数已先于此并入）。reducer no-op（prev===next
		// 不派发 noteCommit）时收口也不受影响——汇总不丢失。
		finalizeTurn(t, false);
	}
}

function finalizeTurn(t: TurnTraceTurnState, evicted: boolean): void {
	if (t.rafHandle !== null) {
		env.caf(t.rafHandle);
		t.rafHandle = null;
	}
	const now = env.now();
	for (const span of TURN_TRACE_SPANS) {
		const sp = t.spans[span];
		if (!sp.open) {
			// 回合穿过了本 stage 但该 stage 从未开启（如无增量直落 turn_done）：
			// 记零长 span，保持瀑布图「该 stage 已到达」的诚实呈现。已开过的
			// stage 在开启时已发过真 begin 行，不再重发。
			sp.open = true;
			sp.beginTs = now;
			sp.endTs = now;
			spanLine(t, span, "begin");
		}
		spanLine(t, span, "end");
	}
	const parts = [
		`trace_id=${t.turnId}`,
		`tab=${t.tabId}`,
		`sub_deltas=${t.spans["subscription-deliver"].deltas}`,
		`commit_deltas=${t.spans["reducer-commit"].deltas}`,
		`flush_count=${t.spans["render-flush"].deltas}`,
		`fence_drops=${t.fenceDrops}`,
		`replay_skips=${t.replaySkips}`,
	];
	if (evicted) parts.push("evicted=1");
	env.report("turn-metrics", "turn", parts.join(" "));
	turns.delete(t.turnId);
	const i = openOrder.indexOf(t.turnId);
	if (i >= 0) openOrder.splice(i, 1);
	if (activeTurnByTab.get(t.tabId) === t.turnId) activeTurnByTab.delete(t.tabId);
}

function resolveTurn(turnId: string | undefined, tabId: string, ts: number): TurnTraceTurnState | undefined {
	if (turnId) return ensureTurn(turnId, tabId, ts);
	const active = activeTurnByTab.get(tabId);
	return active ? turns.get(active) ?? undefined : undefined;
}

/**
 * noteWire —— handleWireEvent 入口的独立打点行（subscription-deliver）。
 * delta 类只计数；turn_started 开窗；turn_done 关窗（终态汇总延后到
 * render-flush 帧边界，保证三 stage 计数齐全）。
 */
export function noteWire(e: WireEventLite, tabId: string): void {
	if (!tabId) return;
	const kind = e.kind;
	const ts = env.now();
	if (kind === "turn_started") {
		if (e.turnId) {
			activeTurnByTab.set(tabId, e.turnId);
			const t = ensureTurn(e.turnId, tabId, ts);
			const sp = t.spans["subscription-deliver"];
			if (!sp.open) {
				sp.open = true;
				sp.beginTs = ts;
				spanLine(t, "subscription-deliver", "begin");
			}
		}
		return;
	}
	if (kind === "text" || kind === "reasoning") {
		const t = resolveTurn(e.turnId, tabId, ts);
		if (!t) return;
		const sp = t.spans["subscription-deliver"];
		if (!sp.open) {
			sp.open = true;
			sp.beginTs = ts;
			spanLine(t, "subscription-deliver", "begin");
		}
		sp.deltas += 1;
		sp.endTs = ts;
		return;
	}
	if (kind === "turn_done") {
		const t = resolveTurn(e.turnId, tabId, ts);
		if (!t) return;
		const sp = t.spans["subscription-deliver"];
		if (!sp.open) {
			sp.open = true;
			sp.beginTs = ts;
		}
		sp.endTs = ts;
		t.closing = true;
		scheduleFlush(t); // 收口排在本帧边界，保证同帧的 commit/冲刷计数先并入
	}
}

/**
 * noteCommit —— dispatchTo 内的独立打点行（reducer-commit）。非流式 action
 * 首行即返，主派发路径零额外工作。
 */
export function noteCommit(
	tabId: string,
	action: { type: string; e?: { kind?: string; turnId?: string }; segments?: readonly unknown[] },
): void {
	const ts = env.now();
	if (action.type === "stream_batch") {
		const t = resolveTurn(undefined, tabId, ts);
		if (!t) return;
		const sp = t.spans["reducer-commit"];
		if (!sp.open) {
			sp.open = true;
			sp.beginTs = ts;
			spanLine(t, "reducer-commit", "begin");
		}
		sp.deltas += action.segments ? action.segments.length : 0;
		sp.endTs = ts;
		scheduleFlush(t);
		return;
	}
	if (action.type === "event" && action.e) {
		const kind = action.e.kind;
		if (kind === "text" || kind === "reasoning") {
			const t = resolveTurn(action.e.turnId, tabId, ts);
			if (!t) return;
			const sp = t.spans["reducer-commit"];
			if (!sp.open) {
				sp.open = true;
				sp.beginTs = ts;
				spanLine(t, "reducer-commit", "begin");
			}
			sp.deltas += 1;
			sp.endTs = ts;
			scheduleFlush(t);
			return;
		}
		if (kind === "turn_done") {
			const t = resolveTurn(action.e.turnId, tabId, ts);
			if (!t) return;
			const sp = t.spans["reducer-commit"];
			if (!sp.open) {
				sp.open = true;
				sp.beginTs = ts;
			}
			sp.endTs = ts;
			// 收口排帧（与 noteWire 的排帧同 handle 合并）：本帧的冲刷计数先落。
			scheduleFlush(t);
		}
	}
}

/** noteFenceDrop —— stream-fence 丢弃分支的独立打点行（只计数）。 */
export function noteFenceDrop(tabId: string, turnId: string | undefined): void {
	const t = resolveTurn(turnId, tabId, env.now());
	if (t) t.fenceDrops += 1;
}

/** noteReplaySkip —— replay 已渲染跳过分支的独立打点行（只计数）。 */
export function noteReplaySkip(tabId: string, turnId: string | undefined): void {
	const t = resolveTurn(turnId, tabId, env.now());
	if (t) t.replaySkips += 1;
}
