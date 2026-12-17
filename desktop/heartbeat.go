// Heartbeat 的 main 侧装配与绑定面（tl2009 批次B）。
// 引擎本体在 internal/desktop/heartbeat（App 能力经 heartbeat.Host 注入）；
// 本文件只留：绑定壳（§4.0 形态，签名零变更）、App 方法宿主面、
// Host 装配（闭包逐字段对应迁移前 e.app 直调）、wails 模型类型别名。

package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/botapp"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/heartbeat"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/store"
)

// ── 类型别名：wails 绑定面模型名保持不变（tl2009 批次B）───────────────────

type HeartbeatTask = heartbeat.HeartbeatTask

type HeartbeatRun = heartbeat.HeartbeatRun

type HeartbeatConfigView = heartbeat.HeartbeatConfigView

type HeartbeatConfigUpdate = heartbeat.HeartbeatConfigUpdate

type HeartbeatRotationStatusView = heartbeat.HeartbeatRotationStatusView

// ── Host 装配 ─────────────────────────────────────────────────────────────

// newHeartbeatEngine 装配引擎（迁移前直构 &HeartbeatEngine{app: app}）。
func newHeartbeatEngine(app *App) *heartbeat.HeartbeatEngine {
	return heartbeat.NewEngine(newHeartbeatHost(app))
}

// newHeartbeatHost 把 App 能力闭包成 heartbeat.Host；每个字段与迁移前引擎
// 的 e.app.<成员> 一一对应（tl2009 批次B，行为零变更）。
func newHeartbeatHost(app *App) *heartbeat.Host {
	return &heartbeat.Host{
		CreateTopic: func(scope, workspaceRoot, title string) (string, error) {
			meta, err := app.CreateTopic(scope, workspaceRoot, title)
			if err != nil {
				return "", err
			}
			return meta.ID, nil
		},
		MarkTopicOrigin: func(workspaceRoot, topicID, origin, taskID string) error {
			return app.topicState.MarkTopicOrigin(workspaceRoot, topicID, origin, taskID)
		},
		TopicDeleted: topicDeletedTombstoned,
		TopicTabVisible: func(scope, workspaceRoot, topicID string) bool {
			return app.heartbeatTopicTabVisible(scope, workspaceRoot, topicID)
		},
		TopicIsShell: func(topicID, workspaceRoot string) bool {
			return heartbeatTopicIsShellOnApp(app, topicID, workspaceRoot)
		},
		TopicRegistered: topicRegisteredInRegistry,
		TopicHasSessionFile: func(topicID string) bool {
			return topicHasAnySessionFileOnApp(app, topicID)
		},
		KnownSessionDirs:        app.knownSessionDirs,
		SessionStatsForTopic:    heartbeatSessionStatsFromApp(app),
		NormalizeWorkspaceScope: normalizeWorkspaceScope,
		OpenHeartbeatTab: func(scope, workspaceRoot, topicID string) (string, error) {
			meta, err := app.openHeartbeatTabInactive(scope, workspaceRoot, topicID)
			if err != nil {
				return "", err
			}
			return meta.ID, nil
		},
		OpenProjectTab: func(workspaceRoot, topicID string) (string, error) {
			meta, err := app.openProjectTabInactive(workspaceRoot, topicID)
			if err != nil {
				return "", err
			}
			return meta.ID, nil
		},
		OpenGlobalTab: func(topicID string) (string, error) {
			meta, err := app.openGlobalTabInactive(topicID)
			if err != nil {
				return "", err
			}
			return meta.ID, nil
		},
		CtrlByTabID: func(tabID string) heartbeat.RuntimeStatus {
			return app.ctrlByTabID(tabID)
		},
		TabBuildDone:            app.tabBuildDone,
		TabControllerWaitReason: app.tabControllerWaitReason,
		DeferPark:               app.deferHeartbeatPark,
		ParkTabAsDetachedOwned:  app.parkTabAsDetachedOwned,
		ArmDetachedTurnWallClock: func(taskID, tabID string, ctrl heartbeat.RuntimeStatus) {
			sessionAPI, ok := ctrl.(control.SessionAPI)
			if !ok {
				return
			}
			app.armDetachedTurnWallClock(taskID, tabID, sessionAPI)
		},
		SubmitTurn:          app.submitHeartbeatTurnToTabWithSink,
		SetToolApprovalMode: func(tabID, mode string) { app.SetToolApprovalModeForTab(tabID, mode) },
		PinToolApprovalMode: app.pinHeartbeatToolApprovalModeForTab,
		SetModelForTab:      app.SetModelForTab,
		SetGoalForTab:       app.SetGoalForTab,
		ClearGoalForTopic:   app.ClearGoalForHeartbeatTopic,
		TrashTopicForce:     app.TrashTopicForce,
		CountHistorySessions: func(taskTitle string) int {
			return app.countHeartbeatHistorySessions(taskTitle)
		},
		BotForwarderForTab: func(tabID string) event.Sink {
			runtime := app.botRuntime
			if runtime == nil || !runtime.Running() {
				return nil
			}
			cfg, err := app.loadDesktopBotConfig()
			if err != nil {
				log.Printf("[heartbeat] load config for bot forward: %v", err)
				return nil
			}
			targets := runtime.ForwardTargets(cfg)
			if len(targets) == 0 {
				return nil // no session-mapped channels to forward to
			}
			tab := app.tabByID(tabID)
			if tab == nil || tab.Sink == nil {
				return nil
			}
			log.Printf("[heartbeat] bot forwarding attached: %d target(s) for tab %s", len(targets), tabID)
			return botapp.NewBotEventForwarder(runtime, targets)
		},
	}
}

// heartbeatSessionStatsFromApp —— 引擎 heartbeatSessionStatsForTopic 的索引
// 扫描体（topicSessionIndexForDir 为 topic 域面，宿主侧实现，tl2009 迁入）。
func heartbeatSessionStatsFromApp(app *App) func(topicID string) (heartbeat.HeartbeatSessionStats, bool) {
	return func(topicID string) (heartbeat.HeartbeatSessionStats, bool) {
		topicID = strings.TrimSpace(topicID)
		if topicID == "" {
			return heartbeat.HeartbeatSessionStats{}, false
		}
		var newest *topicSessionMatch
		for _, dir := range app.knownSessionDirs() {
			index, err := topicSessionIndexForDir(dir)
			if err != nil {
				continue
			}
			for i := range index.byTopic[topicID] {
				match := index.byTopic[topicID][i]
				if strings.Contains(strings.ToLower(filepath.Base(match.path)), ".guardian.") {
					continue // sub-session, separate lifecycle
				}
				if newest == nil || match.updatedAt.After(newest.updatedAt) {
					cp := match
					newest = &cp
				}
			}
		}
		if newest == nil {
			return heartbeat.HeartbeatSessionStats{}, false
		}
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(newest.path, "..") {
			return heartbeat.HeartbeatSessionStats{}, false
		}
		stats := heartbeat.HeartbeatSessionStats{TopicID: topicID, SessionPath: newest.path}
		// Turns live in the listing sidecar (<session>.jsonl.meta); a missing or
		// unreadable sidecar means "unknown", which only silences the turn
		// criterion — the size criterion still applies.
		if b, err := readFileUTF8(newest.path + ".meta"); err == nil {
			var meta struct {
				Turns int `json:"turns"`
			}
			if json.Unmarshal(b, &meta) == nil {
				stats.Turns = meta.Turns
			}
		}
		if st, err := os.Stat(store.SessionEventLog(newest.path)); err == nil {
			stats.EventsBytes = st.Size()
		}
		// Age prefers the topic id timestamp; the session file birth date is not
		// portable across filesystems.
		if age, ok := heartbeat.HeartbeatTopicAge(topicID, time.Now()); ok {
			stats.Age, stats.AgeKnown = age, true
		}
		return stats, true
	}
}

// sessionRepairTopicTitle sanitizes the title the tab-build index repair feeds
// into the topic registry (task 755). The workspace label is not a
// conversation name: a tab restored from a tabs file written before the 755
// fix can still carry it, and the repair used to persist it as a manual
// (authoritative) title on every controller build.
func sessionRepairTopicTitle(title string) string {
	if strings.TrimSpace(title) == globalWorkspaceTabLabel {
		return defaultTopicTitle
	}
	return title
}

// restoreHeartbeatTopicOrigin re-stamps the automation origin when a rebuilt
// topic carries the scheduler's title convention but lost its stamp — its
// topic state was rebuilt without the AutoMeta that died with it (the 755
// archive-failure family: 归档失败遗留的空 global 会话). Heartbeat
// conversations are global-scope by construction, so a project-scope index is
// skipped; fileHeartbeatTopics still leaves topics the user filed elsewhere by
// hand alone, so the re-stamp never undoes a manual move.
func restoreHeartbeatTopicOrigin(scope, topicID, title string) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || strings.TrimSpace(scope) == "project" {
		return
	}
	if !strings.HasPrefix(strings.TrimSpace(title), heartbeat.HeartbeatTitlePrefix) {
		return
	}
	// The topic-state store keys global scope by the empty root (the same
	// normalization ensureTopicIndexedState applies), and the filing collector
	// snapshots that key.
	if raw, err := desktopTopicState.AutoMetaRaw("", topicID); err == nil && topicOriginIsHeartbeat(raw) {
		return // stamp intact, nothing to restore
	}
	if err := desktopTopicState.MarkTopicOrigin("", topicID, heartbeat.HeartbeatTopicOrigin, ""); err != nil {
		log.Printf("[heartbeat] restore origin(%q): %v", topicID, err)
	}
}

// heartbeatTopicIsShellOnApp is the engine-free face of heartbeatTopicIsShell
// (task tl-1144): the delete_session registry-shell probe and trash call this
// so every shell verdict in the codebase comes from this one body. Semantics
// are byte-identical to the engine method by construction — the method is the
// delegate, this is the body.
func heartbeatTopicIsShellOnApp(app *App, topicID, workspaceRoot string) bool {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || app == nil {
		return false
	}
	if app.topicState != nil {
		snap, err := app.topicState.Snapshot(workspaceRoot)
		if err == nil {
			if rec, ok := snap.Records[topicID]; ok {
				return rec.CreatedAtMS == 0
			}
		}
	}
	// Fallback: not in topic-state — treat as a shell only when the topic is
	// actually registered (was created, e.g. a heartbeat topic that lingered in
	// desktop-projects.json) but has no real session file. An unregistered,
	// never-created topic id is NOT a shell to archive.
	return topicRegisteredInRegistry(topicID) && !topicHasAnySessionFileOnApp(app, topicID)
}

// topicRegisteredInRegistry is the body of topicRegistered, shared with the
// App-level shell verdict (tl-1144). tl1208: 先直查 topic 注册唯一归属索引
// （写口随写同步 + stamp 过期自动重建），未命中再回落逐列表扫描——兜底路径
// 保持旧行为（索引按设计剔除墓碑行，回落保证墓碑残留异常态判定不漂移）。
func topicRegisteredInRegistry(topicID string) bool {
	if topicID == "" {
		return false
	}
	if _, ok := topicRegistryOwnerOf(topicID); ok {
		return true
	}
	f := loadProjectsFile()
	for _, t := range f.GlobalTopics {
		if t == topicID {
			return true
		}
	}
	for _, p := range f.Projects {
		for _, t := range p.Topics {
			if t == topicID {
				return true
			}
		}
	}
	return false
}

// topicHasAnySessionFileOnApp is the engine-free face of
// topicHasAnySessionFile (tl-1144): same body, shared with the App-level
// shell verdict.
func topicHasAnySessionFileOnApp(app *App, topicID string) bool {
	if topicID == "" || app == nil {
		return false
	}
	for _, dir := range app.knownSessionDirs() {
		index, err := topicSessionIndexForDir(dir)
		if err != nil {
			continue
		}
		if len(index.byTopic[topicID]) > 0 {
			return true
		}
	}
	return false
}
