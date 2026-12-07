package collab

import (
	"testing"

	"reasonix/internal/agent"
)

// tl2065 续段 A（scca）域钉：NewFeedbackMailNotifier 自 root feedback_mail.go
// 迁入（轻宿主注入形态）。钉注入面：workspaceRoot 与会话工厂必须原样进
// agent.FeedbackMailConfig（root 侧端到端 = 意见箱双写/兜底链路，任务 1016），
// 参数顺序或字段丢失即红。
func TestNewFeedbackMailNotifierInjectsHostFace(t *testing.T) {
	createCalls := 0
	createSession := func(req agent.CreateCollabSessionRequest) (agent.CreateCollabSessionResult, error) {
		createCalls++
		return agent.CreateCollabSessionResult{}, nil
	}
	cfg := NewFeedbackMailNotifier("/ws/root", createSession)
	if cfg.WorkspaceRoot != "/ws/root" {
		t.Fatalf("WorkspaceRoot = %q, want injected /ws/root", cfg.WorkspaceRoot)
	}
	if cfg.CreateSession == nil {
		t.Fatal("CreateSession must carry the injected factory")
	}
	if _, err := cfg.CreateSession(agent.CreateCollabSessionRequest{}); err != nil {
		t.Fatalf("injected factory invoke: %v", err)
	}
	if createCalls != 1 {
		t.Fatalf("factory calls = %d, want 1 (method value must not be copied by value)", createCalls)
	}
	if cfg.ResolveSession == nil {
		t.Fatal("ResolveSession resolver must stay wired (30s cached identity scan)")
	}
	if path, ok := cfg.ResolveSession("no_such_contact"); ok || path != "" {
		t.Fatalf("ResolveSession unknown contact = (%q, %v), want empty miss", path, ok)
	}
}
