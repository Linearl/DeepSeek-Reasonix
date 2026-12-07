package main

import (
	"reasonix/internal/config"
)

// remote_project_registry.go — tl2083 波3 余段：RemoteProjectView 构造器
// （main 视图类型，族③候选漂移时随批走）。pin 路径解析纯函数已迁
// internal/desktop/remote/project_registry.go（main 经 remote_shims.go 别名引用）。

// remoteProjectEntryToView builds the frontend-facing shape of one pinned
// remote project entry.
func remoteProjectEntryToView(p config.RemoteProjectEntry) RemoteProjectView {
	return RemoteProjectView{HostID: p.HostID, Workspace: p.Workspace, Title: p.Title}
}
