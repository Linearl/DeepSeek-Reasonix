package session

// 迁移自根（tl2011 波2 S3a 纯叶簇：SessionMeta 构造/恢复位判读——恢复位谓词经 host hook 注入，topic 域锚定）；分层归属=域服务。

import "reasonix/internal/agent"

// SessionMeta summarises one saved session for the history panel.
type SessionMeta struct {
	Path    string `json:"path"`
	Preview string `json:"preview"`         // newest recognizable user message (tl 1177 tail-first)
	Title   string `json:"title,omitempty"` // user-chosen name, when set (overrides preview)
	Turns   int    `json:"turns"`
	// RecentExcerpts are the newest noise-filtered user messages, newest
	// first (tl 1177) — the session wall card's hover overlay scans them
	// without opening the transcript. Empty until the session's listing
	// projection has been rewritten at least once.
	RecentExcerpts []string `json:"recentExcerpts,omitempty"`
	TurnsState     string   `json:"turnsState"`
	CreatedAt      int64    `json:"createdAt"`      // unix milliseconds
	LastActivityAt int64    `json:"lastActivityAt"` // unix milliseconds
	ModTime        int64    `json:"modTime"`        // compatibility alias for lastActivityAt
	DeletedAt      int64    `json:"deletedAt,omitempty"`
	Current        bool     `json:"current"`
	Open           bool     `json:"open"`
	Scope          string   `json:"scope,omitempty"`
	WorkspaceRoot  string   `json:"workspaceRoot,omitempty"`
	TopicID        string   `json:"topicId,omitempty"`
	TopicTitle     string   `json:"topicTitle,omitempty"`
	Kind           string   `json:"kind,omitempty"` // "channel" for external IM transcripts
	Channel        string   `json:"channel,omitempty"`
	ChannelLabel   string   `json:"channelLabel,omitempty"`
	RemoteID       string   `json:"remoteId,omitempty"`
	ChatType       string   `json:"chatType,omitempty"`
	UserID         string   `json:"userId,omitempty"`
	ThreadID       string   `json:"threadId,omitempty"`
	SessionSource  string   `json:"sessionSource,omitempty"`
	Recovered      bool     `json:"recovered,omitempty"`    // created by conflict recovery, including an adopted/continued branch
	RecoveryCopy   bool     `json:"recoveryCopy,omitempty"` // actual branch content is unchanged and covered by its parent
	// Optional v1.24.2 lineage fields; older clients ignore them safely.
	RecoveryGroupID   string `json:"recoveryGroupId,omitempty"`
	RecoveryRole      string `json:"recoveryRole,omitempty"` // normal|covered_copy|adopted|diverged
	RecoveryCanonical bool   `json:"recoveryCanonical,omitempty"`
	// tl1429d2: 回收站同族归组的只读线索,仅回收站装配路径填充(其余 listing
	// 留空)。TrashFamilyKey=同族归组键(主线桶=transcript stem;recovery 副本
	// 桶=剥掉 -recovery-<16hex> 后的根 stem,与主线桶同键);TrashFamilyCopy=
	// 该桶是否副本形状(纯命名判据,不碰 RecoveryCopy 的 coverage 契约)。
	// 渲染层据此把同族多桶合并为一行(主线为主体,副本进展开明细);桶本身
	// 仍是还原/清除的单桶语义,这两个字段不参与任何还原/清除判定。
	TrashFamilyKey  string `json:"trashFamilyKey,omitempty"`
	TrashFamilyCopy bool   `json:"trashFamilyCopy,omitempty"`
}

func SessionMetaFromInfo(s agent.SessionInfo, title string, current, open bool, deletedAt int64, parentDir string) SessionMeta {
	turnsState := "unknown"
	if s.CountsKnown {
		turnsState = "valid"
	}
	return SessionMeta{
		Path:           s.Path,
		Preview:        s.Preview,
		Title:          title,
		RecentExcerpts: s.RecentExcerpts,
		Turns:          s.Turns,
		TurnsState:     turnsState,
		CreatedAt:      s.CreatedAt.UnixMilli(),
		LastActivityAt: s.LastActivityAt.UnixMilli(),
		ModTime:        s.LastActivityAt.UnixMilli(),
		DeletedAt:      deletedAt,
		Current:        current,
		Open:           open,
		Scope:          s.Scope,
		WorkspaceRoot:  s.WorkspaceRoot,
		TopicID:        s.TopicID,
		TopicTitle:     s.TopicTitle,
		Recovered:      callSessionInfoAutomaticRecovery(s),
		RecoveryCopy:   callSessionInfoUnmodifiedRecoveryCopy(s, parentDir),
	}
}

// ── 宿主侧 hook（main init 装配；nil=降级按「非恢复」原值零位语义，仅包内裸测试路径）──
// 谓词本体在 topic_legacy_migration.go（F1 批锚定）：sessionInfoIsAutomaticRecovery /
// sessionInfoIsUnmodifiedRecoveryCopy——纯谓词但语义属 topic 恢复域，hook 注入不复制语义
//（双份同改义务规避，tl2011 波1 判例 a/b 同源纪律）。

var sessionInfoAutomaticRecoveryFn func(info agent.SessionInfo) bool

var sessionInfoUnmodifiedRecoveryCopyFn func(info agent.SessionInfo, parentDir string) bool

func callSessionInfoAutomaticRecovery(info agent.SessionInfo) bool {
	if sessionInfoAutomaticRecoveryFn == nil {
		return false
	}
	return sessionInfoAutomaticRecoveryFn(info)
}

func callSessionInfoUnmodifiedRecoveryCopy(info agent.SessionInfo, parentDir string) bool {
	if sessionInfoUnmodifiedRecoveryCopyFn == nil {
		return false
	}
	return sessionInfoUnmodifiedRecoveryCopyFn(info, parentDir)
}

// SetSessionMetaPredicates main init 装配入口（见上 hook 注释）。
func SetSessionMetaPredicates(
	autoRecovery func(info agent.SessionInfo) bool,
	unmodifiedCopy func(info agent.SessionInfo, parentDir string) bool,
) {
	sessionInfoAutomaticRecoveryFn = autoRecovery
	sessionInfoUnmodifiedRecoveryCopyFn = unmodifiedCopy
}
