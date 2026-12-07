// session_shims.go — 根侧薄壳（tl2011 分包批次 D 基础簇随件）。
//
// 域实现落 internal/desktop/session（分层：绑定壳/装配 → 编排 → 域服务单向依赖，
// 域服务禁 import 壳）。本文件是过渡期调用面保全壳：main 侧既有消费点
// （recovery/topic/history/settings 等域文件，F1 批迁移对象）经同名未导出
// 函数/var 别名零改动续用；G 批壳收拢时随消费点迁走后删除。
// error var 别名共享不可变 error 值，无写入面（tl2010e var 拷贝教训不适用——
// 该教训针对可变全局/含 Mutex 的值拷贝）。
package main

import (
	"os"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/fileutil"
	"reasonix/internal/provider"
	"reasonix/internal/sessioncatalog"

	"reasonix/desktop/internal/desktop/tabcore"
)

// ── sanitized session 文件错误族（session_errors.go 三平台件随包）──────────

func friendlySessionFileError(err error) error { return session.FriendlySessionFileError(err) }

func friendlySessionLoadError(err error) error { return session.FriendlySessionLoadError(err) }

// ── S2 sessions.go 基座簇随件（tl2011）──────────────────────────────────

// busy error var 别名（迁移自根 sessions.go，tl1258/tl1201/tl1383/tl1392 注释随包内符号）
var (
	errSessionBusyElsewhere                    = session.ErrSessionBusyElsewhere
	errSessionBusyZombie                       = session.ErrSessionBusyZombie
	errSessionBusyUnidentifiedHolder           = session.ErrSessionBusyUnidentifiedHolder
	errSessionBusyUnidentifiedHolderAfterForce = session.ErrSessionBusyUnidentifiedHolderAfterForce
)

// ── 类型别名（结构体类型同一性保留，errors.As 兼容）──
type (
	plannerDisplayTurn                  = session.PlannerDisplayTurn
	sessionDisplayMap                   = session.SessionDisplayMap
	sessionLeaseHeldBusyAfterForceError = session.SessionLeaseHeldBusyAfterForceError
	sessionLeaseHeldBusyError           = session.SessionLeaseHeldBusyError
	sessionPlannerDisplayMap            = session.SessionPlannerDisplayMap
	trashedBucketRecord                 = session.TrashedBucketRecord
	trashedSessionMeta                  = session.TrashedSessionMeta
)

// ── 常量别名 ──
const (
	sessionTrashDir      = session.SessionTrashDir
	sessionTrashMetaFile = session.SessionTrashMetaFile
)

// ── 函数薄壳（实现随包；main/F1 批消费点零改动，G 批壳收拢时随消费点迁走后删）──

func acquireSessionRemovalGuardForOp(op, sessionPath string) (*agent.SessionRemovalGuard, error) {
	return session.AcquireSessionRemovalGuardForOp(op, sessionPath)
}

func backupCorruptJSONFile(path string, data []byte, mode os.FileMode) error {
	// tl2012 滚合随件：SSOT 归一 fileutil（B3/B7/B8+remote 共读共写单源），
	// session 包本地份已随并集解删除。
	return fileutil.BackupCorruptJSONFile(path, data, mode)
}

func checkRestoreSubagentConflicts(dir, itemDir string) error {
	return session.CheckRestoreSubagentConflicts(dir, itemDir)
}

func isSessionShapedFileName(name string) bool { return session.IsSessionShapedFileName(name) }

func listTrashedSessionBuckets(dir string) ([]trashedBucketRecord, error) {
	return session.ListTrashedSessionBuckets(dir)
}

func liveSessionContentDiscardable(sessionPath string) (bool, error) {
	return session.LiveSessionContentDiscardable(sessionPath)
}

func liveSessionDiscardable(sessionPath string) (bool, error) {
	return session.LiveSessionDiscardable(sessionPath)
}

func loadSessionDisplays(dir string) sessionDisplayMap { return session.LoadSessionDisplays(dir) }

func loadSessionPlannerDisplays(dir string) sessionPlannerDisplayMap {
	return session.LoadSessionPlannerDisplays(dir)
}

// tl2071 随件：messageDisplayKey 壳随消费点（convertHistoryMessage/
// consumeHistoryPlannerState）迁 dhist 删除；dhist 直调 session.MessageDisplayKey。

func movePathIfExists(src, dst string) error { return session.MovePathIfExists(src, dst) }

func purgeTrashedSessionFile(dir, path string) error {
	return session.PurgeTrashedSessionFile(dir, path)
}

func recordSessionDisplay(dir, sessionPath, content, display string) error {
	return session.RecordSessionDisplay(dir, sessionPath, content, display)
}

func removeSessionDisplay(dir, sessionPath string) error {
	return session.RemoveSessionDisplay(dir, sessionPath)
}

func removeSessionPlannerDisplay(dir, sessionPath string) error {
	return session.RemoveSessionPlannerDisplay(dir, sessionPath)
}

func reserveUniqueSessionTrashItemDir(dir, key string) (string, error) {
	return session.ReserveUniqueSessionTrashItemDir(dir, key)
}

func restoreSubagentArtifacts(dir, itemDir string) error {
	return session.RestoreSubagentArtifacts(dir, itemDir)
}

func sessionDisplayResolver(dir, sessionPath string) func(content string) string {
	return session.SessionDisplayResolver(dir, sessionPath)
}

func sessionDisplayResolverFromMap(displays sessionDisplayMap, sessionPath string) func(content string) string {
	return session.SessionDisplayResolverFromMap(displays, sessionPath)
}

func sessionFileHasConversationContent(sessionPath string) bool {
	return session.SessionFileHasConversationContent(sessionPath)
}

func sessionLeaseBusyDetail(err error) string { return session.SessionLeaseBusyDetail(err) }

func sessionLeaseHolderIdentityMissing(err error) bool {
	return session.SessionLeaseHolderIdentityMissing(err)
}

func sessionOwnedArtifactPaths(sessionPath string) []string {
	return session.SessionOwnedArtifactPaths(sessionPath)
}

func sessionPlannerDisplayPath(dir string) string { return session.SessionPlannerDisplayPath(dir) }

func sessionPlannerDisplayTurns(dir, sessionPath string) []plannerDisplayTurn {
	return session.SessionPlannerDisplayTurns(dir, sessionPath)
}

func trashSessionArtifacts(dir, sessionPath, key string) error {
	return session.TrashSessionArtifacts(dir, sessionPath, key)
}

func trashSessionMatchesLive(sessionPath, trashPath string) (bool, error) {
	return session.TrashSessionMatchesLive(sessionPath, trashPath)
}

func trashSubagentArtifacts(dir, sessionPath, itemDir string, report *agent.TrashMoveReport) error {
	return session.TrashSubagentArtifacts(dir, sessionPath, itemDir, report)
}

func updateSessionPlannerDisplays(dir string, recoverCorrupt bool, mutate func(sessionPlannerDisplayMap) bool) error {
	return session.UpdateSessionPlannerDisplays(dir, recoverCorrupt, mutate)
}

func updateSessionTitles(dir string, mutate func(map[string]string) bool) error {
	return session.UpdateSessionTitles(dir, mutate)
}

func validateSessionPath(dir, sessionPath string) (string, string, error) {
	return session.ValidateSessionPath(dir, sessionPath)
}

func validateSessionTrashTarget(dir, sessionPath, key string) error {
	return session.ValidateSessionTrashTarget(dir, sessionPath, key)
}

func validateTrashedSessionPath(dir, sessionPath string) (string, string, string, error) {
	return session.ValidateTrashedSessionPath(dir, sessionPath)
}

// ── S2b 补遗：路径 join 族（main 侧消费：titles read / trash reconcile / 测试）──

func sessionTitlesPath(dir string) string { return session.SessionTitlesPath(dir) }

func sessionTrashPath(dir string) string { return session.SessionTrashPath(dir) }

// ── S2c 聚簇随件（trash/lease/planner 轻件迁移；消费点=topic_archive 族与 F1 批文件）──

// session_lease_holder.go 随迁后 main 消费面
// desktopLeaseAlive 动态委托（包侧 DesktopLeaseAlive 为注入 seam，func(int) bool；
// 测试注入改赋 session.DesktopLeaseAlive，禁值拷贝别名——tl2010e 教训）。
func desktopLeaseAlive(pid int) bool { return session.DesktopLeaseAlive(pid) }

// session_trash_move.go 随迁后 main 消费面
func logSessionTrashMove(dir, key string, report *agent.TrashMoveReport) {
	session.LogSessionTrashMove(dir, key, report)
}

func moveSessionTrashArtifactsToBucket(dir, sessionPath, key, itemDir string) (agent.TrashMoveReport, error) {
	return session.MoveSessionTrashArtifactsToBucket(dir, sessionPath, key, itemDir)
}

// session_trash_artifacts.go 随迁后 main 消费面
func sessionTrashArtifacts(sessionPath, key string) []session.SessionTrashArtifact {
	return session.SessionTrashArtifacts(sessionPath, key)
}

func sessionLeaseHolderClass(info *agent.SessionLeaseInfo, alive func(int) bool) string {
	return session.SessionLeaseHolderClass(info, alive)
}

// session_trash_reconcile.go 随迁后 main 消费面
func trashSessionArtifactsWithGuard(dir, sessionPath, key string, guard *agent.SessionRemovalGuard) error {
	return session.TrashSessionArtifactsWithGuard(dir, sessionPath, key, guard)
}

func reconcileDesktopTrashSessionArtifacts(dir, sessionPath, key string) error {
	return session.ReconcileDesktopTrashSessionArtifacts(dir, sessionPath, key)
}

// session_titles_read.go 随迁后 main 消费面（recovery/topic/tabs 四文件零改动）
func loadSessionTitles(dir string) map[string]string { return session.LoadSessionTitles(dir) }

func loadSessionTitlesWithError(dir string) (map[string]string, error) {
	return session.LoadSessionTitlesWithError(dir)
}

// ── S2 白盒过渡导出面随件（tl2010e 先例：测试缝导出，C/F1 批测试迁入时随壳回收）──

func deleteSessionFile(dir, sessionPath string) error {
	return session.DeleteSessionFile(dir, sessionPath)
}

func setSessionTitle(dir, sessionPath, title string) error {
	return session.SetSessionTitle(dir, sessionPath, title)
}

func recordSessionPlannerDisplay(dir, sessionPath, userContent string, messages []tabcore.HistoryMessage) error {
	return session.RecordSessionPlannerDisplay(dir, sessionPath, userContent, messages)
}

func listTrashedSessionFiles(dir string) ([]string, error) {
	return session.ListTrashedSessionFiles(dir)
}

func saveSessionPlannerDisplays(dir string, m sessionPlannerDisplayMap) error {
	return session.SaveSessionPlannerDisplays(dir, m)
}

func resolveSessionDisplay(dir, sessionPath, content string) string {
	return session.ResolveSessionDisplay(dir, sessionPath, content)
}

func copyAndRemove(src, dst string) error { return session.CopyAndRemove(src, dst) }

func sessionLeaseHealCandidate(sessionPath string, cause error) bool {
	return session.SessionLeaseHealCandidate(sessionPath, cause)
}

func sessionDisplayPath(dir string) string { return session.SessionDisplayPath(dir) }

func saveSessionTitles(dir string, m map[string]string) error {
	return session.SaveSessionTitles(dir, m)
}

func trashSessionArtifactsBeforeMove(dir, sessionPath, key string, beforeMove func()) error {
	return session.TrashSessionArtifactsBeforeMove(dir, sessionPath, key, beforeMove)
}

func sessionLeaseHolderLogAttrsWithEvidence(info *agent.SessionLeaseInfo, evidence []agent.SessionLockHolderEvidence) []any {
	return session.SessionLeaseHolderLogAttrsWithEvidence(info, evidence)
}

func sessionLeaseHolderBlock(class string, info *agent.SessionLeaseInfo) string {
	return session.SessionLeaseHolderBlock(class, info)
}

func sessionLeaseBusyClassification(err error) error {
	return session.SessionLeaseBusyClassification(err)
}

func saveSessionDisplays(dir string, m sessionDisplayMap) error {
	return session.SaveSessionDisplays(dir, m)
}

func healUnidentifiedLeaseHolder(sessionPath string, cause error) (*agent.SessionRemovalGuard, error) {
	return session.HealUnidentifiedLeaseHolder(sessionPath, cause)
}

func acquireSessionRemovalGuard(sessionPath string) (*agent.SessionRemovalGuard, error) {
	return session.AcquireSessionRemovalGuard(sessionPath)
}

func trashedSessionDeletedAt(path string) int64 { return session.TrashedSessionDeletedAt(path) }

func saveOrRemoveSessionPlannerDisplays(dir string, m sessionPlannerDisplayMap) error {
	return session.SaveOrRemoveSessionPlannerDisplays(dir, m)
}

func pruneSessionDisplays(dir string, protected map[string]struct{}) error {
	return session.PruneSessionDisplays(dir, protected)
}

func pruneSessionPlannerDisplays(dir string, protected map[string]struct{}) error {
	return session.PruneSessionPlannerDisplays(dir, protected)
}

func copyDir(src, dst string, mode os.FileMode) error { return session.CopyDir(src, dst, mode) }

func copyFile(src, dst string, mode os.FileMode) error { return session.CopyFile(src, dst, mode) }

func copySymlink(src, dst string) error { return session.CopySymlink(src, dst) }

func copyPath(src, dst string) error { return session.CopyPath(src, dst) }

func resetPlannerDisplayCacheForTest() { session.ResetPlannerDisplayCacheForTest() }

func loadCachedSessionPlannerDisplays(dir string) session.SessionPlannerDisplayMap {
	return session.LoadCachedSessionPlannerDisplays(dir)
}

func invalidateSessionPlannerDisplayCache(dir string) {
	session.InvalidateSessionPlannerDisplayCache(dir)
}

// sessionTrashArtifact 类型别名（tl1442ext 测试字面量构造用）。
type sessionTrashArtifact = session.SessionTrashArtifact

// session_restore.go 随迁后 main 消费面（app_session_files/留根测试零改动）
func restoreTrashedSessionFile(dir, path string) error {
	return session.RestoreTrashedSessionFile(dir, path)
}

func SessionPlannerDisplayTurns(dir, sessionPath string) []session.PlannerDisplayTurn {
	return session.SessionPlannerDisplayTurns(dir, sessionPath)
}

func reconcileDesktopCleanupPendingLocked(dir string) error {
	return session.ReconcileDesktopCleanupPendingLocked(dir)
}

// ── 波2 S3a 纯叶簇随件（catalog 恢复可见性/标题投影/destroy 等待/heads 扫描/collab 准入/meta）──

func recoveryOnlyHasContent(sessions []sessioncatalog.SessionRecord) bool {
	return session.RecoveryOnlyHasContent(sessions)
}

func recoveryOnlyRepresentative(sessions []sessioncatalog.SessionRecord) sessioncatalog.SessionRecord {
	return session.RecoveryOnlyRepresentative(sessions)
}

func syncSessionTitleFromBranchMeta(dir, sessionPath string) error {
	return session.SyncSessionTitleFromBranchMeta(dir, sessionPath)
}

func waitDestroyHandleBatches(batches [][]control.SessionDestroyHandle) []bool {
	return session.WaitDestroyHandleBatches(batches)
}

func panelSessionHeads(path string) ([]agent.SessionHead, bool, error) {
	return session.PanelSessionHeads(path)
}

// SessionMeta 类型别名（main 消费面 history_catalog/cold_batch_compact 等零改动；字段全导出沿用）。
type SessionMeta = session.SessionMeta

func waitDestroyHandles(destroys []control.SessionDestroyHandle) bool {
	return session.WaitDestroyHandles(destroys)
}

func sessionMetaFromInfo(s agent.SessionInfo, title string, current, open bool, deletedAt int64, parentDir string) session.SessionMeta {
	return session.SessionMetaFromInfo(s, title, current, open, deletedAt, parentDir)
}

// ── 波3a C1 prompt 纯函数族随件（生产 4 + 测试缝 5）──

func configureControllerRuntime(ctrl, oldCtrl control.SessionAPI, runtime tabcore.NormalizedTabRuntime) {
	session.ConfigureControllerRuntime(ctrl, oldCtrl, runtime)
}

func normalizeRestoredControllerRuntime(ctrl control.SessionAPI, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error) {
	return session.NormalizeRestoredControllerRuntime(ctrl, requested)
}

func resumeControllerRuntimeWithMessages(ctrl control.SessionAPI, messages []provider.Message, path string, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error) {
	return session.ResumeControllerRuntimeWithMessages(ctrl, messages, path, requested)
}

func resumeControllerRuntimeWithSession(ctrl control.SessionAPI, sess *agent.Session, path string, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error) {
	return session.ResumeControllerRuntimeWithSession(ctrl, sess, path, requested)
}

// 测试缝（prompt_test/folded_lazy_guard/settings_app_test 留根消费；F1 测试迁入回收）
func systemPromptFrom(messages []provider.Message) string { return session.SystemPromptFrom(messages) }

func withFreshSystemPrompt(messages []provider.Message, system string) []provider.Message {
	return session.WithFreshSystemPrompt(messages, system)
}

func sessionWithFreshSystemPrompt(sess *agent.Session, system string) *agent.Session {
	return session.SessionWithFreshSystemPrompt(sess, system)
}

func resumeWithFreshSystemPrompt(ctrl interface {
	History() []provider.Message
	Resume(*agent.Session, string)
	SetSessionPath(string)
}, messages []provider.Message, path string) {
	session.ResumeWithFreshSystemPrompt(ctrl, messages, path)
}

func resumeLoadedSessionAndGoal(ctrl control.SessionAPI, sess *agent.Session, path, legacyGoal string) {
	session.ResumeLoadedSessionAndGoal(ctrl, sess, path, legacyGoal)
}

// ── 波3a C2 display_label 纯段抽取随件 ──

const sessionDisplayLabelMaxRunes = session.SessionDisplayLabelMaxRunes

func truncateSessionDisplayLabel(text string) string {
	return session.TruncateSessionDisplayLabel(text)
}

func sessionStampLabelFromBase(base string) string { return session.SessionStampLabelFromBase(base) }

// ── 波3a C3 entity_liveness 随件 ──

func tabSessionDisconnected(tab *WorkspaceTab) bool { return session.TabSessionDisconnected(tab) }

func tabSessionDisconnectedForPath(sessionPath string, restored bool) bool {
	return session.TabSessionDisconnectedForPath(sessionPath, restored)
}

func sessionMissingRuntimeIssue() *SessionRuntimeIssue { return session.SessionMissingRuntimeIssue() }

func sessionEntityExists(sessionPath string) bool { return session.SessionEntityExists(sessionPath) }

const sessionMissingRuntimeIssueCode = session.SessionMissingRuntimeIssueCode

// ── 波4 R2 yielding 协议族随件 ──

func RegisterTakeoverYieldNotifier(fn func(kind, path, detail string)) {
	session.RegisterTakeoverYieldNotifier(fn)
}

func notifyTakeoverYield(kind, path, detail string) {
	session.NotifyTakeoverYield(kind, path, detail)
}

func beginSessionYieldToTakeover(tab *WorkspaceTab, path, marker string, force bool) {
	session.BeginSessionYieldToTakeover(tab, path, marker, force)
}

func sessionYieldActiveForTab(tab *WorkspaceTab) bool { return session.SessionYieldActiveForTab(tab) }

// 测试缝（yielding_test 留根消费；F1 回收）
func sessionYieldActiveForKey(key string) bool { return session.SessionYieldActiveForKey(key) }

func waitForSessionYieldIdle(tab *WorkspaceTab, timeout time.Duration) bool {
	return session.WaitForSessionYieldIdle(tab, timeout)
}

// errTabYieldingToTakeover 别名共享不可变哨兵值（R2 yielding 协议族随件）。
var errTabYieldingToTakeover = session.ErrTabYieldingToTakeover

// ── 波5 R3 write_authority 域核随件 ──

func bindTabWriteAuthority(tab *WorkspaceTab, ctrl control.SessionAPI) error {
	return session.BindTabWriteAuthority(tab, ctrl)
}

func bindCandidateWriteAuthority(ctrl control.SessionAPI, lease *agent.SessionLease) error {
	return session.BindCandidateWriteAuthority(ctrl, lease)
}

func isSessionWriteAuthorityError(err error) bool { return session.IsSessionWriteAuthorityError(err) }

// repairTabWriteAuthority 薄壳（迁移前 App 方法；调用方 owns residency/read-only/
// controller 前置条件——域体随包，前置检查留 main）。
func (a *App) repairTabWriteAuthority(tab *WorkspaceTab, concrete *control.Controller) bool {
	return session.RepairTabWriteAuthority(tab, concrete)
}

// ── 波5 R4 runtime 纯函数面随件 ──

func newSessionRuntimeID(prefix string) string { return session.NewSessionRuntimeID(prefix) }

func cloneSessionRuntimeIssue(issue *SessionRuntimeIssue) *SessionRuntimeIssue {
	return session.CloneSessionRuntimeIssue(issue)
}

func sessionRuntimeIssueForError(err error) *SessionRuntimeIssue {
	return session.SessionRuntimeIssueForError(err)
}

func sameCurrentProcessLease(err error) bool { return session.SameCurrentProcessLease(err) }

func closeRuntimeReadyChannelLocked(rt *desktopSessionRuntime) {
	session.CloseRuntimeReadyChannel(rt)
}

type removedSessionRuntime = session.RemovedSessionRuntime

// ── 波5 R5a events wire 面随件 ──

func eventsRotationJudgmentFrom(cfg *config.Config) (factor float64, capMB int64) {
	return session.EventsRotationJudgmentFrom(cfg)
}

func eventsRotationJudgment() (factor float64, capMB int64) { return session.EventsRotationJudgment() }

func sessionEventsEntryJudgment(entry *session.SessionEventsEntry, mode string, capMB int64) {
	session.SessionEventsEntryJudgment(entry, mode, capMB)
}

func sessionEventsDisplayTitle(topic, title, preview, path string) string {
	return session.SessionEventsDisplayTitle(topic, title, preview, path)
}

func isSessionNotIdle(err error) bool { return session.IsSessionNotIdle(err) }

func runEventsRepairRounds(maxRounds int, inventory func() session.SessionEventsInventoryView, compact func(path string) (int64, int64, error)) []session.SessionEventsCompactResult {
	return session.RunEventsRepairRounds(maxRounds, inventory, compact)
}

type (
	SessionEventsEntry         = session.SessionEventsEntry
	SessionEventsInventoryView = session.SessionEventsInventoryView
	SessionEventsCompactResult = session.SessionEventsCompactResult
)
