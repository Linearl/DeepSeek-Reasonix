package agent

// tl2368 分段压缩保底①：按实际折叠区间统一规划，消除跨轮重复切分与漏段。
//
// 依据=投影失效与分段压缩-根因诊断-20261219 §3.2/§3.3：自动压力与 mustFree
// 手动道先用「单发安全前缀」收窄折叠区，分段道只能看见局部——每轮从最小档
// 重切、同一折叠区被多轮分别规划（手动 3 轮 12 段+3 合并；压力 2 轮后转裁剪，
// 17 个标记既未送摘要也未留在视图）。
//
// 修法=规划位点先判「是否需要压缩」，再判「能否安全单发」；不能单发时本次
// 完整折叠区一次交给 session_extract 的阶梯规划/并发池/合并函数。能单发时
// 缓存优先行为原样（fullSend/单发 rung/收窄语义不动）。
//
// 夹具（任务书）：tokenFold(68) 等价——68 条带唯一标记大消息穿插短消息共
// 138 条；共享窗 1,000,000、输出预算 8,192、触发比 0.8、并发 4、空工具与
// 20 工具各一组。模拟摘要短且可追踪：回声请求内的标记列表，最终合并摘要
// 因此携带全部被折标记——「由最终生效的摘要代表」可逐条核实，不靠「曾经
// 发送过」。
//
// 破坏即红对偶：恢复单发前缀收窄（本件修的反向）→ 两真实入口用例红（跨轮
// 重切回归 12+ 段/多轮/裁剪回执）；移除逐请求安全检查（preFoldSummaryInput
// admission）→ 巨型单元用例红（超窗请求出门、明确失败形态消失）。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2368EchoProvider 记录每个请求并回声其携带的标记列表：fragment 请求回
// "FRAG[...]"、合并请求回 "FINAL[...]"、单发 rung 回 "SINGLE[...]"。摘要短
// （68 标记 ≈800 chars）且来源可追踪——最终安装摘要里的标记必然来自合并
// 请求收到的 fragment digest。
type tl2368EchoProvider struct {
	mu       sync.Mutex
	window   int
	calls    int
	requests []provider.Request
}

func (p *tl2368EchoProvider) Name() string { return "tl2368-echo" }

func (p *tl2368EchoProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return provider.ContextBudgetPolicy{
		WindowMode: provider.ContextWindowShared, AutoOutputTokens: 8192,
		MaxOutputTokens: 8192, LimitMode: provider.OutputLimitOmitWhenSafe,
	}
}

func (p *tl2368EchoProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	cp := req
	cp.Messages = append([]provider.Message(nil), req.Messages...)
	p.requests = append(p.requests, cp)
	p.calls++
	markers := tl2368MarkersIn(req)
	var lead string
	switch {
	case requestContains(req, fragmentBriefingLead):
		lead = "FRAG"
	case requestContains(req, mergeBriefingLead):
		lead = "FINAL"
	default:
		lead = "SINGLE"
	}
	text := lead + "[" + strings.Join(markers, ",") + "]"
	p.mu.Unlock()
	ch := make(chan provider.Chunk, 4)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: text}
	ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: &provider.Usage{
		PromptTokens: 10, CompletionTokens: 32, TotalTokens: 42, RequestCount: 1,
	}}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func (p *tl2368EchoProvider) recorded() []provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.Request(nil), p.requests...)
}

// tl2368MarkersIn 按请求出现顺序收集去重标记。
func tl2368MarkersIn(req provider.Request) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 68)
	for _, m := range req.Messages {
		for i := 0; i < 68; i++ {
			k := fmt.Sprintf("rxmarker%03d", i)
			if !seen[k] && strings.Contains(m.Content, k) {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// tl2368EventRecorder 收集压缩事件：CompactionStarted 计数=一次操作的折叠
// 轮数（compactionSessionPass 成功后复位，不能作操作级读数——任务 1021）。
type tl2368EventRecorder struct {
	mu      sync.Mutex
	started int
	doneOps []string // outcome 值序列（succeeded/aborted/failed…）
}

func (r *tl2368EventRecorder) sink() event.Sink {
	return event.FuncSink(func(e event.Event) {
		if e.Kind != event.CompactionStarted && e.Kind != event.CompactionDone {
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if e.Kind == event.CompactionStarted {
			r.started++
		} else {
			r.doneOps = append(r.doneOps, e.Compaction.Outcome)
		}
	})
}

func (r *tl2368EventRecorder) rounds() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started
}

// tl2368Agent 构造挂事件汇的 agent；tools>0 挂 20 个 schema 膨胀工具（r3 面积）。
func tl2368Agent(t *testing.T, prov provider.Provider, sess *Session, window, tools int, sink event.Sink) *Agent {
	t.Helper()
	reg := tool.NewRegistry()
	for i := range tools {
		reg.Add(r3BloatTool{name: string(rune('a'+i)) + "_filler_tool"})
	}
	a := New(prov, reg, sess, Options{
		ContextWindow: window, CompactRatio: 0.8, RecentKeep: 2,
		ArchiveDir: t.TempDir(),
	}, sink)
	a.compactionParallel = true // 验收口径：并发 4
	return a
}

// tl2368FixtureSession 造任务书夹具：sys + standing + 68×（带唯一标记的
// ≈50K-token 大消息 + 短消息）= 138 条 ≈3.4M tokens。
func tl2368FixtureSession(t *testing.T, prov provider.Provider, window, tools int) (*Agent, *Session, *tl2368EventRecorder) {
	t.Helper()
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "standing constraint"})
	for i, m := range tokenFold(68) {
		m.Role = provider.RoleAssistant
		m.Content = fmt.Sprintf("rxmarker%03d-", i) + m.Content
		sess.Add(m)
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "continue"})
	}
	rec := &tl2368EventRecorder{}
	a := tl2368Agent(t, prov, sess, window, tools, rec.sink())
	return a, sess, rec
}

// tl2368Readings 汇总一次操作的 wire 读数与覆盖面。
type tl2368Readings struct {
	fragments, merges int
	singles           int
	rounds            int
	missing           []int // 既不在最终摘要也不在视图的标记
	viewMarkers       []int
	digestMarkers     int
	receipt           string
}

func tl2368Observe(a *Agent, prov *tl2368EchoProvider, rec *tl2368EventRecorder) tl2368Readings {
	r := tl2368Readings{}
	reqs := prov.recorded()
	r.fragments = len(r3FragmentRequests(reqs))
	r.merges = len(r3MergeRequests(reqs))
	r.singles = singleRungRequestCount(reqs)
	r.rounds = rec.rounds()
	if rec := a.sess.compactionState.LastReceipt; rec != nil {
		r.receipt = rec.Status + "/" + rec.Action
	}
	digest := latestDigest(a.sess.compactionState.Projection.Messages)
	view := a.modelVisibleMessages()
	for i := 0; i < 68; i++ {
		k := fmt.Sprintf("rxmarker%03d", i)
		inDigest := strings.Contains(digest, k)
		// 「逐字保留」只数非摘要消息——canonical 全量摘要副本本身在视图里，
		// 其文本（回声摘要）含全部被折标记，混数会把「由摘要代表」误判成
		// 「原文保留」。
		inView := false
		for _, m := range view {
			if isCompactionSummary(m) {
				continue
			}
			if strings.Contains(m.Content, k) {
				inView = true
				break
			}
		}
		if inDigest {
			r.digestMarkers++
		}
		if inView {
			r.viewMarkers = append(r.viewMarkers, i)
		}
		if !inDigest && !inView {
			r.missing = append(r.missing, i)
		}
	}
	return r
}

// tl2368AssertSingleOperation 先落读数行（红绿两态都留证据）再断言一次操作
// =一轮折叠+一次最终合并+完整覆盖。
func tl2368AssertSingleOperation(t *testing.T, a *Agent, prov *tl2368EchoProvider, rec *tl2368EventRecorder, label string) {
	t.Helper()
	r := tl2368Observe(a, prov, rec)
	t.Logf("DIAG tl2368 %s rounds=%d fragments=%d merges=%d singles=%d receipt=%s digestMarkers=%d viewMarkers=%d missing=%v",
		label, r.rounds, r.fragments, r.merges, r.singles, r.receipt, r.digestMarkers, len(r.viewMarkers), r.missing)
	if r.rounds != 1 {
		t.Fatalf("%s: fold rounds = %d, want 1 — 跨轮重复切分（诊断旧实现手动 3 轮/压力 2 轮）", label, r.rounds)
	}
	if r.fragments < 5 || r.fragments > 9 {
		t.Fatalf("%s: segment requests = %d, want 5–9 (整次累计；诊断旧实现 12/8 即红)", label, r.fragments)
	}
	if r.merges != 1 {
		t.Fatalf("%s: merge requests = %d, want exactly 1 final merge (诊断旧实现 3/2 即红)", label, r.merges)
	}
	if r.singles != 0 {
		t.Fatalf("%s: single-rung request shapes = %d, want 0 — 超窗 fold 直进分段，单发 rung 不应出门", label, r.singles)
	}
	if rec := a.sess.compactionState.LastReceipt; rec == nil || rec.Status != "applied" || rec.Action != "summary" {
		t.Fatalf("%s: receipt = %s, want applied/summary — 不得靠 truncate 过线", label, r.receipt)
	}
	if len(r.missing) > 0 {
		t.Fatalf("%s: markers neither summarized nor kept in view = %v — 漏段（诊断形态：36–52 未送摘要也未留视图）", label, r.missing)
	}
	// 可追踪性：视图外的标记必须由【最终生效的摘要】代表——digest 里数一遍。
	if r.digestMarkers+len(r.viewMarkers) < 68 {
		t.Fatalf("%s: digest markers = %d + view markers = %d < 68 — 覆盖面不足", label, r.digestMarkers, len(r.viewMarkers))
	}
	// 保护尾部不参加摘要：留在视图里的标记不得出现在任何 fragment 请求。
	for _, req := range r3FragmentRequests(prov.recorded()) {
		for _, i := range r.viewMarkers {
			if requestContains(req, fmt.Sprintf("rxmarker%03d", i)) {
				t.Fatalf("%s: protected-tail marker rxmarker%03d entered a fragment request — 尾部参加了摘要", label, i)
			}
		}
	}
}

// 验收主组①（手动 CompactNow）：整次操作一轮完成、5–9 段、一次最终合并、
// 回执 summary、68 标记无缺。空工具与 20 工具各跑一组。
func TestTl2368CompactNowSingleOperation(t *testing.T) {
	const window = 1_000_000
	for _, tools := range []int{0, 20} {
		prov := &tl2368EchoProvider{window: window}
		a, _, rec := tl2368FixtureSession(t, prov, window, tools)
		if err := a.CompactNow(context.Background(), ""); err != nil {
			t.Fatalf("tools=%d: CompactNow = %v", tools, err)
		}
		tl2368AssertSingleOperation(t, a, prov, rec, fmt.Sprintf("manual/tools=%d", tools))
	}
}

// 验收主组②（自动压力 PrepareContext）：同上一轮完成；诊断的漏段形态
// （36–52 既未送摘要也未留视图）与 truncate 回执必须消失。
func TestTl2368PrepareContextSingleOperation(t *testing.T) {
	const window = 1_000_000
	for _, tools := range []int{0, 20} {
		prov := &tl2368EchoProvider{window: window}
		a, _, rec := tl2368FixtureSession(t, prov, window, tools)
		if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
			t.Fatalf("tools=%d: PrepareContext = %v", tools, err)
		}
		tl2368AssertSingleOperation(t, a, prov, rec, fmt.Sprintf("pressure/tools=%d", tools))
		// 特别检查诊断点名的零起算 36–52（漏段高发区）。
		r := tl2368Observe(a, prov, rec)
		for i := 36; i <= 52; i++ {
			for _, m := range r.missing {
				if m == i {
					t.Fatalf("tools=%d: marker %d in the diagnostic missing band is lost", tools, i)
				}
			}
		}
	}
}

// 验收主组③（直接切分）：完整折叠区一次交阶梯 = 5–9 段 + 一次最终合并；
// 同范围（前 54 条大消息+相邻短消息）≈6 段 + 1 合并（诊断对照：旧入口
// 同范围 15 次）。
func TestTl2368DirectSplitWholeRegion(t *testing.T) {
	const window = 1_000_000
	for _, nt := range []int{68, 54} {
		for _, tools := range []int{0, 20} {
			prov := &tl2368EchoProvider{window: window}
			a, sess, _ := tl2368FixtureSession(t, prov, window, tools)
			fold := sess.Messages[1 : 1+nt*2] // standing + nt×(大+短)
			if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err != nil {
				t.Fatalf("nt=%d tools=%d: chunkedFoldSummary = %v", nt, tools, err)
			}
			reqs := prov.recorded()
			frags := len(r3FragmentRequests(reqs))
			merges := len(r3MergeRequests(reqs))
			wantMin, wantMax := 5, 9
			if nt == 54 {
				wantMin, wantMax = 4, 8 // ≈2.7M tokens：约 6 段（诊断读数 6+1）
			}
			if frags < wantMin || frags > wantMax {
				t.Fatalf("nt=%d tools=%d: fragment requests = %d, want %d–%d", nt, tools, frags, wantMin, wantMax)
			}
			if merges != 1 {
				t.Fatalf("nt=%d tools=%d: merge requests = %d, want 1", nt, tools, merges)
			}
		}
	}
}

// tl2368Units 造 n 条 ≈tokensTotal/n tokens 的单元消息（ASCII，cold 尺）。
func tl2368Units(n, tokensTotal int) []provider.Message {
	words := max(1, tokensTotal/n/5*4) // "word " 5 chars ≈ 1.25 cold tokens → words ≈ tokens/1.25
	msgs := make([]provider.Message, 0, n)
	for i := 0; i < n; i++ {
		msgs = append(msgs, provider.Message{Role: provider.RoleUser, Content: strings.Repeat("word ", words)})
	}
	return msgs
}

// 回归组（诊断 §3.1 隔离对照表）：300/800/3,000 单元 × 0/20 工具的直接切分
// 段数不回退——~900K→4±1（不得回 17 段），3.38M→7±1；初切后 digest-ceiling
// 二次切分不得再增段。
func TestTl2368RegressionUnitSplits(t *testing.T) {
	const window = 1_000_000
	cases := []struct {
		units, tokens    int
		wantMin, wantMax int
	}{
		{300, 900_600, 3, 6},
		{800, 901_600, 3, 6},
		{3000, 3_381_000, 5, 9},
	}
	for _, tools := range []int{0, 20} {
		for _, tc := range cases {
			prov := &tl2368EchoProvider{window: window}
			a, _, _ := tl2368FixtureSession(t, prov, window, tools)
			fold := tl2368Units(tc.units, tc.tokens)
			chunks := a.splitExtractChunks(fold, extractChunkOverlapTokens, a.extractChunkSizes())
			if len(chunks) < tc.wantMin || len(chunks) > tc.wantMax {
				t.Fatalf("tools=%d units=%d: initial split = %d chunks, want %d–%d (800 单元回 17 段即红)", tools, tc.units, len(chunks), tc.wantMin, tc.wantMax)
			}
			if bounded := a.splitChunksToDigestCeiling(chunks); len(bounded) != len(chunks) {
				t.Fatalf("tools=%d units=%d: digest-ceiling second split %d→%d — the ladder must stand alone at these sizes", tools, tc.units, len(chunks), len(bounded))
			}
		}
	}
}

// 回归组：≈709K 且可单发者保持单发——一次真实入口成功、零分段请求（缓存
// 优先行为原样）。
func TestTl2368SingleShotStillFirst(t *testing.T) {
	const window = 1_000_000
	prov := &tl2368EchoProvider{window: window}
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "standing constraint"})
	for i, m := range tokenFold(14) { // 14×50K ≈ 709K（含短消息与 standing）
		m.Role = provider.RoleAssistant
		m.Content = fmt.Sprintf("rxmarker%03d-", i) + m.Content
		sess.Add(m)
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "continue"})
	}
	a := segmentAgent(t, prov, sess, window)
	a.compactionParallel = true
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow = %v", err)
	}
	reqs := prov.recorded()
	if frags := len(r3FragmentRequests(reqs)); frags != 0 {
		t.Fatalf("fragment requests = %d, want 0 — 709K 可单发的 fold 不得进分段道", frags)
	}
	if singles := singleRungRequestCount(reqs); singles != 1 {
		t.Fatalf("single-rung shapes = %d, want exactly 1 — 单发道原样", singles)
	}
	if rec := a.sess.compactionState.LastReceipt; rec == nil || rec.Status != "applied" {
		t.Fatalf("receipt = %+v, want applied", rec)
	}
}

// 回归组：未知窗口/独立窗口按原策略——无切分尺即无分段规划，单发出门，
// provider 溢出有道兜底；不套用 5–9 段目标。
func TestTl2368WindowModesKeepOriginalPolicy(t *testing.T) {
	build := func(t *testing.T, policy provider.ContextBudgetPolicy, optsWindow, largeMessages int) (*Agent, *unknownWindowEcho) {
		prov := &unknownWindowEcho{tl2368EchoProvider{window: 1_000_000}, policy}
		sess := NewSession("sys")
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "standing constraint"})
		for i := 0; i < largeMessages; i++ {
			m := tokenFold(1)[0]
			m.Role = provider.RoleAssistant
			m.Content = fmt.Sprintf("rxmarker%03d-", i) + m.Content
			sess.Add(m)
			sess.Add(provider.Message{Role: provider.RoleUser, Content: "continue"})
		}
		a := New(prov, tool.NewRegistry(), sess, Options{
			ContextWindow: optsWindow, CompactRatio: 0.8, RecentKeep: 2,
			ArchiveDir: t.TempDir(),
		}, event.Discard)
		a.compactionParallel = true
		return a, prov
	}
	t.Run("unknown-window", func(t *testing.T) {
		// 未知窗口：无尺即无规划——1M token fold 也原样单发出门（provider
		// 溢出自有道兜底，本桩正常回声故直接落地）。
		a, prov := build(t, provider.ContextBudgetPolicy{WindowMode: provider.ContextWindowShared, AutoOutputTokens: 8192, MaxOutputTokens: 8192, LimitMode: provider.OutputLimitOmitWhenSafe}, 0, 20)
		if err := a.CompactNow(context.Background(), ""); err != nil {
			t.Fatalf("CompactNow = %v", err)
		}
		if frags := len(r3FragmentRequests(prov.recorded())); frags != 0 {
			t.Fatalf("fragment requests = %d on an unknown window — 无尺不规划，原策略单发", frags)
		}
	})
	t.Run("independent-window", func(t *testing.T) {
		// 独立窗原策略：无 safe 前缀收窄、无段预算；可单发的 fold（≈500K < 窗）
		// 全量单发出门。fold>窗口的独立窗本来就分段（oversizedFold 不区分窗口
		// 模式——现行策略，红证第一轮实测 4 段），不属本件改动面。
		a, prov := build(t, provider.ContextBudgetPolicy{WindowMode: provider.ContextWindowIndependent, AutoOutputTokens: 8192, MaxOutputTokens: 8192, LimitMode: provider.OutputLimitOmitWhenSafe}, 1_000_000, 10)
		if err := a.CompactNow(context.Background(), ""); err != nil {
			t.Fatalf("CompactNow = %v", err)
		}
		if frags := len(r3FragmentRequests(prov.recorded())); frags != 0 {
			t.Fatalf("fragment requests = %d on an independent-window provider — 可单发 fold 原策略全量单发", frags)
		}
		if rec := a.sess.compactionState.LastReceipt; rec == nil || rec.Status != "applied" {
			t.Fatalf("receipt = %+v, want applied", rec)
		}
	})
}

// unknownWindowEcho 换预算策略的回声桩（未知/独立窗口形态）。
type unknownWindowEcho struct {
	tl2368EchoProvider
	policy provider.ContextBudgetPolicy
}

func (p *unknownWindowEcho) ContextBudgetPolicy() provider.ContextBudgetPolicy { return p.policy }

// 反例组（逐请求安全检查）：巨型不可分单元走有说明的降级——admission 把
// 超窗 fragment 收进预算内（elide 降级留痕），摘要落地、请求不超预算出门；
// 移除 preFoldSummaryInput 同夹具即红（请求超窗、明确失败形态被伪造成功取代）。
func TestTl2368GiantUnitExplainedDegrade(t *testing.T) {
	const window = 1_000_000
	prov := &tl2368EchoProvider{window: window}
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "standing constraint"})
	// 一条 1.2M-token 巨型原子单元（> 窗口，不可分割单元）+ 若干常规大消息。
	sess.Add(provider.Message{Role: provider.RoleUser, Content: strings.Repeat("word ", 300_000)})
	for i := 0; i < 8; i++ {
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("rxgiant%02d-", i) + strings.Repeat("word ", 40000)})
	}
	a := segmentAgent(t, prov, sess, window)
	a.compactionParallel = true
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow = %v — 巨型单元经说明性降级后仍应落地", err)
	}
	safe, enforce := a.safeSummaryPromptTokenLimit()
	if !enforce {
		t.Fatal("fixture: safe prompt limit not enforced")
	}
	for i, req := range prov.recorded() {
		if got := a.estimatedRequestTokens(req); got > safe {
			t.Fatalf("request %d carried %d tokens over the safe budget %d — 逐请求安全检查被移除（反例触发）", i, got, safe)
		}
	}
	if rec := a.sess.compactionState.LastReceipt; rec == nil || rec.Status != "applied" {
		t.Fatalf("receipt = %+v, want applied", rec)
	}
}
