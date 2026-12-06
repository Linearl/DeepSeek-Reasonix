// Package settingscredentials hosts the credential write-domain logic for the
// settings surface: staging provider secrets into Reasonix's global
// credentials store and re-pointing the provider entries that reference them.
// The binding shells in the desktop root package only validate, delegate here
// under the config edit lock, and run host-side follow-ups (rebuild, bot
// runtime refresh) afterwards.
package settingscredentials

import (
	"fmt"

	"reasonix/internal/config"
)

// SetProviderCredential stages a provider secret under a fresh private env
// reference and re-points every provider entry that declares apiKeyEnv at it,
// calling grant for each re-pointed provider so the host can update its
// provider-access bookkeeping. It fails without staging anything when no
// connection declares apiKeyEnv — credentials belong to connections; edit the
// connection instead.
func SetProviderCredential(c *config.Config, apiKeyEnv, value string, grant func(name string)) error {
	names := []string{}
	for _, p := range c.Providers {
		if p.APIKeyEnv == apiKeyEnv {
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("no connection uses this credential; edit the connection instead")
	}
	env, err := c.StageModelCredentialLocked(value)
	if err != nil {
		return err
	}
	for i := range c.Providers {
		if c.Providers[i].APIKeyEnv == apiKeyEnv {
			c.Providers[i].APIKeyEnv = env
			if grant != nil {
				grant(c.Providers[i].Name)
			}
		}
	}
	return nil
}

// SetConnectionsCredential stages one shared credential reference and points
// every named connection at it, detaching the legacy shared credential those
// connections used before. An empty key disables authentication for the
// connections without deleting the other key.
func SetConnectionsCredential(c *config.Config, names []string, key string) error {
	if len(names) == 0 {
		return fmt.Errorf("at least one provider is required")
	}
	entries := make([]config.ProviderEntry, 0, len(names))
	for _, name := range names {
		p, ok := c.Provider(name)
		if !ok {
			return fmt.Errorf("unknown provider %q", name)
		}
		entries = append(entries, *p)
	}
	env, err := c.StageModelCredentialLocked(key)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		entry.APIKeyEnv = env
		if err := c.UpsertProvider(entry); err != nil {
			return err
		}
	}
	return nil
}
