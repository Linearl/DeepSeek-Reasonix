package builtin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/netclient"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/sessiontemp"
	"reasonix/internal/tool"
)

// ConfineBash returns the bash built-in bound to an OS-sandbox spec, overriding
// the unconfined instance registered at init. When the spec enforces, bash runs
// each command through the sandbox (see package sandbox). guard appends a
// warning to command output when the command references Reasonix's own session
// stores (see SessionDataGuard).
//
// Session-private temporary directories are bound separately via
// BindSessionTemp (or Workspace.SessionTemp) so the timeout variadic form stays
// stable for existing callers.
func ConfineBash(spec sandbox.Spec, guard SessionDataGuard, timeout ...time.Duration) tool.Tool {
	shell := spec.Shell
	if shell.Path == "" {
		shell = sandbox.ResolveShell("", "", nil)
	}
	b := bash{sb: spec, shell: shell, guard: guard}
	if len(timeout) > 0 {
		b.timeout = timeout[0]
	}
	return b
}

// BindSessionTemp attaches a session-private temporary directory manager to a
// confined bash (and, when present, grep) tool. ok is false when tl is not a
// bash tool (including wrappers that do not unwrap).
func BindSessionTemp(tl tool.Tool, m *sessiontemp.Manager) (tool.Tool, bool) {
	switch t := tl.(type) {
	case bash:
		t.sessionTemp = m
		return t, true
	case grepTool:
		t.sessionTemp = m
		return t, true
	default:
		return nil, false
	}
}

// RebindBashWriteRoots returns a copy of bash with its complete write surface
// narrowed to roots. ok is false when tl is not a confined bash tool, when the
// sandbox is not enforcing (cannot honour narrower roots), or when roots is empty.
// Callers that wrap bash (e.g. foreground-only subagent wrappers) must unwrap
// before calling and re-wrap the result.
func RebindBashWriteRoots(tl tool.Tool, roots []string) (tool.Tool, bool) {
	b, ok := tl.(bash)
	if !ok || !b.sb.Enforce() {
		return nil, false
	}
	rs := realRoots(roots)
	if len(rs) == 0 {
		return nil, false
	}
	spec := b.sb
	spec.WriteRoots = rs
	// Sub-agent claims are strict capability boundaries. Do not add the normal
	// build-cache and temporary-directory allowances outside the claimed roots.
	spec.MinimalWrites = true
	// Do not inherit a wider AppContainer write lane from the parent workspace
	// confinement — the claim roots are the only allowed write surface.
	spec.AppContainerWriteRoots = append([]string(nil), rs...)
	b.sb = spec
	// rootSet is preserved so later session grants still apply inside the claim.
	// sessionTemp is preserved: sub-agent write-root rebinding must not drop
	// the session-private temporary directory manager.
	return b, true
}

// ConfineWebFetch returns the web_fetch built-in bound to Reasonix proxy
// settings while preserving its SSRF-guarded dialer.
func ConfineWebFetch(proxySpec netclient.ProxySpec) tool.Tool {
	return webFetch{proxySpec: proxySpec}
}

// ConfineWriters returns the file-writing built-ins (write_file, edit_file,
// multi_edit, move_file, notebook_edit) bound to roots — the only directories they may
// modify. The composition root adds these to the per-run registry to override
// the unconfined instances registered at init time, so writes stay inside the
// workspace by default. roots may be relative; they are resolved to absolute,
// symlink-free paths once here. An empty roots slice yields unconfined writers.
// guard additionally rejects writes into Reasonix's own session stores even
// when the roots would allow them (see SessionDataGuard). managed names the
// Reasonix-owned config files writable outside the roots after a fresh human
// approval (see ManagedConfigPaths).
func ConfineWriters(roots []string, guard SessionDataGuard, managed ManagedConfigPaths) []tool.Tool {
	rs := realRoots(roots)
	return []tool.Tool{
		writeFile{roots: rs, guard: guard, managed: managed},
		editFile{roots: rs, guard: guard, managed: managed},
		multiEdit{roots: rs, guard: guard, managed: managed},
		moveFile{roots: rs, guard: guard, managed: managed},
		notebookEdit{roots: rs, guard: guard, managed: managed},
		deleteRange{roots: rs, guard: guard, managed: managed},
		deleteSymbol{roots: rs, guard: guard, managed: managed},
	}
}

// ConfineReaders returns the read/list/search built-ins (read_file, glob,
// ls, code_index) bound to forbidRoots — directories the agent may not read or list.
// grep is handled separately by ConfineSearch so it can carry the
// sandbox spec for its ripgrep subprocess.
// An empty forbidRoots slice yields unconfined readers.
func ConfineReaders(forbidRoots []string) []tool.Tool {
	rs := realRoots(forbidRoots)
	return []tool.Tool{
		readFile{forbidRoots: rs},
		viewImage{forbidRoots: rs},
		listDir{forbidRoots: rs},
		globTool{forbidRoots: rs},
		codeIndex{forbidRoots: rs},
	}
}

// confineRead reports whether target is inside any forbidRoot or, when the
// user enabled [secrets] protect_sensitive_files, matches Reasonix's built-in
// sensitive credential path denylist. An empty forbidRoots slice with the
// denylist off is unconfined (returns false). Callers should return a result
// that mimics the directory appearing empty, matching the tmpfs semantics the
// bubblewrap sandbox provides. Deny-side, so the check folds case on
// case-insensitive platforms (see withinFold): a case-variant of a forbidden
// path reaches the same bytes there.
func confineRead(forbidRoots []string, target string) bool {
	protect := secrets.ProtectSensitiveFiles()
	if len(forbidRoots) == 0 && !protect {
		return false
	}
	abs, err := realPath(target)
	if err != nil {
		return false // can't resolve -> let the caller's normal error path handle it
	}
	if protect && sensitiveReadPath(abs) {
		return true
	}
	for _, r := range forbidRoots {
		if withinFold(r, abs) {
			return true
		}
	}
	return false
}

// credentialHomeDirs lists home-relative directories that dedicated tools use
// as their default credential stores. Entries must cite the tool's own
// documented default path: ".ssh" (OpenSSH keys), ".aws" (AWS CLI shared
// credentials/config), ".docker" (Docker CLI registry auth in config.json),
// ".gnupg" (GnuPG private keys), ".kube" (kubectl kubeconfig cluster
// credentials), ".azure" (Azure CLI MSAL token caches).
var credentialHomeDirs = []string{
	".ssh",
	".aws",
	".docker",
	".gnupg",
	".kube",
	".azure",
}

// sensitiveReadGlobFlags mirrors sensitiveReadPath as ripgrep --glob excludes:
// the grep subprocess cannot call back into confineRead, so the denylist rides
// along as globs. Bare-name globs match basenames at any depth; directory
// globs are anchored to the search root (same convention as !.ssh/**).
// Drift between this and sensitiveReadPath re-opens the leak through
// directory search — keep both in the same commit and extend the pin test.
func sensitiveReadGlobFlags() []string {
	return []string{
		"--glob", "!.env",
		"--glob", "!.env.*",
		"--glob", "!.git-credentials",
		"--glob", "!.netrc",
		"--glob", "!.npmrc",
		"--glob", "!.vault-token",
		"--glob", "!*.pem",
		"--glob", "!*.key",
		"--glob", "!*.p12",
		"--glob", "!*.pfx",
		"--glob", "!.ssh/**",
		"--glob", "!.aws/**",
		"--glob", "!.docker/**",
		"--glob", "!.gnupg/**",
		"--glob", "!.kube/**",
		"--glob", "!.azure/**",
		"--glob", "!.config/gcloud/**",
		"--glob", "!.config/gh/**",
	}
}

// sensitiveReadPath is Reasonix's built-in denylist for paths whose contents
// are credentials by common tool conventions. Name patterns match anywhere
// (workspaces carry secrets too); the home-rooted stores are matched under the
// user home, folding case on case-insensitive filesystems. Deny-side only: a
// false positive merely refuses a read while protect_sensitive_files is on
// (.env.* templates like .env.example are therefore refused as well —
// deliberate, keep the pattern simple).
func sensitiveReadPath(abs string) bool {
	clean := filepath.Clean(abs)
	name := strings.ToLower(filepath.Base(clean))
	// dotenv family: ".env" plus the documented environment variants that
	// dotenv-based toolchains load automatically (.env.local, .env.development,
	// .env.production, .env.test, …).
	if name == ".env" || strings.HasPrefix(name, ".env.") {
		return true
	}
	switch name {
	case ".git-credentials", ".netrc", ".npmrc", ".vault-token":
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		for _, dir := range credentialHomeDirs {
			if withinFold(filepath.Join(home, dir), clean) {
				return true
			}
		}
		// Nested CLI credential stores at their documented defaults.
		if withinFold(filepath.Join(home, ".config", "gcloud"), clean) {
			return true
		}
		if withinFold(filepath.Join(home, ".config", "gh"), clean) {
			return true
		}
	}
	return false
}

// realRoots resolves each root to an absolute, symlink-free path, dropping any
// that cannot be made absolute. Resolving here (once) means the per-call check
// only has to resolve the target.
func realRoots(roots []string) []string {
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		if real, err := realPath(r); err == nil {
			out = append(out, real)
		}
	}
	return out
}

// confine reports an error when target resolves outside every root. An empty
// roots slice is unconfined (returns nil) — the safe default for the built-in
// templates before a run configures the workspace. The error text is written
// for the model: it names the boundary and how the user can widen it.
//
// Task 127 experiment: when parallel full-access is active, product-managed
// worktree roots are also legal write surfaces. Escape outside those roots is
// still refused — this never disables confinement globally.
//
// Roots are resolved through realRoots like the target (2027-01-01 巡检：
// 只解析 target 不解析 root 会把同一目录的 8.3 短名/大小写异写判成越界——
// 解析不对称=假拒；realRoots 幂等，调用方已解析的根不受影响）。
func confine(roots []string, target string) error {
	if len(roots) == 0 {
		return nil
	}
	abs, err := realPath(target)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", target, err)
	}
	for _, r := range realRoots(roots) {
		if within(r, abs) {
			return nil
		}
	}
	if parallelRootAllows(abs) {
		return nil
	}
	return fmt.Errorf("path %q is outside the writable roots (writes are confined to %s); "+
		"write inside the workspace or a configured allow_write root, or widen [sandbox] workspace_root / allow_write in reasonix.toml",
		target, strings.Join(roots, ", "))
}

// parallelRootAllows reports whether abs sits under a trusted managed
// worktree root while the task-127 experiment is active.
func parallelRootAllows(abs string) bool {
	if !config.ParallelFullAccessActive() {
		return false
	}
	for _, root := range realRoots(config.ParallelWorktreeRoots("")) {
		if within(root, abs) {
			return true
		}
	}
	return false
}

// confineWrite is the write-tool boundary check: workspace confinement first,
// then the session-data guard, so a write can be inside the roots (e.g. a
// home-directory workspace covering the state root) and still be refused when
// it targets Reasonix's own session stores. A target outside every root that
// matches a Reasonix-managed config file (see ManagedConfigPaths) may proceed
// after a fresh per-write human approval carried on ctx; without an approver it
// fails closed with the original confinement error semantics.
func confineWrite(ctx context.Context, roots []string, guard SessionDataGuard, managed ManagedConfigPaths, target string) error {
	confineErr := confine(roots, target)
	if confineErr == nil {
		return guard.Check(target)
	}
	if !managed.Match(target) {
		return confineErr
	}
	if err := guard.Check(target); err != nil {
		return err
	}
	return managed.approve(ctx, target)
}

// confinePreview is stricter than confineWrite because Preview runs before the
// permission gate and reads old content into the approval card and session.
// Managed config files outside the roots therefore stay unreadable here; only
// Execute may use their explicit, per-write approval escape hatch.
func confinePreview(roots []string, guard SessionDataGuard, _ ManagedConfigPaths, target string) error {
	if err := confine(roots, target); err != nil {
		return err
	}
	return guard.Check(target)
}

// realPath resolves path to an absolute, symlink-free form. Because a write
// target need not exist yet (write_file creates it), it resolves the deepest
// existing ancestor with EvalSymlinks and re-appends the not-yet-existing tail.
// This stops a symlinked directory from smuggling a write outside a root.
// Delegates to the shared bounded+cached canonicalizer in package sandbox
// (task 455fix): one walk implementation, one timeout budget, one TTL cache
// shared with the boot write-root canonicalization.
func realPath(path string) (string, error) {
	return sandbox.ResolveAbsPath(path)
}

// within reports whether path is at or below root. Both must be absolute,
// cleaned, symlink-free. It uses filepath.Rel so it is correct across volumes
// and is not fooled by a prefix that only matches a partial path component
// (e.g. /work-other is not within /work).
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// foldPaths reports whether deny-side path checks on this platform must ignore
// case: the default filesystems on Windows (NTFS) and macOS (APFS/HFS+) are
// case-insensitive, so /X/SESSIONS and /x/sessions reach the same bytes and a
// case-variant must not slip past a deny rule. EvalSymlinks does NOT normalize
// case, so realPath alone cannot be relied on for this.
var foldPaths = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// withinFold is within with platform case folding, for DENY-side checks only
// (forbid-read roots, the session-data guard). Allow-side checks (confine)
// keep the exact within: folding an allow rule on a case-sensitive filesystem
// would wave a genuinely different directory through, whereas folding a deny
// rule only ever refuses more. On a case-sensitive macOS volume this can
// refuse a legitimate same-letters-different-case path; the error text points
// at allow_write / forbid_read config as the way out.
func withinFold(root, path string) bool {
	if foldPaths {
		return within(strings.ToLower(root), strings.ToLower(path))
	}
	return within(root, path)
}
