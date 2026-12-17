package session

// 迁移自根（tl2011 波3a C1：会话提示词/运行时恢复装配纯函数族，零 App 状态——
// 全部经 ctrl/tabcore 类型参数化；分层归属=域服务）。main 消费面（app_effort/
// app_model/app_session_rebind/tabs/settings_app/session_takeover_promote）经根垫片
// 零改动；专属测试 bytes_test 随包，prompt_test（App 缝）留根走测试垫片。

import (
	"fmt"
	"log/slog"
	"os"
	"reasonix/desktop/internal/desktop/silenttrace"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

func SystemPromptFrom(messages []provider.Message) string {
	for _, m := range messages {
		if m.Role == provider.RoleSystem {
			return m.Content
		}
	}
	return ""
}

// logSystemPromptSwap leaves a trace whenever a resume/rebind replaces a
// conversation's persisted system prompt with different bytes: that swap
// invalidates the whole conversation's provider prefix cache (misses bill at
// 10x hits) and persists the rewrite. With probe snapshots keeping composition
// deterministic, this should fire only on genuine config changes — if it shows
// up in field logs without one, a new nondeterminism source crept into the
// prompt assembly.
func logSystemPromptSwap(persisted, fresh, path string) {
	if persisted == "" || fresh == "" || persisted == fresh {
		return
	}
	slog.Warn("desktop: resume swapped a differing system prompt; conversation prefix cache will miss",
		"path", path, "persisted_len", len(persisted), "fresh_len", len(fresh))
}

func WithFreshSystemPrompt(messages []provider.Message, system string) []provider.Message {
	if strings.TrimSpace(system) == "" {
		return messages
	}
	out := append([]provider.Message(nil), messages...)
	for i := range out {
		if out[i].Role == provider.RoleSystem {
			out[i].Content = system
			out[i].ReasoningContent = ""
			out[i].ReasoningSignature = ""
			out[i].ToolCalls = nil
			out[i].ToolCallID = ""
			out[i].Name = ""
			return out
		}
	}
	return append([]provider.Message{{Role: provider.RoleSystem, Content: system}}, out...)
}

func noteLegacyPinnedSystemMigration(session *agent.Session, persisted, fresh string) {
	if session == nil || persisted == "" || fresh == "" || persisted == fresh {
		return
	}
	// The resumed Session already contains the refreshed bytes, so this is only a
	// diagnostics boundary. Do not increment RewriteVersion: the persistence
	// baseline must remain compatible with the session loaded from disk.
	session.NoteContentRewrite("legacy_pinned_system_migration")
}

func SessionWithFreshSystemPrompt(session *agent.Session, system string) *agent.Session {
	if session == nil {
		return nil
	}
	messages := session.Snapshot()
	persisted := SystemPromptFrom(messages)
	if persisted == "" && strings.TrimSpace(system) == "" {
		return session
	}
	logSystemPromptSwap(persisted, system, "")
	resumed := session.CloneWithMessages(WithFreshSystemPrompt(messages, system))
	noteLegacyPinnedSystemMigration(resumed, persisted, system)
	return resumed
}

func ResumeWithFreshSystemPrompt(ctrl interface {
	History() []provider.Message
	Resume(*agent.Session, string)
	SetSessionPath(string)
}, messages []provider.Message, path string) {
	if ctrl == nil {
		return
	}
	if len(messages) > 0 {
		fresh := SystemPromptFrom(ctrl.History())
		persisted := SystemPromptFrom(messages)
		logSystemPromptSwap(persisted, fresh, path)
		next := WithFreshSystemPrompt(messages, fresh)
		if path != "" {
			tr := silenttrace.BeginSilentLoader("session_prompt_resume", path)
			loaded, err := agent.LoadSession(path)
			if err != nil || loaded == nil {
				tr.Finish(err, -1)
			} else {
				tr.Finish(nil, loaded.Len())
				if resumed, ok := loaded.CloneWithMessagesIfCompatible(next); ok {
					noteLegacyPinnedSystemMigration(resumed, persisted, fresh)
					ctrl.Resume(resumed, path)
					return
				}
			}
		}
		resumed := agent.NewSession("").CloneWithMessages(next)
		noteLegacyPinnedSystemMigration(resumed, persisted, fresh)
		ctrl.Resume(resumed, path)
		return
	}
	if path != "" {
		ctrl.SetSessionPath(path)
	}
}

// resumeWithFreshSystemPromptAndGoal resumes an existing session without
// seeding Goal state before Resume. A goal-state sidecar is authoritative;
// only legacy sessions that predate the sidecar fall back to the tab profile.
func resumeWithFreshSystemPromptAndGoal(ctrl control.SessionAPI, messages []provider.Message, path, legacyGoal string) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return
	}
	if ctrl == nil {
		return
	}
	_, sidecarErr := os.Stat(store.SessionGoalState(path))
	ResumeWithFreshSystemPrompt(ctrl, messages, path)
	if os.IsNotExist(sidecarErr) && strings.TrimSpace(legacyGoal) != "" {
		ctrl.SetGoal(strings.TrimSpace(legacyGoal))
	}
}

func ResumeLoadedSessionAndGoal(ctrl control.SessionAPI, session *agent.Session, path, legacyGoal string) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return
	}
	if ctrl == nil || session == nil {
		return
	}
	_, sidecarErr := os.Stat(store.SessionGoalState(path))
	ctrl.Resume(SessionWithFreshSystemPrompt(session, SystemPromptFrom(ctrl.History())), path)
	if os.IsNotExist(sidecarErr) && strings.TrimSpace(legacyGoal) != "" {
		ctrl.SetGoal(strings.TrimSpace(legacyGoal))
	}
}

// ConfigureControllerRuntime applies the non-persisted runtime posture before
// Resume. Session grants are copied before a lease is acquired so a replacement
// is fully configured but cannot run against the session until ownership is
// established.
func ConfigureControllerRuntime(ctrl, oldCtrl control.SessionAPI, runtime tabcore.NormalizedTabRuntime) {
	if ctrl == nil {
		return
	}
	ctrl.EnableInteractiveApproval()
	callApplyTabModeToController(ctrl, runtime.TabMode())
	callApplyTabToolApprovalModeToController(ctrl, runtime.ToolApprovalMode)
	callApplyTabQualityFloorToController(ctrl, runtime.QualityFloor)
	if next, ok := ctrl.(*control.Controller); ok {
		if prev, ok := oldCtrl.(*control.Controller); ok {
			next.RestoreSessionAuthorizations(prev.SessionAuthorizations())
		}
	}
}

func NormalizeRestoredControllerRuntime(ctrl control.SessionAPI, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error) {
	if ctrl == nil {
		return tabcore.NormalizedTabRuntime{}, fmt.Errorf("replacement controller is nil")
	}
	plan := requested.CollaborationMode == "plan"
	ctrl.SetPlanMode(plan)
	callApplyTabToolApprovalModeToController(ctrl, requested.ToolApprovalMode)
	if plan && ctrl.GoalStatus() == control.GoalStatusRunning {
		// Explicit Plan wins over inconsistent legacy data. Clearing the running
		// Goal also prevents a stale scope from being executed after approval.
		ctrl.ClearGoal()
	}

	actual := requested
	actual.CollaborationMode = "normal"
	actual.LegacyGoal = ""
	switch {
	case ctrl.PlanMode():
		actual.CollaborationMode = "plan"
	case ctrl.GoalStatus() == control.GoalStatusRunning && strings.TrimSpace(ctrl.Goal()) != "":
		actual.CollaborationMode = "goal"
		actual.LegacyGoal = strings.TrimSpace(ctrl.Goal())
	}
	actual.ToolApprovalMode = tabcore.NormalizeToolApprovalMode(ctrl.ToolApprovalMode())
	if ctrl.PlanMode() != (actual.CollaborationMode == "plan") {
		return tabcore.NormalizedTabRuntime{}, fmt.Errorf("replacement collaboration mode validation failed")
	}
	if actual.ToolApprovalMode != tabcore.NormalizeToolApprovalMode(requested.ToolApprovalMode) {
		return tabcore.NormalizedTabRuntime{}, fmt.Errorf("replacement tool approval mode = %q, want %q", actual.ToolApprovalMode, requested.ToolApprovalMode)
	}
	return actual, nil
}

func ResumeControllerRuntimeWithMessages(ctrl control.SessionAPI, messages []provider.Message, path string, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error) {
	resumeWithFreshSystemPromptAndGoal(ctrl, messages, path, requested.LegacyGoal)
	return NormalizeRestoredControllerRuntime(ctrl, requested)
}

func ResumeControllerRuntimeWithSession(ctrl control.SessionAPI, session *agent.Session, path string, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error) {
	if session != nil {
		ResumeLoadedSessionAndGoal(ctrl, session, path, requested.LegacyGoal)
	} else {
		resumeWithFreshSystemPromptAndGoal(ctrl, nil, path, requested.LegacyGoal)
	}
	return NormalizeRestoredControllerRuntime(ctrl, requested)
}

// ── 宿主侧 hook（main init 装配；nil=跳过，仅包内裸测试路径）──
// 三个 apply*ToController 纯函数留 main（app_modes/quality_floor.go，C 批锚定文件，
// 多消费面），经 hook 注入本包装配链。

var applyTabModeToControllerFn func(ctrl control.SessionAPI, mode string) []string

var applyTabToolApprovalModeToControllerFn func(ctrl control.SessionAPI, mode string) []string

var applyTabQualityFloorToControllerFn func(ctrl control.SessionAPI, floor string)

func callApplyTabModeToController(ctrl control.SessionAPI, mode string) []string {
	if applyTabModeToControllerFn == nil {
		return nil
	}
	return applyTabModeToControllerFn(ctrl, mode)
}

func callApplyTabToolApprovalModeToController(ctrl control.SessionAPI, mode string) []string {
	if applyTabToolApprovalModeToControllerFn == nil {
		return nil
	}
	return applyTabToolApprovalModeToControllerFn(ctrl, mode)
}

func callApplyTabQualityFloorToController(ctrl control.SessionAPI, floor string) {
	if applyTabQualityFloorToControllerFn == nil {
		return
	}
	applyTabQualityFloorToControllerFn(ctrl, floor)
}

// SetControllerApplyHooks main init 装配入口。
func SetControllerApplyHooks(
	applyMode func(ctrl control.SessionAPI, mode string) []string,
	applyToolApproval func(ctrl control.SessionAPI, mode string) []string,
	applyQualityFloor func(ctrl control.SessionAPI, floor string),
) {
	applyTabModeToControllerFn = applyMode
	applyTabToolApprovalModeToControllerFn = applyToolApproval
	applyTabQualityFloorToControllerFn = applyQualityFloor
}
