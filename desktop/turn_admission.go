package main

import (

	"reasonix/internal/control"
)

type imageCapabilitySnapshot interface{ ImageCapabilityChanged() bool }



// tabTurnAdmission owns both locks acquired while a foreground turn starts.
type tabTurnAdmission struct {
	app      *App
	tab      *WorkspaceTab
	released bool
}

type turnFinishingWaiter interface {
	TurnFinishingDone() (<-chan struct{}, bool)
}

func (admission *tabTurnAdmission) finish(ctrl control.SessionAPI) bool {
	if admission == nil || admission.released {
		return false
	}
	admission.released = true
	tab := admission.tab
	if tab != nil {
		// Defers preserve lock release if RuntimeStatus panics.
		defer admission.app.runtimeAdmissionMu.RUnlock()
		defer tab.TurnStartMu.Unlock()
	}
	started := ctrl != nil && ctrl.RuntimeStatus().Running
	if !started && tab != nil && tab.Sink != nil {
		tab.Sink.CancelTurnStart()
	}
	return started
}

func (admission *tabTurnAdmission) abort() {
	admission.finish(nil)
}






