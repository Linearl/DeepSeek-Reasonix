package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"reasonix/desktop/internal/desktop/settingsview"
	"reflect"
	"strings"

	"reasonix/desktop/internal/desktop/settingscredentials"
	"reasonix/internal/config"
	"reasonix/internal/secrets"
)

// ModelSettingsChange is a closed set of model operations, never a replacement
// Config. Pointer fields distinguish omission from an explicit clear/false.
type ModelSettingsChange struct {
	Kind                string                       `json:"kind"`
	RequestID           string                       `json:"requestId"`
	ExpectedFingerprint string                       `json:"expectedFingerprint"`
	Field               string                       `json:"field,omitempty"`
	Ref                 string                       `json:"ref,omitempty"`
	Name                string                       `json:"name,omitempty"`
	PresetID            string                       `json:"presetId,omitempty"`
	BaseURL             string                       `json:"baseURL,omitempty"`
	Protocol            string                       `json:"protocol,omitempty"`
	Names               []string                     `json:"names,omitempty"`
	Provider            *ProviderView                `json:"provider,omitempty"`
	Key                 *string                      `json:"key,omitempty"`
	Enabled             *bool                        `json:"enabled,omitempty"`
	Number              int                          `json:"number,omitempty"`
	Catalogs            []ProviderModelCatalogUpdate `json:"catalogs,omitempty"`
}

type ModelSettingsIssue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ModelSettingsTarget struct {
	TabID           string `json:"tabId"`
	Title           string `json:"title,omitempty"`
	Application     string `json:"application"`
	AppliedRevision string `json:"appliedRevision"`
	DesiredRevision string `json:"desiredRevision"`
}

type ModelSettingsResult struct {
	RequestID       string                `json:"requestId"`
	Persisted       bool                  `json:"persisted"`
	Revision        string                `json:"revision"`
	Application     string                `json:"application"`
	Targets         []ModelSettingsTarget `json:"targets"`
	Issues          []ModelSettingsIssue  `json:"issues"`
	AppliedCatalogs []string              `json:"appliedCatalogs"`
}

type modelSettingsReceipt struct {
	digest string
	result ModelSettingsResult
}

func emptyModelSettingsResult() ModelSettingsResult {
	return ModelSettingsResult{Application: "not_required", Targets: []ModelSettingsTarget{}, Issues: []ModelSettingsIssue{}, AppliedCatalogs: []string{}}
}

func modelSettingsEditFingerprint(c *config.Config) string {
	// Default participates in editing concurrency, but not runtime freshness.
	return hex.EncodeToString([]byte(providerRemovalStateFingerprint(c, c.ModelRuntimeFingerprint(c.DefaultModel)+settingsview.ProviderCredentialsRevision())))
}

func modelSettingsIssue(code string, err error) ModelSettingsIssue {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return ModelSettingsIssue{Code: code, Message: "The configuration file could not be read or written. Check file access and available disk space."}
	}
	return ModelSettingsIssue{Code: code, Message: secrets.RedactCredentials(err.Error())}
}





func applyModelSettingsChange(c *config.Config, change ModelSettingsChange, result *ModelSettingsResult) error {
	switch change.Kind {
	case "preference":
		return applyModelPreference(c, change)
	case "provider_save":
		if change.Provider == nil {
			return fmt.Errorf("provider is required")
		}
		if err := settingsview.SaveProviderConfig(c, *change.Provider); err != nil {
			return err
		}
		if change.Key != nil {
			return settingscredentials.SetConnectionsCredential(c, []string{change.Provider.Name}, *change.Key)
		}
		return nil
	case "credential":
		if change.Key == nil {
			return fmt.Errorf("key is required")
		}
		if change.Name != "" && len(change.Names) != 0 {
			return fmt.Errorf("use either name or names for a credential edit")
		}
		names := change.Names
		if change.Name != "" {
			names = []string{change.Name}
		}
		return settingscredentials.SetConnectionsCredential(c, names, *change.Key)
	case "web_search_capability":
		if change.Enabled == nil {
			return fmt.Errorf("enabled is required")
		}
		return settingsview.SetProviderWebSearchConfig(c, change.Names, *change.Enabled)
	case "connection_add":
		return settingsview.AddProviderConnectionConfig(c, change.PresetID, change.Name, modelSettingsKey(change), change.BaseURL, change.Protocol)
	case "official_add":
		return addOfficialProviderAccessConfig(c, change.Name, modelSettingsKey(change))
	case "preset_add":
		return settingsview.AddProviderPresetConfig(c, change.PresetID, modelSettingsKey(change))
	case "preset_reset":
		return settingsview.ResetProviderPresetConfig(c, change.PresetID)
	case "protocol_upgrade":
		if change.Name == "" {
			return fmt.Errorf("provider name is required")
		}
		return nil
	case "catalogs":
		revision := settingsview.ProviderCredentialsRevision()
		for _, update := range change.Catalogs {
			changed, err := settingsview.ApplyProviderModelCatalogUpdate(c, update, revision)
			if err != nil {
				return err
			}
			if changed {
				result.AppliedCatalogs = append(result.AppliedCatalogs, update.Name)
			}
		}
		return nil
	case "provider_toggle":
		// Task 279: enable/disable a provider from the connections list.
		// Enabled=false maps to the stored Hidden flag (the picker-exclusion
		// mechanism already threaded through every candidate list).
		if change.Enabled == nil {
			return fmt.Errorf("enabled is required")
		}
		if change.Name == "" {
			return fmt.Errorf("provider name is required")
		}
		p, ok := c.Provider(change.Name)
		if !ok {
			return fmt.Errorf("unknown provider %q", change.Name)
		}
		entry := *p
		entry.Hidden = !*change.Enabled
		return c.UpsertProvider(entry)
	case "provider_remove", "access_remove":
		return applyModelProviderRemoval(c, change)
	case "rename":
		if strings.TrimSpace(change.Ref) == "" {
			return fmt.Errorf("display name is required")
		}
		for _, name := range change.Names {
			p, ok := c.Provider(name)
			if !ok {
				return fmt.Errorf("unknown provider %q", name)
			}
			entry := *p
			entry.DisplayName = strings.TrimSpace(change.Ref)
			if err := c.UpsertProvider(entry); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown model setting operation %q", change.Kind)
	}
}

func applyModelPreference(c *config.Config, change ModelSettingsChange) error {
	if change.Provider != nil || change.Key != nil || len(change.Catalogs) > 0 || change.Enabled != nil {
		return fmt.Errorf("unexpected preference fields")
	}
	switch change.Field {
	case "default":
		return setDefaultModelConfig(c, change.Ref)
	case "planner":
		return setPlannerModelConfig(c, change.Ref)
	case "guardian":
		return setGuardianModelConfig(c, change.Ref)
	case "vision":
		return setVisionModelConfig(c, change.Ref)
	case "subagent":
		return setSubagentModelConfig(c, change.Ref)
	case "subagent_effort":
		return setSubagentEffortConfig(c, change.Ref)
	case "default_effort":
		return setDefaultModelEffortConfig(c, change.Ref)
	case "model_effort":
		// Task 1053: the per-model effort level rides the ref as
		// "provider/model=level" — one Ref keeps the closed
		// ModelSettingsChange set intact. "auto" (or a bare ref) clears the
		// model back to the connection/protocol default.
		return setModelEffortConfig(c, change.Ref)
	case "profile_model":
		return setSubagentProfileModelConfig(c, change.Name, change.Ref)
	case "profile_effort":
		return setSubagentProfileEffortConfig(c, change.Name, change.Ref)
	case "depth":
		return setMaxSubagentDepthConfig(c, change.Number)
	case "concurrency":
		return setMaxSubagentConcurrencyConfig(c, change.Number)
	case "writers":
		return setMaxParallelWritersConfig(c, change.Number)
	case "search":
		return setWebSearchModelConfig(c, change.Ref)
	default:
		return fmt.Errorf("unknown model preference %q", change.Field)
	}
}

func applyModelProviderRemoval(c *config.Config, change ModelSettingsChange) error {
	names := settingsview.UniqueNonEmptyStrings(change.Names)
	if len(names) == 0 {
		return fmt.Errorf("provider names are required")
	}
	for _, name := range names {
		if _, ok := c.Provider(name); !ok {
			return fmt.Errorf("unknown provider %q", name)
		}
	}
	removeEntries := change.Kind == "provider_remove"
	if change.Kind == "access_remove" {
		p, _ := c.Provider(names[0])
		removeEntries = !settingsview.IsOfficialBuiltInProvider(*p)
		if removeEntries && len(names) > 1 && !isAtomicCustomProviderGroup(c, names) {
			return fmt.Errorf("custom providers do not belong to one removable group")
		}
		if !removeEntries {
			if err := validateOfficialProviderRemoval(c, names); err != nil {
				return err
			}
			names = officialProviderRemovalTargets(names)
		}
	}
	fallback := providerAccessFallbackRef(c, names)
	retargetProviderReferences(c, names, fallback)
	if removeEntries {
		for _, name := range names {
			p, _ := c.Provider(name)
			if settingsview.IsOfficialBuiltInProvider(*p) {
				return fmt.Errorf("remove access for an official provider instead")
			}
			if err := c.RemoveProvider(name); err != nil {
				return err
			}
		}
	}
	settingsview.RemoveProviderAccess(c, names...)
	return nil
}

func validateModelSettingsFields(change ModelSettingsChange) error {
	allowed := ""
	switch change.Kind {
	case "preference":
		switch change.Field {
		case "depth", "concurrency", "writers":
			allowed = "Field Number"
		case "profile_model", "profile_effort":
			allowed = "Field Name Ref"
		default:
			allowed = "Field Ref"
		}
	case "provider_save":
		allowed = "Provider Key"
	case "credential":
		allowed = "Name Names Key"
	case "web_search_capability":
		allowed = "Names Enabled"
	case "connection_add":
		allowed = "PresetID Name Key BaseURL Protocol"
	case "official_add":
		allowed = "Name Key"
	case "preset_add":
		allowed = "PresetID Key"
	case "preset_reset":
		allowed = "PresetID"
	case "provider_toggle":
		allowed = "Name Enabled"
	case "protocol_upgrade":
		allowed = "Name"
	case "catalogs":
		allowed = "Catalogs"
	case "provider_remove", "access_remove":
		allowed = "Names"
	case "rename":
		allowed = "Names Ref"
	default:
		return fmt.Errorf("unknown model setting operation %q", change.Kind)
	}
	allowed = " Kind RequestID ExpectedFingerprint " + allowed + " "
	value, typ := reflect.ValueOf(change), reflect.TypeOf(change)
	for i := range value.NumField() {
		if !value.Field(i).IsZero() && !strings.Contains(allowed, " "+typ.Field(i).Name+" ") {
			return fmt.Errorf("unexpected field %s for %s", typ.Field(i).Tag.Get("json"), change.Kind)
		}
	}
	return nil
}

func modelSettingsKey(change ModelSettingsChange) string {
	if change.Key == nil {
		return ""
	}
	return *change.Key
}




