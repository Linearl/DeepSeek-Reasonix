package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/tool"
)

// Tools adapts the manager's read-only queries to the tool.Tool interface. They
// report ReadOnly=true, so a batch of them rides the agent's parallel dispatch
// and shares one server per language.
//
// tl2178（工具面合并三组）: the four separate queries register as ONE merged
// entry `lsp(action=definition|hover|references|diagnostics)` plus four
// deprecated alias forwarders (the old names). The posTool/diagTool structs
// stay the single implementation code path — the merged tool routes by action
// and delegates, so the merged schema can never drift from the behavior the
// existing tests pinned (mailbox task-689 pattern). The aliases forward to the
// merged entry with the action pre-set; their descriptions carry the
// deprecation note (these tools return plain text, so unlike mailbox there is
// no JSON payload to stamp).
func Tools(m *Manager) []tool.Tool {
	return []tool.Tool{
		lspTool{m: m},
		lspAliasTool{name: tool.HostLspDefinition, action: "definition", m: m, schema: posTool{}.Schema()},
		lspAliasTool{name: tool.HostLspReferences, action: "references", m: m, schema: posTool{}.Schema()},
		lspAliasTool{name: tool.HostLspHover, action: "hover", m: m, schema: posTool{}.Schema()},
		lspAliasTool{name: tool.HostLspDiagnostics, action: "diagnostics", m: m, schema: diagTool{}.Schema()},
	}
}

// ── merged lsp entry (tl2178) ─────────────────────────────────────────────

type lspTool struct{ m *Manager }

// NewLspTool builds the merged lsp entry; exported for tests.
func NewLspTool(m *Manager) tool.Tool { return lspTool{m: m} }

func (lspTool) Name() string { return tool.HostLsp }

func (lspTool) ReadOnly() bool { return true }

func (lspTool) SnipHint() tool.SnipHint {
	return tool.SnipHint{Head: 60, Tail: 10, HeadChars: 10000, TailChars: 1500}
}

func (lspTool) Description() string {
	return "Single entry for the language-server queries (tl2178, the four former lsp tools are merged here), routed by `action`. action=definition — jump to where a symbol is defined (the former lsp_definition). action=hover — show the type signature and documentation for a symbol (the former lsp_hover). action=references — list every reference to a symbol across the workspace (the former lsp_references). action=diagnostics — report compiler/linter diagnostics (errors, warnings) for a file from its language server; use after editing to check the change compiles (the former lsp_diagnostics). definition/hover/references take file + 1-based line + symbol text; diagnostics takes file only. All four are read-only and share one server per language. The old names lsp_definition / lsp_hover / lsp_references / lsp_diagnostics still work as deprecated aliases that forward here; new calls should use lsp."
}

func (lspTool) Schema() json.RawMessage {
	return json.RawMessage(`{
"type":"object",
"properties":{
  "action":{"type":"string","enum":["definition","hover","references","diagnostics"],"description":"definition: jump to the symbol's definition. hover: type signature + docs. references: every reference across the workspace. diagnostics: compiler/linter diagnostics for a file."},
  "file":{"type":"string","description":"Path to the source file, relative to the workspace root or absolute."},
  "line":{"type":"integer","description":"definition/hover/references: 1-based line number the symbol appears on."},
  "symbol":{"type":"string","description":"definition/hover/references: the exact symbol text on that line, e.g. \"executeBatch\". Used to locate the column."}
},
"required":["action","file"]
}`)
}

func (t lspTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	raw := map[string]json.RawMessage{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &raw); err != nil {
			return "", fmt.Errorf("invalid args: %w", err)
		}
	}
	switch action := strings.ToLower(strings.TrimSpace(unquoteLspString(raw["action"]))); action {
	// Delegation keeps the old posTool structs the single implementation code
	// path — arg validation (file/line/symbol) lives only there, so the merged
	// schema cannot drift from the behavior the family tests pinned.
	case "definition":
		return posTool{t.m, tool.HostLspDefinition, "", t.m.Definition}.Execute(ctx, stripLspAction(args))
	case "references":
		return posTool{t.m, tool.HostLspReferences, "", t.m.References}.Execute(ctx, stripLspAction(args))
	case "hover":
		return posTool{t.m, tool.HostLspHover, "", t.m.Hover}.Execute(ctx, stripLspAction(args))
	case "diagnostics":
		return diagTool{t.m}.Execute(ctx, stripLspAction(args))
	case "":
		return "", fmt.Errorf("action is required (definition|hover|references|diagnostics)")
	default:
		return "", fmt.Errorf("unknown action %q (definition|hover|references|diagnostics)", action)
	}
}

// ── deprecated alias forwarders (tl2178; 铁律：旧名不得静默破坏) ──────────

type lspAliasTool struct {
	name   string
	action string
	m      *Manager
	schema json.RawMessage
}

func (t lspAliasTool) Name() string { return t.name }

func (t lspAliasTool) ReadOnly() bool { return true }

func (lspAliasTool) SnipHint() tool.SnipHint {
	return tool.SnipHint{Head: 60, Tail: 10, HeadChars: 10000, TailChars: 1500}
}

func (t lspAliasTool) Description() string {
	return "Deprecated alias (tl2178): forwards to lsp(action=" + t.action + ") — the same read-only language-server query. Call lsp(action=" + t.action + ") instead; this name will be removed after the transition window."
}

// Schema stays the old tool's schema: existing callers' arg shapes keep
// validating unchanged during the transition window.
func (t lspAliasTool) Schema() json.RawMessage { return t.schema }

func (t lspAliasTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	merged, err := mergeLspAction(t.action, args)
	if err != nil {
		return "", err
	}
	return lspTool{m: t.m}.Execute(ctx, merged)
}

// mergeLspAction injects the fixed action into the caller's original args, so
// a deprecated alias forwards without re-parsing the payload.
func mergeLspAction(action string, args json.RawMessage) (json.RawMessage, error) {
	raw := map[string]json.RawMessage{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &raw); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
	}
	raw["action"], _ = json.Marshal(action)
	return json.Marshal(raw)
}

// stripLspAction removes the routing action before handing args to the single
// implementation code path (the old diagTool), whose json.Unmarshal ignores
// unknown fields either way — stripping keeps the delegation explicit.
func stripLspAction(args json.RawMessage) json.RawMessage {
	raw := map[string]json.RawMessage{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &raw); err != nil {
			return args
		}
	}
	delete(raw, "action")
	b, err := json.Marshal(raw)
	if err != nil {
		return args
	}
	return b
}

func unquoteLspString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

type posArgs struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol"`
}

type posTool struct {
	m    *Manager
	name string
	desc string
	fn   func(context.Context, string, int, string) (string, error)
}

func (t posTool) Name() string        { return t.name }
func (t posTool) Description() string { return t.desc }
func (t posTool) ReadOnly() bool      { return true }

// SnipHint keeps a long head of definitions/references and a short tail: the
// first results are the ones the model acts on.
func (posTool) SnipHint() tool.SnipHint {
	return tool.SnipHint{Head: 60, Tail: 10, HeadChars: 10000, TailChars: 1500}
}
func (t posTool) Schema() json.RawMessage {
	return json.RawMessage(`{
"type":"object",
"properties":{
  "file":{"type":"string","description":"Path to the source file, relative to the workspace root or absolute."},
  "line":{"type":"integer","description":"1-based line number the symbol appears on."},
  "symbol":{"type":"string","description":"The exact symbol text on that line, e.g. \"executeBatch\". Used to locate the column."}
},
"required":["file","line","symbol"]
}`)
}

func (t posTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p posArgs
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if p.File == "" || p.Symbol == "" || p.Line < 1 {
		return "", fmt.Errorf("file, line (>=1) and symbol are required")
	}
	return t.fn(ctx, p.File, p.Line, p.Symbol)
}

type diagTool struct{ m *Manager }

func (diagTool) Name() string   { return tool.HostLspDiagnostics }
func (diagTool) ReadOnly() bool { return true }

// SnipHint keeps a long head of diagnostics and a short tail.
func (diagTool) SnipHint() tool.SnipHint {
	return tool.SnipHint{Head: 60, Tail: 10, HeadChars: 10000, TailChars: 1500}
}
func (diagTool) Description() string {
	return "Report compiler/linter diagnostics (errors, warnings) for a file from its language server. Use after editing to check the change compiles."
}
func (diagTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"file":{"type":"string","description":"Path to the source file, relative to the workspace root or absolute."}},"required":["file"]}`)
}

func (t diagTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p struct {
		File string `json:"file"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if p.File == "" {
		return "", fmt.Errorf("file is required")
	}
	return t.m.Diagnostics(ctx, p.File)
}
