package main


type DesktopShellStatusView struct {
	TrayState                string `json:"trayState"`
	BackgroundCloseAvailable bool   `json:"backgroundCloseAvailable"`
	Reason                   string `json:"reason,omitempty"`
}




