package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"strings"
	"time"

	"reasonix/internal/installlayout"
	"reasonix/internal/tool"
)

// midTurnRestartQueuedMarker is the greppable token the queued note carries —
// the 返修 replacement for the retired mid_turn_host_restart_refused cause.
const midTurnRestartQueuedMarker = "mid_turn_host_restart_queued"

// sessionLogPrefix is the tl2051 (CodeQL #352 go/clear-text-logging) log face
// of a caller session: CallerSession is the transcript JSONL path, so the raw
// value leaks local filesystem structure into logs. Log sites carry only the
// sha256 8-hex prefix instead — one-way (the hash also breaks the CodeQL
// sensitive-data flow), while staying stable enough to correlate the
// queued/committed log lines of the same session during debugging.
func sessionLogPrefix(session string) string {
	if session == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(session))
	return hex.EncodeToString(sum[:4])
}

// queueMidTurnHostRestartNote is the tool-facing result for a queued restart.
// It must read as a SUCCESS (not a refusal): the model should finish the turn
// normally and stop retrying, trusting the boundary to perform the restart.
func queueMidTurnHostRestartNote(action string) string {
	return fmt.Sprintf("restart_update %s queued (cause=%s, tl1585 全回合排队): 重启已排队，将在当前回合结束（转录落盘、TurnDone 发出）后的回合边界自动执行——请正常收尾本回合，不要重试、不要再次调用。/ The restart is queued and will run automatically at the turn boundary right after this turn finishes and its transcript is persisted; finish the turn normally and do not retry or call again. / 重啟已排隊，將在當前回合結束後自動執行——請正常收尾本回合，無需重試或再次調用。", action, midTurnRestartQueuedMarker)
}

// queueMidTurnHostRestartDuplicateNote is the dedup face (钉②): a second
// restart_update call inside the SAME turn only informs — the first queued
// request owns the single execution.
func queueMidTurnHostRestartDuplicateNote(action string) string {
	return fmt.Sprintf("restart_update %s already queued this turn (cause=%s_duplicate): 本回合已排过一次重启，回合边界只执行一次，重复调用不改变计划——请正常收尾本回合。/ A restart is already queued for this turn's boundary and will run exactly once; repeat calls do not change the plan — finish the turn normally. / 本回合已排隊一次重啟，回合邊界只執行一次，重複調用不改變計劃——請正常收尾本回合。", action, midTurnRestartQueuedMarker)
}

// queueBoundaryRestart is the tl1500 刀④返修 (2026-11-09 用户拍板二轮①) of the
// 刀④ refusal, widened by tl1585 (2026-11-14 用户令) to EVERY turn: no turn —
// heartbeat-scheduled or attended foreground — may kill the host from inside
// itself; the call QUEUES instead. 诊断 §7 定案第一因（心跳回合 T28 于 11:03:45
// 执行 restart_update execute 把宿主拦腰打断 → 恢复链 35.4 分钟失败 → a.Mu
// 读者车队）的机理约束不变；tl1585 补的是前台半边：前台「立即执行」自带
// autonomousUpdateQuitGrace=3s+relaunch 链数秒窗口，回合收尾快于窗口=体感正常、
// 慢于窗口=拦腰打断（包92 装机实例）——排队把这个竞态改成确定性等待（秒级延迟
// 不破坏 task-254 出包装机：与「拒绝」等下一轮心跳≤30min 的破坏性不同性质）。
//
// 触发时机 = turnCtx.Done()：回合 ctx 由回合守卫在收尾完成后 cancel
// （internal/control spawnGuardedTurn 的 defer 顺序——body 返回 → finishGuardedTurn
// （in-flight 标记 CAS 清除、转录落盘、TurnDone fan-out）→ defer cancel），
// 所以 Done 触发时回合已干净收尾。goal-loop 续跑轮共享同一顶层 ctx，整轮
// 结束才触发——「回合」以守卫边界为准。
//
// 已知限制（返修口径明示）：回合异常终止（进程崩溃）时本排队（内存态）丢失，
// 等待 goroutine 一并消亡——可接受，staged 构建仍在磁盘（心跳线下一轮重新出包
// 同一目标；前台线模型可再次调用）。
func (c autonomousUpdateController) queueBoundaryRestart(turnCtx context.Context, action, callerSession string) (string, error) {
	a := c.app
	if a == nil {
		return "", fmt.Errorf("restart: no app")
	}
	a.autonomousMu.Lock()
	already := a.autonomousBoundaryRestart != nil
	if !already {
		a.autonomousBoundaryRestart = &appstate.BoundaryRestartRequest{Action: action, CallerSession: callerSession}
	}
	a.autonomousMu.Unlock()
	if already {
		// 钉② 去重：同回合第二次调用只提示。第一排队者的等待 goroutine 拥有
		// 唯一执行权；这里不再入队、不再起等待者。返回成功文案而非 error——
		// 不给模型「调用失败请重试」的误导。
		return queueMidTurnHostRestartDuplicateNote(action), nil
	}
	// The single turn-boundary waiter: fires the existing restart path once the
	// turn context is cancelled (see the timing contract above).
	go func() {
		<-turnCtx.Done()
		a.runQueuedBoundaryRestart()
	}()
	slog.Info("restart: mid-turn host restart queued for the turn boundary ("+midTurnRestartQueuedMarker+")", "action", action, "session", sessionLogPrefix(callerSession))
	return queueMidTurnHostRestartNote(action), nil
}

// runQueuedBoundaryRestart drains the pending-restart slot and performs the
// queued action through the existing restart paths. Runs on the turn-boundary
// waiter goroutine — never mid-turn, so the grace window (clearRestartPath)
// inside those paths sees an already-finished turn for the calling session.
func (a *App) runQueuedBoundaryRestart() {
	a.autonomousMu.Lock()
	req := a.autonomousBoundaryRestart
	a.autonomousBoundaryRestart = nil
	a.autonomousMu.Unlock()
	if req == nil {
		return
	}
	c := autonomousUpdateController{app: a}
	var msg string
	var err error
	switch req.Action {
	case "execute":
		msg, err = c.executeStagedTarget(req.CallerSession)
	case "restart":
		msg, err = c.restartOnlyBoundary(req.CallerSession)
	default:
		err = fmt.Errorf("restart: unknown queued boundary action %q", req.Action)
	}
	if err != nil {
		// The queued target is not silently lost: the staged build stays on
		// disk and the next heartbeat round can re-issue it.
		slog.Warn("restart: queued boundary restart failed ("+midTurnRestartQueuedMarker+")", "action", req.Action, "err", err)
		return
	}
	slog.Info("restart: queued boundary restart committed", "action", req.Action, "session", sessionLogPrefix(req.CallerSession), "note", msg)
}

// Task 254: the host side of the restart_update tool. Listing and target
// staging are read-only or pointer-free; execution reuses the task-81/210
// swap paths (RestartAndUpdate / SwitchToVersion) with one addition — the
// tool call runs inside a turn, so the caller's own session is exempt from
// the busy guard. That turn is the one the restart is supposed to end; every
// OTHER tab's active work still refuses the swap.
//
// The shutdown grace is longer on this path (3s vs 750ms): the calling turn
// is still streaming when execute returns, and the transcript tail needs
// those seconds to reach disk before the process exits.

// autonomousUpdateQuitGrace is how long the exempt path waits before quitting,
// giving the calling turn time to finish its reply and flush the transcript.
const autonomousUpdateQuitGrace = 3 * time.Second

// autonomousUpdateController implements tool.AutonomousUpdateController on top
// of the App. Stateless beyond the pending target, which lives on the App
// behind its own mutex (never the tab lock — set_target and execute are
// separate tool calls).
type autonomousUpdateController struct {
	app *App
}

// newAutonomousUpdateController is the boot-facing constructor.
func newAutonomousUpdateController(a *App) tool.AutonomousUpdateController {
	return autonomousUpdateController{app: a}
}

// ListVersions reports installed version trees plus the staged build, each
// with a health bit. A tree without the CLI binary is marked unhealthy:
// switching to it bricks servepool with 503s (task 248).
func (c autonomousUpdateController) ListVersions(_ context.Context) ([]tool.VersionHealth, string, string, error) {
	a := c.app
	if a == nil {
		return nil, "", "", fmt.Errorf("restart: no app")
	}
	installed, err := a.ListInstalledVersions()
	if err != nil {
		return nil, "", "", err
	}
	installRoot, err := versionSwitchInstallRoot()
	if err != nil {
		return nil, "", "", err
	}
	active := ""
	if ptr, ptrErr := installlayout.ReadCurrent(installRoot); ptrErr == nil {
		active = ptr.ActiveVersion
	}
	out := make([]tool.VersionHealth, 0, len(installed)+1)
	for _, v := range installed {
		out = append(out, tool.VersionHealth{
			Version:     v.Version,
			Active:      v.Active,
			Healthy:     versionTreeHealthy(installRoot, v.Version),
			ModTimeUnix: v.ModTimeUnix,
		})
	}
	stagingVersion := ""
	if label, ok := readStagingVersion(installRoot); ok {
		stagingVersion = label
		out = append(out, tool.VersionHealth{
			Version: label,
			Staging: true,
			Healthy: stagingHealthy(installRoot),
		})
	}
	return out, active, stagingVersion, nil
}

// SetTarget validates and stages an update target. "staging" publishes the
// staged build; an installed version name rolls back to that tree. The active
// version is refused (a no-op swap).
func (c autonomousUpdateController) SetTarget(_ context.Context, target string) (string, error) {
	a := c.app
	if a == nil {
		return "", fmt.Errorf("restart: no app")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return "", fmt.Errorf("restart: target is required; call list_versions first")
	}
	installRoot, err := versionSwitchInstallRoot()
	if err != nil {
		return "", err
	}
	current := ""
	if ptr, ptrErr := installlayout.ReadCurrent(installRoot); ptrErr == nil {
		current = ptr.ActiveVersion
	}

	var pending appstate.PendingUpdateTarget
	var description string
	if strings.EqualFold(target, "staging") {
		// Task 381: honor the configured staging directory (empty = default).
		stagingDir, stagingErr := stagingRoot()
		if stagingErr != nil {
			return "", stagingErr
		}
		label, ok := readStagingVersionAt(stagingDir)
		if !ok {
			return "", fmt.Errorf("restart: no staged build: %s is missing or unreadable (rebuild to re-stage)", filepath.Join(stagingDir, "version.txt"))
		}
		if !stagingHealthyAt(stagingDir) {
			return "", fmt.Errorf("restart: the staged build in %s is missing the desktop or CLI binary; rebuild before publishing", stagingDir)
		}
		pending = appstate.PendingUpdateTarget{Kind: "staging", Version: label}
		description = fmt.Sprintf("target staged: publish the staged build %s as a new version and restart", label)
	} else {
		version := target
		if !strings.HasPrefix(version, "v") {
			version = "v" + version
		}
		if err := installlayout.ValidateVersionName(version); err != nil {
			return "", fmt.Errorf("restart: %w", err)
		}
		if current != "" && version == current {
			return "", fmt.Errorf("restart: %s is already the active version; nothing to switch", version)
		}
		if info, statErr := os.Stat(filepath.Join(installRoot, installlayout.VersionDirRelative(version), installlayout.DesktopBinaryName())); statErr != nil || info.IsDir() {
			return "", fmt.Errorf("restart: %s is not an installed version; pick one from list_versions", version)
		}
		if !versionTreeHealthy(installRoot, version) {
			return "", fmt.Errorf("restart: %s is missing the desktop or CLI binary (unhealthy in list_versions); refusing to stage it", version)
		}
		pending = appstate.PendingUpdateTarget{Kind: "installed", Version: version}
		description = fmt.Sprintf("target staged: roll back to installed version %s and restart", version)
	}

	a.autonomousMu.Lock()
	a.autonomousPending = pending
	a.autonomousMu.Unlock()
	slog.Info("restart: autonomous update target staged", "kind", pending.Kind, "version", pending.Version)
	return description, nil
}

// ExecuteTarget performs the staged target. callerSession is the session whose
// turn issued the tool call; its tab is exempt from the busy guard because the
// restart is meant to end that very turn (auto-resume marks it beforehand).
// Returns once the call is QUEUED for the turn boundary — the swap commits
// right after the turn finishes — and a success must never be retried.
//
// tl1500 刀④返修（2026-11-09 用户拍板二轮①）＋ tl1585 扩全回合（2026-11-14
// 用户令）：回合内不再立即重启，一律排队到回合边界自动执行
// （queueBoundaryRestart）。本接口只被 restart_update 工具面在回合中触达，故
// 「本回合运行中即排队」无条件成立——心跳回合与前台回合同门（task-254 的
// 「立即执行」面退役：其 quitGrace+relaunch 链与回合收尾之间的竞态由确定性
// 等待取代，出包装机链路 set_target→execute→重启上线不变，只是推迟到回合
// 边界）。
//
// tl1615 fail-fast（2026-11-16 用户令，feedback-20261116-001935 立项）：两晚
// 装机丢失的直接教训——execute 未先 set_target 时，排队照进、边界才炸，模型
// 面只拿到一条成功排队文案，失败只剩一条 slog.Warn（22:48/08:05 两次装机即
// 此形态）。如今无 staged target 的 execute 在入口当场报错（文案含 set_target
// 指引），不再排队。去重面（同回合已有排队者）优先于 fail-fast——tl1585 的
// 排队语义零触碰：已有排队者时行为与改前逐字节一致。
func (c autonomousUpdateController) ExecuteTarget(ctx context.Context, callerSession string) (string, error) {
	a := c.app
	if a == nil {
		return "", fmt.Errorf("restart: no app")
	}
	a.autonomousMu.Lock()
	alreadyQueued := a.autonomousBoundaryRestart != nil
	staged := a.autonomousPending.Kind != ""
	a.autonomousMu.Unlock()
	if alreadyQueued {
		// tl1585 去重面原样：第一次排队者拥有唯一执行权，第二次调用只提示，
		// 不因缺 staged target 而改变既有排队语义。
		return c.queueBoundaryRestart(ctx, "execute", callerSession)
	}
	if !staged {
		// tl1615 fail-fast: the check the boundary used to make — moved to the
		// entry so the caller sees the error in the tool result instead of a
		// queued success followed by a boundary slog.Warn.
		return "", fmt.Errorf("restart: no update target staged; call set_target first (pick a target from list_versions) — nothing was queued, so the turn boundary will not restart (tl1615 fail-fast)")
	}
	// tl1585: 全回合排队宿主自重启。排队不掉 staged 目标，回合边界由等待者
	// 消费并执行同一目标。
	return c.queueBoundaryRestart(ctx, "execute", callerSession)
}

// executeStagedTarget is the guarded-free body of ExecuteTarget: it consumes
// the staged target and commits the swap. Since tl1585 every caller-facing
// execute queues, so the turn-boundary waiter is this body's only caller.
func (c autonomousUpdateController) executeStagedTarget(callerSession string) (string, error) {
	a := c.app
	a.autonomousMu.Lock()
	pending := a.autonomousPending
	a.autonomousPending = appstate.PendingUpdateTarget{}
	a.autonomousMu.Unlock()
	if pending.Kind == "" {
		// tl1615 后此处正常不可达（入口已 fail-fast），仅作边界兜底防御：排队
		// 与消费之间 staged 目标若被清空（理论窗口），失败仍按原语义落
		// runQueuedBoundaryRestart 的 slog.Warn，不静默丢。
		return "", fmt.Errorf("restart: no update target staged; call set_target first")
	}

	var forcedNote string
	switch pending.Kind {
	case "staging":
		note, err := a.restartAndUpdateExempt("", pending.Version, callerSession)
		if err != nil {
			return "", err
		}
		forcedNote = note
	case "installed":
		note, err := a.switchToVersionExempt(pending.Version, callerSession)
		if err != nil {
			return "", err
		}
		forcedNote = note
	default:
		return "", fmt.Errorf("restart: unknown staged target kind %q", pending.Kind)
	}
	// After the swap is committed: mark the calling session for auto-resume, so
	// the fresh process continues the work (task 254). After — not before — so
	// a failed swap never leaves a stale marker that would resume the session
	// on some later unrelated restart. (Sessions the task-450 grace window had
	// to cancel are staged separately, inside clearRestartPath — "whoever we
	// interrupted, we resume".)
	//
	// 1545 anti-silent-loss: when the caller itself was NOT staged (attended
	// session under the goal_autopilot dial, or the dial off), the restart
	// still ends this very turn — the model must carry that fact back instead
	// of assuming an automatic continuation.
	callerStaged := a.stageAutonomousUpdateResume(callerSession)
	msg := "restart scheduled: the version swap is committed and the app will relaunch shortly — do not retry"
	if forcedNote != "" {
		// Task 450 acceptance 4: a forced pass through someone else's work is
		// part of the result the model sees, not a silent side effect.
		msg += "\n" + forcedNote
	}
	if !callerStaged && strings.TrimSpace(callerSession) != "" {
		msg += "\nthis session is interrupted by the restart but NOT staged for auto-resume (" + restartUnstagedMarker + "): it will not continue by itself after the relaunch"
	}
	return msg, nil
}

// restartMarkerReasonToolRestart is the update-restart marker reason for the
// restart_update tool's plain restart (task 520) — the fourth write point next
// to publish/switch/updater. The marker is what makes the restart "planned":
// without it the next launch closes the auto-resume gate and drops the staged
// roster, and the promised continuation could never happen.
const restartMarkerReasonToolRestart = "restart"

// RestartOnly relaunches the running version WITHOUT switching (task 520): no
// staging publish, no pointer move — the same reload core as the settings
// page's RestartDesktop (restartActiveVersionExempt), with the tool-face
// additions that make the restart "restart AND continue":
//   - callerSession is exempt from the grace window's busy scope (task 254:
//     the tool runs inside the very turn the restart ends) and gets the longer
//     transcript-flush grace;
//   - the update-restart marker is written, so the fresh process opens the
//     auto-resume gate (a plain RestartDesktop deliberately writes none);
//   - the caller is staged for auto-resume exactly like execute
//     (stageAutonomousUpdateResume), honoring the task-254 dial.
//
// The install is untouched, so — like RestartDesktop — this does not require
// the restart-and-update experiment; the tool itself only exists behind
// experimental_autonomous_update. Returns once the call is QUEUED for the turn
// boundary — the relaunch commits right after the turn finishes; a success
// must never be retried (that would be another restart).
func (c autonomousUpdateController) RestartOnly(ctx context.Context, callerSession string) (string, error) {
	a := c.app
	if a == nil {
		return "", fmt.Errorf("restart: no app")
	}
	// tl1585: 同族全回合排队——纯重启（task 520）同样不再回合内打断宿主。
	return c.queueBoundaryRestart(ctx, "restart", callerSession)
}

// restartOnlyBoundary is the guarded-free body of RestartOnly: the existing
// reload core with the tool-face resume staging. Since tl1585 every
// caller-facing restart queues, so the turn-boundary waiter is this body's
// only caller.
func (c autonomousUpdateController) restartOnlyBoundary(callerSession string) (string, error) {
	a := c.app
	report, err := a.restartActiveVersionExempt(callerSession, restartMarkerReasonToolRestart)
	if err != nil {
		return "", err
	}
	// After the relaunch is committed: stage the calling session for
	// auto-resume so the fresh process continues the work — the same 1545
	// anti-silent-loss shape as execute (a declined staging must be named on
	// the tool text, never silent).
	callerStaged := a.stageAutonomousUpdateResume(callerSession)
	msg := "restart scheduled: the app relaunches shortly on the CURRENT version — nothing was switched or published — do not retry"
	if note := report.forcedNote(); note != "" {
		// Task 450 acceptance 4: a forced pass through someone else's work is
		// part of the result the model sees, not a silent side effect.
		msg += "\n" + note
	}
	if !callerStaged && strings.TrimSpace(callerSession) != "" {
		msg += "\nthis session is interrupted by the restart but NOT staged for auto-resume (" + restartUnstagedMarker + "): it will not continue by itself after the relaunch"
	}
	return msg, nil
}

// versionTreeHealthy reports whether versions/<version> carries the desktop and
// CLI binaries. The CLI is the servepool-critical member (task 248).
func versionTreeHealthy(installRoot, version string) bool {
	dir := filepath.Join(installRoot, installlayout.VersionDirRelative(version))
	return regularFileExists(filepath.Join(dir, installlayout.DesktopBinaryName())) &&
		regularFileExists(filepath.Join(dir, installlayout.CLIBinaryName()))
}

// stagingHealthy reports whether staging/ carries the desktop and CLI binaries.
// Task 381: the dir-level variants take the resolved staging root directly so
// the configured override flows through; the no-arg forms keep the historical
// default-root callers working.
func stagingHealthy(installRoot string) bool {
	return stagingHealthyAt(filepath.Join(installRoot, "staging"))
}

func stagingHealthyAt(dir string) bool {
	return regularFileExists(filepath.Join(dir, installlayout.DesktopBinaryName())) &&
		regularFileExists(filepath.Join(dir, installlayout.CLIBinaryName()))
}

// readStagingVersion returns the normalized staging/version.txt label.
func readStagingVersion(installRoot string) (string, bool) {
	return readStagingVersionAt(filepath.Join(installRoot, "staging"))
}

func readStagingVersionAt(dir string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "version.txt"))
	if err != nil {
		return "", false
	}
	label := strings.TrimSpace(string(raw))
	if label == "" {
		return "", false
	}
	if !strings.HasPrefix(label, "v") {
		label = "v" + label
	}
	if err := installlayout.ValidateVersionName(label); err != nil {
		return "", false
	}
	return label, true
}

func regularFileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
