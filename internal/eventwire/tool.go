package eventwire

import (
	"encoding/json"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// Tool is the JSON form of an event.Tool.
type Tool struct {
	HeartbeatReceipt *provider.HeartbeatReceipt `json:"heartbeatReceipt,omitempty"`

	Diagnostic        json.RawMessage       `json:"diagnostic,omitempty"`
	RunState          provider.ToolRunState `json:"runState,omitempty"`
	Verifying         bool                  `json:"verifying,omitempty"`
	ID                string                `json:"id,omitempty"`
	Name              string                `json:"name"`
	Args              string                `json:"args,omitempty" externalizable:"true"`
	ResolvedName      string                `json:"resolvedName,omitempty"`
	CapabilityID      string                `json:"capabilityId,omitempty"`
	Output            string                `json:"output,omitempty" externalizable:"true"`
	Err               string                `json:"err,omitempty" externalizable:"true"`
	ReadOnly          bool                  `json:"readOnly"`
	RiskLevel         string                `json:"riskLevel,omitempty"`
	Destructive       bool                  `json:"destructive,omitempty"`
	Truncated         bool                  `json:"truncated,omitempty"`
	DurationMs        int64                 `json:"durationMs,omitempty"`
	StartedAt         int64                 `json:"startedAt,omitempty"` // unix ms; zero when the call never ran
	EndedAt           int64                 `json:"endedAt,omitempty"`
	Partial           bool                  `json:"partial,omitempty"`
	ArgChars          int                   `json:"argChars,omitempty"`
	ArgsPreview       string                `json:"argsPreview,omitempty"`  // tl1475: bounded head+tail excerpt of still-streaming args; display-only
	TokensPerSec      int                   `json:"tokensPerSec,omitempty"` // tl1912 / #9521: sub-agent live streaming rate (tok/s)
	Refreshed         bool                  `json:"refreshed,omitempty"`
	ParentID          string                `json:"parentId,omitempty"`
	AttemptID         string                `json:"attemptId,omitempty"` // host-local stream_attempt id for speculative partials
	SubagentRef       string                `json:"subagentRef,omitempty"`
	SubagentStatus    string                `json:"subagentStatus,omitempty"`
	SubagentErrorCode string                `json:"subagentErrorCode,omitempty"`
	SubagentRetryable bool                  `json:"subagentRetryable,omitempty"`
	Diff              string                `json:"diff,omitempty" externalizable:"true"`
	Added             int                   `json:"added,omitempty"`
	Removed           int                   `json:"removed,omitempty"`
	Profile           *Profile              `json:"profile,omitempty"`
	Execution         *ShellExecution       `json:"execution,omitempty"`
}

func toWireTool(in event.Tool) *Tool {
	wt := &Tool{
		RunState:   in.RunState,
		Diagnostic: append(json.RawMessage(nil), in.Diagnostic...),
		ID:         in.ID, Name: in.Name, Args: in.Args,
		ResolvedName: in.ResolvedName, CapabilityID: in.CapabilityID,
		Output: in.Output, Err: in.Err,
		ReadOnly: in.ReadOnly, Truncated: in.Truncated,
		RiskLevel: in.RiskLevel, Destructive: in.Destructive,
		Verifying:  in.Verifying,
		DurationMs: in.DurationMs, Partial: in.Partial,
		StartedAt: in.StartedAt, EndedAt: in.EndedAt,
		ArgChars: in.ArgChars, Refreshed: in.Refreshed,
		ArgsPreview:  in.ArgsPreview,
		TokensPerSec: in.TokensPerSec,
		ParentID:     in.ParentID, AttemptID: in.AttemptID,
		Diff: in.Diff, Added: in.Added, Removed: in.Removed,
		SubagentRef: in.SubagentRef, SubagentStatus: in.SubagentStatus,
		SubagentErrorCode: in.SubagentErrorCode, SubagentRetryable: in.SubagentRetryable,
	}
	wt.HeartbeatReceipt = in.HeartbeatReceipt.Confirmed(in.ID, in.Name, in.RunState)
	if in.Profile != nil {
		wt.Profile = &Profile{Model: in.Profile.Model, Effort: in.Profile.Effort}
	}
	if in.Execution != nil {
		wt.Execution = toWireShellExecution(in.Execution)
	}
	return wt
}
