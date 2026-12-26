package serve

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/provider"
)

// tl2514 显式历史读取的目标校验（普通项目 serve 侧，GC 直连与网关代理同一入口）：
//
//   a) 显式 ?session= 命中未开 会话（无 lease、无 mirror、纯转录文件）→ 200 读到
//      该会话内容，前台控制器状态零扰动（读历史不 resume、不切前台）。
//   b) 显式 ?session= 未命中（不存在）→ definite failure 404，绝不退前台。
//   c) 显式 ?session= 跨项目路径（另一项目会话目录，同名文件）→ 404 越界拒绝，
//      不返回别人的内容。
//   d) 无 ?session= 保持前台契约（回归保护，修前修后都绿）。
//   e) A/B 游标交错：B 用 A 的游标 → reset:true 明确重置；交错后 A 的游标仍有效
//      （两客户端交错读不互改目标）。
//
// 修前 a–c 全红（显式未命中静默落前台 b），修后全绿；d 修前修后绿。

// newHistoryTargetFixtureTL2514 builds a serve whose foreground session is
// b-foreground (in-memory "foreground-B-turn"), plus two transcript files:
// an unopened a.jsonl in the SAME session dir, and a same-named a.jsonl in a
// DIFFERENT directory (the cross-project lookalike).
func newHistoryTargetFixtureTL2514(t *testing.T) (*httptest.Server, string, string, string) {
	t.Helper()
	dir := t.TempDir()   // 本项目 session dir（前台控制器绑定此处）
	other := t.TempDir() // 另一项目的 session dir（跨项目同名反例）

	foreground := filepath.Join(dir, "b-foreground.jsonl")
	saveServeTestSession(t, foreground)

	unopened := filepath.Join(dir, "a-unopened.jsonl")
	writeTranscriptFileTL2514(t, unopened, "A-unopened-turn")
	lookalike := filepath.Join(other, "a-unopened.jsonl")
	writeTranscriptFileTL2514(t, lookalike, "OTHER-project-turn")

	bc := NewBroadcaster()
	sess := agent.NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "foreground-B-turn"})
	exec := agent.New(nil, nil, sess, agent.Options{}, bc)
	ctrl := control.New(control.Options{Executor: exec, Sink: bc, SessionDir: dir, SessionPath: foreground})
	server := New(ctrl, bc, config.ServeConfig{})
	srv := httptest.NewServer(server.Handler())
	t.Cleanup(srv.Close)
	return srv, dir, unopened, lookalike
}

// writeTranscriptFileTL2514 persists a one-turn transcript with distinctive
// content (no lease, no mirror — the "session nobody holds" shape).
func writeTranscriptFileTL2514(t *testing.T, path, content string) {
	t.Helper()
	s := agent.NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleUser, Content: content})
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
}

func getHistoryTL2514(t *testing.T, srv *httptest.Server, query string) (int, string, string) {
	t.Helper()
	resp, err := http.Get(srv.URL + "/history" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw), resp.Header.Get("X-History-Cursor")
}

// TestHistoryExplicitUnopenedSessionReadsItsOwnFileTL2514 (验收1 破坏即红):
// reading an unopened session A must answer A's transcript from the file and
// leave the foreground controller untouched — no resume, no foreground swap.
func TestHistoryExplicitUnopenedSessionReadsItsOwnFileTL2514(t *testing.T) {
	srv, _, unopened, _ := newHistoryTargetFixtureTL2514(t)

	status, body, _ := getHistoryTL2514(t, srv, "?session="+filepath.ToSlash(unopened))
	if status != http.StatusOK {
		t.Fatalf("history of unopened session = %d, want 200 (body %.200s)", status, body)
	}
	if !strings.Contains(body, "A-unopened-turn") {
		t.Fatalf("history payload missing the unopened session's own turn: %.400s", body)
	}
	if strings.Contains(body, "foreground-B-turn") {
		t.Fatalf("explicit session read fell back to the foreground: %.400s", body)
	}
}

// TestHistoryExplicitMissNeverFallsBackToForegroundTL2514 (核心红线): an
// explicit selector that resolves to nothing is a definite 404 — it must
// never degrade into the foreground transcript.
func TestHistoryExplicitMissNeverFallsBackToForegroundTL2514(t *testing.T) {
	srv, dir, _, _ := newHistoryTargetFixtureTL2514(t)

	missing := filepath.Join(dir, "no-such-session.jsonl")
	status, body, _ := getHistoryTL2514(t, srv, "?session="+filepath.ToSlash(missing))
	if status != http.StatusNotFound {
		t.Fatalf("history of missing session = %d, want 404 (body %.200s)", status, body)
	}
	if strings.Contains(body, "foreground-B-turn") {
		t.Fatalf("missed explicit read leaked the foreground transcript: %.400s", body)
	}
}

// TestHistoryExplicitBareNameReadsOwnProjectOnlyTL2514 (wire 约定对称): the
// bare session name — the project-unique reference a /sessions row carries —
// resolves inside THIS project's session dir only.
func TestHistoryExplicitBareNameReadsOwnProjectOnlyTL2514(t *testing.T) {
	srv, _, unopened, _ := newHistoryTargetFixtureTL2514(t)

	name := "a-unopened"
	status, body, _ := getHistoryTL2514(t, srv, "?session="+name)
	if status != http.StatusOK || !strings.Contains(body, "A-unopened-turn") {
		t.Fatalf("bare-name history = %d (%.200s), want 200 with its own turn", status, body)
	}
	_ = unopened

	// 裸名未命中 → 404（不退前台、不做全局搜索）。
	status, body, _ = getHistoryTL2514(t, srv, "?session=no-such-bare-name")
	if status != http.StatusNotFound || strings.Contains(body, "foreground-B-turn") {
		t.Fatalf("bare-name miss = %d (%.200s), want 404 without foreground leak", status, body)
	}
}

// TestHistoryExplicitCrossProjectPathRejectedTL2514 (验收1 跨项目): a path in
// another project's session dir — even with the same file name — is a 404,
// never anyone else's content.
func TestHistoryExplicitCrossProjectPathRejectedTL2514(t *testing.T) {
	srv, _, _, lookalike := newHistoryTargetFixtureTL2514(t)

	status, body, _ := getHistoryTL2514(t, srv, "?session="+filepath.ToSlash(lookalike))
	if status != http.StatusNotFound {
		t.Fatalf("cross-project session read = %d, want 404 (body %.200s)", status, body)
	}
	if strings.Contains(body, "OTHER-project-turn") || strings.Contains(body, "foreground-B-turn") {
		t.Fatalf("cross-project read returned someone's content: %.400s", body)
	}
}

// TestHistoryForegroundContractUnchangedTL2514 (回归保护): no ?session= keeps
// the foreground transcript (green before and after the change).
func TestHistoryForegroundContractUnchangedTL2514(t *testing.T) {
	srv, _, _, _ := newHistoryTargetFixtureTL2514(t)

	status, body, _ := getHistoryTL2514(t, srv, "")
	if status != http.StatusOK || !strings.Contains(body, "foreground-B-turn") {
		t.Fatalf("selector-less history = %d (%.200s), want 200 foreground", status, body)
	}
}

// TestHistoryCursorInterleaveAcrossSessionsTL2514 (验收2): client one reads A,
// client two hands A's cursor to B — B must answer the explicit reset:true
// full payload (明确重置), and afterwards A's cursor still earns a delta
// (两客户端交错读不互改目标).
func TestHistoryCursorInterleaveAcrossSessionsTL2514(t *testing.T) {
	srv, _, unopened, _ := newHistoryTargetFixtureTL2514(t)
	foregroundPath := filepath.Join(filepath.Dir(unopened), "b-foreground.jsonl")

	// 1) client one reads A in full and keeps A's cursor.
	_, bodyA, cursorA := getHistoryTL2514(t, srv, "?session="+filepath.ToSlash(unopened))
	if cursorA == "" {
		t.Fatalf("history response carried no cursor (body %.200s)", bodyA)
	}
	parts := strings.Split(cursorA, ":") // v1:<count>:<digest>
	if len(parts) != 3 {
		t.Fatalf("cursor %q malformed", cursorA)
	}

	// 2) client two uses A's cursor against B.
	status, bodyB, _ := getHistoryTL2514(t, srv,
		"?session="+filepath.ToSlash(foregroundPath)+"&since="+parts[1]+"&prefix="+parts[2])
	if status != http.StatusOK {
		t.Fatalf("cross-session delta = %d (body %.200s)", status, bodyB)
	}
	if !strings.Contains(bodyB, `"reset":true`) {
		t.Fatalf("cross-session cursor use must reset explicitly, got: %.400s", bodyB)
	}
	// Explicit ?session= reads the file-backed transcript of THAT path; the
	// b-foreground file persists "hi" (its in-memory newer turns are the
	// selector-less foreground contract, not the explicit read view).
	if !strings.Contains(bodyB, `"hi"`) || strings.Contains(bodyB, "A-unopened-turn") {
		t.Fatalf("reset envelope should carry B's own payload only: %.400s", bodyB)
	}

	// 3) A's cursor is still valid for A after the interleave.
	status, bodyA2, _ := getHistoryTL2514(t, srv,
		"?session="+filepath.ToSlash(unopened)+"&since="+parts[1]+"&prefix="+parts[2])
	if status != http.StatusOK {
		t.Fatalf("post-interleave A delta = %d (body %.200s)", status, bodyA2)
	}
	if strings.Contains(bodyA2, `"reset":true`) {
		t.Fatalf("interleaving B reset A's own cursor: %.400s", bodyA2)
	}
	// reset:false = the chain still reconciles; the delta itself may be empty
	// (client already holds [0, head)) — the point is that A's cursor was NOT
	// invalidated by the B read, and no B content leaks into A's response.
	if strings.Contains(bodyA2, `"hi"`) || strings.Contains(bodyA2, "foreground") {
		t.Fatalf("A delta leaked B's payload: %.400s", bodyA2)
	}
}
