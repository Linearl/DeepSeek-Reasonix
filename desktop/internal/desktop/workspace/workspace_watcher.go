package workspace

// 迁移自根（tl2013 补做·包142 F1-W1 workspace 平台族整族原子迁，权威=包143手术前置调研交付二；
// 分层归属=域服务——族内零 App 方法/宿主回调，唯一接缝为 var 测试缝）。任务 855 铁律
// （删除必须经平台回收站 API，禁 rm 回退）与 #8770（单递归句柄）注释随符号走。

import "github.com/fsnotify/fsnotify"

// WorkspaceWatcher isolates the platform-specific directory notification
// backend from revision coalescing and workspace lifecycle ownership.
type WorkspaceWatcher interface {
	Events() <-chan fsnotify.Event
	Errors() <-chan error
	SupportsRecursive() bool
	Add(path string, recursive bool) error
	Remove(path string) error
	Close() error
}
