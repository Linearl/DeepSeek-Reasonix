package settingsview

// Exported aliases for the provider preset status constants (source values in
// projection.go); the desktop root shim layer re-exports these under the
// original bare names for root callers and tests.
const (
	ProviderPresetStatusAvailable         = providerPresetStatusAvailable
	ProviderPresetStatusInstalled         = providerPresetStatusInstalled
	ProviderPresetStatusPartial           = providerPresetStatusPartial
	ProviderPresetStatusInstalledModified = providerPresetStatusInstalledModified
	ProviderPresetStatusNameConflict      = providerPresetStatusNameConflict
	ProviderPresetStatusSimilarExisting   = providerPresetStatusSimilarExisting
)
