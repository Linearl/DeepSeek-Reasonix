package agent

import (
	"testing"

	"reasonix/internal/sessioncollab"
)

func TestTL2532GetSessionInfoIncludesLiveSessionMetadata(t *testing.T) {
	tool := getSessionInfoTool{cfg: SessionCollabConfig{
		SessionInfo: func(string) (string, string, bool) { return "provider/model", "provider", true },
		SessionMetadata: func(contactID string) (string, string, bool) {
			if contactID != "contact-1" {
				t.Fatalf("metadata probe contact = %q, want contact-1", contactID)
			}
			return "high", "auto", true
		},
	}}
	info := tool.sessionInfo(sessioncollab.Identity{
		ContactID:   "contact-1",
		SessionPath: t.TempDir() + "/session.jsonl",
	})
	for key, want := range map[string]string{
		"effort":       "high",
		"approvalMode": "auto",
		"modelRef":     "provider/model",
	} {
		if got, ok := info[key].(string); !ok || got != want {
			t.Errorf("session.%s = %#v, want %q", key, info[key], want)
		}
	}
}

func TestTL2532GetSessionInfoOmitsUnavailableLiveSessionMetadata(t *testing.T) {
	tool := getSessionInfoTool{cfg: SessionCollabConfig{
		SessionMetadata: func(string) (string, string, bool) { return "", "", false },
	}}
	info := tool.sessionInfo(sessioncollab.Identity{ContactID: "detached", SessionPath: t.TempDir() + "/session.jsonl"})
	if _, ok := info["effort"]; ok {
		t.Fatalf("unavailable effort must be omitted, got %#v", info["effort"])
	}
	if _, ok := info["approvalMode"]; ok {
		t.Fatalf("unavailable approval mode must be omitted, got %#v", info["approvalMode"])
	}
}
