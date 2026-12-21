package history

import (
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

func TestSteerRowsCarrySourceMessageIdentity(t *testing.T) {
	const id = "01JZR4STEERAAAAAAAAAAAAAAAAAAAA"
	m := provider.Message{
		Role: provider.RoleUser, Origin: provider.MessageOriginUser,
		Content: agent.MidTurnSteerPrefix + "\n补一张时序图",
		ID:      id, CreatedAt: 1794751003946,
	}
	rows, handled := SteerRows(m, false)
	if !handled {
		t.Fatal("steer message not routed through SteerRows")
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Role != "notice" {
		t.Fatalf("steer row role = %q, want notice", row.Role)
	}
	if row.MessageID != id {
		t.Fatalf("steer row MessageID = %q, want source message id %q (identity passthrough missing)", row.MessageID, id)
	}
	if row.Code != "steer" {
		t.Fatalf("steer row Code = %q, want explicit steer type marker \"steer\"", row.Code)
	}
	if row.Content == "" {
		t.Fatal("steer row lost its ↪ body")
	}
}

func TestLegacySteerRowsOmitIdentity(t *testing.T) {
	m := provider.Message{
		Role:    provider.RoleUser,
		Origin:  provider.MessageOriginUser,
		Content: agent.MidTurnSteerPrefix + "\nlegacy steer",
	}
	rows, handled := SteerRows(m, false)
	if !handled || len(rows) != 1 {
		t.Fatalf("legacy steer rows = (%v,%d)", handled, len(rows))
	}
	if rows[0].MessageID != "" || rows[0].Code != "steer" {
		t.Fatalf("legacy steer row identity = (%q,%q), want empty id + steer code", rows[0].MessageID, rows[0].Code)
	}
}

func TestHostGuidanceRowsCarryNoSteerIdentity(t *testing.T) {
	m := provider.Message{
		Role:    provider.RoleUser,
		Origin:  provider.MessageOriginHost,
		Content: "readiness catch-up: resuming the interrupted read",
		ID:      "01JZR4HOSTGUIDAAAAAAAAAAAAAAAAAA",
	}
	rows, handled := HostGuidanceRows(m)
	if !handled || len(rows) == 0 {
		t.Fatalf("host guidance rows = (%v,%d)", handled, len(rows))
	}
	if rows[0].MessageID != "" {
		t.Fatalf("host guidance row carries MessageID %q — must stay outside the steer identity class", rows[0].MessageID)
	}
}
