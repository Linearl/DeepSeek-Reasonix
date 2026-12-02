package control

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl1940 验收矩阵：emitGoalNotice 通知链路补 slog 打点（纯日志零行为变更）。
// 此前链路是纯 Emit——前端漏接通知（tl1921③ 家族）时后端侧无线索可查。
// 每个调用点现在与 Emit 并排落一行带归因（code+cause+status）的 slog：
//
//	路径                              code                          cause                 status        级别
//	── stopGoal（宿主停）             goal_stopped                  停因(durability等)     停后 status   Warn
//	── noticeGoalAdvance（FSM 决策）  goalNoticeCodeFor(status,…)   res.cause             停后 status   映射 notice 级别
//	── noticeGoalCleared             goal_cleared                  cleared               stopped       Info
//	── noticeGoalAutoContinueHalted  goal_auto_continue_halted     turn_error            running       Warn
//	── disarmGoalForIncomingMessage  goal_disarmed                 user_message          当前 status   Info
//	── CreateGoalByModel             goal_created                  model_created         running       Info
//	── PauseGoal                     goal_paused                   manual                blocked       Info
//	── noticeStopReviewContinued     stop_review_continued         stop_review           当前 status   Info
//	── noticeStopReviewCapped        stop_review_capped            stop_review           当前 status   Warn
//
// 双护（tl1934 同款形态）：本文件的运行时矩阵逐路径断言 slog 落出且带归因；
// AST 守门（TestGoalNoticeEmitSitesAllLogASTGuard）让任何无日志的
// emitGoalNotice 调用点（新增路径 / 删既有日志行）直接红。破坏即红对偶 =
// TestGoalNoticeSilentSiteIsRed。非目标：不改通知 wire 契约、无决策读这些行。

// goalNoticeSlogCapture captures slog records through the package-default
// logger for the duration of one test.
type goalNoticeSlogCapture struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *goalNoticeSlogCapture) Enabled(context.Context, slog.Level) bool { return true }

func (h *goalNoticeSlogCapture) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r)
	return nil
}

func (h *goalNoticeSlogCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *goalNoticeSlogCapture) WithGroup(string) slog.Handler      { return h }

func (h *goalNoticeSlogCapture) find(msg, code string) (slog.Record, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.records {
		if r.Message != msg {
			continue
		}
		if got := h.attr(r, "code"); got == code {
			return r, true
		}
	}
	return slog.Record{}, false
}

func (h *goalNoticeSlogCapture) attr(r slog.Record, key string) string {
	var got string
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			got = a.Value.String()
			return false
		}
		return true
	})
	return got
}

func installGoalNoticeSlogCapture(t *testing.T) *goalNoticeSlogCapture {
	t.Helper()
	h := &goalNoticeSlogCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return h
}

// goalNoticeLogController builds a controller with a real temp session path so
// the logged session attribution is verifiable, plus a running goal via the
// human channel (setGoal=false leaves the placeholder free for create_goal).
func goalNoticeLogController(t *testing.T, setGoal bool) *Controller {
	t.Helper()
	dir := t.TempDir()
	ag := agent.New(nil, nil, agent.NewSession(""), agent.Options{}, event.Discard)
	c := New(Options{
		Executor:    ag,
		Sink:        event.Discard,
		SessionDir:  dir,
		SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	if setGoal {
		c.SetGoal("ship the release")
	}
	return c
}

// TestGoalNoticeEmitPathsAllLog drives every emitGoalNotice path and asserts
// the attributed slog line landed with code+cause+status. A path that emits
// its notice but stays log-silent fails here (破坏即红的运行时半区).
func TestGoalNoticeEmitPathsAllLog(t *testing.T) {
	cases := []struct {
		name      string
		wantMsg   string
		wantCode  string
		wantCause string
		wantLevel slog.Level
		// mkController overrides the default goalNoticeLogController(true) for
		// paths that need a different goal state (create refuses an occupied
		// placeholder).
		mkController func(t *testing.T) *Controller
		drive        func(c *Controller)
	}{
		{
			name:      "host stop (durability)",
			wantMsg:   goalNoticeLogMessage,
			wantCode:  event.NoticeCodeGoalStopped,
			wantCause: goalCauseDurability,
			wantLevel: slog.LevelWarn,
			drive:     func(c *Controller) { c.stopGoal(GoalStatusStopped, goalCauseDurability, "checkpoint conflict") },
		},
		{
			name:      "fsm advance (report blocked)",
			wantMsg:   goalNoticeLogMessage,
			wantCode:  event.NoticeCodeGoalStopped, // running + no stopCause → the goal_stopped default
			wantCause: goalCauseReportBlocked,
			wantLevel: slog.LevelWarn,
			drive: func(c *Controller) {
				c.noticeGoalAdvance(goalAdvanceResult{notice: "goal blocked: needs credentials", cause: goalCauseReportBlocked})
			},
		},
		{
			name:      "cleared",
			wantMsg:   goalNoticeLogMessage,
			wantCode:  event.NoticeCodeGoalCleared,
			wantCause: goalCauseCleared,
			wantLevel: slog.LevelInfo,
			drive:     func(c *Controller) { c.SetGoal("") },
		},
		{
			name:      "paused",
			wantMsg:   goalNoticeLogMessage,
			wantCode:  event.NoticeCodeGoalPaused,
			wantCause: stopCauseManual,
			wantLevel: slog.LevelInfo,
			drive:     func(c *Controller) { c.PauseGoal() },
		},
		{
			name:      "disarmed by user message",
			wantMsg:   goalNoticeLogMessage,
			wantCode:  event.NoticeCodeGoalDisarmed,
			wantCause: "user_message",
			wantLevel: slog.LevelInfo,
			drive: func(c *Controller) {
				// The first message after /goal set is the stint's input (grant),
				// so the second call is the one that disarms and emits.
				c.disarmGoalForIncomingMessage("composer")
				c.disarmGoalForIncomingMessage("composer")
			},
		},
		{
			name:      "created by model",
			wantMsg:   goalNoticeLogMessage,
			wantCode:  event.NoticeCodeGoalCreated,
			wantCause: "model_created",
			wantLevel: slog.LevelInfo,
			mkController: func(t *testing.T) *Controller {
				t.Helper()
				// 占位锁（迁移裁决⑤）：create_goal 只落在无活动 goal 的会话上。
				return goalNoticeLogController(t, false)
			},
			drive: func(c *Controller) {
				if _, err := c.CreateGoalByModel("ship the redesign", "Ship the redesign"); err != nil {
					t.Fatalf("create_goal refused: %v", err)
				}
			},
		},
		{
			name:      "auto-continue halted",
			wantMsg:   goalNoticeLogMessage,
			wantCode:  event.NoticeCodeGoalAutoContinueHalted,
			wantCause: "turn_error",
			wantLevel: slog.LevelWarn,
			drive: func(c *Controller) {
				scope, _, _ := c.goals.deliveryScope()
				recorder := c.goals.newTurnRecorder(scope, c.goals.continuationToken())
				newTurnOrchestrator(c).noticeGoalAutoContinueHalted(recorder, errors.New("boom"))
			},
		},
		{
			name:      "stop review continued",
			wantMsg:   stopReviewLogMessage,
			wantCode:  event.NoticeCodeStopReviewContinued,
			wantCause: "stop_review",
			wantLevel: slog.LevelInfo,
			drive: func(c *Controller) {
				c.noticeStopReviewContinued([]stopReviewRule{stopReviewRuleTodosPending}, 1, DefaultStopReviewMaxContinuations)
			},
		},
		{
			name:      "stop review capped",
			wantMsg:   stopReviewLogMessage,
			wantCode:  event.NoticeCodeStopReviewCapped,
			wantCause: "stop_review",
			wantLevel: slog.LevelWarn,
			drive: func(c *Controller) {
				c.noticeStopReviewCapped([]stopReviewRule{stopReviewRuleTodosPending}, stopReviewFacts{}, DefaultStopReviewMaxContinuations)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := installGoalNoticeSlogCapture(t)
			var c *Controller
			if tc.mkController != nil {
				c = tc.mkController(t)
			} else {
				c = goalNoticeLogController(t, true)
			}
			tc.drive(c)
			r, ok := h.find(tc.wantMsg, tc.wantCode)
			if !ok {
				t.Fatalf("no attributed slog line for code %q (msg %q): the emit path went log-silent", tc.wantCode, tc.wantMsg)
			}
			if r.Level != tc.wantLevel {
				t.Fatalf("slog level = %v, want %v", r.Level, tc.wantLevel)
			}
			if got := h.attr(r, "cause"); got != tc.wantCause {
				t.Fatalf("slog cause = %q, want %q", got, tc.wantCause)
			}
			if got := h.attr(r, "status"); got == "" {
				t.Fatal("slog line carries no status attribution")
			}
			if got := h.attr(r, "session"); got == "" {
				t.Fatal("slog line carries no session ref")
			}
		})
	}
}

// goalNoticeEmitOffenders scans one parsed file: every function that calls
// emitGoalNotice must also write a slog line (via traceGoalNotice or a direct
// slog call). Returns the emit-site function count, offender descriptions, and
// whether the traceGoalNotice helper itself still logs.
func goalNoticeEmitOffenders(fset *token.FileSet, f *ast.File) (sites int, offenders []string, helperHasSlog bool) {
	ast.Inspect(f, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			return true
		}
		if fn.Name.Name == "traceGoalNotice" {
			helperHasSlog = funcHasSlogCall(fn.Body)
			return true
		}
		if countEmitGoalNoticeCalls(fn.Body) == 0 {
			return true
		}
		sites++
		if !funcHasSlogCall(fn.Body) {
			offenders = append(offenders, fset.Position(fn.Pos()).String()+" "+fn.Name.Name+" emits goal notice(s) without a slog line")
		}
		return true
	})
	return sites, offenders, helperHasSlog
}

func countEmitGoalNoticeCalls(n ast.Node) int {
	count := 0
	ast.Inspect(n, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "emitGoalNotice" {
			count++
		}
		return true
	})
	return count
}

func funcHasSlogCall(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(node ast.Node) bool {
		if found {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if sel.Sel.Name == "traceGoalNotice" {
				found = true
				return false
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "slog" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// TestGoalNoticeEmitSitesAllLogASTGuard is the static half of the guard: scan
// the package's non-test sources and fail on any emitGoalNotice call site
// whose enclosing function writes no slog line, and on a gutted helper. The
// >=9 floor keeps the scan honest — a broken glob must not read as green.
func TestGoalNoticeEmitSitesAllLogASTGuard(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var offenders []string
	sites := 0
	helperHasSlog := false
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		s, off, helper := goalNoticeEmitOffenders(fset, f)
		sites += s
		offenders = append(offenders, off...)
		if helper {
			helperHasSlog = true
		}
	}
	if sites < 9 {
		t.Fatalf("guard inspected only %d emitGoalNotice call sites; the scan is broken", sites)
	}
	if !helperHasSlog {
		t.Fatal("traceGoalNotice helper no longer writes a slog line; every goal notice path would be log-silent")
	}
	if len(offenders) > 0 {
		t.Fatalf("emitGoalNotice call sites without an attributed slog line:\n%s", strings.Join(offenders, "\n"))
	}
}

// TestGoalNoticeSilentSiteIsRed is the 破坏即红对偶: a synthetic emitGoalNotice
// call site with no slog line is caught by the same scan the real guard runs,
// and the logged shape passes clean.
func TestGoalNoticeSilentSiteIsRed(t *testing.T) {
	fset := token.NewFileSet()
	silent := "package control\n\n" +
		"import \"reasonix/internal/event\"\n\n" +
		"func (c *Controller) brokenGoalNoticePathTL1940() {\n" +
		"\tc.emitGoalNotice(event.NoticeCodeGoalStopped, event.LevelWarn, \"t\", \"cause=x\")\n" +
		"}\n"
	f, err := parser.ParseFile(fset, "silent.go", silent, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, offenders, _ := goalNoticeEmitOffenders(fset, f)
	if len(offenders) != 1 {
		t.Fatalf("silent emit site not caught: offenders = %v", offenders)
	}

	logged := "package control\n\n" +
		"import (\n\t\"log/slog\"\n\n\t\"reasonix/internal/event\"\n)\n\n" +
		"func (c *Controller) loggedGoalNoticePathTL1940() {\n" +
		"\tc.emitGoalNotice(event.NoticeCodeGoalStopped, event.LevelWarn, \"t\", \"cause=x\")\n" +
		"\tc.traceGoalNotice(slog.LevelWarn, event.NoticeCodeGoalStopped, \"x\", \"stopped\")\n" +
		"}\n"
	f2, err := parser.ParseFile(fset, "logged.go", logged, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, offenders2, _ := goalNoticeEmitOffenders(fset, f2)
	if len(offenders2) != 0 {
		t.Fatalf("logged emit site flagged: %v", offenders2)
	}
}

// TestGoalNoticeEmitContractUnchanged pins the zero-behavior claim: emitGoalNotice
// still emits exactly one Notice with the given fields and nothing else — the
// slog line lives beside it, not inside the wire event.
func TestGoalNoticeEmitContractUnchanged(t *testing.T) {
	var got []event.Event
	ag := agent.New(nil, nil, agent.NewSession(""), agent.Options{}, event.Discard)
	c := New(Options{Executor: ag, Sink: event.FuncSink(func(e event.Event) { got = append(got, e) })})
	c.emitGoalNotice(event.NoticeCodeGoalPaused, event.LevelWarn, "paused", "cause=manual status=blocked")
	if len(got) != 1 {
		t.Fatalf("emitted %d events, want exactly 1 notice", len(got))
	}
	e := got[0]
	if e.Kind != event.Notice || e.Code != event.NoticeCodeGoalPaused ||
		e.Level != event.LevelWarn || e.Text != "paused" || e.Detail != "cause=manual status=blocked" {
		t.Fatalf("notice wire contract changed: %+v", e)
	}
}
