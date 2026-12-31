package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"reasonix/internal/tool"
)

// tl2623 —— provider-visible 的一等委派入口：路由壳直接转发 TaskTool/
// ReadOnlyTaskTool（逻辑唯一源，session_hub L0 先例），action=list 返回
// 实时类型目录；回执/防重复/边界细节见各声明处注释与任务书 tl2623-body。

// AgentTypeEntry is one directory row of the agent-type catalog (built-in
// subagent skills, installed runAs=subagent skills, custom agents); status is
// resolved at query/call time from the live lookup, never rewritten mid-session.
type AgentTypeEntry struct {
	Name        string // the agent_type value
	Description string // responsibility line (职责)
	Source      string // builtin | skill | custom
	ReadOnly    bool   // whether the profile dispatches a read-only worker
}

// Agent type directory statuses (任务书第 3 条: available/disabled/unsupported).
const (
	agentTypeAvailable   = "available"
	agentTypeDisabled    = "disabled"
	agentTypeUnsupported = "unsupported"
)

// agentToolAction vocabulary. "dispatch" is the default so the common call
// shape stays {prompt, ...} — the zcode Agent surface without an action key.
const (
	agentActionDispatch = "dispatch"
	agentActionList     = "list"
)

// agentDispatchHistoryLimit bounds the anti-duplication ring: exact-match over
// the last N normalized prompts (第 6 条). The notice is the guard, not a wall.
const agentDispatchHistoryLimit = 32

// agentDispatchRecord is one anti-duplication history row.
type agentDispatchRecord struct {
	normalizedPrompt string
	agentType        string
	ref              string
	background       bool
}

// agentDispatchEnvelope is the routing subset of the agent call arguments.
type agentDispatchEnvelope struct {
	Action    string `json:"action"`
	AgentType string `json:"agent_type"`
	Profile   string `json:"profile"`
	ReadOnly  bool   `json:"read_only"`
	Prompt    string `json:"prompt"`
}

// AgentTool is the provider-visible first-class delegation entry (tl2623): a
// routing shell over the SAME TaskTool/ReadOnlyTaskTool instances the hidden
// task/read_only_task entries use — identical depth caps, claims, slots, receipts.
type AgentTool struct {
	task     *TaskTool
	readOnly *ReadOnlyTaskTool
	// types enumerates the session's agent-type directory. nil keeps the
	// list action reporting only the default writer dispatch (tests and
	// minimal hosts).
	types func() []AgentTypeEntry

	mu      sync.Mutex
	history []agentDispatchRecord
}

// NewAgentTool wires the first-class entry to the session's dispatch tools.
// Both arguments are the SAME instances boot registered as task /
// read_only_task; a nil task makes every dispatch fail closed.
func NewAgentTool(task *TaskTool, readOnly *ReadOnlyTaskTool) *AgentTool {
	return &AgentTool{task: task, readOnly: readOnly}
}

// WithAgentTypes installs the session agent-type directory (boot-built:
// builtin subagent skills + custom agents). Nil keeps list minimal.
func (a *AgentTool) WithAgentTypes(types func() []AgentTypeEntry) *AgentTool {
	if a != nil {
		a.types = types
	}
	return a
}

func (*AgentTool) Name() string { return tool.HostAgent }

// SubagentTranscriptPathFor returns the on-disk transcript path for a
// persisted sub-agent ref (tl2623 first-class agent receipt). Empty for
// ephemeral runs, an unconfigured store, or an unknown ref.
func (t *TaskTool) SubagentTranscriptPathFor(ref string) string {
	return t.subagentTranscriptPath(ref)
}

// MaxSubagentDepthLimit exposes the session's configured delegation depth cap
// (tl2623 list action observability). The cap itself is unchanged — the agent
// entry reports it, it does not lift it (任务书第 8 条：硬资源保护不取消).
func (t *TaskTool) MaxSubagentDepthLimit() int {
	return t.maxDepth()
}

// ProfileNamesLookup exposes the session profile resolver so the agent entry
// can validate agent_type at call time (tl2623 第 3 条：调用时强制校验).
func (t *TaskTool) ProfileNamesLookup() ProfileLookup {
	if t == nil {
		return nil
	}
	return t.profileLookup
}

// AllowsBackground reports whether run_in_background is honored on the
// read-only path (task 118 experiment). The agent entry (tl2623) reads it so
// its receipt status matches what the routed tool actually does.
func (r *ReadOnlyTaskTool) AllowsBackground() bool {
	return r != nil && r.allowBackground
}

// Description is the tool's own visibility face (tl2624 owns the system-prompt
// strategy text): dispatch triggers, anti-duplication, and continuation guidance
// mirror TaskTool's "Dispatch these by default" wording, which never reaches the model.
func (*AgentTool) Description() string {
	return "Launch a sub-agent for a focused sub-task — the first-class delegation entry (the hidden task/read_only_task pair rides the same machinery). The sub-agent runs in its own session with a filtered tool list and only its final answer returns to you. When to dispatch (by default): multi-file investigations that would flood this conversation with tool noise, independent sub-tasks that can run in parallel, exploratory work where most reads turn out irrelevant, and research/review/verification that benefits from an independent perspective. Do not dispatch for single-file, single-step changes or work that depends on this conversation's context — do those yourself. Once you have delegated an investigation, do not re-run the same searches yourself — wait for the agent's result. Pass agent_type to select a specialized agent; omit it for the general writer agent. Call with action=\"list\" to enumerate available agent types, their responsibilities, and the delegation limits. Continue an existing sub-agent with continue_from (keeps its context) instead of spawning a fresh one; message a running or ended sub-agent with send_message."
}

func (*AgentTool) Schema() json.RawMessage {
	return json.RawMessage(`{
"type":"object",
"properties":{
  "action":{"type":"string","enum":["dispatch","list"],"description":"dispatch (default) launches a sub-agent; list returns the agent-type directory with availability and delegation limits without launching anything."},
  "prompt":{"type":"string","description":"What the sub-agent should accomplish. Be specific about the deliverable — the sub-agent does not see this conversation. Required for dispatch."},
  "description":{"type":"string","description":"Short label for the sub-task (3-7 words), in the user's language, active voice. Surfaced in the dispatch line so the user sees what's running."},
  "agent_type":{"type":"string","description":"Specialized agent to launch (validated at call time against the live directory; unknown names fail with the supported list). Omit for the general writer agent. Call action=\"list\" to see the current catalog."},
  "read_only":{"type":"boolean","description":"Run an isolated read-only research agent (no writers, installers, memory mutation, or background jobs; bash limited to permission-classified read-only commands). Use for investigations that must not mutate anything."},
  "write_paths":{"type":"array","items":{"type":"string"},"description":"Writer dispatches only: workspace-relative or absolute file/directory paths this agent may modify. Omitting them on a writer claims the whole workspace and serializes against other writers; non-overlapping paths may run in parallel up to max_parallel_writers."},
  "tools":{"type":"array","items":{"type":"string"},"description":"Optional tool whitelist for the sub-agent."},
  "model":{"type":"string","description":"Optional model override for the sub-agent."},
  "effort":{"type":"string","description":"Optional reasoning effort for the sub-agent (e.g. high, max)."},
  "max_steps":{"type":"integer","description":"Optional cap on tool-call rounds.","minimum":1},
  "run_in_background":{"type":"boolean","description":"Run the sub-agent asynchronously: returns a stable agentId immediately and keeps working across turns; collect with wait, or you'll be notified when it finishes."},
  "continue_from":{"type":"string","description":"Continue a prior sub-agent transcript with its full context. Pass only the 'sa_...' agentId from an earlier result."}
},
"required":[]
}`)
}

// ReadOnly is false — the conservative classification mirrors task: a
// sub-agent may invoke writers, so the parallel dispatcher must never race
// two agent calls.
func (*AgentTool) ReadOnly() bool { return false }

// PlanModeSafe stays false: the write-capable default means a dispatch is not
// a planning-safe step. Plan-mode research delegation keeps its existing
// read_only_task / explore surface (unchanged behavior).
func (*AgentTool) PlanModeSafe() bool { return false }

// Execute routes one action. dispatch hands the exact argument object to the
// routed implementation tool after stripping the routing keys (pure parameter
// normalization — the targets own every behavior); list renders the directory.
func (a *AgentTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if a == nil || a.task == nil {
		return "", fmt.Errorf("agent tool is not configured")
	}
	if len(args) == 0 {
		return "", fmt.Errorf("agent requires arguments: {\"action\":\"list\"} or a dispatch object with prompt")
	}
	var envelope agentDispatchEnvelope
	if err := json.Unmarshal(args, &envelope); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	action := strings.TrimSpace(envelope.Action)
	if action == "" {
		action = agentActionDispatch
	}
	switch action {
	case agentActionList:
		return a.list(envelope.AgentType)
	case agentActionDispatch:
		return a.dispatch(ctx, args, envelope)
	default:
		return "", fmt.Errorf("unknown action %q (dispatch|list)", action)
	}
}

// agentListRow is one rendered directory row.
type agentListRow struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
	ReadOnly    bool   `json:"read_only,omitempty"`
	Status      string `json:"status"`
}

// list renders the directory (第 3/7 条): one row per type with live status plus
// the hard delegation limits (第 8 条 — reported, never lifted). A query validates
// one name and reports unsupported instead of the full catalog.
func (a *AgentTool) list(query string) (string, error) {
	query = strings.TrimSpace(query)
	lookup := a.task.ProfileNamesLookup()
	var rows []agentListRow
	if query == "" {
		rows = append(rows, agentListRow{
			Name:        "(default)",
			Description: "General writer sub-agent: multi-step implement/fix/refactor with the parent's filtered tool list.",
			Source:      "builtin",
			Status:      agentTypeAvailable,
		})
	}
	known := map[string]bool{}
	for _, entry := range a.directory() {
		if known[entry.Name] {
			continue
		}
		known[entry.Name] = true
		if query != "" && entry.Name != query {
			continue
		}
		status := agentTypeDisabled
		if lookup != nil {
			if _, ok := lookup(entry.Name); ok {
				status = agentTypeAvailable
			}
		}
		rows = append(rows, agentListRow{Name: entry.Name, Description: entry.Description, Source: entry.Source, ReadOnly: entry.ReadOnly, Status: status})
	}
	if query != "" && !known[query] {
		return "", fmt.Errorf("agent_type %q is %s here; available types: %s (omit agent_type for the general writer agent)",
			query, agentTypeUnsupported, strings.Join(a.supportedNames(), ", "))
	}
	depth, total, writers := a.limits()
	out := struct {
		Agents []agentListRow `json:"agents"`
		Limits struct {
			MaxSubagentDepth       int `json:"max_subagent_depth"`
			MaxSubagentConcurrency int `json:"max_subagent_concurrency"`
			MaxParallelWriters     int `json:"max_parallel_writers"`
		} `json:"limits"`
	}{Agents: rows}
	out.Limits.MaxSubagentDepth = depth
	out.Limits.MaxSubagentConcurrency = total
	out.Limits.MaxParallelWriters = writers
	encoded, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// directory returns the session catalog (nil-safe).
func (a *AgentTool) directory() []AgentTypeEntry {
	if a == nil || a.types == nil {
		return nil
	}
	return a.types()
}

// supportedNames lists directory names for call-time rejection copy.
func (a *AgentTool) supportedNames() []string {
	var names []string
	seen := map[string]bool{}
	for _, entry := range a.directory() {
		if seen[entry.Name] {
			continue
		}
		seen[entry.Name] = true
		names = append(names, entry.Name)
	}
	if len(names) == 0 {
		return []string{"(none registered; omit agent_type)"}
	}
	return names
}

// limits reports the session's hard delegation caps (nil scheduler falls back
// to the same defaults the dispatcher uses).
func (a *AgentTool) limits() (depth, total, writers int) {
	depth = a.task.MaxSubagentDepthLimit()
	total, writers = DefaultMaxSubagentConcurrency, DefaultMaxParallelWriters
	if s := a.task.Scheduler(); s != nil {
		total, writers = s.Limits()
	}
	return depth, total, writers
}

// dispatch validates agent_type at call time (第 3 条), records anti-dup history,
// routes to the writer/read-only tool, and wraps receipt (第 5 条) + duplicate
// notice (第 6 条); the body stays exactly what task/read_only_task return today.
func (a *AgentTool) dispatch(ctx context.Context, args json.RawMessage, envelope agentDispatchEnvelope) (string, error) {
	// Validate before recording the anti-dup history: a rejected dispatch must
	// not leave a ring entry behind.
	if strings.TrimSpace(envelope.Prompt) == "" {
		return "", fmt.Errorf("prompt is required for dispatch (action omitted defaults to dispatch; use {\"action\":\"list\"} for the directory)")
	}
	// agent_type aliases to the task profile face (call-time validation;
	// legacy profile= on the hidden task tool keeps its own unvalidated
	// behavior — compat, 任务书第 7 条).
	agentType := strings.TrimSpace(envelope.AgentType)
	if agentType == "" {
		agentType = strings.TrimSpace(envelope.Profile)
	}
	if agentType != "" {
		lookup := a.task.ProfileNamesLookup()
		if lookup == nil {
			return "", fmt.Errorf("agent_type %q is %s here: no agent directory is configured in this session; omit agent_type for the general writer agent", agentType, agentTypeUnsupported)
		}
		if _, ok := lookup(agentType); !ok {
			return "", fmt.Errorf("agent_type %q is %s here; available types: %s (omit agent_type for the general writer agent)",
				agentType, agentTypeUnsupported, strings.Join(a.supportedNames(), ", "))
		}
	}
	readOnly := envelope.ReadOnly
	if readOnly && a.readOnly == nil {
		return "", fmt.Errorf("read_only dispatch is not configured in this session")
	}
	var p struct {
		RunInBackground bool `json:"run_in_background"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	// Background honoring mirrors read_only_task: the argument only takes
	// effect while the read-only background experiment is on.
	background := p.RunInBackground
	if readOnly {
		background = background && a.readOnly.AllowsBackground()
	}

	normalized := normalizeDispatchPrompt(envelope.Prompt)
	notice := a.recordDispatch(normalized, agentType, background)

	// Route to the SAME implementation instance the hidden entries use; the ref
	// sink captures the persisted transcript id for the receipt without changing
	// the (string, error) contract (subagent_ref.go 上行通道先例).
	dispatchArgs, err := rebindDispatchArgs(args, agentType)
	if err != nil {
		return "", err
	}
	routedCtx := WithSubagentRefSink(ctx)
	var out string
	if readOnly {
		out, err = a.readOnly.Execute(routedCtx, dispatchArgs)
	} else {
		out, err = a.task.Execute(routedCtx, dispatchArgs)
	}
	if err != nil {
		return "", err
	}
	ref := SubagentRef(routedCtx)
	a.rememberRef(normalized, ref)
	return a.renderResult(out, ref, agentType, readOnly, background, notice), nil
}

// rebindDispatchArgs strips the routing keys and renames agent_type→profile so
// the target tool receives its own argument object (session_hub 参数归一先例);
// values ride as raw JSON so each key keeps its exact bytes.
func rebindDispatchArgs(args json.RawMessage, agentType string) (json.RawMessage, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(args, &raw); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	delete(raw, "action")
	delete(raw, "agent_type")
	delete(raw, "read_only")
	if agentType != "" {
		encoded, err := json.Marshal(agentType)
		if err != nil {
			return nil, err
		}
		raw["profile"] = encoded
	}
	forwarded, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	return forwarded, nil
}

// recordDispatch appends the anti-duplication history row and returns the
// duplicate notice for this dispatch (empty when the normalized prompt is new).
func (a *AgentTool) recordDispatch(normalized, agentType string, background bool) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	notice := ""
	for i := range a.history {
		if a.history[i].normalizedPrompt == normalized {
			state := "already dispatched earlier"
			if a.history[i].background {
				state = "already dispatched in the background and may still be running"
			}
			ref := a.history[i].ref
			if ref == "" {
				ref = "(transcript ref pending)"
			}
			notice = fmt.Sprintf("DUPLICATE-DISPATCH notice: this same investigation was %s (agentId %s, agent_type %s). Do not re-run the same searches inline — wait for that agent's result or read it (wait / read_subagent_result). Dispatch again only if you deliberately want a fresh run.",
				state, ref, displayAgentType(a.history[i].agentType))
			break
		}
	}
	a.history = append(a.history, agentDispatchRecord{normalizedPrompt: normalized, agentType: agentType, background: background})
	if len(a.history) > agentDispatchHistoryLimit {
		a.history = a.history[len(a.history)-agentDispatchHistoryLimit:]
	}
	return notice
}

// rememberRef back-fills the transcript ref of the most recent matching
// dispatch so later duplicate notices can name the agentId.
func (a *AgentTool) rememberRef(normalizedPrompt, ref string) {
	if ref == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.history) - 1; i >= 0; i-- {
		if a.history[i].normalizedPrompt == normalizedPrompt {
			a.history[i].ref = ref
			return
		}
	}
}

// renderResult prepends the structured receipt line (第 5 条 — Reasonix's
// equivalent of the zcode agentId/status/outputFile receipt) and the duplicate
// notice; the pre-existing body text is untouched below.
func (a *AgentTool) renderResult(body, ref, agentType string, readOnly, background bool, notice string) string {
	status := "completed"
	if background {
		status = "background"
	}
	receipt := struct {
		AgentID      string `json:"agentId"`
		Status       string `json:"status"`
		AgentType    string `json:"agentType,omitempty"`
		ReadOnly     bool   `json:"readOnly,omitempty"`
		Transcript   string `json:"transcript,omitempty"`
		ResultReader string `json:"resultReader,omitempty"`
		ContinueFrom string `json:"continueFrom,omitempty"`
	}{}
	receipt.AgentID = ref
	receipt.Status = status
	receipt.AgentType = displayAgentType(agentType)
	receipt.ReadOnly = readOnly
	if ref != "" {
		if path := a.task.SubagentTranscriptPathFor(ref); path != "" {
			receipt.Transcript = path
		}
		receipt.ResultReader = "read_subagent_result"
		receipt.ContinueFrom = ref
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return body
	}
	var b strings.Builder
	b.WriteString("<agent-receipt>")
	b.Write(encoded)
	b.WriteString("</agent-receipt>")
	if background {
		b.WriteString("\nDo not duplicate this agent's work — avoid re-reading the same files or re-running the same searches while it runs; you will be notified when it finishes.")
	}
	if notice != "" {
		b.WriteString("\n")
		b.WriteString(notice)
	}
	b.WriteString("\n")
	b.WriteString(body)
	return b.String()
}

// normalizeDispatchPrompt collapses whitespace and case so formatting-only
// repeats still match (deterministic exact-match; no fuzzy similarity).
func normalizeDispatchPrompt(prompt string) string {
	return strings.ToLower(strings.Join(strings.Fields(prompt), " "))
}

func displayAgentType(agentType string) string {
	if strings.TrimSpace(agentType) == "" {
		return "general"
	}
	return agentType
}
