package main

import (
	"fmt"
	"strings"

	"reasonix/internal/config"
)





func setWebSearchModelConfig(c *config.Config, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref != "" && !strings.EqualFold(ref, "auto") {
		entry, err := c.ResolveWebSearchModel(ref)
		if err != nil {
			return err
		}
		if !modelProviderAccessAllowed(c.Desktop.ProviderAccess, entry.Name) {
			return fmt.Errorf("search connection is not added")
		}
	}
	return c.SetWebSearchModel(ref)
}
