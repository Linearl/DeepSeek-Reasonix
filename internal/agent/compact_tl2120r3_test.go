package agent

// tl2120 r3（拍板 A=L1+L2+L3 全包，20261210）验收与破坏即红。
//
// 诊断（包147 装机版 v1.38.3-20261210-2336，新17 真实会话 20261210 两现场
// desktop.log.1：07:46 MiniMax / 08:26 deepseek 会话+MiniMax 摘要道）：
//
//   L1（用户长度估计假说成立）：splitExtractChunks 逐单元计量用
//   guardedSummaryInputTokens——它每次都把整份 tool schema（本机 ~12K
//   tokens）打包进请求形状（estimatedVisibleRequestTokens →
//   requestCalibrationTextShape 的 req.Tools 循环），不可加：909,721 token
//   fold 逐单元求和 ≈10.4M（(U−1)×schema ≈10× 虚高），ladder[125K,250K,
//   500K,750K]被灌成[~12K,~23K,~48K,~73K]有效档 → 16 段乱排 12.5K~223.7K。
//   r2 管线级断言绿但真实会话红=测试 agent 的 registry 是空注册表（T=0，
//   guarded==content）——「合成绿真实红」的根。本文件 Test1 在真实判定链
//   （chunkedFoldSummary → splitExtractChunks → wire 请求）上带满 schema
//   工具注册表，堵住该形态：把切分尺换回 guarded（r2 原样）即红。
//
//   L3：15/15 段全部成功 → root merge（70896 billed）撞 8192 → 双倍 16384
//   仍截（wire 实测 out=16384 finish=length——admission 钳制假说在本现场
//   不成立，provider 接受了 16384）→ 二分叶级 no-progress(40715>=40715)
//   → 12.5 分钟 31 请求整轮死。修=三级降级：①截断输出降级使用（尾部
//   marker）②收缩输入 ③二分（现状兜底）。
//
//   L2：16 段跑 7.5min ≫ compactionAwaitBound 5min → 窗内写入 → CAS 失配
//   errCompressStaleContext → 整轮作废连败两次。修=stale 携带面+增量重试。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// r3BloatTool 是 schema 膨胀桩：单工具 schema ≈2.7K chars，20 个 ≈55K
// chars ≈ 13.8K cold tokens/计量——对齐真机全量注册表的 tool schema 面积
// （desktop.log.1 读数：(U−1)×schema ≈9.5M tokens 的灌水来源）。
type r3BloatTool struct{ name string }

func (t r3BloatTool) Name() string        { return t.name }
func (t r3BloatTool) Description() string { return strings.Repeat("schema description filler. ", 90) }
func (t r3BloatTool) Schema() json.RawMessage {
	return []byte(`{"type":"object","properties":{"alpha":{"type":"string","description":"filler"},"beta":{"type":"number"}},"required":["alpha"]}`)
}
func (t r3BloatTool) Execute(context.Context, json.RawMessage) (string, error) { return "", nil }
func (t r3BloatTool) ReadOnly() bool                                           { return true }

func r3SchemaAgent(t *testing.T, prov provider.Provider, sess *Session, window int) *Agent {
	t.Helper()
	reg := tool.NewRegistry()
	for i := range 20 {
		reg.Add(r3BloatTool{name: string(rune('a'+i)) + "_filler_tool"})
	}
	return New(prov, reg, sess, Options{
		ContextWindow: window,
		CompactRatio:  0.8,
		RecentKeep:    2,
		ArchiveDir:    t.TempDir(),
	}, event.Discard)
}

// r3Msg 造一条 ≈3000 cold tokens（12K ASCII chars）的用户消息，可带 marker。
func r3Msg(marker string) provider.Message {
	content := strings.Repeat("word ", 2400)
	if marker != "" {
		content += " " + marker
	}
	return provider.Message{Role: provider.RoleUser, Content: content}
}

func r3FragmentRequests(reqs []provider.Request) []provider.Request {
	out := make([]provider.Request, 0, len(reqs))
	for _, req := range reqs {
		if requestContains(req, fragmentBriefingLead) {
			out = append(out, req)
		}
	}
	return out
}

func r3MergeRequests(reqs []provider.Request) []provider.Request {
	out := make([]provider.Request, 0, len(reqs))
	for _, req := range reqs {
		if requestContains(req, mergeBriefingLead) {
			out = append(out, req)
		}
	}
	return out
}

// Test1（L1 验收+破坏即红）：带满 schema 注册表的真实判定链上，909K 级
// fold 走 4-5 段递增 ladder；粗段在 wire 上可辨。对偶红=r2 的
// guardedSummaryInputTokens 逐单元计量（每单元叠加整份 schema）在同
// fixture 切 8+ 段、粗段形态消失——「合成绿真实红」形态的堵门用例。
func TestChunkPlanLadderMonotonicUnderToolSchemas(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
		{promptTokens: 150_000, text: "- goal: fragment digest"},
	}}
	a := r3SchemaAgent(t, prov, NewSession("sys"), window)

	msgs := make([]provider.Message, 0, 300)
	for i := 0; i < 300; i++ {
		msgs = append(msgs, r3Msg(""))
	}
	fold := msgs
	contentTokens := a.estimatedPromptTokens(fold)
	if contentTokens < 850_000 || contentTokens > 950_000 {
		t.Fatalf("fixture fold content = %d tokens, want ≈900K (新17 现场 fold=909,721)", contentTokens)
	}
	tiers := a.extractChunkSizes()
	if tiers[0] != window/8 {
		t.Fatalf("min tier = %d, want 窗口/8 = %d (拍板①)", tiers[0], window/8)
	}

	chunks := a.splitExtractChunks(fold, extractChunkOverlapTokens, tiers)
	if len(chunks) < 4 || len(chunks) > 5 {
		t.Fatalf("ladder split = %d chunks, want 4-5 (909K fold；逐单元灌水计量同 fixture 切 8+ 段即红)", len(chunks))
	}

	res, err := a.chunkedFoldSummary(context.Background(), fold, "", nil)
	if err != nil {
		t.Fatalf("chunkedFoldSummary = %v", err)
	}
	if strings.TrimSpace(res.Text) == "" {
		t.Fatal("empty digest")
	}
	frags := r3FragmentRequests(prov.recorded())
	if len(frags) < 4 || len(frags) > 5 {
		t.Fatalf("fragment requests = %d, want 4-5 (wire 实发段数；灌水计量世界 ≥8 即红)", len(frags))
	}
	// 段形：粗段（≥2×最小档）在 wire 上可辨 + 最新尾段小（灌水世界所有段
	// 均匀 ~150K content，两断言同时红）。
	bodies := make([]int, 0, len(frags))
	for _, req := range frags {
		bodies = append(bodies, a.estimatedPromptTokens(req.Messages[:len(req.Messages)-1]))
	}
	sorted := append([]int(nil), bodies...)
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j] < sorted[i] {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	if sorted[len(sorted)-1] < 2*tiers[0] {
		t.Fatalf("no coarse fragment ≥ 2×min tier (%d): max body %d — the ladder did not widen (schema-inflated ruler red)", 2*tiers[0], sorted[len(sorted)-1])
	}
	if sorted[0] > tiers[0]+50_000 {
		t.Fatalf("smallest fragment body = %d > min tier + slack (%d): the tail remainder chunk is gone", sorted[0], tiers[0]+50_000)
	}
}

// Test2（L3①验收+破坏即红）：merge 撞 provider 输出顶且部分文本非空 →
// 截断文本+尾部 marker 直接收编为 digest（最快级），不付二分的请求倍增。
// 对偶红=旧形态（截断文本丢弃→双倍重试仍截→二分到叶 no-progress）同
// script 整轮 err 非 nil。
func TestMergeOutputTruncationDegradesToTruncatedDigest(t *testing.T) {
	const window = 1_000_000
	partial := "PARTIAL-MERGED-BRIEFING cut mid-section"
	prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
		{promptTokens: 150_000, text: "- goal: fragment digest"},
		{promptTokens: 150_000, text: "- goal: fragment digest"},
		{promptTokens: 150_000, text: "- goal: fragment digest"},
		{promptTokens: 150_000, text: "- goal: fragment digest"},
		{promptTokens: 150_000, text: "- goal: fragment digest"},
		{promptTokens: 700_000, finish: "length", partialText: partial},
		{promptTokens: 700_000, finish: "length", partialText: partial},
	}}
	a := segmentAgent(t, prov, NewSession("sys"), window)

	res, err := a.chunkedFoldSummary(context.Background(), r2Fold(46), "", nil)
	if err != nil {
		t.Fatalf("chunkedFoldSummary = %v — a truncated merge must degrade to the partial digest, not void the run", err)
	}
	if !strings.Contains(res.Text, partial) {
		t.Fatalf("digest lost the truncated partial text: %.120s", res.Text)
	}
	if !strings.Contains(res.Text, "[digest truncated by the provider output limit") {
		t.Fatalf("digest missing the truncation marker: %.200s", res.Text)
	}
	// 恰两条 merge 请求（8192 首发 + 16384 双倍重试），无二分子请求。
	merges := r3MergeRequests(prov.recorded())
	if len(merges) != 2 {
		t.Fatalf("merge requests = %d, want 2 (root + doubled retry; the bisection cascade must not fire)", len(merges))
	}
	if merges[0].MaxTokens != a.summaryOutputBudget() {
		t.Fatalf("root merge MaxTokens = %d, want %d", merges[0].MaxTokens, a.summaryOutputBudget())
	}
	if merges[1].MaxTokens != a.summaryOutputBudget()*summaryRetryBudgetMultiplier {
		t.Fatalf("retry merge MaxTokens = %d, want %d", merges[1].MaxTokens, a.summaryOutputBudget()*summaryRetryBudgetMultiplier)
	}
	// 5 个 fragment 各一条（半分裂未触发——旧形态下 root 合并失败会级联出
	// 子合并/子段请求，此计数红）。
	if frags := r3FragmentRequests(prov.recorded()); len(frags) != 5 {
		t.Fatalf("fragment requests = %d, want 5 (no half-split cascade)", len(frags))
	}
}

// r3CarrySession 造 60 条 ≈3K tokens 的 canonical 消息（marker 落位：
// idx2 ∈ 最旧段 / idx40 ∈ 次新段），返回会话与 fold 切片。
func r3CarrySession(t *testing.T, prov provider.Provider, window int) (*Agent, *Session, []provider.Message) {
	t.Helper()
	sess := NewSession("sys")
	for i := 0; i < 60; i++ {
		marker := ""
		switch i {
		case 2:
			marker = "C0ONLYMARK"
		case 40:
			marker = "C1ONLYMARK"
		}
		sess.Add(r3Msg(marker))
	}
	a := segmentAgent(t, prov, sess, window)
	msgs, _ := a.sess.conversation.snapshotMessagesVersion()
	return a, sess, msgs
}

func r3RequestHasMarker(req provider.Request, marker string) bool {
	for _, msg := range req.Messages {
		if strings.Contains(msg.Content, marker) {
			return true
		}
	}
	return false
}

// Test3（L2 验收）：stale 作废后携带面收编已完成段；下一 pass 只补缺失段
// + 尾部增量，携带段不重烧（C0 段的 marker 不出现在任何新请求里）；成功
// 后 carry 清空。对偶红=无携带面时同 script 重烧全部段（C0 marker 出现）。
func TestSegmentedCarryResumesIncrementally(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
		{promptTokens: 60_000, text: "C0-DIGEST"},    // run1: c0（最旧段）落
		{promptTokens: 130_000, staleErr: true},      // run1: c1 撞 stale → 携带
		{promptTokens: 130_000, text: "C1-DIGEST"},   // run2: 只补 c1
		{promptTokens: 10_000, text: "DELTA-DIGEST"}, // run2: 尾部增量
		{promptTokens: 40_000, text: "MERGED-FINAL"}, // run2: 合并
		{promptTokens: 40_000, text: "MERGED-FINAL"},
	}}
	a, sess, fold := r3CarrySession(t, prov, window)

	if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
		t.Fatal("run1 must fail on the stale verdict")
	}
	carry := a.sess.compaction.segmentedCarry.Load()
	if carry == nil {
		t.Fatal("no carry stashed after the stale failure")
	}
	done := 0
	// 携带段的 marker 从 carry 的 done 项反推——并发池的信号量获取顺序
	// （Go runnext：后启动的 worker 先抢到）与 chunks 切片顺序无关，哪段
	// 完成/缺失由调度定，断言必须顺序无关。
	carriedMarker, missingMarker := "", ""
	for _, item := range carry.items {
		if item.done {
			done++
			if r3SliceHasMarker(item.chunk, "C0ONLYMARK") {
				carriedMarker = "C0ONLYMARK"
			} else {
				carriedMarker = "C1ONLYMARK"
			}
		}
	}
	if done != 1 || len(carry.items) != 2 {
		t.Fatalf("carry items = %d done %d, want 2 items with 1 done", len(carry.items), done)
	}
	if carriedMarker == "C0ONLYMARK" {
		missingMarker = "C1ONLYMARK"
	} else {
		missingMarker = "C0ONLYMARK"
	}

	before := len(prov.recorded())
	for i := 0; i < 3; i++ {
		sess.Add(r3Msg("DELTAMARK"))
	}
	grown, _ := a.sess.conversation.snapshotMessagesVersion()
	res, err := a.chunkedFoldSummary(context.Background(), grown, "", nil)
	if err != nil {
		t.Fatalf("run2 = %v — the incremental retry must land", err)
	}
	if strings.TrimSpace(res.Text) != "MERGED-FINAL" {
		t.Fatalf("run2 digest = %.80s, want the merged product", res.Text)
	}
	run2 := prov.recorded()[before:]
	frags2 := r3FragmentRequests(run2)
	if len(frags2) != 2 {
		t.Fatalf("run2 fragment requests = %d, want 2 (missing chunk + delta only)", len(frags2))
	}
	for _, req := range run2 {
		if r3RequestHasMarker(req, carriedMarker) {
			t.Fatalf("run2 re-requested the carried chunk (%s marker on the wire) — the incremental chain re-burned finished work", carriedMarker)
		}
	}
	// 两个补摘要请求的到达顺序同样由调度定：一条=缺失段，一条=尾部增量。
	sawMissing, sawDelta := false, false
	for _, req := range frags2 {
		if r3RequestHasMarker(req, missingMarker) {
			sawMissing = true
		}
		if r3RequestHasMarker(req, "DELTAMARK") {
			sawDelta = true
		}
	}
	if !sawMissing || !sawDelta {
		t.Fatalf("run2 fragments missing the expected shapes: sawMissing=%v sawDelta=%v (missing marker %s)", sawMissing, sawDelta, missingMarker)
	}
	// tl2369 语义：resume 成功不清场——已验证合并文本升级进 carry，由安装
	// 确认点（commitAndAnnounceFoldInstall 成功 → clearSegmentedCarry）
	// 释放；直调面没有安装环节，carry 停留为「待安装」形态且 merged 就绪。
	upgraded := a.sess.compaction.segmentedCarry.Load()
	if upgraded == nil {
		t.Fatal("the successful resume did not keep a carry for the install-confirmation lifecycle")
	}
	if upgraded.merged != "MERGED-FINAL" {
		t.Fatalf("the resumed carry does not carry the verified merged digest: %.80s", upgraded.merged)
	}
}

// r3SliceHasMarker reports whether any message of the slice carries marker.
func r3SliceHasMarker(msgs []provider.Message, marker string) bool {
	for _, msg := range msgs {
		if strings.Contains(msg.Content, marker) {
			return true
		}
	}
	return false
}

// Test4（L2 捕获侧守卫）：fold 非 canonical 来源（合成切片）时定位失败、
// 不 stash——无内容锚就没有携带面（保守方向）。
func TestSegmentedCarryDroppedWhenFoldNotCanonicalSourced(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, script: []saturationReply{
		{promptTokens: 60_000, text: "dig"},
		{promptTokens: 130_000, staleErr: true},
	}}
	a := segmentAgent(t, prov, NewSession("sys"), window)
	synthetic := make([]provider.Message, 0, 60)
	for i := 0; i < 60; i++ {
		synthetic = append(synthetic, r3Msg(""))
	}
	if _, err := a.chunkedFoldSummary(context.Background(), synthetic, "", nil); err == nil {
		t.Fatal("run must fail on the stale verdict")
	}
	if a.sess.compaction.segmentedCarry.Load() != nil {
		t.Fatal("carry stashed without a canonical content anchor — locate must gate the capture")
	}
}

// Test5（L2 定位器单元）：尾序列命中后必须全窗核对——窗口内任一消息内容
// 漂移（剥图自愈/重建改写）即放弃定位。
func TestLocateCarryFoldTailVerifiesWholeWindow(t *testing.T) {
	canonical := make([]provider.Message, 0, 10)
	// 消息带唯一索引——全同消息会让尾向扫描命中末次出现（append-only 语义
	// 下「最新一次出现」本就是正确答案，fixture 必须消除歧义才能钉定位值）。
	for i := 0; i < 10; i++ {
		canonical = append(canonical, r3Msg(fmt.Sprintf("UNIQIDX%d", i)))
	}
	fold := canonical[3:8]
	fp := make([]string, len(fold))
	for i, msg := range fold {
		fp[i] = singleMessageFingerprint(msg)
	}
	end, ok := locateCarryFoldTail(canonical, fp)
	if !ok || end != 8 {
		t.Fatalf("locate = %d/%v, want 8/true", end, ok)
	}
	drifted := append([]provider.Message(nil), canonical...)
	drifted[4] = r3Msg("MUTATED")
	if _, ok := locateCarryFoldTail(drifted, fp); ok {
		t.Fatal("locate accepted a drifted window — the whole-window verification is broken")
	}
}

// Test6（L2 TTL）：过期 carry 丢弃、全新跑接管（C0 段重烧可辨）。
// billByShape：跨 pass 的 fresh 测量依赖会话标定不被拍脑袋计费数污染。
func TestSegmentedCarryTTLExpire(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, maxOutput: 32768, billByShape: true, script: []saturationReply{
		{promptTokens: 60_000, text: "C0-DIGEST"},
		{promptTokens: 130_000, staleErr: true},
		{promptTokens: 130_000, text: "fresh-1"},
		{promptTokens: 80_000, text: "fresh-2"},
		{promptTokens: 40_000, text: "MERGED-FRESH"},
		{promptTokens: 40_000, text: "MERGED-FRESH"},
	}}
	a, sess, fold := r3CarrySession(t, prov, window)
	if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err == nil {
		t.Fatal("run1 must fail on the stale verdict")
	}
	if a.sess.compaction.segmentedCarry.Load() == nil {
		t.Fatal("fixture: no carry stashed")
	}
	oldTTL := segmentedCarryTTL
	segmentedCarryTTL = time.Nanosecond
	defer func() { segmentedCarryTTL = oldTTL }()

	before := len(prov.recorded())
	for i := 0; i < 3; i++ {
		sess.Add(r3Msg("DELTAMARK"))
	}
	grown, _ := a.sess.conversation.snapshotMessagesVersion()
	res, err := a.chunkedFoldSummary(context.Background(), grown, "", nil)
	if err != nil {
		t.Fatalf("run2 = %v", err)
	}
	if strings.TrimSpace(res.Text) != "MERGED-FRESH" {
		t.Fatalf("run2 digest = %.80s, want the fresh full run", res.Text)
	}
	reburned := false
	for _, req := range prov.recorded()[before:] {
		if r3RequestHasMarker(req, "C0ONLYMARK") && requestContains(req, fragmentBriefingLead) {
			reburned = true
		}
	}
	if !reburned {
		t.Fatal("expired carry was not dropped: the full run never re-requested the oldest chunk")
	}
	// tl2369 语义：fresh run 完成后摘要产物同样以 complete carry 形态待装
	// （安装确认点负责清场）——过期 carry 的验证断言在重烧行为上，不再钉
	// 「清空」这个已被生命周期面接管的出口。
	fresh := a.sess.compaction.segmentedCarry.Load()
	if fresh == nil || fresh.merged != "MERGED-FRESH" {
		t.Fatalf("the fresh run did not stage its verified digest for the install (carry=%+v)", fresh)
	}
}
