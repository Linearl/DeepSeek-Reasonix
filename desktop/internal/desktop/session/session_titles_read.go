package session

// 迁移自根（tl2011 S2 标题 sidecar 读族随包）；分层归属=域服务。
// 读原语经 host hook 注入（readFileWithTimeout 属 tabs.go 并发读槽原语，F1 批锚定）。

import (
	"encoding/json"
	"errors"
	"os"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/agent"
)

// loadSessionTitles reads the basename→title map (missing/corrupt → empty).
func LoadSessionTitles(dir string) map[string]string {
	m, err := LoadSessionTitlesWithError(dir)
	if err != nil {
		return map[string]string{}
	}
	return m
}

// loadSessionTitlesWithError preserves sidecar read and decode failures for
// migrations that must not certify a fallback while a custom title may still
// be recoverable. A missing sidecar is the ordinary no-overrides case.
func LoadSessionTitlesWithError(dir string) (map[string]string, error) {
	m := map[string]string{}
	b, err := callReadFileWithTimeout(SessionTitlesPath(dir), TopicFileReadTimeout)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]string{}
	}
	// Older builds could persist titles polluted with internal wrappers
	// (memory-compiler contracts, transient blocks) — clean at the read
	// boundary; UserPreviewText is a no-op on clean titles (#5666).
	for key, title := range m {
		m[key] = agent.UserPreviewText(title)
	}
	return m, nil
}

// ── 宿主侧 hook（main init 装配；nil=降级走无超时直读）────────────────────

// fileReaderWithTimeout：tabs.go 并发读槽原语（readFileWithTimeout，F1 批锚定）。
var fileReaderWithTimeout func(path string, timeout time.Duration) ([]byte, error)

// TopicFileReadTimeout 迁移自根 tabs.go const（tl2011 S2 随 titles 读族入包；
// main 侧 const 别名保全原消费面）。
const TopicFileReadTimeout = 200 * time.Millisecond

// callReadFileWithTimeout nil 安全委托（未装配=无超时直读，仅包内裸测试路径）。
func callReadFileWithTimeout(path string, timeout time.Duration) ([]byte, error) {
	if fileReaderWithTimeout == nil {
		return tabcore.ReadFileUTF8(path)
	}
	return fileReaderWithTimeout(path, timeout)
}

// SetTitleReaderHooks main init 装配入口（readFileWithTimeout 并发读槽原语注入）。
func SetTitleReaderHooks(reader func(path string, timeout time.Duration) ([]byte, error)) {
	fileReaderWithTimeout = reader
}
