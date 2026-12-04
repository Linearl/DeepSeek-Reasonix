package agent

import (
	"context"
	"os"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// store_EventsLog keeps the test table readable.
func store_EventsLog(sessionPath string) string { return store.SessionEventLog(sessionPath) }

// dagForkedLog writes a linear main chain plus one fork head carrying its own
// message, so the migration has a real schema-2 log to flatten (the fork chain must
// leave the flat log while the selected chain survives entry by entry).
func dagForkedLog(t *testing.T, sessionPath string) []provider.Message {
	t.Helper()
	ids, base := eventLogLinearLog(t, sessionPath)
	at := base.Add(time.Duration(len(ids)) * time.Second)
	dagAppend(t, sessionPath,
		sessionEventLogEntry{Type: sessionEventLogTypeFork, Head: SessionMainHead, NewHead: "wip", Kind: HeadKindFork, At: at},
		dagMessageEntry(t, "wip", ids[len(ids)-1], "t2", dagMsg(provider.RoleUser, "fork q", "F1"), at.Add(time.Second)),
	)
	st := dagReplay(t, sessionPath)
	msgs, _ := st.materialize(st.selectedHead())
	return msgs
}

func TestMigrateSessionEventLogApplyIsLossless(t *testing.T) {
	path := eventLogTestSession(t)
	before := dagForkedLog(t, path)
	if len(before) == 0 {
		t.Fatal("empty materialized chain")
	}
	report, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationApply)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if report.Status != SessionEventLogMigrated {
		t.Fatalf("status = %q detail=%q", report.Status, report.Detail)
	}
	if !report.RolesMatch || !report.DigestMatch || !report.ReplayedOK {
		t.Fatalf("verify flags roles=%t digest=%t replayed=%t", report.RolesMatch, report.DigestMatch, report.ReplayedOK)
	}
	if report.MessageCount != len(before) {
		t.Fatalf("message count %d, want %d", report.MessageCount, len(before))
	}
	// The probe now classifies the log as native schema-1; the flat load
	// returns exactly the selected chain.
	probe, err := probeSessionEventLog(path)
	if err != nil || !probe.native || probe.schema2 {
		t.Fatalf("post probe native=%v schema2=%v err=%v", probe.native, probe.schema2, err)
	}
	hasher := newSessionTranscriptHasher()
	res, err := loadSessionTranscript(context.Background(), path, defaultSessionReplayLimits, hasher)
	if err != nil {
		t.Fatalf("flat load: %v", err)
	}
	if len(res.msgs) != len(before) {
		t.Fatalf("flat load %d messages, want %d", len(res.msgs), len(before))
	}
	for i := range before {
		if res.msgs[i].Role != before[i].Role || res.msgs[i].Content != before[i].Content || res.msgs[i].ID != before[i].ID {
			t.Fatalf("message %d drifted: %+v != %+v", i, res.msgs[i], before[i])
		}
	}
	if res.schema2 {
		t.Fatal("flat load still reports schema-2")
	}
	// The original schema-2 bytes survive in the backup sidecar.
	if _, err := os.Stat(report.BackupPath); err != nil {
		t.Fatalf("backup sidecar: %v", err)
	}
}

func TestMigrateSessionEventLogCheckLeavesDiskUntouched(t *testing.T) {
	path := eventLogTestSession(t)
	dagForkedLog(t, path)
	before, err := os.ReadFile(store_EventsLog(path))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	report, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationCheck)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if report.Status != SessionEventLogChecked || report.MessageCount == 0 {
		t.Fatalf("status=%q messages=%d", report.Status, report.MessageCount)
	}
	after, err := os.ReadFile(store_EventsLog(path))
	if err != nil {
		t.Fatalf("re-read log: %v", err)
	}
	if string(before) != string(after) {
		t.Fatal("check mode modified the log bytes")
	}
	if _, err := os.Stat(report.LogPath + SessionEventLogMigrationBackupSuffix); !os.IsNotExist(err) {
		t.Fatal("check mode wrote a backup sidecar")
	}
	// Check is idempotent: a second run reads the same schema-2 log and reports again.
	report2, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationCheck)
	if err != nil || report2.Status != SessionEventLogChecked {
		t.Fatalf("second check status=%q err=%v", report2.Status, err)
	}
}

func TestMigrateSessionEventLogSkipsNonSchema2(t *testing.T) {
	path := eventLogTestSession(t)
	report, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationApply)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if report.Status != SessionEventLogSkipNotSchema2 {
		t.Fatalf("status = %q, want %q", report.Status, SessionEventLogSkipNotSchema2)
	}
}

func TestMigrateSessionEventLogSkipsDamaged(t *testing.T) {
	path := eventLogTestSession(t)
	dagForkedLog(t, path)
	f, err := os.OpenFile(store_EventsLog(path), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// A torn trailing entry: the replay marks damaged, migration must refuse.
	if _, err := f.WriteString(`{"schema_version":2,"type":"message"`); err != nil {
		t.Fatalf("write: %v", err)
	}
	f.Close()
	report, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationApply)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if report.Status != SessionEventLogSkipDamaged || !report.DamagedSource {
		t.Fatalf("status=%q damaged=%v", report.Status, report.DamagedSource)
	}
	probe, err := probeSessionEventLog(path)
	if err != nil || !probe.schema2 {
		t.Fatalf("damaged log must stay schema-2: schema2=%v err=%v", probe.schema2, err)
	}
}

func TestMigrateSessionEventLogSecondRunIsNoOp(t *testing.T) {
	path := eventLogTestSession(t)
	dagForkedLog(t, path)
	if _, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationApply); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	first, err := os.ReadFile(store_EventsLog(path))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	report, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationApply)
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if report.Status != SessionEventLogSkipNotSchema2 {
		t.Fatalf("second apply status = %q, want %q", report.Status, SessionEventLogSkipNotSchema2)
	}
	second, err := os.ReadFile(store_EventsLog(path))
	if err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if string(first) != string(second) {
		t.Fatal("second apply rewrote the flat log")
	}
}
