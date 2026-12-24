package control

import (
	"fmt"
	"log/slog"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// 任务 1011：打开会话的内建自动检测 + 自动自愈。
//
// 边界（与 1010 的纯防护、1011 文件级自愈互补）：
//   - 检测层（1010 通知 + agent.InspectSessionHealth）永远只读；
//   - 活会话的自愈动作只有两个：head 重选（SwitchBranch，可从版本面板撤销）
//     和投影饮食（剥图 + 折叠，Rewrite+SaveRewriteCompact 的 CAS 通路）；
//   - 活会话绝不做补水物化（外部重写 .jsonl 会和活 Session 的保存基线互相
//     打架）——水位差对 UI 无影响（加载优先 events），补水留给闭合会话的
//     SelfHealSession 或手动修复入口；
//   - 开关关闭（gate 注入 nil 或返回 false）= 现状：只提示，不改任何数据。

// sessionSelfHealGate 由宿主（desktop）注入：读取实验开关。nil 或返回 false
// 时自愈关闭，全部路径退化为 1010 的只读提示。
var sessionSelfHealGate func() bool

// SetSessionSelfHealGate wires the self-heal switch. Pass nil to disable.
func SetSessionSelfHealGate(gate func() bool) {
	sessionSelfHealGate = gate
}

func sessionSelfHealActive() bool {
	return sessionSelfHealGate != nil && sessionSelfHealGate()
}

// selfHealAfterResume is the open-conversation heal's hook on the Resume
// path (every open and tab switch lands here). The head-level switch already
// happened inside recoverInterruptedTurn's emitHeadEvents; this runs the
// remaining criteria (projection diet) in the background so the repair never
// delays the first paint, and emits its own notice when it acts.
//
// tl1735 (B2-1): the resume-side host state rebuild also lands here —
// deliberately OUTSIDE the sessionSelfHealActive gate below. The refresh
// semantics (架构方案 §六) are a standing guarantee, not part of the
// self-heal experiment: with the gate off the diet is skipped but the memory
// region of the leading system prompt must still track the latest on-disk
// state. The rebuild is idempotent (unchanged content → SetLeading returns
// false, nothing rewritten) and recovers internally, so it cannot break the
// resume path.
func (c *Controller) selfHealAfterResume(path string) {
	// tl2450（20261224 收紧）: a Resume is NOT a compaction — the session duty
	// section must not surface here (A2 red line: 旧对话只在全局压缩后刷新注入).
	c.rebuildHostState(false)
	if !sessionSelfHealActive() || path == "" {
		return
	}
	go func() {
		out := c.SelfHealOpenSession(0)
		if len(out.Actions) > 0 {
			slog.Info("selfheal: open-session repair done", "path", path, "actions", strings.Join(out.Actions, "+"), "backup", out.BackupDir)
		}
	}()
}

// SelfHealOpenOutcome reports what the open-session heal did, for the host to
// surface (desktop notice / repair log panel).
type SelfHealOpenOutcome struct {
	SwitchedHeadFrom string   `json:"switched_head_from,omitempty"`
	SwitchedHeadTo   string   `json:"switched_head_to,omitempty"`
	Dieted           bool     `json:"dieted,omitempty"`
	BackupDir        string   `json:"backup_dir,omitempty"`
	Actions          []string `json:"actions,omitempty"`
	Healthy          bool     `json:"healthy"`
	Detail           string   `json:"detail,omitempty"`
}

// SelfHealOpenSession inspects the open conversation and repairs what the
// five criteria flag, within the live-session action set: promote a strictly
// dominated selected head to the longer, newer chain, and diet an
// over-window projection (strip images, fold old messages). A healthy session
// returns without touching anything.
//
// windowTokens is the destination model's context window; <=0 uses the agent
// default. Call it after the controller is ready (executor bound), off the
// request path.
func (c *Controller) SelfHealOpenSession(windowTokens int) SelfHealOpenOutcome {
	out := SelfHealOpenOutcome{}
	if !sessionSelfHealActive() {
		out.Detail = "selfheal_disabled"
		return out
	}
	if c.executor == nil {
		out.Detail = "no_executor"
		return out
	}
	s := c.executor.Session()
	if s == nil {
		out.Detail = "no_session"
		return out
	}
	path := c.SessionPath()
	if path == "" {
		out.Detail = "no_path"
		return out
	}
	// tl1280: the schema-2 gate and the head_lag promote left with the
	// write-path slow lane; every session is flat now, so the diet criterion
	// below is the only live action.
	//
	// tl1506（用户终裁 20261109）：超窗判据有实账按实账判——活 executor 持有
	// 任务 1183 的实账锚时注入；无实账（冷启动首轮前/锚不可信）判据自动退回
	// 计价口径估算（agent 侧三段选择器，见 healthProjectionCriterionTokens）。
	// tl2015：注入腿细分——守门计价（usage_actual）被拒时回退锚自身的
	// served-request 实价（usage_actual_baseline，重启腿），source 一并注入
	// 供判定日志区分判定腿；两者皆无才落估算段。
	opts := agent.HealthInspectOptions{WindowTokens: windowTokens}
	if actual, source, ok := c.executor.TrustedObservedContextTokensSource(); ok {
		opts.ActualContextTokens = actual
		opts.ActualContextTokensSource = source
	}
	report := agent.InspectSessionHealth(path, opts)
	if report.Healthy {
		out.Healthy = true
		return out
	}

	// 判据 projection_overflow / compact_fail_streak：投影饮食。先备份整
	// 目录（与文件级自愈同一备份形态），再走 CAS 重写。
	if needsDiet(report.Issues) {
		// tl2015 修②：实测值缺失（判定已落在估算段）不得自动触发 Diet——
		// 裁剪是破坏性动作，估算口径在本仓有 60% 高估实锤（20261204 15:29：
		// 估 1,216,484 vs 实际 ~756k），宁可少裁不错裁。降级为 WARN 日志 +
		// 操作者 notice（候人工确认：修复面板手动确认后再裁）。
		if report.TokenSource == agent.HealthTokenSourceProjectionEstimate {
			out.Detail = "diet_blocked_no_trusted_actual"
			out.Healthy = false
			slog.Warn("selfheal: diet blocked — overflow judged by estimate only, no trusted usage actual; left for manual confirmation",
				"path", path,
				"actual_tokens", report.ActualContextTokens,
				"estimate_tokens", report.EstimatedProjectionTokens,
				"criterion_tokens", report.ProjectionTokens,
				"window_tokens", report.WindowTokens,
				"token_source", report.TokenSource,
				"issues", issueCodesOf(report))
			notice := sessionRecoveryNotice(event.NoticeCodeSessionDietEstimateOnly,
				"this conversation looks over the model window by the local estimate only; automatic trimming was skipped, confirm from the repair panel before anything is cut")
			notice.Detail = fmt.Sprintf("estimate_tokens=%d window_tokens=%d issues=%s", report.EstimatedProjectionTokens, report.WindowTokens, issueCodesOf(report))
			c.sink.Emit(notice)
			return out
		}
		// tl1938 补强②：Diet 超窗判定三值（actual/estimate/window）+
		// TokenSource + ratio 阈值可观测性打点。20261202 16:42 现场只有
		// repair done 行而无判定行，无法归因超窗数值来源。tl2015：追加
		// estimate_disqualified（验收③——估算与实测并存且偏差>30% 时估算
		// 禁作裁剪依据，判定腿必须是实账；此处留痕便于复发归因）。
		slog.Warn("selfheal: diet overflow verdict",
			"path", path,
			"actual_tokens", report.ActualContextTokens,
			"estimate_tokens", report.EstimatedProjectionTokens,
			"criterion_tokens", report.ProjectionTokens,
			"window_tokens", report.WindowTokens,
			"token_source", report.TokenSource,
			"ratio_threshold", agent.HealthProjectionOverflowRatio,
			"estimate_disqualified", report.EstimateDisqualifiedForCut,
			"issues", issueCodesOf(report))
		// tl1738: the diet rewrite lands via RewriteAndSaveCompact →
		// Session.Rewrite — a canonical write OUTSIDE the tl1669
		// compaction-await funnel. Landing it while a compaction pass is in
		// flight moves the transcript under the pass's commit CAS
		// (compact_commit.go: transcriptVersion + len + covered-prefix hash)
		// and burns the whole summary: the 20261120 15:52-15:55 scene —
		// pressure pass started 15:52:31, the background resume diet landed
		// 15:52:35, "conversation changed while compression was running"
		// 15:55:09, user_dropped=6, retry blocked for the generation. Defer
		// instead of waiting: the pass's own fold shrinks the projection, so
		// the next resume re-judges the criterion on the post-fold view and
		// the diet usually becomes unnecessary.
		if c.executor.CompactionInFlight() {
			out.Detail = "diet_deferred_compaction_in_flight"
			slog.Info("selfheal: diet deferred — a compaction pass is in flight; the next resume re-judges on the folded view",
				"path", path)
			return out
		}
		s = c.executor.Session()
		if s != nil {
			backupDir, err := agent.BackupSessionFiles(path)
			if err != nil {
				// 协调线 1556 终裁：备份失败是真异常（不是「跳过备份继续修复」
				// 的合法降级）——升 ERROR 并上报 GUI notice，不许静默。事故教训：
				// 新9 静默失败拖 5 小时。
				slog.Error("selfheal: backup before diet failed; refusing to diet without a backup",
					"path", path, "err", err)
				out.Detail = strings.TrimPrefix(out.Detail+"&", "&") + "backup_failed"
				c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionSelfHealed,
					"repair could not back up this conversation's files first, so nothing was changed; check disk space and try again"))
			} else {
				out.BackupDir = backupDir
				// tl1352 C+：预检只判 changed；折叠改在 RewriteAndSaveCompact
				// 的保存锁窗内对落笔时刻的完整转录重算，与前台 checkpoint/
				// autosave 序列化到同一条保存路径（消除「内存已折叠、盘上旧
				// 字节」窗口里的同进程 baseline 竞态 → recovery 副本 fork）。
				// tl1506：预检判据不变（计价口径估算）；实账触发但估算门判
				// 「无需」时在 else 分支留痕，不静默 no-op。
				_, actions, changed := agent.DietSessionMessages(s.Snapshot(), windowTokens)
				if changed {
					if err := s.RewriteAndSaveCompact(path, "selfheal_diet", func(complete []provider.Message) []provider.Message {
						f, acts, ch := agent.DietSessionMessages(complete, windowTokens)
						actions = acts
						if !ch {
							return complete
						}
						return f
					}); err != nil {
						slog.Warn("selfheal: diet rewrite failed", "path", path, "err", err)
						out.Detail = strings.TrimPrefix(out.Detail+"&", "&") + "diet_failed"
					} else {
						out.Dieted = true
						for _, a := range actions {
							if a.Status == "done" {
								out.Actions = append(out.Actions, a.Action)
							}
						}
						// tl1601: same rule as the agent-side overflow diet — the
						// rewrite replaced the canonical the installed fold was
						// fingerprinted against, so the fold can never validate
						// again and the tl1203 stale-serving rebuild cannot make
						// progress over the degenerate coverage. Drop the stale
						// fold (keeps it only if it still matches) and let the
						// fresh rebuild fold the small transcript.
						c.executor.InvalidateProjectionIfStale()
						// tl1653: the rewrite replaced the transcript under the
						// open surface (folded canonical, new revision/digest)
						// with no wire signal — the 20261116 21:24 incident: the
						// effort rebuild's background heal folded 179→35 messages
						// one second after the swap, the frontend kept serving the
						// pre-rewrite resident page, and the next switch-back
						// fetched against the rewritten state and landed blank.
						// The head-switch path already owns this contract
						// (SwitchBranch emits SessionChanged+SessionReset, and the
						// frontend reloads rather than patches); the diet rewrite
						// is the same shape — "the controller replaced the
						// transcript under the same path" — so it announces itself
						// the same way. Pure notification: no rewrite semantics
						// change (tl1644/tl1651 own the diet itself).
						c.sink.Emit(event.Event{Kind: event.SessionChanged, SessionPath: path, SessionReset: true})
					}
				} else if actualSourcedVerdict(report.TokenSource) {
					// tl1506：实账判超窗、计价估算判未超（两口径在估算器残差
					// 带内可能分叉）。不静默 no-op——留痕说明判定来源分叉，
					// 下次打开（无实账段或实账变化）会按当次口径重判。
					// tl2015：usage_actual_baseline（重启腿）同为实账口径，
					// 一样走本留痕分支，不落静默。
					out.Detail = strings.TrimPrefix(out.Detail+"&", "&") + "diet_skipped_estimate_below_line"
					slog.Info("selfheal: actual usage flagged overflow but pricing estimate stays below the diet line; nothing rewritten",
						"path", path, "actual_tokens", report.ProjectionTokens, "window_tokens", windowTokens, "token_source", report.TokenSource)
				}
			}
		}
	}

	if len(out.Actions) > 0 {
		out.Healthy = true
		detail := fmt.Sprintf("actions=%s", strings.Join(out.Actions, "+"))
		if out.BackupDir != "" {
			detail += " backup=" + out.BackupDir
		}
		notice := sessionRecoveryNotice(event.NoticeCodeSessionSelfHealed,
			"this conversation was repaired automatically and is usable again; the previous version is kept and reversible from View versions")
		notice.Detail = detail
		c.sink.Emit(notice)
		agent.WriteSelfHealRepairRecord(path, out.BackupDir, out.Actions, issueCodesOf(report))
	}
	return out
}

func needsDiet(issues []agent.SessionHealthIssue) bool {
	for _, issue := range issues {
		if issue.Code == agent.HealthProjectionOverflow || issue.Code == agent.HealthCompactFailStreak {
			return true
		}
	}
	return false
}

// actualSourcedVerdict reports whether the health verdict was decided by a
// trusted provider measurement (either leg of tl2015: the guarded current-view
// pricing, or the anchor's own served-request price on the restart leg).
func actualSourcedVerdict(tokenSource string) bool {
	return tokenSource == agent.HealthTokenSourceUsageActual || tokenSource == agent.HealthTokenSourceUsageActualBaseline
}

func issueCodesOf(report agent.SessionHealthReport) string {
	codes := make([]string, 0, len(report.Issues))
	for _, issue := range report.Issues {
		codes = append(codes, issue.Code)
	}
	return strings.Join(codes, ",")
}
