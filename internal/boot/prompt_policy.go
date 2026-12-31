package boot

import "reasonix/internal/config"

func appendCorePolicies(prompt string) string {
	// 20261002 提示词调研：UserCommunicationPolicy 插在 Autonomy 与
	// CompletionReport 之间。tl2624：DelegationPolicy 插在 WorkPractice
	// 之后——委派策略进主 prompt，不再只藏在工具描述和 skills policy 里。
	for _, policy := range []string{config.UserDecisionPolicy, config.WorkPracticePolicy, config.DelegationPolicy, config.TodoUpdatePolicy, config.AutonomyPolicy, config.UserCommunicationPolicy, config.CompletionReportPolicy, config.LanguagePolicy, config.ContextManagementPolicy} {
		prompt += "\n\n" + policy
	}
	return prompt
}

func appendOfflineEnvironmentNote(prompt string, offline bool) string {
	if offline {
		prompt += "\n\n" + config.OfflineEnvironmentNote
	}
	return prompt
}
