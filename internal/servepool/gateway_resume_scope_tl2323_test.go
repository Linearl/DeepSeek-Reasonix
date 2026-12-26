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

// tl2323: GC 代理模式把 POST /p/global/resume 当统一读取入口——GC 侧对 global 与
// 真实项目的会话都固定走这个端点（SessionDetailViewModel.loadProxyHistory 硬编码
// projectId="global"，8738e6e/61b4f38 系），但虚拟 global scope 的 AllowedDir 只放行
// global 会话目录，真实项目会话（路径在各项目会话目录）一律 403 "path outside
// virtual scope"——桌面日志 20261218 00:08:10 手机端实测（浏览 /p/03-方太快连/sessions
// 200 后 resume 其会话路径 403，loadProxyHistory 提前返回，对话加载不出来）。
//
// 修复语义（对照 tl2222 阶段3 安全审查）：放行面从「单 AllowedDir」扩为「桌面托管
// 会话目录集」（AllowedDir + AllowedDirsFn 供出的注册项目会话目录集）——同一
// bearer 鉴权面（令牌持有者经各项目 /p/<id>/sessions、/p/<id>/history 本就能读同一批
// 目录），不新增访问类；Dir(path) 仍须精确等于集合内某目录（子目录/越界/穿越仍拒）。
// 本文件是破坏即红对偶：修前 a/f 红（403/400），修后全绿；c/d/e（安全对偶）修前修后都绿。
func TestVirtualResumeProjectScopeTL2323(t *testing.T) {
	globalDir := t.TempDir()
	projDir := t.TempDir()
	otherDir := t.TempDir()

	g1 := filepath.Join(globalDir, "g1.jsonl")
	p1 := filepath.Join(projDir, "p1.jsonl")
	o1 := filepath.Join(otherDir, "o1.jsonl")
	for path, content := range map[string]string{
		g1: `{"role":"user","content":"global turn"}` + "\n",
		p1: `{"role":"user","content":"project turn"}` + "\n",
		o1: `{"role":"user","content":"outside turn"}` + "\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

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
			// 桌面 globalServePoolSessions 的行形态：Path=会话文件绝对路径（各目录）。
			return []SessionEntry{
				{Name: "g1", Path: g1},
				{Name: "p1", Path: p1},
			}, nil
		},
		History: serve.HistoryJSONForFile,
		// 修复前只有 AllowedDir；AllowedDirsFn 供出 live 的项目会话目录集
		// （desktop/servepool_host.go 接线，逐请求解析注册表）。
		AllowedDir: globalDir,
		AllowedDirsFn: func() []string {
			return []string{projDir}
		},
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	do := func(method, path, body string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rd)
		req.Header.Set("Authorization", "Bearer secret")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		if err != nil {
			t.Fatal(err)
		}
		return resp, raw
	}

	resume := func(t *testing.T, path string) *http.Response {
		t.Helper()
		body := `{"path":"` + strings.ReplaceAll(path, `\`, `\\`) + `"}`
		resp, _ := do(http.MethodPost, "/p/global/resume", body, map[string]string{
			// tl2219 设备身份随传输头走（GC 每请求都带）——审计身份，resume 不分支于此。
			"X-Reasonix-Device-Id": "gc-phone-tl2323",
		})
		return resp
	}

	// a. 破坏即红：GC 设备身份 resume 真实项目会话路径 → 204（修前 403）。
	if resp := resume(t, p1); resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("resume project-scope session = %d, want 204 (body %s)", resp.StatusCode, body)
	}

	// b. PC 回归：global 目录路径仍 204。
	if resp := resume(t, g1); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("resume global-scope session = %d, want 204", resp.StatusCode)
	}

	// c. 安全对偶：不在目录集内的目录（未注册项目/任意目录）仍 403。
	if resp := resume(t, o1); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("resume outside dir set = %d, want 403", resp.StatusCode)
	}

	// d. 安全对偶：目录穿越（Clean 后 Dir 落在 globalDir 之外）仍 403。
	if resp := resume(t, filepath.Join(globalDir, "..", "o1.jsonl")); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("resume traversal path = %d, want 403", resp.StatusCode)
	}

	// e. 安全对偶：会话目录的子目录仍 403（Dir(path) 须精确等于集合内目录）。
	sub := filepath.Join(globalDir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if resp := resume(t, filepath.Join(sub, "s.jsonl")); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("resume subdir path = %d, want 403", resp.StatusCode)
	}

	// f. 破坏即红：history ?session=<裸会话名>（GC loadProjectHistory 的线上形态，
	//    s.id = /sessions 行的 name，无目录无后缀）按目录集解析 → 200（修前 400）。
	resp, raw := do(http.MethodGet, "/p/global/history?session=p1", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("history by bare name (project dir) = %d, want 200 (%s)", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "project turn") {
		t.Fatalf("history payload missing project turn: %s", raw)
	}

	// g. history ?session=<裸名，global 目录> → 200。
	resp, raw = do(http.MethodGet, "/p/global/history?session=g1", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "global turn") {
		t.Fatalf("history by bare name (global dir) = %d (%s)", resp.StatusCode, raw)
	}

	// h. history ?session=<完整路径>（既有契约）→ 200。
	resp, raw = do(http.MethodGet, "/p/global/history?session="+url.QueryEscape(strings.ReplaceAll(g1, `\`, `/`)), "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "global turn") {
		t.Fatalf("history by full path = %d (%s)", resp.StatusCode, raw)
	}

	// i. 未知裸名 → 400（definite failure，不静默空）。
	if resp, _ = do(http.MethodGet, "/p/global/history?session=unknown-session", "", nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("history unknown name = %d, want 400", resp.StatusCode)
	}

	// j. 裸名穿越（带分隔符）→ 400，不解析到目录集外。
	if resp, _ = do(http.MethodGet, "/p/global/history?session=..%2Fo1", "", nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("history traversal name = %d, want 400", resp.StatusCode)
	}

	// k. tl2514 契约更新：resume 绑定保留（tl2515/2516 的绑定写），但读取不再
	//    消费共享最近绑定——无参 history → 400 session_required（显式目标必填，
	//    两客户端交错读不互改目标）。
	if resp := resume(t, p1); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("resume for bound-history = %d, want 204", resp.StatusCode)
	}
	resp, raw = do(http.MethodGet, "/p/global/history", "", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("selector-less history = %d, want 400 session_required (%s)", resp.StatusCode, raw)
	}
}

// 旧形态源（未供 AllowedDirsFn）保持原语义：只有 AllowedDir，目录集外一律 403——
// 存量嵌入方（含既有测试）零回归，鉴权矩阵不放松。
func TestVirtualResumeLegacySourceUntouchedTL2323(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	in := filepath.Join(dir, "in.jsonl")
	out := filepath.Join(outside, "out.jsonl")
	if err := os.WriteFile(in, []byte(`{"role":"user","content":"in"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(`{"role":"user","content":"out"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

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
		Sessions:   func() ([]SessionEntry, error) { return []SessionEntry{}, nil },
		History:    serve.HistoryJSONForFile,
		AllowedDir: dir,
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	resume := func(path string) *http.Response {
		body := `{"path":"` + strings.ReplaceAll(path, `\`, `\\`) + `"}`
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/p/global/resume", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	if resp := resume(in); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("legacy in-scope resume = %d, want 204", resp.StatusCode)
	}
	if resp := resume(out); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("legacy out-of-scope resume = %d, want 403", resp.StatusCode)
	}

	// tl2514 契约更新：无参 history 不再读 resume 绑定 → 400 session_required。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/p/global/history", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("legacy selector-less history = %d, want 400 session_required (%s)", resp.StatusCode, raw)
	}
}
