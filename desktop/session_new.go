package main

import (

	"reasonix/internal/control"
)





func clearBlankSessionPinnedContext(tab *WorkspaceTab, ctrl control.SessionAPI) error {
	oldFiles := tab.GetPinnedFiles()
	path := ctrl.SessionPath()
	if path != "" {
		if err := savePinnedContextState(path, []string{}); err != nil {
			return err
		}
	}
	if len(oldFiles) > 0 {
		tab.SetPinnedFiles(nil)
	}
	return nil
}

func installClearedTabRuntime(tab *WorkspaceTab, ctrl *control.Controller, sink *tabEventSink, path string) {
	tab.Ctrl = ctrl
	tab.Sink = sink
	tab.SessionPath = path
	tab.Label = ctrl.Label()
	tab.Ready = true
	tab.SetPinnedFiles(nil)
}
