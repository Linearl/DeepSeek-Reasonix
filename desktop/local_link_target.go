package main

import (
	"os"
	"path/filepath"
	"strings"

	"reasonix/desktop/internal/desktop/open"
)

// LocalLinkTargetView 是对话本地链接目标一次可信解析的可区分结果（tl2573）。
// 旧探针把缺失/越界/无根/禁止打开全压成空串，前端无法区分「文件不存在」
// 与「暂时无法确认」；本面逐态返回，旧面的 (path, err) 契约保持不变。
type LocalLinkTargetView struct {
	Status   string `json:"status"`
	Path     string `json:"path"`
	IsDir    bool   `json:"isDir"`
	Openable bool   `json:"openable"`
}

const (
	localLinkStatusExists  = "exists"
	localLinkStatusMissing = "missing"
	localLinkStatusNoRoot  = "no-root"
	localLinkStatusOutside = "outside"
	localLinkStatusInvalid = "invalid"
	localLinkStatusDenied  = "denied"
	localLinkStatusUnknown = "unknown"
)

// ResolveLocalLinkTargetForTab 解析一个对话本地链接目标：相对路径只按会话所属
// 项目根解析（无根/未知会话一律 no-root，绝不回落进程工作目录），stat 结果逐态
// 返回；Openable 与 Status=exists 分别判定（可执行目标存在但不可用默认应用打开）。
func (a *App) ResolveLocalLinkTargetForTab(tabID, path string) LocalLinkTargetView {
	status, normalized, info, _ := a.resolveLocalLinkTargetForTab(tabID, path)
	view := LocalLinkTargetView{Status: status, Path: normalized}
	if info != nil {
		view.IsDir = info.IsDir()
		view.Openable = open.OpenTargetPathAllowed(normalized, info)
	}
	return view
}

// resolveLocalLinkTargetForTab 是新旧两个探针的共同解析面：trim → 相对路径按
// 会话项目根解析 → localopen 语法归一 → 存在性 stat。err 只留给意外 stat 失败。
func (a *App) resolveLocalLinkTargetForTab(tabID, path string) (string, string, os.FileInfo, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return localLinkStatusInvalid, "", nil, nil
	}
	if !filepath.IsAbs(path) {
		root, _, ok := a.workspaceTargetForTab(tabID)
		if !ok || strings.TrimSpace(root) == "" {
			return localLinkStatusNoRoot, "", nil, nil
		}
		base, err := workspaceBaseFromRoot(root)
		if err != nil {
			return localLinkStatusInvalid, "", nil, nil
		}
		joined, inside, err := workspacePathForBase(base, path)
		if err != nil || !inside {
			// workspacePathForBase 对逃出项目根返回 os.ErrPermission（策略拦截），
			// 与「无法判定」一律按 outside 报告：不得显示为文件不存在。
			return localLinkStatusOutside, "", nil, nil
		}
		path = joined
	}
	normalized, err := open.NormalizeLocalOpenPath(path)
	if err != nil {
		return localLinkStatusInvalid, "", nil, nil
	}
	info, err := os.Stat(normalized)
	if err != nil {
		if os.IsNotExist(err) {
			return localLinkStatusMissing, normalized, nil, nil
		}
		if os.IsPermission(err) {
			return localLinkStatusDenied, normalized, nil, nil
		}
		return localLinkStatusUnknown, "", nil, err
	}
	return localLinkStatusExists, normalized, info, nil
}
