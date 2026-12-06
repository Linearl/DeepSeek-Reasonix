package main

import (
	"errors"
	"fmt"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// AIRenameSession generates a title from an open topic's own conversation and
// applies it as an explicit title on that physical session. Binding generation
// and persistence to the same controller/path prevents a tab switch from
// routing a delayed provider response into the newly active conversation.
func (a *App) AIRenameSession(topicID string) (string, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return "", fmt.Errorf("empty topic id")
	}
	ctrl := a.controllerForTopic(topicID)
	if ctrl == nil {
		return "", fmt.Errorf("session is not open; open it before using AI rename")
	}
	sessionDir := ctrl.SessionDir()
	sessionPath := strings.TrimSpace(ctrl.SessionPath())
	if sessionPath == "" {
		if scope, workspaceRoot, ok := a.findTopicLocation(topicID); ok {
			sessionPath = a.catalogSessionPathForTopic(scope, workspaceRoot, topicID)
		}
	}
	validated, _, err := validateSessionPath(sessionDir, sessionPath)
	if err != nil {
		return "", fmt.Errorf("AI rename session: %w", err)
	}
	expectedTitle := ""
	if meta, ok, loadErr := agent.LoadBranchMeta(validated); loadErr != nil {
		return "", fmt.Errorf("AI rename session: read current title: %w", loadErr)
	} else if ok {
		expectedTitle = meta.CustomTitle
	}
	users := topicTitleUserTurnsFromSession(validated)
	if len(users) == 0 {
		return "", fmt.Errorf("session has no user messages to analyze")
	}
	title, err := ctrl.GenerateSessionTitle(a.bootContext(), sessionTitleTranscript(users))
	if err != nil {
		return "", err
	}
	if !a.topicControllerOwnsSession(topicID, ctrl, validated) {
		return "", fmt.Errorf("session changed while AI rename was running; try again")
	}
	if err := a.renameSessionInDirIfTitleUnchanged(sessionDir, validated, expectedTitle, title); err != nil {
		if errors.Is(err, agent.ErrSessionTitleChanged) {
			return "", fmt.Errorf("session title changed while AI rename was running; try again")
		}
		return "", err
	}
	return title, nil
}

func (a *App) controllerForTopic(topicID string) *control.Controller {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var found *control.Controller
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || strings.TrimSpace(tab.TopicID) != topicID || tab.Ctrl == nil {
			continue
		}
		if ctrl, ok := tab.Ctrl.(*control.Controller); ok {
			if tab.ID == a.activeTabID {
				return ctrl
			}
			if found != nil && found != ctrl {
				return nil
			}
			found = ctrl
		}
	}
	return found
}

func (a *App) topicControllerOwnsSession(topicID string, ctrl *control.Controller, sessionPath string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab.TopicID != topicID || tab.Ctrl != ctrl {
			continue
		}
		return sessionRuntimeKey(tabCurrentSessionPath(tab)) == sessionRuntimeKey(sessionPath)
	}
	return false
}

// RunSelectionSideQuery (task 369) answers a selection quick-action
// (translate/explain) for the ACTIVE tab's session with a one-shot no-turn
// no-tools request. The result goes back to the floating card — never into
// the conversation. uiLanguageEmpty means "resolve from config".
func (a *App) RunSelectionSideQuery(action, text, contextText string) (string, error) {
	action = strings.TrimSpace(action)
	if action != "translate" && action != "explain" {
		return "", fmt.Errorf("unknown quick action %q (want translate or explain)", action)
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("empty selection")
	}
	ctrl := a.controllerForActiveSession()
	if ctrl == nil {
		return "", fmt.Errorf("no active session runtime — open the session before using quick actions")
	}
	return ctrl.SideQuery(a.bootContext(), control.SideQueryKind(action), text, contextText)
}

// controllerForActiveSession returns the active tab's controller (task 369).
func (a *App) controllerForActiveSession() *control.Controller {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[a.activeTabID]
	if tab == nil || tab.Ctrl == nil {
		return nil
	}
	if ctrl, ok := tab.Ctrl.(*control.Controller); ok {
		return ctrl
	}
	return nil
}
