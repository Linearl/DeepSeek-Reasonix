package main

// 任务 855：面板重命名/删除入口。路径经 workspacePathForBase 围栏限在工作区
// 根内（对齐 9167/9174 写目录口径：面板操作的是用户自己的工作区）；外部
// 文件夹引用是只读引用，对破坏性操作一律拒绝。

import (
	"os"
	"path/filepath"
	"strings"
)

type WorkspaceFileOpFailure struct {
	Path string `json:"path"`
	Err  string `json:"err"`
}

type WorkspaceFileOpsResult struct {
	Succeeded []string                 `json:"succeeded"`
	Failed    []WorkspaceFileOpFailure `json:"failed"`
}

func newWorkspaceFileOpsResult() WorkspaceFileOpsResult {
	return WorkspaceFileOpsResult{Succeeded: []string{}, Failed: []WorkspaceFileOpFailure{}}
}

func (r WorkspaceFileOpsResult) fail(path string, err error) WorkspaceFileOpsResult {
	r.Failed = append(r.Failed, WorkspaceFileOpFailure{Path: path, Err: err.Error()})
	return r
}

// normalizeWorkspaceEntryRel cleans a panel path (dirs carry a trailing "/")
// into the slash-free relative form the path helpers expect.
func normalizeWorkspaceEntryRel(rel string) (string, error) {
	rel = strings.TrimSpace(strings.Trim(filepath.ToSlash(rel), "/"))
	if rel == "" || rel == "." || rel == ".." {
		return "", os.ErrInvalid
	}
	return rel, nil
}














