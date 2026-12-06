// workspace_shims.go — workspace 平台族垫片（tl2013 补做·包142 F1-W1；权威=包143
// 手术前置调研交付二，整族原子迁 internal/desktop/workspace）。trashWorkspacePaths/
// errTrashLongPath 委托+WorkspaceWatcher 类型别名保 workspace_watch.go/pre_repair
// 消费面零改动；workspaceTrashPlatform 可变测试缝**禁值拷贝别名**（tl2010e 教训），
// root 测试赋值行已改 workspace.WorkspaceTrashPlatform 直指。
package main

import (
	ws "reasonix/desktop/internal/desktop/workspace"
)

func trashWorkspacePaths(paths []string) error { return ws.TrashWorkspacePaths(paths) }

var errTrashLongPath = ws.ErrTrashLongPath

type workspaceWatcher = ws.WorkspaceWatcher

func newWorkspaceWatcher() (workspaceWatcher, error) { return ws.NewWorkspaceWatcher() }
