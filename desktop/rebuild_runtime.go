package main

import (
	"reasonix/internal/boot"
	"reasonix/internal/control"
)

func rebuildTabRuntime(a *App, tab *WorkspaceTab, old *control.Controller, opts boot.Options) (*boot.BuildResult, error) {
	var res *boot.BuildResult
	var err error
	previous := a.tabBuildResultForController(tab, old)
	if previous != nil {
		res, err = boot.RebuildFrom(a.bootContext(), previous, opts)
	} else {
		res, err = boot.Rebuild(a.bootContext(), old, opts)
	}
	if err != nil {
		return nil, err
	}
	a.setTabLastBuildResult(tab, res)
	return res, nil
}





// RuntimeDoctorReport is the desktop/Wails view of extension runtime diagnostics.
type RuntimeDoctorReport struct {
	Text                  string `json:"text"`
	PublishedGen          uint64 `json:"publishedGeneration"`
	AllowResume           bool   `json:"allowResume"`
	CleanRollback         bool   `json:"cleanRollback"`
	HasIrreversible       bool   `json:"hasIrreversible"`
	NoOpRebuilds          uint64 `json:"noOpRebuilds"`
	FullRebuilds          uint64 `json:"fullRebuilds"`
	SubgraphRebuilds      uint64 `json:"subgraphRebuilds"`
	StaleDrops            uint64 `json:"staleDrops"`
	AdmissionRejected     uint64 `json:"admissionRejected"`
	RuntimeOwnerFallbacks uint64 `json:"runtimeOwnerFallbacks"`
}


