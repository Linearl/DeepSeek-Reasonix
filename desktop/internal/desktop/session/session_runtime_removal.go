package session

// 迁移自根（tl2011 波5 R4：移除态运行时快照结构，纯数据；分层归属=域服务）。

import (
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/control"
)

type RemovedSessionRuntime struct {
	Tab           *tabcore.WorkspaceTab
	Ctrl          control.SessionAPI
	Sink          *tabcore.TabEventSink
	SessionDir    string
	SessionPath   string
	Scope         string
	WorkspaceRoot string
	TopicID       string
	ReadOnly      bool
	FailedStartup bool
}
