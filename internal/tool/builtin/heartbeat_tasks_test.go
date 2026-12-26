package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"reasonix/internal/jobs"
	"strings"
	"testing"
)

// fakeHeartbeatManager records the last mutating call and replays canned
// results, so tool-layer tests exercise only decoding, seam wiring, and
// error pass-through.
type fakeHeartbeatManager struct {
	list     HeartbeatListView
	upsert   HeartbeatUpsertRequest
	upsertRe HeartbeatUpsertResult
	upsertEr error
	setReq   HeartbeatSetEnabledRequest
	setRe    HeartbeatSetEnabledResult
	setEr    error
}

func (f *fakeHeartbeatManager) ListTasks() (HeartbeatListView, error) { return f.list, nil }

func (f *fakeHeartbeatManager) UpsertTask(req HeartbeatUpsertRequest) (HeartbeatUpsertResult, error) {
	f.upsert = req
	return f.upsertRe, f.upsertEr
}

func (f *fakeHeartbeatManager) SetEnabled(req HeartbeatSetEnabledRequest) (HeartbeatSetEnabledResult, error) {
	f.setReq = req
	return f.setRe, f.setEr
}

func withFakeManager(t *testing.T) *fakeHeartbeatManager {
	t.Helper()
	fake := &fakeHeartbeatManager{}
	SetHeartbeatManager(fake)
	t.Cleanup(func() { SetHeartbeatManager(nil) })
	return fake
}

func TestHeartbeatToolsFailWithoutEngine(t *testing.T) {
	SetHeartbeatManager(nil)
	ctx := context.Background()
	for _, tool := range []struct {
		name string
		exec func(context.Context, json.RawMessage) (string, error)
	}{
		{"heartbeat_task_list", heartbeatTaskList{}.Execute},
		{"heartbeat_task_upsert", heartbeatTaskUpsert{}.Execute},
		{"heartbeat_task_enable", heartbeatTaskEnable{}.Execute},
	} {
		out, err := tool.exec(ctx, json.RawMessage(`{}`))
		if err == nil {
			t.Fatalf("%s must fail without an injected engine", tool.name)
		}
		if !strings.Contains(err.Error(), "desktop") {
			t.Fatalf("%s error should explain the missing desktop engine, got: %v", tool.name, err)
		}
		if out != "" {
			t.Fatalf("%s must not return output on failure", tool.name)
		}
	}
}

func TestHeartbeatUpsertRejectsUnknownFields(t *testing.T) {
	withFakeManager(t)
	_, err := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(`{"expected_revision":1,"intervalx":"30m"}`))
	if err == nil || !strings.Contains(err.Error(), "intervalx") || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown field must be named explicitly, got %v", err)
	}
}

func TestHeartbeatListPrecheckSkip(t *testing.T) {
	fake := withFakeManager(t)
	fake.list.Tasks = []HeartbeatTaskView{{
		ID: "t", Precheck: "test -f tmp/ready", MissedRunGraceMinutes: 5,
		LastRunAt: 1000, LastRunStatus: "skipped_precheck", LastRunReason: "timeout",
	}}
	out, err := heartbeatTaskList{}.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"precheck": "test -f tmp/ready"`, `"missedRunGraceMinutes": 5`, `"lastRunStatus": "skipped_precheck"`, `"lastRunReason": "timeout"`} {
		if !strings.Contains(out, field) {
			t.Fatalf("missing %s in %s", field, out)
		}
	}
	for _, field := range []string{"lastRunStatus", "lastRunReason"} {
		_, _, err := decodeHeartbeatUpsertArgs(json.RawMessage(`{"expected_revision":1,"` + field + `":"fake"}`))
		if err == nil || !strings.Contains(err.Error(), "engine-owned") {
			t.Fatalf("skip state must be read-only: %s: %v", field, err)
		}
	}
}

func TestHeartbeatUpsertRejectsNullConditions(t *testing.T) {
	for _, field := range []string{"precheck", "missedRunGraceMinutes", "maxRuns"} {
		_, _, err := decodeHeartbeatUpsertArgs(json.RawMessage(`{"expected_revision":1,"` + field + `":null}`))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("null %s must not clear a gate: %v", field, err)
		}
	}
}

func TestHeartbeatUpsertRejectsEngineOwnedFields(t *testing.T) {
	withFakeManager(t)
	// tl 1059: topicId is create-only and decoded at this layer (the desktop
	// adapter enforces create-vs-update); lastRunAt is unconditionally
	// engine-owned and rejected here by name.
	_, err := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(`{"expected_revision":1,"lastRunAt":123}`))
	if err == nil || !strings.Contains(err.Error(), "lastRunAt") || !strings.Contains(err.Error(), "engine-owned") {
		t.Fatalf("engine-owned field must be rejected by name, got %v", err)
	}
}

// tl 1059: topicId decodes into the patch (Provided included) instead of being
// rejected at the decode layer — the desktop adapter decides create-vs-update.
func TestHeartbeatUpsertDecodesTopicIDAsProvided(t *testing.T) {
	fake := withFakeManager(t)
	upsert := heartbeatTaskUpsert{}
	if _, err := upsert.Execute(context.Background(), json.RawMessage(`{"expected_revision":1,"title":"t","prompt":"p","interval":"30m","topicId":"topic_x"}`)); err != nil {
		t.Fatal(err)
	}
	patch := fake.upsert.Patch
	if patch.TopicID != "topic_x" || !patch.Provided["topicId"] {
		t.Fatalf("topicId not decoded as provided: value=%q provided=%v", patch.TopicID, patch.Provided["topicId"])
	}
}

func TestHeartbeatUpsertRequiresExpectedRevision(t *testing.T) {
	withFakeManager(t)
	_, err := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(`{"title":"t"}`))
	if err == nil || !strings.Contains(err.Error(), "expected_revision is required") {
		t.Fatalf("missing expected_revision must be a hard error, got %v", err)
	}
}

func TestHeartbeatUpsertDecodesPatchAndProvided(t *testing.T) {
	fake := withFakeManager(t)
	fake.upsertRe = HeartbeatUpsertResult{TaskID: "abc", Created: true, Revision: 7, IntervalKind: "duration", ParsedInterval: "30m0s"}
	out, err := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(`{
		"expected_revision": 3,
		"id": "abc",
		"title": "nightly",
		"precheck": "test -f tmp/ready",
		"missedRunGraceMinutes": 5,
		"enabled": false,
		"notifyChannels": true,
		"workspaceRoot": ""
	}`))
	if err != nil {
		t.Fatal(err)
	}
	req := fake.upsert
	if req.ExpectedRevision != 3 {
		t.Fatalf("expected_revision not forwarded: %+v", req)
	}
	patch := req.Patch
	if patch.ID != "abc" || patch.Title != "nightly" {
		t.Fatalf("string fields not forwarded: %+v", patch)
	}
	if patch.Enabled == nil || *patch.Enabled {
		t.Fatalf("enabled=false not decoded: %+v", patch.Enabled)
	}
	if !patch.Provided["precheck"] || patch.Precheck != "test -f tmp/ready" || patch.MissedRunGraceMinutes == nil || *patch.MissedRunGraceMinutes != 5 {
		t.Fatalf("scheduling conditions lost in tool decode: %+v", patch)
	}
	if patch.NotifyChannels == nil || !*patch.NotifyChannels {
		t.Fatalf("notifyChannels=true not decoded: %+v", patch.NotifyChannels)
	}
	if !patch.Provided["workspaceRoot"] {
		t.Fatalf("explicit empty string must count as provided (clearing): %v", patch.Provided)
	}
	if patch.Provided["prompt"] {
		t.Fatalf("absent key must not be provided: %v", patch.Provided)
	}
	var result HeartbeatUpsertResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if result.TaskID != "abc" || !result.Created || result.Revision != 7 {
		t.Fatalf("receipt not echoed: %s", out)
	}
}

func TestHeartbeatUpsertRejectsWrongArgTypes(t *testing.T) {
	withFakeManager(t)
	_, err1 := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(`{"expected_revision":1,"enabled":"yes"}`))
	if err1 == nil || !strings.Contains(err1.Error(), "enabled") {
		t.Fatalf("non-boolean enabled must be rejected with the field named, got %v", err1)
	}
	_, err2 := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(`{"expected_revision":"one"}`))
	if err2 == nil || !strings.Contains(err2.Error(), "expected_revision") {
		t.Fatalf("non-integer expected_revision must be rejected, got %v", err2)
	}
}

func TestHeartbeatEnableDecodesAndForwards(t *testing.T) {
	fake := withFakeManager(t)
	fake.setRe = HeartbeatSetEnabledResult{TaskID: "t1", Enabled: false, Revision: 9}
	out, err := heartbeatTaskEnable{}.Execute(context.Background(), json.RawMessage(`{"id":"t1","enabled":false,"expected_revision":8}`))
	if err != nil {
		t.Fatal(err)
	}
	if fake.setReq.ID != "t1" || fake.setReq.Enabled || fake.setReq.ExpectedRevision != 8 {
		t.Fatalf("set-enabled request not forwarded: %+v", fake.setReq)
	}
	var result HeartbeatSetEnabledResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if result.TaskID != "t1" || result.Enabled || result.Revision != 9 {
		t.Fatalf("receipt not echoed: %s", out)
	}
}

func TestHeartbeatEnableRequiresIDAndEnabled(t *testing.T) {
	withFakeManager(t)
	_, err1 := heartbeatTaskEnable{}.Execute(context.Background(), json.RawMessage(`{"enabled":true,"expected_revision":1}`))
	if err1 == nil || !strings.Contains(err1.Error(), "id is required") {
		t.Fatalf("missing id must be rejected, got %v", err1)
	}
	_, err2 := heartbeatTaskEnable{}.Execute(context.Background(), json.RawMessage(`{"id":"t1","expected_revision":1}`))
	if err2 == nil || !strings.Contains(err2.Error(), "enabled is required") {
		t.Fatalf("missing enabled must be rejected, got %v", err2)
	}
}

func TestHeartbeatManagerErrorsPassThrough(t *testing.T) {
	fake := withFakeManager(t)
	fake.upsertEr = errors.New("heartbeat config changed concurrently (expected revision 3 stale; current revision is 4)")
	_, err := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(`{"expected_revision":3,"title":"t"}`))
	if err == nil || !strings.Contains(err.Error(), "current revision is 4") {
		t.Fatalf("manager conflict error must pass through verbatim, got %v", err)
	}
}

// Task 1062: the upsert tool forwards the caller's session identity (the
// turn context's jobs session — the controller's parentSessionID) so the
// desktop adapter can judge the recursion guard on a live, resolvable tab.
// The identity is host-filled; the model cannot set it (not in the arg
// schema), and outside a live session it stays empty.
func TestHeartbeatUpsertForwardsCallerSession(t *testing.T) {
	fake := withFakeManager(t)
	ctx := jobs.WithSession(context.Background(), "branch_guardex")
	_, err := heartbeatTaskUpsert{}.Execute(ctx, json.RawMessage(`{"expected_revision":1,"title":"t","prompt":"p","interval":"30m"}`))
	if err != nil {
		t.Fatal(err)
	}
	if fake.upsert.CallerSession != "branch_guardex" {
		t.Fatalf("CallerSession = %q, want the jobs session identity forwarded", fake.upsert.CallerSession)
	}
	fake2 := withFakeManager(t)
	if _, err := (heartbeatTaskUpsert{}).Execute(context.Background(), json.RawMessage(`{"expected_revision":1,"title":"t","prompt":"p","interval":"30m"}`)); err != nil {
		t.Fatal(err)
	}
	if fake2.upsert.CallerSession != "" {
		t.Fatalf("CallerSession = %q, want empty outside a live session ctx", fake2.upsert.CallerSession)
	}
}

// TestHeartbeatUpsertUnknownFieldEchoesCleanKeys pins the tl1554 echo
// defense: the dedicated unknown-field echo renders key names (model input) —
// both pollution forms must come out cleaned, never confirmed back as a bad
// example. Bare CR bytes and the literal `\r` escape text are both banned
// from the error text.
func TestHeartbeatUpsertUnknownFieldEchoesCleanKeys(t *testing.T) {
	withFakeManager(t)
	tests := []struct {
		name string
		raw  string
	}{
		{name: "real CR byte key", raw: `{"expected_revision":1,"interval\rx":"30m"}`},
		{name: "literal escape key", raw: `{"expected_revision":1,"interval\rx":"30m"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := heartbeatTaskUpsert{}.Execute(context.Background(), json.RawMessage(test.raw))
			if err == nil || !strings.Contains(err.Error(), "unknown field") {
				t.Fatalf("unknown field must still be rejected, got %v", err)
			}
			msg := err.Error()
			if strings.ContainsRune(msg, '\r') {
				t.Fatalf("error echoes a bare CR byte: %q", msg)
			}
			if strings.Contains(msg, `\r`) {
				t.Fatalf("error echoes the literal escape form: %q", msg)
			}
			if !strings.Contains(msg, "intervalx") {
				t.Fatalf("cleaned key form missing from echo: %q", msg)
			}
		})
	}
}
