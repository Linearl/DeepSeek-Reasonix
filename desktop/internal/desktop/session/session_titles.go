package session

// session_titles.go — 会话标题/display/planner-display sidecar 族（tl2011 D 批纯移动拆分，源 sessions.go）。
// sidecar 文件名常量与队列超时、titles 读写删、display/planner map 全族、display resolver、loadStringMapForUpdate。
// 逐字节搬运零变更；分层归属=域服务。

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"
	"reasonix/internal/i18n"
	"reasonix/internal/store"
)

// sessions.go holds the desktop-only session-management state that the shared
// kernel doesn't model: custom display titles. A session on disk is just a JSONL
// transcript named by timestamp+model, with no title slot — so the history panel
// stores user-chosen names in a sidecar map (basename → title) next to the .jsonl
// files. The preview (first user message) is the default name; a title overrides
// it. Deleting a session also drops its title entry.

const SessionTitlesFile = ".titles.json"
const SessionDisplayFile = ".display.json"
const SessionPlannerDisplayFile = ".planner-display.json"
const (
	// Durable sidecar publication includes an fsync while holding the update
	// lock. Keep enough queue budget for a burst of in-process writers on
	// slower Windows disks, but fail external contention quickly so turn
	// completion and retry-queue handoff do not stall behind another process.
	SessionSidecarQueueTimeout        = 5 * time.Second
	SessionSidecarExternalLockTimeout = 750 * time.Millisecond
)

var (
	SessionTitlesQueueTimeout                = SessionSidecarQueueTimeout
	SessionPlannerDisplayExternalLockTimeout = SessionSidecarExternalLockTimeout
	SessionDisplayExternalLockTimeout        = SessionSidecarExternalLockTimeout
)

func SessionTitlesPath(dir string) string  { return filepath.Join(dir, SessionTitlesFile) }
func SessionDisplayPath(dir string) string { return filepath.Join(dir, SessionDisplayFile) }
func loadSessionTitlesForUpdate(dir string) (map[string]string, error) {
	return loadStringMapForUpdate(SessionTitlesPath(dir))
}

func UpdateSessionTitles(dir string, mutate func(map[string]string) bool) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.TrimSpace(dir) == "" {
		return errors.New("title directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), SessionTitlesQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, SessionTitlesPath(dir)+".lock", SessionSidecarExternalLockTimeout)
	if err != nil {
		return fmt.Errorf("lock title sidecar: %w", err)
	}
	defer release()

	m, err := loadSessionTitlesForUpdate(dir)
	if err != nil {
		return err
	}
	if !mutate(m) {
		return nil
	}
	return SaveSessionTitles(dir, m)
}

// SaveSessionTitles writes the map durably and atomically. Keep this on the
// shared helper so the temporary file is fsynced before it is published.
func SaveSessionTitles(dir string, m map[string]string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(SessionTitlesPath(dir), b, 0o600)
}

// SetSessionTitle sets (or, with an empty title, clears) a session's custom name.
func SetSessionTitle(dir, sessionPath, title string) error {
	sessionPath, _, err := ValidateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	key := filepath.Base(sessionPath)
	return UpdateSessionTitles(dir, func(m map[string]string) bool {
		title = strings.TrimSpace(title)
		if title == "" {
			if _, ok := m[key]; !ok {
				return false
			}
			delete(m, key)
			return true
		}
		if m[key] == title {
			return false
		}
		m[key] = title
		return true
	})
}

type SessionDisplayMap map[string]map[string]string

type SessionPlannerDisplayMap map[string][]PlannerDisplayTurn

type PlannerDisplayTurn struct {
	TurnID   string                   `json:"turnId,omitempty"`
	UserHash string                   `json:"userHash"`
	Messages []tabcore.HistoryMessage `json:"messages"`
}

var errCorruptSessionPlannerDisplay = errors.New("corrupt planner display sidecar")

// SessionPlannerDisplayUpdateAfterLoad is a subprocess-test seam. Production
// leaves it nil; tests use it to force two independent processes into the old
// stale read-modify-write window without relying on scheduler timing.
var SessionPlannerDisplayUpdateAfterLoad func()

func MessageDisplayKey(content string) string {
	sum := sha256.Sum256([]byte(content))
	return fmt.Sprintf("%x", sum[:])
}

// LoadSessionDisplays reads the display sidecar. Task 371 (B7): the write path
// reports a corrupt sidecar strictly, but the read path used to swallow the
// same corruption and hand back an empty map — display names silently reverted
// to raw prompts and the next read-modify-write persisted the loss. A corrupt
// file is now backed up before any later save overwrites it, and said so.
func LoadSessionDisplays(dir string) SessionDisplayMap {
	m := SessionDisplayMap{}
	path := SessionDisplayPath(dir)
	b, err := tabcore.ReadFileUTF8(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("desktop: failed to read session display sidecar; falling back to raw titles", "path", path, "err", err)
		}
		return m
	}
	if err := json.Unmarshal(b, &m); err != nil {
		if bakErr := fileutil.BackupCorruptJSONFile(path, b, 0o600); bakErr != nil {
			slog.Error("desktop: session display sidecar corrupt AND backup failed; next save wipes remaining names", "path", path, "err", err, "backupErr", bakErr)
		} else {
			slog.Warn("desktop: session display sidecar corrupt; corrupt copy backed up", "path", path, "backup", path+".corrupt", "err", err)
		}
	}
	return m
}

func SessionPlannerDisplayPath(dir string) string {
	return filepath.Join(dir, SessionPlannerDisplayFile)
}

func LoadSessionPlannerDisplays(dir string) SessionPlannerDisplayMap {
	// 任务 451 方案 A：改为带 mtime+size 校验、写侧失效与并发单飞的侧车
	// 缓存，消除每次切片对项目级 .planner-display.json 的整读+重解析
	// （打点 planner-turns 相位，实测 38-41%）。外语义不变：文件缺席、读
	// 失败、解析失败仍回非 nil 空 map；返回值共享只读。
	return LoadCachedSessionPlannerDisplays(dir)
}

func loadSessionPlannerDisplaysForUpdate(dir string) (SessionPlannerDisplayMap, error) {
	m := SessionPlannerDisplayMap{}
	b, err := tabcore.ReadFileUTF8(SessionPlannerDisplayPath(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%w: %w", errCorruptSessionPlannerDisplay, err)
	}
	if m == nil {
		m = SessionPlannerDisplayMap{}
	}
	return m, nil
}

func SaveSessionPlannerDisplays(dir string, m SessionPlannerDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := fileutil.AtomicWriteFile(SessionPlannerDisplayPath(dir), b, 0o600); err != nil {
		return err
	}
	// 任务 451 方案 A 写侧失效：写成功即删缓存条目，下一次装载重读，
	// 不依赖 mtime 粒度。
	InvalidateSessionPlannerDisplayCache(dir)
	return nil
}

func SaveOrRemoveSessionPlannerDisplays(dir string, m SessionPlannerDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if len(m) == 0 {
		err := os.Remove(SessionPlannerDisplayPath(dir))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		// 删除成功同样失效缓存（条目可能是负缓存"文件缺席"，也可能
		// 是过期数据）。
		InvalidateSessionPlannerDisplayCache(dir)
		return nil
	}
	return SaveSessionPlannerDisplays(dir, m)
}

func UpdateSessionPlannerDisplays(dir string, recoverCorrupt bool, mutate func(SessionPlannerDisplayMap) bool) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.TrimSpace(dir) == "" {
		return errors.New("planner display directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), SessionSidecarQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, SessionPlannerDisplayPath(dir)+".lock", SessionPlannerDisplayExternalLockTimeout)
	if err != nil {
		return fmt.Errorf("lock planner display sidecar: %w", err)
	}
	defer release()

	m, err := loadSessionPlannerDisplaysForUpdate(dir)
	if err != nil {
		if !recoverCorrupt || !errors.Is(err, errCorruptSessionPlannerDisplay) {
			return err
		}
		// A corrupt shared map cannot be edited safely. Destructive cleanup is
		// allowed to retire the unreadable sidecar so deleted-session display
		// data does not linger and later records can start from a valid map.
		if removeErr := os.Remove(SessionPlannerDisplayPath(dir)); removeErr != nil && !os.IsNotExist(removeErr) {
			return errors.Join(err, removeErr)
		}
		m = SessionPlannerDisplayMap{}
	}
	if SessionPlannerDisplayUpdateAfterLoad != nil {
		SessionPlannerDisplayUpdateAfterLoad()
	}
	if !mutate(m) {
		return nil
	}
	return SaveOrRemoveSessionPlannerDisplays(dir, m)
}

func RecordSessionPlannerDisplay(dir, sessionPath, userContent string, messages []tabcore.HistoryMessage) error {
	return RecordSessionPlannerDisplayForTurn(dir, sessionPath, "", userContent, messages)
}

func RemoveSessionPlannerDisplay(dir, sessionPath string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	key := filepath.Base(sessionPath)
	return UpdateSessionPlannerDisplays(dir, true, func(m SessionPlannerDisplayMap) bool {
		if _, ok := m[key]; !ok {
			return false
		}
		delete(m, key)
		return true
	})
}

func PruneSessionPlannerDisplays(dir string, protected map[string]struct{}) error {
	return UpdateSessionPlannerDisplays(dir, true, func(m SessionPlannerDisplayMap) bool {
		changed := false
		for key := range m {
			if sessionDisplayKeyStillOwned(dir, key, protected) {
				continue
			}
			delete(m, key)
			changed = true
		}
		return changed
	})
}

func SessionPlannerDisplayTurns(dir, sessionPath string) []PlannerDisplayTurn {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	turns := LoadSessionPlannerDisplays(dir)[filepath.Base(sessionPath)]
	if len(turns) == 0 {
		return nil
	}
	out := make([]PlannerDisplayTurn, 0, len(turns))
	for _, turn := range turns {
		if strings.TrimSpace(turn.UserHash) == "" || len(turn.Messages) == 0 {
			continue
		}
		messages := tabcore.CloneHistoryMessages(turn.Messages)
		// tl1923 存量处置：transient 化之前落盘的 sentinel 禁用/恢复告知行
		// 仍留在 sidecar 里，读侧在此剔除（显示面自然消失，sidecar 不写回
		// ——显示数据可再生，写回要过 filelock 并发面，风险大于收益）。
		// 匹配集合与发射方同源：禁用告知是 boot 发射方硬编码的中文固定文案
		// （不走 i18n，任何语言同值）；恢复告知引用 i18n 三语 catalog 现值。
		var filtered []tabcore.HistoryMessage
		for _, msg := range messages {
			if isSentinelTransientNoticeRow(msg) {
				continue
			}
			filtered = append(filtered, msg)
		}
		if len(filtered) == 0 {
			continue
		}
		out = append(out, PlannerDisplayTurn{
			TurnID:   turn.TurnID,
			UserHash: turn.UserHash,
			Messages: filtered,
		})
	}
	return out
}

// isSentinelTransientNoticeRow reports whether a persisted history row is one
// of the [sentinel].disabled_rules notices that tl1923 made transient. Rows
// written before the change carry no Notice Code, so the match is by exact
// content: the disabled notice's fixed Chinese text (the emitter hard-codes
// it, every language sees the same string) and the restored notice's three
// catalogue values (emitted under whichever language the process ran with).
// Exact equality only — no prefix/substring — so tool outputs or user messages
// quoting the wording can never be caught by this filter.
func isSentinelTransientNoticeRow(msg tabcore.HistoryMessage) bool {
	if msg.Role != "notice" {
		return false
	}
	if msg.Code == event.NoticeCodeSentinelDisabledRules || msg.Code == event.NoticeCodeSentinelDisabledRulesRestored {
		return true
	}
	if msg.Content == "Sentinel 硬规则已被配置禁用。" {
		return true
	}
	for _, catalog := range []i18n.Messages{i18n.English, i18n.Chinese, i18n.ChineseTraditional} {
		if msg.Content == catalog.SentinelDisabledRulesRestored {
			return true
		}
	}
	return false
}

func SaveSessionDisplays(dir string, m SessionDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(SessionDisplayPath(dir), b, 0o600)
}

func saveOrRemoveSessionDisplays(dir string, m SessionDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if len(m) == 0 {
		err := os.Remove(SessionDisplayPath(dir))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return SaveSessionDisplays(dir, m)
}

// updateSessionDisplays serializes the display sidecar's read-modify-write
// cycle. Parallel tabs can record display text concurrently; atomic rename
// protects readers from partial JSON but cannot prevent the last writer from
// replacing another tab's freshly added keys (#6873).
func updateSessionDisplays(dir string, mutate func(SessionDisplayMap) bool) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.TrimSpace(dir) == "" {
		return errors.New("display directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), SessionSidecarQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, SessionDisplayPath(dir)+".lock", SessionDisplayExternalLockTimeout)
	if err != nil {
		return fmt.Errorf("lock display sidecar: %w", err)
	}
	defer release()

	m := LoadSessionDisplays(dir)
	if !mutate(m) {
		return nil
	}
	return saveOrRemoveSessionDisplays(dir, m)
}

func removeSessionDisplayKey(dir, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	return updateSessionDisplays(dir, func(m SessionDisplayMap) bool {
		if m[key] == nil {
			return false
		}
		delete(m, key)
		return true
	})
}

func RemoveSessionDisplay(dir, sessionPath string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	return removeSessionDisplayKey(dir, filepath.Base(sessionPath))
}

func PruneSessionDisplays(dir string, protected map[string]struct{}) error {
	return updateSessionDisplays(dir, func(m SessionDisplayMap) bool {
		if len(m) == 0 {
			return false
		}
		changed := false
		for key := range m {
			if sessionDisplayKeyStillOwned(dir, key, protected) {
				continue
			}
			delete(m, key)
			changed = true
		}
		return changed
	})
}

func sessionDisplayKeyStillOwned(dir, key string, protected map[string]struct{}) bool {
	key = strings.TrimSpace(key)
	if key == "" || filepath.Base(key) != key || !store.IsSessionTranscriptName(key) {
		return false
	}
	if protected != nil {
		if _, ok := protected[key]; ok {
			return true
		}
	}
	sessionPath := filepath.Join(dir, key)
	if info, err := os.Stat(sessionPath); err == nil && !info.IsDir() {
		return true
	}
	trashPath := filepath.Join(SessionTrashPath(dir), key, key)
	if info, err := os.Stat(trashPath); err == nil && !info.IsDir() {
		return true
	}
	if paths, err := ListTrashedSessionFiles(dir); err == nil {
		for _, path := range paths {
			if filepath.Base(path) == key {
				return true
			}
		}
	}
	return false
}

func RecordSessionDisplay(dir, sessionPath, content, display string) error {
	if strings.TrimSpace(sessionPath) == "" || content == display || strings.TrimSpace(display) == "" {
		return nil
	}
	return updateSessionDisplays(dir, func(m SessionDisplayMap) bool {
		key := filepath.Base(sessionPath)
		if m[key] == nil {
			m[key] = map[string]string{}
		}
		m[key][MessageDisplayKey(content)] = display
		return true
	})
}

// SessionDisplayResolver loads the sidecar once and returns a per-message
// resolver, so a transcript of N messages doesn't re-read .display.json N times.
func SessionDisplayResolver(dir, sessionPath string) func(content string) string {
	return SessionDisplayResolverFromMap(LoadSessionDisplays(dir), sessionPath)
}

func SessionDisplayResolverFromMap(displays SessionDisplayMap, sessionPath string) func(content string) string {
	byHash := displays[filepath.Base(sessionPath)]
	return func(content string) string {
		if byHash != nil {
			if display := byHash[MessageDisplayKey(content)]; strings.TrimSpace(display) != "" {
				return display
			}
		}
		return historyReplayUserContent(content)
	}
}

func ResolveSessionDisplay(dir, sessionPath, content string) string {
	return SessionDisplayResolver(dir, sessionPath)(content)
}

// historyReplayUserContent 包内私有副本（迁移前自根 app_history.go 经 main 符号引用；
// 1 行 control 组合，副本义务：与根 app_history.go historyReplayUserContent 双份同改，
// 登记 handoff tl2011 §双份同改——先例 unixMilliOrZero tl2009）。
func historyReplayUserContent(content string) string {
	return control.StripReferencedContextPrefix(control.StripComposePrefixes(content))
}

// loadStringMapForUpdate 整迁自根 tabs.go（唯一调用方即本文件，零副本）。
func loadStringMapForUpdate(path string) (map[string]string, error) {
	m := map[string]string{}
	b, err := tabcore.ReadFileUTF8(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return map[string]string{}, nil
	}
	return m, nil
}
