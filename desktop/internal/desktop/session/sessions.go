// sessions.go — desktop 会话域基座·路径校验族（tl2011 D 批纯移动拆分后余卷；titles/display/trash/lease/fsops 各族拆出同包文件）。
// ValidateSessionPath/ValidateTrashedSessionPath/acceptTrashContainedSessionPath/IsSessionShapedFileName + 宿主 hooks var 面（SetHostHooks 三回调）。
// 分层归属=域服务（internal/desktop/session），禁 import 壳与前端类型；宿主侧回调经 hook var 注入（main init 装配，nil=跳过）。

package session

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/store"
)

// IsSessionShapedFileName reports whether a file name names a file the session
// surfaces may touch as a conversation transcript: a primary transcript, a
// guardian sidecar, or an unsaved-dump crash-safety copy. The guardian
// transcript is a session-shaped conversation in its own right — it is written
// through the same save path as a main transcript (internal/guardian
// Session.Save) and the versions panel lists it as a conversation the user can
// scan and preview (任务 1146 返修). The guardian and unsaved-dump exclusions
// in store.IsSessionTranscriptName are scan-time classification — a sidecar
// must not shadow its parent session in directory listings (incident F154-4;
// tl2127: a dump must never be ADOPTED as a session row) — not a containment
// verdict; this boundary only asks whether the file is transcript-shaped at
// all, while directory containment is enforced separately below. The dump
// inclusion here keeps the ownership/trash chains (archive meta pass, path
// validation) able to physically move an adopted dump family when the user
// deletes its leaked topic (the e746256bda94 precedent), while the listing
// exclusion keeps it invisible to every discovery surface.
func IsSessionShapedFileName(name string) bool {
	return store.IsSessionTranscriptName(name) ||
		strings.HasSuffix(name, ".guardian.jsonl") ||
		strings.HasSuffix(name, store.SessionUnsavedDumpSuffix)
}

func ValidateSessionPath(dir, sessionPath string) (string, string, error) {
	if strings.TrimSpace(sessionPath) == "" {
		return "", "", fmt.Errorf("empty session path")
	}
	// tl2076: DotDot barrier (tl2052/#353/#354 form, recognized by CodeQL's
	// TaintedPathCustomizations.DotDotCheck): a path containing a ".." segment
	// is not a session file path, so every IO face below (Lstat, EvalSymlinks)
	// is provably traversal-free. No-op for real session paths, which never
	// contain ".."; fail-closed for names carrying ".." as a bare substring.
	if strings.Contains(sessionPath, "..") {
		return "", "", fmt.Errorf("session path outside session dir: %s", sessionPath)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	path := sessionPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(absDir, path)
	}
	absPath, err := filepath.Abs(path)
	// tl2296 path-injection barrier: guard the exact sink-reaching variable (tl2076 param guard upstream already present).
	if strings.Contains(absPath, "..") {
		return "", "", fmt.Errorf("session path outside session dir: %s", absPath)
	}
	if err != nil {
		return "", "", err
	}
	if !IsSessionShapedFileName(filepath.Base(absPath)) {
		return "", "", fmt.Errorf("not a session file: %s", sessionPath)
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("session path outside session dir: %s", sessionPath)
	}
	if info, err := os.Lstat(absPath); err == nil {
		if info.IsDir() {
			return "", "", fmt.Errorf("not a session file: %s", sessionPath)
		}
		realDir, dirErr := filepath.EvalSymlinks(absDir)
		if dirErr != nil {
			realDir = absDir
		}
		realPath, err := filepath.EvalSymlinks(absPath)
		if err != nil {
			return "", "", err
		}
		rel, err := filepath.Rel(realDir, realPath)
		if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
			return "", "", fmt.Errorf("session path escapes session dir: %s", sessionPath)
		}
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	return absPath, filepath.Base(absPath), nil
}

func ValidateTrashedSessionPath(dir, sessionPath string) (string, string, string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return "", "", "", fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(sessionPath, "..") {
		return "", "", "", fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.TrimSpace(sessionPath) == "" {
		return "", "", "", fmt.Errorf("empty session path")
	}
	root, err := filepath.Abs(SessionTrashPath(dir))
	if err != nil {
		return "", "", "", err
	}
	path := sessionPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	absPath, err := filepath.Abs(path)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(absPath, "..") {
		return "", "", "", fmt.Errorf("invalid path %q: traversal not allowed", absPath)
	}
	if err != nil {
		return "", "", "", err
	}
	if !store.IsSessionTranscriptName(filepath.Base(absPath)) {
		return "", "", "", fmt.Errorf("not a session file: %s", sessionPath)
	}
	rel, err := filepath.Rel(root, absPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return "", "", "", fmt.Errorf("session path outside trash dir: %s", sessionPath)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 {
		// tl1429b-2 .trash 白名单:结构不符的路径落到统一兜底(见下方),不再
		// 直接判死——清空/恢复本就是 .trash 内的销毁/取回语义。
		if accepted, abs, item := acceptTrashContainedSessionPath(root, absPath, fmt.Errorf("invalid trash session path: %s", sessionPath)); accepted {
			return abs, filepath.Base(abs), item, nil
		}
		return "", "", "", fmt.Errorf("invalid trash session path: %s", sessionPath)
	}
	if parts[0] != parts[1] {
		b, metaErr := tabcore.ReadFileUTF8(filepath.Join(root, parts[0], SessionTrashMetaFile))
		if metaErr == nil {
			var meta TrashedSessionMeta
			if json.Unmarshal(b, &meta) != nil || meta.Key != parts[1] {
				metaErr = fmt.Errorf("trash meta key mismatch")
			}
		}
		if metaErr != nil {
			// tl1429b: a unique bucket whose meta was lost (a crash between
			// the artifact move and the meta write, or a torn write) used to
			// hard-fail here, and every later purge/restore/clear of that
			// record surfaced as "trashed session path outside known session
			// dirs" — the stuck second trash record of the 2026-11-05
			// package-78 scene. The bucket lives inside .trash with a
			// transcript-named entry; purge/restore are destructive flows
			// over this directory by construction, so accept the pair when
			// the target file really sits in the bucket instead of wedging
			// on metadata.
			if _, statErr := os.Lstat(filepath.Join(root, parts[0], parts[1])); statErr != nil {
				// tl1429b-2 .trash 白名单:meta 与直读都救不回时,同样落到
				// 统一兜底(真实在桶内即放行),兜底不接再按原错误判死。
				if accepted, abs, item := acceptTrashContainedSessionPath(root, absPath, fmt.Errorf("invalid trash session path: %s", sessionPath)); accepted {
					return abs, filepath.Base(abs), item, nil
				}
				return "", "", "", fmt.Errorf("invalid trash session path: %s", sessionPath)
			}
		}
	}
	if info, err := os.Lstat(absPath); err == nil {
		if info.IsDir() {
			return "", "", "", fmt.Errorf("not a session file: %s", sessionPath)
		}
		realRoot, dirErr := filepath.EvalSymlinks(root)
		if dirErr != nil {
			realRoot = root
		}
		realPath, err := filepath.EvalSymlinks(absPath)
		if err != nil {
			return "", "", "", err
		}
		rel, err := filepath.Rel(realRoot, realPath)
		if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
			return "", "", "", fmt.Errorf("session path escapes trash dir: %s", sessionPath)
		}
	} else if !os.IsNotExist(err) {
		return "", "", "", err
	}
	return absPath, filepath.Base(absPath), filepath.Dir(absPath), nil
}

// acceptTrashContainedSessionPath is the tl1429b-2 last-resort whitelist for a
// trashed-session path that failed the strict structural checks: accept it
// when the target PROVABLY sits inside this trash root — a transcript-named,
// existing file at least one bucket level below .trash with no ".." escape
// (the earlier checks already rejected non-transcript names and raw escapes).
// Purge/restore are destructive flows scoped to this directory by
// construction; a wedge here is the "trashed session path outside known
// session dirs" dead end the 2026-11-06 package-79 scene reported for the
// stuck second record. The strict error rides the log line so the next field
// report carries the WHY without another package round-trip.
func acceptTrashContainedSessionPath(root, absPath string, strictErr error) (bool, string, string) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return false, "", ""
	}
	if strings.Contains(absPath, "..") {
		return false, "", ""
	}
	if !store.IsSessionTranscriptName(filepath.Base(absPath)) {
		return false, "", ""
	}
	rel, err := filepath.Rel(root, absPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return false, "", ""
	}
	if len(strings.Split(rel, string(filepath.Separator))) < 2 {
		return false, "", "" // directly inside .trash root: no bucket, refuse
	}
	info, err := os.Lstat(absPath)
	if err != nil || info.IsDir() {
		return false, "", ""
	}
	slog.Info("desktop: accepted a trash-contained session path through the whitelist fallback",
		"session_base", filepath.Base(absPath), "strict_error", strictErr.Error())
	return true, absPath, filepath.Dir(absPath)
}

// ── 宿主侧 hook（main init 装配；nil=跳过，tl2010e sink-hook 先例）─────────

// topicDirMarkerInvalidator：topic 目录标记失效（topic_migration_marker.go，F1 批锚定）。
var topicDirMarkerInvalidator func(dir string) error

// callTopicDirMarkerInvalidator nil 安全委托（迁移前无条件调用 invalidateTopicDirMarkers；
// main init 必装，nil 仅出现在包内裸测试路径——按无宿主降级跳过）。
func callTopicDirMarkerInvalidator(dir string) error {
	if topicDirMarkerInvalidator == nil {
		return nil
	}
	return topicDirMarkerInvalidator(dir)
}

// topicSessionIndexInvalidator：topic 会话索引失效（tabs.go invalidateTopicSessionIndexForPath，F1 批锚定）。
var topicSessionIndexInvalidator func(path string)

// topicOwnedResidueRemover：topic 归属残留清除（topic_archive_terminal.go removeSessionOwnedResidue，F1 批锚定）。
var topicOwnedResidueRemover func(sessionPath, key string)

// callTopicSessionIndexInvalidator nil 安全委托。
func callTopicSessionIndexInvalidator(path string) {
	if topicSessionIndexInvalidator == nil {
		return
	}
	topicSessionIndexInvalidator(path)
}

// callTopicOwnedResidueRemover nil 安全委托。
func callTopicOwnedResidueRemover(sessionPath, key string) {
	if topicOwnedResidueRemover == nil {
		return
	}
	topicOwnedResidueRemover(sessionPath, key)
}

// callPlannerDisplayRecorder nil 安全委托（同上）。
// SetHostHooks main init 装配入口（见各 hook var 注释；包内裸测试不装=无宿主降级跳过）。
func SetHostHooks(
	topicInvalidator func(dir string) error,
	topicIndexInvalidator func(path string),
	topicResidueRemover func(sessionPath, key string),
) {
	topicDirMarkerInvalidator = topicInvalidator
	topicSessionIndexInvalidator = topicIndexInvalidator
	topicOwnedResidueRemover = topicResidueRemover
}
