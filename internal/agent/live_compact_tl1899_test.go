package agent

// tl1899 验收矩阵测试（先写矩阵于 live_compact.go 头注释，逐态接线于此）。
//
// 十态：
//	①  off 零变化        TestLiveCompactOffZeroChange（破坏即红：off 仍切割即红）
//	②  on·切点纪律       TestLiveCompactTurnEndCutDiscipline
//	③  on·备份失败熔断   TestLiveCompactShadowBackupFailClosed（接缝 var 注入失败）
//	④  on·官方协作冷却   TestLiveCompactOfficialCooldown
//	⑤  停切线            TestLiveCompactStopLine（≥90%×窗口交官方）
//	⑥  回归              由 strip 表空纯跳过（TestLiveCompactStripMatchesByHash
//	                     反例半边）+ 既有 compact 族测试全绿共同钉住
//	⑦  渲染不变          TestLiveCompactTranscriptBytesUnchanged（canonical 深比对）
//	⑧  联动·投影失效     TestLiveCompactStripOnRebuild（方案 Z 核心断言）
//	⑨  联动·canonical 改写  TestLiveCompactCanonicalRewriteFailClosed
//	⑩  联动·多 writer+成本护栏  TestLiveCompactTryLockYields / TestLiveCompactNoRepeatWork
//
// 开关组合（×ranges×model 三开关 8 组合）：TestLiveCompactSwitchCombos；
// live+ranges 双开协同：TestLiveCompactRangesDoubleOnSynergy。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// bigToolResult 是一个 ≥8K 计费 token 的工具结果负载（冷标定 ~4 字节/token，
// 36_000 字节 ≈ 9000 token，稳过 liveCompactPointerMinTokens=8192）。
func bigToolResult(tag string) string {
	return strings.Repeat(tag, 36000)
}

// liveCompactSession 组一个 raw 会话：system + turns 轮对话，其中
// cuttableTurns（从第 1 轮起）每轮带一个大工具结果——它们会落入可切窗口
// （第 4 轮起进入 keepRounds=3 保留尾，不可切）。
func liveCompactSession(turns, cuttableTurns int) *Session {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)},
	}
	for i := 0; i < turns; i++ {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: "live question " + string(rune('a'+i))},
			provider.Message{Role: provider.RoleAssistant, Content: "working"},
			provider.Message{Role: provider.RoleTool, Name: "bash", ToolCallID: "call-" + string(rune('a'+i)),
				Content: "small output"},
		)
		if i < cuttableTurns {
			msgs = append(msgs, provider.Message{Role: provider.RoleTool, Name: "read", ToolCallID: "call-big-" + string(rune('a'+i)),
				Content: bigToolResult("B") + "\n" + tagLine("BIG"+string(rune('a'+i)))})
		}
	}
	return &Session{Messages: msgs}
}

func tagLine(tag string) string { return "MARKER:" + tag + ":END" }

// isolateLiveCompactConfig 把 REASONIX_HOME 指到临时目录并落三开关组合，
// 隔离宿主真实配置（ranges 测试同款）。
func isolateLiveCompactConfig(t *testing.T, live, ranges, model bool) {
	t.Helper()
	isolateLiveCompactConfigAt(t, live, ranges, model)
}

// isolateLiveCompactConfigAt 返回配置 home（shadow 测试在同一个 home 下建
// projects 树——MemoryUserDir=REASONIX_STATE_HOME 或 REASONIX_HOME）。
func isolateLiveCompactConfigAt(t *testing.T, live, ranges, model bool) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if err := cfg.SetExperimentalLiveCompact(live); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetExperimentalRangesCompact(ranges); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetExperimentalModelRangesCompact(model); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	return home
}

// liveCompactAgent 组装带脚本 provider 的 Agent。
func liveCompactAgent(t *testing.T, sess *Session, replies ...string) (*Agent, *rangesScriptProvider) {
	t.Helper()
	prov := &rangesScriptProvider{fallback: strings.Repeat("D", 20000)}
	prov.replies = append(prov.replies, replies...)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 1_000_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	return a, prov
}

func viewContains(a *Agent, needle string) bool {
	for _, m := range a.modelVisibleMessages() {
		if strings.Contains(m.Content, needle) {
			return true
		}
	}
	return false
}

func canonicalOf(a *Agent) []provider.Message {
	msgs, _ := a.sess.conversation.snapshotMessagesVersion()
	return msgs
}

func messagesEqual(a, b []provider.Message) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Content != b[i].Content || a[i].Role != b[i].Role || a[i].ToolCallID != b[i].ToolCallID {
			return false
		}
	}
	return true
}

// 验收①：off 零变化——settlement 直返，不装投影、不动 canonical。
// 破坏即红对偶：若有人把开关读取改成恒真或把接线挪到门槛之前，本测试先红。
func TestLiveCompactOffZeroChange(t *testing.T) {
	isolateLiveCompactConfig(t, false, false, false)
	sess := liveCompactSession(5, 3)
	a, _ := liveCompactAgent(t, sess)
	before := canonicalOf(a)
	beforeView := a.modelVisibleMessages()

	a.liveCompactTurnSettlement(time.Now())

	if got := a.sess.compactionState.Projection.ProjectionVersion; got != 0 {
		t.Fatalf("off: a projection was installed (version %d) — the trigger must not fire with the switch off", got)
	}
	if table := a.sess.liveCompactTable.Load(); table != nil {
		t.Fatalf("off: the pointer table was written (%d entries)", len(table.Entries))
	}
	if !messagesEqual(before, canonicalOf(a)) {
		t.Fatal("off: canonical transcript changed")
	}
	if !messagesEqual(beforeView, a.modelVisibleMessages()) {
		t.Fatal("off: the model-visible view changed (byte-level projection contract)")
	}
}

// 验收②：on·切点纪律——切点在地板（无卡片=系统头）与保留尾之间；单刀
// ≤32K；keepRounds=3 逐字；占位文本进投影体；canonical 不动（验收⑦同钉）。
func TestLiveCompactTurnEndCutDiscipline(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(5, 3) // 轮1-3 带大结果；轮3 已在保留尾边界内侧
	a, _ := liveCompactAgent(t, sess)
	before := canonicalOf(a)

	a.liveCompactTurnSettlement(time.Now())

	if !viewContains(a, liveCompactPointerLead) {
		t.Fatal("cut: the projection view carries no pointer note")
	}
	if viewContains(a, tagLine("BIGa")) || viewContains(a, tagLine("BIGb")) {
		t.Fatal("cut: pointerized payloads still ride the view")
	}
	// 保留尾逐字：第 3 新用户轮（含其大结果）不动。
	if !viewContains(a, tagLine("BIGc")) {
		t.Fatal("cut: the kept tail lost verbatim content (keepRounds=3)")
	}
	// 单刀上限：若三刀齐下会超 32K（3×9K=27K 不超——构造上把上限测试交给
	// 组装断言：这里验证表条目与刀数一致）。
	table := a.sess.liveCompactTable.Load()
	if table == nil || table.CutCount != 1 {
		t.Fatalf("cut: pointer table not recorded after install (cut_count=%d)", tableCutCount(table))
	}
	if total := tableCutTokens(table); total > liveCompactCutMaxTokens {
		t.Fatalf("cut: single cut shed %d tokens > cap %d", total, liveCompactCutMaxTokens)
	}
	if !messagesEqual(before, canonicalOf(a)) {
		t.Fatal("cut: canonical transcript changed (rendering-authority violation)")
	}
}

func tableCutCount(table *LiveCompactTable) int {
	if table == nil {
		return 0
	}
	return table.CutCount
}

func tableCutTokens(table *LiveCompactTable) int {
	if table == nil {
		return 0
	}
	sum := 0
	for _, e := range table.Entries {
		sum += e.ElidedTokens
	}
	return sum
}

// 验收③：备份失败=该刀不切+原文保留（fail-closed）。接缝是 var：阶段 2
// 实现换入前，失败注入即可钉死熔断纪律。
func TestLiveCompactShadowBackupFailClosed(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(5, 3)
	a, _ := liveCompactAgent(t, sess)
	prev := liveCompactShadowBackupFn
	liveCompactShadowBackupFn = func(*Agent, []liveCompactCutRecord, []provider.Message, []provider.Message) error {
		return context.DeadlineExceeded
	}
	defer func() { liveCompactShadowBackupFn = prev }()

	a.liveCompactTurnSettlement(time.Now())

	if a.sess.liveCompactTable.Load() != nil {
		t.Fatal("fail-closed: a cut installed despite the shadow backup failing")
	}
	if viewContains(a, liveCompactPointerLead) {
		t.Fatal("fail-closed: the view was pointerized despite the backup failing")
	}
	if !strings.Contains(bigToolResult("B"), "B") || !viewContains(a, tagLine("BIGa")) {
		t.Fatal("fail-closed: the original payload left the view")
	}
}

// 验收④：官方摘要后冷却窗（默认 1 回合）——本回合内装上过官方折叠
// （lastCompactionSuccessAt > turnStart）→ 本轮末不切。
func TestLiveCompactOfficialCooldown(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(5, 3)
	a, _ := liveCompactAgent(t, sess)
	turnStart := time.Now()
	a.sess.lastCompactionSuccessAt.Store(time.Now().UnixMilli() + 5) // 本回合内的官方安装

	a.liveCompactTurnSettlement(turnStart)

	if a.sess.liveCompactTable.Load() != nil {
		t.Fatal("cooldown: a cut ran inside the post-official-fold cooldown window")
	}
}

// 验收⑤：停切线——估算视图 ≥ 90%×窗口 → 不切交官方（bigGate 65 万绝对值
// 的窗口比例映射；1M 窗下 65 万形同虚设、90% 比例照常咬合）。
func TestLiveCompactStopLine(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	// 小窗口：视图估算必然 ≥ 90%×窗口（构造视图 ~200K token，窗口 100K）。
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)},
	}
	for i := 0; i < 5; i++ {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: "q" + string(rune('a'+i))},
			provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("w", 20000)},
			provider.Message{Role: provider.RoleTool, Name: "read", ToolCallID: "call-" + string(rune('a'+i)),
				Content: bigToolResult("B")},
		)
	}
	sess := &Session{Messages: msgs}
	a, _ := liveCompactAgent(t, sess)
	a.contextWindow = 50_000

	a.liveCompactTurnSettlement(time.Now())

	if a.sess.liveCompactTable.Load() != nil {
		t.Fatal("stop-line: a cut ran past the 90 percent-of-window stop line")
	}
}

// 验收⑦（渲染不变，独立于②再钉一次）：切割前后 canonical 逐字节深比对，
// 覆盖 tool RawContent/ProviderContent 面——UI 权威源不动。
func TestLiveCompactTranscriptBytesUnchanged(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(6, 4)
	a, _ := liveCompactAgent(t, sess)
	before, _ := a.sess.conversation.snapshotMessagesVersion()
	beforeJSON := marshalForTest(before)

	a.liveCompactTurnSettlement(time.Now())

	after, _ := a.sess.conversation.snapshotMessagesVersion()
	if afterJSON := marshalForTest(after); beforeJSON != afterJSON {
		t.Fatal("transcript bytes changed across a live-compact cut (UI rendering authority)")
	}
}

// 验收⑧（方案 Z 核心断言）：投影失效 → rebuild 的 fold 输入先按指针表剥离
// ——摘要请求携带占位文本、不携带原始负载；指针表跨失效存活。
func TestLiveCompactStripOnRebuild(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(6, 4)
	a, prov := liveCompactAgent(t, sess, strings.Repeat("D", 20000))

	a.liveCompactTurnSettlement(time.Now())
	if a.sess.liveCompactTable.Load() == nil {
		t.Fatal("precondition: the cut did not install a pointer table")
	}

	// 投影按既有语义失效（rewind 族路径）——表必须存活（方案 Z）。
	a.invalidateProjection("test_rewind")
	if a.sess.liveCompactTable.Load() == nil {
		t.Fatal("方案 Z: the pointer table died with the projection invalidation")
	}

	// rebuild：从 canonical 重折——摘要输入必须已剥离。
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("rebuild compact: %v", err)
	}
	reqs := prov.requests()
	if len(reqs) == 0 {
		t.Fatal("rebuild: no summary request captured")
	}
	input := requestInputText(reqs[len(reqs)-1])
	if !strings.Contains(input, liveCompactPointerLead) {
		t.Fatal("方案 Z: the rebuild fold input was not stripped through the pointer table")
	}
	if strings.Contains(input, tagLine("BIGa")) {
		t.Fatal("方案 Z: the rebuild fold input re-carried a shed payload (循环做工)")
	}
}

// 验收⑨：外部改写 canonical → hash_mismatch 照常 drop（fail-closed 不因
// live_compact 放宽）；指针表条目按内容哈希匹配，改写后的字节剥不到。
func TestLiveCompactCanonicalRewriteFailClosed(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(6, 4)
	a, _ := liveCompactAgent(t, sess)

	a.liveCompactTurnSettlement(time.Now())
	state := a.sess.compactionState
	if state.Projection.CoveredCount == 0 {
		t.Fatal("precondition: no projection installed")
	}

	// 第三方改写 covered 前缀内的一条 canonical 消息。
	msgs, _ := a.sess.conversation.snapshotMessagesVersion()
	edited := append([]provider.Message(nil), msgs...)
	edited[2] = provider.Message{Role: edited[2].Role, Content: edited[2].Content + " tampered", ToolCallID: edited[2].ToolCallID}
	if reason := projectionInvalidReason(state, edited); reason != projectionFailHashMismatch {
		t.Fatalf("fail-closed: tampered canonical returned reason %q, want %q", reason, projectionFailHashMismatch)
	}

	// 剥离半边：改写后的字节哈希不再命中表条目 → strip 不动它（不错剥）。
	stripped := liveCompactStrip(a.sess.liveCompactTable.Load(), edited)
	if !strings.Contains(stripped[2].Content, "tampered") {
		t.Fatal("strip mis-hit a rewritten message (hash matching must be exact)")
	}
}

// 验收⑩·多 writer：compactionRunMu 被占（ranges fold/官方 fold 在途）→
// TryLock 让路，本轮末放弃、零等待、零安装。
func TestLiveCompactTryLockYields(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(5, 3)
	a, _ := liveCompactAgent(t, sess)

	a.sess.compactionRunMu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.liveCompactTurnSettlement(time.Now())
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("settlement blocked on the run lock (must TryLock-yield)")
	}
	a.sess.compactionRunMu.Unlock()
	if a.sess.liveCompactTable.Load() != nil {
		t.Fatal("yield: a cut installed while another transaction held the lock")
	}
}

// 验收⑩·成本护栏：同一批内容重复结算不重复安装（无新候选=无新刀）——
// 防循环做工的量化反向断言；且本道永不 kick rebuild。
func TestLiveCompactNoRepeatWork(t *testing.T) {
	isolateLiveCompactConfig(t, true, false, false)
	sess := liveCompactSession(6, 4)
	a, _ := liveCompactAgent(t, sess)

	a.liveCompactTurnSettlement(time.Now())
	table := a.sess.liveCompactTable.Load()
	if table == nil {
		t.Fatal("precondition: first settlement did not install")
	}
	version := a.sess.compactionState.Projection.ProjectionVersion

	a.liveCompactTurnSettlement(time.Now())
	table2 := a.sess.liveCompactTable.Load()
	if table2 == nil || table2.CutCount != table.CutCount {
		t.Fatalf("repeat work: cuts went %d -> %d without new content", table.CutCount, tableCutCount(table2))
	}
	if a.sess.compactionState.Projection.ProjectionVersion != version {
		t.Fatal("repeat work: a second projection was installed for the same content")
	}
	if a.sess.rebuildPending.Load() {
		t.Fatal("cost guard: the lane armed a projection rebuild by itself")
	}
}

// 开关组合矩阵（三开关 8 组合逐态）：settlement 只在 live 开时落刀；
// ranges 通道只在 ranges 开时武装；model 开关不改变这两者（它只管工具注入
// 与发起权，tl1419 语义）。
func TestLiveCompactSwitchCombos(t *testing.T) {
	type combo struct {
		live, ranges, model bool
		wantCut             bool
		wantRangesArmed     bool
	}
	rows := []combo{
		{false, false, false, false, false},
		{true, false, false, true, false},
		{false, true, false, false, true},
		{false, false, true, false, false},
		{true, true, false, true, true},
		{true, false, true, true, false},
		{false, true, true, false, true},
		{true, true, true, true, true},
	}
	for i, row := range rows {
		row := row
		t.Run(comboName(row), func(t *testing.T) {
			isolateLiveCompactConfig(t, row.live, row.ranges, row.model)
			sess := liveCompactSession(6, 4)
			a, _ := liveCompactAgent(t, sess, strings.Repeat("D", 20000))

			a.liveCompactTurnSettlement(time.Now())
			installed := a.sess.liveCompactTable.Load() != nil
			if installed != row.wantCut {
				t.Fatalf("live=%v: cut installed=%v, want %v", row.live, installed, row.wantCut)
			}
			// ranges 通道武装判定（压力道、低于触发线的软门槛全过形态）。
			policy := ContextPreparePolicy{Trigger: CompactionTriggerPressure}
			if got := rangesCompactArmed(a, policy, 1000, 5000, 9000); got != row.wantRangesArmed {
				t.Fatalf("ranges=%v/model=%v: rangesCompactArmed=%v, want %v", row.ranges, row.model, got, row.wantRangesArmed)
			}
			_ = i
		})
	}
}

func comboName(c struct {
	live, ranges, model bool
	wantCut             bool
	wantRangesArmed     bool
}) string {
	var b strings.Builder
	b.WriteString("live=")
	b.WriteString(boolWord(c.live))
	b.WriteString(" ranges=")
	b.WriteString(boolWord(c.ranges))
	b.WriteString(" model=")
	b.WriteString(boolWord(c.model))
	return b.String()
}

func boolWord(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

// 双开协同（专章 §六正向叠加）：live 先指针化区段 → ranges 再折同区段，
// 折叠输入只见占位文本（节省自然变小、负载不重进摘要）——互斥靠既有收益
// 尺，零新机制。
func TestLiveCompactRangesDoubleOnSynergy(t *testing.T) {
	isolateLiveCompactConfig(t, true, true, true)
	// 夹具与 ranges 测试（compact_ranges_tl1397_test.go）同参数：30 轮种子、
	// 50K 窗、30K 字符基线摘要——保头前缀占主导（tl1396 态③几何门 95% 线
	// 的形状前提），基线卡片才装得上。
	sess := rangesSeedSession(30)
	a, prov := liveCompactAgent(t, sess, strings.Repeat("D", 30000), strings.Repeat("n", 600))
	a.contextWindow = 50_000
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	if countRangesSummaries(a.modelVisibleMessages()) != 1 {
		t.Fatal("precondition: baseline digest missing")
	}
	// 新工作：4 轮 delta，中间插一个大工具结果——第 4 轮追加后它滑出
	// keepRounds=3 保留尾，进入可切窗口。
	addRangesDelta(sess, 1)
	sess.Add(provider.Message{Role: provider.RoleTool, Name: "read", ToolCallID: "call-big-d0",
		Content: bigToolResult("B") + "\n" + tagLine("BIGdelta")})
	addRangesDelta(sess, 3)
	a.liveCompactTurnSettlement(time.Now())
	if a.sess.liveCompactTable.Load() == nil {
		t.Fatal("synergy: the live cut did not install beside ranges")
	}

	// ranges 再折同区段：折叠输入只见占位文本（协同正向断言）。锁内调用
	// （协同点①同形态）。
	a.sess.compactionRunMu.Lock()
	report, err := a.compactRangesFoldLocked(context.Background(), CompactionTriggerPressure, "")
	a.sess.compactionRunMu.Unlock()
	if err != nil {
		t.Fatalf("ranges fold: %v", err)
	}
	if report.outcome != CompactionInstalled {
		t.Fatalf("synergy: ranges fold declined (%s) — the placeholder shed segment should still fold on its own segment tokens", report.reason)
	}
	noteReq := prov.requests()[len(prov.requests())-1]
	noteInput := requestInputText(noteReq)
	if strings.Contains(noteInput, tagLine("BIGdelta")) {
		t.Fatal("synergy: the ranges note request re-carried a pointerized payload")
	}
	if !strings.Contains(noteInput, liveCompactPointerLead) {
		t.Fatal("synergy: the ranges note request lost the pointer note (segment shape drifted)")
	}
}

// strip 反例半边（验收⑥回归面）：表空=纯跳过；表条目哈希不命中=零改动。
// tl1875 detachedCopy 剥离管线与全部既有摘要路径在本函数非活动时零影响。
func TestLiveCompactStripMatchesByHash(t *testing.T) {
	msg := provider.Message{Role: provider.RoleTool, Name: "read", ToolCallID: "c1", Content: bigToolResult("B")}
	region := []provider.Message{msg}

	// 表空：原样返回（同一 slice，零拷贝）。
	if got := liveCompactStrip(nil, region); len(got) != 1 || &got[0] != &region[0] {
		t.Fatal("strip: an empty table must be a pure skip")
	}
	// 哈希不命中：零改动。
	table := &LiveCompactTable{Entries: []LiveCompactEntry{{ContentHash: "deadbeef", ElidedTokens: 999}}}
	got := liveCompactStrip(table, region)
	if got[0].Content != msg.Content {
		t.Fatal("strip: an unmatched entry mutated the region")
	}
	// 命中：替换为占位。
	table.Entries[0] = LiveCompactEntry{ContentHash: liveCompactContentHash(msg.Content), ElidedTokens: 9000}
	got = liveCompactStrip(table, region)
	if !liveCompactIsPointerNote(got[0].Content) {
		t.Fatal("strip: a matching entry did not pointerize")
	}
	if got[0].ToolCallID != msg.ToolCallID || got[0].Role != msg.Role {
		t.Fatal("strip: pairing fields must survive the pointerization")
	}
	// 原始 region 不被就地改写（调用方持有共享 slice 的场景安全）。
	if msg.Content != bigToolResult("B") {
		t.Fatal("strip: mutated the caller's slice in place")
	}
}

func marshalForTest(msgs []provider.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(string(m.Role))
		b.WriteByte('|')
		b.WriteString(m.ToolCallID)
		b.WriteByte('|')
		b.WriteString(m.Name)
		b.WriteByte('|')
		b.WriteString(m.Content)
		b.WriteByte('|')
		b.WriteString(m.RawContent)
		b.WriteByte('|')
		b.WriteString(m.ProviderContent)
		b.WriteByte('\n')
	}
	return b.String()
}

// 静态断言：compile-time guard，防止夹具与实现漂移。
var (
	_ = sync.Mutex{}
	_ = provider.RoleTool
	_ = tool.NewRegistry
)

// 阶段二验收③落地面：shadow 审计件启用后——
//
//	a) 正常路径：切割前后审计件落盘、内容含原文与元数据；切割照常安装；
//	b) 写失败：该刀不切 + 熔断置位（后续结算跳刀）+ 原文保留。
func TestLiveCompactShadowWritesAuditCopy(t *testing.T) {
	home := isolateLiveCompactConfigAt(t, true, false, false)
	sessDir := filepath.Join(home, "projects", "-C-tmp-proj", "sessions")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	sess := liveCompactSession(6, 4)
	a, _ := liveCompactAgent(t, sess)
	sessionPath := filepath.Join(sessDir, "shadow-audit-test.jsonl")
	a.BindSessionPath(sessionPath, false)

	a.liveCompactTurnSettlement(time.Now())

	table := a.sess.liveCompactTable.Load()
	if table == nil {
		t.Fatal("shadow on: the cut did not install")
	}
	shadowDir := filepath.Join(home, "projects", "-C-tmp-proj", "live-compact-shadow", "shadow-audit-test")
	entries, err := os.ReadDir(shadowDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("shadow on: no audit copy under %s (err=%v)", shadowDir, err)
	}
	blob, err := os.ReadFile(filepath.Join(shadowDir, entries[0].Name()))
	if err != nil {
		t.Fatalf("shadow on: read audit copy: %v", err)
	}
	if !strings.Contains(string(blob), tagLine("BIGa")) {
		t.Fatal("shadow on: the audit copy lost the original payload")
	}
	// canonical 仍是原文权威（审计件只是副本）。
	if !viewContains(a, tagLine("BIGd")) || !containsCanonical(a, tagLine("BIGa")) {
		t.Fatal("shadow on: canonical authority broken")
	}
}

// 熔断传播：审计件写失败 → 该刀不切 + 断路器置位（下一结算直接跳刀）。
func TestLiveCompactShadowCircuitBreaks(t *testing.T) {
	home := isolateLiveCompactConfigAt(t, true, false, false)
	sessDir := filepath.Join(home, "projects", "-C-tmp-proj", "sessions")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	sess := liveCompactSession(6, 4)
	a, _ := liveCompactAgent(t, sess)
	a.BindSessionPath(filepath.Join(sessDir, "circuit-test.jsonl"), false)
	// 注入失败面：shadow 目录名被同名文件占位 → MkdirAll 必失败。
	blocker := filepath.Join(home, "projects", "-C-tmp-proj", "live-compact-shadow")
	if err := os.WriteFile(blocker, []byte("not a dir"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	liveCompactShadowResetForTest()
	defer liveCompactShadowResetForTest()

	a.liveCompactTurnSettlement(time.Now())

	if a.sess.liveCompactTable.Load() != nil {
		t.Fatal("fail-closed: a cut installed despite the shadow write failing")
	}
	if !liveCompactShadowBroken.Load() {
		t.Fatal("circuit: the breaker did not trip on the write failure")
	}
	// 熔断后即便移除阻塞面也不再落刀（进程级断路，重启即重试）。
	if err := os.Remove(blocker); err != nil {
		t.Fatalf("remove blocker: %v", err)
	}
	a.liveCompactTurnSettlement(time.Now())
	if a.sess.liveCompactTable.Load() != nil {
		t.Fatal("circuit: a cut ran while the breaker was tripped")
	}
}

func containsCanonical(a *Agent, needle string) bool {
	for _, m := range canonicalOf(a) {
		if strings.Contains(m.Content, needle) {
			return true
		}
	}
	return false
}

// 方案 Z 持久化半边：指针表随 sidecar 落盘、重启加载时重新播种——重启后
// rebuild 的 fold 输入剥离照常工作（不只是进程内存活）。
func TestLiveCompactTableRoundTripsAcrossRestart(t *testing.T) {
	home := isolateLiveCompactConfigAt(t, true, false, false)
	sessDir := filepath.Join(home, "projects", "-C-tmp-proj", "sessions")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	sess := liveCompactSession(6, 4)
	a, _ := liveCompactAgent(t, sess)
	sessionPath := filepath.Join(sessDir, "roundtrip-test.jsonl")
	a.BindSessionPath(sessionPath, false)
	a.liveCompactTurnSettlement(time.Now())
	if a.sess.liveCompactTable.Load() == nil {
		t.Fatal("precondition: no cut installed")
	}

	// 重启形态：新 Agent 从 sidecar 播种。
	reborn := New(&rangesScriptProvider{fallback: strings.Repeat("D", 20000)}, tool.NewRegistry(),
		&Session{Messages: canonicalOf(a)}, Options{ContextWindow: 1_000_000, CompactRatio: 0.8, RecentKeep: 2}, event.Discard)
	reborn.BindSessionPath(sessionPath, true)
	table := reborn.sess.liveCompactTable.Load()
	if table == nil || table.CutCount == 0 {
		t.Fatal("round-trip: the pointer table was not re-seeded from the sidecar on load")
	}
	// 播种后 strip 照常工作（canonical 侧剥离命中）。
	stripped := reborn.liveCompactStripRegion([]provider.Message{{Role: provider.RoleTool, Name: "read",
		Content: bigToolResult("B") + "\n" + tagLine("BIGa")}})
	if !liveCompactIsPointerNote(stripped[0].Content) {
		t.Fatal("round-trip: the re-seeded table did not strip canonical content")
	}
}
