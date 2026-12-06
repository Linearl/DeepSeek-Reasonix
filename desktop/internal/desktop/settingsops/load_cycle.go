// Package settingsops hosts the settings config load/edit-cycle domain core:
// the pure user-config loading paths (edit contract with legacy migration
// write-back, read-only contract that never touches disk) behind the desktop
// root package's apply chain. The lock discipline stays with the caller: the
// root shells acquire config.LockUserConfigEdits() around the edit cycle and
// delegate here (tl2058 S3; Locked orchestration pieces stay in root by the
// wave-5 host-piece framework).
package settingsops

import (
	"fmt"
	"os"

	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/internal/config"
)

// LoadUserConfigForEdit loads the user config for the locked edit cycle
// against an explicit workspace root.
//
// Contract: the caller must already hold config.LockUserConfigEdits() across
// its whole load→mutate→SaveTo cycle, so the migration write-back cannot race
// other in-process config editors. This function must never acquire that lock
// itself: applyConfigChange/applyConfigOnly (and every other caller) invoke it
// with the lock held, so an inner acquire would self-deadlock. Read-only
// callers must use LoadUserConfigReadOnly, which never writes to disk.
func LoadUserConfigForEdit(root string) (*config.Config, string, error) {
	userPath := config.UserConfigPath()
	if userPath == "" {
		return nil, "", fmt.Errorf("cannot resolve user config directory")
	}
	if _, err := os.Stat(userPath); err == nil {
		cfg, err := config.LoadForEditReadOnlyStrict(userPath)
		if err != nil {
			return nil, "", err
		}
		if err := settingsview.NormalizeLegacyDesktopProviderAccessForSettings(cfg, userPath); err != nil {
			return nil, "", err
		}
		if err := migrateLegacyBotConfigToUserForRoot(root, cfg, userPath); err != nil {
			return nil, "", err
		}
		return cfg, userPath, nil
	}
	cfg, err := config.LoadForEditReadOnlyStrict(userPath)
	if err != nil {
		return nil, "", err
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || settingsview.SameConfigPath(legacyPath, userPath) {
		if err := settingsview.NormalizeLegacyDesktopProviderAccessForSettings(cfg, userPath); err != nil {
			return nil, "", err
		}
		return cfg, userPath, nil
	}
	legacyCfg, err := config.LoadForEditReadOnlyStrict(legacyPath)
	if err != nil {
		return nil, "", err
	}
	settingsview.NormalizeLegacyDesktopProviderAccessInMemory(legacyCfg, legacyPath)
	legacyCfg.ConfigVersion = config.Default().ConfigVersion
	if err := settingsview.MigrateLegacyBotConfigToUser(cfg, legacyCfg, userPath); err != nil {
		return nil, "", err
	}
	return legacyCfg, userPath, nil
}

// migrateLegacyBotConfigToUserForRoot is the write-path legacy bot-config
// migration against an explicit workspace's legacy config file. Callers must
// hold config.LockUserConfigEdits() (see LoadUserConfigForEdit).
func migrateLegacyBotConfigToUserForRoot(root string, userCfg *config.Config, userPath string) error {
	if userCfg == nil {
		return nil
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || settingsview.SameConfigPath(legacyPath, userPath) {
		return nil
	}
	legacyCfg, err := config.LoadForEditReadOnlyStrict(legacyPath)
	if err != nil {
		return err
	}
	return settingsview.MigrateLegacyBotConfigToUser(userCfg, legacyCfg, userPath)
}

// LoadUserConfigReadOnly is the shared pure-read loader behind the View
// variants: same shape as LoadUserConfigForEdit, but every legacy migration
// stays in memory (zero SaveTo) and resolves from root.
func LoadUserConfigReadOnly(root string, load func(string) (*config.Config, error)) (*config.Config, string, error) {
	userPath := config.UserConfigPath()
	if userPath == "" {
		return nil, "", fmt.Errorf("cannot resolve user config directory")
	}
	if _, err := os.Stat(userPath); err == nil {
		cfg, err := load(userPath)
		if err != nil {
			return nil, "", err
		}
		settingsview.NormalizeLegacyDesktopProviderAccessInMemory(cfg, userPath)
		legacyPath := config.SourcePathForRoot(root)
		if legacyPath != "" && !settingsview.SameConfigPath(legacyPath, userPath) {
			legacyCfg, err := load(legacyPath)
			if err != nil {
				return nil, "", err
			}
			settingsview.MergeLegacyBotConfigInMemory(cfg, legacyCfg)
		}
		return cfg, userPath, nil
	}
	cfg, err := load(userPath)
	if err != nil {
		return nil, "", err
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || settingsview.SameConfigPath(legacyPath, userPath) {
		settingsview.NormalizeLegacyDesktopProviderAccessInMemory(cfg, userPath)
		return cfg, userPath, nil
	}
	// The user config does not exist yet: serve the legacy config as the view.
	// It already carries any legacy bot config, so no merge is needed; the
	// write path creates the migrated user file later.
	legacyCfg, err := load(legacyPath)
	if err != nil {
		return nil, "", err
	}
	settingsview.NormalizeLegacyDesktopProviderAccessInMemory(legacyCfg, legacyPath)
	legacyCfg.ConfigVersion = config.Default().ConfigVersion
	return legacyCfg, userPath, nil
}
