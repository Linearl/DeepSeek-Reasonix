package main

// session_storage_migration_shells.go — 任务805 绑定壳（包143 manage 簇二刷 M1：实现迁包）。
//
// 分层归属=绑定壳：wails 导出签名保形委托 + 串行化锁获取点留根（评估报告 §6-2 铁律：锁在
// 壳/main 侧获取，域函数只收已注入的取数闭包与 ctx）。wire 类型经别名保类型同一性
// （tl2011 波2 先例）；实现体=internal/desktop/session/session_storage_migration_app.go。
import (
	"sync"

	"reasonix/desktop/internal/desktop/session"
)

// The Wails-exposed entry points. Every one serializes on a package mutex so
// two panels (or a panel and a stray call) cannot race the same stores.

// sessionStorageMigrationMu serializes migration runs (and plans, cheaply) so
// two panels cannot race the same stores.
var sessionStorageMigrationMu sync.Mutex

// SessionStorageMigrationEntryView is one session's route through a migration
// plan (a shared shape over the v4 backfill and the v5 import plans, so the
// panel renders both with one component).
type SessionStorageMigrationEntryView = session.SessionStorageMigrationEntryView

// SessionStorageMigrationPlanView is the dry-run result the first confirm step
// shows: what a run would do, before it does it.
type SessionStorageMigrationPlanView = session.SessionStorageMigrationPlanView

// SessionStorageMigrationBackupView records the pre-run backup.
type SessionStorageMigrationBackupView = session.SessionStorageMigrationBackupView

// SessionStorageMigrationReportView is the run receipt: verification state,
// backup location (the restore guidance points here) and the loss notes.
type SessionStorageMigrationReportView = session.SessionStorageMigrationReportView

// v4BackfillV3Dirs is the root-side provider for the backfill's candidate
// legacy stores: the catalog targets are read from App state here, the
// collect/dedup itself lives in the domain package.
func v4BackfillV3Dirs(a *App) []string {
	return session.V4BackfillV3Dirs(a.sessionCatalogTargets())
}

// PlanSessionV4Backfill is the dry run for the v4→v3 backfill.
func (a *App) PlanSessionV4Backfill() (*SessionStorageMigrationPlanView, error) {
	sessionStorageMigrationMu.Lock()
	defer sessionStorageMigrationMu.Unlock()
	return session.PlanSessionV4Backfill(func() []string { return v4BackfillV3Dirs(a) })
}

// RunSessionV4Backfill executes the v4→v3 backfill.
func (a *App) RunSessionV4Backfill() (*SessionStorageMigrationReportView, error) {
	sessionStorageMigrationMu.Lock()
	defer sessionStorageMigrationMu.Unlock()
	return session.RunSessionV4Backfill(a.ctx, func() []string { return v4BackfillV3Dirs(a) })
}

// PlanSessionV5Import is the dry run for the upstream v5 import (task 773).
func (a *App) PlanSessionV5Import() (*SessionStorageMigrationPlanView, error) {
	sessionStorageMigrationMu.Lock()
	defer sessionStorageMigrationMu.Unlock()
	return session.PlanSessionV5Import()
}

// RunSessionV5Import executes the upstream v5 import.
func (a *App) RunSessionV5Import() (*SessionStorageMigrationReportView, error) {
	sessionStorageMigrationMu.Lock()
	defer sessionStorageMigrationMu.Unlock()
	return session.RunSessionV5Import(a.ctx)
}

// SessionV5StoreAvailable reports whether an upstream v5 store exists next to
// the fork's user state directory (the panel's hint switches on it; since
// tl1287 the import entry itself is always rendered — a missing store surfaces
// as a clear plan error instead of a silently hidden button).
func (a *App) SessionV5StoreAvailable() bool {
	return session.SessionV5StoreAvailable()
}

// SessionV5StoreLocation exposes the probed default v5 source root so the
// panel's not-found hint can say WHERE it looked (tl1287④ user-tested gap:
// the button existed but was invisible whenever this directory was absent).
func (a *App) SessionV5StoreLocation() string {
	return session.SessionV5StoreLocation()
}
