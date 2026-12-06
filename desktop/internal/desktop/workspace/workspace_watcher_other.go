//go:build !windows && !darwin

package workspace

// 迁移自根（tl2013 补做·包142 F1-W1 workspace 平台族整族原子迁，权威=包143手术前置调研交付二；
// 分层归属=域服务——族内零 App 方法/宿主回调，唯一接缝为 var 测试缝）。任务 855 铁律
// （删除必须经平台回收站 API，禁 rm 回退）与 #8770（单递归句柄）注释随符号走。

import "github.com/fsnotify/fsnotify"

type fsnotifyWorkspaceWatcher struct {
	watcher *fsnotify.Watcher
}

func NewWorkspaceWatcher() (WorkspaceWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &fsnotifyWorkspaceWatcher{watcher: w}, nil
}

func (w *fsnotifyWorkspaceWatcher) Events() <-chan fsnotify.Event { return w.watcher.Events }
func (w *fsnotifyWorkspaceWatcher) Errors() <-chan error          { return w.watcher.Errors }
func (w *fsnotifyWorkspaceWatcher) SupportsRecursive() bool       { return false }
func (w *fsnotifyWorkspaceWatcher) Add(path string, _ bool) error { return w.watcher.Add(path) }
func (w *fsnotifyWorkspaceWatcher) Remove(path string) error      { return w.watcher.Remove(path) }
func (w *fsnotifyWorkspaceWatcher) Close() error                  { return w.watcher.Close() }
