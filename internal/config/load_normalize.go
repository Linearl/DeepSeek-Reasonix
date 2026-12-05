package config

// normalizeLoadedConfig applies post-merge compatibility repairs and validates
// mode enums in their established order.
func normalizeLoadedConfig(cfg *Config) error {
	normalizePluginCommandLines(cfg)
	normalizeLegacyEffort(cfg)
	cfg.ignoredLegacyStepLimits = normalizeLegacyAgentStepLimits(cfg)
	normalizeRetiredAutoPlan(cfg)
	if err := validateCompletionValidationModes(cfg.Agent.CompletionValidation); err != nil {
		return err
	}
	normalizeLegacyMCPTiers(cfg)
	normalizeLegacyStepFunBaseURLs(cfg)
	normalizeLegacyLongCatContextWindows(cfg)
	normalizeLegacyQwenContextWindows(cfg)
	normalizeLegacyKimiK3Catalog(cfg)
	normalizeLegacyOpenCodeGoInstalls(cfg)
	normalizeLegacyMimoProviderCatalogs(cfg)
	normalizeLegacyProviderModels(cfg)
	normalizeDesktopOfficialProviderAccess(cfg)
	normalizeOfficialDeepSeekModels(cfg)
	migrateBillingDisplayCurrency(cfg)
	migrateOrphanHandlingMerge(cfg)
	migrateLabMirrorKeysToAgent(cfg)
	// tl2041：safety 链收编单函数（原 migrateSafetyCostControlMerge 随合并键
	// 字段退役）——legacy B 组 true 直接写实进 nil 子键后清零，读路径与编辑
	// 路径同一迁移终态（tl1816 方案A 收口）。
	migrateSafetyCostControlMasterRetire(cfg)
	freezeProviderBillingCurrencies(cfg)
	applyDeepSeekOfficialDefaultPricing(cfg)
	backfillDeepSeekOfficialPrices(cfg)
	normalizeEffortConfig(cfg)
	backfillDeepSeekPro(cfg)
	return nil
}
