package session

// session_catalog_queries.go — 包143 ①catalog 簇 C1a：会话目录的纯查询与映射函数
// （迁自根 session_catalog.go；分层归属=域服务）。全部不依赖 App：状态映射、目录分页列举、
// 截止等待、目录派生目录库的落盘关闭、空白临时会话残留的丢弃。根侧经 catalog_shims.go
// 同名包级函数续用。

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/history"
	"reasonix/internal/sessioncatalog"
	"reasonix/internal/stats"
	"reasonix/internal/taskcatalog"
)

// FlushDesktopDerivedCatalogs flushes and closes the process-wide derived
// catalogs (history, usage stats, shared task catalog); the first failure is
// returned, later steps still run.
func FlushDesktopDerivedCatalogs(ctx context.Context) error {
	var first error
	if err := history.FlushSharedCatalog(ctx); err != nil && first == nil {
		first = err
	}
	if err := history.CloseSharedCatalog(ctx); err != nil && first == nil {
		first = err
	}
	if err := stats.CloseUsageCatalogs(ctx); err != nil && first == nil {
		first = err
	}
	if err := taskcatalog.ShutdownShared(ctx); err != nil && first == nil {
		first = err
	}
	return first
}

// SessionCatalogStatusView maps the engine status onto the wire status. The
// rebuild offer is exactly: no repair running, and the catalog is degraded or
// ready-with-a-recorded-error.
func SessionCatalogStatusView(status sessioncatalog.Status) SessionCatalogStatus {
	return SessionCatalogStatus{
		State:          string(status.State),
		Mode:           string(status.Mode),
		Revision:       status.Revision,
		Indexed:        status.Indexed,
		Total:          status.Total,
		RepairPending:  status.RepairPending,
		RepairActive:   status.RepairActive,
		RepairDeferred: status.RepairDeferred,
		RepairBlocked:  status.RepairBlocked,
		NextRepairAt:   status.NextRepairAt,
		CanRebuild: status.RepairActive == 0 && (status.State == sessioncatalog.StateDegraded ||
			(status.State == sessioncatalog.StateReady && strings.TrimSpace(status.LastError) != "")),
		LastError:       status.LastError,
		QuarantinedPath: status.QuarantinedPath,
	}
}

// CurrentSessionCatalogStatus is the user-facing catalog status: the engine's
// status, or the opening / rebuilding placeholder while no catalog is
// published. A rebuild in progress always hides the rebuild offer.
func CurrentSessionCatalogStatus(catalog *sessioncatalog.Catalog, rebuilding bool) SessionCatalogStatus {
	if catalog != nil {
		status := SessionCatalogStatusView(catalog.Status())
		if rebuilding {
			status.State = string(sessioncatalog.StateRebuilding)
			status.CanRebuild = false
		}
		return status
	}
	if rebuilding {
		return SessionCatalogStatus{State: string(sessioncatalog.StateRebuilding)}
	}
	return SessionCatalogStatus{State: string(sessioncatalog.StateOpening)}
}

// WaitChannelBefore reports whether done closes before the deadline.
func WaitChannelBefore(done <-chan struct{}, deadline time.Time) bool {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return false
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// ListCatalogSessionsForDirectory pages through every session record of one
// directory. A stale cursor (the page moved under us) restarts the listing
// once; a second stale cursor fails the read without returning partial rows.
func ListCatalogSessionsForDirectory(ctx context.Context, catalog *sessioncatalog.Catalog,
	target sessioncatalog.DirectoryTarget, directory string) ([]sessioncatalog.SessionRecord, error) {
	for range 2 {
		records := []sessioncatalog.SessionRecord{}
		cursor := ""
		for {
			page, err := catalog.ListSessions(ctx, sessioncatalog.SessionPageRequest{Scope: target.Scope,
				WorkspaceRoot: target.WorkspaceRoot, Directory: directory, Cursor: cursor, Limit: sessioncatalog.MaxLimit})
			if err != nil {
				return nil, err
			}
			if page.StaleCursor {
				break
			}
			records = append(records, page.Items...)
			if page.NextCursor == "" {
				return records, nil
			}
			cursor = page.NextCursor
		}
	}
	return nil, errors.New("session catalog changed during pagination")
}

// SessionDirectoryForPath is the directory a session path lives in ("" for a
// blank path).
func SessionDirectoryForPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Dir(path)
}

// DiscardTransientBlankSessionArtifacts removes a transient blank session's
// files; a blank path or a failed removal reports false.
func DiscardTransientBlankSessionArtifacts(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	if err := RemoveDesktopSessionArtifacts(path); err != nil {
		slog.Warn("desktop: discard transient blank session artifacts failed", "path", path, "err", err)
		return false
	}
	return true
}
