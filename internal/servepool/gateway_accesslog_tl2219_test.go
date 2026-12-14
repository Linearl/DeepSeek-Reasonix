package servepool

// tl2219: gateway access log 增强（件D）——GC 线转 rx 交接缺口。
// 三个断言面：①access log 行带 X-Reasonix-Device-Id（头存在时）；②503 响应
// 在 access log 里落 body 的 error 字段（不再靠猜）；③spawn 三态事件行（start/
// ready(耗时)/failed(err)）落在同一日志流。破坏即红对偶：每个断言都有一条
// "去掉该改动即红" 的注释指明其脆弱点。

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// captureLog redirects the standard logger to a buffer for the duration of fn
// and returns whatever was written. The package uses log.Printf for both the
// gateway access log and servepool spawn events, so one capture covers both
// surfaces under test.
func captureLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0) // timestamp-free assertions
	defer func() {
		log.SetOutput(prev)
		log.SetFlags(prevFlags)
	}()
	fn()
	return buf.String()
}

// --- ① device-id 出现在 access log ---

func TestGatewayAccessLogRecordsDeviceID(t *testing.T) {
	m := newTestManager(t)
	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()

	logs := captureLog(t, func() {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/status", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		req.Header.Set(deviceIDHeader, "gc-test-device-1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	})

	// Break-me-red twin: without the tl2219 device=<...> field this substring
	// is absent from the log line — grep device= before/after to see the diff.
	if !strings.Contains(logs, "device=gc-test-device-1") {
		t.Fatalf("access log missing device-id field:\n%s", logs)
	}
}

func TestGatewayAccessLogOmitsDeviceIDWhenHeaderAbsent(t *testing.T) {
	m := newTestManager(t)
	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()

	logs := captureLog(t, func() {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/status", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	})

	// Backward-compat guard: no device field leaks in when the header is
	// absent — the historical line shape stays byte-identical for parsers.
	if strings.Contains(logs, "device=") {
		t.Fatalf("access log should not carry device= when header absent:\n%s", logs)
	}
}

// --- ② 503 body error 字段落 access log ---

// forceProjectPort points a project's pooled-serve record at a live test
// backend so handleProxy forwards without spawning; used here to exercise the
// "project serve not ready" 503 (Port(id)==0 after a stopped project's Open
// that reports success but leaves state non-running is not reachable in the
// fake-binary manager, so we drive the Port==0 branch directly).
func TestGatewayAccessLogRecords503ErrorField(t *testing.T) {
	// A virtual project with no inline source answers 503 "no inline source
	// registered for <id>" through handleVirtual — a deterministic 503 with a
	// JSON error body, no spawn needed.
	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	// Deliberately do NOT call SetVirtualSource — the 503 path is the target.

	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()

	logs := captureLog(t, func() {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/p/global/sessions", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503; body=%s", resp.StatusCode, body)
		}
	})

	// Break-me-red twin: without extractErrorField wiring the log line has no
	// error= field even though the response body carries one.
	if !strings.Contains(logs, `error="no inline source registered for global"`) {
		t.Fatalf("access log missing 503 error field:\n%s", logs)
	}
}

func TestExtractErrorField(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"json error", `{"error":"project serve not ready"}`, "project serve not ready"},
		{"empty body", ``, ""},
		{"non-json", `not json at all`, ""},
		{"json without error", `{"status":"running"}`, ""},
		{"nested noise", `{"error":"boom", "other":"x"}`, "boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractErrorField(tc.body); got != tc.want {
				t.Fatalf("extractErrorField(%q) = %q, want %q", tc.body, got, tc.want)
			}
		})
	}
}

// --- ③ spawn 三态事件行 ---

// waitForSpawnLogLine polls captureLog's shared log output for a regex match;
// spawn events are emitted by Manager.spawn on a background goroutine (the
// test's Open call), so the buffer must be read after the call returns — no
// polling helper needed since Open blocks until spawn completes or fails.
func TestSpawnLifecycleEventLines(t *testing.T) {
	// A fake binary that always fails to start exercises the "spawn failed"
	// path deterministically (StartTrackedRequired returns an error quickly).
	m := newTestManager(t, t.TempDir())

	logs := captureLog(t, func() {
		// Open blocks until spawn's failure path returns.
		_ = m.Open(firstProjectID(t, m))
	})

	// Both start and failed lines must be present (break-me-red: remove the
	// corresponding log.Printf in Manager.spawn and this fails).
	if !strings.Contains(logs, "[servepool] spawn start project=") {
		t.Fatalf("missing spawn start event line:\n%s", logs)
	}
	if !strings.Contains(logs, "[servepool] spawn failed project=") {
		t.Fatalf("missing spawn failed event line:\n%s", logs)
	}
}

func TestSpawnReadyEventLineWithElapsed(t *testing.T) {
	// A ready-serve helper (env-dispatched child process) exercises the
	// success path: spawn start -> ready (with elapsed). Uses the tl2211
	// slow-ready helper's dispatch convention (see spawn_timeout_1049_test.go
	// TestMain) via a tiny direct bind helper instead, to avoid a 200ms sleep
	// race: this test drives the ready branch with a real child that binds
	// and writes the port file immediately.
	t.Setenv("REASONIX_SERVEPOOL_HELPER_READY", "1")
	root := t.TempDir()
	m, err := NewManager(Config{
		ReasonixBin:  os.Args[0], // this test binary, dispatched by TestMain's serve mode
		ProjectRoots: []string{root},
		SpawnTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	var logs string
	done := make(chan struct{})
	go func() {
		defer close(done)
		logs = captureLog(t, func() {
			_ = m.Open(firstProjectID(t, m))
		})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Open did not return within 10s — spawn ready path never completed")
	}

	// Break-me-red twin: the "spawn ready project=... in <dur>" line is the
	// only place cold-start elapsed lands; without it the 27.9s attribution
	// gap the task book describes stays unobservable.
	re := regexp.MustCompile(`\[servepool\] spawn ready project=[^ ]+ bin=[^ ]+ in [0-9.]+(ms|s)`)
	if !re.MatchString(logs) {
		t.Fatalf("missing spawn ready event line with elapsed:\n%s", logs)
	}
}

// firstProjectID returns the id of the first registered project (or fails the
// test if none is registered) — used by spawn-lifecycle tests to Open it.
func firstProjectID(t *testing.T, m *Manager) string {
	t.Helper()
	projects := m.Projects()
	if len(projects) == 0 {
		t.Fatal("no projects registered — test manager setup incomplete")
	}
	return projects[0].ID
}
