package session

// session_display_label_host.go — 包143 manage 簇二刷 M3c：显示标签链（迁自根
// session_display_label.go；分层归属=域服务）。同族的纯段（TruncateSessionDisplayLabel /
// SessionStampLabelFromBase，tl2011 波3a C2 抽取）仍在 session_display_label.go；本件只放
// 需要宿主值的链本体：SessionDisplayLabelForPath 经 SessionLabelHost 端口取三个宿主值
// （话题标题规整 / 本地化默认标题 / 「已恢复」后缀），根侧经 manage_shims.go 同名包级
// 函数注入适配器（App 状态访问不进域服务）。
//
// 注：session_display_label.go 头注释里「App 侧 locale 依赖两方法留根」一句自 M3c 起
// 已过期（两方法已迁入本件）；按簇间撞面隔离纪律本簇不改域包既有文件，该句随 G 批收口更正。

import (
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
)

// ── 包143 manage 簇二刷 M3c：标签链（迁自根 session_display_label.go；原文零改动）──────────────

// tl1330: several surfaces fell back to the raw transcript id when a session
// carried no better name. A transcript id is "<stamp>-<provider>-<model>"
// (internal/agent.NewSessionPath), and a recovery fork appends
// "-recovery-<16hex>" (internal/agent.stableRecoverySessionPath), so the
// fallback read to the user as a leaked model string plus an internal hash —
// the "启动时模型名带一长串" report. The helpers here give every such surface
// one friendly chain, mirroring the tl1076 repair-panel contract
// (sessionEventsDisplayTitle): user-chosen session title, sidecar topic
// title, listing preview (the first user message), a time label carved from
// the file name, and finally the conversation (topic) label the row would
// otherwise wear. Raw transcript ids never pass through.

// SessionLabelHost is the host surface the label chain needs beyond the
// domain's own files: the conversation-title normalizer and the two
// locale-dependent strings (the default title and the recovered marker).
type SessionLabelHost interface {
	TopicTitleFromText(text string) string
	LocalizedDefaultTopicTitle() string
	// recoveredSessionLabelSuffix is the distinguishing marker for recovery-named
	// transcripts. Two active sessions of one conversation inherit the same topic
	// title and the same preview, so without the marker their two sidebar rows
	// would collide into identical friendly labels (tl1330 修复方向：
	// 「继承原会话标题+『(已恢复)』后缀」).
	RecoveredSessionLabelSuffix() string
}

// SessionDisplayLabelForPath renders the user-facing label for one session
// file wherever no better name is already in hand. topicLabel is the
// conversation (topic) title the surrounding row already resolved — the last
// candidate before the localized default. Recovery-named files add the
// localized recovered marker on every candidate so sibling rows of one
// conversation stay tellable apart.
func SessionDisplayLabelForPath(host SessionLabelHost, sessionPath, topicLabel string) string {
	sessionPath = strings.TrimSpace(sessionPath)
	topicLabel = strings.TrimSpace(topicLabel)
	if sessionPath == "" {
		return topicLabel
	}
	label := ""
	base := filepath.Base(sessionPath)
	if title := strings.TrimSpace(LoadSessionTitles(filepath.Dir(sessionPath))[base]); title != "" {
		label = TruncateSessionDisplayLabel(agent.UserPreviewText(title))
	} else if meta, ok, err := agent.LoadBranchMeta(sessionPath); err == nil && ok {
		if title := host.TopicTitleFromText(meta.TopicTitle); title != "" {
			label = title
		} else if preview := strings.TrimSpace(meta.Preview); preview != "" {
			label = TruncateSessionDisplayLabel(agent.UserPreviewText(preview))
		}
	}
	if label == "" {
		if stamp := SessionStampLabelFromBase(strings.TrimSuffix(base, filepath.Ext(base))); stamp != "" {
			label = stamp
		}
	}
	if label == "" {
		label = topicLabel
	}
	if label == "" {
		label = host.LocalizedDefaultTopicTitle()
	}
	if agent.LooksLikeRecoveryFilename(sessionPath) {
		label += host.RecoveredSessionLabelSuffix()
	}
	return label
}
