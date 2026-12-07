package main

import (
	"context"
	"reasonix/desktop/internal/desktop/silenttrace"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/provider"
)

const (
	defaultHistoryPageTurns = 60
	maxHistoryPageTurns     = 200
)

type HistoryPage struct {
	Messages   []HistoryMessage `json:"messages"`
	StartTurn  int              `json:"startTurn"`
	EndTurn    int              `json:"endTurn"`
	TotalTurns int              `json:"totalTurns"`
	HasOlder   bool             `json:"hasOlder"`
	Revision   int64            `json:"revision,omitempty"`
	Digest     string           `json:"digest,omitempty"`
}

// historyProviderMessagesWithPersistedTimes overlays legacy event-record
// timestamps onto a copy for display. It deliberately leaves the controller's
// provider transcript untouched: timestamp migration must not change session
// digests, conflict detection, or model-request cache prefixes.
func historyProviderMessagesWithPersistedTimes(msgs []provider.Message, sessionPath string) []provider.Message {
	if len(msgs) == 0 || strings.TrimSpace(sessionPath) == "" {
		return msgs
	}
	needsPersistedTime := false
	for _, msg := range msgs {
		if msg.CreatedAt <= 0 && agent.IsUserAuthoredTurnMessage(msg) {
			needsPersistedTime = true
			break
		}
	}
	if !needsPersistedTime {
		return msgs
	}
	tr := silenttrace.BeginSilentLoader("history_time_backfill", sessionPath)
	users, err := agent.LoadSessionUserMessages(sessionPath)
	if err != nil {
		tr.Finish(err, -1)
		return msgs
	}
	if len(users) == 0 {
		tr.Finish(nil, 0)
		return msgs
	}
	tr.Finish(nil, len(users))
	out := append([]provider.Message(nil), msgs...)
	userIndex := 0
	for i := range out {
		if out[i].Role != provider.RoleUser || agent.IsPinnedContextRevision(out[i]) {
			continue
		}
		if userIndex >= len(users) {
			break
		}
		user := users[userIndex]
		userIndex++
		if out[i].CreatedAt <= 0 && !user.At.IsZero() {
			out[i].CreatedAt = user.At.UnixMilli()
		}
	}
	return out
}

// History returns the session's message log.
func (a *App) History() []HistoryMessage {
	return a.HistoryForTab("")
}

func (a *App) HistoryPage(beforeTurn, limit int) HistoryPage {
	return a.HistoryPageForTab("", beforeTurn, limit)
}

func (a *App) HistoryPageForTab(tabID string, beforeTurn, limit int) HistoryPage {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var ctrl control.SessionAPI
	var sessionDir, sessionPath string
	if tab != nil {
		ctrl = tab.Ctrl
		sessionDir = tabSessionDir(tab)
		sessionPath = tabCurrentSessionPath(tab)
	}
	a.mu.RUnlock()
	if ctrl == nil {
		if strings.TrimSpace(sessionPath) == "" {
			return HistoryPage{Messages: []HistoryMessage{}}
		}
		page, err := previewSessionPage(sessionDir, sessionPath, beforeTurn, limit)
		if err != nil {
			return HistoryPage{Messages: []HistoryMessage{}}
		}
		return page
	}
	dir := controllerSessionDir(ctrl)
	path := ctrl.SessionPath()
	msgs := ctrl.History()
	status := ctrl.RuntimeStatus()
	idle := !status.Running && !status.PendingPrompt && !ctrl.SessionHasUnsavedChanges()
	// 任务 831③: whether the page below came from a first-paint tail window —
	// its message slice is a subset of the transcript, so the fingerprint must
	// come from the ledger identity instead of the window content.
	tailOnly := false
	// Session-v4 experiment: when idle, prefer the durable v4 projection via
	// Query so history browsing exercises the v4 store. Live turns keep the
	// agent in-memory history until the next Snapshot mirrors into v4.
	if idle && strings.TrimSpace(path) != "" {
		loaded := false
		if c, ok := ctrl.(*control.Controller); ok {
			if v4 := c.SessionV4(); v4 != nil {
				if v4Msgs, hit := v4.HistoryMessages(context.Background(), path); hit {
					msgs = v4Msgs
					loaded = true
				}
			}
		}
		if !loaded {
			if beforeTurn > 0 {
				// 翻旧页：需要窗口之前的完整内容，走全量加载。同进程内这一笔
				// 已被 P18-R1 load 缓存与 会话图缓存摊薄为 O(materialize)；
				// 冷启动后第一次翻旧才付一次全量解码。
				if l, ok := silenttrace.SilentLoadSessionSnapshot("history_page_v4_fallback", path); ok {
					msgs = l
				}
			} else if l, truncated, ok := silenttrace.SilentLoadSessionTailSnapshot("history_page_tail", path); ok {
				// 首屏（beforeTurn==0）只载尾部：831③ 把 v4 miss 时的全量解码
				// （728MB 会话切入的 history/bridge 3335ms）砍到 20MiB 尾窗；
				// 小日志在 loader 内部直通全量，行为不变。更早内容由前端翻页
				// （beforeTurn>0）再补。
				msgs = l
				tailOnly = truncated
			}
		}
	}
	page := historyPageFromProviderMessages(
		msgs,
		sessionDisplayResolver(dir, path),
		sessionPlannerDisplayTurns(dir, path),
		ctrl.CheckpointTurnsByMessageIndex(),
		beforeTurn,
		limit,
	)
	if tailOnly {
		// 尾窗页的指纹必须取持久层身份（全量语义的 digest/revision），不能取
		// 窗口内容的 digest——否则前端驻留缓存用它与下次切换的 fresh meta 对
		// 比必然失配，秒开 fast path 就被尾窗本身打破了。
		return tailPageFingerprint(page, path)
	}
	digest, _ := agent.ContentDigestForMessages(msgs)
	return historyPageWithFingerprint(page, path, digest)
}

// tailPageFingerprint fingerprints a first-paint tail page with the session's
// durable ledger identity (任务 831③): the digest/revision pair a full page
// would carry, so the frontend's resident-cache freshness checks keep matching
// across tail and full pages. HasOlder is forced on because the tail window
// only arms for logs above the first-paint threshold — there is always
// un-loaded history in front of the window, and the older pages refill through
// the beforeTurn>0 full load.
func tailPageFingerprint(page HistoryPage, sessionPath string) HistoryPage {
	if state, ok, err := agent.SessionContentIdentity(sessionPath); err == nil && ok {
		page.Digest = state.DigestHex
		if state.RevisionKnown {
			page.Revision = state.Revision
		}
	}
	page.HasOlder = true
	return page
}

func historyPageWithFingerprint(page HistoryPage, sessionPath, contentDigest string) HistoryPage {
	contentDigest = strings.TrimSpace(contentDigest)
	if strings.TrimSpace(sessionPath) == "" || contentDigest == "" {
		return page
	}
	// Digest is derived from the exact full transcript used to build the page.
	// Never copy a newer sidecar digest onto older page content.
	page.Digest = contentDigest
	if meta, ok, err := agent.LoadBranchMeta(sessionPath); err == nil && ok {
		if strings.TrimSpace(meta.ContentDigest) == contentDigest {
			page.Revision = meta.Revision
		}
	}
	return page
}

func normalizeHistoryPageLimit(limit int) int {
	if limit <= 0 {
		return defaultHistoryPageTurns
	}
	if limit > maxHistoryPageTurns {
		return maxHistoryPageTurns
	}
	return limit
}

func historyPageFromMessages(messages []HistoryMessage, beforeTurn, limit int) HistoryPage {
	limit = normalizeHistoryPageLimit(limit)
	totalTurns := 0
	for _, msg := range messages {
		if msg.Role == "user" {
			totalTurns++
		}
	}
	if beforeTurn <= 0 || beforeTurn > totalTurns {
		beforeTurn = totalTurns
	}
	startTurn := max(beforeTurn-limit, 0)
	page := HistoryPage{
		StartTurn:  startTurn,
		EndTurn:    beforeTurn,
		TotalTurns: totalTurns,
		HasOlder:   startTurn > 0,
	}
	if len(messages) == 0 || startTurn >= beforeTurn {
		page.Messages = []HistoryMessage{}
		return page
	}
	page.Messages = historyMessagesForTurnRange(messages, startTurn, beforeTurn)
	return page
}

func historyMessagesForTurnRange(messages []HistoryMessage, startTurn, endTurn int) []HistoryMessage {
	out := make([]HistoryMessage, 0, len(messages))
	turn := -1
	for _, msg := range messages {
		if msg.Role == "user" {
			turn++
		}
		if turn < 0 {
			if startTurn == 0 {
				out = append(out, msg)
			}
			continue
		}
		if turn >= startTurn && turn < endTurn {
			out = append(out, msg)
		}
	}
	return out
}

func (a *App) HistoryForTab(tabID string) []HistoryMessage {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var ctrl control.SessionAPI
	var sessionDir, sessionPath string
	if tab != nil {
		ctrl = tab.Ctrl
		sessionDir = tabSessionDir(tab)
		sessionPath = tabCurrentSessionPath(tab)
	}
	a.mu.RUnlock()
	if ctrl == nil {
		if strings.TrimSpace(sessionPath) == "" {
			return []HistoryMessage{}
		}
		messages, err := previewSessionMessages(sessionDir, sessionPath)
		if err != nil {
			return []HistoryMessage{}
		}
		return messages
	}
	dir := controllerSessionDir(ctrl)
	path := ctrl.SessionPath()
	msgs := historyProviderMessagesWithPersistedTimes(ctrl.History(), path)
	return historyMessagesWithPlannerDisplays(
		msgs,
		sessionDisplayResolver(dir, path),
		sessionPlannerDisplayTurns(dir, path),
		ctrl.CheckpointTurnsByMessageIndex(),
	)
}

func (a *App) HistoryCheckpointTurnsForTab(tabID string) []int {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var ctrl control.SessionAPI
	if tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return []int{}
	}
	return historyCheckpointTurns(
		ctrl.History(),
		sessionDisplayResolver(controllerSessionDir(ctrl), ctrl.SessionPath()),
		ctrl.CheckpointTurnsByMessageIndex(),
	)
}

// tl2071 随件：pastedTextDisplayLabelPattern / historyReplayUserContent /
// collapseLegacyExpandedPasteDisplay / historyUserDisplayContent 已迁
// dhist（history_user_content.go），root 消费走 history_shims.go 垫片。

func historyCheckpointTurns(msgs []provider.Message, resolveUserContent func(string) string, checkpointTurns map[int]int) []int {
	out := make([]int, 0)
	for index, msg := range msgs {
		if !agent.IsUserAuthoredTurnMessage(msg) {
			continue
		}
		turn, ok := checkpointTurns[index]
		if !ok {
			turn = -1
		}
		out = append(out, turn)
	}
	return out
}

func historyMessages(msgs []provider.Message, resolveUserContent func(string) string) []HistoryMessage {
	return historyMessagesWithPlannerDisplays(msgs, resolveUserContent, nil, nil)
}
