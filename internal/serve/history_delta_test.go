package serve

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/provider"
)

// historyDeltaFixture spins a serve whose foreground controller owns an
// in-memory session the test can mutate directly (append / replace), the way
// turns and rewrites do in production.
type historyDeltaFixture struct {
	sess *agent.Session
	srv  *httptest.Server
}

func newHistoryDeltaFixture(t *testing.T) *historyDeltaFixture {
	t.Helper()
	dir := t.TempDir()
	active := filepath.Join(dir, "active.jsonl")
	saveServeTestSession(t, active)

	sess := agent.NewSession("sys")
	bc := NewBroadcaster()
	exec := agent.New(nil, nil, sess, agent.Options{}, bc)
	ctrl := control.New(control.Options{Executor: exec, Sink: bc, SessionDir: dir, SessionPath: active})
	server := New(ctrl, bc, config.ServeConfig{})
	srv := httptest.NewServer(server.Handler())
	t.Cleanup(func() {
		ctrl.Close()
		srv.Close()
	})
	return &historyDeltaFixture{sess: sess, srv: srv}
}

func (f *historyDeltaFixture) get(t *testing.T, path string, header map[string]string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, resp.Header, buf.String()
}

// fullHistoryMessages decodes a full-array /history body.
func fullHistoryMessages(t *testing.T, body string) []json.RawMessage {
	t.Helper()
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		t.Fatalf("decode history array: %v (body %.200s)", err, body)
	}
	return items
}

// deltaEnvelope decodes a ?since= envelope body.
func deltaEnvelope(t *testing.T, body string) historyDeltaEnvelope {
	t.Helper()
	var env historyDeltaEnvelope
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode history delta envelope: %v (body %.200s)", err, body)
	}
	return env
}

// requestCursor fetches the full history and returns its cursor string.
func (f *historyDeltaFixture) requestCursor(t *testing.T) string {
	t.Helper()
	status, header, _ := f.get(t, "/history", nil)
	if status != http.StatusOK {
		t.Fatalf("history status = %d, want 200", status)
	}
	cursor := header.Get(historyCursorHeader)
	if cursor == "" {
		t.Fatal("full /history response missing X-History-Cursor")
	}
	return cursor
}

// cursorParts splits "v1:<count>:<digest>".
func cursorParts(t *testing.T, cursor string) (int, string) {
	t.Helper()
	segments := strings.Split(cursor, ":")
	if len(segments) != 3 || segments[0] != "v1" {
		t.Fatalf("cursor %q is not v1:<count>:<digest>", cursor)
	}
	n, err := strconv.Atoi(segments[1])
	if err != nil {
		t.Fatalf("cursor count: %v", err)
	}
	return n, segments[2]
}

// TestHistoryFullResponseCarriesCursor pins the full-path contract: the array
// body is unchanged and the cursor header states the rendered count. Counts
// are taken relative to the rendered body (the fixture's leading system
// prompt renders as one message) — the protocol is role-agnostic.
func TestHistoryFullResponseCarriesCursor(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "one"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "two"})

	status, header, body := f.get(t, "/history", nil)
	if status != http.StatusOK {
		t.Fatalf("history status = %d, want 200", status)
	}
	items := fullHistoryMessages(t, body)
	cursor := header.Get(historyCursorHeader)
	n, digest := cursorParts(t, cursor)
	if len(items) != n {
		t.Fatalf("rendered %d items but cursor states %d", len(items), n)
	}
	if len(digest) != 64 {
		t.Fatalf("cursor digest length = %d, want a sha256 hex", len(digest))
	}
}

// TestHistoryDeltaAppendServesOnlyTail pins the primary win (新增事件): with a
// valid cursor the delta response carries only the appended items, and
// accumulating prefix+delta equals the full array item for item.
func TestHistoryDeltaAppendServesOnlyTail(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "turn 1 question"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "turn 1 answer"})

	cursor := f.requestCursor(t)
	since, prefix := cursorParts(t, cursor)
	// 变异前快照：cursor 签发时的前缀全量体（2 条），用于差量累积对照
	_, _, prefixFull := f.get(t, "/history", nil)

	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "turn 2 question"})
	f.sess.Add(provider.Message{Role: provider.RoleTool, Name: "bash", ToolCallID: "call_1", Content: "ok\n"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "turn 2 answer"})

	status, header, body := f.get(t, fmt.Sprintf("/history?since=%d&prefix=%s", since, prefix), nil)
	if status != http.StatusOK {
		t.Fatalf("delta status = %d, want 200", status)
	}
	env := deltaEnvelope(t, body)
	if env.Reset {
		t.Fatal("delta with valid cursor answered reset=true, want tail")
	}
	base := len(fullHistoryMessages(t, prefixFull))
	if env.Head != base+3 {
		t.Fatalf("delta head = %d, want prefix %d + 3 appended", env.Head, base)
	}
	if len(env.Messages) != 3 {
		t.Fatalf("delta carried %d messages, want only the 3 appended", len(env.Messages))
	}
	// The refreshed cursor tracks the new head.
	n, _ := cursorParts(t, env.Cursor)
	if n != base+3 {
		t.Fatalf("delta cursor count = %d, want %d", n, base+3)
	}
	if header.Get(historyCursorHeader) != env.Cursor {
		t.Fatalf("header cursor %q != envelope cursor %q", header.Get(historyCursorHeader), env.Cursor)
	}

	// 逐字段一致: prefix items + delta items == full items, byte for byte.
	_, _, fullBody := f.get(t, "/history", nil)
	full := fullHistoryMessages(t, fullBody)
	if len(full) != since+len(env.Messages) {
		t.Fatalf("full length = %d, want prefix %d + delta %d", len(full), since, len(env.Messages))
	}
	accumulated := append([]json.RawMessage{}, fullHistoryMessages(t, prefixFull)...)
	accumulated = append(accumulated, env.Messages...)
	if len(accumulated) != len(full) {
		t.Fatalf("accumulated length = %d, want %d", len(accumulated), len(full))
	}
	for i := range full {
		if string(accumulated[i]) != string(full[i]) {
			t.Fatalf("item %d drifted: accumulated %.120s != full %.120s", i, accumulated[i], full[i])
		}
	}
}

// TestHistoryDeltaRewindResets pins the fallback path for 删除/rewind: a
// cursor past the new head cannot be a tail, so the server answers reset=true
// with the entire (shorter) list.
func TestHistoryDeltaRewindResets(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q1"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a1"})
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q2"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a2"})

	cursor := f.requestCursor(t)
	since, prefix := cursorParts(t, cursor)

	// Rewind to one turn (the /rewind and /compact shapes).
	f.sess.Replace([]provider.Message{
		{Role: provider.RoleUser, Content: "q1"},
		{Role: provider.RoleAssistant, Content: "a1"},
	})

	status, _, body := f.get(t, fmt.Sprintf("/history?since=%d&prefix=%s", since, prefix), nil)
	if status != http.StatusOK {
		t.Fatalf("delta status = %d, want 200", status)
	}
	env := deltaEnvelope(t, body)
	if !env.Reset {
		t.Fatal("stale cursor after rewind answered reset=false, want reset=true")
	}
	// reset 信封 == 当前全量（逐 item 一致）
	_, _, fullAfter := f.get(t, "/history", nil)
	full := fullHistoryMessages(t, fullAfter)
	if env.Head != len(full) || len(env.Messages) != len(full) {
		t.Fatalf("reset envelope head=%d messages=%d, want the full %d-item list", env.Head, len(env.Messages), len(full))
	}
	for i := range full {
		if string(env.Messages[i]) != string(full[i]) {
			t.Fatalf("reset item %d drifted from full", i)
		}
	}
}

// TestHistoryDeltaSameCountRewriteResets pins 变更 detection: compact-style
// rewrites keep the count stable but change bytes, which the chain digest
// catches — count alone would silently miss it.
func TestHistoryDeltaSameCountRewriteResets(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q1"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a1 with long tool transcript"})
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q2"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a2"})

	cursor := f.requestCursor(t)
	since, prefix := cursorParts(t, cursor)

	f.sess.Rewrite([]provider.Message{
		{Role: provider.RoleUser, Content: "q1"},
		{Role: provider.RoleAssistant, Content: "a1 compacted"},
		{Role: provider.RoleUser, Content: "q2"},
		{Role: provider.RoleAssistant, Content: "a2"},
	}, "test compact")

	status, _, body := f.get(t, fmt.Sprintf("/history?since=%d&prefix=%s", since, prefix), nil)
	if status != http.StatusOK {
		t.Fatalf("delta status = %d, want 200", status)
	}
	env := deltaEnvelope(t, body)
	if !env.Reset {
		t.Fatal("same-count rewrite answered reset=false — digest must catch content drift")
	}
	_, _, fullAfter := f.get(t, "/history", nil)
	full := fullHistoryMessages(t, fullAfter)
	if env.Head != len(full) || len(env.Messages) != len(full) {
		t.Fatalf("reset envelope head=%d messages=%d, want the full %d-item list", env.Head, len(env.Messages), len(full))
	}
}

// TestHistoryDeltaDroppedWindowRecovered pins the red-pair (丢一个增量事件必须
// 被对账捕获): a client that missed sync windows catches up exactly — the
// cursor count names the first missing item, and prefix+delta rebuilds the
// full payload byte for byte. A corrupted cursor never renders a partial
// answer: it flips to reset.
func TestHistoryDeltaDroppedWindowRecovered(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q1"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a1"})
	prefixBody := f.requestCursor(t)
	since, prefix := cursorParts(t, prefixBody)
	_, _, prefixFull := f.get(t, "/history", nil)

	// Two sync windows the client misses entirely (its cursor stays behind).
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q2"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a2"})
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q3"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a3 with tool output"})

	status, _, body := f.get(t, fmt.Sprintf("/history?since=%d&prefix=%s", since, prefix), nil)
	if status != http.StatusOK {
		t.Fatalf("catch-up delta status = %d", status)
	}
	env := deltaEnvelope(t, body)
	if env.Reset || len(env.Messages) != 4 {
		t.Fatalf("catch-up delta reset=%v messages=%d, want the 4 missed items", env.Reset, len(env.Messages))
	}

	accumulated := append([]json.RawMessage{}, fullHistoryMessages(t, prefixFull)...)
	accumulated = append(accumulated, env.Messages...)
	_, _, fullBody := f.get(t, "/history", nil)
	full := fullHistoryMessages(t, fullBody)
	if len(accumulated) != len(full) {
		t.Fatalf("accumulated %d != full %d after catch-up", len(accumulated), len(full))
	}
	for i := range full {
		if string(accumulated[i]) != string(full[i]) {
			t.Fatalf("catch-up item %d drifted from full", i)
		}
	}

	// Red pair's other half: a forged/stale digest must not be served a tail.
	status, _, body = f.get(t, fmt.Sprintf("/history?since=%d&prefix=%s", since, strings.Repeat("0", 64)), nil)
	env = deltaEnvelope(t, body)
	if !env.Reset {
		t.Fatal("forged prefix digest answered reset=false — reconciliation would miss corruption")
	}
}

// TestHistoryDeltaMalformedParamsReset proves every malformed cursor shape
// lands on the reset full path rather than an error or a partial answer.
func TestHistoryDeltaMalformedParamsReset(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q1"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a1"})
	_, _, fullBody := f.get(t, "/history", nil)
	want := len(fullHistoryMessages(t, fullBody))

	cases := []string{
		"/history?since=abc&prefix=zz",
		"/history?since=99&prefix=" + strings.Repeat("a", 64),
		"/history?since=-1&prefix=x",
		"/history?since=1", // missing prefix
	}
	for _, path := range cases {
		status, _, body := f.get(t, path, nil)
		if status != http.StatusOK {
			t.Fatalf("%s status = %d, want 200 (reset path, not error)", path, status)
		}
		env := deltaEnvelope(t, body)
		if !env.Reset || env.Head != want || len(env.Messages) != want {
			t.Fatalf("%s envelope reset=%v head=%d messages=%d, want full reset of %d", path, env.Reset, env.Head, len(env.Messages), want)
		}
	}
}

// TestHistoryDeltaUnchangedAnd304 pins the steady-state costs: no-change
// deltas answer with zero messages, and repeating the identical delta request
// with the ETag returns 304 with no body.
func TestHistoryDeltaUnchangedAnd304(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	f.sess.Add(provider.Message{Role: provider.RoleUser, Content: "q1"})
	f.sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a1"})

	cursor := f.requestCursor(t)
	since, prefix := cursorParts(t, cursor)
	path := fmt.Sprintf("/history?since=%d&prefix=%s", since, prefix)

	status, header, body := f.get(t, path, nil)
	if status != http.StatusOK {
		t.Fatalf("steady delta status = %d", status)
	}
	env := deltaEnvelope(t, body)
	if env.Reset || env.Head != since || len(env.Messages) != 0 {
		t.Fatalf("steady delta reset=%v head=%d messages=%d, want empty tail", env.Reset, env.Head, len(env.Messages))
	}
	if header.Get("ETag") == "" {
		t.Fatal("steady delta missing ETag")
	}

	status, _, body = f.get(t, path, map[string]string{"If-None-Match": header.Get("ETag")})
	if status != http.StatusNotModified || body != "" {
		t.Fatalf("repeated delta = %d %q, want 304 empty", status, body)
	}
}

// historyPayloadTurn renders one realistic turn: user question, assistant
// reasoning + answer, a tool call and its output — the shape that dominates
// long-conversation payloads.
func historyPayloadTurn(i int) []provider.Message {
	output := strings.Repeat(fmt.Sprintf("line %d of tool output with paths like /var/log/app/service-%d.go\n", i, i), 30)
	return []provider.Message{
		{Role: provider.RoleUser, Content: fmt.Sprintf("第 %d 轮：请检查服务 %d 的日志并总结失败原因，给出修复建议。", i, i)},
		{Role: provider.RoleAssistant, Content: fmt.Sprintf("开始分析第 %d 轮的日志内容。", i), ReasoningContent: strings.Repeat("推理步骤：先定位错误行，再对照源码确认调用链，评估影响面。", 25)},
		{Role: provider.RoleAssistant, Content: fmt.Sprintf("总结第 %d 轮：数据库连接池耗尽导致超时。", i)},
		{Role: provider.RoleTool, Name: "bash", ToolCallID: fmt.Sprintf("call_%d", i), Content: output},
	}
}

// TestHistoryDeltaPayloadBytes is the tl2163 量级实测: full /history baseline
// versus delta traffic on a 30-turn conversation, raw and gzip (both ends
// negotiate gzip on the wire, so the honest comparison is the gzipped column).
// The acceptance bar (刷新/重开 ≥70% 下降) must hold for both the no-change
// reopen and the one-turn append; the test fails if the win ever regresses
// below the bar.
func TestHistoryDeltaPayloadBytes(t *testing.T) {
	f := newHistoryDeltaFixture(t)
	for i := 1; i <= 30; i++ {
		f.sess.AddBatch(historyPayloadTurn(i)...)
	}

	cursor := f.requestCursor(t)
	since, prefix := cursorParts(t, cursor)
	_, _, fullBody := f.get(t, "/history", nil)

	// 场景 A: 手机端刷新/重开（历史无变化）。
	_, _, reopenBody := f.get(t, fmt.Sprintf("/history?since=%d&prefix=%s", since, prefix), nil)

	// 场景 B: 一轮新增后对账（追加的是同一 30 轮 cursor 的差量）。
	f.sess.AddBatch(historyPayloadTurn(31)...)
	_, _, appendBody := f.get(t, fmt.Sprintf("/history?since=%d&prefix=%s", since, prefix), nil)
	_, _, full31Body := f.get(t, "/history", nil)

	gzipLen := func(s string) int {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		_, _ = gz.Write([]byte(s))
		_ = gz.Close()
		return buf.Len()
	}
	pct := func(delta, full int) float64 { return 100 * (1 - float64(delta)/float64(full)) }

	fullRaw, fullGz := len(fullBody), gzipLen(fullBody)
	full31Raw, full31Gz := len(full31Body), gzipLen(full31Body)
	reopenRaw, reopenGz := len(reopenBody), gzipLen(reopenBody)
	appendRaw, appendGz := len(appendBody), gzipLen(appendBody)

	t.Logf("30 轮全量基线：raw=%d B gzip=%d B；31 轮全量基线：raw=%d B gzip=%d B",
		fullRaw, fullGz, full31Raw, full31Gz)
	t.Logf("场景 A 刷新/重开（无变化）：delta raw=%d B gzip=%d B（降幅 raw=%.2f%% gzip=%.2f%%）",
		reopenRaw, reopenGz, pct(reopenRaw, fullRaw), pct(reopenGz, fullGz))
	t.Logf("场景 B 追加一轮：delta raw=%d B gzip=%d B（对 31 轮全量降幅 raw=%.2f%% gzip=%.2f%%）",
		appendRaw, appendGz, pct(appendRaw, full31Raw), pct(appendGz, full31Gz))

	const bar = 70.0
	if got := pct(reopenGz, fullGz); got < bar {
		t.Fatalf("刷新/重开 gzip 降幅 %.2f%% < %.0f%%（验收线）", got, bar)
	}
	if got := pct(appendGz, full31Gz); got < bar {
		t.Fatalf("追加一轮 gzip 降幅 %.2f%% < %.0f%%（验收线）", got, bar)
	}
}

// TestTL2176HistoryChainClampsOversizeAllocation 破坏即红对偶（tl2176 CodeQL
// go/allocation-size-overflow）：make 尺寸显式钳制。可达输入（≤
// sessionEventReplayMaxRecords=400k 条）链长 = n+1 逐字节不变；超上界的
// 敌意输入不再让 len(items)+1 直通 make——拆掉钳制即红（超界输入的链长
// 回到 len(items)+1，分配无上界）。
func TestTL2176HistoryChainClampsOversizeAllocation(t *testing.T) {
	items := make([][]byte, 129)
	for i := range items {
		items[i] = []byte("tl2176-chain-item")
	}
	if got := historyChain(items); len(got) != len(items)+1 {
		t.Fatalf("reachable input must keep the full chain: len=%d want=%d", len(got), len(items)+1)
	}

	oversize := make([][]byte, historyChainMaxItems+7)
	for i := range oversize {
		oversize[i] = []byte("tl2176-oversize-item")
	}
	got := historyChain(oversize)
	if len(got) != historyChainMaxItems+1 {
		t.Fatalf("oversize input must clamp the chain allocation: len=%d want=%d", len(got), historyChainMaxItems+1)
	}
}
