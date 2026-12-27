package config

import (
	"os"
	"path/filepath"
	"strings"

	"reasonix/internal/secperm"
)

// writeCredentialEnvFallback is writeCredentialsEnv's fallback write: Reasonix
// home can't be resolved into the regular credential store, so the merged
// lines land directly in the given home's .env. The tl2543 ACL pin follows the
// write — os.WriteFile's 0600 never tightens a Windows DACL — best effort, so
// a hardening failure cannot turn a successful credential save into a
// migration error.
func writeCredentialEnvFallback(home string, lines []string) error {
	path := filepath.Join(home, ".env")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	secperm.HardenFileBestEffort(secperm.KindEnvFile, path)
	return nil
}
