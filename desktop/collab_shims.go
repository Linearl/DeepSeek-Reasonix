// collab_shims.go — collab 簇垫片（tl2011 波C1·包143；独立文件遵守与 takeover
// 线的冲突隔离公约）。生产消费点（pump 生命周期/创建删除编排/events_idle_sweep/
// servepool_takeover_gate 等）零改动续用；G 批随消费面走。
package main

import (
	"log/slog"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
)

func collabRetryDelay(failures int) time.Duration { return session.CollabRetryDelay(failures) }

func syncCollabInboxMergeMode() { session.SyncCollabInboxMergeMode() }

func sessionCollabHopLimit() int { return session.SessionCollabHopLimit() }

func collabBackgroundDelivery() bool { return session.CollabBackgroundDelivery() }

func collabOpenDetached() bool { return session.CollabOpenDetached() }

func collabAdmissionErr(err error) error { return session.CollabAdmissionErr(err) }

func sessionCollabSteerDegradedText(msg sessioncollab.MailMessage) string {
	return session.SessionCollabSteerDegradedText(msg)
}

func sessionCollabReceiptSteered(disposition string) bool {
	return session.SessionCollabReceiptSteered(disposition)
}

func sessionCollabDeliveryText(msg sessioncollab.MailMessage, effectiveHop int) string {
	return session.SessionCollabDeliveryText(msg, effectiveHop)
}

func reclaimStaleCollabLockSidecarsAtBoot() { session.ReclaimStaleCollabLockSidecarsAtBoot() }

func runCollabDelivery(mail *sessioncollab.MailStore, contactID string, d collabDelivery) (delivered, refused int, err error) {
	return session.RunCollabDelivery(mail, contactID, d)
}

func CollabOpenDetachedFromConfig(cfg *config.Config) bool {
	return session.CollabOpenDetachedFromConfig(cfg)
}

func collabAdmissionGateEnabled() bool { return session.CollabAdmissionGateEnabled() }

func collabAdmissionLists() (allow, deny []string) { return session.CollabAdmissionLists() }

func resolveCollabAdmissionDecision(msg sessioncollab.MailMessage, roster map[string]sessioncollab.Identity, allow, deny []string) sessioncollab.AdmissionDecision {
	return session.ResolveCollabAdmissionDecision(msg, roster, allow, deny)
}

func logDeliveryDecision(level slog.Level, decision, reason, sess, topic string, kv ...any) {
	session.LogDeliveryDecision(level, decision, reason, sess, topic, kv...)
}

type collabDelivery = session.CollabDelivery

type collabRetryState = session.CollabRetryState

var errSessionCollabHopExhausted = session.ErrSessionCollabHopExhausted

// retry 退避常量别名（backoff 测试消费；包内权威名）。
const (
	collabRetryBackoffBase = session.CollabRetryBackoffBase
	collabRetryBackoffMax  = session.CollabRetryBackoffMax
)

// ── 波C3 manage 纯函数面随件 ──

func collabSessionTitle(sessionPath string) string { return session.CollabSessionTitle(sessionPath) }

func collabSessionMetaScopeAndRoot(sessionPath string) (string, string) {
	return session.CollabSessionMetaScopeAndRoot(sessionPath)
}

func topicScopeFromProjectsFile(topicID string) (string, string, bool) {
	return session.TopicScopeInProjectsFile(loadProjectsFile(), topicID)
}

func topicScopeInProjectsFile(f tabcore.DesktopProjectFile, topicID string) (string, string, bool) {
	return session.TopicScopeInProjectsFile(f, topicID)
}

// ── 波C2' idle_turn bridge 随件（类型别名+构造器+常量别名；pump 字段/留根方法同型续用）──

type (
	idleTurnBridge     = session.IdleTurnBridge
	idleTurnTargetView = session.IdleTurnTargetView
)

func newIdleTurnBridge() *idleTurnBridge { return session.NewIdleTurnBridge() }

const (
	sessionCollabIdleTurnDelay    = session.SessionCollabIdleTurnDelay
	idleTurnMaxAttempts           = session.IdleTurnMaxAttempts
	idleTurnFinishingStuckTimeout = session.IdleTurnFinishingStuckTimeout
	idleTurnRunningStuckTimeout   = session.IdleTurnRunningStuckTimeout
	idleTurnCancelingStuckTimeout = session.IdleTurnCancelingStuckTimeout
)

// ── 波C2' idle_turn 本体随件 shim ──

func summarizeInboxItems(items []sessioninbox.InboxItemMeta) string {
	return session.SummarizeInboxItems(items)
}

var idleTurnSweepActive = session.IdleTurnSweepActive

// ── 波C3' info 纯函数随件 ──

func sessionGroupTitleForTopic(groups []tabcore.DesktopGroup, topicID string) string {
	return session.SessionGroupTitleForTopic(groups, topicID)
}
