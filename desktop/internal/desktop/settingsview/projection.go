// Package settingsview hosts the settings view-projection domain: the
// wire view types (views.go) and the config->view projection helpers
// that build them. Pure domain: no App state, no orchestration. The
// desktop root package keeps type/const aliases (settingsview_shims.go)
// for its binding signatures and re-points call sites to this package
// (tl2058 S2).
package settingsview

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/bot/weixin"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
	"reasonix/internal/netclient"
	"reasonix/internal/sentinel"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
)

var ProviderStateFingerprintKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(fmt.Sprintf("initialize provider state fingerprint key: %v", err))
	}
	return key
}()

const (
	providerPresetStatusAvailable         = "available"
	providerPresetStatusInstalled         = "installed"
	providerPresetStatusPartial           = "partial"
	providerPresetStatusInstalledModified = "installed_modified"
	providerPresetStatusNameConflict      = "name_conflict"
	providerPresetStatusSimilarExisting   = "similar_existing"
)

// SentinelPenetrationGuardForView 解析任务 895 穿透封堵开关的生效值供设置
// 快照回读：显式 [sentinel] penetration_guard 优先，缺省跟随
// sentinel.PenetrationGuardDefault（与 boot 装配同一事实源）。
func SentinelPenetrationGuardForView(cfg *config.Config) bool {
	if cfg.Sentinel.PenetrationGuard != nil {
		return *cfg.Sentinel.PenetrationGuard
	}
	return sentinel.PenetrationGuardDefault
}

// ShadowingConfigPath returns the config file that outranks writePath for the
// workspace at root, or "" when writePath is the one in effect. A project
// reasonix.toml beats the user config, so settings written here would otherwise
// look ignored (#4333).
func ShadowingConfigPath(writePath, root string) string {
	effective := config.SourcePathForRoot(root)
	if effective == "" || SamePath(effective, writePath) {
		return ""
	}
	if abs, err := filepath.Abs(effective); err == nil {
		return abs
	}
	return effective
}
func SamePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(absA), filepath.Clean(absB))
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}
func NonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
func nonNilStringMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
func nonNilAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
func ProviderCredentialsRevision() string {
	return config.CredentialStoreRevision()
}
func ProviderModelCatalogFingerprint(p config.ProviderEntry) string {
	return providerModelCatalogFingerprintForCredentials(p, ProviderCredentialsRevision())
}
func providerModelCatalogFingerprintForCredentials(p config.ProviderEntry, credentialsRevision string) string {
	// This token crosses the Wails boundary, so key the digest instead of exposing
	// a reusable hash of header or credential-store metadata to the frontend.
	h := hmac.New(sha256.New, ProviderStateFingerprintKey)
	write := func(value string) {
		_, _ = fmt.Fprintf(h, "%d:", len(value))
		_, _ = h.Write([]byte(value))
	}
	write("provider-model-catalog-v1")
	write("name")
	write(p.Name)
	write("kind")
	write(p.Kind)
	write("base_url")
	write(p.BaseURL)
	write("models_url")
	write(p.ModelsURL)
	write(p.ChatURL)
	write(p.RequestURL)
	write(fmt.Sprintf("%t", p.NoProxy))
	write("api_key_env")
	write(p.APIKeyEnv)
	write("credentials_revision")
	write(credentialsRevision)
	write("auth_header")
	write(fmt.Sprintf("%t", p.AuthHeader))
	keys := make([]string, 0, len(p.Headers))
	for key := range p.Headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	write("headers")
	write(fmt.Sprintf("%d", len(keys)))
	for _, key := range keys {
		write(key)
		write(p.Headers[key])
	}
	write("model")
	write(p.Model)
	write("models")
	write(fmt.Sprintf("%d", len(p.Models)))
	for _, model := range p.Models {
		write(model)
	}
	write("default")
	write(p.Default)
	write("vision")
	write(fmt.Sprintf("%t", p.Vision))
	write("vision_models")
	write(fmt.Sprintf("%d", len(p.VisionModels)))
	for _, model := range p.VisionModels {
		write(model)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
func ProviderModelOverridesForView(overrides map[string]config.ProviderModelOverride, models []string) []ProviderModelOverrideView {
	if len(overrides) == 0 {
		return []ProviderModelOverrideView{}
	}
	modelSet := map[string]bool{}
	for _, model := range models {
		modelSet[model] = true
	}
	keys := make([]string, 0, len(overrides))
	for model := range overrides {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if len(modelSet) > 0 && !modelSet[model] {
			continue
		}
		keys = append(keys, model)
	}
	sort.Strings(keys)
	out := make([]ProviderModelOverrideView, 0, len(keys))
	for _, model := range keys {
		ov := overrides[model]
		out = append(out, ProviderModelOverrideView{
			Model:             model,
			ReasoningProtocol: ov.ReasoningProtocol,
			SupportedEfforts:  NonNil(ov.SupportedEfforts),
			DefaultEffort:     ov.DefaultEffort,
			Vision:            ov.Vision,
			Audio:             ov.Audio,
			Video:             ov.Video,
			OutputText:        ov.OutputText,
			OutputImage:       ov.OutputImage,
			OutputAudio:       ov.OutputAudio,
			ContextWindow:     ov.ContextWindow,
			MaxOutputTokens:   ov.MaxOutputTokens,
		})
	}
	return out
}
func ProviderModelOverridesForSave(overrides []ProviderModelOverrideView, models []string) map[string]config.ProviderModelOverride {
	if len(overrides) == 0 {
		return nil
	}
	modelSet := map[string]bool{}
	for _, model := range models {
		modelSet[model] = true
	}
	out := map[string]config.ProviderModelOverride{}
	for _, item := range overrides {
		model := strings.TrimSpace(item.Model)
		if model == "" || (len(modelSet) > 0 && !modelSet[model]) {
			continue
		}
		contextWindow := max(item.ContextWindow, 0)
		// tl1313（20261022 实锤）：输出上限 > 模型上下文窗口 ⇒ 每笔请求超窗
		// 400 ⇒ 回退全量投影。设置写入是最后一道闸：弹窗校验挡得住 UI 路径，
		// 直改配置/API 路径由这里按窗口钳制（-1 = 不下发可选限制，不钳）。
		maxOutputTokens := item.MaxOutputTokens
		if maxOutputTokens > 0 && contextWindow > 0 && maxOutputTokens > contextWindow {
			maxOutputTokens = contextWindow
		}
		ov := config.ProviderModelOverride{
			ReasoningProtocol: strings.TrimSpace(item.ReasoningProtocol),
			SupportedEfforts:  NonNil(item.SupportedEfforts),
			DefaultEffort:     strings.TrimSpace(item.DefaultEffort),
			Vision:            item.Vision,
			Audio:             item.Audio,
			Video:             item.Video,
			OutputText:        item.OutputText,
			OutputImage:       item.OutputImage,
			OutputAudio:       item.OutputAudio,
			ContextWindow:     contextWindow,
			MaxOutputTokens:   maxOutputTokens,
		}
		if strings.TrimSpace(ov.ReasoningProtocol) == "" && len(ov.SupportedEfforts) == 0 && strings.TrimSpace(ov.DefaultEffort) == "" && ov.Vision == nil && ov.Audio == nil && ov.Video == nil && ov.OutputText == nil && ov.OutputImage == nil && ov.OutputAudio == nil && ov.ContextWindow == 0 && ov.MaxOutputTokens == 0 {
			continue
		}
		out[model] = ov
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func DesktopModelRefsProvider(c *config.Config, ref, name string) bool {
	if config.ModelRefsProvider(ref, name) {
		return true
	}
	if e, ok := c.ResolveModel(ref); ok {
		return e.Name == name
	}
	return false
}
func officialProviderHost(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
func OfficialProviderKindFromEntry(p config.ProviderEntry) string {
	host := officialProviderHost(p.BaseURL)
	switch config.CanonicalDesktopOfficialProviderName(p.Name) {
	case "deepseek":
		if host == "api.deepseek.com" {
			return "deepseek"
		}
	}
	return ""
}
func IsOfficialBuiltInProvider(p config.ProviderEntry) bool {
	return OfficialProviderKindFromEntry(p) != ""
}
func ProviderAccessSet(names []string) map[string]bool {
	out := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			out[name] = true
		}
	}
	return out
}
func AddProviderAccess(c *config.Config, names ...string) {
	seen := ProviderAccessSet(c.Desktop.ProviderAccess)
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		c.Desktop.ProviderAccess = append(c.Desktop.ProviderAccess, name)
		seen[name] = true
	}
}
func RemoveProviderAccess(c *config.Config, names ...string) {
	remove := ProviderAccessSet(names)
	if len(remove) == 0 {
		return
	}
	out := c.Desktop.ProviderAccess[:0]
	for _, name := range c.Desktop.ProviderAccess {
		if !remove[name] {
			out = append(out, name)
		}
	}
	c.Desktop.ProviderAccess = out
}

// tl1780: 原 ProviderViewFromEntry → ForRoot → ForRootWithResolver →
// AndCredentials 四级直筒链压平——ForRootWithResolver 全仓零调用者（仅链内
// 上一级引用），ForRoot 唯一调用者即首层 ProviderViewFromEntry，两级中间层
// 均为纯转发（每层只补默认值 root="."、nil resolver、providerCredentials-
// Revision()），首层直调终层，语义逐层等价。终层保留（OfficialProviderViews
// 与 settings 主读路径直接使用）。
func ProviderViewFromEntry(p config.ProviderEntry, builtIn, added bool) ProviderView {
	return ProviderViewFromEntryForRootWithResolverAndCredentials(p, builtIn, added, ".", nil, ProviderCredentialsRevision())
}
func ProviderViewFromEntryForRootWithResolverAndCredentials(p config.ProviderEntry, builtIn, added bool, root string, resolver *config.CredentialResolver, credentialsRevision string) ProviderView {
	// tl2526: the settings editor's enabled set = chat-by-name plus the
	// declared specialized-output models — ChatModelList() here would hide
	// exactly the rows the capability dialog just enabled (the declared image
	// model must stay visible/editable in Settings).
	models := ChatProviderModelsForSave(p.ModelList(), DeclaredOutputModelsFromConfig(p.ModelOverrides))
	visionModels := p.VisionModels
	visionModelsSet := p.Vision || p.VisionModels != nil
	if p.Vision {
		visionModels = models
	}
	if resolver == nil {
		resolver = config.NewCredentialResolverForRoot(root)
	}
	key := resolver.ResolveGlobalFirst(p.APIKeyEnv)
	requiresKey := p.RequiresAPIKey()
	visionCapability := "configurable"
	if !config.CanConfigureVision(&p) {
		visionCapability = "unsupported"
	}
	modelCapabilities := providerModelCapabilitiesForView(p, models)
	presetID, catalog, hasCatalog := config.CatalogForProviderEntry(&p)
	var catalogView *config.ProviderCatalog
	if hasCatalog {
		catalogView = &catalog
	}
	return ProviderView{
		DisplayName: &p.DisplayName, Hidden: &p.Hidden, Name: p.Name, PresetID: presetID, Catalog: catalogView, BuiltIn: builtIn, Added: added, Kind: p.Kind, BaseURL: p.BaseURL, ChatURL: p.ChatURL, RequestURL: p.RequestURL,
		Models: NonNil(models), VisionModels: NonNil(providerVisionModels(models, visionModels)), VisionModelsSet: visionModelsSet, VisionCapability: visionCapability, ModelsURL: p.ModelsURL, Default: p.DefaultModel(),
		HighSpeedModels:             NonNil(p.HighSpeedModels),
		APIKeyEnv:                   p.APIKeyEnv,
		Headers:                     nonNilStringMap(p.Headers),
		ExtraBody:                   nonNilAnyMap(p.ExtraBody),
		AuthHeader:                  p.AuthHeader,
		NoProxy:                     p.NoProxy,
		KeySet:                      key.Set,
		RequiresKey:                 requiresKey,
		Configured:                  !requiresKey || key.Set,
		KeySource:                   key.Source.Label,
		KeySourcePath:               key.Source.Path,
		BalanceURL:                  p.BalanceURL,
		ContextWindow:               p.ContextWindow,
		ReasoningProtocol:           p.ReasoningProtocol,
		Thinking:                    providerThinkingForSettings(p.Thinking),
		WebSearch:                   config.EffectiveIndependentWebSearch(&p),
		ServerWebSearchCapability:   (config.IsOfficialDeepSeekSearchEndpoint(&p) || config.HasServerWebSearchCapability(&p)),
		SupportedEfforts:            NonNil(p.SupportedEfforts),
		DefaultEffort:               p.DefaultEffort,
		ModelOverrides:              ProviderModelOverridesForView(p.ModelOverrides, models),
		ModelCapabilities:           modelCapabilities,
		RecommendedUpgradeAvailable: false, // Chat Completions is the default again; retain the legacy Wails field.
		ModelCatalogFingerprint:     providerModelCatalogFingerprintForCredentials(p, credentialsRevision),
	}
}
func providerModelCapabilitiesForView(p config.ProviderEntry, models []string) []ProviderModelCapabilityView {
	resolver := config.NewModelCapabilityResolver()
	out := make([]ProviderModelCapabilityView, 0, len(models))
	for _, model := range models {
		entry := p
		entry.Model = model
		capability := resolver.Resolve(&entry)
		out = append(out, ModelCapabilityView(capability))
	}
	return out
}
func ModelCapabilityView(capability config.ResolvedModelCapability) ProviderModelCapabilityView {
	modalities := make([]string, len(capability.InputModalities))
	for i, modality := range capability.InputModalities {
		modalities[i] = string(modality)
	}
	return ProviderModelCapabilityView{
		Model: capability.Model, InputModalities: modalities,
		State: string(capability.State), Source: string(capability.Source),
		AutomaticState: string(capability.AutomaticState), AutomaticSource: string(capability.AutomaticSource),
		ImageInputEnableAllowed: capability.ImageInputEnableAllowed, ImageInputBlockReason: capability.ImageInputBlockReason,
		AudioInputEnableAllowed: capability.AudioInputEnableAllowed, AudioInputBlockReason: capability.AudioInputBlockReason,
		VideoInputEnableAllowed: capability.VideoInputEnableAllowed, VideoInputBlockReason: capability.VideoInputBlockReason,
	}
}
func providerThinkingForSettings(thinking string) string {
	normalized := strings.ToLower(strings.TrimSpace(thinking))
	switch normalized {
	case "enabled", "disabled", "adaptive":
		return normalized
	default:
		return ""
	}
}
func OfficialProviderViews(added map[string]bool, pricingLanguage string) []ProviderView {
	return officialProviderViewsForRoot(added, pricingLanguage, ".")
}
func officialProviderViewsForRoot(added map[string]bool, pricingLanguage, root string) []ProviderView {
	return OfficialProviderViewsForRootWithResolver(added, pricingLanguage, root, nil)
}
func OfficialProviderViewsForRootWithResolver(added map[string]bool, pricingLanguage, root string, resolver *config.CredentialResolver) []ProviderView {
	var out []ProviderView
	if resolver == nil {
		resolver = config.NewCredentialResolverForRoot(root)
	}
	credentialsRevision := ProviderCredentialsRevision()
	for _, kind := range []string{"deepseek"} {
		entries, _, err := OfficialProviderTemplate(kind, pricingLanguage)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			out = append(out, ProviderViewFromEntryForRootWithResolverAndCredentials(entry, true, added[entry.Name], root, resolver, credentialsRevision))
		}
	}
	return out
}
func ProviderPresetViewsForRootWithResolver(cfg *config.Config, root string, resolver *config.CredentialResolver) []ProviderPresetView {
	if cfg == nil {
		cfg = &config.Config{}
	}
	if resolver == nil {
		resolver = config.NewCredentialResolverForRoot(root)
	}
	presets := config.CuratedProviderPresets()
	out := make([]ProviderPresetView, 0, len(presets))
	for _, preset := range presets {
		keyEnv := strings.TrimSpace(preset.KeyEnv)
		names := make([]string, 0, len(preset.Entries))
		models := make([]string, 0)
		modelSeen := map[string]bool{}
		requiresKey := false
		credentialRefs := map[string]bool{}
		for _, entry := range preset.Entries {
			if existing, ok := cfg.Provider(entry.Name); ok && (providerEntryCoreMatches(*existing, entry) || providerEntryBelongsToPreset(*existing, preset, entry)) {
				entry.APIKeyEnv = existing.APIKeyEnv
			}
			credentialRefs[entry.APIKeyEnv] = entry.RequiresAPIKey()
			if keyEnv == "" {
				keyEnv = strings.TrimSpace(entry.APIKeyEnv)
			}
			if entry.RequiresAPIKey() {
				requiresKey = true
			}
			name := strings.TrimSpace(entry.Name)
			if name != "" {
				names = append(names, name)
			}
			for _, model := range ChatProviderModels(entry.ChatModelList()) {
				if modelSeen[model] {
					continue
				}
				modelSeen[model] = true
				models = append(models, model)
			}
		}
		key := config.CredentialResolution{}
		keysSet, configured := true, true
		for _, entry := range preset.Entries {
			if existing, ok := cfg.Provider(entry.Name); ok && (providerEntryCoreMatches(*existing, entry) || providerEntryBelongsToPreset(*existing, preset, entry)) {
				keyEnv = existing.APIKeyEnv
				break
			}
		}
		if keyEnv != "" {
			key = resolver.ResolveGlobalFirst(keyEnv)
		}
		for env, required := range credentialRefs {
			resolution := resolver.ResolveGlobalFirst(env)
			keysSet = keysSet && resolution.Set
			configured = configured && (!required || resolution.Set)
		}
		status, statusNames, missingNames := classifyProviderPresetStatus(cfg, preset)
		added := status == providerPresetStatusInstalled || status == providerPresetStatusInstalledModified || status == providerPresetStatusNameConflict
		out = append(out, ProviderPresetView{
			ID:                   preset.ID,
			Catalog:              config.CatalogForProviderPreset(preset),
			Label:                preset.Label,
			Description:          preset.Description,
			KeyEnv:               keyEnv,
			Recommended:          preset.Recommended,
			BillingMode:          preset.BillingMode,
			DisplayGroup:         preset.DisplayGroup,
			DisplaySection:       preset.DisplaySection,
			DisplayTier:          preset.DisplayTier,
			RouteKind:            preset.RouteKind,
			Optional:             preset.Optional,
			DisplayOrder:         preset.DisplayOrder,
			ProviderNames:        NonNil(names),
			Models:               NonNil(models),
			Added:                added,
			Status:               status,
			StatusProviderNames:  NonNil(statusNames),
			MissingProviderNames: NonNil(missingNames),
			KeySet:               keysSet,
			RequiresKey:          requiresKey,
			Configured:           configured,
			KeySource:            key.Source.Label,
			KeySourcePath:        key.Source.Path,
		})
	}
	return out
}
func classifyProviderPresetStatus(cfg *config.Config, preset config.ProviderPreset) (string, []string, []string) {
	if cfg == nil {
		return providerPresetStatusAvailable, nil, nil
	}
	installed := make([]string, 0)
	missing := make([]string, 0)
	modified := make([]string, 0)
	conflicts := make([]string, 0)
	similar := make([]string, 0)
	presetID := strings.TrimSpace(preset.ID)
	for _, entry := range preset.Entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		existing, ok := cfg.Provider(name)
		if !ok {
			missing = append(missing, name)
			continue
		}
		if providerEntryCoreMatches(*existing, entry) {
			installed = append(installed, name)
		} else if providerEntryBelongsToPreset(*existing, preset, entry) {
			modified = append(modified, name)
		} else {
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) > 0 {
		return providerPresetStatusNameConflict, UniqueNonEmptyStrings(conflicts), UniqueNonEmptyStrings(missing)
	}
	if len(modified) > 0 {
		return providerPresetStatusInstalledModified, UniqueNonEmptyStrings(modified), UniqueNonEmptyStrings(missing)
	}
	if len(installed) > 0 && len(missing) > 0 {
		return providerPresetStatusPartial, UniqueNonEmptyStrings(installed), UniqueNonEmptyStrings(missing)
	}
	if len(installed) > 0 {
		return providerPresetStatusInstalled, UniqueNonEmptyStrings(installed), nil
	}
	for i := range cfg.Providers {
		existing := cfg.Providers[i]
		existingName := strings.TrimSpace(existing.Name)
		if existingName == "" {
			continue
		}
		for _, entry := range preset.Entries {
			if existingName == strings.TrimSpace(entry.Name) {
				continue
			}
			if providerEntrySimilarToPreset(existing, entry, presetID) {
				similar = append(similar, existingName)
				break
			}
		}
	}
	if len(similar) > 0 {
		return providerPresetStatusSimilarExisting, UniqueNonEmptyStrings(similar), nil
	}
	return providerPresetStatusAvailable, nil, nil
}
func providerEntrySimilarToPreset(existing, preset config.ProviderEntry, presetID string) bool {
	if providerEntryUsesPresetID(existing, presetID) {
		return true
	}
	return providerEntryCoreMatches(existing, preset)
}
func providerEntryUsesPresetID(existing config.ProviderEntry, presetID string) bool {
	presetID = strings.TrimSpace(presetID)
	return presetID != "" && strings.TrimSpace(existing.PresetID) == presetID
}
func providerEntryBelongsToPreset(existing config.ProviderEntry, preset config.ProviderPreset, entry config.ProviderEntry) bool {
	if providerEntryUsesPresetID(existing, preset.ID) {
		return true
	}
	// The recommended OpenCode Go bundle was introduced after the individual
	// route presets. Treat a modified legacy route as part of the bundle so the
	// one-step installer can preserve it and add only the missing routes.
	return strings.TrimSpace(preset.ID) == "opencode-go-recommended" &&
		strings.TrimSpace(existing.PresetID) == strings.TrimSpace(entry.Name)
}
func providerEntryCoreMatches(existing, preset config.ProviderEntry) bool {
	return strings.EqualFold(strings.TrimSpace(existing.Kind), strings.TrimSpace(preset.Kind)) &&
		normalizeProviderURL(existing.BaseURL) == normalizeProviderURL(preset.BaseURL) &&
		strings.TrimSpace(existing.ChatURL) == strings.TrimSpace(preset.ChatURL) &&
		strings.TrimSpace(existing.RequestURL) == strings.TrimSpace(preset.RequestURL) &&
		existing.AuthHeader == preset.AuthHeader
}
func normalizeProviderURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err == nil && u.Scheme != "" && u.Host != "" {
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawPath = ""
		u.RawQuery = ""
		u.Fragment = ""
		return strings.TrimRight(u.String(), "/")
	}
	return strings.TrimRight(raw, "/")
}
func UniqueNonEmptyStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
func OfficialProviderAddedSet(cfg *config.Config) map[string]bool {
	out := map[string]bool{}
	if cfg == nil {
		return out
	}
	access := ProviderAccessSet(cfg.Desktop.ProviderAccess)
	for i := range cfg.Providers {
		p := cfg.Providers[i]
		if !access[p.Name] {
			continue
		}
		if kind := OfficialProviderKindFromEntry(p); kind != "" {
			out[kind] = true
		}
	}
	return out
}

// ItoaCount / BoolLabel: tiny formatting helpers for the task-1098 settings
// timing log lines (avoid pulling strconv into call sites just for counts).
func ItoaCount(n int) string { return fmt.Sprintf("%d", n) }
func BoolLabel(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// LogSettingsStage is 任务 1090's per-stage timing probe on the Settings()
// chain: fast paths stay silent so desktop.log only gains lines on slow reads.
// 任务 1090 diagnosis traced the recurring 3-5s "settings stuck loading" case
// to the provider-views stage below (credential .env re-read + parse per
// provider key), so the log must be able to attribute any future slow read to
// a stage without a rebuild.
func LogSettingsStage(stage string, started time.Time) {
	if ms := time.Since(started).Milliseconds(); ms >= 50 {
		slog.Info("desktop: settings stage slow", "stage", stage, "ms", ms)
	}
}
func BotSettingsViewFromConfig(b config.BotConfig) BotSettingsView {
	mode := strings.TrimSpace(b.Feishu.Mode)
	if mode == "" {
		mode = "webhook"
	}
	return BotSettingsView{
		Enabled:            b.Enabled,
		Model:              b.Model,
		ToolApprovalMode:   NormalizeBotConnectionToolApprovalMode(b.ToolApprovalMode),
		MaxSteps:           b.MaxSteps,
		DebounceMs:         b.DebounceMs,
		QueueMode:          b.QueueMode,
		QueueCap:           b.QueueCap,
		QueueDrop:          b.QueueDrop,
		IgnoreSelfMessages: b.IgnoreSelfMessages,
		SelfUserIDs: BotSelfUserIDsView{
			QQ:       NonNil(b.SelfUserIDs.QQ),
			Feishu:   NonNil(b.SelfUserIDs.Feishu),
			Weixin:   NonNil(b.SelfUserIDs.Weixin),
			Dingtalk: NonNil(b.SelfUserIDs.Dingtalk),
		},
		Control: BotControlView{
			Enabled:  b.Control.Enabled,
			Addr:     b.Control.Addr,
			TokenEnv: b.Control.TokenEnv,
		},
		Pairing: BotPairingView{
			Enabled:               b.Pairing.Enabled,
			RequestTTLMinutes:     b.Pairing.RequestTTLMinutes,
			MaxPendingPerPlatform: b.Pairing.MaxPendingPerPlatform,
		},
		Routes: botRouteViews(b.Routes),
		Allowlist: BotAllowlistView{
			Enabled:           b.Allowlist.Enabled,
			AllowAll:          b.Allowlist.AllowAll,
			QQUsers:           NonNil(b.Allowlist.QQUsers),
			FeishuUsers:       NonNil(b.Allowlist.FeishuUsers),
			WeixinUsers:       NonNil(b.Allowlist.WeixinUsers),
			QQApprovers:       NonNil(b.Allowlist.QQApprovers),
			FeishuApprovers:   NonNil(b.Allowlist.FeishuApprovers),
			WeixinApprovers:   NonNil(b.Allowlist.WeixinApprovers),
			QQAdmins:          NonNil(b.Allowlist.QQAdmins),
			FeishuAdmins:      NonNil(b.Allowlist.FeishuAdmins),
			WeixinAdmins:      NonNil(b.Allowlist.WeixinAdmins),
			QQGroups:          NonNil(b.Allowlist.QQGroups),
			FeishuGroups:      NonNil(b.Allowlist.FeishuGroups),
			WeixinGroups:      NonNil(b.Allowlist.WeixinGroups),
			DingtalkUsers:     NonNil(b.Allowlist.DingtalkUsers),
			DingtalkApprovers: NonNil(b.Allowlist.DingtalkApprovers),
			DingtalkAdmins:    NonNil(b.Allowlist.DingtalkAdmins),
			DingtalkGroups:    NonNil(b.Allowlist.DingtalkGroups),
		},
		QQ: QQBotView{
			Enabled:          b.QQ.Enabled,
			AppID:            b.QQ.AppID,
			AppSecretEnv:     b.QQ.AppSecretEnv,
			SecretSet:        strings.TrimSpace(b.QQ.AppSecretEnv) != "" && os.Getenv(b.QQ.AppSecretEnv) != "",
			Sandbox:          b.QQ.Sandbox,
			Model:            b.QQ.Model,
			ToolApprovalMode: NormalizeBotConnectionToolApprovalMode(b.QQ.ToolApprovalMode),
			WorkspaceRoot:    b.QQ.WorkspaceRoot,
			Access:           botAccessViewFromConfig(b.QQ.Access),
		},
		Feishu: FeishuBotView{
			Enabled:           b.Feishu.Enabled,
			Domain:            OrDefault(strings.TrimSpace(b.Feishu.Domain), "feishu"),
			AppID:             b.Feishu.AppID,
			AppSecretEnv:      b.Feishu.AppSecretEnv,
			SecretSet:         strings.TrimSpace(b.Feishu.AppSecretEnv) != "" && os.Getenv(b.Feishu.AppSecretEnv) != "",
			VerificationToken: b.Feishu.VerificationToken,
			Mode:              mode,
			WebhookPort:       b.Feishu.WebhookPort,
			RequireMention:    b.Feishu.RequireMention,
		},
		Weixin: WeixinBotView{
			Enabled:   b.Weixin.Enabled,
			AccountID: b.Weixin.AccountID,
			TokenEnv:  b.Weixin.TokenEnv,
			TokenSet:  strings.TrimSpace(b.Weixin.TokenEnv) != "" && os.Getenv(b.Weixin.TokenEnv) != "",
			APIBase:   b.Weixin.APIBase,
		},
		Dingtalk: DingtalkBotView{
			Enabled:          b.Dingtalk.Enabled,
			ClientID:         b.Dingtalk.ClientID,
			ClientSecretEnv:  b.Dingtalk.SecretEnv,
			SecretSet:        (strings.TrimSpace(b.Dingtalk.SecretEnv) != "" && os.Getenv(b.Dingtalk.SecretEnv) != "") || strings.TrimSpace(b.Dingtalk.ClientSecret) != "",
			BotName:          b.Dingtalk.BotName,
			RequireMention:   b.Dingtalk.RequireMention,
			Model:            strings.TrimSpace(b.Dingtalk.Model),
			ToolApprovalMode: NormalizeBotConnectionToolApprovalMode(b.Dingtalk.ToolApprovalMode),
			WorkspaceRoot:    strings.TrimSpace(b.Dingtalk.WorkspaceRoot),
			Access:           botAccessViewFromConfig(b.Dingtalk.Access),
		},
		Connections: BotConnectionViews(b.Connections),
	}
}
func OrDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
func botRouteViews(routes []config.BotRouteConfig) []BotRouteView {
	if len(routes) == 0 {
		return []BotRouteView{}
	}
	out := make([]BotRouteView, 0, len(routes))
	for _, route := range routes {
		out = append(out, BotRouteView{
			ConnectionID:     route.ConnectionID,
			Platform:         route.Platform,
			ChatType:         route.ChatType,
			ChatID:           route.ChatID,
			UserID:           route.UserID,
			ThreadID:         route.ThreadID,
			Model:            route.Model,
			ToolApprovalMode: NormalizeBotConnectionToolApprovalMode(route.ToolApprovalMode),
			WorkspaceRoot:    route.WorkspaceRoot,
		})
	}
	return out
}
func BotRouteConfigs(routes []BotRouteView) []config.BotRouteConfig {
	if len(routes) == 0 {
		return nil
	}
	out := make([]config.BotRouteConfig, 0, len(routes))
	for _, route := range routes {
		cfg := config.BotRouteConfig{
			ConnectionID:     strings.TrimSpace(route.ConnectionID),
			Platform:         strings.TrimSpace(route.Platform),
			ChatType:         strings.TrimSpace(route.ChatType),
			ChatID:           strings.TrimSpace(route.ChatID),
			UserID:           strings.TrimSpace(route.UserID),
			ThreadID:         strings.TrimSpace(route.ThreadID),
			Model:            strings.TrimSpace(route.Model),
			ToolApprovalMode: NormalizeBotConnectionToolApprovalMode(route.ToolApprovalMode),
			WorkspaceRoot:    strings.TrimSpace(route.WorkspaceRoot),
		}
		if cfg.ConnectionID == "" && cfg.Platform == "" && cfg.ChatType == "" && cfg.ChatID == "" && cfg.UserID == "" && cfg.ThreadID == "" &&
			cfg.Model == "" && cfg.ToolApprovalMode == "" && cfg.WorkspaceRoot == "" {
			continue
		}
		out = append(out, cfg)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func botAccessViewFromConfig(access config.BotAccessConfig) BotAccessView {
	return BotAccessView{
		Enabled:        access.Enabled,
		AllowAll:       access.AllowAll,
		PairingEnabled: access.PairingEnabled,
		Users:          NonNil(access.Users),
		Groups:         NonNil(access.Groups),
		Approvers:      NonNil(access.Approvers),
		Admins:         NonNil(access.Admins),
	}
}
func BotAccessConfigFromView(access BotAccessView) config.BotAccessConfig {
	return config.BotAccessConfig{
		Enabled:        access.Enabled,
		AllowAll:       access.AllowAll,
		PairingEnabled: access.PairingEnabled,
		Users:          TrimList(access.Users),
		Groups:         TrimList(access.Groups),
		Approvers:      TrimList(access.Approvers),
		Admins:         TrimList(access.Admins),
	}
}
func BotDomainOrDefault(domain string) string {
	if strings.EqualFold(strings.TrimSpace(domain), "lark") {
		return "lark"
	}
	return "feishu"
}

// apply (write config, then rebuild the controller so it's live)
// MigrateLegacyBotConfigToUser is the write-path variant: it merges the legacy
// bot config in memory and persists the result to userPath. Callers must hold
// config.LockUserConfigEdits() (see loadDesktopUserConfigForEdit). Read paths
// use MergeLegacyBotConfigInMemory instead.
func MigrateLegacyBotConfigToUser(userCfg, legacyCfg *config.Config, userPath string) error {
	if !MergeLegacyBotConfigInMemory(userCfg, legacyCfg) {
		return nil
	}
	if err := userCfg.SaveTo(userPath); err != nil {
		return fmt.Errorf("migrate legacy bot config: %w", err)
	}
	return nil
}

// MergeLegacyBotConfigInMemory copies the legacy bot config onto userCfg when
// the user config has none of its own. It never touches disk; it reports
// whether userCfg changed (i.e. whether a write path should persist it).
func MergeLegacyBotConfigInMemory(userCfg, legacyCfg *config.Config) bool {
	if userCfg == nil || legacyCfg == nil || DesktopBotConfigConfigured(userCfg.Bot) {
		return false
	}
	if !DesktopBotConfigConfigured(legacyCfg.Bot) {
		return false
	}
	userCfg.Bot = legacyCfg.Bot
	return true
}
func DesktopBotConfigConfigured(bot config.BotConfig) bool {
	defaults := config.Default().Bot
	if bot.Enabled || strings.TrimSpace(bot.Model) != "" || len(bot.Connections) > 0 {
		return true
	}
	if (bot.MaxSteps != 0 && bot.MaxSteps != defaults.MaxSteps) ||
		(bot.DebounceMs != 0 && bot.DebounceMs != defaults.DebounceMs) ||
		(strings.TrimSpace(bot.QueueMode) != "" && bot.QueueMode != defaults.QueueMode) ||
		(bot.QueueCap != 0 && bot.QueueCap != defaults.QueueCap) ||
		(strings.TrimSpace(bot.QueueDrop) != "" && bot.QueueDrop != defaults.QueueDrop) ||
		bot.IgnoreSelfMessages != defaults.IgnoreSelfMessages ||
		bot.Pairing.Enabled != defaults.Pairing.Enabled ||
		(bot.Pairing.RequestTTLMinutes != 0 && bot.Pairing.RequestTTLMinutes != defaults.Pairing.RequestTTLMinutes) ||
		(bot.Pairing.MaxPendingPerPlatform != 0 && bot.Pairing.MaxPendingPerPlatform != defaults.Pairing.MaxPendingPerPlatform) ||
		bot.Control.Enabled != defaults.Control.Enabled ||
		(strings.TrimSpace(bot.Control.Addr) != "" && bot.Control.Addr != defaults.Control.Addr) ||
		(strings.TrimSpace(bot.Control.TokenEnv) != "" && bot.Control.TokenEnv != defaults.Control.TokenEnv) ||
		len(bot.Routes) > 0 ||
		len(bot.SelfUserIDs.QQ)+len(bot.SelfUserIDs.Feishu)+len(bot.SelfUserIDs.Weixin)+len(bot.SelfUserIDs.Dingtalk) > 0 {
		return true
	}
	if bot.Allowlist.AllowAll ||
		len(bot.Allowlist.QQUsers)+len(bot.Allowlist.FeishuUsers)+len(bot.Allowlist.WeixinUsers)+len(bot.Allowlist.DingtalkUsers) > 0 ||
		len(bot.Allowlist.QQApprovers)+len(bot.Allowlist.FeishuApprovers)+len(bot.Allowlist.WeixinApprovers)+len(bot.Allowlist.DingtalkApprovers) > 0 ||
		len(bot.Allowlist.QQAdmins)+len(bot.Allowlist.FeishuAdmins)+len(bot.Allowlist.WeixinAdmins)+len(bot.Allowlist.DingtalkAdmins) > 0 ||
		len(bot.Allowlist.QQGroups)+len(bot.Allowlist.FeishuGroups)+len(bot.Allowlist.WeixinGroups)+len(bot.Allowlist.DingtalkGroups) > 0 {
		return true
	}
	if bot.QQ.Enabled ||
		strings.TrimSpace(bot.QQ.AppID) != "" ||
		bot.QQ.AppSecretEnv != defaults.QQ.AppSecretEnv ||
		bot.QQ.Sandbox != defaults.QQ.Sandbox ||
		strings.TrimSpace(bot.QQ.Model) != "" ||
		strings.TrimSpace(bot.QQ.ToolApprovalMode) != "" ||
		strings.TrimSpace(bot.QQ.WorkspaceRoot) != "" ||
		botruntime.BotAccessActive(bot.QQ.Access) {
		return true
	}
	if bot.Feishu.Enabled ||
		strings.TrimSpace(bot.Feishu.AppID) != "" ||
		bot.Feishu.Domain != defaults.Feishu.Domain ||
		bot.Feishu.AppSecretEnv != defaults.Feishu.AppSecretEnv ||
		strings.TrimSpace(bot.Feishu.VerificationToken) != "" ||
		bot.Feishu.Mode != defaults.Feishu.Mode ||
		bot.Feishu.WebhookPort != defaults.Feishu.WebhookPort ||
		bot.Feishu.RequireMention != defaults.Feishu.RequireMention {
		return true
	}
	if bot.Weixin.Enabled ||
		bot.Weixin.AccountID != defaults.Weixin.AccountID ||
		bot.Weixin.TokenEnv != defaults.Weixin.TokenEnv ||
		bot.Weixin.APIBase != defaults.Weixin.APIBase {
		return true
	}
	if bot.Dingtalk.Enabled ||
		strings.TrimSpace(bot.Dingtalk.ClientID) != "" ||
		strings.TrimSpace(bot.Dingtalk.ClientSecret) != "" ||
		strings.TrimSpace(bot.Dingtalk.ClientIDEnv) != "" ||
		strings.TrimSpace(bot.Dingtalk.SecretEnv) != "" ||
		strings.TrimSpace(bot.Dingtalk.BotName) != "" ||
		bot.Dingtalk.RequireMention != defaults.Dingtalk.RequireMention {
		return true
	}
	return false
}

// NormalizeLegacyDesktopProviderAccessForSettings is the write-path variant:
// it normalizes in memory and persists the migrated form to path. Callers must
// hold config.LockUserConfigEdits() (see loadDesktopUserConfigForEdit). Read
// paths use NormalizeLegacyDesktopProviderAccessInMemory instead.
func NormalizeLegacyDesktopProviderAccessForSettings(cfg *config.Config, path string) error {
	if !NormalizeLegacyDesktopProviderAccessInMemory(cfg, path) {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return cfg.SaveTo(path)
}

// NormalizeLegacyDesktopProviderAccessInMemory seeds cfg.Desktop.ProviderAccess
// from configs written before Settings tracked explicit provider access. It
// never touches disk; it reports whether cfg now carries a normalized list
// that the file at path does not declare (i.e. whether a write path should
// persist it).
func NormalizeLegacyDesktopProviderAccessInMemory(cfg *config.Config, path string) bool {
	if cfg == nil || len(cfg.Desktop.ProviderAccess) > 0 || ConfigDeclaresProviderAccess(path) {
		return false
	}
	config.NormalizeLegacyDesktopProviderAccess(cfg)
	return len(cfg.Desktop.ProviderAccess) > 0 && strings.TrimSpace(path) != ""
}
func ConfigDeclaresProviderAccess(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	body, err := readFileUTF8(path)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		if before, _, ok := strings.Cut(line, "#"); ok {
			line = before
		}
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "provider_access"); ok {
			rest := strings.TrimSpace(after)
			return strings.HasPrefix(rest, "=")
		}
	}
	return false
}
func ProviderCredentialSourceNotice(apiKeyEnv, value string) string {
	return ""
}
func SameConfigPath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	aAbs, aErr := filepath.Abs(a)
	bAbs, bErr := filepath.Abs(b)
	if aErr == nil && bErr == nil {
		return filepath.Clean(aAbs) == filepath.Clean(bAbs)
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
func SelectableDesktopModelRef(c *config.Config, ref string) (string, error) {
	entry, ok := c.ResolveModel(ref)
	if !ok {
		return "", fmt.Errorf("unknown model %q", ref)
	}
	if !ModelProviderAccessAllowed(c.Desktop.ProviderAccess, entry.Name) {
		return "", fmt.Errorf("model %q is not available because provider %q is not added", ref, entry.Name)
	}
	if !entry.Configured() {
		return "", fmt.Errorf("model %q is not available because provider %q has no key", ref, entry.Name)
	}
	return entry.Name + "/" + entry.Model, nil
}
func SelectableDesktopVisionModelRef(c *config.Config, ref string) (string, error) {
	entry, ok := c.ResolveModel(strings.TrimSpace(ref))
	if !ok {
		return "", fmt.Errorf("unknown vision model %q", ref)
	}
	if !ModelProviderAccessAllowed(c.Desktop.ProviderAccess, entry.Name) {
		return "", fmt.Errorf("vision model %q is not available because provider %q is not added", ref, entry.Name)
	}
	if !entry.Configured() {
		return "", fmt.Errorf("vision model %q is not available because provider %q has no key", ref, entry.Name)
	}
	if !config.EffectiveVision(entry) {
		return "", fmt.Errorf("model %q does not support image input", ref)
	}
	return entry.Name + "/" + entry.Model, nil
}

// DesktopDefaultModelEffort reads the reasoning-effort level assigned to the
// default model (task 1042). It resolves the same way the panel's picker does
// — default_model, falling back to the first configured chat model when
// unset. Config.ResolveModel already folds the per-model override onto the
// returned entry (applyModelOverride), so entry.DefaultEffort is the
// effective level with the override applied — matching the subagent effort
// row's level source. A provider with no declared vocabulary contributes ""
// (auto), which is exactly what the panel renders as the disabled fallback
// row.
func DesktopDefaultModelEffort(c *config.Config) string {
	if c == nil {
		return ""
	}
	ref := strings.TrimSpace(c.DefaultModel)
	if ref == "" {
		if resolved, _, ok := c.ResolveNewSessionChatModel(); ok {
			ref = resolved
		}
	}
	if ref == "" {
		return ""
	}
	entry, ok := c.ResolveModel(ref)
	if !ok {
		return ""
	}
	return strings.TrimSpace(entry.DefaultEffort)
}

// DesktopModelEfforts reads every configured model's per-model default effort
// level (task 1053). Keys are canonical "provider/model" refs so the panel's
// effort rows can look a level up without re-deriving the ref; a model whose
// model_overrides entry carries no default_effort contributes nothing (auto).
// Config.ResolveModel applies the per-model override to the returned entry
// (applyModelOverride), so entry.DefaultEffort is the effective level with the
// model-level declaration winning over the connection-level one — the same
// precedence the runtime resolver uses.
func DesktopModelEfforts(c *config.Config) map[string]string {
	if c == nil {
		return nil
	}
	out := map[string]string{}
	for _, p := range c.Providers {
		for _, model := range p.ModelList() {
			ref := p.Name + "/" + model
			entry, ok := c.ResolveModel(ref)
			if !ok {
				continue
			}
			if level := strings.TrimSpace(entry.DefaultEffort); level != "" {
				out[ref] = level
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// DeleteSubagentOverrideAliases removes every underscore/hyphen alias entry
// for name (boot.SubagentModelKeys — the same key set runtime dispatch
// reads). Deleting only the exact key would leave a legacy alias entry (e.g.
// `security_review` for the security-review skill) silently active.
func DeleteSubagentOverrideAliases(overrides map[string]string, name string) {
	for _, key := range boot.SubagentModelKeys(name) {
		delete(overrides, key)
	}
}
func DesktopMaxSubagentDepth(depth int) int {
	if depth <= 0 {
		return agent.DefaultMaxSubagentDepth
	}
	if depth == 1 {
		return 1
	}
	return agent.DefaultMaxSubagentDepth
}
func DesktopSubagentConcurrency(n int) int {
	total, _ := agent.NormalizeConcurrencyLimits(n, 0)
	return total
}
func DesktopParallelWriters(writers, total int) int {
	_, w := agent.NormalizeConcurrencyLimits(total, writers)
	return w
}
func OfficialProviderTemplate(kind, pricingLanguage string) ([]config.ProviderEntry, string, error) {
	_ = pricingLanguage // display language no longer selects list-price tables
	webSearchEnabled := true
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "deepseek", "deepseek-official":
		// Freeze the official USD regional table; display currency is independent.
		return []config.ProviderEntry{{
			Name:            "deepseek",
			Kind:            "openai",
			BaseURL:         "https://api.deepseek.com",
			Models:          []string{"deepseek-v4-flash", "deepseek-v4-pro"},
			Default:         "deepseek-v4-flash",
			APIKeyEnv:       "DEEPSEEK_API_KEY",
			BalanceURL:      "https://api.deepseek.com/user/balance",
			Thinking:        "enabled",
			WebSearch:       &webSearchEnabled,
			ContextWindow:   1_000_000,
			BillingCurrency: "USD",
			BillingMode:     "payg",
			Prices:          config.DeepSeekV4PricesForCurrency("USD"),
			ModelOverrides: map[string]config.ProviderModelOverride{
				"deepseek-v4-flash": {SupportedEfforts: []string{"disabled", "low", "high", "max"}, DefaultEffort: "high"},
				"deepseek-v4-pro":   {SupportedEfforts: []string{"disabled", "low", "high", "max"}, DefaultEffort: "high"},
			},
		}}, "DEEPSEEK_API_KEY", nil
	default:
		return nil, "", fmt.Errorf("unknown official provider template %q", kind)
	}
}
func ChatProviderModels(models []string) []string {
	out := make([]string, 0, len(models))
	seen := map[string]bool{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] || !config.IsLikelyChatModel(model) {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	return out
}

// DeclaredOutputModelsFromView collects the models whose overrides declare an
// image/audio OUTPUT capability (tl2526 capability declarations).
func DeclaredOutputModelsFromView(overrides []ProviderModelOverrideView) map[string]bool {
	declared := map[string]bool{}
	for _, item := range overrides {
		if (item.OutputImage != nil && *item.OutputImage) || (item.OutputAudio != nil && *item.OutputAudio) {
			declared[item.Model] = true
		}
	}
	return declared
}

// DeclaredOutputModelsFromConfig is the config-map twin of
// DeclaredOutputModelsFromView for paths that read stored overrides directly.
func DeclaredOutputModelsFromConfig(overrides map[string]config.ProviderModelOverride) map[string]bool {
	declared := map[string]bool{}
	for model, ov := range overrides {
		if ov.OutputsImage() || ov.OutputsAudio() {
			declared[model] = true
		}
	}
	return declared
}

// ChatProviderModelsForSave = ChatProviderModels plus the declared
// specialized-output models (tl2526). The name-only filter would silently drop
// exactly the models the capability dialog just declared — the tl2526 保存丢勾选
// defect — so the persistence paths (connection save, catalog apply) keep both
// kinds: likely-chat by name, specialized by explicit declaration.
func ChatProviderModelsForSave(models []string, declared map[string]bool) []string {
	out := make([]string, 0, len(models))
	seen := map[string]bool{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] {
			continue
		}
		if !config.IsLikelyChatModel(model) && !declared[model] {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	return out
}
func providerVisionModels(models, visionModels []string) []string {
	enabled := map[string]bool{}
	for _, model := range models {
		enabled[model] = true
	}
	out := make([]string, 0, len(visionModels))
	for _, model := range ChatProviderModels(visionModels) {
		if enabled[model] {
			out = append(out, model)
		}
	}
	return out
}
func providerDefaultForModels(currentDefault string, models []string) string {
	currentDefault = strings.TrimSpace(currentDefault)
	if currentDefault != "" {
		if slices.Contains(models, currentDefault) {
			return currentDefault
		}
	}
	if len(models) > 0 {
		return models[0]
	}
	return ""
}
func SaveProviderConfig(c *config.Config, p ProviderView) error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}
	e := config.ProviderEntry{Name: p.Name}
	existing := false
	for i := range c.Providers {
		if c.Providers[i].Name == p.Name {
			e = c.Providers[i]
			existing = true
			break
		}
	}
	original := e
	e.Name = p.Name
	if p.DisplayName != nil {
		e.DisplayName = strings.TrimSpace(*p.DisplayName)
	}
	// nil keeps the stored flag: an older frontend that sends no `hidden` field must
	// not silently unhide a connection on save.
	if p.Hidden != nil {
		e.Hidden = *p.Hidden
	}
	e.Kind = p.Kind
	e.BaseURL = p.BaseURL
	e.ChatURL = strings.TrimSpace(p.ChatURL)
	e.RequestURL = strings.TrimSpace(p.RequestURL)
	if strings.EqualFold(strings.TrimSpace(e.Kind), "openai") && e.RequestURL != "" {
		e.ChatURL = e.RequestURL
	}
	e.ModelsURL = strings.TrimSpace(p.ModelsURL)
	e.APIKeyEnv = p.APIKeyEnv
	e.Headers = p.Headers
	e.ExtraBody = p.ExtraBody
	e.AuthHeader = p.AuthHeader
	e.NoProxy = p.NoProxy
	e.BalanceURL = strings.TrimSpace(p.BalanceURL)
	e.ContextWindow = p.ContextWindow
	e.ReasoningProtocol = p.ReasoningProtocol
	e.Thinking = providerThinkingForSettings(p.Thinking)
	// Settings exposes this switch only for verified endpoints. Preserve an
	// existing advanced override, but never carry an official default to a new URL.
	if config.IsOfficialDeepSeekSearchEndpoint(&e) {
		enabled := p.WebSearch
		e.WebSearch = &enabled
	} else if !config.SupportsServerWebSearch(&e) || !existing || config.IsOfficialDeepSeekSearchEndpoint(&original) {
		e.WebSearch = nil
	}
	e.SupportedEfforts = p.SupportedEfforts
	e.DefaultEffort = p.DefaultEffort
	e.Model = ""
	e.Models = nil
	e.Default = ""
	e.VisionModels = nil
	models := ChatProviderModelsForSave(p.Models, DeclaredOutputModelsFromView(p.ModelOverrides))
	if len(models) > 0 {
		e.Model = models[0] // also satisfies validateProvider's model requirement
		e.Models = models
		e.VisionModels = providerVisionModels(models, original.VisionModels)
		e.ModelOverrides = ProviderModelOverridesForSave(p.ModelOverrides, models)
		if p.VisionModelsSet || len(p.VisionModels) > 0 {
			e.Vision = false
			e.VisionModels = providerVisionModels(models, p.VisionModels)
		}
		e.HighSpeedModels = providerVisionModels(models, p.HighSpeedModels)
		if len(models) > 1 {
			e.Default = providerDefaultForModels(p.Default, models)
		}
	} else {
		e.Vision = false
		e.VisionModels = nil
		e.ModelOverrides = nil
	}
	if err := config.ValidateProviderEndpoint(&e); err != nil {
		return err
	}
	if err := c.UpsertProvider(e); err != nil {
		return err
	}
	AddProviderAccess(c, p.Name)
	return nil
}
func RenameProviderConnections(c *config.Config, names []string, displayName string) error {
	for _, name := range names {
		if _, ok := c.Provider(name); !ok {
			return fmt.Errorf("provider %q not found", name)
		}
	}
	for _, name := range names {
		p, _ := c.Provider(name)
		p.DisplayName = strings.TrimSpace(displayName)
	}
	return nil
}
func SetProviderWebSearchConfig(c *config.Config, names []string, enabled bool) error {
	seen := make(map[string]bool, len(names))
	providers := make([]*config.ProviderEntry, 0, len(names))
	for _, rawName := range names {
		name := strings.TrimSpace(rawName)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		entry, ok := c.Provider(name)
		if !ok {
			return fmt.Errorf("provider %q not found", name)
		}
		if !config.IsOfficialDeepSeekSearchEndpoint(entry) {
			return fmt.Errorf("provider %q does not support configurable server-side web search", name)
		}
		providers = append(providers, entry)
	}
	if len(providers) == 0 {
		return fmt.Errorf("provider list is empty")
	}
	for _, entry := range providers {
		value := enabled
		entry.WebSearch = &value
	}
	return nil
}
func providerModelOverridesForCatalog(overrides map[string]config.ProviderModelOverride, models []string) map[string]config.ProviderModelOverride {
	if len(overrides) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(models))
	for _, model := range models {
		allowed[model] = true
	}
	filtered := make(map[string]config.ProviderModelOverride, len(overrides))
	for model, override := range overrides {
		if allowed[model] {
			filtered[model] = override
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}
func ApplyProviderModelCatalogUpdate(c *config.Config, update ProviderModelCatalogUpdate, credentialsRevision string) (bool, error) {
	if c == nil {
		return false, fmt.Errorf("config is nil")
	}
	current, ok := c.Provider(strings.TrimSpace(update.Name))
	if !ok || strings.TrimSpace(update.ExpectedFingerprint) == "" ||
		providerModelCatalogFingerprintForCredentials(*current, credentialsRevision) != strings.TrimSpace(update.ExpectedFingerprint) {
		return false, nil
	}
	// tl2526: keep the declared specialized-output models through a catalog
	// refresh — otherwise the background apply would strip exactly the
	// 输出=图片 declarations the user saved.
	models := ChatProviderModelsForSave(update.Models, DeclaredOutputModelsFromConfig(current.ModelOverrides))
	if len(models) == 0 {
		return false, fmt.Errorf("provider %q model catalog is empty", update.Name)
	}

	next := *current
	visionConfigured := next.Vision || next.VisionModels != nil
	next.Model = models[0] // keep validation/back-compat populated
	next.Models = models
	next.Default = ""
	if len(models) > 1 {
		next.Default = providerDefaultForModels(update.Default, models)
	}
	next.Vision = false
	if visionConfigured {
		next.VisionModels = providerVisionModels(models, update.VisionModels)
	} else {
		next.VisionModels = nil
	}
	next.ModelOverrides = providerModelOverridesForCatalog(next.ModelOverrides, models)
	if config.ProviderEntriesConfigEqual(*current, next) {
		return false, nil
	}
	if err := c.UpsertProvider(next); err != nil {
		return false, err
	}
	return true, nil
}
func AddProviderPresetConfig(c *config.Config, id, key string) error {
	preset, ok := config.CuratedProviderPreset(id)
	if !ok {
		return fmt.Errorf("unknown provider preset %q", id)
	}
	if len(preset.Entries) == 0 {
		return fmt.Errorf("provider preset %q has no provider entries", id)
	}
	keyEnv := strings.TrimSpace(preset.KeyEnv)
	if keyEnv == "" {
		for _, e := range preset.Entries {
			if keyEnv = strings.TrimSpace(e.APIKeyEnv); keyEnv != "" {
				break
			}
		}
	}
	missing, _, conflicts := providerPresetInstallPlan(c, preset)
	if len(conflicts) > 0 {
		return providerPresetAlreadyAddedError(preset.ID, conflicts)
	}
	if len(missing) == 0 {
		return nil
	}
	names := make([]string, 0, len(missing))
	for _, e := range missing {
		if strings.TrimSpace(key) != "" {
			e.APIKeyEnv = keyEnv
		}
		if e.DisplayName == "" {
			e.DisplayName = preset.Label
		}
		if err := c.UpsertProvider(e); err != nil {
			return err
		}
		names = append(names, e.Name)
	}
	AddProviderAccess(c, names...)
	if preset.ID == "opencode-go-recommended" && providerDefaultNeedsReplacement(c) {
		if err := c.SetDefaultModel("opencode-go/glm-5.3"); err != nil {
			return err
		}
	}
	if strings.TrimSpace(key) != "" {
		env, err := c.StageModelCredentialLocked(key)
		if err != nil {
			return err
		}
		for _, route := range preset.Entries {
			if entry, ok := c.Provider(route.Name); ok {
				entry.APIKeyEnv = env
			}
		}
	}
	return nil
}
func providerDefaultNeedsReplacement(c *config.Config) bool {
	if c == nil || strings.TrimSpace(c.DefaultModel) == "" {
		return true
	}
	entry, ok := c.ResolveModel(c.DefaultModel)
	return !ok || !entry.Configured()
}
func ResetProviderPresetConfig(c *config.Config, id string) error {
	preset, ok := config.CuratedProviderPreset(id)
	if !ok {
		return fmt.Errorf("unknown provider preset %q", id)
	}
	if len(preset.Entries) == 0 {
		return fmt.Errorf("provider preset %q has no provider entries", id)
	}
	if existing := existingProviderNames(c, preset.Entries); len(existing) == 0 {
		return providerPresetNoExistingProviderError(preset.ID)
	}
	names := make([]string, 0, len(preset.Entries))
	for _, e := range preset.Entries {
		if existing, ok := c.Provider(e.Name); ok {
			e.APIKeyEnv = existing.APIKeyEnv
		}
		if err := c.UpsertProvider(e); err != nil {
			return err
		}
		names = append(names, e.Name)
	}
	AddProviderAccess(c, names...)
	return nil
}
func existingProviderNames(c *config.Config, entries []config.ProviderEntry) []string {
	if c == nil || len(entries) == 0 {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		if _, ok := c.Provider(name); ok {
			names = append(names, name)
		}
	}
	return names
}

// providerPresetInstallPlan makes preset installation idempotent while still
// refusing to overwrite a same-name provider that belongs to another route.
// Existing entries that match the preset's provider identity are preserved;
// modified entries are reported separately, and only missing entries are
// returned for installation.
func providerPresetInstallPlan(c *config.Config, preset config.ProviderPreset) (missing, modified []config.ProviderEntry, conflicts []string) {
	if c == nil {
		return append([]config.ProviderEntry(nil), preset.Entries...), nil, nil
	}
	for _, entry := range preset.Entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		existing, ok := c.Provider(name)
		if !ok {
			missing = append(missing, entry)
			continue
		}
		if providerEntryCoreMatches(*existing, entry) {
			continue
		}
		if providerEntryBelongsToPreset(*existing, preset, entry) {
			modified = append(modified, entry)
			continue
		}
		conflicts = append(conflicts, name)
	}
	return missing, modified, conflicts
}
func providerPresetAlreadyAddedError(id string, names []string) error {
	return fmt.Errorf("provider preset %q cannot be added because provider name(s) already exist: %s; edit, rename, or remove the existing provider before adding it again", id, strings.Join(names, ", "))
}
func providerPresetNoExistingProviderError(id string) error {
	return fmt.Errorf("provider preset %q cannot be reset because no same-name provider exists; add the preset instead", id)
}

// WithProbeDirectHost mirrors the runtime's per-provider no_proxy bypass for the
// unsaved editor state: when the edited provider is marked no_proxy, its
// endpoint must also be probed directly. Custom proxy mode wins over provider
// no_proxy, matching NetworkProxySpec's behavior.
func WithProbeDirectHost(spec netclient.ProxySpec, baseURL string, noProxy bool) netclient.ProxySpec {
	if !noProxy || netclient.NormalizeMode(spec.Mode) == netclient.ModeCustom {
		return spec
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return spec
	}
	host := u.Hostname()
	if host == "" || slices.Contains(spec.DirectHosts, host) {
		return spec
	}
	spec.DirectHosts = append([]string{host}, spec.DirectHosts...)
	return spec
}

// TrimList drops blank entries from a string slice (and returns a non-nil slice).
func TrimList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}
func AddProviderConnectionConfig(c *config.Config, presetID, sourceName, key, baseURL, kind string) error {
	if kind != "" && kind != "openai" && kind != "responses" && kind != "anthropic" {
		return fmt.Errorf("invalid provider protocol")
	}
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("invalid provider base URL")
		}
	}
	var connectionID [16]byte
	if _, err := rand.Read(connectionID[:]); err != nil {
		return err
	}
	entries, catalog, err := providerConnectionTemplate(c, presetID, sourceName)
	if err != nil {
		return err
	}
	endpoints := config.ProtocolEndpointsForCatalog(catalog)
	var prepared []config.ProviderEntry
	for _, entry := range entries {
		applyConnectionOverrides(&entry, kind, baseURL, endpoints)
		originalName := entry.Name
		entry.Name = fmt.Sprintf("%s-%x", originalName, connectionID)
		if entry.DisplayName == "" {
			entry.DisplayName = originalName
		}
		count := 1
		for _, existing := range c.Providers {
			if existing.DisplayName == entry.DisplayName || strings.HasPrefix(existing.DisplayName, entry.DisplayName+" · ") {
				count++
			}
			if existing.Name == entry.Name {
				return fmt.Errorf("connection identifier collision")
			}
		}
		if sourceName != "" || count > 1 {
			entry.DisplayName = fmt.Sprintf("%s · %d", entry.DisplayName, count)
		}
		if sourceName != "" {
			entry.Headers = nil
		} // Custom headers may contain credentials.
		entry.APIKeyEnv = fmt.Sprintf("REASONIX_CONNECTION_%X_%X_KEY", connectionID, []byte(originalName))
		if err := c.UpsertProvider(entry); err != nil {
			return err
		}
		AddProviderAccess(c, entry.Name)
		prepared = append(prepared, entry)
	}
	// Validate every entry before the first credential write.
	for _, entry := range prepared {
		env, err := c.StageModelCredentialLocked(key)
		if err != nil {
			return err
		}
		p, _ := c.Provider(entry.Name)
		p.APIKeyEnv = env
	}
	return nil
}
func applyConnectionOverrides(entry *config.ProviderEntry, kind, baseURL string, endpoints map[string]config.ProviderProtocolEndpoint) {
	if kind != "" && kind != entry.Kind {
		entry.Kind = kind
		entry.RequestURL = ""
		entry.ChatURL = ""
		entry.ModelsURL = ""
		entry.ExtraBody = nil
		entry.AuthHeader = false
		entry.Thinking = ""
		entry.Effort = ""
		entry.ResponsesMode = ""
		entry.ResponsesStateful = nil
	}
	if baseURL != "" {
		entry.BaseURL = baseURL
		entry.RequestURL = ""
		entry.ChatURL = ""
		entry.ModelsURL = ""
	}
	if endpoint, ok := endpoints[entry.Kind]; ok && strings.TrimRight(entry.BaseURL, "/") == strings.TrimRight(endpoint.BaseURL, "/") {
		// Only set affirmative catalog options; don't erase preset defaults.
		if endpoint.AuthHeader {
			entry.AuthHeader = true
		}
		if endpoint.ResponsesMode != "" {
			entry.ResponsesMode = endpoint.ResponsesMode
		}
	}
}
func providerConnectionTemplate(c *config.Config, presetID, sourceName string) ([]config.ProviderEntry, config.ProviderCatalog, error) {
	var entries []config.ProviderEntry
	var catalog config.ProviderCatalog
	if presetID != "" {
		preset, ok := config.CuratedProviderPreset(presetID)
		if !ok {
			return nil, catalog, fmt.Errorf("unknown preset %q", presetID)
		}
		catalog = config.CatalogForProviderPreset(preset)
		entries = append(entries, preset.Entries...)
		for i := range entries {
			if entries[i].DisplayName == "" {
				entries[i].DisplayName = preset.Label
			}
		}
	} else {
		for _, p := range c.Providers {
			if p.Name == sourceName {
				entries = append(entries, p)
				break
			}
		}
	}
	if len(entries) == 0 && presetID == "" {
		for _, p := range config.Default().Providers {
			if p.Name == sourceName {
				entries = append(entries, p)
				break
			}
		}
	}
	if len(entries) == 0 {
		return nil, catalog, fmt.Errorf("connection template not found")
	}
	if presetID == "" {
		// The built-in official connection is the DeepSeek catalog.
		if sourceName == "deepseek-flash" || sourceName == "deepseek-pro" {
			catalog = config.ProviderCatalog{BrandID: "deepseek", Region: "global", Product: "api"}
		}
	}
	return entries, catalog, nil
}

// PerfMonitorHeapHighThresholdForView resolves the heap-high threshold for the
// settings views (task 528): the [desktop] settings-view mirror wins, a 0 there
// falls back to the hand-edited [agent] value, and two zeros mean "built-in
// default 6GB" (the frontend renders that default).
func PerfMonitorHeapHighThresholdForView(cfg *config.Config) int {
	if cfg == nil {
		return 0
	}
	if cfg.Desktop.PerfMonitorHeapHighThresholdMB != 0 {
		return cfg.Desktop.PerfMonitorHeapHighThresholdMB
	}
	return cfg.Agent.PerfMonitorHeapHighThresholdMB
}

// PerfMonitorHeapKeptForView resolves the 60s heap-pool rolling size for the
// settings views (tl2164): the [desktop] settings-view mirror wins, a 0 there
// falls back to the hand-edited [agent] value, and two zeros mean "built-in
// default 15" (the frontend renders that default).
func PerfMonitorHeapKeptForView(cfg *config.Config) int {
	if cfg == nil {
		return 0
	}
	if cfg.Desktop.PerfMonitorHeapKept != 0 {
		return cfg.Desktop.PerfMonitorHeapKept
	}
	return cfg.Agent.PerfMonitorHeapKept
}

// DecisionPatternPathForView resolves the solidified decision-patterns file
// path for the settings views (task 801): an empty config value renders as the
// effective default global-workspace/docs path, so the panel never shows a
// blank location. An unresolvable user dir renders empty (solidification then
// reports itself unavailable).
func DecisionPatternPathForView(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	if p := strings.TrimSpace(cfg.Agent.DecisionPatternFilePath); p != "" {
		return p
	}
	return config.DefaultDecisionPatternFilePath()
}

func BotConnectionViewFromConfig(conn config.BotConnectionConfig) BotConnectionView {
	return BotConnectionView{
		ID: conn.ID, Provider: conn.Provider, Domain: conn.Domain, Label: conn.Label, Enabled: conn.Enabled, Status: conn.Status,
		Model: conn.Model, ToolApprovalMode: NormalizeBotConnectionToolApprovalMode(conn.ToolApprovalMode), WorkspaceRoot: conn.WorkspaceRoot,
		Access: botAccessViewFromConfig(conn.Access),
		Credential: BotConnectionCredentialView{
			AppID: conn.Credential.AppID, AppSecretEnv: conn.Credential.AppSecretEnv, AccountID: conn.Credential.AccountID, TokenEnv: conn.Credential.TokenEnv,
			SecretSet: BotCredentialSecretSet(conn),
		},
		SessionMappings: botSessionMappingViews(conn.SessionMappings, conn.WorkspaceRoot),
		LastError:       conn.LastError, CreatedAt: conn.CreatedAt, UpdatedAt: conn.UpdatedAt,
	}
}

func BotConnectionViews(connections []config.BotConnectionConfig) []BotConnectionView {
	if connections == nil {
		return []BotConnectionView{}
	}
	out := make([]BotConnectionView, 0, len(connections))
	for _, conn := range connections {
		out = append(out, BotConnectionViewFromConfig(conn))
	}
	return out
}

func NormalizeBotConnectionToolApprovalMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ask":
		return "ask"
	case "auto":
		return "auto"
	case "yolo", "full", "full-access", "bypass":
		return "yolo"
	default:
		return ""
	}
}

func botSessionMappingViews(mappings []config.BotConnectionSessionMapping, connectionWorkspaceRoot string) []BotConnectionSessionMappingView {
	if mappings == nil {
		return []BotConnectionSessionMappingView{}
	}
	out := make([]BotConnectionSessionMappingView, 0, len(mappings))
	for _, m := range mappings {
		workspaceRoot := FirstNonEmptyBot(m.WorkspaceRoot, connectionWorkspaceRoot)
		scope := BotMappingScope(m.Scope, workspaceRoot)
		out = append(out, BotConnectionSessionMappingView{
			RemoteID:      m.RemoteID,
			SessionID:     m.SessionID,
			SessionSource: m.SessionSource,
			ChatType:      m.ChatType,
			UserID:        m.UserID,
			ThreadID:      m.ThreadID,
			Scope:         scope,
			WorkspaceRoot: BotMappingWorkspaceRoot(scope, workspaceRoot),
			UpdatedAt:     m.UpdatedAt,
		})
	}
	return out
}

func BotMappingScope(scope, workspaceRoot string) string {
	if strings.TrimSpace(scope) == "project" {
		return "project"
	}
	if strings.TrimSpace(workspaceRoot) != "" {
		return "project"
	}
	return "global"
}

func BotMappingWorkspaceRoot(scope, workspaceRoot string) string {
	if BotMappingScope(scope, workspaceRoot) != "project" {
		return ""
	}
	return strings.TrimSpace(workspaceRoot)
}

func BotCredentialSecretSet(conn config.BotConnectionConfig) bool {
	if conn.Credential.AppSecretEnv != "" {
		return EnvIsSet(conn.Credential.AppSecretEnv)
	}
	if conn.Credential.TokenEnv != "" && EnvIsSet(conn.Credential.TokenEnv) {
		return true
	}
	if conn.Provider == "weixin" {
		return weixin.HasSavedAccount(conn.Credential.AccountID)
	}
	return false
}

func FirstNonEmptyBot(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func EnvIsSet(name string) bool {
	return strings.TrimSpace(name) != "" && strings.TrimSpace(os.Getenv(name)) != ""
}

// ModelProviderAccessAllowed reports whether name is present in the desktop
// provider-access list (nil list = allow-all). Shared by model ref resolution
// in this package and by root consumers via a forwarder shim.
func ModelProviderAccessAllowed(access []string, name string) bool {
	if access == nil {
		return true
	}
	name = strings.TrimSpace(name)
	for _, candidate := range access {
		if strings.TrimSpace(candidate) == name {
			return true
		}
	}
	return false
}
