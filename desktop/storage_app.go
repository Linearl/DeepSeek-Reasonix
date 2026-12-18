package main

import (
	"os"

	"reasonix/internal/config"
	"reasonix/internal/history"
	"reasonix/internal/pluginpkg"
)

type StorageSettingsView struct {
	DefaultWorkspace string `json:"defaultWorkspace"`
	StatePath        string `json:"statePath"`
	CachePath        string `json:"cachePath"`
	ExtensionsPath   string `json:"extensionsPath"`

	HistorySearchMaxMB     int64  `json:"historySearchMaxMb"`
	HistorySearchActiveMB  int64  `json:"historySearchActiveMb"`
	HistorySearchSizeBytes *int64 `json:"historySearchSizeBytes,omitempty"`
}

// SetHistorySearchMaxMB persists the limit for the next catalog open.
func (a *App) SetHistorySearchMaxMB(mb int) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetHistorySearchMaxMB(mb) }); err != nil {
		return err
	}
	return config.VerifyHistorySearchMaxMB(mb)
}

func (a *App) StorageSettings() StorageSettingsView {
	configured, active, size := history.SharedCatalog().DiskBudget()
	return StorageSettingsView{
		HistorySearchMaxMB:     configured,
		HistorySearchActiveMB:  active,
		HistorySearchSizeBytes: size,

		DefaultWorkspace: storageDefaultWorkspace(),
		StatePath:        config.MemoryUserDir(),
		CachePath:        config.CacheDir(),
		ExtensionsPath:   pluginpkg.PluginsDir(config.ReasonixHomeDir()),
	}
}

func storageDefaultWorkspace() string {
	if workspace := loadWorkspace(); workspace != "" {
		if info, err := os.Stat(workspace); err == nil && info.IsDir() {
			return workspace
		}
	}
	workspace, _ := os.Getwd()
	return workspace
}
