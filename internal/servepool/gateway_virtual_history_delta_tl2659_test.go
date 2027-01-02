package servepool

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"reasonix/internal/serve"
)

// tl2659 Global 虚拟 scope 历史游标增量：网关不再对 ?since= 视而不见地回全文，
// 复用普通项目 /history 契约（全量数组 + X-History-Cursor 游标 / since+prefix
// 增量 envelope / 失配 reset 全文）。GC 端已按 since=<count>&prefix=<digest>
// 发请求并读游标头（ReasonixApi.projectHistory），本文件在 RX 服务端钉住契约。

func newVirtualHistoryDeltaGatewayTL2659(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	globalDir := t.TempDir()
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
			return []SessionEntry{{Name: "g1", Path: filepath.Join(globalDir, "g1.jsonl")}}, nil
		},
		History:    serve.HistoryJSONForFile,
		AllowedDir: globalDir,
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts, globalDir
}

func writeTranscriptLinesTL2659(t *testing.T, path string, contents []string) {
	t.Helper()
	var b strings.Builder
	for _, c := range contents {
		b.WriteString(`{"role":"user","content":` + strconv.Quote(c) + `}` + "\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func getVirtualHistoryTL2659(t *testing.T, ts *httptest.Server, query string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/p/global/history"+query, nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, string(raw)
}

// parseCursorTL2659 splits "v1:<count>:<64-hex digest>" off the cursor header.
func parseCursorTL2659(t *testing.T, header http.Header) (int, string) {
	t.Helper()
	cursor := header.Get("X-History-Cursor")
	segments := strings.Split(cursor, ":")
	if len(segments) != 3 || segments[0] != "v1" {
		t.Fatalf("cursor %q is not v1:<count>:<digest>", cursor)
	}
	n, err := strconv.Atoi(segments[1])
	if err != nil {
		t.Fatalf("cursor count: %v", err)
	}
	if len(segments[2]) != 64 {
		t.Fatalf("cursor digest length = %d, want 64 hex", len(segments[2]))
	}
	return n, segments[2]
}

type tl2659Envelope struct {
	Head     int               `json:"head"`
	Reset    bool              `json:"reset"`
	Cursor   string            `json:"cursor"`
	Messages []json.RawMessage `json:"messages"`
}

func decodeEnvelopeTL2659(t *testing.T, body string) tl2659Envelope {
	t.Helper()
	var env tl2659Envelope
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode delta envelope: %v (body %.200s)", err, body)
	}
	return env
}

func decodeArrayTL2659(t *testing.T, body string) []json.RawMessage {
	t.Helper()
	if !strings.HasPrefix(strings.TrimSpace(body), "[") {
		t.Fatalf("body is not a top-level array: %.120s", body)
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		t.Fatalf("decode history array: %v (body %.200s)", err, body)
	}
	return items
}

// TestTL2659VirtualHistoryFullReadCarriesCursor 首读/旧客户端契约：不带 since
// 仍拿原文数组（顶层数组、内容不变），同时拿到建立游标的 X-History-Cursor 头。
func TestTL2659VirtualHistoryFullReadCarriesCursor(t *testing.T) {
	ts, dir := newVirtualHistoryDeltaGatewayTL2659(t)
	path := filepath.Join(dir, "g1.jsonl")
	writeTranscriptLinesTL2659(t, path, []string{"第一轮提问", "第二轮提问"})

	status, header, body := getVirtualHistoryTL2659(t, ts, "?session=g1")
	if status != http.StatusOK {
		t.Fatalf("full history = %d (%.200s), want 200", status, body)
	}
	items := decodeArrayTL2659(t, body)
	if len(items) != 2 {
		t.Fatalf("full history items = %d, want 2", len(items))
	}
	n, _ := parseCursorTL2659(t, header)
	if n != 2 {
		t.Fatalf("cursor count = %d, want 2", n)
	}
}

// TestTL2659VirtualHistoryDeltaAppendOnlyTail 主路径：有效游标 + 追加两条 →
// reset=false 只回新增项，前缀全量 + 增量 == 同刻全量读取（逐条相等）。
func TestTL2659VirtualHistoryDeltaAppendOnlyTail(t *testing.T) {
	ts, dir := newVirtualHistoryDeltaGatewayTL2659(t)
	path := filepath.Join(dir, "g1.jsonl")
	writeTranscriptLinesTL2659(t, path, []string{"q1", "q2"})

	_, header, prefixBody := getVirtualHistoryTL2659(t, ts, "?session=g1")
	since, digest := parseCursorTL2659(t, header)
	prefixItems := decodeArrayTL2659(t, prefixBody)

	writeTranscriptLinesTL2659(t, path, []string{"q1", "q2", "q3 追加", "q4 追加"})
	status, _, body := getVirtualHistoryTL2659(t, ts, "?session=g1&since="+strconv.Itoa(since)+"&prefix="+digest)
	if status != http.StatusOK {
		t.Fatalf("delta history = %d (%.200s), want 200", status, body)
	}
	env := decodeEnvelopeTL2659(t, body)
	if env.Reset {
		t.Fatal("valid cursor answered reset=true, want tail")
	}
	if env.Head != 4 || len(env.Messages) != 2 {
		t.Fatalf("delta head=%d messages=%d, want head=4 tail=2", env.Head, len(env.Messages))
	}
	if !strings.Contains(string(env.Messages[0]), "q3") || !strings.Contains(string(env.Messages[1]), "q4") {
		t.Fatalf("delta tail is not the two appended items: %.200s", env.Messages)
	}

	// 合并结果逐条等于同刻完整读取。
	_, _, fullBody := getVirtualHistoryTL2659(t, ts, "?session=g1")
	full := decodeArrayTL2659(t, fullBody)
	accumulated := append([]json.RawMessage{}, prefixItems...)
	accumulated = append(accumulated, env.Messages...)
	if len(accumulated) != len(full) {
		t.Fatalf("accumulated %d != full %d", len(accumulated), len(full))
	}
	for i := range full {
		if string(accumulated[i]) != string(full[i]) {
			t.Fatalf("item %d drifted: %.120s != %.120s", i, accumulated[i], full[i])
		}
	}
	// 新游标跟进到新 head，供下一轮增量。
	if env.Cursor == "" {
		t.Fatal("envelope cursor missing")
	}
	segments := strings.Split(env.Cursor, ":")
	if len(segments) != 3 || segments[0] != "v1" || segments[1] != "4" {
		t.Fatalf("envelope cursor %q is not v1:4:<digest>", env.Cursor)
	}
}

// TestTL2659VirtualHistoryUnchangedDeltaEmptyTail 无变化：消息列表为空、head
// 停在游标处——GC 连续打开同一会话不再反复传全文。
func TestTL2659VirtualHistoryUnchangedDeltaEmptyTail(t *testing.T) {
	ts, dir := newVirtualHistoryDeltaGatewayTL2659(t)
	path := filepath.Join(dir, "g1.jsonl")
	writeTranscriptLinesTL2659(t, path, []string{"q1", "q2"})

	_, header, _ := getVirtualHistoryTL2659(t, ts, "?session=g1")
	since, digest := parseCursorTL2659(t, header)

	status, _, body := getVirtualHistoryTL2659(t, ts, "?session=g1&since="+strconv.Itoa(since)+"&prefix="+digest)
	if status != http.StatusOK {
		t.Fatalf("steady delta = %d", status)
	}
	env := decodeEnvelopeTL2659(t, body)
	if env.Reset || env.Head != since || len(env.Messages) != 0 {
		t.Fatalf("steady delta reset=%v head=%d messages=%d, want empty tail at head=%d",
			env.Reset, env.Head, len(env.Messages), since)
	}
}

// TestTL2659VirtualHistoryMismatchResetsFull 失配族：等长改写、回滚、伪造/坏
// 前缀一律 reset=true 带全量，且全量与同刻完整读取逐条相等——宁可全量不可丢段，
// 条数/同名绝不单独命中。
func TestTL2659VirtualHistoryMismatchResetsFull(t *testing.T) {
	ts, dir := newVirtualHistoryDeltaGatewayTL2659(t)
	path := filepath.Join(dir, "g1.jsonl")
	writeTranscriptLinesTL2659(t, path, []string{"q1", "q2", "q3", "q4"})
	_, header, _ := getVirtualHistoryTL2659(t, ts, "?session=g1")
	since, digest := parseCursorTL2659(t, header)

	wantFull := func(stage string, status int, body string) tl2659Envelope {
		t.Helper()
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200 reset", stage, status)
		}
		env := decodeEnvelopeTL2659(t, body)
		if !env.Reset {
			t.Fatalf("%s: answered reset=false, want full reset", stage)
		}
		_, _, freshBody := getVirtualHistoryTL2659(t, ts, "?session=g1")
		fresh := decodeArrayTL2659(t, freshBody)
		if env.Head != len(fresh) || len(env.Messages) != len(fresh) {
			t.Fatalf("%s: reset head=%d messages=%d, want full %d", stage, env.Head, len(env.Messages), len(fresh))
		}
		for i := range fresh {
			if string(env.Messages[i]) != string(fresh[i]) {
				t.Fatalf("%s: reset item %d drifted from full read", stage, i)
			}
		}
		return env
	}

	// 等长改写：条数不变、字节已变——链摘要必须抓住。
	writeTranscriptLinesTL2659(t, path, []string{"q1 改写", "q2 改写", "q3 改写", "q4 改写"})
	st, _, bd := getVirtualHistoryTL2659(t, ts, "?session=g1&since="+strconv.Itoa(since)+"&prefix="+digest)
	wantFull("equal-count rewrite", st, bd)

	// 回滚（rewind/compact 形态）：旧游标越过新 head。
	writeTranscriptLinesTL2659(t, path, []string{"q1"})
	st, _, bd = getVirtualHistoryTL2659(t, ts, "?session=g1&since="+strconv.Itoa(since)+"&prefix="+digest)
	wantFull("rewind", st, bd)

	// 恢复 4 条后可继续增量（回退不销毁游标通道）。
	writeTranscriptLinesTL2659(t, path, []string{"q1", "q2", "q3", "q4"})
	_, header2, _ := getVirtualHistoryTL2659(t, ts, "?session=g1")
	since2, digest2 := parseCursorTL2659(t, header2)
	writeTranscriptLinesTL2659(t, path, []string{"q1", "q2", "q3", "q4", "q5"})
	env := decodeEnvelopeTL2659(t, func() string {
		_, _, b := getVirtualHistoryTL2659(t, ts, "?session=g1&since="+strconv.Itoa(since2)+"&prefix="+digest2)
		return b
	}())
	if env.Reset || env.Head != 5 || len(env.Messages) != 1 {
		t.Fatalf("recovered delta reset=%v head=%d messages=%d, want 1 appended item", env.Reset, env.Head, len(env.Messages))
	}

	// 伪造同长前缀：条数对、摘要错——不得命中增量。
	writeTranscriptLinesTL2659(t, path, []string{"q1", "q2"})
	st, _, bd = getVirtualHistoryTL2659(t, ts, "?session=g1&since=2&prefix="+strings.Repeat("ab", 32))
	wantFull("forged digest", st, bd)
}

// TestTL2659VirtualHistoryEmptySessionCursor 空会话：0 行转录仍是合法全量（空
// 数组），游标落在 seed（count=0），后续追加从空起增量。
func TestTL2659VirtualHistoryEmptySessionCursor(t *testing.T) {
	ts, dir := newVirtualHistoryDeltaGatewayTL2659(t)
	path := filepath.Join(dir, "g1.jsonl")
	writeTranscriptLinesTL2659(t, path, nil)

	status, header, body := getVirtualHistoryTL2659(t, ts, "?session=g1")
	if status != http.StatusOK {
		t.Fatalf("empty history = %d (%.200s), want 200", status, body)
	}
	if strings.TrimSpace(body) != "[]" {
		t.Fatalf("empty history body = %.120s, want []", body)
	}
	n, digest := parseCursorTL2659(t, header)
	if n != 0 {
		t.Fatalf("empty cursor count = %d, want 0", n)
	}
	writeTranscriptLinesTL2659(t, path, []string{"首条"})
	_, _, deltaBody := getVirtualHistoryTL2659(t, ts, "?session=g1&since=0&prefix="+digest)
	env := decodeEnvelopeTL2659(t, deltaBody)
	if env.Reset || env.Head != 1 || len(env.Messages) != 1 {
		t.Fatalf("empty-seed delta reset=%v head=%d messages=%d, want the first item", env.Reset, env.Head, len(env.Messages))
	}
}

// TestTL2659VirtualHistoryCustomHookPayloadPassthrough 回归保护：非标准
// payload 形态的自定义 History 钩子保持原样透传（无游标头、无 envelope）。
func TestTL2659VirtualHistoryCustomHookPayloadPassthrough(t *testing.T) {
	globalDir := t.TempDir()
	// 裸名解析要 stat 到真实文件，先落盘（内容任意，钩子不看它）。
	writeTranscriptLinesTL2659(t, filepath.Join(globalDir, "c1.jsonl"), []string{"irrelevant"})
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
			return []SessionEntry{{Name: "c1", Path: filepath.Join(globalDir, "c1.jsonl")}}, nil
		},
		History:    func(path string) (any, error) { return map[string]string{"payload": "custom-shape"}, nil },
		AllowedDir: globalDir,
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	status, header, body := getVirtualHistoryTL2659(t, ts, "?session=c1")
	if status != http.StatusOK {
		t.Fatalf("custom hook history = %d (%.200s)", status, body)
	}
	if header.Get("X-History-Cursor") != "" {
		t.Fatalf("custom payload got a cursor header: %q", header.Get("X-History-Cursor"))
	}
	if !strings.Contains(body, "custom-shape") {
		t.Fatalf("custom payload not passed through: %.200s", body)
	}
}
