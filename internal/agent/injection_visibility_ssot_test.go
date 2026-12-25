package agent

import (
	"slices"
	"testing"

	"reasonix/internal/injectionvisibility"
	"reasonix/internal/provider"
)

// tl2508：发射端锚点 ↔ SSOT 同步钉——SSOT 锚点与本包产生端识别标记任一侧
// 漂移即红（前端手工镜像两次漏同步 tl2133/tl2155 同族教训：靠测试钉同步）。

// 全量扫描断言①：compaction briefing 首行（compactionInstruction 稳定 lead，
// IsHostProtocolMessage 的识别键）必须逐字出现在 SSOT compaction_briefing 的
// leads 里且 action=hidden。
func TestSSOTCarriesCompactionBriefingLead(t *testing.T) {
	rs := injectionvisibility.Default()
	inj, ok := rs.InjectionByID(injectionvisibility.IDCompactionBriefing)
	if !ok {
		t.Fatal("SSOT missing compaction_briefing entry")
	}
	if inj.Action != injectionvisibility.ActionHidden {
		t.Fatalf("compaction_briefing action = %q, want hidden", inj.Action)
	}
	if !slices.Contains(inj.Leads, compactionBriefingLead) {
		t.Fatalf("SSOT compaction_briefing leads missing emitter lead %q (发射端漂移即红，改注入文案必须同步 rules.json)", compactionBriefingLead)
	}
}

// 全量扫描断言②：TransientUserBlockTags 注册表 ↔ SSOT host_transient_block
// tags 集合相等（前端手工镜像退役，此钉接管 tl2133 家族的镜像同步职责）。
func TestSSOTCarriesTransientBlockRegistry(t *testing.T) {
	rs := injectionvisibility.Default()
	inj, ok := rs.InjectionByID(injectionvisibility.IDHostTransientBlock)
	if !ok {
		t.Fatal("SSOT missing host_transient_block entry")
	}
	if inj.Action != injectionvisibility.ActionFolded {
		t.Fatalf("host_transient_block action = %q, want folded", inj.Action)
	}
	for _, tag := range TransientUserBlockTags {
		if !slices.Contains(inj.Tags, tag) {
			t.Fatalf("SSOT host_transient_block tags missing registry tag %q", tag)
		}
	}
	for _, tag := range inj.Tags {
		if !slices.Contains(TransientUserBlockTags, tag) {
			t.Fatalf("SSOT host_transient_block has extra tag %q not in TransientUserBlockTags", tag)
		}
	}
}

// 全量扫描断言③：pinned-context 修订标签与 Auto Guard 前缀（隐藏类锚点）在位。
func TestSSOTCarriesHiddenAnchors(t *testing.T) {
	rs := injectionvisibility.Default()
	pinned, ok := rs.InjectionByID(injectionvisibility.IDPinnedContextRevision)
	if !ok || pinned.Action != injectionvisibility.ActionHidden {
		t.Fatalf("pinned_context_revision entry/action wrong: %v %q", ok, pinned.Action)
	}
	if !slices.Contains(pinned.Tags, "pinned_context_revision") {
		t.Fatal("SSOT pinned_context_revision missing <pinned_context_revision> tag")
	}
	guard, ok := rs.InjectionByID(injectionvisibility.IDHostAutoGuard)
	if !ok || guard.Action != injectionvisibility.ActionHidden {
		t.Fatalf("host_auto_guard entry/action wrong: %v %q", ok, guard.Action)
	}
	for _, prefix := range []string{HostRecoveryGuidanceToolFailedPrefix, HostRecoveryGuidanceTransientPrefix} {
		if !slices.Contains(guard.Leads, prefix) {
			t.Fatalf("SSOT host_auto_guard missing emitter prefix %q", prefix)
		}
	}
}

// 全量扫描断言④：引导类 lead（FeedbackNudge/CollabReply/legacy 识别重叠项）
// 与 steer 包装前缀在位，且 action 与各自类别一致。
func TestSSOTCarriesGuidanceAndSteerAnchors(t *testing.T) {
	rs := injectionvisibility.Default()
	guidance, ok := rs.InjectionByID(injectionvisibility.IDHostGuidance)
	if !ok || guidance.Action != injectionvisibility.ActionFolded {
		t.Fatalf("host_guidance entry/action wrong: %v %q", ok, guidance.Action)
	}
	for _, lead := range []string{FeedbackNudgeMarker, CollabReplyNudgeMarker,
		"This task has reached its ", "Your tool-call round limit ("} {
		if !slices.Contains(guidance.Leads, lead) {
			t.Fatalf("SSOT host_guidance missing lead %q", lead)
		}
	}
	steer, ok := rs.InjectionByID(injectionvisibility.IDSteer)
	if !ok || steer.Action != injectionvisibility.ActionVisible {
		t.Fatalf("steer entry/action wrong: %v %q", ok, steer.Action)
	}
	if !slices.Contains(steer.Leads, MidTurnSteerPrefix) {
		t.Fatalf("SSOT steer missing MidTurnSteerPrefix lead")
	}
}

// 分类器行为：各注入形态归到正确 SSOT id；普通用户/助手流量不归类。
func TestInjectionTypeOfClassification(t *testing.T) {
	cases := []struct {
		name string
		msg  provider.Message
		want string
	}{
		{"compaction briefing", HostGeneratedUserMessage(compactionBriefingLead + "\n## Standing facts"), injectionvisibility.IDCompactionBriefing},
		{"pinned revision", provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginHost, Content: "<pinned_context_revision version=\"1\">\nbody\n</pinned_context_revision>"}, injectionvisibility.IDPinnedContextRevision},
		{"feedback nudge", HostGeneratedUserMessage(FeedbackNudgeMarker + " …]"), injectionvisibility.IDHostGuidance},
		{"steer", provider.Message{Role: provider.RoleUser, Content: MidTurnSteerPrefix + "\n改用只读方式排查"}, injectionvisibility.IDSteer},
		{"plain user", provider.Message{Role: provider.RoleUser, Content: "帮我看看这个报错"}, ""},
		{"assistant", provider.Message{Role: provider.RoleAssistant, Content: MidTurnSteerPrefix + "\nnot a steer"}, ""},
	}
	for _, tc := range cases {
		if got := InjectionTypeOf(tc.msg); got != tc.want {
			t.Fatalf("%s: InjectionTypeOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// 破坏即红对偶（history 门换 SSOT 的等价性）：v1 规则下新旧隐藏门逐类一致——
// 机器契约类（pinned/compaction）两边都隐藏；引导/steer 两边都放行。若有人
// 把 SSOT 的隐藏类改成放行而产生端分类没跟上，本测试以旧门为基准报红。
func TestHiddenGateEquivalenceWithLegacyProtocolGate(t *testing.T) {
	msgs := []provider.Message{
		HostGeneratedUserMessage(compactionBriefingLead + "\nbody"),
		{Role: provider.RoleUser, Origin: provider.MessageOriginHost, Content: "<pinned_context_revision version=\"1\">x</pinned_context_revision>"},
		HostGeneratedUserMessage(FeedbackNudgeMarker + " …]"),
		{Role: provider.RoleUser, Content: MidTurnSteerPrefix + "\n只读排查"},
		{Role: provider.RoleUser, Content: "普通用户消息"},
	}
	for i, m := range msgs {
		legacyHidden := IsHostProtocolMessage(m)
		ssotHidden := injectionvisibility.Default().ActionForInjection(InjectionTypeOf(m)) == injectionvisibility.ActionHidden
		if legacyHidden != ssotHidden {
			t.Fatalf("msg %d: legacy IsHostProtocolMessage=%v but SSOT gate=%v (v1 必须等价，行为保持基线)", i, legacyHidden, ssotHidden)
		}
	}
}
