package acp

import (
	"context"
	"strings"
)

// Resolution precedes sess.begin. Only the admitted turn commits a load.
func (s *service) resolveSlashPrompt(ctx context.Context, sess *acpSession, text string) (string, func()) {
	line := strings.TrimSpace(text)
	if sess == nil || !strings.HasPrefix(line, "/") {
		return text, nil
	}
	ctrl := sess.currentCtrl()
	if ctrl == nil {
		return text, nil
	}
	if sent, ok := ctrl.CustomCommand(line); ok {
		return sent, nil
	}
	if loader, ok := ctrl.(interface {
		PrepareSlashSkill(string) (string, func(), bool)
	}); ok {
		if sent, loaded, found := loader.PrepareSlashSkill(line); found {
			return sent, loaded
		}
	} else if sent, ok := ctrl.RunSkill(line); ok {
		return sent, nil
	}
	if sent, ok, err := ctrl.MCPPrompt(ctx, line); err == nil && ok {
		return sent, nil
	}
	if sent, ok := invokeExtensionAction(ctx, ctrl, line); ok {
		return sent, nil
	}
	return text, nil
}
