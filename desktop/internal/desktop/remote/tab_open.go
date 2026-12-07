package desktopremote

// tab_open.go — tl2070 波1：开 tab 选项/问答 wire 类型（①a 漂移，main 留
// 别名）+ 会话转移错误分类自 main（remote_projects.go / remote_tab.go）迁入。

import (
	"strings"
	"time"
)

// TabStreamOpenStability is the settle window a new SSE stream must stay open
// before the attach is treated as stable.
const TabStreamOpenStability = 50 * time.Millisecond

// TabReattachAttempts bounds the reattach retry chain.
const TabReattachAttempts = 3

// RemoteTabOpenOptions mirrors the frontend opts bag: NewSession lands the
// tab in a fresh serve session; SessionName resumes a listed one.
// tl2070 波1 ①a：随域迁移（原 main remote_projects.go）。
type RemoteTabOpenOptions struct {
	NewSession   bool   `json:"newSession,omitempty"`
	SessionName  string `json:"sessionName,omitempty"`
	SessionPath  string `json:"sessionPath,omitempty"`
	SessionTitle string `json:"sessionTitle,omitempty"`
}

// RemoteAskAnswer is one answer payload of the bound AnswerRemoteTab call.
// tl2070 波1 ①a：随域迁移（原 main remote_tab.go）。
type RemoteAskAnswer struct {
	QuestionID string   `json:"QuestionID"`
	Selected   []string `json:"Selected"`
}

func RemoteSessionTransitionBusy(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "while a turn is running") ||
		strings.Contains(message, "while another session change is in progress") ||
		strings.Contains(message, "session is finishing background teardown")
}

func RemoteSessionTakenOver(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "taken over by a local Reasonix") {
		return true
	}
	return strings.Contains(msg, "in use by another Reasonix process")
}

// ReconcileTabStripOrder（原 main remote_tab_registry.go）merges the preferred
// persisted order with every currently live local and remote tab id.
func ReconcileTabStripOrder(preferred, localIDs, remoteIDs []string) []string {
	valid := make(map[string]bool, len(localIDs)+len(remoteIDs))
	for _, id := range localIDs {
		valid[id] = true
	}
	for _, id := range remoteIDs {
		valid[id] = true
	}
	seen := make(map[string]bool, len(valid))
	out := make([]string, 0, len(valid))
	appendID := func(id string) {
		if valid[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range preferred {
		appendID(id)
	}
	for _, id := range localIDs {
		appendID(id)
	}
	for _, id := range remoteIDs {
		appendID(id)
	}
	return out
}
