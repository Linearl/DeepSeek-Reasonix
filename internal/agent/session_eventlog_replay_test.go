package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

func eventLogTestSession(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "schema2.jsonl")
}

func dagMsg(role provider.Role, content, id string) provider.Message {
	return provider.Message{Role: role, Content: content, ID: id}
}

func dagMessageEntry(t *testing.T, head, parent, turn string, m provider.Message, at time.Time) sessionEventLogEntry {
	t.Helper()
	e, err := newSessionEventLogMessageEntry(head, parent, "", turn, m, at)
	if err != nil {
		t.Fatalf("message entry: %v", err)
	}
	return e
}

func dagAppend(t *testing.T, sessionPath string, entries ...sessionEventLogEntry) int64 {
	t.Helper()
	size, err := appendSessionEventLogEntries(sessionPath, entries, false)
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	return size
}

func dagReplay(t *testing.T, sessionPath string) *sessionEventLogState {
	t.Helper()
	st, err := replaySchema2EventLog(context.Background(), store.SessionEventLog(sessionPath), defaultSessionReplayLimits)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	return st
}

func dagContents(msgs []provider.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.Content)
	}
	return out
}

// dagHeadsByAge replays the log and lists its heads oldest-first — the order
// the retired ListSessionHeads entry point used to return. tl1227 读侧退役后
// 写语义测试经这条通道断言图状态，不经过产品读面。
func dagHeadsByAge(t *testing.T, path string) []SessionHead {
	t.Helper()
	st := dagReplay(t, path)
	heads := st.headList()
	slices.SortStableFunc(heads, func(a, b SessionHead) int {
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return heads
}

// eventLogLinearLog writes log header + system + user + assistant + user on main.
func eventLogLinearLog(t *testing.T, sessionPath string) (ids []string, base time.Time) {
	t.Helper()
	base = time.Date(2026, 1, 8, 10, 0, 0, 0, time.UTC)
	msgs := []provider.Message{
		dagMsg(provider.RoleSystem, "sys", "S0"),
		dagMsg(provider.RoleUser, "q1", "U1"),
		dagMsg(provider.RoleAssistant, "a1", "A1"),
		dagMsg(provider.RoleUser, "q2", "U2"),
	}
	entries := []sessionEventLogEntry{{Type: sessionEventLogTypeLog, Generation: 1, At: base}}
	parent := ""
	for i, m := range msgs {
		entries = append(entries, dagMessageEntry(t, SessionMainHead, parent, "t1", m, base.Add(time.Duration(i)*time.Second)))
		parent = m.ID
		ids = append(ids, m.ID)
	}
	dagAppend(t, sessionPath, entries...)
	return ids, base
}

func TestEventLogReplayLinearChainMaterializes(t *testing.T) {
	path := eventLogTestSession(t)
	ids, base := eventLogLinearLog(t, path)
	st := dagReplay(t, path)
	if st.damaged || st.generation != 1 || st.records != 5 {
		t.Fatalf("state damaged=%v generation=%d records=%d", st.damaged, st.generation, st.records)
	}
	if got := st.selectedHead(); got != SessionMainHead {
		t.Fatalf("selectedHead = %q", got)
	}
	msgs, times := st.materialize(SessionMainHead)
	if got := dagContents(msgs); strings.Join(got, ",") != "sys,q1,a1,q2" {
		t.Fatalf("materialized %v", got)
	}
	for i, m := range msgs {
		if m.ID != ids[i] {
			t.Fatalf("message %d id %q, want %q", i, m.ID, ids[i])
		}
		if !times[i].Equal(base.Add(time.Duration(i) * time.Second)) {
			t.Fatalf("message %d time %v", i, times[i])
		}
	}
	if st.heads[SessionMainHead].leaf != "U2" {
		t.Fatalf("main leaf = %q", st.heads[SessionMainHead].leaf)
	}
}

func TestEventLogForkRewindSelectRetireSemantics(t *testing.T) {
	path := eventLogTestSession(t)
	_, base := eventLogLinearLog(t, path)
	// Fork F from A1 and continue it; rewind main back to U1.
	dagAppend(t, path,
		sessionEventLogEntry{Type: sessionEventLogTypeFork, Head: SessionMainHead, NewHead: "F", From: "A1", Kind: HeadKindFork, Name: "alt", At: base.Add(10 * time.Second)},
		dagMessageEntry(t, "F", "A1", "t2", dagMsg(provider.RoleUser, "q2-alt", "U2b"), base.Add(11*time.Second)),
		sessionEventLogEntry{Type: sessionEventLogTypeRewind, Head: SessionMainHead, To: "U1", Cause: "test", At: base.Add(12 * time.Second)},
	)
	st := dagReplay(t, path)
	if got := eventLogChain(st, SessionMainHead); strings.Join(got, ",") != "sys,q1" {
		t.Fatalf("main after rewind %v", got)
	}
	if got := eventLogChain(st, "F"); strings.Join(got, ",") != "sys,q1,a1,q2-alt" {
		t.Fatalf("fork chain %v", got)
	}
	// Newest activity wins: the rewind marker on main is the latest entry.
	if got := st.selectedHead(); got != SessionMainHead {
		t.Fatalf("selectedHead = %q, want main (newest activity)", got)
	}
	dagAppend(t, path, sessionEventLogEntry{Type: sessionEventLogTypeSelect, Head: "F", At: base.Add(13 * time.Second)})
	if got := dagReplay(t, path).selectedHead(); got != "F" {
		t.Fatalf("selectedHead after select = %q", got)
	}
	dagAppend(t, path, sessionEventLogEntry{Type: sessionEventLogTypeRetire, Head: "F", At: base.Add(14 * time.Second)})
	st = dagReplay(t, path)
	if got := st.selectedHead(); got != SessionMainHead {
		t.Fatalf("selectedHead after retire = %q", got)
	}
	heads := dagHeadsByAge(t, path)
	if len(heads) != 2 || heads[0].ID != SessionMainHead || heads[1].ID != "F" {
		t.Fatalf("heads = %+v", heads)
	}
	if !heads[1].Retired || heads[1].Name != "alt" || heads[1].ForkFrom != "A1" || heads[1].ParentHead != SessionMainHead || heads[1].MessageCount != 4 {
		t.Fatalf("fork head record = %+v", heads[1])
	}
	if !heads[0].Selected || heads[0].MessageCount != 2 || heads[0].Kind != HeadKindMain {
		t.Fatalf("main head record = %+v", heads[0])
	}
}

func TestEventLogPatchSystemAndRedactOverlays(t *testing.T) {
	path := eventLogTestSession(t)
	_, base := eventLogLinearLog(t, path)
	sys, err := encodeSessionEventLogMessage(dagMsg(provider.RoleSystem, "sys-v2", ""))
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := encodeSessionEventLogMessage(dagMsg(provider.RoleAssistant, "[redacted]", ""))
	if err != nil {
		t.Fatal(err)
	}
	patched, err := encodeSessionEventLogMessage(provider.Message{Role: provider.RoleUser, Content: "q1", Edited: true, WorkDurationMs: 7})
	if err != nil {
		t.Fatal(err)
	}
	dagAppend(t, path,
		sessionEventLogEntry{Type: sessionEventLogTypePatch, Head: SessionMainHead, Target: "U1", Msgs: patched, At: base.Add(20 * time.Second)},
		sessionEventLogEntry{Type: sessionEventLogTypeSystem, Head: SessionMainHead, Msgs: sys, At: base.Add(21 * time.Second)},
		sessionEventLogEntry{Type: sessionEventLogTypeRedact, Head: SessionMainHead, Targets: map[string]json.RawMessage{"A1": replacement}, Reason: "secret", At: base.Add(22 * time.Second)},
	)
	st := dagReplay(t, path)
	msgs, _ := st.materialize(SessionMainHead)
	if msgs[0].Content != "sys-v2" || msgs[0].ID != "S0" {
		t.Fatalf("system override = %+v", msgs[0])
	}
	if !msgs[1].Edited || msgs[1].WorkDurationMs != 7 || msgs[1].Content != "q1" {
		t.Fatalf("patched message = %+v", msgs[1])
	}
	if msgs[2].Content != "[redacted]" || msgs[2].ID != "A1" {
		t.Fatalf("redacted message = %+v", msgs[2])
	}
	// The head's leaf and the chain are unaffected by overlays.
	if st.heads[SessionMainHead].leaf != "U2" || len(msgs) != 4 {
		t.Fatalf("leaf %q len %d", st.heads[SessionMainHead].leaf, len(msgs))
	}
}

func TestEventLogTornTailStopsAtLastGoodEntryAndRepairsWhenQuiet(t *testing.T) {
	path := eventLogTestSession(t)
	eventLogLinearLog(t, path)
	logPath := store.SessionEventLog(path)
	good, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"schema_version":2,"type":"message","id":"X","head":"main","msgs":[{"role":"user","con`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	st := dagReplay(t, path)
	if !st.damaged || st.lastGoodEnd != good.Size()-1 || st.records != 5 {
		t.Fatalf("damaged=%v lastGoodEnd=%d good=%d records=%d", st.damaged, st.lastGoodEnd, good.Size(), st.records)
	}
	if got := eventLogChain(st, SessionMainHead); strings.Join(got, ",") != "sys,q1,a1,q2" {
		t.Fatalf("prefix %v", got)
	}
	// A young tail may still be another writer's in-progress append.
	info, _ := os.Stat(logPath)
	if repaired, err := repairSchema2EventLogTail(path, st, info.ModTime()); err != nil || repaired {
		t.Fatalf("young tail repaired=%v err=%v", repaired, err)
	}
	repaired, err := repairSchema2EventLogTail(path, st, info.ModTime().Add(sessionEventLogTailRepairMinAge+time.Second))
	if err != nil || !repaired {
		t.Fatalf("quiet tail repaired=%v err=%v", repaired, err)
	}
	if _, err := os.Stat(store.SessionEventLogDamaged(path)); err != nil {
		t.Fatalf("damaged sidecar: %v", err)
	}
	after := dagReplay(t, path)
	if after.damaged || after.records != 5 {
		t.Fatalf("after repair damaged=%v records=%d", after.damaged, after.records)
	}
	b, _ := os.ReadFile(logPath)
	if !strings.HasSuffix(string(b), "\n") || strings.Contains(string(b), `"id":"X"`) {
		t.Fatalf("repaired log tail: %q", string(b[len(b)-40:]))
	}
}

func TestEventLogDanglingParentBecomesOrphanRoot(t *testing.T) {
	path := eventLogTestSession(t)
	base := time.Date(2026, 9, 8, 10, 0, 0, 0, time.UTC)
	dagAppend(t, path,
		sessionEventLogEntry{Type: sessionEventLogTypeLog, Generation: 3, RotatedFrom: 2, At: base},
		dagMessageEntry(t, SessionMainHead, "GONE", "", dagMsg(provider.RoleUser, "orphan", "O1"), base),
		dagMessageEntry(t, SessionMainHead, "O1", "", dagMsg(provider.RoleAssistant, "child", "O2"), base.Add(time.Second)),
	)
	st := dagReplay(t, path)
	if st.damaged || len(st.orphans) != 1 || st.orphans[0] != "O1" {
		t.Fatalf("damaged=%v orphans=%v", st.damaged, st.orphans)
	}
	if got := eventLogChain(st, SessionMainHead); strings.Join(got, ",") != "orphan,child" {
		t.Fatalf("chain %v", got)
	}
}

func TestEventLogUnknownTypeAndFutureSchemaAreHardErrors(t *testing.T) {
	path := eventLogTestSession(t)
	dagAppend(t, path, sessionEventLogEntry{Type: sessionEventLogTypeLog, Generation: 1})
	logPath := store.SessionEventLog(path)
	appendRaw := func(line string) {
		t.Helper()
		f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	appendRaw(`{"schema_version":2,"type":"teleport","head":"main","at":"2026-09-08T10:00:00Z"}`)
	if _, err := replaySchema2EventLog(context.Background(), logPath, defaultSessionReplayLimits); err == nil || !strings.Contains(err.Error(), `unsupported entry type "teleport"`) {
		t.Fatalf("unknown type err = %v", err)
	}
	if _, err := LoadSession(path); err == nil {
		t.Fatal("LoadSession must refuse a log with an unknown entry type")
	}
	if err := os.WriteFile(logPath, []byte(`{"schema_version":3,"type":"log","at":"2026-09-08T10:00:00Z"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	probe, err := probeSessionEventLog(path)
	if err != nil || !probe.futureSchema || probe.schema2 || probe.native {
		t.Fatalf("schema 3 probe = %+v err=%v", probe, err)
	}
	if _, err := LoadSession(path); err == nil || !strings.Contains(err.Error(), "schema 3") {
		t.Fatalf("schema 3 load err = %v", err)
	}
}

func TestEventLogReplayHonorsRecordBudget(t *testing.T) {
	path := eventLogTestSession(t)
	eventLogLinearLog(t, path)
	limits := defaultSessionReplayLimits
	limits.maxRecords = 3
	_, err := replaySchema2EventLog(context.Background(), store.SessionEventLog(path), limits)
	if !errors.Is(err, ErrSessionReplayLimitExceeded) {
		t.Fatalf("err = %v, want replay limit", err)
	}
}

// TestLoadSessionArchivesSchema2LogWithoutReading pins the tl1227 retirement
// semantics: a schema-2 log still on disk (v2 escape-hatch output, or a
// session the migration window missed) is sealed, not read — LoadSession no
// longer replays the graph, falls through to the .jsonl checkpoint, and with
// no checkpoint present reports the missing file. The sealed bytes stay
// untouched on disk for the migration tool and any future reader.
func TestLoadSessionArchivesSchema2LogWithoutReading(t *testing.T) {
	path := eventLogTestSession(t)
	_, base := eventLogLinearLog(t, path)
	dagAppend(t, path,
		sessionEventLogEntry{Type: sessionEventLogTypeFork, Head: SessionMainHead, NewHead: "F", From: "A1", Kind: HeadKindConcurrent, At: base.Add(30 * time.Second)},
		dagMessageEntry(t, "F", "A1", "", dagMsg(provider.RoleUser, "from-other-writer", "U9"), base.Add(31*time.Second)),
	)
	probe, err := probeSessionEventLog(path)
	if err != nil || !probe.schema2 || probe.native || probe.futureSchema {
		t.Fatalf("probe = %+v err=%v", probe, err)
	}
	logBefore, err := os.ReadFile(store.SessionEventLog(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSession(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sealed log must not be read back as a session, err = %v", err)
	}
	if _, err := LoadSessionUserMessages(path); err == nil {
		t.Fatal("user-message listing must not read the sealed schema-2 log")
	}
	logAfter, err := os.ReadFile(store.SessionEventLog(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(logBefore) != string(logAfter) {
		t.Fatal("sealed log bytes must stay untouched")
	}
}

func TestSchemaOneReaderRefusesSchema2LogWithoutTruncating(t *testing.T) {
	path := eventLogTestSession(t)
	eventLogLinearLog(t, path)
	logPath := store.SessionEventLog(path)
	before, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := replaySessionEventLog(logPath); err == nil || !strings.Contains(err.Error(), "unsupported schema version 2") {
		t.Fatalf("schema-1 replay err = %v", err)
	}
	if err := repairSessionEventLogTail(path); err == nil {
		t.Fatal("schema-1 tail repair must fail closed on a schema-2 log")
	}
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("schema-1 tail repair modified a schema-2 log")
	}
}

func eventLogChain(st *sessionEventLogState, head string) []string {
	msgs, _ := st.materialize(head)
	return dagContents(msgs)
}

// useSchemaOneLog pins a test to the schema-1 writer: it exercises mechanics
// (replace records, revision CAS, recovery copies) that only that path has.
func useSchemaOneLog(t *testing.T) {
	t.Helper()
	t.Setenv(SessionLogSchemaEnv, "v1")
}

func schemaOneTempDir(t *testing.T) string {
	t.Helper()
	useSchemaOneLog(t)
	return t.TempDir()
}

func schemaOneSessionPath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(schemaOneTempDir(t), name)
}
