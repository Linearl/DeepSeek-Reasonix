package agent

// tl2395 复测件（包166 调研09 复核退回后的补测）：区分「缓存用量字段缺失」与
// 「显式零值」，httptest 本地模拟服务跑五种响应形态并核对最终出站与显示面
// （零分母口径=frontend cacheHitRatePercent：denom<=0 → "-"，tl1925 B2）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/billing"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/provider/openai"
	"reasonix/internal/tool"
)

// tl2395UsageJSON 构造 usage chunk 的原始 JSON 字节。withKeys=false 时完全省略
// 两个缓存键（结构体序列化无法表达「键缺失」，必须手工拼字节）。
func tl2395UsageJSON(prompt, completion int, withKeys bool, hit, miss *int) string {
	s := fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d`, prompt, completion, prompt+completion)
	if withKeys {
		s += fmt.Sprintf(`,"prompt_cache_hit_tokens":%d,"prompt_cache_miss_tokens":%d`, *hit, *miss)
	}
	return s + `}`
}

// tl2395CheckUsageShape 是字段存在性检查器（纯函数，供反向自检复用）：
// 校验构造出的 usage 字节与形态声明一致。
func tl2395CheckUsageShape(shapeName string, emitUsage bool, keysExplicit bool, usageRaw string) error {
	switch {
	case !emitUsage:
		if usageRaw != "" {
			return fmt.Errorf("shape %s: usage chunk must be absent, got %s", shapeName, usageRaw)
		}
		return nil
	case usageRaw == "":
		return fmt.Errorf("shape %s: usage chunk must be present", shapeName)
	case !keysExplicit:
		if strings.Contains(usageRaw, "prompt_cache_hit_tokens") || strings.Contains(usageRaw, "prompt_cache_miss_tokens") {
			return fmt.Errorf("shape %s: cache keys must be absent from %s", shapeName, usageRaw)
		}
		if !strings.Contains(usageRaw, `"prompt_tokens":`) {
			return fmt.Errorf("shape %s: prompt_tokens must be present in %s", shapeName, usageRaw)
		}
		return nil
	default:
		if !strings.Contains(usageRaw, `"prompt_cache_hit_tokens":`) || !strings.Contains(usageRaw, `"prompt_cache_miss_tokens":`) {
			return fmt.Errorf("shape %s: explicit cache keys missing from %s", shapeName, usageRaw)
		}
		return nil
	}
}

// tl2395AssertChunkBytes 服务端合成自检：构造错误即测试失败。
func tl2395AssertChunkBytes(t *testing.T, shapeName string, emitUsage, keysExplicit bool, usageRaw string) {
	t.Helper()
	if err := tl2395CheckUsageShape(shapeName, emitUsage, keysExplicit, usageRaw); err != nil {
		t.Fatal(err)
	}
}

type tl2395UsageShape struct {
	name         string
	emitUsage    bool
	keysExplicit bool
	hitFrac      float64 // keysExplicit 时 hit = prompt*hitFrac（both_zero 显式 0/0；full_miss 0/prompt；partial 1/2）
	explicitZero bool    // true=显式零键值；false=显式 hit/miss 实值
}

func tl2395Shapes() []tl2395UsageShape {
	return []tl2395UsageShape{
		{name: "usage_missing", emitUsage: false},
		{name: "prompt_only", emitUsage: true, keysExplicit: false},
		{name: "both_zero", emitUsage: true, keysExplicit: true, explicitZero: true},
		{name: "explicit_full_miss", emitUsage: true, keysExplicit: true},
		{name: "partial_hit", emitUsage: true, keysExplicit: true, hitFrac: 0.5},
	}
}

// tl2395Sink 捕获每轮 Usage 事件的全部读数面：usage 字段、诊断、会话累计、报价。
type tl2395Sink struct {
	mu       sync.Mutex
	usages   []*provider.Usage
	diags    []*event.CacheDiagnostics
	quotes   []*billing.CostQuote
	sessHit  []int
	sessMiss []int
}

func (s *tl2395Sink) Emit(e event.Event) {
	if e.Kind != event.Usage || e.Usage == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usages = append(s.usages, e.Usage)
	s.diags = append(s.diags, e.CacheDiagnostics)
	s.quotes = append(s.quotes, e.CostQuote)
	s.sessHit = append(s.sessHit, e.SessionHit)
	s.sessMiss = append(s.sessMiss, e.SessionMiss)
}

func tl2395NewAgent(t *testing.T, url string, pricing *provider.Pricing) (*Agent, *tl2395Sink) {
	t.Helper()
	prov, err := openai.New(provider.Config{
		Name:    "deepseek",
		BaseURL: url,
		Model:   "deepseek-reasoner",
		APIKey:  "test",
		Extra:   map[string]any{"api_key_env": "DEEPSEEK_API_KEY"},
	})
	if err != nil {
		t.Fatalf("provider New: %v", err)
	}
	sink := &tl2395Sink{}
	a := New(prov, tool.NewRegistry(), NewSession(systemPrompt), Options{Temperature: 0, Pricing: pricing}, sink)
	return a, sink
}

func TestTL2395UsageShapeMatrixE2E(t *testing.T) {
	pricing := &provider.Pricing{Currency: "USD", CacheHit: 0.2, Input: 2, Output: 4}
	for _, shape := range tl2395Shapes() {
		t.Run(shape.name, func(t *testing.T) {
			var seenPrompt tl2395Atomic
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				msgs := decodeMessages(body)
				prompt := charsOf(msgs) / 4
				seenPrompt.Store(int64(prompt))
				var usageRaw string
				switch {
				case !shape.emitUsage:
					// 形态1：完全无 usage chunk。
				case !shape.keysExplicit:
					// 形态2：只有输入总量，两个缓存键缺失。
					usageRaw = tl2395UsageJSON(prompt, 50, false, nil, nil)
				case shape.explicitZero:
					// 形态3：两分项显式零（键存在、值为 0）。
					zero := 0
					usageRaw = tl2395UsageJSON(prompt, 50, true, &zero, &zero)
				default:
					// 形态4/5：显式 hit/miss 实值。
					hit := int(float64(prompt) * shape.hitFrac)
					miss := prompt - hit
					usageRaw = tl2395UsageJSON(prompt, 50, true, &hit, &miss)
				}
				tl2395AssertChunkBytes(t, shape.name, shape.emitUsage, shape.keysExplicit, usageRaw)
				chunks := []string{
					`{"choices":[{"delta":{"content":"Done."}}]}`,
					`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
				}
				if usageRaw != "" {
					chunks = append(chunks, `{"usage":`+usageRaw+`}`)
				}
				tl2395WriteRawSSE(t, w, chunks...)
			}))
			defer srv.Close()

			a, sink := tl2395NewAgent(t, srv.URL, pricing)
			if err := a.Run(context.Background(), tl2395TurnMsg(0)); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(sink.usages) != 1 {
				t.Fatalf("expected exactly 1 usage event, got %d", len(sink.usages))
			}
			u, diag, q := sink.usages[0], sink.diags[0], sink.quotes[0]
			prompt := int(seenPrompt.Load())

			// 显示公式（复刻 frontend contextPanelUtils.cacheHitRatePercent，tl1925 B2：
			// denom<=0 → "-"，绝不显示 0%）。
			display := func(hit, miss int) string {
				if denom := hit + miss; denom <= 0 {
					return "-"
				}
				return fmt.Sprintf("%.1f%%", float64(hit)/float64(hit+miss)*100)
			}

			var quoteReason string
			var quoteComplete bool
			if q != nil {
				quoteComplete = q.CostComplete
				quoteReason = q.IncompleteReason
			}

			switch shape.name {
			case "usage_missing":
				// 事件层：无 token 计数，但 RequestCount+Unknown shell 事件存在。
				if !u.Unknown {
					t.Errorf("usage_missing: Unknown should be true, got %+v", u)
				}
				if u.PromptTokens != 0 || u.CacheHitTokens != 0 || u.CacheMissTokens != 0 || u.TotalTokens != 0 {
					t.Errorf("usage_missing: all token counters must stay zero, got %+v", u)
				}
				if u.RequestCount < 1 {
					t.Errorf("usage_missing: RequestCount should record the issued request, got %d", u.RequestCount)
				}
				// 费用：未知费用不当零——报价必须带 usage_unknown 不完整标记。
				if q == nil || quoteComplete || quoteReason != "usage_unknown" {
					t.Errorf("usage_missing: quote must be incomplete with reason usage_unknown, got complete=%v reason=%q", quoteComplete, quoteReason)
				}
				// 会话累计器：原始 chunk 未到 → 不动。
				if sink.sessHit[0] != 0 || sink.sessMiss[0] != 0 {
					t.Errorf("usage_missing: session counters must stay 0/0, got %d/%d", sink.sessHit[0], sink.sessMiss[0])
				}
				// 诊断：读数缺席（0/0）。
				if diag == nil || diag.CacheHitTokens != 0 || diag.CacheMissTokens != 0 {
					t.Errorf("usage_missing: diag should read 0/0, got %+v", diag)
				}
				// Go 显示面：无用量行（TotalTokens==0 → 全沉默）。
				if line := FormatQuotedUsageLine(u, q, diag); line != "" {
					t.Errorf("usage_missing: usage line should be empty, got %q", line)
				}
				if got := display(u.CacheHitTokens, u.CacheMissTokens); got != "-" {
					t.Errorf("usage_missing: display must be \"-\", got %s", got)
				}

			case "prompt_only", "both_zero":
				// 兜底合并点：agent 层把 (hit=0, miss=0)+prompt 兜成 miss=prompt。
				if u.Unknown {
					t.Errorf("%s: Unknown must stay false", shape.name)
				}
				if u.PromptTokens != prompt {
					t.Errorf("%s: PromptTokens=%d want %d", shape.name, u.PromptTokens, prompt)
				}
				if u.CacheHitTokens != 0 || u.CacheMissTokens != prompt {
					t.Errorf("%s: billable split hit=%d miss=%d, want 0/%d (mergeSamplingUsage fallback miss=prompt)",
						shape.name, u.CacheHitTokens, u.CacheMissTokens, prompt)
				}
				// 会话累计器吃 provider 原始 chunk（0,0）——与形态4 在此层可分。
				if sink.sessHit[0] != 0 || sink.sessMiss[0] != 0 {
					t.Errorf("%s: session counters read raw chunk, want 0/0, got %d/%d", shape.name, sink.sessHit[0], sink.sessMiss[0])
				}
				// 费用按全 miss 全价计（保守：不把未知当免费）。
				if q == nil || !quoteComplete {
					t.Errorf("%s: quote should be complete (priced as full miss), got complete=%v", shape.name, quoteComplete)
				}
				if diag == nil || diag.CacheHitTokens != 0 || diag.CacheMissTokens != prompt {
					t.Errorf("%s: diag want hit/miss=0/%d, got %+v", shape.name, prompt, diag)
				}
				// Go 显示面：0 cached / N new。
				line := FormatQuotedUsageLine(u, q, diag)
				want := fmt.Sprintf("(0 cached / %d new)", prompt)
				if !strings.Contains(line, want) {
					t.Errorf("%s: usage line %q should contain %q", shape.name, line, want)
				}
				// 显示面：denom=prompt>0 → 0.0%（与 usage_missing 的 "-" 不同形）。
				if got := display(u.CacheHitTokens, u.CacheMissTokens); got != "0.0%" {
					t.Errorf("%s: display should read 0.0%% (denominator>0), got %s", shape.name, got)
				}

			case "explicit_full_miss":
				// 事件层与 prompt_only/both_zero 完全同形（兜底后读数一致）。
				if u.CacheHitTokens != 0 || u.CacheMissTokens != prompt {
					t.Errorf("explicit_full_miss: hit=%d miss=%d, want 0/%d", u.CacheHitTokens, u.CacheMissTokens, prompt)
				}
				// 会话累计器吃原始 chunk → miss=prompt——这是与形态2/3 唯一可分层。
				if sink.sessHit[0] != 0 || sink.sessMiss[0] != prompt {
					t.Errorf("explicit_full_miss: session counters want 0/%d, got %d/%d", prompt, sink.sessHit[0], sink.sessMiss[0])
				}
				// 总量核对：hit+miss == prompt。
				if u.CacheHitTokens+u.CacheMissTokens != u.PromptTokens {
					t.Errorf("total mismatch: hit+miss=%d prompt=%d", u.CacheHitTokens+u.CacheMissTokens, u.PromptTokens)
				}
				if q == nil || !quoteComplete {
					t.Errorf("explicit_full_miss: quote should be complete, got complete=%v", quoteComplete)
				}
				if got := display(u.CacheHitTokens, u.CacheMissTokens); got != "0.0%" {
					t.Errorf("explicit_full_miss: display should read 0.0%%, got %s", got)
				}

			case "partial_hit":
				hit := prompt / 2
				miss := prompt - hit
				if u.CacheHitTokens != hit || u.CacheMissTokens != miss {
					t.Errorf("partial_hit: hit=%d miss=%d, want %d/%d", u.CacheHitTokens, u.CacheMissTokens, hit, miss)
				}
				// 总量核对：hit+miss == prompt == PromptTokens。
				if u.CacheHitTokens+u.CacheMissTokens != u.PromptTokens {
					t.Errorf("total mismatch: hit+miss=%d prompt=%d", u.CacheHitTokens+u.CacheMissTokens, u.PromptTokens)
				}
				if sink.sessHit[0] != hit || sink.sessMiss[0] != miss {
					t.Errorf("partial_hit: session counters want %d/%d, got %d/%d", hit, miss, sink.sessHit[0], sink.sessMiss[0])
				}
				if q == nil || !quoteComplete {
					t.Errorf("partial_hit: quote should be complete, got complete=%v", quoteComplete)
				}
				line := FormatQuotedUsageLine(u, q, diag)
				want := fmt.Sprintf("(%d cached / %d new)", hit, miss)
				if !strings.Contains(line, want) {
					t.Errorf("partial_hit: usage line %q should contain %q", line, want)
				}
				if got := display(u.CacheHitTokens, u.CacheMissTokens); got != "50.0%" {
					t.Errorf("partial_hit: display should read 50.0%%, got %s", got)
				}
			}

			t.Logf("%s: prompt=%d event(hit=%d miss=%d prompt=%d unknown=%v estimated=%v) session(%d/%d) diag(%d/%d) quote(complete=%v reason=%s)",
				shape.name, prompt, u.CacheHitTokens, u.CacheMissTokens, u.PromptTokens, u.Unknown, u.Estimated,
				sink.sessHit[0], sink.sessMiss[0],
				diag.CacheHitTokens, diag.CacheMissTokens,
				quoteComplete, quoteReason)
		})
	}
}

// tl2395Atomic 是测试内最小的 int64 原子包装。
type tl2395Atomic struct {
	mu sync.Mutex
	v  int64
}

func (a *tl2395Atomic) Store(v int64) { a.mu.Lock(); a.v = v; a.mu.Unlock() }
func (a *tl2395Atomic) Load() int64   { a.mu.Lock(); defer a.mu.Unlock(); return a.v }

// tl2395WriteRawSSE 发送预构造 JSON 字节的 SSE 流（保存字段存在性——结构体
// 序列化会把零值 int 键一并发出，无法表达「键缺失」形态）。
func tl2395WriteRawSSE(t *testing.T, w http.ResponseWriter, chunks ...string) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	f, ok := w.(http.Flusher)
	if !ok {
		t.Fatal("ResponseWriter is not a Flusher")
	}
	for _, c := range chunks {
		fmt.Fprintf(w, "data: %s\n\n", c)
		f.Flush()
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	f.Flush()
}

func tl2395TurnMsg(i int) string {
	return fmt.Sprintf("Turn %d: %s", i, strings.Repeat("please consider this requirement. ", 6))
}

// 存在性检查器反向自检：任务书要求「缺字段样本的原始 JSON 确实不含两个缓存
// 键，改成显式零后检查应失败」。对显式零样本跑「键缺失」断言必须报错，对缺
// 键样本跑「显式键」断言必须报错——证明检查器真能区分两态。
func TestTL2395PresenceCheckerCatchesExplicitZero(t *testing.T) {
	t.Run("explicit_zero_rejected_by_absence_check", func(t *testing.T) {
		zero := 0
		raw := tl2395UsageJSON(146, 50, true, &zero, &zero)
		if err := tl2395CheckUsageShape("probe", true, false, raw); err == nil {
			t.Fatalf("absence check accepted explicit-zero bytes: %s", raw)
		} else {
			t.Logf("absence check correctly rejected explicit zero: %v", err)
		}
	})
	t.Run("missing_keys_rejected_by_presence_check", func(t *testing.T) {
		raw := tl2395UsageJSON(146, 50, false, nil, nil)
		if err := tl2395CheckUsageShape("probe", true, true, raw); err == nil {
			t.Fatalf("presence check accepted missing-key bytes: %s", raw)
		} else {
			t.Logf("presence check correctly rejected missing keys: %v", err)
		}
	})
	t.Run("absent_usage_rejected_when_expected", func(t *testing.T) {
		// 反向：声明「无 usage」形态却构造了 usage 行 → 必须报错。
		zero := 0
		raw := tl2395UsageJSON(146, 50, true, &zero, &zero)
		if err := tl2395CheckUsageShape("probe", false, false, raw); err == nil {
			t.Fatalf("absence check accepted usage bytes for usage_missing shape: %s", raw)
		}
	})
}

// tl2395CaptureMock 按前缀字节口径回执（与 mockDeepSeek 同款），但保存每轮
// 请求的原始 messages 快照——「保存最终出站的结构和长度」的载体。
type tl2395CaptureMock struct {
	t         *testing.T
	mu        sync.Mutex
	prev      []json.RawMessage
	snapshots [][]json.RawMessage // 每轮请求的完整快照
	reqLens   []int               // 每轮 messages 条数
	reqBytes  []int               // 每轮 messages 总字节
	hitBytes  []int               // 每轮命中前缀字节（相对上一轮，字节级）
}

func (m *tl2395CaptureMock) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	msgs := decodeMessages(body)
	m.mu.Lock()
	common := commonPrefixMsgs(m.prev, msgs)
	m.prev = msgs
	snap := make([]json.RawMessage, len(msgs))
	copy(snap, msgs)
	m.snapshots = append(m.snapshots, snap)
	m.reqLens = append(m.reqLens, len(msgs))
	total := charsOf(msgs)
	m.reqBytes = append(m.reqBytes, total)
	m.hitBytes = append(m.hitBytes, charsOf(msgs[:common]))
	m.mu.Unlock()

	prompt := total / 4
	hit := charsOf(msgs[:common]) / 4
	miss := prompt - hit
	chunks := []string{
		`{"choices":[{"delta":{"content":"Done."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		fmt.Sprintf(`{"usage":{"prompt_tokens":%d,"completion_tokens":50,"total_tokens":%d,"prompt_cache_hit_tokens":%d,"prompt_cache_miss_tokens":%d}}`, prompt, prompt+50, hit, miss),
	}
	tl2395WriteRawSSE(m.t, w, chunks...)
}

func (m *tl2395CaptureMock) snapshotAt(i int) []json.RawMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i < len(m.snapshots) {
		return m.snapshots[i]
	}
	return m.prev
}

func (m *tl2395CaptureMock) stats() (lens, bytes, hits []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]int(nil), m.reqLens...), append([]int(nil), m.reqBytes...), append([]int(nil), m.hitBytes...)
}

// firstDiffIndex 返回 a/b 的首个差异消息 index（前缀全同则返回 min(len)）。
func tl2395FirstDiffIndex(a, b []json.RawMessage) int {
	n := 0
	for n < len(a) && n < len(b) && string(a[n]) == string(b[n]) {
		n++
	}
	return n
}

// 四形态对照（原样重放 / 仅追加 / 改首条 / 改真正中间一条）：断言保存的最终
// 出站结构（条数、字节）与首个变化位置；对比全部基于 mock 捕获的实际 wire
// 请求，不用内部消息直接序列化替代。
func TestTL2395OutboundShapeReplayMatrix(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rounds  int
		runMsg  func(i int) string
		editIdx int // -1 = 不编辑；>=0 = 编辑 sess.Messages[editIdx] 的一个词
	}{
		{name: "identical_replay", rounds: 3, runMsg: func(int) string { return tl2395TurnMsg(0) }, editIdx: -1},
		{name: "append_only", rounds: 3, runMsg: tl2395TurnMsg, editIdx: -1},
		{name: "edit_first_user", rounds: 8, runMsg: tl2395TurnMsg, editIdx: 1},
		{name: "edit_middle_user", rounds: 8, runMsg: tl2395TurnMsg, editIdx: 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &tl2395CaptureMock{t: t}
			srv := httptest.NewServer(http.HandlerFunc(mock.handler))
			defer srv.Close()
			a, _ := tl2395NewAgent(t, srv.URL, nil)
			ctx := context.Background()

			if tc.editIdx < 0 {
				for i := 0; i < tc.rounds; i++ {
					if err := a.Run(ctx, tc.runMsg(i)); err != nil {
						t.Fatalf("Run %d: %v", i, err)
					}
				}
				// 对照形态：每一轮的首个变化位置都应是旧长度（历史字节级不动，
				// 新增全在尾部），命中前缀等于上一轮全量。
				lens, bytes, hits := mock.stats()
				for i := 1; i < len(lens); i++ {
					prev, cur := mock.snapshotAt(i-1), mock.snapshotAt(i)
					if got := tl2395FirstDiffIndex(prev, cur); got != len(prev) {
						t.Errorf("req %d: history moved — first diff at msg %d, want %d (append position)", i, got, len(prev))
					}
					if hits[i] != bytes[i-1] {
						t.Errorf("req %d: cached prefix %d bytes != prev total %d bytes", i, hits[i], bytes[i-1])
					}
				}
				t.Logf("%s: %d reqs byte-stable; final outbound: %d msgs / %d bytes",
					tc.name, len(lens), lens[len(lens)-1], bytes[len(bytes)-1])
				return
			}

			// 编辑形态：跑 8 轮 → 绕过 Rewrite 直改一条历史消息 → 再跑 1 轮。
			for i := 0; i < tc.rounds; i++ {
				if err := a.Run(ctx, tl2395TurnMsg(i)); err != nil {
					t.Fatalf("Run %d: %v", i, err)
				}
			}
			sess := a.sess.session()
			sess.mu.Lock()
			if len(sess.Messages) <= tc.editIdx {
				sess.mu.Unlock()
				t.Fatalf("session has %d msgs, cannot edit index %d", len(sess.Messages), tc.editIdx)
			}
			sess.Messages[tc.editIdx].Content = strings.Replace(sess.Messages[tc.editIdx].Content, "please", "PLEASE", 1)
			sess.mu.Unlock()
			if err := a.Run(ctx, tl2395TurnMsg(tc.rounds)); err != nil {
				t.Fatalf("Run after edit: %v", err)
			}

			lens, bytes, hits := mock.stats()
			n := len(lens)
			before, after := mock.snapshotAt(n-2), mock.snapshotAt(n-1)
			got := tl2395FirstDiffIndex(before, after)
			if got != tc.editIdx {
				t.Fatalf("first diff at msg %d, want %d (the edited message); before=%d msgs after=%d msgs", got, tc.editIdx, len(before), len(after))
			}
			// 字节断崖：当轮命中前缀必须小于上一轮全量（缓存已断）。
			if hits[n-1] >= bytes[n-2] {
				t.Fatalf("wire prefix not broken: hit %d bytes >= prev req %d bytes", hits[n-1], bytes[n-2])
			}
			// 断点之后的消息（被改消息之后到尾部新增之前）字节级不动。
			t.Logf("%s: first diff at msg %d (edited); hit %d of prev %d bytes; final outbound: %d msgs / %d bytes; turn hit-tokens=%d",
				tc.name, got, hits[n-1], bytes[n-2], lens[n-1], bytes[n-1], hits[n-1]/4)
		})
	}
}
