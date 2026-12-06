package main

import (
	"errors"
	"reasonix/internal/agent"
	"reasonix/internal/boot"
)



func setTabStartupError(tab *WorkspaceTab, err error) bool {
	if tab == nil {
		return false
	}
	tab.StartupErr = userFacingSessionLeaseError("", err).Error()
	tab.StartupErrLeaseHeld = errors.Is(err, agent.ErrSessionLeaseHeld)
	tab.ModelApplication.StartupRetry = errors.Is(err, errNoDesktopChatModel) || errors.Is(err, boot.ErrUnknownModel) || errors.Is(err, errModelSettingsSuperseded)
	return tab.StartupErrLeaseHeld
}

func clearTabStartupError(tab *WorkspaceTab) {
	if tab == nil {
		return
	}
	tab.StartupErr = ""
	tab.StartupErrLeaseHeld = false
	tab.ModelApplication.StartupRetry = false
}







type tabStartupState struct {
	err              string
	leaseHeld        bool
	ready            bool
	modelApplication tabModelApplicationState
}
