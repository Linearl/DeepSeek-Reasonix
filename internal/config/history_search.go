package config

import (
	"fmt"
	"strings"
)

// HistorySearchConfig contains user-global full-text index limits.
type HistorySearchConfig struct {
	MaxMB int `toml:"max_mb"`
}

// SetHistorySearchMaxMB sets the user-global full-text index limit. Zero restores
// the built-in 256 MiB default; positive values must be within the supported range.
func (c *Config) SetHistorySearchMaxMB(mb int) error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}
	if mb < 0 || mb > 1048576 {
		return fmt.Errorf("history_search.max_mb must be 0 or between 1 and 1048576")
	}
	c.HistorySearch.MaxMB = mb
	return nil
}

func renderHistorySearchConfig(b *strings.Builder, c *Config, scope RenderScope) {
	if scope == RenderScopeProject || c.HistorySearch.MaxMB <= 0 {
		return
	}
	b.WriteString("\n[history_search]\n")
	fmt.Fprintf(b, "max_mb = %d   # full-text index size limit in MiB (default 256)\n", c.HistorySearch.MaxMB)
}

// HistorySearchMaxMB returns the configured user-global history_search.max_mb
// value (0 when unset or unreadable). The built-in default is applied by the
// history catalog consumer.
func HistorySearchMaxMB() int {
	mb, _ := readHistorySearchMaxMB(userConfigLoadPath())
	return mb
}

func readHistorySearchMaxMB(path string) (int, error) {
	var partial struct {
		HistorySearch HistorySearchConfig `toml:"history_search"`
	}
	if _, err := decodeTOMLFile(path, &partial); err != nil {
		return 0, err
	}
	return partial.HistorySearch.MaxMB, nil
}

// VerifyHistorySearchMaxMB checks the raw override in the just-saved file.
// The runtime default must never turn a failed read into a successful reset.
func VerifyHistorySearchMaxMB(want int) error {
	got, err := readHistorySearchMaxMB(UserConfigPath())
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("history_search.max_mb read back %d, expected %d", got, want)
	}
	return nil
}
