package serve

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

func TestHistoryCarriesOriginalTimestampTL2478(t *testing.T) {
	got := historyMessages([]provider.Message{
		{Role: provider.RoleUser, Content: "同文", CreatedAt: 1723456789012},
		{Role: provider.RoleAssistant, Content: "同文", CreatedAt: 1733456789012},
		{Role: provider.RoleAssistant, Content: "旧消息"},
	})
	if len(got) != 3 || got[0].CreatedAt != 1723456789012 || got[1].CreatedAt != 1733456789012 {
		t.Fatalf("lost timestamp: %#v", got)
	}
	for i, m := range got {
		b, err := json.Marshal(m)
		if err != nil || strings.Contains(string(b), `"createdAt":`) != (i != 2) {
			t.Fatalf("incorrect createdAt for %d: %s %v", i, b, err)
		}
	}
}
