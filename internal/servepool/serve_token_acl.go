package servepool

import (
	"os"

	"reasonix/internal/secperm"
)

// writeServeTokenFile writes the per-project serve token and hardens the
// file's ACL (tl2543: os.WriteFile's 0600 does not tighten a Windows DACL, so
// tokens under non-user-drive project trees would otherwise stay readable via
// directory inheritance). Best effort: a hardening failure only WARNs and
// counts inside secperm — a project spawn must not be blocked by it.
func writeServeTokenFile(tokenFile, token string) error {
	if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
		return err
	}
	secperm.HardenFileBestEffort(secperm.KindServeToken, tokenFile)
	return nil
}
