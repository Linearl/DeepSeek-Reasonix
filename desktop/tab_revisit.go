package main

import (
	"log/slog"
	"time"

	"reasonix/desktop/internal/desktop/history"
)

type tabRevisitPolicy struct {
	duration, check time.Duration
	headroom        func() bool
}

func defaultTabRevisitPolicy() tabRevisitPolicy {
	return tabRevisitPolicy{
		duration: historyTabEvictionRetention, check: 2 * time.Second,
		headroom: func() bool {
			mem := readSystemMemory()
			return history.RevisitHeadroom(mem.Available, mem.TotalBytes, mem.AvailableBytes)
		},
	}
}

func (p tabRevisitPolicy) reserve(a *App) bool {
	return p.duration > 0 && p.check > 0 && !a.tabRevisitOccupied.Load() && p.headroom() && a.tabRevisitOccupied.CompareAndSwap(false, true)
}

// Only the callback which acquired the slot releases it. A second leave for
// the same tab has its own sequence number and cannot inherit the old timer.
func (p tabRevisitPolicy) wait(a *App, tab *WorkspaceTab, id string, seq uint64) bool {
	defer a.tabRevisitOccupied.Store(false)
	deadline := time.Now().Add(p.duration)
	slog.Debug("desktop: delayed idle runtime eviction", "tab", id, "grace", p.duration)
	for {
		timer := time.NewTimer(min(p.check, time.Until(deadline)))
		select {
		case <-a.ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
		a.mu.RLock()
		same := a.tabs[id] == tab && tab != nil && !tab.Removed && !tab.Closing && a.tabEvictionLeaveSeq[id] == seq && a.activeTabID != id
		a.mu.RUnlock()
		if !same {
			return false
		}
		if !time.Now().Before(deadline) || !p.headroom() {
			return true
		}
	}
}
