package main

// session_collab_pump.go — 协作投递泵生命周期与重试面（tl2011 D 批纯移动拆分，源 session_collab.go）。
// pump 结构/Start/Stop/loop/pumpTick、联系人重试退避、drainOnce 入口（含 idle-turn 桥接）。
// 方法体逐字节搬运零变更；泵唯一投递路径语义见四卷共同头注。

import (
	"log"
	"log/slog"
	"sync"
	"time"

	"reasonix/internal/safego"
	"reasonix/internal/sessioncollab"
)

// Session collaboration pump (task 19 / 142).
//
// talk_to_session only appends to a durable mailbox: a tool cannot drive another
// session's controller. This pump is the delivery half — it claims new mail for
// every open tab that owns a contact_id and enqueues it as a follow-up on that
// tab's inbox, where the existing idle dispatcher runs it.
//
// Scope, stated plainly: this is the ONLY live delivery path. A session with no
// open tab is not woken, and a headless/CLI process has no pump at all, so its
// mail waits. Delivery is at-least-once *for tabs that are open*: a message is
// acked only after it reached the target's inbox, and a redelivery reuses the
// message id as the inbox idempotency key, so a retry cannot duplicate a turn.
// 任务 599：周期从 sessioncollab.DeliveryPumpIntervalMS 推导——talk_to_session
// 返回体的 retryAfterMs 建议复查间隔与本 ticker 同源，编译期保证不漂移。
const sessionCollabPumpInterval = time.Duration(sessioncollab.DeliveryPumpIntervalMS) * time.Millisecond

// Task 485 P2: per-contact retry backoff for failed delivery passes. A
// refused pass is NOT acked, so without backoff the pump retried it every
// tick forever (568 WARN lines in one morning during the lease leak). The
// schedule doubles from collabRetryBackoffBase up to collabRetryBackoffMax;
// on-demand "deliver now" passes bypass it entirely.

// collabRetryCapUncapped marks the pump-level retry chain having no attempt
// ceiling (tl1747 observation field): the backoff caps at collabRetryBackoffMax
// but the chain never gives up, so the structured retry_cap reads 0 = uncapped.
const collabRetryCapUncapped = 0

type sessionCollabPump struct {
	app *App

	mu      sync.Mutex
	started bool
	stop    chan struct{}

	// retryMu guards the per-contact backoff state (task 485 P2).
	retryMu sync.Mutex
	retry   map[string]*collabRetryState

	// idleTurns is the task-569 idle-turn bridge state (per-target idle clock +
	// in-flight marks). The bridge itself is switch-gated (default off).
	idleTurns *idleTurnBridge

	// 任务887: dormant reverse-lookup cache — candidates (durable queued
	// follow-up, no runtime in this process) probed at most every
	// dormantProbeInterval; sweep passes rebuild views from it every tick.
	dormantMu      sync.Mutex
	dormantProbeAt time.Time
	dormant        []dormantQueuedTarget

	// tl1340: retention-WARN dedup state — one stale-pending WARN per message
	// per threshold window (the map is nil until the first stale hit, and is
	// dropped entirely when the mailbox drains).
	staleWarnedMu sync.Mutex
	staleWarned   map[string]time.Time
}

// contactRetryDue reports whether a pump pass may touch the contact. A
// contact with no recorded failure is always due.
func (p *sessionCollabPump) contactRetryDue(contactID string, now time.Time) bool {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	st, ok := p.retry[contactID]
	return !ok || !now.Before(st.NotBefore)
}

// deferContactRetry schedules the next attempt after another consecutive
// failure: first failure waits 5s, then doubling up to the 5-minute cap.
func (p *sessionCollabPump) deferContactRetry(contactID string, now time.Time) {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	failures := 1
	if st, ok := p.retry[contactID]; ok {
		failures = st.Failures + 1
	}
	if p.retry == nil {
		p.retry = map[string]*collabRetryState{}
	}
	p.retry[contactID] = &collabRetryState{Failures: failures, NotBefore: now.Add(collabRetryDelay(failures))}
}

// resetContactRetry clears a contact's backoff after a successful pass.
func (p *sessionCollabPump) resetContactRetry(contactID string) {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	delete(p.retry, contactID)
}

// contactRetryFailures reads a contact's current consecutive-failure count
// (0 = no active chain). Observation-only (tl1747): it never mutates the
// retry state — the structured decision records carry it as retry_attempt.
func (p *sessionCollabPump) contactRetryFailures(contactID string) int {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	if st, ok := p.retry[contactID]; ok {
		return st.Failures
	}
	return 0
}

// logContactRetryFailed emits the contact-level failed_retrying record
// (tl1747). The retry_attempt field reads the pump's consecutive-failure
// count AFTER deferContactRetry advanced it (so the first failing pass
// reads 1); retry_cap 0 = uncapped — the backoff alone is bounded, the
// chain never gives up.
func logContactRetryFailed(p *sessionCollabPump, contactID, topicID, reason string) {
	logDeliveryDecision(slog.LevelWarn, "failed_retrying", reason, contactID, topicID,
		"retry_attempt", p.contactRetryFailures(contactID), "retry_cap", collabRetryCapUncapped)
}

// logContactRetryRecovered emits the record that closes a failure chain —
// the numerator of the retry success rate (tl1747). prev is the failed-pass
// count the chain had accumulated before this successful pass.
func logContactRetryRecovered(contactID, topicID string, prev int) {
	logDeliveryDecision(slog.LevelInfo, "delivered", "contact_retry_recovered", contactID, topicID,
		"retry_attempt", prev, "retry_cap", collabRetryCapUncapped)
}

func newSessionCollabPump(app *App) *sessionCollabPump {
	return &sessionCollabPump{app: app, idleTurns: newIdleTurnBridge()}
}

func (p *sessionCollabPump) Start() {
	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	p.started = true
	p.stop = make(chan struct{})
	stop := p.stop
	p.mu.Unlock()
	// 任务1017 批A：崩溃重启后立即回收 stale 锁 sidecar（不等下次取件）。
	// 2026-10-19 现场：僵死进程 21:04 崩溃退出，其 collab inbox 锁 sidecar 一路
	// 残留到 22:47 第一次取件才被清（5h24m 中的 1h43m 在重启之后）——旧回收点
	// 只挂在「锁竞争失败」与「共享读」两条路上，重启后无人取件就无人回收。
	// 两侧锁（collab-inbox 聚合锁 + mail 传输锁）各清一次；无锁、纯文件操作，
	// 防误杀边界（存活持有者一字不动）由 reclaim 内部契约保证。
	reclaimStaleCollabLockSidecarsAtBoot()
	// Task 188: the pump owns the delivery path whose last words before the
	// 2026-09-20 silent exit were "[session-collab] opened session" — wrap the
	// loop so a panic inside a delivery pass is recovered with its stack in the
	// rolling log instead of taking the whole process down unseen.
	safego.Go("sessioncollab.pump.loop", func() { p.loop(stop) })
}

func (p *sessionCollabPump) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.started {
		return
	}
	p.started = false
	if p.stop != nil {
		close(p.stop)
		p.stop = nil
	}
}

func (p *sessionCollabPump) loop(stop chan struct{}) {
	ticker := time.NewTicker(sessionCollabPumpInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			p.pumpTick(time.Now())
		}
	}
}

// pumpTick is one pump interval's work, extracted so tests can drive the
// gating order directly. tl1741：跨会话协作撤开关——信件泵无条件运转（原
// 默认开=行为零变化），foreground heal 顺序语义保持不变。
func (p *sessionCollabPump) pumpTick(now time.Time) {
	p.sweepForegroundTurnHeals(now)
	p.drainOnce()
}

// SessionCollabDrainResult reports one delivery pass so failures stay visible.
type SessionCollabDrainResult struct {
	Delivered int                        `json:"delivered"`
	Refused   int                        `json:"refused"`
	Targets   []SessionCollabDrainTarget `json:"targets"`
}

type SessionCollabDrainTarget struct {
	TabID     string `json:"tabId"`
	ContactID string `json:"contactId"`
	Delivered int    `json:"delivered"`
	Refused   int    `json:"refused"`
	Error     string `json:"error,omitempty"`
}

// DrainSessionCollabMail performs one delivery pass on demand. Exposed for
// tests and for a user-triggered "deliver now"; the pump calls the same code.
// On-demand passes bypass the retry backoff (task 485 P2): an explicit
// "deliver now" is the user saying try, not the pump hammering a busy lease.
func (a *App) DrainSessionCollabMail() SessionCollabDrainResult {
	if a.sessionCollab == nil {
		return SessionCollabDrainResult{}
	}
	return a.sessionCollab.drain(false, &collabConfigPass{})
}

func (p *sessionCollabPump) drainOnce() {
	// Task 221: re-arm the drain merge before any delivery, so a settings
	// change lands with the next pass and the queued merge sees it.
	pass := &collabConfigPass{syncMerge: true}
	settings := pass.current(".")
	// tl1340: with the admission gate on, the retention sweep rides every
	// pass — stranded pending mail becomes a searchable WARN without waiting
	// for someone to diff mailbox files. Gate off ⇒ no sweep, byte-identical.
	if settings != nil && settings.gate {
		p.sweepStaleMailPending(time.Now())
	}
	result := p.drain(true, pass)
	if result.Delivered == 0 && result.Refused == 0 {
		// 任务 569: the idle-turn bridge still gets its pass on quiet ticks —
		// exactly the ticks where a degraded follow-up would otherwise sit
		// forever (验收②: no queued item ⇒ no turn is opened at all).
		p.sweepIdleInboxTurns(time.Now())
		return
	}
	log.Printf("[session-collab] delivered=%d refused=%d across %d tab(s)", result.Delivered, result.Refused, len(result.Targets))
	p.sweepIdleInboxTurns(time.Now())
}
