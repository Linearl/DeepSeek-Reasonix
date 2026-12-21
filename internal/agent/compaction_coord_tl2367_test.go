package agent

// tl2367 — 投影预防②：协调本地精简（Diet）与模型压缩，禁止旧摘要覆盖新会话内容。
//
// 依据《投影失效与分段压缩-根因诊断-20261219》§4.3/§4.4：
//
//   竞态①（费用浪费）：已保存的超窗会话同时触发本地精简与模型压缩。本地
//   已回窗后模型仍发出 3 段+1 合并，旧覆盖边界 1,314 超出精简后的 855 条，
//   提交失败全部作废——白烧。
//   竞态②（正确性损害）：合并期间改写已折叠正文后，重取快照（rebase）把
//   计划时的 canonical 基准/投影版本/代次全部刷新成当前值，最终 CAS 拿
//   「rebase 时刻的快照」与「提交时刻的快照」互证——两份都是刷新后的——
//   旧摘要通过提交，覆盖在已被改写的正文上。
//
// 本文件先落竞态夹具与红证（旧实现在反例上失败），修复（提交 2）后转绿。
// 时序敏感路径每种连续三次（20261216 用户拍板的偶发类验收口径）。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"os"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/testenv"
	"reasonix/internal/tool"
)

// tl2367Window 是诊断 §4.3 隔离样本的窗口：360,000。
const tl2367Window = 360_000

// tl2367OverflowSessionOnDisk 落盘诊断 §4.3 形态的超窗会话：2,002 条纯文本
// 消息、每条约 252 token（4 chars/token 的 cold 估算尺），合计约 50 万 token
// ——远超硬顶（窗口-256），diet 的 60% 折叠预算（216,000）恰好留下约 855
// 条。无投影、无可信低位读数（从不注入 conversation usage）。
func tl2367OverflowSessionOnDisk(t *testing.T, dir, name string) string {
	t.Helper()
	path := dir + string(os.PathSeparator) + name
	sess := NewSession("sys")
	big := strings.Repeat("word ", 202) // ~1010 chars ≈ 252 tokens
	for i := 0; i < 2002; i++ {
		role := provider.RoleUser
		if i%2 == 1 {
			role = provider.RoleAssistant
		}
		sess.Add(provider.Message{Role: role, Content: fmt.Sprintf("round-%04d %s", i, big)})
	}
	if err := sess.Save(path); err != nil {
		t.Fatalf("persist overflow fixture: %v", err)
	}
	return path
}

// tl2367Agent 在磁盘会话上构造诊断形态的 agent：窗口 360,000、无投影、
// 无可信读数。prov 注入调用方自选的 stub。
func tl2367Agent(t *testing.T, prov provider.Provider, path string) *Agent {
	t.Helper()
	s, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	a := New(prov, tool.NewRegistry(), s, Options{
		ContextWindow: tl2367Window,
		CompactRatio:  0.80,
		RecentKeep:    2,
		ArchiveDir:    testenv.RobustTempDir(t),
	}, event.Discard)
	a.BindSessionPath(path, false)
	if got := a.estimatedVisibleRequestTokens(a.sess.conversation.Snapshot()); got < a.hardInputCeiling() {
		t.Fatalf("fixture setup: overflow estimate %d must exceed the hard ceiling %d", got, a.hardInputCeiling())
	}
	return a
}

// tl2367StubProvider 记录每个请求并按脚本延迟；onRequest 在每次请求前同步
// 回调（注入点：竞态屏障与改写注入都挂这里）。errHook 非 nil 且返回错误时
// 本请求以该错误失败（取消/传输断开形态注入）。
type tl2367StubProvider struct {
	mu        sync.Mutex
	delay     time.Duration
	onRequest func(n int, req provider.Request)
	errHook   func(n int, req provider.Request) error
	requests  []provider.Request
}

func (p *tl2367StubProvider) Name() string { return "tl2367-stub" }

func (p *tl2367StubProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return provider.ContextBudgetPolicy{
		WindowMode: provider.ContextWindowShared, AutoOutputTokens: 8192,
		MaxOutputTokens: 8192, LimitMode: provider.OutputLimitOmitWhenSafe,
	}
}

func (p *tl2367StubProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	cp := req
	cp.Messages = append([]provider.Message(nil), req.Messages...)
	n := len(p.requests)
	p.requests = append(p.requests, cp)
	hook := p.onRequest
	errHook := p.errHook
	p.mu.Unlock()
	if hook != nil {
		hook(n, req)
	}
	if errHook != nil {
		if err := errHook(n, req); err != nil {
			ch := make(chan provider.Chunk, 2)
			ch <- provider.Chunk{Type: provider.ChunkError, Err: err}
			close(ch)
			return ch, nil
		}
	}
	if p.delay > 0 {
		time.Sleep(p.delay)
	}
	ch := make(chan provider.Chunk, 4)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: "- goal: keep going\n- pending: continue"}
	ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: &provider.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12, RequestCount: 1}}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func (p *tl2367StubProvider) recorded() []provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.Request(nil), p.requests...)
}

// tl2367CanonicalLen 读当前主记录条数（diet 落地 = 变短）。
func tl2367CanonicalLen(a *Agent) int {
	return len(a.sess.conversation.Snapshot())
}

// tl2367WaitCanonicalBelow 轮询主记录缩短到 limit 以下（diet 落地信号）。
func tl2367WaitCanonicalBelow(t *testing.T, a *Agent, limit int, bound time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if tl2367CanonicalLen(a) <= limit {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// TestTL2367DietDeferredWhileCompactionInFlight 钉竞态①的修复语义：压缩
// 事务在飞（持有改写权）时，diet 必须延后到改写权空闲后重判——不允许在
// 压缩对主记录规划的窗口内并发改写主记录。旧实现 diet 后台 goroutine 不经
// 任何协调直接改写，模型按旧主记录规划的 3 段+1 合并全部作废（诊断 §4.3
// 第一行读数）。修复后：diet 与压缩在改写权上串行，压缩先完成回窗，diet
// 重判为已回窗不再动手——摘要请求没有作废，投影安装成功。
func TestTL2367DietDeferredWhileCompactionInFlight(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			path := tl2367OverflowSessionOnDisk(t, dir, "race.jsonl")
			p := &tl2367StubProvider{delay: 100 * time.Millisecond}
			a := tl2367Agent(t, p, path)

			before := tl2367CanonicalLen(a)
			// 注入：第一个摘要请求发出时等待 diet 落地信号（旧实现下 diet
			// 并发改写主记录；修复后 diet 被延后、主记录不动）。等待上界
			// 3s——旧实现 diet 秒级落地必能等到，修复后白等 3s 后继续。
			firstWaitDone := false
			p.mu.Lock()
			p.onRequest = func(n int, _ provider.Request) {
				if n == 0 && !firstWaitDone {
					firstWaitDone = true
					tl2367WaitCanonicalBelow(t, a, before-100, 3*time.Second)
				}
			}
			p.mu.Unlock()

			// 诊断入口：observeProjectionFallback 在超窗无投影形态下 kick
			// diet，与 PrepareContext 的压缩事务并发。
			a.observeProjectionFallback(a.hardInputCeiling() + 1)
			if !a.sess.dietPending.Load() {
				t.Fatal("fixture: the overflow kick must arm the diet")
			}

			err := a.PrepareContext(context.Background())
			if err != nil {
				t.Fatalf("prepare: %v", err)
			}
			if !waitForDietSettled1114(t, a) {
				t.Fatal("overflow diet never settled")
			}

			a.sess.compactionMu.Lock()
			st := a.sess.compactionState
			a.sess.compactionMu.Unlock()
			if st.LastReceipt == nil || st.LastReceipt.Status != "applied" {
				t.Fatalf("run %d: the compaction pass was voided by the concurrent diet (receipt=%+v) — summary spend wasted", run, st.LastReceipt)
			}
			if st.Projection.ProjectionVersion == 0 {
				t.Fatalf("run %d: no projection installed after the pass", run)
			}
			// 改写权串行的直接证据：摘要请求进行窗口内主记录没有被 diet
			// 改写（第一个请求的注入等待在修复后注定超时——diet 排队在
			// 改写权之后，且压缩完成回窗后重判不再动手）。
			if st.Projection.CoveredCount == 0 {
				t.Fatalf("run %d: installed projection must cover the folded prefix", run)
			}
		})
	}
}

// TestTL2367LocalDietFirstCompletesZeroSummaryRequests 钉验收矩阵「新例强制
// 本地先结束且已回窗，摘要调用为 0」：diet 先持有改写权改写主记录，随后
// 到达的自动压缩排队拿到改写权后重读重估——已回窗即结束，零摘要请求。
// 旧实现 diet 不持有改写权，Prepare 不排队、按改写前的旧读数（50 万 token）
// 规划压缩——白烧整轮。
func TestTL2367LocalDietFirstCompletesZeroSummaryRequests(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			path := tl2367OverflowSessionOnDisk(t, dir, "first.jsonl")
			p := &tl2367StubProvider{}
			a := tl2367Agent(t, p, path)
			before := tl2367CanonicalLen(a)

			a.observeProjectionFallback(a.hardInputCeiling() + 1)
			if !waitForDietSettled1114(t, a) {
				t.Fatal("overflow diet never settled")
			}
			dieted := tl2367CanonicalLen(a)
			if dieted >= before {
				t.Fatalf("run %d: fixture drift — the diet did not shrink the canonical (%d -> %d)", run, before, dieted)
			}
			if after := estimateProjectionTokens(a.sess.conversation.Snapshot()); after >= a.hardInputCeiling() {
				t.Fatalf("run %d: dieted estimate %d must sit below the hard ceiling %d", run, after, a.hardInputCeiling())
			}

			if err := a.PrepareContext(context.Background()); err != nil {
				t.Fatalf("prepare: %v", err)
			}
			if got := len(p.recorded()); got != 0 {
				t.Fatalf("run %d: the window already recovered locally — %d summary requests must be 0", run, got)
			}
		})
	}
}

// tl2367MidsizeSession 构造可单发压缩的中型会话（可折叠、远小于窗口），
// 供 CAS 竞态注入：合并完成后、提交前后对 canonical 动手。
func tl2367MidsizeSession(t *testing.T, dir, name string) string {
	t.Helper()
	path := dir + string(os.PathSeparator) + name
	sess := NewSession("sys")
	mid := strings.Repeat("word ", 120) // ~300 tokens
	for i := 0; i < 40; i++ {
		role := provider.RoleUser
		if i%2 == 1 {
			role = provider.RoleAssistant
		}
		sess.Add(provider.Message{Role: role, Content: fmt.Sprintf("memo-%03d %s", i, mid)})
	}
	if err := sess.Save(path); err != nil {
		t.Fatalf("persist midsize fixture: %v", err)
	}
	return path
}

// tl2367CASAgent 构造小型窗口让中型会话必然触发一次折叠 pass。
func tl2367CASAgent(t *testing.T, prov provider.Provider, path string) *Agent {
	t.Helper()
	s, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	a := New(prov, tool.NewRegistry(), s, Options{
		ContextWindow: 6_000,
		CompactRatio:  0.80,
		RecentKeep:    2,
		ArchiveDir:    testenv.RobustTempDir(t),
	}, event.Discard)
	a.BindSessionPath(path, false)
	return a
}

// TestTL2367FoldedRegionRewriteMustNotInstallStaleDigest 钉竞态②（诊断 §4.4
// 注入反例）：合并期间改写已折叠正文（同长度替换、绕过写入漏斗的漏网写入
// 者），旧实现 rebase 把计划基准刷成改写后的快照再与提交时刻快照互证——
// 旧摘要错误安装、新事实对模型不可见。修复后：CAS 以计划基准验证「已折叠
// 前缀逐字节一致」，改写即 stale——安装数为 0，下一次请求可见新事实。
func TestTL2367FoldedRegionRewriteMustNotInstallStaleDigest(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			path := tl2367MidsizeSession(t, dir, "rewrite.jsonl")
			p := &tl2367StubProvider{}
			a := tl2367CASAgent(t, p, path)

			planVersion := func() uint64 {
				a.sess.compactionMu.Lock()
				defer a.sess.compactionMu.Unlock()
				return a.sess.compactionState.Projection.ProjectionVersion
			}()
			injected := false
			p.mu.Lock()
			p.onRequest = func(n int, _ provider.Request) {
				// 摘要请求（n==0）返回后、提交前：改写已折叠区第 3 条
				// （折叠必覆盖它——RecentKeep=2 只保尾部）。同长度替换，
				// transcriptVersion 在 Add 版本号之外手动 bump 模拟漏网
				// 写入者的重写形态。
				if n == 0 && !injected {
					injected = true
					s := a.sess.conversation
					s.mu.Lock()
					s.Messages[3].Content = "memo-003 REWRITTEN-BY-OUTSIDE-WRITER " + strings.Repeat("word ", 119)
					s.version++
					s.mu.Unlock()
				}
			}
			p.mu.Unlock()

			if err := a.PrepareContext(context.Background()); err != nil {
				t.Fatalf("prepare: %v", err)
			}
			gotVersion := func() uint64 {
				a.sess.compactionMu.Lock()
				defer a.sess.compactionMu.Unlock()
				return a.sess.compactionState.Projection.ProjectionVersion
			}()
			if gotVersion != planVersion {
				t.Fatalf("run %d: a stale digest was installed over a rewritten folded region (projection %d -> %d)", run, planVersion, gotVersion)
			}
			// 下一次请求可见新事实：旧摘要安装数为 0（投影版本未动）⇒ 下一
			// 请求从主记录/降级视图服务——改写事实必须原样留在主记录里（未被
			// 摘要吞掉）。midsize 夹具在硬顶之上时视图走 tl719 限尾降级，改写
			// 槽位可能不在尾窗内——所以直接钉主记录与投影缺失两个事实。
			canonicalText := strings.Join(func() []string {
				out := []string{}
				for _, m := range a.sess.conversation.Snapshot() {
					out = append(out, m.Content)
				}
				return out
			}(), "\n")
			if !strings.Contains(canonicalText, "REWRITTEN-BY-OUTSIDE-WRITER") {
				t.Fatalf("run %d: the rewritten fact vanished from the canonical transcript", run)
			}
		})
	}
}

// TestTL2367PureAppendBeforeCommitKeepsSummaryAndNewTail 是修复的对偶绿面
// （诊断 §4.4.1 对照组）：提交前纯尾部追加不能误杀——旧摘要仍覆盖原前缀，
// 新尾部恰好出现一次、旧段不被重放。合法系统前缀规则沿用。
func TestTL2367PureAppendBeforeCommitKeepsSummaryAndNewTail(t *testing.T) {
	const appendBody = "APPENDED-AFTER-PLAN-TAIL-FACT"
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			path := tl2367MidsizeSession(t, dir, "append.jsonl")
			p := &tl2367StubProvider{}
			a := tl2367CASAgent(t, p, path)

			planVersion := func() uint64 {
				a.sess.compactionMu.Lock()
				defer a.sess.compactionMu.Unlock()
				return a.sess.compactionState.Projection.ProjectionVersion
			}()
			injected := false
			p.mu.Lock()
			p.onRequest = func(n int, _ provider.Request) {
				if n == 0 && !injected {
					injected = true
					// 纯追加：不碰已折叠前缀，只加尾部一条（漏网写入者形态）。
					a.sess.conversation.Add(provider.Message{Role: provider.RoleUser, Content: appendBody})
				}
			}
			p.mu.Unlock()

			if err := a.PrepareContext(context.Background()); err != nil {
				t.Fatalf("prepare: %v", err)
			}
			gotVersion := func() uint64 {
				a.sess.compactionMu.Lock()
				defer a.sess.compactionMu.Unlock()
				return a.sess.compactionState.Projection.ProjectionVersion
			}()
			if gotVersion == planVersion {
				t.Fatalf("run %d: a pure append must not void the pass, but nothing was installed", run)
			}
			var summaryCount, tailCount int
			for _, m := range a.modelVisibleMessages() {
				if isCompactionSummary(m) {
					summaryCount++
				}
				if strings.Contains(m.Content, appendBody) {
					tailCount++
				}
			}
			if summaryCount == 0 {
				t.Fatalf("run %d: the installed view lost its summary", run)
			}
			if tailCount != 1 {
				t.Fatalf("run %d: the appended tail must appear exactly once, got %d", run, tailCount)
			}
		})
	}
}
