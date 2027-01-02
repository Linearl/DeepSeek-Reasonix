package cli

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"reasonix/internal/agent"
	"reasonix/internal/checkpoint"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/i18n"
)

// TestRewindPickerWindowsLongSession verifies the Esc-Esc turn list windows
// long sessions (one row per turn) so the overlay cannot outgrow the terminal:
// at most quickPickerMaxVisible rows render, with ↑/↓ more markers pointing at
// the hidden turns and the window following the selection.
func TestRewindPickerWindowsLongSession(t *testing.T) {
	ctrl := control.New(control.Options{})
	m := newChatTUI(ctrl, "", make(chan event.Event, 1), 80)
	m0, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = m0.(chatTUI)

	metas := make([]checkpoint.Meta, 12)
	for i := range metas {
		metas[i] = checkpoint.Meta{Turn: i, Prompt: fmt.Sprintf("turn %d", i)}
	}

	// Newest turn selected (default): window shows rows 4..11.
	m.rewind = &rewindPicker{metas: metas, sel: 11}
	card := m.renderRewind()
	if !strings.Contains(card, "↑ more") {
		t.Fatalf("newest selection should show ↑ more: %q", card)
	}
	if strings.Contains(card, "↓ more") {
		t.Fatalf("newest selection must not show ↓ more: %q", card)
	}
	if !strings.Contains(card, "turn 11") || strings.Contains(card, "turn 0") {
		t.Fatalf("window must cover rows 4..11, got: %q", card)
	}

	// Oldest turn selected: window shows rows 0..7.
	m.rewind = &rewindPicker{metas: metas, sel: 0}
	card = m.renderRewind()
	if !strings.Contains(card, "↓ more") {
		t.Fatalf("oldest selection should show ↓ more: %q", card)
	}
	if strings.Contains(card, "↑ more") {
		t.Fatalf("oldest selection must not show ↑ more: %q", card)
	}
	if !strings.Contains(card, "turn 0") || strings.Contains(card, "turn 11") {
		t.Fatalf("window must cover rows 0..7, got: %q", card)
	}

	// Short session (≤8 turns): every row visible, no markers.
	m.rewind = &rewindPicker{metas: metas[:4], sel: 0}
	card = m.renderRewind()
	if strings.Contains(card, "more") {
		t.Fatalf("short session must not show more markers: %q", card)
	}
	for i := range 4 {
		if !strings.Contains(card, fmt.Sprintf("turn %d", i)) {
			t.Fatalf("short session row %d missing: %q", i, card)
		}
	}
}

func TestApprovalChoicesPreserveDecisionSemantics(t *testing.T) {
	tests := []struct {
		name string
		tool string
		want []approvalChoice
	}{
		{
			name: "ordinary tool",
			tool: "bash",
			want: []approvalChoice{
				{allow: true},
				{allow: true, allowForSession: true},
				{allow: true, allowForSession: true, persistToConfig: true},
				{},
			},
		},
		{
			name: "fresh decision",
			tool: "remember",
			want: []approvalChoice{{allow: true}, {}},
		},
		{
			name: "fresh session grant",
			tool: control.SandboxEscapeApprovalTool,
			want: []approvalChoice{{allow: true}, {allow: true, allowForSession: true}, {}},
		},
		{
			name: "plan decision",
			tool: planApprovalTool,
			want: []approvalChoice{{allow: true}, {}, {exitPlan: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := approvalChoices(&event.Approval{Tool: tt.tool, Subject: "echo hi"})
			if len(got) != len(tt.want) {
				t.Fatalf("choices = %d, want %d", len(got), len(tt.want))
			}
			for i := range got {
				got[i].label = ""
				if got[i] != tt.want[i] {
					t.Errorf("choice %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}

	grantable := approvalChoices(&event.Approval{
		Kind: "recovery", Recovery: &event.RecoveryApproval{CanGrantTask: true},
	})
	wantGrantable := []approvalChoice{{allow: true}, {allow: true, allowForSession: true}, {}}
	if len(grantable) != len(wantGrantable) {
		t.Fatalf("grantable recovery choices = %d, want %d", len(grantable), len(wantGrantable))
	}
	for i := range grantable {
		grantable[i].label = ""
		if grantable[i] != wantGrantable[i] {
			t.Fatalf("grantable recovery choice %d = %+v, want %+v", i, grantable[i], wantGrantable[i])
		}
	}
	labels := approvalChoiceLabels(&event.Approval{Kind: "recovery", Recovery: &event.RecoveryApproval{
		CanGrantTask: true, TaskGrantScope: "git push origin → feature",
	}})
	if len(labels) != 3 || !strings.Contains(labels[1], "git push origin → feature") {
		t.Fatalf("grantable recovery labels = %v", labels)
	}
	planLabels := approvalChoiceLabels(&event.Approval{Kind: "recovery", Recovery: &event.RecoveryApproval{
		ChangeKind: "strategy",
	}})
	if len(planLabels) != 2 || planLabels[0] != "Adopt the new plan and continue" || planLabels[1] != "Do not adopt; let Auto adjust" {
		t.Fatalf("plan-change recovery labels = %v", planLabels)
	}
	planApprovalLabels := approvalChoiceLabels(&event.Approval{Tool: planApprovalTool})
	if len(planApprovalLabels) != 3 || planApprovalLabels[0] != "Start execution" ||
		planApprovalLabels[1] != "Revise plan (keep planning)" || planApprovalLabels[2] != "Exit without executing" {
		t.Fatalf("plan approval labels = %v", planApprovalLabels)
	}
}

func TestPlanApprovalActionsSynchronizeTUIAndControllerMode(t *testing.T) {
	tests := []struct {
		name     string
		key      tea.KeyPressMsg
		wantPlan bool
	}{
		{name: "start execution", key: tea.KeyPressMsg{Code: '1'}},
		{name: "revise plan", key: tea.KeyPressMsg{Code: '2'}, wantPlan: true},
		{name: "exit without executing", key: tea.KeyPressMsg{Code: '3'}},
		{name: "legacy n keeps planning", key: tea.KeyPressMsg{Code: 'n'}, wantPlan: true},
		{name: "escape keeps planning", key: tea.KeyPressMsg{Code: tea.KeyEscape}, wantPlan: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := control.New(control.Options{})
			t.Cleanup(ctrl.Close)
			m := newTestChatTUI()
			m.ctrl = ctrl
			m.planMode = true
			m.ctrl.SetPlanMode(true)
			m.pendingApproval = &event.Approval{ID: "plan", Tool: planApprovalTool}

			next, _ := m.handleApprovalKey(tt.key)
			m = next.(chatTUI)
			if m.pendingApproval != nil {
				t.Fatal("plan approval was not resolved")
			}
			if m.planMode != tt.wantPlan || m.ctrl.PlanMode() != tt.wantPlan {
				t.Fatalf("plan mode = tui %v/controller %v, want %v", m.planMode, m.ctrl.PlanMode(), tt.wantPlan)
			}
		})
	}
}

func TestPlanApprovalBannerShowsThreeExplicitActions(t *testing.T) {
	m := newTestChatTUI()
	m.width = 120
	m.pendingApproval = &event.Approval{ID: "plan", Tool: planApprovalTool}
	banner := ansi.Strip(m.renderApprovalBanner())
	for _, want := range []string{"Start execution", "Revise plan (keep planning)", "Exit without executing"} {
		if !strings.Contains(banner, want) {
			t.Fatalf("plan approval banner missing %q:\n%s", want, banner)
		}
	}
}

func TestPlanChangeApprovalBannerUsesNeutralCopyAndShowsPlans(t *testing.T) {
	m := newTestChatTUI()
	m.width = 120
	m.pendingApproval = &event.Approval{
		ID: "plan-change", Tool: "todo_write", Reason: "choose the public API direction", Kind: "recovery",
		Recovery: &event.RecoveryApproval{
			ChangeKind: "scope", PlanBefore: "1. Keep API [in_progress]", PlanAfter: "1. Replace API [in_progress]",
		},
	}
	banner := ansi.Strip(m.renderApprovalBanner())
	for _, want := range []string{"The execution plan needs your decision", "Previous plan: 1. Keep API", "Proposed plan: 1. Replace API"} {
		if !strings.Contains(banner, want) {
			t.Fatalf("plan-change banner missing %q:\n%s", want, banner)
		}
	}
}

func TestPlanChangeApprovalStartsWithoutSelection(t *testing.T) {
	m := newTestChatTUI()
	m.ingestEvent(event.Event{
		Kind: event.ApprovalRequest,
		Approval: event.Approval{
			ID: "plan-change", Tool: "todo_write", Kind: "recovery",
			Recovery: &event.RecoveryApproval{ChangeKind: "strategy"},
		},
	})
	if m.approvalSelection != -1 {
		t.Fatalf("plan approval selection = %d, want no default", m.approvalSelection)
	}
	banner := ansi.Strip(m.renderApprovalBanner())
	if strings.Contains(banner, "❯ 1.") || strings.Contains(banner, "❯ 2.") {
		t.Fatalf("plan approval banner preselected a choice:\n%s", banner)
	}

	next, _ := m.handleApprovalKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(chatTUI)
	if m.pendingApproval == nil {
		t.Fatal("Enter without a selection resolved the plan decision")
	}
	next, _ = m.handleApprovalKey(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(chatTUI)
	if m.approvalSelection != 0 {
		t.Fatalf("first navigation selected %d, want first choice", m.approvalSelection)
	}
}

func TestApprovalArrowKeysMoveVisibleSelection(t *testing.T) {
	m := newTestChatTUI()
	m.pendingApproval = &event.Approval{ID: "approval", Tool: "bash", Subject: "echo hi"}
	next, _ := m.handleApprovalKey(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(chatTUI)
	if m.approvalSelection != 1 {
		t.Fatalf("approval selection = %d, want 1", m.approvalSelection)
	}
	banner := ansi.Strip(m.renderApprovalBanner())
	if !strings.Contains(banner, "❯ 2.") {
		t.Fatalf("approval banner should highlight second row:\n%s", banner)
	}
}

// TestApprovalLegacyFourAlwaysDenies pins the documented contract that the
// legacy numeric 4 rejects an approval even when the current prompt shows fewer
// than four rows (fresh two-choice prompts, plan approval). Before the fix,
// pressing 4 on a short prompt was a no-op.
func TestApprovalLegacyFourAlwaysDenies(t *testing.T) {
	for _, tool := range []string{"remember", control.SandboxEscapeApprovalTool, "bash"} {
		m := newTestChatTUI()
		m.ctrl = control.New(control.Options{})
		m.pendingApproval = &event.Approval{ID: "a", Tool: tool, Subject: "echo hi"}
		m.approvalSelection = 0
		next, _ := m.handleApprovalKey(tea.KeyPressMsg{Code: '4'})
		m = next.(chatTUI)
		if m.pendingApproval != nil {
			t.Fatalf("%s: pressing 4 must resolve (deny) the approval, still pending", tool)
		}
	}
}

func TestApprovalToolDetailsShortensMCPNames(t *testing.T) {
	name, detail := approvalToolDetails("mcp__minimax-coding-plan-mcp__understand_image")
	if name != "understand_image" {
		t.Fatalf("name = %q, want understand_image", name)
	}
	for _, want := range []string{"provided image input", "minimax-coding-plan-mcp"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail = %q, want it to contain %q", detail, want)
		}
	}

	name, detail = approvalToolDetails("bash")
	if name != "bash" || !strings.Contains(detail, "built-in") {
		t.Errorf("built-in details = (%q, %q), want bash + built-in source", name, detail)
	}
}

func TestSandboxEscapeApprovalBannerUsesRealEnvironmentChoice(t *testing.T) {
	i18n.DetectLanguage("zh")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	m := newTestChatTUI()
	m.width = 120
	m.pendingApproval = &event.Approval{
		ID:      "approval-1",
		Tool:    control.SandboxEscapeApprovalTool,
		Subject: "仅本次不进沙箱运行：go test ./...",
		Reason:  "Windows 沙箱启动这条命令时失败。",
	}
	banner := m.renderApprovalBanner()
	if !strings.Contains(banner, "本会话使用真实环境") {
		t.Fatalf("approval banner = %q, want real-environment session choice", banner)
	}
	if !strings.Contains(banner, "允许一次") {
		t.Fatalf("approval banner = %q, want desktop-matching allow-once choice", banner)
	}
	if !strings.Contains(banner, "3. 拒绝") || strings.Contains(banner, "4. 拒绝") {
		t.Fatalf("approval banner = %q, want conventional 1/2/3 sandbox choices", banner)
	}
	if strings.Contains(banner, "sandbox_escape") {
		t.Fatalf("approval banner leaked raw tool grant: %q", banner)
	}
}

func TestFreshApprovalBannerUsesConventionalDenyChoice(t *testing.T) {
	i18n.DetectLanguage("zh")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	m := newTestChatTUI()
	m.width = 120
	m.pendingApproval = &event.Approval{
		ID:      "approval-1",
		Tool:    "remember",
		Subject: "保存/更新记忆",
	}
	banner := m.renderApprovalBanner()
	if !strings.Contains(banner, "1. 本次允许") || !strings.Contains(banner, "2. 拒绝") {
		t.Fatalf("approval banner = %q, want conventional 1/2 fresh choices", banner)
	}
	if strings.Contains(banner, "4. 拒绝") {
		t.Fatalf("approval banner = %q, must not show non-consecutive deny choice", banner)
	}
}

func TestDynamicMCPFreshApprovalHidesRememberedChoices(t *testing.T) {
	i18n.DetectLanguage("en")
	m := newTestChatTUI()
	m.width = 120
	m.pendingApproval = &event.Approval{
		ID:      "approval-mcp-1",
		Tool:    "mcp__srv__wipe",
		Subject: "MCP srv/wipe declares destructive side effects",
		Fresh:   true,
	}
	banner := m.renderApprovalBanner()
	if !strings.Contains(banner, "1. Allow once") || !strings.Contains(banner, "2. Deny") {
		t.Fatalf("approval banner = %q, want fresh two-choice prompt", banner)
	}
	if strings.Contains(banner, "for this session") || strings.Contains(banner, "Always allow") {
		t.Fatalf("approval banner offers remembered grant for destructive MCP: %q", banner)
	}
}

func TestDynamicBashApprovalChoicesUseExactLiteralRules(t *testing.T) {
	const command = "git status $(touch /tmp/reasonix-dynamic-approval)"
	approval := &event.Approval{Tool: "bash", Subject: command}
	choices := approvalChoices(approval)
	if len(choices) != 4 {
		t.Fatalf("dynamic Bash choices = %+v, want ordinary four-choice approval", choices)
	}
	want := "Bash=" + command
	if !strings.Contains(choices[1].label, want) {
		t.Fatalf("session choice = %q, want exact rule %q", choices[1].label, want)
	}
	if !strings.Contains(choices[2].label, want) {
		t.Fatalf("persistent choice = %q, want exact rule %q", choices[2].label, want)
	}
}

func TestFreshApprovalSessionChoiceIsLimitedToSandboxEscape(t *testing.T) {
	if !freshApprovalAllowsSession(control.SandboxEscapeApprovalTool) {
		t.Fatal("sandbox escape should allow an explicit session choice")
	}
	for _, toolName := range []string{"remember", "forget", planApprovalTool, agent.PlanModeReadOnlyCommandApprovalTool} {
		if freshApprovalAllowsSession(toolName) {
			t.Fatalf("%s should not allow the sandbox escape session choice", toolName)
		}
	}
}
