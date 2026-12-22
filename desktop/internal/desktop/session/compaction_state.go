package session

// 迁移自根（tl2011 波2 S3b 轻簇：compaction 读口映射域；分层归属=域服务——
// tab 控制器提取（tabAndCtrlForUsage+probe 断言）留 main 壳，映射体随包）。tl1657 注释随符号走。

import (
	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl1657: pending-card reconciliation for a compaction that started before the
// frontend could hear about it. The 20261117 09:40 incident: a resume-triggered
// pressure compaction opened its pass at 09:40:28, but the relaunching webview
// had not attached its event subscription yet — CompactionStarted never built a
// card, every CompactionProgress then landed on "no pending card (dropped)", and
// the user watched a minutes-long compaction with zero tokens/tps readout.
// Wails events have no replay, so the frontend reconciles by polling: the tab
// refresh batch calls CompactionStateForTab and synthesizes the pending card
// when Running is true. A pass that already sealed reports Running=false and
// builds nothing — terminal history is not a live card (and its Done/failed
// outcome, if also missed, stays in the transcript/log, not on the wire).

// TabCompactionState mirrors agent.CompactionLiveState in wire shape: the
// same readout the CompactionProgress events carry (tokens = summarizer
// output estimate, fold N/M = chunked-pass progress).
type TabCompactionState struct {
	Running      bool   `json:"running"`
	Trigger      string `json:"trigger"`
	Pass         int    `json:"pass"`
	Tokens       int    `json:"tokens"`
	TokensPerSec int    `json:"tokensPerSec"`
	Done         int    `json:"done"`
	Total        int    `json:"total"`
	// tl2126 (Q2): per-fragment states ride the reconcile snapshot too, so a
	// tab that missed the pass's opening rebuilds its 段进度悬浮卡 from the
	// same live readout the pending card's CompactionProgress events carry.
	// nil = single-summary pass.
	Segments []event.CompactionSegment `json:"segments,omitempty"`
	// tl2370: stage + request accounting ride the reconcile snapshot too —
	// a tab switching back restores the same rows the live stream carried.
	Stage string                    `json:"stage,omitempty"`
	Stats *event.CompactionRunStats `json:"stats,omitempty"`
}

// compactionLiveProbe is the narrow surface the real Controller exposes
// (internal/agent CompactionLiveState); a fake or an older controller without
// the capability simply reports "nothing running" — the pre-tl1657 shape.
type compactionLiveProbe interface {
	CompactionLiveState() agent.CompactionLiveState
}

// TabCompactionStateFrom maps one live compaction state to the wire shape.
func TabCompactionStateFrom(st agent.CompactionLiveState) TabCompactionState {
	var stats *event.CompactionRunStats
	if st.Stats != (event.CompactionRunStats{}) {
		s := st.Stats
		stats = &s
	}
	return TabCompactionState{
		Running:      st.Running,
		Trigger:      st.Trigger,
		Pass:         st.Pass,
		Tokens:       st.Tokens,
		TokensPerSec: st.TokensPerSec,
		Done:         st.Done,
		Total:        st.Total,
		Segments:     st.Segments,
		Stage:        st.Stage,
		Stats:        stats,
	}
}
