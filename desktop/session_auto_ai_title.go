package main

// tl1692: automatic AI session naming. When the user configures
// `agent.title_model` (a canonical provider/model ref), the desktop fires ONE
// parallel bounded title request per session — on the first autosave pass that
// sees a user turn, i.e. while the first answer is still streaming, mirroring
// the torch reference semantics ("ask the title model in parallel the moment
// the first message goes out; the sidebar shows the real name before the
// answer finishes").
//
// Zero-distraction default: with `agent.title_model` unset (the shipped
// default) every gate below closes before anything runs — no goroutine, no
// provider call, no UI change; behaviour is byte-identical to the pre-tl1692
// heuristic-only chain. A manual rename always wins: the manual-title guard
// here mirrors the heuristic chain's, and the result commits through the
// auto-title registry channel (source=auto, never manual).
//
// Non-goals honored: no batch renaming, no remote title service, no prompt
// into the conversation — the request rides the bounded no-tool title face
// (control.GenerateSessionTitle) the manual AI-rename action already uses.

// 包143 manage 簇二刷 M3b：包级状态半（AutoAITitleStage / AutoAITitleGenerate seam / 一次性
// 去重集 / TitleModelConfigured 开关 / TitleBasisDigest）迁 internal/desktop/session/
// session_auto_ai_title.go；本文件留编排半——tab 控制器断言 + 话题标题注册表写入 + 树事件
// （锁获取点与 tab 状态访问不进域服务）。两个可变 seam 由留根测试直指 session.X 赋值。

import (
	"fmt"
	"log/slog"
	"strings"

	"reasonix/desktop/internal/desktop/session"

	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// maybeKickAutoAITopicTitle is the fire-and-forget entry the autosave title
// path calls after the heuristic pass. Every gate runs on the caller's
// goroutine (cheap, lock-free sidecar reads); only the actual generation runs
// in parallel, so the autosave loop's pacing is untouched.
func (a *App) maybeKickAutoAITopicTitle(tab *WorkspaceTab, topicID, workspaceRoot, sessionPath string) {
	if tab == nil || strings.TrimSpace(topicID) == "" || strings.TrimSpace(sessionPath) == "" {
		return
	}
	if !session.TitleModelConfigured() {
		return
	}
	if source := loadTopicTitleSource(workspaceRoot, topicID); source != topicTitleSourceAuto {
		return
	}
	if sessionHasManualDisplayTitle(sessionPath) {
		return
	}
	if autoAITitleAlreadyDone(sessionPath) {
		return
	}
	ctrl, ok := tab.Ctrl.(*control.Controller)
	if !ok || ctrl == nil {
		return
	}
	users := topicTitleUserTurnsFromSession(sessionPath)
	if len(users) == 0 {
		return
	}
	transcript := sessionTitleTranscript(users)
	rememberAutoAITitleDone(sessionPath)

	go func() {
		// The bounded title face carries its own 30s deadline; the boot
		// context just scopes the app lifetime.
		title, err := session.AutoAITitleGenerate(a.bootContext(), ctrl, transcript)
		if err != nil {
			// Silent: a failed or empty title is an expected environment
			// condition, never a UI error (the check-face lesson, same shape).
			slog.Info("title: automatic AI naming skipped", "err", err)
			return
		}
		title = strings.TrimSpace(title)
		if title == "" {
			return
		}
		a.commitAutoAITopicTitle(topicID, workspaceRoot, sessionPath, title, transcript, len(users))
	}()
}

// commitAutoAITopicTitle lands the generated name through the auto-title
// registry channel (source=auto, stage 9) and republishes the sidebar exactly
// the way the heuristic commit does. Re-reads the manual guard first: the
// generation ran in parallel, and a rename that landed meanwhile wins.
func (a *App) commitAutoAITopicTitle(topicID, workspaceRoot, sessionPath, title, transcript string, userTurns int) {
	if sessionHasManualDisplayTitle(sessionPath) {
		return
	}
	if meta, ok, err := agent.LoadBranchMeta(sessionPath); err == nil && ok && strings.TrimSpace(meta.CustomTitle) != "" {
		return
	}
	proposal := autoTopicTitleProposal{
		Title:     title,
		Stage:     autoAITitleStage,
		UserTurns: userTurns,
		BasisHash: fmt.Sprintf("ai-%x", titleBasisDigest(transcript)),
	}
	applied, err := applyAutoTopicTitle(workspaceRoot, topicID, title, proposal)
	if err != nil || !applied {
		return
	}
	if topicAutoTitleCommittedHookForTest != nil {
		topicAutoTitleCommittedHookForTest()
	}
	a.updateOpenTopicTitle(topicID, title, topicTitleSourceAuto)
	changedDirs := a.updateTopicSessionTitles(topicID, title)
	if len(changedDirs) > 0 {
		a.emitProjectTreeChangedForSessionDirs(changedDirs...)
	} else {
		a.emitProjectTreeMetadataChanged()
	}
}
