package serve

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/provider"
)

type sessionTargetController struct{ *control.Controller }

func (sessionTargetController) ProviderCatalog() []provider.Descriptor {
	return []provider.Descriptor{{Ref: "vendor/test"}}
}

func TestExplicitSessionOperationsFenceForeground(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.jsonl"), filepath.Join(dir, "b.jsonl")
	bc := NewBroadcaster()
	ctrl := sessionTargetController{control.New(control.Options{Sink: bc, SessionDir: dir, SessionPath: b})}
	ctrl.SetToolApprovalMode("ask")
	s := New(ctrl, bc, config.ServeConfig{})
	t.Cleanup(s.Close)
	handler := s.Handler()
	request := func(route, body, expected string, want int) {
		t.Helper()
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, route, strings.NewReader(body))
		req.Host = "127.0.0.1"
		req.Header.Set("Content-Type", "application/json")
		if expected != "" {
			req.Header.Set(expectedSessionPathHeader, expected)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, route, rec.Code, rec.Body.String(), want)
		}
	}
	const mode = `{"mode":"auto"}`
	const plan = `{"collaborationMode":"plan","toolApprovalMode":"ask"}`
	for _, tc := range []struct{ route, body string }{
		{"/todos", ""}, {"/context", ""}, {"/status", ""},
		{"/model", `{"ref":"vendor/test"}`}, {"/submit", `{"input":"/model vendor/test"}`},
		{"/effort", `{"level":"high"}`}, {"/submit", `{"input":"/effort high"}`},
		{"/tool-approval-mode", mode}, {"/composer-profile", plan},
	} {
		request(tc.route+"?session="+url.QueryEscape(a), tc.body, "", http.StatusConflict)
	}
	request("/todos?session=a&session=b", "", "", http.StatusConflict)
	request("/todos?session=%ZZ", "", "", http.StatusConflict)
	request("/tool-approval-mode?session=b", mode, a, http.StatusConflict)
	if ctrl.PlanMode() || ctrl.ToolApprovalMode() != "ask" || ctrl.SessionPath() != b {
		t.Fatal("an operation for A mutated B")
	}

	request("/todos?session=b", "", "", http.StatusOK)
	request("/context?session="+url.QueryEscape(b), "", "", http.StatusOK)
	request("/tool-approval-mode?session=b", mode, b, http.StatusNoContent)
	if ctrl.ToolApprovalMode() != "auto" {
		t.Fatal("matching session mode did not apply")
	}
	request("/composer-profile?session=b.jsonl", plan, "", http.StatusOK)
	if !ctrl.PlanMode() || ctrl.ToolApprovalMode() != "ask" {
		t.Fatal("matching session profile did not apply")
	}
	request("/tool-approval-mode", mode, a, http.StatusConflict)
	request("/tool-approval-mode", mode, "", http.StatusNoContent)
}

func TestSessionTargetCheckedAgainAfterBindingChanges(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.jsonl"), filepath.Join(dir, "b.jsonl")
	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc, SessionDir: dir, SessionPath: a})
	ctrl.SetToolApprovalMode("ask")
	s := New(ctrl, bc, config.ServeConfig{})
	t.Cleanup(s.Close)
	// Rebind after selection but before the mutation acquires bindMu.
	h := s.sessionTarget(func(w http.ResponseWriter, r *http.Request) {
		ctrl.SetSessionPath(b)
		s.foregroundMutation(s.toolApprovalMode)(w, r)
	})
	req := httptest.NewRequest(http.MethodPost, "/tool-approval-mode?session=a", strings.NewReader(`{"mode":"auto"}`))
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusConflict || ctrl.ToolApprovalMode() != "ask" || ctrl.SessionPath() != b {
		t.Fatalf("late rebind: status=%d mode=%s path=%s", rec.Code, ctrl.ToolApprovalMode(), ctrl.SessionPath())
	}
}
