package agent

// tl2369 分段压缩保底②：提交冲突后安全续跑，合并失败时明确降级并停止无效
// 重试（诊断 20261219 §4.4/§4.2）。
//
// 三类故障的红证与修复语义：
//
//   故障①（提交冲突后无续跑）：分段/合并全部完成、最后提交前发生冲突
//   （另一个维护计划推进了 generation）时，旧实现整轮作废且不留任何可复
//   用结果——下一轮重新规划后原段全部重发。修复=摘要产物在提交前就有
//   complete carry 暂存（全段 digests+已验证合并文本），提交冲突保留、
//   下一轮零请求复用，确认安装后才清场。
//
//   故障②（空列表进执行器）：carry 全部段完成且无尾部增量时，旧实现仍把
//   空 todo 送进 summarizeChunksToDigests，报 "no extract chunks to
//   summarize"。修复=无待处理段直接用已验证合并结果或只进必要的合并。
//
//   故障③（再次失效丢段）：续跑补段阶段再次撞 stale 时，旧实现的
//   summarizeChunksToDigests 失败返回 nil，restash 把本轮新完成的段一并
//   丢掉。修复=失败返回索引对齐的部分 digests，restash 只保留未完成项。
//
// 时序敏感路径每个用例 ×3（偶发验收口径，20261216 用户拍板）。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"os"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/testenv"
	"reasonix/internal/tool"
)

// tl2369SegmentedSession 落盘一个必然进分段道且低于硬顶的会话：窗口 95K
// （>64K 分段机制生效线），74 条 ×1250 tokens ≈ 92.5K token 视图——高于
// trigger（76K）低于 hard（≈94.7K），fold ≈90K > singleBudget≈82K（=safe
// 95K-8192-5%）→ planFoldSegmentation=true，完整折叠区一次交分段道
// （tl2368）。fold 超单发预算是分段道的进位前提——90K/95K 窗口下 fold 只
// 超 safe 预算（100K 窗口时 fold 86K 擦边不过，实测回归教训）。
func tl2369SegmentedSession(t *testing.T, dir, name string) string {
	t.Helper()
	path := dir + string(os.PathSeparator) + name
	sess := NewSession("sys")
	mid := strings.Repeat("word ", 1000) // 5000 chars ≈ 1250 tokens
	for i := 0; i < 74; i++ {
		role := provider.RoleUser
		if i%2 == 1 {
			role = provider.RoleAssistant
		}
		sess.Add(provider.Message{Role: role, Content: fmt.Sprintf("seg-%03d %s", i, mid)})
	}
	if err := sess.Save(path); err != nil {
		t.Fatalf("persist segmented fixture: %v", err)
	}
	return path
}

// tl2369Agent 在磁盘会话上构造分段道 agent（窗口 95K）。
func tl2369Agent(t *testing.T, prov provider.Provider, path string) *Agent {
	t.Helper()
	s, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	a := New(prov, tool.NewRegistry(), s, Options{
		ContextWindow: 95_000,
		CompactRatio:  0.80,
		RecentKeep:    2,
		ArchiveDir:    testenv.RobustTempDir(t),
	}, event.Discard)
	a.BindSessionPath(path, false)
	return a
}

// tl2369SegmentedFixture 构造 chunkedFoldSummary 直调面的 n 段会话（segmentAgent
// 串行池，script 调用顺序确定）：n 条 r3Msg ≈ n×3K tokens。
func tl2369SegmentedFixture(t *testing.T, prov provider.Provider, window, messages int) (*Agent, *Session, []provider.Message) {
	t.Helper()
	sess := NewSession("sys")
	for i := 0; i < messages; i++ {
		marker := ""
		if i == 0 {
			marker = "C0ONLYMARK"
		}
		sess.Add(r3Msg(marker))
	}
	a := segmentAgent(t, prov, sess, window)
	msgs, _ := a.sess.conversation.snapshotMessagesVersion()
	return a, sess, msgs
}

func tl2369FragmentRequests(reqs []provider.Request) []provider.Request {
	out := make([]provider.Request, 0, len(reqs))
	for _, req := range reqs {
		if requestContains(req, fragmentBriefingLead) {
			out = append(out, req)
		}
	}
	return out
}

func tl2369MergeRequests(reqs []provider.Request) []provider.Request {
	out := make([]provider.Request, 0, len(reqs))
	for _, req := range reqs {
		if requestContains(req, mergeBriefingLead) {
			out = append(out, req)
		}
	}
	return out
}

func tl2369RequestHasMarker(req provider.Request, marker string) bool {
	for _, msg := range req.Messages {
		if strings.Contains(msg.Content, marker) {
			return true
		}
	}
	return false
}

func tl2369CarryDoneCount(carry *segmentedRunCarry) int {
	done := 0
	for _, item := range carry.items {
		if item.done {
			done++
		}
	}
	return done
}

// TestTl2369CommitConflictReusesVerifiedDigest 钉故障①：分段+合并全部完成
// 后、提交前另一个维护计划推进了 generation（提交冲突），本轮作废但摘要
// 产物必须有 complete carry；下一轮同输入零模型请求直接安装已验证摘要。
// 破坏即红对偶=合并结束即清空（或从不暂存）的实现：下一轮原段重发 ≥3。
func TestTl2369CommitConflictReusesVerifiedDigest(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			path := tl2369SegmentedSession(t, dir, fmt.Sprintf("conflict%d.jsonl", run))
			p := &tl2367StubProvider{}
			a := tl2369Agent(t, p, path)

			// pass1：分段+合并全部完成；合并请求发出前注入提交冲突
			// （generation 推进=另一个维护计划装了投影/记了回执）。注入锚定
			// merge 请求本身（合并只有一个），不锚定调用序号——并发池的信号
			// 量获取顺序与段切片顺序无关（tl2120r3 Test3 同教训）。
			injected := false
			p.mu.Lock()
			p.onRequest = func(n int, req provider.Request) {
				if !injected && requestContains(req, mergeBriefingLead) {
					injected = true
					a.sess.compactionMu.Lock()
					a.sess.compactionState.Generation++
					a.sess.compactionMu.Unlock()
				}
			}
			p.mu.Unlock()

			_ = a.PrepareContext(context.Background()) // below-ceiling stale 形态可能返回 nil error（rescueOrFail）
			carry := a.sess.compaction.segmentedCarry.Load()
			if carry == nil {
				t.Fatalf("run %d: no digest carry survived the commit conflict — the whole run's work was voided with no resume path", run)
			}
			if got := tl2369CarryDoneCount(carry); got != len(carry.items) || len(carry.items) == 0 {
				t.Fatalf("run %d: carry has %d/%d done items, want all done", run, got, len(carry.items))
			}
			if carry.merged == "" {
				t.Fatalf("run %d: the carry lost the verified merged digest", run)
			}
			// pass1 作废证据：投影版本未前进（安装被冲突挡下）。
			a.sess.compactionMu.Lock()
			st := a.sess.compactionState
			a.sess.compactionMu.Unlock()
			if st.Projection.ProjectionVersion != 0 {
				t.Fatalf("run %d: the conflicted pass installed anyway (proj v%d)", run, st.Projection.ProjectionVersion)
			}

			// pass2：同输入重新规划——必须零模型请求直接安装已验证摘要。
			before := len(p.recorded())
			if err := a.PrepareContext(context.Background()); err != nil {
				t.Fatalf("run %d: pass2 (resume) = %v", run, err)
			}
			resumed := p.recorded()[before:]
			if got := len(resumed); got != 0 {
				t.Fatalf("run %d: the resume pass re-burned %d model requests (fragments=%d merges=%d) — the verified digest was not reused", run, got, len(tl2369FragmentRequests(resumed)), len(tl2369MergeRequests(resumed)))
			}
			a.sess.compactionMu.Lock()
			st = a.sess.compactionState
			a.sess.compactionMu.Unlock()
			if st.LastReceipt == nil || st.LastReceipt.Status != "applied" {
				t.Fatalf("run %d: the resumed pass did not install (receipt=%+v)", run, st.LastReceipt)
			}
			if a.sess.compaction.segmentedCarry.Load() != nil {
				t.Fatalf("run %d: carry not cleared after the install confirmed", run)
			}
		})
	}
}

// TestTl2369EmptyTodoMergesWithoutSegmentExecutor 钉故障②：carry 全段完成
// 且无增量时，续跑只进必要的合并（merge 请求 1 条），禁止把空 todo 送进
// 分段执行器（旧实现报 "no extract chunks to summarize"）。对偶红=空列表
// 错误或重发分段请求。
func TestTl2369EmptyTodoMergesWithoutSegmentExecutor(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			const window = 1_000_000
			// 120 条 ≈360K fold 实测切 2 段（240K+126K）：2 fragment + 1 merge。
			prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
				{promptTokens: 60_000, text: "C0-DIGEST"},
				{promptTokens: 130_000, text: "C1-DIGEST"},
				{promptTokens: 40_000, staleErr: true},       // run1: 合并撞 stale → 全段 carry（无 merged）
				{promptTokens: 40_000, text: "MERGED-FINAL"}, // run2: 只补合并
				{promptTokens: 40_000, text: "MERGED-FINAL"}, // 备用
			}}
			a, _, fold := tl2369SegmentedFixture(t, prov, window, 120)

			if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
				t.Fatalf("run %d: run1 must fail on the merge-stage stale", run)
			}
			carry := a.sess.compaction.segmentedCarry.Load()
			if carry == nil {
				t.Fatalf("run %d: no carry stashed after the merge-stage stale", run)
			}
			if got := tl2369CarryDoneCount(carry); got != len(carry.items) || len(carry.items) == 0 {
				t.Fatalf("run %d: the merge-stage stale voided finished segments (%d/%d done)", run, got, len(carry.items))
			}

			before := len(prov.recorded())
			res, err := a.chunkedFoldSummary(context.Background(), fold, "", nil)
			if err != nil {
				t.Fatalf("run %d: run2 (merge-only resume) = %v — an all-done carry with no delta must not hit the empty-executor error", run, err)
			}
			if strings.TrimSpace(res.Text) != "MERGED-FINAL" {
				t.Fatalf("run %d: run2 digest = %.80s, want the merged product", run, res.Text)
			}
			run2 := prov.recorded()[before:]
			if got := len(tl2369FragmentRequests(run2)); got != 0 {
				t.Fatalf("run %d: the merge-only resume re-ran %d fragment requests — finished segments were re-burned", run, got)
			}
			if got := len(tl2369MergeRequests(run2)); got != 1 {
				t.Fatalf("run %d: merge requests = %d, want exactly the one necessary merge", run, got)
			}
		})
	}
}

// TestTl2369RestashKeepsProgressedSegments 钉故障③：「连续两次冲突，每次
// 完成不同段，第三次不重发已验证段」。run1 完成最旧段后撞 stale（分段中
// 冲突）；run2 续跑补齐缺失段与部分增量段后再次撞 stale——restash 必须
// 收回本轮新完成的段；run3 只补最后缺失段即可收口，已验证段零重发。
// 对偶红=run2 的 restash 丢段（summarizeChunksToDigests 失败返回 nil），
// run3 重发已验证段。
func TestTl2369RestashKeepsProgressedSegments(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			const window = 1_000_000
			prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
				{promptTokens: 60_000, text: "C0-DIGEST"},    // run1: c0（最旧段）落
				{promptTokens: 130_000, staleErr: true},      // run1: c1 撞 stale → 携带 c0
				{promptTokens: 130_000, text: "C1-DIGEST"},   // run2: 补 c1 成功（run2 新完成段）
				{promptTokens: 20_000, staleErr: true},       // run2: delta1 撞 stale → restash（故障③修复点）
				{promptTokens: 20_000, text: "D1-DIGEST"},    // run3: 只补 delta1
				{promptTokens: 40_000, text: "MERGED-FINAL"}, // run3: 合并
				{promptTokens: 40_000, text: "MERGED-FINAL"}, // 备用
			}}
			a, sess, fold := tl2369SegmentedFixture(t, prov, window, 60)

			if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
				t.Fatalf("run %d: run1 must fail on the stale verdict", run)
			}
			carry := a.sess.compaction.segmentedCarry.Load()
			if carry == nil || len(carry.items) != 2 {
				t.Fatalf("run %d: fixture drift — carry = %+v, want 2 items", run, carry)
			}
			if got := tl2369CarryDoneCount(carry); got != 1 {
				t.Fatalf("run %d: fixture drift — carry done = %d, want 1", run, got)
			}
			// 两段哪段先消费由并发池的信号量获取顺序定（tl2120r3 Test3 同教
			// 训）——从 carry 的 done 项反推已验证段身份，后续断言顺序无关。
			carriedMarker := "C0ONLYMARK"
			for _, item := range carry.items {
				if item.done && !r3SliceHasMarker(item.chunk, "C0ONLYMARK") {
					carriedMarker = ""
				}
			}

			// run2：追加尾部增量（3 条 → 1 个增量段），续跑补 c1（成功）+
			// delta1（撞 stale）→ restash 必须按索引收回 c0（run1 段）与 c1
			// （run2 新完成段），只留 delta1 待补。
			for i := 0; i < 3; i++ {
				sess.Add(r3Msg("DELTAMARK"))
			}
			grown, _ := a.sess.conversation.snapshotMessagesVersion()
			if _, err := a.chunkedFoldSummary(context.Background(), grown, "", nil); err == nil {
				t.Fatalf("run %d: run2 must fail on the second stale", run)
			}
			carry2 := a.sess.compaction.segmentedCarry.Load()
			if carry2 == nil {
				t.Fatalf("run %d: run2 did not re-stash — the incremental chain died", run)
			}
			if len(carry2.items) != 3 {
				t.Fatalf("run %d: restash items = %d, want 3 (c0 + c1 + delta1)", run, len(carry2.items))
			}
			// 顺序无关断言：c0（run1 段）+ 本轮恰好一个新完成段（c1 与
			// delta1 的消费顺序由并发池的信号量获取顺序定，tl2120r3 Test3
			// 同教训）；旧实现（summarizeChunksToDigests 失败返回 nil）在此
			// 只剩 c0 一个 done，即红。
			if got := tl2369CarryDoneCount(carry2); got != 2 {
				t.Fatalf("run %d: restash kept %d/3 done items, want c0 + exactly one progressed segment from this round — the progressed segment was dropped (fault ③) or a failed segment was marked done", run, got)
			}

			// run3：只补最后缺失段 + 合并，已验证段零重发。
			before := len(prov.recorded())
			res, err := a.chunkedFoldSummary(context.Background(), grown, "", nil)
			if err != nil {
				t.Fatalf("run %d: run3 = %v", run, err)
			}
			if strings.TrimSpace(res.Text) != "MERGED-FINAL" {
				t.Fatalf("run %d: run3 digest = %.80s, want the merged product", run, res.Text)
			}
			run3 := prov.recorded()[before:]
			frags3 := tl2369FragmentRequests(run3)
			if len(frags3) != 1 {
				t.Fatalf("run %d: run3 fragment requests = %d, want exactly the one missing chunk", run, len(frags3))
			}
			if carriedMarker != "" {
				for _, req := range frags3 {
					if tl2369RequestHasMarker(req, carriedMarker) {
						t.Fatalf("run %d: run3 re-requested the verified chunk (%s on the wire) — the restash dropped it", run, carriedMarker)
					}
				}
			}
			// tl2369 语义：resume 成功不清场——已验证合并文本升级进 carry，
			// 等安装确认点释放。
			upgraded := a.sess.compaction.segmentedCarry.Load()
			if upgraded == nil || upgraded.merged != "MERGED-FINAL" {
				t.Fatalf("run %d: the successful resume did not stage the verified digest for the install (carry=%+v)", run, upgraded)
			}
		})
	}
}

// TestTl2369PersistFailureKeepsCarryWithoutReburn 钉验收矩阵「保存失败」注
// 入点：投影 sidecar 落盘失败（提交链的最后一环）时，摘要产物不重烧也不
// 重复安装——carry 保留已验证合并文本，下一轮零模型请求重试提交；sidecar
// 路径持续坏时每轮都只付一次提交尝试（无整批重发）。
func TestTl2369PersistFailureKeepsCarryWithoutReburn(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			// 会话本体落盘在合法位置；persist 路径以一个**已存在的文件**作
			// 父目录——writeAtomicTemp 的 MkdirAll 对文件路径必然失败，
			// sidecar 落盘必败（保存失败注入点）。
			goodPath := tl2369SegmentedSession(t, dir, fmt.Sprintf("persist%d.jsonl", run))
			occupied := dir + string(os.PathSeparator) + fmt.Sprintf("occupied-%d", run)
			if err := os.WriteFile(occupied, []byte("x"), 0o644); err != nil {
				t.Fatalf("fixture: %v", err)
			}
			s, err := LoadSession(goodPath)
			if err != nil {
				t.Fatal(err)
			}
			p := &tl2367StubProvider{}
			a := New(p, tool.NewRegistry(), s, Options{
				ContextWindow: 95_000,
				CompactRatio:  0.80,
				RecentKeep:    2,
				ArchiveDir:    testenv.RobustTempDir(t),
			}, event.Discard)
			a.BindSessionPath(occupied+string(os.PathSeparator)+"session.jsonl", false)

			_ = a.PrepareContext(context.Background())
			carry := a.sess.compaction.segmentedCarry.Load()
			if carry == nil || carry.merged == "" {
				t.Fatalf("run %d: the persist failure voided the finished digest (carry=%+v)", run, carry)
			}
			a.sess.compactionMu.Lock()
			projV1 := a.sess.compactionState.Projection.ProjectionVersion
			a.sess.compactionMu.Unlock()
			if projV1 != 0 {
				t.Fatalf("run %d: a persist failure must not install the projection (proj v%d)", run, projV1)
			}

			// pass2：同输入零模型请求重试提交；persist 仍失败 → 仍不安装、
			// 不重烧。
			before := len(p.recorded())
			_ = a.PrepareContext(context.Background())
			resumed := p.recorded()[before:]
			if got := len(resumed); got != 0 {
				t.Fatalf("run %d: the persist-failure retry re-burned %d model requests", run, got)
			}
			a.sess.compactionMu.Lock()
			projV2 := a.sess.compactionState.Projection.ProjectionVersion
			a.sess.compactionMu.Unlock()
			if projV2 != 0 {
				t.Fatalf("run %d: the retry installed despite the persist failure (proj v%d)", run, projV2)
			}
			if a.sess.compaction.segmentedCarry.Load() == nil {
				t.Fatalf("run %d: the carry was cleared while the install never confirmed", run)
			}
		})
	}
}

// TestTl2369ResumeRejectionMatrix 钉验收矩阵的五个注入形态：同长度改写、
// 重复锚点、指令改变、会话切换、未配对工具——共同判据「旧内容不装入且
// 临时状态可释放」。每个子测试时序 ×3。
func TestTl2369ResumeRejectionMatrix(t *testing.T) {
	t.Run("same-length rewrite rejects the carry", func(t *testing.T) {
		for run := 1; run <= 3; run++ {
			const window = 1_000_000
			prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
				{promptTokens: 60_000, text: "OLD-C0-DIGEST"},
				{promptTokens: 130_000, staleErr: true},
				{promptTokens: 60_000, text: "FRESH-C0-DIGEST"},
				{promptTokens: 130_000, text: "FRESH-C1-DIGEST"},
				{promptTokens: 40_000, text: "FRESH-MERGED"},
				{promptTokens: 40_000, text: "FRESH-MERGED"},
			}}
			a, sess, fold := tl2369SegmentedFixture(t, prov, window, 60)
			if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
				t.Fatalf("run %d: run1 must fail stale", run)
			}
			// 同长度改写折叠区内一条消息（绕过写入漏斗的漏网写入者形态）。
			sess.mu.Lock()
			sess.Messages[5].Content = "REWRITTEN-SAME-LENGTH " + strings.Repeat("word ", 2388)
			sess.version++
			sess.mu.Unlock()
			rewritten, _ := a.sess.conversation.snapshotMessagesVersion()
			res, err := a.chunkedFoldSummary(context.Background(), rewritten, "", nil)
			if err != nil {
				t.Fatalf("run %d: the full rerun must land after the carry was rejected: %v", run, err)
			}
			if strings.Contains(res.Text, "OLD-C0-DIGEST") {
				t.Fatalf("run %d: the stale pre-rewrite digest leaked into the result — old content must not install", run)
			}
			if a.sess.compaction.segmentedCarry.Load() == nil {
				t.Fatalf("run %d: the fresh rerun did not stage its digest (lifecycle regression)", run)
			}
		}
	})

	t.Run("changed instructions re-merge instead of installing verbatim", func(t *testing.T) {
		for run := 1; run <= 3; run++ {
			const window = 1_000_000
			// 120 条 ≈360K fold 实测切 2 段：2 fragment + 1 merge。
			prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
				{promptTokens: 60_000, text: "C0-DIGEST"},
				{promptTokens: 130_000, text: "C1-DIGEST"},
				{promptTokens: 40_000, staleErr: true},       // run1: 合并撞 stale → 全段 carry 无 merged
				{promptTokens: 40_000, text: "REMERGED-NEW"}, // run2: 新指令下的必要合并
			}}
			a, _, fold := tl2369SegmentedFixture(t, prov, window, 120)
			if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
				t.Fatalf("run %d: run1 must fail stale", run)
			}
			before := len(prov.recorded())
			res, err := a.chunkedFoldSummary(context.Background(), fold, "PRESERVE-DECISION-TABLE", nil)
			if err != nil {
				t.Fatalf("run %d: the re-merge resume must land: %v", run, err)
			}
			if strings.TrimSpace(res.Text) != "REMERGED-NEW" {
				t.Fatalf("run %d: digest = %.60s, want the re-merge under the new instructions", run, res.Text)
			}
			run2 := prov.recorded()[before:]
			if got := len(tl2369FragmentRequests(run2)); got != 0 {
				t.Fatalf("run %d: a changed instruction must not re-run segments (%d fragment requests)", run, got)
			}
			if got := len(tl2369MergeRequests(run2)); got != 1 {
				t.Fatalf("run %d: merge requests = %d, want the one necessary merge", run, got)
			}
			sawNewInstruction := false
			for _, req := range tl2369MergeRequests(run2) {
				for _, msg := range req.Messages {
					if strings.Contains(msg.Content, "PRESERVE-DECISION-TABLE") {
						sawNewInstruction = true
					}
				}
			}
			if !sawNewInstruction {
				t.Fatalf("run %d: the merge request did not carry the new instructions", run)
			}
		}
	})

	t.Run("session switch leaves no carry behind", func(t *testing.T) {
		const window = 1_000_000
		prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
			{promptTokens: 60_000, text: "C0-DIGEST"},
			{promptTokens: 130_000, staleErr: true},
		}}
		a, _, fold := tl2369SegmentedFixture(t, prov, window, 60)
		if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
			t.Fatal("run1 must fail stale")
		}
		if a.sess.compaction.segmentedCarry.Load() == nil {
			t.Fatal("fixture: the carry did not stash")
		}
		// 会话切换=全新 Session/Agent 对象：进程内暂存不跨会话存活。
		other := segmentAgent(t, prov, NewSession("sys"), window)
		if other.sess.compaction.segmentedCarry.Load() != nil {
			t.Fatal("the carry leaked across a session switch — a foreign session could consume it")
		}
	})

	t.Run("unpaired tool calls fingerprint deterministically", func(t *testing.T) {
		for run := 1; run <= 3; run++ {
			const window = 1_000_000
			prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
				{promptTokens: 60_000, text: "C0-DIGEST"},
				{promptTokens: 130_000, staleErr: true},
				{promptTokens: 130_000, text: "C1-DIGEST"},
				{promptTokens: 40_000, text: "MERGED-TOOLFIX"},
				{promptTokens: 40_000, text: "MERGED-TOOLFIX"},
			}}
			sess := NewSession("sys")
			for i := 0; i < 60; i++ {
				sess.Add(r3Msg(""))
			}
			// 未配对工具：assistant 带工具调用、无对应 result（写入者中断
			// 形态）。指纹管线经 SanitizeToolPairing——同一形态两次指纹必须
			// 稳定，且不 panic。
			unpaired := provider.Message{
				Role:    provider.RoleAssistant,
				Content: "running the tool",
				ToolCalls: []provider.ToolCall{{
					ID:        "call-unpaired-1",
					Name:      "read_file",
					Arguments: `{"path":"x"}`,
				}},
			}
			sess.Add(unpaired)
			sess.Add(r3Msg("AFTER-TOOL"))
			a := segmentAgent(t, prov, sess, window)
			fold, _ := a.sess.conversation.snapshotMessagesVersion()
			fp1 := foldFingerprints(fold)
			fp2 := foldFingerprints(fold)
			for i := range fp1 {
				if fp1[i] != fp2[i] {
					t.Fatalf("run %d: the fingerprint pipeline is unstable at %d under unpaired tool calls", run, i)
				}
			}
			if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
				t.Fatalf("run %d: run1 must fail stale", run)
			}
			carry := a.sess.compaction.segmentedCarry.Load()
			if carry == nil {
				t.Fatalf("run %d: the unpaired-tool fold must still anchor a carry (sanitize is part of the pipeline)", run)
			}
			res, err := a.chunkedFoldSummary(context.Background(), fold, "", nil)
			if err != nil {
				t.Fatalf("run %d: the resume over an unpaired-tool fold must land: %v", run, err)
			}
			if strings.TrimSpace(res.Text) != "MERGED-TOOLFIX" {
				t.Fatalf("run %d: digest = %.60s", run, res.Text)
			}
		}
	})
}

// TestLocateCarryFoldTailDisambiguatesRepeatedRuns 钉重复锚点：fold 中部含
// 重复消息序列、尾部唯一时，定位必须全窗验证命中唯一正确末端（重复锚点
// 不装错位）。
func TestLocateCarryFoldTailDisambiguatesRepeatedRuns(t *testing.T) {
	canonical := make([]provider.Message, 0, 12)
	for i := 0; i < 5; i++ {
		canonical = append(canonical, r3Msg("REPEATED-BODY")) // 5 条全同
	}
	canonical = append(canonical, r3Msg("MID-UNIQUE"))
	for i := 0; i < 4; i++ {
		canonical = append(canonical, r3Msg("REPEATED-BODY"))
	}
	canonical = append(canonical, r3Msg("TAIL-UNIQUE-A"))
	canonical = append(canonical, r3Msg("TAIL-UNIQUE-B"))
	fold := canonical[:12] // 重复序列在中部，尾部两条唯一
	fp := foldFingerprints(fold)
	end, ok := locateCarryFoldTail(canonical, fp)
	if !ok || end != 12 {
		t.Fatalf("locate = %d/%v, want 12/true — repeated inner runs must not misplace the window", end, ok)
	}
}

// TestTl2369MergeNoProgressStopsInBudget 钉验收矩阵「尺寸无变化」类：合并
// 恢复梯二分后输入未缩小即停（errMergeNoProgress 哨兵可检），预算内停止、
// 不无限二分、不宣称完整成功。请求账本：大组 1 + 收缩重试 1 + 两叶各 1 = 4。
func TestTl2369MergeNoProgressStopsInBudget(t *testing.T) {
	for run := 1; run <= 3; run++ {
		const window = 1_000_000
		bigDigest := strings.Repeat("fragment briefing body ", 900) // ≈5K tokens
		// 叶合并产物比原组更大（恢复「反而变大」的反例形态）——触发
		// after >= before 的无进展判定。
		bigMerged := strings.Repeat("merged output padding ", 20000) // ≈75K tokens
		prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
			{promptTokens: 30_000, finish: "length"},   // 大组合并：截断且无可用文本
			{promptTokens: 20_000, finish: "length"},   // 收缩重试：仍截断无文本
			{promptTokens: 10_000, text: bigMerged},    // 左叶合并成功（超长文本）
			{promptTokens: 10_000, text: bigMerged},    // 右叶合并成功（超长文本）
			{promptTokens: 10_000, text: "SHOULD-NOT-FIRE"},
		}}
		a := segmentAgent(t, prov, NewSession("sys"), window)
		chunkRun := newChunkedSummaryRun(a)
		group := []string{bigDigest, bigDigest, bigDigest, bigDigest}
		_, err := a.mergeGroup(context.Background(), group, extractMergeInstruction, chunkRun, 0, 0)
		if err == nil {
			t.Fatalf("run %d: a no-progress merge recovery must fail, not claim success", run)
		}
		if !CompactionMergeRecoveryExhausted(err) {
			t.Fatalf("run %d: the no-progress error is not classified as merge-recovery-exhausted: %v", run, err)
		}
		if got := len(prov.recorded()); got != 4 {
			t.Fatalf("run %d: merge requests = %d, want exactly 4 (the degrade ladder's budget; unbounded bisection is red)", run, got)
		}
	}
}

// TestTl2369MergeEmptyOutputFailsWithoutSegmentCascade 钉验收矩阵「空摘要」
// 类：合并请求空输出（同形重放一次后仍空）直接失败——无半分裂级联、无
// 无限重放，请求账本即预算上界。
func TestTl2369MergeEmptyOutputFailsWithoutSegmentCascade(t *testing.T) {
	for run := 1; run <= 3; run++ {
		const window = 1_000_000
		prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
			{promptTokens: 30_000}, // text 空 → errSummaryEmptyOutput（out=0 判空）
		}}
		a := segmentAgent(t, prov, NewSession("sys"), window)
		chunkRun := newChunkedSummaryRun(a)
		group := []string{"digest-a", "digest-b", "digest-c"}
		_, err := a.mergeGroup(context.Background(), group, extractMergeInstruction, chunkRun, 0, 0)
		if err == nil {
			t.Fatalf("run %d: an empty merge output must fail", run)
		}
		if !errors.Is(err, errSummaryEmptyOutput) {
			t.Fatalf("run %d: the error chain lost the empty-output sentinel: %v", run, err)
		}
		// summarizeOnce 的同形重放（tl1714，一次）之后停：2 条请求，无二分/
		// 收缩级联。
		if got := len(prov.recorded()); got != 2 {
			t.Fatalf("run %d: merge requests = %d, want 2 (one attempt + one bounded replay)", run, got)
		}
	}
}
