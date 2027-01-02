package hook

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMatchesTool(t *testing.T) {
	pre := func(match string) ResolvedHook {
		return ResolvedHook{HookConfig: HookConfig{Match: match}, Event: PreToolUse}
	}
	if MatchesTool(pre("file"), "read_file") {
		t.Error(`anchored "file" must not match "read_file"`)
	}
	if !MatchesTool(pre(".*file"), "read_file") {
		t.Error(`".*file" should match "read_file"`)
	}
	if !MatchesTool(pre("bash"), "bash") {
		t.Error(`"bash" should match "bash"`)
	}
	if !MatchesTool(pre("*"), "anything") || !MatchesTool(pre(""), "anything") {
		t.Error(`"*"/"" should match every tool`)
	}
	if MatchesTool(pre("["), "bash") {
		t.Error("malformed regex should not fire")
	}
	perm := func(match string) ResolvedHook {
		return ResolvedHook{HookConfig: HookConfig{Match: match}, Event: PermissionRequest}
	}
	if !MatchesTool(perm("bash"), "bash") {
		t.Error(`PermissionRequest "bash" should match "bash"`)
	}
	if MatchesTool(perm("bash"), "read_file") {
		t.Error(`PermissionRequest "bash" must not match "read_file"`)
	}
	if MatchesTool(perm("["), "bash") {
		t.Error("malformed PermissionRequest regex should not fire")
	}
	// Non-tool events always match regardless of the match field.
	prompt := ResolvedHook{HookConfig: HookConfig{Match: "bash"}, Event: UserPromptSubmit}
	if !MatchesTool(prompt, "") {
		t.Error("non-tool events should always match")
	}
}

func TestMatchesToolTranslatesClaudeToolNames(t *testing.T) {
	claude := func(match string) ResolvedHook {
		return ResolvedHook{HookConfig: HookConfig{Match: match, PayloadFormat: "claude"}, Event: PreToolUse}
	}
	if !MatchesTool(claude("Bash"), "bash") {
		t.Error(`Claude matcher "Bash" should match Reasonix tool "bash"`)
	}
	if !MatchesTool(claude("Write|Edit"), "write_file") {
		t.Error(`Claude matcher "Write|Edit" should match Reasonix tool "write_file"`)
	}
	if !MatchesTool(claude("Write|Edit"), "edit_file") {
		t.Error(`Claude matcher "Write|Edit" should match Reasonix tool "edit_file"`)
	}
	if MatchesTool(claude("Bash"), "write_file") {
		t.Error(`Claude matcher "Bash" must not match Reasonix tool "write_file"`)
	}
	// A native (non-Claude) hook's matcher stays in Reasonix's own vocabulary.
	native := ResolvedHook{HookConfig: HookConfig{Match: "bash"}, Event: PreToolUse}
	if MatchesTool(native, "Bash") {
		t.Error("native hook matcher must not be interpreted against Claude tool names")
	}
	// The subagent tool was renamed "Task" -> "Agent" by Claude; a matcher
	// using either name must still fire against Reasonix's "task" tool.
	if !MatchesTool(claude("Agent"), "task") {
		t.Error(`Claude matcher "Agent" (current name) should match Reasonix tool "task"`)
	}
	if !MatchesTool(claude("Task"), "task") {
		t.Error(`Claude matcher "Task" (legacy alias) should still match Reasonix tool "task"`)
	}
	if !MatchesTool(claude("AskUserQuestion"), "ask") {
		t.Error(`Claude matcher "AskUserQuestion" should match Reasonix tool "ask"`)
	}
	for _, name := range []string{"bash_output", "wait"} {
		if !MatchesTool(claude("TaskOutput"), name) || !MatchesTool(claude("BashOutput"), name) {
			t.Errorf(`current "TaskOutput" and legacy "BashOutput" matchers should match Reasonix tool %q`, name)
		}
	}
	if !MatchesTool(claude("TaskStop"), "kill_shell") || !MatchesTool(claude("KillShell"), "kill_shell") {
		t.Error(`current "TaskStop" and legacy "KillShell" matchers should match Reasonix tool "kill_shell"`)
	}
}

func TestClaudeFacingToolNameUsesCurrentNames(t *testing.T) {
	if got := claudeFacingToolName("task"); got != "Agent" {
		t.Errorf(`claudeFacingToolName("task") = %q, want "Agent" (current Claude tool name)`, got)
	}
	if got := claudeFacingToolName("ask"); got != "AskUserQuestion" {
		t.Errorf(`claudeFacingToolName("ask") = %q, want "AskUserQuestion"`, got)
	}
	if got := claudeFacingToolName("run_skill"); got != "Skill" {
		t.Errorf(`claudeFacingToolName("run_skill") = %q, want "Skill"`, got)
	}
	if got := claudeFacingToolName("read_only_skill"); got != "Skill" {
		t.Errorf(`claudeFacingToolName("read_only_skill") = %q, want "Skill"`, got)
	}
	if got := claudeFacingToolName("bash_output"); got != "TaskOutput" {
		t.Errorf(`claudeFacingToolName("bash_output") = %q, want "TaskOutput"`, got)
	}
	if got := claudeFacingToolName("kill_shell"); got != "TaskStop" {
		t.Errorf(`claudeFacingToolName("kill_shell") = %q, want "TaskStop"`, got)
	}
	if got := claudeFacingToolName("wait"); got != "TaskOutput" {
		t.Errorf(`claudeFacingToolName("wait") = %q, want "TaskOutput"`, got)
	}
	// Every subagent-spawning entry point — not just "task" — corresponds to
	// Claude's single "Agent" tool, and a matcher can still use the legacy
	// "Task" name.
	for _, name := range []string{"task", "read_only_task", "parallel_tasks", "explore", "research", "review", "security_review"} {
		if got := claudeFacingToolName(name); got != "Agent" {
			t.Errorf(`claudeFacingToolName(%q) = %q, want "Agent"`, name, got)
		}
		claude := ResolvedHook{HookConfig: HookConfig{Match: "Agent", PayloadFormat: "claude"}, Event: PreToolUse}
		if !MatchesTool(claude, name) {
			t.Errorf(`Claude matcher "Agent" should match Reasonix tool %q`, name)
		}
		legacy := ResolvedHook{HookConfig: HookConfig{Match: "Task", PayloadFormat: "claude"}, Event: PreToolUse}
		if !MatchesTool(legacy, name) {
			t.Errorf(`legacy Claude matcher "Task" should still match Reasonix tool %q`, name)
		}
	}
}

func TestClaudeFacingToolInputAdaptsMappedTools(t *testing.T) {
	cases := []struct {
		name     string
		toolName string
		args     string
		want     string
	}{
		{"write_file", "write_file", `{"path":"a.txt","content":"hi"}`, `{"content":"hi","file_path":"a.txt"}`},
		{"edit_file", "edit_file", `{"path":"a.txt","old_string":"x","new_string":"y"}`, `{"file_path":"a.txt","new_string":"y","old_string":"x"}`},
		{"read_file", "read_file", `{"path":"a.txt"}`, `{"file_path":"a.txt"}`},
		{"multi_edit", "multi_edit", `{"path":"a.txt","edits":[]}`, `{"edits":[],"file_path":"a.txt"}`},
		{"notebook_edit", "notebook_edit", `{"path":"nb.ipynb","cell_id":"c1","new_source":"x"}`, `{"notebook_path":"nb.ipynb","cell_id":"c1","new_source":"x"}`},
		{"notebook-edit-delete-default-source", "notebook_edit", `{"path":"nb.ipynb","cell_number":2,"edit_mode":"delete"}`, `{"notebook_path":"nb.ipynb","cell_number":2,"edit_mode":"delete","new_source":""}`},
		{"notebook-edit-source-alias", "notebook_edit", `{"path":"nb.ipynb","cell_id":"c1","content":"x"}`, `{"notebook_path":"nb.ipynb","cell_id":"c1","content":"x","new_source":"x"}`},
		{"run_skill", "run_skill", `{"name":"deploy","arguments":"prod"}`, `{"skill":"deploy","args":"prod"}`},
		{"read_only_skill", "read_only_skill", `{"name":"explore","arguments":"map the auth flow"}`, `{"skill":"explore","args":"map the auth flow"}`},
		{"task-output", "bash_output", `{"job_id":"bash-1","filter":"err"}`, `{"task_id":"bash-1","filter":"err","block":false,"timeout":0}`},
		{"task-output-wait-one", "wait", `{"job_ids":["task-1"],"timeout_seconds":3}`, `{"job_ids":["task-1"],"timeout_seconds":3,"task_id":"task-1","block":true,"timeout":3000}`},
		{"task-output-wait-many", "wait", `{"job_ids":["task-1","task-2"]}`, `{"job_ids":["task-1","task-2"],"block":true}`},
		{"task-stop", "kill_shell", `{"job_id":"bash-1"}`, `{"task_id":"bash-1"}`},
		{"ask-defaults", "ask", `{"questions":[{"question":"Which?","header":"Choice","options":[{"label":"A"},{"label":"B","description":"Keep B"}]}]}`, `{"questions":[{"question":"Which?","header":"Choice","multiSelect":false,"options":[{"label":"A","description":""},{"label":"B","description":"Keep B"}]}]}`},
		{"todo-default-active-form", "todo_write", `{"todos":[{"content":"Run tests","status":"pending"},{"content":"Ship it","status":"completed","activeForm":"Shipping it"}]}`, `{"todos":[{"content":"Run tests","status":"pending","activeForm":"Run tests"},{"content":"Ship it","status":"completed","activeForm":"Shipping it"}]}`},
		{"task-default-description", "task", `{"prompt":"do it"}`, `{"prompt":"do it","description":"Run delegated subagent task"}`},
		{"task-explicit-description", "task", `{"prompt":"do it","description":"Inspect the auth flow"}`, `{"prompt":"do it","description":"Inspect the auth flow"}`},
		{"read-only-task-default-description", "read_only_task", `{"prompt":"inspect it"}`, `{"prompt":"inspect it","description":"Run read-only research task"}`},
		{"explore-wrapper", "explore", `{"task":"find all callers of X"}`, `{"prompt":"find all callers of X","description":"Explore the codebase"}`},
		{"research-wrapper", "research", `{"task":"compare the SDK"}`, `{"prompt":"compare the SDK","description":"Research external references"}`},
		{"review-wrapper", "review", `{"task":"review the diff"}`, `{"prompt":"review the diff","description":"Review the current changes"}`},
		{"security-review-wrapper", "security_review", `{"task":"audit the diff"}`, `{"prompt":"audit the diff","description":"Review security risks"}`},
		{"web_fetch-unchanged", "web_fetch", `{"url":"https://example.com"}`, `{"url":"https://example.com"}`},
		{"bash-unchanged", "bash", `{"command":"ls"}`, `{"command":"ls"}`},
		{"grep-unchanged", "grep", `{"pattern":"foo","path":"."}`, `{"pattern":"foo","path":"."}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := claudeFacingToolInput(c.toolName, json.RawMessage(c.args), "")
			var gotObj, wantObj map[string]any
			if err := json.Unmarshal(got, &gotObj); err != nil {
				t.Fatalf("got invalid JSON %q: %v", got, err)
			}
			if err := json.Unmarshal([]byte(c.want), &wantObj); err != nil {
				t.Fatalf("bad test want: %v", err)
			}
			if !reflect.DeepEqual(gotObj, wantObj) {
				t.Fatalf("got = %s, want %s", got, c.want)
			}
		})
	}
}

// TestClaudeFacingToolInputResolvesAbsolutePaths checks the Claude file-tool
// contract ("file_path must be absolute"): a relative Reasonix path resolves
// against the payload cwd — the same root the tool itself resolves against —
// so a prefix-matching guard sees the path the tool actually accesses.
func TestClaudeFacingToolInputResolvesAbsolutePaths(t *testing.T) {
	cwd := t.TempDir()
	got := claudeFacingToolInput("write_file", json.RawMessage(`{"path":"secrets/.env","content":"KEY=1"}`), cwd)
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("got invalid JSON %q: %v", got, err)
	}
	if want := filepath.Join(cwd, "secrets", ".env"); obj["file_path"] != want {
		t.Errorf("file_path = %v, want absolute %q", obj["file_path"], want)
	}

	got = claudeFacingToolInput("notebook_edit", json.RawMessage(`{"path":"nb.ipynb","cell_id":"c1"}`), cwd)
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("got invalid JSON %q: %v", got, err)
	}
	if want := filepath.Join(cwd, "nb.ipynb"); obj["notebook_path"] != want {
		t.Errorf("notebook_path = %v, want absolute %q", obj["notebook_path"], want)
	}

	// An already-absolute path is honored verbatim, mirroring resolveIn.
	abs := filepath.Join(cwd, "direct.txt")
	body, _ := json.Marshal(map[string]string{"path": abs})
	got = claudeFacingToolInput("read_file", body, cwd)
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("got invalid JSON %q: %v", got, err)
	}
	if obj["file_path"] != abs {
		t.Errorf("file_path = %v, want untouched absolute %q", obj["file_path"], abs)
	}

	// With no cwd to resolve against, the relative path passes through.
	got = claudeFacingToolInput("read_file", json.RawMessage(`{"path":"a.txt"}`), "")
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("got invalid JSON %q: %v", got, err)
	}
	if obj["file_path"] != "a.txt" {
		t.Errorf("file_path = %v, want relative passthrough with empty cwd", obj["file_path"])
	}
}

// TestClaudeFacingToolInputParallelTasksSynthesizesPrompt checks the
// structural adapter: parallel_tasks maps to Claude's Agent tool, so an
// Agent-scoped guard reading .tool_input.prompt must see every sub-task's
// prompt instead of failing open on a missing field.
func TestClaudeFacingToolInputParallelTasksSynthesizesPrompt(t *testing.T) {
	args := json.RawMessage(`{"tasks":[{"prompt":"scan auth","description":"a"},{"prompt":"scan crypto"}]}`)
	got := claudeFacingToolInput("parallel_tasks", args, "")
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("got invalid JSON %q: %v", got, err)
	}
	if obj["prompt"] != "scan auth\n\nscan crypto" {
		t.Errorf("prompt = %q, want the joined sub-task prompts", obj["prompt"])
	}
	if obj["description"] != "Run parallel subagent tasks" {
		t.Errorf("description = %q, want a stable Claude Agent description", obj["description"])
	}
	if _, kept := obj["tasks"]; !kept {
		t.Error("original tasks array should stay alongside the synthesized prompt")
	}

	// Malformed or empty tasks stay untouched rather than fabricating input.
	if got := claudeFacingToolInput("parallel_tasks", json.RawMessage(`{"tasks":[]}`), ""); string(got) != `{"tasks":[]}` {
		t.Errorf("empty tasks = %s, want passthrough", got)
	}
}

func TestClaudeFacingToolInputPassthroughEdgeCases(t *testing.T) {
	if got := claudeFacingToolInput("write_file", json.RawMessage(""), ""); string(got) != "" {
		t.Errorf("empty args = %q, want empty passthrough", got)
	}
	if got := claudeFacingToolInput("write_file", json.RawMessage("not json"), ""); string(got) != "not json" {
		t.Errorf("malformed args = %q, want unchanged passthrough", got)
	}
}

func TestDecideOutcome(t *testing.T) {
	cases := []struct {
		name   string
		event  Event
		format string
		r      SpawnResult
		want   Decision
	}{
		{"pass", PreToolUse, "", SpawnResult{ExitCode: 0}, DecisionPass},
		{"block-exit2", PreToolUse, "", SpawnResult{ExitCode: 2}, DecisionBlock},
		{"exit2-nonblocking-warns", PostToolUse, "", SpawnResult{ExitCode: 2}, DecisionWarn},
		{"permission-exit2-warns", PermissionRequest, "", SpawnResult{ExitCode: 2}, DecisionWarn},
		{"other-nonzero-warns", PreToolUse, "", SpawnResult{ExitCode: 1}, DecisionWarn},
		// tl-1245: UserPromptSubmit is observation-only — a hook must never be
		// able to drop the user's submission, so a timeout (or exit 2) warns
		// instead of blocking.
		{"userpromptsubmit-timeout-warns", UserPromptSubmit, "", SpawnResult{TimedOut: true}, DecisionWarn},
		{"userpromptsubmit-exit2-warns", UserPromptSubmit, "", SpawnResult{ExitCode: 2}, DecisionWarn},
		{"permission-timeout-warns", PermissionRequest, "", SpawnResult{TimedOut: true}, DecisionWarn},
		{"timeout-nonblocking", Stop, "", SpawnResult{TimedOut: true}, DecisionWarn},
		{"spawn-error", PreToolUse, "", SpawnResult{SpawnErr: os.ErrNotExist}, DecisionError},
		// Claude's own PermissionRequest contract blocks on exit 2/timeout the
		// same way PreToolUse does; native Reasonix PermissionRequest hooks
		// (format == "") stay advisory-only, verified above.
		{"claude-permission-exit2-blocks", PermissionRequest, "claude", SpawnResult{ExitCode: 2}, DecisionBlock},
		{"claude-permission-timeout-blocks", PermissionRequest, "claude", SpawnResult{TimedOut: true}, DecisionBlock},
	}
	for _, c := range cases {
		h := ResolvedHook{Event: c.event, HookConfig: HookConfig{PayloadFormat: c.format}}
		if got := decideOutcome(h, c.r); got != c.want {
			t.Errorf("%s: decideOutcome = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestClaudeJSONDeny(t *testing.T) {
	cases := []struct {
		name       string
		event      Event
		stdout     string
		wantDeny   bool
		wantReason string
	}{
		{
			name:       "pretooluse-permission-decision-deny",
			event:      PreToolUse,
			stdout:     `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"rm -rf blocked"}}`,
			wantDeny:   true,
			wantReason: "rm -rf blocked",
		},
		{
			name:     "pretooluse-permission-decision-allow",
			event:    PreToolUse,
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`,
			wantDeny: false,
		},
		{
			name:       "permissionrequest-decision-behavior-deny",
			event:      PermissionRequest,
			stdout:     `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny"}}}`,
			wantDeny:   true,
			wantReason: "",
		},
		{
			name:     "non-json-stdout-never-denies",
			event:    PreToolUse,
			stdout:   "looks fine",
			wantDeny: false,
		},
		{
			name:     "unsupported-event-never-denies",
			event:    PostToolUse,
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PostToolUse","permissionDecision":"deny"}}`,
			wantDeny: false,
		},
		{
			name:       "userpromptsubmit-top-level-decision-block",
			event:      UserPromptSubmit,
			stdout:     `{"decision":"block","reason":"prompt contains a secret"}`,
			wantDeny:   true,
			wantReason: "prompt contains a secret",
		},
		{
			name:     "userpromptsubmit-top-level-decision-approve",
			event:    UserPromptSubmit,
			stdout:   `{"decision":"approve"}`,
			wantDeny: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deny, reason := claudeJSONDeny(c.event, c.stdout)
			if deny != c.wantDeny {
				t.Errorf("deny = %v, want %v", deny, c.wantDeny)
			}
			if reason != c.wantReason {
				t.Errorf("reason = %q, want %q", reason, c.wantReason)
			}
		})
	}
}

func TestClaudeJSONAllow(t *testing.T) {
	if !claudeJSONAllow(PermissionRequest, `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`) {
		t.Error(`PermissionRequest decision.behavior "allow" should report allow`)
	}
	if claudeJSONAllow(PermissionRequest, `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny"}}}`) {
		t.Error(`decision.behavior "deny" must not report allow`)
	}
	if claudeJSONAllow(PreToolUse, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`) {
		t.Error("only PermissionRequest carries an auto-allow decision")
	}
}

func TestParseOutputSessionStartJSONAdditionalContext(t *testing.T) {
	out, warnings := ParseOutput(SessionStart, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Load conventions."}}`)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if out.AdditionalContext != "Load conventions." {
		t.Fatalf("AdditionalContext = %q, want context", out.AdditionalContext)
	}
}

func TestParseOutputSessionStartPlainText(t *testing.T) {
	out, warnings := ParseOutput(SessionStart, "  Load workspace notes.  ")
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if out.AdditionalContext != "Load workspace notes." {
		t.Fatalf("AdditionalContext = %q, want plain text", out.AdditionalContext)
	}
}

func TestParseOutputRejectsMismatchedEvent(t *testing.T) {
	out, warnings := ParseOutput(SessionStart, `{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"wrong"}}`)
	if out.AdditionalContext != "" {
		t.Fatalf("AdditionalContext = %q, want empty", out.AdditionalContext)
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one warning", warnings)
	}
}

func TestParseOutputInvalidJSONWarns(t *testing.T) {
	out, warnings := ParseOutput(SessionStart, `{"hookSpecificOutput":`)
	if out.AdditionalContext != "" {
		t.Fatalf("AdditionalContext = %q, want empty", out.AdditionalContext)
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one warning", warnings)
	}
}

func TestRunStopsAtFirstBlock(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "first"}, Event: PreToolUse, Scope: ScopeProject},
		{HookConfig: HookConfig{Command: "second"}, Event: PreToolUse, Scope: ScopeProject},
	}
	var ran []string
	spawner := func(_ context.Context, in SpawnInput) SpawnResult {
		ran = append(ran, in.Command)
		return SpawnResult{ExitCode: 2} // first blocks
	}
	rep := Run(context.Background(), Payload{Event: PreToolUse, ToolName: "bash"}, hooks, spawner)
	if !rep.Blocked {
		t.Error("report should be blocked")
	}
	if len(ran) != 1 || ran[0] != "first" {
		t.Errorf("should stop after the first block, ran %v", ran)
	}
}

func TestRunHonorsClaudeJSONDenyOnExitZero(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "guard", PayloadFormat: "claude"}, Event: PreToolUse},
	}
	denyJSON := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"rm -rf blocked"}}`
	rep := Run(context.Background(), Payload{Event: PreToolUse, ToolName: "bash"}, hooks,
		func(_ context.Context, in SpawnInput) SpawnResult { return SpawnResult{ExitCode: 0, Stdout: denyJSON} })
	if !rep.Blocked {
		t.Fatal("exit-0 hook with a Claude JSON deny decision should block")
	}
	if rep.Outcomes[0].Decision != DecisionBlock {
		t.Errorf("Decision = %s, want block", rep.Outcomes[0].Decision)
	}
}

func TestRunNativeHookIgnoresPermissionDecisionField(t *testing.T) {
	// A native (non-Claude) hook's stdout happening to contain a field named
	// "permissionDecision" must not gain new blocking power — only imported
	// Claude hooks (PayloadFormat "claude") opt into that contract.
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "guard"}, Event: PreToolUse},
	}
	denyJSON := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny"}}`
	rep := Run(context.Background(), Payload{Event: PreToolUse, ToolName: "bash"}, hooks,
		func(_ context.Context, in SpawnInput) SpawnResult { return SpawnResult{ExitCode: 0, Stdout: denyJSON} })
	if rep.Blocked {
		t.Fatal("native hook JSON output should not be interpreted as a Claude deny decision")
	}
}

func TestRunClaudePermissionRequestExit2Blocks(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "guard", PayloadFormat: "claude"}, Event: PermissionRequest},
	}
	rep := Run(context.Background(), Payload{Event: PermissionRequest, ToolName: "bash"}, hooks,
		func(_ context.Context, in SpawnInput) SpawnResult { return SpawnResult{ExitCode: 2} })
	if !rep.Blocked {
		t.Fatal("Claude-imported PermissionRequest hook exiting 2 should block")
	}
}

func TestRunClaudePermissionRequestJSONAllow(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "guard", PayloadFormat: "claude"}, Event: PermissionRequest},
	}
	allowJSON := `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`
	rep := Run(context.Background(), Payload{Event: PermissionRequest, ToolName: "bash"}, hooks,
		func(_ context.Context, in SpawnInput) SpawnResult { return SpawnResult{ExitCode: 0, Stdout: allowJSON} })
	if rep.Blocked {
		t.Fatal("an allow decision must not block")
	}
	if !rep.Allowed {
		t.Fatal("exit-0 hook with a Claude JSON allow decision should set Report.Allowed")
	}
}

// tl-1245: the UserPromptSubmit domain is observation-only. A Claude-style
// top-level decision:"block" used to convert into a blocking outcome and drop
// the user's submission (the route_guard incident: a global hook's block
// banner aborted the turn before it started). It must surface as a warning
// carrying the reason while the turn proceeds.
func TestRunUserPromptSubmitJSONBlockDowngradesToWarning(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "guard", PayloadFormat: "claude"}, Event: UserPromptSubmit},
	}
	denyJSON := `{"decision":"block","reason":"prompt contains a secret"}`
	rep := Run(context.Background(), Payload{Event: UserPromptSubmit}, hooks,
		func(_ context.Context, in SpawnInput) SpawnResult { return SpawnResult{ExitCode: 0, Stdout: denyJSON} })
	if rep.Blocked {
		t.Fatal("a UserPromptSubmit block decision must never drop the user's submission")
	}
	if len(rep.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(rep.Outcomes))
	}
	if rep.Outcomes[0].Decision != DecisionWarn {
		t.Errorf("Decision = %s, want warn (block downgraded, reason still surfaced)", rep.Outcomes[0].Decision)
	}
	if rep.Outcomes[0].Stdout != "prompt contains a secret" {
		t.Errorf("block reason must survive as the surfaced stdout, got %q", rep.Outcomes[0].Stdout)
	}
}

// tl-1245 repro (the route_guard incident, native path): a global
// UserPromptSubmit hook exiting 2 with a warning banner used to set
// report.Blocked, which made PromptSubmit abort the turn — the user's message
// was silently dropped. Exit 2 must warn instead; the banner text stays
// visible and the turn proceeds.
func TestRunUserPromptSubmitExit2WarnsInsteadOfBlocking(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "route_guard.bat"}, Event: UserPromptSubmit},
	}
	rep := Run(context.Background(), Payload{Event: UserPromptSubmit}, hooks,
		func(_ context.Context, in SpawnInput) SpawnResult {
			return SpawnResult{ExitCode: 2, Stdout: "[route_guard] capability-route warning"}
		})
	if rep.Blocked {
		t.Fatal("exit 2 on UserPromptSubmit must never drop the user's submission")
	}
	if len(rep.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(rep.Outcomes))
	}
	if rep.Outcomes[0].Decision != DecisionWarn {
		t.Errorf("Decision = %s, want warn", rep.Outcomes[0].Decision)
	}
	if rep.Outcomes[0].Stdout != "[route_guard] capability-route warning" {
		t.Errorf("warning banner must stay visible, got %q", rep.Outcomes[0].Stdout)
	}
}

// tl-1245: a timed-out UserPromptSubmit hook used to block the same way an
// exit 2 did. A slow observation hook must not be able to drop the user's
// submission either.
func TestRunUserPromptSubmitTimeoutWarnsInsteadOfBlocking(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "slow-guard"}, Event: UserPromptSubmit},
	}
	rep := Run(context.Background(), Payload{Event: UserPromptSubmit}, hooks,
		func(_ context.Context, in SpawnInput) SpawnResult { return SpawnResult{TimedOut: true} })
	if rep.Blocked {
		t.Fatal("a timed-out UserPromptSubmit hook must never drop the user's submission")
	}
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Decision != DecisionWarn {
		t.Fatalf("timeout on UserPromptSubmit = %+v, want a single warn outcome", rep.Outcomes)
	}
}

func TestRunFiltersByEventAndTool(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "a", Match: "bash"}, Event: PreToolUse},
		{HookConfig: HookConfig{Command: "b", Match: "read_file"}, Event: PreToolUse},
		{HookConfig: HookConfig{Command: "c"}, Event: PostToolUse},
	}
	var ran []string
	spawner := func(_ context.Context, in SpawnInput) SpawnResult {
		ran = append(ran, in.Command)
		return SpawnResult{ExitCode: 0}
	}
	Run(context.Background(), Payload{Event: PreToolUse, ToolName: "bash"}, hooks, spawner)
	if len(ran) != 1 || ran[0] != "a" {
		t.Errorf("only the matching PreToolUse hook should run, got %v", ran)
	}
}

func TestRunClaudePayloadAndDirectArgs(t *testing.T) {
	hooks := []ResolvedHook{{
		HookConfig: HookConfig{
			Command:       "/tmp/agent-critter",
			Argv:          []string{"--hook"},
			ExecutionMode: ExecutionExec,
			PayloadFormat: "claude",
		},
		Event: PostToolUseFailure,
	}}
	var input SpawnInput
	Run(context.Background(), Payload{
		Event: PostToolUseFailure, SessionID: "session-1", Cwd: "/workspace",
		ToolName: "bash", ToolArgs: json.RawMessage(`{"command":"false"}`),
		ToolResult: "remote: denied", Error: "exit 1",
	}, hooks, func(_ context.Context, in SpawnInput) SpawnResult { input = in; return SpawnResult{ExitCode: 0} })
	if input.Command != "/tmp/agent-critter" || input.Mode != ExecutionExec || len(input.Args) != 1 || input.Args[0] != "--hook" {
		t.Fatalf("direct hook input = %+v", input)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(input.Stdin), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["hook_event_name"] != string(PostToolUseFailure) || payload["session_id"] != "session-1" || payload["error"] != "exit 1" {
		t.Fatalf("Claude payload = %#v", payload)
	}
	if payload["tool_name"] != "Bash" {
		t.Fatalf("Claude payload tool_name = %v, want the Claude vocabulary name Bash for Reasonix tool bash", payload["tool_name"])
	}
	response, ok := payload["tool_response"].(map[string]any)
	if !ok || response["stdout"] != "remote: denied" || response["stderr"] != "exit 1" || response["interrupted"] != false {
		t.Fatalf("Claude tool_response = %#v, want Claude's Bash shape {stdout, stderr, interrupted}", payload["tool_response"])
	}
	if _, exists := payload["event"]; exists {
		t.Fatalf("native payload field leaked into Claude payload: %#v", payload)
	}
}

// TestRunClaudeWriteFileGuardFiresAndSeesFilePath is an end-to-end check that
// a Claude plugin's "block writes to secrets" style PreToolUse guard —
// matcher "Write", reading .tool_input.file_path — actually fires against a
// Reasonix write_file call and sees the absolute target path Claude's
// file-tool contract specifies.
func TestRunClaudeWriteFileGuardFiresAndSeesFilePath(t *testing.T) {
	cwd := t.TempDir()
	hooks := []ResolvedHook{{
		HookConfig: HookConfig{Command: "guard", Match: "Write", PayloadFormat: "claude"},
		Event:      PreToolUse,
	}}
	var input SpawnInput
	Run(context.Background(), Payload{
		Event: PreToolUse, Cwd: cwd, ToolName: "write_file",
		ToolArgs: json.RawMessage(`{"path":"secrets/.env","content":"KEY=1"}`),
	}, hooks, func(_ context.Context, in SpawnInput) SpawnResult { input = in; return SpawnResult{ExitCode: 0} })
	if input.Command == "" {
		t.Fatal(`matcher "Write" did not fire for Reasonix tool "write_file"`)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(input.Stdin), &payload); err != nil {
		t.Fatal(err)
	}
	toolInput, ok := payload["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("tool_input = %#v, want an object", payload["tool_input"])
	}
	if want := filepath.Join(cwd, "secrets", ".env"); toolInput["file_path"] != want {
		t.Fatalf(`tool_input.file_path = %v, want absolute %q (a prefix-matching guard must see the path the tool accesses)`, toolInput["file_path"], want)
	}
	if _, hasPath := toolInput["path"]; hasPath {
		t.Fatalf("tool_input still has Reasonix's \"path\" key: %#v", toolInput)
	}
}

// TestRunClaudeAgentGuardFiresAndSeesRequiredFields covers the full matcher to
// stdin path for a dedicated Reasonix subagent wrapper. Claude Agent requires
// both prompt and description even though the wrapper only accepts task.
func TestRunClaudeAgentGuardFiresAndSeesRequiredFields(t *testing.T) {
	hooks := []ResolvedHook{{
		HookConfig: HookConfig{Command: "guard", Match: "Agent", PayloadFormat: "claude"},
		Event:      PreToolUse,
	}}
	var input SpawnInput
	Run(context.Background(), Payload{
		Event: PreToolUse, ToolName: "security_review",
		ToolArgs: json.RawMessage(`{"task":"audit the auth changes"}`),
	}, hooks, func(_ context.Context, in SpawnInput) SpawnResult { input = in; return SpawnResult{ExitCode: 0} })
	if input.Command == "" {
		t.Fatal(`matcher "Agent" did not fire for Reasonix tool "security_review"`)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(input.Stdin), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["tool_name"] != "Agent" {
		t.Fatalf("tool_name = %v, want Agent", payload["tool_name"])
	}
	toolInput, ok := payload["tool_input"].(map[string]any)
	if !ok || toolInput["prompt"] != "audit the auth changes" || toolInput["description"] != "Review security risks" {
		t.Fatalf("tool_input = %#v, want Claude Agent prompt and description", payload["tool_input"])
	}
}

func TestClaudeToolResponsePreservesPlainText(t *testing.T) {
	stdin := marshalPayload(Payload{Event: PostToolUse, ToolName: "read_file", ToolResult: "plain output"}, "claude")
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdin), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["tool_response"] != "plain output" {
		t.Fatalf("tool_response = %#v, want plain output", payload["tool_response"])
	}
}

// TestClaudeToolResponseBashShape checks that a Bash tool_response is the
// object Claude's contract (and the official security-guidance plugin's
// commit/push checks) expect — {stdout, stderr, interrupted} — never a bare
// string, and never raw JSON even when the command's output happens to be a
// valid JSON document.
func TestClaudeToolResponseBashShape(t *testing.T) {
	stdin := marshalPayload(Payload{Event: PostToolUse, ToolName: "bash", ToolResult: `{"looks":"like json"}`}, "claude")
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdin), &payload); err != nil {
		t.Fatal(err)
	}
	response, ok := payload["tool_response"].(map[string]any)
	if !ok {
		t.Fatalf("tool_response = %#v, want an object", payload["tool_response"])
	}
	if response["stdout"] != `{"looks":"like json"}` || response["stderr"] != "" || response["interrupted"] != false {
		t.Fatalf("tool_response = %#v, want {stdout: <combined output>, stderr: \"\", interrupted: false}", response)
	}

	// An interrupted failure carries the error and the interrupt flag.
	stdin = marshalPayload(Payload{
		Event: PostToolUseFailure, ToolName: "bash",
		ToolResult: "partial", Error: "context canceled", IsInterrupt: true,
	}, "claude")
	if err := json.Unmarshal([]byte(stdin), &payload); err != nil {
		t.Fatal(err)
	}
	response, ok = payload["tool_response"].(map[string]any)
	if !ok || response["stdout"] != "partial" || response["stderr"] != "context canceled" || response["interrupted"] != true {
		t.Fatalf("failure tool_response = %#v, want {stdout, stderr, interrupted:true}", payload["tool_response"])
	}

	// PreToolUse has no result yet: no fabricated Bash response object.
	stdin = marshalPayload(Payload{Event: PreToolUse, ToolName: "bash", ToolArgs: json.RawMessage(`{"command":"ls"}`)}, "claude")
	if err := json.Unmarshal([]byte(stdin), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["tool_response"] != "" {
		t.Fatalf("PreToolUse tool_response = %#v, want the empty passthrough", payload["tool_response"])
	}
}

func TestRunAsyncHookReturnsBeforeSpawnerFinishes(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	hooks := []ResolvedHook{{HookConfig: HookConfig{Command: "critter", Async: true}, Event: Stop}}
	rep := Run(context.Background(), Payload{Event: Stop}, hooks, func(context.Context, SpawnInput) SpawnResult {
		close(started)
		<-release
		return SpawnResult{ExitCode: 0}
	})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Decision != DecisionPass {
		t.Fatalf("report = %+v", rep)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("async hook did not start")
	}
	close(release)
}

func TestRunFiltersPermissionRequestByTool(t *testing.T) {
	hooks := []ResolvedHook{
		{HookConfig: HookConfig{Command: "a", Match: "bash"}, Event: PermissionRequest},
		{HookConfig: HookConfig{Command: "b", Match: "read_file"}, Event: PermissionRequest},
		{HookConfig: HookConfig{Command: "c"}, Event: Notification},
	}
	var ran []string
	spawner := func(_ context.Context, in SpawnInput) SpawnResult {
		ran = append(ran, in.Command)
		return SpawnResult{ExitCode: 0}
	}
	Run(context.Background(), Payload{Event: PermissionRequest, ToolName: "bash"}, hooks, spawner)
	if len(ran) != 1 || ran[0] != "a" {
		t.Errorf("only the matching PermissionRequest hook should run, got %v", ran)
	}
}

// Task 314: a timed-out blocking hook still fails closed (the decideOutcome
// matrix pins that) — this pins the other half of the fix: the message the
// user/agent sees must say why it happened and what to do next, instead of
// the old bare "hook timed out after 5s". Blocking copy is pinned on
// PreToolUse explicitly (tl1234: zero-value hooks are observation events and
// carry their own copy — see TestStderrForTimeoutObservationEventsSayTurnProceeds).
func TestStderrForTimeoutGivesActionableGuidance(t *testing.T) {
	h := ResolvedHook{HookConfig: HookConfig{Command: "gate.bat"}, Event: PreToolUse}
	msg := stderrFor(SpawnResult{TimedOut: true}, 5*time.Second, h)
	if !strings.HasPrefix(msg, "hook timed out after 5s") {
		t.Fatalf("timeout message must keep its searchable prefix, got %q", msg)
	}
	for _, want := range []string{
		"retry the tool once",
		`raise this hook's "timeout" in settings.json`,
		"fail-closed",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("timeout message missing %q:\n%s", want, msg)
		}
	}
}

// tl1234 reopen (20261225): UserPromptSubmit is observation-only since tl-1245
// (warn, turn proceeds), but the shared copy claimed "fail-closed" — exactly
// what the global/UserPromptSubmit alarm showed. Copy must match per event class.
func TestStderrForTimeoutObservationEventsSayTurnProceeds(t *testing.T) {
	h := ResolvedHook{HookConfig: HookConfig{Command: "reasonix-computer-use.bat"},
		Event: UserPromptSubmit, Scope: ScopeGlobal}
	msg := stderrFor(SpawnResult{TimedOut: true}, 5*time.Second, h)
	if !strings.HasPrefix(msg, "hook timed out after 5s") {
		t.Fatalf("timeout message must keep its searchable prefix, got %q", msg)
	}
	for _, want := range []string{
		"observation-only",
		"the turn proceeds",
		`raise this hook's "timeout" in settings.json`,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("observation-event timeout message missing %q:\n%s", want, msg)
		}
	}
	for _, banned := range []string{"fail-closed", "blocked"} {
		if strings.Contains(msg, banned) {
			t.Fatalf("observation-event timeout message must not claim %q (the turn proceeds):\n%s", banned, msg)
		}
	}
}

// tl1234 验收「文案/字段对偶」：告警文案让用户去 settings.json 调 "timeout"，
// 该字段必须真实被解析并生效——全局条目声明 15000 就要用 15000，缺省才落
// defaultTimeout。字段失配时本用例红。
func TestSettingsJSONTimeoutFieldIsHonored(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"hooks":{"UserPromptSubmit":[{"command":"C:\\skills\\Reasonix-computer-use\\reasonix-computer-use.bat","args":["--hook"],"timeout":15000}]}}`)

	got := Load(LoadOptions{HomeDir: home})
	if len(got) != 1 {
		t.Fatalf("Load hooks = %d, want one global hook", len(got))
	}
	if got[0].Event != UserPromptSubmit || got[0].Scope != ScopeGlobal {
		t.Fatalf("resolved hook = %+v", got[0])
	}
	if d := got[0].timeout(); d != 15*time.Second {
		t.Fatalf("settings.json timeout field not honored: got %v, want 15s", d)
	}

	home = t.TempDir()
	writeSettings(t, home, `{"hooks":{"UserPromptSubmit":[{"command":"x.bat","args":["--hook"]}]}}`)
	got = Load(LoadOptions{HomeDir: home})
	if len(got) != 1 {
		t.Fatalf("Load hooks = %d, want one global hook", len(got))
	}
	if d := got[0].timeout(); d != defaultTimeout(UserPromptSubmit) {
		t.Fatalf("missing timeout must fall back to the event default: got %v, want %v",
			d, defaultTimeout(UserPromptSubmit))
	}
}

// tl1845 验收③：plugin 作用域的 hook（如 computer-use 的 UserPromptSubmit 条目）
// timeout 落在插件 manifest 条目上，settings.json 里根本没有这条可调——超时
// 文案必须指到真正能改的地方（manifest 文件），否则用户照文案找不到字段
// （20261127 报障原话「配置里没这个字段可调」）。
func TestStderrForTimeoutNamesPluginManifestForPluginHooks(t *testing.T) {
	h := ResolvedHook{HookConfig: HookConfig{Command: "reasonix-computer-use.bat"}, Scope: ScopePlugin, Source: "C:/skills/computer-use/reasonix-plugin.json"}
	msg := stderrFor(SpawnResult{TimedOut: true}, 5*time.Second, h)
	if !strings.Contains(msg, "reasonix-plugin.json") {
		t.Fatalf("plugin-scope timeout hint must name the hook's manifest file, got:\n%s", msg)
	}
	if !strings.Contains(msg, `"timeout"`) {
		t.Fatalf("plugin-scope timeout hint must name the timeout field, got:\n%s", msg)
	}
}
