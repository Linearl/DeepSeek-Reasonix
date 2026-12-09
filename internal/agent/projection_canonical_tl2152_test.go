package agent

// tl2152 摘要持久化权威迁移：canonical 主记录为权威、侧车降级为投影缓存。
//
// 方案 SSOT：docs/reasonix/report/摘要持久化权威迁移方案-20261209.html（rx ×
// 架构设计专家七轮定稿）。本文件承载该件的破坏即红与验收测试面：
//
//	格式层：covered 元数据行（kind 行之后、lead 之前的自描述行）——写入、
//	        解析、unwrap 摘要原文提取逐字节不变（SummaryHash 口径不变）。
//	写入侧：全量压缩 commit 尾追加 canonical（append 晚于 commit 时序约束，
//	        破坏即红①）；侧车体与 canonical 同对象同字节。
//	读取侧：modelVisibleFromProjection 拼接按键去重（出站摘要恰一份，
//	        破坏即红②）。
//	恢复道：canonical 摘要链优先、书签道兜底；删侧车自愈（outcome≠全量重算）。
//	消费者：导出剥摘要（判据 Origin==host AND 摘要身份）、局部压缩零 canonical
//	        写入（注意项④）。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// 格式层①：covered 行写入与解析往返；legacy 两参形态零新增行（逐字节同旧）。
func TestTl2152CoveredLineRoundTrip(t *testing.T) {
	msg := formatSummaryMessageCovered(SummaryKindFull, "digest of A/B/C/D", 8)
	if got := summaryCoveredOf(msg); got != 8 {
		t.Fatalf("covered round trip = %d, want 8", got)
	}
	if got := explicitSummaryKind(msg); got != SummaryKindFull {
		t.Fatalf("covered wrapper must keep the kind line first, got %q", got)
	}
	if !canonicalSummaryIdentity(msg) {
		t.Fatal("covered wrapper must satisfy the tl2152 identity judge (Origin==host AND 摘要身份)")
	}
	// legacy 两参形态：无 covered 行（逐字节与迁移前同构），解析读 0。
	legacy := formatSummaryMessage(SummaryKindFull, "digest of A/B/C/D")
	if got := summaryCoveredOf(legacy); got != 0 {
		t.Fatalf("legacy wrapper must parse covered=0, got %d", got)
	}
	if strings.Contains(legacy.Content, summaryCoveredMarkerPrefix) {
		t.Fatal("legacy wrapper must not carry the covered line (tl2128 形态零变化)")
	}
	if !strings.Contains(msg.Content, summaryKindLine(SummaryKindFull)) ||
		!strings.Contains(msg.Content, summaryCoveredLine(8)) {
		t.Fatalf("covered wrapper lines malformed:\n%s", msg.Content)
	}
}

// 格式层②：unwrapSummaryText 对带 covered 行的包装提取出的摘要原文，与
// formatSummaryMessage（无 covered 行）包同一原文的提取结果逐字节相等——
// summaryContentHash 口径跨格式不变（破坏即红：若 covered 行泄入原文，
// SummaryHash 会漂移）。
func TestTl2152UnwrapIgnoresCoveredLine(t *testing.T) {
	raw := "digest body line one\nline two"
	legacy := unwrapSummaryText(formatSummaryMessage(SummaryKindFull, raw))
	covered := unwrapSummaryText(formatSummaryMessageCovered(SummaryKindFull, raw, 19))
	if legacy != raw || covered != raw {
		t.Fatalf("unwrap must return the raw digest for both wrappers: legacy=%q covered=%q", legacy, covered)
	}
	if summaryContentHash(legacy) != summaryContentHash(covered) {
		t.Fatal("SummaryHash input must be identical across wrapper generations (covered 行不得泄入原文)")
	}
	// kind-less 存量与 range 笔记形态不受影响。
	if got := unwrapSummaryText(formatSummaryMessage("", raw)); got != raw {
		t.Fatalf("kind-less unwrap drifted: %q", got)
	}
	if got := unwrapSummaryText(formatSummaryMessage(SummaryKindRange, raw)); got != raw {
		t.Fatalf("range note unwrap drifted: %q", got)
	}
}

// 格式层③（防误读）：摘要正文引用 covered 标记字面量不得被当 coverage 解析；
// 非法值（0/负数/非数字）一律读 0 走兜底道。
func TestTl2152CoveredParseRefusesDigestQuotes(t *testing.T) {
	quoted := formatSummaryMessageCovered(SummaryKindFull,
		"the model quoted the literal "+summaryCoveredLine(99)+" inside prose", 5)
	if got := summaryCoveredOf(quoted); got != 5 {
		t.Fatalf("digest-quoted marker must not override the header coverage: got %d, want 5", got)
	}
	noWrap := provider.Message{Role: provider.RoleUser, Content: summaryCoveredLine(5)}
	if got := summaryCoveredOf(noWrap); got != 0 {
		t.Fatalf("non-summary message must parse covered=0, got %d", got)
	}
	bad := formatSummaryMessageCovered(SummaryKindRange, "note", -1)
	if got := summaryCoveredOf(bad); got != 0 {
		t.Fatalf("covered<0 wrapper must parse covered=0, got %d", got)
	}
	zero := formatSummaryMessageCovered(SummaryKindFull, "d", 0)
	if got := summaryCoveredOf(zero); got != 0 {
		t.Fatalf("covered=0 wrapper must parse covered=0, got %d", got)
	}
	if !strings.Contains(zero.Content, summaryCoveredLine(0)) {
		t.Fatal("covered=0 仍写行（写侧诚实落盘，读侧拒绝）")
	}
}

// 格式层④：identity 判据两侧同时成立——单 Origin（host 但非摘要包装）与单
// 前缀（摘要包装但 Origin 为 user，如第三方改写）都不认。
func TestTl2152IdentityJudgeNeedsBothHalves(t *testing.T) {
	hostNonSummary := provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginHost,
		Content: "<context-state>snapshot</context-state>"}
	if canonicalSummaryIdentity(hostNonSummary) {
		t.Fatal("host origin alone must not satisfy the identity judge（单 Origin 误判形态）")
	}
	summaryUserOrigin := formatSummaryMessageCovered(SummaryKindFull, "d", 5)
	summaryUserOrigin.Origin = provider.MessageOriginUser
	if canonicalSummaryIdentity(summaryUserOrigin) {
		t.Fatal("summary text alone must not satisfy the identity judge（单前缀失守形态 tl2130 族）")
	}
	if !canonicalSummaryIdentity(formatSummaryMessageCovered(SummaryKindFull, "d", 5)) {
		t.Fatal("Origin==host AND 摘要身份 must satisfy the judge")
	}
}

// tl2152DirectCommit 在快照 comparands 上构造一次 CAS 安装（压缩 pass 终点
// commitSummaryProjection 形态，CAS 是纯对账面不跑摘要请求）。
func tl2152DirectCommit(t *testing.T, a *Agent, snapCanonical []provider.Message, snapVersion uint64, summaryMsg provider.Message, covered int) (CompactionState, error) {
	t.Helper()
	projected := append([]provider.Message(nil), snapCanonical[0:1]...)
	projected = append(projected, summaryMsg)
	a.sess.compactionMu.Lock()
	projectionVersion := a.sess.compactionState.Projection.ProjectionVersion
	generation := a.sess.compactionState.Generation
	a.sess.compactionMu.Unlock()
	return a.commitSummaryProjection(summaryProjectionCommit{
		canonical: snapCanonical, projected: projected,
		transcriptVersion: snapVersion, projectionVersion: projectionVersion,
		generation: generation, trigger: CompactionTriggerManual,
		summary: unwrapSummaryText(summaryMsg), covered: covered,
		canonicalSummary: &summaryMsg,
	})
}

func tl2152Fixture(t *testing.T, path string) (*Agent, []provider.Message, uint64) {
	t.Helper()
	sess := NewSession("sys")
	sess.Add(userTurn("old request one"))
	sess.Add(assistantTurn("old answer one"))
	sess.Add(userTurn("live request"))
	msgs, version := sess.snapshotMessagesVersion()
	a := New(nil, tool.NewRegistry(), sess, Options{
		SessionPath: path, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	return a, msgs, version
}

// 写入侧①（破坏即红①·正）：全量压缩 commit 尾追加 canonical——commit 成功、
// canonical 尾部出现身份判据成立的摘要、covered 前缀哈希不受追加影响
// （sidecar 字节口径零变化）、第二次 commit 在含摘要 canonical 上照常成功
// （「写摘要后连续两次压缩 commit 成功」验收）。旧前提失效形态=实现改成
// 先 append，则同次 commit 即 errCompressStaleContext 压缩全失败——反证由
// TestTl2152AppendBeforeCommitFailsCAS 立红。
func TestTl2152CanonicalAppendAfterCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	a, msgs, version := tl2152Fixture(t, path)
	summaryMsg := formatSummaryMessageCovered(SummaryKindFull, "digest one", len(msgs))
	state, err := tl2152DirectCommit(t, a, msgs, version, summaryMsg, len(msgs))
	if err != nil {
		t.Fatalf("first commit: %v", err)
	}
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	if len(canonical) != len(msgs)+1 {
		t.Fatalf("canonical len after commit = %d, want %d (尾部追加恰一条)", len(canonical), len(msgs)+1)
	}
	appended := canonical[len(canonical)-1]
	if !canonicalSummaryIdentity(appended) {
		t.Fatalf("canonical tail must be the summary (Origin==host AND 摘要身份), got role=%q origin=%q", appended.Role, appended.Origin)
	}
	// sidecar 字节口径零变化：state 封的前缀哈希只盖 canonical[:covered]，
	// 追加在 covered 之外——对追加后 canonical 重算前缀哈希必须与 state 一致。
	if state.Projection.CoveredPrefixHash != coveredPrefixHash(canonical, state.Projection.CoveredCount) {
		t.Fatal("append must not disturb the sealed covered-prefix hash (CoveredPrefixHash 口径零变化)")
	}
	if !projectionValid(state, canonical) {
		t.Fatal("installed state must stay valid against the appended canonical")
	}
	// 同对象两目的地：侧车体内嵌副本与 canonical 追加副本逐字节相等。
	bodyCopy := state.Projection.Messages[len(state.Projection.Messages)-1]
	if bodyCopy.Content != appended.Content || bodyCopy.Origin != appended.Origin || bodyCopy.Role != appended.Role {
		t.Fatal("sidecar body copy and canonical copy must be byte-identical (按键去重的同键前提)")
	}
	// 第二次 commit：新快照（含追加摘要）上照常 CAS 成功。
	msgs2, version2 := a.sess.conversation.snapshotMessagesVersion()
	summaryMsg2 := formatSummaryMessageCovered(SummaryKindFull, "digest two", len(msgs2))
	if _, err := tl2152DirectCommit(t, a, msgs2, version2, summaryMsg2, len(msgs2)); err != nil {
		t.Fatalf("second commit over the appended canonical: %v", err)
	}
}

// 写入侧②（破坏即红①·反·旧前提失效形态立红）：先 append 后 commit 的次序
// 撞 CAS len 检查 → errCompressStaleContext。这是时序约束（append 晚于
// commit，compact_commit.go 硬伤①）的机制证据：实现若把追加挪到 commit 前，
// 本用例描述的失败就是生产形态。
func TestTl2152AppendBeforeCommitFailsCAS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	a, msgs, version := tl2152Fixture(t, path)
	// 模拟「先 append」：在 commit 前把摘要写进 live canonical。
	a.sess.conversation.Add(formatSummaryMessageCovered(SummaryKindFull, "early digest", len(msgs)))
	_, err := tl2152DirectCommit(t, a, msgs, version, formatSummaryMessageCovered(SummaryKindFull, "early digest", len(msgs)), len(msgs))
	if !errors.Is(err, errCompressStaleContext) {
		t.Fatalf("append-before-commit must fail the CAS with errCompressStaleContext, got %v", err)
	}
}

// 写入侧③（注意项④·只全量不局部）：canonicalSummary=nil（ranges 局部道）
// 零 canonical 追加——局部摘要照旧只写侧车，ranges 笔记 #n 坐标零漂移。
func TestTl2152RangesLaneWritesNoCanonicalSummary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	a, msgs, version := tl2152Fixture(t, path)
	projected := append([]provider.Message(nil), msgs[0:1]...)
	projected = append(projected, formatSummaryMessage(SummaryKindRange, "segment note"))
	a.sess.compactionMu.Lock()
	projectionVersion := a.sess.compactionState.Projection.ProjectionVersion
	generation := a.sess.compactionState.Generation
	a.sess.compactionMu.Unlock()
	if _, err := a.commitSummaryProjection(summaryProjectionCommit{
		canonical: msgs, projected: projected,
		transcriptVersion: version, projectionVersion: projectionVersion,
		generation: generation, trigger: CompactionTriggerModelRanges,
		summary: "segment note", covered: len(msgs),
	}); err != nil {
		t.Fatalf("ranges commit: %v", err)
	}
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	if len(canonical) != len(msgs) {
		t.Fatalf("ranges lane must not append to canonical: len = %d, want %d", len(canonical), len(msgs))
	}
	for _, m := range canonical {
		if isCompactionSummary(m) {
			t.Fatal("ranges lane must leave the canonical free of summary messages (局部摘要只在侧车)")
		}
	}
}

// 写入侧④（E2E 走真实安装道）：CompactNow → installFoldProjection →
// commitSummaryProjection 尾追加——canonical 尾部出现摘要、侧车体与 canonical
// 副本逐字节相等、covered 元数据行随行落盘。
func TestTl2152CompactNowAppendsSummaryToCanonical(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	prov := &fakeProvider{reply: "digest of the folded history"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	var appended []provider.Message
	for _, m := range canonical {
		if canonicalSummaryIdentity(m) {
			appended = append(appended, m)
		}
	}
	if len(appended) != 1 {
		t.Fatalf("canonical must carry exactly one summary after the fold, got %d", len(appended))
	}
	if canonical[len(canonical)-1].Content != appended[0].Content {
		t.Fatal("the summary must be the canonical TAIL message (B 方案尾部追加)")
	}
	covered := a.sess.compactionState.Projection.CoveredCount
	if got := summaryCoveredOf(appended[0]); got != covered {
		t.Fatalf("canonical summary coverage metadata = %d, want commit covered %d", got, covered)
	}
	body := a.sess.compactionState.Projection.Messages
	found := false
	for _, m := range body {
		if isCompactionSummary(m) && m.Content == appended[0].Content {
			found = true
		}
	}
	if !found {
		t.Fatal("sidecar body must embed the byte-identical summary copy")
	}
	if !projectionValid(a.sess.compactionState, canonical) {
		t.Fatal("installed state must stay valid against the appended canonical")
	}
}

// 读取侧①（破坏即红②·正）：出站视图里摘要恰一份——「侧车有体+canonical 有
// 摘要+C 指向摘要前」混合态。E2E：CompactNow 安装后（侧车体嵌摘要、canonical
// 尾部追加同字节副本、CoveredCount 指向摘要之前），modelVisibleMessages 与
// visibleInputForFold（fold 输入）都只含一份摘要，尾部原文不丢。
func TestTl2152WireServesSummaryExactlyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	prov := &fakeProvider{reply: "digest of the folded history"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	for _, view := range [][]provider.Message{a.modelVisibleMessages()} {
		if got := countRangesSummaries(view); got != 1 {
			t.Fatalf("wire view must serve exactly one summary copy, got %d (破坏即红②：双份进模型=红)", got)
		}
	}
	canonical, version := a.sess.conversation.snapshotMessagesVersion()
	foldInput, onProjection := a.visibleInputForFold(a.sess.compactionState, canonical, version)
	if !onProjection {
		t.Fatal("post-fold fold input must come from the projected view")
	}
	if got := countRangesSummaries(foldInput); got != 1 {
		t.Fatalf("fold input must serve exactly one summary copy, got %d", got)
	}
	// canonical 尾条 = 追加摘要（B 方案尾部追加形态）。
	if canonical[len(canonical)-1].Content != a.sess.compactionState.Projection.Messages[len(a.sess.compactionState.Projection.Messages)-1].Content {
		t.Fatal("canonical tail must be the appended summary copy")
	}
	// 尾部原文不被去重误伤：尾条原文（tail/ok 轮）仍在视图。
	visible := a.modelVisibleMessages()
	if visible[len(visible)-1].Content != "ok" {
		t.Fatalf("live tail must survive the dedup, last=%q", visible[len(visible)-1].Content)
	}
}

// 读取侧②（纯函数级混合态）：体=[sys,S]，covered 指向摘要前，canonical 尾部
// 含同键副本 → 拼接去重后视图=[sys,S,尾部原文]，同键恰一份；不同键摘要保留；
// 尾内自重复也收敛为一份；无摘要尾部走零拷贝快路（切片原样返回）。
func TestTl2152SpliceDedupKeysNotPositions(t *testing.T) {
	summary := formatSummaryMessageCovered(SummaryKindFull, "digest one", 5)
	body := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		summary,
	}
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("m1"), assistantTurn("m2"), userTurn("m3"),
		assistantTurn("m4"), userTurn("m5"),
		summary, // canonical 同字节副本（尾部追加形态）
		userTurn("m6 live"), assistantTurn("m7 live"),
	}
	proj := ContextProjection{Messages: body, CoveredCount: 5, CoveredPrefixHash: coveredPrefixHash(canonical, 5)}
	view := modelVisibleFromProjection(proj, canonical)
	if got := countRangesSummaries(view); got != 1 {
		t.Fatalf("key dedup must serve the summary once, got %d: %+v", got, view)
	}
	// covered=5 盖 [sys,m1..m4]；尾部 = [m5,S,m6,m7] 去重后 [m5,m6,m7]；
	// 视图 = [sys,S,m5,m6,m7]。
	if len(view) != 5 {
		t.Fatalf("view = %d messages, want 5 (canonical 副本被剥，原文全保)", len(view))
	}
	if view[2].Content != "m5" {
		t.Fatalf("uncovered raw m5 must survive the dedup, got %q", view[2].Content)
	}
	if view[len(view)-1].Content != "m7 live" || view[len(view)-2].Content != "m6 live" {
		t.Fatalf("live tail order broken: %+v", view[len(view)-2:])
	}
	// 不同键摘要保留：尾部另一条 range 笔记（体里没有）不去重。
	note := formatSummaryMessage(SummaryKindRange, "segment note #3-#5")
	canonical2 := append(append([]provider.Message(nil), canonical...), note)
	proj2 := ContextProjection{Messages: body, CoveredCount: 5, CoveredPrefixHash: coveredPrefixHash(canonical2, 5)}
	view2 := modelVisibleFromProjection(proj2, canonical2)
	if got := countRangesSummaries(view2); got != 2 {
		t.Fatalf("distinct-key summaries must both serve, got %d", got)
	}
	// 尾内自重复收敛：同键两条尾部副本 → 一份。
	canonical3 := append(append([]provider.Message(nil), canonical...), summary)
	proj3 := ContextProjection{Messages: body, CoveredCount: 5, CoveredPrefixHash: coveredPrefixHash(canonical3, 5)}
	view3 := modelVisibleFromProjection(proj3, canonical3)
	if got := countRangesSummaries(view3); got != 1 {
		t.Fatalf("within-tail duplicates must collapse, got %d", got)
	}
	// 无摘要尾部：快路返回原样（存量会话零行为变化面）。
	plain := []provider.Message{{Role: provider.RoleSystem, Content: "sys"}, userTurn("m1"), assistantTurn("m2")}
	tail := canonical[7:9] // [m6, m7] — 无摘要尾部
	if got := spliceCanonicalTailDedupSummary(plain, tail); len(got) != 2 || &got[0] != &tail[0] {
		t.Fatal("summary-free tail must pass through the zero-copy fast path")
	}
}

// 恢复道①（验收·删侧车自愈 E2E）：删侧车 → 重开 → 投影从 canonical 摘要链
// 重建（outcome≠全量重算，无 LLM 请求）——视图 = sys + 摘要 + 尾部活拼，
// billed 读数远低于全量 canonical；恢复态 sidecar 重发布，二次重开直接
// restored。
func TestTl2152DeleteSidecarRecoversFromCanonicalChain(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	prov := &fakeProvider{reply: "digest of the folded history"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if err := a.sess.conversation.Save(path); err != nil {
		t.Fatalf("save canonical with the appended summary: %v", err)
	}
	if err := os.Remove(ContextStatePath(path)); err != nil {
		t.Fatalf("delete sidecar: %v", err)
	}
	after := reopenProjectionAgent(t, path)
	snap := after.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid || snap.CheckpointState != "restored" {
		t.Fatalf("canonical recovery must restore the projection: valid=%v checkpoint=%q",
			snap.ProjectionValid, snap.CheckpointState)
	}
	if got := after.sess.compactionState.LastReceipt.Trigger; got != "canonical_recovery" {
		t.Fatalf("recovery receipt trigger = %q, want canonical_recovery", got)
	}
	visible := after.modelVisibleMessages()
	if got := countRangesSummaries(visible); got != 1 {
		t.Fatalf("recovered view must serve exactly one summary, got %d", got)
	}
	if visible[len(visible)-1].Content != "ok" {
		t.Fatalf("live tail must splice after the recovered summary, last=%q", visible[len(visible)-1].Content)
	}
	if snap.ProjectedTokens >= snap.CanonicalTokens {
		t.Fatalf("recovered billed = %d must sit below full canonical = %d (重建≠全量重算读数)",
			snap.ProjectedTokens, snap.CanonicalTokens)
	}
	// 恢复态随 LoadProjectionSidecar 的重发布通道落盘（receipt 保留
	// canonical_recovery 触发名是设计行为——receipt=历史记录）：侧车文件在盘、
	// 二次重开直接 restored。
	if _, err := os.Stat(ContextStatePath(path)); err != nil {
		t.Fatalf("recovered state must be republished to the sidecar path: %v", err)
	}
	second := reopenProjectionAgent(t, path)
	snap2 := second.ContextMaintenanceSnapshot()
	if !snap2.ProjectionValid || snap2.CheckpointState != "restored" {
		t.Fatalf("republished sidecar must load clean: valid=%v checkpoint=%q",
			snap2.ProjectionValid, snap2.CheckpointState)
	}
	// 水位单调：恢复态 transcript_version 不低于当前会话版本（注意项③ 新17 族）。
	liveVersion := second.sess.conversation.TranscriptVersion()
	if second.sess.compactionState.TranscriptVersion < liveVersion {
		t.Fatalf("recovered transcript version %d below live %d", second.sess.compactionState.TranscriptVersion, liveVersion)
	}
}

// 恢复道②（存量兼容·书签道兜底）：canonical 无摘要（迁移前形态）时
// canonical 道拒绝、tl2128 书签道照常恢复——两道共存不取代。纯函数级：
// recoverCanonicalSummaryProjection 对零摘要 canonical 返回 false。
func TestTl2152LegacyCanonicalFallsThroughToBookmarkLane(t *testing.T) {
	legacy := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("m1"), assistantTurn("m2"), userTurn("m3"),
	}
	if _, ok := recoverCanonicalSummaryProjectionForTest(t, legacy); ok {
		t.Fatal("canonical without summaries must refuse the canonical lane (存量会话走书签道)")
	}
	// legacy 形态摘要（有 kind 行无 covered 行——tl2128 后、tl2152 前的过渡写侧）
	// 也拒绝：无 coverage 元数据无法定位未摘要尾部，fail-closed。
	transitional := formatSummaryMessage(SummaryKindFull, "old digest")
	transitionalCanonical := append(append([]provider.Message(nil), legacy...), transitional)
	if _, ok := recoverCanonicalSummaryProjectionForTest(t, transitionalCanonical); ok {
		t.Fatal("coverage-less full anchors must refuse the canonical lane (covered 元数据=入场券)")
	}
}

func recoverCanonicalSummaryProjectionForTest(t *testing.T, canonical []provider.Message) (CompactionState, bool) {
	t.Helper()
	a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), canonical...)}, Options{}, event.Discard)
	// 恢复道要求调用方持 compactionMu（lineage key 走 Locked 变体）。
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	return a.recoverCanonicalSummaryProjection(canonical)
}

// 恢复道③（纯函数级）：链带 covered 元数据 → 重建合法投影，视图形状 =
// sys + 链 + 尾部（链上副本剥除），哈希按既有 helper 对当前 canonical 封齐，
// projectionValid 通过；坏形态（covered > 自身下标）拒绝 fail-closed。
func TestTl2152CanonicalChainRebuildShape(t *testing.T) {
	anchor := formatSummaryMessageCovered(SummaryKindFull, "digest of m1..m4", 5)
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("m1"), assistantTurn("m2"), userTurn("m3"), assistantTurn("m4"),
		anchor,
		userTurn("m5 live"), assistantTurn("m6 live"),
	}
	a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), canonical...)}, Options{}, event.Discard)
	rec, ok := a.recoverCanonicalSummaryProjection(canonical)
	if !ok {
		t.Fatal("canonical chain with coverage metadata must recover")
	}
	if !projectionValid(rec, canonical) {
		t.Fatal("rebuilt state must pass the validator")
	}
	if rec.Projection.CoveredCount != len(canonical) {
		t.Fatalf("rebuilt covered = %d, want len(canonical)=%d", rec.Projection.CoveredCount, len(canonical))
	}
	view := modelVisibleFromProjection(rec.Projection, canonical)
	if len(view) != 4 { // sys + anchor + m5 + m6 — 链上副本剥除后恰 4 条
		t.Fatalf("recovered view = %d messages, want 4 (sys+anchor+m5+m6)", len(view))
	}
	if !isCompactionSummary(view[1]) || view[1].Content != anchor.Content {
		t.Fatal("view slot 1 must be the canonical anchor copy")
	}
	if view[len(view)-1].Content != "m6 live" {
		t.Fatalf("live tail must splice after the anchor, last=%q", view[len(view)-1].Content)
	}
	// 坏形态 fail-closed：covered 越过自身下标（写入不可能形态）。
	bad := formatSummaryMessageCovered(SummaryKindFull, "bogus coverage", 99)
	badCanonical := append([]provider.Message{{Role: provider.RoleSystem, Content: "sys"}, userTurn("m1")}, bad)
	if _, ok := recoverCanonicalSummaryProjectionForTest(t, badCanonical); ok {
		t.Fatal("coverage beyond the anchor position must refuse (fail-closed)")
	}
}

// 恢复道④（hash-mismatch 丢弃分支·canonical 优先）：侧车在而失配、canonical
// 带权威链 → canonical 道赢（receipt trigger=canonical_recovery）；存量形态
// （canonical 无链）由既有 tl2128 书签道测试继续兜底（本文件不重复其断言）。
func TestTl2152CanonicalLaneWinsOnMismatchWhenChainPresent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	prov := &fakeProvider{reply: "digest of the folded history"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if err := a.sess.conversation.Save(path); err != nil {
		t.Fatalf("save canonical: %v", err)
	}
	// 第三方改写被覆盖段原文 → 重开时 hash_mismatch；canonical 链仍在。
	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("load for tamper: %v", err)
	}
	msgs, _ := loaded.snapshotMessagesVersion()
	for i := range msgs {
		if msgs[i].Content == "task" {
			msgs[i].Content = "task rewritten by a third-party edit"
			break
		}
	}
	loaded.Rewrite(msgs, "tl2152 fixture: covered-prefix edit")
	if err := loaded.Save(path); err != nil {
		t.Fatalf("save tampered canonical: %v", err)
	}
	after := reopenProjectionAgent(t, path)
	snap := after.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid || snap.CheckpointState != "restored" {
		t.Fatalf("canonical-first recovery must restore on mismatch: valid=%v checkpoint=%q",
			snap.ProjectionValid, snap.CheckpointState)
	}
	if got := after.sess.compactionState.LastReceipt.Trigger; got != "canonical_recovery" {
		t.Fatalf("mismatch recovery must ride the canonical lane, got trigger %q", got)
	}
	if got := countRangesSummaries(after.modelVisibleMessages()); got != 1 {
		t.Fatalf("recovered view must serve exactly one summary, got %d", got)
	}
}

// 消费者①（验收·导出过滤）：导出剥 canonical 权威摘要（判据同恢复道），
// 原文与第三方插入内容全量保留——迁移前导出的 canonical 本就无摘要，剥除即
// 与迁移前行为同构；旧二进制不会再把摘要当用户原话渲染/搜索。Exporter
// 级 E2E 走不通是预存 schema2 门问题（tl1227 读侧单路径化后恒拒，见
// session_export_v1.go 注释），语义在 stripCanonicalSummariesForExport 直测
// 钉住。
func TestTl2152ExportFilterStripsCanonicalSummaries(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("raw user question one"),
		assistantTurn("raw assistant answer one"),
		userTurn("raw user question two"),
		formatSummaryMessageCovered(SummaryKindFull, "digest of question one", 3),
		userTurn("raw user question three"),
	}
	got := stripCanonicalSummariesForExport(msgs)
	if len(got) != 5 {
		t.Fatalf("export filter = %d messages, want 5 (恰剥一条 canonical 摘要)", len(got))
	}
	for _, m := range got {
		if isCompactionSummary(m) {
			t.Fatalf("export must strip canonical summaries, found one: %.60q", m.Content)
		}
	}
	text := make([]string, 0, len(got))
	for _, m := range got {
		text = append(text, m.Content)
	}
	joined := strings.Join(text, "\n")
	for _, want := range []string{"raw user question one", "raw assistant answer one", "raw user question two", "raw user question three"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("export must keep raw content %q, got:\n%s", want, joined)
		}
	}
	// 身份判据两侧缺一不可在导出面同样成立：Origin 为 user 的摘要包装
	// （第三方插入形态）按用户内容保留，不剥；host 非摘要（宿主注入）保留。
	foreign := formatSummaryMessageCovered(SummaryKindFull, "third-party inserted digest", 2)
	foreign.Origin = provider.MessageOriginUser
	hostInject := provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginHost, Content: "<context-state>snapshot</context-state>"}
	mixed := []provider.Message{userTurn("kept question"), foreign, hostInject}
	got2 := stripCanonicalSummariesForExport(mixed)
	if len(got2) != 3 || !strings.Contains(got2[1].Content, "third-party inserted digest") {
		t.Fatalf("foreign-origin wrapper and host injections must be kept verbatim (user content), got %+v", got2)
	}
}

// 恢复道⑤（receipts-only 侧车）：侧车在而投影体空（no_maintenance_signal
// 丢弃形态）+ canonical 有链 → canonical 权威道兜底，不回退全量重算。
func TestTl2152ReceiptsOnlySidecarFallsToCanonicalLane(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	prov := &fakeProvider{reply: "digest of the folded history"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if err := a.sess.conversation.Save(path); err != nil {
		t.Fatalf("save canonical: %v", err)
	}
	// 覆写为 receipts-only 侧车（无投影体、无覆盖哈希、无 receipt）。
	if err := SaveCompactionState(path, CompactionState{TranscriptVersion: 7}); err != nil {
		t.Fatalf("write receipts-only sidecar: %v", err)
	}
	after := reopenProjectionAgent(t, path)
	snap := after.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid || snap.CheckpointState != "restored" {
		t.Fatalf("receipts-only sidecar must fall through to the canonical lane: valid=%v checkpoint=%q",
			snap.ProjectionValid, snap.CheckpointState)
	}
	if got := after.sess.compactionState.LastReceipt.Trigger; got != "canonical_recovery" {
		t.Fatalf("recovery must ride the canonical lane, got trigger %q", got)
	}
	if got := countRangesSummaries(after.modelVisibleMessages()); got != 1 {
		t.Fatalf("recovered view must serve exactly one summary, got %d", got)
	}
	// 注意项③（新17 水位族）：侧车在（:588 floor 已跑）时，恢复态水位必须
	// 承接侧车记录的单调轨迹（receipts-only 侧车写了 7），不得塌 0。
	if got := after.sess.compactionState.TranscriptVersion; got < 7 {
		t.Fatalf("recovered transcript version = %d, want >= 7 (承接侧车水位，tl1785 单调轨迹不塌)", got)
	}
}

// assertCanonicalAppendOnly (tl2152) 钉新契约：canonical = before 前缀逐字
// 保留 + 尾部追加权威摘要恰一条。旧契约（压缩后 canonical 全等）由本件迁移
// 替换——压缩不再改写历史（append-only 语义不变），摘要落主记录。
func assertCanonicalAppendOnly(t *testing.T, before []provider.Message, sess *Session) {
	t.Helper()
	assertCanonicalAppendOnlyN(t, before, sess, 1)
}

// appends = 压缩次数（每次成功压缩尾部追加一条；历史摘要按 append-only 语义
// 留在主记录——链式语义由侧车体 fold 承载，canonical 不回写）。
func assertCanonicalAppendOnlyN(t *testing.T, before []provider.Message, sess *Session, appends int) {
	t.Helper()
	after := sess.Snapshot()
	if len(after) != len(before)+appends {
		t.Fatalf("canonical = before + appended summaries: before=%d after=%d want_appends=%d", len(before), len(after), appends)
	}
	for i := range before {
		if !reflect.DeepEqual(before[i], after[i]) {
			t.Fatalf("canonical prefix message changed at slot %d: %+v", i, before[i])
		}
	}
	for i := len(before); i < len(after); i++ {
		if !isCompactionSummary(after[i]) {
			t.Fatalf("canonical append slot %d must be a summary: %+v", i, after[i])
		}
	}
}
