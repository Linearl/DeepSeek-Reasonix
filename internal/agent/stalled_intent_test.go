package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// #6 P0-c: the model announcing the next step instead of taking it.
func TestShouldNudgeStalledIntent(t *testing.T) {
	for _, text := range []string{
		"I'll now run the tests to confirm.",
		"Next, I will check the failing package.",
		"Let me now verify the build.",
		"About to patch the handler.",
	} {
		if !shouldNudgeStalledIntent(text) {
			t.Errorf("%q announces the next step and must be nudged", text)
		}
	}
	for _, text := range []string{
		"",
		"Done: the tests pass and the build is clean.",
		"The fix is applied; here is the diff.",
	} {
		if shouldNudgeStalledIntent(text) {
			t.Errorf("%q is a final answer and must not be nudged", text)
		}
	}
}

// 任务 1069 验收①：中文会话能命中——每个中文未来时短语 × 每个双字动词的
// 组合放在尾部最后一句里，都必须命中。
func TestShouldNudgeStalledIntentChinese(t *testing.T) {
	for _, phrase := range stalledIntentCNPromptPhrases {
		for _, verb := range stalledIntentCNVerbs {
			text := "工作已收尾。" + phrase + "我来" + verb + "一下后续细节。"
			if !shouldNudgeStalledIntent(text) {
				t.Errorf("%q (短语=%q 动词=%q 同句) announces the next step and must be nudged", text, phrase, verb)
			}
		}
	}
	// 句尾不带句号也要命中（尾句切分不能依赖标点收尾）。
	if !shouldNudgeStalledIntent("接下来我来检查一下") {
		t.Error("尾句无句号的中文承诺句必须命中")
	}
}

// 任务 1069 验收②：同句切分——两动词/短语分处不同句不误判；否定排除
// （完成态/转述主语）双向生效；尾句锚定（承诺句在正文中部不越界命中）。
func TestShouldNudgeStalledIntentChineseRejects(t *testing.T) {
	for _, text := range []string{
		"",           // 空文本
		"已检查完毕。",     // 完成态
		"不需要进一步操作。",  // 否定排除
		"我已修复了这个问题。", // 完成态「已」
		"你需要验证这个结果。", // 转述主语「你需要」
		"先看看现在的状态。",  // 单字动词「看」不在动词表，不得误伤
		"我会继续完善。",    // 「完善」不在动词表
		"之前先修复过，现在已检查完毕。",     // 尾句完成态，正文承诺句不得越界命中
		"接下来我来修复这个问题。已检查完毕。",  // 承诺句在前、完成句在尾——尾句锚定，不得命中
		"这个问题需要处理。接下来我来看看日志。", // 短语句只含动词、动词句只含短语——分句不命中
	} {
		if shouldNudgeStalledIntent(text) {
			t.Errorf("%q must not be nudged", text)
		}
	}
	// 否定排除是双向的：同句内出现否定标记，即便未来时标记+双字动词都满足也
	// 不命中（「接下来我来检查。不过此前已修复，无需再验证。」——尾句含
	// 「此前」「无需」）。
	if shouldNudgeStalledIntent("接下来我来检查。不过此前已修复，无需再验证。") {
		t.Error("尾句含否定标记时不得命中")
	}
	// 英文完成句不得命中（英文路径原有语义，本件零回归）。
	if shouldNudgeStalledIntent("The fix is applied; here is the diff.") {
		t.Error("英文完成句不得命中")
	}
}

// 任务 1069 验收②补充：尾句取最后一个非空句——尾部空行/空句不能让承诺句
// 「越界」被跳过。
func TestLastCNSentenceSkipsEmptyTail(t *testing.T) {
	if got := lastCNSentence("接下来我来修复。"); got != "接下来我来修复" {
		t.Errorf("lastCNSentence(正常尾句) = %q, 想要 %q", got, "接下来我来修复")
	}
	if got := lastCNSentence("接下来我来修复。\n\n"); got != "接下来我来修复" {
		t.Errorf("lastCNSentence(尾部空行) = %q, 想要跳过空句取最后一句", got)
	}
	if got := lastCNSentence(""); got != "" {
		t.Errorf("lastCNSentence(空) = %q, 想要空串", got)
	}
}

// 任务 1069 验收③：notice code 独立——run_loop 的 stalled-intent 路径发
// event.NoticeCodeStalledIntent（"stalled_intent"），不再是 executor_handoff。
func TestNoticeCodeStalledIntentIndependent(t *testing.T) {
	if event.NoticeCodeStalledIntent != "stalled_intent" {
		t.Fatalf("NoticeCodeStalledIntent = %q, want %q", event.NoticeCodeStalledIntent, "stalled_intent")
	}
	if event.NoticeCodeStalledIntent == event.NoticeCodeExecutorHandoff {
		t.Fatal("stalled-intent 必须用独立 notice code，不能与 executor_handoff 复用")
	}
}

// 任务 1069 验收③（tl2462 常开收口换代）：run_loop 端到端——一次中文
// 「宣布下一步」的回答触发恰好一次 nudge，notice code = stalled_intent；cap
// 达到后精确不再发。零配置零键：Standard 标即开闸（原 Options.StalledIntentNudge
// 已退役，打 ContinuationStandardFlow 标即恒开路径）。
func TestStalledIntentNudgeE2EChinese(t *testing.T) {
	ctxStandard := WithContinuationPolicy(context.Background(), ContinuationStandardFlow)
	mp := testutil.NewMock("m",
		testutil.Turn{Text: "配置已更新完毕。接下来我来检查一下服务是否正常启动。"},
		testutil.Turn{Text: "服务已确认正常。"},
		testutil.Turn{Text: "服务已确认正常，无进一步操作。"},
	)
	sink := &stalledNudgeSink{}
	a := New(mp, tool.NewRegistry(), NewSession(""), Options{}, sink)

	if err := a.Run(ctxStandard, "更新配置并检查服务状态"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := mp.CallCount(); got != 2 {
		t.Fatalf("provider calls = %d, want work round + exactly one nudge round", got)
	}
	if n := countStalledIntentNotices(sink); n != 1 {
		t.Fatalf("stalled_intent notices = %d, want exactly 1", n)
	}
	if n := countStalledIntentMessages(a); n != 1 {
		t.Fatalf("stalled-intent repair messages = %d, want exactly 1", n)
	}
	// 第二次 Run：回答为完成态，不再触发（cap=1）。
	if err := a.Run(ctxStandard, "继续"); err != nil {
		t.Fatalf("Run 2: %v", err)
	}
	if got := mp.CallCount(); got != 3 {
		t.Fatalf("provider calls after run 2 = %d, want no extra nudge round", got)
	}
	if n := countStalledIntentNotices(sink); n != 1 {
		t.Fatalf("stalled_intent notices after run 2 = %d, want still 1 (cap reached)", n)
	}
}

// 任务 1069 验收④（tl2462 常开收口换代）：恒开的边界不是开关——未打任何
// 续跑标的裸 agent（子代理/planner 等无 controller 标的运行面）依旧逐字零
// 行为（无 nudge 消息、无额外模型轮次、无 notice）。旧
// TestStalledIntentNudgeE2EOffByDefault 钉的「配置默认关」语义随收口退役。
func TestStalledIntentNudgeQuietWithoutContinuationTag(t *testing.T) {
	mp := testutil.NewMock("m",
		testutil.Turn{Text: "配置已更新完毕。接下来我来检查一下服务是否正常启动。"},
	)
	sink := &stalledNudgeSink{}
	a := New(mp, tool.NewRegistry(), NewSession(""), Options{}, sink)

	if err := a.Run(context.Background(), "更新配置并检查服务状态"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := mp.CallCount(); got != 1 {
		t.Fatalf("provider calls = %d, want exactly 1 without a continuation tag", got)
	}
	if n := countStalledIntentNotices(sink); n != 0 {
		t.Fatalf("stalled_intent notices = %d, want 0 without a continuation tag", n)
	}
	if n := countStalledIntentMessages(a); n != 0 {
		t.Fatalf("stalled-intent repair messages = %d, want 0 without a continuation tag", n)
	}
}

// 任务 1069 验收②补充（tl2462 常开收口换代）：cap 断言——intentNudges 达
// cap 后精确断言不再发 notice。原 stalled_intent_nudge_limit 旋钮随收口
// 退役（每轮恒 1，功能内部约束），「cap=2」构造场景随之不可建，删除。
func TestStalledIntentNudgeCapEnforced(t *testing.T) {
	// cap=1：两次 Run 都是中文承诺句，只有第一轮触发。
	ctxStandard := WithContinuationPolicy(context.Background(), ContinuationStandardFlow)
	mp := testutil.NewMock("m",
		testutil.Turn{Text: "接下来我来检查一下。"},
		testutil.Turn{Text: "接下来我来验证一下。"},
		testutil.Turn{Text: "已验证完毕。"},
	)
	sink := &stalledNudgeSink{}
	a := New(mp, tool.NewRegistry(), NewSession(""), Options{}, sink)
	for i := 0; i < 2; i++ {
		if err := a.Run(ctxStandard, fmt.Sprintf("turn %d", i)); err != nil {
			t.Fatalf("Run %d: %v", i, err)
		}
	}
	if n := countStalledIntentNotices(sink); n != 1 {
		t.Fatalf("stalled_intent notices = %d, want exactly 1 (cap=1 across 2 runs)", n)
	}
}

// Task 117（tl2462 换代）: stalledIntentNudgeEnabled 恒经
// hostContinuationEnabled——ExplicitFlow 与 StandardFlow 标均可达，无标的
// 裸 agent 保持关闭（常开的边界，不是开关）。破坏即红护栏②对偶面：若
// StandardFlow 判定回潮「还要 boot 快照键」，StandardFlow 分支即红。
func TestStalledIntentNudgeEnabled(t *testing.T) {
	// No tag: a bare agent stays quiet.
	a := &Agent{}
	if a.stalledIntentNudgeEnabled(context.Background()) {
		t.Error("bare agent without a continuation tag must not enable stalled-intent nudge")
	}
	// ContinuationExplicitFlow via context.
	ctxExplicit := WithContinuationPolicy(context.Background(), ContinuationExplicitFlow)
	if !(&Agent{}).stalledIntentNudgeEnabled(ctxExplicit) {
		t.Error("ContinuationExplicitFlow context must enable stalled-intent nudge")
	}
	// ContinuationStandardFlow via context (constant-on).
	ctxStandard := WithContinuationPolicy(context.Background(), ContinuationStandardFlow)
	if !(&Agent{}).stalledIntentNudgeEnabled(ctxStandard) {
		t.Error("ContinuationStandardFlow tag alone must enable stalled-intent nudge (tl2462 常开)")
	}
}

// Task 117（tl2462 换代）: stalledIntentNudgeCap 恒等于每轮 1 的功能内部
// 约束（原 limit 旋钮随收口退役）。
func TestStalledIntentNudgeCap(t *testing.T) {
	if got := (&Agent{}).stalledIntentNudgeCap(); got != maxStalledIntentNudges {
		t.Errorf("cap = %d, want %d", got, maxStalledIntentNudges)
	}
}

// stalledNudgeSink collects events for stalled-intent assertions.
type stalledNudgeSink struct {
	mu     sync.Mutex
	events []event.Event
}

func (s *stalledNudgeSink) Emit(e event.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func countStalledIntentNotices(s *stalledNudgeSink) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.events {
		if e.Kind == event.Notice && e.Code == event.NoticeCodeStalledIntent {
			n++
		}
	}
	return n
}

// countStalledIntentMessages counts host-injected stalled-intent repair
// messages in the session.
func countStalledIntentMessages(a *Agent) int {
	n := 0
	for _, m := range a.Session().Messages {
		if m.Origin == provider.MessageOriginHost && strings.Contains(m.Content, stalledIntentRetryMessage()) {
			n++
		}
	}
	return n
}

// Task 1070（tl2462 常开收口换代/破坏即红护栏②）: the Standard-flow
// continuation total gate is CONSTANT-ON — a ContinuationStandardFlow tag
// alone opens the bounded helpers (no lab switch, no boot snapshot key). If
// anyone reintroduces a flag judgment on this gate, the first assertion goes
// red. ExplicitFlow keeps its dedicated semantics; a bare agent without any
// tag/policy stays closed (the tag is the authority, 无标不续跑).
func TestHostContinuationStandardFlowGate(t *testing.T) {
	ctxStandard := WithContinuationPolicy(context.Background(), ContinuationStandardFlow)
	ctxExplicit := WithContinuationPolicy(context.Background(), ContinuationExplicitFlow)

	// Constant-on: the tag alone opens the gate (tl2462).
	if !(&Agent{}).hostContinuationEnabled(ctxStandard) {
		t.Error("StandardFlow tag alone must open the gate (tl2462 常开收口)")
	}
	// No tag and no policy: nothing reaches the gate (恒开的边界).
	if (&Agent{}).hostContinuationEnabled(context.Background()) {
		t.Error("an agent with no policy and no tag must keep the gate closed")
	}
	// Agent-level policy (non-context) counts as the tag authority.
	if !(&Agent{continuationPolicy: ContinuationStandardFlow}).hostContinuationEnabled(context.Background()) {
		t.Error("agent-level StandardFlow policy must open the gate")
	}
	// ExplicitFlow dedicated flows are unaffected.
	if !(&Agent{}).hostContinuationEnabled(ctxExplicit) {
		t.Error("ExplicitFlow must open the gate")
	}

	// stalledIntentNudgeEnabled rides the same gate（1069 判定器联调路径）.
	if !(&Agent{}).stalledIntentNudgeEnabled(ctxStandard) {
		t.Error("stalled-intent repair must be reachable on a bare StandardFlow tag (tl2462 常开)")
	}
	if !(&Agent{}).stalledIntentNudgeEnabled(ctxExplicit) {
		t.Error("stalled-intent repair must be reachable on an ExplicitFlow tag")
	}
	if (&Agent{}).stalledIntentNudgeEnabled(context.Background()) {
		t.Error("stalled-intent repair must stay closed without any continuation tag")
	}
}
