package config

import (
	"fmt"
)

// Built-in default for the replayed-graph cache capacity (task 196fix2): the
// 0928 reading proved capacity 1 scores zero hits under interleaved
// multi-session saves, so the reviewed default moves to 3 and stays tunable
// (user 2026-09-28: "LRU 我建议可调"). Range 1-16; 0 in the file means
// "use the built-in default".
const SessionGraphCacheCapacityDefault = 3

// SessionGraphCacheCapacityMin/Max bound the tunable range (task 196fix2).
const (
	SessionGraphCacheCapacityMin = 1
	SessionGraphCacheCapacityMax = 16
)

// SessionGraphCacheCapacity returns the effective LRU capacity for the
// replayed-graph cache: 0 (unset) or an out-of-range stored value falls back
// to the built-in default, so a hand-edited config can neither disable the
// cache nor request an unbounded one.
func SessionGraphCacheCapacity(cfg *Config) int {
	if cfg == nil {
		return SessionGraphCacheCapacityDefault
	}
	if cfg.Agent.SessionGraphCacheCapacity <= 0 {
		return SessionGraphCacheCapacityDefault
	}
	if cfg.Agent.SessionGraphCacheCapacity > SessionGraphCacheCapacityMax {
		return SessionGraphCacheCapacityMax
	}
	return cfg.Agent.SessionGraphCacheCapacity
}

// SetSessionGraphCacheCapacity stores the tunable LRU capacity (task 196fix2).
// The setter refuses out-of-range values instead of clamping: a settings
// slider that silently stores a different number than the user picked would
// make the UI lie about what is saved.
func (c *Config) SetSessionGraphCacheCapacity(capacity int) error {
	if capacity < SessionGraphCacheCapacityMin || capacity > SessionGraphCacheCapacityMax {
		return fmt.Errorf("session graph cache capacity %d: must be between %d and %d",
			capacity, SessionGraphCacheCapacityMin, SessionGraphCacheCapacityMax)
	}
	c.Agent.SessionGraphCacheCapacity = capacity
	return nil
}

// Task 499 (2026-10-05): byte ceilings for the replayed-graph cache. The
// count cap (above) bounds entries, not bytes — the 10-05 reading showed the
// cached set reaching multi-GB because one entry can be a 700 MB+ graph.
// tl1228 (2026-10-28, user-approved P0): defaults drop from 2048/1024 MiB to
// 64/64 MiB. The tl1223 heap profile attributed 397 MB (64% of inuse) to the
// applyMessage chain — replayed payloads retained by this cache across opens
// — and capped the phase-1 acceptance at ≤150 MB. Accounted bytes track the
// replayed log size and the resident footprint sits above it, so 64 MiB of
// accounting holds the retained set under the acceptance line with headroom.
// Sessions whose logs exceed the entry ceiling lose cache service and pay a
// full replay on their next save under the save-path lock — the known trade
// (tl1223 P1-2, task 196 family), bounded by the two logs measured above the
// line (149 MB / 55 MB). Ranges are 16..65536 MiB; 0 in the file means "use
// the built-in default".
const (
	SessionGraphCacheMaxMBDefault      int64 = 64
	SessionGraphCacheEntryMaxMBDefault int64 = 64
	SessionGraphCacheMaxMBMin          int64 = 16
	SessionGraphCacheMaxMBMax          int64 = 65536
)

// SessionGraphCacheMaxMB returns the effective total byte ceiling in MiB: 0
// (unset) or an out-of-range stored value falls back to the built-in
// default, so a hand-edited config can neither disable the ceiling nor
// request an unbounded cache.
func SessionGraphCacheMaxMB(cfg *Config) int64 {
	if cfg == nil || cfg.Agent.SessionGraphCacheMaxMB <= 0 {
		return SessionGraphCacheMaxMBDefault
	}
	if cfg.Agent.SessionGraphCacheMaxMB > SessionGraphCacheMaxMBMax {
		return SessionGraphCacheMaxMBMax
	}
	if cfg.Agent.SessionGraphCacheMaxMB < SessionGraphCacheMaxMBMin {
		return SessionGraphCacheMaxMBDefault
	}
	return cfg.Agent.SessionGraphCacheMaxMB
}

// SessionGraphCacheEntryMaxMB returns the effective per-entry ceiling in MiB,
// clamped to never exceed the total ceiling: an entry cap above the total
// would let one admission defeat the total, and the worst retained set must
// stay exactly the total cap.
func SessionGraphCacheEntryMaxMB(cfg *Config) int64 {
	total := SessionGraphCacheMaxMB(cfg)
	v := cfg.entryMaxMBOrZero()
	if v <= 0 || v < SessionGraphCacheMaxMBMin {
		v = SessionGraphCacheEntryMaxMBDefault
	}
	if v > SessionGraphCacheMaxMBMax {
		v = SessionGraphCacheMaxMBMax
	}
	if v > total {
		v = total
	}
	return v
}

// entryMaxMBOrZero reads the stored per-entry value with nil safety.
func (c *Config) entryMaxMBOrZero() int64 {
	if c == nil {
		return 0
	}
	return c.Agent.SessionGraphCacheEntryMaxMB
}

// SetSessionGraphCacheMaxMB stores the total byte ceiling (task 499). Like the
// capacity setter it refuses out-of-range values: a settings write that
// silently stores a different number would make the UI lie.
func (c *Config) SetSessionGraphCacheMaxMB(maxMB int64) error {
	if maxMB < SessionGraphCacheMaxMBMin || maxMB > SessionGraphCacheMaxMBMax {
		return fmt.Errorf("session graph cache max MB %d: must be between %d and %d",
			maxMB, SessionGraphCacheMaxMBMin, SessionGraphCacheMaxMBMax)
	}
	c.Agent.SessionGraphCacheMaxMB = maxMB
	return nil
}

// SetSessionGraphCacheEntryMaxMB stores the per-entry ceiling (task 499), same
// refusal convention. Whether the stored value exceeds the total is not a
// write error — the reader clamps it under the total at push time.
func (c *Config) SetSessionGraphCacheEntryMaxMB(maxMB int64) error {
	if maxMB < SessionGraphCacheMaxMBMin || maxMB > SessionGraphCacheMaxMBMax {
		return fmt.Errorf("session graph cache entry max MB %d: must be between %d and %d",
			maxMB, SessionGraphCacheMaxMBMin, SessionGraphCacheMaxMBMax)
	}
	c.Agent.SessionGraphCacheEntryMaxMB = maxMB
	return nil
}

// Built-in defaults for the cold-cache pass (task 297): 600 KiB of stored
// context and 5h of idle — the two numbers the user set on 2026-09-24. A
// zero/absent file value means "use these", never "disable".
const (
	ColdCacheCompactMinBytesDefault    int64 = 600 * 1024
	ColdCacheCompactIdleMinutesDefault int   = 300
)

// ColdCacheCompactEffectiveMinBytes/IdleMinutes report the task-297 knob the
// view should display: the stored value when set, the built-in default when
// 0/absent — the settings field never shows a bare 0.
func ColdCacheCompactEffectiveMinBytes(cfg *Config) int64 {
	if cfg == nil || cfg.Agent.ColdCacheCompactMinBytes <= 0 {
		return ColdCacheCompactMinBytesDefault
	}
	return cfg.Agent.ColdCacheCompactMinBytes
}

func ColdCacheCompactEffectiveIdleMinutes(cfg *Config) int {
	if cfg == nil || cfg.Agent.ColdCacheCompactIdleMinutes <= 0 {
		return ColdCacheCompactIdleMinutesDefault
	}
	return cfg.Agent.ColdCacheCompactIdleMinutes
}

// Built-in defaults for the tl2001 cold-batch pass: 400 KiB of stored context
// and 144h (7 days) of inactivity — the numbers the task book fixed (2026-12-04
// user spec). Same 0-means-default convention as task 297 above.
const (
	ColdBatchCompactMinBytesDefault  int64 = 400 * 1024
	ColdBatchCompactIdleHoursDefault int   = 144
	// The setter's acceptance band: 1h .. 720h (30 days). 0 is reserved for
	// "built-in default"; anything outside the band is refused loudly (the
	// settings field must never silently diverge from what is stored).
	ColdBatchCompactIdleHoursMin int = 1
	ColdBatchCompactIdleHoursMax int = 720
)

// ColdBatchCompactEffectiveIdleHours reports the tl2001 cooldown knob the
// view should display: the stored value when set, the built-in default when
// 0/absent — the settings field never shows a bare 0.
func ColdBatchCompactEffectiveIdleHours(cfg *Config) int {
	if cfg == nil || cfg.Agent.ColdBatchCompactIdleHours <= 0 {
		return ColdBatchCompactIdleHoursDefault
	}
	return cfg.Agent.ColdBatchCompactIdleHours
}

// ColdBatchCompactEffectiveMinBytes reports the tl2001 size floor the batch
// filter should apply: stored value when set, built-in default when 0/absent.
func ColdBatchCompactEffectiveMinBytes(cfg *Config) int64 {
	if cfg == nil || cfg.Agent.ColdBatchCompactMinBytes <= 0 {
		return ColdBatchCompactMinBytesDefault
	}
	return cfg.Agent.ColdBatchCompactMinBytes
}
