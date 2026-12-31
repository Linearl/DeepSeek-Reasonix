package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"reasonix/internal/hook"
	"reasonix/internal/sandbox"
	"reasonix/internal/tool"
)

// bashDescriptionFieldPrompt is the describe() guidance for the bash tool's
// optional description argument (tl1613, modeled on zcode's
// BASH_DESCRIPTION_FIELD_PROMPT). The UI shows this text as the collapsed
// card's human title while the raw command stays in the expandable body, so
// the guidance tells the model to write for a reader who never sees the
// command. The string is pre-escaped for direct embedding in the schema JSON
// (literal \n and \" sequences inside a Go raw string).
const bashDescriptionFieldPrompt = `Clear, concise description of what this command does, in active voice, written in the user's language (the conversation's language). Never use words like \"complex\" or \"risk\" - just describe what it does.\n\nSay what the command does in plain words: do not echo the command's text, its flags, or file paths - the user reads this description, often without seeing the command.\n\nFor simple commands (git, go test, package managers), keep it brief (5-10 words):\n- ls → \"List files in current directory\"\n- git status → \"Show working tree status\"\n- go build ./... → \"Build all packages\"\n\nFor commands that are harder to parse at a glance (piped commands, obscure flags), add enough context to clarify what it does:\n- find . -name \"*.tmp\" -exec rm {} \\; → \"Find and delete all .tmp files recursively\"\n- git reset --hard origin/main → \"Discard all local changes and match remote main\"\n- curl -s url | jq '.data[]' → \"Fetch JSON from URL and extract data array elements\"`

func (bash) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","description":"Shell command to execute"},"description":{"type":"string","description":"` + bashDescriptionFieldPrompt + `"},"run_in_background":{"type":"boolean","description":"Run detached: returns a job id immediately and keeps running across turns (no foreground timeout). Read new output with bash_output, wait with wait, stop it with kill_shell. Use for long-running commands like servers, watchers, or builds you don't need to block on."},"timeout":{"type":"integer","description":"Foreground timeout for this call, in milliseconds. Values above 600000 are clamped to 600000 (10 minutes). Omit to use the host's configured foreground cap. Ignored when run_in_background is set (background jobs have no foreground timeout)."},"preserve_background_processes":{"type":"boolean","description":"After the shell command exits normally, keep any process-group members it intentionally left behind. Use only for deliberate daemonization, browser/GUI/session launchers such as playwright-cli open, or nohup/disown/setsid; cancellation and timeouts still kill the process group."},"additional_write_dirs":{"type":"array","items":{"type":"string"},"description":"Directories this command must write outside the workspace. Directories only, no globs. Accepts absolute paths, workspace-relative paths, ~, and ${HOME}. Request the smallest set needed; the host will not infer paths from the command text."},"justification":{"type":"string","description":"Required when additional_write_dirs is non-empty. Explain why those directories must be writable."}},"required":["command"]}`)
}

func (b bash) DeclareWriteAccess(args json.RawMessage) (tool.WriteAccessDeclaration, error) {
	var p bashParams
	if err := json.Unmarshal(args, &p); err != nil {
		return tool.WriteAccessDeclaration{}, fmt.Errorf("invalid args: %w", err)
	}
	if err := validateBashWriteDirs(p); err != nil {
		return tool.WriteAccessDeclaration{}, err
	}
	return tool.WriteAccessDeclaration{Directories: append([]string(nil), p.AdditionalWriteDirs...), Justification: strings.TrimSpace(p.Justification)}, nil
}

func validateBashWriteDirs(p bashParams) error {
	if len(p.AdditionalWriteDirs) == 0 {
		return nil
	}
	if strings.TrimSpace(p.Justification) == "" {
		return fmt.Errorf("justification is required when additional_write_dirs is set")
	}
	for _, dir := range p.AdditionalWriteDirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return fmt.Errorf("additional_write_dirs entries must be non-empty directories")
		}
		if strings.ContainsAny(dir, "*?[") {
			return fmt.Errorf("additional_write_dirs %q must be a concrete directory, not a glob", dir)
		}
	}
	return nil
}

func validateBashParams(p bashParams) error {
	if p.Command == "" {
		return fmt.Errorf("command is required")
	}
	return validateBashWriteDirs(p)
}

func bashPreflightFailure(ex *tool.ShellExecution, start time.Time, err error) (tool.DetailedResult, error) {
	ex.State = tool.ShellStateNotRun
	ex.FailurePhase = tool.ShellPhasePreflight
	ex.MutationRisk = tool.ShellMutationNotStarted
	ex.DurationMs = time.Since(start).Milliseconds()
	return tool.DetailedResult{Execution: ex}, err
}

func (b bash) appendWriteHints(ctx context.Context, out string, err error, p bashParams, wrapped bool) string {
	out = appendSessionDataHint(out, b.guard.CommandHint(b.workDir, p.Command))
	if wrapped {
		out = appendSandboxWriteHint(ctx, out, err, p, b.specForCall(ctx))
	}
	return out
}

func (b bash) specForCall(ctx context.Context) sandbox.Spec {
	spec := b.sb
	if b.rootSet != nil {
		spec.WriteRoots = b.rootSet.EffectiveSandboxRoots(ctx)
	} else if extra := sandbox.PerCallWriteRoots(ctx); len(extra) > 0 {
		spec.WriteRoots = sandbox.CollapseWriteRoots(append(append([]string{}, spec.WriteRoots...), extra...))
	}
	if spec.ProtectedWriteRoots == nil && b.guard.stateRoot != "" {
		spec.ProtectedWriteRoots = sandbox.ProtectedWriteRoots(b.guard.stateRoot)
	}
	return spec
}

func bashWriteDeniedHint() string {
	return "The OS sandbox blocked a write outside the approved writable roots. Retry the same command with structured additional_write_dirs naming the exact directories (no globs), plus a justification. Example: {\"command\":\"mkdir -p ~/.local/bin && cp tool ~/.local/bin/tool\",\"additional_write_dirs\":[\"~/.local\"],\"justification\":\"install the user-requested local command\"}. Do not retry unconfined and do not omit the directories."
}

func looksLikeSandboxWriteDenial(out string, err error) bool {
	msg := strings.ToLower(out)
	if err != nil {
		msg += "\n" + strings.ToLower(err.Error())
	}
	for _, needle := range []string{
		"operation not permitted",
		"read-only file system",
		"erofs",
		"permission denied",
		"sandbox",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func appendSandboxWriteHint(ctx context.Context, out string, err error, p bashParams, spec sandbox.Spec) string {
	if !spec.Enforce() || len(p.AdditionalWriteDirs) > 0 || !looksLikeSandboxWriteDenial(out, err) {
		return out
	}
	if hook.InSubagentContext(ctx) {
		return appendSessionDataHint(out, "The OS sandbox blocked a write outside the approved writable roots. Ask the parent agent to request write access to the required directories.")
	}
	return appendSessionDataHint(out, bashWriteDeniedHint())
}
