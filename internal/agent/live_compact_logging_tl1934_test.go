package agent

// tl1934: tl1899 (experimental_live_compact) 压缩留痕日志增强验收与破坏即红对偶用例。
//
// 用户定调：「不切与切错同级」——每次切割与每次放弃都必须落 Info/Warn 级带归因
// slog（原因码 + 关键读数：候选体积/门槛值/窗口占用），消灭安静放弃与
// slog.Debug 静默吞没；零行为变更。
//
// 结构：
//   1. TestLiveCompactCutInstalledLogsAttribution  — 安装切割路径的结构化归因字段；
//   2. TestLiveCompactDeclinePathsSlogAttribution  — 逐条放弃路径（P0..P17）端到端
//      实测，在 Info 级捕获下断言：未安装 + 恰好 1 条 declined 日志 + reason 码 +
//      级别 + 关键读数字段（任一路径静默或退化为 Debug 即红）；
//   3. TestLiveCompactNoSilentDeclineDualGuard     — 破坏即红对偶守门：
//      (a) AST 扫描 liveCompactTurnSettlement / liveCompactCutLocked：禁止出现
//          slog.Debug、禁止新增无日志早返、禁止返回空 reason 的未安装结果；
//      (b) 原因码覆盖完整性校验：所有可达 liveCompactReason* 均有运行时用例钉住；
//      (c) 静默检测器自检：空缓冲输入必须被判定失败（防断言空转）。

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/ablation"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

type liveCompactFailProvider struct {
	err error
}

func (p *liveCompactFailProvider) Name() string { return "live-compact-fail" }
func (p *liveCompactFailProvider) Stream(_ context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	return nil, p.err
}

// liveCompactLines filters captured slog output to lines containing anchor.
func liveCompactLines(out, anchor string) []string {
	var matched []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, anchor) {
			matched = append(matched, line)
		}
	}
	return matched
}

// verifySingleLiveCompactDecline enforces the tl1934 dual invariant: a declined
// settlement must emit EXACTLY ONE declined slog line at >= LevelInfo carrying
// the expected reason, level, and every required attribution field. Returns an
// error message (empty on pass) so the dual self-test can verify silence fails.
func verifySingleLiveCompactDecline(out, wantLevel, wantReason string, wantFields []string) string {
	lines := liveCompactLines(out, liveCompactLogDeclined)
	if len(lines) == 0 {
		return "SILENT DECLINE (破坏即红): expected 1 declined slog line at >=INFO, got 0"
	}
	if len(lines) != 1 {
		return "expected exactly 1 declined slog line, got multiple:\n" + strings.Join(lines, "\n")
	}
	line := lines[0]
	checks := make([]string, 0, 3+len(wantFields))
	if wantLevel != "" {
		checks = append(checks, "level="+wantLevel)
	}
	checks = append(checks, "reason="+wantReason, "session=")
	checks = append(checks, wantFields...)
	for _, want := range checks {
		if !strings.Contains(line, want) {
			return "declined slog line missing " + want + ":\n" + line
		}
	}
	return ""
}

// liveCompactSessionNoSmallTools builds a session whose cuttable turns carry
// only the caller-supplied tool message (no extra small bash outputs) so
// no_candidates / below_min_tokens / below_economics_floor / below_savings_floor
// can each be isolated without interference.
func liveCompactSessionWithCustomTool(turns, toolTurns int, makeTool func(i int) provider.Message) *Session {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)},
	}
	for i := 0; i < turns; i++ {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: "custom question " + string(rune('a'+i))},
			provider.Message{Role: provider.RoleAssistant, Content: "working"},
		)
		if i < toolTurns {
			msgs = append(msgs, makeTool(i))
		}
	}
	return &Session{Messages: msgs}
}

// TestLiveCompactCutInstalledLogsAttribution pins the success-path slog: every
// installed cut carries structured numeric readouts (cut count, candidates,
// elided tokens, thresholds, source/projection/saved tokens, window ratio,
// boundaries, cumulative totals).
func TestLiveCompactCutInstalledLogsAttribution(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	liveCompactShadowResetForTest()
	defer liveCompactShadowResetForTest()

	sess := liveCompactSession(5, 3)
	a, _ := liveCompactAgent(t, sess)
	buf := captureSlog(t)

	a.liveCompactTurnSettlement(time.Now())

	if a.sess.liveCompactTable.Load() == nil {
		t.Fatal("precondition: expected cut to install")
	}
	out := buf.String()
	if declined := liveCompactLines(out, liveCompactLogDeclined); len(declined) != 0 {
		t.Fatalf("installed cut must not also log declined:\n%s", out)
	}
	installed := liveCompactLines(out, liveCompactLogCutInstalled)
	if len(installed) != 1 {
		t.Fatalf("installed cut log lines = %d, want 1:\n%s", len(installed), out)
	}
	line := installed[0]
	for _, want := range []string{
		"level=INFO",
		"session=",
		"outcome=installed",
		"cut_count=2",
		"candidates=2",
		"elided_tokens=",
		"cut_max_tokens=32000",
		"min_tokens=8192",
		"source_tokens=",
		"projection_tokens=",
		"saved_tokens=",
		"window=1000000",
		"window_ratio=",
		"floor=",
		"tail_boundary=",
		"view_messages=",
		"on_projection=false",
		"cuts_total=1",
		"elided_total=",
		"reason=",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("installed cut slog missing %q:\n%s", want, line)
		}
	}
}

// liveCompactDeclineCase describes one end-to-end skip/abort path assertion.
type liveCompactDeclineCase struct {
	name       string
	reason     string
	level      string
	wantFields []string
	// run triggers the path and returns the agent to verify zero cut install
	// (nil allowed for nil-agent case) plus the pre-call projection version.
	run func(t *testing.T) (a *Agent, beforeProjVer uint64, beforeCuts int)
}

func liveCompactDeclineCases() []liveCompactDeclineCase {
	return []liveCompactDeclineCase{
		{
			name:   "P0_turn_failed",
			reason: liveCompactReasonTurnFailed,
			level:  "INFO",
			wantFields: []string{
				"armed=true",
				"err=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				prov := &liveCompactFailProvider{err: context.Canceled}
				sess := liveCompactSession(5, 3)
				a := New(prov, tool.NewRegistry(), sess, Options{
					ContextWindow: 1_000_000, CompactRatio: 0.8, RecentKeep: 2,
				}, event.Discard)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				if err := a.Run(ctx, "trigger fail"); err == nil {
					t.Fatal("precondition: expected Agent.Run to return an error")
				}
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P1a_no_conversation_nil_agent",
			reason: liveCompactReasonNoConversation,
			level:  "INFO",
			wantFields: []string{
				"agent_nil=true",
				"conversation_nil=true",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				var nilAgent *Agent
				nilAgent.liveCompactTurnSettlement(time.Now())
				return nil, 0, 0
			},
		},
		{
			name:   "P1b_no_conversation_nil_session",
			reason: liveCompactReasonNoConversation,
			level:  "INFO",
			wantFields: []string{
				"agent_nil=false",
				"conversation_nil=true",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				a := &Agent{}
				a.liveCompactTurnSettlement(time.Now())
				return a, 0, 0
			},
		},
		{
			name:   "P2_feature_disabled",
			reason: liveCompactReasonFeatureDisabled,
			level:  "INFO",
			wantFields: []string{
				"switch=experimental_live_compact",
				"armed=false",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, false, false, false)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P3_ablation_disabled",
			reason: liveCompactReasonAblationDisabled,
			level:  "INFO",
			wantFields: []string{
				"ablation=compaction",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				a.ablation = ablation.New(ablation.Compaction)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P4_yield_maintaining",
			reason: liveCompactReasonYieldMaintaining,
			level:  "INFO",
			wantFields: []string{
				"maintaining=2",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				a.maintaining.Store(2)
				defer a.maintaining.Store(0)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P5_official_cooldown",
			reason: liveCompactReasonOfficialCooldown,
			level:  "INFO",
			wantFields: []string{
				"turn_start_ms=",
				"last_compaction_success_ms=",
				"since_turn_start_ms=50",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				turnStart := time.Now()
				a.sess.lastCompactionSuccessAt.Store(turnStart.UnixMilli() + 50)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(turnStart)
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P6_yield_run_lock",
			reason: liveCompactReasonYieldRunLock,
			level:  "INFO",
			wantFields: []string{
				"maintaining=0",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.sess.compactionRunMu.Lock()
				done := make(chan struct{})
				go func() {
					defer close(done)
					a.liveCompactTurnSettlement(time.Now())
				}()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					a.sess.compactionRunMu.Unlock()
					t.Fatal("settlement blocked on compactionRunMu")
				}
				a.sess.compactionRunMu.Unlock()
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:       "P7_no_provider",
			reason:     liveCompactReasonNoProvider,
			level:      "INFO",
			wantFields: []string{"detail=no-provider"},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				a.svc.prov = nil
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P8_no_window",
			reason: liveCompactReasonNoWindow,
			level:  "INFO",
			wantFields: []string{
				"window=0",
				"view_messages=",
				"on_projection=false",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				a.contextWindow = 0
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P9_stop_line",
			reason: liveCompactReasonStopLine,
			level:  "INFO",
			wantFields: []string{
				"source_tokens=",
				"window=50000",
				"stop_line_tokens=45000",
				"window_ratio=",
				"stop_line_ratio=0.9",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				msgs := []provider.Message{
					{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)},
				}
				for i := 0; i < 5; i++ {
					msgs = append(msgs,
						provider.Message{Role: provider.RoleUser, Content: "q" + string(rune('a'+i))},
						provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("w", 20000)},
						provider.Message{Role: provider.RoleTool, Name: "read", ToolCallID: "call-" + string(rune('a'+i)),
							Content: bigToolResult("B")},
					)
				}
				a, _ := liveCompactAgent(t, &Session{Messages: msgs})
				a.contextWindow = 50_000
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P10_empty_window",
			reason: liveCompactReasonEmptyWindow,
			level:  "INFO",
			wantFields: []string{
				"floor=",
				"tail_boundary=",
				"keep_rounds=3",
				"has_summary_floor=false",
				"source_tokens=",
				"window=1000000",
				"window_ratio=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSession(3, 1) // 3 user turns -> tailBoundary == floor
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P11a_no_candidates_no_tools",
			reason: liveCompactReasonNoCandidates,
			level:  "INFO",
			wantFields: []string{
				"tool_scanned=0",
				"skipped_pointer_note=0",
				"skipped_in_table=0",
				"below_min_count=0",
				"min_tokens=8192",
				"source_tokens=",
				"window=1000000",
				"window_ratio=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSessionWithCustomTool(5, 0, nil)
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P11a2_no_candidates_already_pointerized",
			reason: liveCompactReasonNoCandidates,
			level:  "INFO",
			wantFields: []string{
				"tool_scanned=2",
				"skipped_pointer_note=2",
				"below_min_count=0",
				"min_tokens=8192",
				"on_projection=true",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSessionWithCustomTool(5, 2, func(i int) provider.Message {
					return provider.Message{
						Role: provider.RoleTool, Name: "read", ToolCallID: "call-big-" + string(rune('a'+i)),
						Content: bigToolResult("B") + "\n" + tagLine("ONLY"+string(rune('a'+i))),
					}
				})
				a, _ := liveCompactAgent(t, sess)
				// First settlement installs the cut (outside the captured buffer of the 2nd check).
				a.liveCompactTurnSettlement(time.Now())
				if a.sess.liveCompactTable.Load() == nil {
					t.Fatal("precondition: first cut did not install")
				}
				// Re-capture only the 2nd settlement so the test isolates its single declined line.
				return a, a.sess.compactionState.Projection.ProjectionVersion, tableCutCount(a.sess.liveCompactTable.Load())
			},
		},
		{
			name:   "P11a3_no_candidates_already_in_table",
			reason: liveCompactReasonNoCandidates,
			level:  "INFO",
			wantFields: []string{
				"tool_scanned=2",
				"skipped_pointer_note=0",
				"skipped_in_table=2",
				"below_min_count=0",
				"min_tokens=8192",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				contents := []string{
					bigToolResult("C") + "\n" + tagLine("TABa"),
					bigToolResult("D") + "\n" + tagLine("TABb"),
				}
				sess := liveCompactSessionWithCustomTool(5, 2, func(i int) provider.Message {
					return provider.Message{
						Role: provider.RoleTool, Name: "read", ToolCallID: "call-tab-" + string(rune('a'+i)),
						Content: contents[i],
					}
				})
				a, _ := liveCompactAgent(t, sess)
				a.sess.liveCompactTable.Store(&LiveCompactTable{
					CutCount: 1,
					Entries: []LiveCompactEntry{
						{ContentHash: liveCompactContentHash(contents[0]), ElidedTokens: 9000},
						{ContentHash: liveCompactContentHash(contents[1]), ElidedTokens: 9000},
					},
				})
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P11b_below_min_tokens",
			reason: liveCompactReasonBelowMinTokens,
			level:  "INFO",
			wantFields: []string{
				"tool_scanned=2",
				"below_min_count=2",
				"max_tool_tokens=",
				"below_min_total_tokens=",
				"min_tokens=8192",
				"source_tokens=",
				"window=1000000",
				"window_ratio=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				sess := liveCompactSessionWithCustomTool(5, 2, func(i int) provider.Message {
					return provider.Message{
						Role: provider.RoleTool, Name: "bash", ToolCallID: "call-med-" + string(rune('a'+i)),
						Content: strings.Repeat("M", 16000), // ~4000 tokens < 8192
					}
				})
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P13b_shadow_backup_failed_injected",
			reason: liveCompactReasonShadowBackupFailed,
			level:  "WARN",
			wantFields: []string{
				"shadow_broken=false",
				"cut_count=2",
				"candidates=2",
				"cut_tokens=",
				"cut_max_tokens=32000",
				"source_tokens=",
				"window=1000000",
				"err=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				liveCompactShadowResetForTest()
				defer liveCompactShadowResetForTest()
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				prev := liveCompactShadowBackupFn
				liveCompactShadowBackupFn = func(*Agent, []liveCompactCutRecord, []provider.Message, []provider.Message) error {
					return errors.New("injected shadow io error")
				}
				defer func() { liveCompactShadowBackupFn = prev }()
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P13b2_shadow_backup_failed_disk_trip",
			reason: liveCompactReasonShadowBackupFailed,
			level:  "WARN",
			wantFields: []string{
				"shadow_broken=true",
				"cut_count=2",
				"cut_tokens=",
				"source_tokens=",
				"window=1000000",
				"err=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				home := isolateLiveCompactConfigAt(t, true, false, false)
				liveCompactShadowResetForTest()
				defer liveCompactShadowResetForTest()
				sessDir := filepath.Join(home, "projects", "-C-tmp-tl1934", "sessions")
				if err := os.MkdirAll(sessDir, 0o700); err != nil {
					t.Fatalf("mkdir sessions: %v", err)
				}
				blocker := filepath.Join(home, "projects", "-C-tmp-tl1934", "live-compact-shadow")
				if err := os.WriteFile(blocker, []byte("not-a-dir"), 0o600); err != nil {
					t.Fatalf("write blocker: %v", err)
				}
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				a.BindSessionPath(filepath.Join(sessDir, "trip.jsonl"), false)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				if !liveCompactShadowBroken.Load() {
					t.Fatal("precondition: expected disk failure to trip shadow circuit breaker")
				}
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P13a_shadow_circuit_broken",
			reason: liveCompactReasonShadowCircuitBroken,
			level:  "INFO",
			wantFields: []string{
				"shadow_broken=true",
				"cut_count=2",
				"cut_tokens=",
				"source_tokens=",
				"window=1000000",
				"err=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				liveCompactShadowResetForTest()
				defer liveCompactShadowResetForTest()
				liveCompactShadowBroken.Store(true)
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P14_pinned_rebase_failed",
			reason: liveCompactReasonPinnedRebaseFailed,
			level:  "WARN",
			wantFields: []string{
				"cut_count=2",
				"cut_tokens=",
				"source_tokens=",
				"window=1000000",
				"err=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				liveCompactShadowResetForTest()
				defer liveCompactShadowResetForTest()
				sess := liveCompactSession(5, 3)
				// Inject a damaged host-origin pinned_context_revision so
				// rebasePinnedContextProjection returns a real revision-chain error.
				damaged := HostGeneratedUserMessage("<pinned_context_revision>damaged</pinned_context_revision>")
				sess.Messages = append([]provider.Message{sess.Messages[0], damaged}, sess.Messages[1:]...)
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P15_below_economics_floor",
			reason: liveCompactReasonBelowEconomicsFloor,
			level:  "INFO",
			wantFields: []string{
				"source_tokens=",
				"projection_tokens=",
				"net_savings=",
				"cut_count=1",
				"cut_tokens=",
				"pinned_checkpoint=false",
				"window=1000000",
				"err=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				liveCompactShadowResetForTest()
				defer liveCompactShadowResetForTest()
				// 5 image URLs (5*2048 = 10240 >= 8192) + tiny text Content:
				// pointerizing Content leaves Images intact and grows Content from
				// 2 bytes to ~185 bytes -> projTokens >= sourceTokens -> rejected
				// by acceptCheckpointCandidate.
				sess := liveCompactSessionWithCustomTool(5, 1, func(i int) provider.Message {
					return provider.Message{
						Role: provider.RoleTool, Name: "read", ToolCallID: "call-img-econ",
						Content: "ok",
						Images: []string{
							"https://example.com/1.png",
							"https://example.com/2.png",
							"https://example.com/3.png",
							"https://example.com/4.png",
							"https://example.com/5.png",
						},
					}
				})
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P16_below_savings_floor",
			reason: liveCompactReasonBelowSavingsFloor,
			level:  "INFO",
			wantFields: []string{
				"source_tokens=",
				"projection_tokens=",
				"net_savings=",
				"min_fold_tokens=400",
				"cut_count=1",
				"cut_tokens=",
				"window=1000000",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				liveCompactShadowResetForTest()
				defer liveCompactShadowResetForTest()
				// 4 image URLs (4*2048 = 8192) + 1000-byte text (~250 tokens):
				// candidate passes 8192 threshold, shrinks by ~200 tokens (passes
				// acceptCheckpointCandidate), but net_savings < minFoldTokens (400).
				sess := liveCompactSessionWithCustomTool(5, 1, func(i int) provider.Message {
					return provider.Message{
						Role: provider.RoleTool, Name: "read", ToolCallID: "call-img-save",
						Content: strings.Repeat("x", 1000),
						Images: []string{
							"https://example.com/1.png",
							"https://example.com/2.png",
							"https://example.com/3.png",
							"https://example.com/4.png",
						},
					}
				})
				a, _ := liveCompactAgent(t, sess)
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
		{
			name:   "P17_checkpoint_race",
			reason: liveCompactReasonCheckpointRace,
			level:  "WARN",
			wantFields: []string{
				"stale_context=true",
				"cut_count=2",
				"cut_tokens=",
				"source_tokens=",
				"projection_tokens=",
				"net_savings=",
				"window=1000000",
				"err=",
			},
			run: func(t *testing.T) (*Agent, uint64, int) {
				isolateLiveCompactConfig(t, true, false, false)
				liveCompactShadowResetForTest()
				defer liveCompactShadowResetForTest()
				sess := liveCompactSession(5, 3)
				a, _ := liveCompactAgent(t, sess)
				prev := liveCompactShadowBackupFn
				liveCompactShadowBackupFn = func(ag *Agent, _ []liveCompactCutRecord, _ []provider.Message, _ []provider.Message) error {
					// Simulate concurrent transcript mutation before CAS commit.
					ag.sess.conversation.Add(provider.Message{Role: provider.RoleUser, Content: "concurrent append"})
					return nil
				}
				defer func() { liveCompactShadowBackupFn = prev }()
				beforeVer := a.sess.compactionState.Projection.ProjectionVersion
				beforeCuts := tableCutCount(a.sess.liveCompactTable.Load())
				a.liveCompactTurnSettlement(time.Now())
				return a, beforeVer, beforeCuts
			},
		},
	}
}

// TestLiveCompactDeclinePathsSlogAttribution executes every reachable skip/abort
// path end-to-end under LevelInfo capture and asserts zero silent declines.
func TestLiveCompactDeclinePathsSlogAttribution(t *testing.T) {
	for _, tc := range liveCompactDeclineCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			var buf *syncBuffer
			var a *Agent
			var beforeVer uint64
			var beforeCuts int

			if tc.name == "P11a2_no_candidates_already_pointerized" {
				// First settlement runs outside the capture buffer; 2nd settlement
				// is what this subtest captures and asserts.
				a, beforeVer, beforeCuts = tc.run(t)
				buf = captureSlog(t)
				a.liveCompactTurnSettlement(time.Now())
			} else {
				buf = captureSlog(t)
				a, beforeVer, beforeCuts = tc.run(t)
			}

			if a != nil {
				if gotVer := a.sess.compactionState.Projection.ProjectionVersion; gotVer != beforeVer {
					t.Fatalf("declined path mutated projection version: %d -> %d", beforeVer, gotVer)
				}
				if tc.reason != liveCompactReasonCheckpointRace {
					// Note: checkpoint_race intentionally stores newTable before CAS commit
					// (unchanged tl1899 contract); every other decline leaves table untouched.
					if gotCuts := tableCutCount(a.sess.liveCompactTable.Load()); gotCuts != beforeCuts {
						t.Fatalf("declined path mutated pointer table cut_count: %d -> %d", beforeCuts, gotCuts)
					}
				}
			}
			out := buf.String()
			if installed := liveCompactLines(out, liveCompactLogCutInstalled); len(installed) != 0 {
				t.Fatalf("declined path must not log cut installed:\n%s", out)
			}
			if msg := verifySingleLiveCompactDecline(out, tc.level, tc.reason, tc.wantFields); msg != "" {
				t.Fatalf("%s\nfull slog:\n%s", msg, out)
			}
		})
	}
}

// TestLiveCompactNoSilentDeclineDualGuard is the break-and-fail (破坏即红) dual
// test for tl1934:
//  1. Silence detector self-test: empty slog output must fail verification.
//  2. AST guard on live_compact.go:
//     - ZERO slog.Debug calls inside liveCompactTurnSettlement or liveCompactCutLocked
//     (demoting any decline back to Debug turns RED immediately).
//     - EVERY early return inside liveCompactTurnSettlement must be immediately
//     preceded by a live-compact log call (adding a silent return turns RED).
//     - EVERY return inside liveCompactCutLocked must return a liveCompactOutcome
//     with either installed: true or a non-empty reason (returning an unattributed
//     outcome turns RED).
//  3. Coverage completeness guard: every liveCompactReason* constant defined in
//     live_compact.go (except the algebraically unreachable defensive guard
//     liveCompactReasonEmptyCut) must be exercised by liveCompactDeclineCases().
func TestLiveCompactNoSilentDeclineDualGuard(t *testing.T) {
	// 1. Self-test: silence MUST fail the verifier (prevents vacuous pass).
	if msg := verifySingleLiveCompactDecline("", "INFO", liveCompactReasonNoCandidates, nil); msg == "" {
		t.Fatal("dual-guard self-test failed: empty slog output was not rejected as silent decline")
	}
	if msg := verifySingleLiveCompactDecline("level=DEBUG msg=\"agent: live compact declined\" reason=no_candidates session=s", "INFO", liveCompactReasonNoCandidates, nil); msg == "" {
		t.Fatal("dual-guard self-test failed: DEBUG-level line was not rejected when INFO is required")
	}

	// 2. AST inspection of live_compact.go.
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "live_compact.go", nil, 0)
	if err != nil {
		t.Fatalf("parse live_compact.go: %v", err)
	}

	definedReasons := map[string]string{}
	var settlementFn, cutLockedFn *ast.FuncDecl
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.CONST {
				continue
			}
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if !strings.HasPrefix(name.Name, "liveCompactReason") || i >= len(vs.Values) {
						continue
					}
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						definedReasons[name.Name] = strings.Trim(lit.Value, `"`)
					}
				}
			}
		case *ast.FuncDecl:
			switch d.Name.Name {
			case "liveCompactTurnSettlement":
				settlementFn = d
			case "liveCompactCutLocked":
				cutLockedFn = d
			}
		}
	}
	if settlementFn == nil || cutLockedFn == nil {
		t.Fatalf("failed to locate liveCompactTurnSettlement (%v) or liveCompactCutLocked (%v)", settlementFn != nil, cutLockedFn != nil)
	}

	// 2a. Forbid slog.Debug in both settlement and planner functions.
	for _, fn := range []*ast.FuncDecl{settlementFn, cutLockedFn} {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if ok && pkg.Name == "slog" && sel.Sel.Name == "Debug" {
				t.Errorf("破坏即红: slog.Debug found in %s at %s — declines must not be hidden at Debug level",
					fn.Name.Name, fset.Position(call.Pos()))
			}
			return true
		})
	}

	// 2b. Every return in liveCompactTurnSettlement must have a log call right before it.
	checkBlockReturnsLogged := func(stmts []ast.Stmt) {
		for idx, st := range stmts {
			if _, isRet := st.(*ast.ReturnStmt); !isRet {
				continue
			}
			if idx == 0 || !stmtLogsLiveCompact(stmts[idx-1]) {
				t.Errorf("破坏即红: silent return in liveCompactTurnSettlement at %s (must emit slog before returning)",
					fset.Position(st.Pos()))
			}
		}
	}
	ast.Inspect(settlementFn.Body, func(n ast.Node) bool {
		if blk, ok := n.(*ast.BlockStmt); ok {
			checkBlockReturnsLogged(blk.List)
		}
		return true
	})

	// 2c. Every return in liveCompactCutLocked must carry installed: true or a non-empty reason.
	ast.Inspect(cutLockedFn.Body, func(n ast.Node) bool {
		ret, ok := n.(*ast.ReturnStmt)
		if !ok {
			return true
		}
		if len(ret.Results) != 1 {
			t.Errorf("破坏即红: liveCompactCutLocked return at %s has %d results, want 1 liveCompactOutcome",
				fset.Position(ret.Pos()), len(ret.Results))
			return true
		}
		lit, ok := ret.Results[0].(*ast.CompositeLit)
		if !ok {
			t.Errorf("破坏即红: liveCompactCutLocked return at %s must be an explicit liveCompactOutcome literal",
				fset.Position(ret.Pos()))
			return true
		}
		hasInstalledTrue := false
		hasReason := false
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "installed":
				if id, ok := kv.Value.(*ast.Ident); ok && id.Name == "true" {
					hasInstalledTrue = true
				}
			case "reason":
				if bl, ok := kv.Value.(*ast.BasicLit); ok && strings.Trim(bl.Value, `"`) == "" {
					continue
				}
				hasReason = true
			}
		}
		if !hasInstalledTrue && !hasReason {
			t.Errorf("破坏即红: liveCompactCutLocked decline return at %s has neither installed:true nor a non-empty reason",
				fset.Position(ret.Pos()))
		}
		return true
	})

	// 3. Reason-code exhaustiveness: every defined liveCompactReason* must be
	// pinned by a runtime test case (except the algebraically unreachable
	// defensive empty_cut guard after len(cands)>0).
	testedReasons := map[string]bool{}
	for _, tc := range liveCompactDeclineCases() {
		testedReasons[tc.reason] = true
	}
	unreachableDefensive := map[string]bool{
		liveCompactReasonEmptyCut: true,
	}
	for constName, code := range definedReasons {
		if unreachableDefensive[code] {
			continue
		}
		if !testedReasons[code] {
			t.Errorf("破坏即红: reason constant %s (%q) has no runtime test case in liveCompactDeclineCases()", constName, code)
		}
	}
}

func stmtLogsLiveCompact(st ast.Stmt) bool {
	exprStmt, ok := st.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := exprStmt.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if sel.Sel.Name == "logLiveCompactDeclined" {
		return true
	}
	if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "slog" {
		switch sel.Sel.Name {
		case "Info", "Warn", "Error", "Log":
			return true
		}
	}
	return false
}
