package main

import (
	"fmt"
	"path"
	"strings"
)

const modulePrefix = "reasonix/"

// Transport-agnostic control.Controller sits behind every frontend; nothing
// below it may reach up. See REASONIX.md.
var frontends = []string{
	"internal/acp",
	"internal/boot",
	"internal/bot",
	"internal/botruntime",
	"internal/cli",
	"internal/serve",
}

// Utility layer: these packages carry no knowledge of the kernel and must
// stay importable from anywhere without dragging a dependency graph along.
var leaves = []string{
	"internal/ablation",
	"internal/agentpreset",
	"internal/billing",
	"internal/diff",
	"internal/extension/rpcwire",
	"internal/extensioncontract",
	"internal/filelock",
	"internal/fileref",
	"internal/fileutil",
	"internal/fileutil/encoding",
	"internal/frontmatter",
	"internal/i18n",
	"internal/mcpdiag",
	"internal/nilutil",
	"internal/planmode",
	"internal/proc",
	"internal/releaseasset",
	"internal/retrieval",
	"internal/shellparse",
	"internal/store",
	"internal/sysproxy",

	"internal/textutil",
}

func checkLayering(imports map[string][]importRef) []Finding {
	var out []Finding
	for _, rel := range sortedKeys(imports) {
		pkg := path.Dir(rel)
		for _, ref := range imports[rel] {
			dep, ok := strings.CutPrefix(ref.path, modulePrefix)
			if !ok {
				continue
			}
			if msg := violates(pkg, dep); msg != "" {
				out = append(out, Finding{File: rel, Line: ref.line, Rule: ruleLayering, Msg: msg, Weight: 1})
			}
		}
	}
	return out
}

// Inside the desktop module the flow is one-way: binding shell (the root
// package) -> orchestration -> domain services. See desktop/AGENTS.md "Target
// layering" and CONSTITUTION.md D14. appruntime is pre-registered: it lands
// with the tl2010 C batch, and the rule must already apply when it does.
var desktopOrchestration = []string{"tabcore", "appstate", "appruntime"}

const desktopDomainRoot = "desktop/internal/desktop"

// desktopCrossDomains holds the domain-to-domain pairs a domain service may
// import, as "from->to" of the top-level domain names. Registration is
// deliberate and reviewer-visible; anything unregistered is a finding, and
// today's edges live on as shrink-only entries in desktop-dep-baseline.json.
var desktopCrossDomains = map[string]bool{}

// desktopLayer classifies a package inside the desktop domain: "orchestration"
// or "domain". Empty for everything else, which the desktop rules ignore.
func desktopLayer(pkg string) string {
	rest, ok := strings.CutPrefix(pkg, desktopDomainRoot+"/")
	if !ok {
		return ""
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	if matches(desktopOrchestration, rest) {
		return "orchestration"
	}
	return "domain"
}

func checkDesktopDeps(imports map[string][]importRef) []Finding {
	var out []Finding
	for _, rel := range sortedKeys(imports) {
		pkg := path.Dir(rel)
		if desktopLayer(pkg) != "domain" {
			continue
		}
		for _, ref := range imports[rel] {
			out = append(out, desktopViolates(rel, ref.line, pkg, ref.path)...)
		}
	}
	return out
}

func desktopViolates(rel string, line int, pkg, imp string) []Finding {
	if imp == modulePrefix+"desktop" || strings.HasPrefix(imp, "github.com/wailsapp/wails/") {
		return []Finding{{File: rel, Line: line, Rule: ruleDesktopShell, Target: imp,
			Msg:    fmt.Sprintf("%s is a desktop domain service and must not reference the Wails shell (%s); keep bindings in the desktop root package", pkg, imp),
			Weight: 1}}
	}
	dep, ok := strings.CutPrefix(imp, modulePrefix)
	if !ok {
		return nil
	}
	switch desktopLayer(dep) {
	case "orchestration":
		return []Finding{{File: rel, Line: line, Rule: ruleDesktopDep, Target: imp,
			Msg:    fmt.Sprintf("%s is a desktop domain service and must not import the orchestration package %s; orchestration sits above the domain", pkg, dep),
			Weight: 1}}
	case "domain":
		if !desktopCrossDomains[domainPair(pkg, dep)] {
			return []Finding{{File: rel, Line: line, Rule: ruleDesktopDep, Target: imp,
				Msg:    fmt.Sprintf("%s -> %s crosses desktop domain packages; register the pair in desktopCrossDomains or move the shared code below internal/desktop", pkg, dep),
				Weight: 1}}
		}
	}
	return nil
}

// domainPair reduces a domain import to its "from->to" pair of top-level
// domain names, so one registration covers the relationship rather than
// individual files or subpackages.
func domainPair(pkg, dep string) string {
	return domainName(pkg) + "->" + domainName(dep)
}

func domainName(pkg string) string {
	rest := strings.TrimPrefix(pkg, desktopDomainRoot+"/")
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

func violates(pkg, dep string) string {
	switch {
	case matches(leaves, pkg):
		return fmt.Sprintf("%s is a utility-layer package and must not import %s", pkg, dep)
	case under(dep, "internal/control") && !matches(frontends, pkg) && !under(pkg, "internal/control") && !host(pkg):
		return fmt.Sprintf("%s may not import %s: the controller is reachable from frontends and entrypoints only", pkg, dep)
	case matches(frontends, dep) && !matches(frontends, pkg) && !host(pkg):
		return fmt.Sprintf("%s may not import the %s frontend: move shared behavior below the controller", pkg, dep)
	}
	return ""
}

func host(pkg string) bool { return under(pkg, "cmd") || under(pkg, "desktop") }

func under(pkg, root string) bool { return pkg == root || strings.HasPrefix(pkg, root+"/") }

func matches(roots []string, pkg string) bool {
	for _, root := range roots {
		if under(pkg, root) {
			return true
		}
	}
	return false
}
