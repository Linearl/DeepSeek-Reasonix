package main

// binds_session_recovery.go — session 域绑定卷·恢复与自愈面（tl2011 D 批纯移动拆分，源 binds_session.go）。
// lineage/head 选择清理、健康扫描/修复/版本组/合并历史、self-heal、恢复租约交接。
// 方法体逐字节搬运零变更。

// binds_session.go — tl2065 binds 收拢卷2（session 域）。
// 28 根文件 153 方法物理收拢：字节级 cut&paste，零行为变更（session_shims.go 垫片件随件跳过）。
// 守卫核对：tl1208 豁免表 (文件,函数) 双键与本卷零交集；根 *.go glob 扫描面自动含新卷文件。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 153 方法，字节级搬运（cut&paste）。

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/sessioncatalog"
	"reasonix/internal/store"
)

// sessionHeadLineage answers the versions view from the log itself when the
// selected session is schema 2; a schema-1 session reports no heads.
func (a *App) sessionHeadLineage(topic sessioncatalog.TopicRecord, selectedPath string) (RecoveryLineageView, bool) {
	record, ok := topicRecordForLineage(topic, selectedPath)
	if !ok {
		return RecoveryLineageView{}, false
	}
	// 任务 1019：版本面板是只读视图，走面板级限流缓存入口——文件身份没变
	// 就不再整链重放（写路径 cleanup 不走这里，保持全量直连保新鲜）。
	heads, _, err := panelSessionHeads(record.Path)
	if err != nil || len(heads) == 0 {
		return RecoveryLineageView{}, false
	}
	return a.headLineageView(record, heads), true
}

func (a *App) headLineageView(record sessioncatalog.SessionRecord, heads []agent.SessionHead) RecoveryLineageView {
	out := RecoveryLineageView{GroupID: agent.BranchID(record.Path), State: sessionHeadLineageState, Members: []RecoveryLineageMember{}}
	_, overlays := catalogRuntimeOverlays(a)
	overlay := overlays[sessionRuntimeKey(record.Path)]
	title := record.CustomTitle
	if meta, ok, err := agent.LoadBranchMeta(record.Path); err == nil && ok {
		title = meta.CustomTitle
	}
	for _, head := range heads {
		if head.Retired {
			continue
		}
		note := head.Name
		if head.ID == agent.SessionMainHead && note == "" {
			note = title
		}
		out.Members = append(out.Members, RecoveryLineageMember{
			Path: record.Path, HeadID: head.ID, HeadKind: head.Kind, HeadName: head.Name, Selected: head.Selected,
			VersionKind: "head", VersionState: string(agent.VersionActive), ParentVersionID: head.ParentHead,
			Role: sessioncatalog.RecoveryRoleNormal, Canonical: head.Selected, Turns: head.Turns,
			Open: head.Selected && overlay.Open, Running: head.Selected && overlay.Running,
			VersionNote: note, Preview: head.Preview,
			CreatedAt: unixMilliOrZero(head.CreatedAt), LastActivityAt: unixMilliOrZero(head.LastActivity),
		})
		out.BranchCount++
		if head.Covered {
			out.CleanupEligible++
		}
	}
	return out
}

// chooseSessionHead refuses in-log head switching. tl1280 retired the
// write-path slow lane that owned it; the leftover implementation dropped the
// head id, reconciled a catalog that held nothing to switch, and reported
// success - the silent no-op tl1430 forbids. Every caller must either switch
// by transcript file (the adoption path) or surface this error.
func (a *App) chooseSessionHead(req RecoveryPreferenceRequest) error {
	_ = req
	return errors.New("in-log head switching was retired; switch versions by transcript file")
}

// cleanTopicHeads routes cleanup to the heads of a schema-2 log when the
// topic's representative session is one; ok is false for file lineages.
func (a *App) cleanTopicHeads(req RecoveryCleanupRequest, topic sessioncatalog.TopicRecord) (RecoveryCleanupResult, bool) {
	// tl1280: ListSessionHeads is a shim that always returns nil now (the
	// schema-2 head family left with the write-path slow lane), so a topic
	// never routes into the head cleanup path.
	_ = req
	_ = topic
	return RecoveryCleanupResult{}, false
}

// cleanSessionHeads retires covered heads: versions whose whole chain is
// already part of the current one. Diverged heads are never touched, and a
// head active within the quiet period is reported busy rather than retired.
func (a *App) cleanSessionHeads(req RecoveryCleanupRequest, path string, heads []agent.SessionHead) RecoveryCleanupResult {
	result := RecoveryCleanupResult{DryRun: !req.Apply, Items: []RecoveryCleanupItem{}}
	if req.Apply {
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()
	}
	for _, head := range heads {
		if head.Retired || head.Selected || !head.Covered {
			continue
		}
		result.Eligible++
		item := RecoveryCleanupItem{Path: path, HeadID: head.ID, Status: "eligible"}
		if req.Apply {
			item.Status, item.Error = retireCoveredHead(path, head, &result)
		}
		result.Items = append(result.Items, item)
	}
	if result.Moved > 0 {
		a.emitProjectTreeChangedForSessionDirs(filepath.Dir(path))
	}
	return result
}

// RenameSessionHead names one head of a schema-2 session. The main head has
// no name of its own: its note is the session title, so it renames the session.
func (a *App) RenameSessionHead(path, headID, name string) error {
	headID = strings.TrimSpace(headID)
	if headID == "" || headID == agent.SessionMainHead {
		return a.RenameSession(path, name)
	}
	if _, _, err := a.sessionDirForPath(path); err != nil {
		return errors.New("session version is unavailable")
	}
	// tl1280: the schema-2 head rename (agent.RenameSessionHead) left with the
	// write-path slow lane; the main head already renames the session above,
	// and a non-main head row is a leftover.
	a.emitProjectTreeChangedForSessionDirs(filepath.Dir(path))
	return nil
}

// startupStartSessionHealthScan arms the startup sweep (检测路 2): one
// delayed, capped, strictly read-only pass over the recent sessions. Findings
// never mutate session data — the repair happens on open (control layer) or
// from the panel button.
func (a *App) startupStartSessionHealthScan() {
	go func() {
		time.Sleep(sessionHealthScanStartupDelay)
		if !a.sessionSelfHealEnabled() {
			return
		}
		findings := a.scanRecentSessionHealth()
		sessionHealthFindings.Lock()
		sessionHealthFindings.byPath = findings
		sessionHealthFindings.round++
		sessionHealthFindings.Unlock()
		if len(findings) > 0 {
			a.emitRuntimeEvent("session-health:findings-v1", map[string]any{
				"count": len(findings), "round": sessionHealthFindings.round,
			})
			slog.Info("session health: startup scan finished", "findings", len(findings))
		}
	}()
}

// scanRecentSessionHealth replays the recent sessions' logs read-only and
// flags the five-criteria failures. Replay cost is capped; a session that
// fails to replay simply doesn't appear (the open path will report it).
func (a *App) scanRecentSessionHealth() map[string]SessionHealthFindingView {
	type recent struct {
		path      string
		updatedAt time.Time
	}
	var candidates []recent
	seen := map[string]struct{}{}
	for _, dir := range recoveryScanDirectories() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), store.SessionTranscriptSuffix) || strings.HasSuffix(e.Name(), store.SessionEventLogSuffix) || strings.HasSuffix(e.Name(), store.SessionRepairLogSuffix) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if _, dup := seen[path]; dup {
				continue
			}
			seen[path] = struct{}{}
			// meta 先行：UpdatedAt 在窗口外的不值得一次重放。
			if meta, ok, err := agent.LoadBranchMeta(path); err == nil && ok {
				if time.Since(meta.UpdatedAt) > sessionHealthScanFreshWindow {
					continue
				}
			}
			info, err := e.Info()
			if err != nil || time.Since(info.ModTime()) > sessionHealthScanFreshWindow {
				continue
			}
			candidates = append(candidates, recent{path: path, updatedAt: info.ModTime()})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].updatedAt.After(candidates[j].updatedAt) })
	if len(candidates) > sessionHealthScanMaxSessions {
		candidates = candidates[:sessionHealthScanMaxSessions]
	}
	findings := map[string]SessionHealthFindingView{}
	for _, c := range candidates {
		report := agent.InspectSessionHealth(c.path, agent.HealthInspectOptions{})
		if report.Healthy {
			continue
		}
		view := SessionHealthFindingView{
			Path:  c.path,
			Label: recoveryDisplayName(c.path),
		}
		for _, issue := range report.Issues {
			view.Codes = append(view.Codes, issue.Code)
			view.Detail += issue.Code + "{" + issue.Detail + "} "
		}
		// tl1280: the head_lag suggest-head reading left with the slow lane.
		findings[c.path] = view
	}
	return findings
}

// ListSessionHealthFindings returns the latest startup-scan findings.
func (a *App) ListSessionHealthFindings() []SessionHealthFindingView {
	sessionHealthFindings.Lock()
	defer sessionHealthFindings.Unlock()
	out := make([]SessionHealthFindingView, 0, len(sessionHealthFindings.byPath))
	for _, v := range sessionHealthFindings.byPath {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// InspectSessionHealthFor is the GUI's read-only check entry: the repair
// panel runs it first and shows the readings before any repair button lights
// up (误检防线：先读数，后动作，全程零写入).
func (a *App) InspectSessionHealthFor(path string) (agent.SessionHealthReport, error) {
	path, err := a.resolveSessionPathForHeal(path)
	if err != nil {
		return agent.SessionHealthReport{}, err
	}
	return agent.InspectSessionHealth(path, agent.HealthInspectOptions{WindowTokens: a.selfHealWindowTokens()}), nil
}

// RepairSessionFor is the GUI's manual repair entry (修复面板的执行按钮 and
// the doctor-style debugging helper both land here). With the switch off it
// runs the check only and reports selfheal_disabled without touching data —
// the acceptance's off posture (只提示不改数据).
func (a *App) RepairSessionFor(path string, promoteHead, hydrate, diet bool) (agent.SelfHealReport, error) {
	path, err := a.resolveSessionPathForHeal(path)
	if err != nil {
		return agent.SelfHealReport{}, err
	}
	if !a.sessionSelfHealEnabled() {
		report := agent.InspectSessionHealth(path, agent.HealthInspectOptions{WindowTokens: a.selfHealWindowTokens()})
		return agent.SelfHealReport{Path: path, BeforeAfter: report.Issues, Healthy: report.Healthy}, nil
	}
	report, err := agent.SelfHealSession(path, agent.SelfHealOptions{
		PromoteHead: promoteHead, Hydrate: hydrate, Diet: diet,
		WindowTokens: a.selfHealWindowTokens(),
	})
	if err == nil && report.Repaired {
		a.emitProjectTreeChangedForSessionDirs(filepath.Dir(path))
	}
	// 任务 1116 件 1：hydrate=done 而 diet 未跑、复检仍超窗 ⇒ 显式 GUI 告警。
	// 不允许「修复完了」的假象：用户跑修复反而拿到 33.7MB 超窗会话且毫不知情
	// （新9 现场）。告警同时落 repairlog（agent 层已写），这里补 GUI 侧。
	if err == nil && report.Warning != nil {
		notice := event.Event{
			Kind:     event.Notice,
			Level:    event.LevelWarn,
			Audience: event.NoticeAudienceOperator,
			Code:     event.NoticeCodeSessionRepairStillOverWindow,
			Text:     agent.SelfHealStillOverWindowNoticeText,
			Detail:   report.Warning.Detail,
		}
		if a != nil && a.ctx != nil {
			a.runtimeEvents.Emit(a.ctx, "agent:event", notice)
		}
	}
	return report, err
}

// ListSessionRepairRecordsFor exposes the repair log to the health panel.
func (a *App) ListSessionRepairRecordsFor(path string) ([]agent.RepairRecord, error) {
	path, err := a.resolveSessionPathForHeal(path)
	if err != nil {
		return nil, err
	}
	records, err := agent.ListSessionRepairRecordsFor(path)
	if err != nil {
		return nil, err
	}
	// 任务 1039r2：无修复日志是常态（agent 层返回 nil, nil），nil 切片会序列
	// 化成 JSON null，前端展开区的 .length 读数渲染期崩溃（实测分区横幅报
	// "Cannot read properties of null (reading 'length')"）。空日志一律回空数组。
	if records == nil {
		records = []agent.RepairRecord{}
	}
	return records, nil
}

// ListSessionVersionGroups lists conversations whose v3 events log holds more
// than one live head, with the "更长且更新" suggestion marked. The listing
// itself stays cheap: meta sidecars carry HeadCount, so a full replay happens
// only for the groups the user actually expands (ListRecoveryChains does the
// per-conversation replay and the preview dialog rides the existing chain
// preview).
func (a *App) ListSessionVersionGroups() ([]SessionVersionGroupView, error) {
	groups := []SessionVersionGroupView{}
	for _, dir := range recoveryScanDirectories() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), store.SessionTranscriptSuffix) || strings.HasSuffix(e.Name(), store.SessionEventLogSuffix) || strings.HasSuffix(e.Name(), store.SessionRepairLogSuffix) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			// tl1415 点9: 版本面板只列「活的会话本体」。recovery 副本文件
			// (分支,不是本体)与已归档/已决议的版本(本体已归档)不再出现——
			// 前者是另一条主线在本文面板里的幻影行,后者的本体已进回收站,
			// 留着只会让用户对着一个不可恢复的入口点「切换/删除」。
			if agent.LooksLikeRecoveryFilename(path) {
				continue
			}
			meta, ok, err := agent.LoadBranchMeta(path)
			if err != nil || !ok || meta.HeadCount <= 1 {
				continue
			}
			if state := meta.EffectiveVersionState(); state == agent.VersionTrashed || state == agent.VersionResolved {
				continue
			}
			groups = append(groups, SessionVersionGroupView{
				MainPath:  path,
				MainLabel: recoveryDisplayName(path),
				Directory: dir,
				HeadCount: meta.HeadCount,
				Selected:  meta.HeadID,
			})
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].MainLabel < groups[j].MainLabel })
	return groups, nil
}

// ClearSessionMergeHistory resets a conversation's merge-era head mirror in the
// meta sidecar (head_id/head_count) back to the single-chain defaults.
//
// tl1415 点9: this mirror is what the version panel's listing reads
// (ListSessionVersionGroups), and since tl1280 retired the schema-2 replay
// nothing maintains it — a conversation whose branches were all merged away
// kept showing a stale "N 版本" badge with nothing behind it. Clearing is a
// bookkeeping reset only: the transcript, its event log and every copy on disk
// are untouched, and the panel's live readings (ListRecoveryChains) come from a
// content scan that never looked at this field in the first place.
func (a *App) ClearSessionMergeHistory(mainPath string) error {
	mainPath = strings.TrimSpace(mainPath)
	if mainPath == "" {
		return fmt.Errorf("no session path given")
	}
	if _, _, err := a.sessionDirForPath(mainPath); err != nil {
		return friendlySessionFileError(err)
	}
	if resolved, ok := resolveTranscriptSibling(mainPath); ok {
		mainPath = resolved
	}
	if err := agent.UpdateBranchMeta(mainPath, true, func(meta *agent.BranchMeta) error {
		meta.HeadID = ""
		meta.HeadCount = 1
		return nil
	}); err != nil {
		return friendlySessionFileError(err)
	}
	a.invalidatePromptHistoryCache()
	return nil
}

// sessionSelfHealEnabled reads the experimental switch live (nil = on).
func (a *App) sessionSelfHealEnabled() bool {
	cfg, err := config.LoadForRootReadOnly(a.activeWorkspaceRoot())
	if err != nil {
		return true
	}
	return cfg.SessionSelfHealEnabled()
}

// selfHealWindowTokens returns the window the overflow judgement runs
// against. The agent default (1M) matches the field incident; a per-model
// window rides the provider config and stays a follow-up.
func (a *App) selfHealWindowTokens() int {
	return 0
}

// resolveSessionPathForHeal validates the path the GUI handed over against
// the known session directories — the heal must never write outside them.
func (a *App) resolveSessionPathForHeal(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errSelfHealPathInvalid
	}
	if _, _, err := a.sessionDirForPath(path); err == nil {
		return path, nil
	}
	if resolved, ok := resolveTranscriptSibling(path); ok {
		if _, _, err := a.sessionDirForPath(resolved); err == nil {
			return resolved, nil
		}
	}
	return "", errSelfHealPathInvalid
}

func (a *App) handoffTabRecoveryLease(tab *WorkspaceTab, recoveryPath string) error {
	if tab == nil || tab.ReadOnly {
		return nil
	}
	transition, err := a.reserveSessionRuntimePath(tab, recoveryPath)
	if err != nil {
		return fmt.Errorf("acquire recovery session lease: %w", userFacingSessionLeaseError("", err))
	}
	oldLease, err := tabHandoffSessionLease(tab, recoveryPath)
	if err != nil {
		a.rollbackSessionRuntimePath(transition)
		slog.Warn("desktop: acquire recovery session lease", "path", recoveryPath, "err", err)
		reason := "lease_unavailable"
		if errors.Is(err, agent.ErrSessionLeaseHeld) {
			reason = "lease_held"
		}
		_ = agent.UpdateBranchMeta(recoveryPath, false, func(meta *agent.BranchMeta) error {
			meta.VersionKind = agent.VersionRecovery
			meta.VersionState = agent.VersionPending
			return nil
		})
		a.emitRuntimeEvent("session:recovery-failed", sessionRecoveryFailedEvent{
			Reason: reason, ConversationID: tab.TopicID, TopicID: tab.TopicID,
			RecoveryPath:  recoveryPath,
			WorkspaceRoot: tab.WorkspaceRoot,
			CanContinue:   false, RecoveryPending: true,
		})
		return fmt.Errorf("acquire recovery session lease: %w", userFacingSessionLeaseError("", err))
	}
	if err := bindTabWriteAuthority(tab, tab.Ctrl); err != nil {
		newLease := tabSwapSessionLease(tab, oldLease)
		_ = bindTabWriteAuthority(tab, tab.Ctrl)
		a.rollbackSessionRuntimePath(transition)
		if newLease != nil {
			newLease.Release()
		}
		return fmt.Errorf("bind recovery session authority: %w", err)
	}
	a.commitSessionRuntimePath(transition)
	if oldLease != nil {
		go oldLease.Release()
	}
	return nil
}
