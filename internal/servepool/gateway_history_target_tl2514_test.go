package servepool

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/serve"
)

// tl2514 虚拟 scope（Global）历史读取的目标校验：
//
//   a) 裸名歧义（两个项目会话目录同名 a-dup.jsonl）→ definite failure 409
//      ambiguous_session，绝不返回任何一方内容（Global 按名称找首项歧义化）。
//   b) 裸名唯一命中（b-unique 只在 projB）→ 200 读到该会话。
//   c) 读历史只认显式 ?session=：resume 绑定后的无参 GET /history → 400
//      session_required（读历史不依赖共享最近绑定；两客户端交错读不互改目标）。
//   d) 显式未命中 → definite failure，已绑定的目标绝不泄漏（回归保护）。
//   e) 完整路径命中/越界拒绝（既有契约回归保护）。
//
// 修前 a/c 红（歧义取目录集首项；无参读吃 virtualCur 最近绑定），修后全绿。

func newHistoryTargetGatewayTL2514(t *testing.T) (*httptest.Server, string, string, string) {
	t.Helper()
	globalDir := t.TempDir()
	projA := t.TempDir()
	projB := t.TempDir()

	writeSessionFileTL2514(t, filepath.Join(globalDir, "g1.jsonl"), "global-g1-turn")
	writeSessionFileTL2514(t, filepath.Join(projA, "a-dup.jsonl"), "project-A-turn")
	writeSessionFileTL2514(t, filepath.Join(projB, "a-dup.jsonl"), "project-B-turn")
	writeSessionFileTL2514(t, filepath.Join(projB, "b-unique.jsonl"), "project-B-unique-turn")

	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	g := NewGateway(m, "secret")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{
				{Name: "g1", Path: filepath.Join(globalDir, "g1.jsonl")},
				{Name: "a-dup", Path: filepath.Join(projA, "a-dup.jsonl")},
				{Name: "a-dup", Path: filepath.Join(projB, "a-dup.jsonl")},
				{Name: "b-unique", Path: filepath.Join(projB, "b-unique.jsonl")},
			}, nil
		},
		History:       serve.HistoryJSONForFile,
		AllowedDir:    globalDir,
		AllowedDirsFn: func() []string { return []string{projA, projB} },
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts, globalDir, projA, projB
}

func writeSessionFileTL2514(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(`{"role":"user","content":"`+content+`"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func doGatewayHistoryTL2514(t *testing.T, ts *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, ts.URL+path, rd)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

// TestVirtualHistoryAmbiguousNameFailsDefinitelyTL2514 (验收1 破坏即红): the
// same session name in two project dirs must be an explicit conflict — never
// the first hit in the allowed-dir set.
func TestVirtualHistoryAmbiguousNameFailsDefinitelyTL2514(t *testing.T) {
	ts, _, _, _ := newHistoryTargetGatewayTL2514(t)

	status, body := doGatewayHistoryTL2514(t, ts, http.MethodGet, "/p/global/history?session=a-dup", "")
	if status != http.StatusConflict {
		t.Fatalf("ambiguous bare-name history = %d, want 409 (body %.200s)", status, body)
	}
	if strings.Contains(body, "project-A-turn") || strings.Contains(body, "project-B-turn") {
		t.Fatalf("ambiguous read returned one side's content: %.400s", body)
	}
}

// TestVirtualHistoryUniqueNameResolvesTL2514 (成功样本底座): a name that
// resolves to exactly one allowed-dir file reads that session.
func TestVirtualHistoryUniqueNameResolvesTL2514(t *testing.T) {
	ts, _, _, _ := newHistoryTargetGatewayTL2514(t)

	status, body := doGatewayHistoryTL2514(t, ts, http.MethodGet, "/p/global/history?session=b-unique", "")
	if status != http.StatusOK || !strings.Contains(body, "project-B-unique-turn") {
		t.Fatalf("unique-name history = %d (%.200s), want 200 with its own turn", status, body)
	}
}

// TestVirtualHistoryRequiresExplicitSessionTL2514 (验收2 破坏即红): after a
// resume binds virtualCur, a selector-less history read must FAIL with an
// explicit requirement — the shared recent binding is no longer a read
// target, so two interleaved clients cannot retarget each other.
func TestVirtualHistoryRequiresExplicitSessionTL2514(t *testing.T) {
	ts, _, _, projB := newHistoryTargetGatewayTL2514(t)

	body := `{"path":"` + strings.ReplaceAll(filepath.ToSlash(filepath.Join(projB, "b-unique.jsonl")), `\`, `/`) + `"}`
	if status, _ := doGatewayHistoryTL2514(t, ts, http.MethodPost, "/p/global/resume", body); status != http.StatusNoContent {
		t.Fatalf("resume = %d, want 204", status)
	}

	status, body := doGatewayHistoryTL2514(t, ts, http.MethodGet, "/p/global/history", "")
	if status != http.StatusBadRequest {
		t.Fatalf("selector-less history = %d, want 400 (body %.200s)", status, body)
	}
	if strings.Contains(body, "project-B-unique-turn") {
		t.Fatalf("selector-less read returned the resume-bound target: %.400s", body)
	}
}

// TestVirtualHistoryExplicitMissNeverLeaksBoundTargetTL2514 (回归保护): an
// explicit miss stays a definite failure even when a target is bound.
func TestVirtualHistoryExplicitMissNeverLeaksBoundTargetTL2514(t *testing.T) {
	ts, _, _, projB := newHistoryTargetGatewayTL2514(t)

	body := `{"path":"` + strings.ReplaceAll(filepath.ToSlash(filepath.Join(projB, "b-unique.jsonl")), `\`, `/`) + `"}`
	if status, _ := doGatewayHistoryTL2514(t, ts, http.MethodPost, "/p/global/resume", body); status != http.StatusNoContent {
		t.Fatalf("resume = %d, want 204", status)
	}

	status, body := doGatewayHistoryTL2514(t, ts, http.MethodGet, "/p/global/history?session=unknown-session", "")
	if status != http.StatusBadRequest {
		t.Fatalf("unknown-name history = %d, want 400 (body %.200s)", status, body)
	}
	if strings.Contains(body, "project-B-unique-turn") {
		t.Fatalf("missed explicit read leaked the bound target: %.400s", body)
	}
}

// TestVirtualHistoryFullPathContractUnchangedTL2514 (回归保护): the full-path
// selector keeps working inside the allowed set and keeps rejecting paths
// outside it (green before and after).
func TestVirtualHistoryFullPathContractUnchangedTL2514(t *testing.T) {
	ts, globalDir, _, _ := newHistoryTargetGatewayTL2514(t)

	in := strings.ReplaceAll(filepath.ToSlash(filepath.Join(globalDir, "g1.jsonl")), `\`, `/`)
	status, body := doGatewayHistoryTL2514(t, ts, http.MethodGet, "/p/global/history?session="+url.QueryEscape(in), "")
	if status != http.StatusOK || !strings.Contains(body, "global-g1-turn") {
		t.Fatalf("full-path history = %d (%.200s), want 200", status, body)
	}

	outside := strings.ReplaceAll(filepath.ToSlash(filepath.Join(t.TempDir(), "o1.jsonl")), `\`, `/`)
	if status, _ = doGatewayHistoryTL2514(t, ts, http.MethodGet, "/p/global/history?session="+url.QueryEscape(outside), ""); status != http.StatusBadRequest {
		t.Fatalf("outside-set history = %d, want 400", status)
	}
}
