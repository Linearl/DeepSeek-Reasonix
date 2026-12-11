package heartbeat

// tl2172: task priority "P0".."P3" — schema v4→5 migration pair (old JSON
// without priority reads clean; invalid values are refused or sanitized),
// plus the two-face sync assertion: the agent tool's upsert and the panel's
// full-table save share one field contract on the engine.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"reasonix/internal/tool/builtin"
)

// heartbeatV4ConfigNoPriority mirrors every pre-tl2172 on-disk config:
// schemaVersion 4, tasks without any priority field.
const heartbeatV4ConfigNoPriority = `{"schemaVersion": 4, "revision": 7, "tasks": [
  {"id": "legacy", "title": "legacy", "prompt": "p", "interval": "5m", "enabled": true, "createdAt": 1700000000000},
  {"id": "handset", "title": "handset", "prompt": "p", "interval": "5m", "enabled": true, "createdAt": 1700000000000, "priority": "P0"}
]}`

// TestHeartbeatPriorityV4ConfigReadsClean is the migration half of the
// 破坏即红 pair: a v4 config (no priority anywhere) must read clean on a v5
// binary — empty priority means "unset → panel shows no badge, filter/sort
// treat it as P2" — and a hand-set P0 must survive the read untouched.
func TestHeartbeatPriorityV4ConfigReadsClean(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := NewEngine(nil)
	writeHeartbeatConfigFile(t, engine, heartbeatV4ConfigNoPriority)

	snapshot, err := engine.ReadConfigSnapshot()
	if err != nil {
		t.Fatalf("v4 config must read clean on a v5 binary: %v", err)
	}
	if len(snapshot.sanitizeNotes) != 0 {
		t.Fatalf("clean v4 read must not produce sanitize notes: %v", snapshot.sanitizeNotes)
	}
	if len(snapshot.Cfg.Tasks) != 2 {
		t.Fatalf("tasks=%d, want 2", len(snapshot.Cfg.Tasks))
	}
	legacy := snapshot.Cfg.Tasks[0]
	if legacy.Priority != "" {
		t.Fatalf("task without priority field read priority=%q, want empty (read side resolves it to P2)", legacy.Priority)
	}
	if got := snapshot.Cfg.Tasks[1].Priority; got != "P0" {
		t.Fatalf("hand-set priority read back %q, want P0", got)
	}
}

// TestHeartbeatPriorityPersistsAsSchemaV5 covers验收 2 的「重启后仍在」与
// schemaVersion 4→5: a saved task's priority round-trips through the file,
// and the file is stamped schemaVersion 5 so an older binary refuses to
// full-table-save over it (forward protection, v3/v4 precedent).
func TestHeartbeatPriorityPersistsAsSchemaV5(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := NewEngine(nil)
	if err := engine.SaveTasks([]HeartbeatTask{
		{ID: "p1", Title: "p1", Prompt: "p", Interval: "5m", Enabled: true, Priority: "P1"},
	}); err != nil {
		t.Fatal(err)
	}
	var onDisk struct {
		SchemaVersion int `json:"schemaVersion"`
		Tasks         []HeartbeatTask
	}
	raw, err := os.ReadFile(engine.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.SchemaVersion != 5 {
		t.Fatalf("on-disk schemaVersion=%d, want 5", onDisk.SchemaVersion)
	}
	if len(onDisk.Tasks) != 1 || onDisk.Tasks[0].Priority != "P1" {
		t.Fatalf("priority did not persist: %+v", onDisk.Tasks)
	}
	// Fresh engine = the restart path: priority must still be there.
	fresh := NewEngine(nil).ReloadConfig()
	if len(fresh.Tasks) != 1 || fresh.Tasks[0].Priority != "P1" {
		t.Fatalf("priority lost across a reload: %+v", fresh.Tasks)
	}
}

func TestHeartbeatValidateTaskEditRejectsInvalidPriority(t *testing.T) {
	base := HeartbeatTask{ID: "t", Title: "t", Prompt: "p", Interval: "5m"}
	for _, valid := range []string{"", "P0", "P1", "P2", "P3"} {
		task := base
		task.Priority = valid
		if err := ValidateTaskEdit(task); err != nil {
			t.Fatalf("priority %q must be valid, got %v", valid, err)
		}
	}
	for _, invalid := range []string{"P4", "high", "p2", "P2 "} {
		task := base
		task.Priority = invalid
		err := ValidateTaskEdit(task)
		if err == nil {
			t.Fatalf("priority %q must be rejected", invalid)
		}
		if !strings.Contains(err.Error(), `field "priority"`) {
			t.Fatalf("rejection must name the field, got %v", err)
		}
	}
}

func TestHeartbeatSanitizeClearsInvalidPriority(t *testing.T) {
	isolateDesktopUserDirs(t)
	tasks := []HeartbeatTask{
		{ID: "a", Title: "a", Prompt: "p", Interval: "5m", Priority: "high"},
		{ID: "b", Title: "b", Prompt: "p", Interval: "5m", Priority: "P3"},
		{ID: "c", Title: "c", Prompt: "p", Interval: "5m"},
	}
	repaired, notes := SanitizeTasks(tasks)
	if len(repaired) != 3 {
		t.Fatalf("sanitize must not drop rows, got %d", len(repaired))
	}
	if repaired[0].Priority != "" {
		t.Fatalf("invalid priority %q must be cleared to empty (reads as P2), got %q", "high", repaired[0].Priority)
	}
	if repaired[1].Priority != "P3" || repaired[2].Priority != "" {
		t.Fatalf("valid priorities must survive sanitize untouched: %q / %q", repaired[1].Priority, repaired[2].Priority)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "priority") || !strings.Contains(notes[0], `"high"`) {
		t.Fatalf("exactly one repair note naming the field and value expected, got %v", notes)
	}
}

// TestHeartbeatUpsertPriorityToolAndPanelFaces is the 工具与 UI 双侧同步
// assertion: one upsert through the agent tool face must be visible on the
// panel face (engine.ListTasks / ReloadConfig), an invalid priority must be
// refused by BOTH faces (tool upsert and panel save), and a refusal must
// leave the file untouched.
func TestHeartbeatUpsertPriorityToolAndPanelFaces(t *testing.T) {
	a, engine := newTestAdapter(t)
	view := mustList(t, a)

	res, err := a.UpsertTask(builtin.HeartbeatUpsertRequest{
		Patch: builtin.HeartbeatTaskPatch{
			Provided: map[string]bool{"title": true, "prompt": true, "interval": true, "priority": true},
			Title:    "urgent", Prompt: "p", Interval: "30m", Priority: "P0",
		},
		ExpectedRevision: view.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Tool face: the agent's next list carries the level.
	toolFace := mustList(t, a)
	if len(toolFace.Tasks) != 1 || toolFace.Tasks[0].Priority != "P0" {
		t.Fatalf("tool face lost the priority: %+v", toolFace.Tasks)
	}
	// Panel face: the same engine state the panel reloads carries it too.
	panelFace := engine.ReloadConfig()
	if len(panelFace.Tasks) != 1 || panelFace.Tasks[0].Priority != "P0" {
		t.Fatalf("panel face lost the priority: %+v", panelFace.Tasks)
	}
	if res.Revision != panelFace.Revision {
		t.Fatalf("faces disagree on revision: tool=%d panel=%d", res.Revision, panelFace.Revision)
	}

	// 破坏即红: the invalid value must be refused on both faces.
	if _, err := a.UpsertTask(builtin.HeartbeatUpsertRequest{
		Patch: builtin.HeartbeatTaskPatch{
			Provided: map[string]bool{"id": true, "priority": true},
			ID:       res.TaskID, Priority: "P4",
		},
		ExpectedRevision: res.Revision,
	}); err == nil || !strings.Contains(err.Error(), `field "priority"`) {
		t.Fatalf("tool face must refuse priority P4, got %v", err)
	}
	panelTasks := []HeartbeatTask{{ID: "urgent", Title: "urgent", Prompt: "p", Interval: "30m", Enabled: true, Priority: "high"}}
	if err := engine.ReplaceTasks(panelTasks); err == nil || !strings.Contains(err.Error(), `field "priority"`) {
		t.Fatalf("panel face must refuse priority high, got %v", err)
	}
	// Nothing dirty landed: the file still holds the last good write.
	raw, err := os.ReadFile(engine.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "P4") || strings.Contains(string(raw), "high") {
		t.Fatalf("a refused write reached the file: %s", string(raw))
	}
	var onDisk struct {
		SchemaVersion int             `json:"schemaVersion"`
		Tasks         []HeartbeatTask `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.SchemaVersion != 5 || len(onDisk.Tasks) != 1 || onDisk.Tasks[0].Priority != "P0" {
		t.Fatalf("refusals must leave the last good state: v%d %+v", onDisk.SchemaVersion, onDisk.Tasks)
	}
}
