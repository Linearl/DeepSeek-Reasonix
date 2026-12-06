package session

// project_tree_paths.go — 包143 ①catalog 簇 C1b 随件：项目树路径/标题的四个纯叶子
// （迁自根 tabs.go；分层归属=域服务）。全部不依赖 App；根侧 tabs.go 原位改为单行委托
// （签名与调用面零改动），实现体收口到本件供 catalog 视图装配函数同包直用。

import (
	"path/filepath"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
)

// NormalizeProjectRoot normalizes a project root to its absolute trimmed form.
func NormalizeProjectRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

// SameProjectRoot reports whether two project roots resolve to the same project.
func SameProjectRoot(a, b string) bool {
	// Strict identity: two project roots must resolve to the same normalized
	// path. Case-folded on Windows (sameDesktopPath), trailing slashes cleaned.
	// Two projects with the same path are one project — never two.
	return tabcore.SameDesktopPath(NormalizeProjectRoot(a), NormalizeProjectRoot(b))
}

// IsDefaultTopicTitle reports whether the title is one of the localized
// default titles (the "user never named it" signal).
func IsDefaultTopicTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case tabcore.DefaultTopicTitle, tabcore.DefaultTopicTitleEn, tabcore.DefaultTopicTitleZhTW:
		return true
	default:
		return false
	}
}

// PinnedTabSessionPath resolves a session path against its directory,
// tolerating a bare transcript name; ok=false when nothing resolvable remains.
func PinnedTabSessionPath(dir, sessionPath string) (string, bool) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" || dir == "" {
		return "", false
	}
	path, _, err := ValidateSessionPath(dir, sessionPath)
	if err != nil {
		if filepath.IsAbs(sessionPath) {
			return "", false
		}
		base := filepath.Base(sessionPath)
		if base == "." || base == string(filepath.Separator) || !strings.HasSuffix(base, ".jsonl") {
			return "", false
		}
		path, _, err = ValidateSessionPath(dir, filepath.Join(dir, base))
		if err != nil {
			return "", false
		}
	}
	return path, true
}
