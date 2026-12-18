package contracts

import (
	"context"
	"encoding/json"

	"reasonix/internal/provider"
	"reasonix/internal/provider/openai"
)

// Provider-facing values are aliases so the provider package remains their
// single source of truth while CLI consumers depend on this contract surface.
type (
	Descriptor              = provider.Descriptor
	Config                  = provider.Config
	Request                 = provider.Request
	Chunk                   = provider.Chunk
	ReasoningCapability     = provider.ReasoningCapability
	Message                 = provider.Message
	Pricing                 = provider.Pricing
	Provider                = provider.Provider
	Role                    = provider.Role
	ServerSearchHit         = provider.ServerSearchHit
	Usage                   = provider.Usage
	ProtocolRecoveryRecord  = provider.ProtocolRecoveryRecord
	FinalReadinessRecovery  = provider.FinalReadinessRecovery
	InterruptedTurnRecovery = provider.InterruptedTurnRecovery
	ServerSearchCall        = provider.ServerSearchCall
	ToolCall                = provider.ToolCall
	ToolCallRecord          = provider.ToolCallRecord
	FetchModelsOptions      = openai.FetchModelsOptions
)

const (
	RoleAssistant      = provider.RoleAssistant
	RoleSystem         = provider.RoleSystem
	RoleTool           = provider.RoleTool
	RoleUser           = provider.RoleUser
	SourcesNotProvided = provider.SourcesNotProvided
	ToolRunFailed      = provider.ToolRunFailed
	ChunkDone          = provider.ChunkDone
	LocalOnlyToolID    = provider.LocalOnlyToolID
	LocalOnlyToolName  = provider.LocalOnlyToolName
	MessageOriginHost  = provider.MessageOriginHost
)

func DecodeProtocolRecovery(raw json.RawMessage) (ProtocolRecoveryRecord, bool) {
	return provider.DecodeProtocolRecovery(raw)
}

func FormatServerSearchFootnotes(hits []ServerSearchHit) string {
	return provider.FormatServerSearchFootnotes(hits)
}

func ParseServerSearchOutput(output string) []ServerSearchHit {
	return provider.ParseServerSearchOutput(output)
}

func FetchModelsWithOptions(ctx context.Context, baseURL, apiKey string, opts FetchModelsOptions) ([]string, error) {
	return openai.FetchModelsWithOptions(ctx, baseURL, apiKey, opts)
}

func IsModelFetchEndpointMiss(err error) bool { return openai.IsModelFetchEndpointMiss(err) }

func DeclaredReasoning(cfg Config, fallback ReasoningCapability) ReasoningCapability {
	return provider.DeclaredReasoning(cfg, fallback)
}

func Register(kind string, factory provider.Factory) { provider.Register(kind, factory) }

func RegisterReasoning(kind string, resolve func(Config) ReasoningCapability) {
	provider.RegisterReasoning(kind, resolve)
}

func ReasoningOptions(def string, ids ...string) ReasoningCapability {
	return provider.ReasoningOptions(def, ids...)
}
