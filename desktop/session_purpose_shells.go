package main

// session_purpose_shells.go — 任务 938 绑定壳（tl2011 波2 S3b：实现迁包，签名保形）。
import "reasonix/desktop/internal/desktop/session"

// GetSessionPurpose answers the sidebar hover and the edit dialog's initial
// value: the sidecar-registered duty for ONE session path.
func (a *App) GetSessionPurpose(sessionPath string) (string, error) {
	return session.GetSessionPurpose(sessionPath)
}

// SetSessionPurpose is the desktop half of the sidebar「编辑职责」dialog.
func (a *App) SetSessionPurpose(sessionPath, purpose string) error {
	return session.SetSessionPurpose(sessionPath, purpose)
}
