package servepool

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

// tl2474/tl2475 Q6: GET /p/<id>/todos — registered hook answers serve's wire
// shape; nil hook keeps the deliberate 501 degrade; hook error → 503 with
// reason (tl2212: definite failure, never a silent empty success).

// TestVirtualTodosHookTL2244-style: registered hook returns the wire shape.
func TestVirtualTodosHookTL2474(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{
		Todos: func() ([]map[string]any, error) {
			return []map[string]any{
				{"content": "写任务书", "status": "in_progress", "activeForm": "正在写任务书", "level": 1},
				{"content": "跑测试", "status": "pending", "level": 2},
			}, nil
		},
	})

	resp, body := authedRequestTL2244(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual todos = %d (%s), want 200", resp.StatusCode, body)
	}
	var todos []map[string]any
	if err := json.Unmarshal([]byte(body), &todos); err != nil {
		t.Fatalf("virtual todos decode: %v (%s)", err, body)
	}
	if len(todos) != 2 {
		t.Fatalf("virtual todos len = %d, want 2 (%s)", len(todos), body)
	}
	if todos[0]["content"] != "写任务书" || todos[0]["status"] != "in_progress" {
		t.Fatalf("virtual todos[0] = %v, want content=写任务书 status=in_progress", todos[0])
	}
}

// TestVirtualTodosNilHookTL2474: nil hook keeps the deliberate 501 degrade —
// GC renders "version unsupported" rather than treating it as a crash. This is
// the 破坏即红 dual of the hook case: dropping the case/handler reverts to the
// unhandled-route 501 which is indistinguishable from "route missing".
func TestVirtualTodosNilHookTL2474(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	resp, body := authedRequestTL2244(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("virtual todos nil hook = %d (%s), want 501", resp.StatusCode, body)
	}
	var view map[string]any
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("virtual todos 501 decode: %v (%s)", err, body)
	}
	if view["error"] == nil {
		t.Fatalf("virtual todos 501 missing error field: %s", body)
	}
}

// TestVirtualTodosEmptyHookTL2474: a hook returning nil (no error) answers an
// empty JSON array, not a 503 — "no todos yet" is a valid state, distinct from
// "the source cannot see the data" (tl2212 semantics).
func TestVirtualTodosEmptyHookTL2474(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{
		Todos: func() ([]map[string]any, error) { return nil, nil },
	})

	resp, body := authedRequestTL2244(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual todos empty = %d (%s), want 200", resp.StatusCode, body)
	}
	var todos []map[string]any
	if err := json.Unmarshal([]byte(body), &todos); err != nil {
		t.Fatalf("virtual todos empty decode: %v (%s)", err, body)
	}
	if len(todos) != 0 {
		t.Fatalf("virtual todos empty len = %d, want 0 (%s)", len(todos), body)
	}
}

// TestVirtualTodosHookErrorTL2474: a hook error is a 503 with the reason
// (tl2212: definite failure, never a silent empty success).
func TestVirtualTodosHookErrorTL2474(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{
		Todos: func() ([]map[string]any, error) { return nil, errors.New("catalog unavailable") },
	})

	resp, body := authedRequestTL2244(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("virtual todos hook error = %d (%s), want 503", resp.StatusCode, body)
	}
	var view map[string]any
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("virtual todos 503 decode: %v (%s)", err, body)
	}
	if view["error"] != "catalog unavailable" {
		t.Fatalf("virtual todos 503 error = %v, want catalog unavailable", view["error"])
	}
}
