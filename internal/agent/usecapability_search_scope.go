package agent

import (
	"context"
	"encoding/json"
	"strings"

	"reasonix/internal/capability"
	"reasonix/internal/tool"
)

type searchAllowlistKey struct{}

// Preserve the outer result filter for custom resolvers. The native resolver
// also needs the exact IDs before the limit can discard a permitted result.
func (t *restrictedCapabilityProxy) searchContext(ctx context.Context, args json.RawMessage) (context.Context, string) {
	var p struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(args, &p)
	action := strings.ToLower(strings.TrimSpace(p.Action))
	if action != "search" {
		return ctx, action
	}
	allowed := t.allowed
	if outer, ok := ctx.Value(searchAllowlistKey{}).(map[string]bool); ok {
		allowed = make(map[string]bool)
		for id, yes := range t.allowed {
			if yes && outer[id] {
				allowed[id] = true
			}
		}
	}
	return context.WithValue(ctx, searchAllowlistKey{}, allowed), action
}

type searchRole int

const (
	searchWorker searchRole = iota + 1
	searchReadOnly
	searchPlanner
)

type capabilitySearchScope struct {
	tools *tool.Registry
	role  searchRole
}

// Only newly cloned frontends are bound here. The registry used by call,
// the parent's catalog and the shared runtime remain unchanged.
func bindCapabilitySearchScope(tools *tool.Registry, role searchRole) {
	proxy, _ := tools.Get("use_capability")
	for {
		switch p := proxy.(type) {
		case *restrictedCapabilityProxy:
			proxy = p.Tool
		case pathBoundCapabilityProxy:
			proxy = p.inner
			role = searchReadOnly
		case *UseCapabilityTool:
			p.searchScope = capabilitySearchScope{tools, role}
			return
		default:
			return
		}
	}
}

// e is the per-search copy. Never change the shared catalog or the registry
// used for dispatch, even when narrowing a group description.
func (t *UseCapabilityTool) searchEntryVisible(e *capability.Entry) bool {
	if e.Status == capability.StatusDisabled || e.Status == capability.StatusFailed {
		return false
	}
	scope := t.searchScope
	if e.Kind == capability.KindMCPTool || e.Kind == capability.KindMCPServer {
		server, ok := validMCPServerCapabilityID(e.ID)
		if e.Kind == capability.KindMCPTool {
			server, _, ok = validMCPToolCapabilityID(e.ID)
		}
		if !ok || !t.serverEnabled(server) {
			return false
		}
		if e.Kind == capability.KindMCPTool {
			if scope.role == searchReadOnly && !e.ReadOnly {
				return false
			}
			if (scope.role == searchReadOnly || scope.role == searchPlanner) && e.Destructive {
				return false
			}
		}
		return true
	}
	if scope.tools == nil {
		return true
	}
	switch e.Kind {
	case capability.KindTool:
		return t.searchToolVisible(registryToolNameForEntry(*e))
	case capability.KindGroup:
		group, ok := groupByID(e.ID)
		if !ok {
			return false
		}
		// The parent row can name an excluded example or entry point.
		var names []string
		if group.Entry != "" && t.searchToolVisible(group.Entry) {
			names = append(names, group.Entry)
		}
		for _, name := range group.Members {
			if t.searchToolVisible(name) {
				names = append(names, name)
			}
		}
		e.Description = group.Title + "（" + strings.Join(names, "、") + "）"
		return len(names) > 0
	case capability.KindSkill:
		for _, name := range []string{"read_skill", "read_only_skill", "run_skill"} {
			if _, ok := scope.tools.Get(name); ok {
				return true
			}
		}
		return false
	}
	return true
}

func (t *UseCapabilityTool) searchToolVisible(name string) bool {
	if _, ok := t.searchScope.tools.Get(name); !ok || t.registry == nil {
		return false
	}
	target, ok := t.registry.Get(name)
	if !ok {
		return false
	}
	// A read-only wrapper in the child (for example bash) does not make
	// the parent's underlying tool read-only through use_capability.
	if t.searchScope.role == searchReadOnly || t.searchScope.role == searchPlanner {
		if !target.ReadOnly() || mcpDestructiveHint(target) {
			return false
		}
		if mutation, ok := target.(tool.ReadOnlyExecutionHostMutation); ok && mutation.ReadOnlyExecutionHostMutation() {
			return false
		}
	}
	return true
}
