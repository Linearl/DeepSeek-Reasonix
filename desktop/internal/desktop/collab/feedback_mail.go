package collab

import (
	"reasonix/internal/agent"
	"reasonix/internal/config"
)

// NewFeedbackMailNotifier builds the agent-side notifier with the desktop's
// session factory (create_collab_session implementation) and the cached
// identity scan for the registry re-resolve path.
//
// tl2065 续段 A（scca）自 root feedback_mail.go 迁入（轻宿主注入形态）：
// workspaceRoot 与会话工厂改为显式注入——root 调用方传
// globalWorkspaceRoot() 与 a.createCollabSession 方法值；身份目录扫描
// 直用本包 ScanIdentityDirectoryCached（原 collab.ScanIdentityDirectoryCached
// 同源）。字段取值与解析语义逐字节未动。
func NewFeedbackMailNotifier(workspaceRoot string, createSession func(agent.CreateCollabSessionRequest) (agent.CreateCollabSessionResult, error)) agent.FeedbackMailConfig {
	return agent.FeedbackMailConfig{
		SessionDir:    config.SessionDir(),
		WorkspaceRoot: workspaceRoot,
		MailDir:       config.SessionCollabMailDir(),
		// Host-injected resolver: reuse the panel's 30s-cached identity scan
		// so each submission costs no directory rescan (task 600 pattern).
		ResolveSession: func(contactID string) (string, bool) {
			for _, id := range ScanIdentityDirectoryCached() {
				if id.ContactID == contactID {
					return id.SessionPath, true
				}
			}
			return "", false
		},
		CreateSession: createSession,
	}
}
