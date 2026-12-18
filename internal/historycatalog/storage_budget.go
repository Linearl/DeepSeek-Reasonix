package historycatalog

import "reasonix/internal/projectiondb"

// DiskBudget reports the saved limit separately from the limit captured by Open.
// No catalog is opened or rebuilt when the storage settings page is displayed.
// A zero active limit and nil usage mean there is no live on-disk catalog.
func (c *Catalog) DiskBudget() (configuredMB, activeMB int64, sizeBytes *int64) {
	configuredMB = resolveMaxBytes(0, configuredMaxMB()) >> 20
	if c == nil || c.opts.InMemory || c.opts.Path == "" || c.Status().Mode != projectiondb.ModeDisk {
		return configuredMB, 0, nil
	}
	size := historyDBFileSize(c.opts.Path)
	return configuredMB, c.opts.MaxBytes >> 20, &size
}
