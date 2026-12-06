package main

// compaction_state_shells.go — tl1657 绑定壳（tl2011 波2 S3b：映射域迁包，
// tab 控制器提取留 main——App/编排侧状态访问）。
import (
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
)

// TabCompactionState mirrors agent.CompactionLiveState in wire shape: the
// same readout the CompactionProgress events carry (tokens = summarizer
// output estimate, fold N/M = chunked-pass progress).
type TabCompactionState = session.TabCompactionState

// compactionLiveProbe is the narrow surface the real Controller exposes
// (internal/agent CompactionLiveState); a fake or an older controller without
// the capability simply reports "nothing running" — the pre-tl1657 shape.
type compactionLiveProbe interface {
	CompactionLiveState() agent.CompactionLiveState
}

// CompactionStateForTab reports the tab's in-flight compaction pass, if any.
// Empty tabID answers for the active tab (same convention as ContextUsage).
func (a *App) CompactionStateForTab(tabID string) TabCompactionState {
	_, ctrl := a.tabAndCtrlForUsage(tabID)
	probe, ok := ctrl.(compactionLiveProbe)
	if !ok {
		return TabCompactionState{}
	}
	return session.TabCompactionStateFrom(probe.CompactionLiveState())
}
