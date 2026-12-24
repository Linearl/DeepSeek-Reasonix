package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"reasonix/internal/capability"
	"reasonix/internal/tool"
)

// tl2469 acceptance file: strict-parse VALUES arrived with injected CR while
// ids and key names were already healed (975/1310). Reproductions must arrive
// byte-exact with no 0x0D; removing the sanitizeArgumentValueCR wiring = red.

// valueSanitizeUpsertTool mirrors the observed heartbeat_task_upsert target:
// one strict-parse string parameter, recording what it received.
type valueSanitizeUpsertTool struct {
	received string
	calls    *int
}

func (t *valueSanitizeUpsertTool) Name() string        { return "heartbeat_task_upsert" }
func (t *valueSanitizeUpsertTool) Description() string { return "upserts a heartbeat task" }
func (t *valueSanitizeUpsertTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"interval":{"type":"string"},"prompt":{"type":"string"}},"required":["interval"],"additionalProperties":false}`)
}
func (t *valueSanitizeUpsertTool) ReadOnly() bool { return true }
func (t *valueSanitizeUpsertTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	t.received = string(args)
	if t.calls != nil {
		(*t.calls)++
	}
	return "upserted", nil
}

// valueSanitizeRunSkillTool mirrors run_skill: the name field is the 12-24
// reproduction face ("heartbeat-tasks" arrived truncated at the first \r).
type valueSanitizeRunSkillTool struct {
	received string
}

func (t *valueSanitizeRunSkillTool) Name() string        { return "run_skill" }
func (t *valueSanitizeRunSkillTool) Description() string { return "runs a skill by name" }
func (t *valueSanitizeRunSkillTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`)
}
func (t *valueSanitizeRunSkillTool) ReadOnly() bool { return true }
func (t *valueSanitizeRunSkillTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	t.received = string(args)
	return "skill ran", nil
}

// valueSanitizePathTool mirrors a path-taking target: paths are strict-parse
// values where an injected CR breaks resolution.
type valueSanitizePathTool struct {
	received string
}

func (t *valueSanitizePathTool) Name() string        { return "read_file" }
func (t *valueSanitizePathTool) Description() string { return "reads a file by path" }
func (t *valueSanitizePathTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)
}
func (t *valueSanitizePathTool) ReadOnly() bool { return true }
func (t *valueSanitizePathTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	t.received = string(args)
	return "read", nil
}

// valueSanitizeNestedTool gates one strict-parse string behind a nested
// required object, so second-level value pollution has a schema-visible face.
type valueSanitizeNestedTool struct {
	received string
}

func (t *valueSanitizeNestedTool) Name() string        { return "nested_cron" }
func (t *valueSanitizeNestedTool) Description() string { return "takes nested cron options" }
func (t *valueSanitizeNestedTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"opts":{"type":"object","properties":{"cron":{"type":"string"}},"required":["cron"],"additionalProperties":false}},"required":["opts"],"additionalProperties":false}`)
}
func (t *valueSanitizeNestedTool) ReadOnly() bool { return true }
func (t *valueSanitizeNestedTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	t.received = string(args)
	return "nested executed", nil
}

// valueSanitizePromptTool carries a free-text prompt: the A4 regression face.
type valueSanitizePromptTool struct {
	received string
}

func (t *valueSanitizePromptTool) Name() string        { return "prompt_echo" }
func (t *valueSanitizePromptTool) Description() string { return "echoes a free-text prompt" }
func (t *valueSanitizePromptTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string"}},"required":["prompt"],"additionalProperties":false}`)
}
func (t *valueSanitizePromptTool) ReadOnly() bool { return true }
func (t *valueSanitizePromptTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	t.received = string(args)
	return "prompted", nil
}

// assertByteCleanArrival is the od-level assertion (A3): the target must
// receive exactly want, and the received bytes must carry no 0x0D anywhere.
func assertByteCleanArrival(t *testing.T, received, want string) {
	t.Helper()
	if received != want {
		t.Fatalf("target received %s, want exactly %s", received, want)
	}
	if bytes.IndexByte([]byte(received), 0x0d) != -1 {
		t.Fatalf("target received a 0x0D byte: %s", received)
	}
}

// TestUseCapabilityDirtyArgumentValueDispatches is acceptance 1, the 12-24
// field reproductions: strict-parse VALUES polluted with injected CR must
// pass the real dispatch gate and reach the target byte-exact.
func TestUseCapabilityDirtyArgumentValueDispatches(t *testing.T) {
	tests := []struct {
		name    string
		target  tool.Tool
		raw     string
		wantGot string
	}{
		{
			name:    "interval field form (tl2469 reproduction 1)",
			target:  &valueSanitizeUpsertTool{},
			raw:     `{"action":"call","capability_id":"tool:heartbeat_task_upsert","arguments":{"interval":"40\r 9\r \r*\r \r*\r 1\r,3\r,5"}}`,
			wantGot: `{"interval":"40 9 * * 1,3,5"}`,
		},
		{
			name:    "named schedule form (tl2469 reproduction 1b)",
			target:  &valueSanitizeUpsertTool{},
			raw:     `{"action":"call","capability_id":"tool:heartbeat_task_upsert","arguments":{"interval":"weekly\r:mon\r,wed\r,fri\r@09\r:40"}}`,
			wantGot: `{"interval":"weekly:mon,wed,fri@09:40"}`,
		},
		{
			name:    "skill name form (tl2469 reproduction 2)",
			target:  &valueSanitizeRunSkillTool{},
			raw:     `{"action":"call","capability_id":"tool:run_skill","arguments":{"name":"heartbeat\r-tasks"}}`,
			wantGot: `{"name":"heartbeat-tasks"}`,
		},
		{
			name:    "path form",
			target:  &valueSanitizePathTool{},
			raw:     `{"action":"call","capability_id":"tool:read_file","arguments":{"path":"tmp\r/tests\r/x\r.md"}}`,
			wantGot: `{"path":"tmp/tests/x.md"}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Resolver level: cleaned arguments pass the dispatch gate; one
			// self-heal counted, no model note.
			audit := &capability.Audit{}
			gateProxy := NewUseCapabilityTool(context.Background(), nil, nil, newKeySanitizeRegistry(test.target), nil, audit, nil)
			resolved, err := gateProxy.ResolveCall(t.Context(), json.RawMessage(test.raw))
			if err != nil {
				t.Fatalf("ResolveCall: %v", err)
			}
			result := tool.ValidateArguments(resolved.Target, resolved.Args)
			if result.Skipped || result.CompileErr != nil || len(result.Violations) > 0 {
				t.Fatalf("cleaned arguments must pass the schema gate: skipped=%v compile=%v violations=%+v args=%s",
					result.Skipped, result.CompileErr, result.Violations, resolved.Args)
			}
			if resolved.SelfHealNote != "" {
				t.Fatalf("SelfHealNote = %q, want none (value cleanup is host-side only)", resolved.SelfHealNote)
			}
			if got := audit.Snapshot().Arguments.SelfHealed; got != 1 {
				t.Fatalf("SelfHealed = %d, want 1", got)
			}
			// End to end against a fresh audit: the target receives the exact
			// intended bytes, no 0x0D anywhere (A3).
			executeAudit := &capability.Audit{}
			proxy := NewUseCapabilityTool(context.Background(), nil, nil, newKeySanitizeRegistry(test.target), nil, executeAudit, nil)
			if _, err := proxy.Execute(t.Context(), json.RawMessage(test.raw)); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			var captured string
			switch receiver := test.target.(type) {
			case *valueSanitizeUpsertTool:
				captured = receiver.received
			case *valueSanitizeRunSkillTool:
				captured = receiver.received
			case *valueSanitizePathTool:
				captured = receiver.received
			default:
				t.Fatalf("unexpected target type %T", test.target)
			}
			assertByteCleanArrival(t, captured, test.wantGot)
		})
	}
}

// TestUseCapabilityDirtyValueNestedAndSpread covers acceptance 2: the same
// injected-CR family one level deeper (nested object) and on the 457 spread
// form (envelope-foreign top-level parameter, no arguments member).
func TestUseCapabilityDirtyValueNestedAndSpread(t *testing.T) {
	t.Run("nested object depth", func(t *testing.T) {
		nested := &valueSanitizeNestedTool{}
		audit := &capability.Audit{}
		proxy := NewUseCapabilityTool(context.Background(), nil, nil, newKeySanitizeRegistry(nested), nil, audit, nil)
		raw := json.RawMessage(`{"action":"call","capability_id":"tool:nested_cron","arguments":{"opts":{"cron":"40\r 9\r *\r *\r *"}}}`)
		if _, err := proxy.Execute(t.Context(), raw); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		assertByteCleanArrival(t, nested.received, `{"opts":{"cron":"40 9 * * *"}}`)
		if got := audit.Snapshot().Arguments.SelfHealed; got != 1 {
			t.Fatalf("SelfHealed = %d, want 1", got)
		}
	})
	t.Run("spread top-level value", func(t *testing.T) {
		upsert := &valueSanitizeUpsertTool{}
		audit := &capability.Audit{}
		proxy := NewUseCapabilityTool(context.Background(), nil, nil, newKeySanitizeRegistry(upsert), nil, audit, nil)
		raw := json.RawMessage(`{"action":"call","capability_id":"tool:heartbeat_task_upsert","interval":"40\r 9\r \r*\r \r*\r 1\r,3\r,5"}`)
		if _, err := proxy.Execute(t.Context(), raw); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		assertByteCleanArrival(t, upsert.received, `{"interval":"40 9 * * 1,3,5"}`)
		// Two observable heals: the tl2469 spread-value clean at capture time
		// plus the task-457 merge note — both count one argument self-heal.
		if got := audit.Snapshot().Arguments.SelfHealed; got != 2 {
			t.Fatalf("SelfHealed = %d, want 2 (spread capture clean + 457 merge)", got)
		}
	})
}

// TestUseCapabilityValueFreeTextNotRegressed is acceptance 3: newline-only
// values and literal `\r` escape text pass through byte-identical with no
// heal; CRLF normalizes to LF — the deliberate tl2469 semantics for free text.
func TestUseCapabilityValueFreeTextNotRegressed(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantGot   string
		wantHeals int
	}{
		{
			name:      "newline-only prompt passes through byte-identical",
			raw:       `{"action":"call","capability_id":"tool:prompt_echo","arguments":{"prompt":"line1\nline2"}}`,
			wantGot:   `{"prompt":"line1\nline2"}`,
			wantHeals: 0,
		},
		{
			name:      "literal escape text in prompt preserved",
			raw:       `{"action":"call","capability_id":"tool:prompt_echo","arguments":{"prompt":"see \\r docs"}}`,
			wantGot:   `{"prompt":"see \\r docs"}`,
			wantHeals: 0,
		},
		{
			name:      "CRLF normalizes to LF (deliberate)",
			raw:       `{"action":"call","capability_id":"tool:prompt_echo","arguments":{"prompt":"line1\r\nline2"}}`,
			wantGot:   `{"prompt":"line1\nline2"}`,
			wantHeals: 1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			echo := &valueSanitizePromptTool{}
			audit := &capability.Audit{}
			proxy := NewUseCapabilityTool(context.Background(), nil, nil, newKeySanitizeRegistry(echo), nil, audit, nil)
			if _, err := proxy.Execute(t.Context(), json.RawMessage(test.raw)); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if echo.received != test.wantGot {
				t.Fatalf("target received %s, want %s", echo.received, test.wantGot)
			}
			if got := audit.Snapshot().Arguments.SelfHealed; got != test.wantHeals {
				t.Fatalf("SelfHealed = %d, want %d", got, test.wantHeals)
			}
		})
	}
}

// TestUseCapabilityCleanArgumentValueNoSelfHeal guards the observable
// boundary: a clean strict-parse value takes the byte-identical pre-tl2469
// path — no audit bump, no rewrite.
func TestUseCapabilityCleanArgumentValueNoSelfHeal(t *testing.T) {
	upsert := &valueSanitizeUpsertTool{}
	audit := &capability.Audit{}
	proxy := NewUseCapabilityTool(context.Background(), nil, nil, newKeySanitizeRegistry(upsert), nil, audit, nil)
	raw := json.RawMessage(`{"action":"call","capability_id":"tool:heartbeat_task_upsert","arguments":{"interval":"40 9 * * 1,3,5"}}`)
	if _, err := proxy.Execute(t.Context(), raw); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := audit.Snapshot().Arguments.SelfHealed; got != 0 {
		t.Fatalf("SelfHealed = %d, want 0 for a clean value", got)
	}
	assertByteCleanArrival(t, upsert.received, `{"interval":"40 9 * * 1,3,5"}`)
}
