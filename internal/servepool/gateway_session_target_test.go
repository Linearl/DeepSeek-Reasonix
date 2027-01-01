package servepool

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/history"
	"reasonix/internal/serve"
	"reasonix/internal/stats"
	"reasonix/internal/taskcatalog"
)

func TestGatewayBoundSettingsTL2644(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	id := WorkspaceSlug(root)
	dir := projectSessionDirTL2474(t, root)
	path := writeSessionFileTL2474(t, dir, "held & A.jsonl")
	var forwarded atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(body)
	}))
	defer backend.Close()
	takeoverGateForceRunning(t, m, id, backendPort(t, backend))
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{AllowedDir: dir})
	session := "session=" + url.QueryEscape(path)
	binding := "expectedTabId=tab-A&expectedBindVersion=writer%237"
	post := func(scope, op, query, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/p/"+scope+"/"+op+"?"+query, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer s")
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		return rec
	}
	for _, scope := range []string{id, "global"} {
		t.Run(scope, func(t *testing.T) {
			var calls int
			held := true
			g.SetVirtualSessionGate(func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
				calls++
				if req.SessionPath != path || (req.Query.Has("expectedTabId") &&
					(req.Query.Get("expectedTabId") != "tab-A" || req.Query.Get("expectedBindVersion") != "writer#7")) {
					t.Errorf("wrong target for %s", req.Op)
				}
				return held, http.StatusAccepted, "text/plain", append([]byte(req.Op+":"), req.Body...), nil
			})
			before := forwarded.Load()
			for _, tc := range []struct{ op, body string }{
				{"tool-approval-mode", `{"mode":"ask"}`},
				{"composer-profile", `{"collaborationMode":"plan"}`},
				{"model", `{"ref":"p/m"}`},
				{"submit", `{"input":"/effort high"}`},
			} {
				for _, query := range []string{session, session + "&" + binding} {
					rec := post(scope, tc.op, query, tc.body)
					if query == session && (tc.op == "tool-approval-mode" || tc.op == "composer-profile") {
						if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "missing_target_identity") {
							t.Errorf("policy without original binding reached target: %d %s", rec.Code, rec.Body)
						}
						continue
					}
					if rec.Code != http.StatusAccepted || rec.Body.String() != tc.op+":"+tc.body {
						t.Errorf("%s gate = %d %s", tc.op, rec.Code, rec.Body)
					}
				}
			}
			// Four bound requests and only the two legacy non-policy writes.
			if calls != 6 || forwarded.Load() != before {
				t.Errorf("held session: gate calls=%d, forwards=%d", calls, forwarded.Load()-before)
			}
			for _, body := range []string{`{"input":"ordinary turn"}`, `{"input":"/efforthigh"}`, `{"input":"/model p/m"}`} {
				if rec := post(scope, "submit", session+"&"+binding, body); rec.Code < 400 || rec.Code >= 500 {
					t.Errorf("bound non-effort submit = %d %s", rec.Code, rec.Body)
				}
			}
			for _, query := range []string{binding, session + "&" + binding + "&" + session, session + "&expectedTabId=tab-A", session + "&expectedBindVersion=v",
				session + "&" + binding + "&expectedTabId=another", session + "&" + binding + "&expectedBindVersion=",
				session + "&expectedTabId=&expectedBindVersion=v", session + "&expectedTabId=A&expectedBindVersion=+"} {
				rec := post(scope, "tool-approval-mode", query, `{"mode":"yolo"}`)
				if rec.Code < 400 || rec.Code >= 500 {
					t.Errorf("invalid identity reached handler: %d %s", rec.Code, rec.Body)
				}
			}
			if calls != 6 {
				t.Errorf("malformed target reached desktop: calls=%d", calls)
			}
			if rec := post(scope, "effort", session+"&"+binding, `{"level":"high"}`); rec.Code != http.StatusBadRequest {
				t.Errorf("unexpected bound /effort response = %d", rec.Code)
			}
			if scope == id {
				body := `{"input":"ordinary turn"}`
				rec := post(scope, "submit", session, body)
				if rec.Code != http.StatusOK || rec.Body.String() != body || calls != 6 {
					t.Errorf("non-setting submit intercepted: calls=%d status=%d body=%s", calls, rec.Code, rec.Body)
				}
				before++
			}
			held = false
			if scope == id {
				body := `{"input":"/effort high"}`
				rec := post(scope, "submit", session, body)
				if rec.Code != http.StatusOK || rec.Body.String() != body || calls != 7 {
					t.Errorf("unheld legacy fallback: calls=%d status=%d body=%s", calls, rec.Code, rec.Body)
				}
				before++
			}
			for _, missing := range []bool{false, true} {
				if missing {
					g.SetVirtualSessionGate(nil)
				}
				rec := post(scope, "model", session+"&"+binding, `{"ref":"p/m"}`)
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "bind_conflict") {
					t.Errorf("missing gate=%v: %d %s", missing, rec.Code, rec.Body)
				}
			}
			if n := forwarded.Load() - before; n != 0 {
				t.Errorf("unexpected project forwards: %d", n)
			}
			for _, body := range []string{`{"input":"ordinary turn"}`, `{"input":"/effort high"}`} {
				rec := post(scope, "submit", session, body)
				if rec.Code != http.StatusOK || rec.Body.String() != body {
					t.Errorf("legacy fallback lost request: %d %s", rec.Code, rec.Body)
				}
			}
		})
	}
}

func TestComposerKeepsApprovalThroughProjectAndVirtualForward(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = history.CloseSharedCatalog(ctx)
		_ = stats.CloseUsageCatalogs(ctx)
		_ = taskcatalog.ShutdownShared(ctx)
	})
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	id := WorkspaceSlug(root)
	dir := projectSessionDirTL2474(t, root)
	target := writeSessionFileTL2474(t, dir, "target.jsonl")
	other := writeSessionFileTL2474(t, dir, "other.jsonl")
	bc := serve.NewBroadcaster()
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: target, Sink: bc})
	t.Cleanup(ctrl.Close)
	backend := httptest.NewServer(serve.New(ctrl, bc, config.ServeConfig{}).Handler())
	t.Cleanup(backend.Close)
	takeoverGateForceRunning(t, m, id, backendPort(t, backend))
	ts := attachmentsVirtualGatewayTL2474(t, m, dir, target)

	for _, scope := range []string{id, "global"} {
		t.Run(scope, func(t *testing.T) {
			post := func(path, op, body string, want int) {
				t.Helper()
				addr := ts.URL + "/p/" + scope + "/" + op + "?session=" + url.QueryEscape(path)
				resp, err := http.Post(addr+"&token=s", "application/json", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				payload, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != want || (want == http.StatusOK && !strings.Contains(string(payload), `"drainedApprovalIDs":[]`)) {
					t.Fatalf("%s %s = %d %q, want %d", op, body, resp.StatusCode, payload, want)
				}
			}
			post(target, "composer-profile", `{"collaborationMode":"normal","toolApprovalMode":"yolo"}`, http.StatusOK)
			if ctrl.ToolApprovalMode() != control.ToolApprovalYolo {
				t.Fatal("explicit mode did not reach the controller")
			}
			delayed := `{"collaborationMode":"plan","goal":""}`
			for _, mode := range []string{control.ToolApprovalAsk, control.ToolApprovalAuto, control.ToolApprovalYolo} {
				post(target, "tool-approval-mode", `{"mode":"`+mode+`"}`, http.StatusNoContent)
				post(target, "composer-profile", delayed, http.StatusOK)
				if !ctrl.PlanMode() || ctrl.ToolApprovalMode() != mode {
					t.Fatalf("plan: want %s, got %s", mode, ctrl.ToolApprovalMode())
				}
				post(target, "composer-profile", `{"collaborationMode":"goal","goal":"fixture"}`, http.StatusOK)
				if ctrl.Goal() != "fixture" || ctrl.PlanMode() || ctrl.ToolApprovalMode() != mode {
					t.Fatalf("goal: want %s, got %s", mode, ctrl.ToolApprovalMode())
				}
				post(target, "composer-profile", `{"collaborationMode":"normal"}`, http.StatusOK)
				if ctrl.Goal() != "" || ctrl.PlanMode() || ctrl.ToolApprovalMode() != mode {
					t.Fatalf("normal: want %s, got %s", mode, ctrl.ToolApprovalMode())
				}
			}
			post(other, "composer-profile", delayed, http.StatusConflict)
			if ctrl.PlanMode() || ctrl.ToolApprovalMode() != control.ToolApprovalYolo {
				t.Fatal("a mismatched target mutated the active session")
			}
		})
	}
}

func TestProjectAndVirtualSessionTargetForwarding(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	id := WorkspaceSlug(root)
	dir := projectSessionDirTL2474(t, root)
	a := writeSessionFileTL2474(t, dir, "a &甲.jsonl")
	b := writeSessionFileTL2474(t, dir, "b.jsonl")
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		target := query.Get("session")
		if target == "" || target != r.Header.Get("X-Reasonix-Expected-Session-Path") {
			t.Errorf("unfenced forward: %s target=%q", r.URL.Path, target)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/attachment" && query.Get("path") != ".reasonix/attachments/a.png" {
			t.Error("forward dropped the attachment path")
		}
		_, _ = w.Write([]byte(target))
	}))
	defer backend.Close()
	takeoverGateForceRunning(t, m, id, backendPort(t, backend))
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		AllowedDir: dir,
		Todos: func() ([]map[string]any, error) {
			t.Error("an unscoped todos hook cannot answer an explicit session")
			return nil, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	for _, scope := range []string{"global", id} {
		base := ts.URL + "/p/" + scope + "/"
		for _, tc := range []struct{ method, tail, selector, want string }{
			{"GET", "todos?", a, a},
			{"POST", "submit?", "b", b},
			{"POST", "tool-approval-mode?", a, a},
			{"POST", "composer-profile?", b, b},
			{"POST", "model?", "a &甲", a},
			{"POST", "attachments?", b, b},
			{"GET", "attachment?path=.reasonix/attachments/a.png&", a, a},
		} {
			addr := base + tc.tail + "session=" + url.QueryEscape(tc.selector)
			resp, body := attachmentsDoTL2474(t, tc.method, addr, "{}")
			if resp.StatusCode != http.StatusOK || body != tc.want {
				t.Fatalf("%s %s = %d %q, want %q", scope, tc.tail, resp.StatusCode, body, tc.want)
			}
		}
	}
}

func TestVirtualStatusAndContextDoNotReadOrChangeBinding(t *testing.T) {
	m := attachmentsManagerTL2474(t, t.TempDir())
	dir := t.TempDir()
	path := writeSessionFileTL2474(t, dir, "selected.jsonl")
	previous := writeSessionFileTL2474(t, dir, "previous.jsonl")
	g := NewGateway(m, "s")
	g.virtualCur["global"] = previous
	g.SetVirtualSource("global", VirtualSource{
		AllowedDir: dir,
		Status: func() (map[string]any, error) {
			return map[string]any{"sessionPath": previous, "toolApprovalMode": "auto"}, nil
		},
		Context: func() (map[string]int, error) {
			return map[string]int{"used": 18, "window": 99}, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()
	for _, route := range []string{"status", "context"} {
		resp, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/"+route+"?session=selected", "")
		var view map[string]any
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &view) != nil {
			t.Fatalf("%s = %d %q", route, resp.StatusCode, body)
		}
		if route == "status" && (view["sessionPath"] != path || view["toolApprovalMode"] != nil || view["running"] != nil) {
			t.Fatalf("unexpected virtual runtime claims: %s", body)
		}
		if route == "context" && (view["window"] != float64(0) || view["used"] != float64(0)) {
			t.Fatalf("leaked foreground context: %s", body)
		}
	}
	g.virtualMu.Lock()
	bound := g.virtualCur["global"]
	g.virtualMu.Unlock()
	if bound != previous {
		t.Fatalf("explicit read changed the binding to %q", bound)
	}
}

func TestExplicitSessionRejectsAmbiguityAndCrossProjectAttachment(t *testing.T) {
	ts, _, _, _ := newHistoryTargetGatewayTL2514(t)
	for _, route := range []string{"todos", "context", "status", "attachment"} {
		code, body := doGatewayHistoryTL2514(t, ts, "GET", "/p/global/"+route+"?session=a-dup", "")
		if code != http.StatusConflict || !strings.Contains(body, "ambiguous_session") {
			t.Fatalf("%s ambiguous selection = %d %q", route, code, body)
		}
	}

	t.Setenv("REASONIX_HOME", t.TempDir())
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)
	g := NewGateway(m, "s")
	g.SetProjectAttachment(func(string, string) ProjectAttachmentResponse {
		return ProjectAttachmentResponse{Status: http.StatusOK, Name: "x.png", Body: []byte("image")}
	})
	project := httptest.NewServer(g)
	defer project.Close()
	base := project.URL + "/p/" + id + "/attachment?path=x.png&session="
	wrong := filepath.Join(t.TempDir(), "same.jsonl")
	right := writeSessionFileTL2474(t, projectSessionDirTL2474(t, root), "same.jsonl")
	resp, _ := attachmentsDoTL2474(t, "GET", base+url.QueryEscape(wrong), "")
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("cross-project read = %d", resp.StatusCode)
	}
	resp, body := attachmentsDoTL2474(t, "GET", base+url.QueryEscape(right), "")
	if resp.StatusCode != http.StatusOK || body != "image" || m.Port(id) != 0 {
		t.Fatalf("stopped project read = %d %q port=%d", resp.StatusCode, body, m.Port(id))
	}
}
