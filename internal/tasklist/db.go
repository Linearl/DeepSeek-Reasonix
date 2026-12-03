// Package tasklist holds the shared tasklist.db access surface for the
// tl1746 phase-1 read channel: one source of truth for the default path
// (Q2 migration: data lives in <workspace>/.reasonix/tasklist, scripts stay
// put), the read-only DSN, and the open helper. The desktop panel
// (desktop/tasklist_panel.go) and the agent builtin tool
// (internal/tool/builtin/tasklist.go) both consume this package so the
// path/driver logic cannot drift between the two readers.
//
// Read-only red line (SSOT discipline): every connection opened here is
// mode=ro — writes stay in tl.py (db = authority; changelog/backup ride
// along), pinned by the panel's TestTasklistPanelReadOnly contract.
package tasklist

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // 纯 Go 零 CGO（仓内既有依赖，projectiondb/memory 同驱动）
)

// DefaultPath builds the built-in default database location:
// %APPDATA%/reasonix/global-workspace/.reasonix/tasklist/tasklist.db
// (1746 Q2 20261129 迁移：数据目录迁 .reasonix/tasklist 脱离 git，脚本留原位；
// 方案 §三.2 定稿：写死默认值+可配置覆盖，不做首开探测).
func DefaultPath() string {
	appdata := os.Getenv("APPDATA")
	if appdata == "" {
		if dir, err := os.UserConfigDir(); err == nil && dir != "" {
			appdata = dir
		}
	}
	if appdata == "" {
		return ""
	}
	return filepath.Join(appdata, "reasonix", "global-workspace", ".reasonix", "tasklist", "tasklist.db")
}

// Resolve applies the override precedence: a non-empty override wins, the
// built-in default is the fallback. Returns "" when neither yields a usable
// location (callers report a friendly error).
func Resolve(override string) string {
	p := strings.TrimSpace(override)
	if p != "" {
		return filepath.Clean(p)
	}
	p = strings.TrimSpace(DefaultPath())
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

// DSN builds a mode=ro file URI for the driver (projectiondb diskFileDN
// precedent: Windows drive letters become file:///C:/...). mode=ro only —
// no immutable=1: tl.py may hold un-checkpointed WAL data while we read, and
// immutable would silently serve a stale snapshot.
func DSN(path string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	// Windows drive letters: file:///C:/... needs the leading slash kept.
	if len(u.Path) >= 2 && u.Path[1] == ':' {
		u.Path = "/" + u.Path
	}
	return u.String() + "?mode=ro"
}

// Open opens the database read-only at the resolved path.
func Open(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("tasklist db path is empty")
	}
	// tl1972 (CodeQL go/path-injection #342): path may carry the tasklist
	// tool's `db` argument, which the model controls (remote taint chain:
	// submit HTTP body → model tool-call args → this string). A tasklist
	// database is always a *.db file (tl.py 建库固定 tasklist.db，项目级库
	// 同理), so this explicit suffix assertion narrows the override to
	// exactly that surface — behaviorally a no-op on every legitimate input,
	// and a guard shape the path-injection query recognizes as a barrier
	// (same recipe as tl1857 #341's HasPrefix assertion in serve.go).
	if !strings.HasSuffix(path, ".db") {
		return nil, fmt.Errorf("tasklist db override must point at a .db file (got %q)", path)
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("tasklist db not found at %s: %w", path, err)
	}
	db, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return nil, err
	}
	// The driver pools; a quick ping surfaces a malformed file immediately.
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("tasklist db open failed at %s: %w", path, err)
	}
	return db, nil
}
